package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

type ReviewClose struct {
	Request  board.ReviewCloseRequest `json:"request"`
	Evidence board.ReviewGitEvidence  `json:"evidence"`
}

func (p *project) requireHoldersTx(r *board.ReadTx, tasks []string, h holder) error {
	for _, id := range tasks {
		s, err := r.Snapshot(id)
		if err != nil {
			return err
		}
		if claimedState(s.Entry.State) {
			if _, err := p.requireHolderTx(r, s.Entry.TaskID, h); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *project) reviewWrite(scope receiptScope, operation string, request any, tasks func(*board.ReadTx) ([]string, error), h holder, apply func(*board.Tx) (any, error)) outcome {
	return p.reviewWriteChecked(scope, operation, request, tasks, h, nil, apply)
}

func (p *project) reviewWriteChecked(scope receiptScope, operation string, request any, tasks func(*board.ReadTx) ([]string, error), h holder, check func() error, apply func(*board.Tx) (any, error)) outcome {
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	return p.reviewWriteCheckedLocked(scope, operation, request, tasks, h, check, apply)
}

func (p *project) reviewWriteCheckedLocked(scope receiptScope, operation string, request any, tasks func(*board.ReadTx) ([]string, error), h holder, check func() error, apply func(*board.Tx) (any, error)) outcome {
	run := func() outcome {
		if err := h.coordinatorConflict(); err != nil {
			return outcome{err: err}
		}
		var body any
		var coordinatorGroup string
		var authorityIDs []string
		var replayedResult json.RawMessage
		replayedPublished := false
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			if h.publication != "" {
				existing, err := p.readPublicationTx(&tx.ReadTx, h.publication)
				if err != nil {
					return err
				}
				if publicationIsPublished(&existing) {
					value, err := p.publicationBindingTx(&tx.ReadTx, h.publication, operation, request, nil)
					if err != nil {
						return err
					}
					replayedResult = value.Result
					replayedPublished = true
					return nil
				}
			}
			ids, err := tasks(&tx.ReadTx)
			if err != nil {
				return err
			}
			authorityIDs = make([]string, 0, len(ids))
			for _, id := range ids {
				snapshot, err := tx.Snapshot(id)
				if err != nil {
					return err
				}
				if claimedState(snapshot.Entry.State) {
					authorityIDs = append(authorityIDs, id)
				}
			}
			var publication *api.Publication
			if h.publication != "" {
				value, err := p.publicationBindingTx(&tx.ReadTx, h.publication, operation, request, authorityIDs)
				if err != nil {
					return err
				}
				if publicationIsPublished(&value) {
					replayedResult = value.Result
					replayedPublished = true
					return nil
				}
				publication = &value
				if err := p.validatePublication(tx, *publication); err != nil {
					return err
				}
			} else if h.basis != nil {
				group, err := p.coordinatorAuthority(&tx.ReadTx, operation, authorityIDs, h, tx.Snapshot, tx.ReadDispatchFull)
				if err != nil {
					return err
				}
				coordinatorGroup = group
			} else {
				if err := p.requireHoldersTx(&tx.ReadTx, authorityIDs, h); err != nil {
					return err
				}
				if len(authorityIDs) > 1 {
					return apiError(api.CodeEvidenceIncomplete, "joint review needs each holder's version-bound publication confirmation")
				}
			}
			meta := p.preloadReviewEventMetaTx(&tx.ReadTx, operation, request)
			body, err = apply(tx)
			if err != nil {
				return err
			}
			scopeOk := true
			for _, id := range tx.ChangedTaskIDs() {
				snapshot, err := tx.Snapshot(id)
				if err != nil {
					return err
				}
				if publication != nil && claimedState(snapshot.Entry.State) {
					confirmed := slices.ContainsFunc(publication.Members, func(member api.PublicationMember) bool {
						return member.TaskID == id
					})
					if !confirmed {
						scopeOk = false
						break
					}
				} else if h.basis != nil && claimedState(snapshot.Entry.State) {
					if !slices.ContainsFunc(h.basis.members, func(member api.PublicationMember) bool { return member.TaskID == id }) {
						return apiError(api.CodeEvidenceIncomplete, "producer writes a card outside the declared coordinator basis")
					}
				} else if claimedState(snapshot.Entry.State) {
					if _, err := p.requireHolderTx(&tx.ReadTx, id, h); err != nil {
						return err
					}
				}
			}
			var raw []byte
			hasResult := false
			if scopeOk {
				resBody := body
				if resBody == nil {
					resBody = reviewStaticResult(request)
				}
				if resBody != nil {
					raw, err = json.Marshal(resBody)
					if err != nil {
						return err
					}
					hasResult = len(raw) > 0
				} else if publication == nil {
					return apiError(api.CodeInternal, "review producer omitted its transaction result")
				}
			}
			if publication != nil {
				status, err := p.commitPublication(publication, true, scopeOk, hasResult)
				if err != nil {
					return err
				}
				publication.Status, publication.PublishedAt, publication.Result = status, p.server.now(), raw
				if err := p.putServiceJSON(tx, publicationName(publication.ID), publication); err != nil {
					return err
				}
			}
			if ev, emit, err := p.buildReviewTransactionEvent(tx, scope, operation, request, meta, h, coordinatorGroup, ids); err != nil {
				return err
			} else if emit {
				if err := p.stageOutboxBatch(tx, []api.Event{ev}); err != nil {
					return err
				}
			}
			return p.stageOperationReceiptTx(tx, scope, operation, request, json.RawMessage(raw))
		})
		if err != nil {
			return outcome{err: err}
		}
		if replayedPublished {
			return outcome{status: http.StatusOK, body: replayedResult}
		}
		if h.basis != nil {
			p.log().Info("review write by group coordinator", "operation", operation, "group", coordinatorGroup, "generation", h.generation, "tasks", authorityIDs)
		}
		return outcome{status: http.StatusOK, body: body}
	}
	return p.idempotentChecked(scope, operation, request, check, run, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) batchTasks(id string) func(*board.ReadTx) ([]string, error) {
	return func(r *board.ReadTx) ([]string, error) {
		b, err := r.ReadReviewBatch(id)
		return b.TaskIDs, err
	}
}

func (s *Server) reviewRoutes(mux *routeTable) {
	const base = "/api/v1/projects/{project}/reviews"
	s.projectRoute(mux, "POST "+base+"/plan", func(p *project, r *http.Request) outcome {
		var plan board.ReviewPlan
		if err := decode(r, &plan); err != nil {
			return outcome{err: err}
		}
		if err := board.ValidatePlanDeliveryStats(plan); err != nil {
			return outcome{err: err}
		}
		plan.CWD = "project:" + p.info.ID
		revision := plan.PolicyRevision
		plan.PolicyRevision = 0
		var attest board.BatchAttestations
		check := func() error {
			created, err := p.planNewBatches(plan.Batches)
			if err == nil {
				attest, err = p.checkNewReviewBatches(revision, created)
			}
			return err
		}
		return p.reviewWriteChecked(scopeOf(r), "review-plan", plan,
			func(*board.ReadTx) ([]string, error) { return plan.TaskIDs, nil }, holderOf(r), check,
			func(tx *board.Tx) (any, error) {
				return map[string]string{"plan_id": plan.PlanID}, tx.CreateReviewPlanFull(plan, attest)
			})
	})
	s.projectRoute(mux, "POST "+base+"/batches/{batch}/aggregate", func(p *project, r *http.Request) outcome {
		id := r.PathValue("batch")
		return p.reviewWrite(scopeOf(r), "review-aggregate:"+id, id, p.batchTasks(id), holderOf(r),
			func(tx *board.Tx) (any, error) {
				return tx.PublishReviewDisposition(id)
			})
	})
	s.projectRoute(mux, "GET "+base+"/batches/{batch}/view", func(p *project, r *http.Request) outcome {
		var v board.ReviewBatchView
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			v, e = rd.ReadReviewBatchView(r.PathValue("batch"))
			return e
		})
		return result(http.StatusOK, v, err)
	})
	s.projectRoute(mux, "POST "+base+"/close", func(p *project, r *http.Request) outcome {
		var req ReviewClose
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		req.Evidence.CWD = "project:" + p.info.ID
		return p.reviewWrite(scopeOf(r), "review-close:"+req.Request.BatchID, req, p.batchTasks(req.Request.BatchID), holderOf(r),
			func(tx *board.Tx) (any, error) {
				return tx.CloseReviewBatchFull(req.Request, req.Evidence)
			})
	})
	s.projectRoute(mux, "GET "+base+"/progress/{task}", func(p *project, r *http.Request) outcome {
		var progress board.ReviewProgress
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			progress, e = rd.ReviewTaskProgress(r.PathValue("task"))
			return e
		})
		if err != nil {
			e := asAPIError(err)
			return outcome{status: e.Status, body: map[string]any{"code": e.Code, "message": e.Message, "board_code": e.BoardCode, "progress": progress}}
		}
		return outcome{status: http.StatusOK, body: progress}
	})
}

func reviewStaticResult(request any) any {
	switch value := request.(type) {
	case board.ReviewPlan:
		return map[string]string{"plan_id": value.PlanID}
	case board.ReviewPlanExtension:
		return map[string]string{"plan_id": value.PlanID}
	case board.ReviewBatchAdvance:
		return map[string]string{"batch_id": value.BatchID}
	case board.ReviewAssignment:
		return map[string]string{"run_id": value.RunID}
	case ReviewDispositionSubmission:
		return map[string]string{"record_id": value.Disposition.RecordID}
	case board.ReviewInterpretation:
		return map[string]string{"run_id": value.RunID}
	case board.LegacyFindingMap:
		return map[string]string{"run_id": value.RunID}
	case board.ReviewAbandonRequest:
		return map[string]string{"run_id": value.RunID}
	}
	return nil
}
