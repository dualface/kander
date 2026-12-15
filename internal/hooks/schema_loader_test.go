package hooks

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

func TestDefaultUserHooksDir(t *testing.T) {
	dir, err := DefaultUserHooksDir()
	if err != nil {
		t.Fatalf("DefaultUserHooksDir: %v", err)
	}
	if filepath.Base(dir) != HooksDirName {
		t.Fatalf("DefaultUserHooksDir = %q, want base %q", dir, HooksDirName)
	}
}

func TestSchemaValidationRules(t *testing.T) {
	dir := t.TempDir()
	secretPath := filepath.Join(dir, "hook.secret")
	if err := os.WriteFile(secretPath, []byte("top-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	validWebhook := `{
		"schema_version": 1,
		"name": "notify-slack",
		"display_name": "Notify Slack",
		"mode": "webhook",
		"match": {
			"events": ["task.moved", "review.*"],
			"projects": ["kander"],
			"states": ["review", "done"],
			"prev_states": ["working"],
			"exclude_sources": ["automation-bot"]
		},
		"concurrency": 2,
		"max_hop": 6,
		"webhook": {
			"url": "https://hooks.example.com/services/${SLACK_TOKEN}",
			"method": "POST",
			"headers": {"Authorization": "Bearer ${API_TOKEN}"},
			"timeout": "15s",
			"signing": {"secret_file": "{def_dir}/hook.secret"}
		},
		"retry": {
			"max_attempts": 5,
			"initial_backoff": "2s",
			"max_backoff": "2m"
		}
	}`
	def, err := ParseDefinition(filepath.Join(dir, "notify-slack.json"), "notify-slack", dir, []byte(validWebhook), LoadOptions{Role: HostRoleServer})
	if err != nil {
		t.Fatalf("valid webhook rejected: %v", err)
	}
	if !def.IsEnabled() || !def.IsIgnoreSelf() || def.EffectiveConcurrency() != 2 || def.EffectiveMaxHop() != 6 {
		t.Fatalf("unexpected effective defaults: %+v", def)
	}

	cases := []struct {
		name      string
		expected  string
		role      HostRole
		allowExec bool
		body      string
		wantSub   string
		forbidSub string
	}{
		{
			name:     "unknown_field_rejected",
			expected: "bad",
			role:     HostRoleServer,
			body:     `{"schema_version":1,"name":"bad","mode":"webhook","extra":1,"match":{"events":["task.moved"]},"webhook":{"url":"https://example.com"}}`,
			wantSub:  "unknown field",
		},
		{
			name:     "trailing_json_rejected",
			expected: "bad",
			role:     HostRoleServer,
			body:     `{"schema_version":1,"name":"bad","mode":"webhook","match":{"events":["task.moved"]},"webhook":{"url":"https://example.com"}}{}`,
			wantSub:  "trailing JSON",
		},
		{
			name:     "invalid_name_rejected",
			expected: "Bad_Name",
			role:     HostRoleServer,
			body:     `{"schema_version":1,"name":"Bad_Name","mode":"webhook","match":{"events":["task.moved"]},"webhook":{"url":"https://example.com"}}`,
			wantSub:  "must match",
		},
		{
			name:     "filename_mismatch_rejected",
			expected: "other",
			role:     HostRoleServer,
			body:     `{"schema_version":1,"name":"bad","mode":"webhook","match":{"events":["task.moved"]},"webhook":{"url":"https://example.com"}}`,
			wantSub:  "does not match file name",
		},
		{
			name:     "invalid_event_filter_rejected",
			expected: "bad",
			role:     HostRoleServer,
			body:     `{"schema_version":1,"name":"bad","mode":"webhook","match":{"events":["nonexistent.event"]},"webhook":{"url":"https://example.com"}}`,
			wantSub:  "invalid event filter",
		},
		{
			name:     "servers_rejected_on_server_role",
			expected: "bad",
			role:     HostRoleServer,
			body:     `{"schema_version":1,"name":"bad","mode":"webhook","match":{"events":["task.moved"],"servers":["http://127.0.0.1:7878"]},"webhook":{"url":"https://example.com"}}`,
			wantSub:  "match.servers is not allowed for server hooks",
		},
		{
			name:      "exec_disabled_on_server_by_default",
			expected:  "bad",
			role:      HostRoleServer,
			allowExec: false,
			body:      `{"schema_version":1,"name":"bad","mode":"exec","match":{"events":["task.moved"]},"exec":{"command":["echo","hi"]}}`,
			wantSub:   "exec hooks are disabled by server policy",
		},
		{
			name:      "cwd_project_rejected_on_server",
			expected:  "bad",
			role:      HostRoleServer,
			allowExec: true,
			body:      `{"schema_version":1,"name":"bad","mode":"exec","match":{"events":["task.moved"]},"exec":{"command":["echo","hi"],"cwd":"project"}}`,
			wantSub:   `exec.cwd "project" is not allowed for server hooks`,
		},
		{
			name:      "def_dir_traversal_rejected_with_hook_wording",
			expected:  "bad",
			role:      HostRoleWorker,
			body:      `{"schema_version":1,"name":"bad","mode":"exec","match":{"events":["task.moved"]},"exec":{"command":["{def_dir}/../escape.sh"]}}`,
			wantSub:   "hook definition directory",
			forbidSub: "agent definition directory",
		},
		{
			name:     "reserved_webhook_header_kander",
			expected: "bad",
			role:     HostRoleServer,
			body:     `{"schema_version":1,"name":"bad","mode":"webhook","match":{"events":["task.moved"]},"webhook":{"url":"https://example.com","headers":{"Kander-Event-Hop":"0"}}}`,
			wantSub:  "reserved header",
		},
		{
			name:     "reserved_webhook_header_content_type",
			expected: "bad",
			role:     HostRoleServer,
			body:     `{"schema_version":1,"name":"bad","mode":"webhook","match":{"events":["task.moved"]},"webhook":{"url":"https://example.com","headers":{"content-type":"text/plain"}}}`,
			wantSub:  "reserved header",
		},
		{
			name:     "reserved_exec_env_event_source",
			expected: "bad",
			role:     HostRoleWorker,
			body:     `{"schema_version":1,"name":"bad","mode":"exec","match":{"events":["task.moved"]},"exec":{"command":["echo"],"env":{"KANDER_EVENT_SOURCE":"spoof"}}}`,
			wantSub:  "reserved variable",
		},
		{
			name:     "reserved_exec_env_execution_id",
			expected: "bad",
			role:     HostRoleWorker,
			body:     `{"schema_version":1,"name":"bad","mode":"exec","match":{"events":["task.moved"]},"exec":{"command":["echo"],"env":{"KANDER_EXECUTION_ID":"x-1"}}}`,
			wantSub:  "reserved variable",
		},
		{
			name:     "reserved_exec_env_managed",
			expected: "bad",
			role:     HostRoleWorker,
			body:     `{"schema_version":1,"name":"bad","mode":"exec","match":{"events":["task.moved"]},"exec":{"command":["echo"],"env":{"KANDER_MANAGED":"1"}}}`,
			wantSub:  "reserved variable",
		},
		{
			name:     "signing_both_env_and_file_rejected",
			expected: "bad",
			role:     HostRoleServer,
			body:     `{"schema_version":1,"name":"bad","mode":"webhook","match":{"events":["task.moved"]},"webhook":{"url":"https://example.com","signing":{"secret_env":"SEC","secret_file":"{def_dir}/hook.secret"}}}`,
			wantSub:  "exactly one of secret_env or secret_file",
		},
		{
			name:     "webhook_retry_on_exit_codes_rejected",
			expected: "bad",
			role:     HostRoleServer,
			body:     `{"schema_version":1,"name":"bad","mode":"webhook","match":{"events":["task.moved"]},"webhook":{"url":"https://example.com"},"retry":{"retry_on_exit_codes":[75]}}`,
			wantSub:  "only allowed when mode is",
		},
		{
			name:     "non_http_webhook_scheme_rejected",
			expected: "bad",
			role:     HostRoleServer,
			body:     `{"schema_version":1,"name":"bad","mode":"webhook","match":{"events":["task.moved"]},"webhook":{"url":"file:///etc/passwd"}}`,
			wantSub:  "must be an http or https URL",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseDefinition(filepath.Join(dir, tc.expected+".json"), tc.expected, dir, []byte(tc.body), LoadOptions{
				Role:           tc.role,
				AllowExecHooks: tc.allowExec,
			})
			if err == nil {
				t.Fatalf("expected validation error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
			if tc.forbidSub != "" && strings.Contains(err.Error(), tc.forbidSub) {
				t.Fatalf("error %q must not contain %q", err.Error(), tc.forbidSub)
			}
		})
	}

	// Worker role accepts exec + cwd:"project" + match.servers.
	workerExec := `{
		"schema_version": 1,
		"name": "local-sync",
		"mode": "exec",
		"match": {
			"events": ["task.moved"],
			"servers": ["http://127.0.0.1:7878/"]
		},
		"exec": {
			"command": ["{def_dir}/run.sh", "{task_id}"],
			"cwd": "project",
			"stdin": "event_json",
			"timeout": "10s"
		},
		"retry": {"max_attempts": 2, "retry_on_exit_codes": [75]}
	}`
	if _, err := ParseDefinition(filepath.Join(dir, "local-sync.json"), "local-sync", dir, []byte(workerExec), LoadOptions{Role: HostRoleWorker}); err != nil {
		t.Fatalf("valid worker exec hook rejected: %v", err)
	}
}

func TestSecretFilePermissionsAndSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file mode and symlink checks")
	}
	dir := t.TempDir()

	// Overly permissive mode 0644 must fail.
	badPerm := filepath.Join(dir, "wide.secret")
	if err := os.WriteFile(badPerm, []byte("secret-value\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(badPerm, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifySecretFile(dir, "{def_dir}/wide.secret"); err == nil || !strings.Contains(err.Error(), "overly permissive") {
		t.Fatalf("expected overly permissive error for 0644 secret_file, got %v", err)
	}
	if _, err := VerifySecretFile(dir, badPerm); err == nil || !strings.Contains(err.Error(), "overly permissive") {
		t.Fatalf("expected overly permissive error for absolute 0644 secret_file, got %v", err)
	}

	// Mode 0600 succeeds for both {def_dir} and absolute paths.
	good := filepath.Join(dir, "good.secret")
	if err := os.WriteFile(good, []byte("my-signing-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifySecretFile(dir, "{def_dir}/good.secret"); err != nil {
		t.Fatalf("0600 {def_dir} secret_file failed: %v", err)
	}
	got, err := ReadSecretFile(dir, good)
	if err != nil {
		t.Fatalf("ReadSecretFile absolute 0600 failed: %v", err)
	}
	if got != "my-signing-key" {
		t.Fatalf("ReadSecretFile = %q, want %q", got, "my-signing-key")
	}

	// Symlink secret_file must be refused.
	sym := filepath.Join(dir, "sym.secret")
	if err := os.Symlink(good, sym); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifySecretFile(dir, "{def_dir}/sym.secret"); err == nil {
		t.Fatal("expected symlink secret_file to be rejected")
	}
}

func TestRegistryHotReloadAndFaultIsolation(t *testing.T) {
	base := t.TempDir()
	hooksDir := filepath.Join(base, "hooks")

	reg := NewRegistry(base, hooksDir, LoadOptions{Role: HostRoleServer})
	// Missing hooks dir is empty without error.
	if reps := reg.Load(); len(reps) != 0 {
		t.Fatalf("missing dir reports = %+v, want empty", reps)
	}
	if changed, _ := reg.ReloadIfChanged(); changed {
		t.Fatal("ReloadIfChanged reported change when directory stayed absent")
	}

	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}
	goodJSON := `{"schema_version":1,"name":"good","mode":"webhook","match":{"events":["task.moved"]},"webhook":{"url":"https://example.com/hook"}}`
	if err := os.WriteFile(filepath.Join(hooksDir, "good.json"), []byte(goodJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooksDir, "broken.json"), []byte(`{"schema_version":1,"name":"broken"`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Non-JSON helper file must be ignored cleanly.
	if err := os.WriteFile(filepath.Join(hooksDir, "helper.sh"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(hooksDir, "good.json"), filepath.Join(hooksDir, "linked.json")); err != nil {
			t.Fatal(err)
		}
	}

	changed, reports := reg.ReloadIfChanged()
	if !changed {
		t.Fatal("expected ReloadIfChanged to detect newly added hooks")
	}
	if _, ok := reg.Lookup("good"); !ok {
		t.Fatalf("good hook should remain active despite broken/symlink siblings; reports=%+v", reports)
	}
	if _, ok := reg.Lookup("broken"); ok {
		t.Fatal("broken hook must not be active")
	}
	if runtime.GOOS != "windows" {
		if _, ok := reg.Lookup("linked"); ok {
			t.Fatal("symlink hook must not be active")
		}
	}

	// Second rescan without file changes must report changed == false.
	if changed, _ := reg.ReloadIfChanged(); changed {
		t.Fatal("ReloadIfChanged reported change with identical files")
	}

	// Updating file size/mtime triggers hot reload.
	updatedJSON := `{"schema_version":1,"name":"good","display_name":"Good Updated","mode":"webhook","match":{"events":["task.*"]},"webhook":{"url":"https://example.com/v2"}}`
	p := filepath.Join(hooksDir, "good.json")
	if err := os.WriteFile(p, []byte(updatedJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(p, future, future)

	changed, _ = reg.ReloadIfChanged()
	if !changed {
		t.Fatal("ReloadIfChanged missed updated hook definition")
	}
	got, ok := reg.Lookup("good")
	if !ok || got.DisplayName != "Good Updated" {
		t.Fatalf("reloaded hook = %+v (ok=%v), want DisplayName='Good Updated'", got, ok)
	}
}

func TestMatcherAndLoopGuards(t *testing.T) {
	boolPtr := func(v bool) *bool { return &v }
	baseDef := Definition{
		Name:   "auto-sync",
		Mode:   ModeWebhook,
		MaxHop: 4,
		Match: MatchRule{
			Events:         []string{"task.moved", "review.*"},
			Projects:       []string{"kander"},
			Servers:        []string{"http://127.0.0.1:7878/"},
			States:         []string{"review", "done"},
			PrevStates:     []string{"working"},
			ExcludeSources: []string{"bot-ci"},
		},
	}
	baseEvent := api.Event{
		EventID:     "ep1:10",
		Seq:         10,
		Type:        api.EventTypeTaskMoved,
		ProjectID:   "p-123",
		ProjectName: "kander",
		State:       "review",
		PrevState:   "working",
		Source:      "api",
		Hop:         3,
	}

	if ok, reason := Matches(baseDef, "http://127.0.0.1:7878", baseEvent); !ok {
		t.Fatalf("expected baseEvent to match, got false (%s)", reason)
	}

	// Wildcard domain match.
	evReview := baseEvent
	evReview.Type = api.EventTypeReviewClosed
	if ok, reason := Matches(baseDef, "http://127.0.0.1:7878", evReview); !ok {
		t.Fatalf("expected review.* wildcard match, got false (%s)", reason)
	}

	// Disabled hook skips.
	disabled := baseDef.Clone()
	disabled.Enabled = boolPtr(false)
	if ok, _ := Matches(disabled, "http://127.0.0.1:7878", baseEvent); ok {
		t.Fatal("disabled hook must not match")
	}

	// Layer 1: ignore_self (default true) skips hook:<name>; false permits.
	selfEv := baseEvent
	selfEv.Source = "hook:auto-sync"
	if ok, _ := Matches(baseDef, "http://127.0.0.1:7878", selfEv); ok {
		t.Fatal("ignore_self default true must skip self-originated event")
	}
	allowSelf := baseDef.Clone()
	allowSelf.IgnoreSelf = boolPtr(false)
	if ok, reason := Matches(allowSelf, "http://127.0.0.1:7878", selfEv); !ok {
		t.Fatalf("ignore_self=false should allow self event, got false (%s)", reason)
	}

	// Layer 2: max_hop cutoff (hop >= max_hop skipped).
	hopEv := baseEvent
	hopEv.Hop = 4
	if ok, _ := Matches(baseDef, "http://127.0.0.1:7878", hopEv); ok {
		t.Fatal("hop == max_hop must be rejected")
	}

	// Layer 3: exclude_sources skips matching source.
	exclEv := baseEvent
	exclEv.Source = "bot-ci"
	if ok, _ := Matches(baseDef, "http://127.0.0.1:7878", exclEv); ok {
		t.Fatal("excluded source must be rejected")
	}

	// Project filter rejects empty-project host events and non-matching projects.
	hostEv := baseEvent
	hostEv.ProjectID = ""
	hostEv.ProjectName = ""
	if ok, _ := Matches(baseDef, "http://127.0.0.1:7878", hostEv); ok {
		t.Fatal("project-filtered hook must not match empty-project host event")
	}

	// State and prev_state mismatch.
	badState := baseEvent
	badState.State = "todo"
	if ok, _ := Matches(baseDef, "http://127.0.0.1:7878", badState); ok {
		t.Fatal("non-matching state must be rejected")
	}
	badPrev := baseEvent
	badPrev.PrevState = "todo"
	if ok, _ := Matches(baseDef, "http://127.0.0.1:7878", badPrev); ok {
		t.Fatal("non-matching prev_state must be rejected")
	}

	// Server mismatch.
	if ok, _ := Matches(baseDef, "http://127.0.0.1:9999", baseEvent); ok {
		t.Fatal("non-matching server must be rejected")
	}
}

func TestRegistryPerHookVersionsAcrossReloads(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "hooks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, url string, enabled bool) {
		t.Helper()
		body := fmt.Sprintf(`{
			"schema_version": 1, "name": %q, "enabled": %t, "mode": "webhook",
			"match": {"events": ["task.moved"]},
			"webhook": {"url": %q}
		}`, name, enabled, url)
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	write("hook-a", "https://example.com/a1", true)
	write("hook-off", "https://example.com/off", false)

	reg := NewRegistry(root, dir, LoadOptions{Role: HostRoleServer})
	v1 := reg.ActiveEnabledVersions()
	if len(v1) != 1 || v1["hook-a"] != 1 {
		t.Fatalf("v1 ActiveEnabledVersions = %v, want {hook-a:1}", v1)
	}

	write("hook-b", "https://example.com/b1", true)
	reg.Load()
	v2 := reg.ActiveEnabledVersions()
	if v2["hook-a"] != v1["hook-a"] || v2["hook-b"] <= v1["hook-a"] {
		t.Fatalf("v2 ActiveEnabledVersions = %v, want hook-a unchanged (%d) and hook-b newer", v2, v1["hook-a"])
	}

	write("hook-a", "https://example.com/a2", true)
	reg.Load()
	v3 := reg.ActiveEnabledVersions()
	if v3["hook-a"] <= v2["hook-a"] || v3["hook-b"] != v2["hook-b"] {
		t.Fatalf("v3 ActiveEnabledVersions = %v, want hook-a bumped and hook-b unchanged (%d)", v3, v2["hook-b"])
	}

	if err := os.Remove(filepath.Join(dir, "hook-a.json")); err != nil {
		t.Fatal(err)
	}
	reg.Load()
	if _, ok := reg.ActiveEnabledVersions()["hook-a"]; ok {
		t.Fatal("removed hook-a still present in ActiveEnabledVersions")
	}
	write("hook-a", "https://example.com/a2", true)
	reg.Load()
	v5 := reg.ActiveEnabledVersions()
	if v5["hook-a"] <= v3["hook-a"] || v5["hook-b"] != v2["hook-b"] {
		t.Fatalf("v5 ActiveEnabledVersions = %v, want re-added hook-a > %d and hook-b=%d", v5, v3["hook-a"], v2["hook-b"])
	}
}
