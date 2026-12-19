package launch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestScheduledTailHelper(t *testing.T) {
	id := os.Getenv("KANDER_TASK_ID")
	if os.Getenv("SCHEDULE_TEST") == "" || id == "" || os.Getenv("KANDER_HANDOFF_TAIL") != id {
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
	v, err := s.Project.TaskHandoff(ctx, id)
	testassert.NoErr(t, err)
	h := v.Review
	testassert.True(t, h != nil && len(h.Cards) == 3)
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
	body = strings.Replace(body, "## SUMMARY\n", "## SUMMARY\n\nCompleted all stages.\n", 1)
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
	f, bin, _, _ := newScheduledFixture(t, nil)
	s, ctx := f.session, t.Context()
	var ids []string
	for _, slug := range []string{"code", "same"} {
		tail := f.todo(t, slug+"-tail", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:")
		mid := f.todo(t, slug+"-mid", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:", "- HANDOFF_TO: "+tail.TaskID)
		head := f.todo(t, slug+"-head", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:", "- HANDOFF_TO: "+mid.TaskID)
		ids = append(ids, head.TaskID, mid.TaskID, tail.TaskID)
	}
	for _, slug := range []string{"solo", "solo-two"} {
		c := f.todo(t, slug, "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:")
		ids = append(ids, c.TaskID)
	}
	_, err := schedulePlan(ctx, s, f.cfg, ids[:2], "", "claude", "")
	testassert.Err(t, err)
	preview, err := schedulePlan(ctx, s, f.cfg, ids, "", "claude", "")
	testassert.NoErr(t, err)
	testassert.True(t, len(preview.Parallel) == 3 && len(preview.Parallel[0]) == 4)
	_, err = preview.authorize(ctx, s, "wrong", "operator", "user", "confirmed")
	testassert.Err(t, err)
	_, err = preview.authorize(ctx, s, preview.Digest, "operator", "user", "confirmed")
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
 *-tail-task) export FIXTURE_EXECUTION="$KANDER_EXECUTION_ID"; exec %q -test.run=^TestScheduledTailHelper$ >> "$SCHEDULE_TEST/helper" 2>&1 ;;
 *-code-head-task)
 echo "stage" > first
 git add first
 git -c user.name=Agent -c user.email=agent@example.invalid commit -m "Complete stage" ;;
esac
echo '{"acceptance":"implemented","known_issues":"none","interfaces":"stage"}' > "$KANDER_HANDOFF_STAGE"
`, exe)), 0700))
	startScheduleWorker(t, s, bin)
	waitScheduledFinish(t, ctx, s, bin, ids)
}

func waitScheduledFinish(t *testing.T, ctx context.Context, s *remote.Session, bin string, ids []string) {
	t.Helper()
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
		if ready && len(strings.Fields(string(data))) == 3*len(ids) {
			break
		}
		output, _ := os.ReadFile(bin + "/output")
		helper, _ := os.ReadFile(bin + "/helper")
		if time.Now().After(deadline) || strings.Contains(string(output)+string(helper), "--- FAIL:") {
			t.Fatalf("%v\n%s\n%s\n%s", states, data, helper, output)
		}
		time.Sleep(250 * time.Millisecond)
	}
	for _, i := range []int{0, 3} {
		v, err := s.Project.TaskHandoff(ctx, ids[i+2])
		testassert.NoErr(t, err)
		testassert.True(t, (v.Outcome == "delivered") == (i == 0))
		testassert.True(t, v.Finish != nil && len(v.Finish.Dismissals) == 2 && strings.Contains(v.Finish.Report, "All stages tested"))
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
