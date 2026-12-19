package remote

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

func ResolveTaskIntegrationTarget(taskText string, claim *api.ClaimView, cfg *config.Config) (string, error) {
	explicit, err := board.IntegrationTargetOf(taskText)
	if err != nil {
		return "", err
	}
	if explicit != "" {
		return explicit, nil
	}
	if claim != nil && claim.BranchSnapshot != nil && strings.TrimSpace(claim.BranchSnapshot.BranchMode) != "" {
		return config.MainlineBranchFor(claim.BranchSnapshot.BranchMode), nil
	}
	return config.MainlineBranch(cfg), nil
}

func (s *Session) VerifyStandalonePrerequisites(ctx context.Context, dir string, cfg *config.Config, task api.Task) error {
	return s.VerifyStandalonePrerequisitesExcluding(ctx, dir, cfg, task, nil)
}

func (s *Session) VerifyStandalonePrerequisitesExcluding(ctx context.Context, dir string, cfg *config.Config, task api.Task, planned map[string]bool) error {
	if board.TaskGroupFrom(task.Text) != "" {
		return nil
	}
	rootID := task.TaskID
	directRaw, err := board.PrerequisiteIDsFrom(task.Text, rootID)
	if err != nil {
		return err
	}
	if len(directRaw) == 0 {
		return nil
	}
	tasks := map[string]api.Task{rootID: task}
	groupCache := map[string][]string{}
	expandIDs := func(ownerID string, raw []string) ([]string, error) {
		var expanded []string
		seen := make(map[string]struct{}, len(raw))
		for _, ref := range raw {
			if board.ValidTaskGroup(ref) {
				members, ok := groupCache[ref]
				if !ok {
					var err error
					members, err = s.integrationGroupIDs(ctx, ref)
					if err != nil {
						return nil, err
					}
					groupCache[ref] = members
				}
				if len(members) == 0 {
					return nil, &api.Error{Code: api.CodeBoardRejected, Message: config.Text("board.task_references_a_missing_prerequisite_id", ownerID, ref)}
				}
				for _, memberID := range members {
					if _, dup := seen[memberID]; !dup {
						seen[memberID] = struct{}{}
						expanded = append(expanded, memberID)
					}
				}
				continue
			}
			if _, ok := tasks[ref]; !ok {
				shown, err := s.Project.Show(ctx, ref)
				if err != nil {
					if api.IsCode(err, api.CodeNotFound) {
						return nil, &api.Error{Code: api.CodeBoardRejected, Message: config.Text("board.task_references_a_missing_prerequisite_id", ownerID, ref)}
					}
					return nil, err
				}
				tasks[ref] = shown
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
				return &api.Error{Code: api.CodeBoardRejected, Message: config.Text("board.dependency_cycle", strings.Join(cycle, " -> "))}
			}
		}
		visiting = append(visiting, currentID)
		currentTask, ok := tasks[currentID]
		if !ok {
			var err error
			currentTask, err = s.Project.Show(ctx, currentID)
			if err != nil {
				return err
			}
			tasks[currentID] = currentTask
		}
		var nextIDs []string
		if currentID == rootID {
			nextIDs = directExpanded
		} else {
			raw, err := board.PrerequisiteIDsFrom(currentTask.Text, currentID)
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

	targetBranch := ""
	targetTip := ""
	resolveTargetTip := func(prereqID string) (string, string, error) {
		if targetBranch == "" {
			var err error
			targetBranch, err = ResolveTaskIntegrationTarget(task.Text, task.Claim, cfg)
			if err != nil {
				return "", "", err
			}
		}
		if targetTip != "" {
			return targetBranch, targetTip, nil
		}
		if strings.TrimSpace(s.Info.Remote) != "" {
			tip, err := s.ResolveStartBase(ctx, dir, targetBranch)
			if err != nil {
				return "", "", err
			}
			targetTip = tip
			return targetBranch, targetTip, nil
		}
		tip, err := resolveUnregisteredTargetTip(ctx, dir, targetBranch)
		if err != nil || !api.CommitSHA(tip) {
			return "", "", &api.Error{Code: api.CodeBoardRejected, Message: config.Text("board.task_prerequisite_target_missing", rootID, targetBranch, prereqID)}
		}
		targetTip = tip
		return targetBranch, targetTip, nil
	}

	for _, prereqID := range directExpanded {
		if planned[prereqID] {
			continue
		}
		prereq, ok := tasks[prereqID]
		if !ok {
			var err error
			prereq, err = s.Project.Show(ctx, prereqID)
			if err != nil {
				return err
			}
		}
		if !board.TaskSatisfiesPrerequisite(prereq.State, prereq.Text) {
			res := strings.TrimSpace(board.MetadataFrom(prereq.Text, board.FieldResult))
			if res == "" {
				res = "-"
			}
			return &api.Error{Code: api.CodeBoardRejected, Message: config.Text("board.task_prerequisite_not_completed", rootID, prereqID, prereq.State, res)}
		}
		commit, hasDelivery, err := s.prerequisiteDeliveryCommit(ctx, prereq)
		if err != nil {
			return err
		}
		if !hasDelivery {
			continue
		}
		branch, tip, err := resolveTargetTip(prereqID)
		if err != nil {
			return err
		}
		if _, err := gitCommand(ctx, dir, "cat-file", "-e", commit+"^{commit}"); err != nil {
			return &api.Error{Code: api.CodeBoardRejected, Message: config.Text("board.task_prerequisite_not_in_target", rootID, prereqID, commit, branch)}
		}
		contained, err := gitAncestor(ctx, dir, commit, tip)
		if err != nil {
			return err
		}
		if !contained {
			return &api.Error{Code: api.CodeBoardRejected, Message: config.Text("board.task_prerequisite_not_in_target", rootID, prereqID, commit, branch)}
		}
	}
	return nil
}

func (s *Session) prerequisiteDeliveryCommit(ctx context.Context, prereq api.Task) (string, bool, error) {
	integ, err := s.Project.TaskIntegration(ctx, prereq.TaskID)
	if err == nil {
		if integ.Phase == "not-applicable" {
			return "", false, nil
		}
		if integ.Phase == "integrated" {
			if commit := integ.Request.ConfirmAncestor(); api.CommitSHA(commit) {
				return commit, true, nil
			}
			if api.CommitSHA(integ.Request.Commit) {
				return integ.Request.Commit, true, nil
			}
		}
	} else if !api.IsCode(err, api.CodeNotFound) {
		return "", false, err
	}
	if prereq.Delivery != nil && prereq.Delivery.Purpose != "baseline" && api.CommitSHA(prereq.Delivery.Commit) {
		return prereq.Delivery.Commit, true, nil
	}
	rawProgress, err := s.Project.ReviewProgress(ctx, prereq.TaskID)
	if err == nil {
		var progress board.ReviewProgress
		if json.Unmarshal(rawProgress, &progress) == nil {
			if progress.PlanTarget != "" && progress.PlanTarget != "N/A" && !progress.EmptyRange && api.CommitSHA(progress.PlanTarget) {
				return progress.PlanTarget, true, nil
			}
		}
	} else if !api.IsCode(err, api.CodeNotFound) {
		return "", false, err
	}
	return "", false, nil
}

func resolveUnregisteredTargetTip(ctx context.Context, dir, branch string) (string, error) {
	remotes, err := gitCommand(ctx, dir, "remote")
	if err == nil {
		for line := range strings.SplitSeq(remotes, "\n") {
			if strings.TrimSpace(line) == "origin" {
				if sha, err := gitCommand(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch+"^{commit}"); err == nil && api.CommitSHA(sha) {
					return sha, nil
				}
				break
			}
		}
	}
	return gitCommand(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
}
