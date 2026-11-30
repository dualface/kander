package remote

import (
	"context"
	"errors"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
)

// ResolveStartBase resolves refs/heads/<branch> in the bound repository and
// makes its commit available at dir. It never falls back to the caller's HEAD
// or another branch when the requested start branch is absent.
func (s *Session) ResolveStartBase(ctx context.Context, dir, branch string) (string, error) {
	if err := s.transport().Verify(ctx, dir); err != nil {
		return "", err
	}
	ref := "refs/heads/" + branch
	// ls-remote matches patterns against the tail of each ref name, so only the
	// line that names exactly this ref counts.
	text, err := s.transport().ListRefs(ctx, dir, ref)
	if err != nil {
		return "", err
	}
	commit := ""
	for line := range strings.SplitSeq(text, "\n") {
		sha, name, found := strings.Cut(strings.TrimSpace(line), "\t")
		if !found || name != ref {
			continue
		}
		if commit != "" || !api.CommitSHA(sha) {
			return "", errors.New(config.Text("remote.git_full_sha"))
		}
		commit = sha
	}
	if commit == "" {
		return "", s.transportFailure("start_branch_missing", branch)
	}
	if err := s.FetchCommit(ctx, dir, commit); err != nil {
		return "", err
	}
	return commit, nil
}
