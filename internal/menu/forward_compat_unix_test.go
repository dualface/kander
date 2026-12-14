//go:build unix

package menu

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/testassert"
)

// Content only a newer version writes, in the three kinds the loader reports: unknown keys
// (including one in the v2-only server section), an agents entry this version cannot use, and
// roles that name an agent it does not know.
const (
	ignoredFieldCount = 5 // future_top, tui.future, server.token, agents.badagent.path, agents.badagent.dialect
	ignoredAgentCount = 1 // models.kanban.newagent
	unknownRefCount   = 5 // kanban_agent, kanban_agents.frontier, kanban_agents.hard, chat_agent, reviewers.large.PMQA
)

func forwardCompatDocument(t *testing.T, withRefs bool) map[string]any {
	t.Helper()
	base := config.DefaultConfig()
	base.WelcomeComplete = true
	base.Language = "en"
	data, err := json.Marshal(base)
	testassert.NoErr(t, err)
	var doc map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &doc))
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

// cleanTwin is the same configuration without the content of a newer version.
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

func noticeCounts(t *testing.T, notices []command.Notice) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for _, notice := range notices {
		counts[notice.Code]++
	}
	return counts
}

func TestConfigJSONReportsIgnoredContentAsNotices(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	writeDoc(t, path, forwardCompatDocument(t, true))
	run := runConfigCommand(t, "--json")
	testassert.False(t, run.code != 0 || run.stderr != "", "code=%d stderr=%q", run.code, run.stderr)
	var result struct {
		Notices []command.Notice `json:"notices"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(run.stdout), &result))
	counts := noticeCounts(t, result.Notices)
	testassert.
		// Every item is one notice: an unknown agent reference is agent_unusable,
		// every other ignored item is config_ignored.
		False(t, counts["config_ignored"] != ignoredFieldCount+ignoredAgentCount || counts["agent_unusable"] != unknownRefCount, "notices=%+v", result.Notices)
	text := ""
	for _, notice := range result.Notices {
		text += notice.Code + " " + notice.Message + "\n"
	}
	for _, want := range []string{"future_top", "tui.future", "server.token", "models.kanban.newagent", "agents.badagent", "kanban_agent", "kanban_agents.hard", "kanban_agents.frontier", "chat_agent", "reviewers.large.PMQA"} {
		testassert.False(t, strings.Count(text, want) < 1, "no notice names %q:\n%s", want, text)
	}
}

// unusableBuiltinDocument is a configuration whose built-in codex entry this version cannot use,
// with the user's own model for it; the twin lacks only that entry.
func unusableBuiltinDocument(t *testing.T, unusable bool) map[string]any {
	t.Helper()
	doc := cleanTwin(t)
	config.OverlaySet(doc, "user-model", "models", "kanban", "codex", "large_model")
	if unusable {
		doc["agents"] = map[string]any{"codex": map[string]any{
			"args":    map[string]any{"start": []any{}, "resume": []any{}},
			"session": map[string]any{"mode": "hook:future-hook"},
		}}
	}
	return doc
}

func withReviewers(t *testing.T, reviewers map[string]any) map[string]any {
	t.Helper()
	doc := cleanTwin(t)
	doc["reviewers"] = reviewers
	return doc
}

func withEmptyProgramStatus(t *testing.T) map[string]any {
	t.Helper()
	doc := cleanTwin(t)
	doc["agents"] = map[string]any{"codex": map[string]any{"path": "codex", "program_status": map[string]any{}}}
	return doc
}

// withClaudeMirror sets kanban_agent to claude and leaves the scales to derive from it.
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

// With ignored content the output of kander config is the output of the same configuration
// without that content, apart from the notices: unknown keys, an unusable custom agent, an
// unusable built-in agent (whose models stay in the output), and roles that name unknown agents
// (which show the value they have without the key).
func TestConfigOutputEqualsThatWithoutTheIgnoredContent(t *testing.T) {
	for _, tc := range []struct {
		name         string
		dirty, clean func(t *testing.T) map[string]any
		notices      int
		// The project overlay of each side; nil means the file is absent. The twins of a case
		// with an overlay both have one, so the printed overlay path is the same.
		dirtyOverlay, cleanOverlay map[string]any
	}{
		{name: "unknown keys", dirty: func(t *testing.T) map[string]any { return forwardCompatDocument(t, false) }, clean: cleanTwin, notices: ignoredFieldCount + ignoredAgentCount},
		{name: "unknown agent references and the rest", dirty: func(t *testing.T) map[string]any { return forwardCompatDocument(t, true) }, clean: cleanTwin, notices: ignoredFieldCount + ignoredAgentCount + unknownRefCount},
		// A scope reviewers object that holds only roles of a newer version stays a reviewers
		// object: the twin has empty role objects.
		{name: "reviewers with only roles of a newer version", notices: 1,
			dirty: func(t *testing.T) map[string]any {
				return withReviewers(t, map[string]any{"large": map[string]any{"FutureRole": "codex"}})
			},
			clean: func(t *testing.T) map[string]any { return withReviewers(t, map[string]any{"large": map[string]any{}}) }},
		// A section that holds only unknown keys is the same as no section; the required tui
		// section cannot stay as an empty object.
		{name: "a tui section of only unknown keys", notices: 1,
			dirty: func(t *testing.T) map[string]any {
				doc := cleanTwin(t)
				doc["tui"] = map[string]any{"future": 1}
				return doc
			},
			clean: func(t *testing.T) map[string]any {
				doc := cleanTwin(t)
				delete(doc, "tui")
				return doc
			}},
		// The overlay names an unknown agent for the legacy mirror kanban_agent while the scope
		// sets none for the tiers: all tiers show what the scope gives, not a default.
		{name: "an unknown kanban_agent in the project overlay", notices: 5,
			dirty:        withClaudeMirror,
			clean:        withClaudeMirror,
			dirtyOverlay: map[string]any{"kanban_agent": "futureagent", "tui": map[string]any{"refresh": 45}},
			cleanOverlay: map[string]any{"tui": map[string]any{"refresh": 45}}},
		// A legacy flat reviewers object names the unknown agent under PM, which folds into PMQA.
		{name: "an unknown agent under a legacy reviewer role", notices: 2,
			dirty: func(t *testing.T) map[string]any {
				return withReviewers(t, map[string]any{"PM": "futureagent", "QA": "codex"})
			},
			clean: func(t *testing.T) map[string]any { return withReviewers(t, map[string]any{"QA": "codex"}) }},
		// Two removals in one scope file need opposite treatment of the emptied parent: the
		// optional tui section disappears, the required reviewers object stays.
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
		// Both layers name an unknown agent for small; the overlay's wins, and removing it must
		// not show the scope's.
		{name: "unknown agents in both layers", notices: 2,
			dirty: func(t *testing.T) map[string]any {
				doc := withSmallAgent(t, "oldfuture")
				return doc
			},
			clean: func(t *testing.T) map[string]any {
				doc := cleanTwin(t)
				doc["kanban_agents"] = map[string]any{"large": "codex"}
				return doc
			},
			dirtyOverlay: map[string]any{"kanban_agents": map[string]any{"small": "futureagent"}, "tui": map[string]any{"refresh": 45}},
			cleanOverlay: map[string]any{"tui": map[string]any{"refresh": 45}}},
		// The project overlay moves small to an agent this version does not know: the output shows
		// what the scope gives small, as the twin without that overlay value does.
		{name: "an unknown agent in the project overlay", notices: 2,
			dirty:        func(t *testing.T) map[string]any { return withSmallAgent(t, "claude") },
			clean:        func(t *testing.T) map[string]any { return withSmallAgent(t, "claude") },
			dirtyOverlay: map[string]any{"kanban_agents": map[string]any{"small": "futureagent"}, "tui": map[string]any{"refresh": 45}},
			cleanOverlay: map[string]any{"tui": map[string]any{"refresh": 45}}},
		// The scope's tui holds only an unknown key and an unknown agent stands in for small; the
		// overlay's empty tui is no part of the reference once the scope has none either, so both
		// reference layers omit tui and the output shows the default tui. The agent is not shown.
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
		// A built-in agent entry of only unknown keys is no entry of its layer.
		{name: "a built-in agents entry of only unknown keys", notices: 1,
			dirty: func(t *testing.T) map[string]any {
				doc := cleanTwin(t)
				doc["agents"] = map[string]any{"codex": map[string]any{"future_key": 1}}
				return doc
			},
			clean: func(t *testing.T) map[string]any {
				doc := cleanTwin(t)
				delete(doc, "agents")
				return doc
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			t.Setenv(config.EnvConfig, path)
			project := t.TempDir()
			t.Chdir(project)
			overlayPath := filepath.Join(project, config.OverlayFilename)
			writeDoc(t, path, tc.dirty(t))
			if tc.dirtyOverlay != nil {
				writeDoc(t, overlayPath, tc.dirtyOverlay)
			}
			dirtyJSON, dirtyText := runConfigCommand(t, "--json"), runConfigCommand(t)
			writeDoc(t, path, tc.clean(t))
			if tc.cleanOverlay != nil {
				writeDoc(t, overlayPath, tc.cleanOverlay)
			}
			cleanJSON, cleanText := runConfigCommand(t, "--json"), runConfigCommand(t)
			for name, run := range map[string]configRun{"dirty --json": dirtyJSON, "clean --json": cleanJSON, "clean": cleanText, "dirty": dirtyText} {
				testassert.Eq(t, run.code, 0, "%s: code=%d stderr=%q", name, run.code, run.stderr)
			}
			testassert.
				// With --json the notices are a field of the result and stderr stays empty.
				False(t, dirtyJSON.stderr != "" || cleanJSON.stderr != "", "stderr with --json: %q %q", dirtyJSON.stderr, cleanJSON.stderr)
			var dirtyObject, cleanObject map[string]any
			testassert.NoErr(t, json.Unmarshal([]byte(dirtyJSON.stdout), &dirtyObject))
			testassert.NoErr(t, json.Unmarshal([]byte(cleanJSON.stdout), &cleanObject))
			testassert.NoKey(t, cleanObject, "notices", "a configuration without ignored content has notices: %s", cleanJSON.stdout)
			notices, _ := dirtyObject["notices"].([]any)
			if len(notices) != tc.notices {
				t.Fatalf("notices=%d want %d: %s", len(notices), tc.notices, dirtyJSON.stdout)
			}
			delete(dirtyObject, "notices")
			testassert.True(t, jsonEqual(t, dirtyObject, cleanObject), "stdout differs apart from notices:\n%s\n%s", dirtyJSON.stdout, cleanJSON.stdout)
			testassert.Eq(t, // Without --json the same lines go to stderr and stdout is unchanged.
				dirtyText.stdout, cleanText.stdout, "stdout changed by ignored content:\n%s\n---\n%s", dirtyText.stdout, cleanText.stdout)
			testassert.Eq(t, cleanText.stderr, "", "stderr of a clean configuration: %q", cleanText.stderr)
			if lines := strings.Split(strings.TrimSpace(dirtyText.stderr), "\n"); len(lines) != tc.notices {
				t.Fatalf("stderr lines=%d want %d:\n%s", len(lines), tc.notices, dirtyText.stderr)
			}
		})
	}
}

func TestConfigTextReportsUnknownAgentReferencesOnStderr(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	writeDoc(t, path, forwardCompatDocument(t, true))
	run := runConfigCommand(t)
	testassert.Eq(t, run.code, 0, "code=%d stderr=%q", run.code, run.stderr)
	for _, want := range []string{"kanban_agent", "kanban_agents.hard", "kanban_agents.frontier", "chat_agent", "reviewers.large.PMQA", "newagent"} {
		testassert.Contains(t, run.stderr, want, "stderr misses %q:\n%s", want, run.stderr)
	}
	testassert.NotContains(t, run.stdout, "future_top", "ignored content reached stdout:\n%s", run.stdout)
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
	old := confirmationsOf
	confirmationsOf = func(TerminalTools, []install.PathKanderBinary) []string { return nil }
	t.Cleanup(func() { confirmationsOf = old })
	code, stdout, stderr := runDoctorJSON(t)
	var result struct {
		Healthy bool         `json:"healthy"`
		Lines   []doctorLine `json:"lines"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &result), "doctor --json: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	return doctorJSONRun{code, result.Healthy, result.Lines, stdout, stderr}
}

func doctorText(run doctorJSONRun) string {
	var text []string
	for _, line := range run.lines {
		text = append(text, line.Level+" "+line.Message)
	}
	return strings.Join(text, "\n")
}

func TestDoctorListsIgnoredContentAndStaysHealthy(t *testing.T) {
	h := newHarness(t)
	// A fixed probe environment: the three agents of the fake directory are installed and are the
	// only ones PATH reaches, so the verdict does not depend on the machine.
	h.installFake(false)
	t.Setenv("PATH", h.fakeBin)
	doc := forwardCompatDocument(t, true)
	doc["launcher"] = "foreground"
	dirty := runDoctorWith(t, h, doc)
	testassert.Eq(t, dirty.stderr, "", "stderr with --json: %q", dirty.stderr)
	joined := doctorText(dirty)
	for _, want := range []string{"future_top", "tui.future", "server.token", "models.kanban.newagent", "agents.badagent", "kanban_agent", "kanban_agents.hard", "kanban_agents.frontier", "chat_agent", "reviewers.large.PMQA"} {
		testassert.Contains(t, joined, want, "doctor lines miss %q:\n%s", want, joined)
	}
	// Ignored content never makes the installation unhealthy. In the fixed probe environment the
	// control (the same configuration without the ignored keys and the unusable entry, which
	// keeps the unknown references) and the configuration under test must both be healthy.
	twin := cleanTwin(t)
	twin["launcher"] = "foreground"
	twin["kanban_agent"], twin["chat_agent"] = "newagent", "newagent"
	twin["kanban_agents"] = map[string]any{"large": "newagent", "small": "codex"}
	twin["reviewers"].(map[string]any)["large"].(map[string]any)["PMQA"] = "newagent"
	twinRun := runDoctorWith(t, h, twin)
	if !twinRun.healthy {
		t.Fatalf("the probe environment is not healthy even without ignored content: code=%d\n%s", twinRun.code, doctorText(twinRun))
	}
	testassert.False(t, !dirty.healthy || dirty.code != 0, "ignored content made the installation unhealthy: code=%d\n%s", dirty.code, joined)
	// Unknown keys are info lines, an unusable agent and unknown references are warnings.
	levels := map[string]string{}
	for _, line := range dirty.lines {
		for _, key := range []string{"future_top", "agents.badagent", "reviewers.large.PMQA"} {
			if strings.Contains(line.Message, key) {
				levels[key] = line.Level
			}
		}
	}
	testassert.False(t, levels["future_top"] != LevelInfo || levels["agents.badagent"] != LevelInfo || levels["reviewers.large.PMQA"] != LevelWarning, "levels=%v\n%s", levels, joined)
	testassert.True(t, slices.ContainsFunc(dirty.lines, func(l doctorLine) bool { return l.Level == LevelOK }), "doctor produced no ok line:\n%s", joined)
}

func TestDoctorTextListsIgnoredContent(t *testing.T) {
	preserveBoundLanguage(t)
	h := newHarness(t)
	doc := forwardCompatDocument(t, true)
	doc["launcher"] = "foreground"
	h.writeConfig(doc)
	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(NewDoctorCommand()) })
	testassert.False(t, code != 0 && code != 1, "code=%d stdout=%q stderr=%q", code, stdout, stderr)
	text := stdout + stderr
	for _, want := range []string{"future_top", "tui.future", "server.token", "models.kanban.newagent", "agents.badagent", "kanban_agent", "kanban_agents.hard", "kanban_agents.frontier", "chat_agent", "reviewers.large.PMQA"} {
		testassert.Contains(t, text, want, "doctor text misses %q:\n%s", want, text)
	}
}

func TestDoctorAggregatesLegacyAgentMigrationHintAsInfo(t *testing.T) {
	preserveBoundLanguage(t)
	h := newHarness(t)

	// Legacy inline agent keys trigger an aggregated LevelInfo migration hint without making doctor unhealthy.
	doc := cleanTwin(t)
	doc["launcher"] = "foreground"
	config.OverlaySet(doc, map[string]any{"dialect": "agy", "path": "/custom/agy-1"}, "agents", "agy-1")
	config.OverlaySet(doc, map[string]any{"future_flag": true}, "agents", "claude")
	run := runDoctorWith(t, h, doc)
	if !run.healthy || run.code != 0 {
		t.Fatalf("legacy inline agent fields must keep doctor healthy: code=%d\n%s", run.code, doctorText(run))
	}
	foundHint := false
	for _, line := range run.lines {
		if strings.Contains(line.Message, "kander agent migrate --dry-run") && strings.Contains(line.Message, "agy-1") {
			testassert.Eq(t, line.Level, LevelInfo, "migration hint level=%q, want %q: %s", line.Level, LevelInfo, line.Message)
			testassert.NotContains(t, line.Message, "claude", "future-only agent claude must not appear in legacy migration hint: %s", line.Message)
			foundHint = true
		}
	}
	if !foundHint {
		t.Fatalf("doctor missed aggregated legacy agent migration hint:\n%s", doctorText(run))
	}

	// Future unknown keys alone must not trigger the legacy migration hint.
	futureOnly := cleanTwin(t)
	futureOnly["launcher"] = "foreground"
	config.OverlaySet(futureOnly, map[string]any{"future_flag": true}, "agents", "claude")
	futureRun := runDoctorWith(t, h, futureOnly)
	if strings.Contains(doctorText(futureRun), "kander agent migrate --dry-run") {
		t.Fatalf("future-only unknown key triggered legacy migration hint:\n%s", doctorText(futureRun))
	}
}

// Before the welcome completes, opening Options picks installed agents for the roles that name
// one that is missing, but a role that names an agent only a newer version knows stays as it is.
func TestOptionsBeforeWelcomeKeepsUnknownAgentReferences(t *testing.T) {
	isolateOverlay(t)
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	for _, name := range []string{"claude", "codex"} {
		testassert.NoErr(t, os.WriteFile(filepath.Join(h.fakeBin, name), []byte("#!/bin/sh\necho fixture\n"), 0o700))
	}
	t.Setenv(config.EnvConfig, h.configPath)
	doc := defaultPayload(map[string]any{"welcome_complete": false, "kanban_agent": "newagent", "launcher": "foreground", "language": "en"})
	doc["kanban_agents"] = map[string]any{"large": "newagent", "small": "newagent"}
	doc["reviewers"] = map[string]any{
		"large": map[string]any{"PMQA": "newagent", "Security": "newagent"},
		"small": map[string]any{"PMQA": "newagent", "Security": "newagent"},
	}
	h.writeConfig(doc)
	existing, err := config.Load(false)
	testassert.NoErr(t, err)
	session, err := NewSession(existing, true)
	testassert.NoErr(t, err)
	cfg := session.Config
	testassert.False(t, cfg.KanbanAgent != "newagent" || cfg.KanbanAgents["frontier"] != "newagent" || cfg.KanbanAgents["hard"] != "newagent" || cfg.KanbanAgents["standard"] != "newagent" || cfg.KanbanAgents["routine"] != "newagent" ||
		cfg.Reviewers["large"]["PMQA"] != "newagent" || cfg.Reviewers["small"]["Security"] != "newagent", "the preparation replaced a legal unknown agent reference: %q %v %v", cfg.KanbanAgent, cfg.KanbanAgents, cfg.Reviewers)
}

// A task scale that has to fall back before the welcome completes takes an agent that is
// installed, never the unknown agent kept for kanban_agent: the legacy mirror is not a usable
// choice, and the saved file must start small tasks.
func TestOptionsBeforeWelcomeFallsBackToAnInstalledAgentAndKeepsTheUnknownMirror(t *testing.T) {
	isolateOverlay(t)
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	for _, name := range []string{"codex", "grok"} {
		testassert.NoErr(t, os.WriteFile(filepath.Join(h.fakeBin, name), []byte("#!/bin/sh\necho fixture\n"), 0o700))
	}
	t.Setenv(config.EnvConfig, h.configPath)
	doc := defaultPayload(map[string]any{"welcome_complete": false, "kanban_agent": "futureagent", "launcher": "foreground", "language": "en"})
	// large is installed; small names a built-in agent this machine lacks.
	doc["kanban_agents"] = map[string]any{"large": "codex", "small": "claude"}
	h.writeConfig(doc)
	existing, err := config.Load(false)
	testassert.NoErr(t, err)
	session, err := NewSession(existing, true)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	saved, err := config.Load(false)
	testassert.NoErr(t, err)
	testassert.False(t, saved.KanbanAgent != "futureagent" || saved.KanbanAgents["hard"] != "codex" || saved.KanbanAgents["frontier"] != "codex", "the unknown mirror or the installed hard/frontier agent changed: %q %v", saved.KanbanAgent, saved.KanbanAgents)
	if standard := saved.KanbanAgents["standard"]; !config.HasAgent(standard) || standard == "claude" {
		t.Fatalf("standard must fall back to an installed agent, got %q", standard)
	}
	if routine := saved.KanbanAgents["routine"]; !config.HasAgent(routine) || routine == "claude" {
		t.Fatalf("routine must fall back to an installed agent, got %q", routine)
	}
}

// The product opens its session through NewSession and Session.prepare, which
// probe the agent executables. The probe runs against a PATH that holds only the
// harness's fake agents, so no real agent CLI is started.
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
			testassert.NoErr(t, err)
			return session
		},
	})
}

// kander config --json shows agents.claude.executor_code_mode whether the file
// sets it or not.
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
			h.writeConfig(defaultPayload(payload))
			code, out, errOut := h.run("config", "--json")
			testassert.Eq(t, code, 0, "config --json=%d %s", code, errOut)
			var result struct {
				Agents map[string]map[string]any `json:"agents"`
			}
			testassert.NoErr(t, json.Unmarshal([]byte(out), &result))
			if got, ok := result.Agents["claude"]["executor_code_mode"]; !ok || got != tc.want {
				t.Fatalf("agents=%v", result.Agents)
			}
		})
	}
}

func TestDoctorWarnsAboutOverlayAndMisplacedExecutorCodeMode(t *testing.T) {
	h := newHarness(t)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en",
		"agents": map[string]any{"codex": map[string]any{"executor_code_mode": true}}}))
	work := t.TempDir()
	t.Chdir(work)
	overlay := filepath.Join(work, config.OverlayFilename)
	testassert.NoErr(t, os.WriteFile(overlay, []byte(`{"agents":{"claude":{"executor_code_mode":true}}}`), 0o600))
	lines := CaptureReport(func() {
		printDoctorWithTools(TerminalTools{}, false)
	})
	var overlayWarned, misplacedWarned bool
	for _, line := range lines {
		if line.Level != LevelWarning {
			continue
		}
		overlayWarned = overlayWarned || strings.Contains(line.Text, "agents.claude.executor_code_mode") && strings.Contains(line.Text, config.OverlayFilename)
		misplacedWarned = misplacedWarned || strings.Contains(line.Text, "agents.codex.executor_code_mode")
	}
	testassert.False(t, !overlayWarned || !misplacedWarned, "overlay=%t misplaced=%t: %+v", overlayWarned, misplacedWarned, lines)
}
