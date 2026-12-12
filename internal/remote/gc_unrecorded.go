package remote

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

// collectUnrecordedWorktrees keeps and reports the task worktrees of terminal
// cards that no intent record names: Kander cannot tell where they came from,
// so it never removes them. It looks below the main worktree of
// opts.ScanCheckout for worktrees Git registers on this project's task branch.
func (r *gcRun) collectUnrecordedWorktrees(ctx context.Context) {
	if r.opts.ScanCheckout == "" {
		return
	}
	listing, err := r.git(ctx, r.opts.ScanCheckout, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		// A failed scan is not evidence that the registration list is empty.
		r.localKnown = false
		return
	}
	var main, path string
	var found []GCEntry
	for line := range strings.SplitSeq(listing, "\x00") {
		if value, ok := strings.CutPrefix(line, "worktree "); ok {
			path = filepath.Clean(value)
			if main == "" {
				main = path
			}
			continue
		}
		branch, ok := strings.CutPrefix(line, "branch refs/heads/")
		if !ok {
			continue
		}
		task, generation, ok := r.unrecordedCandidate(main, path, branch)
		if !ok {
			continue
		}
		intent := filepath.Join(r.root, "worktree-intents", task, fmt.Sprintf("g%d.json", generation))
		recorded, err := fs.RegularFileExists(r.s.Home, intent)
		if err != nil {
			r.unsure[task] = true
			r.fail(err)
			continue
		}
		if recorded {
			continue
		}
		if exists, err := fs.DirectoryExists(main, path); err != nil || !exists {
			if err != nil {
				r.unsure[task] = true
				r.fail(err)
			}
			continue
		}
		// A kept worktree also keeps the evidence refs of a terminated card.
		r.unsure[task] = true
		found = append(found, GCEntry{ID: fmt.Sprintf("%s/g%d", task, generation), Reason: config.Text("gc.client_no_intent", path)})
	}
	slices.SortFunc(found, func(a, b GCEntry) int { return strings.Compare(a.ID, b.ID) })
	r.report.Worktrees.Kept = append(r.report.Worktrees.Kept, found...)
}

// unrecordedCandidate reads a registered worktree as the task worktree of a
// terminal card: <main>/worktrees/<task>/g<n> on that generation's task branch.
func (r *gcRun) unrecordedCandidate(main, path, branch string) (task string, generation uint64, ok bool) {
	digits, ok := strings.CutPrefix(filepath.Base(path), "g")
	if !ok || digits == "" || strings.Trim(digits, "0123456789") != "" {
		return "", 0, false
	}
	generation, err := strconv.ParseUint(digits, 10, 64)
	if err != nil || generation == 0 {
		return "", 0, false
	}
	task = filepath.Base(filepath.Dir(path))
	if !api.ValidIdentity(task) {
		return "", 0, false
	}
	if _, terminal := r.terminalTask(task); !terminal {
		return "", 0, false
	}
	if path != filepath.Join(main, worktreesDir, task, filepath.Base(path)) || branch != api.ExecutionBranch(r.s.Info.ID, task, generation) {
		return "", 0, false
	}
	return task, generation, true
}
