package server

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func (s *Server) evidenceCleanupRoutes(mux *routeTable) {
	s.projectRoute(mux, "GET /api/v1/projects/{project}/tasks/{task}/evidence-cleanup", func(p *project, r *http.Request) outcome {
		value, err := p.taskEvidenceCleanup(r.Context(), r.PathValue("task"))
		return result(http.StatusOK, value, err)
	})
	s.projectRoute(mux, "GET /api/v1/projects/{project}/groups/{group}/evidence-cleanup", func(p *project, r *http.Request) outcome {
		group := r.PathValue("group")
		if !board.ValidTaskGroup(group) {
			return outcome{err: apiError(api.CodeInvalidRequest, "invalid task group identity")}
		}
		value, err := p.groupEvidenceCleanup(r.Context(), group)
		return result(http.StatusOK, value, err)
	})
}

func (p *project) taskEvidenceCleanup(ctx context.Context, task string) (api.EvidenceCleanup, error) {
	id, err := board.NormalizeTaskID(task)
	if err != nil {
		return api.EvidenceCleanup{}, err
	}
	var out api.EvidenceCleanup
	err = p.readTx(ctx, func(r *board.ReadTx) error {
		s, err := r.Snapshot(id)
		if err != nil {
			return err
		}
		if group := board.TaskGroupFrom(s.Text); group != "" {
			out, err = p.groupEvidenceCleanupTx(r, group)
			return err
		}
		if f, frozen, err := r.GetHandoffFreeze(id); err != nil {
			return err
		} else if frozen {
			_, receipt, err := r.HandoffOutcome(f)
			if err != nil || receipt == nil {
				return err
			}
			finish, err := r.HandoffFinish(f.TailTaskID)
			if err != nil {
				return err
			}
			if finish == nil || finish.State != "cleaning" && finish.State != "complete" {
				out.AwaitingDismissal = true
				return nil
			}
			if finish.Worktree != "removed" || finish.Branch != "removed" {
				return nil
			}
			generations := map[string]uint64{f.TailTaskID: receipt.Generation}
			for _, d := range finish.Dismissals {
				if !d.Safe() || d.Generation == 0 || !slices.Contains(f.ChainMembers, d.TaskID) {
					return tailRefusal()
				}
				generations[d.TaskID] = d.Generation
			}
			if len(generations) != len(f.ChainMembers) {
				return tailRefusal()
			}
			sources, err := p.integrationSourcesTx(r, func(request api.IntegrationRequest) bool {
				return request.ExecutionID == receipt.Confirmation.Integration && request.ActorExecutionID == receipt.ExecutionID && request.Commit == receipt.Confirmation.Head
			})
			if err != nil {
				return err
			}
			out = api.EvidenceCleanup{Ready: true, HandoffGenerations: generations, Sources: sources}
			return nil
		}
		if s.Entry.State != "done" && s.Entry.State != "archived" && s.Entry.State != "trash" {
			return nil
		}
		sources, err := p.integrationSourcesTx(r, func(request api.IntegrationRequest) bool {
			return request.GroupID == "" && len(request.Members) == 1 && request.Members[0].TaskID == id
		})
		if err != nil {
			return err
		}
		scope := api.EvidenceCleanup{Ready: true, Sources: sources}
		if s.Entry.State == "done" {
			scope.Tasks = []string{id}
		} else {
			scope.Terminated = []string{id}
		}
		out = scope
		return nil
	})
	return out, err
}

func (p *project) groupEvidenceCleanup(ctx context.Context, group string) (api.EvidenceCleanup, error) {
	var out api.EvidenceCleanup
	err := p.readTx(ctx, func(r *board.ReadTx) error {
		var e error
		out, e = p.groupEvidenceCleanupTx(r, group)
		return e
	})
	return out, err
}

func (p *project) groupEvidenceCleanupTx(r *board.ReadTx, group string) (api.EvidenceCleanup, error) {
	settlement, err := r.GroupEvidenceSettlement(group)
	if err != nil || !settlement.Settled {
		return api.EvidenceCleanup{}, err
	}
	sources, err := p.integrationSourcesTx(r, func(request api.IntegrationRequest) bool { return request.GroupID == group })
	if err != nil {
		return api.EvidenceCleanup{}, err
	}
	return api.EvidenceCleanup{Ready: true, Tasks: settlement.Done, Terminated: settlement.Terminated, Sources: sources}, nil
}

func (p *project) integrationSourcesTx(r *board.ReadTx, match func(api.IntegrationRequest) bool) ([]api.EvidenceSource, error) {
	docs, err := r.ListGroupDocuments(serviceGroup, "integrations/")
	if err != nil {
		return nil, err
	}
	slices.Sort(docs)
	var sources []api.EvidenceSource
	for _, doc := range docs {
		rest, ok := strings.CutPrefix(doc, "integrations/")
		if !ok {
			continue
		}
		parts := strings.Split(rest, "/")
		if len(parts) != 3 || parts[1] != "executions" {
			continue
		}
		target := parts[0]
		if !strings.HasPrefix(target, "i-") || !api.ValidIdentity(target) {
			continue
		}
		execution, ok := strings.CutSuffix(parts[2], ".json")
		if !ok || !api.ValidIdentity(execution) {
			continue
		}
		var value api.Integration
		found, err := p.readServiceJSON(r, doc, &value)
		if err != nil {
			return nil, err
		}
		if !found || value.Request.ExecutionID != execution || !api.CommitSHA(value.Request.Commit) || !match(value.Request) {
			continue
		}
		sources = append(sources, api.EvidenceSource{ExecutionID: execution, Commit: value.Request.Commit})
	}
	return sources, nil
}
