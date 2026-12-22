package server

import (
	"net/http"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

type ReviewDispositionSubmission struct {
	Disposition      board.ReviewDisposition `json:"disposition"`
	ExpectedRevision uint64                  `json:"expected_revision"`
}

func (s *Server) reviewActionRoutes(mux *routeTable) {
	const base = "/api/v1/projects/{project}/reviews"
	s.projectRoute(mux, "GET "+base+"/plans/{plan}", func(p *project, r *http.Request) outcome {
		var value board.ReviewPlan
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			value, e = rd.ReadReviewPlan(r.PathValue("plan"))
			return e
		})
		return result(http.StatusOK, value, err)
	})
	s.projectRoute(mux, "GET "+base+"/batches/{batch}", func(p *project, r *http.Request) outcome {
		var value board.ReviewBatch
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			value, e = rd.ReadReviewBatch(r.PathValue("batch"))
			return e
		})
		return result(http.StatusOK, value, err)
	})
	s.projectRoute(mux, "GET "+base+"/runs/{run}", func(p *project, r *http.Request) outcome {
		var state api.ReviewRunState
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			value, found, err := rd.LookupReviewRun(r.PathValue("run"))
			if err != nil {
				return err
			}
			if !found {
				return apiError(api.CodeNotFound, "review run does not exist")
			}
			state = api.ReviewRunState{ReviewRun: value}
			compacted, compactionErr := rd.ReviewRunCompacted(value.RunID)
			state.Compacted = compacted
			if compactionErr != nil {
				state.CompactionError = compactionErr.Error()
			}
			return nil
		})
		return result(http.StatusOK, state, err)
	})
	s.projectRoute(mux, "POST "+base+"/actions/{action}", func(p *project, r *http.Request) outcome {
		scope, action, h := scopeOf(r), r.PathValue("action"), holderOf(r)
		switch action {
		case "resolution-facts":
			var request board.ReviewPlanExtension
			if err := decode(r, &request); err != nil {
				return outcome{err: err}
			}
			return p.resolutionFacts(request)
		case "resolve-batch":
			var request api.ReviewResolution
			if err := decode(r, &request); err != nil {
				return outcome{err: err}
			}
			return p.resolveReview(scope, request, h)
		case "extend-plan":
			var request board.ReviewPlanExtension
			if err := decode(r, &request); err != nil {
				return outcome{err: err}
			}
			if request.Batch != nil {
				if err := board.ValidateBatchDeliveryStatsShape(*request.Batch); err != nil {
					return outcome{err: err}
				}
			}
			revision := request.PolicyRevision
			request.PolicyRevision = 0
			var attest board.BatchAttestations
			check := func() error {
				if request.Batch == nil {
					return nil
				}
				created, err := p.planNewBatches([]board.ReviewPlanBatch{*request.Batch})
				if err == nil {
					attest, err = p.checkNewReviewBatches(revision, created)
				}
				return err
			}
			return p.reviewWriteChecked(scope, "review-extend-plan", request, func(rd *board.ReadTx) ([]string, error) {
				plan, err := rd.ReadReviewPlan(request.PlanID)
				if err != nil {
					return nil, err
				}
				return plan.TaskIDs, nil
			}, h, check, func(tx *board.Tx) (any, error) {
				return map[string]string{"plan_id": request.PlanID}, tx.ExtendReviewPlanFull(request, attest)
			})
		case "advance":
			var request board.ReviewBatchAdvance
			if err := decode(r, &request); err != nil {
				return outcome{err: err}
			}
			return p.reviewWrite(scope, "review-advance", request, func(rd *board.ReadTx) ([]string, error) {
				batch, err := rd.ReadReviewBatch(request.BatchID)
				if err != nil {
					return nil, err
				}
				if batch.PlanID == "" {
					return batch.TaskIDs, nil
				}
				plan, err := rd.ReadReviewPlan(batch.PlanID)
				return plan.TaskIDs, err
			}, h, func(tx *board.Tx) (any, error) {
				return map[string]string{"batch_id": request.BatchID}, tx.AdvanceReviewBatchFull(request)
			})
		case "assign":
			var request board.ReviewAssignment
			if err := decode(r, &request); err != nil {
				return outcome{err: err}
			}
			return p.reviewWrite(scope, "review-assign", request, p.runTasks(request.RunID), h, func(tx *board.Tx) (any, error) {
				return map[string]string{"run_id": request.RunID}, tx.AssignReviewFindings(request)
			})
		case "disposition":
			var request ReviewDispositionSubmission
			if err := decode(r, &request); err != nil {
				return outcome{err: err}
			}
			if err := request.Disposition.RejectRetiredFields(); err != nil {
				return outcome{err: apiError(api.CodeInvalidRequest, err.Error())}
			}
			return p.reviewWrite(scope, "review-disposition", request, func(*board.ReadTx) ([]string, error) { return []string{request.Disposition.TaskID}, nil }, h, func(tx *board.Tx) (any, error) {
				return map[string]string{"record_id": request.Disposition.RecordID}, tx.SubmitReviewDispositionFull(request.Disposition, request.ExpectedRevision)
			})
		case "interpret":
			var request board.ReviewInterpretation
			if err := decode(r, &request); err != nil {
				return outcome{err: err}
			}
			return p.reviewWrite(scope, "review-interpret", request, p.runTasks(request.RunID), h, func(tx *board.Tx) (any, error) {
				return map[string]string{"run_id": request.RunID}, tx.InterpretReviewFull(request)
			})
		case "abandon":
			var request board.ReviewAbandonRequest
			if err := decode(r, &request); err != nil {
				return outcome{err: err}
			}
			return p.reviewWrite(scope, "review-abandon", request, p.runTasks(request.RunID), h, func(tx *board.Tx) (any, error) {
				return map[string]string{"run_id": request.RunID}, tx.AbandonReviewRunFull(request)
			})
		case "map-legacy":
			var request board.LegacyFindingMap
			if err := decode(r, &request); err != nil {
				return outcome{err: err}
			}
			return p.reviewWrite(scope, "review-map-legacy", request, p.runTasks(request.RunID), h, func(tx *board.Tx) (any, error) {
				return map[string]string{"run_id": request.RunID}, tx.MapLegacyReview(request)
			})
		default:
			return outcome{err: apiError(api.CodeInvalidRequest, "unsupported review action")}
		}
	})
}

func (p *project) runTasks(run string) func(*board.ReadTx) ([]string, error) {
	return func(r *board.ReadTx) ([]string, error) { value, err := r.ReadReviewRun(run); return value.TaskIDs, err }
}
