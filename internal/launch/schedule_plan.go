package launch

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

type StartPlan struct {
	Request  api.NewStartAuthorization `json:"request"`
	Titles   []string                  `json:"titles"`
	Parallel [][]string                `json:"parallel"`
	Digest   string                    `json:"digest"`
}

func (p StartPlan) Text() string {
	req := p.Request
	var out strings.Builder
	fmt.Fprintln(&out, t("handoff.preview"))
	fmt.Fprintf(&out, "%s · %s · %s @ %s · %s · %s · %s/%d\n", req.Scope, req.ExpectedRepository.Remote, req.TargetHost, req.TargetClientID, cmp.Or(req.Agent, t("handoff.by_tier")), cmp.Or(req.Launcher, t("handoff.by_role")), req.PolicyEpoch, req.PolicyRevision)
	for i, c := range req.Cards {
		fmt.Fprintf(&out, "%s · %s · %s · %s · r%d", c.TaskID, p.Titles[i], c.Role, c.IntegrationTarget, c.ExpectedRevision)
		if c.IncomingTaskID != "" {
			fmt.Fprintf(&out, " ← %s", c.IncomingTaskID)
		}
		if c.OutgoingTaskID != "" {
			fmt.Fprintf(&out, " → %s", c.OutgoingTaskID)
		}
		if len(c.Prerequisites) > 0 {
			fmt.Fprintf(&out, " · PREREQUISITES %s", strings.Join(c.Prerequisites, ", "))
		}
		fmt.Fprintln(&out)
	}
	for _, wave := range p.Parallel {
		fmt.Fprintln(&out, t("handoff.wave", strings.Join(wave, ", ")))
	}
	fmt.Fprintf(&out, "--confirm %s", p.Digest)
	return out.String()
}

func schedulePlan(ctx context.Context, s *remote.Session, cfg *config.Config, ids []string, host, agent, launcher string) (StartPlan, error) {
	var plan StartPlan
	req := &plan.Request
	if s.Client.Protocol() < api.FinishProtocolVersion {
		return plan, launchError("handoff.upgrade")
	}
	policy := s.CurrentPolicy()
	req.PolicyEpoch, req.PolicyRevision = policy.Epoch, policy.Revision
	req.Scope, req.Schedule, req.Agent, req.Launcher = board.AuthorizationScopeTaskSet, true, agent, launcher
	if host == "" {
		name, err := remote.HostName(s.Home)
		if err != nil {
			return plan, err
		}
		req.TargetHost, req.TargetClientID = name, s.Client.ClientID()
	} else {
		hosts, err := s.Client.Hosts(ctx)
		if err != nil {
			return plan, err
		}
		for _, h := range hosts.Hosts {
			if h.Name == host && h.Conflict == "" {
				if req.TargetClientID != "" {
					return plan, launchError("host.invalid_host_name", host)
				}
				req.TargetHost, req.TargetClientID = h.Name, h.ClientID
			}
		}
		if req.TargetClientID == "" {
			return plan, launchError("host.invalid_host_name", host)
		}
	}
	selected := map[string]bool{}
	for _, id := range ids {
		canonical, err := board.NormalizeTaskID(id)
		if err != nil {
			return plan, err
		}
		if canonical != id || selected[canonical] {
			return plan, launchError("handoff.plan_invalid", id)
		}
		selected[canonical] = true
	}
	waits := map[string][]string{}
	chains := map[string]string{}
	for _, id := range ids {
		card, err := s.Project.Show(ctx, id)
		if err != nil {
			return plan, err
		}
		v, err := s.Project.TaskHandoff(ctx, id)
		if err != nil {
			return plan, err
		}
		if v.DependencyError != "" || v.Repository == nil || v.Repository.ProjectID != s.Info.ID || v.Repository.Remote == "" || req.ExpectedRepository != nil && *req.ExpectedRepository != *v.Repository || card.State != "todo" && card.State != "backlog" || board.TaskGroupFrom(card.Text) != "" || len(v.Authorizations) > 0 || v.TaskID != card.TaskID || v.State != card.State {
			return plan, launchError("handoff.plan_invalid", id)
		}
		req.ExpectedRepository = v.Repository
		target, err := remote.ResolveTaskIntegrationTarget(card.Text, card.Claim, cfg)
		if err != nil {
			return plan, err
		}
		if v.Freeze != nil {
			target = v.Freeze.IntegrationTarget
		}
		if v.Role != board.HandoffRoleStandalone {
			if v.HeadTaskID == "" || !slices.Contains(v.Members, id) {
				return plan, launchError("handoff.plan_invalid", id)
			}
			chains[id] = v.HeadTaskID
			for _, member := range v.Members {
				if selected[member] {
					continue
				}
				other, err := s.Project.Show(ctx, member)
				if err != nil {
					return plan, err
				}
				if other.State != "working" && other.State != "handed_off" {
					return plan, launchError("handoff.plan_invalid", member)
				}
			}
		}
		c := api.AuthorizedCardBinding{TaskID: card.TaskID, ExpectedRevision: card.Revision, ContractDigest: api.StartContractDigest(card.Text), Role: v.Role, IncomingTaskID: v.IncomingTaskID, OutgoingTaskID: v.OutgoingTaskID, IntegrationTarget: target, Prerequisites: v.Dependencies}
		req.Cards = append(req.Cards, c)
		plan.Titles = append(plan.Titles, board.TitleFrom(card.Text))
		waits[id] = append(slices.Clone(c.Prerequisites), v.IncomingTaskID)
	}
	if len(chains) > 0 && launcher != "" && launcher != "foreground" || len(chains) < len(ids) && (launcher == "foreground" || launcher == "console") {
		return plan, launchError("handoff.plan_invalid", ids[0])
	}
	if len(ids) == 1 && len(chains) == 0 {
		req.Scope = board.AuthorizationScopeSingleCard
	}
	if len(chains) > 0 {
		one := len(chains) == len(ids)
		for id, head := range chains {
			if head != chains[ids[0]] {
				one = false
			}
			if selected[head] && id != head {
				waits[head] = append(waits[head], waits[id][:len(waits[id])-1]...)
			}
		}
		if one {
			req.Scope = board.AuthorizationScopeChain
		}
	}
	for len(selected) > 0 {
		var wave []string
		for _, id := range ids {
			if selected[id] && !slices.ContainsFunc(waits[id], func(dep string) bool { return selected[dep] }) {
				wave = append(wave, id)
			}
		}
		if len(wave) == 0 {
			return plan, launchError("handoff.plan_invalid", ids[0])
		}
		plan.Parallel = append(plan.Parallel, wave)
		for _, id := range wave {
			delete(selected, id)
		}
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return plan, err
	}
	plan.Digest = board.ReviewDigest(data)
	return plan, nil
}

func (p StartPlan) authorize(ctx context.Context, s *remote.Session, confirm, actor, source, decision string) (api.StartAuthorization, error) {
	if confirm == "" || p.Digest != confirm || strings.TrimSpace(actor) == "" || strings.TrimSpace(decision) == "" || source != "user" && source != "leader" {
		return api.StartAuthorization{}, launchError("handoff.confirm")
	}
	req := p.Request
	req.GrantedBy, req.Source, req.DecisionRef = actor, source, decision
	data, err := json.Marshal(req)
	if err != nil {
		return api.StartAuthorization{}, err
	}
	return s.Client.Project(s.Info.ID).CreateStartAuthorization(ctx, board.ReviewDigest(data), req)
}

func previewChain(ctx context.Context, s *remote.Session, cfg *config.Config, task api.Task, agent, launcher string) (StartPreview, error) {
	if launcher != "" && launcher != "foreground" {
		return StartPreview{}, launchError("launch.handoff_start_not_enabled", task.TaskID)
	}
	v, err := s.Project.TaskHandoff(ctx, task.TaskID)
	if err != nil {
		return StartPreview{}, err
	}
	var ids []string
	for _, id := range v.Members {
		card, err := s.Project.Show(ctx, id)
		if err != nil {
			return StartPreview{}, err
		}
		if card.State == "todo" || card.State == "backlog" {
			ids = append(ids, id)
		}
	}
	if !slices.Contains(ids, task.TaskID) {
		return StartPreview{}, launchError("handoff.plan_invalid", task.TaskID)
	}
	p, err := schedulePlan(ctx, s, cfg, ids, "", agent, "foreground")
	if err != nil {
		return StartPreview{}, err
	}
	return StartPreview{TaskID: task.TaskID, State: task.State, Agent: cmp.Or(agent, t("handoff.by_tier")), Launcher: "foreground", Schedule: &p}, nil
}

func ConfirmChain(ctx context.Context, s *remote.Session, preview StartPreview, digest string) (StartResult, error) {
	if preview.Schedule == nil || preview.Schedule.Digest != digest || digest == "" || s == nil {
		return StartResult{}, launchError("handoff.confirm")
	}
	cfg, err := loadEffective()
	if err != nil {
		return StartResult{}, err
	}
	task, err := s.Project.Show(ctx, preview.TaskID)
	if err != nil {
		return StartResult{}, err
	}
	current, err := previewChain(ctx, s, cfg, task, preview.Schedule.Request.Agent, "foreground")
	if err != nil {
		return StartResult{}, err
	}
	if current.Schedule.Digest != digest || current.State != preview.State {
		return StartResult{}, launchError("handoff.confirm")
	}
	notice, err := remote.EnsureWorkerChecked(s.Home)
	if err != nil {
		return StartResult{}, err
	}
	a, err := current.Schedule.authorize(ctx, s, digest, remote.GitSubmitter(ctx), "user", "interactive confirmation "+digest)
	if err != nil {
		return StartResult{}, err
	}
	result := StartResult{TaskID: task.TaskID, Agent: current.Agent, Plan: LaunchPlan{Launcher: current.Launcher}, Authorization: a.ID}
	if notice != "" {
		result.Warnings = []string{notice}
	}
	return result, nil
}
