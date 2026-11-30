package launch

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/dualface/kander/v2/api"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/remote"
)

func readLaunchDiagnostic(t *testing.T, service *remote.Session, task string) remote.LaunchFailureRecord {
	t.Helper()
	root, err := service.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(root, "launch-failures", task))
	if err != nil || len(entries) != 1 {
		t.Fatalf("diagnostics: %v %v", entries, err)
	}
	data, err := os.ReadFile(filepath.Join(root, "launch-failures", task, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	var record remote.LaunchFailureRecord
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	return record
}
func TestRemoteLaunchFailureDiagnosticOutcomes(t *testing.T) {
	for _, mode := range []string{"rolled_back", "unresolved", "rollback_failed"} {
		t.Run(mode, func(t *testing.T) {
			skipOnWindows(t)
			cfg, service, task, _, _ := remoteLifecycleFixture(t, "diagnostics-"+strings.ReplaceAll(mode, "_", "-"))
			launcher := renameRetryAgent(t, cfg)
			if mode == "rollback_failed" {
				t.Setenv("KANBAN_TMUX_KILL_FAIL", "1")
			}
			agent := "claude"
			if mode == "unresolved" {
				agent = "devin"
				launcher = "tmux"
				lateDiscoveryFailure(t, func() {
					credential, found, err := service.Credential(task.TaskID)
					if err != nil || !found {
						t.Fatalf("credential: %v", err)
					}
					current, err := service.Project.Show(t.Context(), task.TaskID)
					if err != nil {
						t.Fatal(err)
					}
					_, err = service.Project.PutDocument(t.Context(), "progress", task.TaskID, documentForDiagnostic(current.Revision), credential.Claim())
					if err != nil {
						t.Fatal(err)
					}
				})
			}
			_, err := StartRemote(agent, launcher, task.TaskID)
			var diagnostic *diagnosticFailure
			if !errors.As(err, &diagnostic) || diagnostic.path == "" {
				t.Fatalf("diagnostic error: %v", err)
			}
			record := readLaunchDiagnostic(t, service, task.TaskID)
			if record.Outcome != mode || record.TaskID != task.TaskID || record.ExecutionID == "" || record.Generation != 1 || record.Verb != "start" || record.Takeover || record.KanderVersion == "" {
				t.Fatalf("record: %+v", record)
			}
			if mode != "unresolved" && (record.Screen.Text != "TRUST_DIALOG" || strings.Contains(record.Error, "TRUST_DIALOG") || record.Phase != phaseRenameReady || record.Code != "launch.pane_ready_blocked") {
				t.Fatalf("rollback summary: %+v", record)
			}
		})
	}
}

func TestRemoteLaunchDiagnosticWriteFailureOnlyWarns(t *testing.T) {
	skipOnWindows(t)
	cfg, service, task, _, _ := remoteLifecycleFixture(t, "diagnostic-write-failure")
	launcher := renameRetryAgent(t, cfg)
	root, err := service.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "launch-failures"), []byte("obstruction"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := StartRemote("claude", launcher, task.TaskID)
	var diagnostic *diagnosticFailure
	if !errors.As(err, &diagnostic) || diagnostic.path != "" || len(result.Warnings) != 1 {
		t.Fatalf("write failure result=%+v error=%v", result, err)
	}
	current, err := service.Project.Show(t.Context(), task.TaskID)
	if err != nil || current.State != "todo" {
		t.Fatalf("write failure changed rollback: %+v %v", current, err)
	}
}

func TestRemoteLaunchDiagnosticJSONNotice(t *testing.T) {
	skipOnWindows(t)
	cfg, service, task, _, _ := remoteLifecycleFixture(t, "diagnostic-json")
	launcher := renameRetryAgent(t, cfg)
	status, out, stderr := commandtest.Capture(func() int {
		return RunStartRemote([]string{"--json", "--agent", "claude", "--launcher", launcher, task.TaskID})
	})
	if status != 1 || out != "" {
		t.Fatalf("JSON status=%d stderr=%q output=%s", status, stderr, out)
	}
	var object struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
		Notices []struct{ Code, Message string } `json:"notices"`
	}
	if err := json.Unmarshal([]byte(stderr), &object); err != nil {
		t.Fatal(err)
	}
	if object.Error.Code != "failed" {
		t.Fatalf("error fields changed: %s", out)
	}
	found := false
	for _, notice := range object.Notices {
		if notice.Code == "launch_diagnostics" {
			found = strings.Contains(notice.Message, "launch.pane_ready_blocked") && strings.Contains(notice.Message, service.Home)
		}
	}
	if !found {
		t.Fatalf("missing JSON diagnostics: %s", out)
	}
}

func TestRollbackReasonExcludesScreen(t *testing.T) {
	skipOnWindows(t)
	previous := remoteFixtureMiddleware
	t.Cleanup(func() { remoteFixtureMiddleware = previous })
	var reason string
	remoteFixtureMiddleware = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/execution") {
				// Read through a tee so the service receives exactly the same request.
				captureRollbackReason(r, &reason)
			}
			next.ServeHTTP(w, r)
		})
	}
	cfg, service, task, _, _ := remoteLifecycleFixture(t, "diagnostic-server-reason")
	launcher := renameRetryAgent(t, cfg)
	if _, err := StartRemote("claude", launcher, task.TaskID); err == nil {
		t.Fatal("expected failure")
	}
	record, found, err := board.CurrentExecution(service.Info.BoardPath, task.TaskID)
	if err != nil || !found || record.Failure != reason || strings.Contains(record.Failure, "TRUST_DIALOG") {
		t.Fatalf("server failure: %+v %t %v", record, found, err)
	}
	if !strings.Contains(reason, "launch.pane_ready_blocked (rename-ready)") || strings.Contains(reason, "TRUST_DIALOG") || len(reason) > 300 {
		t.Fatalf("rollback reason: %s", reason)
	}
}

func documentForDiagnostic(revision uint64) api.Document {
	return api.Document{Path: "progress.md", Text: "executor progress", ExpectedRevision: revision}
}
func captureRollbackReason(r *http.Request, reason *string) {
	data, _ := io.ReadAll(r.Body)
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(data))
	var update api.ExecutionUpdate
	if json.Unmarshal(data, &update) == nil && update.Action == api.ExecutionRollback {
		*reason = update.Reason
	}
}

func requireNoLaunchDiagnostic(t *testing.T, service *remote.Session, task string) {
	t.Helper()
	root, err := service.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "launch-failures", task)); !os.IsNotExist(err) {
		t.Fatalf("unexpected launch diagnostic: %v", err)
	}
}

func TestRemoteWorkspaceFailureHasNoLaunchDiagnostic(t *testing.T) {
	skipOnWindows(t)
	previous := remoteFixtureMiddleware
	t.Cleanup(func() { remoteFixtureMiddleware = previous })
	var reason string
	remoteFixtureMiddleware = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/execution") {
				data, _ := io.ReadAll(r.Body)
				_ = r.Body.Close()
				r.Body = io.NopCloser(bytes.NewReader(data))
				var update api.ExecutionUpdate
				if json.Unmarshal(data, &update) == nil {
					if update.Action == api.ExecutionWorkspace {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusBadRequest)
						_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeInvalidRequest, Message: "workspace refused"})
						return
					}
					if update.Action == api.ExecutionRollback {
						reason = update.Reason
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
	f := newStartBaseFixture(t)
	task := f.todo(t, "diagnostic-workspace-failure", "- INTEGRATION_TARGET: v2")
	_, err := StartRemote("claude", "tmux", task.TaskID)
	if err == nil {
		t.Fatal("workspace failure succeeded")
	}
	if reason != "" {
		t.Fatalf("workspace rollback reason: %s", reason)
	}
	requireNoLaunchDiagnostic(t, f.session, task.TaskID)
	current, err := f.session.Project.Show(t.Context(), task.TaskID)
	if err != nil || current.State != "todo" {
		t.Fatalf("workspace rollback: %+v %v", current, err)
	}
}
