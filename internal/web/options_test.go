package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
)

type fakeOptionsBackend struct {
	Backend
	mu          sync.Mutex
	policy      config.PolicySnapshot
	policyErr   error
	writeErr    error
	writeCalls  int
	lastExpect  uint64
	lastValues  json.RawMessage
	onWrite     func()
	openErr     error
	projectRoot string
}

func (f *fakeOptionsBackend) OpenOptionsSession() (*menu.Session, error) {
	if f.openErr != nil {
		return nil, f.openErr
	}
	existing, _, _, _, err := config.LoadOptionsLayers()
	if err != nil {
		return nil, err
	}
	session, err := menu.NewSessionForTest(existing)
	if err != nil {
		return nil, err
	}
	loc, err := config.ResolveOverlayLocation(f.projectRoot)
	if err != nil {
		return nil, err
	}
	raw := map[string]any{}
	if loc.Exists {
		raw, err = config.ReadOverlayFile(loc.Path)
		if err != nil {
			return nil, err
		}
	}
	if err := session.AttachOverlay(loc, raw); err != nil {
		return nil, err
	}
	return session, nil
}

func (f *fakeOptionsBackend) OptionsPolicy(context.Context) (config.PolicySnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.policyErr != nil {
		return config.PolicySnapshot{}, f.policyErr
	}
	return f.policy, nil
}

func (f *fakeOptionsBackend) WriteOptionsPolicy(_ context.Context, expected uint64, values json.RawMessage) (config.PolicySnapshot, error) {
	f.mu.Lock()
	f.writeCalls++
	f.lastExpect = expected
	f.lastValues = append(json.RawMessage(nil), values...)
	hook := f.onWrite
	writeErr := f.writeErr
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	if writeErr != nil {
		return config.PolicySnapshot{}, writeErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.policy.Revision != expected {
		return config.PolicySnapshot{}, &api.Error{Status: http.StatusConflict, Code: api.CodePolicyRevisionConflict, Message: "policy changed"}
	}
	f.policy.Revision++
	f.policy.Values = append(json.RawMessage(nil), values...)
	f.policy.UpdatedAt = time.Now().UTC()
	return f.policy, nil
}

type optionsTestEnv struct {
	harness     *harness
	opts        *fakeOptionsBackend
	configPath  string
	overlayPath string
}

func setupOptionsEnv(t *testing.T, globalJSON, overlayJSON string, policy config.PolicySnapshot) *optionsTestEnv {
	t.Helper()
	home := t.TempDir()
	projectDir := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("KANDER_CLIENT_HOME", filepath.Join(home, ".kander-client"))
	configPath := filepath.Join(home, ".config", "kander", "config.json")
	t.Setenv(config.EnvConfig, configPath)
	t.Chdir(projectDir)

	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte(globalJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	overlayPath := filepath.Join(projectDir, ".kander-config.json")
	if overlayJSON != "" {
		if err := os.WriteFile(overlayPath, []byte(overlayJSON), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var opts *fakeOptionsBackend
	h := newHarnessWrapped(t, func(base *fakeBackend) Backend {
		opts = &fakeOptionsBackend{Backend: base, policy: policy, projectRoot: projectDir}
		return opts
	})
	h.login()
	return &optionsTestEnv{harness: h, opts: opts, configPath: configPath, overlayPath: overlayPath}
}

func (e *optionsTestEnv) put(body string) *http.Response {
	e.harness.t.Helper()
	return e.harness.do(http.MethodPut, "/api/options", body, map[string]string{
		"Content-Type": "application/json",
		csrfHeader:     e.harness.guard.csrfToken,
		"Origin":       e.harness.server.URL,
	})
}

func findField(t *testing.T, catalog optionsCatalog, id string) (optionField, bool) {
	t.Helper()
	for _, section := range catalog.Sections {
		for _, field := range section.Fields {
			if field.ID == id {
				return field, true
			}
		}
	}
	return optionField{}, false
}

func findSection(catalog optionsCatalog, id string) (optionSection, bool) {
	for _, section := range catalog.Sections {
		if section.ID == id {
			return section, true
		}
	}
	return optionSection{}, false
}

func baseGlobalConfigJSON(t *testing.T) string {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.AgentLanguage = "en"
	cfg.Launcher = "foreground"
	cfg.ExtendedLaunchTimeouts = false
	cfg.KanbanAgent = "claude"
	cfg.KanbanAgents = map[string]string{"frontier": "claude", "hard": "claude", "standard": "claude", "routine": "claude"}
	cfg.ChatAgent = "claude"
	cfg.ReviewMode = map[string]string{"large": "separate", "small": "separate"}
	cfg.Reviewers = map[string]map[string]string{
		"large": {"PMQA": "codex", "Security": "claude"},
		"small": {"PMQA": "codex", "Security": "claude"},
	}
	cfg.ReviewStages = map[string]map[string]string{
		"large": {"PMQA": "required", "Security": "auto"},
		"small": {"PMQA": "auto", "Security": "skip"},
	}
	cfg.Git.BranchMode = config.GitBranchModeMainDevelop
	cfg.Issue.ResultOnDone = config.IssueResultAsk
	doc, err := config.DocumentFromConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc["future_feature"] = map[string]any{"enabled": true, "nested": "keep-me"}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func samplePolicySnapshot() config.PolicySnapshot {
	updated := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	return config.PolicySnapshot{
		Epoch:     "ep-1",
		Revision:  3,
		UpdatedBy: "alice",
		UpdatedAt: updated,
		Values: json.RawMessage(`{
			"agent_language": "ja",
			"git": {"branch_mode": "main-only"},
			"issue": {"result_on_done": "auto"},
			"review_stages": {
				"large": {"PMQA": "required", "Security": "required"},
				"small": {"PMQA": "auto", "Security": "skip"}
			}
		}`),
	}
}

func TestOptionsGetGlobalAndProjectCatalog(t *testing.T) {
	overlay := `{"launcher": "auto", "review_mode": {"large": "combined"}}`
	env := setupOptionsEnv(t, baseGlobalConfigJSON(t), overlay, samplePolicySnapshot())

	var globalCatalog optionsCatalog
	resp := getJSON(t, env.harness, "/api/options?scope=global", &globalCatalog)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET global status = %d", resp.StatusCode)
	}
	if globalCatalog.Scope != "global" || globalCatalog.Project != "demo" {
		t.Fatalf("scope/project = %q/%q", globalCatalog.Scope, globalCatalog.Project)
	}
	if globalCatalog.PolicyBacked || globalCatalog.PolicyRevision != 0 || globalCatalog.Policy != (optionPolicyInfo{}) {
		t.Fatalf("global scope advertises project policy: %+v", globalCatalog.Policy)
	}
	if globalCatalog.Files.Global != env.configPath || globalCatalog.Files.Project != env.overlayPath || !globalCatalog.Files.ProjectExists {
		t.Fatalf("files = %+v", globalCatalog.Files)
	}
	sectionIDs := make([]string, 0, len(globalCatalog.Sections))
	for _, s := range globalCatalog.Sections {
		sectionIDs = append(sectionIDs, s.ID)
	}
	if !slices.Equal(sectionIDs, optionsSectionOrder) {
		t.Fatalf("sections = %v, want %v", sectionIDs, optionsSectionOrder)
	}
	if !slices.ContainsFunc(globalCatalog.Ignored, func(item optionIgnored) bool { return item.Path == "future_feature" }) {
		t.Fatalf("expected future_feature in ignored, got %+v", globalCatalog.Ignored)
	}
	if _, ok := findField(t, globalCatalog, "executor_code_mode"); !ok {
		t.Fatal("executor_code_mode missing in global scope")
	}
	for id, want := range map[string]string{"agent_language": "en", "git.branch_mode": "main-develop", "issue.result_on_done": "ask", "review_stages.large.Security": "auto", "language": "en"} {
		if field, ok := findField(t, globalCatalog, id); !ok || field.PolicyBacked || field.Source != "global" || field.Value != want {
			t.Fatalf("global %s = %+v, want %s", id, field, want)
		}
	}

	var projectCatalog optionsCatalog
	resp = getJSON(t, env.harness, "/api/options?scope=project&project=demo", &projectCatalog)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET project status = %d", resp.StatusCode)
	}
	if !projectCatalog.PolicyBacked || projectCatalog.PolicyRevision != 3 {
		t.Fatalf("policy = backed:%v rev:%d", projectCatalog.PolicyBacked, projectCatalog.PolicyRevision)
	}
	if !projectCatalog.Policy.Bound || !projectCatalog.Policy.Backed || projectCatalog.Policy.Epoch != "ep-1" || projectCatalog.Policy.UpdatedBy != "alice" || projectCatalog.Policy.UpdatedAt == nil {
		t.Fatalf("policy info = %+v", projectCatalog.Policy)
	}
	if projectCatalog.Scope != "project" {
		t.Fatalf("project scope = %q", projectCatalog.Scope)
	}
	if _, ok := findField(t, projectCatalog, "executor_code_mode"); ok {
		t.Fatal("executor_code_mode should not appear in project scope")
	}
	if field, ok := findField(t, projectCatalog, "launcher"); !ok || field.Source != "project" || !field.Overridden || field.Value != "auto" {
		t.Fatalf("project launcher = %+v, ok=%v", field, ok)
	}
	if field, ok := findField(t, projectCatalog, "language"); !ok || field.Source != "inherited" || field.Overridden {
		t.Fatalf("project language = %+v, ok=%v", field, ok)
	}
	if field, ok := findField(t, projectCatalog, "issue.result_on_done"); !ok || field.Source != "policy" || !field.PolicyBacked || field.Value != "auto" {
		t.Fatalf("project issue.result_on_done = %+v, ok=%v", field, ok)
	}
	if sec, ok := findSection(projectCatalog, "execution"); !ok || !sec.HasOverrides {
		t.Fatalf("execution section = %+v", sec)
	}
}

func TestOptionsPutGlobalProjectAndForwardCompat(t *testing.T) {
	overlay := `{"future_overlay_key": "preserve-overlay"}`
	env := setupOptionsEnv(t, baseGlobalConfigJSON(t), overlay, config.PolicySnapshot{})
	wantLauncher := "auto"
	if runtime.GOOS == "windows" {
		wantLauncher = "console"
	}

	resp := env.put(`{
		"scope": "global",
		"changes": [
			{"id": "language", "value": "cn"},
			{"id": "launcher", "value": "` + wantLauncher + `"},
			{"id": "extended_launch_timeouts", "value": true},
			{"id": "auto_dismiss", "value": false},
			{"id": "executor_code_mode", "value": true},
			{"id": "execution.agent.hard", "value": "codex"},
			{"id": "execution.model.hard", "value": "gpt-5.4"},
			{"id": "chat.agent", "value": "codex"},
			{"id": "review.mode.large", "value": "combined"},
			{"id": "review.reviewer.large.PMQA+Security", "value": "codex"}
		]
	}`)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT global status = %d, code = %s", resp.StatusCode, errorCode(t, resp))
	}
	var globalResp optionsWriteResponse
	if err := decodeJSON(resp, &globalResp); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(globalResp.SavedFiles, []string{"global"}) || globalResp.PolicyWritten {
		t.Fatalf("saved_files=%v policy_written=%v", globalResp.SavedFiles, globalResp.PolicyWritten)
	}
	rawGlobal, err := os.ReadFile(env.configPath)
	if err != nil {
		t.Fatal(err)
	}
	var diskGlobal map[string]any
	if err := json.Unmarshal(rawGlobal, &diskGlobal); err != nil {
		t.Fatal(err)
	}
	if diskGlobal["language"] != "cn" || diskGlobal["launcher"] != wantLauncher || diskGlobal["extended_launch_timeouts"] != true || diskGlobal["auto_dismiss"] != false {
		t.Fatalf("disk global did not save updates: %v", diskGlobal)
	}
	future, ok := diskGlobal["future_feature"].(map[string]any)
	if !ok || future["nested"] != "keep-me" {
		t.Fatalf("forward-compat key lost in global config: %v", diskGlobal["future_feature"])
	}

	var inherited optionsCatalog
	if got := getJSON(t, env.harness, "/api/options?scope=project&project=demo", &inherited); got.StatusCode != http.StatusOK {
		t.Fatalf("GET project status = %d", got.StatusCode)
	}
	changes := map[string]any{"auto_dismiss": true, "review_stages.small.PMQA": "self", "git.branch_mode": "main-only", "agent_language": "ja", "issue.result_on_done": "off"}
	for id := range changes {
		if field, ok := findField(t, inherited, id); !ok || field.Source != "inherited" || field.PolicyBacked || field.Overridden {
			t.Fatalf("inherited %s = %+v", id, field)
		}
	}
	resp2 := env.put(`{
		"scope": "project",
		"project": "demo",
		"changes": [
			{"id": "launcher", "value": "foreground"},
			{"id": "extended_launch_timeouts", "value": false},
			{"id": "auto_dismiss", "value": true},
            {"id": "review_stages.small.PMQA", "value": "self"},
            {"id": "git.branch_mode", "value": "main-only"},
            {"id": "agent_language", "value": "ja"},
            {"id": "issue.result_on_done", "value": "off"}
		]
	}`)
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("PUT project status = %d", resp2.StatusCode)
	}
	var projResp optionsWriteResponse
	if err := decodeJSON(resp2, &projResp); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(projResp.SavedFiles, []string{"project"}) || projResp.PolicyWritten {
		t.Fatalf("project saved_files=%v policy_written=%v", projResp.SavedFiles, projResp.PolicyWritten)
	}
	rawOverlay, err := os.ReadFile(env.overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	var diskOverlay map[string]any
	if err := json.Unmarshal(rawOverlay, &diskOverlay); err != nil {
		t.Fatal(err)
	}
	for id, want := range changes {
		field, ok := findField(t, projResp.optionsCatalog, id)
		value, exists := config.OverlayGet(diskOverlay, strings.Split(id, ".")...)
		if !ok || field.Source != "project" || !field.Overridden || field.PolicyBacked || field.Value != want || !exists || value != want {
			t.Fatalf("project %s = %+v, saved %v, want %s", id, field, value, want)
		}
	}
	if after, err := os.ReadFile(env.configPath); err != nil || !bytes.Equal(after, rawGlobal) {
		t.Fatalf("project write changed global settings or read failed: %v", err)
	}
	if diskOverlay["launcher"] != "foreground" || diskOverlay["future_overlay_key"] != "preserve-overlay" {
		t.Fatalf("disk overlay = %v", diskOverlay)
	}
}

func TestOptionsPutPolicyWriteAndConflict(t *testing.T) {
	env := setupOptionsEnv(t, baseGlobalConfigJSON(t), `{"launcher":"foreground"}`, samplePolicySnapshot())

	missingRev := env.put(`{
		"scope": "project", "project":"demo",
		"changes": [{"id": "git.branch_mode", "value": "main-develop"}]
	}`)
	if missingRev.StatusCode != http.StatusBadRequest || errorCode(t, missingRev) != "invalid_request" {
		t.Fatalf("missing expected_policy_revision status = %d", missingRev.StatusCode)
	}

	staleRev := env.put(`{
		"scope": "project", "project":"demo",
		"expected_policy_revision": 2,
		"changes": [{"id": "git.branch_mode", "value": "main-develop"}]
	}`)
	if staleRev.StatusCode != http.StatusConflict || errorCode(t, staleRev) != "policy_revision_conflict" {
		t.Fatalf("stale expected_policy_revision status = %d", staleRev.StatusCode)
	}
	if env.opts.writeCalls != 0 {
		t.Fatalf("WriteOptionsPolicy called %d times on stale revision", env.opts.writeCalls)
	}

	okResp := env.put(`{
		"scope": "project", "project":"demo",
		"expected_policy_revision": 3,
		"changes": [
			{"id": "git.branch_mode", "value": "main-develop"},
			{"id": "agent_language", "value": "en"},
			{"id": "review_stages.large.Security", "value": "self"},
			{"id": "issue.result_on_done", "value": "off"}
		]
	}`)
	defer okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("policy write status = %d", okResp.StatusCode)
	}
	var written optionsWriteResponse
	if err := decodeJSON(okResp, &written); err != nil {
		t.Fatal(err)
	}
	if !written.PolicyWritten || written.PolicyRevision != 4 || len(written.SavedFiles) != 0 {
		t.Fatalf("written = policy:%v rev:%d files:%v", written.PolicyWritten, written.PolicyRevision, written.SavedFiles)
	}
	if env.opts.writeCalls != 1 || env.opts.lastExpect != 3 {
		t.Fatalf("writeCalls=%d lastExpect=%d", env.opts.writeCalls, env.opts.lastExpect)
	}
	if field, ok := findField(t, written.optionsCatalog, "git.branch_mode"); !ok || field.Value != "main-develop" {
		t.Fatalf("updated git.branch_mode = %+v", field)
	}
	if field, ok := findField(t, written.optionsCatalog, "review_stages.large.Security"); !ok || field.Value != "self" {
		t.Fatalf("updated review_stages.large.Security = %+v", field)
	}

	env.opts.writeErr = &api.Error{Status: http.StatusConflict, Code: api.CodePolicyRevisionConflict, Message: "concurrent update"}
	raceResp := env.put(`{
		"scope": "project", "project":"demo",
		"expected_policy_revision": 4,
		"changes": [{"id": "git.branch_mode", "value": "main-only"}]
	}`)
	if raceResp.StatusCode != http.StatusConflict || errorCode(t, raceResp) != "policy_revision_conflict" {
		t.Fatalf("server conflict status = %d", raceResp.StatusCode)
	}
}

func TestOptionsPutMixedPolicyConflictLeavesLocalDiskUntouched(t *testing.T) {
	env := setupOptionsEnv(t, baseGlobalConfigJSON(t), `{"launcher":"foreground"}`, samplePolicySnapshot())
	beforeOverlay, err := os.ReadFile(env.overlayPath)
	if err != nil {
		t.Fatal(err)
	}

	env.opts.writeErr = &api.Error{Status: http.StatusConflict, Code: api.CodePolicyRevisionConflict, Message: "concurrent update"}
	resp := env.put(`{
		"scope": "project", "project":"demo",
		"expected_policy_revision": 3,
		"changes": [
			{"id": "language", "value": "cn"},
			{"id": "git.branch_mode", "value": "main-develop"}
		]
	}`)
	if resp.StatusCode != http.StatusConflict || errorCode(t, resp) != "policy_revision_conflict" {
		t.Fatalf("mixed policy conflict status = %d", resp.StatusCode)
	}
	if env.opts.writeCalls != 1 {
		t.Fatalf("writeCalls = %d, want 1", env.opts.writeCalls)
	}
	afterOverlay, err := os.ReadFile(env.overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeOverlay, afterOverlay) {
		t.Fatalf("local config file was modified on policy conflict")
	}
}

func TestOptionsPutMixedPartialFailureReportsPolicyWritten(t *testing.T) {
	env := setupOptionsEnv(t, baseGlobalConfigJSON(t), `{"launcher":"foreground"}`, samplePolicySnapshot())
	env.opts.onWrite = func() {
		raw, err := os.ReadFile(env.overlayPath)
		if err != nil {
			t.Errorf("read config during onWrite: %v", err)
			return
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Errorf("unmarshal config during onWrite: %v", err)
			return
		}
		doc["launcher"] = "auto"
		updated, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			t.Errorf("marshal config during onWrite: %v", err)
			return
		}
		if err := os.WriteFile(env.overlayPath, updated, 0o600); err != nil {
			t.Errorf("write config during onWrite: %v", err)
		}
	}

	resp := env.put(`{
		"scope": "project", "project":"demo",
		"expected_policy_revision": 3,
		"changes": [
			{"id": "language", "value": "cn"},
			{"id": "git.branch_mode", "value": "main-develop"}
		]
	}`)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("partial save status = %d, want 409", resp.StatusCode)
	}
	var payload struct {
		Error struct {
			Code           string         `json:"code"`
			Message        string         `json:"message"`
			PolicyWritten  bool           `json:"policy_written"`
			PolicyRevision uint64         `json:"policy_revision"`
			PolicyValues   map[string]any `json:"policy_values"`
		} `json:"error"`
	}
	if err := decodeJSON(resp, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Error.Code != "config_changed" || !payload.Error.PolicyWritten || payload.Error.PolicyRevision != 4 || payload.Error.PolicyValues["git.branch_mode"] != "main-develop" || !strings.Contains(payload.Error.Message, "server project policy was saved") {
		t.Fatalf("unexpected partial save error payload: %+v", payload.Error)
	}
}

func TestOptionsPutValidationErrors(t *testing.T) {
	env := setupOptionsEnv(t, baseGlobalConfigJSON(t), "", config.PolicySnapshot{})
	longStr := strings.Repeat("a", optionMaxStringRunes+1)

	cases := []struct {
		name string
		body string
		code string
	}{
		{"empty_changes", `{"scope":"global","changes":[]}`, "invalid_request"},
		{"missing_id", `{"scope":"global","changes":[{"id":"","value":"en"}]}`, "invalid_request"},
		{"duplicate_id", `{"scope":"global","changes":[{"id":"language","value":"en"},{"id":"language","value":"cn"}]}`, "invalid_request"},
		{"bad_scope", `{"scope":"local","changes":[{"id":"language","value":"en"}]}`, "invalid_request"},
		{"unknown_body_field", `{"scope":"global","extra":1,"changes":[{"id":"language","value":"en"}]}`, "invalid_request"},
		{"unknown_option", `{"scope":"global","changes":[{"id":"does.not.exist","value":"x"}]}`, "unknown_option"},
		{"project_code_mode", `{"scope":"project","project":"demo","changes":[{"id":"executor_code_mode","value":true}]}`, "unknown_option"},
		{"invalid_enum", `{"scope":"global","changes":[{"id":"language","value":"klingon"}]}`, "invalid_value"},
		{"bool_as_string", `{"scope":"global","changes":[{"id":"extended_launch_timeouts","value":"true"}]}`, "invalid_value"},
		{"null_value", `{"scope":"global","changes":[{"id":"language","value":null}]}`, "invalid_value"},
		{"control_char", `{"scope":"global","changes":[{"id":"execution.model.hard","value":"bad\u0007model"}]}`, "invalid_value"},
		{"too_long", `{"scope":"global","changes":[{"id":"execution.model.hard","value":"` + longStr + `"}]}`, "invalid_value"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := env.put(tc.body)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", resp.StatusCode)
			}
			if got := errorCode(t, resp); got != tc.code {
				t.Fatalf("code = %q, want %q", got, tc.code)
			}
		})
	}
}

func TestOptionsResetProject(t *testing.T) {
	overlay := `{
		"launcher": "auto",
		"review_mode": {"large": "combined"},
		"future_overlay_key": "still-here"
	}`
	env := setupOptionsEnv(t, baseGlobalConfigJSON(t), overlay, config.PolicySnapshot{})

	badSec := env.harness.post("/api/options/reset-project", `{"project":"demo","section":"nonexistent"}`)
	if badSec.StatusCode != http.StatusBadRequest || errorCode(t, badSec) != "invalid_request" {
		t.Fatalf("invalid section status = %d", badSec.StatusCode)
	}

	resp := env.harness.post("/api/options/reset-project", `{"project":"demo","section":"execution"}`)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reset execution status = %d", resp.StatusCode)
	}
	var partial optionsWriteResponse
	if err := decodeJSON(resp, &partial); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(partial.SavedFiles, []string{"project"}) {
		t.Fatalf("saved_files = %v", partial.SavedFiles)
	}
	if sec, ok := findSection(partial.optionsCatalog, "execution"); !ok || sec.HasOverrides {
		t.Fatalf("execution should have no overrides: %+v", sec)
	}
	if sec, ok := findSection(partial.optionsCatalog, "review"); !ok || !sec.HasOverrides {
		t.Fatalf("review should still have overrides: %+v", sec)
	}

	respAll := env.harness.post("/api/options/reset-project", `{"project":"demo"}`)
	defer respAll.Body.Close()
	if respAll.StatusCode != http.StatusOK {
		t.Fatalf("reset all status = %d", respAll.StatusCode)
	}
	var cleared optionsWriteResponse
	if err := decodeJSON(respAll, &cleared); err != nil {
		t.Fatal(err)
	}
	for _, sec := range cleared.Sections {
		if sec.HasOverrides {
			t.Fatalf("section %s still has overrides after full reset", sec.ID)
		}
	}
	rawOverlay, err := os.ReadFile(env.overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	var diskOverlay map[string]any
	if err := json.Unmarshal(rawOverlay, &diskOverlay); err != nil {
		t.Fatal(err)
	}
	if diskOverlay["future_overlay_key"] != "still-here" {
		t.Fatalf("future_overlay_key lost on reset: %v", diskOverlay)
	}
}

func TestOptionsProjectGatingAndNotAvailable(t *testing.T) {
	env := setupOptionsEnv(t, baseGlobalConfigJSON(t), "", config.PolicySnapshot{})

	missingProj := env.harness.do(http.MethodGet, "/api/options?scope=project", "", nil)
	if missingProj.StatusCode != http.StatusBadRequest || errorCode(t, missingProj) != "invalid_request" {
		t.Fatalf("GET missing project status = %d", missingProj.StatusCode)
	}

	for _, tc := range []struct {
		project string
		status  int
		code    string
	}{
		{"other", http.StatusForbidden, "readonly_project"},
		{"ghost", http.StatusNotFound, "not_found"},
	} {
		getResp := env.harness.do(http.MethodGet, "/api/options?scope=project&project="+tc.project, "", nil)
		if getResp.StatusCode != tc.status || errorCode(t, getResp) != tc.code {
			t.Fatalf("GET project=%s status=%d", tc.project, getResp.StatusCode)
		}
		putResp := env.put(`{"scope":"project","project":"` + tc.project + `","changes":[{"id":"launcher","value":"auto"}]}`)
		if putResp.StatusCode != tc.status || errorCode(t, putResp) != tc.code {
			t.Fatalf("PUT project=%s status=%d", tc.project, putResp.StatusCode)
		}
		resetResp := env.harness.post("/api/options/reset-project", `{"project":"`+tc.project+`"}`)
		if resetResp.StatusCode != tc.status || errorCode(t, resetResp) != tc.code {
			t.Fatalf("POST reset project=%s status=%d", tc.project, resetResp.StatusCode)
		}
	}

	bare := newHarness(t)
	bare.login()
	resp := bare.do(http.MethodGet, "/api/options?scope=global", "", nil)
	if resp.StatusCode != http.StatusNotImplemented || errorCode(t, resp) != "not_available" {
		t.Fatalf("bare backend status = %d", resp.StatusCode)
	}
}

func TestOptionsConcurrentPutSerialized(t *testing.T) {
	env := setupOptionsEnv(t, baseGlobalConfigJSON(t), "", samplePolicySnapshot())
	var active atomic.Int32
	var maxActive atomic.Int32
	env.opts.onWrite = func() {
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		active.Add(-1)
	}

	var wg sync.WaitGroup
	var statuses [4]int
	for i := range 4 {
		wg.Go(func() {
			body := `{"scope":"project","project":"demo","expected_policy_revision":3,"changes":[{"id":"git.branch_mode","value":"main-develop"}]}`
			resp := env.put(body)
			statuses[i] = resp.StatusCode
			resp.Body.Close()
		})
	}
	wg.Wait()

	if maxActive.Load() != 1 {
		t.Fatalf("concurrent writes overlapped: maxActive = %d", maxActive.Load())
	}
	okCount, conflictCount := 0, 0
	for _, st := range statuses {
		switch st {
		case http.StatusOK:
			okCount++
		case http.StatusConflict:
			conflictCount++
		default:
			t.Fatalf("unexpected status %d in concurrent PUTs: %v", st, statuses)
		}
	}
	if okCount != 1 || conflictCount != 3 {
		t.Fatalf("concurrent PUT statuses = %v, want 1x200 and 3x409", statuses)
	}
}

func TestOptionsSecurityGuardEnforcement(t *testing.T) {
	env := setupOptionsEnv(t, baseGlobalConfigJSON(t), "", config.PolicySnapshot{})
	unauthClient := &http.Client{Timeout: 5 * time.Second}

	for _, reqSpec := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/options?scope=global", ""},
		{http.MethodPut, "/api/options", `{"scope":"global","changes":[{"id":"language","value":"en"}]}`},
		{http.MethodPost, "/api/options/reset-project", `{"project":"demo"}`},
	} {
		req, err := http.NewRequest(reqSpec.method, env.harness.server.URL+reqSpec.path, strings.NewReader(reqSpec.body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", env.harness.server.URL)
		req.Header.Set(csrfHeader, env.harness.guard.csrfToken)
		resp, err := unauthClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusUnauthorized || errorCode(t, resp) != "unauthorized" {
			t.Fatalf("unauth %s %s status = %d", reqSpec.method, reqSpec.path, resp.StatusCode)
		}
	}

	noCSRF := env.harness.do(http.MethodPut, "/api/options", `{"scope":"global","changes":[{"id":"language","value":"en"}]}`, map[string]string{
		"Content-Type": "application/json",
		"Origin":       env.harness.server.URL,
	})
	if noCSRF.StatusCode != http.StatusForbidden || errorCode(t, noCSRF) != "csrf" {
		t.Fatalf("PUT without CSRF status = %d", noCSRF.StatusCode)
	}

	noCSRFReset := env.harness.do(http.MethodPost, "/api/options/reset-project", `{"project":"demo"}`, map[string]string{
		"Content-Type": "application/json",
		"Origin":       env.harness.server.URL,
	})
	if noCSRFReset.StatusCode != http.StatusForbidden || errorCode(t, noCSRFReset) != "csrf" {
		t.Fatalf("POST reset without CSRF status = %d", noCSRFReset.StatusCode)
	}

	badOrigin := env.harness.do(http.MethodPut, "/api/options", `{"scope":"global","changes":[{"id":"language","value":"en"}]}`, map[string]string{
		"Content-Type": "application/json",
		"Origin":       "http://evil.example",
		csrfHeader:     env.harness.guard.csrfToken,
	})
	if badOrigin.StatusCode != http.StatusForbidden || errorCode(t, badOrigin) != "forbidden_origin" {
		t.Fatalf("PUT bad origin status = %d", badOrigin.StatusCode)
	}

	badCT := env.harness.do(http.MethodPut, "/api/options", `{"scope":"global","changes":[{"id":"language","value":"en"}]}`, map[string]string{
		"Content-Type": "text/plain",
		"Origin":       env.harness.server.URL,
		csrfHeader:     env.harness.guard.csrfToken,
	})
	if badCT.StatusCode != http.StatusUnsupportedMediaType || errorCode(t, badCT) != "unsupported_media_type" {
		t.Fatalf("PUT bad content-type status = %d", badCT.StatusCode)
	}
}

func TestGlobalOptionsIndependentOfPolicyService(t *testing.T) {
	env := setupOptionsEnv(t, baseGlobalConfigJSON(t), `{"agent_language":"ko"}`, samplePolicySnapshot())
	env.opts.policyErr = context.DeadlineExceeded
	resp := env.put(`{"scope":"global","changes":[
        {"id":"agent_language","value":"zh-CN"},
        {"id":"review_stages.large.Security","value":"self"},
        {"id":"git.branch_mode","value":"main-only"},
        {"id":"issue.result_on_done","value":"off"}]}`)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || env.opts.writeCalls != 0 {
		t.Fatalf("global save status %d, policy writes %d", resp.StatusCode, env.opts.writeCalls)
	}
	var catalog optionsCatalog
	if got := getJSON(t, env.harness, "/api/options?scope=global", &catalog); got.StatusCode != http.StatusOK {
		t.Fatalf("global reload status %d", got.StatusCode)
	}
	for id, want := range map[string]string{"agent_language": "zh-CN", "review_stages.large.Security": "self", "git.branch_mode": "main-only", "issue.result_on_done": "off"} {
		if field, ok := findField(t, catalog, id); !ok || field.Value != want || field.Source != "global" {
			t.Fatalf("reloaded %s = %+v, want %s", id, field, want)
		}
	}
	if data, err := os.ReadFile(env.overlayPath); err != nil || string(data) != `{"agent_language":"ko"}` {
		t.Fatalf("overlay %s, error %v", data, err)
	}
}
