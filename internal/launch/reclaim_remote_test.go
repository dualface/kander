package launch

import (
	"encoding/json"
	"os"
	"path/filepath"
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

const reclaimDecision = "decision-20261206: the user authorized reclaiming the review card"

func TestStandaloneReviewReclaimEndToEnd(t *testing.T) {
	for _, tc := range []struct {
		name          string
		launcherStart bool
		priorLease    string // api.ClaimLapsed, api.ClaimLost, or api.ClaimReleased
		borrowExecID  bool   // true: carry another task's KANDER_EXECUTION_ID with a locked receipt
	}{
		{"launcher-started-lapsed", true, api.ClaimLapsed, false},
		{"launcher-started-lost-with-borrowed-exec", true, api.ClaimLost, true},
		{"launcher-started-released", true, api.ClaimReleased, false},
		{"manual-claimed-lapsed", false, api.ClaimLapsed, false},
		{"manual-claimed-lost", false, api.ClaimLost, false},
		{"manual-claimed-released", false, api.ClaimReleased, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			offset := lateFailureClock(t)
			f := newUnresumableFixture(t, "reclaim-"+tc.name)
			other, err := client.New(f.cfg.Server.URL, "other-host")
			if err != nil {
				t.Fatal(err)
			}
			otherProj := other.Project(f.session.Info.ID)
			claimReq := api.ClaimRequest{
				BranchMode: "main-develop", PolicyRevision: f.session.PolicyRevision(),
				ClientID: "other-host", ExecutionID: "other-exec-" + tc.name, Owner: "claude",
			}
			if tc.launcherStart {
				claimReq.Start = &api.StartInput{Session: "claude sess-prior", Window: "tmux:$1:@1:%1"}
			}
			grant1, err := otherProj.Claim(t.Context(), "", f.card.TaskID, claimReq)
			if err != nil {
				t.Fatal(err)
			}
			proof1 := client.Claim{Token: grant1.Token, Generation: grant1.Claim.Generation}
			if tc.launcherStart {
				if _, err := otherProj.Execution(t.Context(), "", f.card.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, proof1); err != nil {
					t.Fatal(err)
				}
			}
			reviewCard, err := otherProj.Move(t.Context(), "", f.card.TaskID, api.Move{State: "review"}, &proof1)
			if err != nil {
				t.Fatal(err)
			}
			beforeClaimLines := strings.Count(reviewCard.Text, `"kind":"claim"`)

			switch tc.priorLease {
			case api.ClaimLost:
				state, err := otherProj.ExecutionState(t.Context(), f.card.TaskID, proof1)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := otherProj.Execution(t.Context(), "", f.card.TaskID, api.ExecutionUpdate{
					Action:            api.ExecutionRelease,
					Decision:          "user: release prior holder",
					ExpectedRevision:  state.Task.Revision,
					ObservationTicket: state.ObservationTicket,
					Presence:          &api.AgentObservation{Status: "stopped", ObservedAt: time.Now().UTC()},
				}, proof1); err != nil {
					t.Fatal(err)
				}
			case api.ClaimReleased:
				// Seed the prior server claim record into released (matching server-side
				// released status before CLI reclaim).
				claimFile := filepath.Join(f.session.Info.BoardPath, ".kander", "groups", "00000000-service-group", "claims", f.card.TaskID+".json")
				raw, err := os.ReadFile(claimFile)
				if err != nil {
					t.Fatalf("read claim record: %v", err)
				}
				var stored map[string]any
				if err := json.Unmarshal(raw, &stored); err != nil {
					t.Fatalf("unmarshal claim record: %v", err)
				}
				stored["status"] = api.ClaimReleased
				stored["expires_at"] = time.Now().UTC().Format(time.RFC3339Nano)
				updated, err := json.MarshalIndent(stored, "", "  ")
				if err != nil {
					t.Fatalf("marshal claim record: %v", err)
				}
				if err := os.WriteFile(claimFile, updated, 0o600); err != nil {
					t.Fatalf("write released claim record: %v", err)
				}
			default:
				offset.Store(int64(api.DefaultTTL + time.Minute))
			}

			prior, err := f.session.Project.Show(t.Context(), f.card.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if prior.Claim == nil || prior.Claim.Status != tc.priorLease {
				t.Fatalf("prior lease status = %+v, want %q", prior.Claim, tc.priorLease)
			}

			if tc.borrowExecID {
				borrowed := remote.NewExecutionID()
				t.Setenv(remote.EnvExecutionID, borrowed)
				journal, _, err := f.session.BeginActionGated("task-launch", "borrowed-other-task", true, nil)
				if err != nil {
					t.Fatal(err)
				}
				journal.Value.ExecutionID = borrowed
				journal.Value.TaskID = "20261206-other-card-task"
				journal.Value.Phase = "launching"
				journal.Value.AgentCommand = remote.AgentCommandSent
				if err := journal.Save(); err != nil {
					t.Fatal(err)
				}
				receiptPath := journal.Path
				if err := journal.Close(); err != nil {
					t.Fatal(err)
				}
				// Hold the other task's lock to prove reclaim + self-claim release never touch it.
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

			code, stdout, stderr := commandtest.Capture(func() int {
				return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "working", "--owner", "codex", "--decision", reclaimDecision)
			})
			if code != 0 {
				t.Fatalf("move --owner --decision: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
			}

			after, err := f.session.Project.Show(t.Context(), f.card.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if after.State != "working" {
				t.Fatalf("state after reclaim = %q, want working", after.State)
			}
			if board.MetadataFrom(after.Text, board.FieldOwner) != "codex" ||
				board.MetadataFrom(after.Text, board.FieldSession) != "" ||
				board.MetadataFrom(after.Text, board.FieldWindow) != "" {
				t.Fatalf("unexpected header after reclaim:\n%s", after.Text)
			}
			if !strings.Contains(after.Text, `"kind":"reclaim"`) || strings.Count(after.Text, `"kind":"claim"`) != beforeClaimLines+1 {
				t.Fatalf("reclaim did not write handoff and new claim cycle:\n%s", after.Text)
			}

			record := f.record(t)
			if record.Kind != board.ExecutionReclaim || record.Status != board.ExecutionRunning || record.Session != "" || record.Window != "" {
				t.Fatalf("unexpected execution record after reclaim: %+v", record)
			}
			cred, found, err := f.session.Credential(f.card.TaskID)
			if err != nil || !found || cred.Session != "" || cred.Window != "" || cred.AgentPID != 0 {
				t.Fatalf("unexpected credential after reclaim: found=%t err=%v %+v", found, err, cred)
			}

			// notify and plain resume hit the self-claim path (NOT unfinished-start takeover/pending).
			want := config.Text("launch.self_claim_has_no_session", f.card.TaskID, board.ExecutionReclaim)
			probe := stubProbe(t, observedAs("unknown", false))
			f.refusedNotify(t, want)
			f.refusedResume(t, want)
			if probe.calls.Load() != 0 {
				t.Fatalf("notify/resume ran %d probes", probe.calls.Load())
			}

			// resume --agent on holding host directs the user to release first via self-claim path.
			wantReleaseFirst := config.Text("remote.self_claim_release_first", f.card.TaskID, board.ExecutionReclaim)
			code, stdout, stderr = f.resume("--agent", "claude", "--decision", reclaimDecision, "--message", "Take over")
			if code != 1 || strings.TrimSpace(stderr) != "kander: "+wantReleaseFirst {
				t.Fatalf("resume --agent before release: exit %d\nstdout=%s\nstderr=%s\nwant %s", code, stdout, stderr, wantReleaseFirst)
			}

			// resume --release --decision succeeds via declaredSelfClaimStop without probing.
			f.release(t)
		})
	}
}

func TestWorkingCardReclaimRefusalsEndToEnd(t *testing.T) {
	t.Run("non-holder gets invalid_request pointing to resume --agent", func(t *testing.T) {
		f := newUnresumableFixture(t, "reclaim-working-nonholder")
		f.otherHostSelfClaim(t)
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "working", "--owner", "codex", "--decision", reclaimDecision)
		})
		if code == 0 || !strings.Contains(stderr, "kander resume") || !strings.Contains(stderr, "--agent") {
			t.Fatalf("non-holder working reclaim: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
		}
		if strings.Contains(stderr, config.Text("remote.error_lease_active")) {
			t.Fatalf("non-holder working reclaim misled with lease_active:\n%s", stderr)
		}
	})

	t.Run("current holder hits reclaimRefusal before server", func(t *testing.T) {
		f := newUnresumableFixture(t, "reclaim-working-holder")
		cred := f.claim(t, nil)
		t.Setenv(remote.EnvExecutionID, cred.ExecutionID)
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "working", "--owner", "codex", "--decision", reclaimDecision)
		})
		if code == 0 || !strings.Contains(stderr, config.Text("remote.execution_already_holder")) {
			t.Fatalf("holder working reclaim: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
		}
	})
}

func TestGroupMemberReviewReclaimAndCoordinatorReconcileEndToEnd(t *testing.T) {
	offset := lateFailureClock(t)
	f := newUnresumableFixture(t, "reclaim-group-e2e")
	f.useGroupMember(t, "reclaim-group-member")
	groupID := board.TaskGroupFrom(f.card.Text)

	other, err := client.New(f.cfg.Server.URL, "other-host")
	if err != nil {
		t.Fatal(err)
	}
	otherProj := other.Project(f.session.Info.ID)
	groupGrant, err := otherProj.ClaimGroup(t.Context(), "", groupID, api.GroupClaim{
		BranchMode: "main-develop", PolicyRevision: f.session.PolicyRevision(), ExecutionID: "coord-e2e",
		Request: board.CoordinatorClaim{
			GroupID: groupID, Owner: "codex", Token: "coord-session",
			Basis: "e2e group reclaim", Members: []string{f.card.TaskID},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	groupProof := client.Claim{Token: groupGrant.Token, Generation: groupGrant.Claim.Generation}

	grant1, err := otherProj.Claim(t.Context(), "", f.card.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", PolicyRevision: f.session.PolicyRevision(),
		ClientID: "other-host", ExecutionID: "group-exec-1", Owner: "claude",
		Start: &api.StartInput{Session: "claude g1", Window: "tmux:$3:@1:%1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	proof1 := client.Claim{Token: grant1.Token, Generation: grant1.Claim.Generation}
	if _, err := otherProj.Execution(t.Context(), "", f.card.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, proof1); err != nil {
		t.Fatal(err)
	}
	shown1, err := otherProj.Show(t.Context(), f.card.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(shown1.Text, "- TASK_BRANCH:", "- TASK_BRANCH: feat/reclaim-group-member", 1)
	if _, err := otherProj.PutDocument(t.Context(), "", f.card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: shown1.Revision}, &proof1); err != nil {
		t.Fatal(err)
	}
	reviewed, err := otherProj.Move(t.Context(), "", f.card.TaskID, api.Move{State: "review"}, &proof1)
	if err != nil {
		t.Fatal(err)
	}
	cp, err := otherProj.CoordinatorAction(t.Context(), "", groupID, "reconcile", api.GroupReconcile{
		Request: board.CoordinatorReconcile{
			GroupID: groupID, ExpectedRevision: groupGrant.Checkpoint.Revision,
			Authority: groupGrant.Checkpoint.Authority,
			Members:   map[string]board.CoordinatorObservation{f.card.TaskID: {Revision: reviewed.Revision}},
		},
	}, groupProof)
	if err != nil {
		t.Fatal(err)
	}

	// Prepare and cancel a dispatch on the review member so it has a released binding.
	disp, err := otherProj.DispatchAction(t.Context(), "", f.card.TaskID, "prepare", api.DispatchCommand{
		CardRevision: reviewed.Revision,
		Input: &board.DispatchInput{
			ID: "20261206-e2e-disp", TaskID: f.card.TaskID, Kind: "sync",
			Base: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Message: "sync",
			CreatedAt: time.Now().UTC(),
			ConfirmBy: time.Now().Add(10 * time.Minute).UTC(),
		},
	}, proof1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := otherProj.DispatchAction(t.Context(), "", f.card.TaskID, "end", api.DispatchCommand{
		DispatchID: disp.Input.ID, State: board.DispatchCancelled, Revision: disp.Revision,
		Reason: "cancelled", Decision: "user: cancel before reclaim",
	}, proof1); err != nil {
		t.Fatal(err)
	}

	offset.Store(int64(api.DefaultTTL + time.Minute))
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "working", "--owner", "codex", "--decision", reclaimDecision)
	})
	if code != 0 {
		t.Fatalf("group member reclaim: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	reclaimed, err := f.session.Project.Show(t.Context(), f.card.TaskID)
	if err != nil || reclaimed.State != "working" || !strings.Contains(reclaimed.Text, `"kind":"reclaim"`) {
		t.Fatalf("unexpected reclaimed group member: %+v %v", reclaimed, err)
	}
	if _, err := otherProj.RenewGroup(t.Context(), groupID, groupProof); err != nil {
		t.Fatal(err)
	}
	cp2, err := otherProj.CoordinatorAction(t.Context(), "", groupID, "reconcile", api.GroupReconcile{
		Request: board.CoordinatorReconcile{
			GroupID: groupID, ExpectedRevision: cp.Revision,
			Authority: cp.Authority,
			Members:   map[string]board.CoordinatorObservation{f.card.TaskID: {Revision: reclaimed.Revision}},
		},
	}, groupProof)
	if err != nil {
		t.Fatalf("coordinator reconcile after CLI reclaim: %v", err)
	}
	if m := cp2.Members[f.card.TaskID]; m.Blocked != nil || len(m.Handoffs) == 0 {
		t.Fatalf("reconcile did not consume handoff: %+v", m)
	}
}
