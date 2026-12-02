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
	if err != nil {
		t.Fatal(err)
	}
	credential := remote.Credential{ServerURL: session.ServerURL, ClientID: session.Client.ClientID(), ProjectID: session.Info.ID,
		TaskID: card.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token,
		RenewInterval: grant.RenewInterval, TTL: grant.TTL, Session: "claude", Window: "", ProjectDir: remote.ProjectDir(mustGetwd(t))}
	if err := session.SaveCredential(credential); err != nil {
		t.Fatal(err)
	}
	journal, _, err := session.BeginActionGated("task-launch", "dead-start "+card.TaskID, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	journal.Value.ExecutionID, journal.Value.TaskID = credential.ExecutionID, card.TaskID
	journal.Value.Phase, journal.Value.AgentCommand, journal.Value.Session = "launching", remote.AgentCommandPending, "claude"
	if edit != nil {
		edit(&journal.Value)
	}
	if err := journal.Save(); err != nil {
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	return deadStart{session: session, task: card.TaskID, credential: credential, receipt: journal.Path}
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return cwd
}

// observe probes the execution and checks that the reason is a fixed sentence: no path of the
// client directory and no receipt file name.
func (d deadStart) observe(t *testing.T) localObservation {
	t.Helper()
	observed := observeLocalExecutionEvidence(t.Context(), d.session, d.credential)
	reason := observed.Presence.Reason
	if reason == "" || strings.Contains(reason, d.session.Home) || strings.Contains(reason, filepath.Base(d.receipt)) || strings.Contains(reason, filepath.Dir(d.receipt)) {
		t.Fatalf("the reason is not a fixed sentence: %q", reason)
	}
	return observed
}

func (d deadStart) wantObserved(t *testing.T, status string, proof bool) {
	t.Helper()
	if observed := d.observe(t); observed.Presence.Status != status || observed.ReceiptProof != proof || observed.Unmarked {
		t.Fatalf("observation = %+v, want %s (receipt proof %t)", observed, status, proof)
	}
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
	if err != nil || card.Claim == nil {
		t.Fatalf("show: %+v %v", card, err)
	}
	record, err := d.session.Project.ExecutionRecord(t.Context(), d.task)
	if err != nil {
		t.Fatal(err)
	}
	credential, found, err := d.session.Credential(d.task)
	if err != nil || !found {
		t.Fatalf("credential: %t %v", found, err)
	}
	claim := *card.Claim
	return deadStartState{Revision: card.Revision, State: card.State, Record: record.Status, Claim: api.ClaimView{
		ClientID: claim.ClientID, ExecutionID: claim.ExecutionID, Owner: claim.Owner, Generation: claim.Generation, Status: claim.Status,
	}, Credential: credential}
}

func (d deadStart) refused(t *testing.T, args []string, want string) {
	t.Helper()
	before := d.state(t)
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(append([]string{d.task}, args...)) })
	if code == 0 || !strings.Contains(stderr, want) {
		t.Fatalf("resume %q: exit %d\nstdout=%s\nstderr=%s\nwant %q", args, code, stdout, stderr, want)
	}
	if after := d.state(t); !reflect.DeepEqual(before, after) {
		t.Fatalf("the refused resume changed the execution:\nbefore %+v\nafter  %+v", before, after)
	}
}

func TestReceiptProofReadsADeadUnaddressedStartAsStopped(t *testing.T) {
	d := newDeadStart(t, "receipt-proof-pending", nil)
	if record := d.state(t).Record; record != board.ExecutionPending {
		t.Fatalf("record %s, want pending", record)
	}
	d.wantObserved(t, "stopped", true)
	if reason := d.observe(t).Presence.Reason; reason != config.Text(remote.LaunchProofStopped) {
		t.Fatalf("reason %q", reason)
	}
	// The probe released the lock of the receipt.
	file, err := fs.OpenExistingLockFile(d.session.Home, d.receipt+".lock")
	if err != nil || file == nil {
		t.Fatalf("lock file: %v", err)
	}
	defer file.Close()
	lock, held, err := fs.TryLockExclusive(file)
	if err != nil || !held {
		t.Fatalf("the probe kept the lock: %t %v", held, err)
	}
	_ = lock.Unlock()
}

func TestReceiptProofReadsAClaimPendingReceiptAsStopped(t *testing.T) {
	newDeadStart(t, "receipt-proof-claim-pending", func(a *remote.LocalAction) { a.Phase = "claim-pending" }).wantObserved(t, "stopped", true)
}

func TestReceiptProofReadsAnUnresolvedRecordAsStopped(t *testing.T) {
	d := newDeadStart(t, "receipt-proof-unresolved", nil)
	if _, err := d.session.Project.Execution(t.Context(), client.NewKey(), d.task, api.ExecutionUpdate{Action: api.ExecutionUnresolve, Reason: "the starter failed"}, *d.credential.Claim()); err != nil {
		t.Fatal(err)
	}
	if record := d.state(t).Record; record != board.ExecutionUnresolved {
		t.Fatalf("record %s, want unresolved", record)
	}
	d.wantObserved(t, "stopped", true)
}

func TestReceiptProofReleasesADeadStart(t *testing.T) {
	d := newDeadStart(t, "receipt-proof-release", nil)
	if code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{d.task, "--release", "--decision", "the starter died before the agent command"})
	}); code != 0 {
		t.Fatalf("release exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if claim := claimOf(t, d.session, d.task); claim.Status != api.ClaimLost {
		t.Fatalf("claim after release: %+v", claim)
	}
}

func TestReceiptProofLetsATakeoverReplaceADeadStart(t *testing.T) {
	skipOnWindows(t)
	d := newDeadStart(t, "receipt-proof-takeover", nil)
	if code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{d.task, "--agent", "claude", "--decision", "the starter died before the agent command", "--message", "Take over"})
	}); code != 0 {
		t.Fatalf("takeover exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if claim := claimOf(t, d.session, d.task); claim.Generation != d.credential.Generation+1 || claim.Status != api.ClaimActive {
		t.Fatalf("claim after takeover: %+v", claim)
	}
}

func TestReceiptProofTakeoverInABoundProjectNeedsABase(t *testing.T) {
	skipOnWindows(t)
	isolateExecutionDirTest(t)
	source, head := integrationGit(t)
	lifecycleGit(t, source, "branch", "v2", head)
	bare := filepath.Join(t.TempDir(), "common.git")
	lifecycleGit(t, source, "clone", "--bare", source, bare)
	d := newDeadStart(t, "receipt-proof-bound", nil, bare)
	if d.session.Info.Remote == "" {
		t.Fatal("the fixture project is not bound to a repository")
	}
	args := []string{"--agent", "claude", "--decision", "the starter died before the agent command", "--message", "Take over"}
	code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote(append([]string{d.task}, args...)) })
	if code == 0 || !strings.Contains(stderr, config.Text("remote.takeover_source_missing")) || strings.Contains(stderr, config.Text("remote.restart_needs_stopped")) {
		t.Fatalf("takeover without --base: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, d.task, "g2"))
	if code, stdout, stderr := commandtest.Capture(func() int {
		// --base binds a dispatch round too; sync needs no review evidence.
		return RunResumeRemote(append([]string{d.task, "--base", head, "--kind", "sync"}, args...))
	}); code != 0 {
		t.Fatalf("takeover with --base: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if claim := claimOf(t, d.session, d.task); claim.Generation != d.credential.Generation+1 {
		t.Fatalf("claim after takeover: %+v", claim)
	}
}

func TestReceiptProofRefusesANativeContinuation(t *testing.T) {
	d := newDeadStart(t, "receipt-proof-native", nil)
	d.refused(t, []string{"--decision", "continue natively", "--message", "Continue"}, config.Text("remote.native_unlaunched_requires_takeover", d.task))
}

func TestReceiptProofKeepsPlainResumeAndAdoption(t *testing.T) {
	d := newDeadStart(t, "receipt-proof-plain", nil)
	before := d.state(t)
	if code, stdout, stderr := commandtest.Capture(func() int { return RunResumeRemote([]string{d.task, "--message", "Continue"}) }); code != 0 {
		t.Fatalf("plain resume exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if after := d.state(t); !reflect.DeepEqual(before.Claim, after.Claim) || before.Record != after.Record || before.State != after.State || !reflect.DeepEqual(before.Credential, after.Credential) {
		t.Fatalf("plain resume changed the execution:\nbefore %+v\nafter  %+v", before, after)
	}
	d.refused(t, []string{"--adopt", "--decision", "adopt the dead start"},
		config.Text("launch.adopt_liveness_unconfirmed", d.task, "stopped", config.Text(remote.LaunchProofStopped)))
}

func TestReceiptProofRefusesWhileTheStarterHoldsTheReceipt(t *testing.T) {
	d := newDeadStart(t, "receipt-proof-held", nil)
	file, err := fs.OpenLockFile(d.session.Home, d.receipt+".lock")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	lock, err := fs.LockExclusive(file)
	if err != nil {
		t.Fatal(err)
	}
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
			if err := os.Remove(d.receipt + ".lock"); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDeadStart(t, "receipt-proof-unknown", tc.edit)
			if tc.then != nil {
				tc.then(t, d)
			}
			d.wantObserved(t, "unknown", false)
			if tc.name == "no lock file" {
				if _, err := os.Lstat(d.receipt + ".lock"); !os.IsNotExist(err) {
					t.Fatalf("the probe created the lock file: %v", err)
				}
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
			if withReceipt.ReceiptProof || withoutReceipt.ReceiptProof {
				t.Fatalf("an addressed execution used the receipt: %+v", withReceipt)
			}
			withReceipt.Presence.ObservedAt, withoutReceipt.Presence.ObservedAt = time.Time{}, time.Time{}
			if !reflect.DeepEqual(withReceipt, withoutReceipt) {
				t.Fatalf("the receipt changed the observation:\nwith    %+v\nwithout %+v", withReceipt, withoutReceipt)
			}
		})
	}
}
