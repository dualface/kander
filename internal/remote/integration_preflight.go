package remote

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
)

func (s *Session) PreflightDeliverIntegration(ctx context.Context, dir, taskID, targetRef, commit string) error {
	if _, err := gitCommand(ctx, dir, "cat-file", "-e", commit+"^{commit}"); err != nil {
		if err := s.FetchCommit(ctx, dir, commit); err != nil {
			return err
		}
	}
	target, err := s.integrationTarget(ctx, dir, targetRef)
	if err != nil || target == "" {
		return err
	}
	contained, err := s.integrationContains(ctx, dir, commit, target)
	if err != nil || contained {
		return err
	}
	ff, err := gitAncestor(ctx, dir, target, commit)
	if err != nil || ff {
		return err
	}
	span, spanErr := s.Project.ReviewRange(ctx, taskID)
	if spanErr == nil && span.Descendant == commit && api.CommitSHA(span.Ancestor) {
		if _, err := gitCommand(ctx, dir, "cat-file", "-e", span.Ancestor+"^{commit}"); err != nil {
			if err := s.FetchCommit(ctx, dir, span.Ancestor); err != nil {
				return err
			}
		}
		replay, err := s.findReplay(ctx, dir, span.Ancestor, commit, target)
		if err != nil || replay != nil {
			return err
		}
	}
	if err := s.gitIdentity(ctx, dir); err != nil {
		return err
	}
	_, conflicts, err := s.mergeTree(ctx, dir, target, commit)
	if err != nil {
		return err
	}
	if len(conflicts) > 0 {
		listed := conflicts[:min(len(conflicts), mergeConflictListed)]
		return s.transportFailure("integration_auto_merge_conflict", strconv.Itoa(len(conflicts)), strings.Join(listed, ", "))
	}
	return nil
}

func (s *Session) PreflightDeliverVia(ctx context.Context, dir, taskID, targetRef, commit, via string) error {
	if !api.CommitSHA(via) {
		return integrationFailure("remote.integration_via_invalid")
	}
	if _, err := gitCommand(ctx, dir, "cat-file", "-e", commit+"^{commit}"); err != nil {
		if err := s.FetchCommit(ctx, dir, commit); err != nil {
			return err
		}
	}
	target, err := s.integrationTarget(ctx, dir, targetRef)
	if err != nil {
		return err
	}
	if target == "" {
		return integrationFailure("remote.integration_input_required")
	}
	if err := s.FetchCommit(ctx, dir, target); err != nil {
		return err
	}
	if via != target {
		if err := s.FetchCommit(ctx, dir, via); err != nil {
			return errors.Join(err, s.transportFailure("integration_via_unavailable"))
		}
		if err := s.transport().Serves(ctx, dir, via); err != nil {
			return errors.Join(err, s.transportFailure("integration_via_unavailable"))
		}
	}
	containsReviewed, err := gitAncestor(ctx, dir, commit, via)
	if err != nil {
		return err
	}
	if !containsReviewed {
		return integrationFailure("remote.integration_via_invalid")
	}
	containsTarget, err := gitAncestor(ctx, dir, target, via)
	if err != nil {
		return err
	}
	if containsTarget {
		return nil
	}
	containedByTarget, err := gitAncestor(ctx, dir, via, target)
	if err != nil {
		return err
	}
	if containedByTarget {
		return nil
	}
	mergedPriorTarget, err := viaMergedTargetBeyondReviewed(ctx, dir, target, commit, via)
	if err != nil {
		return err
	}
	if !mergedPriorTarget {
		return integrationFailure("deliver.via_commit_missing_target", taskID, via, strings.TrimPrefix(targetRef, "refs/heads/"), target)
	}
	if err := s.gitIdentity(ctx, dir); err != nil {
		return err
	}
	_, conflicts, err := s.mergeTree(ctx, dir, target, via)
	if err != nil {
		return err
	}
	if len(conflicts) > 0 {
		listed := conflicts[:min(len(conflicts), mergeConflictListed)]
		return s.transportFailure("integration_auto_merge_conflict", strconv.Itoa(len(conflicts)), strings.Join(listed, ", "))
	}
	return nil
}

func (s *Session) ValidateDeliverViaCompleted(ctx context.Context, dir, taskID, targetRef, commit, expectedTarget, via string) error {
	if !api.CommitSHA(via) {
		return integrationFailure("remote.integration_via_invalid")
	}
	if _, err := gitCommand(ctx, dir, "cat-file", "-e", commit+"^{commit}"); err != nil {
		if err := s.FetchCommit(ctx, dir, commit); err != nil {
			return err
		}
	}
	if err := s.FetchCommit(ctx, dir, via); err != nil {
		return errors.Join(err, s.transportFailure("integration_via_unavailable"))
	}
	if err := s.transport().Serves(ctx, dir, via); err != nil {
		return errors.Join(err, s.transportFailure("integration_via_unavailable"))
	}
	containsReviewed, err := gitAncestor(ctx, dir, commit, via)
	if err != nil {
		return err
	}
	if !containsReviewed {
		return integrationFailure("remote.integration_via_invalid")
	}
	if api.CommitSHA(expectedTarget) {
		if _, err := gitCommand(ctx, dir, "cat-file", "-e", expectedTarget+"^{commit}"); err != nil {
			if err := s.FetchCommit(ctx, dir, expectedTarget); err != nil {
				return err
			}
		}
		containsTarget, err := gitAncestor(ctx, dir, expectedTarget, via)
		if err != nil {
			return err
		}
		if !containsTarget {
			return integrationFailure("deliver.via_commit_missing_target", taskID, via, strings.TrimPrefix(targetRef, "refs/heads/"), expectedTarget)
		}
	}
	return nil
}

func viaMergedTargetBeyondReviewed(ctx context.Context, dir, target, commit, via string) (bool, error) {
	res, err := gitStatus(ctx, dir, "merge-base", "--all", target, via)
	if err != nil {
		return false, err
	}
	if res.Overflow {
		return false, integrationFailure("remote.git_interrupted")
	}
	if res.Code == 1 {
		return false, nil
	}
	if res.Code != 0 {
		return false, integrationFailure("remote.git_unverified")
	}
	mbs := make(map[string]struct{})
	for line := range strings.Lines(res.Stdout) {
		if mb := strings.TrimSpace(line); mb != "" {
			mbs[mb] = struct{}{}
		}
	}
	if len(mbs) == 0 {
		return false, nil
	}
	fpRes, err := gitStatus(ctx, dir, "rev-list", "--first-parent", target, "^"+commit)
	if err != nil {
		return false, err
	}
	if fpRes.Overflow {
		return false, integrationFailure("remote.git_interrupted")
	}
	if fpRes.Code != 0 {
		return false, integrationFailure("remote.git_unverified")
	}
	for line := range strings.Lines(fpRes.Stdout) {
		if _, ok := mbs[strings.TrimSpace(line)]; ok {
			return true, nil
		}
	}
	return false, nil
}
