package servicecmd

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

// envWorkerHost is a host with an installed, running worker service whose worker.json then
// records env.
func envWorkerHost(t *testing.T, env remote.WorkerRecord) *workerHost {
	t.Helper()
	h := newWorkerHost(t)
	if _, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{}); err != nil {
		t.Fatal(err)
	}
	env.Version, env.PID, env.Managed, env.StartedAt = "v", 4242, true, time.Now()
	if err := remote.WriteWorkerRecord(h.home, env); err != nil {
		t.Fatal(err)
	}
	return h
}

// statusJSON runs kander service status worker --json and returns the worker item.
func statusJSON(t *testing.T) map[string]any {
	t.Helper()
	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(NewCommand(), "status", "worker", "--json") })
	if code != 0 {
		t.Fatalf("code=%d\n%s\n%s", code, stdout, stderr)
	}
	var result struct {
		Services []map[string]any `json:"services"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil || len(result.Services) != 1 {
		t.Fatalf("%v\n%s", err, stdout)
	}
	return result.Services[0]
}

func statusText(t *testing.T) string {
	t.Helper()
	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(NewCommand(), "status", "worker") })
	if code != 0 {
		t.Fatalf("code=%d\n%s\n%s", code, stdout, stderr)
	}
	return stdout
}

func warningsOf(t *testing.T, item map[string]any) []string {
	t.Helper()
	raw, _ := item["warnings"].([]any)
	var out []string
	for _, w := range raw {
		out = append(out, w.(string))
	}
	return out
}

func TestStatusReportsTheWorkerEnvironment(t *testing.T) {
	resolved := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	attempted := resolved.Add(15 * time.Minute)
	envWorkerHost(t, remote.WorkerRecord{EnvSource: remote.WorkerEnvLoginShell, EnvResolvedAt: resolved, EnvAttemptedAt: attempted, EnvError: "login shell exited with status 1"})
	text := statusText(t)
	for _, want := range []string{"login_shell", resolved.Local().Format(time.RFC3339), attempted.Local().Format(time.RFC3339), "the last refresh of the user environment failed", "login shell exited with status 1"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	item := statusJSON(t)
	if item["env_source"] != "login_shell" || item["env_error"] != "login shell exited with status 1" {
		t.Fatalf("item=%v", item)
	}
	for key, want := range map[string]time.Time{"env_resolved_at": resolved, "env_attempted_at": attempted} {
		got, err := time.Parse(time.RFC3339Nano, item[key].(string))
		if err != nil || !got.Equal(want) {
			t.Fatalf("%s=%v (%v), want %v", key, item[key], err, want)
		}
	}
	warnings := warningsOf(t, item)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "still uses the environment from") {
		t.Fatalf("warnings=%q", warnings)
	}
}

func TestStatusEnvironmentWarnings(t *testing.T) {
	attempted := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		env      remote.WorkerRecord
		warnings int
		text     string
	}{
		"first resolution": {env: remote.WorkerRecord{EnvSource: remote.WorkerEnvInherited}, text: "resolving the user environment"},
		"scan path":        {env: remote.WorkerRecord{EnvSource: remote.WorkerEnvScanPath, EnvAttemptedAt: attempted, EnvError: "timed out"}, warnings: 1, text: "did not get the user environment"},
		"inherited":        {env: remote.WorkerRecord{EnvSource: remote.WorkerEnvInherited, EnvAttemptedAt: attempted, EnvError: "timed out"}, warnings: 1, text: "did not get the user environment"},
		"snapshot": {env: remote.WorkerRecord{EnvSource: remote.WorkerEnvSnapshot, EnvAttemptedAt: attempted, EnvError: "timed out",
			EnvSnapshotRecordedAt: attempted.Add(-time.Hour), EnvSnapshotCommand: "doctor"}, warnings: 1, text: "by kander doctor"},
		"snapshot while resolving": {env: remote.WorkerRecord{EnvSource: remote.WorkerEnvSnapshot, EnvSnapshotCommand: "doctor"}, text: "resolving the user environment"},
		"older worker":             {env: remote.WorkerRecord{}},
	} {
		t.Run(name, func(t *testing.T) {
			envWorkerHost(t, tc.env)
			item := statusJSON(t)
			if warnings := warningsOf(t, item); len(warnings) != tc.warnings {
				t.Fatalf("warnings=%q", warnings)
			}
			text := statusText(t)
			if tc.text != "" && !strings.Contains(text, tc.text) {
				t.Fatalf("text lacks %q:\n%s", tc.text, text)
			}
			if tc.env.EnvSource == "" {
				for _, key := range []string{"env_source", "env_resolved_at", "env_attempted_at", "env_error"} {
					if _, found := item[key]; found {
						t.Errorf("an older worker has no %s: %v", key, item)
					}
				}
				if strings.Contains(text, "environment") {
					t.Errorf("an older worker shows no environment line:\n%s", text)
				}
			}
			if tc.env.EnvAttemptedAt.IsZero() {
				if _, found := item["env_attempted_at"]; found {
					t.Errorf("env_attempted_at is absent while the first resolution runs: %v", item)
				}
			}
		})
	}
}
