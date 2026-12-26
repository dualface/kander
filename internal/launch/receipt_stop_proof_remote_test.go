package launch

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

type deadStart struct {
	session    *remote.Session
	task       string
	credential remote.Credential
	receipt    string
}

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

		return RunResumeRemote(append([]string{d.task, "--base", head}, args...))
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
