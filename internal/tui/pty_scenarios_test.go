//go:build linux

package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestStartupOptionalCopyOnPTY(t *testing.T) {
	bin := buildKander(t)
	for _, choice := range []string{"decline", "accept", "matched"} {
		t.Run(choice, func(t *testing.T) {
			_, env := boardEnv(t)
			writeCompleteConfig(t, env)
			var home string
			filtered := []string{}
			for _, item := range env {
				if value, ok := strings.CutPrefix(item, "HOME="); ok {
					home = value
				}
				if !strings.HasPrefix(item, "PATH=") && !strings.HasPrefix(item, "KANDER_SKIP_INSTALL=") {
					filtered = append(filtered, item)
				}
			}
			path := t.TempDir()
			if choice == "matched" {
				testassert.NoErr(t, os.Symlink(bin, filepath.Join(path, "kander")))
			}
			filtered = append(filtered, "PATH="+path)
			session := startPTYAt(t, t.TempDir(), bin, filtered)
			if choice != "matched" {
				if !session.waitForPlain("Copy this executable for global use?", 10*time.Second) {
					t.Fatalf("missing copy prompt: %s", session.text())
				}
				if choice == "accept" {
					session.send("y\n")
				} else {
					session.send("n\n")
				}
			}
			if !session.waitFor("Task Board", 12*time.Second) {
				t.Fatalf("board did not open: %s", session.text())
			}
			dest := filepath.Join(home, ".local", "bin", "kander")
			_, err := os.Stat(dest)
			if choice == "accept" {
				testassert.NoErr(t, err)
				if !strings.Contains(session.text(), "not the first kander on PATH") {
					t.Fatalf("missing PATH warning: %s", session.text())
				}
			} else if !os.IsNotExist(err) {
				t.Fatalf("unexpected copied binary: %v", err)
			}
			testassert.False(t, choice == "matched" && strings.Contains(session.text(), "Copy this executable"), "prompted for matching symlink")
		})
	}
}

// TestInstallWizardConfirmsBeforeWritingAndWritesNoAgentFiles drives kander install: the notice
// comes first, cancelling at the language step or on the confirmation page writes nothing, and
// confirming installs without showing an agent file plan or writing into ~/.claude/.
func TestInstallWizardConfirmsBeforeWritingAndWritesNoAgentFiles(t *testing.T) {
	bin := buildKander(t)
	home, env := isolatedHome(t)
	for _, dir := range []string{".agents", ".local"} {
		testassert.NoErr(t, os.RemoveAll(filepath.Join(home, dir)))
	}
	testassert.NoErr(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o755))
	var childEnv []string
	for _, item := range childEnvWithoutKander(t, env) {
		if !strings.HasPrefix(item, "KANDER_CONFIG=") {
			childEnv = append(childEnv, item)
		}
	}
	nothingWritten := func(stage string) {
		t.Helper()
		for _, path := range []string{
			filepath.Join(home, ".agents"),
			filepath.Join(home, ".config", "kander"),
			filepath.Join(home, ".local"),
			filepath.Join(home, ".claude", "CLAUDE.md"),
		} {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("install cancelled at %s wrote %s: %v", stage, path, err)
			}
		}
	}
	step := func(run *ptySession, text string) {
		t.Helper()
		if !run.waitForPlain(text, 15*time.Second) {
			t.Fatalf("missing %q: %s", text, run.text())
		}
	}
	// Each run must have exited before the next one starts and before the test ends: the
	// doctor report streams, so its last line shows while install still writes into the
	// temporary home, and a process killed by the cleanup can still be writing when
	// t.TempDir removes the home.
	exited := func(run *ptySession) {
		t.Helper()
		select {
		case <-run.done:
		case <-time.After(10 * time.Second):
			t.Fatalf("install did not exit: %s", run.text())
		}
	}
	// Ctrl+C at the language step: nothing is written.
	cancel := startPTYAt(t, home, bin, childEnv, "--lang", "en", "install")
	step(cancel, "Language")
	cancel.send("\x03")
	exited(cancel)
	step(cancel, "Installation cancelled")
	nothingWritten("the language step")
	// Cancel on the confirmation page: still nothing is written.
	declined := startPTYAt(t, home, bin, childEnv, "--lang", "en", "install")
	step(declined, "Language")
	declined.send("\r")
	step(declined, "does not change the global configuration files")
	declined.send("\r")
	step(declined, "Install a server on this host")
	declined.send("\r")
	step(declined, "Server listen scope")
	declined.send("\r")
	step(declined, "Confirm the installation")
	declined.send("\x1b[B")
	declined.send("\r")
	step(declined, "Installation cancelled")
	exited(declined)
	nothingWritten("the confirmation page")
	// Confirming installs and prints the doctor report with the kander init example.
	run := startPTYAt(t, home, bin, childEnv, "--lang", "en", "install")
	step(run, "Language")
	run.send("\r")
	step(run, "does not change the global configuration files")
	run.send("\r")
	step(run, "Install a server on this host")
	run.send("\r")
	step(run, "Server listen scope")
	run.send("\r")
	step(run, "Confirm the installation")
	run.send("\r")
	step(run, "kander init")
	exited(run)
	out := run.text()
	for _, forbidden := range []string{"Kander will write these agent files", "kander-leader/SKILL.md", "Choose the agents"} {
		testassert.NotContains(t, out, forbidden, "wizard showed retired agent-file prompt %q: %s", forbidden, out)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(home, ".agents", "kander", "leader", "leader.md"))), "leader.md not extracted")
	entries, err := os.ReadDir(filepath.Join(home, ".claude"))
	testassert.NoErr(t, err)
	testassert.Eq(t, len(entries), 0, "install wrote into ~/.claude/: %v", entries)
}

func TestStatusMouseOnPTY(t *testing.T) {
	bin := buildKander(t)
	_, env := boardEnv(t)
	writeCompleteConfig(t, env)
	session := startPTY(t, bin, env)
	testassert.True(t, session.waitFor("o options | ? help", 8*time.Second), "status actions missing")
	// Dismiss the empty-board welcome before clicking the underlying status.
	session.send("\x1b")
	time.Sleep(300 * time.Millisecond)
	session.send("\x1b[<0;116;32M\x1b[<0;116;32m")
	if !session.waitFor("Key bindings", 8*time.Second) {
		t.Fatalf("mouse did not open help: %s", ansi.Strip(session.text()))
	}
	before := session.size()
	session.send(strings.Repeat("\x1b[<65;50;15M", 20))
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(ansi.Strip(session.textFrom(before)), "cards / document") {
		time.Sleep(50 * time.Millisecond)
	}
	testassert.Contains(t, ansi.Strip(session.textFrom(before)), "cards / document", "help wheel did not reveal final group")
	session.send("\x1b[<0;5;5M\x1b[<0;5;5m")
	time.Sleep(100 * time.Millisecond)
	session.send("\x1b[<0;104;32M\x1b[<0;104;32m")
	testassert.True(t, session.waitFor("Review and models", 10*time.Second), "mouse did not close help and open options")
	session.send("\x1b")
	time.Sleep(300 * time.Millisecond)
	session.send("q")
	testassert.NoErr(t, session.waitExit(8*time.Second))
}

func TestIssueResultDialogOnPTY(t *testing.T) {
	bin := buildKander(t)
	root, env := boardEnv(t)
	writeCompleteConfig(t, env)
	writeFakeIssueCommands(t, env)
	repository := issue.Repository{Host: "github.com", Owner: "dualface", Name: "kander", URL: "https://github.com/dualface/kander"}
	at := time.Date(2026, 9, 14, 1, 0, 0, 0, time.UTC)
	record, err := issue.BuildImportSnapshot(issue.IssueSnapshot{Repository: repository, Number: 42, Title: "Completed", State: "open", CreatedAt: at, UpdatedAt: at, FetchedAt: at})
	testassert.NoErr(t, err)
	data, err := issue.MarshalImportSnapshot(record)
	testassert.NoErr(t, err)
	dir := filepath.Join(root, "done", "20260914-result-task")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(dir, "source"), 0700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, issue.SourceFileName), data, 0600))
	spec := "# Completed\n\n- SIZE: small\n- LANGUAGE: en\n\n## SUMMARY\n\nResolved.\n"
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "spec.md"), []byte(spec), 0600))
	env = append(env, "TMUX=/tmp/pty-tmux,1,0", "TMUX_PANE=%419")
	session := startPTY(t, bin, env)
	if !session.waitFor("Task Board", 8*time.Second) {
		t.Fatal(session.text())
	}
	session.send("g")
	if !session.waitForPlain("PTY issue title", 10*time.Second) {
		t.Fatal(session.text())
	}
	if !session.waitForPlain("reconcile result", 10*time.Second) {
		t.Fatal(session.text())
	}
	session.send("s")
	if !session.waitForPlain("Reconcile result of issue #42", 10*time.Second) {
		t.Fatal(session.text())
	}
	if !session.waitForPlain("Closing requires", 10*time.Second) || !session.waitForPlain("separate explicit confirmation", 10*time.Second) {
		t.Fatal(session.text())
	}
	session.send("\x1b")
	time.Sleep(300 * time.Millisecond)
	session.send("\x1b")
	time.Sleep(300 * time.Millisecond)
	session.send("q")
	testassert.NoErr(t, session.waitExit(8*time.Second))
	after, _ := os.ReadFile(filepath.Join(dir, "spec.md"))
	testassert.Eq(t, string(after), spec, "result confirmation changed card")
	if strings.Contains(session.text(), "panic:") {
		t.Fatal(session.text())
	}
}

func TestLocalServerQuestionPrecedesTUIAndOutlives15Seconds(t *testing.T) {
	bin := buildKander(t)
	home, env := isolatedHome(t)
	writeCompleteConfig(t, env)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	target := "http://" + listener.Addr().String()
	listener.Close()
	path := configPathFromEnv(t, env)
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	var cfg config.Config
	testassert.NoErr(t, json.Unmarshal(data, &cfg))
	cfg.Server.URL = target
	cfg.Project.Name = "startup-question"
	data, err = json.Marshal(cfg)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, data, 0600))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = (servicectl.Controller{}).Stop(ctx, target)
	})
	// Global arguments keep the harness from binding its own already-running
	// service while still invoking the actual bare-command TUI entrance.
	session := startPTYAt(t, t.TempDir(), bin, env, "--lang", "en")
	if !session.waitForPlain("[Y/n]", 10*time.Second) {
		t.Fatalf("no question: %s", session.text())
	}
	for _, part := range []string{target, filepath.Join(home, ".local", "share", "kander-server"), "server.log", "startup-question-"} {
		if !bytes.Contains([]byte(session.text()), []byte(part)) {
			t.Fatalf("missing storage path %s: %s", part, session.text())
		}
	}
	session.mu.Lock()
	altStarted := bytes.Contains(session.out, []byte("\x1b[?1049h"))
	session.mu.Unlock()
	testassert.False(t, altStarted, "TUI opened before the startup question")
	time.Sleep(16 * time.Second)
	session.send("\n")
	if !session.waitForPlain("No tasks", 15*time.Second) && !session.waitForPlain("Welcome", time.Second) {
		t.Fatalf("TUI did not open after delayed answer: %s", session.text())
	}
	session.send("q")
	time.Sleep(100 * time.Millisecond)
	session.send("q")
	testassert.NoErr(t, session.waitExit(5*time.Second))
}

func TestTaskActionsLifecycleOnPTY(t *testing.T) {
	bin := buildKander(t)
	root, env := boardEnv(t)
	writeCompleteConfig(t, env)
	path, err := board.NewTask(root, "feature", "action-menu", "Action menu", "en", false)
	testassert.NoErr(t, err)
	session := startPTY(t, bin, env)
	if !session.waitFor("Action menu", 8*time.Second) {
		t.Fatalf("board: %s", session.text())
	}
	session.send("m")
	if !session.waitFor("Move task to trash", 8*time.Second) {
		t.Fatalf("menu: %s", session.text())
	}
	for i := 0; i < 3; i++ {
		session.send("j")
		time.Sleep(50 * time.Millisecond)
	}
	session.send("\r")
	if !session.waitFor("Reason", 8*time.Second) {
		t.Fatalf("form: %s", session.text())
	}
	session.send("\r")
	if !session.waitFor("Required", 8*time.Second) {
		t.Fatalf("validation: %s", session.text())
	}
	session.send("User requested removal\r")
	if !session.waitFor("Decision reference", 8*time.Second) {
		t.Fatalf("decision: %s", session.text())
	}
	session.send("Interactive task action\r")
	if !session.waitFor("moved to trash", 8*time.Second) {
		t.Fatalf("completion: %s", session.text())
	}
	snapshot, err := session.service.Show(t.Context(), filepath.Base(path))
	testassert.False(t, err != nil || snapshot.State != "trash", "state=%s error=%v", snapshot.State, err)
	original, err := board.ReadSnapshot(root, filepath.Base(path))
	testassert.False(t, err != nil || original.Entry.State != "backlog", "REST action changed the retained migration source")
	session.send("q")
	testassert.NoErr(t, session.waitExit(8*time.Second))
}
