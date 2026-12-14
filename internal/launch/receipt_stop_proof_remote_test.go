package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// deadStart is a card whose starter died after the claim and before it recorded a window: the
// claim recorded no window, the local credential records neither a window nor an agent process,
// and this host keeps the launch receipt of the execution with its lock free.
type deadStart struct {
	session    *remote.Session
	task       string
	credential remote.Credential
	receipt    string
}

// newDeadStart claims the card of a new fixture for an execution that never recorded an address
// and writes its launch receipt; edit changes the receipt before it is saved. origin binds the
// project to a repository, as remoteLifecycleFixture does.
func newDeadStart(t *testing.T, slug string, edit func(*remote.LocalAction), origin ...string) deadStart {
	t.Helper()
	t.Setenv(remote.EnvExecutionID, "")
	_, session, card, _, _ := remoteLifecycleFixture(t, slug, origin...)
	grant, err := session.Project.Claim(t.Context(), client.NewKey(), card.TaskID, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: session.PolicyRevision(),
		ClientID: session.Client.ClientID(), ExecutionID: remote.NewExecutionID(), Owner: "claude",
		Start: &api.StartInput{Session: "claude", Window: ""}})
	testassert.NoErr(t, err)
	credential := remote.Credential{ServerURL: session.ServerURL, ClientID: session.Client.ClientID(), ProjectID: session.Info.ID,
		TaskID: card.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token,
		RenewInterval: grant.RenewInterval, TTL: grant.TTL, Session: "claude", Window: "", ProjectDir: remote.ProjectDir(mustGetwd(t))}
	testassert.NoErr(t, session.SaveCredential(credential))
	journal, _, err := session.BeginActionGated("task-launch", "dead-start "+card.TaskID, true, nil)
	testassert.NoErr(t, err)
	journal.Value.ExecutionID, journal.Value.TaskID = credential.ExecutionID, card.TaskID
	journal.Value.Phase, journal.Value.AgentCommand, journal.Value.Session = "launching", remote.AgentCommandPending, "claude"
	if edit != nil {
		edit(&journal.Value)
	}
	testassert.NoErr(t, journal.Save())
	testassert.NoErr(t, journal.Close())
	return deadStart{session: session, task: card.TaskID, credential: credential, receipt: journal.Path}
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	return cwd
}

// observe probes the execution and checks that the reason is a fixed sentence: no path of the
// client directory and no receipt file name.
func (d deadStart) observe(t *testing.T) localObservation {
	t.Helper()
	observed := observeLocalExecutionEvidence(t.Context(), d.session, d.credential)
	reason := observed.Presence.Reason
	testassert.False(t, reason == "" || strings.Contains(reason, d.session.Home) || strings.Contains(reason, filepath.Base(d.receipt)) || strings.Contains(reason, filepath.Dir(d.receipt)), "the reason is not a fixed sentence: %q", reason)
	return observed
}

func (d deadStart) wantObserved(t *testing.T, status string, proof bool) {
	t.Helper()
	observed := d.observe(t)
	testassert.False(t, observed.Presence.Status != status || observed.ReceiptProof != proof || observed.Unmarked, "observation = %+v, want %s (receipt proof %t)", observed, status, proof)
}

// deadStartState is everything a refused command must leave as it was.
type deadStartState struct {
	Revision   uint64
	State      string
	Record     string
	Claim      api.ClaimView
	Credential remote.Credential
}

func (d deadStart) state(t *testing.T) deadStartState {
	t.Helper()
	card, err := d.session.Project.Show(t.Context(), d.task)
	testassert.False(t, err != nil || card.Claim == nil, "show: %+v %v", card, err)
	record, err := d.session.Project.ExecutionRecord(t.Context(), d.task)
	testassert.NoErr(t, err)
	credential, found, err := d.session.Credential(d.task)
	testassert.False(t, err != nil || !found, "credential: %t %v", found, err)
	claim := *card.Claim
	return deadStartState{Revision: card.Revision, State: card.State, Record: record.Status, Claim: api.ClaimView{
		ClientID: claim.ClientID, ExecutionID: claim.ExecutionID, Owner: claim.Owner, Generation: claim.Generation, Status: claim.Status,
	}, Credential: credential}
}

func (d deadStart) refused(t *testing.T, args []string, want string) {
	t.Helper()
	before := d.state(t)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(append([]string{d.task}, args...)) })
	testassert.False(t, code == 0 || !strings.Contains(stderr, want), "resume %q: exit %d\nstdout=%s\nstderr=%s\nwant %q", args, code, stdout, stderr, want)
	after := d.state(t)
	testassert.True(t, reflect.DeepEqual(before, after), "the refused resume changed the execution:\nbefore %+v\nafter  %+v", before, after)
}

func TestReceiptProofReadsADeadUnaddressedStartAsStopped(t *testing.T) {
	d := newDeadStart(t, "receipt-proof-pending", nil)
	testassert.Eq(t, d.state(t).Record, board.ExecutionPending, "record")
	d.wantObserved(t, "stopped", true)
	testassert.Eq(t, d.observe(t).Presence.Reason, config.Text(remote.LaunchProofStopped), "reason")
	// The probe released the lock of the receipt.
	file, err := fs.OpenExistingLockFile(d.session.Home, d.receipt+".lock")
	testassert.False(t, err != nil || file == nil, "lock file: %v", err)
	defer file.Close()
	lock, held, err := fs.TryLockExclusive(file)
	testassert.False(t, err != nil || !held, "the probe kept the lock: %t %v", held, err)
	_ = lock.Unlock()
}

func TestReceiptProofReadsAClaimPendingReceiptAsStopped(t *testing.T) {
	newDeadStart(t, "receipt-proof-claim-pending", func(a *remote.LocalAction) { a.Phase = "claim-pending" }).wantObserved(t, "stopped", true)
}

func TestReceiptProofReadsAnUnresolvedRecordAsStopped(t *testing.T) {
	d := newDeadStart(t, "receipt-proof-unresolved", nil)
	testassert.NoErr(t, testassert.ErrOf(d.session.Project.Execution(t.Context(), client.NewKey(), d.task, api.ExecutionUpdate{Action: api.ExecutionUnresolve, Reason: "the starter failed"}, *d.credential.Claim())))
	testassert.Eq(t, d.state(t).Record, board.ExecutionUnresolved, "record")
	d.wantObserved(t, "stopped", true)
}

func TestReceiptProofReleasesADeadStart(t *testing.T) {
	d := newDeadStart(t, "receipt-proof-release", nil)
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{d.task, "--release", "--decision", "the starter died before the agent command"})
	})
	testassert.False(t, code != 0, "release exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	claim := claimOf(t, d.session, d.task)
	testassert.False(t, claim.Status != api.ClaimLost, "claim after release: %+v", claim)
}

func TestReceiptProofLetsATakeoverReplaceADeadStart(t *testing.T) {
	skipOnWindows(t)
	d := newDeadStart(t, "receipt-proof-takeover", nil)
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{d.task, "--agent", "claude", "--decision", "the starter died before the agent command", "--message", "Take over"})
	})
	testassert.False(t, code != 0, "takeover exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	claim := claimOf(t, d.session, d.task)
	testassert.False(t, claim.Generation != d.credential.Generation+1 || claim.Status != api.ClaimActive, "claim after takeover: %+v", claim)
}

func TestReceiptProofTakeoverInABoundProjectNeedsABase(t *testing.T) {
	skipOnWindows(t)
	isolateExecutionDirTest(t)
	source, head := integrationGit(t)
	lifecycleGit(t, source, "branch", "v2", head)
	bare := filepath.Join(t.TempDir(), "common.git")
	lifecycleGit(t, source, "clone", "--bare", source, bare)
	d := newDeadStart(t, "receipt-proof-bound", nil, bare)
	testassert.NotEq(t, d.session.Info.Remote, "", "the fixture project is not bound to a repository")
	args := []string{"--agent", "claude", "--decision", "the starter died before the agent command", "--message", "Take over"}
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(append([]string{d.task}, args...)) })
	testassert.False(t, code == 0 || !strings.Contains(stderr, config.Text("remote.takeover_source_missing")) || strings.Contains(stderr, config.Text("remote.restart_needs_stopped")), "takeover without --base: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, d.task, "g2"))
	if code, stdout, stderr := commandtest.Capture(func() int {
		// --base binds a dispatch round too; sync needs no review evidence.
		return RunResumeRemote(append([]string{d.task, "--base", head, "--kind", "sync"}, args...))
	}); code != 0 {
		t.Fatalf("takeover with --base: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	claim := claimOf(t, d.session, d.task)
	testassert.False(t, claim.Generation != d.credential.Generation+1, "claim after takeover: %+v", claim)
}

func TestReceiptProofRefusesANativeContinuation(t *testing.T) {
	d := newDeadStart(t, "receipt-proof-native", nil)
	d.refused(t, []string{"--decision", "continue natively", "--message", "Continue"}, config.Text("remote.native_unlaunched_requires_takeover", d.task))
}

// A plain resume refuses the unfinished start like notify, and names the takeover and the
// release; adoption needs a live executor.
func TestReceiptProofRefusesPlainResumeAndAdoption(t *testing.T) {
	d := newDeadStart(t, "receipt-proof-plain", nil)
	d.refused(t, []string{"--message", "Continue"}, config.Text("launch.start_unfinished_stopped", d.task, board.ExecutionPending))
	d.refused(t, []string{"--adopt", "--decision", "adopt the dead start"},
		config.Text("launch.adopt_liveness_unconfirmed", d.task, "stopped", config.Text(remote.LaunchProofStopped)))
}

func TestReceiptProofRefusesWhileTheStarterHoldsTheReceipt(t *testing.T) {
	d := newDeadStart(t, "receipt-proof-held", nil)
	file, err := fs.OpenLockFile(d.session.Home, d.receipt+".lock")
	testassert.NoErr(t, err)
	defer file.Close()
	lock, err := fs.LockExclusive(file)
	testassert.NoErr(t, err)
	defer lock.Unlock()
	d.wantObserved(t, "unknown", false)
	needsStopped := config.Text("remote.restart_needs_stopped")
	d.refused(t, []string{"--release", "--decision", "release"}, needsStopped)
	d.refused(t, []string{"--agent", "claude", "--decision", "take over", "--message", "Take over"}, needsStopped)
}

func TestReceiptProofRefusesAStartThatSentTheAgentCommand(t *testing.T) {
	for _, phase := range []string{"launching", "prompt-attempted"} {
		t.Run(phase, func(t *testing.T) {
			d := newDeadStart(t, "receipt-proof-sent-"+phase, func(a *remote.LocalAction) { a.Phase, a.AgentCommand = phase, remote.AgentCommandSent })
			d.wantObserved(t, "unknown", false)
			d.refused(t, []string{"--release", "--decision", "release"}, config.Text("remote.restart_needs_stopped"))
		})
	}
}

func TestReceiptProofReadsUnprovenReceiptsAsUnknown(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*remote.LocalAction)
		then func(*testing.T, deadStart)
	}{
		{name: "no receipt", edit: func(a *remote.LocalAction) { a.ExecutionID = remote.NewExecutionID() }},
		{name: "receipt window", edit: func(a *remote.LocalAction) { a.Window = "tmux:@1:%1" }},
		{name: "older receipt", edit: func(a *remote.LocalAction) { a.AgentCommand = "" }},
		{name: "no lock file", then: func(t *testing.T, d deadStart) {
			testassert.NoErr(t, os.Remove(d.receipt+".lock"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDeadStart(t, "receipt-proof-unknown", tc.edit)
			if tc.then != nil {
				tc.then(t, d)
			}
			d.wantObserved(t, "unknown", false)
			if tc.name == "no lock file" {
				testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(d.receipt+".lock"))), "the probe created the lock file")
			}
		})
	}
}

// An execution with a window or an agent process never uses the receipt: its observation is the
// one it has without any receipt.
func TestReceiptProofIsNotUsedForAnAddressedExecution(t *testing.T) {
	d := newDeadStart(t, "receipt-proof-addressed", nil)
	for _, tc := range []struct {
		name string
		edit func(*remote.Credential)
	}{
		{name: "window", edit: func(c *remote.Credential) { c.Window = "tmux:@1:%1" }},
		{name: "process", edit: func(c *remote.Credential) { c.AgentPID, c.AgentStart, c.BootID = os.Getpid(), "start", "other-boot" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addressed := d.credential
			tc.edit(&addressed)
			withReceipt := observeLocalExecutionEvidence(t.Context(), d.session, addressed)
			withoutReceipt := observeLocalExecutionEvidence(t.Context(), &remote.Session{Info: d.session.Info, ServerURL: d.session.ServerURL, Home: t.TempDir()}, addressed)
			testassert.False(t, withReceipt.ReceiptProof || withoutReceipt.ReceiptProof, "an addressed execution used the receipt: %+v", withReceipt)
			withReceipt.Presence.ObservedAt, withoutReceipt.Presence.ObservedAt = time.Time{}, time.Time{}
			testassert.DeepEq(t, withReceipt, withoutReceipt, "the receipt changed the observation:\nwith")
		})
	}
}

// reconcileFixture is a distributed project with a two-member group whose
// first member delivered a commit through a real origin. Its reconcile
// request asks the client to verify that delivery in Git.
type reconcileFixture struct {
	t       *testing.T
	cfg     *config.Config
	session *remote.Session
	clone   string
	group   string
	member  string
	path    string
	request board.CoordinatorReconcile

	mu       sync.Mutex
	requests map[string]int
	// delayReconcile holds the answer of the next reconcile request after the
	// service applied it.
	delayReconcile time.Duration
}

// isolateTestGit keeps the developer's Git configuration and identity out of
// the fixture repositories.
func isolateTestGit(t *testing.T) {
	t.Helper()
	global := filepath.Join(t.TempDir(), "gitconfig")
	testassert.NoErr(t, os.WriteFile(global, nil, 0o600))
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for name, value := range map[string]string{"GIT_AUTHOR_NAME": "Test", "GIT_AUTHOR_EMAIL": "test@example.invalid", "GIT_COMMITTER_NAME": "Test", "GIT_COMMITTER_EMAIL": "test@example.invalid"} {
		t.Setenv(name, value)
	}
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return testkit.RunGit(t, dir, args...)
}

func newReconcileFixture(t *testing.T) *reconcileFixture {
	t.Helper()
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(remote.EnvExecutionID, "")
	isolateTestGit(t)
	f := &reconcileFixture{t: t, requests: map[string]int{}, group: "20261124-reconcile-deadline-group"}
	root := t.TempDir()
	bare := testkit.InitGitRepo(t, testkit.WithBare(), testkit.WithDir(filepath.Join(root, "origin.git")))
	f.clone = filepath.Join(root, "work")
	runGit(t, root, "clone", "-q", bare, f.clone)
	testassert.NoErr(t, os.WriteFile(filepath.Join(f.clone, "work.txt"), []byte("base\n"), 0o600))
	runGit(t, f.clone, "add", "work.txt")
	runGit(t, f.clone, "commit", "-q", "-m", "Base")
	runGit(t, f.clone, "push", "-q", "origin", "HEAD:refs/heads/develop")
	testassert.NoErr(t, os.WriteFile(filepath.Join(f.clone, "work.txt"), []byte("delivery\n"), 0o600))
	runGit(t, f.clone, "commit", "-q", "-am", "Deliver")
	commit := runGit(t, f.clone, "rev-parse", "HEAD")

	srv, err := server.Open(server.Options{DataDir: filepath.Join(root, "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	handler := srv.Handler()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { f.serve(w, r, handler) }))
	t.Cleanup(func() { hs.Close(); _ = srv.Close() })
	t.Chdir(f.clone)
	t.Setenv(board.EnvBoardDir, filepath.Join(root, "forbidden-board"))
	t.Setenv(remote.EnvClientHome, filepath.Join(root, "client"))
	f.cfg = config.DefaultConfig()
	f.cfg.Server.URL = hs.URL
	f.cfg.Project.Name = "reconcile-deadline"
	ctx := t.Context()
	f.session, err = remote.Open(ctx, f.cfg, f.clone)
	testassert.NoErr(t, err)
	initTestPolicy(t, f.session)
	p := f.session.Project
	var members []string
	for _, slug := range []string{"reconcile-one", "reconcile-two"} {
		task, err := p.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: slug, Title: "Deliver to a group", Language: "en"})
		testassert.NoErr(t, err)
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+f.group, 1)
		text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: task/"+slug, 1)
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
		task, err = p.PutDocument(ctx, "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
		testassert.NoErr(t, err)
		task, err = p.Move(ctx, "", task.TaskID, api.Move{State: "todo"}, nil)
		testassert.NoErr(t, err)
		members = append(members, task.TaskID)
	}
	f.member = members[0]
	coordinator, err := f.session.AcquireCoordinator(ctx, board.CoordinatorClaim{GroupID: f.group, Owner: "codex", Token: "public-label", Basis: "confirmed reconcile fixture", Members: members}, "confirmed reconcile fixture")
	testassert.NoErr(t, err)
	grant, err := p.Claim(ctx, "", f.member, api.ClaimRequest{BranchMode: "main-develop", ClientID: f.session.Client.ClientID(), ExecutionID: "reconcile-member", Owner: "codex"})
	testassert.NoErr(t, err)
	credential := remote.Credential{ServerURL: f.session.ServerURL, ClientID: f.session.Client.ClientID(), ProjectID: f.session.Info.ID, TaskID: f.member, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
	testassert.NoErr(t, f.session.SaveCredential(credential))
	testassert.NoErr(t, testassert.ErrOf(f.session.PublishCommit(ctx, f.clone, f.member, commit, credential)))
	testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "", f.member, api.Move{State: "review", DeliveryCommit: commit}, credential.Claim())))
	f.request = board.CoordinatorReconcile{GroupID: f.group, ExpectedRevision: coordinator.Checkpoint.Revision, Authority: coordinator.Checkpoint.Authority, Members: map[string]board.CoordinatorObservation{}}
	for _, id := range members {
		task, err := p.Show(ctx, id)
		testassert.NoErr(t, err)
		observation := board.CoordinatorObservation{Revision: task.Revision}
		if id == f.member {
			observation.DeliveryCommit = commit
		}
		f.request.Members[id] = observation
	}
	f.path = filepath.Join(t.TempDir(), "reconcile.json")
	data, _ := json.Marshal(f.request)
	testassert.NoErr(t, os.WriteFile(f.path, data, 0o600))
	return f
}

// serve counts the requests by method and the last path segment, and holds a
// reconcile answer when the test asks for it.
func (f *reconcileFixture) serve(w http.ResponseWriter, r *http.Request, handler http.Handler) {
	segments := strings.Split(r.URL.Path, "/")
	f.mu.Lock()
	f.requests[r.Method+" "+segments[len(segments)-1]]++
	delay := time.Duration(0)
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reconcile") {
		delay, f.delayReconcile = f.delayReconcile, 0
	}
	f.mu.Unlock()
	if delay == 0 {
		handler.ServeHTTP(w, r)
		return
	}
	recorded := httptest.NewRecorder()
	handler.ServeHTTP(recorded, r)
	select {
	case <-time.After(delay):
	case <-r.Context().Done():
	}
	for name, values := range recorded.Header() {
		w.Header()[name] = values
	}
	w.WriteHeader(recorded.Code)
	_, _ = w.Write(recorded.Body.Bytes())
}

func (f *reconcileFixture) reconcileRequests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests["POST reconcile"]
}

func (f *reconcileFixture) checkpointRevision() uint64 {
	f.t.Helper()
	view, err := f.session.Project.Group(f.t.Context(), f.group)
	testassert.False(f.t, err != nil || view.Checkpoint == nil, "group: %+v %v", view, err)
	return view.Checkpoint.Revision
}

// run runs the command as the CLI does and returns its exit status, standard
// output and standard error.
func (f *reconcileFixture) run() (int, string, string) {
	f.t.Helper()
	var status int
	var stdout []byte
	stderr := captureStderr(f.t, func() {
		status, stdout = captureStdout(f.t, func() int {
			return runRemoteCoordinator(context.Background(), f.cfg, []string{"reconcile", f.path})
		})
	})
	return status, string(stdout), stderr
}

// reconcile runs the reconcile phases directly and returns the error with its
// stable code.
func (f *reconcileFixture) reconcile(parent context.Context) (board.CoordinatorCheckpoint, error, string) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(parent, coordinatorTimeout)
	defer cancel()
	checkpoint, err := remoteReconcile(parent, ctx, f.session, f.clone, f.path, f.request)
	code := ""
	if err != nil {
		code, _ = command.Describe(err)
	}
	return checkpoint, err, code
}

// notUnreachable fails when a message reports an unreachable server, in the
// language the catalog uses.
func notUnreachable(t *testing.T, message string) {
	t.Helper()
	prefix, _, _ := strings.Cut(config.Text("remote.unreachable", "\x00"), "\x00")
	testassert.CheckFalse(t, strings.Contains(message, prefix) || strings.Contains(message, "server unreachable"), "message %q reports an unreachable server", message)
}

func captureStderr(t *testing.T, run func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	testassert.NoErr(t, err)
	saved := os.Stderr
	os.Stderr = w
	done := make(chan []byte)
	go func() {
		var out bytes.Buffer
		_, _ = io.Copy(&out, r)
		done <- out.Bytes()
	}()
	func() {
		defer func() { os.Stderr = saved }()
		run()
	}()
	w.Close()
	return string(<-done)
}

// setReconcileTimeouts replaces the deadlines of the coordinator commands for
// one test.
func setReconcileTimeouts(t *testing.T, coordinator, verify, request time.Duration) {
	t.Helper()
	savedCoordinator, savedVerify, savedRequest := coordinatorTimeout, reconcileVerifyTimeout, reconcileRequestTimeout
	coordinatorTimeout, reconcileVerifyTimeout, reconcileRequestTimeout = coordinator, verify, request
	t.Cleanup(func() {
		coordinatorTimeout, reconcileVerifyTimeout, reconcileRequestTimeout = savedCoordinator, savedVerify, savedRequest
	})
}

// A verification longer than the request deadline and the deadline of the
// other requests still sends the reconcile request: the request deadline
// starts after the verification.
func TestReconcileRequestDeadlineStartsAfterVerification(t *testing.T) {
	f := newReconcileFixture(t)
	installFakeGit(t)
	// Leave room for binding probes under race instrumentation and load,
	// while keeping verification longer than both request budgets.
	setReconcileTimeouts(t, 5*time.Second, time.Minute, 5*time.Second)
	t.Setenv(envFakeGitSlow, "ls-remote=3s,fetch=3s")
	started := time.Now()
	status, stdout, stderr := f.run()
	testassert.Eq(t, status, 0, "status %d: %s %s", status, stdout, stderr)
	elapsed := time.Since(started)
	testassert.False(t, elapsed < 6*time.Second, "the slow verification took only %s", elapsed)
	var printed reconcileOutput
	err := json.Unmarshal([]byte(stdout), &printed)
	testassert.False(t, err != nil || printed.Result != reconcileComplete || printed.Members[f.member].DeliveryCommit == "", "output %s: %v", stdout, err)
	testassert.Eq(t, f.reconcileRequests(), 1, "reconcile requests")
}

// A verification that outlasts its own deadline sends no reconcile request
// and no verdict, and the failure names the phase, the member, the deadline
// and the next step.
func TestReconcileVerificationDeadlineSendsNothing(t *testing.T) {
	f := newReconcileFixture(t)
	installFakeGit(t)
	setReconcileTimeouts(t, 30*time.Second, 700*time.Millisecond, 30*time.Second)
	t.Setenv(envFakeGitSlow, "ls-remote=5s")
	before := f.checkpointRevision()
	status, stdout, stderr := f.run()
	testassert.Eq(t, status, 1, "status %d: %s %s", status, stdout, stderr)
	// The cause is the local Git error; the text around it names the phase,
	// the member, the deadline and the next step.
	fact := board.CoordinatorGitFacts{Delivery: &board.CoordinatorDelivery{TaskID: f.member, Commit: f.request.Members[f.member].DeliveryCommit}}
	around := strings.Split(config.Text("remote.reconcile_verify_interrupted", describeCoordinatorFact(fact), "\x00", 700*time.Millisecond, f.path), "\x00")
	testassert.CheckFalse(t, len(around) != 2 || !strings.HasPrefix(stderr, "kander: "+around[0]) || !strings.HasSuffix(stderr, around[1]+"\n"), "message %q is not %q", stderr, around)
	for _, want := range []string{f.member, "700ms", "kander coordinator reconcile " + f.path} {
		testassert.CheckContains(t, stderr, want, "message")
	}
	notUnreachable(t, stderr)
	_, err, code := f.reconcile(t.Context())
	testassert.False(t, err == nil || code != codeReconcileVerifyInterrupted, "code %q, error %v", code, err)
	testassert.Eq(t, f.reconcileRequests(), 0, "reconcile requests")
	testassert.Eq(t, f.checkpointRevision(), before, "checkpoint revision")
}

// A Git step that exceeds its own deadline inside a longer verification
// deadline is no verdict either.
func TestReconcileStepDeadlineIsNoVerdict(t *testing.T) {
	f := newReconcileFixture(t)
	installFakeGit(t)
	setReconcileTimeouts(t, 30*time.Second, time.Minute, 30*time.Second)
	saved := remote.GitCommandTimeout
	remote.GitCommandTimeout = 500 * time.Millisecond
	t.Cleanup(func() { remote.GitCommandTimeout = saved })
	t.Setenv(envFakeGitSlow, "ls-remote=5s")
	_, err, code := f.reconcile(t.Context())
	testassert.False(t, err == nil || code != codeReconcileVerifyInterrupted || !strings.Contains(err.Error(), f.member), "code %q, error %v", code, err)
	testassert.Eq(t, f.reconcileRequests(), 0, "reconcile requests")
	view, err := f.session.Project.Group(t.Context(), f.group)
	testassert.False(t, err != nil || len(view.Checkpoint.BlockedMembers()) != 0, "a member is blocked: %+v %v", view.Checkpoint, err)
}

// A reconcile request whose answer comes after its deadline reports an
// unknown result with the next steps, and the same request file then
// completes as a replay without a new checkpoint revision.
func TestReconcileUnknownResultRerunsAsReplay(t *testing.T) {
	f := newReconcileFixture(t)
	setReconcileTimeouts(t, 30*time.Second, time.Minute, time.Second)
	f.delayReconcile = 3 * time.Second
	before := f.checkpointRevision()
	status, stdout, stderr := f.run()
	testassert.Eq(t, status, 1, "status %d: %s %s", status, stdout, stderr)
	if want := "kander: " + config.Text("remote.reconcile_result_unknown", f.group, time.Second, f.path) + "\n"; stderr != want {
		t.Errorf("message %q, want %q", stderr, want)
	}
	for _, want := range []string{"kander coordinator show " + f.group, "kander coordinator reconcile " + f.path} {
		testassert.CheckContains(t, stderr, want, "message")
	}
	notUnreachable(t, stderr)
	applied := f.checkpointRevision()
	testassert.Eq(t, applied, before+1, "checkpoint revision")
	status, stdout, stderr = f.run()
	testassert.Eq(t, status, 0, "rerun status %d: %s %s", status, stdout, stderr)
	var printed reconcileOutput
	err := json.Unmarshal([]byte(stdout), &printed)
	testassert.False(t, err != nil || printed.Result != reconcileComplete || printed.Revision != applied, "rerun output %s: %v", stdout, err)
	testassert.Eq(t, f.checkpointRevision(), applied, "the rerun advanced the checkpoint")
	testassert.Eq(t, f.reconcileRequests(), 2, "reconcile requests")
}

// A command whose context ended before the reconcile request sends nothing
// and does not blame the server.
func TestReconcileRequestIsNotSentAfterTheCommandEnded(t *testing.T) {
	f := newReconcileFixture(t)
	proof, err := f.session.CoordinatorAuthority(f.group, nil)
	testassert.NoErr(t, err)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	for name, parent := range map[string]context.Context{"canceled": canceled, "expired": expired} {
		t.Run(name, func(t *testing.T) {
			_, err := postReconcile(parent, f.session, f.path, api.GroupReconcile{Request: f.request}, proof)
			code, message := command.Describe(err)
			testassert.False(t, code != codeReconcileNotSent || !strings.Contains(message, "kander coordinator reconcile "+f.path), "code %q, message %q", code, message)
			notUnreachable(t, message)
		})
	}
	testassert.Eq(t, f.reconcileRequests(), 0, "reconcile requests")
}

// A server that refuses the connection is still unreachable, with the text of
// before.
func TestReconcileUnreachableServerKeepsItsCode(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	c, err := client.New(closed.URL, "reconcile-unreachable")
	testassert.NoErr(t, err)
	c.Retries = 0
	s := &remote.Session{Client: c, Project: c.Project("project"), Info: api.Project{ID: "project"}}
	_, err = postReconcile(t.Context(), s, "/request.json", api.GroupReconcile{Request: board.CoordinatorReconcile{GroupID: "20261124-unreachable-group"}}, client.Claim{})
	code, message := command.Describe(err)
	testassert.False(t, code != remote.CodeUnreachable || message != config.Text("remote.unreachable", err.Error()) || !strings.HasPrefix(err.Error(), "server unreachable: "), "code %q, message %q", code, message)
}

// releaseFixture is a claimed group on an in-process service, with the client
// configuration the command reads and a counter of the requests that reach it.
type releaseFixture struct {
	session  *remote.Session
	group    string
	grant    api.GroupGrant
	path     string
	requests *atomic.Int64
}

func newReleaseFixture(t *testing.T) *releaseFixture {
	t.Helper()
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	requests := &atomic.Int64{}
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	cwd := t.TempDir()
	t.Chdir(cwd)
	t.Setenv(board.EnvBoardDir, filepath.Join(cwd, "forbidden-board"))
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.Server.URL = httpServer.URL
	cfg.Project.Name = "release-guard"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	session, err := remote.Open(t.Context(), cfg, cwd)
	testassert.NoErr(t, err)
	initTestPolicy(t, session)
	f := &releaseFixture{session: session, group: "20261118-release-group", requests: requests}
	var members []string
	for _, slug := range []string{"release-one", "release-two"} {
		task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Release a group", Language: "en"})
		testassert.NoErr(t, err)
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+f.group, 1)
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
		task, err = session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
		testassert.NoErr(t, err)
		task, err = session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
		testassert.NoErr(t, err)
		members = append(members, task.TaskID)
	}
	f.grant, err = session.AcquireCoordinator(t.Context(), board.CoordinatorClaim{GroupID: f.group, Owner: "codex", Token: "label", Basis: "release fixture", Members: members}, "release fixture")
	testassert.NoErr(t, err)
	f.path = filepath.Join(t.TempDir(), "release.json")
	data, _ := json.Marshal(api.GroupRelease{GroupID: f.group, Reason: "the group is done", Decision: "decision-release"})
	testassert.NoErr(t, os.WriteFile(f.path, data, 0o600))
	requests.Store(0)
	return f
}

// run executes the command and returns its status, standard output and
// standard error.
func (f *releaseFixture) run(t *testing.T, args ...string) (int, []byte, string) {
	t.Helper()
	return captureBoth(t, func() int { return RunCoordinatorRemote(args) })
}

func captureBoth(t *testing.T, run func() int) (int, []byte, string) {
	t.Helper()
	savedErr := os.Stderr
	r, w, err := os.Pipe()
	testassert.NoErr(t, err)
	os.Stderr = w
	status, out := captureStdout(t, run)
	os.Stderr = savedErr
	w.Close()
	var diagnostics bytes.Buffer
	testassert.NoErr(t, testassert.ErrOf(io.Copy(&diagnostics, r)))
	return status, out, diagnostics.String()
}

func (f *releaseFixture) lease(t *testing.T) *api.ClaimView {
	t.Helper()
	view, err := f.session.Project.Group(t.Context(), f.group)
	testassert.False(t, err != nil || view.Claim == nil, "%+v %v", view, err)
	return view.Claim
}

func TestReleaseWithoutConfirmationSendsNothing(t *testing.T) {
	f := newReleaseFixture(t)
	before := *f.lease(t)
	f.requests.Store(0)
	status, out, diagnostics := f.run(t, "release", f.path)
	testassert.False(t, status != 2 || len(out) != 0, "status %d, output %q", status, out)
	testassert.Contains(t, diagnostics, config.Text("remote.coordinator_release_needs_end_execution"), "the consequence is not explained")
	testassert.True(t, slices.Contains(strings.Split(diagnostics, "\n"), "kander coordinator release --end-execution <absolute-release.json>"), "the new syntax is not given on a line of its own: %q", diagnostics)
	testassert.Eq(t, f.requests.Load(), 0, "the command sent")
	// The lease is unchanged. Reading it above sent requests, so compare it.
	after := *f.lease(t)
	testassert.False(t, after.Status != api.ClaimActive || after.Generation != before.Generation || after.ExecutionID != before.ExecutionID, "the lease changed: %+v -> %+v", before, after)
}

func TestReleaseWithConfirmationEndsTheExecution(t *testing.T) {
	f := newReleaseFixture(t)
	status, out, diagnostics := f.run(t, "release", "--end-execution", f.path)
	testassert.Eq(t, status, 0, "status %d: %s %s", status, out, diagnostics)
	var printed map[string]json.RawMessage
	err := json.Unmarshal(out, &printed)
	testassert.False(t, err != nil || len(printed) != 1 || printed["claim"] == nil, "the output shape changed: %s %v", out, err)
	var renewal api.Renewal
	if err := json.Unmarshal(out, &renewal); err != nil || renewal.Claim.Status != api.ClaimReleased || renewal.Claim.Generation != f.grant.Claim.Generation {
		t.Fatalf("%+v %v", renewal, err)
	}
	want := config.Text("remote.coordinator_release_final", f.grant.Claim.ExecutionID, f.group, f.grant.Claim.Generation)
	testassert.Contains(t, diagnostics, want, "diagnostics")
	for _, part := range []string{f.grant.Claim.ExecutionID, f.group, "dismiss"} {
		testassert.Contains(t, diagnostics, part, "diagnostics lack")
	}
}

func TestEndExecutionBelongsToReleaseOnly(t *testing.T) {
	f := newReleaseFixture(t)
	for _, args := range [][]string{
		{"claim", "--end-execution", f.path},
		{"reconcile", "--end-execution", f.path},
		{"show", "--end-execution", f.group},
		{"remove-member", "--end-execution", f.path},
		{"claim", "--end-execution"},
		{"release", "--end-execution"},
		{"release", f.path, "--end-execution"},
		{"release", "--end-execution", "--end-execution"},
		{"release", "--end-execution", f.path, f.path},
	} {
		status, out, _ := f.run(t, args...)
		testassert.CheckFalse(t, status != 2 || len(out) != 0, "%v: status %d, output %q", args, status, out)
	}
	_, _, diagnostics := f.run(t, "release", f.path, "--end-execution")
	testassert.Contains(t, diagnostics, config.Text("remote.coordinator_end_execution_position"), "a flag after the path is not explained")
	testassert.Eq(t, f.requests.Load(), 0, "the commands sent")
	testassert.Eq(t, f.lease(t).Status, api.ClaimActive, "the lease is")
}

// The command tree checks the arguments before the project binding. The refusal of a malformed
// or unconfirmed command comes first, so a coordinator that has no project binding still learns
// the confirmed syntax.
func TestCoordinatorArgumentRefusalPrecedesTheBindingCheck(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	dir := t.TempDir()
	t.Chdir(dir)
	releasePath := filepath.Join(dir, "release.json")
	claimPath := filepath.Join(dir, "claim.json")
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
	run := RunCoordinatorRemote
	status, _, diagnostics := captureBoth(t, func() int { return run([]string{"release", releasePath}) })
	testassert.False(t, status != 2 || !slices.Contains(strings.Split(diagnostics, "\n"), releaseSyntax), "status %d: %q", status, diagnostics)
	status, _, _ = captureBoth(t, func() int { return run([]string{"claim", "--end-execution", claimPath}) })
	testassert.False(t, status != 2, "status %d", status)
	// A well-formed command still needs the binding.
	status, _, diagnostics = captureBoth(t, func() int { return run([]string{"release", "--end-execution", releasePath}) })
	testassert.False(t, status != 1 || !strings.Contains(diagnostics, config.Text("remote.not_configured")), "status %d: %q", status, diagnostics)
}
