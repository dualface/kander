package hooks

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/process"
)

const execHelperModeEnv = "KANDER_HOOK_TEST_HELPER_MODE"

// TestMain intercepts self-invoked test helper runs so ExecDriver tests run
// identically on Linux, macOS, and Windows without requiring a shell host.
func TestMain(m *testing.M) {
	if mode := os.Getenv(execHelperModeEnv); mode != "" {
		os.Exit(runExecTestHelper(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

type execHelperCapture struct {
	Args  []string          `json:"args"`
	CWD   string            `json:"cwd"`
	Stdin string            `json:"stdin"`
	Env   map[string]string `json:"env"`
}

func runExecTestHelper(mode string, args []string) int {
	switch mode {
	case "capture":
		if len(args) < 1 {
			fmt.Fprintln(os.Stderr, "missing capture file path")
			return 2
		}
		outPath := args[0]
		stdinBytes, _ := io.ReadAll(os.Stdin)
		cwd, _ := os.Getwd()
		envMap := make(map[string]string)
		for _, kv := range os.Environ() {
			k, v, ok := strings.Cut(kv, "=")
			if ok {
				envMap[k] = v
			}
		}
		raw, _ := json.Marshal(execHelperCapture{
			Args:  args[1:],
			CWD:   cwd,
			Stdin: string(stdinBytes),
			Env:   envMap,
		})
		if err := os.WriteFile(outPath, raw, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		return 0
	case "exit":
		code := 1
		if len(args) >= 1 {
			if parsed, err := strconv.Atoi(args[0]); err == nil {
				code = parsed
			}
		}
		if len(args) >= 2 && args[1] == "large-output" {
			// Write 24 KiB to stdout/stderr with distinct head and tail markers.
			fmt.Fprint(os.Stdout, "HEAD_MARKER_"+strings.Repeat("A", 16*1024))
			fmt.Fprint(os.Stderr, strings.Repeat("B", 8*1024)+"TAIL_MARKER_END")
		} else {
			fmt.Fprint(os.Stderr, "helper exited with error")
		}
		return code
	case "spawn-grandchild":
		if len(args) < 1 {
			return 2
		}
		pidFile := args[0]
		self, err := os.Executable()
		if err != nil {
			return 2
		}
		cmd := exec.Command(self)
		cmd.Env = append(os.Environ(), execHelperModeEnv+"=sleep")
		if err := cmd.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		_ = os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
		// Sleep forever until killed by timeout.
		time.Sleep(60 * time.Second)
		return 0
	case "sleep":
		time.Sleep(60 * time.Second)
		return 0
	default:
		return 2
	}
}

func copyTestBinaryToDefDir(t *testing.T, defDir, name string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatalf("read test binary: %v", err)
	}
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(name), ".exe") {
		name += ".exe"
	}
	dst := filepath.Join(defDir, name)
	if err := os.WriteFile(dst, data, 0o700); err != nil {
		t.Fatalf("write helper binary: %v", err)
	}
	return name
}

func TestExecDriverDefDirStdinPlaceholdersAndEnvScrubbing(t *testing.T) {
	ctx := t.Context()
	defDir := t.TempDir()
	projectDir := t.TempDir()
	captureFile := filepath.Join(t.TempDir(), "capture.json")
	helperName := copyTestBinaryToDefDir(t, defDir, "hook-helper")

	baseEnv := []string{
		"PATH=" + os.Getenv("PATH"),
		"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
		"COMSPEC=" + os.Getenv("COMSPEC"),
		"USER_SECRET=secret_val_123",
		"KANDER_EXECUTION_ID=exec-must-be-scrubbed",
		"KANDER_COORDINATOR_EXECUTION_ID=coord-must-be-scrubbed",
		"KANDER_START_ORDER=order-must-be-scrubbed",
		"KANDER_MANAGED=1",
		execHelperModeEnv + "=capture",
	}
	driver := NewExecDriver(ExecDriverOptions{
		BaseEnv: func() []string { return baseEnv },
	})

	def := Definition{
		Name:          "workstation-sync",
		Mode:          ModeExec,
		DefinitionDir: defDir,
		Exec: &ExecConfig{
			Command: []string{
				"{def_dir}/" + helperName,
				captureFile,
				"--event", "{event_id}",
				"--task", "{task_id}", // empty task_id must preserve positional slot!
				"--group", "{group_id}",
				"--actor", "{actor}", // actor contains "{def_dir}" literally -> must NOT double-expand!
				"--dir", "{def_dir}",
				"--root", "{project_root}",
			},
			CWD:   CWDProject,
			Stdin: StdinEventJSON,
			Env: map[string]string{
				"MY_CUSTOM": "prefix-${USER_SECRET}",
			},
			Timeout: "15s",
		},
	}

	ev := api.Event{
		EventID:     "ep9:101",
		Seq:         101,
		Kind:        api.EventTaskChanged,
		Type:        api.EventTypeTaskMoved,
		ProjectID:   "p-demo",
		ProjectName: "demo",
		TaskID:      "", // intentionally empty to verify positional preservation
		GroupID:     "g-1",
		State:       "review",
		PrevState:   "working",
		Actor:       "{def_dir}", // must remain literal after single-pass expansion
		Source:      "api",
		Hop:         2,
		At:          time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC),
	}

	input := DeliveryInput{
		DeliveryID:  77,
		Attempt:     1,
		MaxAttempts: 1,
		ServerURL:   "http://127.0.0.1:7878",
		ProjectRoot: projectDir,
		Event:       ev,
	}

	// Verify dry-run preview redacts ${USER_SECRET}.
	preview, err := driver.PreviewExec(def, input)
	if err != nil {
		t.Fatalf("PreviewExec: %v", err)
	}
	if preview.CustomEnv["MY_CUSTOM"] != "prefix-<redacted>" {
		t.Fatalf("PreviewExec leaked custom env: %+v", preview.CustomEnv)
	}

	res := driver.Deliver(ctx, def, input)
	if !res.Succeeded || res.StatusCode != 0 {
		t.Fatalf("ExecDriver.Deliver failed: %+v", res)
	}

	raw, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatal(err)
	}
	var got execHelperCapture
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}

	wantArgs := []string{
		"--event", "ep9:101",
		"--task", "",
		"--group", "g-1",
		"--actor", "{def_dir}",
		"--dir", defDir,
		"--root", projectDir,
	}
	if len(got.Args) != len(wantArgs) {
		t.Fatalf("argv length mismatch:\ngot:  %#v\nwant: %#v", got.Args, wantArgs)
	}
	for i := range wantArgs {
		if got.Args[i] != wantArgs[i] {
			t.Fatalf("arg[%d] = %q, want %q (all=%#v)", i, got.Args[i], wantArgs[i], got.Args)
		}
	}

	resolvedWantCWD, _ := filepath.EvalSymlinks(projectDir)
	resolvedGotCWD, _ := filepath.EvalSymlinks(got.CWD)
	if resolvedGotCWD != resolvedWantCWD {
		t.Fatalf("cwd = %q, want %q", got.CWD, projectDir)
	}

	// Verify stdin carried canonical Event JSON + trailing newline.
	if !strings.HasSuffix(got.Stdin, "\n") {
		t.Fatalf("stdin missing trailing newline: %q", got.Stdin)
	}
	var decoded api.Event
	if err := json.Unmarshal([]byte(got.Stdin), &decoded); err != nil || decoded.EventID != "ep9:101" {
		t.Fatalf("stdin event decode = (%+v, %v)", decoded, err)
	}

	// Verify sensitive Kander control/execution env vars were scrubbed.
	for _, scrubbed := range []string{"KANDER_EXECUTION_ID", "KANDER_COORDINATOR_EXECUTION_ID", "KANDER_START_ORDER", "KANDER_MANAGED"} {
		if val, exists := got.Env[scrubbed]; exists {
			t.Fatalf("expected %s to be scrubbed from child env, found %q", scrubbed, val)
		}
	}

	// Verify injected provenance & metadata variables.
	wantEnv := map[string]string{
		"MY_CUSTOM":               "prefix-secret_val_123",
		"KANDER_EVENT_ID":         "ep9:101",
		"KANDER_EVENT_TYPE":       api.EventTypeTaskMoved,
		"KANDER_EVENT_SOURCE":     "hook:workstation-sync",
		"KANDER_EVENT_HOP":        "3",
		"KANDER_HOOK_NAME":        "workstation-sync",
		"KANDER_DELIVERY_ID":      "77",
		"KANDER_DELIVERY_ATTEMPT": "1",
		"KANDER_SERVER_URL":       "http://127.0.0.1:7878",
		"KANDER_PROJECT_ROOT":     projectDir,
	}
	for k, want := range wantEnv {
		if got.Env[k] != want {
			t.Errorf("env[%s] = %q, want %q", k, got.Env[k], want)
		}
	}

	// Verify stdin:"none" sends 0 bytes.
	defNone := def.Clone()
	defNone.Exec.Stdin = StdinNone
	if res := driver.Deliver(ctx, defNone, input); !res.Succeeded {
		t.Fatalf("stdin=none failed: %+v", res)
	}
	rawNone, _ := os.ReadFile(captureFile)
	var gotNone execHelperCapture
	_ = json.Unmarshal(rawNone, &gotNone)
	if gotNone.Stdin != "" {
		t.Fatalf("stdin=none got %q, want empty", gotNone.Stdin)
	}
}

func TestExecDriverExitCodesRetryAndOutputTailCap(t *testing.T) {
	ctx := t.Context()
	defDir := t.TempDir()
	helperName := copyTestBinaryToDefDir(t, defDir, "exit-helper")

	baseEnv := []string{
		"PATH=" + os.Getenv("PATH"),
		"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
		"COMSPEC=" + os.Getenv("COMSPEC"),
		execHelperModeEnv + "=exit",
	}
	driver := NewExecDriver(ExecDriverOptions{BaseEnv: func() []string { return baseEnv }})
	ev := api.Event{EventID: "ep1:1", Seq: 1, Type: api.EventTypeTaskMoved}

	// Default max_attempts == 1 -> non-zero exit is NOT retryable, and output is capped to 8 KiB tail.
	defDefault := Definition{
		Name:          "one-shot",
		Mode:          ModeExec,
		DefinitionDir: defDir,
		Exec:          &ExecConfig{Command: []string{"{def_dir}/" + helperName, "42", "large-output"}},
	}
	res := driver.Deliver(ctx, defDefault, DeliveryInput{DeliveryID: 1, Attempt: 1, Event: ev})
	if res.Succeeded || res.Retryable || res.StatusCode != 42 {
		t.Fatalf("default exec exit = %+v, want Succeeded=false Retryable=false StatusCode=42", res)
	}
	if len(res.Error) > MaxErrorBodyBytes {
		t.Fatalf("exec error length = %d, exceeds %d", len(res.Error), MaxErrorBodyBytes)
	}
	if strings.Contains(res.Error, "HEAD_MARKER_") {
		t.Fatal("tail buffer kept head instead of tail")
	}
	if !strings.Contains(res.Error, "TAIL_MARKER_END") {
		t.Fatalf("tail buffer missing trailing marker: %q", res.Error[max(0, len(res.Error)-64):])
	}

	// Opt-in retry_on_exit_codes: [75] retries 75, kills 42 immediately.
	defRetry := Definition{
		Name:          "retry-exec",
		Mode:          ModeExec,
		DefinitionDir: defDir,
		Exec:          &ExecConfig{Command: []string{"{def_dir}/" + helperName, "75"}},
		Retry:         &RetryConfig{MaxAttempts: 3, RetryOnExitCodes: []int{75}},
	}
	r75 := driver.Deliver(ctx, defRetry, DeliveryInput{DeliveryID: 2, Attempt: 1, MaxAttempts: 3, Event: ev})
	if r75.Succeeded || !r75.Retryable || r75.StatusCode != 75 {
		t.Fatalf("exit 75 with retry_on_exit_codes=[75] = %+v, want Retryable=true", r75)
	}

	defRetry.Exec.Command = []string{"{def_dir}/" + helperName, "42"}
	r42 := driver.Deliver(ctx, defRetry, DeliveryInput{DeliveryID: 3, Attempt: 1, MaxAttempts: 3, Event: ev})
	if r42.Succeeded || r42.Retryable || r42.StatusCode != 42 {
		t.Fatalf("exit 42 with retry_on_exit_codes=[75] = %+v, want Retryable=false", r42)
	}
}

func TestExecDriverRejectsWindowsBatchScripts(t *testing.T) {
	ctx := t.Context()
	defDir := t.TempDir()

	// 1. Schema validation rejects explicit .cmd and .bat suffixes across bare, absolute, and {def_dir} paths.
	explicitCmds := []string{
		"deploy.cmd",
		"DEPLOY.CMD",
		"notify.bat",
		"NOTIFY.BAT",
		"{def_dir}/run.cmd",
		"{def_dir}/sub/run.bat",
		filepath.Join(defDir, "abs.cmd"),
		`C:\tools\hook.bat`,
	}
	for _, cmd0 := range explicitCmds {
		def := Definition{
			SchemaVersion: SchemaVersion,
			Name:          "batch-test",
			Mode:          ModeExec,
			DefinitionDir: defDir,
			Match:         MatchRule{Events: []string{api.EventTypeTaskMoved}},
			Exec:          &ExecConfig{Command: []string{cmd0}},
		}
		err := ValidateDefinition(def, "batch-test", LoadOptions{Role: HostRoleWorker})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "batch") {
			t.Errorf("ValidateDefinition(%q) = %v, want batch rejection error", cmd0, err)
		}
		if _, rErr := ResolveExecProgram(defDir, cmd0, ""); rErr == nil || !strings.Contains(strings.ToLower(rErr.Error()), "batch") {
			t.Errorf("ResolveExecProgram(%q) = %v, want batch rejection error", cmd0, rErr)
		}
	}

	// 2. Runtime PATH and {def_dir} resolution returning Batch=true (Windows shim) MUST be rejected without spawning cmd.exe.
	origResolve := resolveAgentProgramIn
	t.Cleanup(func() { resolveAgentProgramIn = origResolve })

	resolveAgentProgramIn = func(name, _ string) *process.AgentProgram {
		if name == "my-cli" {
			return &process.AgentProgram{Path: `C:\tools\my-cli.cmd`, Batch: true}
		}
		if strings.HasSuffix(filepath.ToSlash(name), "/local-shim") {
			return &process.AgentProgram{Path: filepath.Join(defDir, "local-shim.bat"), Batch: true}
		}
		return nil
	}

	if _, err := ResolveExecProgram(defDir, "my-cli", `C:\tools`); err == nil || !strings.Contains(strings.ToLower(err.Error()), "batch") {
		t.Fatalf("ResolveExecProgram PATH batch shim = %v, want batch rejection", err)
	}
	if _, err := ResolveExecProgram(defDir, "{def_dir}/local-shim", ""); err == nil || !strings.Contains(strings.ToLower(err.Error()), "batch") {
		t.Fatalf("ResolveExecProgram def_dir batch shim = %v, want batch rejection", err)
	}

	driver := NewExecDriver(ExecDriverOptions{
		BaseEnv: func() []string { return []string{`PATH=C:\tools`} },
	})
	def := Definition{
		Name:          "path-batch",
		Mode:          ModeExec,
		DefinitionDir: defDir,
		Exec:          &ExecConfig{Command: []string{"my-cli", "--flag"}},
	}
	res := driver.Deliver(ctx, def, DeliveryInput{
		DeliveryID: 9,
		Attempt:    1,
		Event:      api.Event{EventID: "ep1:9", Seq: 9, Type: api.EventTypeTaskMoved},
	})
	if res.Succeeded || res.Retryable || !strings.Contains(strings.ToLower(res.Error), "batch") {
		t.Fatalf("ExecDriver.Deliver PATH batch shim = %+v, want permanent batch rejection", res)
	}
}
