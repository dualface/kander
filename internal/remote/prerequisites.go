package remote

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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

func legacyGroupIDsForTask(taskID, text string) []string {
	if groups := board.LegacyGroupIDsOf(text); len(groups) > 0 {
		return groups
	}
	return []string{taskID}
}

func (s *Session) VerifyStandalonePrerequisites(ctx context.Context, dir string, cfg *config.Config, task api.Task) (*api.PrerequisiteAttestation, error) {
	return s.verifyPrerequisites(ctx, dir, cfg, task, false)
}
func (s *Session) verifyPrerequisites(ctx context.Context, dir string, cfg *config.Config, task api.Task, scheduled bool) (*api.PrerequisiteAttestation, error) {
	if board.IsLegacyGroupCard(task.Text) {
		return nil, errors.New(config.LegacyGroupConversionPrompt("", s.Info.Name, legacyGroupIDsForTask(task.TaskID, task.Text)))
	}
	rootID := task.TaskID
	directRaw, err := board.PrerequisiteIDsFrom(task.Text, rootID)
	if err != nil {
		return nil, err
	}
	if len(directRaw) == 0 {
		return nil, nil
	}
	tasks := map[string]api.Task{rootID: task}
	var membershipLoaded bool
	var membership board.Membership
	loadMembership := func() (board.Membership, error) {
		if membershipLoaded {
			return membership, nil
		}
		snap, err := s.Project.Snapshot(ctx, api.SnapshotQuery{})
		if err != nil {
			return board.Membership{}, err
		}
		view, err := board.RestoreView(snap.View)
		if err != nil {
			return board.Membership{}, err
		}
		for _, card := range snap.View.Cards {
			if _, ok := tasks[card.TaskID]; !ok {
				tasks[card.TaskID] = api.Task{
					TaskID:   card.TaskID,
					State:    card.State,
					Revision: card.Revision,
					Text:     card.Text,
					Claim:    snap.Claims[card.TaskID],
				}
			}
		}
		membership = view.GroupMembership()
		membershipLoaded = true
		return membership, nil
	}

	expandIDs := func(ownerID string, raw []string) ([]string, error) {
		var expanded []string
		seen := make(map[string]struct{}, len(raw))
		addTask := func(ref string) error {
			if _, ok := tasks[ref]; !ok {
				shown, err := s.Project.Show(ctx, ref)
				if err != nil {
					if api.IsCode(err, api.CodeNotFound) {
						return &api.Error{Code: api.CodeBoardRejected, Message: config.Text("board.task_references_a_missing_prerequisite_id", ownerID, ref)}
					}
					return err
				}
				tasks[ref] = shown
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
					return nil, &api.Error{Code: api.CodeBoardRejected, Message: err.Error() + "\n\n" + config.LegacyGroupConversionPrompt("", s.Info.Name, []string{ref})}
				}
				members := m.Groups[ref]
				if len(members) == 0 {
					return nil, &api.Error{Code: api.CodeBoardRejected, Message: config.Text("board.task_references_a_missing_prerequisite_id", ownerID, ref) + "\n\n" + config.LegacyGroupConversionPrompt("", s.Info.Name, []string{ref})}
				}
				var unfinished []string
				for _, mid := range members {
					if err := addTask(mid); err != nil {
						return nil, err
					}
					if ownerID == rootID {
						memberTask := tasks[mid]
						if !board.TaskSatisfiesPrerequisite(memberTask.State, memberTask.Text) {
							unfinished = append(unfinished, mid)
						}
					}
				}
				if ownerID == rootID && len(unfinished) > 0 {
					return nil, &api.Error{Code: api.CodeBoardRejected, Message: config.LegacyGroupPrereqUnfinishedError("", rootID, s.Info.Name, ref, unfinished)}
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
		return nil, err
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
		return nil, err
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

	var verifiedIDs []string
	for _, prereqID := range directExpanded {
		prereq, ok := tasks[prereqID]
		if !ok {
			var err error
			prereq, err = s.Project.Show(ctx, prereqID)
			if err != nil {
				return nil, err
			}
		}
		if !board.TaskSatisfiesPrerequisite(prereq.State, prereq.Text) || prereq.SharedWorktreeID != "" && prereq.HandoffOutcome != "delivered" && prereq.HandoffOutcome != "no_delivery" {
			res := strings.TrimSpace(board.MetadataFrom(prereq.Text, board.FieldResult))
			if res == "" {
				res = "-"
			}
			return nil, &api.Error{Code: api.CodeBoardRejected, Message: config.Text("board.task_prerequisite_not_completed", rootID, prereqID, prereq.State, res)}
		}
		commits, err := s.prerequisiteDeliveryCommits(ctx, prereq, scheduled)
		if err != nil {
			return nil, err
		}
		if len(commits) == 0 {
			continue
		}
		branch, tip, err := resolveTargetTip(prereqID)
		if err != nil {
			return nil, err
		}
		contained := false
		for _, commit := range commits {
			if _, err := gitCommand(ctx, dir, "cat-file", "-e", commit+"^{commit}"); err != nil {
				continue
			}
			ok, err := gitAncestor(ctx, dir, commit, tip)
			if err != nil {
				return nil, err
			}
			if ok {
				contained = true
				break
			}
		}
		if !contained {
			return nil, &api.Error{Code: api.CodeBoardRejected, Message: config.Text("board.task_prerequisite_not_in_target", rootID, prereqID, commits[0], branch)}
		}
		verifiedIDs = append(verifiedIDs, prereqID)
	}
	if len(verifiedIDs) == 0 {
		return nil, nil
	}
	slices.Sort(verifiedIDs)
	return &api.PrerequisiteAttestation{
		TaskRevision: task.Revision,
		TargetBranch: targetBranch,
		BaseCommit:   targetTip,
		VerifiedIDs:  verifiedIDs,
	}, nil
}

func (s *Session) prerequisiteDeliveryCommits(ctx context.Context, prereq api.Task, scheduled bool) ([]string, error) {
	var commits []string
	add := func(commit string) {
		if api.CommitSHA(commit) && !slices.Contains(commits, commit) {
			commits = append(commits, commit)
		}
	}
	integ, err := s.Project.TaskIntegration(ctx, prereq.TaskID)
	if err == nil {
		if integ.Phase == "not-applicable" {
			return nil, nil
		}
		if integ.Phase == "integrated" {
			if integ.Request.GroupID != "" {
				for _, m := range integ.Request.Members {
					if m.TaskID == prereq.TaskID && (prereq.Claim == nil || m.Generation == prereq.Claim.Generation) {
						add(m.DeliveryCommit)
					}
				}
			}
			add(integ.Request.ConfirmAncestor())
			add(integ.Request.Commit)
			if len(commits) > 0 {
				return commits, nil
			}
		}
	} else if !api.IsCode(err, api.CodeNotFound) {
		return nil, err
	}
	if scheduled {
		return nil, &api.Error{Code: api.CodeEvidenceIncomplete, Message: prereq.TaskID}
	}
	if prereq.Delivery != nil && prereq.Delivery.Purpose != "baseline" {
		add(prereq.Delivery.Commit)
		if len(commits) > 0 {
			return commits, nil
		}
	}
	rawProgress, err := s.Project.ReviewProgress(ctx, prereq.TaskID)
	if err == nil {
		var progress board.ReviewProgress
		if json.Unmarshal(rawProgress, &progress) == nil {
			if progress.PlanTarget != "" && progress.PlanTarget != "N/A" && !progress.EmptyRange {
				add(progress.PlanTarget)
			}
		}
	} else if !api.IsCode(err, api.CodeNotFound) {
		return nil, err
	}
	return commits, nil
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
