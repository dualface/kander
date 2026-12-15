//go:build linux

package tui

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/install/installtest"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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
	testassert.NoErr(t, err)
	ws := unix.Winsize{Row: 32, Col: 120}
	_ = unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &ws)
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	testassert.NoErr(t, cmd.Start())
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
	testassert.NoErr(s.t, testassert.ErrOf(s.master.Write([]byte(keys))))
}

func (s *ptySession) resize(rows, cols uint16) {
	s.t.Helper()
	ws := unix.Winsize{Row: rows, Col: cols}
	testassert.NoErr(s.t, unix.IoctlSetWinsize(int(s.master.Fd()), unix.TIOCSWINSZ, &ws))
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
		if strings.Contains(s.text(), needle) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func (s *ptySession) mustWaitFor(needle string, timeout time.Duration, msg string) {
	s.t.Helper()
	if !s.waitFor(needle, timeout) {
		s.t.Fatalf("%s\npty:\n%s", msg, s.text())
	}
}

func (s *ptySession) mustWaitForPlain(needle string, timeout time.Duration, msg string) {
	s.t.Helper()
	if !s.waitForPlain(needle, timeout) {
		s.t.Fatalf("%s\npty:\n%s", msg, s.text())
	}
}

func (s *ptySession) mustWaitFrom(offset int, needle string, plain bool, timeout time.Duration, msg string) {
	s.t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		text := s.textFrom(offset)
		if plain {
			text = ansi.Strip(text)
		}
		if strings.Contains(text, needle) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.t.Fatalf("%s\npty:\n%q", msg, s.textFrom(offset))
}

// quit sends escapes separated by a pause (so terminals do not parse Esc+key as Alt+key),
// then sends q and waits for a clean exit.
func (s *ptySession) quit(escapes int) {
	s.t.Helper()
	for range escapes {
		s.send("\x1b")
		time.Sleep(300 * time.Millisecond)
	}
	s.send("q")
	testassert.NoErr(s.t, s.waitExit(8*time.Second), "exit")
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
	testassert.NoErr(t, os.MkdirAll(home, 0o755))
	testkit.WriteExecutable(t, fakeBin, "codex", "#!/bin/sh\nprintf '%s\\n' 'codex test-version'\n")
	// No service manager answers for the child: the install steps never reach the real user
	// systemd instance.
	testkit.WriteExecutable(t, fakeBin, "systemctl", "#!/bin/sh\nexit 1\n")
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
	testassert.NoErr(t, os.MkdirAll(clientHome, 0o700))
	testkit.WriteConfig(t, filepath.Join(clientHome, "host.json"), `{"schema":1,"version":"dev","installed_version":"dev","projects":[]}`)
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
	testassert.NoErr(t, board.InitStorage(root))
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
	cfg := welcomeConfig(func(c *config.Config) {
		c.Language = "en"
		if theme != "" {
			c.TUI.Theme = theme
		}
	})
	testkit.WriteConfig(t, configPathFromEnv(t, env), cfg)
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
	session.mustWaitForPlain("Press Enter to open the board", 20*time.Second, "doctor acknowledgement prompt missing")
	session.send("\n")
	session.mustWaitFor("Task Board", 8*time.Second, "board did not render")
	session.mustWaitFor("Interface and prompt language", 10*time.Second, "interface options did not open")
	configPath := configPathFromEnv(t, env)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(configPath)), "doctor did not create config")
	session.send("\r")
	session.mustWaitFor("Review and models", 4*time.Second, "interface did not return to options root")
	session.send("q")
	time.Sleep(300 * time.Millisecond)
	session.send("q")
	testassert.Nil(t, session.waitExit(8*time.Second), "exit")
	cfg := testkit.ReadJSON[config.Config](t, configPath)
	testassert.Eq(t, cfg.TUI, config.DefaultTUI(), "opening interface changed defaults: %+v", cfg.TUI)
}

// Press o to open options; detect a top item because Save can scroll below the viewport.
func TestBoardOpensOptionsPanelOnPTY(t *testing.T) {
	bin := buildKander(t)
	_, env := boardEnv(t)
	writeCompleteConfig(t, env)
	session := startPTY(t, bin, env)
	session.mustWaitFor("Task Board", 8*time.Second, "board did not render")
	session.send("o")
	session.mustWaitFor("Review and models", 10*time.Second, "options panel did not open")
	session.quit(1)
}

func TestOptionsProjectTabsAndNarrowPathsOnPTY(t *testing.T) {
	bin := buildKander(t)
	// Keep the complete path visible at the fixed wide-terminal test geometry.
	project, err := os.MkdirTemp("", "kp-")
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(project) })
	_, env := boardEnv(t)
	writeCompleteConfig(t, env)
	configPath := configPathFromEnv(t, env)
	overlay := filepath.Join(project, config.OverlayFilename)
	session := startPTYAt(t, project, bin, env)
	session.mustWaitFor("Task Board", 8*time.Second, "board did not render")
	session.send("o")
	session.mustWaitFor("Review and models", 10*time.Second, "options panel did not open")
	plain := session.text()
	testassert.False(t, !strings.Contains(plain, "Global") || !strings.Contains(plain, "Project"), "global install should show both tabs\npty:\n%s", plain)
	testassert.False(t, !strings.Contains(plain, "· Tab") || strings.Contains(plain, "Tab [ ]"), "options hint must show only the Tab key\npty:\n%s", plain)
	testassert.Contains(t, plain, project, "missing project path\npty:\n%s", plain)
	testassert.False(t, !strings.Contains(plain, configPath) && !strings.Contains(plain, filepath.Base(configPath)), "missing base config path\npty:\n%s", plain)
	testassert.False(t, strings.Contains(plain, overlay) || strings.Contains(plain, config.OverlayFilename), "global tab should hide overlay path\npty:\n%s", plain)
	session.send("\t")
	session.mustWaitFor("not created yet", 6*time.Second, "project tab did not show missing overlay placeholder")
	plain = session.text()
	testassert.False(t, strings.Contains(plain, overlay) || strings.Contains(plain, config.OverlayFilename), "missing overlay should not show a path\npty:\n%s", plain)
	session.send("\r")
	session.mustWaitForPlain("(inherited ", 15*time.Second, "project tab did not show inherited marker")
	before := session.size()
	session.resize(24, 48)
	if session.cmd.Process != nil {
		_ = session.cmd.Process.Signal(unix.SIGWINCH)
	}
	session.send("\x1b[B")
	session.mustWaitFrom(before, "not created yet", false, 4*time.Second, "narrow resize dropped overlay placeholder")
	session.quit(2)
	assertNotExist(t, overlay, "browsing and switching tabs created an overlay")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(configPath)), "isolated scope config missing")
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
			session.mustWaitFor("Task Board", 8*time.Second, "board did not render")
			out := session.text()
			for _, seq := range tc.want {
				testassert.Contains(t, out, seq, "missing %q\npty:\n%s", seq, out)
			}
			for _, seq := range tc.avoid {
				testassert.NotContains(t, out, seq, "solarized canvas leaked %q\npty:\n%s", seq, out)
			}
			session.quit(0)
		})
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	testassert.NoErr(t, err)
	for {
		if _, err := os.Stat(filepath.Join(wd, "go.mod")); err == nil {
			return wd
		}
		parent := filepath.Dir(wd)
		testassert.NotEq(t, parent, wd, "go.mod not found")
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
	testassert.NotEq(t, fakeBin, "", "PATH missing from the child environment")
	realGit, err := exec.LookPath("git")
	testassert.NoErr(t, err)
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
		testkit.WriteExecutable(t, fakeBin, name, content)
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
	session.mustWaitFor("Task Board", 8*time.Second, "board did not render")
	session.send("g")
	session.mustWaitFor("GitHub Issue", 10*time.Second, "issues overlay did not open")
	session.mustWaitForPlain("PTY issue title", 10*time.Second, "issue list did not load")
	session.send("\r")
	if !session.waitForPlain("PTY body marker", 10*time.Second) {
		logged, _ := os.ReadFile(logPath)
		t.Fatalf("issue detail did not load\ngh:\n%s\npty:\n%s", logged, session.text())
	}
	session.mustWaitForPlain("PTY comment body", 10*time.Second, "issue comments did not load")
	session.quit(1)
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
	session.mustWaitFor("Task Board", 8*time.Second, "board did not render")
	session.send("g")
	session.mustWaitFor("GitHub Issue", 10*time.Second, "issues overlay did not open")
	session.mustWaitForPlain("PTY issue title", 10*time.Second, "issue list did not load")
	session.send("s")
	session.mustWaitForPlain("Take over issue #42", 20*time.Second, "takeover dialog did not open")
	session.mustWaitForPlain("Agent:", 10*time.Second, "takeover dialog is missing the resolved settings")
	// Cancel the dialog, close the overlay and quit; a single Esc at a time keeps
	// the terminal from reading two rapid escapes as one Alt+Esc sequence.
	session.send("\x1b")
	time.Sleep(300 * time.Millisecond)
	session.mustWaitForPlain("GitHub Issues", 5*time.Second, "cancelling the dialog must return to the overlay")
	cards, err := os.ReadDir(filepath.Join(root, "backlog"))
	testassert.False(t, err != nil || len(cards) != 0, "cancelling the dialog touched the board: %v %v", cards, err)
	session.quit(1)
	cards, err = os.ReadDir(filepath.Join(root, "backlog"))
	testassert.False(t, err != nil || len(cards) != 0, "the takeover dialog created a backlog card: %v %v", cards, err)
	tasks, err := session.service.List(t.Context(), "backlog")
	testassert.False(t, err != nil || len(tasks.Tasks) != 0, "cancelled takeover changed the service board: %+v %v", tasks, err)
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
	session.mustWaitFor("Task Board", 8*time.Second, "board did not render")
	session.mustWaitFrom(session.size(), lightCanvas, false, 6*time.Second, "light canvas missing")
	session.setOSC11("\x1b]11;rgb:0000/0000/0000\x1b\\")
	session.mustWaitFrom(session.size(), darkCanvas, false, 6*time.Second, "dark canvas missing")
	session.setOSC11("\x1b]11;rgb:ffff/ffff/ffff\x1b\\")
	session.mustWaitFrom(session.size(), lightCanvas, false, 6*time.Second, "light canvas after the second flip missing")
	testassert.False(t, session.countOSC11() < 3, "auto theme must keep probing, saw %d queries", session.countOSC11())
	session.quit(0)
}

// A named theme never probes: the only query on the wire is the one Lip Gloss
// sends before Bubble Tea starts, and runtime answers change nothing.
func TestNamedThemeSkipsBackgroundProbeOnPTY(t *testing.T) {
	bin := buildKander(t)
	_, env := boardEnv(t)
	env = append(env, "COLORTERM=truecolor")
	writeCompleteConfigTheme(t, env, "dark")
	session := startPTYReply(t, bin, env, "\x1b]11;rgb:ffff/ffff/ffff\x1b\\")
	session.mustWaitFor("38;2;230;232;235;48;2;22;24;29", 8*time.Second, "dark canvas missing")
	queries := session.countOSC11()
	time.Sleep(2500 * time.Millisecond)
	testassert.Eq(t, session.countOSC11(), queries, "named theme must not probe at runtime")
	testassert.NotContains(t, session.text(), "48;2;250;250;250", "named theme followed the terminal background")
	session.quit(0)
}

// When the terminal stops answering, the board keeps the last valid theme and
// input keeps working; queries keep running so a later answer still applies.
func TestAutoThemeKeepsThemeWhenProbeUnansweredOnPTY(t *testing.T) {
	bin := buildKander(t)
	_, env := boardEnv(t)
	env = append(env, "COLORTERM=truecolor")
	writeCompleteConfigTheme(t, env, "auto")
	session := startPTYReply(t, bin, env, "\x1b]11;rgb:0000/0000/0000\x1b\\")
	session.mustWaitFor("38;2;230;232;235;48;2;22;24;29", 8*time.Second, "dark canvas missing")
	session.setOSC11("")
	session.send("?")
	session.mustWaitForPlain("quit", 5*time.Second, "help overlay did not open while queries timed out")
	session.send("\x1b")
	time.Sleep(1200 * time.Millisecond)
	testassert.NotContains(t, session.text(), "38;2;22;24;29;48;2;250;250;250", "unanswered probes must keep the last theme")
	session.setOSC11("\x1b]11;rgb:ffff/ffff/ffff\x1b\\")
	session.mustWaitFor("38;2;22;24;29;48;2;250;250;250", 5*time.Second, "a terminal answering again must reapply its background")
	session.quit(0)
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
	testassert.NoErr(t, err)
	info, err := connection.Register(t.Context(), "tui-fixture", "")
	testassert.NoErr(t, err)
	service := connection.Project(info.ID)
	path := configPathFromEnv(t, env)
	if _, err := os.Stat(path); err == nil {
		editJSONFile(t, path, func(raw map[string]any) {
			raw["server"] = map[string]string{"url": url}
			raw["project"] = map[string]string{"name": "tui-fixture"}
		})
		return service
	} else {
		testassert.True(t, os.IsNotExist(err), err)
	}
	if dir == "" {
		dir, err = os.Getwd()
		testassert.NoErr(t, err)
	}
	testkit.WriteConfig(t, filepath.Join(dir, config.OverlayFilename), map[string]any{
		"server":  map[string]string{"url": url},
		"project": map[string]string{"name": "tui-fixture"},
	})
	return service
}
