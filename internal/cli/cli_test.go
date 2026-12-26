package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/version"
)

func resetLang(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvLang, "cn")
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "")
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	isolateCLIConfig(t)
}

func isolateCLIConfig(t *testing.T) {
	t.Helper()
	if os.Getenv(config.EnvConfig) == "" {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	}
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
}

func captureRun(t *testing.T, args []string) (int, string, string) {
	t.Helper()
	isolateCLIConfig(t)
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdoutW, stderrW

	var (
		out, errb       []byte
		outErr, errbErr error
		wg              sync.WaitGroup
	)
	wg.Go(func() {
		out, outErr = io.ReadAll(stdoutR)
	})
	wg.Go(func() {
		errb, errbErr = io.ReadAll(stderrR)
	})

	var code int
	func() {
		defer func() {
			os.Stdout, os.Stderr = oldOut, oldErr
			_ = stdoutW.Close()
			_ = stderrW.Close()
			wg.Wait()
			_ = stdoutR.Close()
			_ = stderrR.Close()
		}()
		code = Run(args)
	}()

	if outErr != nil {
		t.Fatal(outErr)
	}
	if errbErr != nil {
		t.Fatal(errbErr)
	}
	return code, string(out), string(errb)
}

func TestHelpListsAllCommandsAndLang(t *testing.T) {
	resetLang(t)
	code, out, err := captureRun(t, []string{"kander", "--help"})
	if code != 0 {
		t.Fatalf("code=%d err=%s", code, err)
	}
	required := []string{
		"doctor", "config", "init",
		"version",
		"install",
		"issue",
		"show", "new", "move", "pick", "request",
		"--lang {cn,tw,en,ja,ko}",
	}
	for _, item := range required {
		if !strings.Contains(out, item) {
			t.Fatalf("help missing %q\n%s", item, out)
		}
	}
	if strings.Contains(out, "worker") {
		t.Fatalf("help lists the internal worker command\n%s", out)
	}
	if strings.Contains(out, "kander service run") {
		t.Fatalf("help lists the internal service run command\n%s", out)
	}
	code, svcHelp, svcErr := captureRun(t, []string{"kander", "service", "--help"})
	if code != 0 || !onlyFallbackHint(svcErr) {
		t.Fatalf("service --help code=%d err=%q", code, svcErr)
	}
	if strings.Contains(svcHelp, "kander service run") {
		t.Fatalf("service help lists internal service run command\n%s", svcHelp)
	}
}

func TestHelpIgnoresLang(t *testing.T) {
	resetLang(t)
	var outputs []string
	for _, language := range config.Languages {
		code, out, err := captureRun(t, []string{"kander", "--lang", language, "--help"})
		if code != 0 || err != "" || !strings.HasPrefix(out, "Kander: a kanban board for coding agents.\n") {
			t.Fatalf("--lang %s: code=%d stdout=%q stderr=%q", language, code, out, err)
		}
		outputs = append(outputs, out)
	}
	for i := 1; i < len(outputs); i++ {
		if outputs[i] != outputs[0] {
			t.Fatal("the top-level help differs between languages")
		}
	}
}

func TestVersionCommand(t *testing.T) {
	resetLang(t)
	old := version.Version
	t.Cleanup(func() {
		version.Version = old
	})
	version.Version = "0.5.0"
	code, out, err := captureRun(t, []string{"kander", "version"})
	if code != 0 || out != "kander 0.5.0\n" || err != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, err)
	}
	code, out, err = captureRun(t, []string{"kander", "version", "--help"})
	if code != 0 || !strings.Contains(out, "kander version") || !onlyFallbackHint(err) {
		t.Fatalf("help code=%d stdout=%q stderr=%q", code, out, err)
	}
	code, _, err = captureRun(t, []string{"kander", "version", "extra"})
	if code != 2 || !strings.Contains(err, "kander version") {
		t.Fatalf("code=%d stderr=%q", code, err)
	}
}

func TestInvalidLang(t *testing.T) {
	resetLang(t)
	code, _, err := captureRun(t, []string{"kander", "--lang", "fr"})
	if code != 2 {
		t.Fatalf("code=%d", code)
	}
	if !strings.Contains(err, "--lang 只接受以下值：cn, tw, en, ja, ko") && !strings.Contains(err, "--lang must be one of: cn, tw, en, ja, ko") {
		t.Fatalf("stderr=%q", err)
	}
}

func TestUnknownCommand(t *testing.T) {
	resetLang(t)
	for _, name := range []string{"nope", "rules", "tui", "welcome"} {
		code, _, err := captureRun(t, []string{"kander", name})
		if code != 2 {
			t.Fatalf("%s code=%d", name, code)
		}
		if !strings.Contains(err, "未知命令 "+name) {
			t.Fatalf("%s stderr=%q", name, err)
		}
	}
}

func TestInstallRejectsNonInteractiveFlags(t *testing.T) {
	resetLang(t)
	for _, arg := range []string{"--yes", "--scope", "--project"} {
		code, _, err := captureRun(t, []string{"kander", "install", arg})
		if code != 2 {
			t.Fatalf("%s code=%d stderr=%q", arg, code, err)
		}
		if !strings.Contains(err, arg) {
			t.Fatalf("%s stderr=%q", arg, err)
		}
	}
	code, out, err := captureRun(t, []string{"kander", "install", "--help"})
	if code != 0 || !strings.Contains(out, "kander install") || !onlyFallbackHint(err) {
		t.Fatalf("help code=%d out=%q err=%q", code, out, err)
	}
}

func TestDefaultRunner(t *testing.T) {
	resetLang(t)
	old := DefaultRunner
	t.Cleanup(func() { DefaultRunner = old })
	called := false
	DefaultRunner = func() int {
		called = true
		return 7
	}
	if code := Run([]string{"kander"}); code != 7 || !called {
		t.Fatalf("code=%d called=%v", code, called)
	}
}

func TestUninstallCommandRegistered(t *testing.T) {
	resetLang(t)
	code, out, diagnostic := captureRun(t, []string{"kander", "--lang", "en", "uninstall", "--help"})
	if code != 0 || !onlyFallbackHint(diagnostic) || !strings.Contains(out, "kander uninstall [--yes]") || !strings.Contains(out, "snippets/commands/uninstall.md") {
		t.Fatalf("code=%d out=%q err=%q", code, out, diagnostic)
	}
	code, out, _ = captureRun(t, []string{"kander", "--lang", "en", "help"})
	if code != 0 || !strings.Contains(out, "  uninstall ") {
		t.Fatalf("help does not list uninstall: code=%d out=%q", code, out)
	}
}

func TestTerminalCommandRegistered(t *testing.T) {
	resetLang(t)
	for _, language := range config.Languages {
		code, out, diagnostic := captureRun(t, []string{"kander", "--lang", language, "terminal", "--help"})
		if code != 0 || !onlyFallbackHint(diagnostic) || !strings.Contains(out, "kander terminal list") || !strings.Contains(out, "--skip-focus") || !strings.Contains(out, "snippets/commands/terminal.md") {
			t.Fatalf("language=%s code=%d out=%q err=%q", language, code, out, diagnostic)
		}
	}
}

func TestCaptureRunLargeOutput(t *testing.T) {
	resetLang(t)
	old := DefaultRunner
	t.Cleanup(func() { DefaultRunner = old })
	wantOut := strings.Repeat("o", 64*1024+137)
	wantErr := strings.Repeat("e", 64*1024+251)
	DefaultRunner = func() int {
		_, _ = os.Stdout.WriteString(wantOut)
		_, _ = os.Stderr.WriteString(wantErr)
		return 0
	}
	code, out, errb := captureRun(t, []string{"kander"})
	if code != 0 {
		t.Fatalf("code=%d, want 0", code)
	}
	if out != wantOut {
		t.Fatalf("stdout len=%d, want %d", len(out), len(wantOut))
	}
	if errb != wantErr {
		t.Fatalf("stderr len=%d, want %d", len(errb), len(wantErr))
	}
}

func onlyFallbackHint(stderr string) bool {
	return stderr == "" || strings.Contains(stderr, "kander doctor")
}
