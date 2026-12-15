package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// identityOf reads the identity marker of a client project directory.
func identityOf(t *testing.T, dir string) (projectIdentity, bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, projectIdentityName))
	if os.IsNotExist(err) {
		return projectIdentity{}, false
	}
	testassert.NoErr(t, err)
	identity := testkit.UnmarshalJSON[projectIdentity](t, data)
	return identity, true
}

// The first LocalDataRoot of a project writes its identity marker; later and
// concurrent calls never rewrite it.
func TestLocalDataRootWritesTheIdentityMarkerOnce(t *testing.T) {
	home := t.TempDir()
	s := &Session{ServerURL: "http://127.0.0.1:1", Info: api.Project{ID: "p-identity"}, Home: home}
	root, err := s.LocalDataRoot()
	testassert.NoErr(t, err)
	identity, found := identityOf(t, root)
	testassert.False(t, !found || identity != (projectIdentity{Schema: 1, ServerURL: s.ServerURL, ProjectID: s.Info.ID}), "marker: %+v %v", identity, found)
	path := filepath.Join(root, projectIdentityName)
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	testassert.NoErr(t, os.Chtimes(path, old, old))
	before, _ := os.ReadFile(path)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			if _, err := s.LocalDataRoot(); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	after, _ := os.ReadFile(path)
	if err != nil || !info.ModTime().Equal(old) || string(after) != string(before) {
		t.Fatalf("the marker must not be rewritten: %v %v %q", err, info.ModTime(), after)
	}
	// Concurrent first calls of another project all succeed with one marker.
	other := &Session{ServerURL: s.ServerURL, Info: api.Project{ID: "p-identity-race"}, Home: home}
	errs = make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			if _, err := other.LocalDataRoot(); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if identity, found := identityOf(t, filepath.Join(home, "projects", projectNamespace(s.ServerURL, other.Info.ID))); !found || identity.ProjectID != other.Info.ID {
		t.Fatalf("marker: %+v %v", identity, found)
	}
}

// The identity marker names the directory's project only when its namespace
// is the directory's own.
func TestDirectoryProjectsReadsTheIdentityMarker(t *testing.T) {
	home := t.TempDir()
	const server = "http://127.0.0.1:1"
	mark := func(project, namespace string) {
		dir := filepath.Join(home, "projects", namespace)
		testassert.NoErr(t, os.MkdirAll(dir, 0o700))
		data, _ := json.Marshal(projectIdentity{Schema: 1, ServerURL: server, ProjectID: project})
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, projectIdentityName), data, 0o600))
	}
	own := projectNamespace(server, "p-marked")
	mark("p-marked", own)
	ids, foreign, err := directoryProjects(home, server, own)
	testassert.False(t, err != nil || foreign || !slices.Equal(ids, []string{"p-marked"}), "a valid marker names its project: %v %v %v", ids, foreign, err)
	misplaced := projectNamespace(server, "p-elsewhere")
	mark("p-marked", misplaced)
	if ids, foreign, err := directoryProjects(home, server, misplaced); err != nil || foreign || len(ids) != 0 {
		t.Fatalf("a marker of another namespace names nothing: %v %v %v", ids, foreign, err)
	}
}

// gcServedProject is a project of the fake server bindToServer starts. A
// status answers the project's read with that HTTP error.
type gcServedProject struct {
	info   api.Project
	status int
}

// bindToServer starts a server that serves the projects, each with one done
// card gcTask, and answers anything else not_found; then it binds the
// fixture's session to that server. requests lists the paths it was asked.
func (f *gcFixture) bindToServer(projects ...gcServedProject) (requests func() []string) {
	f.t.Helper()
	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		for _, p := range projects {
			base := "/api/v1/projects/" + p.info.ID
			switch {
			case r.URL.Path == base && p.status != 0:
				w.WriteHeader(p.status)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: r.URL.Path})
				return
			case r.URL.Path == base:
				_ = json.NewEncoder(w).Encode(p.info)
				return
			case r.URL.Path == base+"/tasks":
				_ = json.NewEncoder(w).Encode(api.TaskList{Tasks: []api.TaskSummary{{TaskID: gcTask, State: "done", CompletedAt: gcOld}}})
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: r.URL.Path})
	}))
	f.t.Cleanup(server.Close)
	cl, err := client.New(server.URL, "c-gc-host")
	testassert.NoErr(f.t, err)
	cl.Retries = 0
	testassert.NoErr(f.t, os.RemoveAll(f.root))
	f.s.ServerURL, f.s.Client = server.URL, cl
	if f.root, err = f.s.LocalDataRoot(); err != nil {
		f.t.Fatal(err)
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
}

// projectDirectory is the client project directory of project on the bound
// server, created with or without its identity marker.
func (f *gcFixture) projectDirectory(project string, marked bool) string {
	f.t.Helper()
	dir := filepath.Join(f.s.Home, "projects", projectNamespace(f.s.ServerURL, project))
	testassert.NoErr(f.t, os.MkdirAll(dir, 0o700))
	if marked {
		testassert.NoErr(f.t, writeProjectIdentity(f.s.Home, dir, f.s.ServerURL, project))
	}
	return dir
}

// requestCall writes a terminal request-call record of gcTask older than the
// retention period into a client project directory.
func (f *gcFixture) requestCall(dir, project string) string {
	f.t.Helper()
	data, _ := json.Marshal(requestCall{Schema: 1, ServerURL: f.s.ServerURL, ProjectID: project, TaskID: gcTask, Phase: "complete", UpdatedAt: time.Now().Add(-30 * 24 * time.Hour)})
	f.write(filepath.Join(dir, "request-calls"), "a.json", string(data))
	return filepath.Join(dir, "request-calls", "a.json")
}

// allProjects runs `kander gc --json --all-projects --client-only` with the
// extra arguments and decodes its report.
func (f *gcFixture) allProjects(c *gcCommand, args ...string) (int, GCReport) {
	f.t.Helper()
	code, out, errOut := c.run(f.t, append([]string{"--json", "--all-projects", "--client-only"}, args...)...)
	var report GCReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		f.t.Fatalf("exit %d: %v\n%s\n%s", code, err, out, errOut)
	}
	return code, report
}

func projectNames(report GCReport) []string {
	var names []string
	for _, project := range report.Projects {
		names = append(names, project.Name)
	}
	slices.Sort(names)
	return names
}

// A directory whose last record a run removes is matched again by its
// identity marker in the next run, also when the run itself wrote the marker
// because the directory predates markers.
func TestGCAllProjectsMatchesADirectoryAfterItsLastRecordWent(t *testing.T) {
	for _, marked := range []bool{true, false} {
		f := newGCFixture(t)
		peer := api.Project{ID: api.ProjectID("peer"), Name: "peer"}
		f.bindToServer(gcServedProject{info: peer})
		dir := f.projectDirectory(peer.ID, marked)
		record := f.requestCall(dir, peer.ID)
		for round := 1; round <= 2; round++ {
			code, report := f.allProjects(&gcCommand{f: f}, "--yes")
			testassert.False(t, code != 0 || len(report.Unverified)+len(report.Unmatched) != 0 || !slices.Equal(projectNames(report), []string{"demo", "peer"}), "marked %v, round %d: exit %d: %+v", marked, round, code, report)
			identity, found := identityOf(t, dir)
			testassert.False(t, exists(t, record) || !found || identity.ProjectID != peer.ID || identity.ServerURL != f.s.ServerURL, "marked %v, round %d: the record goes and the marker names the project: %+v %v", marked, round, identity, found)
		}
	}
}

// A plan and a declined run write no marker.
func TestGCAllProjectsWritesNoMarkerWithoutARun(t *testing.T) {
	f := newGCFixture(t)
	peer := api.Project{ID: api.ProjectID("peer"), Name: "peer"}
	f.bindToServer(gcServedProject{info: peer})
	dir := f.projectDirectory(peer.ID, false)
	record := f.requestCall(dir, peer.ID)
	code, report := f.allProjects(&gcCommand{f: f}, "--dry-run")
	testassert.False(t, code != 0 || !slices.Equal(projectNames(report), []string{"demo", "peer"}), "exit %d: %+v", code, report)
	if code, out, _ := (&gcCommand{f: f, answer: "n\n"}).run(t, "--all-projects", "--client-only"); code != 1 {
		t.Fatalf("a declined run exits 1: %d %s", code, out)
	}
	_, found := identityOf(t, dir)
	testassert.False(t, found || !exists(t, record), "neither a plan nor a declined run changes the directory")
}

// When the marker cannot be written the run removes nothing below the
// directory and reports the failure.
func TestGCAllProjectsKeepsTheRecordsWhenTheMarkerCannotBeWritten(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions that bind the user")
	}
	f := newGCFixture(t)
	peer := api.Project{ID: api.ProjectID("peer"), Name: "peer"}
	f.bindToServer(gcServedProject{info: peer})
	dir := f.projectDirectory(peer.ID, false)
	record := f.requestCall(dir, peer.ID)
	testassert.NoErr(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	code, report := f.allProjects(&gcCommand{f: f}, "--yes")
	testassert.False(t, code != 1 || !exists(t, record), "exit %d: %+v", code, report)
	i := slices.IndexFunc(report.Projects, func(p GCProject) bool { return p.ID == peer.ID })
	testassert.False(t, i < 0 || len(report.Projects[i].Errors) != 1 || !strings.Contains(report.Projects[i].Errors[0], projectIdentityName) || report.Projects[i].Journal.Count != 0, "the marker failure is the project's error: %+v", report)
}

// A directory that holds only a review runtime and its marker is matched
// without an administration plan, and its finished run is removed.
func TestGCAllProjectsMatchesADirectoryWithOnlyAReviewRuntime(t *testing.T) {
	f := newGCFixture(t)
	peer := api.Project{ID: api.ProjectID("peer"), Name: "peer"}
	f.bindToServer(gcServedProject{info: peer})
	dir := f.projectDirectory(peer.ID, true)
	run := filepath.Join(dir, "review-runtime", "run-gone")
	f.write(run, "runtime.lock", "")
	f.write(run, "writer-secret", strings.Repeat("a", 64))
	code, report := f.allProjects(&gcCommand{f: f}, "--yes")
	i := slices.IndexFunc(report.Projects, func(p GCProject) bool { return p.ID == peer.ID })
	testassert.False(t, code != 0 || i < 0 || report.Projects[i].ReviewRuntime.Count != 1 || exists(t, run), "exit %d: %+v", code, report)
}

// A marker is only a lead: a project the server refuses to show is unverified
// (exit 1) and one it does not have is unmatched, and neither directory
// changes. The marker is the only lead in both directories: a review runtime
// names no project.
func TestGCAllProjectsConfirmsTheMarkerWithTheServer(t *testing.T) {
	f := newGCFixture(t)
	refused, missing := api.Project{ID: api.ProjectID("refused"), Name: "refused"}, api.ProjectID("gone")
	requests := f.bindToServer(gcServedProject{info: refused, status: http.StatusForbidden})
	denied, gone := f.projectDirectory(refused.ID, true), f.projectDirectory(missing, true)
	for _, dir := range []string{denied, gone} {
		f.write(filepath.Join(dir, "review-runtime", "run-gone"), "writer-secret", strings.Repeat("a", 64))
	}
	before := map[string]map[string]string{denied: snapshot(t, denied), gone: snapshot(t, gone)}
	code, report := f.allProjects(&gcCommand{f: f}, "--yes")
	testassert.False(t, code != 1 || !slices.Equal(projectNames(report), []string{"demo"}), "exit %d: %+v", code, report)
	testassert.False(t, len(report.Unverified) != 1 || report.Unverified[0].ID != filepath.Base(denied) || !slices.Equal(report.Unmatched, []string{filepath.Base(gone)}), "a refused project is unverified and a missing one unmatched: %+v", report)
	for _, path := range []string{"/api/v1/projects/" + refused.ID, "/api/v1/projects/" + missing} {
		testassert.True(t, slices.Contains(requests(), path), "the marker's project must be read by ID (%s): %v", path, requests())
	}
	for dir, files := range before {
		testassert.True(t, sameSnapshot(files, snapshot(t, dir)), "%s must not change", dir)
	}
}

// An existing marker that names another project is left as it is, and
// neither the plan nor the run counts or removes anything below its
// directory, so the record that still names the project keeps the directory
// matchable.
func TestGCAllProjectsKeepsTheRecordsBehindAForeignMarker(t *testing.T) {
	f := newGCFixture(t)
	peer := api.Project{ID: api.ProjectID("peer"), Name: "peer"}
	f.bindToServer(gcServedProject{info: peer})
	dir := f.projectDirectory(peer.ID, false)
	testassert.NoErr(t, writeProjectIdentity(f.s.Home, dir, f.s.ServerURL, api.ProjectID("other")))
	record := f.requestCall(dir, peer.ID)
	marker := filepath.Join(dir, projectIdentityName)
	before, _ := os.ReadFile(marker)
	files := snapshot(t, dir)
	code, plan := f.allProjects(&gcCommand{f: f}, "--dry-run")
	i := slices.IndexFunc(plan.Projects, func(p GCProject) bool { return p.ID == peer.ID })
	testassert.False(t, code != 1 || i < 0 || len(plan.Projects[i].Errors) != 1 || !strings.Contains(plan.Projects[i].Errors[0], marker) || plan.Projects[i].Journal.Count != 0 || !sameSnapshot(files, snapshot(t, dir)), "the plan reports the marker and plans nothing below it: exit %d: %+v", code, plan)
	for round := 1; round <= 2; round++ {
		code, report := f.allProjects(&gcCommand{f: f}, "--yes")
		i := slices.IndexFunc(report.Projects, func(p GCProject) bool { return p.ID == peer.ID })
		testassert.False(t, code != 1 || i < 0 || len(report.Projects[i].Errors) != 1 || !strings.Contains(report.Projects[i].Errors[0], marker) || len(report.Unverified) != 0, "round %d: exit %d: %+v", round, code, report)
		after, _ := os.ReadFile(marker)
		testassert.False(t, !exists(t, record) || string(after) != string(before), "round %d: the record and the marker must stay", round)
	}
}

// Without a client identity a directory that holds only its marker has no
// data of the project to report.
func TestGCWithoutAnIdentityIgnoresTheMarkerAlone(t *testing.T) {
	f := newGCFixture(t)
	opts := f.options(false)
	opts.Unidentified = true
	result := f.s.CollectGarbage(t.Context(), opts)
	testassert.False(t, len(result.Errors) != 0, "result: %+v", result)
}

// projectWorktree creates the worktree of one generation below main, the way
// a start of this release does, with its intent. main is a project main
// worktree, or any other directory to record a path whose main worktree Git
// does not confirm.
func (f *gcFixture) projectWorktree(main, task string, generation uint64) ExecutionWorktree {
	f.t.Helper()
	value := ExecutionWorktree{
		Path:        filepath.Join(main, worktreesDir, task, fmt.Sprintf("g%d", generation)),
		Branch:      api.ExecutionBranch(f.s.Info.ID, task, generation),
		Base:        f.base,
		ExecutionID: fmt.Sprintf("x-gc-%d", generation),
		Generation:  generation,
		Phase:       "ready",
	}
	f.write(filepath.Join(f.repo, ".git", "info"), "exclude", worktreesExclude+"\n")
	testassert.NoErr(f.t, os.MkdirAll(filepath.Dir(value.Path), 0o755))
	gcGit(f.t, f.repo, "worktree", "add", "-b", value.Branch, value.Path, f.base)
	data, _ := json.Marshal(value)
	f.write(filepath.Join(f.root, "worktree-intents", task), fmt.Sprintf("g%d.json", generation), string(data))
	return value
}

// mainOf returns the project main worktree of the fixture repository as Git
// prints it, which resolves symbolic links such as macOS's /var.
func (f *gcFixture) mainOf() string {
	f.t.Helper()
	listing := gcGit(f.t, f.repo, "worktree", "list", "--porcelain")
	first, _, _ := strings.Cut(listing, "\n")
	return strings.TrimPrefix(first, "worktree ")
}

// A worktree below the project main worktree goes with its branch and intent,
// and so does its emptied task directory; the worktrees directory stays.
func TestGCRemovesProjectWorktreeAndItsEmptiedTaskDirectory(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	main := f.mainOf()
	w := f.projectWorktree(main, gcTask, 1)
	plan := f.run(true)
	testassert.False(t, plan.Worktrees.Count != 1 || plan.Branches.Count != 1 || plan.Incomplete() || !f.registered(w.Path), "plan: %+v", plan)
	result := f.run(false)
	testassert.False(t, result.Worktrees.Count != 1 || result.Branches.Count != 1 || result.Incomplete(), "result: %+v", result)
	testassert.False(t, f.registered(w.Path) || f.branchExists(w.Branch), "the worktree and its branch must be gone")
	for _, path := range []string{filepath.Join(main, worktreesDir, gcTask), filepath.Join(f.root, "worktree-intents", gcTask)} {
		testassert.False(t, exists(t, path), "%s must be removed once empty", path)
	}
	testassert.True(t, exists(t, filepath.Join(main, worktreesDir)), "the worktrees directory of the project stays")
}

// A path below a directory that is not the main worktree Git reports for the
// worktree's repository, and a path in neither place, keep the worktree as a
// damaged intent.
func TestGCKeepsProjectWorktreeWhoseMainWorktreeGitDoesNotConfirm(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	elsewhere := filepath.Join(t.TempDir(), "not-the-main-worktree")
	w := f.projectWorktree(elsewhere, gcTask, 1)
	intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
	result := f.run(false)
	reason := keptReason(result.Worktrees, gcTask+"/g1")
	testassert.False(t, reason != config.Text("gc.client_intent_damaged", intent), "kept reason = %q: %+v", reason, result)
	testassert.False(t, !f.registered(w.Path) || !f.branchExists(w.Branch) || !exists(t, intent), "the worktree, its branch and its intent must stay")

	other := "x-gc-other-task"
	f.card(other, "done")
	stray := ExecutionWorktree{Path: filepath.Join(t.TempDir(), other, "g1"), Branch: api.ExecutionBranch(f.s.Info.ID, other, 1), Base: f.base, ExecutionID: "x-gc-1", Generation: 1, Phase: "ready"}
	data, _ := json.Marshal(stray)
	f.write(filepath.Join(f.root, "worktree-intents", other), "g1.json", string(data))
	strayIntent := filepath.Join(f.root, "worktree-intents", other, "g1.json")
	result = f.run(false)
	if reason := keptReason(result.Worktrees, other+"/g1"); reason != config.Text("gc.client_intent_damaged", strayIntent) {
		t.Fatalf("kept reason of a path in neither place = %q: %+v", reason, result)
	}
}

// A removal interrupted after the worktree directory went finishes on the next
// run once Git no longer registers the worktree, and empties the task
// directory below the project main worktree.
func TestGCFinishesAnInterruptedProjectWorktreeRemoval(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	main := f.mainOf()
	w := f.projectWorktree(main, gcTask, 1)
	intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
	record := filepath.Join(f.root, "gc-removals", gcTask, "g1.json")
	path := os.Getenv("PATH")
	wrapGit(t, gcRemoveLeavesRegistration)
	result := f.run(false)
	testassert.False(t, exists(t, w.Path) || !exists(t, record) || !exists(t, intent) || !f.branchExists(w.Branch) || !result.Incomplete(), "the interrupted removal keeps its record, intent and branch: %+v", result)
	t.Setenv("PATH", path)
	result = f.run(false)
	testassert.False(t, result.Incomplete() || f.registered(w.Path) || f.branchExists(w.Branch) || exists(t, intent) || exists(t, record), "the next run finishes the removal: %+v", result)
	testassert.False(t, exists(t, filepath.Join(main, worktreesDir, gcTask)) || !exists(t, filepath.Join(main, worktreesDir)), "the emptied task directory goes and the worktrees directory stays")
}

func TestGCMissingGenerationRemovesOnlyEmptyTerminalTaskDirectory(t *testing.T) {
	for _, mode := range []string{"remove", "dry-run", "nonempty", "working", "inside"} {
		t.Run(mode, func(t *testing.T) {
			f := newGCFixture(t)
			state := "done"
			if mode == "working" {
				state = "working"
			}
			f.card(gcTask, state)
			main := f.mainOf()
			w := f.projectWorktree(main, gcTask, 1)
			gcGit(t, main, "worktree", "remove", w.Path)
			taskDir := filepath.Dir(w.Path)
			if mode == "nonempty" {
				f.write(taskDir, "notes", "keep")
			}
			if mode == "inside" {
				f.checkout = taskDir
			}
			plan := f.run(true)
			if mode == "remove" || mode == "dry-run" {
				testassert.False(t, plan.Empty(), "empty-directory plan is empty: %+v", plan)
			}
			testassert.True(t, exists(t, taskDir), "dry run removed task directory")
			if mode != "dry-run" {
				f.run(false)
			}
			wantGone := mode == "remove"
			testassert.NotEq(t, exists(t, taskDir), wantGone, "task directory existence, mode=%s", mode)
			testassert.False(t, !exists(t, filepath.Join(main, worktreesDir)) || !f.branchExists(w.Branch) || !exists(t, filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")), "worktrees root, branch or intent was removed")
		})
	}
}

func TestGCCommandAsksForOnlyMissingGenerationTaskDirectory(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.projectWorktree(f.mainOf(), gcTask, 1)
	gcGit(t, f.repo, "worktree", "remove", w.Path)
	c := &gcCommand{f: f, answer: "n\n"}
	_, out, _ := c.run(t, "--client-only")
	if strings.Contains(out, config.Text("gc.nothing")) || !strings.Contains(c.prompt.String(), config.Text("gc.question")) || !exists(t, filepath.Dir(w.Path)) {
		t.Fatalf("plan=%s prompt=%s", out, c.prompt.String())
	}
}

// runtimeDir creates the local runtime directory of a review run.
func (f *gcFixture) runtimeDir(run string, pending bool) string {
	f.t.Helper()
	dir := filepath.Join(f.root, "review-runtime", run)
	f.write(dir, "runtime.lock", "")
	f.write(dir, "writer-secret", strings.Repeat("a", 64))
	f.write(filepath.Join(dir, "staging"), "output.raw", "reviewer output\n")
	if pending {
		f.write(dir, "pending-finalization.json", "{}")
	}
	return dir
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	testassert.False(t, err != nil && !os.IsNotExist(err), err)
	return err == nil
}

func TestGCReviewRuntimeFollowsTheServerRun(t *testing.T) {
	f := newGCFixture(t)
	f.svc.runs["run-final"] = publishedRun()
	f.svc.runs["run-abandoned"] = map[string]any{"phase": "running", "abandonment": map[string]string{"decision": "d", "reason": "r"}}
	f.svc.runs["run-live"] = map[string]any{"phase": "running"}
	final, abandoned, live := f.runtimeDir("run-final", true), f.runtimeDir("run-abandoned", false), f.runtimeDir("run-live", true)
	gone, pending := f.runtimeDir("run-gone", false), f.runtimeDir("run-gone-pending", true)
	plan := f.run(true)
	testassert.False(t, plan.ReviewRuntime.Count != 3 || !exists(t, final), "plan: %+v", plan.ReviewRuntime)
	result := f.run(false)
	testassert.False(t, result.ReviewRuntime.Count != 3 || result.ReviewRuntime.Bytes == 0, "result: %+v", result.ReviewRuntime)
	for _, dir := range []string{final, abandoned, gone} {
		testassert.False(t, exists(t, dir), "%s must be removed", dir)
	}
	testassert.False(t, !exists(t, live) || !exists(t, pending), "an unfinished run and a pending finalization must stay")
	testassert.False(t, keptReason(result.ReviewRuntime, "run-gone-pending") != config.Text("gc.client_runtime_pending") || len(result.ReviewRuntime.Kept) != 1, "only the pending finalization is a kept candidate: %+v", result.ReviewRuntime.Kept)
}

// publishedRun is a finalized run published into its only member.
func publishedRun() map[string]any {
	return map[string]any{"phase": "finalized", "task_ids": []string{gcTask}, "published": map[string]bool{gcTask: true}}
}

// A finalized run that still has to be published keeps its directory: a
// retry of the publication needs the writer secret the server bound.
func TestGCReviewRuntimeKeepsTheWriterOfAnUnpublishedRun(t *testing.T) {
	f := newGCFixture(t)
	f.svc.runs["run-unpublished"] = map[string]any{"phase": "finalized", "task_ids": []string{gcTask, "20261101-gc-other-task"}, "published": map[string]bool{gcTask: true}}
	dir := f.runtimeDir("run-unpublished", false)
	secret, err := os.ReadFile(filepath.Join(dir, "writer-secret"))
	testassert.NoErr(t, err)
	for _, dryRun := range []bool{true, false} {
		result := f.run(dryRun)
		testassert.False(t, result.ReviewRuntime.Count != 0 || keptReason(result.ReviewRuntime, "run-unpublished") != config.Text("gc.client_runtime_unpublished"), "dry run %v: %+v", dryRun, result.ReviewRuntime)
	}
	kept, err := os.ReadFile(filepath.Join(dir, "writer-secret"))
	testassert.False(t, err != nil || string(kept) != string(secret), "the writer secret must stay as it was: %q %v", kept, err)
	// Once the publication finished, the directory goes.
	f.svc.runs["run-unpublished"] = map[string]any{"phase": "finalized", "task_ids": []string{gcTask, "20261101-gc-other-task"}, "published": map[string]bool{gcTask: true, "20261101-gc-other-task": true}}
	if result := f.run(false); result.ReviewRuntime.Count != 1 || exists(t, dir) {
		t.Fatalf("a published run goes: %+v", result.ReviewRuntime)
	}
}

// The server state and the pending record are read under the runtime lock,
// the lock a reviewer holds while it prepares, finalizes and publishes.
func TestGCReviewRuntimeDecidesUnderTheRuntimeLock(t *testing.T) {
	f := newGCFixture(t)
	dir := f.runtimeDir("run-gone", false)
	held := 0
	f.svc.onRun = func(string) {
		file, err := kfs.OpenLockFile(f.s.Home, filepath.Join(dir, "runtime.lock"))
		testassert.NoErr(t, err)
		defer file.Close()
		lock, free, err := kfs.TryLockExclusive(file)
		testassert.NoErr(t, err)
		if free {
			_ = lock.Unlock()
			return
		}
		held++
	}
	result := f.run(false)
	testassert.False(t, result.ReviewRuntime.Count != 1 || held != 1, "the run was read %d time(s) under the lock: %+v", held, result.ReviewRuntime)
}

// A reviewer that waits on the run's stable lock while the gc removes the run
// directory gets that same lock file afterwards: the gc never removes it.
func TestGCReviewRuntimeKeepsTheStableLockAReviewerWaitsOn(t *testing.T) {
	f := newGCFixture(t)
	dir := f.runtimeDir("run-gone", false)
	stable := dir + ".lock"
	type acquired struct {
		same bool
		err  error
	}
	done := make(chan acquired, 1)
	f.svc.onRun = func(string) {
		go func() {
			file, err := kfs.OpenLockFile(f.s.Home, stable)
			if err != nil {
				done <- acquired{err: err}
				return
			}
			defer file.Close()
			lock, err := kfs.LockExclusive(file)
			if err != nil {
				done <- acquired{err: err}
				return
			}
			defer lock.Unlock()
			held, err := file.Stat()
			if err != nil {
				done <- acquired{err: err}
				return
			}
			current, err := os.Stat(stable)
			done <- acquired{same: err == nil && os.SameFile(held, current), err: err}
		}()
	}
	result := f.run(false)
	testassert.False(t, result.ReviewRuntime.Count != 1 || exists(t, dir), "result: %+v", result.ReviewRuntime)
	got := <-done
	testassert.False(t, got.err != nil || !got.same, "the waiting reviewer must hold the lock file that is still at its path: %+v", got)
	f.holdLock(stable)
	f.runtimeDir("run-gone", false)
	if result := f.run(false); keptReason(result.ReviewRuntime, "run-gone") != config.Text("gc.client_locked", stable) || !exists(t, dir) {
		t.Fatalf("a held stable lock keeps the run: %+v", result.ReviewRuntime)
	}
}

func TestGCReviewRuntimeStaysWhenTheServerFails(t *testing.T) {
	f := newGCFixture(t)
	dir := f.runtimeDir("run-final", false)
	f.svc.runErr = &client.TransportError{Err: errors.New("connection refused")}
	result := f.run(false)
	testassert.False(t, !exists(t, dir) || len(result.Errors) == 0 || !result.Incomplete(), "an unreachable server keeps the directory and is an error: %+v", result)
}

func TestGCReviewRuntimeSkipsALockedRun(t *testing.T) {
	f := newGCFixture(t)
	f.svc.runs["run-final"] = publishedRun()
	dir := f.runtimeDir("run-final", false)
	f.holdLock(filepath.Join(dir, "runtime.lock"))
	result := f.run(false)
	testassert.False(t, !exists(t, filepath.Join(dir, "writer-secret")) || keptReason(result.ReviewRuntime, "run-final") == "", "a locked run stays: %+v", result.ReviewRuntime)
}

func TestGCJournalRemovesOnlyTerminalRecordsOfTerminalCards(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	active := "20261101-gc-active-task"
	f.card(active, "working")
	old := time.Now().Add(-30 * 24 * time.Hour)
	record := func(dir, name, text string, at time.Time) string {
		f.write(filepath.Join(f.root, dir), name, text)
		path := filepath.Join(f.root, dir, name)
		testassert.NoErr(t, os.Chtimes(path, at, at))
		return path
	}
	launch := `{"schema":1,"kind":"task-launch","execution_id":"x-1","phase":"%s","task_id":"%s"}`
	request := `{"schema":1,"task_id":"%s","key":"k","phase":"%s","updated_at":"%s"}`
	stamp := func(at time.Time) string { return at.UTC().Format(time.RFC3339) }
	removed := []string{
		record("launch-actions", "a.json", fmt.Sprintf(launch, "complete", gcTask), old),
		record("request-calls", "b.json", fmt.Sprintf(request, gcTask, "failed", stamp(old)), time.Now()),
		record("request-calls", "c.json", fmt.Sprintf(request, gcTask, "complete", stamp(old)), time.Now()),
	}
	kept := []string{
		record("launch-actions", "d.json", fmt.Sprintf(launch, "complete", active), old),
		record("launch-actions", "e.json", fmt.Sprintf(launch, "prepared", gcTask), old),
		record("launch-actions", "f.json", fmt.Sprintf(launch, "complete", gcTask), time.Now()),
		record("request-calls", "g.json", fmt.Sprintf(request, gcTask, "pending", stamp(old)), old),
		record("request-calls", "h.json", fmt.Sprintf(request, gcTask, "complete", stamp(time.Now())), old),
		record("review-operations", "i.json", `["publication-1"]`, old),
		record("continuations/"+gcTask+"/x-1", "j.json", `{"base":"x"}`, old),
	}
	plan := f.run(true)
	testassert.False(t, plan.Journal.Count != len(removed), "plan: %+v", plan.Journal)
	result := f.run(false)
	testassert.False(t, result.Journal.Count != len(removed) || result.Incomplete(), "result: %+v", result)
	for _, path := range removed {
		testassert.False(t, exists(t, path), "%s must be removed", path)
	}
	for _, path := range kept {
		testassert.True(t, exists(t, path), "%s must stay", path)
	}
}

// pushEvidence pushes the base commit to ref on the common remote.
func (f *gcFixture) pushEvidence(ref string) {
	f.t.Helper()
	gcGit(f.t, f.repo, "push", "origin", f.base+":"+ref)
}

func (f *gcFixture) remoteHas(ref string) bool {
	return strings.Contains(gcGit(f.t, f.repo, "ls-remote", "origin"), ref)
}

func TestGCDeletesEvidenceRefsOfReadyScopesOnly(t *testing.T) {
	f := newGCFixture(t)
	group := "20261101-gc-sample-group"
	f.card(gcTask, "done").group = group
	waiting := "20261101-gc-waiting-task"
	f.card(waiting, "done")
	member := api.DeliveryRef(f.s.Info.ID, gcTask, 1, f.base)
	other := api.DeliveryRef(f.s.Info.ID, waiting, 1, f.base)
	source := api.IntegrationSourceRef(f.s.Info.ID, "x-integration", f.base)
	for _, ref := range []string{member, other, source} {
		f.pushEvidence(ref)
	}
	f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Tasks: []string{gcTask}}
	f.svc.taskScopes[waiting] = api.EvidenceCleanup{Tasks: []string{waiting}}
	f.svc.groupScopes[group] = api.EvidenceCleanup{Ready: true, Tasks: []string{gcTask}, Sources: []api.EvidenceSource{{ExecutionID: "x-integration", Commit: f.base}}}
	gcGit(t, f.repo, "fetch", "origin", "+refs/heads/kander/*:refs/remotes/origin/kander/*")
	plan := f.run(true)
	testassert.False(t, plan.EvidenceRefs.Count != 2 || !f.remoteHas(member), "plan: %+v", plan.EvidenceRefs)
	result := f.run(false)
	testassert.False(t, result.EvidenceRefs.Count != 2 || result.Incomplete(), "result: %+v", result)
	testassert.False(t, f.remoteHas(member) || f.remoteHas(source) || !f.remoteHas(other), "only the refs of a Ready scope go")
	tracking := gcGit(t, f.repo, "for-each-ref", "--format=%(refname)", "refs/remotes/origin/kander/")
	testassert.False(t, strings.Contains(tracking, gcTask) || !strings.Contains(tracking, waiting), "the prune must drop only the deleted refs' tracking refs:\n%s", tracking)
}
