package remote

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientgcremoval"
)

type gcRemoval struct {
	Schema      int    `json:"schema"`
	Repository  string `json:"repository"`
	Path        string `json:"path"`
	Branch      string `json:"branch"`
	Tip         string `json:"tip"`
	ExecutionID string `json:"execution_id"`
	Generation  uint64 `json:"generation"`
}

func (r *gcRun) removalPath(task string, generation uint64) string {
	return filepath.Join(r.root, "gc-removals", task, fmt.Sprintf("g%d.json", generation))
}

func (r *gcRun) removeWorktree(ctx context.Context, w gcWorktree, repo string, repos map[string]*gcRepository) bool {
	tip, err := r.git(ctx, repo, "rev-parse", "--verify", "refs/heads/"+w.intent.Branch+"^{commit}")
	if err != nil {
		r.report.Worktrees.keep(w.id, err.Error())
		return false
	}

	if tip != w.tip {
		r.report.Worktrees.keep(w.id, config.Text("gc.client_tip_changed", w.tip, tip))
		return false
	}

	st, ok := stepClientGCRemoval(clientgcremoval.Initial(clientGCRemovalParams), clientgcremoval.WriteRecord{LockHeld: true})
	if !ok {
		r.report.Worktrees.keep(w.id, config.Text("gc.client_step_refused"))
		return false
	}
	removed, ok := stepClientGCRemoval(st, clientgcremoval.RemoveWorktreeDir{UnregisteredNow: true, LockHeld: true})
	if !ok || (r.opts.DryRun && !planRemovalTail(removed)) {
		r.report.Worktrees.keep(w.id, config.Text("gc.client_step_refused"))
		return false
	}
	if r.opts.DryRun {
		return true
	}
	record := gcRemoval{Schema: 1, Repository: repo, Path: w.intent.Path, Branch: w.intent.Branch, Tip: tip, ExecutionID: w.intent.ExecutionID, Generation: w.intent.Generation}
	path := r.removalPath(w.task, w.intent.Generation)
	err = fs.EnsurePrivateDirectory(r.s.Home, filepath.Dir(path), true)
	if err == nil {
		err = writeJSONLine(r.s.Home, path, record)
	}
	if err != nil {
		r.report.Worktrees.keep(w.id, err.Error())
		return false
	}
	if _, err := r.git(ctx, repo, "worktree", "remove", w.intent.Path); err != nil {

		exists, statErr := fs.DirectoryExists(w.anchor, w.intent.Path)
		switch {
		case statErr != nil:
			r.report.Worktrees.keep(w.id, errors.Join(err, statErr).Error())
			return false
		case exists:
			r.report.Worktrees.keep(w.id, err.Error())
			if _, dropOk := stepClientGCRemoval(st, clientgcremoval.DropStaleRecord{LockHeld: true, DryRun: r.opts.DryRun}); dropOk {
				if _, rmErr := fs.RemoveRegularFileIfExists(r.s.Home, path); rmErr != nil {
					r.fail(rmErr)
				}
			}
			return false
		}

		r.fail(err)
		registered, prunable, regErr := r.worktreeRegistration(ctx, repo, w.intent.Path)
		if regErr != nil {
			r.report.Worktrees.keep(w.id, config.Text("gc.client_registration_unknown", w.intent.Path, regErr.Error()))
			return false
		}
		st, ok = stepClientGCRemoval(st, clientgcremoval.RemoveWorktreeDir{UnregisteredNow: !registered, LockHeld: true})
		if !ok {
			r.report.Worktrees.keep(w.id, config.Text("gc.client_step_refused"))
			return false
		}
		if registered && !prunable {
			st, ok = stepClientGCRemoval(st, clientgcremoval.ObservePinned{})
			if !ok {
				r.report.Worktrees.keep(w.id, config.Text("gc.client_step_refused"))
				return false
			}
		}
		var reason string
		st, reason = r.unregisterWithState(ctx, repo, w.intent.Path, repos[repo], st)
		if reason != "" {
			r.report.Worktrees.keep(w.id, reason)
			return false
		}
	} else {
		st = removed
		repos[repo].pruned = true
	}
	if r.finishRemovalWithState(ctx, w.task, record, path, st) && w.main != "" {
		r.removeEmptyDirectoryAt(w.main, filepath.Dir(filepath.Clean(w.intent.Path)))
	}
	return true
}

func (r *gcRun) unregisterWithState(ctx context.Context, repo, path string, cache *gcRepository, st clientgcremoval.State) (clientgcremoval.State, string) {
	var pruneErr error
	if !r.opts.DryRun {
		if _, allowed := stepClientGCRemoval(st, clientgcremoval.PruneRegistration{
			LockHeld:        true,
			DryRun:          false,
			StillRegistered: false,
			StillPrunable:   false,
		}); allowed {
			_, pruneErr = r.git(ctx, repo, "worktree", "prune")
			if pruneErr == nil && cache != nil {
				cache.pruned = false
			}
			registered, prunable, err := r.worktreeRegistration(ctx, repo, path)
			if err != nil {
				return st, config.Text("gc.client_registration_unknown", path, errors.Join(pruneErr, err).Error())
			}
			next, ok := stepClientGCRemoval(st, clientgcremoval.PruneRegistration{
				LockHeld:        true,
				DryRun:          false,
				StillRegistered: registered,
				StillPrunable:   prunable,
			})
			if !ok {
				return st, config.Text("gc.client_step_refused")
			}
			st = next
		}
	}
	if r.opts.DryRun {
		_, allowed := stepClientGCRemoval(st, clientgcremoval.UnregisterDryRunCheck{})
		if !allowed || !clientgcremoval.DryRunUnregisterAllows(st, clientGCRemovalParams) {
			return st, errors.Join(errors.New(config.Text("gc.client_still_registered", path)), pruneErr).Error()
		}
		return st, ""
	}
	if !clientgcremoval.CanFinishRemoval(st, clientGCRemovalParams) {
		return st, errors.Join(errors.New(config.Text("gc.client_still_registered", path)), pruneErr).Error()
	}
	return st, ""
}

func (r *gcRun) worktreeRegistration(ctx context.Context, repo, path string) (registered, prunable bool, err error) {
	listing, err := r.git(ctx, repo, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return false, false, err
	}
	for line := range strings.SplitSeq(listing, "\x00") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			if registered {
				return true, prunable, nil
			}
			registered = filepath.Clean(strings.TrimPrefix(line, "worktree ")) == filepath.Clean(path)
		case registered && (line == "prunable" || strings.HasPrefix(line, "prunable ")):
			prunable = true
		}
	}
	return registered, prunable, nil
}

func planRemovalTail(st clientgcremoval.State) bool {
	if st.Reg == clientgcremoval.RegStatusPrunable {
		next, ok := stepClientGCRemoval(st, clientgcremoval.PruneRegistration{LockHeld: true})
		if !ok {
			return false
		}
		st = next
	}
	for _, event := range []clientgcremoval.Event{
		clientgcremoval.DeleteBranch{LockHeld: true}, clientgcremoval.RemoveIntent{LockHeld: true}, clientgcremoval.RemoveRecord{LockHeld: true},
	} {
		next, ok := stepClientGCRemoval(st, event)
		if !ok {
			return false
		}
		st = next
	}
	return clientgcremoval.IsConverged(st, clientGCRemovalParams)
}

func (r *gcRun) finishRemovalWithState(ctx context.Context, task string, record gcRemoval, path string, st clientgcremoval.State) bool {
	ref := "refs/heads/" + record.Branch
	current, err := r.git(ctx, record.Repository, "for-each-ref", "--format=%(objectname)", ref)
	switch {
	case err != nil:
		r.report.Branches.keep(record.Branch, err.Error())
		return false
	case current == "":

		if r.opts.DryRun {
			return false
		}
		nextBranch, ok := stepClientGCRemoval(st, clientgcremoval.ObserveBranchGone{})
		if !ok {
			r.report.Branches.keep(record.Branch, config.Text("gc.client_still_registered", record.Path))
			return false
		}
		st = nextBranch
	case current != record.Tip:
		next, ok := stepClientGCRemoval(st, clientgcremoval.BranchMoved{})
		if !ok {
			r.report.Branches.keep(record.Branch, config.Text("gc.client_step_refused"))
			return false
		}
		st = next
		r.report.Branches.keep(record.Branch, config.Text("gc.client_branch_moved", record.Tip, current))
	case r.opts.DryRun:
		if !planRemovalTail(st) {
			r.report.Branches.keep(record.Branch, config.Text("gc.client_step_refused"))
			return false
		}
		r.report.Branches.add(0)
	default:
		nextBranch, ok := stepClientGCRemoval(st, clientgcremoval.DeleteBranch{LockHeld: true, DryRun: false})
		if !ok {
			r.report.Branches.keep(record.Branch, config.Text("gc.client_still_registered", record.Path))
			return false
		}
		if _, err := r.git(ctx, record.Repository, "update-ref", "-d", ref, record.Tip); err != nil {
			r.report.Branches.keep(record.Branch, err.Error())
			return false
		}
		st = nextBranch
		r.report.Branches.add(0)
	}
	if r.opts.DryRun {
		return false
	}
	intent := filepath.Join(r.root, "worktree-intents", task, fmt.Sprintf("g%d.json", record.Generation))
	intentExists, err := fs.RegularFileExists(r.s.Home, intent)
	if err != nil {
		r.fail(err)
		return false
	}
	if intentExists {
		nextIntent, ok := stepClientGCRemoval(st, clientgcremoval.RemoveIntent{LockHeld: true, DryRun: false})
		if !ok {
			r.report.Branches.keep(record.Branch, config.Text("gc.client_step_refused"))
			return false
		}
		if _, err := fs.RemoveRegularFileIfExists(r.s.Home, intent); err != nil {
			r.fail(err)
			return false
		}
		st = nextIntent
	} else {
		nextIntent, ok := stepClientGCRemoval(st, clientgcremoval.ObserveIntentGone{})
		if !ok {
			r.report.Branches.keep(record.Branch, config.Text("gc.client_step_refused"))
			return false
		}
		st = nextIntent
	}
	nextRecord, ok := stepClientGCRemoval(st, clientgcremoval.RemoveRecord{LockHeld: true, DryRun: false})
	if !ok {
		r.report.Branches.keep(record.Branch, config.Text("gc.client_step_refused"))
		return false
	}
	if _, err := fs.RemoveRegularFileIfExists(r.s.Home, path); err != nil {
		r.fail(err)
		return false
	}
	st = nextRecord
	return clientgcremoval.IsConverged(st, clientGCRemovalParams)
}

func (r *gcRun) resumeRemovals(ctx context.Context, repos map[string]*gcRepository) {
	dir := filepath.Join(r.root, "gc-removals")
	tasks, complete := r.listTaskDirectories(dir, true)
	r.localKnown = r.localKnown && complete
	for _, task := range tasks {
		r.resumeTaskRemovals(ctx, task, repos)
	}
}

func (r *gcRun) resumeTaskRemovals(ctx context.Context, task string, repos map[string]*gcRepository) {
	dir := filepath.Join(r.root, "gc-removals", task)
	entries, err := fs.ListDirectory(r.s.Home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		r.fail(err)
		r.unsure[task] = true
		return
	}
	for _, entry := range entries {
		generation, ok := intentGeneration(entry)
		if !ok && strings.HasPrefix(entry.Name, "g") && strings.HasSuffix(entry.Name, ".json") {
			r.unsure[task] = true
		}
		if ok {
			r.resumeRemoval(ctx, task, generation, filepath.Join(dir, entry.Name), repos)
		}
	}
	if !r.opts.DryRun {
		r.removeEmptyDirectory(dir)
	}
}

func (r *gcRun) resumeRemoval(ctx context.Context, task string, generation uint64, path string, repos map[string]*gcRepository) {
	id := fmt.Sprintf("%s/g%d", task, generation)
	keptWorktrees, keptBranches := len(r.report.Worktrees.Kept), len(r.report.Branches.Kept)
	defer func() {
		if len(r.report.Worktrees.Kept) > keptWorktrees || len(r.report.Branches.Kept) > keptBranches {
			r.unsure[task] = true
			if r.blockedRemovals == nil {
				r.blockedRemovals = make(map[string]bool)
			}
			r.blockedRemovals[id] = true
		}
	}()
	record, err := readJSON[gcRemoval](r.s.Home, path)
	var anchor, main string
	located := false
	if err == nil {
		anchor, main, located = r.worktreeLocation(task, generation, record.Path)
	}
	expected := filepath.Clean(record.Path)

	recordValid := err == nil && record.Schema == 1 && record.Generation == generation && located &&
		(main == "" || filepath.Clean(record.Repository) == main) &&
		api.KnownExecutionBranch(record.Branch, r.s.Info.ID, task, generation) && api.CommitSHA(record.Tip) &&
		api.ValidIdentity(record.ExecutionID) && filepath.IsAbs(record.Repository)

	if !recordValid {
		r.report.Worktrees.keep(id, config.Text("gc.client_removal_damaged", path))
		return
	}
	lockPath := filepath.Join(credentialDir(r.s.Home, r.s.ServerURL, r.s.Info.ID, task), "worktree-"+record.ExecutionID+".lock")
	release, held, err := r.tryLock(lockPath)
	if err != nil {
		r.report.Worktrees.keep(id, err.Error())
		return
	}
	if !held {
		r.report.Worktrees.keep(id, config.Text("gc.client_locked", lockPath))
		return
	}
	defer func() {
		if err := release(); err != nil {
			r.fail(err)
		}
	}()
	exists, err := fs.DirectoryExists(anchor, expected)
	if err != nil {
		r.report.Worktrees.keep(id, err.Error())
		return
	}
	if exists {
		st := projectClientGCRemovalRestartState(true, clientgcremoval.RegStatusRegistered)
		if _, ok := stepClientGCRemoval(st, clientgcremoval.PreflightResume{RecordValid: recordValid, LockHeld: held}); !ok {
			r.report.Worktrees.keep(id, config.Text("gc.client_step_refused"))
			return
		}
		if _, ok := stepClientGCRemoval(st, clientgcremoval.DropStaleRecord{LockHeld: held}); !ok {
			r.report.Worktrees.keep(id, config.Text("gc.client_step_refused"))
			return
		}
		if !r.opts.DryRun {
			if _, err := fs.RemoveRegularFileIfExists(r.s.Home, path); err != nil {
				r.report.Worktrees.keep(id, err.Error())
			}
		}
		return
	}
	_, repoErr := r.git(ctx, record.Repository, "rev-parse", "--git-common-dir")
	if _, preOk := stepClientGCRemoval(projectClientGCRemovalRestartState(false, clientgcremoval.RegStatusPrunable), clientgcremoval.PreflightResume{
		RecordValid: recordValid,
		LockHeld:    held,
		RepoOk:      repoErr == nil,
	}); !preOk {
		if repoErr != nil {
			r.report.Branches.keep(record.Branch, repoErr.Error())
		} else {
			r.report.Worktrees.keep(id, config.Text("gc.client_removal_damaged", path))
		}
		return
	}
	registered, prunable, regErr := r.worktreeRegistration(ctx, record.Repository, record.Path)
	if regErr != nil {
		r.report.Worktrees.keep(id, config.Text("gc.client_registration_unknown", record.Path, regErr.Error()))
		return
	}
	st := projectClientGCRemovalRestartState(false, clientGCRemovalRegStatus(registered, prunable))
	var reason string
	st, reason = r.unregisterWithState(ctx, record.Repository, record.Path, repos[record.Repository], st)
	if reason != "" {
		r.report.Worktrees.keep(id, reason)
		return
	}
	r.work = true
	if r.finishRemovalWithState(ctx, task, record, path, st) {
		if !r.opts.DryRun {
			r.removed = append(r.removed, ReclaimedWorktree{ID: id, Path: record.Path})
		}
		if main != "" {
			r.removeEmptyDirectoryAt(main, filepath.Dir(expected))
		}
	}
}
