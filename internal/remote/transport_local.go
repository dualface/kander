package remote

import (
	"context"
	"errors"
	"os"
	"path"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

const localEvidencePrefix = "refs/kander/evidence/"
const logicalEvidencePrefix = "refs/heads/kander/"
const zeroCommit = "0000000000000000000000000000000000000000"

type localTransport struct {
	expected, home string
	runGit         gitRunner
}

// git uses the same bounded runner, with local wording for its failure class.
func (t localTransport) git(ctx context.Context, dir string, args ...string) (string, error) {
	text, err := t.runGit(ctx, dir, args...)
	var failure *gitError
	if errors.As(err, &failure) {
		copy := *failure
		copy.plain = config.Text("remote.local_git_unverified")
		return text, &copy
	}
	return text, err
}

func localGitFailure(id string, args ...any) error {
	return errors.New(config.Text("remote.local_"+id, args...))
}
func localPhysicalRef(ref string) string {
	if rest, ok := strings.CutPrefix(ref, logicalEvidencePrefix); ok {
		return localEvidencePrefix + rest
	}
	return ref
}
func localLogicalRef(ref string) string {
	if rest, ok := strings.CutPrefix(ref, localEvidencePrefix); ok {
		return logicalEvidencePrefix + rest
	}
	return ref
}
func (t localTransport) Verify(ctx context.Context, dir string) error {
	home := t.home
	if home == "" {
		var err error
		home, err = Home()
		if err != nil {
			return err
		}
	}
	binding, err := ResolveRepositoryBinding(ctx, home, dir, true)
	if err != nil && !errors.Is(err, ErrUnsafeOrigin) {
		return err
	}
	if binding.Local != t.expected {
		return localGitFailure("binding_mismatch")
	}
	return nil
}
func (t localTransport) VerifyDeletion(ctx context.Context, dir string) error {
	return t.Verify(ctx, dir)
}

// ListRefs retains the logical ls-remote shape for consumers. Enumerating the
// exact namespace first avoids Git's tail-matching behavior accepting siblings.
func (t localTransport) ListRefs(ctx context.Context, dir string, patterns ...string) (string, error) {
	var result []string
	seen := map[string]bool{}
	for _, pattern := range patterns {
		physical := localPhysicalRef(pattern)
		prefix, _, _ := strings.Cut(physical, "*")
		text, err := t.git(ctx, dir, "for-each-ref", "--format=%(objectname) %(refname)", prefix)
		if err != nil {
			return "", err
		}
		for line := range strings.Lines(text) {
			sha, ref, ok := strings.Cut(strings.TrimSpace(line), " ")
			if !ok {
				continue
			}
			matched := ref == physical
			if strings.HasSuffix(physical, "*") {
				matched = strings.HasPrefix(ref, strings.TrimSuffix(physical, "*"))
			} else if strings.ContainsAny(physical, "*?[") {
				matched, _ = path.Match(physical, ref)
			}
			if matched && !seen[ref] {
				if !api.CommitSHA(sha) {
					return "", localGitFailure("git_ref_conflict")
				}
				seen[ref] = true
				result = append(result, sha+"\t"+localLogicalRef(ref))
			}
		}
	}
	return strings.Join(result, "\n"), nil
}
func (t localTransport) CreateRef(ctx context.Context, dir, ref, commit string, _ bool) error {
	if err := t.FetchObject(ctx, dir, commit); err != nil {
		return err
	}
	_, err := t.git(ctx, dir, "update-ref", "-m", "kander evidence", localPhysicalRef(ref), commit, zeroCommit)
	if err == nil {
		return nil
	}
	exists, observed := observeTransportRef(ctx, t, dir, ref, commit)
	if observed == nil && exists {
		return nil
	}
	return errors.Join(observed, err)
}
func (t localTransport) UpdateRef(ctx context.Context, dir, ref, commit, expected string) error {
	if !api.CommitSHA(commit) || expected != "" && !api.CommitSHA(expected) {
		return localGitFailure("git_full_sha")
	}
	if strings.HasPrefix(ref, "refs/heads/") && !strings.HasPrefix(ref, logicalEvidencePrefix) {
		return t.advanceBranch(ctx, dir, ref, commit, expected)
	}
	return t.updateRef(ctx, dir, ref, commit, expected)
}
func (t localTransport) updateRef(ctx context.Context, dir, ref, commit, expected string) error {
	if expected == "" {
		expected = zeroCommit
	}
	_, err := t.git(ctx, dir, "update-ref", "-m", "kander integration", localPhysicalRef(ref), commit, expected)
	return err
}
func (t localTransport) DeleteRefs(ctx context.Context, dir string, refs []string) error {
	var result error
	for _, ref := range refs {
		text, err := t.ListRefs(ctx, dir, ref)
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		if text == "" {
			continue
		}
		commit, _, _ := strings.Cut(text, "\t")
		_, err = t.git(ctx, dir, "update-ref", "-d", localPhysicalRef(ref), commit)
		result = errors.Join(result, err)
	}
	return result
}
func (t localTransport) FetchObject(ctx context.Context, dir, target string) error {
	commit := target
	if !api.CommitSHA(target) {
		text, err := t.ListRefs(ctx, dir, target)
		if err != nil {
			return err
		}
		if text == "" {
			return localGitFailure("git_commit_unavailable")
		}
		commit, _, _ = strings.Cut(text, "\t")
	}
	if _, err := t.git(ctx, dir, "cat-file", "-e", commit+"^{commit}"); err != nil {
		return errors.Join(localGitFailure("git_commit_unavailable"), err)
	}
	return nil
}
func (t localTransport) Serves(ctx context.Context, dir, commit string) error {
	return t.FetchObject(ctx, dir, commit)
}
func (t localTransport) FetchTarget(ctx context.Context, dir, target string) (string, error) {
	text, err := t.ListRefs(ctx, dir, "refs/heads/"+target)
	if err != nil {
		return "", err
	}
	if text == "" {
		return "", localGitFailure("start_branch_missing", target)
	}
	commit, _, _ := strings.Cut(text, "\t")
	return commit, t.FetchObject(ctx, dir, commit)
}

func checkoutBlocked(dir string, cause error) error {
	// Keep Git's diagnostic as a gitError so ServerText can remove it.
	return command.Coded("integration_target_checkout_blocked", errors.Join(localGitFailure("target_checkout_blocked", dir), cause))
}

func (t localTransport) advanceBranch(ctx context.Context, dir, ref, commit, expected string) error {
	text, err := t.git(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	var holders []string
	var worktree string
	for field := range strings.SplitSeq(text, "\x00") {
		if value, ok := strings.CutPrefix(field, "worktree "); ok {
			worktree = value
		}
		if field == "branch "+ref {
			holders = append(holders, worktree)
		}
	}
	if len(holders) == 0 {
		return t.updateRef(ctx, dir, ref, commit, expected)
	}
	if len(holders) != 1 {
		return checkoutBlocked(strings.Join(holders, ", "), nil)
	}
	holder := holders[0]
	if info, err := os.Stat(holder); err != nil || !info.IsDir() {
		return checkoutBlocked(holder, err)
	}
	head, err := t.git(ctx, holder, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return checkoutBlocked(holder, err)
	}
	if head != expected {
		return errTargetMoved
	}
	for _, name := range []string{"MERGE_HEAD", "rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD", "REVERT_HEAD", "sequencer"} {
		location, err := t.git(ctx, holder, "rev-parse", "--path-format=absolute", "--git-path", name)
		if err != nil {
			return checkoutBlocked(holder, err)
		}
		if _, err := os.Stat(location); err == nil {
			return checkoutBlocked(holder, nil)
		} else if !errors.Is(err, os.ErrNotExist) {
			return checkoutBlocked(holder, err)
		}
	}
	if _, err := t.git(ctx, holder, "merge", "--ff-only", "--no-autostash", commit); err != nil {
		return checkoutBlocked(holder, err)
	}
	after, err := t.git(ctx, holder, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err
	}
	if after != commit {
		return localGitFailure("integration_recovery_required")
	}
	return nil
}

// LocalEvidenceRef returns the physical evidence ref for a local-bound project,
// or empty for an origin-bound project. Completion cleanup can remove this ref.
func (s *Session) LocalEvidenceRef(ref string) string {
	if !api.IsLocalRemote(s.Info.Remote) || ref == "" {
		return ""
	}
	return localPhysicalRef(ref)
}
