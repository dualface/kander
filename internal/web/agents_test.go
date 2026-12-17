package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/agentcmd"
	"github.com/dualface/kander/v2/internal/config"
)

type agentsFake struct {
	Backend
	store *agentStore
}

func (a *agentsFake) ListAgents() (agentListResponse, error) {
	return a.store.ListAgents()
}

func (a *agentsFake) GetAgent(name string, builtin bool) (agentDetailResponse, error) {
	return a.store.GetAgent(name, builtin)
}

func (a *agentsFake) PutAgent(name string, raw []byte) (agentPutResponse, error) {
	return a.store.PutAgent(name, raw)
}

func (a *agentsFake) DeleteAgent(name string) (agentDeleteResponse, error) {
	return a.store.DeleteAgent(name)
}

func (a *agentsFake) CheckAgent(name string, probeDiscovery bool) (agentcmd.CheckResult, error) {
	return a.store.CheckAgent(name, probeDiscovery)
}

func isolateWebAgentDir(t *testing.T) (string, string) {
	t.Helper()
	shareDir := t.TempDir()
	agentsDir := filepath.Join(shareDir, config.AgentDefinitionsDirName)
	prev := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{
			Source: config.AgentSourceGlobal,
			Root:   shareDir,
			Path:   agentsDir,
		}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prev
		config.ReloadAgentDefinitions()
	})
	return shareDir, agentsDir
}

func newAgentsHarness(t *testing.T, checkFn func(string, bool) (agentcmd.CheckResult, error)) (*harness, string, string) {
	t.Helper()
	shareDir, agentsDir := isolateWebAgentDir(t)
	store := &agentStore{
		userDir: config.UserAgentDefinitionDir,
		check:   checkFn,
	}
	h := newHarnessWrapped(t, func(b *fakeBackend) Backend {
		return &agentsFake{Backend: b, store: store}
	})
	h.login()
	return h, shareDir, agentsDir
}

func (h *harness) putJSON(path, body string) *http.Response {
	h.t.Helper()
	return h.do(http.MethodPut, path, body, map[string]string{
		"Content-Type": "application/json",
		csrfHeader:     h.guard.csrfToken,
		"Origin":       h.server.URL,
	})
}

func (h *harness) deleteJSON(path string) *http.Response {
	h.t.Helper()
	return h.do(http.MethodDelete, path, "", map[string]string{
		"Content-Type": "application/json",
		csrfHeader:     h.guard.csrfToken,
		"Origin":       h.server.URL,
	})
}

func minimalAgentJSON(t *testing.T, name, displayName, executable string) string {
	t.Helper()
	doc := map[string]any{
		"schema_version": 2,
		"name":           name,
		"display_name":   displayName,
		"path":           executable,
		"args": map[string]any{
			"start":  []string{"--run", "{prompt}"},
			"resume": []string{"--resume", "{session}"},
		},
		"session": map[string]any{
			"mode": "generated",
		},
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAgentListSourcesAndInvalidFiles(t *testing.T) {
	h, _, agentsDir := newAgentsHarness(t, nil)

	putCustom := h.putJSON("/api/agents/my-agent", minimalAgentJSON(t, "my-agent", "My Agent", "my-agent-bin"))
	defer putCustom.Body.Close()
	if putCustom.StatusCode != http.StatusCreated {
		t.Fatalf("create custom status = %d", putCustom.StatusCode)
	}

	putOverride := h.putJSON("/api/agents/codex", minimalAgentJSON(t, "codex", "Codex Custom", "codex-custom"))
	defer putOverride.Body.Close()
	if putOverride.StatusCode != http.StatusCreated {
		t.Fatalf("override builtin status = %d", putOverride.StatusCode)
	}

	if err := os.WriteFile(filepath.Join(agentsDir, "broken.json"), []byte("{not valid json"), 0o600); err != nil {
		t.Fatal(err)
	}
	config.ReloadAgentDefinitions()

	resp := h.do(http.MethodGet, "/api/agents", "", nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d", resp.StatusCode)
	}
	var body agentListResponse
	if err := decodeJSON(resp, &body); err != nil {
		t.Fatal(err)
	}
	if body.UserDir != agentsDir {
		t.Fatalf("user_dir = %q, want %q", body.UserDir, agentsDir)
	}
	byName := make(map[string]agentSummary, len(body.Agents))
	for _, a := range body.Agents {
		byName[a.Name] = a
	}
	claude, ok := byName["claude"]
	if !ok || claude.Source != agentSourceEmbedded || !claude.Builtin || claude.Overridden {
		t.Fatalf("claude summary = %+v", claude)
	}
	codex, ok := byName["codex"]
	if !ok || codex.Source != agentSourceGlobalOverrides || !codex.Builtin || !codex.Overridden || codex.DisplayName != "Codex Custom" || codex.Executable != "codex-custom" {
		t.Fatalf("codex summary = %+v", codex)
	}
	custom, ok := byName["my-agent"]
	if !ok || custom.Source != agentSourceGlobal || custom.Builtin || custom.Overridden || custom.DisplayName != "My Agent" {
		t.Fatalf("custom summary = %+v", custom)
	}
	if len(body.Invalid) != 1 || body.Invalid[0].Name != "broken" || body.Invalid[0].Error == "" {
		t.Fatalf("invalid = %+v", body.Invalid)
	}
}

func TestAgentGetBuiltinAndEffective(t *testing.T) {
	h, _, _ := newAgentsHarness(t, nil)

	putOverride := h.putJSON("/api/agents/codex", minimalAgentJSON(t, "codex", "Codex Override", "codex-alt"))
	defer putOverride.Body.Close()
	if putOverride.StatusCode != http.StatusCreated {
		t.Fatalf("override status = %d", putOverride.StatusCode)
	}

	effResp := h.do(http.MethodGet, "/api/agents/codex", "", nil)
	defer effResp.Body.Close()
	if effResp.StatusCode != http.StatusOK {
		t.Fatalf("effective get status = %d", effResp.StatusCode)
	}
	var eff agentDetailResponse
	if err := decodeJSON(effResp, &eff); err != nil {
		t.Fatal(err)
	}
	if eff.Source != agentSourceGlobalOverrides || !eff.Builtin || !eff.Overridden || !strings.Contains(eff.Raw, "codex-alt") {
		t.Fatalf("effective detail = %+v", eff)
	}

	builtinResp := h.do(http.MethodGet, "/api/agents/codex?builtin=true", "", nil)
	defer builtinResp.Body.Close()
	if builtinResp.StatusCode != http.StatusOK {
		t.Fatalf("builtin get status = %d", builtinResp.StatusCode)
	}
	var builtin agentDetailResponse
	if err := decodeJSON(builtinResp, &builtin); err != nil {
		t.Fatal(err)
	}
	if builtin.Source != agentSourceEmbedded || !builtin.Builtin || !builtin.Overridden || strings.Contains(builtin.Raw, "codex-alt") {
		t.Fatalf("builtin detail = %+v", builtin)
	}
	var doc map[string]any
	if err := json.Unmarshal(builtin.Definition, &doc); err != nil || doc["name"] != "codex" {
		t.Fatalf("builtin definition = %s err=%v", string(builtin.Definition), err)
	}

	missing := h.do(http.MethodGet, "/api/agents/nonexistent", "", nil)
	if missing.StatusCode != http.StatusNotFound || errorCode(t, missing) != "not_found" {
		t.Fatalf("missing status = %d", missing.StatusCode)
	}

	putCustom := h.putJSON("/api/agents/only-custom", minimalAgentJSON(t, "only-custom", "Only Custom", "only-bin"))
	putCustom.Body.Close()
	noBuiltin := h.do(http.MethodGet, "/api/agents/only-custom?builtin=true", "", nil)
	if noBuiltin.StatusCode != http.StatusNotFound || errorCode(t, noBuiltin) != "not_found" {
		t.Fatalf("custom ?builtin=true status = %d", noBuiltin.StatusCode)
	}

	badQuery := h.do(http.MethodGet, "/api/agents/codex?builtin=maybe", "", nil)
	if badQuery.StatusCode != http.StatusBadRequest || errorCode(t, badQuery) != "invalid_request" {
		t.Fatalf("bad query status = %d", badQuery.StatusCode)
	}
}

func TestAgentCreateEditAndReload(t *testing.T) {
	h, _, agentsDir := newAgentsHarness(t, nil)

	createResp := h.putJSON("/api/agents/custom_1", minimalAgentJSON(t, "custom_1", "Custom One", "bin-one"))
	defer createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d", createResp.StatusCode)
	}
	var created agentPutResponse
	if err := decodeJSON(createResp, &created); err != nil {
		t.Fatal(err)
	}
	if !created.Created || created.Source != agentSourceGlobal || created.Builtin || created.Overridden {
		t.Fatalf("created = %+v", created)
	}
	def, ok := config.LookupAgent("custom_1")
	if !ok || def.Path != "bin-one" {
		t.Fatalf("registry not reloaded after create: ok=%v def=%+v", ok, def)
	}

	editResp := h.putJSON("/api/agents/custom_1", minimalAgentJSON(t, "custom_1", "Custom Updated", "bin-two"))
	defer editResp.Body.Close()
	if editResp.StatusCode != http.StatusOK {
		t.Fatalf("edit status = %d", editResp.StatusCode)
	}
	var edited agentPutResponse
	if err := decodeJSON(editResp, &edited); err != nil {
		t.Fatal(err)
	}
	if edited.Created {
		t.Fatalf("expected created=false on edit: %+v", edited)
	}
	def, ok = config.LookupAgent("custom_1")
	if !ok || def.Path != "bin-two" || def.DisplayName != "Custom Updated" {
		t.Fatalf("registry not reloaded after edit: ok=%v def=%+v", ok, def)
	}
	if _, err := os.Stat(filepath.Join(agentsDir, "custom_1.json")); err != nil {
		t.Fatalf("file missing on disk: %v", err)
	}
}

func TestAgentOverrideAndDeleteRestoresEmbedded(t *testing.T) {
	h, _, agentsDir := newAgentsHarness(t, nil)

	refused := h.deleteJSON("/api/agents/codex")
	if refused.StatusCode != http.StatusForbidden || errorCode(t, refused) != "builtin_readonly" {
		t.Fatalf("delete pure builtin status = %d", refused.StatusCode)
	}

	missing := h.deleteJSON("/api/agents/no-such-agent")
	if missing.StatusCode != http.StatusNotFound || errorCode(t, missing) != "not_found" {
		t.Fatalf("delete missing status = %d", missing.StatusCode)
	}

	putResp := h.putJSON("/api/agents/codex", minimalAgentJSON(t, "codex", "Codex Overridden", "codex-custom"))
	putResp.Body.Close()
	if putResp.StatusCode != http.StatusCreated {
		t.Fatalf("override status = %d", putResp.StatusCode)
	}
	if def, ok := config.LookupAgent("codex"); !ok || def.Path != "codex-custom" {
		t.Fatalf("override not active: ok=%v def=%+v", ok, def)
	}

	delResp := h.deleteJSON("/api/agents/codex")
	defer delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete override status = %d", delResp.StatusCode)
	}
	var del agentDeleteResponse
	if err := decodeJSON(delResp, &del); err != nil {
		t.Fatal(err)
	}
	if del.Name != "codex" || !del.Deleted || !del.RestoredBuiltin {
		t.Fatalf("delete response = %+v", del)
	}
	if _, err := os.Stat(filepath.Join(agentsDir, "codex.json")); !os.IsNotExist(err) {
		t.Fatalf("override file still exists: %v", err)
	}
	def, source, _, ok := config.LookupAgentEntry("codex")
	if !ok || source != config.AgentSourceEmbedded || def.Path == "codex-custom" {
		t.Fatalf("builtin not restored: ok=%v source=%q path=%q", ok, source, def.Path)
	}

	refusedAgain := h.deleteJSON("/api/agents/codex")
	if refusedAgain.StatusCode != http.StatusForbidden || errorCode(t, refusedAgain) != "builtin_readonly" {
		t.Fatalf("second delete status = %d", refusedAgain.StatusCode)
	}
}

func TestAgentInvalidDefinitionReturns400AndWritesNothing(t *testing.T) {
	h, _, agentsDir := newAgentsHarness(t, nil)

	cases := map[string]string{
		"malformed json": `{not json`,
		"wrong schema":   `{"schema_version":1,"name":"bad-agent","path":"x","args":{"start":["a"]},"session":{"mode":"generated"}}`,
		"name mismatch":  minimalAgentJSON(t, "other-name", "Other", "x"),
		"unknown field":  `{"schema_version":2,"name":"bad-agent","path":"x","bogus":1,"args":{"start":["a"]},"session":{"mode":"generated"}}`,
	}
	for label, payload := range cases {
		t.Run(label, func(t *testing.T) {
			resp := h.putJSON("/api/agents/bad-agent", payload)
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", resp.StatusCode)
			}
			var body struct {
				Error struct {
					Code    string                        `json:"code"`
					Message string                        `json:"message"`
					Errors  []config.AgentDefinitionIssue `json:"errors"`
				} `json:"error"`
			}
			if err := decodeJSON(resp, &body); err != nil {
				t.Fatal(err)
			}
			if body.Error.Code != "invalid_definition" || len(body.Error.Errors) == 0 {
				t.Fatalf("error body = %+v", body)
			}
			if _, err := os.Stat(filepath.Join(agentsDir, "bad-agent.json")); !os.IsNotExist(err) {
				t.Fatalf("invalid definition wrote file: %v", err)
			}
		})
	}
}

func TestAgentRejectsBadNamesTraversalAndSymlinks(t *testing.T) {
	h, _, agentsDir := newAgentsHarness(t, nil)

	badNames := []string{
		"Uppercase",
		"con",
		"nul",
		"com1",
		"a%2Fb",
		"a%5Cb",
		"a.b",
		"-leading",
		"a%00b",
		strings.Repeat("a", 65),
	}
	for _, raw := range badNames {
		resp := h.putJSON("/api/agents/"+raw, minimalAgentJSON(t, "valid", "Valid", "bin"))
		if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "invalid_name" {
			t.Fatalf("PUT %q status = %d", raw, resp.StatusCode)
		}
		getResp := h.do(http.MethodGet, "/api/agents/"+raw, "", nil)
		if getResp.StatusCode != http.StatusBadRequest || errorCode(t, getResp) != "invalid_name" {
			t.Fatalf("GET %q status = %d", raw, getResp.StatusCode)
		}
		delResp := h.deleteJSON("/api/agents/" + raw)
		if delResp.StatusCode != http.StatusBadRequest || errorCode(t, delResp) != "invalid_name" {
			t.Fatalf("DELETE %q status = %d", raw, delResp.StatusCode)
		}
	}

	if err := os.MkdirAll(agentsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outside, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(agentsDir, "linked.json")
	if err := os.Symlink(outside, linkPath); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("symlink requires privilege on windows")
		}
		t.Fatal(err)
	}

	putLink := h.putJSON("/api/agents/linked", minimalAgentJSON(t, "linked", "Linked", "bin"))
	if putLink.StatusCode != http.StatusConflict || errorCode(t, putLink) != "unsafe_path" {
		t.Fatalf("PUT symlink status = %d", putLink.StatusCode)
	}
	data, err := os.ReadFile(outside)
	if err != nil || string(data) != "original" {
		t.Fatalf("outside file modified: %q err=%v", string(data), err)
	}

	delLink := h.deleteJSON("/api/agents/linked")
	if delLink.StatusCode != http.StatusConflict || errorCode(t, delLink) != "unsafe_path" {
		t.Fatalf("DELETE symlink status = %d", delLink.StatusCode)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("outside file deleted: %v", err)
	}

	if err := os.Remove(linkPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(agentsDir); err != nil {
		t.Fatal(err)
	}
	outsideDir := t.TempDir()
	if err := os.Symlink(outsideDir, agentsDir); err != nil {
		t.Fatal(err)
	}
	putDirLink := h.putJSON("/api/agents/inside", minimalAgentJSON(t, "inside", "Inside", "bin"))
	if putDirLink.StatusCode != http.StatusConflict || errorCode(t, putDirLink) != "unsafe_path" {
		t.Fatalf("PUT through dir symlink status = %d", putDirLink.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "inside.json")); !os.IsNotExist(err) {
		t.Fatalf("wrote through dir symlink: %v", err)
	}
}

func TestAgentCheckProbeAndRefusals(t *testing.T) {
	var seenName string
	var seenProbe bool
	h, _, _ := newAgentsHarness(t, func(name string, probeDiscovery bool) (agentcmd.CheckResult, error) {
		seenName = name
		seenProbe = probeDiscovery
		switch name {
		case "missing-agent":
			return agentcmd.CheckResult{}, &agentcmd.CheckRefusal{Code: agentcmd.CheckRefusalUnknownAgent}
		case "broken-override":
			return agentcmd.CheckResult{}, &agentcmd.CheckRefusal{Code: agentcmd.CheckRefusalOverrideInvalid, Path: "/tmp/broken.json"}
		default:
			return agentcmd.CheckResult{
				Agent:  name,
				Passed: true,
				Steps: []agentcmd.CheckStep{
					{Name: "definition", Status: "pass", Detail: "ok"},
					{Name: "executables", Status: "pass", Detail: "path=/usr/bin/codex"},
					{Name: "templates", Status: "pass", Detail: "start"},
					{Name: "discovery_probe", Status: "pass", Detail: "0 sessions"},
				},
				Preview: agentcmd.CheckPreview{Start: []string{"--go"}},
			}, nil
		}
	})

	resp := h.post("/api/agents/codex/check?probe_discovery=true", "{}")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("check status = %d", resp.StatusCode)
	}
	var result agentcmd.CheckResult
	if err := decodeJSON(resp, &result); err != nil {
		t.Fatal(err)
	}
	if seenName != "codex" || !seenProbe || !result.Passed || len(result.Steps) != 4 || len(result.Preview.Start) != 1 {
		t.Fatalf("check result = %+v seen=(%q,%v)", result, seenName, seenProbe)
	}

	missing := h.post("/api/agents/missing-agent/check", "{}")
	if missing.StatusCode != http.StatusNotFound || errorCode(t, missing) != "not_found" {
		t.Fatalf("unknown check status = %d", missing.StatusCode)
	}

	broken := h.post("/api/agents/broken-override/check", "{}")
	if broken.StatusCode != http.StatusConflict || errorCode(t, broken) != "override_invalid" {
		t.Fatalf("override invalid status = %d", broken.StatusCode)
	}

	badQuery := h.post("/api/agents/codex/check?probe_discovery=nope", "{}")
	if badQuery.StatusCode != http.StatusBadRequest || errorCode(t, badQuery) != "invalid_request" {
		t.Fatalf("bad probe_discovery status = %d", badQuery.StatusCode)
	}
}

func TestAgentUnavailableWithoutBackendSupport(t *testing.T) {
	h := newHarness(t)
	h.login()
	resp := h.do(http.MethodGet, "/api/agents", "", nil)
	if resp.StatusCode != http.StatusNotImplemented || errorCode(t, resp) != "not_available" {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestAgentRoutesAreGuarded(t *testing.T) {
	h, _, _ := newAgentsHarness(t, nil)
	anonymous := &http.Client{Timeout: 5 * time.Second}

	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/agents", ""},
		{http.MethodGet, "/api/agents/codex", ""},
		{http.MethodPut, "/api/agents/mine", "{}"},
		{http.MethodDelete, "/api/agents/mine", ""},
		{http.MethodPost, "/api/agents/codex/check", "{}"},
	} {
		req, err := http.NewRequest(tc.method, h.server.URL+tc.path, strings.NewReader(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		if tc.method != http.MethodGet {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", h.server.URL)
			req.Header.Set(csrfHeader, h.guard.csrfToken)
		}
		resp, err := anonymous.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("anonymous %s %s = %d, want 401", tc.method, tc.path, resp.StatusCode)
		}
	}

	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPut, "/api/agents/mine", minimalAgentJSON(t, "mine", "Mine", "bin")},
		{http.MethodDelete, "/api/agents/mine", ""},
		{http.MethodPost, "/api/agents/codex/check", "{}"},
	} {
		noCSRF := h.do(tc.method, tc.path, tc.body, map[string]string{
			"Content-Type": "application/json",
			"Origin":       h.server.URL,
		})
		if noCSRF.StatusCode != http.StatusForbidden || errorCode(t, noCSRF) != "csrf" {
			t.Fatalf("missing csrf %s %s = %d", tc.method, tc.path, noCSRF.StatusCode)
		}
		foreign := h.do(tc.method, tc.path, tc.body, map[string]string{
			"Content-Type": "application/json",
			"Origin":       "http://evil.example",
			csrfHeader:     h.guard.csrfToken,
		})
		if foreign.StatusCode != http.StatusForbidden {
			t.Fatalf("foreign origin %s %s = %d", tc.method, tc.path, foreign.StatusCode)
		}
		foreign.Body.Close()
		wrongCT := h.do(tc.method, tc.path, tc.body, map[string]string{
			"Content-Type": "text/plain",
			"Origin":       h.server.URL,
			csrfHeader:     h.guard.csrfToken,
		})
		if wrongCT.StatusCode != http.StatusUnsupportedMediaType || errorCode(t, wrongCT) != "unsupported_media_type" {
			t.Fatalf("wrong content-type %s %s = %d", tc.method, tc.path, wrongCT.StatusCode)
		}
	}
}
