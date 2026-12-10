package launch

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

// stubAgentVersion answers the --version probe with version (or err) and
// records the programs it was asked about.
func stubAgentVersion(t *testing.T, version string, err error) *[]string {
	t.Helper()
	var probed []string
	previous := agentVersionFn
	agentVersionFn = func(_ context.Context, program process.AgentProgram) (string, error) {
		probed = append(probed, program.Path)
		return version, err
	}
	t.Cleanup(func() { agentVersionFn = previous })
	return &probed
}

func codeModeConfig(on bool) *config.Config {
	cfg := envConfig("claude", "tmux", nil)
	config.SetExecutorCodeMode(cfg, on)
	return cfg
}

func TestDecideCodeModeForAStartOrTakeover(t *testing.T) {
	program := &process.AgentProgram{Path: "/opt/claude/bin/claude"}
	for _, tc := range []struct {
		name, version string
		probeErr      error
		on            bool
		want          string
		warning       string
	}{
		{"switch off", "", nil, false, codeModeOff, ""},
		{"supported", "2.1.323 (Claude Code)", nil, true, codeModeOn, ""},
		{"newer", "2.2.0 (Claude Code)", nil, true, codeModeOn, ""},
		{"older", "2.1.322 (Claude Code)", nil, true, codeModeOff, "2.1.322"},
		{"unparsable", "Claude Code nightly", nil, true, codeModeOff, "Claude Code nightly"},
		{"probe failed", "", errors.New("exit status 2"), true, codeModeOff, "exit status 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probed := stubAgentVersion(t, tc.version, tc.probeErr)
			var warnings []string
			got := decideCodeMode(false, &remote.Credential{CodeMode: codeModeOn}, "claude", program, codeModeConfig(tc.on), func(m string) { warnings = append(warnings, m) })
			if got != tc.want {
				t.Fatalf("intent=%q want %q", got, tc.want)
			}
			if tc.on != (len(*probed) == 1) || tc.on && (*probed)[0] != program.Path {
				t.Fatalf("probed=%v; the probe must run once, on the resolved program, only when the switch is on", *probed)
			}
			if tc.warning == "" && len(warnings) != 0 || tc.warning != "" && (len(warnings) != 1 || !strings.Contains(warnings[0], tc.warning) || !strings.Contains(warnings[0], program.Path)) {
				t.Fatalf("warnings=%q", warnings)
			}
		})
	}
}

// A native resume reuses the previous generation's intent without reading the
// switch or probing; without a record it injects nothing.
func TestDecideCodeModeForANativeResume(t *testing.T) {
	probed := stubAgentVersion(t, "", errors.New("must not probe"))
	for _, tc := range []struct {
		previous string
		on       bool
		want     string
	}{
		{codeModeOn, false, codeModeOn},
		{codeModeOff, true, codeModeOff},
		{codeModeNone, true, codeModeNone},
		{"", true, codeModeNone},
	} {
		got := decideCodeMode(true, &remote.Credential{CodeMode: tc.previous}, "claude", &process.AgentProgram{Path: "claude"}, codeModeConfig(tc.on), func(m string) { t.Fatalf("warning %q", m) })
		if got != tc.want {
			t.Fatalf("previous=%q on=%t: intent=%q want %q", tc.previous, tc.on, got, tc.want)
		}
	}
	if len(*probed) != 0 {
		t.Fatalf("a native resume probed %v", *probed)
	}
}

// Only the built-in claude executor takes part; an external wrapper agent and
// any other agent inject nothing, whatever the switch says.
func TestDecideCodeModeLeavesOtherAgentsAlone(t *testing.T) {
	probed := stubAgentVersion(t, "2.1.400", nil)
	installGlobalAgent(t, "wrapper", map[string]any{
		"path":    "wrapper",
		"args":    map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
		"session": map[string]any{"mode": "generated"},
	})
	cfg := codeModeConfig(true)
	for _, agent := range []string{"codex", "wrapper"} {
		for _, native := range []bool{false, true} {
			if got := decideCodeMode(native, &remote.Credential{CodeMode: codeModeOn}, agent, &process.AgentProgram{Path: agent}, cfg, func(string) {}); got != codeModeNone {
				t.Fatalf("%s native=%t: intent=%q", agent, native, got)
			}
		}
	}
	if len(*probed) != 0 {
		t.Fatalf("probed %v", *probed)
	}
}

// A replay of a launch takes the intent frozen in its journal value and neither
// reads the switch again nor probes.
func TestLaunchCodeModeReusesTheFrozenIntent(t *testing.T) {
	probed := stubAgentVersion(t, "2.1.400", nil)
	journal := &remote.ActionJournal{}
	program := &process.AgentProgram{Path: "claude"}
	if got := launchCodeMode(journal, false, nil, "claude", program, codeModeConfig(true), func(string) {}); got != codeModeOn || journal.Value.CodeMode != codeModeOn {
		t.Fatalf("first decision=%q journal=%q", got, journal.Value.CodeMode)
	}
	if got := launchCodeMode(journal, false, nil, "claude", program, codeModeConfig(false), func(string) {}); got != codeModeOn {
		t.Fatalf("replay after the switch changed=%q", got)
	}
	if len(*probed) != 1 {
		t.Fatalf("probed %d times", len(*probed))
	}
}

// The three ways a launch passes its environment all carry the variable: the
// process environment of a direct start, the env prefix of a POSIX terminal
// container, and ShellEnv of a Windows terminal container.
func TestCodeModeEnvironmentReachesEveryInvocationForm(t *testing.T) {
	t.Cleanup(func() { runtimeWindows = func() bool { return isWindowsGOOS() } })
	base := process.ProcessInvocation{Argv: []string{"/bin/claude", "--prompt"}}
	for _, tc := range []struct {
		intent, value string
	}{{codeModeOn, "1"}, {codeModeOff, "0"}} {
		values := agentStartEnvironment("exec-1", "", "claude", tc.intent)
		direct := withInvocationEnvironment(LaunchPlan{Launcher: "foreground"}, base, values)
		if direct.Env[envClaudeCodeMode] != tc.value || slices.Contains(direct.Argv, envClaudeCodeMode+"="+tc.value) {
			t.Fatalf("direct %s: env=%v argv=%v", tc.intent, direct.Env, direct.Argv)
		}
		runtimeWindows = func() bool { return false }
		posix := withInvocationEnvironment(LaunchPlan{Launcher: "tmux"}, base, values)
		posixLine, err := paneCommand(posix)
		if err != nil {
			t.Fatalf("posix %s paneCommand: %v", tc.intent, err)
		}
		if posix.ShellEnv[envClaudeCodeMode] != tc.value || !strings.HasPrefix(posixLine, "env ") || !strings.Contains(posixLine, envClaudeCodeMode+"="+tc.value) {
			t.Fatalf("posix %s: shell env=%v line=%q", tc.intent, posix.ShellEnv, posixLine)
		}
		runtimeWindows = func() bool { return true }
		windows := withInvocationEnvironment(LaunchPlan{Launcher: "tmux"}, base, values)
		if windows.ShellEnv[envClaudeCodeMode] != tc.value || windows.Argv[0] == "env" {
			t.Fatalf("windows %s: shell env=%v argv=%v", tc.intent, windows.ShellEnv, windows.Argv)
		}
	}
	if _, found := agentStartEnvironment("exec-1", "", "claude", codeModeNone)[envClaudeCodeMode]; found {
		t.Fatal("intent none injected the variable")
	}
}
