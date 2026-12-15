package launch

import (
	"context"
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
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

const selfClaimDecision = "decision-20261204: the user declared that the claiming session ended"

// holderState is everything a refused release or takeover on the holding host must leave as it
// was: the card, its execution record, the claim, and the local credential.
type holderState struct {
	Card       cardState
	Claim      string
	Credential remote.Credential
	Found      bool
}

func (f *unresumableFixture) holderState(t *testing.T) holderState {
	t.Helper()
	credential, found, err := f.session.Credential(f.card.TaskID)
	testassert.NoErr(t, err)
	return holderState{Card: f.state(t), Claim: claimOf(t, f.session, f.card.TaskID).Status, Credential: credential, Found: found}
}

// resume runs kander resume on the fixture card.
func (f *unresumableFixture) resume(args ...string) (int, string, string) {
	return commandtest.Capture(func() int { return RunResumeRemote(append([]string{f.card.TaskID}, args...)) })
}

// refusedRelease runs a release that must fail with want and change nothing.
func (f *unresumableFixture) refusedRelease(t *testing.T, want string) {
	t.Helper()
	before := f.holderState(t)
	code, stdout, stderr := f.resume("--release", "--decision", selfClaimDecision)
	testassert.False(t, code != 1 || !strings.Contains(stderr, want), "release: exit %d\nstdout=%s\nstderr=%s\nwant %s", code, stdout, stderr, want)
	after := f.holderState(t)
	testassert.True(t, reflect.DeepEqual(before, after), "the refused release changed the execution:\nbefore %+v\nafter  %+v", before, after)
}

// release runs the declared-stop release of the self-claim on this host and checks its result.
func (f *unresumableFixture) release(t *testing.T) {
	t.Helper()
	probe := stubProbe(t, observedAs("unknown", false))
	code, stdout, stderr := f.resume("--release", "--decision", selfClaimDecision)
	testassert.False(t, code != 0, "release: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	claim := claimOf(t, f.session, f.card.TaskID)
	testassert.False(t, claim.Status != api.ClaimLost || claim.Observation == nil || claim.Observation.Status != "stopped", "claim after the release: %+v %+v", claim, claim.Observation)
	reason := claim.Observation.Reason
	testassert.False(t, reason != config.Text("remote.self_claim_stop_declared") || strings.Contains(reason, f.session.Home), "observation reason %q", reason)
	_, found, err := f.session.Credential(f.card.TaskID)
	testassert.False(t, err != nil || found, "the released credential is still found: %t %v", found, err)
	testassert.Eq(t, probe.calls.Load(), 0, "the declared stop ran")
}

// editState changes the execution record the test server answers on the execution state route,
// the route a release and a takeover read; the execution record route stays as it is.
func (f *unresumableFixture) editState(edit func(*board.ExecutionRecord)) {
	f.route.mu.Lock()
	defer f.route.mu.Unlock()
	f.route.stateEdit = edit
}

// otherHostSelfClaim claims the card on another host the way kander move --owner does, without a
// start, and returns that host's project client and proof.
func (f *unresumableFixture) otherHostSelfClaim(t *testing.T) (*client.Project, client.Claim) {
	t.Helper()
	other, err := client.New(f.cfg.Server.URL, "other-host")
	testassert.NoErr(t, err)
	project := other.Project(f.session.Info.ID)
	grant, err := project.Claim(t.Context(), "", f.card.TaskID, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: f.session.PolicyRevision(),
		ClientID: "other-host", ExecutionID: "other-self-claim", Owner: "claude"})
	testassert.NoErr(t, err)
	return project, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
}

// useGroupMember replaces the fixture card with a todo card of a task group.
func (f *unresumableFixture) useGroupMember(t *testing.T, slug string) {
	t.Helper()
	task, err := f.session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Self-claimed group member", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: 20261204-self-claim-group", 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	task, err = f.session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	task, err = f.session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	testassert.NotEq(t, board.TaskGroupFrom(task.Text), "", "the member has no task group")
	f.card = task
}

func TestSelfClaimReleaseDeclaresTheStop(t *testing.T) {
	f := newUnresumableFixture(t, "self-claim-release")
	credential := f.claim(t, nil)
	record := f.record(t)
	testassert.False(t, record.Kind != board.ExecutionClaim || record.Session != "" || record.Window != "", "record: %+v", record)
	testassert.False(t, credential.AgentPID != 0 || credential.Window != "" || credential.Session != "", "credential: %+v", credential)
	f.release(t)
}

// Release accepts a reclaim record the same way it accepts a claim record.
func TestSelfClaimReleaseAcceptsAReclaimRecord(t *testing.T) {
	f := newUnresumableFixture(t, "self-claim-release-reclaim")
	f.claim(t, nil)
	f.editState(func(record *board.ExecutionRecord) { record.Kind = board.ExecutionReclaim })
	f.release(t)
}

func TestSelfClaimTakeoverAfterTheReleaseOnTheSameHost(t *testing.T) {
	skipOnWindows(t)
	f := newUnresumableFixture(t, "self-claim-takeover-same")
	credential := f.claim(t, nil)
	f.release(t)
	code, stdout, stderr := f.resume("--agent", "claude", "--decision", selfClaimDecision, "--message", "Take over")
	testassert.False(t, code != 0, "takeover: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	if claim := claimOf(t, f.session, f.card.TaskID); claim.Generation != credential.Generation+1 || claim.Status != api.ClaimActive {
		t.Fatalf("claim after the takeover: %+v", claim)
	}
	record := f.record(t)
	testassert.False(t, record.Kind != board.ExecutionTakeover, "record after the takeover: %+v", record)
}

// This exercises the existing takeover path, not the declared stop: another host released its own
// self-claim, and this host takes the card over.
func TestSelfClaimTakeoverAfterTheReleaseOnAnotherHost(t *testing.T) {
	skipOnWindows(t)
	f := newUnresumableFixture(t, "self-claim-takeover-other")
	project, proof := f.otherHostSelfClaim(t)
	state, err := project.ExecutionState(t.Context(), f.card.TaskID, proof)
	testassert.NoErr(t, err)
	presence := api.AgentObservation{Status: "stopped", Reason: config.Text("remote.self_claim_stop_declared")}
	testassert.NoErr(t, testassert.ErrOf(project.Execution(t.Context(), client.NewKey(), f.card.TaskID, api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Presence: &presence, Decision: selfClaimDecision}, proof)))
	code, stdout, stderr := f.resume("--agent", "claude", "--decision", selfClaimDecision, "--message", "Take over")
	testassert.False(t, code != 0, "takeover: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	claim := claimOf(t, f.session, f.card.TaskID)
	testassert.False(t, claim.Generation != proof.Generation+1 || claim.Status != api.ClaimActive || claim.ClientID != f.session.Client.ClientID(), "claim after the takeover: %+v", claim)
}

func TestSelfClaimReleaseKeepsTheProbeForLaunchedExecutions(t *testing.T) {
	needsStopped := config.Text("remote.restart_needs_stopped")
	t.Run("addressed", func(t *testing.T) {
		f := newUnresumableFixture(t, "self-claim-release-addressed")
		credential := f.claim(t, &api.StartInput{Session: "claude addressed", Window: "tmux:$1:@1:%1"})
		f.execution(t, credential, api.ExecutionConfirm)
		probe := stubProbe(t, observedAs("unknown", false))
		f.refusedRelease(t, needsStopped)
		testassert.Eq(t, probe.calls.Load(), 1, "probes")
	})
	t.Run("unaddressed-start", func(t *testing.T) {
		// No launch receipt exists, so the real probe reads the start as unknown.
		f := newUnresumableFixture(t, "self-claim-release-unaddressed")
		f.claim(t, &api.StartInput{Session: "claude", Window: ""})
		f.refusedRelease(t, needsStopped)
	})
}

func TestSelfClaimReleaseNeedsTheHoldingHost(t *testing.T) {
	f := newUnresumableFixture(t, "self-claim-release-other")
	f.otherHostSelfClaim(t)
	before := f.state(t)
	code, stdout, stderr := f.resume("--release", "--decision", selfClaimDecision)
	testassert.False(t, code != 1 || !strings.Contains(stderr, config.Text("remote.execution_holder_required")), "release: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	after := f.state(t)
	testassert.True(t, reflect.DeepEqual(before, after), "the refused release changed the card:\nbefore %+v\nafter  %+v", before, after)
	claim := claimOf(t, f.session, f.card.TaskID)
	testassert.False(t, claim.Status != api.ClaimActive || claim.ClientID != "other-host", "claim: %+v", claim)
}

func TestSelfClaimOfAGroupMemberKeepsTheProbe(t *testing.T) {
	f := newUnresumableFixture(t, "self-claim-group-fixture")
	f.useGroupMember(t, "self-claim-group-member")
	f.claim(t, nil)
	record := f.record(t)
	testassert.False(t, record.Kind != board.ExecutionClaim, "record: %+v", record)
	stubProbe(t, observedAs("unknown", false))
	needsStopped := config.Text("remote.restart_needs_stopped")
	f.refusedRelease(t, needsStopped)
	before := f.holderState(t)
	code, stdout, stderr := f.resume("--agent", "codex", "--decision", selfClaimDecision, "--message", "Take over")
	newText := config.Text("remote.self_claim_release_first", f.card.TaskID, board.ExecutionClaim)
	testassert.False(t, code != 1 || !strings.Contains(stderr, needsStopped) || strings.Contains(stderr, newText), "takeover: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	after := f.holderState(t)
	testassert.True(t, reflect.DeepEqual(before, after), "the refused takeover changed the execution:\nbefore %+v\nafter  %+v", before, after)
	want := config.Text("launch.execution_has_no_session", f.card.TaskID, board.ExecutionClaim)
	testassert.NotContains(t, want, "--release", "the member refusal names a release")
	f.refusedResume(t, want)
}

func TestSelfClaimReleaseNeedsAnUnaddressedExecution(t *testing.T) {
	for _, tc := range []struct {
		name   string
		record func(*board.ExecutionRecord)
		local  string
	}{
		{name: "record-session", record: func(r *board.ExecutionRecord) { r.Session = "claude recorded" }},
		{name: "record-window", record: func(r *board.ExecutionRecord) { r.Window = "tmux:$1:@1:%1" }},
		{name: "credential-session", local: "claude local"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUnresumableFixture(t, "self-claim-release-"+tc.name)
			credential := f.claim(t, nil)
			if tc.record != nil {
				f.editState(tc.record)
			}
			if tc.local != "" {
				credential.Session = tc.local
				testassert.NoErr(t, remote.WriteCredential(f.session.Home, credential))
			}
			stubProbe(t, observedAs("unknown", false))
			f.refusedRelease(t, config.Text("remote.restart_needs_stopped"))
		})
	}
}

func TestSelfClaimTakeoverOnTheHoldingHostNamesTheRelease(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"takeover", []string{"--agent", "codex", "--decision", selfClaimDecision, "--message", "Take over"}},
		{"native", []string{"--decision", selfClaimDecision, "--message", "Continue"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUnresumableFixture(t, "self-claim-holder-"+tc.name)
			f.claim(t, nil)
			probe := stubProbe(t, observedAs("stopped", false))
			want := config.Text("remote.self_claim_release_first", f.card.TaskID, board.ExecutionClaim)
			task := f.card.TaskID
			for _, next := range []string{"kander decision record", "kander resume " + task + " --release --decision", "kander resume " + task + " --agent <agent> --decision"} {
				testassert.Contains(t, want, next, "the refusal misses")
			}
			before := f.holderState(t)
			code, stdout, stderr := f.resume(tc.args...)
			testassert.False(t, code != 1 || strings.TrimSpace(stderr) != "kander: "+want || strings.Contains(stderr, config.Text("remote.restart_needs_stopped")), "resume %q: exit %d\nstdout=%s\nstderr=%s", tc.args, code, stdout, stderr)
			after := f.holderState(t)
			testassert.True(t, reflect.DeepEqual(before, after), "the refused resume changed the execution:\nbefore %+v\nafter  %+v", before, after)
			testassert.Eq(t, probe.calls.Load(), 0, "probes")
		})
	}
}

func TestSelfClaimPlainResumeNamesTheRelease(t *testing.T) {
	f := newUnresumableFixture(t, "self-claim-plain-active")
	f.claim(t, nil)
	want := config.Text("launch.self_claim_has_no_session", f.card.TaskID, board.ExecutionClaim)
	task := f.card.TaskID
	for _, next := range []string{"failure-recovery.md", "kander decision record", "kander resume " + task + " --release --decision", "kander resume " + task + " --agent <agent> --decision"} {
		testassert.Contains(t, want, next, "the refusal misses")
	}
	f.refusedResume(t, want)
}

func TestSelfClaimAfterTheReleaseNamesOnlyTheTakeover(t *testing.T) {
	f := newUnresumableFixture(t, "self-claim-after-release")
	f.claim(t, nil)
	f.release(t)
	task := f.card.TaskID
	want := config.Text("launch.self_claim_take_over", task, board.ExecutionClaim)
	testassert.False(t, !strings.Contains(want, "kander resume "+task+" --agent <agent> --decision") || strings.Contains(want, "--release"), "the takeover text: %s", want)
	f.refusedResume(t, want)
	f.refusedNotify(t, want)
}

func TestRefuseUnresumableChoosesTheSelfClaimText(t *testing.T) {
	const task = "20261204-self-claim-text"
	plain := "# Card\n\n- TYPE: Bug\n- TASK_GROUP:\n\n## GOAL\n"
	member := "# Card\n\n- TYPE: Bug\n- TASK_GROUP: 20261204-group\n\n## GOAL\n"
	claim := func(status string) *api.ClaimView { return &api.ClaimView{Status: status} }
	record := func(kind string, edit func(*board.ExecutionRecord)) board.ExecutionRecord {
		r := board.ExecutionRecord{Kind: kind, Status: board.ExecutionRunning}
		if edit != nil {
			edit(&r)
		}
		return r
	}
	release := func(kind string) string { return config.Text("launch.self_claim_has_no_session", task, kind) }
	takeOver := config.Text("launch.self_claim_take_over", task, board.ExecutionClaim)
	original := func(kind string) string { return config.Text("launch.execution_has_no_session", task, kind) }
	withSession := func(r *board.ExecutionRecord) { r.Session = "claude recorded" }
	withWindow := func(r *board.ExecutionRecord) { r.Window = "tmux:$1:@1:%1" }
	rows := []struct {
		name   string
		text   string
		claim  *api.ClaimView
		record board.ExecutionRecord
		want   string
	}{
		{"claim-active", plain, claim(api.ClaimActive), record(board.ExecutionClaim, nil), release(board.ExecutionClaim)},
		{"claim-lapsed", plain, claim(api.ClaimLapsed), record(board.ExecutionClaim, nil), takeOver},
		{"claim-lost", plain, claim(api.ClaimLost), record(board.ExecutionClaim, nil), takeOver},
		{"claim-released", plain, claim(api.ClaimReleased), record(board.ExecutionClaim, nil), takeOver},
		{"claim-none", plain, nil, record(board.ExecutionClaim, nil), takeOver},
		{"reclaim-active", plain, claim(api.ClaimActive), record(board.ExecutionReclaim, nil), release(board.ExecutionReclaim)},
		{"claim-session-active", plain, claim(api.ClaimActive), record(board.ExecutionClaim, withSession), original(board.ExecutionClaim)},
		{"claim-window-active", plain, claim(api.ClaimActive), record(board.ExecutionClaim, withWindow), original(board.ExecutionClaim)},
	}
	for _, status := range []string{api.ClaimActive, api.ClaimLapsed, api.ClaimLost, api.ClaimReleased, ""} {
		var view *api.ClaimView
		if status != "" {
			view = claim(status)
		}
		rows = append(rows, struct {
			name   string
			text   string
			claim  *api.ClaimView
			record board.ExecutionRecord
			want   string
		}{"member-" + status, member, view, record(board.ExecutionClaim, nil), original(board.ExecutionClaim)})
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			card := api.Task{TaskID: task, State: "working", Text: row.text, Claim: row.claim}
			for _, holder := range []bool{true, false} {
				err := refuseUnresumable(card, row.record, holder, func() localObservation {
					t.Fatal("a self-claimed record was probed")
					return localObservation{}
				})
				testassert.False(t, err == nil || err.Error() != row.want, "holder %t: got %v\nwant %s", holder, err, row.want)
			}
		})
	}
}

func devinDiscovery(t *testing.T) *config.SessionDiscovery {
	t.Helper()
	disc := config.AgentFor("devin").Session.Discovery
	testassert.NotNil(t, disc, "devin embedded definition declares no session discovery")
	return disc
}

func opencodeDiscovery(t *testing.T) *config.SessionDiscovery {
	t.Helper()
	disc := config.AgentFor("opencode").Session.Discovery
	testassert.NotNil(t, disc, "opencode embedded definition declares no session discovery")
	return disc
}

func kimiDiscovery(t *testing.T) *config.SessionDiscovery {
	t.Helper()
	disc := config.AgentFor("kimi").Session.Discovery
	testassert.NotNil(t, disc, "kimi embedded definition declares no session discovery")
	return disc
}

func TestKimiSessionIsDiscoveredAfterStart(t *testing.T) {
	cfg := config.DefaultConfig()
	session, err := newAgentSession("kimi", &process.AgentProgram{}, cfg)
	testassert.NoErr(t, err)
	testassert.False(t, session.Agent != "kimi" || session.Reference != "", "session=%+v", session)
	def := config.AgentFor("kimi").Session
	testassert.False(t, def.Mode != "discovered" || !config.SessionDiscoversAfterStart(&def) || !config.SessionPersistsAfterStart(&def), "mode=%q", def.Mode)
}

func TestParseSessionListKimiWorkDirMatch(t *testing.T) {
	cwd := t.TempDir()
	disc := kimiDiscovery(t)
	out := `[{"id":"k_other","workDir":"/elsewhere","lastPrompt":"task","updatedAt":1},` +
		`{"id":"k_mine","workDir":"` + jsonPath(cwd) + `","lastPrompt":"执行任务 task; full instructions are in the UTF-8 task file","updatedAt":2},` +
		`{"id":"k_missing","lastPrompt":"no directory","updatedAt":3}]`
	got, err := parseSessionList(disc, out, cwd, "task")
	testassert.NoErr(t, err)
	want := []string{"k_mine"}
	testassert.True(t, reflect.DeepEqual(got, want), "got=%q want=%q", got, want)
}

func TestOpenCodeSessionIsDiscoveredAfterStart(t *testing.T) {
	cfg := config.DefaultConfig()
	session, err := newAgentSession("opencode", &process.AgentProgram{}, cfg)
	testassert.NoErr(t, err)
	testassert.False(t, session.Agent != "opencode" || session.Reference != "", "session=%+v", session)
	def := config.AgentFor("opencode").Session
	testassert.False(t, def.Mode != "discovered" || !config.SessionDiscoversAfterStart(&def) || !config.SessionPersistsAfterStart(&def), "mode=%q", def.Mode)
}

func TestParseSessionListOpenCodeDirectoryMatch(t *testing.T) {
	cwd := t.TempDir()
	disc := opencodeDiscovery(t)
	out := `[{"id":"ses_other","directory":"/elsewhere","title":"x"},` +
		`{"id":"ses_mine","directory":"` + jsonPath(cwd) + `","title":"reply"},` +
		`{"id":"ses_missing","title":"no directory"}]`
	got, err := parseSessionList(disc, out, cwd, "task")
	testassert.NoErr(t, err)
	want := []string{"ses_mine"}
	testassert.True(t, reflect.DeepEqual(got, want), "got=%q want=%q", got, want)
}

func TestDevinSessionIsDiscoveredAfterStart(t *testing.T) {
	cfg := config.DefaultConfig()
	session, err := newAgentSession("devin", &process.AgentProgram{}, cfg)
	testassert.NoErr(t, err)
	testassert.False(t, session.Agent != "devin" || session.Reference != "", "session=%+v", session)
	def := config.AgentFor("devin").Session
	testassert.False(t, def.Mode != "discovered" || !config.SessionDiscoversAfterStart(&def) || !config.SessionPersistsAfterStart(&def), "mode=%q", def.Mode)
}

func TestParseSessionList(t *testing.T) {
	cwd := t.TempDir()
	disc := devinDiscovery(t)
	got, err := parseSessionList(disc, `[{"id":"session-2","working_directory":"`+jsonPath(cwd)+`"},{"id":"session-1","working_directory":"`+jsonPath(cwd)+`"},{"id":"session-2","working_directory":"`+jsonPath(cwd)+`"}]`, cwd, "task")
	testassert.NoErr(t, err)
	want := []string{"session-2", "session-1"}
	testassert.True(t, reflect.DeepEqual(got, want), "got=%q want=%q", got, want)
	for _, data := range []string{
		`not-json`, `null`, `[{"title":"missing","working_directory":"` + jsonPath(cwd) + `"}]`,
		`[{"id":"bad id","working_directory":"` + jsonPath(cwd) + `"}]`, `[{"id":42,"working_directory":"` + jsonPath(cwd) + `"}]`,
	} {
		testassert.Err(t, testassert.ErrOf(parseSessionList(disc, data, cwd, "task")), "accepted %q", data)
	}
}

func TestParseSessionListMatchesProjectDirectory(t *testing.T) {
	cwd := t.TempDir()
	disc := devinDiscovery(t)
	out := `[{"id":"other-project","working_directory":"/elsewhere"},` +
		`{"id":"mine","working_directory":"` + jsonPath(cwd) + `"},` +
		`{"id":"missing-dir"}]`
	got, err := parseSessionList(disc, out, cwd, "task")
	testassert.NoErr(t, err)
	want := []string{"mine"}
	testassert.True(t, reflect.DeepEqual(got, want), "got=%q want=%q", got, want)
}

func TestParseSessionListMatchesSymlinkedDirectory(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlink unavailable")
	}
	disc := devinDiscovery(t)
	got, err := parseSessionList(disc, `[{"id":"mine","working_directory":"`+jsonPath(real)+`"}]`, link, "task")
	testassert.NoErr(t, err)
	want := []string{"mine"}
	testassert.True(t, reflect.DeepEqual(got, want), "got=%q want=%q", got, want)
}

func TestParseSessionListFormats(t *testing.T) {
	cwd := t.TempDir()
	jsonl := &config.SessionDiscovery{Format: "jsonl", IDField: "sid"}
	got, err := parseSessionList(jsonl, "{\"sid\":\"a\"}\n{\"sid\":\"b\"}\n\n{\"sid\":\"a\"}", cwd, "task")
	testassert.False(t, err != nil || !reflect.DeepEqual(got, []string{"a", "b"}), "jsonl got=%q err=%v", got, err)
	testassert.Err(t, testassert.ErrOf(parseSessionList(jsonl, "{\"sid\":\"a\"}\nbroken", cwd, "task")), "accepted malformed jsonl")
	lines := &config.SessionDiscovery{Format: "lines"}
	got, err = parseSessionList(lines, "s1\n\ns2\ns1\n", cwd, "task")
	testassert.False(t, err != nil || !reflect.DeepEqual(got, []string{"s1", "s2"}), "lines got=%q err=%v", got, err)
	testassert.Err(t, testassert.ErrOf(parseSessionList(lines, "ok\nbad id\n", cwd, "task")), "accepted invalid line id")
}

func TestParseSessionListTaskIDMatch(t *testing.T) {
	cwd := t.TempDir()
	disc := &config.SessionDiscovery{
		Format:  "json",
		IDField: "id",
		Match:   []config.DiscoveryMatch{{Field: "title", Equals: "task-{task_id}"}},
	}
	got, err := parseSessionList(disc, `[{"id":"a","title":"task-1"},{"id":"b","title":"task-2"}]`, cwd, "2")
	testassert.NoErr(t, err)
	want := []string{"b"}
	testassert.True(t, reflect.DeepEqual(got, want), "got=%q want=%q", got, want)
}

func TestDiscoverNewAgentSessionUsesSetDifference(t *testing.T) {
	previousList := enumerateSessionsFn
	enumerateSessionsFn = func(context.Context, *config.SessionDiscovery, *process.AgentProgram, string, string) ([]string, error) {
		return []string{"existing", "new-session"}, nil
	}
	t.Cleanup(func() { enumerateSessionsFn = previousList })
	disc := devinDiscovery(t)
	got, err := discoverNewAgentSession(disc, disc.Timeout(), "task", map[string]struct{}{"existing": {}}, &process.AgentProgram{}, t.TempDir())
	testassert.NoErr(t, err)
	testassert.Eq(t, got, "new-session", "session")
}

func TestDiscoverNewAgentSessionRejectsMultipleCandidates(t *testing.T) {
	previousList := enumerateSessionsFn
	enumerateSessionsFn = func(context.Context, *config.SessionDiscovery, *process.AgentProgram, string, string) ([]string, error) {
		return []string{"one", "two"}, nil
	}
	t.Cleanup(func() { enumerateSessionsFn = previousList })
	disc := devinDiscovery(t)
	testassert.ErrContains(t, testassert.ErrOf(discoverNewAgentSession(disc, disc.Timeout(), "task", map[string]struct{}{}, &process.AgentProgram{}, t.TempDir())), "2")
}

func TestDiscoverNewAgentSessionTimesOutWithoutCandidates(t *testing.T) {
	previousList := enumerateSessionsFn
	enumerateSessionsFn = func(context.Context, *config.SessionDiscovery, *process.AgentProgram, string, string) ([]string, error) {
		return []string{"existing"}, nil
	}
	t.Cleanup(func() { enumerateSessionsFn = previousList })
	previousNow := nowFn
	now := previousNow()
	nowFn = func() time.Time {
		now = now.Add(time.Minute)
		return now
	}
	t.Cleanup(func() { nowFn = previousNow })
	disc := devinDiscovery(t)
	testassert.Err(t, testassert.ErrOf(discoverNewAgentSession(disc, disc.Timeout(), "task", map[string]struct{}{"existing": {}}, &process.AgentProgram{}, t.TempDir())), "discovery without a new session must fail")
}

func TestDiscoverNewAgentSessionStopsEnumeratingPastDeadline(t *testing.T) {
	calls := 0
	previousList := enumerateSessionsFn
	enumerateSessionsFn = func(context.Context, *config.SessionDiscovery, *process.AgentProgram, string, string) ([]string, error) {
		calls++
		return []string{"existing"}, nil
	}
	t.Cleanup(func() { enumerateSessionsFn = previousList })
	previousNow := nowFn
	now := previousNow()
	nowFn = func() time.Time { return now }
	t.Cleanup(func() { nowFn = previousNow })
	previousSleep := sleepFn
	sleepFn = func(time.Duration) { now = now.Add(time.Hour) }
	t.Cleanup(func() { sleepFn = previousSleep })
	disc := devinDiscovery(t)
	testassert.Err(t, testassert.ErrOf(discoverNewAgentSession(disc, disc.Timeout(), "task", map[string]struct{}{"existing": {}}, &process.AgentProgram{}, t.TempDir())), "discovery without a new session must fail")
	testassert.Eq(t, calls, 1, "enumerate ran")
}

func fakeEnumerate(t *testing.T, script string) *process.AgentProgram {
	t.Helper()
	testkit.SkipOnWindows(t, "POSIX shell fake")
	path := filepath.Join(t.TempDir(), "fake-agent")
	testassert.NoErr(t, os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755))
	return &process.AgentProgram{Path: path}
}

func TestEnumerateAgentSessionsCommandFailure(t *testing.T) {
	program := fakeEnumerate(t, "echo broken >&2\nexit 3\n")
	disc := devinDiscovery(t)
	ctx, cancel := probe.TimeoutContext(5 * time.Second)
	defer cancel()
	testassert.Err(t, testassert.ErrOf(enumerateAgentSessions(ctx, disc, program, t.TempDir(), "task")), "nonzero enumerate must fail")
}

func TestEnumerateAgentSessionsRunsInProjectDirectory(t *testing.T) {
	cwd := t.TempDir()
	program := fakeEnumerate(t, `printf '[{"id":"mine","working_directory":"%s"}]' "$(pwd)"`+"\n")
	disc := devinDiscovery(t)
	ctx, cancel := probe.TimeoutContext(5 * time.Second)
	defer cancel()
	got, err := enumerateAgentSessions(ctx, disc, program, cwd, "task")
	testassert.NoErr(t, err)
	want := []string{"mine"}
	testassert.True(t, reflect.DeepEqual(got, want), "got=%q want=%q", got, want)
}

func TestEnumerateAgentSessionsRejectsOversizedOutput(t *testing.T) {
	program := fakeEnumerate(t, "yes | head -c 8192 | tr -d '\\n'\n")
	disc := &config.SessionDiscovery{Command: []string{"{path}"}, Format: "lines", MaxBytes: 4096}
	ctx, cancel := probe.TimeoutContext(5 * time.Second)
	defer cancel()
	testassert.Err(t, testassert.ErrOf(enumerateAgentSessions(ctx, disc, program, t.TempDir(), "task")), "oversized output must fail")
}

func TestEnumerateAgentSessionsHonorsDeadline(t *testing.T) {
	program := fakeEnumerate(t, "sleep 5\n")
	disc := devinDiscovery(t)
	ctx, cancel := probe.TimeoutContext(100 * time.Millisecond)
	defer cancel()
	testassert.Err(t, testassert.ErrOf(enumerateAgentSessions(ctx, disc, program, t.TempDir(), "task")), "deadline must cancel a hanging enumerate")
}

func TestAgentsWithoutDiscoveryNeverEnumerate(t *testing.T) {
	previousList := enumerateSessionsFn
	enumerateSessionsFn = func(context.Context, *config.SessionDiscovery, *process.AgentProgram, string, string) ([]string, error) {
		t.Fatal("enumerate ran for a non-discovered agent")
		return nil, nil
	}
	t.Cleanup(func() { enumerateSessionsFn = previousList })
	for _, agent := range []string{"codex", "claude", "cursor"} {
		def := config.AgentFor(agent).Session
		testassert.NotEq(t, def.Mode, "discovered", "%s must not declare discovered", agent)
		testassert.NoErr(t, testassert.ErrOf(sessionDiscoverSnapshot(&def, "task", true, &process.AgentProgram{}, t.TempDir(), LaunchPlan{}.launchTimeout)))
	}
}

func TestStartDiscoveryEnumerationFailureKeepsCardInTodo(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	previousList := enumerateSessionsFn
	enumerateSessionsFn = func(context.Context, *config.SessionDiscovery, *process.AgentProgram, string, string) ([]string, error) {
		return nil, launchError("launch.session_list_failed", "stub")
	}
	t.Cleanup(func() { enumerateSessionsFn = previousList })
	taskID, path := makeTodo(t, root, "disc-snapshot-fail")
	testassert.Err(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "devin", "tmux", taskID) })), "start must fail when the baseline enumeration fails")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(path)), "card must stay in todo")
}

func TestStartPostLaunchDiscoveryFailureRollsBack(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	previousList := enumerateSessionsFn
	enumerateSessionsFn = func(context.Context, *config.SessionDiscovery, *process.AgentProgram, string, string) ([]string, error) {
		return []string{"existing"}, nil
	}
	t.Cleanup(func() { enumerateSessionsFn = previousList })
	previousNow := nowFn
	now := previousNow()
	nowFn = func() time.Time {
		now = now.Add(time.Minute)
		return now
	}
	t.Cleanup(func() { nowFn = previousNow })
	taskID, path := makeTodo(t, root, "disc-post-fail")
	testassert.Err(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "devin", "tmux", taskID) })), "start must fail when no new session appears")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(path)), "card must roll back to todo")
}

// jsonPath escapes a native path for embedding in a JSON string literal.
func jsonPath(p string) string {
	return strings.ReplaceAll(p, `\`, `\\`)
}
