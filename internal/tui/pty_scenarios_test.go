//go:build linux

package tui

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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
				session.mustWaitForPlain("Copy this executable for global use?", 10*time.Second, "missing copy prompt")
				if choice == "accept" {
					session.send("y\n")
				} else {
					session.send("n\n")
				}
			}
			session.mustWaitFor("Task Board", 12*time.Second, "board did not open")
			dest := filepath.Join(home, ".local", "bin", "kander")
			if choice == "accept" {
				testassert.NoErr(t, testassert.ErrOf(os.Stat(dest)))
				testassert.Contains(t, session.text(), "not the first kander on PATH", "missing PATH warning")
			} else {
				assertNotExist(t, dest, "unexpected copied binary")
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
			assertNotExist(t, path, "install cancelled at %s wrote %s", stage, path)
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
	walkToConfirm := func(run *ptySession) {
		t.Helper()
		for _, prompt := range []string{
			"Language",
			"does not change the global configuration files",
			"Install a server on this host",
			"Server listen scope",
		} {
			run.mustWaitForPlain(prompt, 15*time.Second, "missing "+prompt)
			run.send("\r")
		}
		run.mustWaitForPlain("Confirm the installation", 15*time.Second, "missing Confirm the installation")
	}
	// Ctrl+C at the language step: nothing is written.
	cancel := startPTYAt(t, home, bin, childEnv, "--lang", "en", "install")
	cancel.mustWaitForPlain("Language", 15*time.Second, "missing Language")
	cancel.send("\x03")
	exited(cancel)
	cancel.mustWaitForPlain("Installation cancelled", 15*time.Second, "missing Installation cancelled")
	nothingWritten("the language step")
	// Cancel on the confirmation page: still nothing is written.
	declined := startPTYAt(t, home, bin, childEnv, "--lang", "en", "install")
	walkToConfirm(declined)
	declined.send("\x1b[B")
	declined.send("\r")
	declined.mustWaitForPlain("Installation cancelled", 15*time.Second, "missing Installation cancelled")
	exited(declined)
	nothingWritten("the confirmation page")
	// Confirming installs and prints the doctor report with the kander init example.
	run := startPTYAt(t, home, bin, childEnv, "--lang", "en", "install")
	walkToConfirm(run)
	run.send("\r")
	run.mustWaitForPlain("kander init", 15*time.Second, "missing kander init")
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
	session.mustWaitFor("o options | ? help", 8*time.Second, "status actions missing")
	// Dismiss the empty-board welcome before clicking the underlying status.
	session.send("\x1b")
	time.Sleep(300 * time.Millisecond)
	session.send("\x1b[<0;116;32M\x1b[<0;116;32m")
	session.mustWaitFor("Key bindings", 8*time.Second, "mouse did not open help")
	before := session.size()
	session.send(strings.Repeat("\x1b[<65;50;15M", 20))
	session.mustWaitFrom(before, "cards / document", true, 5*time.Second, "help wheel did not reveal final group")
	session.send("\x1b[<0;5;5M\x1b[<0;5;5m")
	time.Sleep(100 * time.Millisecond)
	session.send("\x1b[<0;104;32M\x1b[<0;104;32m")
	session.mustWaitFor("Review and models", 10*time.Second, "mouse did not close help and open options")
	session.quit(1)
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
	testkit.WriteConfig(t, filepath.Join(dir, issue.SourceFileName), data)
	spec := "# Completed\n\n- SIZE: small\n- LANGUAGE: en\n\n## SUMMARY\n\nResolved.\n"
	testkit.WriteConfig(t, filepath.Join(dir, "spec.md"), spec)
	env = append(env, "TMUX=/tmp/pty-tmux,1,0", "TMUX_PANE=%419")
	session := startPTY(t, bin, env)
	session.mustWaitFor("Task Board", 8*time.Second, "board did not render")
	session.send("g")
	session.mustWaitForPlain("PTY issue title", 10*time.Second, "issue list missing")
	session.mustWaitForPlain("reconcile result", 10*time.Second, "reconcile hint missing")
	session.send("s")
	session.mustWaitForPlain("Reconcile result of issue #42", 10*time.Second, "result dialog missing")
	session.mustWaitForPlain("Closing requires", 10*time.Second, "closing warning missing")
	session.mustWaitForPlain("separate explicit confirmation", 10*time.Second, "confirmation warning missing")
	session.quit(2)
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(dir, "spec.md")), spec, "result confirmation changed card")
	testassert.NotContains(t, session.text(), "panic:", "unexpected panic in PTY output")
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
	cfg := testkit.ReadJSON[config.Config](t, path)
	cfg.Server.URL = target
	cfg.Project.Name = "startup-question"
	testkit.WriteConfig(t, path, cfg)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = (servicectl.Controller{}).Stop(ctx, target)
	})
	// Global arguments keep the harness from binding its own already-running
	// service while still invoking the actual bare-command TUI entrance.
	session := startPTYAt(t, t.TempDir(), bin, env, "--lang", "en")
	session.mustWaitForPlain("[Y/n]", 10*time.Second, "no question")
	out := session.text()
	for _, part := range []string{target, filepath.Join(home, ".local", "share", "kander-server"), "server.log", "startup-question-"} {
		testassert.Contains(t, out, part, "missing storage path %s", part)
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
	session.mustWaitFor("Action menu", 8*time.Second, "board")
	session.send("m")
	session.mustWaitFor("Move task to trash", 8*time.Second, "menu")
	for range 3 {
		session.send("j")
		time.Sleep(50 * time.Millisecond)
	}
	session.send("\r")
	session.mustWaitFor("Reason", 8*time.Second, "form")
	session.send("\r")
	session.mustWaitFor("Required", 8*time.Second, "validation")
	session.send("User requested removal\r")
	session.mustWaitFor("Decision reference", 8*time.Second, "decision")
	session.send("Interactive task action\r")
	session.mustWaitFor("moved to trash", 8*time.Second, "completion")
	snapshot, err := session.service.Show(t.Context(), filepath.Base(path))
	testassert.False(t, err != nil || snapshot.State != "trash", "state=%s error=%v", snapshot.State, err)
	original, err := board.ReadSnapshot(root, filepath.Base(path))
	testassert.False(t, err != nil || original.Entry.State != "backlog", "REST action changed the retained migration source")
	session.quit(0)
}
