package server

import (
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

func legacyGroupIDsForTask(taskID, text string) []string {
	if groups := board.LegacyGroupIDsOf(text); len(groups) > 0 {
		return groups
	}
	return []string{taskID}
}

func (p *project) checkStandalonePrerequisitesTx(r *board.ReadTx, snap board.Snapshot, snapshot *api.BranchSnapshot, attest *api.PrerequisiteAttestation) (bool, error) {
	if board.IsLegacyGroupCard(snap.Text) {
		return false, apiError(api.CodeBoardRejected, config.LegacyGroupConversionPrompt("", p.currentName(), legacyGroupIDsForTask(snap.Entry.TaskID, snap.Text)))
	}
	rootID := snap.Entry.TaskID
	directRaw, err := board.PrerequisiteIDsFrom(snap.Text, rootID)
	if err != nil {
		return false, err
	}
	if len(directRaw) == 0 {
		return false, nil
	}
	snapshots := map[string]board.Snapshot{rootID: snap}
	var membershipLoaded bool
	var membership board.Membership
	loadMembership := func() (board.Membership, error) {
		if membershipLoaded {
			return membership, nil
		}
		m, err := r.GroupMembership()
		if err != nil {
			return board.Membership{}, err
		}
		membership = m
		membershipLoaded = true
		return membership, nil
	}
	expandIDs := func(ownerID string, raw []string) ([]string, error) {
		var expanded []string
		seen := make(map[string]struct{}, len(raw))
		addTask := func(ref string) error {
			if _, ok := snapshots[ref]; !ok {
				exists, err := r.TaskExists(ref)
				if err != nil {
					return err
				}
				if !exists {
					return apiError(api.CodeBoardRejected, config.Text("board.task_references_a_missing_prerequisite_id", ownerID, ref))
				}
				targetSnap, err := r.Snapshot(ref)
				if err != nil {
					return err
				}
				snapshots[ref] = targetSnap
			}
			if _, dup := seen[ref]; !dup {
				seen[ref] = struct{}{}
				expanded = append(expanded, ref)
			}
			return nil
		}
		for _, ref := range raw {
			if board.ValidTaskGroup(ref) {
				m, err := loadMembership()
				if err != nil {
					return nil, err
				}
				if err := m.ErrFor(ref); err != nil {
					return nil, apiError(api.CodeBoardRejected, err.Error()+"\n\n"+config.LegacyGroupConversionPrompt("", p.currentName(), []string{ref}))
				}
				members := m.Groups[ref]
				if len(members) == 0 {
					return nil, apiError(api.CodeBoardRejected, config.Text("board.task_references_a_missing_prerequisite_id", ownerID, ref)+"\n\n"+config.LegacyGroupConversionPrompt("", p.currentName(), []string{ref}))
				}
				var unfinished []string
				for _, mid := range members {
					if err := addTask(mid); err != nil {
						return nil, err
					}
					if ownerID == rootID {
						complete, err := r.PrerequisiteComplete(snapshots[mid])
						if err != nil {
							return nil, err
						}
						if !complete {
							unfinished = append(unfinished, mid)
						}
					}
				}
				if ownerID == rootID && len(unfinished) > 0 {
					return nil, apiError(api.CodeBoardRejected, config.LegacyGroupPrereqUnfinishedError("", rootID, p.currentName(), ref, unfinished))
				}
				continue
			}
			if err := addTask(ref); err != nil {
				return nil, err
			}
		}
		return expanded, nil
	}
	directExpanded, err := expandIDs(rootID, directRaw)
	if err != nil {
		return false, err
	}
	var visiting []string
	visited := map[string]struct{}{}
	var visit func(string) error
	visit = func(currentID string) error {
		if _, ok := visited[currentID]; ok {
			return nil
		}
		for i, seen := range visiting {
			if seen == currentID {
				cycle := append(append([]string{}, visiting[i:]...), currentID)
				return apiError(api.CodeBoardRejected, config.Text("board.dependency_cycle", strings.Join(cycle, " -> ")))
			}
		}
		visiting = append(visiting, currentID)
		currentSnap, ok := snapshots[currentID]
		if !ok {
			var err error
			currentSnap, err = r.Snapshot(currentID)
			if err != nil {
				return err
			}
			snapshots[currentID] = currentSnap
		}
		var nextIDs []string
		if currentID == rootID {
			nextIDs = directExpanded
		} else {
			raw, err := board.PrerequisiteIDsFrom(currentSnap.Text, currentID)
			if err != nil {
				return err
			}
			nextIDs, err = expandIDs(currentID, raw)
			if err != nil {
				return err
			}
		}
		if inHandoffs, err := r.IncomingHandoffs(currentID); err != nil {
			return err
		} else {
			for _, predID := range inHandoffs {
				if !slices.Contains(nextIDs, predID) {
					nextIDs = append(nextIDs, predID)
				}
			}
		}
		for _, nextID := range nextIDs {
			if err := visit(nextID); err != nil {
				return err
			}
		}
		visiting = visiting[:len(visiting)-1]
		visited[currentID] = struct{}{}
		return nil
	}
	if err := visit(rootID); err != nil {
		return false, err
	}
	var deliveryPrereqs []string
	for _, prereqID := range directExpanded {
		if err := board.ValidateExternalPrerequisiteTarget(r, rootID, prereqID); err != nil {
			return false, err
		}
		prereqSnap, ok := snapshots[prereqID]
		if !ok {
			var err error
			prereqSnap, err = r.Snapshot(prereqID)
			if err != nil {
				return false, err
			}
		}
		complete, err := r.PrerequisiteComplete(prereqSnap)
		if err != nil {
			return false, err
		}
		if !complete {
			res := strings.TrimSpace(board.MetadataFrom(prereqSnap.Text, board.FieldResult))
			if res == "" {
				res = "-"
			}
			return false, apiError(api.CodeBoardRejected, config.Text("board.task_prerequisite_not_completed", rootID, prereqID, prereqSnap.Entry.State, res))
		}
		if p.info.Remote != "" {
			hasDelivery, err := p.prereqHasDeliveryTx(r, prereqID)
			if err != nil {
				return false, err
			}
			if hasDelivery {
				deliveryPrereqs = append(deliveryPrereqs, prereqID)
			}
		}
	}
	if len(deliveryPrereqs) == 0 {
		return false, nil
	}
	if snapshot == nil {
		if existing, found, err := p.readClaimTx(r, rootID); err == nil && found {
			snapshot = existing.BranchSnapshot
		}
	}
	expectedTarget, err := p.resolveExpectedTargetBranch(snap.Text, snapshot)
	if err != nil {
		return true, err
	}
	if !validPrerequisiteAttestation(attest, snap.Revision, expectedTarget, deliveryPrereqs) {
		targetLabel := expectedTarget
		if targetLabel == "" {
			targetLabel = "mainline"
		}
		return true, apiError(api.CodeBoardRejected, config.Text("board.task_prerequisite_attestation_required", rootID, targetLabel, snap.Revision))
	}
	return true, nil
}

func (p *project) prereqHasDeliveryTx(r *board.ReadTx, taskID string) (bool, error) {
	claim, found, err := p.readClaimTx(r, taskID)
	if err != nil {
		return false, err
	}
	if found {
		receipt, receiptFound, err := p.readMemberReceiptTx(r, taskID, claim.Generation)
		if err != nil {
			return false, err
		}
		if receiptFound {
			return receipt.Phase != "not-applicable", nil
		}
	}
	return p.hasPublishedDeliveryTx(r, taskID)
}

func (p *project) projectDefaultTargetBranch(snapshot *api.BranchSnapshot) (string, error) {
	if snapshot != nil && strings.TrimSpace(snapshot.BranchMode) != "" {
		return config.MainlineBranchFor(snapshot.BranchMode), nil
	}
	_, values, hasPolicy, err := p.currentPolicyValues()
	if err != nil {
		return "", err
	}
	if hasPolicy && values.Git.BranchMode != "" {
		return config.MainlineBranchFor(values.Git.BranchMode), nil
	}
	return "", nil
}

func (p *project) resolveExpectedTargetBranch(taskText string, snapshot *api.BranchSnapshot) (string, error) {
	explicit, err := board.IntegrationTargetOf(taskText)
	if err != nil {
		return "", err
	}
	if explicit != "" {
		return explicit, nil
	}
	return p.projectDefaultTargetBranch(snapshot)
}

func validPrerequisiteAttestation(attest *api.PrerequisiteAttestation, revision uint64, expectedTarget string, requiredIDs []string) bool {
	if attest == nil || attest.TaskRevision != revision || strings.TrimSpace(attest.TargetBranch) == "" {
		return false
	}
	if expectedTarget != "" {
		if attest.TargetBranch != expectedTarget {
			return false
		}
	} else if attest.TargetBranch != "main" && attest.TargetBranch != "develop" {
		return false
	}
	for _, id := range requiredIDs {
		if !slices.Contains(attest.VerifiedIDs, id) {
			return false
		}
	}
	return true
}
