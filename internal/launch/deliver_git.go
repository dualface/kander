package launch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

const deliverGitTimeout = 60 * time.Second

var beforeDeliverUpdateRef func()

func deliverGitCapture(ctx context.Context, dir string, args ...string) (probe.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, deliverGitTimeout)
	defer cancel()
	gitArgs := args
	if runtime.GOOS == "windows" {
		gitArgs = append([]string{"-c", "core.longpaths=true"}, args...)
	}
	env := process.GitDeterministicEnv(process.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "LC_MESSAGES=C", "LANGUAGE=")
	return probe.CaptureWithEnvDirLimit(ctx, "git", gitArgs, env, dir, 4<<20)
}

func deliverGit(ctx context.Context, dir string, args ...string) (string, error) {
	res, err := deliverGitCapture(ctx, dir, args...)
	if err != nil {
		return "", err
	}
	if res.Overflow {
		return "", errors.New("git output limit exceeded")
	}
	if res.Code != 0 {
		detail := remote.GitDiagnostic(res.Stderr)
		if detail == "" {
			detail = fmt.Sprintf("exit status %d", res.Code)
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), detail)
	}
	return strings.TrimSpace(res.Stdout), nil
}

func deliverGitAncestor(ctx context.Context, dir, ancestor, descendant string) (bool, error) {
	res, err := deliverGitCapture(ctx, dir, "merge-base", "--is-ancestor", ancestor, descendant)
	if err != nil {
		return false, err
	}
	if res.Overflow {
		return false, errors.New("git output limit exceeded")
	}
	switch res.Code {
	case 0:
		return true, nil
	case 1:
		return false, nil
	default:
		detail := remote.GitDiagnostic(res.Stderr)
		if detail == "" {
			detail = fmt.Sprintf("exit status %d", res.Code)
		}
		return false, fmt.Errorf("git merge-base --is-ancestor: %s", detail)
	}
}

func verifyDeliverOrigin(ctx context.Context, dir, expectedRemote string, checkPush bool) error {
	actual, err := deliverGit(ctx, dir, "remote", "get-url", "--all", "origin")
	if err != nil {
		return err
	}
	normalized := remote.NormalizeGitRemote(actual)
	if !api.SafeGitRemote(normalized) || normalized != expectedRemote {
		return deliverError("deliver.origin_mismatch", dir)
	}
	if checkPush {
		pushURLs, err := deliverGit(ctx, dir, "remote", "get-url", "--push", "--all", "origin")
		if err != nil {
			return err
		}
		if pushURLs != actual {
			return deliverError("deliver.origin_mismatch", dir)
		}
	}
	return nil
}

func fetchDeliverOriginTarget(ctx context.Context, dir, target string) (string, error) {
	ref := "refs/remotes/origin/" + target
	if _, err := deliverGit(ctx, dir,
		"-c", "fetch.prune=false",
		"-c", "remote.origin.prune=false",
		"-c", "fetch.pruneTags=false",
		"-c", "remote.origin.pruneTags=false",
		"fetch", "--quiet", "--no-tags", "--no-prune", "--refmap=",
		"origin", "+refs/heads/"+target+":"+ref,
	); err != nil {
		return "", err
	}
	return deliverGit(ctx, dir, "rev-parse", "--verify", ref+"^{commit}")
}

func verifyAndSyncDeliverTarget(ctx context.Context, dir, expectedRemote string, localBound bool, target, confirmCommit string) (remoteTip string, sync deliverLocalSync, synced bool, err error) {
	if localBound {
		localTip, err := deliverGit(ctx, dir, "rev-parse", "--verify", "refs/heads/"+target+"^{commit}")
		if err != nil {
			return "", deliverLocalSync{}, false, err
		}
		contained, err := deliverGitAncestor(ctx, dir, confirmCommit, localTip)
		if err != nil {
			return "", deliverLocalSync{}, false, err
		}
		if !contained {
			return "", deliverLocalSync{}, false, deliverError("deliver.target_missing_commit", target, localTip, confirmCommit)
		}
		return localTip, deliverLocalSync{Status: deliverSyncNotApplicable}, true, nil
	}

	if err := verifyDeliverOrigin(ctx, dir, expectedRemote, false); err != nil {
		return "", deliverLocalSync{}, false, err
	}
	remoteTip, err = fetchDeliverOriginTarget(ctx, dir, target)
	if err != nil {
		return "", deliverLocalSync{}, false, err
	}
	contained, err := deliverGitAncestor(ctx, dir, confirmCommit, remoteTip)
	if err != nil {
		return "", deliverLocalSync{}, false, err
	}
	if !contained {
		return "", deliverLocalSync{}, false, deliverError("deliver.target_missing_commit", "origin/"+target, remoteTip, confirmCommit)
	}

	sync, synced, err = syncLocalDeliverTarget(ctx, dir, target, remoteTip)
	return remoteTip, sync, synced, err
}

func syncLocalDeliverTarget(ctx context.Context, dir, target, remoteTip string) (deliverLocalSync, bool, error) {
	localRef := "refs/heads/" + target
	remoteRef := "refs/remotes/origin/" + target

	res, err := deliverGitCapture(ctx, dir, "rev-parse", "--verify", "--quiet", localRef+"^{commit}")
	if err != nil {
		return deliverLocalSync{}, false, err
	}
	if res.Code != 0 {
		if _, err := deliverGit(ctx, dir, "branch", "--", target, remoteRef); err != nil {
			return deliverLocalSync{Status: deliverSyncNotSynced, Reason: t("deliver.sync_branch_create_failed", target, err.Error())}, false, nil
		}
		created, err := deliverGit(ctx, dir, "rev-parse", "--verify", localRef+"^{commit}")
		if err != nil || created != remoteTip {
			reason := ""
			if err != nil {
				reason = err.Error()
			} else {
				reason = created
			}
			return deliverLocalSync{Status: deliverSyncNotSynced, Reason: t("deliver.sync_branch_create_failed", target, reason)}, false, nil
		}
		return deliverLocalSync{Status: deliverSyncSynced}, true, nil
	}

	localTip := strings.TrimSpace(res.Stdout)
	if localTip == remoteTip {
		return deliverLocalSync{Status: deliverSyncAlreadySynced}, true, nil
	}

	holders, err := findBranchWorktrees(ctx, dir, localRef)
	if err != nil {
		return deliverLocalSync{}, false, err
	}
	if len(holders) > 1 {
		return deliverLocalSync{Status: deliverSyncNotSynced, Reason: t("deliver.sync_multiple_worktrees", target)}, false, nil
	}
	if len(holders) == 1 {
		return syncCheckedOutDeliverTarget(ctx, holders[0], target, localTip, remoteRef, remoteTip)
	}
	return syncUncheckedDeliverTarget(ctx, dir, target, localRef, localTip, remoteTip)
}

func findBranchWorktrees(ctx context.Context, dir, fullRef string) ([]string, error) {
	res, err := deliverGitCapture(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	if res.Code != 0 {
		detail := remote.GitDiagnostic(res.Stderr)
		if detail == "" {
			detail = fmt.Sprintf("exit status %d", res.Code)
		}
		return nil, fmt.Errorf("git worktree list: %s", detail)
	}
	var holders []string
	var worktree string
	for field := range strings.SplitSeq(res.Stdout, "\x00") {
		if field == "" {
			worktree = ""
			continue
		}
		if path, ok := strings.CutPrefix(field, "worktree "); ok {
			worktree = path
			continue
		}
		if field == "branch "+fullRef && worktree != "" {
			holders = append(holders, worktree)
		}
	}
	return holders, nil
}

func syncCheckedOutDeliverTarget(ctx context.Context, holder, target, localTip, remoteRef, remoteTip string) (deliverLocalSync, bool, error) {
	info, err := os.Stat(holder)
	if err != nil || !info.IsDir() {
		return deliverLocalSync{Status: deliverSyncNotSynced, Worktree: holder, Reason: t("deliver.sync_worktree_inaccessible", holder)}, false, nil
	}
	for _, name := range []string{"MERGE_HEAD", "rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD", "REVERT_HEAD", "sequencer"} {
		location, err := deliverGit(ctx, holder, "rev-parse", "--path-format=absolute", "--git-path", name)
		if err != nil {
			return deliverLocalSync{Status: deliverSyncNotSynced, Worktree: holder, Reason: t("deliver.sync_worktree_inaccessible", holder)}, false, nil
		}
		if _, err := os.Stat(location); err == nil {
			return deliverLocalSync{Status: deliverSyncNotSynced, Worktree: holder, Reason: t("deliver.sync_worktree_in_progress", holder)}, false, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return deliverLocalSync{Status: deliverSyncNotSynced, Worktree: holder, Reason: t("deliver.sync_worktree_inaccessible", holder)}, false, nil
		}
	}
	statusRes, err := deliverGitCapture(ctx, holder, "--no-optional-locks", "status", "--porcelain=v1", "--untracked-files=all", "--ignore-submodules=none", "-z")
	if err != nil {
		return deliverLocalSync{}, false, err
	}
	if statusRes.Code != 0 {
		return deliverLocalSync{Status: deliverSyncNotSynced, Worktree: holder, Reason: t("deliver.sync_worktree_inaccessible", holder)}, false, nil
	}
	if statusRes.Stdout != "" {
		return deliverLocalSync{Status: deliverSyncNotSynced, Worktree: holder, Reason: t("deliver.sync_dirty_worktree", holder)}, false, nil
	}
	head, err := deliverGit(ctx, holder, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || head != localTip {
		return deliverLocalSync{Status: deliverSyncNotSynced, Worktree: holder, Reason: t("deliver.sync_ref_changed", target)}, false, nil
	}
	mergeRes, err := deliverGitCapture(ctx, holder, "merge", "--ff-only", "--no-autostash", remoteRef)
	if err != nil {
		return deliverLocalSync{}, false, err
	}
	if mergeRes.Code != 0 {
		detail := remote.GitDiagnostic(mergeRes.Stderr)
		if detail == "" {
			detail = remote.GitDiagnostic(mergeRes.Stdout)
		}
		return deliverLocalSync{Status: deliverSyncNotSynced, Worktree: holder, Reason: t("deliver.sync_ff_failed", target, detail)}, false, nil
	}
	after, err := deliverGit(ctx, holder, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || after != remoteTip {
		return deliverLocalSync{Status: deliverSyncNotSynced, Worktree: holder, Reason: t("deliver.sync_ff_failed", target, after)}, false, nil
	}
	return deliverLocalSync{Status: deliverSyncSynced, Worktree: holder}, true, nil
}

func syncUncheckedDeliverTarget(ctx context.Context, dir, target, localRef, localTip, remoteTip string) (deliverLocalSync, bool, error) {
	ancestor, err := deliverGitAncestor(ctx, dir, localTip, remoteTip)
	if err != nil {
		return deliverLocalSync{}, false, err
	}
	if !ancestor {
		return deliverLocalSync{Status: deliverSyncNotSynced, Reason: t("deliver.sync_not_ancestor", target)}, false, nil
	}
	if beforeDeliverUpdateRef != nil {
		beforeDeliverUpdateRef()
	}
	updateRes, err := deliverGitCapture(ctx, dir, "update-ref", localRef, remoteTip, localTip)
	if err != nil {
		return deliverLocalSync{}, false, err
	}
	if updateRes.Code != 0 {
		return deliverLocalSync{Status: deliverSyncNotSynced, Reason: t("deliver.sync_ref_changed", target)}, false, nil
	}
	after, err := deliverGit(ctx, dir, "rev-parse", "--verify", localRef+"^{commit}")
	if err != nil || after != remoteTip {
		return deliverLocalSync{Status: deliverSyncNotSynced, Reason: t("deliver.sync_ref_changed", target)}, false, nil
	}
	return deliverLocalSync{Status: deliverSyncSynced}, true, nil
}

type remoteTaskBranch struct {
	ref    string
	branch string
	commit string
}

func cleanupDeliverRemoteBranches(ctx context.Context, dir, expectedRemote, projectID, taskID, target, remoteTip string) (deleted []string, kept []deliverKeptBranch, err error) {
	deleted = []string{}
	kept = []deliverKeptBranch{}
	if err := verifyDeliverOrigin(ctx, dir, expectedRemote, true); err != nil {
		return deleted, kept, err
	}
	prefix := "refs/heads/kander-task/" + projectID + "/" + taskID + "/"
	out, err := deliverGit(ctx, dir, "ls-remote", "--heads", "origin", prefix+"*")
	if err != nil {
		return deleted, kept, err
	}
	var listed []remoteTaskBranch
	for line := range strings.Lines(out) {
		sha, ref, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || !strings.HasPrefix(ref, prefix) || !api.CommitSHA(sha) {
			continue
		}
		listed = append(listed, remoteTaskBranch{
			ref:    ref,
			branch: strings.TrimPrefix(ref, "refs/heads/"),
			commit: sha,
		})
	}
	slices.SortFunc(listed, func(a, b remoteTaskBranch) int { return strings.Compare(a.ref, b.ref) })

	for _, item := range listed {
		if !hasLocalCommit(ctx, dir, item.commit) {
			fetchRes, fetchErr := deliverGitCapture(ctx, dir,
				"-c", "fetch.prune=false",
				"-c", "remote.origin.prune=false",
				"-c", "fetch.pruneTags=false",
				"-c", "remote.origin.pruneTags=false",
				"fetch", "--quiet", "--no-tags", "--no-prune", "--refmap=",
				"origin", item.ref,
			)
			if fetchErr != nil || fetchRes.Code != 0 || !hasLocalCommit(ctx, dir, item.commit) {
				kept = append(kept, deliverKeptBranch{
					Branch: item.branch,
					Commit: item.commit,
					Reason: t("deliver.kept_fetch_failed"),
				})
				continue
			}
		}
		contained, ancErr := deliverGitAncestor(ctx, dir, item.commit, remoteTip)
		if ancErr != nil || !contained {
			kept = append(kept, deliverKeptBranch{
				Branch: item.branch,
				Commit: item.commit,
				Reason: t("deliver.kept_not_contained", target),
			})
			continue
		}
		pushRes, pushErr := deliverGitCapture(ctx, dir, "push", "--porcelain", "--force-with-lease="+item.ref+":"+item.commit, "origin", ":"+item.ref)
		if pushErr != nil {
			return deleted, kept, pushErr
		}
		if pushRes.Code == 0 {
			deleted = append(deleted, item.branch)
			continue
		}
		recheck, recheckErr := deliverGit(ctx, dir, "ls-remote", "--heads", "origin", item.ref)
		if recheckErr == nil {
			if recheck == "" {
				continue
			}
			curSHA, _, ok := strings.Cut(strings.TrimSpace(recheck), "\t")
			if ok && curSHA != item.commit {
				kept = append(kept, deliverKeptBranch{
					Branch: item.branch,
					Commit: curSHA,
					Reason: t("deliver.kept_moved_concurrently"),
				})
				continue
			}
		}
		detail := remote.GitDiagnostic(pushRes.Stderr)
		if detail == "" {
			detail = fmt.Sprintf("exit status %d", pushRes.Code)
		}
		return deleted, kept, fmt.Errorf("git push --delete origin %s: %s", item.branch, detail)
	}
	return deleted, kept, nil
}

func hasLocalCommit(ctx context.Context, dir, sha string) bool {
	res, err := deliverGitCapture(ctx, dir, "cat-file", "-e", sha+"^{commit}")
	return err == nil && res.Code == 0
}

func resolveDeliverViaCommit(ctx context.Context, dir, taskID, rawVia string) (string, error) {
	if rawVia == "" || strings.HasPrefix(rawVia, "-") || strings.ContainsAny(rawVia, " \t\r\n\x00") {
		return "", deliverError("deliver.via_commit_not_found", taskID, rawVia)
	}
	resolved, err := deliverGit(ctx, dir, "rev-parse", "--verify", "--quiet", rawVia+"^{commit}")
	if err != nil || !api.CommitSHA(resolved) {
		return "", deliverError("deliver.via_commit_not_found", taskID, rawVia)
	}
	return resolved, nil
}
