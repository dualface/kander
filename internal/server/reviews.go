package server

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

// The review routes carry the evidence commands of the v1 review gate. The
// client runs every Git check against its own repository and sends the facts;
// the server revalidates structure and bindings with the board package, as
// the v1 board layer does, and never runs Git.

// ReviewClose is POST .../reviews/close: the closure request and the Git
// evidence the client verified.
type ReviewClose struct {
	Request  board.ReviewCloseRequest `json:"request"`
	Evidence board.ReviewGitEvidence  `json:"evidence"`
}

// requireHolders checks direct credential authority for each claimed card.
// reviewWrite handles version-bound joint publication confirmations separately.
func (p *project) requireHolders(tasks []string, h holder) error {
	for _, id := range tasks {
		s, err := board.ReadSnapshot(p.board, id)
		if err != nil {
			return err
		}
		if claimedState(s.Entry.State) {
			if _, err := p.requireHolder(s.Entry.TaskID, h); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *project) reviewWrite(scope receiptScope, operation string, request any, tasks func() ([]string, error), h holder, apply func(board.TransactionExtension) (any, error)) outcome {
	return p.reviewWriteChecked(scope, operation, request, tasks, h, nil, apply)
}

// reviewWriteChecked is reviewWrite with a check that runs under the project
// lock before the write would run (see idempotentChecked): a refusal writes
// nothing, not even a receipt.
func (p *project) reviewWriteChecked(scope receiptScope, operation string, request any, tasks func() ([]string, error), h holder, check func() error, apply func(board.TransactionExtension) (any, error)) outcome {
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	return p.reviewWriteCheckedLocked(scope, operation, request, tasks, h, check, apply)
}

// The caller holds the project lock across any read preceding admission.
func (p *project) reviewWriteCheckedLocked(scope receiptScope, operation string, request any, tasks func() ([]string, error), h holder, check func() error, apply func(board.TransactionExtension) (any, error)) outcome {
	coordinatorGroup := ""
	run := func() outcome {
		if err := h.coordinatorConflict(); err != nil {
			return outcome{err: err}
		}
		if h.publication != "" {
			existing, err := p.readPublication(h.publication)
			if err != nil {
				return outcome{err: err}
			}
			if publicationIsPublished(&existing) {
				value, err := p.publicationBinding(h.publication, operation, request, nil)
				if err != nil {
					return outcome{err: err}
				}
				return outcome{status: http.StatusOK, body: value.Result}
			}
		}
		ids, err := tasks()
		if err != nil {
			return outcome{err: err}
		}
		authorityIDs := make([]string, 0, len(ids))
		for _, id := range ids {
			snapshot, err := board.ReadSnapshot(p.board, id)
			if err != nil {
				return outcome{err: err}
			}
			if claimedState(snapshot.Entry.State) {
				authorityIDs = append(authorityIDs, id)
			}
		}
		var publication *api.Publication
		if h.publication != "" {
			value, err := p.publicationBinding(h.publication, operation, request, authorityIDs)
			if err != nil {
				return outcome{err: err}
			}
			if publicationIsPublished(&value) {
				return outcome{status: http.StatusOK, body: value.Result}
			}
			publication = &value
		} else if h.basis != nil {
			group, err := p.coordinatorAuthority(operation, authorityIDs, h, func(id string) (board.Snapshot, error) { return board.ReadSnapshot(p.board, id) }, func(task, id string) (board.Dispatch, error) { return board.ReadDispatch(p.board, task, id) })
			if err != nil {
				return outcome{err: err}
			}
			coordinatorGroup = group
		} else {
			if err := p.requireHolders(authorityIDs, h); err != nil {
				return outcome{err: err}
			}
			if len(authorityIDs) > 1 {
				return outcome{err: apiError(api.CodeEvidenceIncomplete, "joint review needs each holder's version-bound publication confirmation")}
			}
		}

		meta := p.preloadReviewEventMeta(operation, request)
		extension := board.TransactionExtension{Groups: []string{serviceGroup}, Published: p.indexPublication, Checkpoint: p.server.publicationFault, Tasks: ids, Before: func(tx *board.Transaction) error {
			if publication != nil {
				return p.validatePublication(tx, *publication)
			}
			if h.basis != nil {
				_, err := p.coordinatorAuthority(operation, authorityIDs, h, tx.Snapshot, nil)
				return err
			}
			for _, id := range authorityIDs {
				snapshot, err := tx.Snapshot(id)
				if err != nil {
					return err
				}
				if claimedState(snapshot.Entry.State) {
					if _, err := p.requireHolder(id, h); err != nil {
						return err
					}
				}
			}
			return nil
		}}
		extension.After = func(tx *board.Transaction) error {
			if publication != nil {
				if err := p.validatePublication(tx, *publication); err != nil {
					return err
				}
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
					if _, err := p.requireHolder(id, h); err != nil {
						return err
					}
				}
			}
			var raw []byte
			hasResult := false
			if scopeOk {
				body := tx.OperationResult()
				if body == nil {
					body = reviewStaticResult(request)
				}
				if body != nil {
					var err error
					raw, err = json.Marshal(body)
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
				if err := stageJSON(tx, publicationName(publication.ID), publication); err != nil {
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
			return p.stageOperationReceipt(tx, scope, operation, request, json.RawMessage(raw))
		}
		body, err := apply(extension)
		if err != nil {
			return outcome{err: err}
		}
		if h.basis != nil {
			p.log().Info("review write by group coordinator", "operation", operation, "group", coordinatorGroup, "generation", h.generation, "tasks", authorityIDs)
		}
		return outcome{status: http.StatusOK, body: body}
	}
	// Review publications are content-addressed by the board (plan and batch
	// IDs, view hashes); a replay of an applied one is refused by the board as
	// a duplicate, so the receipt is the only replay path.
	return p.idempotentChecked(scope, operation, request, check, run, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) batchTasks(id string) func() ([]string, error) {
	return func() ([]string, error) {
		b, err := board.ReadReviewBatch(p.board, id)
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
		// The policy revision is checked, never part of the request identity.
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
			func() ([]string, error) { return plan.TaskIDs, nil }, holderOf(r), check,
			func(extension board.TransactionExtension) (any, error) {
				return map[string]string{"plan_id": plan.PlanID}, board.CreateReviewPlanWithTransaction(p.board, plan, attest, extension)
			})
	})
	s.projectRoute(mux, "POST "+base+"/batches/{batch}/aggregate", func(p *project, r *http.Request) outcome {
		id := r.PathValue("batch")
		return p.reviewWrite(scopeOf(r), "review-aggregate:"+id, id, p.batchTasks(id), holderOf(r),
			func(extension board.TransactionExtension) (any, error) {
				return board.PublishReviewDispositionWithTransaction(p.board, id, extension)
			})
	})
	s.projectRoute(mux, "GET "+base+"/batches/{batch}/view", func(p *project, r *http.Request) outcome {
		v, err := board.ReadReviewBatchView(p.board, r.PathValue("batch"))
		return result(http.StatusOK, v, err)
	})
	s.projectRoute(mux, "POST "+base+"/close", func(p *project, r *http.Request) outcome {
		var req ReviewClose
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		req.Evidence.CWD = "project:" + p.info.ID
		return p.reviewWrite(scopeOf(r), "review-close:"+req.Request.BatchID, req, p.batchTasks(req.Request.BatchID), holderOf(r),
			func(extension board.TransactionExtension) (any, error) {
				return board.CloseReviewBatchWithTransaction(p.board, req.Request, req.Evidence, extension)
			})
	})
	s.projectRoute(mux, "GET "+base+"/progress/{task}", func(p *project, r *http.Request) outcome {
		progress, err := board.ReviewTaskProgress(p.board, r.PathValue("task"))
		if err != nil {
			// The progress body explains what the gate still needs; keep it.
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
