package web

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
)

func TestStartOptionsValidationAndFiltering(t *testing.T) {
	env := setupOptionsEnv(t, baseGlobalConfigJSON(t), "", config.PolicySnapshot{})
	env.harness.backend.containers = map[string]bool{
		"tmux":         true,
		"tmux-session": true,
		"herdr":        true,
		"herdr-core":   true,
		"luvus":        true,
		"foreground":   false,
		"console":      false,
	}

	unauthClient := &http.Client{}
	unauthOpts, err := unauthClient.Get(env.harness.server.URL + "/api/projects/demo/start-options")
	if err != nil {
		t.Fatal(err)
	}
	unauthPrev, err := unauthClient.Get(env.harness.server.URL + "/api/projects/demo/tasks/20261217-a-task/start-preview")
	if err != nil {
		t.Fatal(err)
	}
	if unauthOpts.StatusCode != unauthPrev.StatusCode || unauthOpts.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status: options=%d preview=%d", unauthOpts.StatusCode, unauthPrev.StatusCode)
	}
	if codeOpts, codePrev := errorCode(t, unauthOpts), errorCode(t, unauthPrev); codeOpts != codePrev || codeOpts != "unauthorized" {
		t.Fatalf("unauth code: options=%q preview=%q", codeOpts, codePrev)
	}

	for _, tc := range []struct {
		project string
		status  int
		code    string
	}{
		{project: "other", status: http.StatusForbidden, code: "readonly_project"},
		{project: "ghost", status: http.StatusNotFound, code: "not_found"},
	} {
		optResp := env.harness.do(http.MethodGet, "/api/projects/"+tc.project+"/start-options", "", nil)
		prevResp := env.harness.do(http.MethodGet, "/api/projects/"+tc.project+"/tasks/20261217-a-task/start-preview", "", nil)
		if optResp.StatusCode != prevResp.StatusCode || optResp.StatusCode != tc.status {
			t.Fatalf("%s status: options=%d preview=%d want=%d", tc.project, optResp.StatusCode, prevResp.StatusCode, tc.status)
		}
		if codeOpts, codePrev := errorCode(t, optResp), errorCode(t, prevResp); codeOpts != codePrev || codeOpts != tc.code {
			t.Fatalf("%s code: options=%q preview=%q want=%q", tc.project, codeOpts, codePrev, tc.code)
		}
	}

	var got StartOptionsResponse
	resp := getJSON(t, env.harness, "/api/projects/demo/start-options", &got)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start-options status = %d", resp.StatusCode)
	}
	session, err := env.opts.OpenOptionsSession()
	if err != nil {
		t.Fatal(err)
	}
	rawAgents := session.ExecutionChoicesFor("")
	if len(rawAgents) == 0 || rawAgents[0].Value != "" {
		t.Fatalf("expected ExecutionChoicesFor(\"\") to prepend empty choice, got %+v", rawAgents)
	}
	wantAgents := make([]StartOption, 0, len(rawAgents))
	for _, item := range rawAgents {
		if item.Value != "" {
			wantAgents = append(wantAgents, StartOption{Value: item.Value, Label: item.Label})
		}
	}
	if !slices.Equal(got.Agents, wantAgents) {
		t.Fatalf("agents = %+v, want %+v", got.Agents, wantAgents)
	}
	for _, item := range got.Agents {
		if item.Value == "" {
			t.Fatalf("agents contains empty value: %+v", got.Agents)
		}
	}
	if runtime.GOOS != "windows" {
		if !slices.ContainsFunc(got.Launchers, func(o StartOption) bool { return o.Value == "auto" }) {
			t.Fatalf("launchers missing auto: %+v", got.Launchers)
		}
	}
	for _, item := range got.Launchers {
		if item.Value == "" {
			t.Fatalf("launchers contains empty value: %+v", got.Launchers)
		}
		if item.Value == menu.LauncherInstallValue {
			t.Fatalf("launchers must exclude %q: %+v", menu.LauncherInstallValue, got.Launchers)
		}
		if item.Value != "auto" && !env.harness.backend.ContainerLauncher(item.Value) {
			t.Fatalf("launchers contains non-container %q: %+v", item.Value, got.Launchers)
		}
	}
}

type sessionOptionsAdapter struct {
	*fakeBackend
	session *sessionBackend
}

func (a sessionOptionsAdapter) OpenOptionsSession() (*menu.Session, error) {
	return a.session.OpenOptionsSession()
}

func (a sessionOptionsAdapter) OptionsPolicy(ctx context.Context) (config.PolicySnapshot, error) {
	return a.session.OptionsPolicy(ctx)
}

func (a sessionOptionsAdapter) WriteOptionsPolicy(ctx context.Context, expected uint64, values json.RawMessage) (config.PolicySnapshot, error) {
	return a.session.WriteOptionsPolicy(ctx, expected, values)
}

func TestStartOptionsConfigMissing(t *testing.T) {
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
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("expected missing config at %s", configPath)
	}

	sb := &sessionBackend{session: &remote.Session{Info: api.Project{ID: "p-demo", Name: "demo"}}}
	h := newHarnessWrapped(t, func(base *fakeBackend) Backend {
		return sessionOptionsAdapter{fakeBackend: base, session: sb}
	})
	h.login()
	resp := h.do(http.MethodGet, "/api/projects/demo/start-options", "", nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("config_missing status = %d, want 409", resp.StatusCode)
	}
	if code := errorCode(t, resp); code != "config_missing" {
		t.Fatalf("config_missing code = %q, want config_missing", code)
	}
}

func TestDetailSectionsSanitizationAcceptanceAndPrerequisites(t *testing.T) {
	h := newHarness(t)
	h.login()
	mainSpec := strings.Join([]string{
		"# Main Task Title",
		"",
		"- TYPE: Feature",
		"- SIZE: small",
		"- DIFFICULTY: standard",
		"- RISK: medium",
		"- SCALE: S",
		"",
		"## LIFECYCLE_DECISION",
		"",
		`{"kind":"claim"}`,
		"",
		"## GOAL",
		"",
		"Body with <script>alert(1)</script> [bad](javascript:alert(2)) [good](https://example.com)",
		"",
		"- [x] checkbox in goal must not count",
		"",
		"```markdown",
		"## NOT A HEADING IN BACKTICK FENCE",
		"```",
		"",
		"~~~text",
		"## NOT A HEADING IN TILDE FENCE",
		"~~~",
		"",
		"## ACCEPTANCE_CRITERIA",
		"",
		"- [x] First done",
		"  - [ ] Indented child ignored",
		"  - [x] Indented done ignored",
		"- [ ] Second open",
		"- [x] Third done",
		"",
		"```",
		"- [ ] Checkbox in fence ignored",
		"```",
		"",
		"## DISCUSSION",
		"",
		"```text",
		"PREREQUISITES: 20261217-p1-task, 20261217-p2-task, 20261217-p3-task, 20261217-missing-task",
		"```",
		"",
		"## Custom Extra",
		"",
		"Extra details",
	}, "\n")

	h.backend.tasks["20261217-main-task"] = api.Task{TaskID: "20261217-main-task", State: "working", Revision: 3, Text: mainSpec}
	h.backend.tasks["20261217-p1-task"] = api.Task{TaskID: "20261217-p1-task", State: "done", Revision: 2, Text: "# Done Prereq\n\n- TYPE: Feature\n- RESULT: completed\n"}
	h.backend.tasks["20261217-p2-task"] = api.Task{TaskID: "20261217-p2-task", State: "archived", Revision: 4, Text: "# Archived Completed\n\n- TYPE: Feature\n- RESULT: completed\n"}
	h.backend.tasks["20261217-p3-task"] = api.Task{TaskID: "20261217-p3-task", State: "archived", Revision: 5, Text: "# Archived Cancelled\n\n- TYPE: Feature\n- RESULT: cancelled\n"}

	var detail TaskDetail
	resp := getJSON(t, h, "/api/projects/demo/tasks/20261217-main-task", &detail)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("detail status = %d", resp.StatusCode)
	}

	wantOrder := []struct {
		key   string
		title string
	}{
		{key: "", title: "LIFECYCLE_DECISION"},
		{key: "GOAL", title: "GOAL"},
		{key: "ACCEPTANCE_CRITERIA", title: "ACCEPTANCE_CRITERIA"},
		{key: "DISCUSSION", title: "DISCUSSION"},
		{key: "", title: "Custom Extra"},
	}
	if len(detail.Sections) != len(wantOrder) {
		t.Fatalf("sections len = %d, want %d: %+v", len(detail.Sections), len(wantOrder), detail.Sections)
	}
	for i, want := range wantOrder {
		got := detail.Sections[i]
		if got.Key != want.key || got.Title != want.title {
			t.Errorf("section[%d] = {key:%q title:%q}, want {key:%q title:%q}", i, got.Key, got.Title, want.key, want.title)
		}
		if strings.Contains(got.HTML, "Main Task Title") || strings.Contains(got.HTML, "TYPE: Feature") {
			t.Errorf("section[%d] leaked header: %s", i, got.HTML)
		}
	}
	goalHTML := detail.Sections[1].HTML
	if strings.Contains(goalHTML, "<script") || strings.Contains(goalHTML, "javascript:") {
		t.Fatalf("goal section html was not sanitized: %s", goalHTML)
	}
	if !strings.Contains(goalHTML, `https://example.com`) || !strings.Contains(goalHTML, "NOT A HEADING IN BACKTICK FENCE") || !strings.Contains(goalHTML, "NOT A HEADING IN TILDE FENCE") {
		t.Fatalf("goal section html missing expected content: %s", goalHTML)
	}

	if detail.Acceptance != (AcceptanceProgress{Done: 2, Total: 3}) {
		t.Fatalf("acceptance = %+v, want {Done:2 Total:3}", detail.Acceptance)
	}

	wantPrereqs := []PrerequisiteRef{
		{TaskID: "20261217-p1-task", Title: "Done Prereq", State: "done", Satisfied: true},
		{TaskID: "20261217-p2-task", Title: "Archived Completed", State: "archived", Satisfied: true},
		{TaskID: "20261217-p3-task", Title: "Archived Cancelled", State: "archived", Satisfied: false},
		{TaskID: "20261217-missing-task", Title: "", State: "", Satisfied: false},
	}
	if !slices.Equal(detail.Prerequisites, wantPrereqs) {
		t.Fatalf("prerequisites = %+v, want %+v", detail.Prerequisites, wantPrereqs)
	}
	if !slices.ContainsFunc(detail.Warnings, func(w string) bool { return strings.Contains(w, "20261217-missing-task") }) {
		t.Fatalf("warnings missing failed prerequisite reason: %+v", detail.Warnings)
	}
}

func TestDetailEmptyAcceptanceAndPrerequisitesJSONShape(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.backend.tasks["20261217-empty-task"] = api.Task{
		TaskID: "20261217-empty-task", State: "backlog", Revision: 1,
		Text: "# Bare Card\n\n- TYPE: Chore\n\n## GOAL\n\nJust text.\n",
	}

	resp := h.do(http.MethodGet, "/api/projects/demo/tasks/20261217-empty-task", "", nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var raw map[string]json.RawMessage
	if err := decodeJSON(resp, &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw["prerequisites"]) != "[]" {
		t.Fatalf("prerequisites json = %s, want []", raw["prerequisites"])
	}
	if string(raw["acceptance"]) != `{"done":0,"total":0}` {
		t.Fatalf("acceptance json = %s, want {\"done\":0,\"total\":0}", raw["acceptance"])
	}
}

func TestReadOnlyProjectDetailIncludesSectionsAcceptanceAndPrerequisites(t *testing.T) {
	ro := &fakeReadOnlyProject{
		info: ProjectInfo{ID: "p-alpha", Name: "alpha", ServerURL: "http://127.0.0.1:7979"},
		tasks: map[string]api.Task{
			"20261217-ro-main-task": {
				TaskID: "20261217-ro-main-task", State: "todo", Revision: 2,
				Text: "# Alpha Main\n\n- TYPE: Feature\n\n## GOAL\n\nAlpha goal.\n\n## ACCEPTANCE_CRITERIA\n\n- [x] Ready\n- [ ] Pending\n\n## DISCUSSION\n\n```text\nPREREQUISITES: 20261217-ro-dep-task\n```\n",
			},
			"20261217-ro-dep-task": {
				TaskID: "20261217-ro-dep-task", State: "done", Revision: 1,
				Text: "# Alpha Dep\n\n- TYPE: Feature\n- RESULT: completed\n",
			},
		},
		documents: map[string]api.Document{},
		pages:     make(chan api.EventPage, 1),
	}
	h := newHarnessWrapped(t, func(base *fakeBackend) Backend {
		return &fakeMultiProjectBackend{
			fakeBackend: base,
			projects: []ProjectOption{
				{ID: "p-demo", Name: "demo", IsLocalCWD: true},
				{ID: "p-alpha", Name: "alpha", IsLocalCWD: false},
			},
			readonly: map[string]*fakeReadOnlyProject{"p-alpha": ro},
		}
	})
	h.login()

	var detail TaskDetail
	resp := getJSON(t, h, "/api/projects/p-alpha/tasks/20261217-ro-main-task", &detail)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("readonly detail status = %d", resp.StatusCode)
	}
	if len(detail.AvailableActions) != 0 {
		t.Fatalf("readonly available_actions = %+v, want empty", detail.AvailableActions)
	}
	if len(detail.Sections) != 3 || detail.Sections[0].Key != "GOAL" || detail.Sections[1].Key != "ACCEPTANCE_CRITERIA" || detail.Sections[2].Key != "DISCUSSION" {
		t.Fatalf("readonly sections = %+v", detail.Sections)
	}
	if detail.Acceptance != (AcceptanceProgress{Done: 1, Total: 2}) {
		t.Fatalf("readonly acceptance = %+v, want {Done:1 Total:2}", detail.Acceptance)
	}
	wantPrereqs := []PrerequisiteRef{{TaskID: "20261217-ro-dep-task", Title: "Alpha Dep", State: "done", Satisfied: true}}
	if !slices.Equal(detail.Prerequisites, wantPrereqs) {
		t.Fatalf("readonly prerequisites = %+v, want %+v", detail.Prerequisites, wantPrereqs)
	}
}

func TestDetailSectionsSkipH1PreserveIndentAndCountLowercaseOnly(t *testing.T) {
	h := newHarness(t)
	h.login()

	h.backend.tasks["20261217-h1-task"] = api.Task{
		TaskID: "20261217-h1-task", State: "backlog", Revision: 1,
		Text: "# Card\n\n## GOAL\n\nBefore.\n\n# Appendix\n\nAfter.\n",
	}
	var h1Detail TaskDetail
	if resp := getJSON(t, h, "/api/projects/demo/tasks/20261217-h1-task", &h1Detail); resp.StatusCode != http.StatusOK {
		t.Fatalf("h1 status = %d", resp.StatusCode)
	}
	if len(h1Detail.Sections) != 1 || h1Detail.Sections[0].Key != "GOAL" {
		t.Fatalf("h1 sections = %+v", h1Detail.Sections)
	}
	html := h1Detail.Sections[0].HTML
	if !strings.Contains(html, "Before.") || !strings.Contains(html, "After.") || strings.Contains(html, "Appendix") || strings.Contains(html, "<h1") {
		t.Fatalf("h1 html = %q", html)
	}

	h.backend.tasks["20261217-indent-task"] = api.Task{
		TaskID: "20261217-indent-task", State: "backlog", Revision: 1,
		Text: "# Card\n\n## GOAL\n\n    run-one\n    run-two\n",
	}
	var indentDetail TaskDetail
	if resp := getJSON(t, h, "/api/projects/demo/tasks/20261217-indent-task", &indentDetail); resp.StatusCode != http.StatusOK {
		t.Fatalf("indent status = %d", resp.StatusCode)
	}
	if len(indentDetail.Sections) != 1 || !strings.Contains(indentDetail.Sections[0].HTML, "<pre><code>run-one\nrun-two\n</code></pre>") {
		t.Fatalf("indent html = %q", indentDetail.Sections[0].HTML)
	}

	h.backend.tasks["20261217-case-task"] = api.Task{
		TaskID: "20261217-case-task", State: "backlog", Revision: 1,
		Text: "# Card\n\n## ACCEPTANCE_CRITERIA\n\n- [X] Upper\n- [x] Done\n- [ ] Open\n",
	}
	var caseDetail TaskDetail
	if resp := getJSON(t, h, "/api/projects/demo/tasks/20261217-case-task", &caseDetail); resp.StatusCode != http.StatusOK {
		t.Fatalf("case status = %d", resp.StatusCode)
	}
	if caseDetail.Acceptance != (AcceptanceProgress{Done: 1, Total: 2}) {
		t.Fatalf("case acceptance = %+v, want {Done:1 Total:2}", caseDetail.Acceptance)
	}

	for _, tc := range []struct {
		id   string
		text string
		want []string
		ban  []string
	}{
		{
			id:   "20261217-h1-space-task",
			text: "# Card\n\n## GOAL\n\nBefore.\n\n # Appendix\n\nAfter.\n",
			want: []string{"Before.", "After."},
			ban:  []string{"Appendix", "<h1"},
		},
		{
			id:   "20261217-h1-setext-task",
			text: "# Card\n\n## GOAL\n\nBefore.\n\nAppendix\n========\n\nAfter.\n",
			want: []string{"Before.", "After."},
			ban:  []string{"Appendix", "<h1"},
		},
		{
			id:   "20261217-h1-indent-task",
			text: "# Card\n\n## GOAL\n\nBefore.\n# Appendix\n    run-one\n    run-two\n",
			want: []string{"<p>Before.</p>", "<pre><code>run-one\nrun-two\n</code></pre>"},
			ban:  []string{"Appendix", "<h1"},
		},
		{
			id:   "20261217-h1-hr-task",
			text: "# Card\n\n## GOAL\n\nBefore.\n# Appendix\n---\nAfter.\n",
			want: []string{"<p>Before.</p>", "<hr>", "<p>After.</p>"},
			ban:  []string{"Appendix", "<h1", "<h2"},
		},
	} {
		h.backend.tasks[tc.id] = api.Task{TaskID: tc.id, State: "backlog", Revision: 1, Text: tc.text}
		var d TaskDetail
		if resp := getJSON(t, h, "/api/projects/demo/tasks/"+tc.id, &d); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d", tc.id, resp.StatusCode)
		}
		if len(d.Sections) != 1 || d.Sections[0].Key != "GOAL" {
			t.Fatalf("%s sections = %+v", tc.id, d.Sections)
		}
		got := d.Sections[0].HTML
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s html missing %q: %q", tc.id, w, got)
			}
		}
		for _, b := range tc.ban {
			if strings.Contains(got, b) {
				t.Errorf("%s html contains %q: %q", tc.id, b, got)
			}
		}
	}
}
