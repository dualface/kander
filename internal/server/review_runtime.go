package server

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"slices"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

type reviewWriter struct {
	PrepareDigest string            `json:"prepare_digest"`
	RunID         string            `json:"run_id"`
	ClientID      string            `json:"client_id"`
	Hash          string            `json:"hash"`
	Generations   map[string]uint64 `json:"generations"`
}

func writerName(run string) string { return "review-writers/" + run + ".json" }

func (p *project) writerTx(r *board.ReadTx, run, client, secret string) (reviewWriter, error) {
	var writer reviewWriter
	found, err := p.readServiceJSON(r, writerName(run), &writer)
	if err != nil {
		return writer, err
	}
	if !found || len(secret) != 64 || writer.ClientID != client || subtle.ConstantTimeCompare([]byte(writer.Hash), []byte(tokenHash(secret))) != 1 {
		return writer, apiError(api.CodeHeldByOther, "review upload requires its private writer credential")
	}
	return writer, nil
}

func (p *project) validateWriter(tx *board.Tx, writer reviewWriter) error {
	remaining, err := tx.ReviewRemainingMembers(slices.Sorted(maps.Keys(writer.Generations)))
	if err != nil {
		return err
	}
	if len(remaining) == 0 {
		return apiError(api.CodeLeaseInvalid, "review has no remaining members")
	}
	for _, id := range remaining {
		generation := writer.Generations[id]
		snapshot, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		claim, found, err := p.readClaimTx(&tx.ReadTx, id)
		if err != nil {
			return err
		}
		standing, err := p.standing(claim, found, generation)
		if err != nil {
			return err
		}
		if !claimedState(snapshot.Entry.State) || !standing {
			return apiError(api.CodeLeaseInvalid, "review writer belongs to a replaced execution")
		}
	}
	return nil
}

func prepareIdentityDigest(request api.ReviewPrepare, recordedVersion string) string {
	request.Version = recordedVersion
	return requestDigest("review-prepare", request)
}

func (s *Server) reviewRuntimeRoutes(mux *routeTable) {
	const base = "/api/v1/projects/{project}/reviews/runtime"
	s.projectRoute(mux, "POST "+base+"/prepare", func(p *project, r *http.Request) outcome {
		var request api.ReviewPrepare
		if err := decode(r, &request); err != nil {
			return outcome{err: err}
		}
		if err := holderOf(r).coordinatorConflict(); err != nil {
			return outcome{err: err}
		}
		secret, client := r.Header.Get(api.HeaderReviewWriter), r.Header.Get(api.HeaderClientID)
		hash, err := hex.DecodeString(request.WriterHash)
		if err != nil || len(hash) != 32 || len(secret) != 64 || request.WriterHash != tokenHash(secret) || !api.ValidIdentity(client) {
			return outcome{err: apiError(api.CodeInvalidRequest, "invalid private review writer binding")}
		}
		request.Input.CWD = "project:" + p.info.ID
		revision := request.PolicyRevision
		request.PolicyRevision = 0
		if err := p.lockBoard(); err != nil {
			return outcome{err: err}
		}
		defer p.unlockBoard()
		var existing board.ReviewRun
		var found bool
		var writer reviewWriter
		lookupErr := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var err error
			existing, found, err = rd.LookupReviewRun(request.Input.RunID)
			if err != nil || !found {
				return err
			}
			writer, err = p.writerTx(rd, request.Input.RunID, client, secret)
			return err
		})
		if lookupErr != nil {
			return outcome{err: lookupErr}
		}
		if found {
			if writer.PrepareDigest != prepareIdentityDigest(request, existing.KanderVersion) {
				return outcome{err: apiError(api.CodeIdempotencyMismatch, "review run identity cannot be reused with different inputs")}
			}
			var run board.ReviewRun
			err := p.writeTx(r.Context(), func(tx *board.Tx) error {
				var e error
				run, e = tx.RetryPreparedReviewRun(request.Input, request.Requirements, request.Advance, request.Originals)
				return e
			})
			if err != nil {
				return outcome{err: err}
			}
			return outcome{status: http.StatusOK, body: board.ReviewPreparation{Run: run, Fresh: false}}
		}

		scope := func(rd *board.ReadTx) ([]string, error) {
			batch, exists, err := rd.LookupReviewRun(request.Input.RunID)
			if err != nil {
				return nil, err
			}
			if exists {
				return batch.TaskIDs, nil
			}
			b, err := rd.ReadReviewBatch(request.Input.BatchID)
			if err == nil && b.PlanID != "" {
				plan, err := rd.ReadReviewPlan(b.PlanID)
				return plan.TaskIDs, err
			}
			return request.Input.TaskIDs, nil
		}
		var attest board.BatchAttestations
		check := func() error {
			var exists bool
			if err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
				_, ok, err := rd.LookupReviewRun(request.Input.RunID)
				if err != nil || ok {
					exists = ok
					return err
				}
				_, ok, err = rd.LookupReviewBatch(request.Input.BatchID)
				exists = ok
				return err
			}); err != nil || exists {
				return err
			}
			var err error
			attest, err = p.checkNewReviewBatches(revision, []newReviewBatch{{id: request.Input.BatchID, taskIDs: request.Input.TaskIDs, requirements: request.Requirements, decisions: request.RequirementDecisions}})
			return err
		}
		return p.reviewWriteCheckedLocked(scopeOf(r), "review-prepare", request, scope, holderOf(r), check, func(tx *board.Tx) (any, error) {
			if err := tx.CheckHandoffReviewInput(request.Input, request.Originals); err != nil {
				return nil, err
			}
			writer := reviewWriter{PrepareDigest: requestDigest("review-prepare", request), RunID: request.Input.RunID, ClientID: client, Hash: request.WriterHash, Generations: map[string]uint64{}}
			var old reviewWriter
			found, err := p.readServiceJSON(&tx.ReadTx, writerName(writer.RunID), &old)
			if err != nil {
				return nil, err
			}
			if found {
				if old.ClientID != client || old.Hash != writer.Hash {
					return nil, apiError(api.CodeHeldByOther, "review run already has a writer; reuse never authorizes a new reviewer")
				}
				writer = old
				if err := p.validateWriter(tx, writer); err != nil {
					return nil, err
				}
			} else {
				for _, id := range request.Input.TaskIDs {
					claim, found, err := p.readClaimTx(&tx.ReadTx, id)
					if err != nil {
						return nil, err
					}
					standing, err := p.hasStanding(claim, found)
					if err != nil {
						return nil, err
					}
					if !standing {
						return nil, apiError(api.CodeLeaseInvalid, "review input requires active executions")
					}
					writer.Generations[id] = claim.Generation
				}
				if err := p.putServiceJSON(tx, writerName(writer.RunID), writer); err != nil {
					return nil, err
				}
			}
			run, fresh, err := tx.PrepareReviewRunFull(request.Input, request.Requirements, attest, request.Advance, request.Originals, request.Version)
			return board.ReviewPreparation{Run: run, Fresh: fresh}, err
		})
	})
	s.projectRoute(mux, "POST "+base+"/{run}/{action}", func(p *project, r *http.Request) outcome {
		id, action := r.PathValue("run"), r.PathValue("action")
		if !board.ValidReviewID(id) {
			return outcome{err: apiError(api.CodeInvalidRequest, "invalid review identity")}
		}
		var payload json.RawMessage
		if err := decode(r, &payload); err != nil {
			return outcome{err: err}
		}
		if action == "publish" {
			return p.reviewWrite(scopeOf(r), "review-publish:"+id, id, p.runTasks(id), holderOf(r), func(tx *board.Tx) (any, error) {
				writer, err := p.writerTx(&tx.ReadTx, id, r.Header.Get(api.HeaderClientID), r.Header.Get(api.HeaderReviewWriter))
				if err != nil {
					return nil, err
				}
				if err := p.validateWriter(tx, writer); err != nil {
					return nil, err
				}
				return tx.PublishReviewRunFull(id)
			})
		}
		if err := p.lockBoard(); err != nil {
			return outcome{err: err}
		}
		defer p.unlockBoard()
		var writer reviewWriter
		if err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			writer, e = p.writerTx(rd, id, r.Header.Get(api.HeaderClientID), r.Header.Get(api.HeaderReviewWriter))
			return e
		}); err != nil {
			return outcome{err: err}
		}
		scope, operation := scopeOf(r), "review-runtime:"+id+":"+action
		return p.idempotent(scope, operation, payload, func() outcome {
			var outBody any
			err := p.writeTx(context.Background(), func(tx *board.Tx) error {
				run, err := tx.ReadReviewRun(id)
				if err != nil {
					return err
				}
				if err := p.validateWriter(tx, writer); err != nil {
					return err
				}
				switch action {
				case "update":
					var incoming board.ReviewRun
					if err := json.Unmarshal(payload, &incoming); err != nil {
						return apiError(api.CodeInvalidRequest, "invalid review phase")
					}
					if !reflect.DeepEqual(run.ReviewInput, incoming.ReviewInput) || !slices.Contains([]string{"prepared", "launching", "running", "collecting", "cleaning"}, incoming.Phase) || !slices.Contains([]string{"not_started", "unknown", "started"}, incoming.LaunchStatus) {
						return apiError(api.CodeInvalidRequest, "invalid review phase transition")
					}
					run.Phase, run.LaunchStatus = incoming.Phase, incoming.LaunchStatus
					if _, err := tx.UpdateReviewRunFull(run); err != nil {
						return err
					}
					outBody = run
				case "artifact":
					var request api.ReviewArtifact
					if err := json.Unmarshal(payload, &request); err != nil || board.ReviewDigest(request.Data) != request.Digest {
						return apiError(api.CodeEvidenceIncomplete, "review artifact digest mismatch")
					}
					if err := tx.StoreReviewArtifactFull(id, request.Name, request.Data); err != nil {
						return err
					}
					outBody = map[string]string{"run_id": id}
				case "finalize":
					var request api.ReviewFinalize
					if err := json.Unmarshal(payload, &request); err != nil {
						return apiError(api.CodeInvalidRequest, "invalid finalization")
					}
					if !reflect.DeepEqual(run.ReviewInput, request.Run.ReviewInput) {
						return apiError(api.CodeInvalidRequest, "finalization input conflict")
					}
					files := map[string][]byte{}
					for _, file := range request.Files {
						if _, duplicate := files[file.Name]; duplicate || board.ReviewDigest(file.Data) != file.Digest {
							return apiError(api.CodeEvidenceIncomplete, "duplicate or corrupt runtime upload")
						}
						files[file.Name] = file.Data
					}
					for _, name := range []string{"output.raw", "stdout.log", "error.log"} {
						if _, ok := files[name]; !ok {
							return apiError(api.CodeEvidenceIncomplete, "missing runtime upload")
						}
					}
					run.LaunchStatus, run.ExecutionStatus, run.ExitCode, run.FailureReason = request.Run.LaunchStatus, request.Run.ExecutionStatus, request.Run.ExitCode, request.Run.FailureReason
					if !slices.Contains([]string{"not_started", "started", "unknown"}, run.LaunchStatus) || !slices.Contains([]string{"ok", "failed", "not_started", "interrupted"}, run.ExecutionStatus) {
						return apiError(api.CodeInvalidRequest, "invalid execution facts")
					}
					value, err := tx.FinalizeUploadedReview(run, request.Report, files)
					if err != nil {
						return err
					}
					outBody = value
				default:
					return apiError(api.CodeInvalidRequest, "unsupported review runtime action")
				}
				if err := p.validateWriter(tx, writer); err != nil {
					return err
				}
				if action == "finalize" {
					groupID := ""
					if len(run.TaskIDs) > 0 {
						if snap, snapErr := tx.Snapshot(run.TaskIDs[0]); snapErr == nil {
							groupID = board.TaskGroupFrom(snap.Text)
						}
					}
					ev, err := newReviewRunChangedEvent(p.info, "finalized", run.RunID, run.Role, run.BatchID, groupID, run.TaskIDs, 0, scope.origin, scope.eventActor(writer.ClientID), p.server.now())
					if err != nil {
						return err
					}
					if err := p.stageOutboxBatch(tx, []api.Event{ev}); err != nil {
						return err
					}
				}
				return p.stageOperationReceiptTx(tx, scope, operation, payload, outBody)
			})
			return result(http.StatusOK, outBody, err)
		}, func() (outcome, bool) { return outcome{}, false })
	})
	s.reviewEvidenceRoutes(mux)
}
