package launch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

type lostRecoveryResponse struct {
	remote.ProjectService
	hidden bool
}

func (p *lostRecoveryResponse) CoordinatorAction(ctx context.Context, key, group, action string, input any, proof client.Claim) (board.CoordinatorCheckpoint, error) {
	value, err := p.ProjectService.CoordinatorAction(ctx, key, group, action, input, proof)
	if err == nil && !p.hidden {
		p.hidden = true
		return board.CoordinatorCheckpoint{}, io.ErrUnexpectedEOF
	}
	return value, err
}
func TestRemoteGroupRecoveryReplaysFrozenRequestAfterUnknownResponse(t *testing.T) {
	var elapsed atomic.Int64
	initial := time.Now().UTC()
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Now: func() time.Time { return initial.Add(time.Duration(elapsed.Load())) }, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	cwd := t.TempDir()
	t.Chdir(cwd)
	forbidden := filepath.Join(cwd, "forbidden-board")
	t.Setenv(board.EnvBoardDir, forbidden)
	home := filepath.Join(t.TempDir(), "client")
	t.Setenv(remote.EnvClientHome, home)
	cfg := config.DefaultConfig()
	cfg.Server.URL = httpServer.URL
	cfg.Project.Name = "recovery-client"
	session, err := remote.Open(t.Context(), cfg, cwd)
	testassert.NoErr(t, err)
	group := "20261112-recovery-client-group"
	var members []string
	for _, slug := range []string{"recover-one", "recover-two"} {
		task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Recover a lost member", Language: "en"})
		testassert.NoErr(t, err)
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
		task, err = session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
		testassert.NoErr(t, err)
		task, err = session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
		testassert.NoErr(t, err)
		members = append(members, task.TaskID)
	}
	coordinator, err := session.AcquireCoordinator(t.Context(), board.CoordinatorClaim{GroupID: group, Owner: "codex", Token: "public-label", Basis: "confirmed recovery fixture", Members: members}, "confirmed recovery fixture")
	testassert.NoErr(t, err)
	other, err := client.New(httpServer.URL, "predecessor-host")
	testassert.NoErr(t, err)
	taskGrant, err := other.Project(session.Info.ID).Claim(t.Context(), "", members[0], api.ClaimRequest{BranchMode: "main-develop", ClientID: "predecessor-host", ExecutionID: "predecessor-execution", Owner: "codex"})
	testassert.NoErr(t, err)
	proof, err := session.CoordinatorAuthority(group, nil)
	testassert.NoErr(t, err)
	reconcile := board.CoordinatorReconcile{GroupID: group, ExpectedRevision: coordinator.Checkpoint.Revision, Authority: coordinator.Checkpoint.Authority, Members: map[string]board.CoordinatorObservation{}}
	for _, id := range members {
		task, err := session.Project.Show(t.Context(), id)
		testassert.NoErr(t, err)
		reconcile.Members[id] = board.CoordinatorObservation{Revision: task.Revision}
	}
	reconcile.Members[members[0]] = board.CoordinatorObservation{Revision: taskGrant.Task.Revision, DispatchID: "missing-round", Epoch: 1}
	blocked, err := session.Project.CoordinatorAction(t.Context(), "", group, "reconcile", api.GroupReconcile{Request: reconcile}, proof)
	testassert.NoErr(t, err)
	request := board.CoordinatorRecover{GroupID: group, Member: members[0], ExpectedRevision: blocked.Revision, ExpectedEpoch: blocked.Authority.Epoch, Decision: "user explicitly recovers the lost member", Reason: "restore the execution cycle"}
	elapsed.Store(int64(45 * time.Second))
	testassert.NoErr(t, testassert.ErrOf(session.Project.RenewGroup(t.Context(), group, proof)))
	elapsed.Store(int64(91 * time.Second))
	service := session.Project
	session.Project = &lostRecoveryResponse{ProjectService: service}
	testassert.Err(t, testassert.ErrOf(recoverRemoteCoordinatorMember(t.Context(), session, request)), "hidden response reported as success")
	after, err := service.Show(t.Context(), members[0])
	testassert.False(t, err != nil || after.Claim.Generation != 2, "server did not commit recovery: %+v %v", after, err)
	// A restarted command has no current group credential. Only the frozen call
	// can reconcile the prior effect; acquiring fresh authority would fail.
	credentials, err := remote.Credentials(home)
	testassert.False(t, err != nil || len(credentials) != 1, "credentials: %+v %v", credentials, err)
	testassert.NoErr(t, remote.RemoveCredential(home, credentials[0]))
	elapsed.Store(int64(200 * time.Second))
	reopened := *session
	reopened.Project = service
	value, err := recoverRemoteCoordinatorMember(t.Context(), &reopened, request)
	testassert.False(t, err != nil || len(value.Recoveries) != 1, "frozen retry: %+v %v", value, err)
	replay, err := recoverRemoteCoordinatorMember(t.Context(), &reopened, request)
	testassert.False(t, err != nil || replay.ContentHash != value.ContentHash, "completed retry: %+v %v", replay, err)
	final, err := service.Show(t.Context(), members[0])
	testassert.False(t, err != nil || final.Revision != after.Revision || final.Claim.Generation != 2, "recovery repeated the reset")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(forbidden))), "recovery used local board")
}

type retryRecoveryService struct {
	remote.ProjectService
	failure error
	keys    []string
}

func (p *retryRecoveryService) CoordinatorAction(_ context.Context, key, group, action string, input any, proof client.Claim) (board.CoordinatorCheckpoint, error) {
	p.keys = append(p.keys, key)
	return board.CoordinatorCheckpoint{}, p.failure
}

func TestRemoteGroupRecoveryHTTPFailures(t *testing.T) {
	for _, tc := range []struct {
		status      int
		code, phase string
	}{
		{408, api.CodeInvalidRequest, "pending"},
		{429, api.CodeInvalidRequest, "pending"},
		{500, api.CodeInvalidRequest, "pending"},
		{409, api.CodeRevisionConflict, "failed"},
		{409, api.CodeTakenOver, "failed"},
		{400, api.CodeInvalidRequest, "failed"},
	} {
		t.Run(strconv.Itoa(tc.status)+"/"+tc.code, func(t *testing.T) {
			service := &retryRecoveryService{failure: &api.Error{Status: tc.status, Code: tc.code}}
			session := &remote.Session{Home: t.TempDir(), Project: service}
			request := board.CoordinatorRecover{GroupID: "test-group", Member: "test-task"}
			// Resume a frozen call, so no new authority can be derived.
			journal, _, err := session.BeginAction("coordinator-recover", request)
			testassert.NoErr(t, err)
			journal.Value.Phase = "pending"
			journal.Value.Result, err = json.Marshal(coordinatorRecoveryCall{Schema: 1, Key: "original", Input: api.GroupRecover{Request: request}})
			testassert.NoErr(t, err)
			testassert.NoErr(t, journal.Save())
			testassert.NoErr(t, journal.Close())
			testassert.Err(t, testassert.ErrOf(recoverRemoteCoordinatorMember(t.Context(), session, request)), "expected service failure")
			stored, found, err := session.PeekAction("coordinator-recover", request)
			testassert.False(t, err != nil || !found || stored.Phase != tc.phase, "phase=%q found=%t err=%v, want %q", stored.Phase, found, err, tc.phase)
			if tc.phase == "pending" {
				service.failure = nil
				_, err := recoverRemoteCoordinatorMember(t.Context(), session, request)
				testassert.False(t, err != nil || !slices.Equal(service.keys, []string{"original", "original"}), "retry keys=%v err=%v", service.keys, err)
			}
		})
	}
}

func TestIntegrationCommandRequiresConfiguredService(t *testing.T) {
	setupBoard(t)
	cfg := envConfig("claude", "tmux", nil)
	testassert.Eq(t, runRemoteIntegration(context.Background(), cfg, []string{"integrate", filepath.Join(t.TempDir(), "input.json")}), 1, "unconfigured integration code")
}

func TestIntegrationCommandValidatesInputWithoutLocalBoard(t *testing.T) {
	setupBoard(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	forbidden := filepath.Join(cwd, "forbidden-board")
	t.Setenv(board.EnvBoardDir, forbidden)
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	srv, err := server.Open(server.Options{DataDir: filepath.Join(t.TempDir(), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { hs.Close(); _ = srv.Close() })
	cfg := envConfig("claude", "tmux", nil)
	cfg.Server.URL, cfg.Project.Name = hs.URL, "integration-input"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	for _, test := range []struct {
		name string
		data []byte
		code int
	}{
		{"invalid-utf8", []byte{0xff}, 2},
		{"oversized", make([]byte, 65537), 2},
		{"unknown-field", []byte(`{"unknown":true}`), 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(cwd, test.name+".json")
			testassert.NoErr(t, os.WriteFile(path, test.data, 0600))
			code, out := captureStdout(t, func() int { return RunCoordinatorRemote([]string{"integrate", path}) })
			testassert.False(t, code != test.code || len(out) != 0, "code=%d output=%s", code, out)
		})
	}
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(forbidden))), "integration command touched local board")
}

// projectKeyBackend wraps the tmux-session backend under a test launcher name
// to record the Project passed to Prepare and the startup cwd passed to
// CreateContainer.
type projectKeyBackend struct {
	terminal.Backend
	mu       sync.Mutex
	prepared []recordedPrepare
	created  []recordedCreate
}

type recordedPrepare struct {
	project string
	target  terminal.Target
}

type recordedCreate struct {
	project string
	session string
	cwd     string
}

func (b *projectKeyBackend) Name() string { return "tmux-session-project-key-test" }

func (b *projectKeyBackend) AutoDetect(func(string) string) bool { return false }

func (b *projectKeyBackend) ParseAddress(value string) (terminal.Address, bool) {
	rest, ok := strings.CutPrefix(value, b.Name()+":")
	if !ok {
		return terminal.Address{}, false
	}
	return b.Backend.ParseAddress("tmux-session:" + rest)
}

func (b *projectKeyBackend) ParseFocusAddress(fields []string) (terminal.Address, bool) {
	if len(fields) == 0 || fields[0] != b.Name() {
		return terminal.Address{}, false
	}
	return b.Backend.ParseFocusAddress(append([]string{"tmux-session"}, fields[1:]...))
}

func (b *projectKeyBackend) Prepare(req terminal.PrepareRequest) (terminal.Target, error) {
	target, err := b.Backend.Prepare(req)
	if err == nil {
		b.mu.Lock()
		b.prepared = append(b.prepared, recordedPrepare{project: req.Project, target: target})
		b.mu.Unlock()
	}
	return target, err
}

func (b *projectKeyBackend) CreateContainer(conn terminal.Conn, target terminal.Target, cwd, label string) (terminal.Address, error) {
	b.mu.Lock()
	b.created = append(b.created, recordedCreate{project: target.Project, session: target.Session, cwd: cwd})
	b.mu.Unlock()
	return b.Backend.CreateContainer(conn, target, cwd, label)
}

func (b *projectKeyBackend) reset() {
	b.mu.Lock()
	b.prepared = nil
	b.created = nil
	b.mu.Unlock()
}

var projectKeyProbe = &projectKeyBackend{}

func useProjectKeyBackend(t *testing.T) *projectKeyBackend {
	t.Helper()
	backend, ok := terminal.Lookup("tmux-session")
	testassert.True(t, ok, "tmux-session backend missing")
	projectKeyProbe.mu.Lock()
	projectKeyProbe.Backend = backend
	projectKeyProbe.prepared = nil
	projectKeyProbe.created = nil
	projectKeyProbe.mu.Unlock()
	terminal.Register(projectKeyProbe)
	return projectKeyProbe
}

func TestRemoteStartUsesProjectDirForSessionKeyAndWorktreeForCWD(t *testing.T) {
	skipOnWindows(t)
	isolateExecutionDirTest(t)
	session, first, _ := remoteGitFixture(t, "project-key-first")
	terminal.ReloadDefinitions()
	probe := useProjectKeyBackend(t)

	checkout, err := os.Getwd()
	testassert.NoErr(t, err)
	projectDir := realDir(t, checkout)
	wantSession := "kb-" + terminal.ProjectKey(projectDir)

	firstWorktree := taskWorktreePath(t, first.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", firstWorktree)
	enterSubdirectory(t, checkout)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", probe.Name(), first.TaskID)))
	testassert.False(t, len(probe.prepared) < 2, "prepared calls = %d, want at least 2 (pre-claim and post-worktree)", len(probe.prepared))
	for i, call := range probe.prepared {
		testassert.Eq(t, realDir(t, call.project), projectDir, "first card prepare[%d].project = %q, want project dir %q", i, call.project, projectDir)
		testassert.Eq(t, call.target.Session, wantSession, "first card prepare[%d].session = %q, want %q", i, call.target.Session, wantSession)
	}
	testassert.Eq(t, len(probe.created), 1, "first card CreateContainer calls")
	testassert.Eq(t, realDir(t, probe.created[0].cwd), realDir(t, firstWorktree), "first card CreateContainer cwd")
	testassert.Eq(t, probe.created[0].session, wantSession, "first card CreateContainer session")
	firstSession := probe.created[0].session

	// Start a second card in the same project and verify it resolves the exact
	// same tmux-session name while running in its own execution worktree.
	probe.reset()
	second := remoteLifecycleTodo(t, session, "project-key-second")
	secondWorktree := taskWorktreePath(t, second.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", secondWorktree)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", probe.Name(), second.TaskID)))
	testassert.False(t, len(probe.prepared) < 2, "second card prepared calls = %d, want at least 2", len(probe.prepared))
	for i, call := range probe.prepared {
		testassert.Eq(t, realDir(t, call.project), projectDir, "second card prepare[%d].project = %q, want project dir %q", i, call.project, projectDir)
	}
	testassert.Eq(t, len(probe.created), 1, "second card CreateContainer calls")
	testassert.Eq(t, realDir(t, probe.created[0].cwd), realDir(t, secondWorktree), "second card CreateContainer cwd")
	testassert.Eq(t, probe.created[0].session, firstSession, "second card session")
}

func TestRemoteNativeResumeUsesProjectDirForSessionKey(t *testing.T) {
	skipOnWindows(t)
	isolateExecutionDirTest(t)
	session, card, _ := remoteGitFixture(t, "project-key-native-resume")
	terminal.ReloadDefinitions()
	probe := useProjectKeyBackend(t)

	checkout, err := os.Getwd()
	testassert.NoErr(t, err)
	projectDir := realDir(t, checkout)
	wantSession := "kb-" + terminal.ProjectKey(projectDir)

	worktreeG1 := taskWorktreePath(t, card.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", worktreeG1)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", probe.Name(), card.TaskID)))
	markRemoteExecutorStopped(t, session, card.TaskID)

	probe.reset()
	worktreeG2 := taskWorktreePath(t, card.TaskID, "g2")
	t.Setenv("KANBAN_LAUNCH_CWD", worktreeG2)
	testassert.NoErr(t, testassert.ErrOf(ResumeRemote("claude", probe.Name(), card.TaskID, "Continue work", "user-approved", "", true)))
	testassert.False(t, len(probe.prepared) < 2, "native resume prepared calls = %d, want at least 2", len(probe.prepared))
	for i, call := range probe.prepared {
		testassert.Eq(t, realDir(t, call.project), projectDir, "native resume prepare[%d].project = %q, want project dir %q", i, call.project, projectDir)
		testassert.Eq(t, call.target.Session, wantSession, "native resume prepare[%d].session = %q, want %q", i, call.target.Session, wantSession)
	}
	testassert.Eq(t, len(probe.created), 1, "native resume CreateContainer calls")
	testassert.Eq(t, realDir(t, probe.created[0].cwd), realDir(t, worktreeG2), "native resume CreateContainer cwd")
	testassert.Eq(t, probe.created[0].session, wantSession, "native resume CreateContainer session")
}

// A complete reconcile runs the cleanup of the group's evidence in the
// checkout it verified in, and a failed cleanup only warns.
func TestReconcileRunsTheGroupEvidenceCleanup(t *testing.T) {
	f := newReconcileFixture(t)
	var groups, dirs []string
	saved := cleanGroupEvidence
	t.Cleanup(func() { cleanGroupEvidence = saved })
	cleanGroupEvidence = func(_ context.Context, _ *remote.Session, group, dir string) remote.EvidenceCleanupReport {
		groups, dirs = append(groups, group), append(dirs, dir)
		return remote.EvidenceCleanupReport{Err: errors.New("remote unreachable in the fixture")}
	}
	status, stdout, stderr := f.run()
	testassert.Eq(t, status, 0, "status %d: %s %s", status, stdout, stderr)
	testassert.False(t, len(groups) != 1 || groups[0] != f.group || dirs[0] != f.clone, "cleanup calls: %v %v", groups, dirs)
	testassert.Contains(t, stderr, "remote unreachable in the fixture", "stderr")
}

// The real cleanup of a group whose members are still in flight deletes
// nothing and prints nothing.
func TestReconcileOfAnUnsettledGroupKeepsItsEvidence(t *testing.T) {
	f := newReconcileFixture(t)
	before := runGit(t, f.clone, "ls-remote", "--refs", "origin")
	status, stdout, stderr := f.run()
	testassert.False(t, status != 0 || strings.Contains(stderr, "warning"), "status %d: %s %s", status, stdout, stderr)
	after := runGit(t, f.clone, "ls-remote", "--refs", "origin")
	testassert.False(t, after != before || !strings.Contains(after, "refs/heads/kander/"), "refs changed:\n%s\n%s", before, after)
}

// The command takes the request file through the service with the coordinator
// credential of the group, and prints the checkpoint.
func TestRemoveMemberCommandThroughTheService(t *testing.T) {
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	cwd := t.TempDir()
	t.Chdir(cwd)
	forbidden := filepath.Join(cwd, "forbidden-board")
	t.Setenv(board.EnvBoardDir, forbidden)
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	cfg := config.DefaultConfig()
	cfg.Server.URL = httpServer.URL
	cfg.Project.Name = "remove-member-client"
	session, err := remote.Open(t.Context(), cfg, cwd)
	testassert.NoErr(t, err)
	group := "20261118-remove-client-group"
	var members []string
	for _, slug := range []string{"remove-one", "remove-two"} {
		task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Leave a group", Language: "en"})
		testassert.NoErr(t, err)
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
		task, err = session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
		testassert.NoErr(t, err)
		task, err = session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
		testassert.NoErr(t, err)
		members = append(members, task.TaskID)
	}
	grant, err := session.AcquireCoordinator(t.Context(), board.CoordinatorClaim{GroupID: group, Owner: "codex", Token: "public-label", Basis: "confirmed removal fixture", Members: members}, "confirmed removal fixture")
	testassert.NoErr(t, err)
	c := grant.Checkpoint
	path := filepath.Join(t.TempDir(), "request.json")
	b, _ := json.Marshal(board.CoordinatorRemoveMember{GroupID: group, Member: members[0], ExpectedRevision: c.Revision, ExpectedEpoch: c.Authority.Epoch, Decision: "user-decision", Reason: "depends on another group"})
	testassert.NoErr(t, os.WriteFile(path, b, 0o600))
	status, out := captureStdout(t, func() int { return runRemoteCoordinator(t.Context(), cfg, []string{"remove-member", path}) })
	testassert.Eq(t, status, 0, "status %d: %s", status, out)
	var printed board.CoordinatorCheckpoint
	err = json.Unmarshal(out, &printed)
	testassert.False(t, err != nil || len(printed.Members) != 1 || len(printed.Removals) != 1 || printed.Revision != c.Revision+1, "%+v %v", printed, err)
	task, err := session.Project.Show(t.Context(), members[0])
	testassert.False(t, err != nil || board.TaskGroupFrom(task.Text) != "", "%+v %v", task, err)
	// The same request again names the old revision.
	status, _ = captureStdout(t, func() int { return runRemoteCoordinator(t.Context(), cfg, []string{"remove-member", path}) })
	testassert.False(t, status == 0, "a request on the old revision was accepted")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(forbidden))), "the command used the local board")
}

func TestRemoveMemberCommandRefusesAStartedMemberLocally(t *testing.T) {
	root, task, _, c := launchCoordinatorFixture(t)
	path := filepath.Join(t.TempDir(), "request.json")
	request := board.CoordinatorRemoveMember{GroupID: c.GroupID, Member: task, ExpectedRevision: c.Revision, ExpectedEpoch: c.Authority.Epoch, Decision: "user-decision", Reason: "depends on another group"}
	b, _ := json.Marshal(request)
	testassert.NoErr(t, os.WriteFile(path, b, 0o600))
	testassert.NotEq(t, RunCoordinatorRemote([]string{"remove-member", path}), 0, "a started member left the group")
	after, err := board.ReadCoordinatorCheckpoint(root, c.GroupID)
	testassert.False(t, err != nil || after.Revision != c.Revision || len(after.Members) != 1, "%+v %v", after, err)
}

func TestRemoteResultLaunchUsesFrozenCardAndPreservesUnknownTaskFile(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX terminal fixture")
	root, _, _ := setupBoard(t)
	request := triageRequest(t, root)
	request.ResultSync, request.CardID, request.Agent, request.Launcher = true, "20261112-result-source-task", "claude", "tmux"
	request.CardSnapshot = &board.TaskSummary{TaskID: request.CardID, State: "done", Document: "# Result evidence\n\n- LANGUAGE: ja\n\n## SUMMARY\n\nCompleted.\n"}
	session := &remote.Session{Home: t.TempDir(), ServerURL: "http://127.0.0.1:1", Info: api.Project{ID: "p-result-action"}}
	journal, _, err := session.BeginAction("issue-result-start", "frozen-result-source")
	testassert.NoErr(t, err)
	defer journal.Close()
	request.Action = journal
	t.Setenv("KANBAN_TMUX_RESPAWN_FAIL", "1")
	t.Setenv(remote.EnvExecutionID, "predecessor-execution")
	t.Setenv(remote.EnvCoordinatorExecutionID, "predecessor-coordinator")
	testassert.Err(t, testassert.ErrOf(StartTriage(request)), "terminal failure was not reported")
	testassert.NotEq(t, journal.Value.Window, "", "unknown result launch lost its created scene address")
	testassert.NotEq(t, journal.Value.TaskFile, "", "no retained task file identity")
	t.Cleanup(func() { _ = os.Remove(journal.Value.TaskFile) })
	body := []byte(testkit.ReadFile(t, journal.Value.TaskFile))
	testassert.Contains(t, string(body), "ja", "frozen card language was not used")
	before := []byte(testkit.ReadFile(t, os.Getenv("KANBAN_TMUX_LOG")))
	testassert.Err(t, testassert.ErrOf(StartTriage(request)), "unknown result launch was repeated")
	after, err := os.ReadFile(os.Getenv("KANBAN_TMUX_LOG"))
	testassert.False(t, err != nil || string(after) != string(before), "recovery attempted another terminal operation")
	command := lastCommand(t, root)
	assertTaskLanguage(t, command, journal.Value.TaskFile, "ja")
	testassert.Contains(t, command, remote.EnvExecutionID+"="+journal.Value.ExecutionID, "result session inherited task authority")
}

func TestRemoteResultForegroundRetainsProcessIdentityAndClearsInheritedRole(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX agent script")
	root, _, bin := setupBoard(t)
	request := triageRequest(t, root)
	request.ResultSync, request.CardID, request.Agent, request.Launcher = true, "20261112-foreground-result-task", "claude", "foreground"
	request.CardSnapshot = &board.TaskSummary{TaskID: request.CardID, State: "done", Document: "# Completed\n\n- LANGUAGE: en\n\n## SUMMARY\n\nCompleted.\n"}
	envFile := filepath.Join(t.TempDir(), "result-environment")
	t.Setenv("KANDER_TEST_RESULT_ENV", envFile)
	t.Setenv(remote.EnvExecutionID, "old-task-execution")
	t.Setenv(remote.EnvCoordinatorExecutionID, "old-coordinator")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then printf 'claude fixture\n'; exit 0; fi
printf '%s|%s' "$KANDER_EXECUTION_ID" "$KANDER_COORDINATOR_EXECUTION_ID" > "$KANDER_TEST_RESULT_ENV"
sleep 0.3
`
	foregroundClaude(t, bin, script)
	session := &remote.Session{Home: t.TempDir(), ServerURL: "http://127.0.0.1:1", Info: api.Project{ID: "p-result-process"}}
	journal, _, err := session.BeginAction("issue-result-start", "native-result-source")
	testassert.NoErr(t, err)
	defer journal.Close()
	request.Action = journal
	testassert.NoErr(t, testassert.ErrOf(StartTriage(request)))
	t.Cleanup(func() { _ = os.Remove(journal.Value.TaskFile) })
	testassert.False(t, journal.Value.AgentPID <= 0 || journal.Value.AgentStart == "" || journal.Value.BootID == "", "missing native process identity: %+v", journal.Value)
	data, err := os.ReadFile(envFile)
	testassert.False(t, err != nil || string(data) != journal.Value.ExecutionID+"|", "inherited execution authority: %q %v", data, err)
}

func TestRemoteStartAndPreviewSizeFallback(t *testing.T) {
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())

	// Put a fake agent binary on PATH so agentPreflight succeeds without host tools.
	binDir := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		file := filepath.Join(binDir, name)
		content := "#!/bin/sh\nexit 0\n"
		if runtime.GOOS == "windows" {
			file += ".cmd"
			content = "@echo off\r\nexit /b 0\r\n"
		}
		testassert.NoErr(t, os.WriteFile(file, []byte(content), 0o755))
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	const name = "launch-size"
	id := api.ProjectID(name)
	claimCalled := false
	cardTexts := map[string]string{
		"20261208-nosize-task":  "# Missing size\n\n- TYPE: Chore\n- LANGUAGE: en\n",
		"20261208-badsize-task": "# Invalid size\n\n- TYPE: Chore\n- SIZE: huge\n- LANGUAGE: en\n",
	}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
		case r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: name})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects/"+id+"/tasks/20261208-badsize-task/claim":
			claimCalled = true
			w.WriteHeader(http.StatusInternalServerError)
		default:
			for tid, text := range cardTexts {
				if r.URL.Path == "/api/v1/projects/"+id+"/tasks/"+tid {
					_ = json.NewEncoder(w).Encode(api.Task{TaskID: tid, State: "todo", Revision: 1, Text: text})
					return
				}
			}
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hs.Close)

	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.Launcher = "foreground"
	cfg.KanbanAgent = "claude"
	cfg.KanbanAgents = map[string]string{"routine": "claude", "standard": "claude", "hard": "claude", "frontier": "claude"}
	cfg.Server.URL, cfg.Project.Name = hs.URL, name
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	session, err := remote.Open(context.Background(), cfg, "")
	testassert.NoErr(t, err)

	// Missing SIZE falls back to large in PreviewRemoteStart.
	preview, err := PreviewRemoteStart(context.Background(), session, "20261208-nosize-task")
	testassert.NoErr(t, err, "PreviewRemoteStart missing SIZE")
	testassert.Eq(t, preview.Size, "large", "PreviewRemoteStart missing SIZE")

	// Invalid SIZE fails with board.size_invalid in PreviewRemoteStart.
	if _, err := PreviewRemoteStart(context.Background(), session, "20261208-badsize-task"); err == nil {
		t.Fatal("PreviewRemoteStart invalid SIZE should fail")
	} else {
		var berr *board.Error
		testassert.False(t, !errors.As(err, &berr) || berr.Code != "board.size_invalid", "PreviewRemoteStart invalid SIZE err = %v, want board.size_invalid", err)
	}

	// Invalid SIZE fails before claim in StartRemote.
	_, err = StartRemote("", "foreground", "20261208-badsize-task")
	var berr *board.Error
	testassert.False(t, !errors.As(err, &berr) || berr.Code != "board.size_invalid", "StartRemote invalid SIZE err = %v, want board.size_invalid", err)
	testassert.False(t, claimCalled, "StartRemote should fail with board.size_invalid before claiming")
}

// kander start in server mode refuses an unknown agent with the same error as
// the local start. The card stays in todo and no terminal is touched.
func TestRemoteStartRefusesUnknownAgents(t *testing.T) {
	skipOnWindows(t)
	cfg, direct, task, _, _ := remoteLifecycleFixture(t, "remote-unavailable-agent")
	log := os.Getenv("KANBAN_TMUX_LOG")
	before, _ := os.ReadFile(log)
	for _, agent := range []string{"futureagent", "newagent"} {
		_, err := StartRemote(agent, "tmux", task.TaskID)
		testassert.Err(t, err, "%s: start succeeded", agent)
		testassert.Eq(t, err.Error(), unavailableAgentError(cfg, agent).Error())
		testassert.Contains(t, err.Error(), agent)
		testassert.NotContains(t, err.Error(), "Unsupported Agent", "%s: the generic refusal text leaked: %v", agent, err)
	}
	after, _ := os.ReadFile(log)
	testassert.Eq(t, string(before), string(after), "a refused start touched a terminal")
	current, err := direct.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || current.State != "todo" || current.Claim != nil, "a refused start changed the card: %+v %v", current, err)
}

// The round precheck refuses a shape mismatch with the JSON code notify gives for the same
// input and keeps the resume text; the earlier checks keep their own codes.
func TestResumeRoundShapeRefusalUsesTheDispatchEvidenceCode(t *testing.T) {
	writeEvidence := func(t *testing.T, data string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "evidence.json")
		testassert.NoErr(t, os.WriteFile(path, []byte(data), 0o600))
		return path
	}
	for _, tc := range []struct {
		name    string
		options func(*testing.T) DispatchOptions
		key     string
	}{
		{"default-fix", func(*testing.T) DispatchOptions { return DispatchOptions{} }, "remote.resume_round_default_fix"},
		{"wrap-up", func(*testing.T) DispatchOptions { return DispatchOptions{Kind: "wrap-up"} }, "remote.resume_round_shape_wrap-up"},
		{"sync-fix", func(t *testing.T) DispatchOptions {
			return DispatchOptions{Kind: "sync", EvidenceFile: writeEvidence(t, `{"fix":{"batch_id":"x"}}`)}
		}, "remote.resume_round_shape_sync"},
		{"fix-wrap", func(t *testing.T) DispatchOptions {
			return DispatchOptions{Kind: "fix", EvidenceFile: writeEvidence(t, `{"wrap_up":{}}`)}
		}, "remote.resume_round_shape_fix"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkResumeRound(tc.options(t), "message", "", 120)
			var boardErr *board.Error
			testassert.True(t, errors.As(err, &boardErr), "error %T %v is not a board error", err, err)
			want := config.Text(tc.key)
			testassert.NotEq(t, want, tc.key, "catalog has no text for")
			code, message := command.Describe(err)
			testassert.False(t, code != "board.dispatch_evidence_invalid" || message != want, "describe = %q %q, want board.dispatch_evidence_invalid %q", code, message, want)
		})
	}
	if code, _ := command.Describe(checkResumeRound(DispatchOptions{Kind: "sync"}, "message", "", 90000)); code != command.CodeFailed {
		t.Fatalf("timeout bound code %q, want %s", code, command.CodeFailed)
	}
}

// The recovery command is rendered without a terminal launch, including on Windows.
func TestResumeRoundRecoveryKeepsMessageFileOnEveryPlatform(t *testing.T) {
	for _, tc := range []struct {
		name         string
		windows      bool
		file, quoted string
	}{
		{"POSIX", false, "/tmp/a file's message.txt", `'/tmp/a file'"'"'s message.txt'`},
		{"Windows", true, `C:\a file's dir\message.txt`, `'C:\a file''s dir\message.txt'`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := runtimeWindows
			runtimeWindows = func() bool { return tc.windows }
			t.Cleanup(func() { runtimeWindows = saved })
			unresolved := &UnresolvedError{TaskID: "round-task", Command: "kander", resumeRound: &resumeRoundFailure{
				RequestID: "request-id", Options: DispatchOptions{Kind: "sync"}, MessageFile: tc.file, Timeout: 600,
			}}
			want := "kander notify round-task --kind sync --message-file " + tc.quoted + " --timeout 600"
			steps := unresolved.NextSteps()
			testassert.Contains(t, strings.Join(steps, "\n"), want, "recovery command lost its message file")
			testassert.Contains(t, unresolvedFailure(unresolved).Error(), want, "JSON error lost its message file")
		})
	}
}

func TestKanbanRulesKeepArgvPromisesAndDocumentPane(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	testassert.True(t, ok, "caller")
	// The start contract carries the argv promises; the kanban rules keep the start checks.
	var text string
	for _, name := range []string{"KANDER-KANBAN-RULES.md", "snippets/commands/start.md", "snippets/execute-single.md"} {
		data := []byte(testkit.ReadFile(t, filepath.Join(filepath.Dir(file), "..", "..", "rules", filepath.FromSlash(name))))
		text += string(data) + "\n"
	}
	for _, keep := range []string{
		"Templates replace `{model}`, `{effort}`, `{session}` within argv elements; Kander appends the prompt last. No shell interpolation is used.",
		"The agent command line receives only one instruction containing that absolute path.",
		"The temporary task file of `start` contains only the task ID and fixed requirements; the agent command line receives only one instruction to read that file.",
		"herdr counts as started once `pane run` and any required exact-session discovery succeed; Codex discovers the unique task-bound rollout created after the launch began and persists its ID before best-effort reporting; an agent declaring `session.file` gets no proactive session identity report — its own integration reports the path-kind identity — while for other agents the subsequent session identity report and read-back are best-effort, failures only warn and do not enter the `LaunchFailure` tab close and card rollback path.",
		"tmux/tmux-session count as started only after session discovery and pane marker write succeed.",
	} {
		testassert.Contains(t, text, keep, "missing argv promise")
	}
	for _, added := range []string{
		"When `prompt_delivery.mode` is `pane`, the prompt is not appended to argv",
		"An agent whose `prompt_delivery.mode` is `pane` is rejected before claiming when the resolved launcher is `foreground` or `console`",
		"When `prompt_delivery.mode` is `pane`, herdr also requires prompt delivery to succeed.",
		"When `prompt_delivery.mode` is `pane`, tmux/tmux-session count as started only after prompt delivery succeeds and session discovery and pane marker write succeed.",
		"`blocked` match, prompt-delivery rejection, or ready timeout",
	} {
		testassert.Contains(t, text, added, "missing pane clause")
	}
}
