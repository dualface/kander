package launch

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// moveToLegacyWorktree turns the running generation into one an earlier
// release started: its worktree moves to the client-private location, and
// every private record of the client that names the worktree (credential,
// retained execution, intent) names that place instead, as if the earlier
// release had written them.
func moveToLegacyWorktree(t *testing.T, session *remote.Session, task string) string {
	t.Helper()
	credential, found, err := session.Credential(task)
	testassert.False(t, err != nil || !found, "credential: %v %v", found, err)
	root, err := session.LocalDataRoot()
	testassert.NoErr(t, err)
	current := credential.Worktree
	legacy := filepath.Join(root, "worktrees", task, "g1")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(legacy), 0o700))
	lifecycleGit(t, current, "worktree", "move", current, legacy)
	oldJSON, _ := json.Marshal(current)
	newJSON, _ := json.Marshal(legacy)
	rewritten := 0
	err = filepath.WalkDir(session.Home, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(path) != ".json" {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(data, oldJSON) {
			return nil
		}
		rewritten++
		return os.WriteFile(path, bytes.ReplaceAll(data, oldJSON, newJSON), 0o600)
	})
	testassert.False(t, err != nil || rewritten == 0, "rewrote %d records: %v", rewritten, err)
	moved, _, err := session.Credential(task)
	testassert.False(t, err != nil || moved.Worktree != legacy, "the credential names the legacy worktree: %+v %v", moved, err)
	return legacy
}

// A generation an earlier release started below the client directory keeps
// working: its delivery publishes from there, and a native continuation from
// it creates the next generation below the project main worktree with the
// preserved edits.
func TestRemoteLegacyWorktreeDeliversAndContinuesIntoTheProject(t *testing.T) {
	skipOnWindows(t)
	t.Run("delivery", func(t *testing.T) {
		session, task, _ := remoteGitFixture(t, "legacy-worktree-delivery")
		t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
		testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
		legacy := moveToLegacyWorktree(t, session, task.TaskID)
		testassert.NoErr(t, os.WriteFile(filepath.Join(legacy, "delivered.txt"), []byte("delivered\n"), 0o600))
		lifecycleGit(t, legacy, "add", "delivered.txt")
		lifecycleGit(t, legacy, "commit", "-m", "Deliver from the legacy worktree")
		commit := lifecycleGit(t, legacy, "rev-parse", "HEAD")
		moved, err := session.MoveTask(t.Context(), task.TaskID, api.Move{State: "review", DeliveryCommit: commit})
		testassert.False(t, err != nil || moved.State != "review" || moved.Delivery == nil || moved.Delivery.Commit != commit, "delivery from the legacy worktree: %+v %v", moved, err)
	})
	t.Run("notify", func(t *testing.T) {
		session, task, _ := remoteGitFixture(t, "legacy-worktree-notify")
		t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
		testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
		legacy := moveToLegacyWorktree(t, session, task.TaskID)
		testassert.NoErr(t, os.WriteFile(filepath.Join(legacy, "progress.txt"), []byte("progress\n"), 0o600))
		lifecycleGit(t, legacy, "add", "progress.txt")
		lifecycleGit(t, legacy, "commit", "-m", "Work in the legacy worktree")
		head := lifecycleGit(t, legacy, "rev-parse", "HEAD")
		// Without --base the proposal takes the HEAD of the worktree the
		// credential names.
		request, err := NotifyRemote(task.TaskID, "Synchronize the legacy worktree", "", "", true, 120, DispatchOptions{ID: "legacy-worktree-sync", Kind: "sync"})
		testassert.False(t, err != nil || request.Dispatch == nil || request.Dispatch.Base != head, "notify from the legacy worktree: %+v %v, want base %s", request, err, head)
	})
	t.Run("continuation", func(t *testing.T) {
		session, task, _ := remoteGitFixture(t, "legacy-worktree-continuation")
		t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
		testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
		legacy := moveToLegacyWorktree(t, session, task.TaskID)
		testassert.NoErr(t, os.WriteFile(filepath.Join(legacy, "untracked.txt"), []byte("kept\n"), 0o600))
		old := markRemoteExecutorStopped(t, session, task.TaskID)
		second := taskWorktreePath(t, task.TaskID, "g2")
		t.Setenv("KANBAN_LAUNCH_CWD", second)
		testassert.Eq(t, RunResumeRemote([]string{task.TaskID, "--message", "Continue from the legacy worktree"}), 0, "resume exit")
		next, found, err := session.Credential(task.TaskID)
		testassert.False(t, err != nil || !found || next.Generation != old.Generation+1 || next.Worktree != second, "the next generation lives below the project main worktree: %+v %v", next, err)
		data, err := os.ReadFile(filepath.Join(second, "untracked.txt"))
		testassert.False(t, err != nil || string(data) != "kept\n", "the continuation restores the legacy worktree's edits: %q %v", data, err)
		testassert.NoErr(t, testassert.ErrOf(os.Stat(legacy)), "the legacy worktree stays")
	})
}

// A repository without a main worktree is refused before the claim: the card
// stays in todo with no generation, intent, task branch or worktree.
func TestRemoteStartRefusesABareRepositoryBeforeTheClaim(t *testing.T) {
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, "bare-repository-start")
	wd, err := os.Getwd()
	testassert.NoErr(t, err)
	common := lifecycleGit(t, wd, "remote", "get-url", "origin")
	bare := filepath.Join(t.TempDir(), "work.git")
	lifecycleGit(t, wd, "clone", "--bare", common, bare)
	bare = lifecycleGit(t, bare, "rev-parse", "--path-format=absolute", "--git-common-dir")
	linked := filepath.Join(t.TempDir(), "checkout")
	lifecycleGit(t, bare, "worktree", "add", linked, "v2")
	t.Chdir(linked)
	t.Setenv("KANBAN_LAUNCH_CWD", linked)
	_, err = StartRemote("claude", "tmux", task.TaskID)
	var failure *command.Failure
	testassert.False(t, !errors.As(err, &failure) || failure.Code != CodeMainWorktreeMissing || !strings.Contains(err.Error(), bare), "err = %v, want %s naming %s", err, CodeMainWorktreeMissing, bare)
	card, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || card.State != "todo" || card.Claim != nil, "the card keeps its state without a claim: %+v %v", card, err)
	_, found, err := session.Credential(task.TaskID)
	testassert.False(t, err != nil || found, "no credential: %v %v", found, err)
	testassert.Eq(t, lifecycleGit(t, bare, "for-each-ref", "--format=%(refname)", "refs/heads/kander-task"), "", "no task branch")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(filepath.Join(bare, "worktrees", task.TaskID)))), "nothing in Git's own worktrees directory")
}

// remoteFixtureMiddleware, when set before remoteLifecycleFixture, wraps the
// handler of the fixture server so a test can observe or refuse its requests.
var remoteFixtureMiddleware func(http.Handler) http.Handler

// remoteFixtureNow, when set before remoteLifecycleFixture, is the fixture server clock.
var remoteFixtureNow func() time.Time

func remoteLifecycleFixture(t *testing.T, slug string, origin ...string) (*config.Config, *remote.Session, api.Task, string, string) {
	t.Helper()
	fakeRoot, _, _ := setupBoard(t)
	cwd := t.TempDir()
	if len(origin) != 0 {
		lifecycleGit(t, cwd, "clone", "--branch", "v2", origin[0], cwd)
	}
	t.Chdir(cwd)
	t.Setenv("KANBAN_LAUNCH_CWD", cwd)
	forbidden := filepath.Join(cwd, "forbidden-board")
	t.Setenv(board.EnvBoardDir, forbidden)
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	srv, err := server.Open(server.Options{Now: remoteFixtureNow, DataDir: filepath.Join(t.TempDir(), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	handler := srv.Handler()
	if remoteFixtureMiddleware != nil {
		handler = remoteFixtureMiddleware(handler)
	}
	httpServer := httptest.NewServer(handler)
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	cfg := envConfig("codex", "tmux", nil)
	cfg.Server.URL, cfg.Project.Name = httpServer.URL, "lifecycle-project"
	loadEffective = func() (*config.Config, error) { return cfg, nil }
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	session, err := remote.Open(t.Context(), cfg, cwd)
	testassert.NoErr(t, err)
	initTestPolicy(t, session)
	card := remoteLifecycleTodo(t, session, slug)
	previousWorker := ensureRemoteWorker
	ensureRemoteWorker = func(string) (string, error) { return "", nil }
	t.Cleanup(func() { ensureRemoteWorker = previousWorker })
	return cfg, session, card, forbidden, fakeRoot
}

func remoteLifecycleTodo(t *testing.T, session *remote.Session, slug string) api.Task {
	t.Helper()
	card, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: slug, Title: "Verify remote lifecycle", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: remote-fixture-branch", 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	card, err = session.Project.PutDocument(t.Context(), "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil)
	testassert.NoErr(t, err)
	card, err = session.Project.Move(t.Context(), "", card.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	return card
}

func TestRemoteAdoptionProvesLocalProcessWithoutReadingBoard(t *testing.T) {
	cfg, session, card, forbidden, _ := remoteLifecycleFixture(t, "adopt-local-process")
	grant, err := session.Project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: session.PolicyRevision(), ClientID: session.Client.ClientID(), ExecutionID: "adopt-process", Owner: "codex", Start: &api.StartInput{Session: "codex local-process", Window: "foreground"}})
	testassert.NoErr(t, err)
	facts, err := process.ObserveProcess(t.Context(), os.Getpid())
	if err != nil {
		t.Skipf("native process observation unavailable: %v", err)
	}
	boot, err := process.BootIdentity()
	testassert.NoErr(t, err)
	credential := remote.Credential{ServerURL: session.ServerURL, ClientID: session.Client.ClientID(), ProjectID: session.Info.ID, TaskID: card.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token, AgentPID: facts.PID, AgentStart: facts.Start, BootID: boot, Session: "codex local-process", Window: "foreground"}
	testassert.NoErr(t, session.SaveCredential(credential))
	// With --json the adoption is one object and nothing on stderr.
	code, adopted, diagnostics := commandtest.Capture(func() int {
		return RunResumeRemote([]string{card.TaskID, "--adopt", "--json", "--decision", "explicit local process adoption"})
	})
	want := `{"action":"adopt","task_id":"` + card.TaskID + `"}` + "\n"
	testassert.False(t, code != 0 || diagnostics != "" || adopted != want, "adopt --json: %d %q %q, want %q", code, adopted, diagnostics, want)
	state, err := session.Project.ExecutionState(t.Context(), card.TaskID, *credential.Claim())
	testassert.False(t, err != nil || state.Record.Status != board.ExecutionRunning || state.Task.Revision != grant.Task.Revision, "adoption changed content or failed: %+v %v", state, err)
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "foreign-client"))
	testassert.Err(t, commandRemoteAdopt(cfg, card.TaskID, "foreign attempt"), "foreign host adopted a local executor")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(forbidden))), "adoption read a local board")
}

func TestRemoteLateLaunchFailureKeepsExecutorProgressAndRefusesRelaunch(t *testing.T) {
	skipOnWindows(t)
	_, session, card, forbidden, fakeRoot := remoteLifecycleFixture(t, "late-remote-start")
	lateDiscoveryFailure(t, func() {
		credential, found, err := session.Credential(card.TaskID)
		testassert.False(t, err != nil || !found, "missing launch credential: %v", err)
		current, err := session.Project.Show(t.Context(), card.TaskID)
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(session.Project.PutDocument(t.Context(), "executor-progress", card.TaskID, api.Document{Path: "progress.md", Text: "executor progress must survive late failure", ExpectedRevision: current.Revision}, credential.Claim())))
	})
	result, err := StartRemote("devin", "tmux", card.TaskID)
	requireUnresolved(t, err)
	testassert.Eq(t, exitLaunch(err), 3, "late failure exit")
	testassert.False(t, containerClosed(fakeRoot), "remote launch closed an executor after progress")
	credential, found, err := session.Credential(card.TaskID)
	testassert.False(t, err != nil || !found, "credential lost: %v", err)
	state, err := session.Project.ExecutionState(t.Context(), card.TaskID, *credential.Claim())
	testassert.False(t, err != nil || state.Record.Status != board.ExecutionUnresolved || !state.Standing.Evidence, "late failure state: %+v %v", state, err)
	testassert.NotEq(t, result.Outcome.Container, "", "unresolved result lost the actual pane")
	testassert.NoErr(t, testassert.ErrOf(session.Project.Document(t.Context(), card.TaskID, "progress.md")))
	testassert.Err(t, testassert.ErrOf(StartRemote("devin", "tmux", card.TaskID)), "a retry launched a second executor")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(forbidden))), "start touched a local board")
}

func lifecycleGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid"}, args...)...)
	data, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "Git %v: %s: %v", args, data, err)
	return strings.TrimSpace(string(data))
}

func TestRemoteStartCreatesExecutionWorktreeAndPublishesItsActualHead(t *testing.T) {
	skipOnWindows(t)
	source, head := integrationGit(t)
	lifecycleGit(t, source, "branch", "v2", head)
	bare := filepath.Join(t.TempDir(), "common.git")
	lifecycleGit(t, source, "clone", "--bare", source, bare)
	cfg, session, card, forbidden, fakeRoot := remoteLifecycleFixture(t, "managed-execution-worktree", bare)
	// The project policy says ja, the card says en: the card language must win, and only a card
	// without LANGUAGE falls back to the policy (asserted after the start).
	cfg.AgentLanguage = "ja"
	testassert.
		// cfg carries the fixture's project policy; the scope file changes through Update.
		NoErr(t, testassert.ErrOf(config.Update(func(scope *config.Config) error { scope.AgentLanguage = cfg.AgentLanguage; return nil })))
	putTestPolicy(t, session, cfg)
	worktree := taskWorktreePath(t, card.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", worktree)
	const workerNotice = "the background worker runs another kander version"
	ensureRemoteWorker = func(string) (string, error) { return workerNotice, nil }
	result, err := StartRemote("claude", "tmux", card.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, slices.Contains(result.Warnings, workerNotice+"\n"), "the start result carries the worker notice as a warning: %q", result.Warnings)
	command := lastCommand(t, fakeRoot)
	assertTaskLanguage(t, command, taskFileFromCommand(t, command), "en")
	language, err := resolvePromptLanguage("# A card without LANGUAGE\n", config.InstallPaths{})
	testassert.False(t, err != nil || language != "ja", "fallback language %q (%v), want the policy's ja", language, err)
	credential, found, err := session.Credential(card.TaskID)
	testassert.False(t, err != nil || !found || credential.Worktree != worktree || credential.Branch == "" || credential.BaseCommit != head, "managed workspace: %+v %v", credential, err)
	want := api.ExecutionBranch(session.Info.ID, card.TaskID, credential.Generation)
	testassert.False(t, credential.Branch != want, "task branch = %q, want %q", credential.Branch, want)
	testassert.NotEq(t, result.Outcome.Container, "", "missing launched container")
	baseline, err := session.Project.Delivery(t.Context(), card.TaskID, head)
	testassert.False(t, err != nil || baseline.Purpose != "baseline", "baseline publication: %+v %v", baseline, err)
	_, err = session.Project.Move(t.Context(), "baseline-is-not-completion", card.TaskID, api.Move{State: "review", DeliveryCommit: head}, credential.Claim())
	testassert.True(t, api.IsCode(err, api.CodeEvidenceIncomplete), "baseline granted completion authority: %v", err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(worktree, "implemented.txt"), []byte("execution implementation\n"), 0o600))
	lifecycleGit(t, worktree, "add", "implemented.txt")
	lifecycleGit(t, worktree, "commit", "-m", "Implement execution work")
	implemented := lifecycleGit(t, worktree, "rev-parse", "HEAD")
	// The baseline is already published below refs/heads/kander/<project>/<task>/g1/,
	// so the task branch must not live at a path that is a prefix of it.
	lifecycleGit(t, worktree, "push", "origin", credential.Branch)
	// The invoking view still runs in the main checkout. The shared MoveTask
	// boundary must publish this execution's worktree HEAD, not that checkout.
	moved, err := session.MoveTask(t.Context(), card.TaskID, api.Move{State: "review"})
	testassert.False(t, err != nil || moved.State != "review", "delivery move: %+v %v", moved, err)
	delivery, err := session.Project.Delivery(t.Context(), card.TaskID, implemented)
	testassert.False(t, err != nil || delivery.Purpose != "delivery" || delivery.Generation != credential.Generation, "wrong implementation delivered: %+v %v", delivery, err)
	testassert.Eq(t, lifecycleGit(t, worktree, "ls-remote", "--refs", "origin", delivery.Ref), implemented+"\t"+delivery.Ref, "implementation is absent from common remote")
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	testassert.Eq(t, lifecycleGit(t, cwd, "rev-parse", "HEAD"), head, "start or delivery changed the source checkout")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(forbidden))), "managed start used a local board")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(worktree, "kanban")))), "managed workspace contains a client board")
}

func TestLaunchFailureMessagesFollowRepositoryBinding(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "origin", true: "local"}[local], func(t *testing.T) {
			resetLang(t)
			config.ApplyLanguageArgument([]string{"--lang", "en"})
			t.Setenv(remote.EnvExecutionID, "")
			binding := "https://example.invalid/project.git"
			if local {
				binding = api.LocalRemote("host", strings.Repeat("a", 64))
			}
			session := &remote.Session{Home: t.TempDir(), ServerURL: "http://127.0.0.1:7979", Info: api.Project{ID: "p-messages", Remote: binding}}
			id := "remote.takeover_source_missing"
			if local {
				id = "remote.local_takeover_source_missing"
			}
			_, err := prepareRemoteRestart(t.Context(), session, api.Task{TaskID: "missing-base", State: "working"}, t.TempDir(), remoteLaunchInput{Decision: "explicitly take over"})
			testassert.False(t, err == nil || err.Error() != config.Text(id), "takeover=%v", err)
			id = "remote.reconcile_verify_interrupted"
			if local {
				id = "remote.local_reconcile_verify_interrupted"
			}
			args := []any{"member", "deadline expired", time.Second, "request.json"}
			testassert.Eq(t, reconcileInterruptedMessage(session, args...), config.Text(id, args...), "reconcile")
		})
	}
}

func TestCompletedRemoteLaunchReceiptNeverRestoresReleasedAuthority(t *testing.T) {
	skipOnWindows(t)
	_, session, task, _, _ := remoteLifecycleFixture(t, "completed-launch-receipt")
	first, err := StartRemote("claude", "tmux", task.TaskID)
	testassert.NoErr(t, err)
	old, _, _ := session.Credential(task.TaskID)
	log := os.Getenv("KANBAN_TMUX_LOG")
	before, _ := os.ReadFile(log)
	testassert.
		// A terminal transition ends authority; the completed private receipt remains.
		NoErr(t, testassert.ErrOf(session.Project.Move(t.Context(), client.NewKey(), task.TaskID, api.Move{State: "trash", Result: "trashed", Reason: "test", Decision: "test"}, old.Claim())))
	testassert.NoErr(t, remote.RemoveCredential(session.Home, old))
	second, err := StartRemote("claude", "tmux", task.TaskID)
	testassert.False(t, err != nil || !second.Outcome.Replayed || second.executionID != old.ExecutionID || second.TaskID != first.TaskID, "receipt=%+v %v", second, err)
	_, found, err := session.Credential(task.TaskID)
	testassert.False(t, err != nil || found, "restored bearer: %v %v", found, err)
	after, _ := os.ReadFile(log)
	testassert.True(t, bytes.Equal(before, after), "completed receipt touched terminal")
}

func TestImplicitNativeResumeReopensFrozenHandoffAfterUnknownResponse(t *testing.T) {
	skipOnWindows(t)
	cfg, direct, task, _, _ := remoteLifecycleFixture(t, "implicit-native-handoff-recovery")
	origin := cfg.Server.URL
	var hide atomic.Bool
	var handoffs atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, err := http.NewRequestWithContext(r.Context(), r.Method, origin+r.URL.RequestURI(), r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		req.Header = r.Header.Clone()
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		defer response.Body.Close()
		if strings.HasSuffix(r.URL.Path, "/takeover") {
			handoffs.Add(1)
			if hide.Load() {
				_, _ = io.Copy(io.Discard, response.Body)
				http.Error(w, "hidden committed handoff", 503)
				return
			}
		}
		for key, values := range response.Header {
			for _, v := range values {
				w.Header().Add(key, v)
			}
		}
		w.WriteHeader(response.StatusCode)
		_, _ = io.Copy(w, response.Body)
	}))
	t.Cleanup(proxy.Close)
	cfg.Server.URL = proxy.URL
	testassert.
		// cfg carries the fixture's project policy; the scope file changes through Update.
		NoErr(t, testassert.ErrOf(config.Update(func(scope *config.Config) error { scope.Server.URL = cfg.Server.URL; return nil })))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	local, err := remote.Open(t.Context(), cfg, cwd)
	testassert.NoErr(t, err)
	markRemoteExecutorStopped(t, local, task.TaskID)
	log := os.Getenv("KANBAN_TMUX_LOG")
	before, _ := os.ReadFile(log)
	hide.Store(true)
	args := []string{task.TaskID, "--message", "Continue once after a confirmed local stop"}
	testassert.NotEq(t, RunResumeRemote(args), 0, "hidden response reported success")
	current, err := direct.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || current.Claim.Generation != 2 || current.Claim.Status != api.ClaimActive, "handoff=%+v %v", current, err)
	frozen := current.Claim.ExecutionID
	// The new generation's start has not ended. The retry still reconciles the pending receipt of
	// this command instead of meeting the refusal of an unfinished start.
	if record, err := direct.Project.ExecutionRecord(t.Context(), task.TaskID); err != nil || record.Status != board.ExecutionPending {
		t.Fatalf("record after the hidden handoff: %+v %v", record, err)
	}
	if receipt, found, err := local.PeekAction("native-resume-command", nativeResumeReceipt{Task: task.TaskID, Message: args[2]}); err != nil || !found || receipt.Phase != "pending" {
		t.Fatalf("command receipt: %+v %t %v", receipt, found, err)
	}
	hide.Store(false)
	// Reopening the command happens after the current generation has changed.
	// It must reconcile the old frozen handoff, not queue a new proposal.
	for range 2 {
		testassert.NotEq(t, RunResumeRemote(args), 0, "unlaunched recovery reported a new start")
	}
	current, err = direct.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || current.Claim.Generation != 2 || current.Claim.ExecutionID != frozen || current.Claim.Status != api.ClaimLost, "recovered=%+v %v", current, err)
	after, _ := os.ReadFile(log)
	testassert.True(t, bytes.Equal(before, after), "unknown handoff retry launched a terminal")
	requests, err := direct.Project.Requests(t.Context(), task.TaskID)
	testassert.False(t, err != nil || len(requests) != 0, "retry retargeted a request: %+v %v", requests, err)
	testassert.False(t, handoffs.Load() < 2, "did not replay the original service handoff")
}

func TestNativeOwnerContinuationSupersedesStoppedGenerationQueue(t *testing.T) {
	skipOnWindows(t)
	session, task, _ := remoteGitFixture(t, "stopped-queue-continuation")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g1"))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", task.TaskID)))
	old := markRemoteExecutorStopped(t, session, task.TaskID)
	request, err := session.Project.CreateRequest(t.Context(), client.NewKey(), task.TaskID, api.NewCollabRequest{Kind: api.RequestSync, Message: "Old generation only", TargetGeneration: old.Generation})
	testassert.NoErr(t, err)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, task.TaskID, "g2"))
	args := []string{task.TaskID, "--message", "Explicit owner continuation"}
	testassert.Eq(t, RunResumeRemote(args), 0, "resume exit")
	next, found, err := session.Credential(task.TaskID)
	testassert.False(t, err != nil || !found || next.Generation != old.Generation+1, "successor=%+v %v", next, err)
	requests, err := session.Project.Requests(t.Context(), task.TaskID)
	testassert.False(t, err != nil || len(requests) != 1 || requests[0].ID != request.ID || requests[0].Status != api.RequestSuperseded, "queue=%+v %v", requests, err)
	// Preserve a live local process fact so this is a completed-response retry,
	// not a later intentional continuation after another confirmed stop.
	facts, err := process.ObserveProcess(t.Context(), os.Getpid())
	testassert.NoErr(t, err)
	boot, err := process.BootIdentity()
	testassert.NoErr(t, err)
	next.AgentPID, next.AgentStart, next.BootID = facts.PID, facts.Start, boot
	testassert.NoErr(t, remote.WriteCredential(session.Home, next))
	// The command's completed response can be reread without another handoff.
	log := os.Getenv("KANBAN_TMUX_LOG")
	before, _ := os.ReadFile(log)
	testassert.Eq(t, RunResumeRemote(args), 0, "completed retry exit")
	after, _ := os.ReadFile(log)
	testassert.True(t, bytes.Equal(before, after), "completed command physically replayed")
	testassert.Err(t, testassert.ErrOf(session.Project.Renew(t.Context(), task.TaskID, *old.Claim())), "old worker retained authority")
}

// Sentences of a launch task file that tell the prompts apart, and the parts
// that remoteLaunch adds around the rendered body.
const (
	resumedContextSentence = "This session continues with its earlier context in a new execution generation."
	resumedCheckClause     = "check the Git history and status of the current worktree"
	freshSessionSentence   = "this is a fresh session without its context."
	serverReadPrefix       = "Read the current task from the configured server before writing. The embedded card is a pre-handoff snapshot. Reconcile existing receipts and pending external effects before continuing; never repeat an already accepted or completed action blindly.\n\n"
	generationNote         = "\n\nThe current directory is the worktree and branch prepared for this execution generation. Use this worktree for implementation and keep all predecessor worktrees intact. Task documents and execution authority belong to the configured server project; do not create a local kanban directory.\n"
	earlierGenerationNote  = "Your earlier context may name the worktree and branch of an earlier generation; keep them intact and work only in the current directory."
)

// requireLaunchPrompt checks the task file and the one-line instruction of the
// last launch, a native resume or a takeover of task. continued says that the
// launch resumed the recorded session. It returns the agent command.
func requireLaunchPrompt(t *testing.T, task string, continued bool) string {
	t.Helper()
	command := lastCommand(t, filepath.Dir(os.Getenv("KANBAN_TMUX_LOG")))
	line := "'Resume Kanban task " + task + "; full instructions are in the UTF-8 task file at "
	testassert.True(t, strings.Contains(command, line), "the one-line instruction changed: %s", command)
	taskFile := taskFileFromCommand(t, command)
	t.Cleanup(func() { _ = os.Remove(taskFile) })
	body := mustRead(t, taskFile)
	want := []string{serverReadPrefix, generationNote}
	var unwanted []string
	if continued {
		want = append(want, "Resume Kanban task "+task+".", resumedContextSentence, resumedCheckClause, earlierGenerationNote)
		unwanted = []string{"fresh session"}
	} else {
		want = append(want, "Take over Kanban task "+task+".", freshSessionSentence)
		unwanted = []string{resumedContextSentence, earlierGenerationNote}
	}
	for _, text := range want {
		testassert.Contains(t, body, text, "task file lacks")
	}
	for _, text := range unwanted {
		testassert.NotContains(t, body, text, "task file carries")
	}
	return command
}

func TestNativeResumeThatContinuesTheSessionUsesTheResumePrompt(t *testing.T) {
	skipOnWindows(t)
	_, prior := resumeStoppedExecutor(t, "native-resume-prompt", nil)
	command := requireLaunchPrompt(t, prior.TaskID, true)
	reference, ok := strings.CutPrefix(prior.Session, "claude ")
	testassert.False(t, !ok || reference == "", "the stopped execution records no claude session: %q", prior.Session)
	testassert.False(t, !strings.Contains(command, "--resume") || !strings.Contains(command, reference), "the agent command does not resume %s: %s", reference, command)
}

func TestNativeResumeOfANoneSessionAgentUsesTheTakeoverPrompt(t *testing.T) {
	skipOnWindows(t)
	_, prior := resumeStoppedExecutor(t, "native-prompt-none", &config.AgentSessionDefinition{Mode: "none"})
	requireLaunchPrompt(t, prior.TaskID, false)
}

// A takeover keeps the takeover body, with nothing of a continued session.
func TestTakeoverKeepsTheTakeoverTaskFile(t *testing.T) {
	skipOnWindows(t)
	service, card, _ := remoteGitFixture(t, "takeover-prompt")
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g1"))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", card.TaskID)))
	markRemoteExecutorStopped(t, service, card.TaskID)
	current, err := service.Project.Show(t.Context(), card.TaskID)
	testassert.NoErr(t, err)
	paths, err := currentInstallPaths()
	testassert.NoErr(t, err)
	rendered, err := takeoverAgentPrompt(card.TaskID, "Continue after the stop", paths, "claude", current.State, current.Text)
	testassert.NoErr(t, err)
	body, _ := captureTaskFile(t)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g2"))
	testassert.Eq(t, RunResumeRemote([]string{card.TaskID, "--agent", "claude", "--decision", "Take over the stopped executor", "--message", "Continue after the stop"}), 0, "takeover exit")
	if want := serverReadPrefix + rendered + generationNote; *body != want {
		t.Fatalf("takeover task file:\n%s\nwant:\n%s", *body, want)
	}
	testassert.NotContains(t, requireLaunchPrompt(t, card.TaskID, false), "--resume", "the takeover resumes a session")
}

func TestRemoteNotifyFreezesProposalAndHolderPreparesItAtomically(t *testing.T) {
	_, session, card, forbidden, _ := remoteLifecycleFixture(t, "remote-notification")
	grant, err := session.Project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: session.PolicyRevision(), ClientID: session.Client.ClientID(), ExecutionID: "notification-holder", Owner: "claude", Start: &api.StartInput{Session: "claude notification", Window: "tmux:$1:@1:%1"}})
	testassert.NoErr(t, err)
	credential := remote.Credential{ServerURL: session.ServerURL, ProjectID: session.Info.ID, TaskID: card.TaskID, ClientID: session.Client.ClientID(), ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
	testassert.NoErr(t, session.SaveCredential(credential))
	testassert.NoErr(t, testassert.ErrOf(session.Project.Execution(t.Context(), "", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, *credential.Claim())))
	options := DispatchOptions{ID: "notification-sync", Kind: "sync", Base: strings.Repeat("a", 40)}
	request, err := NotifyRemote(card.TaskID, "Inspect this synchronization", "", "", true, 120, options)
	testassert.False(t, err != nil || request.Status != api.RequestOpen || request.Dispatch == nil, "queued proposal: %+v %v", request, err)
	testassert.False(t, request.AcceptWithin != api.DurationOf(120*time.Second) || request.Dispatch.ConfirmBy.Sub(request.Dispatch.CreatedAt) != 120*time.Second, "service did not freeze the relative acceptance window")
	replay, err := NotifyRemote(card.TaskID, "Inspect this synchronization", "", "", true, 240, options)
	testassert.False(t, err != nil || replay.ID != request.ID || !replay.Dispatch.ConfirmBy.Equal(request.Dispatch.ConfirmBy), "retry reset the proposal: %+v %v", replay, err)
	if _, err := NotifyRemote(card.TaskID, "Different material", "", "", true, 120, options); !api.IsCode(err, api.CodeIdempotencyMismatch) {
		t.Fatalf("proposal changed: %v", err)
	}
	prepared, err := session.Project.DispatchAction(t.Context(), "prepare-proposal", card.TaskID, "prepare", api.DispatchCommand{Input: request.Dispatch, CardRevision: request.CardRevision}, *credential.Claim())
	testassert.False(t, err != nil || prepared.State != board.DispatchPrepared, "holder prepare: %+v %v", prepared, err)
	requests, err := session.Project.Requests(t.Context(), card.TaskID)
	testassert.False(t, err != nil || len(requests) != 1 || requests[0].Status != api.RequestAccepted || requests[0].Revision != request.Revision+1, "proposal and dispatch did not commit together: %+v %v", requests, err)
	current, err := session.Project.Show(t.Context(), card.TaskID)
	testassert.NoErr(t, err)
	again, err := session.Project.DispatchAction(t.Context(), "prepare-new-http-key", card.TaskID, "prepare", api.DispatchCommand{Input: request.Dispatch, CardRevision: current.Revision}, *credential.Claim())
	testassert.False(t, err != nil || again.Revision != prepared.Revision, "formal preparation replay: %+v %v", again, err)
	testassert.NoErr(t, testassert.ErrOf(session.Project.DispatchAction(t.Context(), "end-proposal", card.TaskID, "end", api.DispatchCommand{DispatchID: prepared.Input.ID, Revision: prepared.Revision, State: board.DispatchCancelled, Reason: "fixture cancellation"}, *credential.Claim())))
	options.ID = "stale-notification"
	stale, err := NotifyRemote(card.TaskID, "Inspect the next version", "", "", true, 120, options)
	testassert.NoErr(t, err)
	current, err = session.Project.PutDocument(t.Context(), "later-progress", card.TaskID, api.Document{Path: "progress.md", Text: "Card changed after proposal", ExpectedRevision: stale.CardRevision}, credential.Claim())
	testassert.NoErr(t, err)
	_, err = session.Project.AnswerRequest(t.Context(), client.NewKey(), card.TaskID, stale.ID, api.CollabAnswer{Status: api.RequestAccepted, ExpectedRevision: stale.Revision}, *credential.Claim())
	testassert.True(t, api.IsCode(err, api.CodeRevisionConflict), "stale proposal reserved a terminal effect: %v", err)
	_, err = session.Project.DispatchAction(t.Context(), "stale-formal-preparation", card.TaskID, "prepare", api.DispatchCommand{Input: stale.Dispatch, CardRevision: current.Revision}, *credential.Claim())
	testassert.True(t, api.IsCode(err, api.CodeRevisionConflict), "stale proposal acquired formal authority: %v", err)
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "collaborator"))
	testassert.Err(t, testassert.ErrOf(NotifyRemote(card.TaskID, "Foreign pane", "", "%1", true, 120, DispatchOptions{})), "foreign pane override reached a terminal")
	plain, err := NotifyRemote(card.TaskID, "A shared message", "", "", true, 120, DispatchOptions{})
	testassert.False(t, err != nil || plain.Status != api.RequestOpen || plain.Dispatch != nil || plain.TargetGeneration != credential.Generation, "foreign request: %+v %v", plain, err)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(forbidden))), "notification touched local board")
}

// orchestrateGroupBoard builds a board holding a two-member group plus one card
// whose task group ownership is broken in the given way.
func orchestrateGroupBoard(t *testing.T, brokenMetadata, brokenDiscussion string) (string, string) {
	t.Helper()
	root, _, _ := setupBoard(t)
	loadEffective = func() (*config.Config, error) {
		return envConfig("codex", "tmux", map[string]string{"large": "grok", "small": "codex"}), nil
	}
	group := time.Now().Format("20060102") + "-orchestrate-group"
	for _, slug := range []string{"orchestrate-member-a", "orchestrate-member-b"} {
		_, document := makeBacklog(t, root, slug, true)
		replaceInFile(t, document, "- TASK_GROUP:", "- TASK_GROUP: "+group)
	}
	_, broken := makeBacklog(t, root, "orchestrate-broken", true)
	replaceInFile(t, broken, "- TASK_GROUP:", strings.ReplaceAll(brokenMetadata, "{{g}}", group))
	if brokenDiscussion != "" {
		replaceInFile(t, broken, "## DISCUSSION", "## DISCUSSION\n\n"+strings.ReplaceAll(brokenDiscussion, "{{g}}", group))
	}
	return root, group
}

func TestStartOrchestratorIgnoresCardsOfOtherGroups(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	cases := []struct {
		name       string
		metadata   string
		discussion string
	}{
		{name: "invalid syntax", metadata: "- TASK_GROUP: not a group id"},
		{
			name:     "duplicate lines of other groups",
			metadata: "- TASK_GROUP: 20260101-other-group\n- TASK_GROUP: 20260101-third-group",
		},
		{
			name:       "duplicate empty lines with a legacy value of another group",
			metadata:   "- TASK_GROUP:\n- TASK_GROUP:",
			discussion: "TASK_GROUP: 20260101-other-group",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			root, group := orchestrateGroupBoard(t, testCase.metadata, testCase.discussion)
			loaded, err := board.LoadBoard(root)
			testassert.NoErr(t, err)
			testassert.NotNil(t, loaded.GroupMembership().ErrFor(), "the card under test is not actually broken")
			tasks, _, err := resolveOrchestrateTasks(loaded, []string{group})
			testassert.NoErr(t, err, "an unrelated broken card blocked the plan")
			testassert.Eq(t, len(tasks), 2, "members changed under narrowing")
			for _, task := range tasks {
				testassert.Eq(t, task.TaskGroup, group, "unexpected member")
			}
		})
	}
}

func TestStartOrchestratorStillBlocksOnOwnershipItCannotRuleOut(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	cases := []struct {
		name       string
		metadata   string
		discussion string
	}{
		{
			name:     "duplicate lines naming the group",
			metadata: "- TASK_GROUP: 20260101-other-group\n- TASK_GROUP: {{g}}",
		},
		{
			// The discussion value is what TaskGroupFrom resolves when the
			// metadata lines are empty, so this card may still be a member.
			name:       "duplicate empty lines with a legacy value of the group",
			metadata:   "- TASK_GROUP:\n- TASK_GROUP:",
			discussion: "TASK_GROUP: {{g}}",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			root, group := orchestrateGroupBoard(t, testCase.metadata, testCase.discussion)
			loaded, err := board.LoadBoard(root)
			testassert.NoErr(t, err)
			testassert.Err(t, testassert.ErrOf3(resolveOrchestrateTasks(loaded, []string{group})), "ownership that could hide a member did not block")
		})
	}
}
