package remote

import (
	"context"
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
	span, spanErr := s.Project.DispatchRange(ctx, taskID)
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
