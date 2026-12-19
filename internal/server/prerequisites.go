package server

import (
	"context"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

func (p *project) checkStandalonePrerequisites(taskID string) error {
	return p.readTx(context.Background(), func(r *board.ReadTx) error {
		snap, err := r.Snapshot(taskID)
		if err != nil {
			return err
		}
		return p.checkStandalonePrerequisitesTx(r, snap)
	})
}

func (p *project) checkStandalonePrerequisitesTx(r *board.ReadTx, snap board.Snapshot) error {
	if board.TaskGroupFrom(snap.Text) != "" {
		return nil
	}
	rootID := snap.Entry.TaskID
	directRaw, err := board.PrerequisiteIDsFrom(snap.Text, rootID)
	if err != nil {
		return err
	}
	if len(directRaw) == 0 {
		return nil
	}
	snapshots := map[string]board.Snapshot{rootID: snap}
	var membershipLoaded bool
	var membership board.Membership
	expandIDs := func(ownerID string, raw []string) ([]string, error) {
		var expanded []string
		seen := make(map[string]struct{}, len(raw))
		for _, ref := range raw {
			if board.ValidTaskGroup(ref) {
				if !membershipLoaded {
					m, err := r.GroupMembership()
					if err != nil {
						return nil, err
					}
					membership = m
					membershipLoaded = true
				}
				if err := membership.ErrFor(ref); err != nil {
					return nil, err
				}
				members := membership.Groups[ref]
				if len(members) == 0 {
					return nil, apiError(api.CodeBoardRejected, config.Text("board.task_references_a_missing_prerequisite_id", ownerID, ref))
				}
				for _, memberID := range members {
					if _, dup := seen[memberID]; !dup {
						seen[memberID] = struct{}{}
						expanded = append(expanded, memberID)
					}
				}
				continue
			}
			if _, ok := snapshots[ref]; !ok {
				exists, err := r.TaskExists(ref)
				if err != nil {
					return nil, err
				}
				if !exists {
					return nil, apiError(api.CodeBoardRejected, config.Text("board.task_references_a_missing_prerequisite_id", ownerID, ref))
				}
				targetSnap, err := r.Snapshot(ref)
				if err != nil {
					return nil, err
				}
				snapshots[ref] = targetSnap
			}
			if _, dup := seen[ref]; !dup {
				seen[ref] = struct{}{}
				expanded = append(expanded, ref)
			}
		}
		return expanded, nil
	}
	directExpanded, err := expandIDs(rootID, directRaw)
	if err != nil {
		return err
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
		return err
	}
	for _, prereqID := range directExpanded {
		prereqSnap, ok := snapshots[prereqID]
		if !ok {
			var err error
			prereqSnap, err = r.Snapshot(prereqID)
			if err != nil {
				return err
			}
		}
		if !board.TaskSatisfiesPrerequisite(prereqSnap.Entry.State, prereqSnap.Text) {
			res := strings.TrimSpace(board.MetadataFrom(prereqSnap.Text, board.FieldResult))
			if res == "" {
				res = "-"
			}
			return apiError(api.CodeBoardRejected, config.Text("board.task_prerequisite_not_completed", rootID, prereqID, prereqSnap.Entry.State, res))
		}
	}
	return nil
}
