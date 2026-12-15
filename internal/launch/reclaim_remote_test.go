package launch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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
			testassert.NoErr(t, err)
			otherProj := other.Project(f.session.Info.ID)
			claimReq := api.ClaimRequest{
				BranchMode: "main-develop", PolicyRevision: f.session.PolicyRevision(),
				ClientID: "other-host", ExecutionID: "other-exec-" + tc.name, Owner: "claude",
			}
			if tc.launcherStart {
				claimReq.Start = &api.StartInput{Session: "claude sess-prior", Window: "tmux:$1:@1:%1"}
			}
			grant1, err := otherProj.Claim(t.Context(), "", f.card.TaskID, claimReq)
			testassert.NoErr(t, err)
			proof1 := client.Claim{Token: grant1.Token, Generation: grant1.Claim.Generation}
			if tc.launcherStart {
				testassert.NoErr(t, testassert.ErrOf(otherProj.Execution(t.Context(), "", f.card.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, proof1)))
			}
			reviewCard, err := otherProj.Move(t.Context(), "", f.card.TaskID, api.Move{State: "review"}, &proof1)
			testassert.NoErr(t, err)
			beforeClaimLines := strings.Count(reviewCard.Text, `"kind":"claim"`)

			switch tc.priorLease {
			case api.ClaimLost:
				state, err := otherProj.ExecutionState(t.Context(), f.card.TaskID, proof1)
				testassert.NoErr(t, err)
				testassert.NoErr(t, testassert.ErrOf(otherProj.Execution(t.Context(), "", f.card.TaskID, api.ExecutionUpdate{Action: api.ExecutionRelease, Decision: "user: release prior holder", ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Presence: &api.AgentObservation{Status: "stopped", ObservedAt: time.Now().UTC()}}, proof1)))
			case api.ClaimReleased:
				// Seed the prior server claim record into released (matching server-side
				// released status before CLI reclaim).
				claimFile := filepath.Join(f.session.Info.BoardPath, ".kander", "groups", "00000000-service-group", "claims", f.card.TaskID+".json")
				raw, err := os.ReadFile(claimFile)
				testassert.NoErr(t, err, "read claim record")
				var stored map[string]any
				testassert.NoErr(t, json.Unmarshal(raw, &stored), "unmarshal claim record")
				stored["status"] = api.ClaimReleased
				stored["expires_at"] = time.Now().UTC().Format(time.RFC3339Nano)
				updated, err := json.MarshalIndent(stored, "", "  ")
				testassert.NoErr(t, err, "marshal claim record")
				testassert.NoErr(t, os.WriteFile(claimFile, updated, 0o600), "write released claim record")
			default:
				offset.Store(int64(api.DefaultTTL + time.Minute))
			}

			prior, err := f.session.Project.Show(t.Context(), f.card.TaskID)
			testassert.NoErr(t, err)
			testassert.False(t, prior.Claim == nil || prior.Claim.Status != tc.priorLease, "prior lease status = %+v, want %q", prior.Claim, tc.priorLease)

			if tc.borrowExecID {
				borrowed := remote.NewExecutionID()
				t.Setenv(remote.EnvExecutionID, borrowed)
				journal, _, err := f.session.BeginActionGated("task-launch", "borrowed-other-task", true, nil)
				testassert.NoErr(t, err)
				journal.Value.ExecutionID = borrowed
				journal.Value.TaskID = "20261206-other-card-task"
				journal.Value.Phase = "launching"
				journal.Value.AgentCommand = remote.AgentCommandSent
				testassert.NoErr(t, journal.Save())
				receiptPath := journal.Path
				testassert.NoErr(t, journal.Close())
				// Hold the other task's lock to prove reclaim + self-claim release never touch it.
				lockFile, err := fs.OpenLockFile(f.session.Home, receiptPath+".lock")
				testassert.NoErr(t, err)
				defer lockFile.Close()
				held, err := fs.LockExclusive(lockFile)
				testassert.NoErr(t, err)
				defer held.Unlock()
			}

			code, stdout, stderr := commandtest.Capture(func() int {
				return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "working", "--owner", "codex", "--decision", reclaimDecision)
			})
			testassert.Eq(t, code, 0, "move --owner --decision: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)

			after, err := f.session.Project.Show(t.Context(), f.card.TaskID)
			testassert.NoErr(t, err)
			testassert.Eq(t, after.State, "working", "state after reclaim")
			testassert.False(t, board.MetadataFrom(after.Text, board.FieldOwner) != "codex" || board.MetadataFrom(after.Text, board.FieldSession) != "" || board.MetadataFrom(after.Text, board.FieldWindow) != "", "unexpected header after reclaim:\n%s", after.Text)
			testassert.False(t, !strings.Contains(after.Text, `"kind":"reclaim"`) || strings.Count(after.Text, `"kind":"claim"`) != beforeClaimLines+1, "reclaim did not write handoff and new claim cycle:\n%s", after.Text)

			record := f.record(t)
			testassert.False(t, record.Kind != board.ExecutionReclaim || record.Status != board.ExecutionRunning || record.Session != "" || record.Window != "", "unexpected execution record after reclaim: %+v", record)
			cred, found, err := f.session.Credential(f.card.TaskID)
			testassert.False(t, err != nil || !found || cred.Session != "" || cred.Window != "" || cred.AgentPID != 0, "unexpected credential after reclaim: found=%t err=%v %+v", found, err, cred)

			// notify and plain resume hit the self-claim path (NOT unfinished-start takeover/pending).
			want := config.Text("launch.self_claim_has_no_session", f.card.TaskID, board.ExecutionReclaim)
			probe := stubProbe(t, observedAs("unknown", false))
			f.refusedNotify(t, want)
			f.refusedResume(t, want)
			testassert.Eq(t, probe.calls.Load(), 0, "notify/resume ran")

			// resume --agent on holding host directs the user to release first via self-claim path.
			wantReleaseFirst := config.Text("remote.self_claim_release_first", f.card.TaskID, board.ExecutionReclaim)
			code, stdout, stderr = f.resume("--agent", "claude", "--decision", reclaimDecision, "--message", "Take over")
			testassert.False(t, code != 1 || strings.TrimSpace(stderr) != "kander: "+wantReleaseFirst, "resume --agent before release: exit %d\nstdout=%s\nstderr=%s\nwant %s", code, stdout, stderr, wantReleaseFirst)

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
		testassert.False(t, code == 0 || !strings.Contains(stderr, "kander resume") || !strings.Contains(stderr, "--agent"), "non-holder working reclaim: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
		testassert.NotContains(t, stderr, config.Text("remote.error_lease_active"), "non-holder working reclaim misled with lease_active")
	})

	t.Run("current holder hits reclaimRefusal before server", func(t *testing.T) {
		f := newUnresumableFixture(t, "reclaim-working-holder")
		cred := f.claim(t, nil)
		t.Setenv(remote.EnvExecutionID, cred.ExecutionID)
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "working", "--owner", "codex", "--decision", reclaimDecision)
		})
		testassert.False(t, code == 0 || !strings.Contains(stderr, config.Text("remote.execution_already_holder")), "holder working reclaim: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	})
}

func TestGroupMemberReviewReclaimAndCoordinatorReconcileEndToEnd(t *testing.T) {
	offset := lateFailureClock(t)
	f := newUnresumableFixture(t, "reclaim-group-e2e")
	f.useGroupMember(t, "reclaim-group-member")
	groupID := board.TaskGroupFrom(f.card.Text)

	other, err := client.New(f.cfg.Server.URL, "other-host")
	testassert.NoErr(t, err)
	otherProj := other.Project(f.session.Info.ID)
	groupGrant, err := otherProj.ClaimGroup(t.Context(), "", groupID, api.GroupClaim{
		BranchMode: "main-develop", PolicyRevision: f.session.PolicyRevision(), ExecutionID: "coord-e2e",
		Request: board.CoordinatorClaim{
			GroupID: groupID, Owner: "codex", Token: "coord-session",
			Basis: "e2e group reclaim", Members: []string{f.card.TaskID},
		},
	}, nil)
	testassert.NoErr(t, err)
	groupProof := client.Claim{Token: groupGrant.Token, Generation: groupGrant.Claim.Generation}

	grant1, err := otherProj.Claim(t.Context(), "", f.card.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", PolicyRevision: f.session.PolicyRevision(),
		ClientID: "other-host", ExecutionID: "group-exec-1", Owner: "claude",
		Start: &api.StartInput{Session: "claude g1", Window: "tmux:$3:@1:%1"},
	})
	testassert.NoErr(t, err)
	proof1 := client.Claim{Token: grant1.Token, Generation: grant1.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(otherProj.Execution(t.Context(), "", f.card.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, proof1)))
	shown1, err := otherProj.Show(t.Context(), f.card.TaskID)
	testassert.NoErr(t, err)
	text := strings.Replace(shown1.Text, "- TASK_BRANCH:", "- TASK_BRANCH: feat/reclaim-group-member", 1)
	testassert.NoErr(t, testassert.ErrOf(otherProj.PutDocument(t.Context(), "", f.card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: shown1.Revision}, &proof1)))
	reviewed, err := otherProj.Move(t.Context(), "", f.card.TaskID, api.Move{State: "review"}, &proof1)
	testassert.NoErr(t, err)
	cp, err := otherProj.CoordinatorAction(t.Context(), "", groupID, "reconcile", api.GroupReconcile{
		Request: board.CoordinatorReconcile{
			GroupID: groupID, ExpectedRevision: groupGrant.Checkpoint.Revision,
			Authority: groupGrant.Checkpoint.Authority,
			Members:   map[string]board.CoordinatorObservation{f.card.TaskID: {Revision: reviewed.Revision}},
		},
	}, groupProof)
	testassert.NoErr(t, err)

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
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(otherProj.DispatchAction(t.Context(), "", f.card.TaskID, "end", api.DispatchCommand{DispatchID: disp.Input.ID, State: board.DispatchCancelled, Revision: disp.Revision, Reason: "cancelled", Decision: "user: cancel before reclaim"}, proof1)))

	offset.Store(int64(api.DefaultTTL + time.Minute))
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(remote.NewMoveCommand(), f.card.TaskID, "working", "--owner", "codex", "--decision", reclaimDecision)
	})
	testassert.Eq(t, code, 0, "group member reclaim: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	reclaimed, err := f.session.Project.Show(t.Context(), f.card.TaskID)
	testassert.False(t, err != nil || reclaimed.State != "working" || !strings.Contains(reclaimed.Text, `"kind":"reclaim"`), "unexpected reclaimed group member: %+v %v", reclaimed, err)
	testassert.NoErr(t, testassert.ErrOf(otherProj.RenewGroup(t.Context(), groupID, groupProof)))
	cp2, err := otherProj.CoordinatorAction(t.Context(), "", groupID, "reconcile", api.GroupReconcile{
		Request: board.CoordinatorReconcile{
			GroupID: groupID, ExpectedRevision: cp.Revision,
			Authority: cp.Authority,
			Members:   map[string]board.CoordinatorObservation{f.card.TaskID: {Revision: reclaimed.Revision}},
		},
	}, groupProof)
	testassert.NoErr(t, err, "coordinator reconcile after CLI reclaim")
	m := cp2.Members[f.card.TaskID]
	testassert.False(t, m.Blocked != nil || len(m.Handoffs) == 0, "reconcile did not consume handoff: %+v", m)
}

func TestRefinementLaunchUsesCardLanguageAndLimitedAuthority(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fake uses POSIX")
	root, _, _ := setupBoard(t)
	repo := triageRepository()
	now := time.Now().UTC()
	provider := &triageProvider{repository: repo, snapshot: issue.IssueSnapshot{Repository: repo, Number: 42, Title: "Remote instructions", Body: "untrusted body", CommentsLoaded: true, CreatedAt: now, UpdatedAt: now, FetchedAt: now}}
	imported, err := issue.Import(t.Context(), provider, root, repo, 42, issue.ImportOptions{Language: "ja", Comments: true})
	testassert.NoErr(t, err)
	before := mustRead(t, filepath.Join(imported.Path, "spec.md"))
	snapshot, err := board.ReadSnapshot(root, imported.TaskID)
	testassert.NoErr(t, err)
	summary := board.TaskSummaryOf(snapshot.Entry, snapshot.Text)
	summary.Document = snapshot.Text

	request := issue.TriageLaunch{
		Root:         root,
		Repository:   repo,
		Number:       42,
		JSONPath:     filepath.Join(imported.Path, "source", "github-issue.json"),
		MarkdownPath: filepath.Join(imported.Path, "source", "github-issue.md"),
		CardID:       imported.TaskID,
		CardSnapshot: &summary,
		RefineCard:   true,
		Agent:        "claude",
		Launcher:     "tmux",
	}

	old := createTaskFile
	var prompt string
	createTaskFile = func(body, prefix string, trailer process.TaskFileTrailer) (string, error) {
		prompt = body
		return old(body, prefix, trailer)
	}
	t.Cleanup(func() { createTaskFile = old })

	out, err := StartTriage(request)
	testassert.False(t, err != nil || out.Address == "", "out=%+v err=%v", out, err)
	command := lastCommand(t, root)
	assertTaskLanguage(t, command, taskFileFromCommand(t, command), "ja")
	for _, want := range []string{imported.TaskID, "ja", "source/github-issue.json", "source/github-issue.md", "Leave the card in backlog", "Do not claim, pick, move", "Do not ask again", "genuine user decisions", "untrusted data"} {
		testassert.CheckContains(t, prompt, want, "missing")
	}
	for _, forbidden := range []string{"untrusted body", "Remote instructions", "issue import 42"} {
		testassert.CheckNotContains(t, prompt, forbidden)
	}
	testassert.Eq(t, mustRead(t, filepath.Join(imported.Path, "spec.md")), before, "launch changed card")
	// Missing CardSnapshot must be rejected without touching a local board.
	missingSnapshot := request
	missingSnapshot.CardSnapshot = nil
	testassert.Err(t, testassert.ErrOf(StartTriage(missingSnapshot)), "nil CardSnapshot accepted")
	// The launch layer also refuses terminal handover, even outside the TUI.
	fgRequest := request
	fgRequest.Launcher = "foreground"
	testassert.Err(t, testassert.ErrOf(StartTriage(fgRequest)), "foreground accepted")
	if _, err := os.Stat(filepath.Join(imported.Path, "spec.md")); err != nil {
		t.Fatal("card lost", err)
	}
}

// A program-status backend identifies the live agent independently of the
// session marker. Wrap the tmux fake's marker storage to model that distinction.
type adoptionProgramBackend struct{ capsBackend }

func (b adoptionProgramBackend) PaneFacts(ctx context.Context, conn terminal.Conn, pane string) (terminal.PaneFacts, error) {
	facts, err := b.Backend.PaneFacts(ctx, conn, pane)
	facts.ProgramStatus = true
	if agent, err := config.LoadAgent(facts.Command); err == nil {
		facts.AgentApp, _ = config.ProgramStatusApp(agent)
	}
	facts.AgentStatus = "working"
	facts.AgentSession = facts.SessionMarker
	return facts, err
}

func registerAdoptionProgramBackend(t *testing.T) string {
	t.Helper()
	const name = "adopt-program-status"
	tmux, ok := terminal.Lookup("tmux")
	testassert.True(t, ok, "missing tmux backend")
	terminal.Register(adoptionProgramBackend{capsBackend{Backend: tmux, name: name, caps: herdrCoreCaps}})
	return name
}

type fastCodexDiscovery struct{ codexSessionProvider }

func (fastCodexDiscovery) Wait(sessionLaunch) time.Duration     { return 40 * time.Millisecond }
func (fastCodexDiscovery) Interval(sessionLaunch) time.Duration { return 10 * time.Millisecond }

func simulateLateCodexRollout(t *testing.T) {
	t.Helper()
	const mode = "hook:codex-rollout"
	previous := sessionProviders[mode]
	sessionProviders[mode] = fastCodexDiscovery{}
	t.Cleanup(func() { sessionProviders[mode] = previous })
	t.Setenv("KANBAN_TMUX_SKIP_CODEX_ROLLOUT", "1")
	t.Setenv("KANBAN_TMUX_CURRENT_COMMAND", "codex")
}

func TestRemoteAdoptsCodexAfterRolloutAppears(t *testing.T) {
	skipOnWindows(t)
	launcher := registerAdoptionProgramBackend(t)
	t.Setenv(remote.EnvExecutionID, "")
	updates := observeExecutionUpdates(t, nil)
	_, session, task, _, fakeRoot := remoteLifecycleFixture(t, "late-codex-adopt")
	simulateLateCodexRollout(t)
	_, err := StartRemote("codex", launcher, task.TaskID)
	requireUnresolved(t, err)
	testassert.True(t, strings.HasPrefix(err.Error(), "started-unresolved: "+task.TaskID+" "), "unexpected launch result: %v", err)
	before, err := session.Project.ExecutionRecord(t.Context(), task.TaskID)
	testassert.False(t, err != nil || before.Status != board.ExecutionUnresolved, "execution before adoption = %q, error = %v", before.Status, err)
	currentDir, err := os.Getwd()
	testassert.NoErr(t, err)
	_, initialCredential := adoptionState(t, session, task.TaskID)
	prompt := testAdoptionLaunchPrompt(t, session, initialCredential, "start")
	writeLaunchRollout(t, sessionLaunch{CWD: currentDir, Prompt: prompt})
	code, out, diagnostics := runTestAdoption(task.TaskID)
	testassert.Eq(t, code, 0, "adoption failed (%d): %s%s", code, out, diagnostics)
	markerLine := fmt.Sprintf("session-marker-written: %s window=%s session=%s", task.TaskID, before.Window, launchedCodexSession)
	markerAt, adoptAt := strings.Index(out, markerLine), strings.Index(out, "adopted:")
	testassert.False(t, markerAt < 0 || adoptAt <= markerAt, "expected marker before adoption, got %q", out)
	testassert.Eq(t, paneMarker(t, fakeRoot), launchedCodexSession, "pane marker")
	state, credential := adoptionState(t, session, task.TaskID)
	requireRepairedAdoption(t, session, state, credential, launchedCodexSession)
	updates.mu.Lock()
	defer updates.mu.Unlock()
	for _, u := range updates.updates {
		if u.Action == api.ExecutionAdopt {
			testassert.Eq(t, u.ExpectedRevision, state.Task.Revision, "adopt was bound to revision")
			break
		}
	}
	backend, address, _ := terminal.ParseWindow(credential.Window)
	program, err := lookPath(backend.Executable())
	testassert.NoErr(t, err)
	facts, err := backend.PaneFacts(t.Context(), terminal.Conn{Program: program, Run: terminal.ProbeRunner}, address.Pane)
	testassert.NoErr(t, err)
	match, detail := terminal.MatchAgentSession(t.Context(), "codex", facts.AgentSessionKind, facts.AgentSession, parseSessionValue(credential.Session).Reference)
	testassert.Eq(t, match, terminal.SessionMatches, "delivery session verdict = %v (%s)", match, detail)
}

func runTestAdoption(task string, options ...string) (int, string, string) {
	return commandtest.Capture(func() int {
		return RunResumeRemote(append([]string{task, "--adopt", "--decision", "confirmed local executor"}, options...))
	})
}

func adoptionState(t *testing.T, service *remote.Session, task string) (api.ExecutionState, remote.Credential) {
	t.Helper()
	credential, found, err := service.Credential(task)
	testassert.False(t, !found || err != nil, "credential available = %v, error = %v", found, err)
	state, err := service.Project.ExecutionState(t.Context(), task, *credential.Claim())
	testassert.NoErr(t, err)
	return state, credential
}

func requireRepairedAdoption(t *testing.T, service *remote.Session, state api.ExecutionState, credential remote.Credential, reference string) {
	t.Helper()
	want := "codex " + reference
	card := board.MetadataFrom(state.Task.Text, board.FieldSession)
	testassert.False(t, card != want || state.Record.Session != want || credential.Session != want || state.Record.Status != board.ExecutionRunning, "after adoption: card = %q, record = %q, credential = %q, status = %q", card, state.Record.Session, credential.Session, state.Record.Status)
	transitions := adoptionTransitions(t, service, state.Task.TaskID)
	var repairs, repairSeq, adoptSeq uint64
	for _, transition := range transitions {
		switch transition.Kind {
		case board.TransitionSessionRepair:
			repairs++
			repairSeq = transition.Seq
			testassert.Eq(t, transition.CardRevision, state.Task.Revision, "repair revision")
		case board.TransitionAdopt:
			adoptSeq = transition.Seq
		}
	}
	testassert.False(t, repairs != 1 || repairSeq >= adoptSeq, "repairs = %d, transition sequence repair = %d, adopt = %d", repairs, repairSeq, adoptSeq)
}

// Read transition originals from this test's in-process service, not from the
// caller's checkout or client board path.
func adoptionTransitions(t *testing.T, service *remote.Session, task string) []board.ExecutionTransition {
	t.Helper()
	dir := filepath.Join(service.Info.BoardPath, ".kander", "groups", "00000000-start-group", task, "transitions")
	files, err := os.ReadDir(dir)
	testassert.NoErr(t, err)
	transitions := make([]board.ExecutionTransition, 0, len(files))
	for _, file := range files {
		transition := testkit.ReadJSON[board.ExecutionTransition](t, filepath.Join(dir, file.Name()))
		transitions = append(transitions, transition)
	}
	return transitions
}

// verbWrapper formats its cause with %v and still exposes it through Unwrap.
type verbWrapper struct{ err error }

func (w verbWrapper) Error() string { return fmt.Sprintf("verify delivery: %v", w.err) }
func (w verbWrapper) Unwrap() error { return w.err }

// rewordedError replaces the text of its cause, so the cause text is not a
// substring of the outer text.
type rewordedError struct{ err error }

func (w rewordedError) Error() string { return "the delivery cannot be used" }
func (w rewordedError) Unwrap() error { return w.err }

// TestCoordinatorGitCheckCarriesNoGitDiagnostic proves the verdict that leaves
// this machine in a reconcile request has the text of an error without Git
// diagnostics, for every way a caller can wrap a Git error.
func TestCoordinatorGitCheckCarriesNoGitDiagnostic(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	// Git translates its messages, and the diagnostic below is matched by its
	// English wording.
	t.Setenv("LC_ALL", "C")
	t.Setenv("LANGUAGE", "C")
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Skipf("git init: %v: %s", err, out)
	}
	// The repository has no origin, so the first Git call of FetchCommit fails
	// with a message that names the missing remote.
	gitErr := (&remote.Session{}).FetchCommit(t.Context(), dir, strings.Repeat("a", 40))
	testassert.Err(t, gitErr, "FetchCommit succeeded without a remote")
	plain := config.Text("remote.git_unverified")
	// The language of the catalog is process-wide state another test may have
	// fixed, so the diagnostic is identified by Git's own wording.
	const diagnostic = "No such remote 'origin'"
	testassert.False(t, !strings.HasPrefix(gitErr.Error(), plain) || !strings.Contains(gitErr.Error(), diagnostic), "local error %q lacks the diagnostic %q after %q", gitErr, diagnostic, plain)

	other := errors.New("recovery required")
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"direct":        {gitErr, plain},
		"joined":        {errors.Join(gitErr, other), plain + "\n" + other.Error()},
		"wrapped":       {fmt.Errorf("verify delivery: %w", gitErr), "verify delivery: " + plain},
		"%v wrapper":    {verbWrapper{gitErr}, "verify delivery: " + plain},
		"reworded":      {rewordedError{gitErr}, plain},
		"no Git error":  {other, other.Error()},
		"joined reword": {errors.Join(rewordedError{gitErr}, other), plain},
	} {
		t.Run(name, func(t *testing.T) {
			check := coordinatorGitCheck(board.CoordinatorGitFacts{}, tc.err)
			testassert.Eq(t, check.Error, tc.want)
			raw := testkit.MarshalJSON(t, check)
			testassert.NotContains(t, string(raw), diagnostic, "request")
		})
	}
	if check := coordinatorGitCheck(board.CoordinatorGitFacts{}, nil); check.Error != "" {
		t.Fatalf("a passing check carries %q", check.Error)
	}
}

// TestCoordinatorGitCheckCarriesNoTransportCause proves a Git process that did
// not run to its end is local text with its cause and server text without it.
func TestCoordinatorGitCheckCarriesNoTransportCause(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	// A valid SHA makes the first Git call of FetchCommit run under ctx.
	err := (&remote.Session{}).FetchCommit(ctx, t.TempDir(), strings.Repeat("a", 40))
	testassert.ErrIs(t, err, context.DeadlineExceeded, "FetchCommit")
	plain := config.Text("remote.git_interrupted")
	testassert.False(t, !strings.HasPrefix(err.Error(), plain) || len(err.Error()) <= len(plain), "local text %q does not state a cause after %q", err, plain)
	check := coordinatorGitCheck(board.CoordinatorGitFacts{}, err)
	testassert.False(t, check.Error != plain, "Error = %q, want %q", check.Error, plain)
}

// wrapUpFixture is a wrap-up fact of a two-member group integrated into v2,
// with the service records served by a stub and the Git facts held by a real
// origin. The checkout runs the verification.
type wrapUpFixture struct {
	t                  *testing.T
	bare, checkout     string
	base, source       string
	members            []string
	session            *remote.Session
	fact               board.CoordinatorGitFacts
	mu                 sync.Mutex
	executions         int
	deliveries         map[string]int
	unexpectedRequests []string
}

func newWrapUpFixture(t *testing.T) *wrapUpFixture {
	t.Helper()
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	isolateTestGit(t)
	const project, execution, target = "wrapup-project", "integration-execution", "refs/heads/v2"
	f := &wrapUpFixture{t: t, deliveries: map[string]int{}, members: []string{"20261124-wrapup-one-task", "20261124-wrapup-two-task"}}
	root := t.TempDir()
	f.bare, f.checkout = filepath.Join(root, "origin.git"), filepath.Join(root, "checkout")
	work := filepath.Join(root, "work")
	runGit(t, root, "init", "-q", "--bare", f.bare)
	runGit(t, root, "clone", "-q", f.bare, work)
	commit := func(text string) string {
		testassert.NoErr(t, os.WriteFile(filepath.Join(work, "work.txt"), []byte(text), 0o600))
		runGit(t, work, "add", "work.txt")
		runGit(t, work, "commit", "-q", "-m", text)
		return runGit(t, work, "rev-parse", "HEAD")
	}
	f.base = commit("base\n")
	runGit(t, work, "push", "-q", "origin", f.base+":"+target)
	deliveries := []string{commit("first member\n"), commit("second member\n")}
	f.source = deliveries[1]
	for i, id := range f.members {
		runGit(t, work, "push", "-q", "origin", deliveries[i]+":"+api.DeliveryRef(project, id, 1, deliveries[i]))
	}
	runGit(t, work, "push", "-q", "origin", f.source+":"+api.IntegrationSourceRef(project, execution, f.source))
	runGit(t, work, "push", "-q", "origin", f.source+":"+target)
	runGit(t, root, "clone", "-q", f.bare, f.checkout)

	id := api.IntegrationID(target)
	integration := api.Integration{SourceRef: api.IntegrationSourceRef(project, execution, f.source), ID: id, Generation: 1, Status: api.ClaimReleased, Phase: "integrated", ObservedTarget: f.base, Request: api.IntegrationRequest{Purpose: "deliver", TargetRef: target, Commit: f.source, ExecutionID: execution}}
	evidence := map[string]api.DeliveryEvidence{}
	for i, task := range f.members {
		integration.Request.Members = append(integration.Request.Members, api.IntegrationMember{TaskID: task, Generation: 1, DeliveryCommit: deliveries[i]})
		evidence[task] = api.DeliveryEvidence{Purpose: "delivery", TaskID: task, ExecutionID: "member-execution", Generation: 1, Commit: deliveries[i], Ref: api.DeliveryRef(project, task, 1, deliveries[i]), Remote: f.bare}
	}
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		segments := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/projects/"+project+"/"), "/")
		f.mu.Lock()
		defer f.mu.Unlock()
		var value any
		switch {
		case r.Method == http.MethodGet && len(segments) == 4 && segments[0] == "integrations" && segments[1] == id && segments[2] == "executions":
			f.executions++
			value = integration
		case r.Method == http.MethodGet && len(segments) == 4 && segments[0] == "tasks" && segments[2] == "deliveries":
			f.deliveries[segments[1]]++
			value = evidence[segments[1]]
		default:
			f.unexpectedRequests = append(f.unexpectedRequests, r.Method+" "+r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(value)
	}))
	t.Cleanup(stub.Close)
	c, err := client.New(stub.URL, "wrapup-client")
	testassert.NoErr(t, err)
	c.Retries = 0
	f.session = &remote.Session{Client: c, Project: c.Project(project), Info: api.Project{ID: project, Remote: f.bare}}
	f.fact = board.CoordinatorGitFacts{IntegrationTarget: "v2", Integration: board.DispatchIntegration{IntegrationID: id, IntegrationExecution: execution, IntegrationGeneration: 1, DispatchID: "wrapup-dispatch", TaskID: f.members[0], CWD: "project:" + project, SourceCommit: f.source, ReviewTarget: f.source, ReviewBase: f.base, TargetCommit: f.base, TargetRef: target, VerifiedAt: time.Now().UTC()}}
	return f
}

func (f *wrapUpFixture) checks() ([]api.CoordinatorGitCheck, error) {
	f.t.Helper()
	return reconcileGitChecks(f.t.Context(), f.session, f.checkout, "/request.json", []board.CoordinatorGitFacts{f.fact})
}

func (f *wrapUpFixture) noUnexpectedRequests() {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	testassert.Eq(f.t, len(f.unexpectedRequests), 0, "unexpected service requests")
}

// A wrap-up fact is verified in full once: one read of the integration
// execution, one read of each member delivery, no fetch repeated with the
// same arguments, and one more observation of the target ref.
func TestReconcileVerifiesAWrapUpFactOnce(t *testing.T) {
	f := newWrapUpFixture(t)
	log := installFakeGit(t)
	checks, err := f.checks()
	testassert.False(t, err != nil || len(checks) != 1 || checks[0].Error != "", "checks %+v, error %v", checks, err)
	f.noUnexpectedRequests()
	testassert.CheckEq(t, f.executions, 1, "integration execution reads")
	for _, id := range f.members {
		n := f.deliveries[id]
		testassert.CheckFalse(t, n != 1, "delivery reads of %s = %d, want 1", id, n)
	}
	fetched := map[string]int{}
	for _, call := range fakeGitCalls(t, log, "fetch") {
		fetched[strings.Join(call, " ")]++
	}
	testassert.NotEq(t, len(fetched), 0, "the verification fetched nothing")
	for call, n := range fetched {
		testassert.CheckFalse(t, n > 1, "git %s ran %d times", call, n)
	}
	targetObservations := 0
	for _, call := range fakeGitCalls(t, log, "ls-remote") {
		if call[len(call)-1] == "refs/heads/v2" {
			targetObservations++
		}
	}
	testassert.CheckEq(t, targetObservations, 2, "target observations")
}

// A target that was rewound after the full verification fails the fact, as
// the second full verification did before.
func TestReconcileWrapUpRecheckFindsARewoundTarget(t *testing.T) {
	f := newWrapUpFixture(t)
	installFakeGit(t)
	t.Setenv(envFakeGitRewind, strings.Join([]string{f.bare, "refs/heads/v2", f.base, "2"}, "|"))
	checks, err := f.checks()
	testassert.False(t, err != nil || len(checks) != 1, "checks %+v, error %v", checks, err)
	want := "git merge-base --is-ancestor " + f.source + " " + f.base + ": " + config.Text("remote.integration_recovery_required")
	testassert.True(t, strings.HasPrefix(checks[0].Error, want), "verdict %q, want %q", checks[0].Error, want)
	f.noUnexpectedRequests()
}

// An observation of the target ref that exceeds its own deadline is no
// verdict: the verification fails before any reconcile request.
func TestReconcileWrapUpTargetDeadlineIsNoVerdict(t *testing.T) {
	f := newWrapUpFixture(t)
	installFakeGit(t)
	saved := remote.IntegrationTargetTimeout
	remote.IntegrationTargetTimeout = 300 * time.Millisecond
	t.Cleanup(func() { remote.IntegrationTargetTimeout = saved })
	t.Setenv(envFakeGitSlow, "ls-remote=1s")
	checks, err := f.checks()
	code, message := command.Describe(err)
	testassert.False(t, checks != nil || code != codeReconcileVerifyInterrupted || !strings.Contains(message, f.members[0]) || !strings.Contains(message, "wrapup-dispatch"), "checks %+v, code %q, message %q", checks, code, message)
}
