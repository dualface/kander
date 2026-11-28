//go:build linux

package tui

import (
	"bytes"
	"encoding/json"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
)

// ptySession runs kander inside a pseudo-terminal and answers capability queries like a real terminal would,
// otherwise Bubble Tea keeps waiting for the background color and cursor position responses.
type ptySession struct {
	service *client.Project
	t       *testing.T
	cmd     *exec.Cmd
	master  *os.File
	mu      sync.Mutex
	out     []byte
	done    chan error
	osc11   string
}

func startPTY(t *testing.T, bin string, env []string, args ...string) *ptySession {
	t.Helper()
	return startPTYAt(t, "", bin, env, args...)
}

func startPTYAt(t *testing.T, dir, bin string, env []string, args ...string) *ptySession {
	t.Helper()
	return startPTYAtReply(t, dir, bin, env, "\x1b]11;rgb:0000/0000/0000\x1b\\", args...)
}

func startPTYReply(t *testing.T, bin string, env []string, osc11 string, args ...string) *ptySession {
	t.Helper()
	return startPTYAtReply(t, "", bin, env, osc11, args...)
}

func startPTYAtReply(t *testing.T, dir, bin string, env []string, osc11 string, args ...string) *ptySession {
	t.Helper()
	var service *client.Project
	if len(args) == 0 {
		service = bindPTYService(t, dir, env)
	}
	master, slave, err := openPTY()
	if err != nil {
		t.Fatal(err)
	}
	ws := unix.Winsize{Row: 32, Col: 120}
	_ = unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &ws)
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = slave.Close()
	session := &ptySession{service: service, t: t, cmd: cmd, master: master, done: make(chan error, 1), osc11: osc11}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				session.mu.Lock()
				session.out = append(session.out, chunk...)
				reply := session.osc11
				session.mu.Unlock()
				if reply != "" && bytes.Contains(chunk, []byte("\x1b]11;?")) {
					_, _ = master.Write([]byte(reply))
				}
				if bytes.Contains(chunk, []byte("\x1b[6n")) {
					_, _ = master.Write([]byte("\x1b[1;1R"))
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() { session.done <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = master.Close()
	})
	return session
}

// setOSC11 changes the response the harness gives to later background
// queries; an empty string makes it stop answering, like a terminal that
// does not support the query.
func (s *ptySession) setOSC11(reply string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.osc11 = reply
}

// countOSC11 returns how many background queries the child has emitted.
func (s *ptySession) countOSC11() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Count(s.out, []byte("\x1b]11;?"))
}

func (s *ptySession) send(keys string) {
	s.t.Helper()
	if _, err := s.master.Write([]byte(keys)); err != nil {
		s.t.Fatal(err)
	}
}

func (s *ptySession) resize(rows, cols uint16) {
	s.t.Helper()
	ws := unix.Winsize{Row: rows, Col: cols}
	if err := unix.IoctlSetWinsize(int(s.master.Fd()), unix.TIOCSWINSZ, &ws); err != nil {
		s.t.Fatal(err)
	}
}

func (s *ptySession) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.out)
}

func (s *ptySession) size() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.out)
}

func (s *ptySession) textFrom(offset int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if offset < 0 {
		offset = 0
	}
	if offset > len(s.out) {
		offset = len(s.out)
	}
	return string(s.out[offset:])
}

// waitForPlain waits for text to appear after every ANSI sequence is stripped,
// which is what styled Markdown needs: escape codes can split a phrase.
func (s *ptySession) waitForPlain(needle string, timeout time.Duration) bool {
	s.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(ansi.Strip(s.text()), needle) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// waitFor waits for some text to appear in the pseudo-terminal output.
func (s *ptySession) waitFor(needle string, timeout time.Duration) bool {
	s.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if bytes.Contains([]byte(s.text()), []byte(needle)) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func (s *ptySession) waitExit(timeout time.Duration) error {
	s.t.Helper()
	select {
	case err := <-s.done:
		return err
	case <-time.After(timeout):
		s.t.Fatalf("process did not exit\npty:\n%s", s.text())
		return nil
	}
}

func buildKander(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "kander")
	build := exec.Command("go", "build", "-ldflags", installtest.HideHostHomebrewLDFlags, "-o", bin, "./cmd/kander")
	build.Dir = moduleRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

// isolatedHome gives the child process its own HOME and config path and drops in a fake codex,
// so the test neither reads nor writes the user's real Kander config.
func isolatedHome(t *testing.T) (home string, env []string) {
	t.Helper()
	root := t.TempDir()
	home = filepath.Join(root, "home")
	fakeBin := filepath.Join(root, "bin")
	for _, dir := range []string{home, fakeBin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\nprintf '%s\\n' 'codex test-version'\n"
	if err := os.WriteFile(filepath.Join(fakeBin, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// No service manager answers for the child: the install steps never reach the real user
	// systemd instance.
	if err := os.WriteFile(filepath.Join(fakeBin, "systemctl"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env = []string{
		"TERM=xterm-256color",
		"PATH=" + fakeBin + ":" + os.Getenv("PATH"),
		"HOME=" + home,
		"USERPROFILE=" + home,
		"KANDER_CONFIG=" + filepath.Join(home, ".config", "kander", "config.json"),
		"KANDER_LANG=en",
		"KANDER_SKIP_INSTALL=1",
	}
	for _, name := range installtest.AgentConfigEnvNames() {
		env = append(env, name+"=")
	}
	// Record the running version and its install completion in host.json so config-backed
	// launches reach the board directly, without a version refresh or the install flow; a
	// missing config still triggers doctor plus the Enter wait.
	clientHome := filepath.Join(home, ".local", "share", "kander", "client")
	if err := os.MkdirAll(clientHome, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(clientHome, "host.json"),
		[]byte(`{"schema":1,"version":"dev","installed_version":"dev","projects":[]}`), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	return home, env
}

// childEnvWithoutKander returns env with every PATH directory holding a kander
// executable removed, so this machine's own installs cannot leak into doctor's
// duplicate check inside a spawned child.
func childEnvWithoutKander(t *testing.T, env []string) []string {
	t.Helper()
	var out []string
	for _, item := range env {
		pathValue, ok := strings.CutPrefix(item, "PATH=")
		if !ok {
			out = append(out, item)
			continue
		}
		var dirs []string
		for _, dir := range filepath.SplitList(pathValue) {
			if _, err := os.Stat(filepath.Join(dir, "kander")); err == nil {
				continue
			}
			dirs = append(dirs, dir)
		}
		out = append(out, "PATH="+strings.Join(dirs, string(os.PathListSeparator)))
	}
	return out
}

func boardEnv(t *testing.T) (string, []string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "kanban")
	t.Chdir(filepath.Dir(root))
	t.Setenv(board.EnvBoardDir, root)
	if _, _, _, err := board.InitBoard(""); err != nil {
		t.Fatal(err)
	}
	_, env := isolatedHome(t)
	return root, append(env, board.EnvBoardDir+"="+root)
}

func configPathFromEnv(t *testing.T, env []string) string {
	t.Helper()
	for _, item := range env {
		if value, ok := strings.CutPrefix(item, config.EnvConfig+"="); ok {
			return value
		}
	}
	t.Fatal("config path missing from environment")
	return ""
}

func writeCompleteConfig(t *testing.T, env []string) {
	t.Helper()
	writeCompleteConfigTheme(t, env, "")
}

func writeCompleteConfigTheme(t *testing.T, env []string, theme string) {
	t.Helper()
	path := configPathFromEnv(t, env)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	if theme != "" {
		cfg.TUI.Theme = theme
	}
	payload, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A bare first launch runs doctor, then enters the board and opens the interface options automatically.
func TestBareKanderBootstrapsConfigAndOpensInterfaceOptionsOnPTY(t *testing.T) {
	bin := buildKander(t)
	_, env := boardEnv(t)
	// Drop this machine's own kander installs so doctor's duplicate check stays
	// passive and only the final Enter acknowledgement needs an answer.
	env = childEnvWithoutKander(t, env)
	session := startPTY(t, bin, env)
	// The first-launch doctor report holds until the user acknowledges it.
	if !session.waitForPlain("Press Enter to open the board", 20*time.Second) {
		t.Fatalf("doctor acknowledgement prompt missing\npty:\n%s", session.text())
	}
	session.send("\n")
	if !session.waitFor("Task Board", 8*time.Second) {
		t.Fatalf("board did not render\npty:\n%s", session.text())
	}
	if !session.waitFor("Interface and prompt language", 10*time.Second) {
		t.Fatalf("interface options did not open\npty:\n%s", session.text())
	}
	configPath := configPathFromEnv(t, env)
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("doctor did not create config: %v", err)
	}
	session.send("\r")
	if !session.waitFor("Review and models", 4*time.Second) {
		t.Fatalf("interface did not return to options root\npty:\n%s", session.text())
	}
	session.send("q")
	time.Sleep(300 * time.Millisecond)
	session.send("q")
	if err := session.waitExit(8 * time.Second); err != nil {
		t.Fatalf("exit: %v\npty:\n%s", err, session.text())
	}
	stored, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg config.Config
	if err := json.Unmarshal(stored, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.TUI != config.DefaultTUI() {
		t.Fatalf("opening interface changed defaults: %+v", cfg.TUI)
	}
}

// Press o to open options; detect a top item because Save can scroll below the viewport.
func TestBoardOpensOptionsPanelOnPTY(t *testing.T) {
	bin := buildKander(t)
	_, env := boardEnv(t)
	writeCompleteConfig(t, env)
	session := startPTY(t, bin, env)
	if !session.waitFor("Task Board", 8*time.Second) {
		t.Fatalf("board did not render\npty:\n%s", session.text())
	}
	session.send("o")
	if !session.waitFor("Review and models", 10*time.Second) {
		t.Fatalf("options panel did not open\npty:\n%s", session.text())
	}
	// A gap is required between Esc and the following key, otherwise the terminal parses them as alt+<key>.
	session.send("\x1b")
	time.Sleep(300 * time.Millisecond)
	session.send("q")
	if err := session.waitExit(8 * time.Second); err != nil {
		t.Fatalf("exit: %v\npty:\n%s", err, session.text())
	}
}

func TestOptionsProjectTabsAndNarrowPathsOnPTY(t *testing.T) {
	bin := buildKander(t)
	// Keep the complete path visible at the fixed wide-terminal test geometry.
	project, err := os.MkdirTemp("", "kp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(project) })
	_, env := boardEnv(t)
	writeCompleteConfig(t, env)
	configPath := configPathFromEnv(t, env)
	overlay := filepath.Join(project, config.OverlayFilename)
	session := startPTYAt(t, project, bin, env)
	if !session.waitFor("Task Board", 8*time.Second) {
		t.Fatalf("board did not render\npty:\n%s", session.text())
	}
	session.send("o")
	if !session.waitFor("Review and models", 10*time.Second) {
		t.Fatalf("options panel did not open\npty:\n%s", session.text())
	}
	plain := session.text()
	if !strings.Contains(plain, "Global") || !strings.Contains(plain, "Project") {
		t.Fatalf("global install should show both tabs\npty:\n%s", plain)
	}
	if !strings.Contains(plain, "· Tab") || strings.Contains(plain, "Tab [ ]") {
		t.Fatalf("options hint must show only the Tab key\npty:\n%s", plain)
	}
	if !strings.Contains(plain, project) {
		t.Fatalf("missing project path\npty:\n%s", plain)
	}
	if !strings.Contains(plain, configPath) && !strings.Contains(plain, filepath.Base(configPath)) {
		t.Fatalf("missing base config path\npty:\n%s", plain)
	}
	if strings.Contains(plain, overlay) || strings.Contains(plain, config.OverlayFilename) {
		t.Fatalf("global tab should hide overlay path\npty:\n%s", plain)
	}
	session.send("\t")
	if !session.waitFor("not created yet", 6*time.Second) {
		t.Fatalf("project tab did not show missing overlay placeholder\npty:\n%s", session.text())
	}
	if plain = session.text(); strings.Contains(plain, overlay) || strings.Contains(plain, config.OverlayFilename) {
		t.Fatalf("missing overlay should not show a path\npty:\n%s", plain)
	}
	session.send("\r")
	if !session.waitForPlain("(inherited ", 15*time.Second) {
		t.Fatalf("project tab did not show inherited marker\npty:\n%s", session.text())
	}
	before := session.size()
	session.resize(24, 48)
	if session.cmd.Process != nil {
		_ = session.cmd.Process.Signal(unix.SIGWINCH)
	}
	session.send("\x1b[B")
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(session.textFrom(before), "not created yet") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(session.textFrom(before), "not created yet") {
		t.Fatalf("narrow resize dropped overlay placeholder\npty:\n%q", session.textFrom(before))
	}
	session.send("\x1b")
	time.Sleep(300 * time.Millisecond)
	session.send("\x1b")
	time.Sleep(300 * time.Millisecond)
	session.send("q")
	if err := session.waitExit(8 * time.Second); err != nil {
		t.Fatalf("exit: %v\npty:\n%s", err, session.text())
	}
	if _, err := os.Stat(overlay); !os.IsNotExist(err) {
		t.Fatal("browsing and switching tabs created an overlay")
	}
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("isolated scope config missing: %v", err)
	}
}

// Solarized remaps ANSI 0/15. Truecolor hex canvases must stay on the designed
// RGB even when OSC 11 reports those solarized backgrounds.
func TestBoardTrueColorIgnoresSolarizedPaletteOnPTY(t *testing.T) {
	bin := buildKander(t)
	cases := []struct {
		name  string
		theme string
		osc11 string
		want  []string
		avoid []string
	}{
		{
			name:  "solarized-light/theme-light",
			theme: "light",
			osc11: "\x1b]11;rgb:fdfd/f6f6/e3e3\x1b\\",
			want:  []string{"48;2;250;250;250", "38;2;22;24;29"},
			avoid: []string{"48;2;253;246;227"},
		},
		{
			name:  "solarized-light/theme-dark",
			theme: "dark",
			osc11: "\x1b]11;rgb:fdfd/f6f6/e3e3\x1b\\",
			want:  []string{"48;2;22;24;29", "38;2;230;232;235"},
			avoid: []string{"48;2;253;246;227"},
		},
		{
			name:  "solarized-dark/theme-light",
			theme: "light",
			osc11: "\x1b]11;rgb:0000/2b2b/3636\x1b\\",
			want:  []string{"48;2;250;250;250", "38;2;22;24;29"},
			avoid: []string{"48;2;0;43;54"},
		},
		{
			name:  "solarized-dark/theme-dark",
			theme: "dark",
			osc11: "\x1b]11;rgb:0000/2b2b/3636\x1b\\",
			want:  []string{"48;2;22;24;29", "38;2;230;232;235"},
			avoid: []string{"48;2;0;43;54"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, env := boardEnv(t)
			env = append(env, "COLORTERM=truecolor")
			writeCompleteConfigTheme(t, env, tc.theme)
			session := startPTYReply(t, bin, env, tc.osc11)
			if !session.waitFor("Task Board", 8*time.Second) {
				t.Fatalf("board did not render\npty:\n%s", session.text())
			}
			out := session.text()
			for _, seq := range tc.want {
				if !strings.Contains(out, seq) {
					t.Fatalf("missing %q\npty:\n%s", seq, out)
				}
			}
			for _, seq := range tc.avoid {
				if strings.Contains(out, seq) {
					t.Fatalf("solarized canvas leaked %q\npty:\n%s", seq, out)
				}
			}
			session.send("q")
			if err := session.waitExit(8 * time.Second); err != nil {
				t.Fatalf("exit: %v\npty:\n%s", err, session.text())
			}
		})
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(wd, "go.mod")); err == nil {
			return wd
		}
		parent := filepath.Dir(wd)
		if parent == wd {
			t.Fatal("go.mod not found")
		}
		wd = parent
	}
}

func openPTY() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		master.Close()
		return nil, nil, err
	}
	n, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	slave, err = os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

// writeFakeIssueCommands installs a fake gh and git into the child PATH so the
// issues smoke test never reaches the network. The git wrapper answers the
// local-remote query and defers everything else to the real git.
func writeFakeIssueCommands(t *testing.T, env []string) {
	t.Helper()
	fakeBin := ""
	for _, item := range env {
		if value, ok := strings.CutPrefix(item, "PATH="); ok {
			fakeBin, _, _ = strings.Cut(value, string(os.PathListSeparator))
		}
	}
	if fakeBin == "" {
		t.Fatal("PATH missing from the child environment")
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	gh := `#!/bin/sh
if [ -n "$KANDER_GH_LOG" ]; then printf '%s\n' "$*" >> "$KANDER_GH_LOG"; fi
case "$*" in
  *"repo view"*)
    printf '%s\n' '{"nameWithOwner":"dualface/kander","url":"https://github.com/dualface/kander","isPrivate":false}'
    ;;
  *"/issues/42/comments"*)
    printf '%s\n' '[{"body":"PTY comment body","user":{"login":"carol"},"html_url":"https://github.com/dualface/kander/issues/42#issuecomment-1","created_at":"2026-09-11T02:10:00Z"}]'
    ;;
  *"/issues/42"*)
    printf '%s\n' '{"number":42,"title":"PTY issue title","state":"open","html_url":"https://github.com/dualface/kander/issues/42","body":"PTY body marker","user":{"login":"alice"},"labels":[{"name":"bug"}],"assignees":[],"created_at":"2026-09-10T01:00:00Z","updated_at":"2026-09-11T02:03:00Z"}'
    ;;
  *"/issues"*)
    printf '%s\n' '[{"number":42,"title":"PTY issue title","state":"open","html_url":"https://github.com/dualface/kander/issues/42","labels":[{"name":"bug"}],"updated_at":"2026-09-11T02:03:00Z"}]'
    ;;
  *)
    printf '%s\n' '{}'
    ;;
esac
`
	git := "#!/bin/sh\n" +
		"if [ \"$1\" = \"config\" ] && [ \"$2\" = \"--local\" ] && [ \"$3\" = \"--list\" ]; then\n" +
		"  printf '%s\\n' 'remote.origin.url=https://github.com/dualface/kander.git' 'remote.origin.fetch=+refs/heads/*:refs/remotes/origin/*'\n" +
		"  exit 0\n" +
		"fi\n" +
		"exec " + strconv.Quote(realGit) + " \"$@\"\n"
	for name, content := range map[string]string{"gh": gh, "git": git} {
		if err := os.WriteFile(filepath.Join(fakeBin, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// Pressing g opens the issues overlay, Enter loads the detail with comments,
// and closing the overlay returns to the untouched board.
func TestIssuesOverlayOnPTY(t *testing.T) {
	bin := buildKander(t)
	_, env := boardEnv(t)
	writeCompleteConfig(t, env)
	writeFakeIssueCommands(t, env)
	logPath := filepath.Join(t.TempDir(), "gh.log")
	env = append(env, "KANDER_GH_LOG="+logPath)
	session := startPTY(t, bin, env)
	if !session.waitFor("Task Board", 8*time.Second) {
		t.Fatalf("board did not render\npty:\n%s", session.text())
	}
	session.send("g")
	if !session.waitFor("GitHub Issue", 10*time.Second) {
		t.Fatalf("issues overlay did not open\npty:\n%s", session.text())
	}
	if !session.waitForPlain("PTY issue title", 10*time.Second) {
		t.Fatalf("issue list did not load\npty:\n%s", session.text())
	}
	session.send("\r")
	if !session.waitForPlain("PTY body marker", 10*time.Second) {
		logged, _ := os.ReadFile(logPath)
		t.Fatalf("issue detail did not load\ngh:\n%s\npty:\n%s", logged, session.text())
	}
	if !session.waitForPlain("PTY comment body", 10*time.Second) {
		t.Fatalf("issue comments did not load\npty:\n%s", session.text())
	}
	session.send("\x1b")
	time.Sleep(300 * time.Millisecond)
	session.send("q")
	if err := session.waitExit(8 * time.Second); err != nil {
		t.Fatalf("exit: %v\npty:\n%s", err, session.text())
	}
}

// Pressing s on an unbound issue opens the takeover confirmation dialog over
// the overlay; cancelling it leaves the board untouched, without a card and
// without a source attachment.
func TestIssueTakeoverDialogOnPTY(t *testing.T) {
	bin := buildKander(t)
	root, env := boardEnv(t)
	writeCompleteConfig(t, env)
	writeFakeIssueCommands(t, env)
	// The default launcher resolves through the environment; a tmux marker makes
	// `auto` resolvable without starting anything.
	env = append(env, "TMUX=/tmp/pty-tmux,1,0", "TMUX_PANE=%419")
	session := startPTY(t, bin, env)
	if !session.waitFor("Task Board", 8*time.Second) {
		t.Fatalf("board did not render\npty:\n%s", session.text())
	}
	session.send("g")
	if !session.waitFor("GitHub Issue", 10*time.Second) {
		t.Fatalf("issues overlay did not open\npty:\n%s", session.text())
	}
	if !session.waitForPlain("PTY issue title", 10*time.Second) {
		t.Fatalf("issue list did not load\npty:\n%s", session.text())
	}
	session.send("s")
	if !session.waitForPlain("Take over issue #42", 20*time.Second) {
		t.Fatalf("takeover dialog did not open\npty:\n%s", session.text())
	}
	if !session.waitForPlain("Agent:", 10*time.Second) {
		t.Fatalf("takeover dialog is missing the resolved settings\npty:\n%s", session.text())
	}
	// Cancel the dialog, close the overlay and quit; a single Esc at a time keeps
	// the terminal from reading two rapid escapes as one Alt+Esc sequence.
	session.send("\x1b")
	time.Sleep(300 * time.Millisecond)
	if !session.waitForPlain("GitHub Issues", 5*time.Second) {
		t.Fatalf("cancelling the dialog must return to the overlay\npty:\n%s", session.text())
	}
	if cards, err := os.ReadDir(filepath.Join(root, "backlog")); err != nil || len(cards) != 0 {
		t.Fatalf("cancelling the dialog touched the board: %v %v", cards, err)
	}
	session.send("\x1b")
	time.Sleep(300 * time.Millisecond)
	session.send("q")
	if err := session.waitExit(8 * time.Second); err != nil {
		t.Fatalf("exit: %v\npty:\n%s", err, session.text())
	}
	if cards, err := os.ReadDir(filepath.Join(root, "backlog")); err != nil || len(cards) != 0 {
		t.Fatalf("the takeover dialog created a backlog card: %v %v", cards, err)
	}
	tasks, err := session.service.List(t.Context(), "backlog")
	if err != nil || len(tasks.Tasks) != 0 {
		t.Fatalf("cancelled takeover changed the service board: %+v %v", tasks, err)
	}
}

// With tui.theme=auto the board follows the terminal background at runtime:
// the harness answers the first queries as a light terminal, then switches to
// dark and back, and each flip must repaint the canvas within the probe cycle.
func TestAutoThemeFollowsRuntimeBackgroundOnPTY(t *testing.T) {
	bin := buildKander(t)
	_, env := boardEnv(t)
	env = append(env, "COLORTERM=truecolor")
	writeCompleteConfigTheme(t, env, "auto")
	// fg+bg pairs identify the palette: a lone bg can also come from an
	// inverted selection, while the pair only matches the theme canvas.
	const lightCanvas = "38;2;22;24;29;48;2;250;250;250"
	const darkCanvas = "38;2;230;232;235;48;2;22;24;29"
	// The startup palette depends on the terminal's own fallback, so each
	// phase is checked only in bytes written after that phase began.
	session := startPTYReply(t, bin, env, "\x1b]11;rgb:ffff/ffff/ffff\x1b\\")
	waitAfter := func(offset int, needle, what string) {
		t.Helper()
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			if strings.Contains(session.textFrom(offset), needle) {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("%s missing\npty:\n%s", what, session.textFrom(offset))
	}
	if !session.waitFor("Task Board", 8*time.Second) {
		t.Fatalf("board did not render\npty:\n%s", session.text())
	}
	waitAfter(session.size(), lightCanvas, "light canvas")
	session.setOSC11("\x1b]11;rgb:0000/0000/0000\x1b\\")
	waitAfter(session.size(), darkCanvas, "dark canvas")
	session.setOSC11("\x1b]11;rgb:ffff/ffff/ffff\x1b\\")
	waitAfter(session.size(), lightCanvas, "light canvas after the second flip")
	if session.countOSC11() < 3 {
		t.Fatalf("auto theme must keep probing, saw %d queries", session.countOSC11())
	}
	session.send("q")
	if err := session.waitExit(8 * time.Second); err != nil {
		t.Fatalf("exit: %v\npty:\n%s", err, session.text())
	}
}

// A named theme never probes: the only query on the wire is the one Lip Gloss
// sends before Bubble Tea starts, and runtime answers change nothing.
func TestNamedThemeSkipsBackgroundProbeOnPTY(t *testing.T) {
	bin := buildKander(t)
	_, env := boardEnv(t)
	env = append(env, "COLORTERM=truecolor")
	writeCompleteConfigTheme(t, env, "dark")
	session := startPTYReply(t, bin, env, "\x1b]11;rgb:ffff/ffff/ffff\x1b\\")
	if !session.waitFor("38;2;230;232;235;48;2;22;24;29", 8*time.Second) {
		t.Fatalf("dark canvas missing\npty:\n%s", session.text())
	}
	queries := session.countOSC11()
	time.Sleep(2500 * time.Millisecond)
	if n := session.countOSC11(); n != queries {
		t.Fatalf("named theme must not probe at runtime, queries %d -> %d", queries, n)
	}
	if strings.Contains(session.text(), "48;2;250;250;250") {
		t.Fatalf("named theme followed the terminal background\npty:\n%s", session.text())
	}
	session.send("q")
	if err := session.waitExit(8 * time.Second); err != nil {
		t.Fatalf("exit: %v\npty:\n%s", err, session.text())
	}
}

// When the terminal stops answering, the board keeps the last valid theme and
// input keeps working; queries keep running so a later answer still applies.
func TestAutoThemeKeepsThemeWhenProbeUnansweredOnPTY(t *testing.T) {
	bin := buildKander(t)
	_, env := boardEnv(t)
	env = append(env, "COLORTERM=truecolor")
	writeCompleteConfigTheme(t, env, "auto")
	session := startPTYReply(t, bin, env, "\x1b]11;rgb:0000/0000/0000\x1b\\")
	if !session.waitFor("38;2;230;232;235;48;2;22;24;29", 8*time.Second) {
		t.Fatalf("dark canvas missing\npty:\n%s", session.text())
	}
	session.setOSC11("")
	session.send("?")
	if !session.waitForPlain("quit", 5*time.Second) {
		t.Fatalf("help overlay did not open while queries timed out\npty:\n%s", session.text())
	}
	session.send("\x1b")
	time.Sleep(1200 * time.Millisecond)
	if strings.Contains(session.text(), "38;2;22;24;29;48;2;250;250;250") {
		t.Fatalf("unanswered probes must keep the last theme\npty:\n%s", session.text())
	}
	session.setOSC11("\x1b]11;rgb:ffff/ffff/ffff\x1b\\")
	if !session.waitFor("38;2;22;24;29;48;2;250;250;250", 5*time.Second) {
		t.Fatalf("a terminal answering again must reapply its background\npty:\n%s", session.text())
	}
	session.send("q")
	if err := session.waitExit(8 * time.Second); err != nil {
		t.Fatalf("exit: %v\npty:\n%s", err, session.text())
	}
}

// PTY fixtures may prepare legacy storage as migration input. The subprocess
// always consumes the imported service project and never that local board.
func bindPTYService(t *testing.T, dir string, env []string) *client.Project {
	t.Helper()
	var source string
	for _, value := range env {
		if path, ok := strings.CutPrefix(value, board.EnvBoardDir+"="); ok {
			source = path
		}
	}
	url := newTUIService(t, source)
	connection, err := client.New(url, "pty-inspection")
	if err != nil {
		t.Fatal(err)
	}
	info, err := connection.Register(t.Context(), "tui-fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	service := connection.Project(info.ID)
	path := configPathFromEnv(t, env)
	data, err := os.ReadFile(path)
	if err == nil {
		var raw map[string]any
		if err := json.Unmarshal(data, &raw); err != nil {
			t.Fatal(err)
		}
		raw["server"] = map[string]string{"url": url}
		raw["project"] = map[string]string{"name": "tui-fixture"}
		encoded, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, encoded, 0600); err != nil {
			t.Fatal(err)
		}
		return service
	}
	if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if dir == "" {
		dir, err = os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
	}
	encoded, err := json.Marshal(map[string]any{"server": map[string]string{"url": url}, "project": map[string]string{"name": "tui-fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, config.OverlayFilename), encoded, 0600); err != nil {
		t.Fatal(err)
	}
	return service
}
