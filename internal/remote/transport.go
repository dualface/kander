package remote

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
)

type gitRunner func(context.Context, string, ...string) (string, error)

type gitTransport interface {
	Verify(context.Context, string) error
	VerifyDeletion(context.Context, string) error
	ListRefs(context.Context, string, ...string) (string, error)
	CreateRef(context.Context, string, string, string, bool) error
	UpdateRef(context.Context, string, string, string, string) error
	DeleteRefs(context.Context, string, []string) error
	FetchObject(context.Context, string, string) error
	Serves(context.Context, string, string) error
	FetchTarget(context.Context, string, string) (string, error)
}

func (s *Session) transport() gitTransport {
	return s.newTransport(gitCommand)
}

func (s *Session) newTransport(run gitRunner) gitTransport {
	if api.IsLocalRemote(s.Info.Remote) {
		return localTransport{expected: s.Info.Remote, home: s.Home, runGit: run}
	}
	return originTransport{expected: s.Info.Remote, git: run}
}

func observeTransportRef(ctx context.Context, t gitTransport, dir, ref, commit string) (bool, error) {
	text, err := t.ListRefs(ctx, dir, ref)
	if err != nil {
		return false, err
	}
	if text == "" {
		return false, nil
	}
	if text != commit+"\t"+ref {
		if _, ok := t.(localTransport); ok {
			return false, localGitFailure("git_ref_conflict")
		}
		return false, errors.New(config.Text("remote.git_ref_conflict"))
	}
	return true, nil
}

func (s *Session) transportFailure(id string, args ...any) error {
	if api.IsLocalRemote(s.Info.Remote) {
		return localGitFailure(id, args...)
	}
	return errors.New(config.Text("remote."+id, args...))
}

const localEvidencePrefix = "refs/kander/evidence/"

const logicalEvidencePrefix = "refs/heads/kander/"

const zeroCommit = "0000000000000000000000000000000000000000"

type localTransport struct {
	expected, home string
	runGit         gitRunner
}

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

func (s *Session) LocalEvidenceRef(ref string) string {
	if !api.IsLocalRemote(s.Info.Remote) || ref == "" {
		return ""
	}
	return localPhysicalRef(ref)
}

type originTransport struct {
	expected string
	git      gitRunner
}

func (t originTransport) Verify(ctx context.Context, dir string) error {
	return verifiedRemote(ctx, dir, t.expected)
}

func (t originTransport) VerifyDeletion(ctx context.Context, dir string) error {
	return singlePushRemote(ctx, dir, t.expected)
}

func (t originTransport) ListRefs(ctx context.Context, dir string, patterns ...string) (string, error) {
	return t.git(ctx, dir, append([]string{"ls-remote", "--refs", "origin"}, patterns...)...)
}

func (t originTransport) CreateRef(ctx context.Context, dir, ref, commit string, lease bool) error {
	args := []string{"push", "--porcelain"}
	if lease {
		args = append(args, "--force-with-lease="+ref+":")
	}
	_, err := t.git(ctx, dir, append(args, "origin", commit+":"+ref)...)
	return err
}

func (t originTransport) UpdateRef(ctx context.Context, dir, ref, commit, expected string) error {
	_, err := t.git(ctx, dir, "push", "--porcelain", "--force-with-lease="+ref+":"+expected, "origin", commit+":"+ref)
	return err
}

func (t originTransport) DeleteRefs(ctx context.Context, dir string, refs []string) error {
	_, err := t.git(ctx, dir, append([]string{"push", "--porcelain", "--delete", "origin"}, refs...)...)
	return err
}

func (t originTransport) FetchObject(ctx context.Context, dir, target string) error {
	return fetchOrigin(ctx, dir, target)
}

func (t originTransport) Serves(ctx context.Context, dir, commit string) error {
	return remoteServes(ctx, dir, t.expected, commit)
}

func (t originTransport) FetchTarget(ctx context.Context, dir, target string) (string, error) {
	ref := "refs/remotes/origin/" + target

	if _, err := t.git(ctx, dir, "-c", "fetch.prune=false", "-c", "remote.origin.prune=false", "-c", "fetch.pruneTags=false", "-c", "remote.origin.pruneTags=false",
		"fetch", "--quiet", "--no-tags", "--no-prune", "--refmap=", "origin", "+refs/heads/"+target+":"+ref); err != nil {
		return "", err
	}
	return t.git(ctx, dir, "rev-parse", "--verify", ref+"^{commit}")
}

func verifiedRemote(ctx context.Context, dir, expected string) error {
	actual, err := gitCommand(ctx, dir, "remote", "get-url", "--all", "origin")
	if err != nil {
		return err
	}
	normalized := NormalizeGitRemote(actual)
	if !api.SafeGitRemote(normalized) || normalized != expected {
		return errors.New(config.Text("remote.git_remote_mismatch"))
	}

	push, err := gitCommand(ctx, dir, "remote", "get-url", "--push", "--all", "origin")
	if err != nil {
		return err
	}
	if push != actual {
		return errors.New(config.Text("remote.git_push_remote_mismatch"))
	}
	return nil
}

func fetchOrigin(ctx context.Context, dir, target string) error {
	memo, _ := ctx.Value(fetchOnceKey{}).(*fetchMemo)
	key := dir + "\x00" + target
	if memo != nil {
		memo.mu.Lock()
		done := memo.done[key]
		memo.mu.Unlock()
		if done {
			return nil
		}
	}
	if _, err := gitCommand(ctx, dir, "fetch", "--no-tags", "origin", target); err != nil {
		return err
	}
	if memo != nil {
		memo.mu.Lock()
		memo.done[key] = true
		memo.mu.Unlock()
	}
	return nil
}

func remoteServes(ctx context.Context, dir, remote, commit string) error {
	acknowledged, err := gitCommand(ctx, dir, "fetch", "--negotiate-only", "--negotiation-tip="+commit, "origin")
	if err != nil {
		return scratchServes(ctx, dir, remote, commit)
	}
	if !slices.Contains(strings.Fields(acknowledged), commit) {
		return integrationFailure("remote.git_commit_unavailable")
	}
	return nil
}

func originFetchURL(ctx context.Context, run gitRunner, dir, expected string) string {
	actual, err := run(ctx, dir, "remote", "get-url", "--all", "origin")
	if err != nil || !api.SafeGitRemote(expected) {
		return expected
	}
	if NormalizeGitRemote(actual) == expected {
		return actual
	}
	return expected
}

func scratchServes(ctx context.Context, dir, remote, commit string) error {
	url, err := absoluteRemote(ctx, dir, originFetchURL(ctx, gitCommand, dir, remote))
	if err != nil {
		return err
	}
	scratch, err := process.CreateChildTempDir("kander-remote-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	if _, err := gitCommand(ctx, scratch, "init", "-q", "--bare"); err != nil {
		return err
	}
	_, err = gitCommand(ctx, scratch, "fetch", "-q", "--no-tags", "--depth=1", url, commit)
	return err
}

func absoluteRemote(ctx context.Context, dir, remote string) (string, error) {
	if strings.Contains(remote, "://") || filepath.IsAbs(remote) {
		return remote, nil
	}
	if host, _, scp := strings.Cut(remote, ":"); scp && host != "" && !strings.Contains(host, "/") {
		return remote, nil
	}
	top, err := gitCommand(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return filepath.Join(top, remote), nil
}

func singlePushRemote(ctx context.Context, dir, expected string) error {
	urls, err := gitCommand(ctx, dir, "remote", "get-url", "--push", "--all", "origin")
	if err != nil {
		return err
	}
	normalized := NormalizeGitRemote(urls)
	if !api.SafeGitRemote(normalized) || normalized != expected {
		return errors.New(config.Text("remote.git_push_remote_mismatch"))
	}
	return nil
}

func (t originTransport) ReadRef(ctx context.Context, dir, ref string) (string, error) {
	if !api.SafeGitRemote(t.expected) {
		return "", errors.New(config.Text("remote.git_unsafe_origin"))
	}
	target, err := absoluteRemote(ctx, dir, originFetchURL(ctx, t.git, dir, t.expected))
	if err != nil {
		return "", err
	}
	text, err := t.git(ctx, dir, "ls-remote", "--refs", "--", target, ref)
	if err != nil {
		return "", err
	}
	sha, name, found := strings.Cut(text, "\t")
	if !found || name != ref || !api.CommitSHA(sha) {
		return "", errors.New(config.Text("remote.rebind_ref_unavailable"))
	}
	return sha, nil
}

type fetchOnceKey struct{}

type fetchMemo struct {
	mu   sync.Mutex
	done map[string]bool
}

func WithFetchOnce(ctx context.Context) context.Context {
	return context.WithValue(ctx, fetchOnceKey{}, &fetchMemo{done: map[string]bool{}})
}
