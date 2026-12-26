//go:build unix

package menu

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

const (
	ignoredFieldCount = 5
	ignoredAgentCount = 1
	unknownRefCount   = 5
)

var forwardCompatExpectedTerms = []string{
	"future_top", "tui.future", "server.token", "models.kanban.newagent", "agents.badagent",
	"kanban_agent", "kanban_agents.hard", "kanban_agents.frontier", "chat_agent", "reviewers.large.PMQA",
}

func forwardCompatDocument(t *testing.T, withRefs bool) map[string]any {
	t.Helper()
	doc := defaultConfigDoc(t)
	config.OverlaySet(doc, map[string]any{"enabled": true}, "future_top")
	config.OverlaySet(doc, "x", "tui", "future")
	config.OverlaySet(doc, "t", "server", "token")
	config.OverlaySet(doc, map[string]any{"large_model": "m"}, "models", "kanban", "newagent")
	config.OverlaySet(doc, map[string]any{"path": "sh", "dialect": "futuredialect"}, "agents", "badagent")
	if withRefs {
		doc["kanban_agent"] = "newagent"
		doc["kanban_agents"] = map[string]any{"large": "newagent", "small": "codex"}
		doc["chat_agent"] = "newagent"
		doc["reviewers"].(map[string]any)["large"].(map[string]any)["PMQA"] = "newagent"
	}
	return doc
}

func cleanTwin(t *testing.T) map[string]any {
	t.Helper()
	doc := forwardCompatDocument(t, false)
	delete(doc, "future_top")
	config.OverlayDelete(doc, "tui", "future")
	config.OverlayDelete(doc, "server", "token")
	config.OverlayDelete(doc, "models", "kanban", "newagent")
	config.OverlayDelete(doc, "agents", "badagent")
	return doc
}

type configRun struct {
	code           int
	stdout, stderr string
}

func runConfigCommand(t *testing.T, args ...string) configRun {
	t.Helper()
	preserveBoundLanguage(t)
	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(NewConfigCommand(), args...) })
	return configRun{code, stdout, stderr}
}

func TestConfigJSONReportsIgnoredContentAsNotices(t *testing.T) {
	testkit.WriteConfig(t, filepath.Join(t.TempDir(), "config.json"), forwardCompatDocument(t, true), testkit.SetConfigEnv())
	run := runConfigCommand(t, "--json")
	testassert.Eq(t, run.code, 0, "stderr=%q", run.stderr)
	testassert.Eq(t, run.stderr, "")
	var result struct {
		Notices []command.Notice `json:"notices"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(run.stdout), &result))
	counts := map[string]int{}
	var b strings.Builder
	for _, notice := range result.Notices {
		counts[notice.Code]++
		b.WriteString(notice.Code + " " + notice.Message + "\n")
	}
	testassert.Eq(t, counts["config_ignored"], ignoredFieldCount+ignoredAgentCount, "notices=%+v", result.Notices)
	testassert.Eq(t, counts["agent_unusable"], unknownRefCount, "notices=%+v", result.Notices)
	for _, want := range forwardCompatExpectedTerms {
		testassert.Contains(t, b.String(), want)
	}
}

func withReviewers(t *testing.T, reviewers map[string]any) map[string]any {
	t.Helper()
	doc := cleanTwin(t)
	doc["reviewers"] = reviewers
	return doc
}

func withClaudeMirror(t *testing.T) map[string]any {
	t.Helper()
	doc := cleanTwin(t)
	doc["kanban_agent"] = "claude"
	delete(doc, "kanban_agents")
	return doc
}

func withSmallAgent(t *testing.T, agent string) map[string]any {
	t.Helper()
	doc := cleanTwin(t)
	doc["kanban_agents"] = map[string]any{"large": "codex", "small": agent}
	return doc
}

func TestConfigOutputEqualsThatWithoutTheIgnoredContent(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		dirty, clean               func(t *testing.T) map[string]any
		notices                    int
		dirtyOverlay, cleanOverlay map[string]any
	}{
		{name: "unknown keys", dirty: func(t *testing.T) map[string]any { return forwardCompatDocument(t, false) }, clean: cleanTwin, notices: ignoredFieldCount + ignoredAgentCount},
		{name: "unknown agent references and the rest", dirty: func(t *testing.T) map[string]any { return forwardCompatDocument(t, true) }, clean: cleanTwin, notices: ignoredFieldCount + ignoredAgentCount + unknownRefCount},
		{name: "reviewers with only roles of a newer version", notices: 1,
			dirty: func(t *testing.T) map[string]any {
				return withReviewers(t, map[string]any{"large": map[string]any{"FutureRole": "codex"}})
			},
			clean: func(t *testing.T) map[string]any { return withReviewers(t, map[string]any{"large": map[string]any{}}) }},
		{name: "a tui section of only unknown keys", notices: 1,
			dirty: func(t *testing.T) map[string]any {
				doc := cleanTwin(t)
				doc["tui"] = map[string]any{"future": 1}
				return doc
			},
			clean: func(t *testing.T) map[string]any { doc := cleanTwin(t); delete(doc, "tui"); return doc }},
		{name: "an unknown kanban_agent in the project overlay", notices: 5,
			dirty:        withClaudeMirror,
			clean:        withClaudeMirror,
			dirtyOverlay: map[string]any{"kanban_agent": "futureagent", "tui": map[string]any{"refresh": 45}},
			cleanOverlay: map[string]any{"tui": map[string]any{"refresh": 45}}},
		{name: "an unknown agent under a legacy reviewer role", notices: 2,
			dirty: func(t *testing.T) map[string]any {
				return withReviewers(t, map[string]any{"PM": "futureagent", "QA": "codex"})
			},
			clean: func(t *testing.T) map[string]any { return withReviewers(t, map[string]any{"QA": "codex"}) }},
		{name: "a legacy reviewer and a tui section of only unknown keys", notices: 3,
			dirty: func(t *testing.T) map[string]any {
				doc := withReviewers(t, map[string]any{"PM": "futureagent"})
				doc["tui"] = map[string]any{"future": 1}
				return doc
			},
			clean: func(t *testing.T) map[string]any {
				doc := withReviewers(t, map[string]any{})
				delete(doc, "tui")
				return doc
			}},
		{name: "unknown agents in both layers", notices: 2,
			dirty: func(t *testing.T) map[string]any { return withSmallAgent(t, "oldfuture") },
			clean: func(t *testing.T) map[string]any {
				doc := cleanTwin(t)
				doc["kanban_agents"] = map[string]any{"large": "codex"}
				return doc
			},
			dirtyOverlay: map[string]any{"kanban_agents": map[string]any{"small": "futureagent"}, "tui": map[string]any{"refresh": 45}},
			cleanOverlay: map[string]any{"tui": map[string]any{"refresh": 45}}},
		{name: "an unknown agent in the project overlay", notices: 2,
			dirty:        func(t *testing.T) map[string]any { return withSmallAgent(t, "claude") },
			clean:        func(t *testing.T) map[string]any { return withSmallAgent(t, "claude") },
			dirtyOverlay: map[string]any{"kanban_agents": map[string]any{"small": "futureagent"}, "tui": map[string]any{"refresh": 45}},
			cleanOverlay: map[string]any{"tui": map[string]any{"refresh": 45}}},
		{name: "an unknown tui key and an unknown small agent under an empty overlay tui", notices: 3,
			dirty: func(t *testing.T) map[string]any {
				doc := withSmallAgent(t, "futureagent")
				doc["tui"] = map[string]any{"future": 1}
				return doc
			},
			clean: func(t *testing.T) map[string]any {
				doc := withSmallAgent(t, "codex")
				delete(doc, "tui")
				config.OverlayDelete(doc, "kanban_agents", "small")
				return doc
			},
			dirtyOverlay: map[string]any{"tui": map[string]any{}, "language": "en"},
			cleanOverlay: map[string]any{"language": "en"}},
		{name: "a built-in agents entry of only unknown keys", notices: 1,
			dirty: func(t *testing.T) map[string]any {
				doc := cleanTwin(t)
				doc["agents"] = map[string]any{"codex": map[string]any{"future_key": 1}}
				return doc
			},
			clean: func(t *testing.T) map[string]any { doc := cleanTwin(t); delete(doc, "agents"); return doc }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			t.Setenv(config.EnvConfig, path)
			project := t.TempDir()
			t.Chdir(project)
			overlayPath := filepath.Join(project, config.OverlayFilename)
			testkit.WriteConfig(t, path, tc.dirty(t))
			if tc.dirtyOverlay != nil {
				testkit.WriteConfig(t, overlayPath, tc.dirtyOverlay)
			}
			dirtyJSON, dirtyText := runConfigCommand(t, "--json"), runConfigCommand(t)
			testkit.WriteConfig(t, path, tc.clean(t))
			if tc.cleanOverlay != nil {
				testkit.WriteConfig(t, overlayPath, tc.cleanOverlay)
			}
			cleanJSON, cleanText := runConfigCommand(t, "--json"), runConfigCommand(t)
			for name, run := range map[string]configRun{"dirty --json": dirtyJSON, "clean --json": cleanJSON, "clean": cleanText, "dirty": dirtyText} {
				testassert.Eq(t, run.code, 0, "%s: stderr=%q", name, run.stderr)
			}
			testassert.Eq(t, dirtyJSON.stderr, "")
			testassert.Eq(t, cleanJSON.stderr, "")
			var dirtyObject, cleanObject map[string]any
			testassert.NoErr(t, json.Unmarshal([]byte(dirtyJSON.stdout), &dirtyObject))
			testassert.NoErr(t, json.Unmarshal([]byte(cleanJSON.stdout), &cleanObject))
			testassert.NoKey(t, cleanObject, "notices", "a configuration without ignored content has notices: %s", cleanJSON.stdout)
			notices, _ := dirtyObject["notices"].([]any)
			testassert.Len(t, notices, tc.notices, "stdout=%s", dirtyJSON.stdout)
			delete(dirtyObject, "notices")
			testassert.True(t, jsonEqual(t, dirtyObject, cleanObject), "stdout differs apart from notices:\n%s\n%s", dirtyJSON.stdout, cleanJSON.stdout)
			testassert.Eq(t, dirtyText.stdout, cleanText.stdout)
			testassert.Eq(t, cleanText.stderr, "")
			testassert.Len(t, strings.Split(strings.TrimSpace(dirtyText.stderr), "\n"), tc.notices, "stderr:\n%s", dirtyText.stderr)
		})
	}
}

func TestConfigTextReportsUnknownAgentReferencesOnStderr(t *testing.T) {
	testkit.WriteConfig(t, filepath.Join(t.TempDir(), "config.json"), forwardCompatDocument(t, true), testkit.SetConfigEnv())
	run := runConfigCommand(t)
	testassert.Eq(t, run.code, 0, "stderr=%q", run.stderr)
	for _, want := range []string{"kanban_agent", "kanban_agents.hard", "kanban_agents.frontier", "chat_agent", "reviewers.large.PMQA", "newagent"} {
		testassert.Contains(t, run.stderr, want)
	}
	testassert.NotContains(t, run.stdout, "future_top")
}

type doctorJSONRun struct {
	code    int
	healthy bool
	lines   []doctorLine
	stdout  string
	stderr  string
}

func runDoctorWith(t *testing.T, h *harness, doc map[string]any) doctorJSONRun {
	t.Helper()
	h.writeConfig(doc)
	stubConfirmations(t, nil)
	code, stdout, stderr := runDoctorJSON(t)
	var result struct {
		Healthy bool         `json:"healthy"`
		Lines   []doctorLine `json:"lines"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &result), "doctor --json: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	return doctorJSONRun{code, result.Healthy, result.Lines, stdout, stderr}
}

func doctorText(run doctorJSONRun) string {
	text := make([]string, len(run.lines))
	for i, line := range run.lines {
		text[i] = line.Level + " " + line.Message
	}
	return strings.Join(text, "\n")
}

func TestDoctorListsIgnoredContentAndStaysHealthy(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	t.Setenv("PATH", h.fakeBin)
	doc := forwardCompatDocument(t, true)
	doc["launcher"] = "foreground"
	dirty := runDoctorWith(t, h, doc)
	testassert.Eq(t, dirty.stderr, "")
	joined := doctorText(dirty)
	for _, want := range forwardCompatExpectedTerms {
		testassert.Contains(t, joined, want)
	}
	twin := cleanTwin(t)
	twin["launcher"] = "foreground"
	twin["kanban_agent"], twin["chat_agent"] = "newagent", "newagent"
	twin["kanban_agents"] = map[string]any{"large": "newagent", "small": "codex"}
	twin["reviewers"].(map[string]any)["large"].(map[string]any)["PMQA"] = "newagent"
	twinRun := runDoctorWith(t, h, twin)
	testassert.True(t, twinRun.healthy, "probe environment unhealthy without ignored content: code=%d\n%s", twinRun.code, doctorText(twinRun))
	testassert.True(t, dirty.healthy && dirty.code == 0, "ignored content made installation unhealthy: code=%d\n%s", dirty.code, joined)
	levels := map[string]string{}
	for _, line := range dirty.lines {
		for _, key := range []string{"future_top", "agents.badagent", "reviewers.large.PMQA"} {
			if strings.Contains(line.Message, key) {
				levels[key] = line.Level
			}
		}
	}
	testassert.Eq(t, levels["future_top"], LevelInfo)
	testassert.Eq(t, levels["agents.badagent"], LevelInfo)
	testassert.Eq(t, levels["reviewers.large.PMQA"], LevelWarning)
	testassert.True(t, slices.ContainsFunc(dirty.lines, func(l doctorLine) bool { return l.Level == LevelOK }), "doctor produced no ok line:\n%s", joined)
}

func TestDoctorTextListsIgnoredContent(t *testing.T) {
	preserveBoundLanguage(t)
	h := newHarness(t)
	doc := forwardCompatDocument(t, true)
	doc["launcher"] = "foreground"
	h.writeConfig(doc)
	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(NewDoctorCommand()) })
	testassert.True(t, code == 0 || code == 1, "code=%d stdout=%q stderr=%q", code, stdout, stderr)
	text := stdout + stderr
	for _, want := range forwardCompatExpectedTerms {
		testassert.Contains(t, text, want)
	}
}

func TestDoctorAggregatesLegacyAgentMigrationHintAsInfo(t *testing.T) {
	preserveBoundLanguage(t)
	h := newHarness(t)
	h.installFake(false)
	t.Setenv("PATH", h.fakeBin)

	doc := cleanTwin(t)
	doc["launcher"] = "foreground"
	config.OverlaySet(doc, map[string]any{"dialect": "agy", "path": "/custom/agy-1"}, "agents", "agy-1")
	config.OverlaySet(doc, map[string]any{"future_flag": true}, "agents", "claude")
	run := runDoctorWith(t, h, doc)
	testassert.True(t, run.healthy && run.code == 0, "legacy inline agent fields must keep doctor healthy: code=%d\n%s", run.code, doctorText(run))
	idx := slices.IndexFunc(run.lines, func(l doctorLine) bool {
		return strings.Contains(l.Message, "kander agent migrate --dry-run") && strings.Contains(l.Message, "agy-1")
	})
	testassert.True(t, idx >= 0, "doctor missed aggregated legacy agent migration hint:\n%s", doctorText(run))
	testassert.Eq(t, run.lines[idx].Level, LevelInfo)
	testassert.NotContains(t, run.lines[idx].Message, "claude")

	futureOnly := cleanTwin(t)
	futureOnly["launcher"] = "foreground"
	config.OverlaySet(futureOnly, map[string]any{"future_flag": true}, "agents", "claude")
	testassert.NotContains(t, doctorText(runDoctorWith(t, h, futureOnly)), "kander agent migrate --dry-run")
}

func TestOptionsBeforeWelcomeKeepsUnknownAgentReferences(t *testing.T) {
	isolateOverlay(t)
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	for _, name := range []string{"claude", "codex"} {
		testkit.WriteExecutable(t, h.fakeBin, name, "#!/bin/sh\necho fixture\n")
	}
	t.Setenv(config.EnvConfig, h.configPath)
	doc := defaultPayload(map[string]any{
		"welcome_complete": false, "kanban_agent": "newagent", "launcher": "foreground", "language": "en",
		"kanban_agents": map[string]any{"large": "newagent", "small": "newagent"},
		"reviewers": map[string]any{
			"large": map[string]any{"PMQA": "newagent", "Security": "newagent"},
			"small": map[string]any{"PMQA": "newagent", "Security": "newagent"},
		},
	})
	h.writeConfig(doc)
	session, err := NewSession(mustLoad(t, false), true)
	testassert.NoErr(t, err)
	cfg := session.Config
	testassert.Eq(t, cfg.KanbanAgent, "newagent")
	for _, tier := range config.ExecutionTiers {
		testassert.Eq(t, cfg.KanbanAgents[tier], "newagent")
	}
	testassert.Eq(t, cfg.Reviewers["large"]["PMQA"], "newagent")
	testassert.Eq(t, cfg.Reviewers["small"]["Security"], "newagent")
}

func TestOptionsBeforeWelcomeFallsBackToAnInstalledAgentAndKeepsTheUnknownMirror(t *testing.T) {
	isolateOverlay(t)
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	for _, name := range []string{"codex", "grok"} {
		testkit.WriteExecutable(t, h.fakeBin, name, "#!/bin/sh\necho fixture\n")
	}
	t.Setenv(config.EnvConfig, h.configPath)
	h.writeDefault(map[string]any{
		"welcome_complete": false, "kanban_agent": "futureagent", "launcher": "foreground", "language": "en",
		"kanban_agents": map[string]any{"large": "codex", "small": "claude"},
	})
	session, err := NewSession(mustLoad(t, false), true)
	testassert.NoErr(t, err)
	saveSession(t, session)
	saved := mustLoad(t, false)
	testassert.Eq(t, saved.KanbanAgent, "futureagent")
	testassert.Eq(t, saved.KanbanAgents["hard"], "codex")
	testassert.Eq(t, saved.KanbanAgents["frontier"], "codex")
	for _, tier := range []string{"standard", "routine"} {
		got := saved.KanbanAgents[tier]
		testassert.True(t, config.HasAgent(got) && got != "claude", "%s must fall back to an installed agent, got %q", tier, got)
	}
}

func init() {
	extraOpeners = append(extraOpeners, sessionOpener{
		name: "NewSession",
		setup: func(t *testing.T) {
			h := newHarness(t)
			h.installFake(false)
			t.Setenv("PATH", h.fakeBin)
		},
		open: func(t *testing.T, existing *config.Config) *Session {
			t.Helper()
			session, err := NewSession(existing, true)
			return testassert.Must(t, session, err)
		},
	})
}

func TestConfigJSONShowsExecutorCodeMode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		agents map[string]any
		want   bool
	}{
		{"missing", nil, false},
		{"on", map[string]any{"claude": map[string]any{"executor_code_mode": true}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			payload := map[string]any{"language": "en"}
			if tc.agents != nil {
				payload["agents"] = tc.agents
			}
			h.writeDefault(payload)
			out, _ := h.mustRun("config", "--json")
			var result struct {
				Agents map[string]map[string]any `json:"agents"`
			}
			testassert.NoErr(t, json.Unmarshal([]byte(out), &result))
			testassert.Eq[any](t, testassert.HasKey(t, result.Agents["claude"], "executor_code_mode"), tc.want)
		})
	}
}

func TestDoctorWarnsAboutOverlayAndMisplacedExecutorCodeMode(t *testing.T) {
	h := newHarness(t)
	h.writeDefault(map[string]any{"launcher": "foreground", "language": "en",
		"agents": map[string]any{"codex": map[string]any{"executor_code_mode": true}}})
	work := t.TempDir()
	t.Chdir(work)
	testkit.WriteConfig(t, filepath.Join(work, config.OverlayFilename), `{"agents":{"claude":{"executor_code_mode":true}}}`)
	lines := CaptureReport(func() { printDoctorWithTools(TerminalTools{}, false) })
	var overlayWarned, misplacedWarned bool
	for _, line := range lines {
		if line.Level != LevelWarning {
			continue
		}
		overlayWarned = overlayWarned || (strings.Contains(line.Text, "agents.claude.executor_code_mode") && strings.Contains(line.Text, config.OverlayFilename))
		misplacedWarned = misplacedWarned || strings.Contains(line.Text, "agents.codex.executor_code_mode")
	}
	testassert.True(t, overlayWarned && misplacedWarned, "overlay=%t misplaced=%t: %+v", overlayWarned, misplacedWarned, lines)
}

func TestConfigBriefKeepsTheWorkflowKeysAndMergesNotices(t *testing.T) {
	testkit.WriteConfig(t, filepath.Join(t.TempDir(), "config.json"), forwardCompatDocument(t, true), testkit.SetConfigEnv())
	full := runConfigCommand(t, "--json")
	brief := runConfigCommand(t, "--json", "--brief")
	testassert.Eq(t, brief.code, 0, "stderr=%q", brief.stderr)
	testassert.Eq(t, brief.stderr, "")
	var all, short map[string]json.RawMessage
	testassert.NoErr(t, json.Unmarshal([]byte(full.stdout), &all))
	testassert.NoErr(t, json.Unmarshal([]byte(brief.stdout), &short))
	want := []string{"agent_language", "git", "issue", "kanban_agents", "language", "launcher", "notices", "project_policy", "review_mode", "review_stages", "reviewers"}
	testassert.Eq(t, strings.Join(slices.Sorted(maps.Keys(short)), " "), strings.Join(want, " "))
	for key, value := range short {
		if key != "notices" {
			testassert.Eq(t, string(value), string(all[key]), key)
		}
	}
	var notices []command.Notice
	testassert.NoErr(t, json.Unmarshal(short["notices"], &notices))
	seen := map[string]string{}
	for _, notice := range notices {
		testassert.Eq(t, seen[notice.Code], "", "repeated %s", notice.Code)
		seen[notice.Code] = notice.Message
	}
	testassert.True(t, strings.Contains(seen["config_ignored"], "and 5 more") && seen["agent_unusable"] != "", "notices=%v", seen)
}

func TestConfigBriefTextIsShorterThanTheFullSummary(t *testing.T) {
	testkit.WriteConfig(t, filepath.Join(t.TempDir(), "config.json"), forwardCompatDocument(t, true), testkit.SetConfigEnv())
	full := runConfigCommand(t)
	brief := runConfigCommand(t, "--brief")
	testassert.Eq(t, brief.code, 0, "stderr=%q", brief.stderr)
	testassert.True(t, len(brief.stdout) < len(full.stdout), "brief=%q", brief.stdout)
	testassert.True(t, strings.Count(brief.stderr, "\n") < strings.Count(full.stderr, "\n"), "brief stderr=%q", brief.stderr)
}

func TestConfigBriefTextShowsTheCombinedReview(t *testing.T) {
	testkit.WriteConfig(t, filepath.Join(t.TempDir(), "config.json"), forwardCompatDocument(t, true), testkit.SetConfigEnv())
	cfg, err := config.Load(true)
	testassert.NoErr(t, err)
	cfg.CombinedReview = map[string]map[string]string{"large": {"agent": "codex", "model": "sample-model", "effort": "high"}}
	_, err = config.Save(cfg)
	testassert.NoErr(t, err)
	brief := runConfigCommand(t, "--brief")
	testassert.Eq(t, brief.code, 0, "stderr=%q", brief.stderr)
	testassert.Contains(t, brief.stdout, config.Text("config.combined_review")+" "+config.Text("config.large")+": codex sample-model high")
}
