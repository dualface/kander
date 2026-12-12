//go:build unix

package review

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
)

// remoteCombinedHarness is the service harness for a combined review: both roles required and a
// reviewer that counts its launches. failSecurityPrepare refuses Security prepares while set.
func remoteCombinedHarness(t *testing.T, failSecurityPrepare *atomic.Bool) (*remote.Session, api.Task, []string, string) {
	t.Helper()
	h, session, task, requirements := remoteReviewHarness(t, func(w http.ResponseWriter, r *http.Request) bool {
		if failSecurityPrepare == nil || !failSecurityPrepare.Load() || !strings.HasSuffix(r.URL.Path, "/reviews/runtime/prepare") {
			return false
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		if strings.Contains(string(body), `"combined-security"`) {
			w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":"not_ready","message":"injected prepare outage"}`))
			return true
		}
		return false
	})
	if err := os.WriteFile(requirements, []byte(`{"PMQA":"required","Security":"required"}`), 0600); err != nil {
		t.Fatal(err)
	}
	launches := filepath.Join(h.root, "launches")
	original := h.fake + "-original"
	if err := os.Rename(h.fake, original); err != nil {
		t.Fatal(err)
	}
	writeFake(t, h.fake, "#!/bin/sh\necho launch >> '"+launches+"'\nexec '"+original+"' \"$@\"\n")
	report, _, _ := combinedReport(t, board.ReviewFindings{}, board.ReviewFindings{})
	t.Setenv("FAKE_CODEX_REPORT", report)
	args := []string{"codex", "--task", task.TaskID, "--run-id", "combined", "--batch-id", "combined-batch", "--requirements-file", requirements, h.repo, h.base, h.head, "PMQA+Security", "Frozen remote task"}
	return session, task, args, launches
}

func requireRemoteCombinedRuns(t *testing.T, session *remote.Session, task api.Task) {
	t.Helper()
	for _, item := range []struct{ id, role string }{{"combined-pmqa", "PMQA"}, {"combined-security", "Security"}} {
		raw, err := session.Project.ReviewResource(t.Context(), "runs", item.id)
		if err != nil {
			t.Fatal(err)
		}
		var run board.ReviewRun
		if err := json.Unmarshal(raw, &run); err != nil {
			t.Fatal(err)
		}
		if run.Role != item.role || run.Phase != "finalized" || run.ExecutionStatus != "ok" || !run.Published[task.TaskID] {
			t.Fatalf("%s: %+v", item.id, run)
		}
		original, err := session.Project.ReviewEvidence(t.Context(), item.id, "original", "report.md")
		if err != nil {
			t.Fatal(err)
		}
		var report []byte
		if err := json.Unmarshal(original, &report); err != nil || !strings.HasPrefix(string(report), combinedRoleMarker(item.role)) {
			t.Fatalf("%s report %q: %v", item.id, report, err)
		}
	}
}

func TestRemoteCombinedReviewPublishesBothRuns(t *testing.T) {
	session, task, args, launches := remoteCombinedHarness(t, nil)
	if code, _, stderr := captureRun(t, args); code != 0 || launchCount(t, launches) != 1 {
		t.Fatalf("%d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	requireRemoteCombinedRuns(t, session, task)
	// The same run ID replays both runs and launches nothing.
	if code, _, stderr := captureRun(t, args); code != 0 || launchCount(t, launches) != 1 {
		t.Fatalf("replay: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	// Each run is bound to its own writer secret, so a single-role replay of either run, which
	// locks that run alone, still recovers it. Both roles share their settings in this fixture,
	// so each single-role invocation rebuilds the archived input.
	for _, item := range []struct{ id, role string }{{"combined-pmqa", "PMQA"}, {"combined-security", "Security"}} {
		single := append([]string(nil), args...)
		single[4], single[12] = item.id, item.role
		if code, _, stderr := captureRun(t, single); code != 0 || launchCount(t, launches) != 1 {
			t.Fatalf("%s single-role replay: %d launches=%d %s", item.id, code, launchCount(t, launches), stderr)
		}
	}
}

func TestRemoteCombinedReviewRecoversALonePreparedPMQARun(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	session, task, args, launches := remoteCombinedHarness(t, &fail)
	// The Security prepare fails after the PMQA run was prepared; no reviewer starts.
	if code, _, stderr := captureRun(t, args); code == 0 || launchCount(t, launches) != 0 {
		t.Fatalf("%d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	readRun := func(id string) board.ReviewRun {
		t.Helper()
		raw, err := session.Project.ReviewResource(t.Context(), "runs", id)
		if err != nil {
			t.Fatal(err)
		}
		var run board.ReviewRun
		if err := json.Unmarshal(raw, &run); err != nil {
			t.Fatal(err)
		}
		return run
	}
	if run := readRun("combined-pmqa"); run.Phase != "prepared" {
		t.Fatalf("PMQA run %+v", run)
	}
	// A retry recovers the lone run but cannot report a successful pair.
	fail.Store(false)
	code, _, stderr := captureRun(t, args)
	if code != 2 || launchCount(t, launches) != 0 || !strings.Contains(stderr, "combined review run combined-pmqa exists but combined-security does not") {
		t.Fatalf("retry: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	if run := readRun("combined-pmqa"); run.Phase != "finalized" || run.ExecutionStatus != "interrupted" || !run.Published[task.TaskID] {
		t.Fatalf("unsettled partial prepare: %+v", run)
	}
	if _, err := session.Project.ReviewResource(t.Context(), "runs", "combined-security"); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("recovery created a missing partner: %v", err)
	}
	// A single-role retry replays the interruption. A fresh pair runs once.
	single := append([]string(nil), args...)
	single[4], single[12] = "combined-pmqa", "PMQA"
	captureRun(t, single)
	if run := readRun("combined-pmqa"); run.Phase != "finalized" || run.ExecutionStatus != "interrupted" || launchCount(t, launches) != 0 {
		t.Fatalf("settled PMQA run %+v launches=%d", run, launchCount(t, launches))
	}
	again := append([]string(nil), args...)
	again[4] = "combined2"
	if code, _, stderr := captureRun(t, again); code != 0 || launchCount(t, launches) != 1 {
		t.Fatalf("new run ID: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	for _, id := range []string{"combined2-pmqa", "combined2-security"} {
		if run := readRun(id); run.ExecutionStatus != "ok" || !run.Published[task.TaskID] {
			t.Fatalf("%s: %+v", id, run)
		}
	}
}

// TestRemoteCombinedReviewWaitsForEveryConfirmationBeforeWriting binds a second card held by another
// client. Each prepare needs that holder's confirmation; no run is written until both are given,
// and the same run ID then launches once and publishes both runs.
func TestRemoteCombinedReviewWaitsForEveryConfirmationBeforeWriting(t *testing.T) {
	const group = "20261202-combined-holders-group"
	remoteHarnessGroup = group
	t.Cleanup(func() { remoteHarnessGroup = "" })
	session, task, args, launches := remoteCombinedHarness(t, nil)
	holder, second := addRemoteHolderCard(t, session, group)
	args = append(args[:3:3], append([]string{"--task", second.TaskID}, args[3:]...)...)
	// Until the reviewer launches, every attempt waits for one prepare confirmation and writes no
	// run; the publication of both runs then waits for the holder as for any joint review.
	if waits := confirmRemoteAttempts(t, session, holder, second.TaskID, args, launches, "combined-pmqa", "combined-security"); waits != 2 || launchCount(t, launches) != 1 {
		t.Fatalf("waits before launch=%d launches=%d", waits, launchCount(t, launches))
	}
	for _, id := range []string{"combined-pmqa", "combined-security"} {
		raw, err := session.Project.ReviewResource(t.Context(), "runs", id)
		if err != nil {
			t.Fatal(err)
		}
		var run board.ReviewRun
		if err := json.Unmarshal(raw, &run); err != nil {
			t.Fatal(err)
		}
		if run.ExecutionStatus != "ok" || !run.Published[task.TaskID] || !run.Published[second.TaskID] {
			t.Fatalf("%s: %+v", id, run)
		}
	}
}

// addRemoteHolderCard creates a second card of group, claimed by another client, and returns that
// client's session and the card.
func addRemoteHolderCard(t *testing.T, session *remote.Session, group string) (*remote.Session, api.Task) {
	t.Helper()
	return addRemoteHolderCardAs(t, session, group, "host-b", "remote-review-two", "review-execution-two")
}

// addRemoteHolderCardAs is addRemoteHolderCard for the client clientID, a card slug and an execution.
func addRemoteHolderCardAs(t *testing.T, session *remote.Session, group, clientID, slug, execution string) (*remote.Session, api.Task) {
	t.Helper()
	other, err := client.New(session.ServerURL, clientID)
	if err != nil {
		t.Fatal(err)
	}
	holder := &remote.Session{Client: other, Project: other.Project(session.Info.ID), Info: session.Info, ServerURL: session.ServerURL, Home: t.TempDir()}
	second, err := holder.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Remote review " + slug, Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(second.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	if second, err = holder.Project.PutDocument(t.Context(), "", second.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: second.Revision}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Project.Move(t.Context(), "", second.TaskID, api.Move{State: "todo"}, nil); err != nil {
		t.Fatal(err)
	}
	grant, err := holder.Project.Claim(t.Context(), "", second.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: other.ClientID(), ExecutionID: execution, Owner: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.SaveCredential(remote.Credential{ServerURL: session.ServerURL, ClientID: other.ClientID(), ProjectID: session.Info.ID, TaskID: second.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}); err != nil {
		t.Fatal(err)
	}
	return holder, second
}

// confirmRemoteAttempts runs args until it succeeds, confirming as holder every joint publication an
// attempt waits for. Before the reviewer launches, no attempt may leave a run of runIDs behind. It
// returns the number of waits before the launch.
func confirmRemoteAttempts(t *testing.T, session, holder *remote.Session, task string, args []string, launches string, runIDs ...string) int {
	t.Helper()
	runExists := func(id string) bool {
		t.Helper()
		_, err := session.Project.ReviewResource(t.Context(), "runs", id)
		if err != nil && !api.IsCode(err, api.CodeNotFound) {
			t.Fatal(err)
		}
		return err == nil
	}
	publication := regexp.MustCompile(`review-[0-9a-f]{64}`)
	beforeLaunch := 0
	for attempt := 0; attempt < 8; attempt++ {
		code, _, stderr := captureRun(t, args)
		if code == 0 {
			return beforeLaunch
		}
		if launchCount(t, launches) == 0 {
			for _, id := range runIDs {
				if runExists(id) {
					t.Fatalf("attempt %d wrote %s before every confirmation: %d %s", attempt, id, code, stderr)
				}
			}
			beforeLaunch++
		}
		ids := publication.FindAllString(stderr, -1)
		if len(ids) == 0 {
			t.Fatalf("attempt %d: %d %s", attempt, code, stderr)
		}
		for _, id := range ids {
			if _, err := holder.ConfirmReviewPublication(t.Context(), id, task); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Fatal("no attempt succeeded")
	return 0
}

// TestRemoteCombinedReviewAdvancesAPlannedBatchBeforeWriting moves the target of a planned batch whose
// second card is held by another client. The advance rewrites the plan copy of both cards; it runs
// before either run is written, so the confirmations of both prepares bind the advanced cards and
// the same run ID launches once, advances once, and publishes both runs.
func TestRemoteCombinedReviewAdvancesAPlannedBatchBeforeWriting(t *testing.T) {
	const group = "20261202-combined-advance-group"
	remoteHarnessGroup = group
	t.Cleanup(func() { remoteHarnessGroup = "" })
	session, task, args, launches := remoteCombinedHarness(t, nil)
	holder, second := addRemoteHolderCard(t, session, group)
	repo, base, head := args[9], args[10], args[11]
	ids := []string{task.TaskID, second.TaskID}
	plan := board.ReviewPlan{Schema: 1, PlanID: "combined-plan", Author: "coordinator", Basis: "combined advance", CWD: "project:" + session.Info.ID, ReportLanguage: "en", TaskIDs: ids,
		Batches: []board.ReviewPlanBatch{{BatchID: "combined-batch", TaskIDs: ids, Base: base, TargetCommit: head, Requirements: map[string]string{"PMQA": "required", "Security": "required"}}}}
	created := false
	for attempt := 0; attempt < 3 && !created; attempt++ {
		_, err := sendReviewPlan(t.Context(), session, plan)
		if err == nil {
			created = true
			break
		}
		id := regexp.MustCompile(`review-[0-9a-f]{64}`).FindString(err.Error())
		if id == "" {
			t.Fatal(err)
		}
		if _, err := holder.ConfirmReviewPublication(t.Context(), id, second.TaskID); err != nil {
			t.Fatal(err)
		}
	}
	if !created {
		t.Fatal("plan not created")
	}
	next := commitFile(t, repo, "fix.txt", "fix", "fix")
	// An explicit empty foreign_commits is a valid advance file that the wire form omits.
	advance := filepath.Join(t.TempDir(), "advance.json")
	if err := os.WriteFile(advance, []byte(`{"previous_target":"`+head+`","target":"`+next+`","reason":"retarget","deliveries":{"`+next+`":"`+task.TaskID+`"},"foreign_commits":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	readBatch := func() board.ReviewBatch {
		t.Helper()
		var batch board.ReviewBatch
		if err := readRemoteResource(t.Context(), session, "batches", "combined-batch", &batch); err != nil {
			t.Fatal(err)
		}
		return batch
	}
	// An invocation that leaves out a member is refused and never moves the batch target, also
	// once the other holder confirmed every publication it asked for.
	partial := []string{"codex", "--task", task.TaskID, "--run-id", "partial", "--batch-id", "combined-batch", "--advance-file", advance, repo, base, next, "PMQA+Security", "Frozen remote task"}
	publication := regexp.MustCompile(`review-[0-9a-f]{64}`)
	for attempt := 0; ; attempt++ {
		code, _, stderr := captureRun(t, partial)
		if code == 0 || launchCount(t, launches) != 0 || attempt > 4 {
			t.Fatalf("partial: %d %s", code, stderr)
		}
		ids := publication.FindAllString(stderr, -1)
		if len(ids) == 0 {
			break
		}
		for _, id := range ids {
			if _, err := holder.ConfirmReviewPublication(t.Context(), id, second.TaskID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if batch := readBatch(); batch.TargetCommit != head || len(batch.Advances) != 0 {
		t.Fatalf("partial moved the batch: %+v", batch)
	}
	combined := []string{"codex", "--task", task.TaskID, "--task", second.TaskID, "--run-id", "combined", "--batch-id", "combined-batch", "--advance-file", advance, repo, base, next, "PMQA+Security", "Frozen remote task"}
	confirmRemoteAttempts(t, session, holder, second.TaskID, combined, launches, "combined-pmqa", "combined-security")
	if launchCount(t, launches) != 1 {
		t.Fatalf("launches=%d", launchCount(t, launches))
	}
	for _, id := range []string{"combined-pmqa", "combined-security"} {
		var run board.ReviewRun
		if err := readRemoteResource(t.Context(), session, "runs", id, &run); err != nil {
			t.Fatal(err)
		}
		if run.ExecutionStatus != "ok" || run.Commit != next || !run.Published[task.TaskID] || !run.Published[second.TaskID] {
			t.Fatalf("%s: %+v", id, run)
		}
	}
	if batch := readBatch(); batch.TargetCommit != next || len(batch.Advances) != 1 {
		t.Fatalf("batch %+v", batch)
	}
	// The same run ID replays both runs: no launch and no second advance.
	if code, _, stderr := captureRun(t, combined); code != 0 || launchCount(t, launches) != 1 {
		t.Fatalf("replay: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	if batch := readBatch(); len(batch.Advances) != 1 {
		t.Fatalf("batch after replay %+v", batch)
	}
}

// TestRemoteCombinedReplayKeepsTheRecordedAdvanceShape advances an unplanned batch with the PMQA
// prepare from a file with an explicit empty foreign_commits; a plan then adopts the batch. A
// replay of the same invocation sends the advance the PMQA run recorded and launches nothing, and a
// replay with a different advance file is refused.
func TestRemoteCombinedReplayKeepsTheRecordedAdvanceShape(t *testing.T) {
	session, task, args, launches := remoteCombinedHarness(t, nil)
	repo, base, head := args[9], args[10], args[11]
	// A first attempt fails on its markers; both failed runs settle the batch at the head.
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
	if code, _, stderr := captureRun(t, args); code == 0 {
		t.Fatalf("first attempt %d %s", code, stderr)
	}
	report, _, _ := combinedReport(t, board.ReviewFindings{}, board.ReviewFindings{})
	t.Setenv("FAKE_CODEX_REPORT", report)
	next := commitFile(t, repo, "fix.txt", "fix", "fix")
	dir := t.TempDir()
	advance := filepath.Join(dir, "advance.json")
	if err := os.WriteFile(advance, []byte(`{"previous_target":"`+head+`","target":"`+next+`","reason":"retarget","deliveries":{"`+next+`":"`+task.TaskID+`"},"foreign_commits":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	retry := []string{"codex", "--task", task.TaskID, "--run-id", "retry", "--batch-id", "combined-batch", "--advance-file", advance, repo, base, next, "PMQA+Security", "Frozen remote task"}
	if code, _, stderr := captureRun(t, retry); code != 0 {
		t.Fatalf("advance %d %s", code, stderr)
	}
	launched := launchCount(t, launches)
	plan := board.ReviewPlan{Schema: 1, PlanID: "adopting-plan", Author: "coordinator", Basis: "adopt", CWD: "project:" + session.Info.ID, ReportLanguage: "en", TaskIDs: []string{task.TaskID},
		Batches: []board.ReviewPlanBatch{{BatchID: "combined-batch", TaskIDs: []string{task.TaskID}, Base: base, TargetCommit: next, Requirements: map[string]string{"PMQA": "required", "Security": "required"}}}}
	if _, err := sendReviewPlan(t.Context(), session, plan); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := captureRun(t, retry); code != 0 || launchCount(t, launches) != launched {
		t.Fatalf("replay after adoption: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	other := writeEvidenceTestJSON(t, dir, "other.json", board.ReviewAdvance{PreviousTarget: head, Target: next, Reason: "another reason", Deliveries: map[string]string{next: task.TaskID}})
	changed := append([]string(nil), retry...)
	changed[8] = other
	if code, _, stderr := captureRun(t, changed); code == 0 || launchCount(t, launches) != launched {
		t.Fatalf("replay with another advance: %d %s", code, stderr)
	}
}

// addThirdHolder adds a third card of group, held by a third client, to a combined harness.
func addThirdHolder(t *testing.T, session *remote.Session, group string) (*remote.Session, api.Task) {
	t.Helper()
	return addRemoteHolderCardAs(t, session, group, "host-c", "remote-review-three", "review-execution-three")
}

// createRemotePlan sends plan until it is created, confirming as each holder every joint
// publication a send waits for. holders maps each held task to its holder.
func createRemotePlan(t *testing.T, session *remote.Session, plan board.ReviewPlan, holders map[string]*remote.Session) {
	t.Helper()
	publication := regexp.MustCompile(`review-[0-9a-f]{64}`)
	for attempt := 0; attempt < 3; attempt++ {
		_, err := sendReviewPlan(t.Context(), session, plan)
		if err == nil {
			return
		}
		ids := publication.FindAllString(err.Error(), -1)
		if len(ids) == 0 {
			t.Fatalf("attempt %d: %v", attempt, err)
		}
		for _, id := range ids {
			for task, holder := range holders {
				if _, err := holder.ConfirmReviewPublication(t.Context(), id, task); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	t.Fatal("plan not created")
}

// TestRemoteReviewPlanOfThreeHoldersWithUnorderedMembers creates a plan whose batch lists the
// cards of three clients out of order. Once both other holders confirmed the joint publication,
// the same request creates the plan.
func TestRemoteReviewPlanOfThreeHoldersWithUnorderedMembers(t *testing.T) {
	const group = "20261202-three-holder-group"
	remoteHarnessGroup = group
	t.Cleanup(func() { remoteHarnessGroup = "" })
	session, task, args, _ := remoteCombinedHarness(t, nil)
	two, second := addRemoteHolderCard(t, session, group)
	three, third := addThirdHolder(t, session, group)
	base, head := args[10], args[11]
	ids := []string{task.TaskID, second.TaskID, third.TaskID}
	if slices.IsSorted(ids) {
		t.Fatalf("fixture members are in order: %v", ids)
	}
	plan := board.ReviewPlan{Schema: 1, PlanID: "three-plan", Author: "coordinator", Basis: "three holders", CWD: "project:" + session.Info.ID, ReportLanguage: "en", TaskIDs: ids,
		Batches: []board.ReviewPlanBatch{{BatchID: "three-batch", TaskIDs: ids, Base: base, TargetCommit: head, Requirements: map[string]string{"PMQA": "required", "Security": "required"}}}}
	createRemotePlan(t, session, plan, map[string]*remote.Session{second.TaskID: two, third.TaskID: three})
	var recorded board.ReviewBatch
	if err := readRemoteResource(t.Context(), session, "batches", "three-batch", &recorded); err != nil {
		t.Fatal(err)
	}
	if recorded.PlanID != "three-plan" || len(recorded.TaskIDs) != 3 {
		t.Fatalf("batch %+v", recorded)
	}
}

// TestRemoteCombinedReviewAdvancesWithoutAnExcludedMember plans a batch of three cards held by
// three clients; the third card then leaves to trash/ with a member exclusion. A combined review
// with an advance file that names only the two remaining cards advances the batch once, launches
// once, and publishes both runs to both remaining cards.
func TestRemoteCombinedReviewAdvancesWithoutAnExcludedMember(t *testing.T) {
	const group = "20261202-excluded-advance-group"
	remoteHarnessGroup = group
	t.Cleanup(func() { remoteHarnessGroup = "" })
	session, task, args, launches := remoteCombinedHarness(t, nil)
	holder, second := addRemoteHolderCard(t, session, group)
	three, third := addThirdHolder(t, session, group)
	repo, base, head := args[9], args[10], args[11]
	ids := []string{task.TaskID, second.TaskID, third.TaskID}
	plan := board.ReviewPlan{Schema: 1, PlanID: "excluded-plan", Author: "coordinator", Basis: "excluded advance", CWD: "project:" + session.Info.ID, ReportLanguage: "en", TaskIDs: ids,
		Batches: []board.ReviewPlanBatch{{BatchID: "combined-batch", TaskIDs: ids, Base: base, TargetCommit: head, Requirements: map[string]string{"PMQA": "required", "Security": "required"}}}}
	createRemotePlan(t, session, plan, map[string]*remote.Session{second.TaskID: holder, third.TaskID: three})
	credential, found, err := three.Credential(third.TaskID)
	if err != nil || !found {
		t.Fatalf("third credential: %v %v", found, err)
	}
	if _, err := three.Project.Move(t.Context(), "", third.TaskID, api.Move{State: "trash", Result: "trashed", Reason: "left the group", Decision: "test fixture"}, credential.Claim()); err != nil {
		t.Fatal(err)
	}
	next := commitFile(t, repo, "fix.txt", "fix", "fix")
	advance := filepath.Join(t.TempDir(), "advance.json")
	if err := os.WriteFile(advance, []byte(`{"previous_target":"`+head+`","target":"`+next+`","reason":"retarget","deliveries":{"`+next+`":"`+task.TaskID+`"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	combined := []string{"codex", "--task", task.TaskID, "--task", second.TaskID, "--run-id", "combined", "--batch-id", "combined-batch", "--advance-file", advance, repo, base, next, "PMQA+Security", "Frozen remote task"}
	confirmRemoteAttempts(t, session, holder, second.TaskID, combined, launches, "combined-pmqa", "combined-security")
	if launchCount(t, launches) != 1 {
		t.Fatalf("launches=%d", launchCount(t, launches))
	}
	for _, id := range []string{"combined-pmqa", "combined-security"} {
		var run board.ReviewRun
		if err := readRemoteResource(t.Context(), session, "runs", id, &run); err != nil {
			t.Fatal(err)
		}
		if run.ExecutionStatus != "ok" || run.Commit != next || !run.Published[task.TaskID] || !run.Published[second.TaskID] || run.Published[third.TaskID] {
			t.Fatalf("%s: %+v", id, run)
		}
	}
	var batch board.ReviewBatch
	if err := readRemoteResource(t.Context(), session, "batches", "combined-batch", &batch); err != nil {
		t.Fatal(err)
	}
	if batch.TargetCommit != next || len(batch.Advances) != 1 {
		t.Fatalf("batch %+v", batch)
	}
}
