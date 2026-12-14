package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// P1: verificationIdentity and replayIdentity ignore delivery_stats on
// review-plan and review-extend-plan, still distinguish other fields, and
// produce identical bytes to the pre-change implementation when absent.
func TestMaterialIdentityExcludesDeliveryStats(t *testing.T) {
	base := strings.Repeat("a", 40)
	target := strings.Repeat("b", 40)

	// Exact bytes produced by pre-change materialIdentity (sorted JSON keys, no delivery_stats).
	const wantPlanNoStats = `{"batches":[{"base":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","batch_id":"b1","target_commit":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}],"plan_id":"p1"}`
	const wantExtendNoStats = `{"batch":{"base":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","batch_id":"b2","target_commit":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},"expected_revision":1,"plan_id":"p1"}`

	planNoStats := json.RawMessage(wantPlanNoStats)
	planStats1 := json.RawMessage(`{"plan_id":"p1","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":5,"markdown_files":1,"generated_files":0,"counted_files":4,"added_lines":10,"deleted_lines":2}}]}`)
	planStats2 := json.RawMessage(`{"plan_id":"p1","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":99,"markdown_files":0,"generated_files":0,"counted_files":99,"added_lines":500,"deleted_lines":100}}]}`)
	planOther := json.RawMessage(`{"plan_id":"p2","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `"}]}`)

	for _, fn := range []struct {
		name string
		call func(string, json.RawMessage) (json.RawMessage, error)
	}{
		{"verificationIdentity", verificationIdentity},
		{"replayIdentity", replayIdentity},
	} {
		gotNo, err := fn.call("review-plan", planNoStats)
		testassert.NoErr(t, err)
		testassert.Eq(t, string(gotNo), wantPlanNoStats, "%s(review-plan without stats) = %s, want %s", fn.name, gotNo, wantPlanNoStats)
		got1, err := fn.call("review-plan", planStats1)
		testassert.NoErr(t, err)
		got2, err := fn.call("review-plan", planStats2)
		testassert.NoErr(t, err)
		testassert.False(t, !bytes.Equal(got1, gotNo) || !bytes.Equal(got2, gotNo), "%s(review-plan) differed on delivery_stats:\nno=%s\n1=%s\n2=%s", fn.name, gotNo, got1, got2)
		gotOther, err := fn.call("review-plan", planOther)
		testassert.NoErr(t, err)
		testassert.False(t, bytes.Equal(gotOther, gotNo), "%s(review-plan) failed to distinguish plan_id", fn.name)
	}

	extNoStats := json.RawMessage(wantExtendNoStats)
	extStats1 := json.RawMessage(`{"plan_id":"p1","expected_revision":1,"batch":{"batch_id":"b2","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":3,"markdown_files":0,"generated_files":0,"counted_files":3,"added_lines":20,"deleted_lines":5}}}`)
	extStats2 := json.RawMessage(`{"plan_id":"p1","expected_revision":1,"batch":{"batch_id":"b2","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":7,"markdown_files":2,"generated_files":1,"counted_files":4,"added_lines":40,"deleted_lines":15}}}`)
	extOther := json.RawMessage(`{"plan_id":"p1","expected_revision":2,"batch":{"batch_id":"b2","base":"` + base + `","target_commit":"` + target + `"}}`)

	for _, fn := range []struct {
		name string
		call func(string, json.RawMessage) (json.RawMessage, error)
	}{
		{"verificationIdentity", verificationIdentity},
		{"replayIdentity", replayIdentity},
	} {
		gotNo, err := fn.call("review-extend-plan", extNoStats)
		testassert.NoErr(t, err)
		testassert.Eq(t, string(gotNo), wantExtendNoStats, "%s(review-extend-plan without stats) = %s, want %s", fn.name, gotNo, wantExtendNoStats)
		got1, err := fn.call("review-extend-plan", extStats1)
		testassert.NoErr(t, err)
		got2, err := fn.call("review-extend-plan", extStats2)
		testassert.NoErr(t, err)
		testassert.False(t, !bytes.Equal(got1, gotNo) || !bytes.Equal(got2, gotNo), "%s(review-extend-plan) differed on delivery_stats:\nno=%s\n1=%s\n2=%s", fn.name, gotNo, got1, got2)
		gotOther, err := fn.call("review-extend-plan", extOther)
		testassert.NoErr(t, err)
		testassert.False(t, bytes.Equal(gotOther, gotNo), "%s(review-extend-plan) failed to distinguish expected_revision", fn.name)
	}
}

// P2: Through ReviewAuthority (the actual decision entry point), rerunning
// review-plan or review-extend-plan with different or missing delivery_stats
// finds an already-published joint publication without issuing any POST or
// requiring re-confirmation, and freezePublicationMaterial keeps the first
// frozen payload (including when the first measurement failed and omitted
// delivery_stats).
func TestReviewAuthorityReusesPublishedAndFrozenMaterialAcrossDeliveryStats(t *testing.T) {
	base := strings.Repeat("a", 40)
	target := strings.Repeat("b", 40)
	tasks := []string{"20261208-task-a", "20261208-task-b"}

	planFirst := json.RawMessage(`{"cwd":"project:proj","plan_id":"p1","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":5,"markdown_files":1,"generated_files":0,"counted_files":4,"added_lines":10,"deleted_lines":2}}]}`)
	planSecond := json.RawMessage(`{"cwd":"project:proj","plan_id":"p1","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":9,"markdown_files":0,"generated_files":0,"counted_files":9,"added_lines":99,"deleted_lines":11}}]}`)
	planMissing := json.RawMessage(`{"cwd":"project:proj","plan_id":"p1","batches":[{"batch_id":"b1","base":"` + base + `","target_commit":"` + target + `"}]}`)

	extFirst := json.RawMessage(`{"plan_id":"p1","expected_revision":1,"batch":{"batch_id":"b2","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":3,"markdown_files":0,"generated_files":0,"counted_files":3,"added_lines":20,"deleted_lines":5}}}`)
	extSecond := json.RawMessage(`{"plan_id":"p1","expected_revision":1,"batch":{"batch_id":"b2","base":"` + base + `","target_commit":"` + target + `","delivery_stats":{"schema":1,"base":"` + base + `","target":"` + target + `","changed_files":8,"markdown_files":1,"generated_files":0,"counted_files":7,"added_lines":70,"deleted_lines":15}}}`)

	const planPubID = "pub-dstats-plan"
	const extPubID = "pub-dstats-ext"
	postCount := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		if r.Method == http.MethodPost {
			postCount++
			http.Error(w, "unexpected POST "+r.URL.Path, http.StatusInternalServerError)
			return
		}
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
		case "/api/v1/projects/proj/publications/" + planPubID:
			_ = json.NewEncoder(w).Encode(api.Publication{
				PublicationPrepare: api.PublicationPrepare{ID: planPubID, Operation: "review-plan", Payload: planFirst},
				Status:             "published",
			})
		case "/api/v1/projects/proj/publications/" + extPubID:
			_ = json.NewEncoder(w).Encode(api.Publication{
				PublicationPrepare: api.PublicationPrepare{ID: extPubID, Operation: "review-extend-plan", Payload: extFirst},
				Status:             "published",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	c, err := client.New(ts.URL, "c-test")
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(c.Version(t.Context())))
	s := &Session{
		Home:      t.TempDir(),
		ServerURL: ts.URL,
		Info:      api.Project{ID: "proj"},
		Client:    c,
		Project:   c.Project("proj"),
	}
	testassert.

		// Record published joint publications for both operations (keyed by operation,
		// matching ReviewAuthority's replay key).
		NoErr(t, testassert.ErrOf(s.publicationHistory("review-plan", "review-plan", planFirst, planPubID)))
	testassert.NoErr(t, testassert.ErrOf(s.publicationHistory("review-extend-plan", "review-extend-plan", extFirst, extPubID)))

	// Call ReviewAuthority (not the read-only helper) with different/missing stats.
	for _, tc := range []struct {
		name    string
		op      string
		payload json.RawMessage
		wantID  string
		wantRaw json.RawMessage
	}{
		{"review-plan different stats", "review-plan", planSecond, planPubID, planFirst},
		{"review-plan missing stats", "review-plan", planMissing, planPubID, planFirst},
		{"review-extend-plan different stats", "review-extend-plan", extSecond, extPubID, extFirst},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proof, err := s.ReviewAuthority(t.Context(), tc.op, tc.payload, tasks)
			testassert.NoErr(t, err, "ReviewAuthority(%s): %v", tc.name, err)
			testassert.False(t, proof == nil || proof.PublicationID != tc.wantID, "proof = %+v, want publication %s", proof, tc.wantID)
			testassert.True(t, bytes.Equal(proof.PublicationPayload, tc.wantRaw), "payload = %s, want original %s", proof.PublicationPayload, tc.wantRaw)
		})
	}
	testassert.Eq(t, postCount, 0, "ReviewAuthority issued")

	// Pending publication material freeze: first frozen payload wins, both when
	// first run had delivery_stats and when first run failed measurement (no stats).
	members := []api.PublicationMember{
		{TaskID: tasks[0], Revision: 1, Generation: 1},
		{TaskID: tasks[1], Revision: 1, Generation: 1},
	}
	t.Run("freeze keeps first measured payload", func(t *testing.T) {
		fs := &Session{Home: t.TempDir(), ServerURL: ts.URL, Info: api.Project{ID: "proj"}}
		frozen1, err := fs.freezePublicationMaterial("review-plan", planFirst, members)
		testassert.NoErr(t, err)
		frozen2, err := fs.freezePublicationMaterial("review-plan", planSecond, members)
		testassert.NoErr(t, err)
		testassert.False(t, !bytes.Equal(frozen1, planFirst) || !bytes.Equal(frozen2, planFirst), "frozen payloads = %s / %s, want %s", frozen1, frozen2, planFirst)
	})
	t.Run("freeze keeps first unmeasured payload when measurement failed", func(t *testing.T) {
		fs := &Session{Home: t.TempDir(), ServerURL: ts.URL, Info: api.Project{ID: "proj"}}
		frozen1, err := fs.freezePublicationMaterial("review-plan", planMissing, members)
		testassert.NoErr(t, err)
		frozen2, err := fs.freezePublicationMaterial("review-plan", planSecond, members)
		testassert.NoErr(t, err)
		testassert.False(t, !bytes.Equal(frozen1, planMissing) || !bytes.Equal(frozen2, planMissing), "frozen payloads = %s / %s, want %s", frozen1, frozen2, planMissing)
	})
}

// A commit made between the judgement and the removal keeps the worktree and
// the branch: only the judged tip may be removed.
func TestRemoveWorktreeKeepsACommitMadeAfterTheJudgement(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.projectWorktree(f.mainOf(), gcTask, 1)
	report := &GCProject{}
	r := &gcRun{s: f.s, opts: GCOptions{Mainline: "v2"}, root: f.root, report: report, unsure: map[string]bool{}}
	judged := gcWorktree{id: gcTask + "/g1", task: gcTask, intent: w, anchor: f.mainOf(), main: f.mainOf()}
	repos := map[string]*gcRepository{}
	reason, _, deferred, repo := r.judgeWorktree(t.Context(), &judged, repos, map[string][]string{})
	testassert.False(t, reason != "" || deferred, "judgement: %q %v", reason, deferred)
	commit := f.commit(w, "late\n")
	testassert.False(t, r.removeWorktree(t.Context(), judged, repo, repos), "the worktree was removed")
	want := config.Text("gc.client_tip_changed", f.base, commit)
	testassert.Eq(t, keptReason(report.Worktrees, judged.id), want, "kept")
	_, err := os.Stat(w.Path)
	testassert.False(t, err != nil || !f.branchExists(w.Branch), "the worktree or the branch is gone: %v", err)
}

// A task worktree without an intent keeps the evidence refs of its terminated
// card, in the plan and in the run.
func TestGCKeepsTerminatedEvidenceOfAnUnrecordedWorktree(t *testing.T) {
	f := newGCFixture(t)
	ref := f.terminatedEvidence("archived")
	f.projectWorktree(f.mainOf(), gcTask, 1)
	testassert.NoErr(t, os.RemoveAll(filepath.Join(f.root, "worktree-intents")))
	for _, dryRun := range []bool{true, false} {
		opts := f.options(dryRun)
		opts.ScanCheckout = f.checkout
		result := f.s.CollectGarbage(t.Context(), opts)
		testassert.False(t, result.EvidenceRefs.Count != 0 || !f.remoteHas(ref) || keptReason(result.Worktrees, gcTask+"/g1") == "", "dry run %v: %+v", dryRun, result)
	}
}

func TestReclaimsAfterMove(t *testing.T) {
	cases := []struct {
		state, dispatch string
		replayed        bool
		want            bool
	}{
		{"done", "", false, true},
		{"done", "dispatch-1", false, false},
		{"done", "", true, false},
		{"review", "", false, false},
		{"archived", "", false, false},
	}
	for _, c := range cases {
		testassert.CheckEq(t, reclaimsAfterMove(c.state, c.dispatch, c.replayed), c.want)
	}
}

// reclaimNotices runs the notices of a completion with a fake reclaim in a
// checkout of the card's repository, and returns what went to stderr and the
// options of the call.
func reclaimNotices(t *testing.T, report TaskWorktreeReport) (string, []TaskWorktreeOptions) {
	t.Helper()
	f := newGCFixture(t)
	f.card(gcTask, "done")
	f.worktree(gcTask, 1)
	t.Chdir(f.repo)
	var calls []TaskWorktreeOptions
	previous, previousStderr := reclaimTaskWorktrees, stderr
	t.Cleanup(func() { reclaimTaskWorktrees, stderr = previous, previousStderr })
	var out bytes.Buffer
	stderr = &out
	reclaimTaskWorktrees = func(_ *Session, _ context.Context, task string, opts TaskWorktreeOptions) TaskWorktreeReport {
		testassert.Eq(t, task, gcTask, "task")
		calls = append(calls, opts)
		return report
	}
	cfg := config.DefaultConfig()
	reclaimAfterDone(t.Context(), f.s, cfg, api.Task{TaskID: gcTask, State: "done"})
	return out.String(), calls
}

func TestReclaimAfterDoneMergesTheEntriesThatWaitForTheExecutor(t *testing.T) {
	out, calls := reclaimNotices(t, TaskWorktreeReport{Kept: []GCEntry{
		{ID: "t/g1", Reason: "inside", Wait: WorktreeWaitInside},
		{ID: "t/g2", Reason: "running", Wait: WorktreeWaitExecutor},
		{ID: "t/g3", Reason: "dirty"},
	}, Errors: []string{"boom"}})
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	testassert.False(t, len(calls) != 1 || calls[0].Checkout != cwd || calls[0].Mainline != config.MainlineBranch(config.DefaultConfig()), "calls: %+v", calls)
	want := []string{
		config.Text("remote.worktree_kept", "t/g3", "dirty"),
		config.Text("remote.worktree_reclaim_pending", "t/g1, t/g2"),
		config.Text("remote.worktree_reclaim_failed", gcTask, "boom"),
	}
	if got := strings.Split(strings.TrimSpace(out), "\n"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("notices:\n%s\nwant:\n%s", out, strings.Join(want, "\n"))
	}
}

type moveOrderFixture struct {
	f         *gcFixture
	worktree  ExecutionWorktree
	serverURL string
	movedTask api.Task
}

func newMoveOrderFixture(t *testing.T, moved api.Task) *moveOrderFixture {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv(EnvExecutionID, "")
	f := newGCFixture(t)
	w := f.worktree(gcTask, 1)
	mf := &moveOrderFixture{f: f, worktree: w, movedTask: moved}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(rw).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(rw).Encode(api.Project{ID: f.s.Info.ID, Name: f.s.Info.Name, Remote: f.bare})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/tasks/"+gcTask):
			_ = json.NewEncoder(rw).Encode(api.Task{TaskID: gcTask, State: "review", Revision: 1, Text: "# Card\n"})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/tasks/"+gcTask+"/integration"):
			_ = json.NewEncoder(rw).Encode(api.Integration{Phase: "not-applicable"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/tasks/"+gcTask+"/move"):
			_ = json.NewEncoder(rw).Encode(mf.movedTask)
		default:
			http.NotFound(rw, r)
		}
	}))
	t.Cleanup(srv.Close)
	mf.serverURL = srv.URL

	// Point f.s and the client home at the httptest server so recordedWorktree,
	// TaskCheckout, and ForgetReleasedCredential all use the same namespace.
	f.s.ServerURL = srv.URL
	root, err := f.s.LocalDataRoot()
	testassert.NoErr(t, err)
	f.root = root
	data := testkit.MarshalJSON(t, w)
	f.write(filepath.Join(f.root, "worktree-intents", gcTask), "g1.json", string(data))
	f.write(f.s.Home, "client-id", f.s.Client.ClientID()+"\n")
	cred := Credential{
		ServerURL:   srv.URL,
		ClientID:    f.s.Client.ClientID(),
		ProjectID:   f.s.Info.ID,
		TaskID:      gcTask,
		ExecutionID: w.ExecutionID,
		Generation:  1,
		Token:       strings.Repeat("a", 64),
		Worktree:    w.Path,
	}
	testassert.NoErr(t, f.s.SaveCredential(cred))

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvClientHome, f.s.Home)
	t.Setenv(config.EnvConfig, cfgPath)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Server.URL = srv.URL
	cfg.Project.Name = f.s.Info.Name
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	t.Chdir(f.repo)
	return mf
}

func TestRunMoveReclaimsWorktreeBeforeCleaningEvidence(t *testing.T) {
	cases := []struct {
		name              string
		args              []string
		moved             api.Task
		reclaimReport     TaskWorktreeReport
		evidenceReport    EvidenceCleanupReport
		wantEvents        []string
		wantRecordedMatch bool
		wantExit          int
		wantNotices       []string
	}{
		{
			name: "non-replayed done reclaims before cleaning evidence",
			args: []string{"--json", gcTask, "done", "--result", "completed"},
			moved: api.Task{
				TaskID: gcTask, State: "done", Revision: 2, Text: "# Card\n",
				Claim: &api.ClaimView{ClientID: "c-gc-host", ExecutionID: "x-gc-1", Generation: 1, Status: api.ClaimReleased},
			},
			reclaimReport:     TaskWorktreeReport{Kept: []GCEntry{{ID: gcTask + "/g1", Reason: "dirty"}}},
			evidenceReport:    EvidenceCleanupReport{Err: errors.New("refused")},
			wantEvents:        []string{"reclaim", "evidence"},
			wantRecordedMatch: true,
			wantExit:          0,
			wantNotices:       []string{"worktree_kept", "evidence_cleanup"},
		},
		{
			name: "replayed done skips reclaim and still cleans evidence",
			args: []string{"--json", gcTask, "done", "--result", "completed"},
			moved: api.Task{
				TaskID: gcTask, State: "done", Revision: 2, Text: "# Card\n",
				MoveReceipt: &api.MoveReceipt{Replayed: true},
			},
			wantEvents:        []string{"evidence"},
			wantRecordedMatch: true,
			wantExit:          0,
		},
		{
			name: "dispatch-bound done skips reclaim and cleans evidence before dispatch receipt check",
			args: []string{"--json", gcTask, "done", "--result", "completed", "--dispatch-id", "d-1", "--execution-epoch", "1"},
			moved: api.Task{
				TaskID: gcTask, State: "done", Revision: 2, Text: "# Card\n",
				// Missing MoveReceipt.Dispatch triggers the early failure after cleanup.
			},
			wantEvents:        []string{"evidence"},
			wantRecordedMatch: true,
			wantExit:          1,
		},
		{
			name: "dispatch-bound done with valid receipt skips reclaim and cleans evidence",
			args: []string{"--json", gcTask, "done", "--result", "completed", "--dispatch-id", "d-1", "--execution-epoch", "1"},
			moved: api.Task{
				TaskID: gcTask, State: "done", Revision: 2, Text: "# Card\n",
				MoveReceipt: &api.MoveReceipt{Dispatch: &board.Dispatch{Authorization: board.ExecutionAuthorization{DispatchID: "d-1", Epoch: 1}}},
			},
			wantEvents:        []string{"evidence"},
			wantRecordedMatch: true,
			wantExit:          0,
		},
		{
			name:       "move to review runs neither reclaim nor evidence cleanup",
			args:       []string{"--json", gcTask, "review"},
			moved:      api.Task{TaskID: gcTask, State: "review", Revision: 2, Text: "# Card\n"},
			wantEvents: nil,
			wantExit:   0,
		},
		{
			name:       "move to archived runs neither reclaim nor evidence cleanup",
			args:       []string{"--json", gcTask, "archived", "--result", "cancelled", "--reason", "stop", "--decision", "user: stop"},
			moved:      api.Task{TaskID: gcTask, State: "archived", Revision: 2, Text: "# Card\n"},
			wantEvents: nil,
			wantExit:   0,
		},
		{
			name:       "move to trash runs neither reclaim nor evidence cleanup",
			args:       []string{"--json", gcTask, "trash", "--result", "trashed", "--reason", "drop", "--decision", "user: drop"},
			moved:      api.Task{TaskID: gcTask, State: "trash", Revision: 2, Text: "# Card\n"},
			wantEvents: nil,
			wantExit:   0,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mf := newMoveOrderFixture(t, c.moved)
			var events []string
			var gotRecorded string
			var credForgottenBeforeReclaim bool

			prevReclaim, prevClean := reclaimTaskWorktrees, cleanTaskEvidence
			t.Cleanup(func() { reclaimTaskWorktrees, cleanTaskEvidence = prevReclaim, prevClean })
			reclaimTaskWorktrees = func(s *Session, _ context.Context, task string, _ TaskWorktreeOptions) TaskWorktreeReport {
				testassert.CheckEq(t, task, gcTask, "reclaim task")
				_, held, err := s.credentialFor(gcTask, mf.worktree.ExecutionID)
				testassert.CheckNoErr(t, err, "credentialFor")
				credForgottenBeforeReclaim = !held
				events = append(events, "reclaim")
				return c.reclaimReport
			}
			cleanTaskEvidence = func(_ *Session, _ context.Context, task, recorded string) EvidenceCleanupReport {
				testassert.CheckEq(t, task, gcTask, "clean task")
				gotRecorded = recorded
				events = append(events, "evidence")
				return c.evidenceReport
			}

			code, out, errOut := commandtest.Capture(func() int {
				return commandtest.Run(NewMoveCommand(), c.args...)
			})
			testassert.Eq(t, code, c.wantExit, "exit %d, want %d\nstdout=%s\nstderr=%s", code, c.wantExit, out, errOut)
			testassert.True(t, slices.Equal(events, c.wantEvents), "events %v, want %v", events, c.wantEvents)
			testassert.False(t, slices.Contains(c.wantEvents, "reclaim") && !credForgottenBeforeReclaim, "released credential was still held when reclaimTaskWorktrees ran")
			testassert.False(t, c.wantRecordedMatch && gotRecorded != mf.worktree.Path, "recorded %q, want %q", gotRecorded, mf.worktree.Path)
			if len(c.wantNotices) > 0 {
				payload := testkit.UnmarshalJSON[struct {
					Notices []struct {
						Code string `json:"code"`
					} `json:"notices"`
				}](t, []byte(out))
				var gotCodes []string
				for _, n := range payload.Notices {
					if n.Code == "worktree_kept" || n.Code == "worktree_reclaim_pending" || n.Code == "evidence_cleanup" {
						gotCodes = append(gotCodes, n.Code)
					}
				}
				testassert.True(t, slices.Equal(gotCodes, c.wantNotices), "notice codes %v, want %v (json=%s)", gotCodes, c.wantNotices, out)
			}
		})
	}
}

func refusalText(err error) string {
	var failure *api.Error
	if !errors.As(err, &failure) {
		return ""
	}
	return failure.Message
}

func TestReclaimRefusalNamesTheCurrentHolder(t *testing.T) {
	now := time.Now()
	live := &api.ClaimView{ExecutionID: "same", Status: api.ClaimActive, ExpiresAt: now.Add(time.Minute)}
	for name, holder := range map[string]*api.ClaimView{
		"active": live,
		"lapsed": {ExecutionID: "same", Status: api.ClaimLapsed, ExpiresAt: now.Add(-time.Second)},
	} {
		err := reclaimRefusal(holder, "same")
		testassert.False(t, !api.IsCode(err, api.CodeLeaseInvalid) || refusalText(err) != config.Text("remote.execution_already_holder"), "current holder, %s: %v", name, err)
	}
	testassert.NotEq(t, config.Text("remote.execution_already_holder"), config.Text("remote.execution_cannot_reclaim"), "the holder message repeats the expired-claim message")
	for name, claim := range map[string]*api.ClaimView{
		"unexpired but lost": {ExecutionID: "same", Status: api.ClaimLost, ExpiresAt: now.Add(time.Minute)},
		"released":           {ExecutionID: "same", Status: api.ClaimReleased, ExpiresAt: now.Add(time.Minute)},
	} {
		err := reclaimRefusal(claim, "same")
		testassert.False(t, !api.IsCode(err, api.CodeLeaseInvalid) || refusalText(err) != config.Text("remote.execution_cannot_reclaim"), "%s: %v", name, err)
	}
	testassert.NoErr(t, reclaimRefusal(live, "another"), "another execution may take over")
	testassert.NoErr(t, reclaimRefusal(nil, "same"), "no claim")
}

func TestClientIDPersists(t *testing.T) {
	home := t.TempDir() + "/client"
	first, err := ClientID(home)
	testassert.False(t, err != nil || !api.ValidIdentity(first), "client id: %q %v", first, err)
	second, err := ClientID(home)
	testassert.False(t, err != nil || second != first, "client id must persist: %q != %q (%v)", second, first, err)
}

// A process bound to one execution never receives a later execution's
// credential, even after this host took the task over again.
func TestCredentialIsBoundToTheExecution(t *testing.T) {
	s := &Session{Home: t.TempDir(), Info: api.Project{ID: "p-1"}}
	old := Credential{ProjectID: "p-1", TaskID: "20261104-demo-task", ExecutionID: "x-old", Generation: 1, Token: "t1"}
	next := Credential{ProjectID: "p-1", TaskID: "20261104-demo-task", ExecutionID: "x-new", Generation: 2, Token: "t2"}
	for _, c := range []Credential{old, next} {
		testassert.NoErr(t, s.SaveCredential(c))
	}
	t.Setenv(EnvExecutionID, "x-old")
	got, found, err := s.Credential(old.TaskID)
	testassert.False(t, err != nil || !found || got.Generation != 1 || got.Token != "t1", "the old execution must get its own credential: %+v %v %v", got, found, err)
	t.Setenv(EnvExecutionID, "x-unknown")
	if _, found, _ := s.Credential(old.TaskID); found {
		t.Fatal("an unknown execution gets no credential")
	}
	t.Setenv(EnvExecutionID, "")
	if got, _, _ := s.Credential(old.TaskID); got.Generation != 2 {
		t.Fatalf("an interactive process uses the latest claim: %+v", got)
	}
	testassert.NoErr(t, RemoveCredential(s.Home, next))
	if _, found, _ := s.Credential(old.TaskID); found {
		t.Fatal("removing the latest credential clears the interactive pointer")
	}
	all, err := Credentials(s.Home)
	testassert.False(t, err != nil || len(all) != 1 || all[0].ExecutionID != "x-old", "listing: %+v %v", all, err)
}

// Project IDs derive from project names, so two servers can serve projects
// with one ID. Their claims on one task must not share host-private records.
func TestCredentialsOfOneProjectIDOnTwoServersStayApart(t *testing.T) {
	home := t.TempDir()
	id := api.ProjectID("golf")
	task := "20261114-demo-task"
	var sessions []*Session
	for i, server := range []string{"http://a.invalid:7878", "http://b.invalid:7878"} {
		s := &Session{Home: home, ServerURL: server, Info: api.Project{ID: id}}
		c := Credential{ServerURL: server, ProjectID: id, TaskID: task, ExecutionID: []string{"x-a", "x-b"}[i], Generation: 1, Token: server}
		testassert.NoErr(t, s.SaveCredential(c), "claim on %s", server)
		testassert.NoErr(t, SaveExecutionContext(home, ExecutionContext{ServerURL: server, ClientID: "c-1", ProjectID: id, ExecutionID: c.ExecutionID}), "context on %s", server)
		sessions = append(sessions, s)
	}
	for i, s := range sessions {
		got, found, err := s.Credential(task)
		testassert.False(t, err != nil || !found || got.ExecutionID != []string{"x-a", "x-b"}[i] || got.ServerURL != s.ServerURL, "%s reads %+v %v %v", s.ServerURL, got, found, err)
	}
	first, _, err := sessions[0].Credential(task)
	testassert.NoErr(t, err)
	testassert.NoErr(t, RemoveCredential(home, first))
	if got, found, err := sessions[1].Credential(task); err != nil || !found || got.ExecutionID != "x-b" {
		t.Fatalf("releasing the claim of one server touched the other: %+v %v %v", got, found, err)
	}
}

func bindingGit(t *testing.T, args ...string) {
	t.Helper()
	out, err := exec.Command("git", args...).CombinedOutput()
	testassert.False(t, err != nil, "git %v: %v\n%s", args, err, out)
}

func TestLocalRepositoryBindingPaths(t *testing.T) {
	repo := initRulesRepository(t)
	configPath := filepath.Join(repo, ".git", "config")
	before := readFile(t, configPath)
	home := filepath.Join(t.TempDir(), "client")
	resolve := func(dir string, readOnly bool) RepositoryBinding {
		t.Helper()
		binding, err := ResolveRepositoryBinding(t.Context(), home, dir, readOnly)
		testassert.NoErr(t, err)
		return binding
	}
	first := resolve(repo, true)
	testassert.Eq(t, first.Local, "", "read-only lookup invented identity")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(home))), "read-only lookup created home")
	first = resolve(repo, false)
	testassert.False(t, !api.IsLocalRemote(first.Local) || first.Origin == "", "binding: %+v", first)
	linked := filepath.Join(t.TempDir(), "linked")
	bindingGit(t, "-C", repo, "worktree", "add", "-q", "-b", "linked", linked)
	sub := filepath.Join(linked, "sub")
	testassert.NoErr(t, os.Mkdir(sub, 0o755))
	for _, dir := range []string{repo, linked, sub} {
		got := resolve(dir, true)
		testassert.False(t, got != first, "%s: %+v, want %+v", dir, got, first)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Logf("symlink unavailable: %v", err)
	} else if got := resolve(link, true); got != first {
		t.Fatalf("symlink: %+v", got)
	}
	clone := filepath.Join(t.TempDir(), "copy")
	bindingGit(t, "clone", "-q", "--no-hardlinks", repo, clone)
	if got := resolve(clone, true); got.Local == first.Local || got.Local == "" {
		t.Fatalf("copy: %+v", got)
	}
	bare := filepath.Join(t.TempDir(), "bare.git")
	bindingGit(t, "init", "-q", "--bare", bare)
	for _, dir := range []string{bare, t.TempDir()} {
		got := resolve(dir, false)
		testassert.False(t, got.Local != "", "non-checkout %s: %+v", dir, got)
	}
	testassert.Eq(t, readFile(t, configPath), before, "binding resolution edited .git/config")
	bindingGit(t, "-C", repo, "remote", "remove", "origin")
	afterRemove := readFile(t, configPath)
	if got := resolve(repo, false); got.Local != first.Local || got.Origin != "" {
		t.Fatalf("origin removed: %+v", got)
	}
	testassert.Eq(t, readFile(t, configPath), afterRemove, "no-origin resolution edited .git/config")
}

func TestLocalRepositoryPathCase(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		upper := repositoryPathDigest("/Repo/APP/.git", goos)
		lower := repositoryPathDigest("/repo/app/.git", goos)
		testassert.Eq(t, (upper == lower), (goos != "linux"))
	}
}

func TestLocalRepositoryOriginValidation(t *testing.T) {
	repo := initRulesRepository(t)
	for _, origin := range []string{"https://user:secret@example.invalid/repo", "https://example.invalid/repo?token=secret"} {
		bindingGit(t, "-C", repo, "remote", "set-url", "origin", origin)
		testassert.Err(t, testassert.ErrOf(ResolveRepositoryBinding(t.Context(), filepath.Join(t.TempDir(), "client"), repo, false)), "unsafe origin accepted")
	}
	bindingGit(t, "-C", repo, "remote", "set-url", "origin", "https://example.invalid/repo")
	bindingGit(t, "-C", repo, "remote", "set-url", "--add", "origin", "https://example.invalid/other")
	testassert.ErrContains(t, testassert.ErrOf(ResolveRepositoryBinding(t.Context(), filepath.Join(t.TempDir(), "client"), repo, false)), "origin", "multiple origins")
}

func TestRepositoryBindingUnsafeOrigin(t *testing.T) {
	for _, origin := range []string{
		"https://kander-secret-user:kander-secret-token@example.invalid/x.git",
		"https://kander-secret-token@example.invalid/x.git",
		"http://kander-secret-user@example.invalid/x.git",
		"git://kander-secret-user@example.invalid/x.git",
		"file://kander-secret-user@example.invalid/x.git",
		"ssh://kander-secret-user:kander-secret-token@example.invalid/x.git",
		"https://example.invalid/x.git?token=kander-secret-token",
		"https://example.invalid/x.git#kander-secret-token",
		"multiple", "insteadOf",
	} {
		t.Run(origin, func(t *testing.T) {
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "absent"))
			t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
			repo := initRulesRepository(t)
			home := filepath.Join(t.TempDir(), "client")
			setOrigin := func(dir string) {
				t.Helper()
				value := origin
				if origin == "multiple" || origin == "insteadOf" {
					value = "https://example.invalid/x.git"
				}
				bindingGit(t, "-C", dir, "config", "--replace-all", "remote.origin.url", value)
				if origin == "multiple" {
					bindingGit(t, "-C", dir, "config", "--add", "remote.origin.url", "https://example.invalid/y.git")
				}
				if origin == "insteadOf" {
					bindingGit(t, "-C", dir, "config", "url.https://kander-secret-user:kander-secret-token@example.invalid/.insteadOf", "https://example.invalid/")
				}
			}
			checkError := func(err error) {
				t.Helper()
				testassert.ErrIs(t, fmt.Errorf("wrapped: %w", err), ErrUnsafeOrigin, "unsafe origin")
				for _, secret := range []string{"kander-secret-user", "kander-secret-token", "example.invalid"} {
					testassert.NotContains(t, err.Error(), secret, "error leaks")
				}
			}
			setOrigin(repo)
			value, err := ResolveGitRemote(t.Context(), repo)
			checkError(err)
			testassert.Eq(t, value, "", "unsafe URL returned")
			missing := filepath.Join(t.TempDir(), "missing")
			binding, err := ResolveRepositoryBinding(t.Context(), missing, repo, true)
			checkError(err)
			testassert.Eq(t, binding, (RepositoryBinding{}), "read-only missing identity")
			testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(missing))), "created missing home")
			binding, err = ResolveRepositoryBinding(t.Context(), home, repo, false)
			checkError(err)
			testassert.False(t, binding.Origin != "" || !api.IsLocalRemote(binding.Local), "binding: %+v", binding)
			readOnly, err := ResolveRepositoryBinding(t.Context(), home, repo, true)
			checkError(err)
			testassert.Eq(t, readOnly, binding, "read-only")
			bindingGit(t, "-C", repo, "remote", "remove", "origin")
			without, err := ResolveRepositoryBinding(t.Context(), home, repo, false)
			testassert.False(t, err != nil || without != binding, "without origin %+v != %+v: %v", without, binding, err)
			bare := t.TempDir()
			bindingGit(t, "init", "--bare", "-q", bare)
			setOrigin(bare)
			binding, err = ResolveRepositoryBinding(t.Context(), home, bare, false)
			checkError(err)
			testassert.Eq(t, binding, (RepositoryBinding{}), "bare binding")
		})
	}
}

func TestRepositoryBindingSSHOrigin(t *testing.T) {
	repo := initRulesRepository(t)
	for _, origin := range []string{"ssh://git@example.invalid/x.git", "git@example.invalid:x.git"} {
		bindingGit(t, "-C", repo, "remote", "set-url", "origin", origin)
		binding, err := ResolveRepositoryBinding(t.Context(), filepath.Join(t.TempDir(), "client"), repo, false)
		testassert.False(t, err != nil || binding.Origin != origin, "binding %+v: %v", binding, err)
	}
}

func TestUnsafeOriginErrorUsesCurrentLanguage(t *testing.T) {
	langtest.Preserve(t)
	old := config.CLILanguage()
	t.Cleanup(func() { config.ApplyLanguageArgument([]string{"--lang", old}) })
	for _, lang := range []string{"en", "cn", "ja"} {
		config.ApplyLanguageArgument([]string{"--lang", lang})
		testassert.Eq(t, ErrUnsafeOrigin.Error(), config.Text("remote.git_unsafe_origin"), "stale error language")
		err := unsafeUnboundOriginError{}
		testassert.False(t, !errors.Is(err, ErrUnsafeOrigin) || err.Error() != config.Text("remote.git_unsafe_origin_unbound") || !strings.Contains(err.Error(), "kander init --local"), "unbound error: %v", err)
	}
}
