package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
)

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
	// Constrain the GC fetch to its one tracking ref.
	if _, err := t.git(ctx, dir, "-c", "fetch.prune=false", "-c", "remote.origin.prune=false", "-c", "fetch.pruneTags=false", "-c", "remote.origin.pruneTags=false",
		"fetch", "--quiet", "--no-tags", "--no-prune", "--refmap=", "origin", "+refs/heads/"+target+":"+ref); err != nil {
		return "", err
	}
	return t.git(ctx, dir, "rev-parse", "--verify", ref+"^{commit}")
}

func verifiedRemote(ctx context.Context, dir, expected string) error {
	actual, err := gitCommand(ctx, dir, "remote", "get-url", "origin")
	if err != nil {
		return err
	}
	if !api.SafeGitRemote(actual) || actual != expected {
		return errors.New(config.Text("remote.git_remote_mismatch"))
	}
	// A separate push URL would send work to another repository.
	push, err := gitCommand(ctx, dir, "remote", "get-url", "--push", "origin")
	if err != nil {
		return err
	}
	if push != actual {
		return errors.New(config.Text("remote.git_push_remote_mismatch"))
	}
	return nil
}

// fetchOrigin fetches one ref name or SHA from origin without tags.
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

// remoteServes proves that the common remote itself holds a commit. A plain
// fetch succeeds without contact when the object is already in the clone. The
// negotiation asks the remote through the clone's own origin and prints every
// commit of the negotiation tip that the remote acknowledges; the commit itself
// is listed only when the remote has it. Negotiation needs protocol version 2,
// so a failure falls back to fetching the one commit into a scratch repository.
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

func scratchServes(ctx context.Context, dir, remote, commit string) error {
	url, err := absoluteRemote(ctx, dir, remote)
	if err != nil {
		return err
	}
	scratch, err := os.MkdirTemp("", "kander-remote-probe-")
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

// absoluteRemote resolves a relative local remote against the work tree, where
// git itself resolves it, so a scratch repository reads the same repository.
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

// singlePushRemote refuses a checkout whose origin pushes anywhere besides the
// registered remote: git push sends a deletion to every push URL of origin.
func singlePushRemote(ctx context.Context, dir, expected string) error {
	urls, err := gitCommand(ctx, dir, "remote", "get-url", "--push", "--all", "origin")
	if err != nil {
		return err
	}
	if urls != expected {
		return errors.New(config.Text("remote.git_push_remote_mismatch"))
	}
	return nil
}

// ReadRef inspects a binding candidate by its URL, including an old origin
// that is no longer configured in the checkout. It never fetches objects.
func (t originTransport) ReadRef(ctx context.Context, dir, ref string) (string, error) {
	if !api.SafeGitRemote(t.expected) {
		return "", errors.New(config.Text("remote.git_unsafe_origin"))
	}
	target, err := absoluteRemote(ctx, dir, t.expected)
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
