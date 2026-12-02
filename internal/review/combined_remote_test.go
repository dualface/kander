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

func TestRemoteCombinedReviewRefusesALonePreparedPMQARun(t *testing.T) {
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
	// The same run ID is refused with status 2 and starts no reviewer, even once the service
	// accepts the Security prepare again.
	fail.Store(false)
	code, _, stderr := captureRun(t, args)
	if code != 2 || launchCount(t, launches) != 0 || !strings.Contains(stderr, "combined review run combined-pmqa exists but combined-security does not") {
		t.Fatalf("retry: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	// The recovery the message gives: a single-role review of the lone run records it as
	// interrupted without a launch, and a combined review with a new run ID runs once.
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
	other, err := client.New(session.ServerURL, "host-b")
	if err != nil {
		t.Fatal(err)
	}
	holder := &remote.Session{Client: other, Project: other.Project(session.Info.ID), Info: session.Info, ServerURL: session.ServerURL, Home: t.TempDir()}
	second, err := holder.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "remote-review-two", Title: "Remote review two", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(second.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	if second, err = holder.Project.PutDocument(t.Context(), "", second.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: second.Revision}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Project.Move(t.Context(), "", second.TaskID, api.Move{State: "todo"}, nil); err != nil {
		t.Fatal(err)
	}
	grant, err := holder.Project.Claim(t.Context(), "", second.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: other.ClientID(), ExecutionID: "review-execution-two", Owner: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.SaveCredential(remote.Credential{ServerURL: session.ServerURL, ClientID: other.ClientID(), ProjectID: session.Info.ID, TaskID: second.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}); err != nil {
		t.Fatal(err)
	}
	args = append(args[:3:3], append([]string{"--task", second.TaskID}, args[3:]...)...)
	runExists := func(id string) bool {
		t.Helper()
		_, err := session.Project.ReviewResource(t.Context(), "runs", id)
		if err != nil && !api.IsCode(err, api.CodeNotFound) {
			t.Fatal(err)
		}
		return err == nil
	}
	// Until the reviewer launches, every attempt waits for one prepare confirmation and writes no
	// run; the publication of both runs then waits for the holder as for any joint review.
	publication := regexp.MustCompile(`review-[0-9a-f]{64}`)
	beforeLaunch, done := 0, false
	for attempt := 0; attempt < 8 && !done; attempt++ {
		code, _, stderr := captureRun(t, args)
		if code == 0 {
			done = true
			break
		}
		if launchCount(t, launches) == 0 {
			if runExists("combined-pmqa") || runExists("combined-security") {
				t.Fatalf("attempt %d wrote a run before both confirmations: %d %s", attempt, code, stderr)
			}
			beforeLaunch++
		}
		ids := publication.FindAllString(stderr, -1)
		if len(ids) == 0 {
			t.Fatalf("attempt %d: %d %s", attempt, code, stderr)
		}
		for _, id := range ids {
			if _, err := holder.ConfirmReviewPublication(t.Context(), id, second.TaskID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !done || beforeLaunch != 2 || launchCount(t, launches) != 1 {
		t.Fatalf("done=%v waits before launch=%d launches=%d", done, beforeLaunch, launchCount(t, launches))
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
