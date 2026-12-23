package launch

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/internal/board"
	"github.com/dualface/kander/internal/config"
	"github.com/dualface/kander/internal/process"
	"github.com/dualface/kander/internal/terminal"
)

func plainAgent(bin string) config.AgentDefinition {
	return config.AgentDefinition{
		Path:    filepath.Join(bin, "claude"),
		Args:    &config.AgentArgs{Start: []string{"--interactive"}, Resume: []string{"--interactive", "--resume", "{session=}"}},
		Session: &config.AgentSessionDefinition{Mode: "generated"},
	}
}

func programStatusFixture(t *testing.T, launcher string) (root, bin string, cfg *config.Config) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake hc of this fixture is a POSIX shell script")
	}
	root, _, bin = setupBoard(t)
	cfg = envConfig("plaincli", launcher, nil)
	cfg.ChatAgent = "plaincli"
	cfg.Agents = map[string]config.AgentDefinition{"plaincli": plainAgent(bin)}
	loadEffective = func() (*config.Config, error) { return cfg, nil }
	return root, bin, cfg
}

func TestHerdrCoreStartsAgentWithoutReports(t *testing.T) {
	for _, agent := range []string{"plaincli", "quietcli"} {
		t.Run(agent, func(t *testing.T) {
			root, bin, cfg := programStatusFixture(t, "herdr-core")
			quiet := plainAgent(bin)
			quiet.ProgramStatus = &config.ProgramStatus{Reports: false}
			cfg.Agents["quietcli"] = quiet
			log, _ := writeStatefulHC(t, bin, root)
			t.Setenv("HC_TERMINAL_ID", "")
			taskID, _ := makeTodo(t, root, "pstatus-"+agent)
			if _, _, err := capture(t, func() error { return commandStart(root, agent, "herdr-core", taskID) }); err != nil {
				t.Fatalf("start: %v\n%s", err, mustRead(t, log))
			}
			snapshot, err := board.ReadSnapshot(root, taskID)
			if err != nil || snapshot.Entry.State != "working" || board.MetadataFrom(snapshot.Text, board.FieldWindow) != "herdr-core:t8" {
				t.Fatalf("state=%s err=%v text=%s", snapshot.Entry.State, err, snapshot.Text)
			}
			calls := mustRead(t, log)
			if !strings.Contains(calls, "&& exec ") || !strings.Contains(calls, "UTF-8") {
				t.Fatalf("the agent command does not carry the prompt:\n%s", calls)
			}
		})
	}
}

func writeStatefulHC(t *testing.T, bin, root string) (log, getFile string) {
	t.Helper()
	log = filepath.Join(root, "hc.log")
	getFile = filepath.Join(root, "hc.get")
	script := `#!/bin/sh
printf '%s\n' "$*" >> ` + process.AgentPath(log) + `
case "$1" in
run) printf '%s\n' '{"address":"t8","agent":"sh","state":"live","turn":0}' ;;
read) printf '%s\n' '{"complete":true,"how":"screen","text":"$ "}' ;;
get)
  if [ -f ` + process.AgentPath(getFile) + ` ]; then cat ` + process.AgentPath(getFile) + `; else
  printf '%s\n' '{"address":"t8","labels":{},"reported":false,"state":"live","status":null}'; fi ;;
ls) printf '%s\n' '{"hidden_finished":0,"terminals":[{"address":"t8","state":"live"}]}' ;;
kill|rm) printf '%s\n' '{"error":{"kind":"not_found","message":"t8 was removed"}}' >&2; exit 3 ;;
send) printf 'send-env[%s] %s\n' "$HC_TERMINAL_ID" "$4" >> ` + process.AgentPath(log) + `; printf '{}\n' ;;
*) printf '{}\n' ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "hc"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return log, getFile
}

func reportApp(t *testing.T, getFile, app string) {
	t.Helper()
	body := `{"address":"t8","labels":{},"reported":true,"state":"live","status":{"app":"` + app + `","state":"idle"}}`
	if err := os.WriteFile(getFile, []byte(body+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHerdrCorePaneDeliveryDropsCallerTerminal(t *testing.T) {
	root, bin, cfg := programStatusFixture(t, "herdr-core")
	cfg.Agents["panecore"] = paneCoreAgent(bin)
	log, getFile := writeStatefulHC(t, bin, root)
	reportApp(t, getFile, "panecore-app")
	t.Setenv("HC_TERMINAL_ID", "t2b")
	taskID, _ := makeTodo(t, root, "pstatus-pane-env")
	if _, _, err := capture(t, func() error { return commandStart(root, "panecore", "herdr-core", taskID) }); err != nil {
		t.Fatalf("start: %v\n%s", err, mustRead(t, log))
	}
	var prompts []string
	for line := range strings.SplitSeq(mustRead(t, log), "\n") {
		if strings.HasPrefix(line, "send-env[") && strings.Contains(line, "UTF-8") {
			prompts = append(prompts, line)
		}
	}
	if len(prompts) != 1 || !strings.HasPrefix(prompts[0], "send-env[] ") {
		t.Fatalf("prompt sends=%q", prompts)
	}
}

func TestHerdrCoreStartRecordsTerminal(t *testing.T) {
	root, bin, _ := programStatusFixture(t, "herdr-core")
	log, _ := writeStatefulHC(t, bin, root)
	t.Setenv("KANDER_CONFIG", filepath.Join(root, "custom-config.json"))
	t.Setenv("KANBAN_DIR", root)
	t.Setenv("HC_TERMINAL_ID", "")
	taskID, _ := makeTodo(t, root, "pstatus-launch")
	if _, _, err := capture(t, func() error { return commandStart(root, "claude", "herdr-core", taskID) }); err != nil {
		t.Fatalf("start: %v\n%s", err, mustRead(t, log))
	}
	snapshot, err := board.ReadSnapshot(root, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Entry.State != "working" || board.MetadataFrom(snapshot.Text, board.FieldWindow) != "herdr-core:t8" {
		t.Fatalf("state=%s text=%s", snapshot.Entry.State, snapshot.Text)
	}
	calls := strings.Split(strings.TrimSpace(mustRead(t, log)), "\n")
	run := calls[0]
	for _, want := range []string{"run --bg --no-parent --rm --json --cwd " + filepath.Dir(root) + " --name ", " --label kander.window=kb-",
		" -- /usr/bin/env PATH=", " KANBAN_DIR=" + root, " KANDER_CONFIG=" + filepath.Join(root, "custom-config.json"), " /bin/sh"} {
		if !strings.Contains(run, want) {
			t.Fatalf("run call %q lacks %q", run, want)
		}
	}
	claude, err := filepath.Abs(filepath.Join(bin, "claude"))
	if err != nil {
		t.Fatal(err)
	}
	var sent, labeled bool
	for _, call := range calls {
		sent = sent || strings.HasPrefix(call, "send --json t8 cd -- ") && strings.Contains(call, "&& exec "+claude+" ")
		labeled = labeled || strings.HasPrefix(call, "label --json t8 kander.session=")
	}
	if !sent || !labeled {
		t.Fatalf("agent command or session label missing:\n%s", strings.Join(calls, "\n"))
	}
}

func paneCoreAgent(bin string) config.AgentDefinition {
	def := paneAgentDef(filepath.Join(bin, "claude"))
	def.PromptDelivery.Ready.TimeoutMS = 400
	def.ProgramStatus = &config.ProgramStatus{Reports: true, App: "panecore-app"}
	return def
}

func TestHerdrCorePaneDeliveryWaitsForProgramStatus(t *testing.T) {
	for _, tc := range []struct {
		name, app string
		wantErr   string
	}{
		{"reported", "panecore-app", ""},
		{"other app", "codex", "program_status.app_mismatch"},
		{"never reported", "", "program_status.ready_timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, bin, cfg := programStatusFixture(t, "herdr-core")
			cfg.Agents["panecore"] = paneCoreAgent(bin)
			log, getFile := writeStatefulHC(t, bin, root)
			if tc.app != "" {
				reportApp(t, getFile, tc.app)
			}
			taskID, _ := makeTodo(t, root, "pstatus-pane")
			_, _, err := capture(t, func() error { return commandStart(root, "panecore", "herdr-core", taskID) })
			calls := mustRead(t, log)
			prompted := strings.Contains(calls, "send --json t8 ") && strings.Contains(calls, "UTF-8")
			if tc.wantErr == "" {
				if err != nil || !prompted {
					t.Fatalf("err=%v calls=\n%s", err, calls)
				}
				return
			}
			var want string
			if tc.wantErr == "program_status.app_mismatch" {
				want = config.Text(tc.wantErr, "t8", tc.app, "panecore", "panecore-app")
			} else {
				want = config.Text(tc.wantErr, "t8", "panecore")
			}
			if err == nil || !strings.Contains(err.Error(), want) || prompted {
				t.Fatalf("err=%v prompted=%v", err, prompted)
			}
			if !strings.Contains(calls, "kill --json t8") {
				t.Fatalf("terminal not closed after the failed delivery:\n%s", calls)
			}
			snapshot, readErr := board.ReadSnapshot(root, taskID)
			if readErr != nil || snapshot.Entry.State != "todo" {
				t.Fatalf("card not rolled back: %+v %v", snapshot.Entry, readErr)
			}
		})
	}
}

func TestHerdrCorePaneDeliveryUnreportedWaitsForScreen(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ready   string
		wantErr bool
	}{
		{"screen ready", "$ ", false},
		{"screen not ready", "loading-forever", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, bin, cfg := programStatusFixture(t, "herdr-core")
			def := paneAgentDef(filepath.Join(bin, "claude"))
			def.PromptDelivery.Ready.Match = tc.ready
			def.PromptDelivery.Ready.TimeoutMS = 300
			def.ProgramStatus = &config.ProgramStatus{Reports: false}
			cfg.Agents["panequiet"] = def
			log, _ := writeStatefulHC(t, bin, root)
			t.Setenv("HC_TERMINAL_ID", "")
			taskID, _ := makeTodo(t, root, "pstatus-quiet-pane")
			_, _, err := capture(t, func() error { return commandStart(root, "panequiet", "herdr-core", taskID) })
			calls := mustRead(t, log)
			prompted := strings.Contains(calls, "send --json t8 ") && strings.Contains(calls, "UTF-8")
			if tc.wantErr {
				if err == nil || prompted {
					t.Fatalf("err=%v prompted=%v\n%s", err, prompted, calls)
				}
				return
			}
			if err != nil || !prompted {
				t.Fatalf("err=%v prompted=%v\n%s", err, prompted, calls)
			}
		})
	}
}

func TestHerdrCorePreviewStartAcceptsAgentWithoutReports(t *testing.T) {
	root, _, _ := programStatusFixture(t, "herdr-core")
	path, err := board.NewTask(root, "chore", "pstatus-preview", "任务 pstatus-preview", "en", false)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := PreviewStart(root, filepath.Base(path))
	if err != nil || preview.Agent != "plaincli" || preview.Launcher != "herdr-core" {
		t.Fatalf("preview=%+v err=%v", preview, err)
	}
}

func TestHerdrCoreValidateResumedUnreportedAgent(t *testing.T) {
	root, bin, cfg := programStatusFixture(t, "herdr-core")
	_, getFile := writeStatefulHC(t, bin, root)
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	body := `{"address":"t8","labels":{"kander.session":"s1"},"reported":false,"state":"live","status":null}`
	if err := os.WriteFile(getFile, []byte(body+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := LaunchPlan{Launcher: "herdr-core", agent: "cursor", Target: terminal.Target{Program: filepath.Join(bin, "hc")}}
	outcome := LaunchOutcome{Container: "t8", Pane: "t8"}
	if err := validateResumedAgent(plan, outcome, AgentSession{Agent: "cursor", Reference: "s1"}, 1); err != nil {
		t.Fatalf("matching marker failed: %v", err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	prevNow, prevSleep := nowFn, sleepFn
	t.Cleanup(func() {
		nowFn = prevNow
		sleepFn = prevSleep
	})
	for _, sess := range []AgentSession{
		{Agent: "cursor", Reference: "other"},
		{Agent: "cursor", Reference: ""},
	} {
		now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		nowFn = func() time.Time { return now }
		sleepFn = func(d time.Duration) { now = now.Add(time.Minute) }
		if err := validateResumedAgent(plan, outcome, sess, 1); err == nil {
			t.Fatalf("session %+v passed resumed validation", sess)
		}
	}
}

func TestRecoveryPreflightAllowsUnreportedAndRefusesUnknown(t *testing.T) {
	root, _, cfg := programStatusFixture(t, "herdr-core")
	taskID, _ := makeTodo(t, root, "pstatus-recovery")
	if _, _, err := capture(t, func() error { return commandStart(root, "plaincli", "tmux", taskID) }); err != nil {
		t.Fatal(err)
	}
	snapshot, err := board.ReadSnapshot(root, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if err := RecoveryPreflight(snapshot.Text); err != nil {
		t.Fatalf("unreported agent recovery refused: %v", err)
	}
	delete(cfg.Agents, "plaincli")
	if err := RecoveryPreflight(snapshot.Text); err == nil || !strings.Contains(err.Error(), "plaincli") {
		t.Fatalf("unknown agent recovery accepted: %v", err)
	}
}

func TestHerdrCoreAutoStartsBuiltInAgy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake hc of this fixture is a POSIX shell script")
	}
	root, _, bin := setupBoard(t)
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := envConfig("agy", "auto", nil)
	loadEffective = func() (*config.Config, error) { return cfg, nil }
	log, _ := writeStatefulHC(t, bin, root)
	t.Setenv("HC_TERMINAL_ID", "t2b")
	previous := newShellInvocation
	newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
		writeAgyTranscript(t, agyBrainDir(t), "agy-herdr-core", agyTranscriptLine(args[len(args)-1]))
		return previous(p, args, env)
	}
	t.Cleanup(func() { newShellInvocation = previous })
	taskID, _ := makeTodo(t, root, "pstatus-agy-auto")
	if _, _, err := capture(t, func() error { return commandStart(root, "", "", taskID) }); err != nil {
		calls, _ := os.ReadFile(log)
		t.Fatalf("start agy under auto/herdr-core: %v\n%s", err, calls)
	}
	snapshot, err := board.ReadSnapshot(root, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Entry.State != "working" ||
		board.MetadataFrom(snapshot.Text, board.FieldWindow) != "herdr-core:t8" ||
		board.MetadataFrom(snapshot.Text, board.FieldSession) != "agy agy-herdr-core" {
		t.Fatalf("state=%s window=%q session=%q\n%s",
			snapshot.Entry.State,
			board.MetadataFrom(snapshot.Text, board.FieldWindow),
			board.MetadataFrom(snapshot.Text, board.FieldSession),
			snapshot.Text,
		)
	}
	if calls := mustRead(t, log); !strings.Contains(calls, "label --json t8 kander.session=agy-herdr-core") {
		t.Fatalf("session label missing:\n%s", calls)
	}
}
