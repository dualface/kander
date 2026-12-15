package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/statemachine/clientrebind"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

func TestCredentialWritesKeepTheRecordedExecutionDirectory(t *testing.T) {
	session := &Session{Home: t.TempDir(), Info: api.Project{ID: "project"}}
	initial := Credential{ProjectID: "project", TaskID: "20261127-project-dir-task", ExecutionID: "exec-one", Generation: 1, Token: "secret", RenewedAt: time.Now(), ProjectDir: "/work/project"}
	testassert.NoErr(t, session.SaveCredential(initial))
	later := initial
	later.ProjectDir = ""
	later.Delivered = []string{"request-one"}
	testassert.NoErr(t, WriteCredential(session.Home, later))
	current, found, err := session.Credential(initial.TaskID)
	testassert.False(t, err != nil || !found || current.ProjectDir != initial.ProjectDir, "a write without the execution directory dropped it: %+v %v", current, err)
	other := initial
	other.ProjectDir = "/work/another"
	testassert.ErrContains(t, WriteCredential(session.Home, other), "managed agent identity conflict", "a different execution directory was accepted")
}

// A rewrite that does not carry the Code Mode intent keeps the recorded one, and
// a different intent for the same execution is a conflict.
func TestCredentialWritesKeepTheCodeModeIntent(t *testing.T) {
	session := &Session{Home: t.TempDir(), Info: api.Project{ID: "project"}}
	initial := Credential{ProjectID: "project", TaskID: "20261129-code-mode-task", ExecutionID: "exec-one", Generation: 1, Token: "secret", RenewedAt: time.Now(), CodeMode: "on"}
	testassert.NoErr(t, session.SaveCredential(initial))
	later := initial
	later.CodeMode, later.RenewedAt = "", initial.RenewedAt.Add(time.Minute)
	testassert.NoErr(t, WriteCredential(session.Home, later))
	current, found, err := session.Credential(initial.TaskID)
	testassert.False(t, err != nil || !found || current.CodeMode != "on", "a write without the intent dropped it: %+v %v", current, err)
	other := initial
	other.CodeMode = "off"
	testassert.ErrContains(t, WriteCredential(session.Home, other), "managed agent identity conflict", "a different intent was accepted")
}

// A coordinator credential takes the execution directory of the orchestrator
// launch, or of the task execution that coordinates its own group.
func TestGroupCredentialTakesTheExecutionDirectory(t *testing.T) {
	const server, client, project = "http://server", "c-1", "project"
	group := func(execution string) Credential {
		return Credential{ResourceKind: "group", ServerURL: server, ClientID: client, ProjectID: project, TaskID: "20261127-coordinated-group", ExecutionID: execution, Generation: 1, Token: "group-secret"}
	}
	t.Run("orchestrator launch", func(t *testing.T) {
		home := t.TempDir()
		testassert.NoErr(t, SaveExecutionContext(home, ExecutionContext{ServerURL: server, ClientID: client, ProjectID: project, ExecutionID: "exec-orchestrator", Window: "herdr:w1:t1:w1:p1", Session: "codex id-1", ProjectDir: "/work/project"}))
		c := group("exec-orchestrator")
		testassert.NoErr(t, RefreshExecutionContext(home, &c))
		testassert.Eq(t, c.ProjectDir, "/work/project", "group credential")
	})
	t.Run("task execution", func(t *testing.T) {
		home := t.TempDir()
		session := &Session{Home: home, ServerURL: server, Info: api.Project{ID: project}}
		task := Credential{ServerURL: server, ClientID: client, ProjectID: project, TaskID: "20261127-coordinating-task", ExecutionID: "exec-task", Generation: 1, Token: "task-secret", Window: "tmux:$1:@1:%1", Session: "codex id-2", ProjectDir: "/work/project"}
		testassert.NoErr(t, session.SaveCredential(task))
		c := group("exec-task")
		testassert.NoErr(t, RefreshExecutionContext(home, &c))
		testassert.False(t, c.ProjectDir != "/work/project" || c.Window != task.Window, "group credential = %+v", c)
	})
}

func TestNewAssessmentFlagsAndProtocolGate(t *testing.T) {
	t.Setenv(EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())

	const name = "assess"
	id := api.ProjectID(name)
	serverProtocol := api.ProtocolVersion
	postCount := 0
	var lastBody api.NewTask
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: serverProtocol, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
		case r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: name})
		case r.URL.Path == "/api/v1/projects/"+id+"/tasks" && r.Method == http.MethodPost:
			postCount++
			if err := json.NewDecoder(r.Body).Decode(&lastBody); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(api.Task{TaskID: "20261208-demo-task", State: "backlog", Revision: 1})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hs.Close)

	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.Server.URL, cfg.Project.Name = hs.URL, name
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	run := func(args ...string) (int, string, string) {
		return commandtest.Capture(func() int {
			return commandtest.Run(NewNewCommand(), args...)
		})
	}

	// Invalid values exit 2 without sending a request.
	for _, bad := range [][]string{
		{"chore", "demo", "Demo", "--difficulty", "easy"},
		{"chore", "demo", "Demo", "--risk", "extreme"},
		{"chore", "demo", "Demo", "--scale", "XL"},
		{"chore", "demo", "Demo", "--large", "--difficulty", "standard", "--scale", "S"},
	} {
		code, _, _ := run(bad...)
		testassert.False(t, code != 2, "args %v: exit=%d, want 2", bad, code)
	}
	testassert.Eq(t, postCount, 0, "expected 0 requests on usage errors,")

	// Valid flags against protocol 10 server succeed and transmit fields.
	if code, out, stderr := run("feature", "demo", "Demo", "--difficulty", "hard", "--risk", "high", "--scale", "M", "--json"); code != 0 {
		t.Fatalf("valid new: exit=%d out=%q stderr=%q", code, out, stderr)
	}
	testassert.False(t, lastBody.Difficulty != "hard" || lastBody.Risk != "high" || lastBody.Scale != "M", "posted body = %+v", lastBody)

	// Against protocol 9 server: new flags fail with protocol_incompatible before POST.
	serverProtocol = 9
	before := postCount
	code, out, stderr := run("feature", "demo", "Demo", "--difficulty", "hard", "--json")
	testassert.False(t, code == 0 || !strings.Contains(out+stderr, api.CodeProtocolIncompatible), "old server with flag: exit=%d out=%q stderr=%q", code, out, stderr)
	testassert.Eq(t, postCount, before, "old server with flag should not send POST")

	// Against protocol 9 server: without new flags succeeds.
	if code, out, stderr := run("feature", "demo", "Demo", "--json"); code != 0 {
		t.Fatalf("old server without flags: exit=%d out=%q stderr=%q", code, out, stderr)
	}

	// --help shows the three new options.
	code, out, _ = run("--help")
	testassert.False(t, code != 0 || !strings.Contains(out, "--difficulty") || !strings.Contains(out, "--risk") || !strings.Contains(out, "--scale"), "help missing assessment flags: exit=%d out=%q", code, out)
}

func TestClientHost(t *testing.T) {
	for _, tc := range []struct {
		id, want string
	}{
		{"c-42f1216e5b1c-lab5900", "lab5900"},
		{"c-42f1216e5b1c-my-host", "my-host"},
		{"c-42f1216e5b1c", ""},
		{"c-42f1216e5b1c-", ""},
		{"", ""},
		{"x-42f1216e5b1c-lab5900", ""},
		{"c-42f1216e5b1-lab5900", ""},
		{"c-42F1216E5B1C-lab5900", ""},
		{"c-42f1216e5b1cz-lab5900", ""},
	} {
		testassert.CheckEq(t, ClientHost(tc.id), tc.want, "ClientHost(")
	}
}

func TestClientHostReadsGeneratedID(t *testing.T) {
	id, err := ClientID(t.TempDir())
	testassert.NoErr(t, err)
	want := strings.TrimPrefix(id[len("c-")+clientIDRandomLength:], "-")
	host := ClientHost(id)
	testassert.False(t, host != want, "ClientHost(%q) = %q, want %q", id, host, want)
}

func TestClientTransportRefusesPrematureRebindRegistration(t *testing.T) {
	r := rebindProtocol{state: clientrebind.Initial(clientrebind.Params{})}
	register := clientrebind.Register{Requested: true}
	for _, event := range []clientrebind.Event{
		clientrebind.Inspect{Compatible: true, Repository: true, Bound: true},
		clientrebind.Prompt{Yes: true},
		clientrebind.CompareSwap{TargetValid: true, Confirmed: true, NotCancelled: true},
		clientrebind.Committed{Accepted: true},
	} {
		testassert.False(t, r.advance(register), "registered before %T", event)
		testassert.True(t, r.advance(event), "refused %T", event)
	}
	testassert.True(t, r.advance(register), "did not register after commit")
}

func TestClientTransportEvidenceRequiresCanonicalAndConfirmedTask(t *testing.T) {
	const project = "project"
	const task = "20261212-example-task"
	scope := api.EvidenceCleanup{Ready: true, Terminated: []string{task}}
	ref := api.DeliveryRef(project, task, 1, strings.Repeat("a", 40))
	for _, gc := range []bool{false, true} {
		for _, confirmed := range []bool{false, true} {
			o, err := newEvidenceOwnership(project, scope, evidenceCleanupOptions{terminated: gc, confirmed: func(got string) bool {
				testassert.False(t, !gc || got != task, "unexpected GC observation for %q", got)
				return confirmed
			}})
			testassert.NoErr(t, err)
			testassert.Eq(t, o.owns(ref), (gc && confirmed), "wrong ownership for gc")
			for _, bad := range []string{strings.Replace(ref, "/g1/", "/g01/", 1), ref + "/nested", ref + "0"} {
				testassert.False(t, o.owns(bad), "eligible task authorized %s", bad)
			}
		}
	}
}

type transportDeliveryService struct {
	ProjectService
	value api.DeliveryEvidence
}

func (s transportDeliveryService) Delivery(context.Context, string, string) (api.DeliveryEvidence, error) {
	return s.value, nil
}

func TestClientTransportMismatchedReceiptCannotFetch(t *testing.T) {
	const task = "20261212-example-task"
	commit := strings.Repeat("a", 40)
	project := api.Project{ID: "project", Remote: "https://example.invalid/test"}
	for _, differentTask := range []bool{false, true} {
		evidence := api.DeliveryEvidence{Remote: project.Remote, Generation: 1, TaskID: task, Commit: commit, Ref: api.DeliveryRef(project.ID, task, 1, commit)}
		if differentTask {
			evidence.TaskID = "20261212-other-task"
		} else {
			evidence.Commit = strings.Repeat("b", 40)
		}
		session := Session{Info: project, Project: transportDeliveryService{value: evidence}}
		_, err := session.FetchDelivery(t.Context(), t.TempDir(), task, commit)
		testassert.False(t, err == nil || err.Error() != config.Text("remote.git_delivery_mismatch"), "mismatched receipt reached transport: %v", err)
	}
}

type continuationService struct {
	ProjectService
	task api.Task
}

func (s continuationService) Show(context.Context, string) (api.Task, error) { return s.task, nil }

func continuationTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid"}, args...)...)
	output, err := command.CombinedOutput()
	testassert.NoErr(t, err, "git %v: %s %v", args, output, err)
	return strings.TrimSpace(string(output))
}

func TestContinuationReconcilesExactSnapshotAndRefusesPartialReplay(t *testing.T) {
	isolateGitConfig(t)
	source := t.TempDir()
	continuationTestGit(t, source, "init")
	testassert.NoErr(t, os.WriteFile(filepath.Join(source, "tracked.txt"), []byte("base\n"), 0o600))
	continuationTestGit(t, source, "add", "tracked.txt")
	continuationTestGit(t, source, "commit", "-m", "Base")
	base := continuationTestGit(t, source, "rev-parse", "HEAD")
	testassert.NoErr(t, os.WriteFile(filepath.Join(source, "tracked.txt"), []byte("staged\n"), 0o600))
	continuationTestGit(t, source, "add", "tracked.txt")
	testassert.NoErr(t, os.WriteFile(filepath.Join(source, "tracked.txt"), []byte("working\n"), 0o600))
	value, err := captureContinuation(t.Context(), source)
	testassert.NoErr(t, err)
	cl, _ := client.New("http://127.0.0.1:1", "local-client")
	credential := Credential{ClientID: "local-client", ProjectID: "project", TaskID: "20261112-continuation-task", ExecutionID: "executor", Generation: 2}
	s := &Session{Client: cl, Info: api.Project{ID: "project"}, Home: t.TempDir(), Project: continuationService{task: api.Task{Claim: &api.ClaimView{ClientID: credential.ClientID, ExecutionID: credential.ExecutionID, Generation: credential.Generation, Status: api.ClaimActive}}}}
	target := filepath.Join(t.TempDir(), "target")
	continuationTestGit(t, source, "worktree", "add", "--detach", target, base)
	workspace := ExecutionWorktree{Path: target, Base: base, ExecutionID: credential.ExecutionID, Generation: credential.Generation}
	testassert.NoErr(t, s.RestoreContinuation(t.Context(), workspace, value, credential))
	testassert.NoErr(t, s.RestoreContinuation(t.Context(), workspace, value, credential), "exact recovery")
	testassert.NoErr(t, os.WriteFile(filepath.Join(target, "tracked.txt"), []byte("partial or subsequent work\n"), 0o600))
	testassert.Err(t, s.RestoreContinuation(t.Context(), workspace, value, credential), "reapplied a snapshot over changed content")
	got, _ := os.ReadFile(filepath.Join(target, "tracked.txt"))
	testassert.False(t, string(got) != "partial or subsequent work\n", "failed reconciliation changed target")
	// A durable intent still fences a replay after a reset to a clean tree.
	continuationTestGit(t, target, "reset", "--hard", base)
	testassert.Err(t, s.RestoreContinuation(t.Context(), workspace, value, credential), "existing intent permitted a second apply on a clean target")
	testassert.Eq(t, continuationTestGit(t, target, "status", "--porcelain"), "", "replay dirtied the target")
	testassert.NoErr(t, VerifyContinuation(t.Context(), source, value))
	testassert.NoErr(t, os.WriteFile(filepath.Join(source, "late.txt"), []byte("late edit"), 0o600))
	testassert.Err(t, VerifyContinuation(t.Context(), source, value), "accepted a concurrently edited source")
}

// IsolateGitConfig lets the tests of package remote_test share the Git
// configuration isolation of package remote.
var IsolateGitConfig = isolateGitConfig

// PublicationID is the ID the coordinator's client gives the joint publication of an operation
// over tasks, before any publication exists.
func PublicationID(ctx context.Context, s *Session, operation string, payload any, tasks []string) (string, error) {
	raw, err := s.publicationPayload(operation, payload)
	if err != nil {
		return "", err
	}
	var members []api.PublicationMember
	if members, _, err = s.liveReviewMembers(ctx, tasks); err != nil {
		return "", err
	}
	if raw, err = s.freezePublicationMaterial(operation, raw, members); err != nil {
		return "", err
	}
	return publicationID(operation, raw, members)
}

// CountSelfStartsForTest replaces the local server and worker starters with counters until
// the test ends, so a test of package remote_test can tell that a command started neither.
func CountSelfStartsForTest(t interface{ Cleanup(func()) }) (servers, workers *atomic.Int32) {
	servers, workers = &atomic.Int32{}, &atomic.Int32{}
	oldServer, oldWorker := startLocalServer, startCredentialWorker
	startLocalServer = func(context.Context, servicectl.StartOptions) (api.ServerInfo, error) {
		servers.Add(1)
		return api.ServerInfo{}, errors.New("counted server start")
	}
	startCredentialWorker = func(string, string) (*WorkerProcess, error) {
		workers.Add(1)
		return nil, errors.New("counted worker start")
	}
	serverStarterInjected.Store(true)
	workerStarterInjected.Store(true)
	t.Cleanup(func() {
		startLocalServer, startCredentialWorker = oldServer, oldWorker
		serverStarterInjected.Store(false)
		workerStarterInjected.Store(false)
	})
	return servers, workers
}

// gcCard is one card of the fake service.
type gcCard struct {
	task     api.Task
	finished string
	group    string
}

// gcService is the REST surface the client gc reads, backed by maps.
type gcService struct {
	ProjectService
	mu     sync.Mutex
	cards  map[string]*gcCard
	runs   map[string]any
	runErr error
	// onRun, when set, runs at each read of a review run; onShow at each
	// read of a card, without the service lock.
	onShow func(id string)
	// onRun, when set, runs at each read of a review run.
	onRun       func(id string)
	taskScopes  map[string]api.EvidenceCleanup
	groupScopes map[string]api.EvidenceCleanup
}

func (s *gcService) List(context.Context, string) (api.TaskList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var list api.TaskList
	for id, card := range s.cards {
		list.Tasks = append(list.Tasks, api.TaskSummary{TaskID: id, State: card.task.State, CompletedAt: card.finished, TaskGroup: card.group})
	}
	return list, nil
}

func (s *gcService) Show(_ context.Context, id string) (api.Task, error) {
	if s.onShow != nil {
		s.onShow(id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	card, found := s.cards[id]
	if !found {
		return api.Task{}, &api.Error{Status: 404, Code: api.CodeNotFound, Message: id}
	}
	return card.task, nil
}

func (s *gcService) ReviewResource(_ context.Context, _, id string) (json.RawMessage, error) {
	if s.onRun != nil {
		s.onRun(id)
	}
	if s.runErr != nil {
		return nil, s.runErr
	}
	run, found := s.runs[id]
	if !found {
		return nil, &api.Error{Status: 404, Code: api.CodeNotFound, Message: id}
	}
	return json.Marshal(run)
}

func (s *gcService) TaskEvidenceCleanup(_ context.Context, task string) (api.EvidenceCleanup, error) {
	return s.taskScopes[task], nil
}

func (s *gcService) GroupEvidenceCleanup(_ context.Context, group string) (api.EvidenceCleanup, error) {
	return s.groupScopes[group], nil
}

// gcFixture is a client home with one project, a bare origin and a clone.
type gcFixture struct {
	t                *testing.T
	s                *Session
	svc              *gcService
	bare, repo, base string
	root             string
	// checkout is the clone the command runs in; the repository by default.
	checkout string
	probe    []string
}

const gcOld = "2026-01-02 03:04"

func gcGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid"}, args...)...)
	output, err := command.CombinedOutput()
	testassert.NoErr(t, err, "git %v: %s %v", args, output, err)
	return strings.TrimSpace(string(output))
}

type gcFixtureTpl struct {
	barePath, base string
	bare, repo     testkit.DirSnapshot
}

var loadGCFixtureTpl = sync.OnceValues(buildGCFixtureTpl)

func buildGCFixtureTpl() (gcFixtureTpl, error) {
	tmp, err := os.MkdirTemp("", "kander-gc-tpl-*")
	if err != nil {
		return gcFixtureTpl{}, err
	}
	defer os.RemoveAll(tmp)
	bare, repo, emptyIgnore := filepath.Join(tmp, "origin.git"), filepath.Join(tmp, "repo"), filepath.Join(tmp, "empty-ignore")
	if err := os.WriteFile(emptyIgnore, nil, 0o600); err != nil {
		return gcFixtureTpl{}, err
	}
	env := testkit.GitEnv(os.Environ())
	run := func(dir string, args ...string) (string, error) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.excludesFile=" + emptyIgnore}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("git %v: %w: %s", args, err, out)
		}
		return strings.TrimSpace(string(out)), nil
	}
	for _, step := range [][]string{{tmp, "init", "-q", "--bare", bare}, {tmp, "clone", "-q", bare, repo}} {
		if _, err := run(step[0], step[1:]...); err != nil {
			return gcFixtureTpl{}, err
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "work.txt"), []byte("base\n"), 0o600); err != nil {
		return gcFixtureTpl{}, err
	}
	if _, err := run(repo, "add", "work.txt"); err != nil {
		return gcFixtureTpl{}, err
	}
	if _, err := run(repo, "commit", "-q", "-m", "Base"); err != nil {
		return gcFixtureTpl{}, err
	}
	base, err := run(repo, "rev-parse", "HEAD")
	if err != nil {
		return gcFixtureTpl{}, err
	}
	if _, err := run(repo, "push", "-q", "origin", "HEAD:refs/heads/v2"); err != nil {
		return gcFixtureTpl{}, err
	}
	bareSnap, err := testkit.SnapshotDir(bare)
	if err != nil {
		return gcFixtureTpl{}, err
	}
	repoSnap, err := testkit.SnapshotDir(repo)
	return gcFixtureTpl{barePath: bare, base: base, bare: bareSnap, repo: repoSnap}, err
}

func TestGCFixtureTplIgnoresHostExcludes(t *testing.T) {
	xdg := t.TempDir()
	testkit.WriteFile(t, filepath.Join(xdg, "git", "ignore"), "*.txt\n")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	tpl, err := buildGCFixtureTpl()
	testassert.NoErr(t, err)
	testassert.NotEq(t, tpl.base, "")
}

func newGCFixture(t *testing.T) *gcFixture {
	t.Helper()
	isolateGitConfig(t)
	tpl, err := loadGCFixtureTpl()
	testassert.NoErr(t, err)
	dir := t.TempDir()
	f := &gcFixture{t: t, bare: filepath.Join(dir, "origin.git"), repo: filepath.Join(dir, "repo"), base: tpl.base}
	tpl.bare.Materialize(t, f.bare, "", "")
	tpl.repo.Materialize(t, f.repo, tpl.barePath, f.bare)
	cl, err := client.New("http://127.0.0.1:1", "c-gc-host")
	testassert.NoErr(t, err)
	f.svc = &gcService{cards: map[string]*gcCard{}, runs: map[string]any{}, taskScopes: map[string]api.EvidenceCleanup{}, groupScopes: map[string]api.EvidenceCleanup{}}
	home := filepath.Join(dir, "home")
	testassert.NoErr(t, os.Mkdir(home, 0o700))
	f.s = &Session{ServerURL: "http://127.0.0.1:1", Client: cl, Project: f.svc, Info: api.Project{ID: "p-gctest", Name: "demo", Remote: f.bare}, Home: home}
	f.root, err = f.s.LocalDataRoot()
	testassert.NoErr(t, err)
	f.probe = []string{"stopped"}
	f.checkout = f.repo
	return f
}

func (f *gcFixture) write(dir, name, text string) {
	f.t.Helper()
	path := filepath.Join(dir, name)
	testassert.NoErr(f.t, os.MkdirAll(filepath.Dir(path), 0o700))
	testassert.NoErr(f.t, os.WriteFile(path, []byte(text), 0o600))
}

// card adds a card in state that finished long ago.
func (f *gcFixture) card(id, state string) *gcCard {
	card := &gcCard{task: api.Task{TaskID: id, State: state, Text: "# Card\n\n- TYPE: Feature\n- INTEGRATION_TARGET: v2\n"}, finished: gcOld}
	f.svc.cards[id] = card
	return card
}

// worktree creates the worktree of one generation from base, with its intent.
func (f *gcFixture) worktree(task string, generation uint64) ExecutionWorktree {
	f.t.Helper()
	return f.worktreeOn(task, generation, api.ExecutionBranch(f.s.Info.ID, task, generation))
}

func (f *gcFixture) worktreeOn(task string, generation uint64, branch string) ExecutionWorktree {
	f.t.Helper()
	value := ExecutionWorktree{
		Path:        filepath.Join(f.root, "worktrees", task, fmt.Sprintf("g%d", generation)),
		Branch:      branch,
		Base:        f.base,
		ExecutionID: fmt.Sprintf("x-gc-%d", generation),
		Generation:  generation,
		Phase:       "ready",
	}
	testassert.NoErr(f.t, kfs.EnsurePrivateDirectory(f.s.Home, filepath.Dir(value.Path), true))
	gcGit(f.t, f.repo, "worktree", "add", "-b", branch, value.Path, f.base)
	data, _ := json.Marshal(value)
	f.write(filepath.Join(f.root, "worktree-intents", task), fmt.Sprintf("g%d.json", generation), string(data))
	return value
}

func (f *gcFixture) options(dryRun bool) GCOptions {
	probe := f.probe
	return GCOptions{DryRun: dryRun, OlderThan: 7 * 24 * time.Hour, Now: time.Now(), Mainline: "v2", Checkout: f.checkout, Probe: func(_ context.Context, executions []RetainedExecution) []string {
		out := make([]string, len(executions))
		for i := range out {
			out[i] = probe[min(i, len(probe)-1)]
		}
		return out
	}}
}

func (f *gcFixture) run(dryRun bool) GCProject {
	f.t.Helper()
	return f.s.CollectGarbage(f.t.Context(), f.options(dryRun))
}

// registered reports whether Git still lists path as a worktree.
func (f *gcFixture) registered(path string) bool {
	return strings.Contains(gcGit(f.t, f.repo, "worktree", "list", "--porcelain"), "worktree "+path+"\n")
}

func (f *gcFixture) branchExists(branch string) bool {
	return gcGit(f.t, f.repo, "for-each-ref", "--format=%(refname)", "refs/heads/"+branch) != ""
}

// commit adds a commit on the worktree's branch.
func (f *gcFixture) commit(w ExecutionWorktree, text string) string {
	f.t.Helper()
	f.write(w.Path, "work.txt", text)
	gcGit(f.t, w.Path, "commit", "-am", "Change")
	return gcGit(f.t, w.Path, "rev-parse", "HEAD")
}

// snapshot hashes every file below dir except lock files.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	testassert.NoErr(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || strings.HasSuffix(path, ".lock") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		out[path] = hex.EncodeToString(sum[:])
		return nil
	}))
	return out
}

func sameSnapshot(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if b[key] != value {
			return false
		}
	}
	return true
}

func keptReason(c GCCategory, id string) string {
	for _, kept := range c.Kept {
		if kept.ID == id {
			return kept.Reason
		}
	}
	return ""
}

func TestGCLocalEvidenceSkipsTrackingRefs(t *testing.T) {
	f := newGCFixture(t)
	testassert.
		// Change only the fixture binding before its first transport is selected.
		NoErr(t, os.WriteFile(filepath.Join(f.s.Home, "client-id"), []byte(f.s.Client.ClientID()+"\n"), 0600))
	binding, err := ResolveRepositoryBinding(t.Context(), f.s.Home, f.repo, true)
	testassert.NoErr(t, err)
	f.s.Info.Remote = binding.Local
	gcGit(t, f.repo, "remote", "remove", "origin")
	f.card(gcTask, "done")
	ref := api.DeliveryRef(f.s.Info.ID, gcTask, 1, f.base)
	physical := localPhysicalRef(ref)
	gcGit(t, f.repo, "update-ref", physical, f.base)
	tracking := evidenceTracking(f.s.Info.ID) + gcTask + "/g1/" + f.base
	gcGit(t, f.repo, "update-ref", tracking, f.base)
	f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Ready: true, Tasks: []string{gcTask}}
	plan := f.run(true)
	testassert.False(t, plan.EvidenceRefs.Count != 1 || plan.TrackingRefs.Count != 0, "plan %+v", plan)
	result := f.run(false)
	testassert.False(t, result.Incomplete() || result.EvidenceRefs.Count != 1 || result.TrackingRefs.Count != 0, "result %+v", result)
	testassert.Eq(t, gcGit(t, f.repo, "for-each-ref", "--format=%(refname)", localEvidencePrefix), "")
	testassert.Eq(t, gcGit(t, f.repo, "for-each-ref", "--format=%(refname)", tracking), tracking, "local GC changed tracking refs")
}

func TestGCLocalTerminatedEvidence(t *testing.T) {
	f := newGCFixture(t)
	testassert.NoErr(t, os.WriteFile(filepath.Join(f.s.Home, "client-id"), []byte(f.s.Client.ClientID()+"\n"), 0600))
	binding, err := ResolveRepositoryBinding(t.Context(), f.s.Home, f.repo, true)
	testassert.NoErr(t, err)
	f.s.Info.Remote = binding.Local
	gcGit(t, f.repo, "remote", "remove", "origin")
	f.card(gcTask, "trash")
	f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Ready: true, Terminated: []string{gcTask}}
	ref := localPhysicalRef(api.DeliveryRef(f.s.Info.ID, gcTask, 1, f.base))
	gcGit(t, f.repo, "update-ref", ref, f.base)
	got := f.run(true)
	testassert.False(t, got.EvidenceRefs.Count != 1, "plan %+v", got)
	if got := f.run(false); got.EvidenceRefs.Count != 1 || got.Incomplete() {
		t.Fatalf("result %+v", got)
	}
	testassert.Eq(t, gcGit(t, f.repo, "for-each-ref", "--format=%(refname)", ref), "")
}

func TestGCLocalUnsafeOriginEvidence(t *testing.T) {
	f := newGCFixture(t)
	testassert.NoErr(t, os.WriteFile(filepath.Join(f.s.Home, "client-id"), []byte(f.s.Client.ClientID()+"\n"), 0600))
	binding, err := ResolveRepositoryBinding(t.Context(), f.s.Home, f.repo, true)
	testassert.NoErr(t, err)
	f.s.Info.Remote = binding.Local
	gcGit(t, f.repo, "remote", "set-url", "origin", "https://kander-secret-user:kander-secret-token@example.invalid/x.git")
	f.card(gcTask, "trash")
	f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Ready: true, Terminated: []string{gcTask}}
	ref := localPhysicalRef(api.DeliveryRef(f.s.Info.ID, gcTask, 1, f.base))
	gcGit(t, f.repo, "update-ref", ref, f.base)
	got := f.run(false)
	testassert.False(t, got.EvidenceRefs.Count != 1 || got.Incomplete(), "result %+v", got)
	testassert.Eq(t, gcGit(t, f.repo, "for-each-ref", "--format=%(refname)", ref), "")
}

// A promisor remote counts in every spelling Git reads as true, and a value
// Git would not accept counts as a risk; only the spellings of false do not.
func TestPartialCloneReadsPromisorAsAGitBoolean(t *testing.T) {
	for _, tc := range []struct {
		line string
		want bool
	}{
		{"remote.origin.promisor=true", true},
		{"remote.origin.promisor=TRUE", true},
		{"remote.origin.promisor=yes", true},
		{"remote.origin.promisor=on", true},
		{"remote.origin.promisor=1", true},
		{"remote.origin.promisor=2", true},
		{"remote.origin.promisor", true},
		{"remote.origin.promisor=false", false},
		{"remote.origin.promisor=no", false},
		{"remote.origin.promisor=off", false},
		{"remote.origin.promisor=0", false},
		{"remote.origin.promisor=OFF", false},
		{"remote.origin.promisor=", false},
		{"remote.origin.promisor=-0", false},
		{"remote.origin.promisor=0x0", false},
		{"remote.origin.promisor=0k", false},
		{"remote.origin.promisor=0x", true},
		{"remote.origin.promisor=false ", true},
		{"remote.origin.promisor= 0", false},
		{"remote.origin.promisor=0 ", true},
		{"remote.origin.promisor=maybe", true},
		{"extensions.partialclone=origin", true},
		{"extensions.partialclone=", false},
		{"extensions.partialclone= ", false},
		{"remote.origin.url=/tmp/origin.git", false},
	} {
		key, value, set := strings.Cut(tc.line, "=")
		entry := key
		if set {
			entry += "\n" + value
		}
		testassert.CheckEq(t, partialClone("core.bare\nfalse\x00"+entry+"\x00"), tc.want)
	}
}

// On a Git that cannot stop lazy fetching, a partial clone whose promisor is
// enabled as "yes" and that has no extensions.partialclone is still deferred
// before any probe, and the object store does not change.
func TestGCDryRunDefersAPromisorEnabledAsYes(t *testing.T) {
	withoutLazyFetchControl(t)
	f := newGCFixture(t)
	partial := f.usePartialClone()
	f.card(gcTask, "done")
	f.worktree(gcTask, 1)
	// Recent Git no longer writes extensions.partialclone for a blobless
	// clone; exit status 5 means the key was not there.
	if err := exec.Command("git", "-C", partial, "config", "--unset-all", "extensions.partialclone").Run(); err != nil {
		var exit *exec.ExitError
		testassert.False(t, !errors.As(err, &exit) || exit.ExitCode() != 5, err)
	}
	gcGit(t, partial, "config", "remote.origin.promisor", "yes")
	listed := gcGit(t, partial, "config", "--list")
	testassert.False(t, strings.Contains(strings.ToLower(listed), "extensions.partialclone") || !strings.Contains(listed, "remote.origin.promisor=yes"), "the fixture must name the promisor only as yes:\n%s", listed)
	before := gcGit(t, partial, "count-objects", "-v")
	plan := f.run(true)
	testassert.False(t, len(plan.Worktrees.Deferred) != 1 || plan.Worktrees.Deferred[0].Reason != config.Text("gc.client_lazy_fetch_deferred") || plan.Worktrees.Count != 0, "plan: %+v", plan.Worktrees)
	testassert.Eq(t, gcGit(t, partial, "count-objects", "-v"), before, "the object store changed")
}

// The value reaches the check exactly as Git stores it, also on the last
// entry, whose trailing white space a trimmed listing would lose: Git rejects
// "false " as a boolean, so it counts as a risk.
func TestPartialCloneKeepsTheWhiteSpaceOfTheLastValue(t *testing.T) {
	isolateGitConfig(t)
	repo := t.TempDir()
	gcGit(t, repo, "init", "-q")
	file, err := os.OpenFile(filepath.Join(repo, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	testassert.NoErr(t, err)
	_, err = file.WriteString("[remote \"origin\"]\n\tpromisor = \"false \"\n")
	testassert.NoErr(t, errors.Join(err, file.Close()))
	listed, err := gitCommand(t.Context(), repo, "config", "--list", "-z")
	testassert.False(t, err != nil || !strings.HasSuffix(listed, "remote.origin.promisor\nfalse \x00"), "the promisor entry must come last and keep its space: %q %v", listed, err)
	testassert.True(t, partialClone(listed), "a value Git rejects as a boolean counts as a risk")
}
