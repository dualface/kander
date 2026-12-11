package launch

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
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
	if err != nil {
		t.Fatal(err)
	}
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
	if code != 1 || !strings.Contains(stderr, want) {
		t.Fatalf("release: exit %d\nstdout=%s\nstderr=%s\nwant %s", code, stdout, stderr, want)
	}
	if after := f.holderState(t); !reflect.DeepEqual(before, after) {
		t.Fatalf("the refused release changed the execution:\nbefore %+v\nafter  %+v", before, after)
	}
}

// release runs the declared-stop release of the self-claim on this host and checks its result.
func (f *unresumableFixture) release(t *testing.T) {
	t.Helper()
	probe := stubProbe(t, observedAs("unknown", false))
	if code, stdout, stderr := f.resume("--release", "--decision", selfClaimDecision); code != 0 {
		t.Fatalf("release: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	claim := claimOf(t, f.session, f.card.TaskID)
	if claim.Status != api.ClaimLost || claim.Observation == nil || claim.Observation.Status != "stopped" {
		t.Fatalf("claim after the release: %+v %+v", claim, claim.Observation)
	}
	if reason := claim.Observation.Reason; reason != config.Text("remote.self_claim_stop_declared") || strings.Contains(reason, f.session.Home) {
		t.Fatalf("observation reason %q", reason)
	}
	if _, found, err := f.session.Credential(f.card.TaskID); err != nil || found {
		t.Fatalf("the released credential is still found: %t %v", found, err)
	}
	if probe.calls.Load() != 0 {
		t.Fatalf("the declared stop ran %d probes", probe.calls.Load())
	}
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
	if err != nil {
		t.Fatal(err)
	}
	project := other.Project(f.session.Info.ID)
	grant, err := project.Claim(t.Context(), "", f.card.TaskID, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: f.session.PolicyRevision(),
		ClientID: "other-host", ExecutionID: "other-self-claim", Owner: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	return project, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
}

// useGroupMember replaces the fixture card with a todo card of a task group.
func (f *unresumableFixture) useGroupMember(t *testing.T, slug string) {
	t.Helper()
	task, err := f.session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Self-claimed group member", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: 20261204-self-claim-group", 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	if task, err = f.session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil); err != nil {
		t.Fatal(err)
	}
	if task, err = f.session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil); err != nil {
		t.Fatal(err)
	}
	if board.TaskGroupFrom(task.Text) == "" {
		t.Fatal("the member has no task group")
	}
	f.card = task
}

func TestSelfClaimReleaseDeclaresTheStop(t *testing.T) {
	f := newUnresumableFixture(t, "self-claim-release")
	credential := f.claim(t, nil)
	if record := f.record(t); record.Kind != board.ExecutionClaim || record.Session != "" || record.Window != "" {
		t.Fatalf("record: %+v", record)
	}
	if credential.AgentPID != 0 || credential.Window != "" || credential.Session != "" {
		t.Fatalf("credential: %+v", credential)
	}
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
	if code, stdout, stderr := f.resume("--agent", "claude", "--decision", selfClaimDecision, "--message", "Take over"); code != 0 {
		t.Fatalf("takeover: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if claim := claimOf(t, f.session, f.card.TaskID); claim.Generation != credential.Generation+1 || claim.Status != api.ClaimActive {
		t.Fatalf("claim after the takeover: %+v", claim)
	}
	if record := f.record(t); record.Kind != board.ExecutionTakeover {
		t.Fatalf("record after the takeover: %+v", record)
	}
}

// This exercises the existing takeover path, not the declared stop: another host released its own
// self-claim, and this host takes the card over.
func TestSelfClaimTakeoverAfterTheReleaseOnAnotherHost(t *testing.T) {
	skipOnWindows(t)
	f := newUnresumableFixture(t, "self-claim-takeover-other")
	project, proof := f.otherHostSelfClaim(t)
	state, err := project.ExecutionState(t.Context(), f.card.TaskID, proof)
	if err != nil {
		t.Fatal(err)
	}
	presence := api.AgentObservation{Status: "stopped", Reason: config.Text("remote.self_claim_stop_declared")}
	if _, err := project.Execution(t.Context(), client.NewKey(), f.card.TaskID, api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision,
		ObservationTicket: state.ObservationTicket, Presence: &presence, Decision: selfClaimDecision}, proof); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := f.resume("--agent", "claude", "--decision", selfClaimDecision, "--message", "Take over"); code != 0 {
		t.Fatalf("takeover: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	claim := claimOf(t, f.session, f.card.TaskID)
	if claim.Generation != proof.Generation+1 || claim.Status != api.ClaimActive || claim.ClientID != f.session.Client.ClientID() {
		t.Fatalf("claim after the takeover: %+v", claim)
	}
}

func TestSelfClaimReleaseKeepsTheProbeForLaunchedExecutions(t *testing.T) {
	needsStopped := config.Text("remote.restart_needs_stopped")
	t.Run("addressed", func(t *testing.T) {
		f := newUnresumableFixture(t, "self-claim-release-addressed")
		credential := f.claim(t, &api.StartInput{Session: "claude addressed", Window: "tmux:$1:@1:%1"})
		f.execution(t, credential, api.ExecutionConfirm)
		probe := stubProbe(t, observedAs("unknown", false))
		f.refusedRelease(t, needsStopped)
		if probe.calls.Load() != 1 {
			t.Fatalf("probes: %d", probe.calls.Load())
		}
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

func TestSelfClaimOfAGroupMemberKeepsTheProbe(t *testing.T) {
	f := newUnresumableFixture(t, "self-claim-group-fixture")
	f.useGroupMember(t, "self-claim-group-member")
	f.claim(t, nil)
	if record := f.record(t); record.Kind != board.ExecutionClaim {
		t.Fatalf("record: %+v", record)
	}
	stubProbe(t, observedAs("unknown", false))
	needsStopped := config.Text("remote.restart_needs_stopped")
	f.refusedRelease(t, needsStopped)
	before := f.holderState(t)
	code, stdout, stderr := f.resume("--agent", "codex", "--decision", selfClaimDecision, "--message", "Take over")
	newText := config.Text("remote.self_claim_release_first", f.card.TaskID, board.ExecutionClaim)
	if code != 1 || !strings.Contains(stderr, needsStopped) || strings.Contains(stderr, newText) {
		t.Fatalf("takeover: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if after := f.holderState(t); !reflect.DeepEqual(before, after) {
		t.Fatalf("the refused takeover changed the execution:\nbefore %+v\nafter  %+v", before, after)
	}
	want := config.Text("launch.execution_has_no_session", f.card.TaskID, board.ExecutionClaim)
	if strings.Contains(want, "--release") {
		t.Fatalf("the member refusal names a release: %s", want)
	}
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
				if err := remote.WriteCredential(f.session.Home, credential); err != nil {
					t.Fatal(err)
				}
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
				if !strings.Contains(want, next) {
					t.Fatalf("the refusal misses %q: %s", next, want)
				}
			}
			before := f.holderState(t)
			code, stdout, stderr := f.resume(tc.args...)
			if code != 1 || strings.TrimSpace(stderr) != "kander: "+want || strings.Contains(stderr, config.Text("remote.restart_needs_stopped")) {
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

func TestSelfClaimPlainResumeNamesTheRelease(t *testing.T) {
	f := newUnresumableFixture(t, "self-claim-plain-active")
	f.claim(t, nil)
	want := config.Text("launch.self_claim_has_no_session", f.card.TaskID, board.ExecutionClaim)
	task := f.card.TaskID
	for _, next := range []string{"failure-recovery.md", "kander decision record", "kander resume " + task + " --release --decision", "kander resume " + task + " --agent <agent> --decision"} {
		if !strings.Contains(want, next) {
			t.Fatalf("the refusal misses %q: %s", next, want)
		}
	}
	f.refusedResume(t, want)
}

func TestSelfClaimAfterTheReleaseNamesOnlyTheTakeover(t *testing.T) {
	f := newUnresumableFixture(t, "self-claim-after-release")
	f.claim(t, nil)
	f.release(t)
	task := f.card.TaskID
	want := config.Text("launch.self_claim_take_over", task, board.ExecutionClaim)
	if !strings.Contains(want, "kander resume "+task+" --agent <agent> --decision") || strings.Contains(want, "--release") {
		t.Fatalf("the takeover text: %s", want)
	}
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
				if err == nil || err.Error() != row.want {
					t.Fatalf("holder %t: got %v\nwant %s", holder, err, row.want)
				}
			}
		})
	}
}
