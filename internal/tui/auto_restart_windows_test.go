//go:build windows

package tui

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/testassert"
)

const (
	envWinHandoffRole   = "KANDER_TEST_WIN_TUI_HANDOFF_ROLE"
	envWinHandoffOut    = "KANDER_TEST_WIN_TUI_HANDOFF_OUT"
	envWinHandoffHome   = "KANDER_TEST_WIN_TUI_HANDOFF_HOME"
	envWinHandoffExpect = "KANDER_TEST_WIN_TUI_HANDOFF_EXPECT_CODE"
)

type windowsHandoffChildReport struct {
	Argv          []string            `json:"argv"`
	Bootstrap     tuiRestartBootstrap `json:"bootstrap"`
	EnvCleared    bool                `json:"env_cleared"`
	RestoredState *tuiRestartState    `json:"restored_state"`
	StateDeleted  bool                `json:"state_deleted"`
	ModeAtDepth   autoRestartMode     `json:"mode_at_depth"`
}

func TestAutoRestartWindowsRealHandoffAndDepthCap(t *testing.T) {
	if role := os.Getenv(envWinHandoffRole); role != "" {
		runWindowsHandoffHelper(t, role)
		return
	}

	exe, err := os.Executable()
	testassert.NoErr(t, err)

	for _, tc := range []struct {
		name       string
		startDepth int
		exitCode   int
		wantMode   autoRestartMode
	}{
		{"depth 0 to 1 stays exec", 0, 0, autoRestartModeExec},
		{"depth 4 to 5 downgrades to notice-only and preserves exit code", 4, 7, autoRestartModeNoticeOnly},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clientHome := t.TempDir()
			outPath := filepath.Join(t.TempDir(), "child-report.json")
			stateFile, err := writeRestartState(clientHome, tuiRestartState{
				Schema:         restartStateSchema,
				FromVersion:    "2.1.0",
				SavedAt:        time.Now().UTC(),
				View:           "detail",
				ColumnState:    "working",
				SelectedTaskID: "20270101-win-task",
				DetailTaskID:   "20270101-win-task",
				DetailScroll:   9,
				ChatDraft:      "windows-handoff-draft",
			})
			testassert.NoErr(t, err)

			cmd := exec.Command(exe, "-test.run=^TestAutoRestartWindowsRealHandoffAndDepthCap$")
			cmd.Env = append(os.Environ(),
				envWinHandoffRole+"=parent",
				envWinHandoffOut+"="+outPath,
				envWinHandoffHome+"="+clientHome,
				envWinHandoffExpect+"="+strconv.Itoa(tc.exitCode),
				"KANDER_TEST_WIN_START_DEPTH="+strconv.Itoa(tc.startDepth),
				"KANDER_TEST_WIN_STATE_FILE="+stateFile,
			)
			output, runErr := cmd.CombinedOutput()
			if tc.exitCode == 0 {
				testassert.NoErr(t, runErr, "parent handoff failed: %s", string(output))
			} else {
				var exitErr *exec.ExitError
				testassert.True(t, runErr != nil, "expected exit code %d, got nil", tc.exitCode)
				testassert.True(t, errorsAsExitError(runErr, &exitErr), "expected ExitError, got %v", runErr)
				testassert.Eq(t, exitErr.ExitCode(), tc.exitCode, "output:\n%s", string(output))
			}

			raw, err := os.ReadFile(outPath)
			testassert.NoErr(t, err)
			var rep windowsHandoffChildReport
			testassert.NoErr(t, json.Unmarshal(raw, &rep))
			testassert.True(t, rep.Bootstrap.Active)
			testassert.Eq(t, rep.Bootstrap.FromVersion, "2.1.0")
			testassert.Eq(t, rep.Bootstrap.TargetVersion, "2.1.1")
			testassert.Eq(t, rep.Bootstrap.Depth, tc.startDepth+1)
			testassert.True(t, rep.EnvCleared, "child must unset all KANDER_TUI_RESTART_* env vars")
			testassert.True(t, rep.StateDeleted, "child must delete consumed state file")
			testassert.NotNil(t, rep.RestoredState)
			testassert.Eq(t, rep.RestoredState.ChatDraft, "windows-handoff-draft")
			testassert.Eq(t, rep.RestoredState.DetailTaskID, "20270101-win-task")
			testassert.Eq(t, rep.RestoredState.DetailScroll, 9)
			testassert.Eq(t, rep.ModeAtDepth, tc.wantMode)
			testassert.True(t, slices.Contains(rep.Argv, "-test.run=^TestAutoRestartWindowsRealHandoffAndDepthCap$"))
		})
	}
}

func errorsAsExitError(err error, target **exec.ExitError) bool {
	if ee, ok := err.(*exec.ExitError); ok {
		*target = ee
		return true
	}
	return false
}

func runWindowsHandoffHelper(t *testing.T, role string) {
	t.Helper()
	switch role {
	case "parent":
		exe, err := os.Executable()
		testassert.NoErr(t, err)
		startDepth, _ := strconv.Atoi(os.Getenv("KANDER_TEST_WIN_START_DEPTH"))
		plan := &restartExecPlan{
			ClientHome:    os.Getenv(envWinHandoffHome),
			Executable:    exe,
			OrigArgs:      []string{"-test.run=^TestAutoRestartWindowsRealHandoffAndDepthCap$"},
			FromVersion:   "2.1.0",
			TargetVersion: "2.1.1",
			NextDepth:     startDepth + 1,
			StateFile:     os.Getenv("KANDER_TEST_WIN_STATE_FILE"),
		}
		baseEnv := make([]string, 0, len(os.Environ()))
		for _, kv := range os.Environ() {
			if kv == envWinHandoffRole+"=parent" {
				baseEnv = append(baseEnv, envWinHandoffRole+"=child")
				continue
			}
			baseEnv = append(baseEnv, kv)
		}
		env := buildRestartEnv(baseEnv, plan)
		argv := append([]string{plan.Executable}, plan.OrigArgs...)
		testassert.NoErr(t, install.HandoffProcess(plan.Executable, argv, env))
	case "child":
		home := os.Getenv(envWinHandoffHome)
		bootstrap := consumeRestartBootstrap()
		cleared := os.Getenv(envTUIRestartFrom) == "" &&
			os.Getenv(envTUIRestartTarget) == "" &&
			os.Getenv(envTUIRestartDepth) == "" &&
			os.Getenv(envTUIRestartState) == ""
		restored := consumeRestartState(home, bootstrap.StateFile, time.Now())
		_, statErr := os.Stat(bootstrap.StateFile)

		oldFrom, oldPkg, oldHome, oldVer := runningFromGlobalEntry, isPackagedInstall, autoRestartClientHome, currentRunningVersion
		runningFromGlobalEntry = func() (bool, error) { return true, nil }
		isPackagedInstall = func() bool { return false }
		autoRestartClientHome = func() (string, error) { return home, nil }
		currentRunningVersion = func() string { return "2.1.1" }
		cfg := captureAutoRestartConfig(bootstrap, nil)
		runningFromGlobalEntry, isPackagedInstall, autoRestartClientHome, currentRunningVersion = oldFrom, oldPkg, oldHome, oldVer

		rep := windowsHandoffChildReport{
			Argv:          os.Args,
			Bootstrap:     bootstrap,
			EnvCleared:    cleared,
			RestoredState: restored,
			StateDeleted:  os.IsNotExist(statErr),
			ModeAtDepth:   cfg.Mode,
		}
		raw, err := json.Marshal(rep)
		testassert.NoErr(t, err)
		testassert.NoErr(t, os.WriteFile(os.Getenv(envWinHandoffOut), raw, 0o600))
		if code, err := strconv.Atoi(os.Getenv(envWinHandoffExpect)); err == nil && code != 0 {
			os.Exit(code)
		}
	}
}
