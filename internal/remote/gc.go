package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientgcadmission"
)

type GCOptions struct {
	DryRun    bool
	OlderThan time.Duration

	Now time.Time

	Probe ExecutorProbe

	Mainline string

	Checkout string

	ScanCheckout string

	Unidentified bool
}

type ExecutorProbe func(ctx context.Context, executions []RetainedExecution) []string

type GCProject struct {
	Name          string     `json:"name"`
	ID            string     `json:"id"`
	Worktrees     GCCategory `json:"worktrees"`
	Branches      GCCategory `json:"branches"`
	ReviewRuntime GCCategory `json:"review_runtime"`
	Journal       GCCategory `json:"journal"`
	EvidenceRefs  GCCategory `json:"evidence_refs"`

	TrackingRefs GCCategory `json:"tracking_refs"`

	Skipped []string `json:"skipped,omitempty"`
	Errors  []string `json:"errors,omitempty"`

	work           bool
	journalRemoved []string
}

type GCCategory struct {
	Count    int       `json:"count"`
	Bytes    int64     `json:"bytes"`
	Kept     []GCEntry `json:"kept,omitempty"`
	Deferred []GCEntry `json:"deferred,omitempty"`
}

type GCEntry struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`

	Wait WorktreeWait `json:"-"`
}

func (c *GCCategory) add(bytes int64) { c.Count, c.Bytes = c.Count+1, c.Bytes+bytes }

func (c *GCCategory) keep(id, reason string) {
	c.Kept = append(c.Kept, GCEntry{ID: id, Reason: reason})
}

func (c *GCCategory) keepWaiting(id, reason string, wait WorktreeWait) {
	c.Kept = append(c.Kept, GCEntry{ID: id, Reason: reason, Wait: wait})
}

func (p GCProject) Incomplete() bool {
	return len(p.Errors) > 0 || slices.ContainsFunc(p.categories(), func(c GCCategory) bool { return len(c.Kept) > 0 })
}

func (p GCProject) Empty() bool {
	return !p.work && len(p.Worktrees.Deferred) == 0 && !slices.ContainsFunc(p.categories(), func(c GCCategory) bool { return c.Count > 0 })
}

func (p GCProject) categories() []GCCategory {
	return []GCCategory{p.Worktrees, p.Branches, p.ReviewRuntime, p.Journal, p.EvidenceRefs, p.TrackingRefs}
}

func TerminalState(state string) bool { return gcTerminalState(state) }

func gcTerminalState(state string) bool {
	return state == "done" || state == "archived" || state == "trash"
}

type gcRun struct {
	s      *Session
	opts   GCOptions
	root   string
	cutoff time.Time
	tasks  map[string]api.TaskSummary
	report *GCProject

	work bool

	repository string

	localKnown bool
	scan       clientgcadmission.State
	unsure     map[string]bool

	blockedRemovals map[string]bool

	immediate bool

	removed []ReclaimedWorktree
}

func (r *gcRun) fail(err error) { r.report.Errors = append(r.report.Errors, err.Error()) }

var gcNoLazyFetch = []string{"GIT_NO_LAZY_FETCH=1"}

var gcLazyFetchControl = sync.OnceValue(func() bool {
	_, err := gitCommand(context.Background(), "", "--no-lazy-fetch", "version")
	return err == nil
})

func (r *gcRun) lazyFetchRisk(ctx context.Context, repo string, cache *gcRepository) bool {
	if !r.opts.DryRun || gcLazyFetchControl() {
		return false
	}
	if !cache.lazyChecked {
		cache.lazyChecked = true
		listed, err := r.git(ctx, repo, "config", "--list", "-z")
		cache.lazyRisk = err != nil || partialClone(listed)
	}
	return cache.lazyRisk
}

func partialClone(listed string) bool {
	for entry := range strings.SplitSeq(listed, "\x00") {
		key, value, set := strings.Cut(entry, "\n")
		key = strings.ToLower(strings.TrimSpace(key))
		if key == "extensions.partialclone" && strings.TrimSpace(value) != "" || strings.HasPrefix(key, "remote.") && strings.HasSuffix(key, ".promisor") && !gitFalse(value, set) {
			return true
		}
	}
	return false
}

func gitFalse(value string, set bool) bool {
	if !set {
		return false
	}
	switch strings.ToLower(value) {
	case "", "false", "no", "off":
		return true
	}
	digits := strings.TrimLeft(value, " \t\n\v\f\r")
	digits = strings.TrimPrefix(strings.TrimPrefix(digits, "+"), "-")
	if len(digits) > 0 && strings.ContainsRune("kKmMgG", rune(digits[len(digits)-1])) {
		digits = digits[:len(digits)-1]
	}
	if hex, ok := strings.CutPrefix(strings.ToLower(digits), "0x"); ok {
		digits = hex
	}
	return digits != "" && strings.Trim(digits, "0") == ""
}

func (r *gcRun) git(ctx context.Context, dir string, args ...string) (string, error) {
	if r.opts.DryRun {
		return gitCommandEnv(ctx, dir, gcNoLazyFetch, args...)
	}
	return gitCommand(ctx, dir, args...)
}

func (r *gcRun) ancestor(ctx context.Context, dir, source, target string) (bool, error) {
	if r.opts.DryRun {
		return gitAncestorEnv(ctx, dir, gcNoLazyFetch, source, target)
	}
	return gitAncestor(ctx, dir, source, target)
}

func (s *Session) CollectGarbage(ctx context.Context, opts GCOptions) GCProject {
	report := GCProject{Name: s.Info.Name, ID: s.Info.ID}
	root := filepath.Join(s.Home, "projects", projectNamespace(s.ServerURL, s.Info.ID))
	exists, err := fs.DirectoryExists(s.Home, root)
	if err != nil {
		report.Errors = append(report.Errors, err.Error())
		return report
	}
	list, err := s.Project.List(ctx, "")
	if err != nil {
		report.Errors = append(report.Errors, err.Error())
		return report
	}
	r := &gcRun{s: s, opts: opts, root: root, cutoff: opts.Now.Add(-opts.OlderThan), tasks: map[string]api.TaskSummary{}, report: &report, localKnown: !exists, unsure: map[string]bool{}}
	for _, task := range list.Tasks {
		r.tasks[task.TaskID] = task
	}
	for _, task := range list.Tasks {
		if task.HandoffOutcome != "" {
			delete(r.tasks, task.TaskID)
		}
		if task.HandoffTo != "" {
			delete(r.tasks, task.HandoffTo)
			delete(r.tasks, task.TaskID)
		}
	}

	switch {
	case exists && opts.Unidentified:

		if entries, err := fs.ListDirectory(s.Home, root); err != nil {
			r.fail(err)
		} else if slices.ContainsFunc(entries, func(entry fs.DirEntry) bool { return entry.Kind != fs.KindFile || entry.Name != projectIdentityName }) {
			r.fail(errors.New(config.Text("gc.client_no_identity", root)))
		}
	case exists:
		r.collectLocal(ctx)
	}
	r.collectUnrecordedWorktrees(ctx)

	if scan, ok := gcBegin(clientgcadmission.LocalScan{Known: r.localKnown}); ok {
		r.scan = scan
	}
	r.collectEvidenceRefs(ctx)
	report.work = r.work
	return report
}

func (r *gcRun) collectLocal(ctx context.Context) {
	if err := r.checkIdentity(); err != nil {
		r.fail(err)
		return
	}
	r.collectWorktrees(ctx)
	r.collectReviewRuntime(ctx)
	r.collectJournal()
	r.collectLaunchFailures()
}

func (r *gcRun) checkIdentity() error {
	path := filepath.Join(r.root, projectIdentityName)
	if !r.opts.DryRun {
		if err := writeProjectIdentity(r.s.Home, r.root, r.s.ServerURL, r.s.Info.ID); err != nil {
			return err
		}
	} else if found, err := fs.RegularFileExists(r.s.Home, path); err != nil || !found {
		return err
	}
	identity, valid, err := readProjectIdentity(r.s.Home, r.root)
	if err != nil {
		return err
	}
	if !valid || identity.ServerURL != r.s.ServerURL || identity.ProjectID != r.s.Info.ID {
		return errors.New(config.Text("gc.client_identity_mismatch", path))
	}
	return nil
}

func (r *gcRun) terminalTask(id string) (api.TaskSummary, bool) {
	task, found := r.tasks[id]
	return task, found && gcTerminalState(task.State)
}

func (r *gcRun) confirmedTerminated(task string) bool {
	state := r.tasks[task].State
	return gcAllows(r.scan, clientgcadmission.ConfirmedTerminated{Unsure: r.unsure[task], Archived: state == "archived", Trash: state == "trash"})
}

func (r *gcRun) evidenceOptions() evidenceCleanupOptions {
	return evidenceCleanupOptions{terminated: true, confirmed: r.confirmedTerminated}
}

func cardTime(value string) (time.Time, bool) {
	at, err := time.ParseInLocation("2006-01-02 15:04", value, time.Local)
	return at, err == nil
}

func (r *gcRun) tryLock(path string) (release func() error, held bool, err error) {
	var file *os.File
	if r.opts.DryRun {
		file, err = fs.OpenExistingLockFile(r.s.Home, path)
		if err != nil || file == nil {
			return func() error { return nil }, true, err
		}
	} else {
		if err := fs.EnsurePrivateDirectory(r.s.Home, filepath.Dir(path), true); err != nil {
			return nil, false, err
		}
		if file, err = fs.OpenLockFile(r.s.Home, path); err != nil {
			return nil, false, err
		}
	}
	lock, held, err := fs.TryLockExclusive(file)
	if err != nil || !held {
		return nil, false, errors.Join(err, file.Close())
	}
	return func() error { return errors.Join(lock.Unlock(), file.Close()) }, true, nil
}

func treeSize(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.Type().IsRegular() {
			if info, err := entry.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

func removeTree(root, path string) error {
	entries, err := fs.ListDirectory(root, path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		child := filepath.Join(path, entry.Name)
		switch entry.Kind {
		case fs.KindFile:
			_, err = fs.RemoveRegularFileIfExists(root, child)
		case fs.KindDirectory:
			err = removeTree(root, child)
		default:
			err = errors.New(child + ": not a regular file or directory")
		}
		if err != nil {
			return err
		}
	}
	_, err = fs.RemoveEmptyDirectoryIfExists(root, path)
	return err
}

func gcBegin(event clientgcadmission.Event) (clientgcadmission.State, bool) {
	return clientgcadmission.Step(clientgcadmission.Initial(clientgcadmission.Params{}), event, clientgcadmission.Params{})
}

func gcAllows(state clientgcadmission.State, event clientgcadmission.Event) bool {
	_, ok := clientgcadmission.Step(state, event, clientgcadmission.Params{})
	return ok
}

func gcCheck(event clientgcadmission.Event) bool {
	_, ok := gcBegin(event)
	return ok
}

const gcUnidentifiedClient = "c-gc-unidentified"

func openGC(ctx context.Context) (*Session, *config.Config, error) {
	cfg, err := config.Load(false)
	if err != nil {
		return nil, nil, err
	}
	home, err := Home()
	if err != nil {
		return nil, nil, err
	}
	id, err := existingClientID(home)
	if err != nil {
		return nil, nil, err
	}
	if id == "" {
		id = gcUnidentifiedClient
	}
	c, err := client.New(config.ServerURL(cfg), id)
	if err != nil {
		return nil, nil, err
	}
	if _, err := c.CheckCompatible(ctx); err != nil {
		return nil, nil, unreachableWithSources(err, cfg, "")
	}
	info, err := c.ProjectByName(ctx, cfg.Project.Name)
	if err != nil {
		return nil, nil, unreachableWithSources(err, cfg, "")
	}
	return &Session{ServerURL: config.ServerURL(cfg), Client: c, Project: c.Project(info.ID), Info: info, Home: home}, cfg, nil
}

func existingClientID(home string) (string, error) {
	id, _, err := readClientID(home, true)
	return id, err
}

func directoryProjects(home, serverURL, namespace string) (projects []string, foreign bool, err error) {
	found := map[string]bool{}
	note := func(server, project string) {
		if !api.ValidIdentity(project) || projectNamespace(server, project) != namespace {
			return
		}
		if server == serverURL {
			found[project] = true
		} else {
			foreign = true
		}
	}
	identity, marked, err := readProjectIdentity(home, filepath.Join(home, "projects", namespace))
	if err != nil {
		return nil, false, err
	}
	if marked {
		note(identity.ServerURL, identity.ProjectID)
	}
	for _, dir := range []string{filepath.Join(home, "executions", namespace), filepath.Join(home, "retained-executions", namespace)} {
		err := eachRecord(home, dir, func(data []byte) {
			var record struct {
				ServerURL string `json:"server_url"`
				ProjectID string `json:"project_id"`
			}
			if json.Unmarshal(data, &record) == nil {
				note(record.ServerURL, record.ProjectID)
			}
		})
		if err != nil {
			return nil, false, err
		}
	}
	err = eachFile(home, filepath.Join(home, "projects", namespace, "request-calls"), func(data []byte) {
		var record struct {
			ServerURL string `json:"server_url"`
			ProjectID string `json:"project_id"`
		}
		if json.Unmarshal(data, &record) == nil {
			note(record.ServerURL, record.ProjectID)
		}
	})
	if err != nil {
		return nil, false, err
	}
	err = eachRecord(home, filepath.Join(home, "projects", namespace, "worktree-intents"), func(data []byte) {
		var intent ExecutionWorktree
		if json.Unmarshal(data, &intent) == nil {
			if rest, ok := strings.CutPrefix(intent.Branch, "kander-task/"); ok {
				project, _, _ := strings.Cut(rest, "/")
				note(serverURL, project)
			}
		}
	})
	if err != nil {
		return nil, false, err
	}
	for project := range found {
		projects = append(projects, project)
	}
	return projects, foreign, nil
}

func eachRecord(home, dir string, fn func([]byte)) error {
	tasks, err := fs.ListDirectory(home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, task := range tasks {
		if task.Kind == fs.KindDirectory {
			if err := eachFile(home, filepath.Join(dir, task.Name), fn); err != nil {
				return err
			}
		}
	}
	return nil
}

func eachFile(home, dir string, fn func([]byte)) error {
	return walkJSONEntries(home, dir, true, func(_, path string) error {
		data, err := fs.ReadRegularFile(home, path)
		if err != nil {
			return err
		}
		fn(data)
		return nil
	})
}

func (r *gcRun) collectUnrecordedWorktrees(ctx context.Context) {
	if r.opts.ScanCheckout == "" {
		return
	}
	listing, err := r.git(ctx, r.opts.ScanCheckout, "worktree", "list", "--porcelain", "-z")
	if err != nil {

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

		r.unsure[task] = true
		found = append(found, GCEntry{ID: fmt.Sprintf("%s/g%d", task, generation), Reason: config.Text("gc.client_no_intent", path)})
	}
	slices.SortFunc(found, func(a, b GCEntry) int { return strings.Compare(a.ID, b.ID) })
	r.report.Worktrees.Kept = append(r.report.Worktrees.Kept, found...)
}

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
