package builtin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testtemp"
)

// recorder is a fake tmux: it records every argv and answers by a reply
// function, so a test pins the exact command lines the definition produces.
type recorder struct {
	calls [][]string
	// unset holds the unset_env argument of each RunEnv call only; plain Run
	// and RunInput calls add no entry, so it does not align with calls.
	unset [][]string
	reply func(args []string) probe.Result
}

func (r *recorder) conn() terminal.Conn {
	run := func(_ context.Context, program string, args []string) (probe.Result, error) {
		r.calls = append(r.calls, append([]string{}, args...))
		if r.reply == nil {
			return probe.Result{}, nil
		}
		return r.reply(args), nil
	}
	return terminal.Conn{Program: "tmux", Run: run, RunInput: func(ctx context.Context, program string, args []string, input string) (probe.Result, error) {
		return run(ctx, program, args)
	}, RunEnv: func(ctx context.Context, program string, args, unset []string) (probe.Result, error) {
		res, err := run(ctx, program, args)
		r.unset = append(r.unset, unset)
		return res, err
	}}
}

func envOf(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func assertCalls(t *testing.T, got, want [][]string) {
	t.Helper()
	testassert.DeepEq(t, got, want, "argv mismatch\n got=%q\nwant=%q", got, want)
}

// The argv below is copied from the Go tmux backend this definition replaced
// (internal/terminal/tmux at 39247fa); TAB and #{...} must match byte for byte.
func TestTmuxDefinitionArgvMatchesGoBackend(t *testing.T) {
	resetLang(t)
	ctx := context.Background()
	address := terminal.Address{Session: "$1", Container: "@1", Pane: "%1"}
	backend := tmuxBackend(t, Tmux, envOf(map[string]string{"TMUX": "/tmp/tmux,1,0"}))
	cases := []struct {
		name  string
		reply func(args []string) probe.Result
		run   func(terminal.Conn) error
		want  [][]string
	}{
		{
			name:  "create_container",
			reply: func([]string) probe.Result { return probe.Result{Stdout: "@9\t%9\n"} },
			run: func(conn terminal.Conn) error {
				_, err := backend.CreateContainer(conn, terminal.Target{Session: "$42"}, "/work dir", "task label")
				return err
			},
			want: [][]string{{"new-window", "-d", "-P", "-F", "#{window_id}\t#{pane_id}", "-t", "$42:", "-c", "/work dir", "-n", "task label"}},
		},
		{
			name: "run_command posix",
			run: func(conn terminal.Conn) error {
				return backend.RunCommand(conn, "%9", "'/work dir'", "codex 'a b'", true)
			},
			want: [][]string{{"respawn-pane", "-k", "-t", "%9", "-c", "/", "cd -- '/work dir' && exec codex 'a b'"}},
		},
		{
			name: "run_command without exec",
			run:  func(conn terminal.Conn) error { return backend.RunCommand(conn, "%9", "", "codex", false) },
			want: [][]string{{"respawn-pane", "-k", "-t", "%9", "codex"}},
		},
		{
			name:  "pane_directory",
			reply: func([]string) probe.Result { return probe.Result{Stdout: "/work dir \n"} },
			run: func(conn terminal.Conn) error {
				got, err := backend.(terminal.PaneDirectoryReader).PaneDirectory(context.Background(), conn, "%9")
				if err == nil && got != "/work dir " {
					return fmt.Errorf("directory %q", got)
				}
				return err
			},
			// The fork of a respawned pane still reports the tmux server's own
			// directory, so the format hides it.
			want: [][]string{{"display-message", "-p", "-t", "%9", "#{?#{==:#{pane_current_command},tmux},,#{pane_current_path}}"}},
		},
		{
			name: "set_session_marker",
			run:  func(conn terminal.Conn) error { return backend.SetSessionMarker(conn, "%9", "session-1") },
			want: [][]string{{"set-option", "-p", "-t", "%9", "@kander_session", "session-1"}},
		},
		{
			// An empty value cannot be an argv element of a definition; the
			// marker is unset instead, which every reader treats as empty.
			name: "set_session_marker without a reference",
			run:  func(conn terminal.Conn) error { return backend.SetSessionMarker(conn, "%9", "") },
			want: [][]string{{"set-option", "-p", "-u", "-t", "%9", "@kander_session"}},
		},
		{
			name: "pane_facts",
			reply: func(args []string) probe.Result {
				if args[0] == "display-message" {
					return probe.Result{Stdout: "codex\t0\t0\n"}
				}
				return probe.Result{Code: 1, Stderr: "invalid option: " + args[len(args)-1]}
			},
			run: func(conn terminal.Conn) error { _, err := backend.PaneFacts(ctx, conn, "%9"); return err },
			want: [][]string{
				{"display-message", "-p", "-t", "%9", "#{pane_current_command}\t#{pane_in_mode}\t#{pane_dead}"},
				{"show-options", "-p", "-v", "-t", "%9", "@kander_session"},
				{"show-options", "-p", "-v", "-t", "%9", "@onevoke_session"},
			},
		},
		{
			name: "read_output",
			run:  func(conn terminal.Conn) error { _, err := backend.ReadOutput(ctx, conn, "%9"); return err },
			want: [][]string{{"capture-pane", "-p", "-t", "%9"}},
		},
		{
			name: "deliver_text",
			run: func(conn terminal.Conn) error {
				return backend.DeliverText(ctx, conn, "%9", "# kander-notify: /tmp/x {marker}")
			},
			want: [][]string{{"send-keys", "-t", "%9", "-l", "# kander-notify: /tmp/x {marker}"}, {"send-keys", "-t", "%9", "Enter"}},
		},
		{
			name:  "topology",
			reply: func([]string) probe.Result { return probe.Result{Stdout: "$1\tname\t@1\t1\n"} },
			run:   func(conn terminal.Conn) error { _, err := backend.Topology(ctx, conn, address); return err },
			want:  [][]string{{"display-message", "-p", "-t", "%1", "#{session_id}\t#{session_name}\t#{window_id}\t#{window_panes}"}},
		},
		{
			name:  "container_exists",
			reply: func([]string) probe.Result { return probe.Result{Stdout: "@1\n"} },
			run:   func(conn terminal.Conn) error { _, err := backend.ContainerExists(ctx, conn, address); return err },
			want:  [][]string{{"display-message", "-p", "-t", "@1", "#{window_id}"}},
		},
		{
			name:  "reverse_lookup",
			reply: func([]string) probe.Result { return probe.Result{Stdout: "%1\t$1\tname\t@1\tcodex\t0\tref\t\n"} },
			run: func(conn terminal.Conn) error {
				_, err := backend.ReverseLookup(ctx, conn, terminal.Identity{Reference: "ref", ProcessName: func() (string, error) { return "codex", nil }})
				return err
			},
			want: [][]string{{"list-panes", "-a", "-F", "#{pane_id}\t#{session_id}\t#{session_name}\t#{window_id}\t#{pane_current_command}\t#{pane_dead}\t#{@kander_session}\t#{@onevoke_session}"}},
		},
		{
			name: "focus",
			reply: func(args []string) probe.Result {
				if args[0] == "display-message" {
					return probe.Result{Stdout: "codex\t0\t0\n"}
				}
				return probe.Result{Stdout: "session\n"}
			},
			run: func(conn terminal.Conn) error {
				if result := backend.Focus(ctx, conn, address); !result.Success {
					return errors.New(result.ID)
				}
				return nil
			},
			want: [][]string{
				{"display-message", "-p", "-t", "%1", "#{pane_current_command}\t#{pane_in_mode}\t#{pane_dead}"},
				{"show-options", "-p", "-v", "-t", "%1", "@kander_session"},
				{"select-window", "-t", "$1:@1"},
				{"select-pane", "-t", "%1"},
				{"switch-client", "-t", "$1"},
			},
		},
		{
			name: "close_container",
			run:  func(conn terminal.Conn) error { return backend.CloseContainer(ctx, conn, address) },
			want: [][]string{{"kill-window", "-t", "@1"}},
		},
		{
			name: "close_container without window",
			run:  func(conn terminal.Conn) error { return backend.CloseContainer(ctx, conn, terminal.Address{}) },
			want: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recorder{reply: tc.reply}
			testassert.NoErr(t, tc.run(rec.conn()))
			assertCalls(t, rec.calls, tc.want)
		})
	}
	testassert.DeepEq(t, backend.VersionArgs(), []string{"-V"}, "version args")
}

// Codex drops an Enter that arrives right after typed text, so tmux waits
// before submitting.
func TestTmuxDefinitionDeliverTextWaitsBeforeEnter(t *testing.T) {
	resetLang(t)
	backend := tmuxBackend(t, Tmux, envOf(map[string]string{"TMUX": "/tmp/tmux,1,0"}))
	var times []time.Time
	rec := &recorder{reply: func([]string) probe.Result {
		times = append(times, time.Now())
		return probe.Result{}
	}}
	testassert.NoErr(t, backend.DeliverText(context.Background(), rec.conn(), "%9", "hello"))
	assertCalls(t, rec.calls, [][]string{{"send-keys", "-t", "%9", "-l", "hello"}, {"send-keys", "-t", "%9", "Enter"}})
	if gap := times[1].Sub(times[0]); gap < 500*time.Millisecond {
		t.Fatalf("Enter sent %s after the text, want at least 500ms", gap)
	}
}

func TestMain(m *testing.M) {
	terminaltest.Main()
	terminaltest.ClearEnv()
	os.Exit(testtemp.Run(m))
}

func prepareRequest(fake *terminaltest.Fake, project string, env map[string]string) terminal.PrepareRequest {
	return terminal.PrepareRequest{
		Project:  project,
		LookPath: func(string) (string, error) { return fake.Program, nil },
		Getenv:   envOf(env),
	}
}

func TestTmuxDefinitionPrepareReadsCurrentSession(t *testing.T) {
	resetLang(t)
	backend := tmuxBackend(t, Tmux, envOf(nil))
	inside := map[string]string{"TMUX": "/tmp/tmux,1,0", "TMUX_PANE": "%7"}
	fake := terminaltest.New(t, terminaltest.Reply{Args: []string{"display-message"}, Stdout: "$42\n"})
	target, err := backend.Prepare(prepareRequest(fake, "/p", inside))
	testassert.False(t, err != nil || target.Session != "$42" || target.Program != fake.Program, "target=%+v err=%v", target, err)
	assertCalls(t, fake.Calls(t), [][]string{{"display-message", "-p", "-t", "%7", "#{session_id}"}})

	fake.SetReplies(t, terminaltest.Reply{Args: []string{"display-message"}, Stdout: "not-a-session\n"})
	if _, err := backend.Prepare(prepareRequest(fake, "/p", inside)); err == nil || err.Error() != config.Text("launch.failed_to_read_tmux_session", config.Text("launch.cannot_determine_the_current_session")) {
		t.Fatalf("err=%v", err)
	}
	fake.SetReplies(t, terminaltest.Reply{Args: []string{"display-message"}, Code: 1, Stderr: "no server running\n"})
	if _, err := backend.Prepare(prepareRequest(fake, "/p", inside)); err == nil || err.Error() != config.Text("launch.failed_to_read_tmux_session", "no server running") {
		t.Fatalf("err=%v", err)
	}
	if _, err := backend.Prepare(prepareRequest(fake, "/p", map[string]string{"TMUX": "/tmp/tmux,1,0"})); err == nil || err.Error() != config.Text("launch.not_currently_in_a_tmux_session_run", TmuxSessionHint) {
		t.Fatalf("err=%v", err)
	}
	missing := prepareRequest(fake, "/p", inside)
	missing.LookPath = func(string) (string, error) { return "", errors.New("missing") }
	if _, err := backend.Prepare(missing); err == nil || err.Error() != config.Text("launch.tmux_is_not_in_path_run_kander_welcome_to") {
		t.Fatalf("err=%v", err)
	}
}

// Session reuse follows the owner marker: a session of another project moves
// to the next numbered candidate, the project's own session is reused without
// creating a session, and the primary marker hides the legacy one.
func TestTmuxDefinitionProjectSessionCandidates(t *testing.T) {
	resetLang(t)
	project := "/work/demo"
	base := "kb-" + terminal.ProjectKey(project)
	backend := tmuxBackend(t, TmuxSession, envOf(nil))
	fake := terminaltest.New(t,
		terminaltest.Reply{Args: []string{"has-session", "-t", "=" + base}},
		terminaltest.Reply{Args: []string{"has-session", "-t", "=" + base + "-2"}},
		terminaltest.Reply{Args: []string{"has-session"}, Code: 1},
		terminaltest.Reply{Args: []string{"show-options", "-v", "-t", base, "@kander_project"}, Stdout: "/elsewhere\n"},
		terminaltest.Reply{Args: []string{"show-options", "-v", "-t", base + "-2", "@kander_project"}, Stdout: project + "\n"},
	)
	target, err := backend.Prepare(prepareRequest(fake, project, nil))
	testassert.False(t, err != nil || target.Session != base+"-2" || !target.SessionExists, "target=%+v err=%v", target, err)
	assertCalls(t, fake.Calls(t), [][]string{
		{"has-session", "-t", "=" + base},
		{"show-options", "-v", "-t", base, "@kander_project"},
		{"has-session", "-t", "=" + base + "-2"},
		{"show-options", "-v", "-t", base + "-2", "@kander_project"},
	})

	rec := &recorder{reply: func(args []string) probe.Result {
		if args[0] == "new-window" {
			return probe.Result{Stdout: "@3\t%3\n"}
		}
		t.Fatalf("unexpected command while reusing a session: %q", args)
		return probe.Result{}
	}}
	address, err := backend.CreateContainer(rec.conn(), target, project, "label")
	testassert.False(t, err != nil || address != (terminal.Address{Session: base + "-2", Container: "@3", Pane: "%3"}), "address=%+v err=%v", address, err)

	fake.SetReplies(t,
		terminaltest.Reply{Args: []string{"has-session"}},
		terminaltest.Reply{Args: []string{"show-options"}, Stdout: "/elsewhere\n"},
	)
	if _, err := backend.Prepare(prepareRequest(fake, project, nil)); err == nil || err.Error() != config.Text("launch.no_project_session_name_is_available_and_its_numbered", base) {
		t.Fatalf("err=%v", err)
	}
	if calls := fake.Calls(t); len(calls) != 18 || calls[17][3] != base+"-9" {
		t.Fatalf("calls=%q", calls)
	}

	fake.SetReplies(t, terminaltest.Reply{Args: []string{"has-session"}, Code: 1})
	target, err = backend.Prepare(prepareRequest(fake, project, nil))
	testassert.False(t, err != nil || target.Session != base || target.SessionExists, "new session target=%+v err=%v", target, err)
}

func TestTmuxDefinitionProjectSessionCreateAndRetry(t *testing.T) {
	resetLang(t)
	backend := tmuxBackend(t, TmuxSession, envOf(nil))
	target := terminal.Target{Session: "kb-demo", Project: "/work/demo"}
	rec := &recorder{reply: func(args []string) probe.Result {
		if args[0] == "new-session" {
			return probe.Result{Stdout: "@1\t%1\n"}
		}
		return probe.Result{}
	}}
	address, err := backend.CreateContainer(rec.conn(), target, "/work/demo", "label")
	testassert.False(t, err != nil || address.Container != "@1" || address.Pane != "%1", "address=%+v err=%v", address, err)
	assertCalls(t, rec.calls, [][]string{
		{"new-session", "-d", "-P", "-F", "#{window_id}\t#{pane_id}", "-s", "kb-demo", "-c", "/work/demo", "-n", "label"},
		{"set-option", "-t", "kb-demo", "@kander_project", "/work/demo"},
	})

	// A concurrent start created the session: fall back to a new window once.
	rec = &recorder{reply: func(args []string) probe.Result {
		switch args[0] {
		case "new-session":
			return probe.Result{Code: 1, Stderr: "duplicate session: kb-demo"}
		case "show-options":
			if args[4] == "@kander_project" {
				return probe.Result{Code: 1}
			}
			return probe.Result{Stdout: "/work/demo\n"}
		case "new-window":
			return probe.Result{Stdout: "@2\t%2\n"}
		}
		return probe.Result{}
	}}
	address, err = backend.CreateContainer(rec.conn(), target, "/work/demo", "label")
	testassert.False(t, err != nil || address.Container != "@2", "address=%+v err=%v", address, err)
	assertCalls(t, rec.calls, [][]string{
		{"new-session", "-d", "-P", "-F", "#{window_id}\t#{pane_id}", "-s", "kb-demo", "-c", "/work/demo", "-n", "label"},
		{"has-session", "-t", "=kb-demo"},
		{"show-options", "-v", "-t", "kb-demo", "@kander_project"},
		{"show-options", "-v", "-t", "kb-demo", "@onevoke_project"},
		{"new-window", "-d", "-P", "-F", "#{window_id}\t#{pane_id}", "-t", "kb-demo:", "-c", "/work/demo", "-n", "label"},
	})

	// The session belongs to another project: report the new-session failure.
	rec = &recorder{reply: func(args []string) probe.Result {
		switch args[0] {
		case "new-session":
			return probe.Result{Code: 1, Stderr: "duplicate session: kb-demo"}
		case "show-options":
			return probe.Result{Stdout: "/elsewhere\n"}
		}
		return probe.Result{}
	}}
	_, err = backend.CreateContainer(rec.conn(), target, "/work/demo", "label")
	testassert.False(t, err == nil || err.Error() != config.Text("launch.tmux_failed", "new-session", "duplicate session: kb-demo"), "err=%v", err)
}

// An empty answer is gone, while a non-empty answer that does not have the
// expected shape stays an invalid response with its original diagnostic.
func TestTmuxDefinitionEmptyAnswerIsGone(t *testing.T) {
	resetLang(t)
	backend := tmuxBackend(t, Tmux, envOf(nil))
	ctx := context.Background()
	for stdout, gone := range map[string]bool{"\t\t\n": true, "\n": true, "codex\n": false} {
		rec := &recorder{reply: func([]string) probe.Result { return probe.Result{Stdout: stdout} }}
		facts, err := backend.PaneFacts(ctx, rec.conn(), "%9")
		if gone {
			testassert.False(t, err != nil || !facts.Gone || facts.GoneDetail != config.Text("terminal.target_answered_empty") || len(rec.calls) != 1, "stdout %q: facts=%+v err=%v calls=%q", stdout, facts, err, rec.calls)
			continue
		}
		testassert.False(t, err == nil || facts.Gone || err.Error() != config.Text("launch.tmux_pane_probe_returned_an_invalid_response"), "stdout %q: facts=%+v err=%v", stdout, facts, err)
	}
	address := terminal.Address{Container: "@9"}
	rec := &recorder{reply: func([]string) probe.Result { return probe.Result{Stdout: "\n"} }}
	if exists, err := backend.ContainerExists(ctx, rec.conn(), address); err != nil || exists {
		t.Fatalf("empty window answer: exists=%v err=%v", exists, err)
	}
	rec = &recorder{reply: func([]string) probe.Result { return probe.Result{Stdout: "@8\n"} }}
	if _, err := backend.ContainerExists(ctx, rec.conn(), address); err == nil || err.Error() != config.Text("takeover.tmux_window_probe_returned_an_invalid_response", "@8") {
		t.Fatalf("other window answer: %v", err)
	}
	rec = &recorder{reply: func([]string) probe.Result { return probe.Result{Code: 1, Stderr: "permission denied"} }}
	if _, err := backend.PaneFacts(ctx, rec.conn(), "%9"); err == nil || err.Error() != config.Text("launch.tmux_pane_does_not_exist", "%9", "permission denied") {
		t.Fatalf("exit failure: %v", err)
	}
}

func TestTmuxDefinitionStartedLinesAndAddress(t *testing.T) {
	resetLang(t)
	target := terminal.Target{Session: "kb-demo"}
	address := terminal.Address{Session: "kb-demo", Container: "@3", Pane: "%3"}
	plain := tmuxBackend(t, Tmux, envOf(nil))
	testassert.DeepEq(t, plain.StartedLines("head", target, address, envOf(nil)), []string{config.Text("launch.launcher_tmux_window", "head", "@3")}, "lines")
	session := tmuxBackend(t, TmuxSession, envOf(nil))
	for tmuxEnv, hint := range map[string]string{"": "tmux attach -t kb-demo", "/tmp/tmux,1,0": "tmux switch-client -t kb-demo"} {
		want := []string{config.Text("launch.session_window", "head", "kb-demo", "@3"), config.Text("launch.view", hint)}
		testassert.DeepEq(t, session.StartedLines("head", target, address, envOf(map[string]string{"TMUX": tmuxEnv})), want, "lines")
	}
	testassert.Eq(t, terminal.FormatAddress(session, address), "tmux-session:kb-demo:@3:%3", "window")
	for value, ok := range map[string]bool{"tmux-session:kb-demo:@3:%3": true, "tmux:kb-demo:@3:%3": false, "tmux-session:kb demo:@3:%3": false} {
		if _, got := session.ParseAddress(value); got != ok {
			t.Fatalf("ParseAddress(%q)=%v", value, got)
		}
	}
	caps := session.Capabilities()
	testassert.False(t, !caps.Container || !caps.Focus || !caps.PaneMetadata || !caps.ForegroundProcess || !caps.POSIXOnly || caps.AgentIdentity || caps.WaitOutput, "capabilities=%+v", caps)
	testassert.False(t, // Like the removed Go backend, auto looks only at TMUX; Prepare still
		// requires TMUX_PANE and names it.
		!plain.AutoDetect(envOf(map[string]string{"TMUX": "x"})) || session.AutoDetect(envOf(map[string]string{"TMUX": "x", "TMUX_PANE": "%1"})), "only plain tmux takes part in auto resolution")
}

func resetLang(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvLang, "cn")
	t.Setenv(config.EnvLangCLI, "1")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "cn"})
}

func fakeConn(run terminal.Runner) terminal.Conn {
	return terminal.Conn{Program: "tmux", Run: run}
}

func tmuxBackend(t *testing.T, launcher string, getenv func(string) string) terminal.Backend {
	t.Helper()
	backend, err := DefinitionBackend("tmux", launcher, getenv)
	testassert.NoErr(t, err)
	return backend
}

func paneFactsWithin(t *testing.T, conn terminal.Conn, pane string, timeout time.Duration) (terminal.PaneFacts, error) {
	ctx, cancel := probe.TimeoutContext(timeout)
	defer cancel()
	return tmuxBackend(t, Tmux, os.Getenv).PaneFacts(ctx, conn, pane)
}

func TestTmuxDisplayGonePreservesDetail(t *testing.T) {
	resetLang(t)
	conn := fakeConn(func(ctx context.Context, program string, args []string) (probe.Result, error) {
		return probe.Result{Code: 1, Stderr: "can't find pane: %9"}, nil
	})
	facts, err := paneFactsWithin(t, conn, "%9", 0)
	testassert.NoErr(t, err)
	testassert.True(t, facts.Gone, "expected gone")
	testassert.Eq(t, facts.GoneDetail, "can't find pane: %9", "gone=%q", facts.GoneDetail)
}

func TestTmuxIdentityGonePreservesDetail(t *testing.T) {
	resetLang(t)
	calls := 0
	conn := fakeConn(func(ctx context.Context, program string, args []string) (probe.Result, error) {
		calls++
		if args[0] == "display-message" {
			return probe.Result{Stdout: "codex\t0\t0\n"}, nil
		}
		return probe.Result{Code: 1, Stderr: "no server running"}, nil
	})
	facts, err := paneFactsWithin(t, conn, "%9", 0)
	testassert.NoErr(t, err)
	testassert.False(t, !facts.Gone || facts.GoneDetail != "no server running", "%+v", facts)
}

func TestTmuxIdentityMissingAndFailureAreDistinct(t *testing.T) {
	resetLang(t)
	conn := fakeConn(func(ctx context.Context, program string, args []string) (probe.Result, error) {
		if args[0] == "display-message" {
			return probe.Result{Stdout: "codex\t0\t0\n"}, nil
		}
		option := args[len(args)-1]
		return probe.Result{Code: 1, Stderr: "invalid option: " + option}, nil
	})
	facts, err := paneFactsWithin(t, conn, "%9", 0)
	testassert.False(t, err != nil || facts.Gone || facts.SessionMarker != "", "facts=%+v err=%v", facts, err)

	conn = fakeConn(func(ctx context.Context, program string, args []string) (probe.Result, error) {
		if args[0] == "display-message" {
			return probe.Result{Stdout: "codex\t0\t0\n"}, nil
		}
		return probe.Result{Code: 1, Stderr: "transport failed"}, nil
	})
	_, err = paneFactsWithin(t, conn, "%9", 0)
	testassert.ErrContains(t, err, "transport failed")

	for _, detail := range []string{"invalid option: -p", "unknown option: -v"} {
		conn = fakeConn(func(ctx context.Context, program string, args []string) (probe.Result, error) {
			if args[0] == "display-message" {
				return probe.Result{Stdout: "codex\t0\t0\n"}, nil
			}
			return probe.Result{Code: 1, Stderr: detail}, nil
		})
		_, err = paneFactsWithin(t, conn, "%9", 0)
		testassert.ErrContains(t, err, detail, "detail %s", detail)
	}
}

func TestTmuxDualReadPrefersKanderThenOnevoke(t *testing.T) {
	resetLang(t)
	conn := fakeConn(func(ctx context.Context, program string, args []string) (probe.Result, error) {
		if args[0] == "display-message" {
			return probe.Result{Stdout: "codex\t0\t0\n"}, nil
		}
		option := args[len(args)-1]
		if option == "@kander_session" {
			return probe.Result{Code: 1, Stderr: "invalid option: " + "@kander_session"}, nil
		}
		return probe.Result{Stdout: "legacy-session\n"}, nil
	})
	facts, err := paneFactsWithin(t, conn, "%9", 0)
	testassert.False(t, err != nil || facts.SessionMarker != "legacy-session", "facts=%+v err=%v", facts, err)

	conn = fakeConn(func(ctx context.Context, program string, args []string) (probe.Result, error) {
		if args[0] == "display-message" {
			return probe.Result{Stdout: "codex\t0\t0\n"}, nil
		}
		option := args[len(args)-1]
		if option == "@kander_session" {
			return probe.Result{Stdout: "kander-session\n"}, nil
		}
		t.Fatal("should not read legacy when kander exists")
		return probe.Result{}, nil
	})
	facts, err = paneFactsWithin(t, conn, "%9", 0)
	testassert.False(t, err != nil || facts.SessionMarker != "kander-session", "facts=%+v err=%v", facts, err)
}

func TestTmuxContainerProbe(t *testing.T) {
	resetLang(t)
	backend := tmuxBackend(t, Tmux, os.Getenv)
	conn := fakeConn(func(ctx context.Context, program string, args []string) (probe.Result, error) {
		return probe.Result{Stdout: "$1\tsess\t@1\t1\n"}, nil
	})
	topology, err := backend.Topology(context.Background(), conn, terminal.Address{Pane: "%1"})
	testassert.False(t, err != nil || topology.Session != "$1" || topology.PaneCount != "1", "%+v %v", topology, err)
	conn = fakeConn(func(ctx context.Context, program string, args []string) (probe.Result, error) {
		return probe.Result{Code: 1, Stderr: "boom"}, nil
	})
	_, err = backend.Topology(context.Background(), conn, terminal.Address{Pane: "%1"})
	testassert.ErrContains(t, err, "boom")
}

func TestTmuxProbePropagatesCallerTimeout(t *testing.T) {
	resetLang(t)
	// The budget is well above what a loaded runner needs for the probe and
	// below probe.DefaultCommandTimeout, so a deadline taken from the default
	// budget instead of the caller's would land after callerDeadline. The
	// assertions compare absolute deadlines, so they hold however long the
	// probe takes to reach the connection.
	want := 5 * time.Second
	backend := tmuxBackend(t, Tmux, os.Getenv)
	before := time.Now()
	ctx, cancel := probe.TimeoutContext(want)
	defer cancel()
	callerDeadline, ok := ctx.Deadline()
	testassert.True(t, ok, "caller context has no deadline")
	calls := 0
	conn := fakeConn(func(ctx context.Context, program string, args []string) (probe.Result, error) {
		calls++
		deadline, ok := ctx.Deadline()
		testassert.True(t, ok, "missing deadline")
		testassert.False(t, deadline.After(callerDeadline) || !deadline.After(before), "deadline=%s callerDeadline=%s before=%s", deadline, callerDeadline, before)
		if args[0] == "display-message" {
			return probe.Result{Stdout: "codex\t0\t0\n"}, nil
		}
		return probe.Result{Stdout: "session\n"}, nil
	})
	testassert.NoErr(t, testassert.ErrOf(backend.PaneFacts(ctx, conn, "%9")))
	testassert.NotEq(t, calls, 0, "the probe never reached the connection")
}

func TestTmuxExpiredFactsDoNotStartMarkerProbe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	conn := fakeConn(func(ctx context.Context, program string, args []string) (probe.Result, error) {
		calls++
		cancel()
		return probe.Result{Stdout: "codex\t0\t0\n"}, nil
	})
	_, err := tmuxBackend(t, Tmux, os.Getenv).PaneFacts(ctx, conn, "%1")
	testassert.False(t, calls != 1 || !errors.Is(err, context.Canceled), "calls=%d err=%v", calls, err)
}

// isolatedTmux starts a private tmux server on its own socket and returns a
// connection whose commands address only that server.
func isolatedTmux(t *testing.T) (terminal.Conn, func(args ...string) string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("tmux is POSIX only")
	}
	program, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	// A tmux socket path must stay short, so the directory is not t.TempDir.
	dir, err := os.MkdirTemp("", "kt")
	testassert.NoErr(t, err)
	socket := filepath.Join(dir, "s")
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(program, append([]string{"-S", socket, "-f", "/dev/null"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %q: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() {
		_ = exec.Command(program, "-S", socket, "kill-server").Run()
		_ = os.RemoveAll(dir)
	})
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	run("new-session", "-d", "-s", "seed", "/bin/sh")
	conn := terminal.Conn{Program: program, Run: func(ctx context.Context, name string, args []string) (probe.Result, error) {
		return probe.CaptureContext(ctx, name, append([]string{"-S", socket}, args...))
	}}
	return conn, run
}

// tmux 3.6 answers display-message for a closed pane or window with exit 0
// and empty fields; both facts and container existence must report gone.
func TestTmuxDefinitionRealClosedTargetsAreGone(t *testing.T) {
	resetLang(t)
	conn, run := isolatedTmux(t)
	backend := tmuxBackend(t, Tmux, os.Getenv)
	ctx := context.Background()
	pane := run("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "seed:", "/bin/sh")
	window := run("display-message", "-p", "-t", pane, "#{window_id}")
	run("set-option", "-p", "-t", pane, "@kander_session", "session-1")
	address := terminal.Address{Session: "seed", Container: window, Pane: pane}

	facts, err := backend.PaneFacts(ctx, conn, pane)
	testassert.False(t, err != nil || facts.Gone || facts.Command == "" || facts.Dead != "0" || facts.InMode != "0" || facts.SessionMarker != "session-1", "live pane facts=%+v err=%v", facts, err)
	if exists, err := backend.ContainerExists(ctx, conn, address); err != nil || !exists {
		t.Fatalf("live window exists=%v err=%v", exists, err)
	}
	testassert.NoErr(t, backend.CloseContainer(ctx, conn, address))
	facts, err = backend.PaneFacts(ctx, conn, pane)
	testassert.False(t, err != nil || !facts.Gone || facts.GoneDetail != config.Text("terminal.target_answered_empty"), "closed pane facts=%+v err=%v", facts, err)
	if exists, err := backend.ContainerExists(ctx, conn, address); err != nil || exists {
		t.Fatalf("closed window exists=%v err=%v", exists, err)
	}
}
