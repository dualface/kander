package server

import (
	"net/http"
	"strconv"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/issue"
)

func (s *Server) issueRoutes(mux *routeTable) {
	const base = "/api/v1/projects/{project}/issues"
	s.projectRoute(mux, "GET "+base+"/index", func(p *project, r *http.Request) outcome {
		index, err := issue.LoadIndex(p.board)
		if err != nil {
			return outcome{err: err}
		}
		for key, card := range index {
			if card.WorkReady {
				query := api.IssueResultQuery{SourceKey: key, TaskID: card.TaskID}
				repository, number, work, err := p.issueResultInputs(query)
				if err != nil {
					return outcome{err: err}
				}
				value, err := p.readIssueResult(r.Context(), query, repository, number)
				if err != nil {
					return outcome{err: err}
				}
				card.ResultPending = !value.Store.HasPublishedEvidence(work.EvidenceVersion)
			}
			card.Path = "kander-server:" + p.info.Name + "/" + card.TaskID
			index[key] = card
		}
		return outcome{status: http.StatusOK, body: index}
	})
	s.projectRoute(mux, "POST "+base+"/import", func(p *project, r *http.Request) outcome {
		var request api.IssueImport
		if err := decode(r, &request); err != nil {
			return outcome{err: err}
		}
		submitter, err := attribution(r, request.Submitter)
		if err != nil {
			return outcome{err: err}
		}
		record, err := issue.UnmarshalImportSnapshot(request.Snapshot)
		if err != nil {
			return outcome{err: apiError(api.CodeInvalidRequest, err.Error())}
		}
		if err := p.lockBoard(); err != nil {
			return outcome{err: err}
		}
		defer p.unlockBoard()
		peer, _ := strconv.Atoi(r.Header.Get(api.HeaderProtocol))
		var assessment *board.Assessment
		if peer >= api.AssessmentProtocolVersion {
			assessment = &board.Assessment{Difficulty: request.Difficulty, Risk: request.Risk, Scale: request.Scale, Present: true}
		} else if request.Difficulty != "" || request.Risk != "" || request.Scale != "" {
			return outcome{err: apiError(api.CodeProtocolIncompatible, "assessment fields require protocol "+strconv.Itoa(api.AssessmentProtocolVersion))}
		}
		scope := scopeOf(r)
		run := func() outcome {
			imported, err := issue.PublishImport(p.board, record, issue.ImportOptions{
				Type: request.Type, Language: request.Language, Large: request.Large, Submitter: submitter, Assessment: assessment,
			}, board.TransactionExtension{
				Groups: []string{serviceGroup}, Published: p.indexPublication, Checkpoint: p.server.publicationFault,
				After: func(tx *board.Transaction) error {
					changed := tx.ChangedTaskIDs()
					if len(changed) == 0 {
						return nil
					}
					snap, err := tx.StagedSnapshot(changed[0])
					if err != nil {
						return err
					}
					ev, err := newTaskCreatedEvent(p.info, snap, record.SourceKey, scope.origin, scope.eventActor(submitter), p.server.now())
					if err != nil {
						return err
					}
					return p.stageOutboxBatch(tx, []api.Event{ev})
				},
			})
			if err != nil {
				return outcome{err: err}
			}
			imported.Path = "kander-server:" + p.info.Name + "/" + imported.TaskID
			return outcome{status: http.StatusOK, body: imported}
		}
		// The importer rechecks source-key uniqueness inside its exclusive board
		// transaction, including after a crash before the HTTP receipt was saved.
		return p.idempotent(scope, "issue-import", request, run, func() (outcome, bool) { return outcome{}, false })
	})
}
