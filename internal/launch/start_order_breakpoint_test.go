package launch

import (
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
)

type breakpointRig struct {
	mu          sync.Mutex
	now         time.Time
	srv         *server.Server
	httpServer  *httptest.Server
	repoDir     string
	target      *remote.Session
	requester   *remote.Session
	projectName string
	hostName    string
}

func (r *breakpointRig) clock() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.now
}

func (r *breakpointRig) advance(d time.Duration) {
	r.mu.Lock()
	r.now = r.now.Add(d)
	r.mu.Unlock()
}

func (r *breakpointRig) heartbeatTarget(t *testing.T) {
	t.Helper()
	_, err := r.target.Client.Heartbeat(t.Context(), api.HostHeartbeat{
		ClientID:      r.target.Client.ClientID(),
		Name:          r.hostName,
		WorkerID:      "worker-" + r.hostName,
		Version:       "test",
		Accepting:     true,
		OrderProtocol: api.StartOrderProtocol,
		Projects: []api.HostProject{{
			Project:   r.projectName,
			Agents:    []string{"codex", "claude"},
			Launchers: []string{"tmux-session"},
		}},
	}, 0)
	if err != nil {
		t.Fatalf("heartbeat failed: %v", err)
	}
}

func newBreakpointRig(t *testing.T) *breakpointRig {
	t.Helper()
	prevWorker := ensureRemoteWorker
	ensureRemoteWorker = func(string) (string, error) { return "", nil }
	t.Cleanup(func() { ensureRemoteWorker = prevWorker })

	rig := &breakpointRig{
		now:         time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC),
		projectName: "bp-project",
		hostName:    "host-bp",
	}
	srv, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:     rig.clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	rig.srv = srv
	rig.httpServer = httpServer

	// Initialize a minimal git repo with an origin remote so the project
	// supports distributed start orders.
	repoDir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"remote", "add", "origin", "https://example.invalid/bp-project.git"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	rig.repoDir = repoDir
	t.Setenv(board.EnvBoardDir, filepath.Join(t.TempDir(), "forbidden-board"))

	openSession := func(homeName string) *remote.Session {
		t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), homeName))
		cfg := config.DefaultConfig()
		cfg.Server.URL = httpServer.URL
		cfg.Project.Name = rig.projectName
		s, err := remote.Open(t.Context(), cfg, repoDir)
		if err != nil {
			t.Fatalf("open %s session: %v", homeName, err)
		}
		return s
	}
	rig.target = openSession("target-home")
	rig.requester = openSession("requester-home")
	rig.heartbeatTarget(t)
	return rig
}

func (r *breakpointRig) acceptOrder(t *testing.T, slug string) (api.Task, api.StartOrder) {
	t.Helper()
	task := readyCard(t, r.requester, slug, "")
	order, err := r.requester.Project.CreateStartOrder(t.Context(), "", api.NewStartOrder{
		TaskID: task.TaskID,
		Host:   r.hostName,
	})
	if err != nil {
		t.Fatalf("CreateStartOrder(%s): %v", slug, err)
	}
	accepted, err := r.target.Project.AcceptStartOrder(t.Context(), "", order.ID)
	if err != nil {
		t.Fatalf("AcceptStartOrder(%s): %v", slug, err)
	}
	if accepted.State != api.StartOrderAccepted || accepted.Generation != 0 {
		t.Fatalf("expected accepted unbound order, got %+v", accepted)
	}
	return task, accepted
}

// TestStartOrderBreakpointFreezeBeforeClaimBind covers the PMQA-001 crash cut
// between local freezeRemoteLaunch (saving durable claim-pending receipt with
// frozen ClaimKey) and server Claim: the order stays accepted/unbound (gen=0)
// and worker settle (FailStartOrder) cleanly transitions it to failed.
func TestStartOrderBreakpointFreezeBeforeClaimBind(t *testing.T) {
	rig := newBreakpointRig(t)
	task, order := rig.acceptOrder(t, "bp-freeze-before-bind")

	req := api.ClaimRequest{
		ClientID:       rig.target.Client.ClientID(),
		ExecutionID:    "exec-freeze-cut",
		Owner:          "codex",
		PolicyRevision: rig.target.PolicyRevision(),
		BranchMode:     rig.target.BranchMode(),
		StartOrderID:   order.ID,
		Start:          &api.StartInput{Session: "codex pending"},
	}
	journal, _, err := rig.target.BeginAction("bp-freeze-cut", task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if err := freezeRemoteLaunch(journal, task.TaskID, req, nil, false, ""); err != nil {
		t.Fatal(err)
	}
	// Crash cut BEFORE claimJournaled: persist and release journal lock.
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}

	saved, found, err := rig.target.PeekAction("bp-freeze-cut", task.TaskID)
	if err != nil || !found || saved.Phase != "claim-pending" || saved.ClaimKey == "" {
		t.Fatalf("expected frozen claim-pending journal on disk, got found=%v val=%+v err=%v", found, saved, err)
	}
	currentOrder, err := rig.target.Project.StartOrder(t.Context(), order.ID)
	if err != nil {
		t.Fatal(err)
	}
	if currentOrder.State != api.StartOrderAccepted || currentOrder.Generation != 0 {
		t.Fatalf("crash before Claim must leave order accepted and unbound, got %+v", currentOrder)
	}
	// Worker settle reports pre-claim failure cleanly on unbound order.
	failed, err := rig.target.Project.FailStartOrder(t.Context(), "", order.ID, api.StartOrderFailure{
		Code:    "launch_failed",
		Message: "crashed after freeze before claim",
	})
	if err != nil {
		t.Fatalf("FailStartOrder on unbound order failed: %v", err)
	}
	if failed.State != api.StartOrderFailed || failed.Generation != 0 {
		t.Fatalf("expected failed unbound order, got %+v", failed)
	}
}

// TestStartOrderBreakpointBoundClaimPendingRecoversViaRollback covers the
// PMQA-001 crash cut after server Claim bound Generation=1 while the durable
// receipt is still claim-pending (AgentCommandPending): FailStartOrder is
// refused on the bound order, and recoverRemoteLaunch replays the frozen
// ClaimKey, proves no executor was delivered, and rolls back the generation,
// failing the order with OrderReasonRolledBack.
func TestStartOrderBreakpointBoundClaimPendingRecoversViaRollback(t *testing.T) {
	rig := newBreakpointRig(t)
	task, order := rig.acceptOrder(t, "bp-bound-claim-pending")

	req := api.ClaimRequest{
		ClientID:       rig.target.Client.ClientID(),
		ExecutionID:    "exec-bound-pending",
		Owner:          "codex",
		PolicyRevision: rig.target.PolicyRevision(),
		BranchMode:     rig.target.BranchMode(),
		StartOrderID:   order.ID,
		Start:          &api.StartInput{Session: "codex pending"},
	}
	journal, _, err := rig.target.BeginAction("bp-bound-pending", task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	journal.Value.ExecutionID = req.ExecutionID
	if err := freezeRemoteLaunch(journal, task.TaskID, req, nil, false, ""); err != nil {
		t.Fatal(err)
	}
	grant, err := claimJournaled(t.Context(), rig.target, journal, nil)
	if err != nil {
		_ = journal.Close()
		t.Fatal(err)
	}
	// Crash cut BEFORE advancing receipt to launching.
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}

	// Bound order refuses worker FailStartOrder.
	if _, err := rig.target.Project.FailStartOrder(t.Context(), "", order.ID, api.StartOrderFailure{Code: "launch_failed"}); !api.IsCode(err, api.CodeStartOrderRefused) {
		t.Fatalf("expected CodeStartOrderRefused on bound order, got %v", err)
	}
	// Recovery child reopens the frozen claim-pending journal and rolls back.
	reopened, fresh, err := rig.target.BeginAction("bp-bound-pending", task.TaskID)
	if err != nil || fresh {
		t.Fatalf("expected reopened existing journal, fresh=%v err=%v", fresh, err)
	}
	defer reopened.Close()
	if err := recoverRemoteLaunch(t.Context(), rig.target, reopened); err == nil {
		t.Fatal("expected reconciled-no-executor error from recoverRemoteLaunch")
	}
	if reopened.Value.Phase != "failed" {
		t.Fatalf("expected journal phase=failed after unlaunched rollback, got %+v", reopened.Value)
	}
	afterOrder, err := rig.target.Project.StartOrder(t.Context(), order.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterOrder.State != api.StartOrderFailed || afterOrder.Reason == nil || afterOrder.Reason.Code != api.OrderReasonRolledBack || afterOrder.Generation != grant.Claim.Generation {
		t.Fatalf("expected failed(launch_rolled_back) bound order, got %+v", afterOrder)
	}
}

// TestStartOrderBreakpointBoundLaunchingUnresolvedAndTakeoverRetires covers the
// PMQA-001 crash cut after saving the durable launching receipt (before confirm):
//   - worker FailStartOrder is refused on the bound order;
//   - recoverRemoteLaunch conservatively marks the journal unresolved without
//     rolling back or double-launching;
//   - standalone retirement after lease TTL expiry proceeds via explicit
//     user-authorized Takeover, superseding the order (OrderReasonSuperseded) and
//     advancing the card to Generation 2.
func TestStartOrderBreakpointBoundLaunchingUnresolvedAndTakeoverRetires(t *testing.T) {
	rig := newBreakpointRig(t)
	task, order := rig.acceptOrder(t, "bp-bound-launching")

	req := api.ClaimRequest{
		ClientID:       rig.target.Client.ClientID(),
		ExecutionID:    "exec-bound-launching",
		Owner:          "codex",
		PolicyRevision: rig.target.PolicyRevision(),
		BranchMode:     rig.target.BranchMode(),
		StartOrderID:   order.ID,
		Start:          &api.StartInput{Session: "codex pending"},
	}
	journal, _, err := rig.target.BeginAction("bp-bound-launching", task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	journal.Value.ExecutionID = req.ExecutionID
	if err := freezeRemoteLaunch(journal, task.TaskID, req, nil, false, ""); err != nil {
		t.Fatal(err)
	}
	grant, err := claimJournaled(t.Context(), rig.target, journal, nil)
	if err != nil {
		_ = journal.Close()
		t.Fatal(err)
	}
	// Crash after the command boundary but before ExecutionConfirm.
	journal.Value.Phase = "launching"
	journal.Value.AgentCommand = remote.AgentCommandSent
	if err := journal.SaveDurable(); err != nil {
		_ = journal.Close()
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}

	// Worker settle cannot fail a bound order.
	if _, err := rig.target.Project.FailStartOrder(t.Context(), "", order.ID, api.StartOrderFailure{Code: "launch_failed"}); !api.IsCode(err, api.CodeStartOrderRefused) {
		t.Fatalf("expected CodeStartOrderRefused on bound launching order, got %v", err)
	}

	// Recovery child sees Phase=launching, marks journal unresolved, and refuses
	// to roll back or start a second executor.
	reopened, fresh, err := rig.target.BeginAction("bp-bound-launching", task.TaskID)
	if err != nil || fresh {
		t.Fatalf("expected reopened existing journal, fresh=%v err=%v", fresh, err)
	}
	err = recoverRemoteLaunch(t.Context(), rig.target, reopened)
	var unresolved *UnresolvedError
	if !errors.As(err, &unresolved) {
		_ = reopened.Close()
		t.Fatalf("expected UnresolvedError from recoverRemoteLaunch on launching journal, got %v", err)
	}
	if reopened.Value.Phase != "unresolved" {
		_ = reopened.Close()
		t.Fatalf("expected journal phase=unresolved, got %+v", reopened.Value)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}

	// Even after advancing past HostOnlineWindow + StartOrderAcceptWindow + lease TTL,
	// automatic server sweep does NOT expire or host-lost-fail a bound order.
	rig.advance(180 * time.Second)
	rig.heartbeatTarget(t)
	stillBound, err := rig.requester.Project.StartOrder(t.Context(), order.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stillBound.State != api.StartOrderAccepted || stillBound.Generation != grant.Claim.Generation {
		t.Fatalf("bound order must remain accepted until explicit takeover, got %+v", stillBound)
	}

	// Standalone retirement proceeds via explicit user-authorized Takeover once
	// the lease TTL expired, superseding the bound order and advancing to gen 2.
	shown, err := rig.requester.Project.Show(t.Context(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	takeoverGrant, err := rig.requester.Project.Takeover(t.Context(), "", task.TaskID, api.ClaimRequest{
		ClientID:           rig.requester.Client.ClientID(),
		ExecutionID:        "exec-standalone-takeover",
		Owner:              "claude",
		PolicyRevision:     rig.requester.PolicyRevision(),
		BranchMode:         rig.requester.BranchMode(),
		Decision:           "user:authorized standalone takeover after launching crash",
		ExpectedGeneration: grant.Claim.Generation,
		ExpectedRevision:   shown.Revision,
	})
	if err != nil {
		t.Fatalf("standalone Takeover after lease TTL expiry failed: %v", err)
	}
	if takeoverGrant.Claim.Generation != grant.Claim.Generation+1 {
		t.Fatalf("expected takeover generation=%d, got %d", grant.Claim.Generation+1, takeoverGrant.Claim.Generation)
	}
	superseded, err := rig.requester.Project.StartOrder(t.Context(), order.ID)
	if err != nil {
		t.Fatal(err)
	}
	if superseded.State != api.StartOrderFailed || superseded.Reason == nil || superseded.Reason.Code != api.OrderReasonSuperseded {
		t.Fatalf("expected bound order failed(superseded) after standalone Takeover, got %+v", superseded)
	}
}

// Both observers reopen the same receipt after the starter releases its lock.
func TestStartOrderBreakpointRecoveryMatchesStopProof(t *testing.T) {
	for _, phase := range []string{"claim-pending", "launching", "prompt-attempted", "unresolved", "unknown"} {
		for _, window := range []string{"", "tmux:$1:@1:%1"} {
			for _, command := range []string{"", remote.AgentCommandPending, remote.AgentCommandSent} {
				t.Run(phase+"/"+window+"/"+command, func(t *testing.T) {
					checkRecoveryStopProof(t, phase, window, command)
				})
			}
		}
	}
}

func checkRecoveryStopProof(t *testing.T, phase, window, command string) {
	rig := newBreakpointRig(t)
	task, order := rig.acceptOrder(t, "bp-matrix")
	session := rig.target
	journal, _, err := session.BeginAction("task-launch", task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	req := api.ClaimRequest{
		ClientID: session.Client.ClientID(), ExecutionID: journal.Value.ExecutionID, Owner: "codex",
		PolicyRevision: session.PolicyRevision(), BranchMode: session.BranchMode(),
		StartOrderID: order.ID, Start: &api.StartInput{Session: "codex pending"},
	}
	if err := freezeRemoteLaunch(journal, task.TaskID, req, nil, false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := claimJournaled(t.Context(), session, journal, nil); err != nil {
		t.Fatal(err)
	}
	journal.Value.Phase, journal.Value.Window, journal.Value.AgentCommand = phase, window, command
	if err := journal.SaveDurable(); err != nil {
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	want := (phase == "claim-pending" || phase == "launching") && window == "" && command == remote.AgentCommandPending
	proof, err := session.TaskLaunchStopProof(t.Context(), remote.Credential{TaskID: task.TaskID, ExecutionID: req.ExecutionID})
	if err != nil || proof.Stopped != want {
		t.Fatalf("proof=%+v err=%v, want stopped=%t", proof, err, want)
	}
	reopened, fresh, err := session.BeginAction("task-launch", task.TaskID)
	if err != nil || fresh {
		t.Fatalf("reopen: fresh=%t err=%v", fresh, err)
	}
	defer reopened.Close()
	err = recoverRemoteLaunch(t.Context(), session, reopened)
	if want {
		after, readErr := session.Project.StartOrder(t.Context(), order.ID)
		if readErr != nil || after.State != api.StartOrderFailed || after.Reason == nil || after.Reason.Code != api.OrderReasonRolledBack || reopened.Value.Phase != "failed" {
			t.Fatalf("rollback: order=%+v readErr=%v recovery=%v", after, readErr, err)
		}
		return
	}
	requireUnresolved(t, err)
	if reopened.Value.Phase != "unresolved" {
		t.Fatalf("phase=%q, want unresolved", reopened.Value.Phase)
	}
}
