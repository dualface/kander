package server

import (
	"context"
	"net/http"
	"strconv"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/statemachine/serverintegration"
	"github.com/dualface/kander/v2/internal/workflow"
)

func taskIntegrationName(task string, generation uint64) string {
	return "task-integrations/" + task + "/" + strconv.FormatUint(generation, 10) + ".json"
}

func (p *project) completionNotApplicableTx(r *board.ReadTx, task string, progress board.ReviewProgress) (bool, error) {
	empty, err := p.projectIntegration(api.Integration{}, false, nil)
	if err != nil {
		return false, err
	}
	event := serverintegration.Completion{
		Closed: progress.Status == "closed", PlanNA: progress.PlanTarget == "N/A",
		EmptyRange: progress.EmptyRange, NoDelivery: true,
	}
	if !empty.accepts(event) {
		return false, nil
	}
	delivered, err := p.hasPublishedDeliveryTx(r, task)
	if err != nil {
		return false, err
	}
	event.NoDelivery = !delivered
	return empty.accepts(event), nil
}

func (p *project) taskIntegration(task string) (api.Integration, error) {
	id, err := board.NormalizeTaskID(task)
	if err != nil {
		return api.Integration{}, err
	}
	var out api.Integration
	err = p.readTx(context.Background(), func(r *board.ReadTx) error {
		var err error
		out, err = p.taskIntegrationTx(r, id)
		return err
	})
	return out, err
}

func (p *project) taskIntegrationTx(r *board.ReadTx, id string) (api.Integration, error) {
	claim, found, err := p.readClaimTx(r, id)
	if err != nil {
		return api.Integration{}, err
	}
	if !found {
		return api.Integration{}, apiError(api.CodeNotFound, "task has no execution integration")
	}
	value, found, err := p.readMemberReceiptTx(r, id, claim.Generation)
	if err != nil {
		return api.Integration{}, err
	}
	if !found {
		if freeze, frozen, err := r.GetHandoffFreeze(id); err != nil {
			return api.Integration{}, err
		} else if frozen {
			outcome, receipt, err := r.HandoffOutcome(freeze)
			if err != nil {
				return api.Integration{}, err
			}
			if outcome != "no_delivery" || freeze.TailTaskID != id || receipt.Generation != claim.Generation || receipt.ExecutionID != claim.ExecutionID {
				return api.Integration{}, apiError(api.CodeNotFound, "no confirmed tail integration")
			}
			return api.Integration{Phase: "not-applicable", Request: api.IntegrationRequest{Purpose: "deliver", Commit: receipt.Confirmation.Head, TargetRef: "refs/heads/" + receipt.Review.Target, ActorExecutionID: receipt.ExecutionID, Members: []api.IntegrationMember{{TaskID: id, Generation: claim.Generation}}}}, nil
		}
		if progress, reviewErr := r.IntegrationReview(id); reviewErr == nil {
			if ok, err := p.completionNotApplicableTx(r, id, progress); err == nil && ok {
				return api.Integration{Phase: "not-applicable", Request: api.IntegrationRequest{Purpose: "deliver", Commit: "N/A", Members: []api.IntegrationMember{{TaskID: id, Generation: claim.Generation}}}}, nil
			}
		}
		return api.Integration{}, apiError(api.CodeNotFound, "task generation has no published final integration")
	}
	return value, nil
}

func hasReceiptMember(members []api.IntegrationMember, task string, generation uint64) bool {
	for _, m := range members {
		if workflow.CompletionAllows(completionevidence.ReceiptMember{
			Task: m.TaskID == task, Generation: m.Generation == generation, Commit: m.DeliveryCommit != "",
		}) {
			return true
		}
	}
	return false
}

func (p *project) completionIntegration(tx *board.Tx, task string, generation uint64) (api.Integration, error) {
	progress, err := tx.IntegrationReview(task)
	if err != nil {
		return api.Integration{}, err
	}
	if progress.Status == "closed" && !progress.EmptyRange && api.CommitSHA(progress.PlanTarget) {
		f, ok, err := tx.GetHandoffFreeze(task)
		if err != nil {
			return api.Integration{}, err
		}
		if ok && f.Role == board.HandoffRoleTail && progress.PlanTarget == f.HeadBaseCommit {
			h, err := tx.CumulativeReview(f)
			if err != nil {
				return api.Integration{}, err
			}
			progress.EmptyRange = h.Unchanged(progress.PlanTarget)
		}
	}
	notApplicable, err := p.completionNotApplicableTx(&tx.ReadTx, task, progress)
	if err != nil {
		return api.Integration{}, err
	}
	if notApplicable {
		return api.Integration{Phase: "not-applicable"}, nil
	}
	value, found, err := p.readMemberReceiptTx(&tx.ReadTx, task, generation)
	if err == nil && !found {
		err = apiError(api.CodeNotFound, "task generation has no published final integration")
	}
	if err != nil {
		return value, err
	}
	k, err := p.projectIntegration(value, true, nil)
	if err != nil {
		return value, err
	}
	member := hasReceiptMember(value.Request.Members, task, generation)
	event := serverintegration.Completion{
		Closed: progress.Status == "closed", Member: member, PlanIsCommit: progress.PlanTarget == value.Request.Commit,
	}
	if !k.accepts(event) {
		receipt := k.accepts(serverintegration.Completion{Closed: true, Member: true, PlanIsCommit: true})
		switch {
		case !receipt:
			return value, apiError(api.CodeEvidenceIncomplete, "task needs a published final integration receipt")
		case !member:
			return value, apiError(api.CodeLeaseInvalid, "integration belongs to another task execution")
		}
		return value, apiError(api.CodeEvidenceIncomplete, "integration no longer matches the closed review target")
	}
	return value, nil
}

func (p *project) wrapUpIntegration(tx *board.Tx, task string, generation uint64, g board.DispatchIntegration) error {
	notRequired := workflow.CompletionAllows(completionevidence.LocalWrap{Local: p.info.Remote == "", Identity: g.IntegrationID != ""})
	if !workflow.CompletionAllows(completionevidence.WrapIdentity{
		Local:      notRequired,
		Identity:   g.IntegrationID != "",
		Execution:  g.IntegrationExecution != "",
		Generation: g.IntegrationGeneration != 0,
	}) {
		return apiError(api.CodeEvidenceIncomplete, "distributed wrap-up requires the published integration identity")
	}
	var value api.Integration
	var k *integrationKernel
	var err error
	if notRequired {
		k, err = p.projectIntegration(api.Integration{}, false, nil)
	} else if value, err = p.integrationExecutionTx(&tx.ReadTx, g.IntegrationID, g.IntegrationExecution); err == nil {
		k, err = p.projectIntegration(value, true, nil)
	}
	if err != nil {
		return err
	}
	member := hasReceiptMember(value.Request.Members, task, generation)
	event := serverintegration.WrapUp{
		NotRequired: notRequired, IdGiven: g.IntegrationID != "" && g.IntegrationExecution != "", IdMatch: value.ID == api.IntegrationID(g.TargetRef), Igen: k.generation(g.IntegrationGeneration, value.Generation),
		SrcMatch: value.Request.Commit == g.SourceCommit, TgtMatch: value.ObservedTarget == g.TargetCommit, CwdMatch: g.CWD == "project:"+p.info.ID, Member: member,
	}
	probe := event
	probe.Member, probe.Closed, probe.PlanIsSrc, probe.ReviewIsSrc = true, true, true, true
	matches := k.accepts(probe)
	if workflow.CompletionAllows(completionevidence.ReadWrapReview{Matches: matches, Member: member, Local: notRequired}) {
		progress, err := tx.IntegrationReview(task)
		if err != nil {
			return err
		}
		event.Closed, event.PlanIsSrc, event.ReviewIsSrc = progress.Status == "closed", progress.PlanTarget == g.SourceCommit, g.ReviewTarget == g.SourceCommit
	}
	if k.accepts(event) {
		return nil
	}
	switch {
	case !matches:
		return apiError(api.CodeEvidenceIncomplete, "wrap-up does not match the published final integration")
	case !member:
		return apiError(api.CodeLeaseInvalid, "wrap-up integration belongs to another execution")
	}
	return apiError(api.CodeEvidenceIncomplete, "wrap-up integration no longer matches the final review target")
}

func (s *Server) taskIntegrationRoutes(mux *routeTable) {
	s.projectRoute(mux, "GET /api/v1/projects/{project}/tasks/{task}/integration", func(p *project, r *http.Request) outcome {
		value, err := p.taskIntegration(r.PathValue("task"))
		return result(http.StatusOK, value, err)
	})
}
