package menu

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

func usableAgentsFixture() map[string]agentState {
	return map[string]agentState{
		"claude": {Path: "claude", Version: "1", Execution: true, Review: true},
		"pi":     {Path: "pi", Version: "1", Execution: true, Review: true},
	}
}

func TestPlanToolReplacementsCoversBrokenFields(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.KanbanAgent = "devin"
	cfg.KanbanAgents["frontier"] = "claude"
	cfg.KanbanAgents["hard"] = "devin"
	cfg.KanbanAgents["standard"] = "claude"
	cfg.KanbanAgents["routine"] = "claude"
	cfg.ChatAgent = "kimi"
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			cfg.Reviewers[scale][role] = "claude"
		}
	}
	cfg.Reviewers["large"]["PMQA"] = "devin"
	cfg.Reviewers["small"]["Security"] = "devin"

	plans := planToolReplacements(cfg, usableAgentsFixture(), true)
	var fields []string
	byField := map[string]toolReplacement{}
	for _, plan := range plans {
		fields = append(fields, plan.field)
		byField[plan.field] = plan
	}
	want := []string{"kanban_agent", "kanban_agents.hard", "chat_agent", "reviewers.large.PMQA", "reviewers.small.Security"}
	testassert.True(t, slices.Equal(fields, want), "fields=%v want %v", fields, want)
	for _, plan := range plans {
		testassert.True(t, slices.Equal(plan.candidates, []string{"claude", "pi"}), "%s candidates=%v", plan.field, plan.candidates)
	}
	if byField["kanban_agents.hard"].defaultFrom != "kanban_agent" || byField["kanban_agents.hard"].fallback != "devin" {
		t.Fatalf("tier default chain wrong: %+v", byField["kanban_agents.hard"])
	}
	if byField["reviewers.large.PMQA"].current != "devin" {
		t.Fatalf("current=%s", byField["reviewers.large.PMQA"].current)
	}
}

// A chat_agent absent from the scope document is derived from
// kanban_agents.large and follows the repaired value, so the plan must not
// prompt for it even when the loaded value looks broken.
func TestPlanToolReplacementsSkipsDerivedChat(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ChatAgent = "devin" // derived value after load fallbacks
	cfg.KanbanAgents["large"] = "devin"
	cfg.KanbanAgents["small"] = "claude"
	cfg.KanbanAgent = "claude"
	plans := planToolReplacements(cfg, usableAgentsFixture(), false)
	for _, plan := range plans {
		testassert.NotEq(t, plan.field, "chat_agent", "derived chat must not be planned: %+v", plan)
	}
	// The same value plans a prompt once the document sets chat_agent itself.
	plans = planToolReplacements(cfg, usableAgentsFixture(), true)
	found := false
	for _, plan := range plans {
		if plan.field == "chat_agent" {
			found = true
		}
	}
	testassert.True(t, found, "explicit broken chat_agent must be planned")
}

func TestCollectToolReplacementsDecidesAndDefaults(t *testing.T) {
	plans := []toolReplacement{
		{field: "kanban_agent", current: "devin", candidates: []string{"claude", "pi"}},
		{field: "kanban_agents.large", current: "devin", candidates: []string{"claude", "pi"}, defaultFrom: "kanban_agent", fallback: "devin"},
		{field: "reviewers.large.PMQA", current: "devin", candidates: []string{"claude", "pi"}},
	}
	var defaults []string
	answers := []string{"pi", "pi", "claude"}
	old := askDoctorAgentChoice
	askDoctorAgentChoice = func(prompt string, choices []choice, defaultValue string) (string, error) {
		defaults = append(defaults, defaultValue)
		next := answers[0]
		answers = answers[1:]
		return next, nil
	}
	t.Cleanup(func() { askDoctorAgentChoice = old })
	text := func(id string, args ...any) string { return id }
	decisions := collectToolReplacements(plans, text)
	want := map[string]string{"kanban_agent": "pi", "kanban_agents.large": "pi", "reviewers.large.PMQA": "claude"}
	testassert.Eq(t, len(decisions), len(want), "decisions=%v", decisions)
	for field, agent := range want {
		if decisions[field] != agent {
			t.Fatalf("decisions[%s]=%s want %s", field, decisions[field], agent)
		}
	}
	testassert.
		// The scale default follows the kanban_agent decision; the reviewer default is the first candidate.
		True(t, slices.Equal(defaults, []string{"claude", "pi", "claude"}), "defaults=%v", defaults)
}

func TestCollectToolReplacementsStopsOnInputError(t *testing.T) {
	plans := []toolReplacement{
		{field: "kanban_agent", current: "devin", candidates: []string{"claude"}},
		{field: "chat_agent", current: "devin", candidates: []string{"claude"}},
	}
	old := askDoctorAgentChoice
	askDoctorAgentChoice = func(prompt string, choices []choice, defaultValue string) (string, error) {
		return "", errors.New("input ended")
	}
	t.Cleanup(func() { askDoctorAgentChoice = old })
	decisions := collectToolReplacements(plans, func(id string, args ...any) string { return id })
	testassert.Eq(t, len(decisions), 0, "decisions=%v want none", decisions)
}

func TestRepairConfiguredToolsAppliesDecisions(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.KanbanAgent = "devin"
	cfg.KanbanAgents["frontier"] = "claude"
	cfg.KanbanAgents["hard"] = "devin"
	cfg.KanbanAgents["standard"] = "claude"
	cfg.KanbanAgents["routine"] = "claude"
	cfg.ChatAgent = "kimi"
	cfg.Reviewers["large"]["PMQA"] = "devin"
	cfg.Reviewers["small"]["PMQA"] = "claude"
	decisions := toolRepairDecisions{chatExplicit: true, fields: map[string]string{
		"kanban_agent":           "pi",
		"kanban_agents.hard":     "claude",
		"chat_agent":             "pi",
		"reviewers.large.PMQA":   "claude",
		"reviewers.small.PMQA":   "pi", // not broken: must be ignored
		"kanban_agents.standard": "pi", // not broken: must be ignored
	}}
	changes, warnings := repairConfiguredTools(cfg, cfg, usableAgentsFixture(), TerminalTools{}, decisions, nil)
	testassert.Eq(t, len(warnings), 0, "warnings=%v", warnings)
	testassert.False(t, cfg.KanbanAgent != "pi" || cfg.KanbanAgents["hard"] != "claude" || cfg.ChatAgent != "pi", "execution decisions not applied: %+v", cfg)
	testassert.Eq(t, cfg.Reviewers["large"]["PMQA"], "claude", "reviewer decision not applied: %+v", cfg.Reviewers)
	// Decisions naming healthy fields are ignored: only broken fields are rewritten.
	for _, change := range changes {
		testassert.False(t, strings.HasPrefix(change, "kanban_agents.standard") || strings.HasPrefix(change, "reviewers.small.PMQA"), "healthy field was rewritten: %v", changes)
	}
	testassert.False(t, cfg.KanbanAgents["standard"] != "claude" || cfg.Reviewers["small"]["PMQA"] != "claude", "healthy fields were rewritten: %+v", cfg)
	if cfg.Models.ReviewRoles["PMQA"]["large_agent"] != "claude" {
		t.Fatalf("role model binding not synced: %+v", cfg.Models.ReviewRoles["PMQA"])
	}
	for _, want := range []string{"kanban_agent: devin -> pi", "kanban_agents.hard: devin -> claude", "chat_agent: kimi -> pi", "reviewers.large.PMQA: devin -> claude"} {
		testassert.True(t, slices.Contains(changes, want), "changes missing %q: %v", want, changes)
	}
}

func TestRepairConfiguredToolsWarnsAndKeepsWithoutCandidates(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.KanbanAgent = "devin"
	cfg.Launcher = "foreground"
	cfg.Reviewers["large"]["PMQA"] = "devin"
	changes, warnings := repairConfiguredTools(cfg, cfg, map[string]agentState{}, TerminalTools{}, toolRepairDecisions{chatExplicit: true}, nil)
	testassert.False(t, cfg.KanbanAgent != "devin" || cfg.Reviewers["large"]["PMQA"] != "devin", "fields without candidates must keep their values: %+v", cfg)
	testassert.Eq(t, len(changes), 0, "changes=%v want none", changes)
	testassert.NotEq(t, len(warnings), 0, "missing no-candidate warnings")
	joined := strings.Join(warnings, "\n")
	for _, field := range []string{"kanban_agent", "kanban_agents.frontier", "kanban_agents.hard", "kanban_agents.standard", "kanban_agents.routine", "chat_agent", "reviewers.large.PMQA", "reviewers.large.Security", "reviewers.small.PMQA", "reviewers.small.Security"} {
		testassert.Contains(t, joined, field, "warning missing %s:\n%s", field, joined)
	}
}

func TestRepairDoctorConfigInteractiveCollectsBeforeRepair(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cfgPath := filepath.Join(home, "config.json")
	cfg := config.DefaultConfig()
	cfg.KanbanAgent = "devin"
	cfg.KanbanAgents["frontier"] = "claude"
	cfg.KanbanAgents["hard"] = "devin"
	cfg.KanbanAgents["standard"] = "claude"
	cfg.KanbanAgents["routine"] = "claude"
	cfg.ChatAgent = "kimi"
	cfg.Reviewers["large"]["PMQA"] = "devin"
	data, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(cfgPath, data, 0o600))
	t.Setenv("KANDER_CONFIG", cfgPath)

	var prompts []string
	answers := map[string]string{
		"kanban_agent":         "pi",
		"kanban_agents.hard":   "pi",
		"chat_agent":           "claude",
		"reviewers.large.PMQA": "claude",
	}
	old := askDoctorAgentChoice
	askDoctorAgentChoice = func(prompt string, choices []choice, defaultValue string) (string, error) {
		prompts = append(prompts, prompt)
		for field, answer := range answers {
			if strings.Contains(prompt, field) {
				return answer, nil
			}
		}
		return defaultValue, nil
	}
	t.Cleanup(func() { askDoctorAgentChoice = old })

	repaired, ok := repairDoctorConfig(usableAgentsFixture(), TerminalTools{}, true)
	testassert.False(t, !ok || repaired == nil, "interactive repair failed")
	// Every broken field got its own prompt.
	for _, field := range []string{"kanban_agent", "kanban_agents.hard", "chat_agent", "reviewers.large.PMQA"} {
		found := false
		for _, prompt := range prompts {
			if strings.Contains(prompt, field) {
				found = true
			}
		}
		testassert.True(t, found, "no prompt for %s: %v", field, prompts)
	}
	testassert.False(t, repaired.KanbanAgent != "pi" || repaired.KanbanAgents["hard"] != "pi" || repaired.ChatAgent != "claude" || repaired.Reviewers["large"]["PMQA"] != "claude", "user choices were not written: %+v", repaired)
	// The written config agrees with the returned one.
	saved, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	testassert.False(t, saved.KanbanAgent != "pi" || saved.ChatAgent != "claude" || saved.Reviewers["large"]["PMQA"] != "claude", "saved config ignores user choices: %+v", saved)
}

// The non-interactive repair keeps the automatic first-usable replacement and
// never prompts, even when a prompt seam would answer.
func TestRepairDoctorConfigNonInteractiveNeverPrompts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cfgPath := filepath.Join(home, "config.json")
	cfg := config.DefaultConfig()
	cfg.KanbanAgent = "devin"
	cfg.Reviewers["large"]["PMQA"] = "devin"
	data, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(cfgPath, data, 0o600))
	t.Setenv("KANDER_CONFIG", cfgPath)

	old := askDoctorAgentChoice
	called := false
	askDoctorAgentChoice = func(prompt string, choices []choice, defaultValue string) (string, error) {
		called = true
		return "pi", nil
	}
	t.Cleanup(func() { askDoctorAgentChoice = old })

	repaired, ok := repairDoctorConfig(usableAgentsFixture(), TerminalTools{}, false)
	testassert.False(t, !ok || repaired == nil, "non-interactive repair failed")
	testassert.False(t, called, "non-interactive repair prompted")
	testassert.False(t, repaired.KanbanAgent != "claude" || repaired.Reviewers["large"]["PMQA"] != "claude", "automatic first-usable repair changed: %+v", repaired)
}

// PMQA-1 regression: a document that omits chat_agent derives the field from
// kanban_agents.large; the interactive repair must not prompt for it, and the
// written config follows the repaired large value, not the first candidate.
func TestRepairDoctorConfigDerivedChatFollowsLarge(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cfgPath := filepath.Join(home, "config.json")
	payload := `{
		"schema_version": 1, "welcome_complete": true, "language": "en",
		"kanban_agent": "claude",
		"kanban_agents": {"large": "devin", "small": "claude"},
		"launcher": "foreground",
		"reviewers": {"large": {"PMQA": "claude", "Security": "claude"}, "small": {"PMQA": "claude", "Security": "claude"}}
	}`
	testassert.NoErr(t, os.WriteFile(cfgPath, []byte(payload), 0o600))
	t.Setenv("KANDER_CONFIG", cfgPath)

	var prompts []string
	old := askDoctorAgentChoice
	askDoctorAgentChoice = func(prompt string, choices []choice, defaultValue string) (string, error) {
		prompts = append(prompts, prompt)
		return "pi", nil
	}
	t.Cleanup(func() { askDoctorAgentChoice = old })

	repaired, ok := repairDoctorConfig(usableAgentsFixture(), TerminalTools{}, true)
	testassert.False(t, !ok || repaired == nil, "interactive repair failed")
	for _, prompt := range prompts {
		testassert.NotContains(t, prompt, "chat_agent", "derived chat_agent must not prompt: %v", prompts)
	}
	found := false
	for _, prompt := range prompts {
		if strings.Contains(prompt, "kanban_agents.hard") {
			found = true
		}
	}
	testassert.True(t, found, "kanban_agents.hard should have prompted: %v", prompts)
	testassert.Eq(t, repaired.ChatAgent, "pi", "derived chat must follow the repaired hard agent: %s", repaired.ChatAgent)
	saved, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	testassert.False(t, saved.ChatAgent != "pi" || saved.KanbanAgents["hard"] != "pi", "saved config wrong: %+v", saved)
}

var posixEnvNames = envNamePlatform{separator: ":", foldCase: false}

// digestRecord is the record a worker with base environment env and digest key writes.
func digestRecord(key []byte, env []string, path []string, primary int) remote.WorkerRecord {
	r := remote.WorkerRecord{EnvSource: remote.WorkerEnvLoginShell, EnvDigest: map[string]string{}, EnvDigestKeyID: remote.EnvDigestKeyID(key), EnvPath: path, EnvPathPrimary: primary}
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		r.EnvNames = append(r.EnvNames, name)
		r.EnvDigest[name] = remote.EnvDigest(key, entry)
	}
	slices.Sort(r.EnvNames)
	return r
}

var diffKey = []byte("0123456789abcdef0123456789abcdef")

func TestCompareEnvironmentListsEveryDifference(t *testing.T) {
	worker := []string{"PATH=/w/bin:/shared:/scan", "SAME=1", "CHANGED=old", "WORKER_ONLY=x", "SSH_AUTH_SOCK=/service.sock", "KANDER_MANAGED=1", "TMUX=/service"}
	record := digestRecord(diffKey, worker, []string{"/w/bin", "/shared", "/scan"}, 2)
	terminal := []string{"PATH=/venv/bin:/shared:", "SAME=1", "CHANGED=new-value-5e1a", "TERMINAL_ONLY=y", "SSH_AUTH_SOCK=/terminal.sock", "VIRTUAL_ENV=/venv", "HC_SOCKET=/hc", "KANDER_EXECUTION_ID=e"}
	d := compareEnvironment(posixEnvNames, terminal, record, diffKey)
	for name, got := range map[string][]string{
		"terminal only":      d.terminalOnly,
		"worker only":        d.workerOnly,
		"values":             d.values,
		"PATH terminal only": d.pathTerminalOnly,
		"PATH worker only":   d.pathWorkerOnly,
		"PATH service":       d.pathService,
	} {
		want := map[string][]string{
			"terminal only":      {"TERMINAL_ONLY"},
			"worker only":        {"WORKER_ONLY"},
			"values":             {"CHANGED"},
			"PATH terminal only": {"/venv/bin"},
			"PATH worker only":   {"/w/bin"},
			"PATH service":       {"/scan"},
		}[name]
		testassert.CheckTrue(t, slices.Equal(got, want), "%s: %v, want %v", name, got, want)
	}
	testassert.False(t, d.valuesSkipped != "" || d.consistent(), "diff %+v", d)
}

// Environments that differ only in the names of the exclusion table and the kept sets and in
// the entries the merge added are consistent.
func TestCompareEnvironmentIgnoresServiceNamesAndAdditions(t *testing.T) {
	worker := []string{"PATH=/a:/b:/scan:/usr/bin", "A=1", "DISPLAY=:0", "KANDER_MANAGED=1", "HC_SESSION=s"}
	record := digestRecord(diffKey, worker, []string{"/a", "/b", "/scan", "/usr/bin"}, 2)
	terminal := []string{"PATH=/a:/b/", "A=1", "TERM=xterm", "SSH_TTY=/dev/pts/1", "HC_SESSION=other"}
	d := compareEnvironment(posixEnvNames, terminal, record, diffKey)
	testassert.False(t, !d.consistent() || !slices.Equal(d.pathService, []string{"/scan", "/usr/bin"}), "diff %+v", d)
}

// Values are compared only with the key the worker used.
func TestCompareEnvironmentNeedsTheWorkersKey(t *testing.T) {
	record := digestRecord(diffKey, []string{"PATH=/a", "A=1"}, []string{"/a"}, 1)
	terminal := []string{"PATH=/a", "A=2"}
	if d := compareEnvironment(posixEnvNames, terminal, record, []byte("another key of thirty-two bytes!")); d.valuesSkipped != "envsnapshot.diff_values_other_key" || len(d.values) != 0 {
		t.Fatalf("another key: %+v", d)
	}
	if d := compareEnvironment(posixEnvNames, terminal, record, nil); d.valuesSkipped != "envsnapshot.diff_values_other_key" {
		t.Fatalf("no key: %+v", d)
	}
	record.EnvDigest, record.EnvDigestKeyID = nil, ""
	if d := compareEnvironment(posixEnvNames, terminal, record, diffKey); d.valuesSkipped != "envsnapshot.diff_values_no_digest" {
		t.Fatalf("no digests: %+v", d)
	}
}

// On Windows names and PATH entries ignore case.
func TestCompareEnvironmentWindowsRules(t *testing.T) {
	windows := envNamePlatform{separator: ";", foldCase: true}
	record := digestRecord(diffKey, []string{`Path=C:\Tools;C:\Windows`, "UserProfile=C:\\Users\\u"}, []string{`C:\Tools`, `C:\Windows`}, 2)
	terminal := []string{`PATH=c:\tools;C:\WINDOWS`, "USERPROFILE=C:\\Users\\u"}
	if d := compareEnvironment(windows, terminal, record, diffKey); !d.consistent() {
		t.Fatalf("diff %+v", d)
	}
}

// reportOf runs the comparison report of record in this process's environment.
func reportOf(t *testing.T, record *remote.WorkerRecord) []ReportLine {
	t.Helper()
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	return CaptureReport(func() { reportEnvDiff(record) })
}

// The report names variables and PATH entries, never a value, and its lines are notes.
func TestEnvDiffReportHoldsNoValue(t *testing.T) {
	home := t.TempDir()
	t.Setenv(remote.EnvClientHome, home)
	key, err := remote.LoadEnvDigestKey(home, true)
	testassert.NoErr(t, err)
	extra := filepath.Join(t.TempDir(), "venv", "bin")
	t.Setenv("PATH", extra+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ENV_DIFF_UNIQUE", "unique-value-0c9d7e")
	t.Setenv("ENV_DIFF_CHANGED", "changed-value-a41f")
	record := digestRecord(key, []string{"PATH=/worker/bin", "ENV_DIFF_CHANGED=old", "ENV_DIFF_WORKER=1"}, []string{"/worker/bin"}, 1)
	lines := reportOf(t, &record)
	text := joinLines(lines)
	for _, want := range []string{"differs from the worker", "only in this terminal: ", "ENV_DIFF_UNIQUE", "only in the worker: ENV_DIFF_WORKER", "different values: ENV_DIFF_CHANGED", extra, "PATH entries only in the worker: /worker/bin"} {
		testassert.Contains(t, text, want, "report lacks %q:\n%s", want, text)
	}
	for _, secret := range []string{"unique-value-0c9d7e", "changed-value-a41f"} {
		testassert.NotContains(t, text, secret, "the report holds a value:\n%s", text)
	}
	for _, line := range lines {
		testassert.Eq(t, line.Level, LevelNote, "a comparison line of level %s: %q", line.Level, line.Text)
	}
}

func TestEnvDiffReportConsistentAndSkipped(t *testing.T) {
	home := t.TempDir()
	t.Setenv(remote.EnvClientHome, home)
	key, err := remote.LoadEnvDigestKey(home, true)
	testassert.NoErr(t, err)
	t.Setenv("PATH", "/only/bin")
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if envNamesCompared(name) {
			env = append(env, entry)
		}
	}
	record := digestRecord(key, append(env, "SSH_AUTH_SOCK=/service.sock"), []string{"/only/bin", "/usr/bin"}, 1)
	if lines := reportOf(t, &record); len(lines) != 1 || !strings.Contains(lines[0].Text, "same environment") {
		t.Fatalf("consistent:\n%s", joinLines(lines))
	}
	if lines := reportOf(t, nil); len(lines) != 1 || !strings.Contains(lines[0].Text, "the worker is not running") {
		t.Fatalf("not running:\n%s", joinLines(lines))
	}
	if lines := reportOf(t, &remote.WorkerRecord{EnvSource: remote.WorkerEnvLoginShell}); len(lines) != 1 || !strings.Contains(lines[0].Text, "no variable names") {
		t.Fatalf("no names:\n%s", joinLines(lines))
	}
}

func envNamesCompared(name string) bool { return nativeEnvNames.comparedName(name) }

// The comparison lines never change the health of the worker report.
func TestEnvDiffKeepsTheWorkerHealthy(t *testing.T) {
	home := t.TempDir()
	holdLock(t, home)
	record := digestRecord(diffKey, []string{"PATH=/elsewhere", "ENV_DIFF_WORKER=1"}, []string{"/elsewhere"}, 1)
	record.Version, record.PID, record.StartedAt = version.String(), 31, time.Now()
	testassert.NoErr(t, remote.WriteWorkerRecord(home, record))
	t.Setenv(remote.EnvClientHome, home)
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	var healthy bool
	lines := CaptureReport(func() { healthy = reportBackgroundWorker() })
	if !healthy || !strings.Contains(joinLines(lines), "differs from the worker") {
		t.Fatalf("healthy=%v\n%s", healthy, joinLines(lines))
	}
}

// Doctor hints at a snapshot file wider than 0600 and at one recorded outside the home
// directory.
func TestInteractiveSnapshotHints(t *testing.T) {
	home := t.TempDir()
	t.Setenv(remote.EnvClientHome, home)
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	t.Setenv("USERPROFILE", userHome)
	interactiveTerminal(t)
	t.Chdir(t.TempDir())
	testassert.NoErr(t, testassert.ErrOf(remote.RecordInteractiveEnv(home, remote.InteractiveEnvTUI)))
	lines := CaptureReport(reportInteractiveSnapshot)
	if len(lines) != 1 || lines[0].Level != LevelInfo || !strings.Contains(lines[0].Text, "outside your home directory") {
		t.Fatalf("outside home:\n%s", joinLines(lines))
	}
	t.Chdir(userHome)
	testassert.NoErr(t, testassert.ErrOf(remote.RecordInteractiveEnv(home, remote.InteractiveEnvTUI)))
	if lines := CaptureReport(reportInteractiveSnapshot); len(lines) != 0 {
		t.Fatalf("in the home directory:\n%s", joinLines(lines))
	}
	if os.PathSeparator != '/' {
		return
	}
	testassert.NoErr(t, os.Chmod(remote.InteractiveEnvPath(home), 0o644))
	lines = CaptureReport(reportInteractiveSnapshot)
	if len(lines) != 1 || lines[0].Level != LevelWarning || !strings.Contains(lines[0].Text, "0644") {
		t.Fatalf("too open:\n%s", joinLines(lines))
	}
}

// interactiveTerminal makes the test process a terminal without the execution variables of an
// agent session, which the session that runs the tests may have set.
func interactiveTerminal(t *testing.T) {
	t.Helper()
	for _, name := range []string{"KANDER_EXECUTION_ID", "KANDER_COORDINATOR_EXECUTION_ID", "KANDER_START_ORDER"} {
		t.Setenv(name, "")
		testassert.NoErr(t, os.Unsetenv(name))
	}
	t.Cleanup(remote.UseInteractiveTerminalForTest(func() bool { return true }))
}

// Doctor and install record the snapshot after their steps in a terminal; the version refresh
// never does, and without a terminal neither does doctor.
func TestInstallStepsRecordTheSnapshot(t *testing.T) {
	for _, tc := range []struct {
		source   SetupSource
		terminal bool
		command  string
	}{
		{SetupDoctor, true, remote.InteractiveEnvDoctor},
		{SetupInstall, true, remote.InteractiveEnvInstall},
		{SetupRefresh, true, ""},
		{SetupDoctor, false, ""},
	} {
		t.Run(string(tc.source)+map[bool]string{true: "-terminal", false: "-pipe"}[tc.terminal], func(t *testing.T) {
			e := newSetupEnv(t)
			if tc.terminal {
				interactiveTerminal(t)
			} else {
				t.Cleanup(remote.UseInteractiveTerminalForTest(func() bool { return false }))
			}
			var result SetupResult
			CaptureReport(func() { result = RunInstallSteps(SetupOptions{Source: tc.source}) })
			snapshot, ok, err := remote.ReadInteractiveEnv(e.client)
			if tc.command == "" {
				testassert.False(t, ok || err != nil, "a snapshot was recorded: %+v %v", snapshot, err)
				return
			}
			testassert.False(t, !ok || snapshot.Command != tc.command, "snapshot %+v ok=%v err=%v", snapshot, ok, err)
			if record, found := findRecord(result.Files, remote.InteractiveEnvPath(e.client)); !found || record.Op != FileCreate {
				t.Fatalf("file record %+v", record)
			}
		})
	}
}

// repairDoctorConfig is doctor's configuration repair outside the install steps: the adjust of
// doctorConfigAdjust applied through config.Repair, then its report.
func repairDoctorConfig(agents map[string]agentState, tools TerminalTools, interactive bool) (*config.Config, bool) {
	adjust, report := doctorConfigAdjust(agents, tools, interactive)
	cfg, _, err := config.Repair(adjust)
	if err != nil {
		return nil, false
	}
	return cfg, report()
}

// printDoctorWithTools runs a direct doctor and writes its check lines into the current report
// sink, so a test that captures the report sees every check line.
func printDoctorWithTools(tools TerminalTools, interactive bool) bool {
	outcome := runDoctor(directDoctorRun(tools, pathKanderBinaries(), interactive), reportStyle{}, nil)
	for _, line := range outcome.Checks {
		emit(line.Level, line.Text)
	}
	return outcome.Healthy
}

// goldenDoctorView is the fixed input of the doctor report golden file: every kind of check line
// in every section, in the order the checks produce them, and every kind of file record.
func goldenDoctorView(t *testing.T) reportInput {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	useEnglish(t)
	paths, err := config.GlobalInstallPaths()
	testassert.NoErr(t, err)
	rules := paths.RulesDir
	return reportInput{
		doctorView: doctorView{Source: SetupInstall, HostName: "lab", Language: "en"},
		Files: []FileRecord{
			{Op: FileUpdate, Path: filepath.Join(rules, "KANDER-LOADING-RULES.md"), group: fileGroupRules},
			{Op: FileCreate, Path: filepath.Join(rules, "KANDER-LOADING-RULES.md.backup-20261129-001530"), Note: "backup", group: fileGroupRules},
			{Op: FileKeep, Path: filepath.Join(rules, "KANDER-AGENTS.md"), group: fileGroupRules},
			{Op: FileKeep, Path: filepath.Join(rules, "snippets", "README.md"), group: fileGroupRules},
			{Op: FileDelete, Path: filepath.Join(home, ".codex", "AGENTS.md"), group: fileGroupLegacy},
			{Op: FileUpdate, Path: filepath.Join(home, ".config", "kander", "config.json"), group: fileGroupConfig},
			{Op: FileUpdate, Path: filepath.Join(home, ".local", "share", "kander", "client", "host.json"), Note: "version", group: fileGroupState},
		},
		Lines: []ReportLine{
			{Level: LevelInfo, Text: "file step note", Section: sectionFiles},
			{Level: LevelOK, Text: "worker    2.0.0  pid 42", Section: sectionServices},
			{Level: LevelWarning, Text: "server restart failed\nsystemctl said no", Section: sectionServices},
			{Level: LevelOK, Text: "registered lab", Section: sectionHost},
			{Level: LevelAction, Text: "Commit the rules files\n" + commandRow("git add AGENTS.md"), Section: sectionHost},
			{Level: LevelInfo, Text: "herdr install hint", Section: ""},
			{Level: LevelOK, Text: "global install", Section: sectionEnvironment},
			{Level: LevelWarning, Text: "tmux is not in PATH\nInstall tmux.", Section: sectionEnvironment},
			{Level: LevelError, Text: "the scan failed", Section: sectionEnvironment},
			{Level: LevelNote, Text: "Agent  Version\nsecond row", Section: sectionAgents},
			{Level: LevelOK, Text: "Claude  2.1.326\n(execute, review)", Section: sectionAgents},
			{Level: LevelError, Text: "rules write failed", Section: sectionFiles},
		},
		Init:         true,
		InitProjects: []string{filepath.Join(home, "works", "demo")},
	}
}

// goldenText is the report as text with the running version replaced, so the golden file does
// not depend on the build.
func goldenText(lines []ReportLine) string {
	var out []string
	for _, line := range lines {
		out = append(out, line.Level+"|"+strings.ReplaceAll(line.Text, version.String(), "<version>"))
	}
	return strings.Join(out, "\n") + "\n"
}
