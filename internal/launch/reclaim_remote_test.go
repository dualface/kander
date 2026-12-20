package launch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/client"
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
		priorLease    string
		borrowExecID  bool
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
				store, err := board.OpenStore(f.session.Info.BoardPath)
				testassert.NoErr(t, err, "open project store")
				nowText := time.Now().UTC().Format(time.RFC3339Nano)
				testassert.NoErr(t, store.Write(t.Context(), func(tx *board.Tx) error {
					sc, found, err := tx.GetClaim(f.card.TaskID)
					if err != nil || !found {
						return fmt.Errorf("read claim record: found=%t err=%v", found, err)
					}
					var stored map[string]any
					if err := json.Unmarshal(sc.Payload, &stored); err != nil {
						return err
					}
					stored["status"] = api.ClaimReleased
					stored["expires_at"] = nowText
					updated, err := json.Marshal(stored)
					if err != nil {
						return err
					}
					sc.Status = api.ClaimReleased
					sc.ExpiresAt = nowText
					sc.Payload = updated
					return tx.PutClaim(sc)
				}))
				testassert.NoErr(t, store.Close())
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

			want := config.Text("launch.self_claim_has_no_session", f.card.TaskID, board.ExecutionReclaim)
			probe := stubProbe(t, observedAs("unknown", false))
			f.refusedNotify(t, want)
			f.refusedResume(t, want)
			testassert.Eq(t, probe.calls.Load(), 0, "notify/resume ran")

			wantReleaseFirst := config.Text("remote.self_claim_release_first", f.card.TaskID, board.ExecutionReclaim)
			code, stdout, stderr = f.resume("--agent", "claude", "--decision", reclaimDecision, "--message", "Take over")
			testassert.False(t, code != 1 || strings.TrimSpace(stderr) != "kander: "+wantReleaseFirst, "resume --agent before release: exit %d\nstdout=%s\nstderr=%s\nwant %s", code, stdout, stderr, wantReleaseFirst)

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

func TestRefinementLaunchUsesCardLanguageAndLimitedAuthority(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fake uses POSIX")
	root, _, _ := setupBoard(t)
	repo := triageRepository()
	now := time.Now().UTC()
	snapRecord, err := issue.BuildImportSnapshot(issue.IssueSnapshot{Repository: repo, Number: 42, Title: "Remote instructions", Body: "untrusted body", CommentsLoaded: true, CreatedAt: now, UpdatedAt: now, FetchedAt: now})
	testassert.NoErr(t, err)
	store, err := boardtest.StoreForRoot(root)
	testassert.NoErr(t, err)
	defer store.Close()
	imported, err := issue.PublishImportStore(t.Context(), store, snapRecord, issue.ImportOptions{Language: "ja", Comments: true})
	testassert.NoErr(t, err)
	snapshot, err := boardtest.ReadSnapshot(root, imported.TaskID)
	testassert.NoErr(t, err)
	before := snapshot.Text
	summary := board.TaskSummaryOf(snapshot.Entry, snapshot.Text)
	summary.Document = snapshot.Text
	srcDir := filepath.Join(root, "backlog", imported.TaskID, "source")
	testassert.NoErr(t, os.MkdirAll(srcDir, 0o755))
	jsonData, ok, err := boardtest.ReadCardFile(root, snapshot.Entry, issue.SourceFileName)
	testassert.NoErr(t, err)
	testassert.True(t, ok)
	mdData, ok, err := boardtest.ReadCardFile(root, snapshot.Entry, issue.SourceMarkdownName)
	testassert.NoErr(t, err)
	testassert.True(t, ok)
	jsonPath := filepath.Join(srcDir, "github-issue.json")
	mdPath := filepath.Join(srcDir, "github-issue.md")
	testassert.NoErr(t, os.WriteFile(jsonPath, jsonData, 0o600))
	testassert.NoErr(t, os.WriteFile(mdPath, mdData, 0o600))

	request := issue.TriageLaunch{
		Root:         root,
		Repository:   repo,
		Number:       42,
		JSONPath:     jsonPath,
		MarkdownPath: mdPath,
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
	afterSpec, err := boardtest.ReadDocument(root, imported.TaskID, "spec.md")
	testassert.NoErr(t, err)
	testassert.Eq(t, afterSpec, before, "launch changed card")

	missingSnapshot := request
	missingSnapshot.CardSnapshot = nil
	testassert.Err(t, testassert.ErrOf(StartTriage(missingSnapshot)), "nil CardSnapshot accepted")

	fgRequest := request
	fgRequest.Launcher = "foreground"
	testassert.Err(t, testassert.ErrOf(StartTriage(fgRequest)), "foreground accepted")
	assertCardState(t, root, imported.TaskID, "backlog")
}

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

func adoptionTransitions(t *testing.T, service *remote.Session, task string) []board.ExecutionTransition {
	t.Helper()
	var transitions []board.ExecutionTransition
	err := board.WithReadOnlySnapshot(service.Info.BoardPath, func(r *board.ReadTx) error {
		prefix := task + "/transitions/"
		docs, err := r.ListGroupDocuments("00000000-start-group", prefix)
		if err != nil {
			return err
		}
		for _, doc := range docs {
			data, found, err := r.ReadGroupDocument("00000000-start-group", doc)
			if err != nil || !found {
				return err
			}
			var tr board.ExecutionTransition
			if err := json.Unmarshal(data, &tr); err != nil {
				return err
			}
			transitions = append(transitions, tr)
		}
		return nil
	})
	testassert.NoErr(t, err)
	return transitions
}
