package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestScheduledGrantHelper(t *testing.T) {
	file := os.Getenv("SCHEDULE_GRANT")
	if file == "" {
		return
	}
	data, err := os.ReadFile(file)
	testassert.NoErr(t, err)
	var p StartPlan
	testassert.NoErr(t, json.Unmarshal(data, &p))
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	dir, err := os.Getwd()
	testassert.NoErr(t, err)
	s, err := remote.OpenWith(t.Context(), cfg, dir, remote.OpenOptions{SkipWorkerStart: true})
	testassert.NoErr(t, err)
	_, err = p.authorize(t.Context(), s, p.Digest, "operator", "user", "confirmed")
	testassert.NoErr(t, err)
}

func TestScheduledTailHelper(t *testing.T) {
	id := os.Getenv("KANDER_TASK_ID")
	if os.Getenv("SCHEDULE_TEST") == "" || id == "" || os.Getenv("KANDER_HANDOFF_TAIL") != id && !strings.HasSuffix(id, "-mid-task") {
		return
	}
	t.Setenv("KANDER_EXECUTION_ID", os.Getenv("FIXTURE_EXECUTION"))
	ctx := t.Context()
	dir, err := os.Getwd()
	testassert.NoErr(t, err)
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	s, err := remote.OpenWith(ctx, cfg, dir, remote.OpenOptions{SkipWorkerStart: true})
	testassert.NoErr(t, err)
	if strings.HasSuffix(id, "-mid-task") {
		cred, ok, err := s.Credential(id)
		testassert.NoErr(t, err)
		testassert.True(t, ok && cred.ExecutionID == os.Getenv("KANDER_EXECUTION_ID"))
		_, err = s.Client.Project(s.Info.ID).RecordResiduals(ctx, "", id, api.ResidualRecord{Items: []api.ResidualInput{{Category: "environment", Text: "follow-up " + id}}}, cred.Claim())
		testassert.NoErr(t, err)
		return
	}
	v, err := s.Project.TaskHandoff(ctx, id)
	testassert.NoErr(t, err)
	h := v.Review
	testassert.True(t, h != nil && len(h.Cards) == 3)
	testassert.True(t, h.ReportLanguage == "ko" || h.ReportLanguage == "de")
	tip := lifecycleGit(t, dir, "rev-parse", "HEAD")
	cred, ok, err := s.Credential(id)
	testassert.NoErr(t, err)
	testassert.True(t, ok && cred.ExecutionID == os.Getenv("KANDER_EXECUTION_ID") && tip == cred.BaseCommit)
	own := cred.Claim()
	shown, err := s.Project.Show(ctx, id)
	testassert.NoErr(t, err)
	results := board.HandoffResults{Commit: tip}
	for _, card := range h.Cards {
		a := board.HandoffAssessment{TaskID: card.TaskID, Digest: card.Digest, Verification: "All stages tested", Risks: "No issues"}
		for range strings.Count(card.Contract[board.SectionAcceptanceCriteria], "- [ ]") {
			a.Criteria = append(a.Criteria, board.HandoffCriterion{Passed: true, Evidence: "verified"})
		}
		results.Cards = append(results.Cards, a)
	}
	raw, err := json.Marshal(results)
	testassert.NoErr(t, err)
	shown, err = s.Project.PutDocument(ctx, "", id, api.Document{Path: board.HandoffResultsPath(tip), Text: string(raw), ExpectedRevision: shown.Revision}, own)
	testassert.NoErr(t, err)
	body := strings.ReplaceAll(shown.Text, "- [ ]", "- [x]")
	summary := "모든 단계 완료"
	if strings.Contains(id, "-same-") {
		summary = "Alle Schritte abgeschlossen"
	}
	body = strings.Replace(body, "## SUMMARY\n", "## SUMMARY\n\n"+summary+"\n", 1)
	_, err = s.Project.PutDocument(ctx, "", id, api.Document{Path: "spec.md", Text: body, ExpectedRevision: shown.Revision}, own)
	testassert.NoErr(t, err)
	_, err = s.Client.Project(s.Info.ID).RecordResiduals(ctx, "", id, api.ResidualRecord{None: true}, own)
	testassert.NoErr(t, err)
	plan := board.ReviewPlan{Schema: 1, PlanID: "plan-" + id, Sealed: true, Author: "claude", Basis: "cumulative fixture", CWD: "project:" + s.Info.ID, ReportLanguage: "en", TaskIDs: []string{id}, PolicyRevision: s.PolicyRevision(), Batches: []board.ReviewPlanBatch{{BatchID: "batch-" + id, TaskIDs: []string{id}, Base: h.Base, TargetCommit: tip, Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}}}}
	_, err = s.Project.ReviewPlan(ctx, "", plan, own)
	testassert.NoErr(t, err)
	data, err := s.Project.ReviewBatchView(ctx, "batch-"+id)
	testassert.NoErr(t, err)
	var view board.ReviewBatchView
	testassert.NoErr(t, json.Unmarshal(data, &view))
	request := board.ReviewCloseRequest{BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "claude", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, request)
	testassert.NoErr(t, err)
	evidence := board.ReviewGitEvidence{CWD: plan.CWD, Head: tip, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
	if board.ReviewNoDelivery(plan.Batches[0]) {
		evidence.NoDelivery = true
		evidence.ObservedHead = tip
	}
	_, err = s.Project.ReviewClose(ctx, "", map[string]any{"request": request, "evidence": evidence}, own)
	testassert.NoErr(t, err)
}

func TestScheduledAutomaticFinish(t *testing.T) {
	var interrupt atomic.Pointer[string]
	var retainedFinish atomic.Bool
	f, bin, _, _ := newScheduledFixture(t, func(bin string, _ http.Handler, w http.ResponseWriter, r *http.Request) bool {
		recordRetainedFinish(r, &retainedFinish)
		path := interrupt.Load()
		if path != nil && r.Method == "GET" && strings.HasSuffix(r.URL.Path, "-code-tail-task/handoff") {
			paths, _ := filepath.Glob(filepath.Join(*path, "*.json"))
			for _, p := range paths {
				data, _ := os.ReadFile(p)
				var m remote.SharedExecution
				if json.Unmarshal(data, &m) == nil && strings.HasSuffix(m.TaskID, "-code-tail-task") {
					http.Error(w, "driver interrupted after tail marker", http.StatusConflict)
					return true
				}
			}
		}
		return false
	})
	s, ctx := f.session, t.Context()
	root, err := s.LocalDataRoot()
	testassert.NoErr(t, err)
	dir := filepath.Join(root, "scheduled-finishes")
	interrupt.Store(&dir)
	var ids []string
	for _, slug := range []string{"code", "same"} {
		language := map[string]string{"code": "ko", "same": "de"}[slug]
		tail := f.todoIn(t, language, slug+"-tail", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:")
		mid := f.todo(t, slug+"-mid", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:", "- HANDOFF_TO: "+tail.TaskID)
		head := f.todo(t, slug+"-head", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:", "- HANDOFF_TO: "+mid.TaskID)
		ids = append(ids, head.TaskID, mid.TaskID, tail.TaskID)
	}
	for _, slug := range []string{"solo", "solo-two"} {
		c := f.todo(t, slug, "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:")
		ids = append(ids, c.TaskID)
	}
	_, err = schedulePlan(ctx, s, f.cfg, ids[:2], "", "claude", "")
	testassert.Err(t, err)
	preview, err := schedulePlan(ctx, s, f.cfg, ids, "", "claude", "")
	testassert.NoErr(t, err)
	testassert.True(t, len(preview.Parallel) == 3 && len(preview.Parallel[0]) == 4)
	_, err = preview.authorize(ctx, s, "wrong", "operator", "user", "confirmed")
	testassert.Err(t, err)
	raw, err := json.Marshal(preview)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(bin+"/grant", raw, 0600))
	executable, err := os.Executable()
	testassert.NoErr(t, err)
	grant := exec.CommandContext(ctx, executable, "-test.run=^TestScheduledGrantHelper$")
	grant.Dir = f.cwd
	grant.Env = append(os.Environ(), "SCHEDULE_GRANT="+bin+"/grant")
	output, err := grant.CombinedOutput()
	if err != nil || !grant.ProcessState.Success() {
		t.Fatalf("grant failed: %v %s", err, output)
	}
	record, err := remote.ReadHostRecord(s.Home)
	testassert.NoErr(t, err)
	testassert.True(t, record.Scan != nil && len(record.Scan.Projects) == 1)
	gitConfig := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "scan.gitconfig")
	testassert.NoErr(t, os.WriteFile(gitConfig, []byte("[handoff]\n verified = yes\n"), 0600))
	record.Scan.Projects[0].Agents[0].Env = map[string]string{"XDG_CONFIG_HOME": os.Getenv("XDG_CONFIG_HOME"), "GIT_CONFIG_GLOBAL": gitConfig}
	testassert.NoErr(t, remote.StoreHostScan(s.Home, *record.Scan))
	events, err := s.Client.Project(s.Info.ID).Events(ctx, "", 0)
	testassert.NoErr(t, err)
	real, err := exec.LookPath("tmux")
	testassert.NoErr(t, err)
	testassert.True(t, strings.Contains(real, "fake-bin"))
	testassert.NoErr(t, os.WriteFile(bin+"/tmux", []byte(fmt.Sprintf(`#!/bin/sh
if test "$1" = respawn-pane; then
  for arg do :; done
  /bin/sh -c "$arg" || exit 1
fi
exec %q "$@"
`, real)), 0700))
	exe, err := os.Executable()
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(bin+"/claude", []byte(fmt.Sprintf(`#!/bin/sh
set -eu
test -z "${KANDER_COORDINATOR_EXECUTION_ID:-}"
echo "$KANDER_TASK_ID $KANDER_EXECUTION_ID $PWD" >> "$SCHEDULE_TEST/log"
case "$KANDER_TASK_ID" in
 *-solo*) exit 0 ;;
 *-mid-task) export FIXTURE_EXECUTION="$KANDER_EXECUTION_ID"; %q -test.run=^TestScheduledTailHelper$ >> "$SCHEDULE_TEST/helper" 2>&1 ;;
 *-tail-task) export FIXTURE_EXECUTION="$KANDER_EXECUTION_ID"; exec %q -test.run=^TestScheduledTailHelper$ >> "$SCHEDULE_TEST/helper" 2>&1 ;;
 *-code-head-task)
 echo "stage" > first
 git add first
 git -c user.name=Agent -c user.email=agent@example.invalid commit -m "Complete stage" ;;
esac
echo '{"acceptance":"implemented","known_issues":"none","interfaces":"stage"}' > "$KANDER_HANDOFF_STAGE"
`, exe, exe)), 0700))
	testassert.NoErr(t, os.Rename(bin+"/start", bin+"/driver"))
	script, err := os.ReadFile(bin + "/driver")
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(bin+"/interrupt", []byte(strings.ReplaceAll(string(script), bin+"/output", bin+"/interrupt-log")), 0700))
	testassert.NoErr(t, os.WriteFile(bin+"/start", []byte(`#!/bin/sh
for arg do :; done
test "$(git config --global --get handoff.verified)" = yes || exit 61
test "$GIT_CONFIG_GLOBAL" = "$XDG_CONFIG_HOME/scan.gitconfig" || exit 62
if test "$2" = recover; then
 test -z "${KANDER_START_ORDER+x}${KANDER_EXECUTION_ID+x}${KANDER_COORDINATOR_EXECUTION_ID+x}" || exit 63
 echo "$arg" >> "$SCHEDULE_TEST/recovered"
else
 case "$arg" in
  *-code-tail-task)
   "$SCHEDULE_TEST/interrupt" "$@"
   rc=$?
   echo "$rc" > "$SCHEDULE_TEST/interrupted"
   exit "$rc" ;;
 esac
fi
exec "$SCHEDULE_TEST/driver" "$@"
`), 0700))
	stop := startScheduleWorker(t, s, bin)
	for end := time.Now().Add(90 * time.Second); ; {
		if data, err := os.ReadFile(bin + "/interrupted"); err == nil && len(data) > 0 {
			testassert.True(t, strings.TrimSpace(string(data)) != "0")
			other, err := s.Project.Show(ctx, ids[5])
			testassert.NoErr(t, err)
			if other.Flow != nil && other.Flow.Finish == "complete" {
				break
			}
		}
		if time.Now().After(end) {
			log, _ := os.ReadFile(bin + "/output")
			helper, _ := os.ReadFile(bin + "/helper")
			t.Fatalf("no interrupted driver: %s\n%s", log, helper)
		}
		time.Sleep(150 * time.Millisecond)
	}
	stop()
	log, err := os.ReadFile(bin + "/interrupt-log")
	testassert.NoErr(t, err)
	testassert.Contains(t, string(log), "driver interrupted after tail marker")
	interrupt.Store(nil)
	pending, err := s.Project.TaskHandoff(ctx, ids[2])
	testassert.NoErr(t, err)
	testassert.True(t, pending.Completion == nil && pending.Finish == nil && pending.State == "working")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	startScheduleWorker(t, s, bin)
	waitScheduledFinish(t, ctx, s, bin, ids, &retainedFinish)
	recovered, err := os.ReadFile(bin + "/recovered")
	testassert.NoErr(t, err)
	testassert.Contains(t, string(recovered), ids[2])
	for index, id := range ids[:6] {
		page, err := s.Client.Project(s.Info.ID).EventsWithOptions(ctx, api.EventStreamOptions{Cursor: events.Cursor, TaskID: id, Types: []string{api.EventTypeHandoffFinished}})
		testassert.NoErr(t, err)
		testassert.True(t, len(page.Events) >= 3, "missing reports for %s: %+v", id, page)
		testassert.Eq(t, page.Events[0].State, "pending")
		var notice struct {
			Summary       string `json:"summary"`
			ReportCommand string `json:"report_command"`
			State         string `json:"state"`
		}
		testassert.NoErr(t, json.Unmarshal(page.Events[len(page.Events)-1].Data, &notice))
		testassert.Eq(t, notice.ReportCommand, "kander start report "+ids[index/3*3+2])
		testassert.Eq(t, notice.State, "complete")
		testassert.Contains(t, notice.Summary, "2/2")
		testassert.Contains(t, notice.Summary, "v2")
	}
}

func recordRetainedFinish(r *http.Request, retained *atomic.Bool) {
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/finish") || r.Body == nil {
		return
	}
	body, err := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return
	}
	var req api.HandoffFinishRequest
	if json.Unmarshal(body, &req) == nil && req.State == "retained" {
		retained.Store(true)
	}
}

func scheduledFinishFailure(output, helper, failures []byte, tailIDs []string, retainedFinish bool) (bool, int) {
	if retainedFinish || bytes.Contains(helper, []byte("--- FAIL:")) {
		return true, 0
	}
	toleratedByID := map[string]bool{}
	for line := range bytes.SplitSeq(failures, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var rec scheduleCommandFailure
		if err := json.Unmarshal(line, &rec); err != nil {
			return true, len(toleratedByID)
		}
		isRecover := rec.Command == "recover"
		isTailOrder := rec.Command == "start-order" && slices.Contains(tailIDs, rec.TaskID)
		if rec.Invocation == "" || rec.Code != api.CodeStopWriteRequired || (!isRecover && !isTailOrder) {
			return true, len(toleratedByID)
		}
		toleratedByID[rec.Invocation] = true
	}
	topFails := 0
	const subtestPrefix = "--- FAIL: TestScheduleCommandHelper/"
	const topPrefix = "--- FAIL: TestScheduleCommandHelper "
	for line := range bytes.SplitSeq(output, []byte("\n")) {
		trimmed := strings.TrimSpace(string(line))
		if !strings.HasPrefix(trimmed, "--- FAIL:") {
			continue
		}
		if rest, ok := strings.CutPrefix(trimmed, subtestPrefix); ok {
			invID, _, _ := strings.Cut(rest, " ")
			if invID == "" || !toleratedByID[invID] {
				return true, len(toleratedByID)
			}
			continue
		}
		if trimmed == "--- FAIL: TestScheduleCommandHelper" || strings.HasPrefix(trimmed, topPrefix) {
			topFails++
			continue
		}
		return true, len(toleratedByID)
	}
	if topFails > len(toleratedByID) {
		return true, len(toleratedByID)
	}
	return false, len(toleratedByID)
}

func TestScheduledFinishFailureClassification(t *testing.T) {
	tailIDs := []string{"20261223-code-tail-task", "20261223-same-tail-task"}
	failFor := func(invID string) []byte {
		return []byte("--- FAIL: TestScheduleCommandHelper (0.01s)\n    --- FAIL: TestScheduleCommandHelper/" + invID + " (0.00s)\n")
	}
	failA := failFor("inv-a")
	failB := failFor("inv-b")
	doubleFailAB := append(bytes.Clone(failA), failB...)
	toleratedRecoverA := []byte(`{"invocation":"inv-a","command":"recover","task_id":"20261223-code-tail-task","code":"stop_write_required"}` + "\n")
	toleratedRecoverB := []byte(`{"invocation":"inv-b","command":"recover","task_id":"20261223-code-tail-task","code":"stop_write_required"}` + "\n")
	toleratedTailOrderA := []byte(`{"invocation":"inv-a","command":"start-order","task_id":"20261223-same-tail-task","code":"stop_write_required"}` + "\n")
	doubleToleratedAB := append(bytes.Clone(toleratedTailOrderA), toleratedRecoverB...)

	cases := []struct {
		name           string
		output         []byte
		helper         []byte
		failures       []byte
		retainedFinish bool
		wantFail       bool
		wantCount      int
	}{
		{name: "clean", wantFail: false, wantCount: 0},
		{name: "single tolerated recover refusal", output: failA, failures: toleratedRecoverA, wantFail: false, wantCount: 1},
		{name: "single tolerated tail start-order refusal", output: failA, failures: toleratedTailOrderA, wantFail: false, wantCount: 1},
		{name: "multiple tolerated tail and recover refusals", output: doubleFailAB, failures: doubleToleratedAB, wantFail: false, wantCount: 2},
		{name: "tolerated record before output flush", failures: toleratedRecoverB, wantFail: false, wantCount: 1},
		{name: "unmatched A failure with tolerated B record before B flush", output: failA, failures: toleratedRecoverB, wantFail: true, wantCount: 1},
		{name: "recover stop_write_required with retained finish dismissal failure", output: failA, failures: toleratedRecoverA, retainedFinish: true, wantFail: true, wantCount: 0},
		{name: "recover other error code", output: failA, failures: []byte(`{"invocation":"inv-a","command":"recover","task_id":"20261223-code-tail-task","code":"handoff_conflict"}` + "\n"), wantFail: true, wantCount: 0},
		{name: "recover empty error code", output: failA, failures: []byte(`{"invocation":"inv-a","command":"recover","task_id":"20261223-code-tail-task","code":""}` + "\n"), wantFail: true, wantCount: 0},
		{name: "missing invocation id", output: failA, failures: []byte(`{"command":"recover","task_id":"20261223-code-tail-task","code":"stop_write_required"}` + "\n"), wantFail: true, wantCount: 0},
		{name: "tail start-order other error code", output: failA, failures: []byte(`{"invocation":"inv-a","command":"start-order","task_id":"20261223-same-tail-task","code":"handoff_conflict"}` + "\n"), wantFail: true, wantCount: 0},
		{name: "tail start-order empty error code", output: failA, failures: []byte(`{"invocation":"inv-a","command":"start-order","task_id":"20261223-same-tail-task","code":""}` + "\n"), wantFail: true, wantCount: 0},
		{name: "non-tail start-order with stop_write_required", output: failA, failures: []byte(`{"invocation":"inv-a","command":"start-order","task_id":"20261223-same-mid-task","code":"stop_write_required"}` + "\n"), wantFail: true, wantCount: 0},
		{name: "tolerated then recover other error", output: doubleFailAB, failures: append(bytes.Clone(toleratedRecoverA), []byte(`{"invocation":"inv-b","command":"recover","task_id":"20261223-code-tail-task","code":"failed"}`+"\n")...), wantFail: true, wantCount: 1},
		{name: "non-order start with stop_write_required", output: failA, failures: []byte(`{"invocation":"inv-a","command":"start","task_id":"20261223-same-tail-task","code":"stop_write_required"}` + "\n"), wantFail: true, wantCount: 0},
		{name: "non-order start with other error", output: failA, failures: []byte(`{"invocation":"inv-a","command":"start","task_id":"20261223-solo-task","code":"failed"}` + "\n"), wantFail: true, wantCount: 0},
		{name: "helper failure with tolerated output", output: failA, helper: []byte("--- FAIL: TestScheduledTailHelper (0.01s)\n"), failures: toleratedRecoverA, wantFail: true, wantCount: 0},
		{name: "unmatched output failure", output: failA, wantFail: true, wantCount: 0},
		{name: "extra unmatched output failure", output: doubleFailAB, failures: toleratedRecoverA, wantFail: true, wantCount: 1},
		{name: "malformed failure record", output: failA, failures: []byte("not-json\n"), wantFail: true, wantCount: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			failed, count := scheduledFinishFailure(tc.output, tc.helper, tc.failures, tailIDs, tc.retainedFinish)
			testassert.Eq(t, failed, tc.wantFail)
			testassert.Eq(t, count, tc.wantCount)
		})
	}
	var retained atomic.Bool
	cleanReq := httptest.NewRequest(http.MethodPost, "/api/v1/projects/p1/tasks/t1/finish", strings.NewReader(`{"state":"cleaning"}`))
	recordRetainedFinish(cleanReq, &retained)
	testassert.False(t, retained.Load())
	cleanBody, err := io.ReadAll(cleanReq.Body)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(cleanBody), `{"state":"cleaning"}`)
	retainedReq := httptest.NewRequest(http.MethodPost, "/api/v1/projects/p1/tasks/t1/finish", strings.NewReader(`{"state":"retained","reason":"dismissal_unconfirmed"}`))
	recordRetainedFinish(retainedReq, &retained)
	testassert.True(t, retained.Load())
	retainedBody, err := io.ReadAll(retainedReq.Body)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(retainedBody), `{"state":"retained","reason":"dismissal_unconfirmed"}`)

	testassert.Eq(t, scheduleCommandName([]string{"recover", "task-1"}, ""), "recover")
	testassert.Eq(t, scheduleCommandName([]string{"--json", "recover", "task-1"}, ""), "recover")
	testassert.Eq(t, scheduleCommandName([]string{"--agent", "claude", "--launcher", "foreground", "task-1"}, "so-1"), "start-order")
	testassert.Eq(t, scheduleCommandName([]string{"--json", "--agent", "claude", "task-1"}, "so-1"), "start-order")
	testassert.Eq(t, scheduleCommandName([]string{"--json", "task-1"}, ""), "start")
	testassert.Eq(t, scheduleCommandTaskID([]string{"--agent", "claude", "--launcher", "foreground", "task-1"}), "task-1")
	stderr := "notice line\n" + `{"error":{"code":"stop_write_required","message":"本地化拒绝消息"}}` + "\n"
	testassert.Eq(t, scheduleCommandErrorCode(stderr), api.CodeStopWriteRequired)
	_, stopWriteMsg := command.Describe(&api.Error{Code: api.CodeStopWriteRequired, Message: config.Text("remote.shared_stop_required")})
	testassert.Eq(t, scheduleCommandErrorCode("notice\nkander: "+stopWriteMsg+"\n"), api.CodeStopWriteRequired)
	testassert.Eq(t, scheduleCommandErrorCode("kander: plain localized error\n"), "")
}

func waitScheduledFinish(t *testing.T, ctx context.Context, s *remote.Session, bin string, ids []string, retainedFinish *atomic.Bool) {
	t.Helper()
	tailIDs := []string{ids[2], ids[5]}
	deadline := time.Now().Add(80 * time.Second)
	for {
		var states []string
		ready := true
		for i, id := range ids {
			c, err := s.Project.Show(ctx, id)
			testassert.NoErr(t, err)
			if c.Flow == nil {
				t.Fatal(id)
			}
			states = append(states, id+" "+c.State+" "+remote.FlowText(c.Flow))
			if i >= 6 {
				ready = ready && c.State == "working"
				continue
			}
			ready = ready && c.Flow.Finish == "complete"
		}
		data, _ := os.ReadFile(filepath.Join(bin, "log"))
		output, _ := os.ReadFile(bin + "/output")
		failures, _ := os.ReadFile(bin + "/output.failures")
		helper, _ := os.ReadFile(bin + "/helper")
		failed, tolerated := scheduledFinishFailure(output, helper, failures, tailIDs, retainedFinish.Load())
		if failed {
			t.Fatalf("%v\n%s\n%s\n%s", states, data, helper, output)
		}
		if ready && len(strings.Fields(string(data))) == 3*len(ids) {
			t.Logf("scheduled finish tolerated %s refusals: %d", api.CodeStopWriteRequired, tolerated)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%v\n%s\n%s\n%s", states, data, helper, output)
		}
		time.Sleep(250 * time.Millisecond)
	}
	for _, i := range []int{0, 3} {
		v, err := s.Project.TaskHandoff(ctx, ids[i+2])
		testassert.NoErr(t, err)
		testassert.True(t, (v.Outcome == "delivered") == (i == 0))
		testassert.True(t, v.Finish != nil && len(v.Finish.Dismissals) == 2 && strings.Contains(v.Finish.Report, "All stages tested"))
		testassert.Contains(t, v.Finish.Report, "follow-up "+ids[i+1])
		testassert.False(t, strings.Contains(v.Finish.Report, "follow-up "+ids[4-i]))
		testassert.Eq(t, v.Flow.Summary, v.Finish.Summary)
		if i == 0 {
			for _, text := range []string{"인계 보고서", "모든 단계 완료", "선행 세션 종료", "정리 · 완료", "잔여 항목 · 1"} {
				testassert.Contains(t, v.Finish.Report, text)
			}
		} else {
			for _, text := range []string{"Übergabebericht", "Alle Schritte abgeschlossen", "Keine Auslieferung", "Bereinigung · Abgeschlossen", "Offene Punkte · 1"} {
				testassert.Contains(t, v.Finish.Report, text)
			}
		}
		for _, d := range v.Finish.Dismissals {
			testassert.True(t, slices.Contains(ids[i:i+2], d.TaskID) && d.Safe())
		}
	}
}

func TestScheduleFailedWriterRetry(t *testing.T) {
	f, bin, _, _ := newScheduledFixture(t, nil)
	s, ctx := f.session, t.Context()
	tail := f.todo(t, "retry-end", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:")
	head := f.todo(t, "retry-start", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:", "- HANDOFF_TO: "+tail.TaskID)
	p, err := previewChain(ctx, s, f.cfg, head, "claude", "")
	testassert.NoErr(t, err)
	testassert.True(t, len(p.Schedule.Request.Cards) == 2)
	_, err = ConfirmChain(ctx, s, p, "stale")
	testassert.Err(t, err)
	testassert.NoErr(t, os.WriteFile(bin+"/claude", []byte(`#!/bin/sh
set -eu
if test -z "${KANDER_HANDOFF_STAGE:-}"; then exit 1; fi
if test ! -f "$SCHEDULE_TEST/failed"; then
 touch "$SCHEDULE_TEST/failed"
 exit 1
fi
echo '{"acceptance":"ok","known_issues":"none","interfaces":"verified"}' > "$KANDER_HANDOFF_STAGE"
`), 0700))
	_, err = p.Schedule.authorize(ctx, s, p.Schedule.Digest, "operator", "user", "confirmed")
	testassert.NoErr(t, err)
	stop := startScheduleWorker(t, s, bin)
	var v api.TaskHandoffView
	for deadline := time.Now().Add(40 * time.Second); ; {
		v, err = s.Project.TaskHandoff(ctx, head.TaskID)
		testassert.NoErr(t, err)
		if v.Flow != nil && v.Flow.Reason == "writer_failed" {
			break
		}
		if time.Now().After(deadline) {
			data, _ := os.ReadFile(bin + "/output")
			t.Fatalf("no failure recorded %v %s", v.Flow, data)
		}
		time.Sleep(200 * time.Millisecond)
	}
	stop()
	testassert.True(t, v.Record == nil && v.Completion == nil && v.Finish == nil && strings.Contains(v.Flow.Action, "start status"))
	next, err := s.Project.Show(ctx, tail.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, next.Claim == nil)
	host, err := s.ScheduledSharedHost(f.cwd)
	testassert.NoErr(t, err)
	st, err := host.InspectSharedWorktree(ctx, head.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, st.Phase == "drained" && st.Attempt != "")
	order := v.Flow.Start.OrderID
	retry := func(attempt string) error {
		return runScheduledWriter(ctx, s, f.cfg, f.cwd, order, head.TaskID, "claude", attempt)
	}
	testassert.Err(t, retry("other"))
	testassert.NoErr(t, retry(st.Attempt))
	testassert.Err(t, retry(st.Attempt))
	after, err := s.Project.TaskHandoff(ctx, head.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, after.Record != nil && after.Record.FromExecutionID == st.ExecutionID && after.State == "handed_off")
}
