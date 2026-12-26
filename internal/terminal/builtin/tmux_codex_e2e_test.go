package builtin_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	_ "github.com/dualface/kander/v2/internal/notify"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/worker"
)

// realCodexEnv opts into TestTmuxDeliverTextSubmitsRealCodexTurn. The test
// spends model quota and needs a logged-in Codex, so CI never sets it.
const realCodexEnv = "KANDER_REAL_CODEX_E2E"

// TestTmuxDeliverTextSubmitsRealCodexTurn delivers a notify-style line to a
// real Codex TUI through the built-in tmux definition and requires the
// acknowledgement marker that only the agent can print. The delivered line
// names a file instead of carrying the marker, so an unsubmitted composer
// cannot satisfy the test.
//
// Optional settings: KANDER_REAL_CODEX_DIR is the working directory, which
// Codex must already trust (default: the module root); KANDER_REAL_CODEX_MODEL
// selects the model.
func TestTmuxDeliverTextSubmitsRealCodexTurn(t *testing.T) {
	conn, backend, pane, _ := startRealCodexPane(t)

	marker := "KANDER-E2E-ACK:" + randomHex(t, 16)
	message := filepath.Join(t.TempDir(), "message.md")
	testassert.NoErr(t, os.WriteFile(message, []byte("Acknowledge this notification: before anything else, output this line exactly:\n"+marker+"\n"), 0o600))
	line := "# kander-notify: read " + message + " and follow it; do not run any other command."
	testassert.NoErr(t, backend.DeliverText(context.Background(), conn, pane, line))
	waitPane(t, conn, backend, pane, 120*time.Second, func(text string) bool { return strings.Contains(text, marker) })
}

func startRealCodexPane(t *testing.T, initialPrompt ...string) (terminal.Conn, terminal.Backend, string, func(...string) string) {
	t.Helper()
	if os.Getenv(realCodexEnv) != "1" {
		t.Skipf("set %s=1 to run against a real Codex CLI and tmux", realCodexEnv)
	}
	for _, tool := range []string{"tmux", "codex"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not found: %v", tool, err)
		}
	}
	dir := os.Getenv("KANDER_REAL_CODEX_DIR")
	if dir == "" {
		root, err := filepath.Abs(filepath.Join("..", "..", ".."))
		testassert.NoErr(t, err)
		dir = root
	}
	codex := []string{"codex", "--sandbox", "read-only"}
	if model := os.Getenv("KANDER_REAL_CODEX_MODEL"); model != "" {
		codex = append(codex, "--model", model)
	}
	codex = append(codex, initialPrompt...)

	// A private tmux server keeps the test away from the user's sessions.
	socket := "kander-e2e-" + randomHex(t, 4)
	conn := terminal.Conn{Program: "tmux", Run: func(ctx context.Context, program string, args []string) (probe.Result, error) {
		return terminal.SpawnRunner(ctx, program, append([]string{"-L", socket}, args...))
	}}
	tmux := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		result, err := conn.Run(ctx, "tmux", args)
		testassert.False(t, err != nil || result.Code != 0, "tmux %q: err=%v code=%d stderr=%s", args, err, result.Code, result.Stderr)
		return result.Stdout
	}
	tmux(append([]string{"new-session", "-d", "-s", "e2e", "-x", "200", "-y", "50", "-c", dir}, codex...)...)
	t.Cleanup(func() { _, _ = conn.Run(context.Background(), "tmux", []string{"kill-server"}) })
	pane := strings.TrimSpace(tmux("display-message", "-p", "-t", "e2e", "#{pane_id}"))
	backend, err := builtin.DefinitionBackend(builtin.Tmux, builtin.Tmux, os.Getenv)
	testassert.NoErr(t, err)

	// Wait for the composer. A hooks review dialog is skipped once with Esc,
	// which continues without trusting any hook.
	skipped := false
	waitPane(t, conn, backend, pane, 90*time.Second, func(text string) bool {
		if !skipped && strings.Contains(text, "Continue without trusting") {
			tmux("send-keys", "-t", pane, "Escape")
			skipped = true
			return false
		}
		return strings.Contains(text, "? for shortcuts") || strings.Contains(text, "esc to interrupt")
	})

	return conn, backend, pane, tmux
}

func waitPane(t *testing.T, conn terminal.Conn, backend terminal.Backend, pane string, timeout time.Duration, done func(string) bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	text := ""
	for time.Now().Before(deadline) {
		var err error
		if text, err = backend.ReadOutput(context.Background(), conn, pane); err != nil {
			t.Fatal(err)
		}
		if done(text) {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("pane did not reach the expected state within %s:\n%s", timeout, text)
}

func randomHex(t *testing.T, size int) string {
	t.Helper()
	data := make([]byte, size)
	testassert.NoErr(t, testassert.ErrOf(rand.Read(data)))
	return hex.EncodeToString(data)
}

func TestTmuxWorkerSubmitsRealCodexRequests(t *testing.T) {
	t.Run("idle with 12 KiB of Chinese", func(t *testing.T) {
		_, _, pane, tmux := startRealCodexPane(t)
		window, ref := routeWorkerToTestPane(t, pane, tmux)
		deliverRealCodexRequest(t, window, ref, strings.Repeat("中", 4096), worker.Resolve)
	})
	t.Run("busy with another turn", func(t *testing.T) {
		// Start the unrelated turn from argv. It isn't itself a test of the
		// worker's typing, and must not depend on a previous turn settling.
		const initial = "Run sleep 25 in the shell now to simulate ongoing work. Then reply with BUSY-TURN-ENDED."
		conn, backend, pane, tmux := startRealCodexPane(t, initial)
		window, ref := routeWorkerToTestPane(t, pane, tmux)
		busy := func(text string) bool {
			return strings.Contains(text, "background terminal running") ||
				strings.Contains(text, "esc to interrupt")
		}
		waitPane(t, conn, backend, pane, 30*time.Second, busy)
		resolveWhileBusy := func(address worker.AgentAddress) (*worker.Target, error) {
			target, err := worker.Resolve(address)
			if err != nil {
				return nil, err
			}
			prompt := target.Prompt
			target.Prompt = func(line string) error {
				// The footer can disappear briefly between model and tool
				// events. Look for a live turn again immediately before typing.
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				ticker := time.NewTicker(100 * time.Millisecond)
				defer ticker.Stop()
				for {
					text, err := backend.ReadOutput(ctx, conn, pane)
					if err == nil && busy(text) {
						return prompt(line)
					}
					select {
					case <-ctx.Done():
						t.Error("Codex had no ongoing turn when the worker tried to type")
						return ctx.Err()
					case <-ticker.C:
					}
				}
			}
			return target, nil
		}
		deliverRealCodexRequest(t, window, ref, "This is the queued request from the test.", resolveWhileBusy)
	})
}

func routeWorkerToTestPane(t *testing.T, pane string, tmux func(...string) string) (window, ref string) {
	t.Helper()
	// The production resolver runs tmux itself. Route its commands to the
	// test socket rather than to the user's tmux server.
	t.Setenv("TMUX", strings.TrimSpace(tmux("display-message", "-p", "-t", pane, "#{socket_path},#{pid},0")))
	t.Setenv("TMUX_PANE", pane)
	ref = "request-test-" + randomHex(t, 4)
	tmux("set-option", "-p", "-t", pane, "@kander_session", ref)
	window = "tmux:" + strings.TrimSpace(tmux("display-message", "-p", "-t", pane, "#{session_id}:#{window_id}:#{pane_id}"))
	return window, ref
}

func deliverRealCodexRequest(t *testing.T, window, ref, message string, resolve func(worker.AgentAddress) (*worker.Target, error)) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: logger})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = svc.Close() })
	httpServer := httptest.NewServer(svc.Handler())
	t.Cleanup(httpServer.Close)
	ctx := t.Context()
	holder, err := client.New(httpServer.URL, "host-holder")
	testassert.NoErr(t, err)
	project, err := holder.Register(ctx, "codex-e2e", "")
	testassert.NoErr(t, err)
	board := holder.Project(project.ID)
	task, err := board.NewTask(ctx, "", api.NewTask{Type: "bug", Slug: "request-ack", Title: "Test pane acknowledgement", Language: "en"})
	testassert.NoErr(t, err)
	body := strings.ReplaceAll(task.Text, "<FILL_IN>", "Test criteria")
	body = strings.Replace(body, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	testassert.NoErr(t, testassert.ErrOf(board.PutDocument(ctx, "", task.TaskID, api.Document{Path: "spec.md", Text: body, ExpectedRevision: task.Revision}, nil)))
	testassert.NoErr(t, testassert.ErrOf(board.Move(ctx, "", task.TaskID, api.Move{State: "todo"}, nil)))
	const execution = "codex-e2e"
	session := "codex " + ref
	claim, err := board.Claim(ctx, "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop",
		ClientID: "host-holder", Owner: "codex", ExecutionID: execution,
		Start: &api.StartInput{Window: window, Session: session},
	})
	testassert.NoErr(t, err)
	home := t.TempDir()
	testassert.NoErr(t, remote.WriteCredential(home, remote.Credential{
		ServerURL: httpServer.URL, ClientID: "host-holder", ProjectID: project.ID, TaskID: task.TaskID, ExecutionID: execution,
		Generation: claim.Claim.Generation, Token: claim.Token, TTL: claim.TTL, RenewInterval: claim.RenewInterval,
		Window: window, Session: session,
	}))
	sender, err := client.New(httpServer.URL, "host-sender")
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(sender.Project(project.ID).CreateRequest(ctx, "", task.TaskID, api.NewCollabRequest{
		Kind: api.RequestNote, TargetGeneration: claim.Claim.Generation,
		Message: "This is only a test. After printing the acknowledgement, do not run any Kander commands.\n\n" + message,
	})))
	workerCtx, cancelWorker := context.WithCancel(ctx)
	workerDone := make(chan error, 1)
	go func() {
		workerDone <- worker.Serve(workerCtx, worker.Options{
			Home: home, Tick: 100 * time.Millisecond, Logger: slog.New(slog.NewTextHandler(t.Output(), nil)), Resolve: resolve,
			Observe: func(context.Context, remote.Credential) api.AgentObservation {
				return api.AgentObservation{Status: "unknown"}
			},
		})
	}()
	t.Cleanup(func() {
		cancelWorker()
		testassert.CheckNoErr(t, <-workerDone)
	})

	// The worker enforces the 120-second window from typing. Allow time
	// for the worker to start, resolve the target and write the receipt.
	readCtx, stop := context.WithTimeout(ctx, 135*time.Second)
	defer stop()
	var last string
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		requests, err := board.Requests(readCtx, task.TaskID)
		if err == nil && len(requests) == 1 {
			last = requests[0].Note
			if last == "submitted: the agent acknowledged the request file" {
				return
			}
			testassert.NotContains(t, last, "not acknowledged within 120s", "real Codex did not acknowledge the request: %s", last)
		}
		select {
		case <-readCtx.Done():
			t.Fatalf("real Codex request did not reach acknowledged: note=%q error=%v", last, err)
		case <-ticker.C:
		}
	}
}
