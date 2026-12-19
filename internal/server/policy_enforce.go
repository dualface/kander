package server

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

func (p *project) requireCurrentPolicy(revision uint64) error {
	return p.decideRequireCurrentPolicy(p.policyView(), revision)
}

func (p *project) currentPolicyValues() (api.ProjectPolicy, config.PolicyValues, bool, error) {
	current := p.policyView()
	if current.Revision == 0 {
		return current, config.PolicyValues{}, false, nil
	}
	values, _, err := config.ReadPolicyValues(current.Values)
	if err != nil {
		return current, config.PolicyValues{}, false, apiError(api.CodeInternal, "the project policy cannot be read: "+err.Error())
	}
	return current, values, true, nil
}

func validReportedBranchMode(mode string) error {
	if mode == "" || slices.Contains(config.GitBranchModes, mode) {
		return nil
	}
	return apiError(api.CodeInvalidRequest, "invalid branch_mode "+strconv.Quote(mode))
}

func (p *project) newBranchSnapshot(scope, reported string) (*api.BranchSnapshot, error) {
	current, values, _, err := p.currentPolicyValues()
	if err != nil {
		return nil, err
	}
	fromPolicy, err := p.decideSnapshotSource(current, reported)
	if err != nil {
		return nil, err
	}
	if fromPolicy {
		return &api.BranchSnapshot{BranchMode: values.Git.BranchMode, PolicyRevision: current.Revision, Scope: scope}, nil
	}
	return &api.BranchSnapshot{BranchMode: reported, PolicyRevision: 0, Scope: scope}, nil
}

func (p *project) checkSnapshotClaim(creates bool, revision uint64, branchMode string) error {
	return p.decideCheckSnapshotClaim(p.policyView(), creates, revision, branchMode)
}

func (p *project) taskClaimCreatesSnapshot(id string) bool {
	var creates bool
	_ = p.readTx(context.Background(), func(r *board.ReadTx) error {
		s, err := r.Snapshot(id)
		if err != nil || board.TaskGroupFrom(s.Text) != "" {
			return nil
		}
		if _, frozen, err := r.GetHandoffFreeze(s.Entry.TaskID); err == nil && frozen {
			return nil
		}
		_, found, err := p.readClaimTx(r, s.Entry.TaskID)
		creates = err == nil && !found
		return nil
	})
	return creates
}

func (p *project) groupClaimCreatesSnapshot(group string) bool {
	_, found, err := p.readGroupClaim(group)
	return err == nil && !found
}

func (p *project) effectiveSnapshotTx(r *board.ReadTx, own *api.BranchSnapshot, text string) *api.BranchSnapshot {
	if own != nil {
		return own
	}
	group := board.TaskGroupFrom(text)
	if group == "" || !board.ValidTaskGroup(group) {
		return nil
	}
	claim, found, err := p.readGroupClaimTx(r, group)
	if err != nil || !found {
		return nil
	}
	return claim.BranchSnapshot
}

func (p *project) effectiveSnapshot(own *api.BranchSnapshot, text string) *api.BranchSnapshot {
	if own != nil {
		return own
	}
	var snap *api.BranchSnapshot
	_ = p.readTx(context.Background(), func(r *board.ReadTx) error {
		snap = p.effectiveSnapshotTx(r, own, text)
		return nil
	})
	return snap
}

func (p *project) claimViewTx(r *board.ReadTx, rec claimRecord, text string) *api.ClaimView {
	view := rec.view(p.server.now())
	view.BranchSnapshot = p.effectiveSnapshotTx(r, view.BranchSnapshot, text)
	return view
}

func (p *project) claimView(r claimRecord, text string) *api.ClaimView {
	view := r.view(p.server.now())
	view.BranchSnapshot = p.effectiveSnapshot(view.BranchSnapshot, text)
	return view
}

var reviewRoles = []string{"PMQA", "Security"}

type newReviewBatch struct {
	id           string
	taskIDs      []string
	requirements map[string]string
	decisions    map[string]string
}

func (p *project) checkNewReviewBatches(revision uint64, batches []newReviewBatch) (board.BatchAttestations, error) {
	if len(batches) == 0 {
		return nil, nil
	}
	if err := p.requireCurrentPolicy(revision); err != nil {
		return nil, err
	}
	current, values, set, err := p.currentPolicyValues()
	if err != nil {
		return nil, err
	}
	attest := board.BatchAttestations{}
	var unmet []string
	for _, b := range batches {
		value := board.BatchAttestation{PolicyRevision: current.Revision}
		if set {
			used, problems, err := p.checkBatchRoles(b, values.ReviewStages)
			if err != nil {
				return nil, err
			}
			value.RequirementDecisions = used
			unmet = append(unmet, problems...)
		}
		attest[b.id] = value
	}
	if len(unmet) > 0 {
		return nil, apiError(api.CodePolicyRequirementUnmet, strings.Join(unmet, "; "))
	}
	return attest, nil
}

func (p *project) checkBatchRoles(b newReviewBatch, stages map[string]map[string]string) (map[string]string, []string, error) {
	scale, known, err := p.batchScaleAndDecisions(b.taskIDs)
	if err != nil {
		return nil, nil, err
	}
	current := p.policyView()
	var used map[string]string
	var problems []string
	for _, role := range reviewRoles {
		recordDecision, problem := p.decideCheckBatchRole(current, b, scale, role, stages, known)
		if problem != "" {
			problems = append(problems, problem)
			continue
		}
		if recordDecision {
			if used == nil {
				used = map[string]string{}
			}
			used[role] = b.decisions[role]
		}
	}
	return used, problems, nil
}

func (p *project) batchScaleAndDecisions(ids []string) (string, map[string]bool, error) {
	scale := "small"
	known := map[string]bool{}
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		for _, id := range ids {
			s, err := r.Snapshot(id)
			if err != nil {
				return err
			}
			size, err := board.TaskSize(s.Entry, s.Text)
			if err != nil {
				return err
			}
			f, frozen, err := r.GetHandoffFreeze(id)
			if err != nil {
				return err
			}
			if size == "large" || frozen && f.ReviewSize == "large" {
				scale = "large"
			}
			records, err := r.Decisions(s.Entry.TaskID)
			if err != nil {
				return err
			}
			for _, record := range records {
				known[record.ID] = true
			}
		}
		return nil
	})
	return scale, known, err
}

func (p *project) reviewBatchExists(id string) (bool, error) {
	var found bool
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		var e error
		_, found, e = r.LookupReviewBatch(id)
		return e
	})
	return found, err
}

func (p *project) planNewBatches(batches []board.ReviewPlanBatch) ([]newReviewBatch, error) {
	var created []newReviewBatch
	for _, b := range batches {
		exists, err := p.reviewBatchExists(b.BatchID)
		if err != nil {
			return nil, err
		}
		if !exists {
			created = append(created, newReviewBatch{id: b.BatchID, taskIDs: b.TaskIDs, requirements: b.Requirements, decisions: b.RequirementDecisions})
		}
	}
	return created, nil
}
