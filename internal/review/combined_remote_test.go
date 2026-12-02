//go:build unix

package review

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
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
	// locks that run alone, still recovers it.
	for _, item := range []struct{ id, role string }{{"combined-pmqa", "PMQA"}, {"combined-security", "Security"}} {
		single := append([]string(nil), args...)
		single[4], single[12] = item.id, item.role
		if code, _, stderr := captureRun(t, single); code != 0 || launchCount(t, launches) != 1 {
			t.Fatalf("%s single-role replay: %d launches=%d %s", item.id, code, launchCount(t, launches), stderr)
		}
	}
}

func TestRemoteCombinedReviewResumesAPreparedPMQARun(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	session, task, args, launches := remoteCombinedHarness(t, &fail)
	// The Security prepare fails after the PMQA run was prepared; no reviewer starts.
	if code, _, stderr := captureRun(t, args); code == 0 || launchCount(t, launches) != 0 {
		t.Fatalf("%d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	raw, err := session.Project.ReviewResource(t.Context(), "runs", "combined-pmqa")
	if err != nil {
		t.Fatal(err)
	}
	var run board.ReviewRun
	if err := json.Unmarshal(raw, &run); err != nil || run.Phase != "prepared" {
		t.Fatalf("PMQA run %+v: %v", run, err)
	}
	// The same run ID resumes the prepared PMQA run with one reviewer launch.
	fail.Store(false)
	if code, _, stderr := captureRun(t, args); code != 0 || launchCount(t, launches) != 1 {
		t.Fatalf("resume: %d launches=%d %s", code, launchCount(t, launches), stderr)
	}
	requireRemoteCombinedRuns(t, session, task)
}
