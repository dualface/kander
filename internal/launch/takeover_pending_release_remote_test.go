package launch

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/remote"
)

const launcherlessTakeoverDecision = "decision-20261205: the user authorized the launcherless takeover"

// editStateTask changes the task the test server answers on the execution state route, the route
// a release, a takeover, and an adoption read.
func (f *unresumableFixture) editStateTask(edit func(*api.Task)) {
	f.route.mu.Lock()
	defer f.route.mu.Unlock()
	f.route.stateTaskEdit = edit
}

// takeOverWithoutLauncher records a legacy launcherless takeover/pending directly via
// Project.Takeover (with Start == nil) and saves the local credential on this host, matching what
// earlier v2 clients left behind before real /reclaim existed.
func (f *unresumableFixture) takeOverWithoutLauncher(t *testing.T, executionID string) remote.Credential {
	t.Helper()
	if executionID == "" {
		executionID = remote.NewExecutionID()
	}
	current, err := f.session.Project.Show(t.Context(), f.card.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	var expectedGen uint64
	if current.Claim != nil {
		expectedGen = current.Claim.Generation
	}
	grant, err := f.session.Project.Takeover(t.Context(), client.NewKey(), f.card.TaskID, api.ClaimRequest{
		BranchMode:         "main-develop",
		PolicyRevision:     f.session.PolicyRevision(),
		ClientID:           f.session.Client.ClientID(),
		ExecutionID:        executionID,
		Owner:              "claude",
		Decision:           launcherlessTakeoverDecision,
		ExpectedRevision:   current.Revision,
		ExpectedGeneration: expectedGen,
	})
	if err != nil {
		t.Fatalf("Project.Takeover without Start: %v", err)
	}
	credential := remote.Credential{
		ServerURL: f.session.ServerURL, ClientID: f.session.Client.ClientID(), ProjectID: f.session.Info.ID,
		TaskID: grant.Task.TaskID, ExecutionID: executionID, Generation: grant.Claim.Generation, Token: grant.Token,
		RenewInterval: grant.RenewInterval, TTL: grant.TTL, RenewedAt: time.Now().UTC(),
	}
	if err := f.session.SaveCredential(credential); err != nil {
		t.Fatal(err)
	}
	return credential
}

// newLauncherlessTakeoverFixture builds a standalone card whose current execution is a legacy
// launcherless takeover/pending recorded via Project.Takeover without Start on this host.
func newLauncherlessTakeoverFixture(t *testing.T, slug string, beforeLapse func(*unresumableFixture, *client.Project, client.Claim)) (*unresumableFixture, remote.Credential) {
	t.Helper()
	offset := lateFailureClock(t)
	f := newUnresumableFixture(t, slug)
	otherProject, otherProof := f.otherHostSelfClaim(t)
	if beforeLapse != nil {
		beforeLapse(f, otherProject, otherProof)
	}
	offset.Store(int64(api.DefaultTTL + time.Minute))
	credential := f.takeOverWithoutLauncher(t, "")
	record := f.record(t)
	if record.Kind != board.ExecutionTakeover || record.Status != board.ExecutionPending || record.Session != "" || record.Window != "" {
		t.Fatalf("record after launcherless takeover: %+v", record)
	}
	claim := claimOf(t, f.session, f.card.TaskID)
	if claim.Status != api.ClaimActive || claim.ClientID != f.session.Client.ClientID() {
		t.Fatalf("claim after launcherless takeover: %+v", claim)
	}
	loaded, found, err := f.session.Credential(f.card.TaskID)
	if err != nil || !found || loaded.Window != "" || loaded.Session != "" || loaded.AgentPID != 0 {
		t.Fatalf("credential after launcherless takeover: found=%t err=%v %+v", found, err, loaded)
	}
	return f, credential
}

func TestLauncherlessTakeoverReleaseDeclaresTheStop(t *testing.T) {
	f, _ := newLauncherlessTakeoverFixture(t, "takeover-pending-release", nil)
	f.release(t)
}

func TestLauncherlessTakeoverReleaseOnReviewCard(t *testing.T) {
	f, _ := newLauncherlessTakeoverFixture(t, "takeover-pending-release-review", func(f *unresumableFixture, otherProject *client.Project, otherProof client.Claim) {
		if _, err := otherProject.Move(t.Context(), "", f.card.TaskID, api.Move{State: "review"}, &otherProof); err != nil {
			t.Fatal(err)
		}
	})
	f.release(t)
}

func TestLauncherlessTakeoverTakeoverAfterReleaseOnSameHost(t *testing.T) {
	skipOnWindows(t)
	f, credential := newLauncherlessTakeoverFixture(t, "takeover-pending-takeover-same", nil)
	f.release(t)
	if code, stdout, stderr := f.resume("--agent", "claude", "--decision", launcherlessTakeoverDecision, "--message", "Take over"); code != 0 {
		t.Fatalf("takeover: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if claim := claimOf(t, f.session, f.card.TaskID); claim.Generation != credential.Generation+1 || claim.Status != api.ClaimActive {
		t.Fatalf("claim after the takeover: %+v", claim)
	}
	if record := f.record(t); record.Kind != board.ExecutionTakeover {
		t.Fatalf("record after the takeover: %+v", record)
	}
}

func TestLauncherlessTakeoverAfterReleaseRefusesPlainResumeAndNotify(t *testing.T) {
	f, _ := newLauncherlessTakeoverFixture(t, "takeover-pending-after-release", nil)
	f.release(t)
	task := f.card.TaskID
	want := config.Text("launch.launcherless_takeover_take_over", task)
	if !strings.Contains(want, "kander resume "+task+" --agent <agent> --decision") ||
		strings.Contains(want, "--release") ||
		strings.Contains(want, "--adopt") {
		t.Fatalf("unexpected non-active takeover text: %s", want)
	}
	probe := stubProbe(t, observedAs("unknown", false))
	err := f.refusedNotify(t, want)
	startUnfinishedText(t, err, want)
	f.refusedResume(t, want)
	code, stdout, stderr := f.resume("--json", "--message", "Continue")
	var refusal struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if code != 1 || stdout != "" || json.Unmarshal([]byte(stderr), &refusal) != nil ||
		refusal.Error.Code != "board.dispatch_start_unfinished" || refusal.Error.Message != want {
		t.Fatalf("plain resume --json: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if probe.calls.Load() != 0 {
		t.Fatalf("probes: %d", probe.calls.Load())
	}
}

func TestLauncherlessTakeoverOnHoldingHostRefusesRestartAndAdopt(t *testing.T) {
	for _, tc := range []struct {
		name      string
		args      []string
		forbidden string
	}{
		{"takeover", []string{"--agent", "codex", "--decision", launcherlessTakeoverDecision, "--message", "Take over"}, "remote.restart_needs_stopped"},
		{"native", []string{"--decision", launcherlessTakeoverDecision, "--message", "Continue"}, "remote.restart_needs_stopped"},
		{"adopt", []string{"--adopt", "--decision", launcherlessTakeoverDecision}, "launch.start_identity_changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := newLauncherlessTakeoverFixture(t, "takeover-pending-holder-"+tc.name, nil)
			probe := stubProbe(t, observedAs("stopped", false))
			task := f.card.TaskID
			want := config.Text("remote.launcherless_takeover_release_first", task)
			for _, next := range []string{
				"kander decision record",
				"kander resume " + task + " --release --decision",
				"kander resume " + task + " --agent <agent> --decision",
			} {
				if !strings.Contains(want, next) {
					t.Fatalf("the refusal misses %q: %s", next, want)
				}
			}
			before := f.holderState(t)
			code, stdout, stderr := f.resume(tc.args...)
			if code != 1 || strings.TrimSpace(stderr) != "kander: "+want || strings.Contains(stderr, config.Text(tc.forbidden)) {
				t.Fatalf("resume %q: exit %d\nstdout=%s\nstderr=%s", tc.args, code, stdout, stderr)
			}
			if after := f.holderState(t); !reflect.DeepEqual(before, after) {
				t.Fatalf("the refused resume changed the execution:\nbefore %+v\nafter  %+v", before, after)
			}
			if probe.calls.Load() != 0 {
				t.Fatalf("probes: %d", probe.calls.Load())
			}
		})
	}
}

func TestLauncherlessTakeoverPlainResumeActiveJSON(t *testing.T) {
	f, _ := newLauncherlessTakeoverFixture(t, "takeover-pending-plain-active", nil)
	probe := stubProbe(t, observedAs("stopped", false))
	task := f.card.TaskID
	want := config.Text("launch.launcherless_takeover_active", task)
	for _, next := range []string{
		"kander decision record",
		"--release --decision",
		"--agent",
		"failure-recovery.md",
	} {
		if !strings.Contains(want, next) {
			t.Fatalf("the active refusal misses %q: %s", next, want)
		}
	}
	if strings.Contains(want, "--adopt") {
		t.Fatalf("the active refusal names --adopt: %s", want)
	}
	before := f.holderState(t)
	code, stdout, stderr := f.resume("--json", "--message", "Continue")
	var refusal struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if code != 1 || stdout != "" || json.Unmarshal([]byte(stderr), &refusal) != nil ||
		refusal.Error.Code != "board.dispatch_start_unfinished" || refusal.Error.Message != want {
		t.Fatalf("plain resume --json: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if after := f.holderState(t); !reflect.DeepEqual(before, after) {
		t.Fatalf("the refused resume changed the execution:\nbefore %+v\nafter  %+v", before, after)
	}
	if probe.calls.Load() != 0 {
		t.Fatalf("probes: %d", probe.calls.Load())
	}
}

func TestLauncherlessTakeoverActiveTextHoldingHostPhrase(t *testing.T) {
	const task = "20261205-phrase-task"
	for _, tc := range []struct {
		lang   string
		phrase string
	}{
		{"en", "on the holding host"},
		{"cn", "在持有主机上"},
		{"ja", "claim を持つホストで"},
	} {
		selfClaim := i18n.Text(tc.lang, "launch.self_claim_has_no_session", task, board.ExecutionClaim)
		if !strings.Contains(selfClaim, tc.phrase) {
			t.Fatalf("%s self_claim_has_no_session misses %q: %s", tc.lang, tc.phrase, selfClaim)
		}
		active := i18n.Text(tc.lang, "launch.launcherless_takeover_active", task)
		if !strings.Contains(active, tc.phrase) {
			t.Fatalf("%s launcherless_takeover_active misses %q: %s", tc.lang, tc.phrase, active)
		}
		if strings.Contains(active, "--adopt") {
			t.Fatalf("%s launcherless_takeover_active mentions --adopt: %s", tc.lang, active)
		}
		nonActive := i18n.Text(tc.lang, "launch.launcherless_takeover_take_over", task)
		if strings.Contains(nonActive, "--release") || strings.Contains(nonActive, "--adopt") {
			t.Fatalf("%s launcherless_takeover_take_over mentions --release or --adopt: %s", tc.lang, nonActive)
		}
	}
}

func TestLauncherlessTakeoverReleaseCounterExamples(t *testing.T) {
	needsStopped := config.Text("remote.restart_needs_stopped")
	for _, tc := range []struct {
		name           string
		breakCondition func(*testing.T, *unresumableFixture, remote.Credential)
	}{
		{
			name: "record-session",
			breakCondition: func(_ *testing.T, f *unresumableFixture, _ remote.Credential) {
				f.editState(func(r *board.ExecutionRecord) { r.Session = "claude recorded" })
			},
		},
		{
			name: "record-window",
			breakCondition: func(_ *testing.T, f *unresumableFixture, _ remote.Credential) {
				f.editState(func(r *board.ExecutionRecord) { r.Window = "tmux:$1:@1:%1" })
			},
		},
		{
			name: "card-session",
			breakCondition: func(t *testing.T, f *unresumableFixture, _ remote.Credential) {
				f.editStateTask(func(task *api.Task) {
					task.Text = strings.Replace(task.Text, "- SESSION:", "- SESSION: claude header", 1)
					if board.MetadataFrom(task.Text, board.FieldSession) == "" {
						t.Errorf("card-session edit did not populate SESSION")
					}
				})
			},
		},
		{
			name: "card-window",
			breakCondition: func(t *testing.T, f *unresumableFixture, _ remote.Credential) {
				f.editStateTask(func(task *api.Task) {
					task.Text = strings.Replace(task.Text, "- WINDOW:", "- WINDOW: tmux:$1:@1:%1", 1)
					if board.MetadataFrom(task.Text, board.FieldWindow) == "" {
						t.Errorf("card-window edit did not populate WINDOW")
					}
				})
			},
		},
		{
			name: "credential-session",
			breakCondition: func(t *testing.T, f *unresumableFixture, c remote.Credential) {
				c.Session = "claude local"
				if err := f.session.SaveCredential(c); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "credential-window",
			breakCondition: func(t *testing.T, f *unresumableFixture, c remote.Credential) {
				c.Window = "tmux:$1:@1:%1"
				if err := f.session.SaveCredential(c); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "credential-pid",
			breakCondition: func(t *testing.T, f *unresumableFixture, c remote.Credential) {
				c.AgentPID = os.Getpid()
				if err := f.session.SaveCredential(c); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "launch-receipt-sent",
			breakCondition: func(t *testing.T, f *unresumableFixture, c remote.Credential) {
				journal, _, err := f.session.BeginActionGated("task-launch", "takeover-receipt "+f.card.TaskID, true, nil)
				if err != nil {
					t.Fatal(err)
				}
				journal.Value.ExecutionID, journal.Value.TaskID = c.ExecutionID, f.card.TaskID
				journal.Value.Phase, journal.Value.AgentCommand, journal.Value.Session = "launching", remote.AgentCommandSent, "claude"
				if err := journal.Save(); err != nil {
					t.Fatal(err)
				}
				if err := journal.Close(); err != nil {
					t.Fatal(err)
				}
				if proof, err := f.session.TaskLaunchStopProof(t.Context(), c); err != nil || proof.Reason != remote.LaunchProofCommandSent {
					t.Fatalf("unexpected receipt proof: %+v %v", proof, err)
				}
			},
		},
		{
			name: "launch-receipt-ambiguous",
			breakCondition: func(t *testing.T, f *unresumableFixture, c remote.Credential) {
				journal, _, err := f.session.BeginActionGated("task-launch", "other-takeover-receipt", true, nil)
				if err != nil {
					t.Fatal(err)
				}
				journal.Value.ExecutionID, journal.Value.TaskID = remote.NewExecutionID(), "other-task"
				journal.Value.Phase = "launching"
				if err := journal.Save(); err != nil {
					t.Fatal(err)
				}
				if err := journal.Close(); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(filepath.Dir(journal.Path), "corrupt.json"), []byte("{invalid"), 0o600); err != nil {
					t.Fatal(err)
				}
				if proof, err := f.session.TaskLaunchStopProof(t.Context(), c); err != nil || proof.Reason != remote.LaunchProofAmbiguous {
					t.Fatalf("unexpected receipt proof: %+v %v", proof, err)
				}
			},
		},
		{
			name: "launch-receipt-empty-task-id",
			breakCondition: func(t *testing.T, f *unresumableFixture, c remote.Credential) {
				journal, _, err := f.session.BeginActionGated("task-launch", "empty-task-id-receipt", true, nil)
				if err != nil {
					t.Fatal(err)
				}
				journal.Value.ExecutionID, journal.Value.TaskID = c.ExecutionID, ""
				journal.Value.Phase, journal.Value.AgentCommand = "launching", remote.AgentCommandPending
				if err := journal.Save(); err != nil {
					t.Fatal(err)
				}
				if err := journal.Close(); err != nil {
					t.Fatal(err)
				}
				if proof, err := f.session.TaskLaunchStopProof(t.Context(), c); err != nil || proof.Reason != remote.LaunchProofAmbiguous {
					t.Fatalf("unexpected receipt proof: %+v %v", proof, err)
				}
			},
		},
		{
			name: "launch-receipt-other-task-plus-corrupt",
			breakCondition: func(t *testing.T, f *unresumableFixture, c remote.Credential) {
				journal, _, err := f.session.BeginActionGated("task-launch", "other-task-corrupt-sibling", true, nil)
				if err != nil {
					t.Fatal(err)
				}
				journal.Value.ExecutionID, journal.Value.TaskID = c.ExecutionID, "20261205-other-card-task"
				journal.Value.Phase, journal.Value.AgentCommand = "complete", remote.AgentCommandSent
				if err := journal.Save(); err != nil {
					t.Fatal(err)
				}
				if err := journal.Close(); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(filepath.Dir(journal.Path), "corrupt.json"), []byte("{invalid"), 0o600); err != nil {
					t.Fatal(err)
				}
				if proof, err := f.session.TaskLaunchStopProof(t.Context(), c); err != nil || proof.Reason != remote.LaunchProofAmbiguous {
					t.Fatalf("unexpected receipt proof: %+v %v", proof, err)
				}
			},
		},
		{
			name: "launch-receipt-this-and-other-task",
			breakCondition: func(t *testing.T, f *unresumableFixture, c remote.Credential) {
				for _, item := range []struct {
					logical, taskID string
				}{
					{"other-task-shared-exec", "20261205-other-card-task"},
					{"this-task-shared-exec", f.card.TaskID},
				} {
					journal, _, err := f.session.BeginActionGated("task-launch", item.logical, true, nil)
					if err != nil {
						t.Fatal(err)
					}
					journal.Value.ExecutionID, journal.Value.TaskID = c.ExecutionID, item.taskID
					journal.Value.Phase, journal.Value.AgentCommand = "launching", remote.AgentCommandSent
					if err := journal.Save(); err != nil {
						t.Fatal(err)
					}
					if err := journal.Close(); err != nil {
						t.Fatal(err)
					}
				}
				if proof, err := f.session.TaskLaunchStopProof(t.Context(), c); err != nil || proof.Reason != remote.LaunchProofCommandSent {
					t.Fatalf("unexpected receipt proof: %+v %v", proof, err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, credential := newLauncherlessTakeoverFixture(t, "takeover-ce-"+tc.name, nil)
			tc.breakCondition(t, f, credential)
			probe := stubProbe(t, observedAs("unknown", false))
			f.refusedRelease(t, needsStopped)
			if probe.calls.Load() != 1 {
				t.Fatalf("probes: %d", probe.calls.Load())
			}
		})
	}
}

func TestLauncherlessTakeoverWithOtherTaskLaunchReceipt(t *testing.T) {
	for _, locked := range []bool{false, true} {
		name := "unlocked"
		if locked {
			name = "locked"
		}
		t.Run(name, func(t *testing.T) {
			f, cred := newLauncherlessTakeoverFixture(t, "takeover-other-receipt-"+name, nil)
			// Simulate a launch receipt on this host belonging to another task that
			// shared KANDER_EXECUTION_ID with this legacy launcherless takeover.
			t.Setenv(remote.EnvExecutionID, cred.ExecutionID)
			journal, _, err := f.session.BeginActionGated("task-launch", "other-task-"+name, true, nil)
			if err != nil {
				t.Fatal(err)
			}
			journal.Value.ExecutionID = cred.ExecutionID
			journal.Value.TaskID = "20261205-other-card-task"
			journal.Value.Phase = "launching"
			journal.Value.AgentCommand = remote.AgentCommandSent
			if err := journal.Save(); err != nil {
				t.Fatal(err)
			}
			receiptPath := journal.Path
			if err := journal.Close(); err != nil {
				t.Fatal(err)
			}
			if locked {
				lockFile, err := fs.OpenLockFile(f.session.Home, receiptPath+".lock")
				if err != nil {
					t.Fatal(err)
				}
				defer lockFile.Close()
				held, err := fs.LockExclusive(lockFile)
				if err != nil {
					t.Fatal(err)
				}
				defer held.Unlock()
			}
			// TaskLaunchStopProof itself always remains fail-closed (Stopped == false).
			proof, err := f.session.TaskLaunchStopProof(t.Context(), cred)
			if err != nil || proof.Stopped || proof.Reason != remote.LaunchProofOtherTask {
				t.Fatalf("TaskLaunchStopProof: %+v %v", proof, err)
			}

			// --adopt, --agent, and native resume all recognize the legacy launcherless takeover
			// and give the 4-step release-first refusal without probing.
			want := config.Text("remote.launcherless_takeover_release_first", f.card.TaskID)
			for _, args := range [][]string{
				{"--adopt", "--decision", launcherlessTakeoverDecision},
				{"--agent", "codex", "--decision", launcherlessTakeoverDecision, "--message", "Take over"},
				{"--decision", launcherlessTakeoverDecision, "--message", "Continue"},
			} {
				probe := stubProbe(t, observedAs("stopped", false))
				code, stdout, stderr := f.resume(args...)
				if code != 1 || strings.TrimSpace(stderr) != "kander: "+want {
					t.Fatalf("resume %q: exit %d\nstdout=%s\nstderr=%s", args, code, stdout, stderr)
				}
				if probe.calls.Load() != 0 {
					t.Fatalf("resume %q ran %d probes", args, probe.calls.Load())
				}
			}

			// --release succeeds despite the other task's launch receipt (unlocked or locked).
			f.release(t)
		})
	}
}

func TestLauncherlessTakeoverGroupMemberKeepsTheProbe(t *testing.T) {
	offset := lateFailureClock(t)
	f := newUnresumableFixture(t, "takeover-pending-group-fixture")
	f.useGroupMember(t, "takeover-pending-group-member")
	f.otherHostSelfClaim(t)
	offset.Store(int64(api.DefaultTTL + time.Minute))
	f.takeOverWithoutLauncher(t, "")
	if record := f.record(t); record.Kind != board.ExecutionTakeover || record.Status != board.ExecutionPending {
		t.Fatalf("record: %+v", record)
	}
	stubProbe(t, observedAs("unknown", false))
	needsStopped := config.Text("remote.restart_needs_stopped")
	f.refusedRelease(t, needsStopped)
	before := f.holderState(t)
	code, stdout, stderr := f.resume("--agent", "codex", "--decision", launcherlessTakeoverDecision, "--message", "Take over")
	if code != 1 || !strings.Contains(stderr, needsStopped) {
		t.Fatalf("takeover: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if after := f.holderState(t); !reflect.DeepEqual(before, after) {
		t.Fatalf("the refused takeover changed the execution:\nbefore %+v\nafter  %+v", before, after)
	}
	want := config.Text("board.dispatch_start_unfinished", f.card.TaskID, board.ExecutionPending)
	if strings.Contains(want, "--release") {
		t.Fatalf("the original unfinished-start text names a release: %s", want)
	}
	f.refusedResume(t, want)
}

func TestLauncherlessTakeoverReleaseNeedsTheHoldingHost(t *testing.T) {
	offset := lateFailureClock(t)
	f := newUnresumableFixture(t, "takeover-pending-other-host")
	otherProject, _ := f.otherHostSelfClaim(t)
	offset.Store(int64(api.DefaultTTL + time.Minute))
	current, err := otherProject.Show(t.Context(), f.card.TaskID)
	if err != nil || current.Claim == nil {
		t.Fatalf("show before other-host takeover: %+v %v", current, err)
	}
	if _, err := otherProject.Takeover(t.Context(), "", f.card.TaskID, api.ClaimRequest{
		BranchMode:         "main-develop",
		PolicyRevision:     f.session.PolicyRevision(),
		ClientID:           "other-host",
		ExecutionID:        "other-launcherless-takeover",
		Owner:              "claude",
		Decision:           launcherlessTakeoverDecision,
		ExpectedRevision:   current.Revision,
		ExpectedGeneration: current.Claim.Generation,
	}); err != nil {
		t.Fatal(err)
	}
	if record := f.record(t); record.Kind != board.ExecutionTakeover || record.Status != board.ExecutionPending || record.Session != "" || record.Window != "" {
		t.Fatalf("record on other host: %+v", record)
	}
	before := f.state(t)
	code, stdout, stderr := f.resume("--release", "--decision", launcherlessTakeoverDecision)
	if code != 1 || !strings.Contains(stderr, config.Text("remote.execution_holder_required")) {
		t.Fatalf("release: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if after := f.state(t); !reflect.DeepEqual(before, after) {
		t.Fatalf("the refused release changed the card:\nbefore %+v\nafter  %+v", before, after)
	}
	if claim := claimOf(t, f.session, f.card.TaskID); claim.Status != api.ClaimActive || claim.ClientID != "other-host" {
		t.Fatalf("claim: %+v", claim)
	}
}

func TestRefuseUnresumableLauncherlessTakeoverText(t *testing.T) {
	const task = "20261205-takeover-text"
	plain := "# Card\n\n- TYPE: Bug\n- TASK_GROUP:\n- OWNER: claude\n- SESSION:\n- WINDOW:\n\n## GOAL\n"
	member := "# Card\n\n- TYPE: Bug\n- TASK_GROUP: 20261205-group\n- OWNER: claude\n- SESSION:\n- WINDOW:\n\n## GOAL\n"
	claim := func(status string) *api.ClaimView { return &api.ClaimView{Status: status} }
	launcherless := board.ExecutionRecord{Kind: board.ExecutionTakeover, Status: board.ExecutionPending, Owner: "claude"}

	t.Run("launcherless", func(t *testing.T) {
		active := config.Text("launch.launcherless_takeover_active", task)
		takeOver := config.Text("launch.launcherless_takeover_take_over", task)
		rows := []struct {
			name  string
			claim *api.ClaimView
			want  string
		}{
			{"active", claim(api.ClaimActive), active},
			{"lapsed", claim(api.ClaimLapsed), takeOver},
			{"lost", claim(api.ClaimLost), takeOver},
			{"released", claim(api.ClaimReleased), takeOver},
			{"none", nil, takeOver},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				card := api.Task{TaskID: task, State: "working", Text: plain, Claim: row.claim}
				var results [2]error
				for i, holder := range []bool{true, false} {
					probes := 0
					results[i] = refuseUnresumable(card, launcherless, holder, func() localObservation {
						probes++
						return observedAs("unknown", false)
					})
					if probes != 0 {
						t.Fatalf("holder %t: probed %d times", holder, probes)
					}
					startUnfinishedText(t, results[i], row.want)
				}
				if results[0].Error() != results[1].Error() {
					t.Fatalf("holder=true and holder=false differed:\ntrue:  %s\nfalse: %s", results[0], results[1])
				}
			})
		}
	})

	t.Run("original-path", func(t *testing.T) {
		rows := []struct {
			name   string
			text   string
			record board.ExecutionRecord
		}{
			{"takeover-pending-with-session", plain, board.ExecutionRecord{Kind: board.ExecutionTakeover, Status: board.ExecutionPending, Owner: "claude", Session: "claude recorded"}},
			{"takeover-unresolved-unaddressed", plain, board.ExecutionRecord{Kind: board.ExecutionTakeover, Status: board.ExecutionUnresolved, Owner: "claude"}},
			{"start-pending-unaddressed", plain, board.ExecutionRecord{Kind: board.ExecutionStart, Status: board.ExecutionPending, Owner: "claude"}},
			{"group-member-launcherless", member, launcherless},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				card := api.Task{TaskID: task, State: "working", Text: row.text, Claim: claim(api.ClaimActive)}
				for _, holder := range []bool{true, false} {
					probe := func() localObservation { return observedAs("unknown", false) }
					got := refuseUnresumable(card, row.record, holder, probe)
					want := startUnfinishedError(card, row.record, holder, probe)
					var gotErr, wantErr *board.Error
					if !errors.As(got, &gotErr) || !errors.As(want, &wantErr) || gotErr.Code != wantErr.Code || gotErr.Message != wantErr.Message {
						t.Fatalf("holder %t:\ngot  %#v\nwant %#v", holder, got, want)
					}
				}
			})
		}
	})
}
