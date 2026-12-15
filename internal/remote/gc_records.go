package remote

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientgcadmission"
)

func (r *gcRun) collectReviewRuntime(ctx context.Context) {
	dir := filepath.Join(r.root, "review-runtime")
	entries, err := fs.ListDirectory(r.s.Home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		r.fail(err)
		return
	}
	for _, entry := range entries {
		if entry.Kind == fs.KindDirectory && board.ValidReviewID(entry.Name) {
			r.collectRuntime(ctx, entry.Name, filepath.Join(dir, entry.Name))
		}
	}
}

func (r *gcRun) collectRuntime(ctx context.Context, id, dir string) {

	stablePath := dir + ".lock"
	releaseStable, held, err := r.tryLock(stablePath)
	if err != nil {
		r.report.ReviewRuntime.keep(id, err.Error())
		return
	}
	if held {
		defer r.releaseLock(releaseStable)
	}
	stable, ok := gcBegin(clientgcadmission.StableLock{Held: held})
	if !ok {
		r.report.ReviewRuntime.keep(id, config.Text("gc.client_locked", stablePath))
		return
	}
	lockPath := filepath.Join(dir, "runtime.lock")
	release, held, err := r.tryLock(lockPath)
	if err != nil {
		r.report.ReviewRuntime.keep(id, err.Error())
		return
	}
	locked, ok := clientgcadmission.Step(stable, clientgcadmission.RuntimeLock{Held: held}, clientgcadmission.Params{})
	if !ok {
		if held {
			r.releaseLock(release)
		}
		r.report.ReviewRuntime.keep(id, config.Text("gc.client_locked", lockPath))
		return
	}
	remove, reason, err := r.runtimeDone(ctx, id, dir, locked)
	if err != nil || !remove {
		r.releaseLock(release)
		switch {
		case err != nil:
			r.fail(fmt.Errorf("%s: %w", id, err))
		case reason != "":
			r.report.ReviewRuntime.keep(id, reason)
		}
		return
	}
	size := treeSize(dir)
	if r.opts.DryRun {
		r.report.ReviewRuntime.add(size)
		r.releaseLock(release)
		return
	}
	err = r.removeRuntimeContents(dir)
	r.releaseLock(release)
	if err == nil {
		_, err = fs.RemoveRegularFileIfExists(r.s.Home, lockPath)
	}
	if err == nil {
		_, err = fs.RemoveEmptyDirectoryIfExists(r.s.Home, dir)
	}
	if err != nil {
		r.report.ReviewRuntime.keep(id, config.Text("gc.client_remove_failed", err.Error()))
		return
	}
	r.report.ReviewRuntime.add(size)
}

func (r *gcRun) runtimeDone(ctx context.Context, id, dir string, locked clientgcadmission.State) (bool, string, error) {
	pending, err := fs.RegularFileExists(r.s.Home, filepath.Join(dir, "pending-finalization.json"))
	if err != nil {
		return false, "", err
	}
	raw, err := r.s.Project.ReviewResource(ctx, "runs", id)
	if api.IsCode(err, api.CodeNotFound) {
		if !gcAllows(locked, clientgcadmission.RetireRuntime{Pending: pending}) {
			return false, config.Text("gc.client_runtime_pending"), nil
		}
		return true, "", nil
	}
	if err != nil {
		return false, "", err
	}
	var run board.ReviewRun
	if err := json.Unmarshal(raw, &run); err != nil {
		return false, "", err
	}
	if gcAllows(locked, clientgcadmission.RetireRuntime{
		Found: true, Pending: pending, Abandoned: run.Abandonment != nil, Finalized: run.Phase == "finalized", Published: runPublished(run),
	}) {
		return true, "", nil
	}
	if run.Phase == "finalized" {
		return false, config.Text("gc.client_runtime_unpublished"), nil
	}
	return false, "", nil
}

func runPublished(run board.ReviewRun) bool {
	return len(run.TaskIDs) > 0 && !slices.ContainsFunc(run.TaskIDs, func(id string) bool { return !run.Published[id] })
}

func (r *gcRun) removeRuntimeContents(dir string) error {
	entries, err := fs.ListDirectory(r.s.Home, dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name)
		switch {
		case entry.Name == "runtime.lock":
		case entry.Kind == fs.KindFile:
			_, err = fs.RemoveRegularFileIfExists(r.s.Home, path)
		case entry.Kind == fs.KindDirectory:
			err = removeTree(r.s.Home, path)
		default:
			err = errors.New(path + ": not a regular file or directory")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *gcRun) releaseLock(release func() error) {
	if err := release(); err != nil {
		r.fail(err)
	}
}

var gcJournals = []struct {
	dir      string
	terminal []string
}{
	{"launch-actions", []string{"complete"}},
	{"request-calls", []string{"complete", "failed"}},
}

type gcJournalRecord struct {
	Schema    int       `json:"schema"`
	Phase     string    `json:"phase"`
	TaskID    string    `json:"task_id"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (r *gcRun) collectJournal() {
	for _, journal := range gcJournals {
		dir := filepath.Join(r.root, journal.dir)
		if err := walkJSONEntries(r.s.Home, dir, true, func(name, path string) error {
			r.collectRecord(journal.dir+"/"+name, path, journal.terminal)
			return nil
		}); err != nil {
			r.fail(err)
		}
	}
}

func (r *gcRun) collectRecord(id, path string, terminal []string) {
	data, record, candidate, err := r.readRecord(path, terminal)
	if err != nil {
		r.report.Journal.keep(id, err.Error())
		return
	}
	if !candidate {
		return
	}
	at := record.UpdatedAt
	if at.IsZero() {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			r.report.Journal.keep(id, err.Error())
			return
		}
		at = info.ModTime()
	}
	if !at.Before(r.cutoff) {
		return
	}
	release, held, err := r.tryLock(path + ".lock")
	if err != nil {
		r.report.Journal.keep(id, err.Error())
		return
	}
	if !held {
		r.report.Journal.keep(id, config.Text("gc.client_locked", path+".lock"))
		return
	}
	defer r.releaseLock(release)

	current, _, candidate, err := r.readRecord(path, terminal)
	if err != nil {
		r.report.Journal.keep(id, err.Error())
		return
	}
	if !candidate || !bytes.Equal(current, data) {
		return
	}
	if !r.opts.DryRun {
		if _, err := fs.RemoveRegularFileIfExists(r.s.Home, path); err != nil {
			r.report.Journal.keep(id, config.Text("gc.client_remove_failed", err.Error()))
			return
		}
	}
	r.report.Journal.add(int64(len(data)))
}

func (r *gcRun) readRecord(path string, terminal []string) ([]byte, gcJournalRecord, bool, error) {
	var record gcJournalRecord
	data, found, err := fs.ReadRegularFileIfExists(r.s.Home, path)
	if err != nil || !found {
		return nil, record, false, err
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, record, false, fmt.Errorf("%s: %w", path, err)
	}
	if record.Schema != 1 || !slices.Contains(terminal, record.Phase) || !api.ValidIdentity(record.TaskID) {
		return nil, record, false, nil
	}
	_, ok := r.terminalTask(record.TaskID)
	return data, record, ok, nil
}

func (r *gcRun) collectEvidenceRefs(ctx context.Context) {
	if r.s.Info.Remote == "" {
		return
	}
	checkout := cmp.Or(r.opts.Checkout, r.repository)
	if checkout == "" {
		r.report.Skipped = append(r.report.Skipped, config.Text("gc.client_no_checkout"))
		return
	}
	dir, err := r.s.completionCheckout(ctx, checkout)
	if err != nil {
		r.fail(err)
		return
	}
	refs, err := r.remoteEvidence(ctx, dir)
	if err != nil {
		r.fail(err)
		return
	}
	prefix := evidenceHeads(r.s.Info.ID)
	tasks, groups := map[string]bool{}, map[string]bool{}
	integrations := false
	for _, ref := range refs {
		first, _, _ := strings.Cut(strings.TrimPrefix(ref, prefix), "/")
		if first == "integrations" {
			integrations = true
		} else if task, ok := r.terminalTask(first); ok {
			tasks[first] = true
			if task.TaskGroup != "" {
				groups[task.TaskGroup] = true
			}
		}
	}

	if integrations {
		for _, task := range r.tasks {
			switch {
			case !gcTerminalState(task.State):
			case task.TaskGroup != "":
				groups[task.TaskGroup] = true
			default:
				tasks[task.TaskID] = true
			}
		}
	}
	counted := map[string]bool{}
	for _, task := range slices.Sorted(maps.Keys(tasks)) {
		r.evidenceScope(ctx, refs, counted, func(ctx context.Context) (api.EvidenceCleanup, error) {
			return r.s.Project.TaskEvidenceCleanup(ctx, task)
		}, func(ctx context.Context) EvidenceCleanupReport {
			return r.s.cleanTaskEvidenceFor(ctx, task, dir, r.evidenceOptions())
		})
	}
	for _, group := range slices.Sorted(maps.Keys(groups)) {
		r.evidenceScope(ctx, refs, counted, func(ctx context.Context) (api.EvidenceCleanup, error) {
			return r.s.Project.GroupEvidenceCleanup(ctx, group)
		}, func(ctx context.Context) EvidenceCleanupReport {
			return r.s.cleanGroupEvidenceFor(ctx, group, dir, r.evidenceOptions())
		})
	}
	remaining := map[string]bool{}
	if !r.opts.DryRun && len(counted) > 0 {

		if refs, err = r.remoteEvidence(ctx, dir); err != nil {
			r.fail(err)
			return
		}
		counted = map[string]bool{}
	}
	for _, ref := range refs {
		if !counted[ref] {
			remaining[ref] = true
		}
	}
	if !api.IsLocalRemote(r.s.Info.Remote) {
		r.collectTrackingRefs(ctx, dir, remaining)
	}
}

func evidenceHeads(project string) string { return "refs/heads/kander/" + project + "/" }

func evidenceTracking(project string) string { return "refs/remotes/origin/kander/" + project + "/" }

func (r *gcRun) remoteEvidence(ctx context.Context, dir string) ([]string, error) {
	prefix := evidenceHeads(r.s.Info.ID)
	listed, err := r.s.newTransport(r.git).ListRefs(ctx, dir, prefix+"*")
	if err != nil {
		return nil, err
	}
	var refs []string
	for line := range strings.Lines(listed) {
		if _, ref, found := strings.Cut(strings.TrimSpace(line), "\t"); found && strings.HasPrefix(ref, prefix) {
			refs = append(refs, ref)
		}
	}
	return refs, nil
}

func (r *gcRun) collectTrackingRefs(ctx context.Context, dir string, remote map[string]bool) {
	tracking := evidenceTracking(r.s.Info.ID)
	listed, err := r.git(ctx, dir, "for-each-ref", "--format=%(objectname) %(refname)", tracking)
	if err != nil {
		r.fail(err)
		return
	}
	for line := range strings.Lines(listed) {
		oid, ref, found := strings.Cut(strings.TrimSpace(line), " ")
		if !found || !strings.HasPrefix(ref, tracking) || remote[evidenceHeads(r.s.Info.ID)+strings.TrimPrefix(ref, tracking)] {
			continue
		}
		if !r.opts.DryRun {
			if _, err := r.git(ctx, dir, "update-ref", "-d", ref, oid); err != nil {
				r.report.TrackingRefs.keep(ref, config.Text("gc.client_remove_failed", err.Error()))
				continue
			}
		}
		r.report.TrackingRefs.add(0)
	}
}

func (r *gcRun) evidenceScope(ctx context.Context, listed []string, counted map[string]bool, scope func(context.Context) (api.EvidenceCleanup, error), clean func(context.Context) EvidenceCleanupReport) {
	value, err := scope(ctx)
	if err != nil {
		r.fail(err)
		return
	}
	if !value.Ready {
		return
	}
	if r.opts.DryRun {
		ownership, err := newEvidenceOwnership(r.s.Info.ID, value, r.evidenceOptions())
		if err != nil {
			r.fail(err)
			return
		}
		for _, ref := range listed {
			if ownership.owns(ref) && !counted[ref] {
				counted[ref] = true
				r.report.EvidenceRefs.add(0)
			}
		}
		return
	}
	report := clean(ctx)
	if report.Err != nil {
		r.fail(report.Err)
	}
	for _, ref := range report.Deleted {
		if !counted[ref] {
			counted[ref] = true
			r.report.EvidenceRefs.add(0)
		}
	}
	for _, kept := range report.Kept {
		r.report.EvidenceRefs.keep(kept.Ref, kept.Reason)
	}
}

func (r *gcRun) collectLaunchFailures() {
	dir := filepath.Join(r.root, "launch-failures")
	tasks, err := fs.ListDirectory(r.s.Home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		r.fail(err)
		return
	}
	for _, task := range tasks {
		if task.Kind != fs.KindDirectory || !api.ValidIdentity(task.Name) {
			continue
		}
		path := filepath.Join(dir, task.Name)
		if err := walkJSONEntries(r.s.Home, path, false, func(name, filePath string) error {
			id := "launch-failures/" + task.Name + "/" + name
			r.collectLaunchFailure(id, filePath, task.Name, strings.TrimSuffix(name, ".json"))
			return nil
		}); err != nil {
			r.report.Journal.keep("launch-failures/"+task.Name, err.Error())
			continue
		}
		if !r.opts.DryRun {
			remaining, err := fs.ListDirectory(r.s.Home, path)
			if err != nil {
				r.report.Journal.keep("launch-failures/"+task.Name, err.Error())
				continue
			}
			if len(remaining) == 0 {
				if _, err := fs.RemoveEmptyDirectoryIfExists(r.s.Home, path); err != nil {
					r.report.Journal.keep("launch-failures/"+task.Name, err.Error())
				}
			}
		}
	}
}

func (r *gcRun) collectLaunchFailure(id, path, task, execution string) {
	data, found, err := fs.ReadRegularFileIfExists(r.s.Home, path)
	if err != nil {
		r.report.Journal.keep(id, err.Error())
		return
	}
	if !found {
		return
	}
	var record LaunchFailureRecord
	if err = json.Unmarshal(data, &record); err != nil {
		r.report.Journal.keep(id, fmt.Sprintf("%s: %v", path, err))
		return
	}
	if !validLaunchFailure(record, task, execution) {
		r.report.Journal.keep(id, config.Text("gc.launch_failure_invalid"))
		return
	}
	if _, terminal := r.terminalTask(task); !terminal || !record.CreatedAt.Before(r.cutoff) {
		return
	}
	if !r.opts.DryRun {
		if _, err := fs.RemoveRegularFileIfExists(r.s.Home, path); err != nil {
			r.report.Journal.keep(id, config.Text("gc.client_remove_failed", err.Error()))
			return
		}
	}
	r.report.Journal.add(int64(len(data)))
	r.report.journalRemoved = append(r.report.journalRemoved, id)
}

func (r *gcRun) stoppedExecution(w gcWorktree, path string, data []byte) (RetainedExecution, string) {
	var c Credential
	if err := json.Unmarshal(data, &c); err != nil {

		return RetainedExecution{}, config.Text("gc.client_credential_damaged", path)
	}
	if !gcCheck(clientgcadmission.StoppedExecution{
		Safe: c.StoppedSafely(), Project: c.ProjectID == r.s.Info.ID, Server: c.ServerURL == r.s.ServerURL,
		Client: c.ClientID == r.s.Client.ClientID(), Generation: c.Generation == w.intent.Generation,
		Task: c.TaskID == w.task, Execution: c.ExecutionID == w.intent.ExecutionID,
	}) {
		return RetainedExecution{}, config.Text("gc.client_credential", path)
	}
	return RetainedExecution{ServerURL: c.ServerURL, ClientID: c.ClientID, ProjectID: c.ProjectID, TaskID: c.TaskID, ExecutionID: c.ExecutionID,
		Generation: c.Generation, Session: c.Session, Window: c.Window, Worktree: c.Worktree, Branch: c.Branch, BaseCommit: c.BaseCommit}, ""
}

type gcLaunch struct {
	unfinished  bool
	receipt     *LocalAction
	undelivered bool
}

func (r *gcRun) assessLaunch(ctx context.Context, task, execution string, held bool) (launch gcLaunch, record string, err error) {
	record = r.s.launchActionsDir()
	var matchesCount int
	var candidate clientgcadmission.Undelivered

	err = r.s.readLaunchActions(ctx, func(name string, data []byte) error {
		var action LocalAction
		decoded := json.Unmarshal(data, &action) == nil
		matches := action.ExecutionID == execution
		if !gcCheck(clientgcadmission.ValidReceipt{Decoded: decoded, Matches: matches, Schema: action.Schema == 1, HasTask: action.TaskID != ""}) {
			record = name
			return errors.New(config.Text("remote.launch_receipt_damaged"))
		}

		claim := action.ClaimInput
		rolledBack := gcCheck(clientgcadmission.RollbackClear{
			Settled: action.failedAttempt(), TaskLaunch: action.Kind == "task-launch",
			SameTask: action.TaskID == task, ClaimKey: api.ValidIdentity(action.ClaimKey),
			SameExecution: claim != nil && claim.ExecutionID == execution,
			SameClient:    claim != nil && claim.ClientID == r.s.Client.ClientID(),
			Pending:       len(action.Result) != 0, Held: held,
		})
		if matches {
			matchesCount++
			launch.receipt = &action
			candidate = clientgcadmission.Undelivered{
				Rollback: rolledBack, PendingCommand: action.AgentCommand == AgentCommandPending,
				Unaddressed: claim != nil && claim.Start != nil && claim.Start.Session != "" && claim.Start.Window == "",
				Window:      action.Window != "", Process: action.AgentPID != 0 || action.AgentStart != "" || action.BootID != "",
			}
		}
		launch.unfinished = launch.unfinished || !gcCheck(clientgcadmission.LaunchClear{
			Matches: matches, Complete: action.Phase == "complete", RolledBack: rolledBack,
		})
		return nil
	})
	candidate.Unique = matchesCount == 1
	launch.undelivered = gcCheck(candidate)
	return launch, record, err
}

func (r *gcRun) skipProbe(w gcWorktree, launch gcLaunch, name string, e RetainedExecution) bool {
	a := launch.receipt
	if a == nil || a.ClaimInput == nil || a.ClaimInput.Start == nil {
		return false
	}
	i := w.intent

	generation := i.Generation != 0 && e.Generation == i.Generation
	if a.Takeover {
		generation = generation && a.ClaimInput.ExpectedGeneration == i.Generation-1
	} else {
		generation = generation && a.ClaimInput.ExpectedGeneration == 0
	}
	identity := gcCheck(clientgcadmission.RetainedIdentity{
		Server: e.ServerURL == r.s.ServerURL, Project: e.ProjectID == r.s.Info.ID,
		Client: e.ClientID == r.s.Client.ClientID(), Task: e.TaskID == w.task,
		Execution:  e.ExecutionID == i.ExecutionID && name == i.ExecutionID+".json",
		Generation: generation,
	})
	return gcCheck(clientgcadmission.SkipProbe{
		Undelivered: launch.undelivered, Identity: identity,
		Session: matchesRollbackSession(a, e.Session),
		Window:  e.Window != "",
		Workspace: (e.Worktree == "" || e.Worktree == i.Path) &&
			(e.Branch == "" || e.Branch == i.Branch) && (e.BaseCommit == "" || e.BaseCommit == i.Base),
	})
}

func matchesRollbackSession(a *LocalAction, retained string) bool {
	frozen := a.ClaimInput.Start.Session
	if frozen == a.Session {
		return retained != "" && retained == frozen
	}
	agent, reference, ok := strings.Cut(a.Session, " ")
	return a.AllocationState == AllocationReady && ok && agent != "" && agent == frozen &&
		config.ValidSessionReference(reference) && (retained == frozen || retained == a.Session)
}
