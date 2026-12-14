package tui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/dualface/kander/v2/internal/worker"
	"github.com/muesli/termenv"
)

func TestClassifyBackground(t *testing.T) {
	cases := []struct {
		payload string
		dark    bool
		ok      bool
	}{
		{"rgb:0000/0000/0000", true, true},
		{"rgb:ffff/ffff/ffff", false, true},
		{"rgb:ff/ff/ff", false, true},
		{"rgb:00/00/00", true, true},
		{"rgb:f/f/f", false, true},
		{"rgb:8000/8000/8000", false, true},
		{"rgb:0/0/0", true, true},
		{"rgb:ffff/0000/0000", false, true},
		{"rgb:0000/0000/ffff", false, true},
		{"RGB:FFFF/FFFF/FFFF", false, true},
		{"rgba:ffff/ffff/ffff/ffff", false, false},
		{"rgb:ffff/ffff", false, false},
		{"rgb:ffff/ffff/ffff/ffff", false, false},
		{"rgb:/0000/0000", false, false},
		{"rgb:fffff/0000/0000", false, false},
		{"rgb:xx/yy/zz", false, false},
		{"#aabbcc", false, false},
		{"", false, false},
	}
	for _, tc := range cases {
		dark, ok := classifyBackground([]byte(tc.payload))
		testassert.False(t, dark != tc.dark || ok != tc.ok, "classifyBackground(%q) = (%v,%v), want (%v,%v)", tc.payload, dark, ok, tc.dark, tc.ok)
	}
}

func TestScanBackgroundResponse(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		consumed int
		dark     bool
		status   responseStatus
	}{
		{"bel-dark", "\x1b]11;rgb:0000/0000/0000\x07", 24, true, responseValid},
		{"bel-light", "\x1b]11;rgb:ffff/ffff/ffff\x07", 24, false, responseValid},
		{"st-dark", "\x1b]11;rgb:0000/0000/0000\x1b\\", 25, true, responseValid},
		{"st-light", "\x1b]11;rgb:fdfd/f6f6/e3e3\x1b\\", 25, false, responseValid},
		{"trailing-input", "\x1b]11;rgb:0000/0000/0000\x07abc", 24, true, responseValid},
		{"not-osc", "\x1b[31m", 0, false, responseNone},
		{"other-osc", "\x1b]8;;http://x\x07", 0, false, responseNone},
		{"prefix-esc", "\x1b", 0, false, responseNeedMore},
		{"prefix-part", "\x1b]1", 0, false, responseNeedMore},
		{"prefix-full", "\x1b]11;", 0, false, responseNeedMore},
		{"prefix-payload", "\x1b]11;rgb:0000/00", 0, false, responseNeedMore},
		{"prefix-st", "\x1b]11;rgb:0000/0000/0000\x1b", 0, false, responseNeedMore},
		{"bad-payload", "\x1b]11;nonsense\x07", 14, false, responseInvalid},
		{"bad-terminator", "\x1b]11;rgb:0000/0000/0000\x1bx", 24, false, responseInvalid},
		{"control-inside", "\x1b]11;rgb:\x01", 10, false, responseInvalid},
		{"esc-not-prefix", "\x1bx", 0, false, responseNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			consumed, dark, status := scanBackgroundResponse([]byte(tc.input))
			testassert.False(t, consumed != tc.consumed || status != tc.status || (status == responseValid && dark != tc.dark), "scanBackgroundResponse(%q) = (%d,%v,%v), want (%d,%v,%v)", tc.input, consumed, dark, status, tc.consumed, tc.dark, tc.status)
		})
	}
}

// testProbe returns a probe whose out writes to a pipe, plus the pipe ends.
// The probe is armed as if a query had just been issued.
func testProbe(t *testing.T, period, timeout time.Duration) (*backgroundProbe, *os.File, *os.File) {
	t.Helper()
	qr, qw, err := os.Pipe()
	testassert.NoErr(t, err)
	// Close the writer first: the drain pump then sees EOF, and closing the
	// reader never waits on its blocked Read.
	t.Cleanup(func() { qw.Close(); qr.Close() })
	bp := newBackgroundProbe(period, timeout, 40*time.Millisecond, 10*time.Second, true)
	bp.out = newProbeOutput(qw)
	return bp, qr, qw
}

// armOpenRound marks a query as issued and still outstanding.
func (bp *backgroundProbe) armOpenRound(d time.Duration) {
	bp.issued.Add(1)
	now := time.Now()
	bp.lastIssue.Store(now.UnixNano())
	bp.deadline.Store(now.Add(d).UnixNano())
}

// queryPumps holds one reader goroutine per query pipe. Windows anonymous
// pipes do not support read deadlines, so drains wait on a channel instead.
var queryPumps sync.Map

// drainQueries collects what the probe wrote to f. When want is empty it waits
// briefly and returns whatever arrived; otherwise it waits until at least
// len(want) bytes arrived or two seconds passed, because the probe writes
// asynchronously and a Windows pipe can take longer than a few milliseconds.
func drainQueries(f *os.File, want string) string {
	pump, loaded := queryPumps.LoadOrStore(f, make(chan []byte, 64))
	ch := pump.(chan []byte)
	if !loaded {
		go func() {
			defer close(ch)
			buf := make([]byte, 256)
			for {
				n, err := f.Read(buf)
				if n > 0 {
					ch <- append([]byte(nil), buf[:n]...)
				}
				if err != nil {
					return
				}
			}
		}()
	}
	out := ""
	wait := 5 * time.Millisecond
	if want != "" {
		wait = 2 * time.Second
	}
	timeout := time.After(wait)
	for {
		if want != "" && len(out) >= len(want) {
			return out
		}
		select {
		case data, ok := <-ch:
			if !ok {
				return out
			}
			out += string(data)
		case <-timeout:
			return out
		}
	}
}

func TestProbeTickIssuesQueryAtPeriod(t *testing.T) {
	bp, qr, _ := testProbe(t, 50*time.Millisecond, 30*time.Millisecond)
	bp.enabled.Store(true)
	now := time.Now()
	bp.tick(now)
	if got := drainQueries(qr, backgroundOSCQuery); got != backgroundOSCQuery {
		t.Fatalf("first tick must issue one query, wrote %q", got)
	}
	// While the round is outstanding, later ticks issue nothing.
	bp.tick(now.Add(10 * time.Millisecond))
	if got := drainQueries(qr, ""); got != "" {
		t.Fatalf("outstanding round must not issue another query, wrote %q", got)
	}
	// After the timeout the round expires and the next due tick issues again.
	bp.tick(now.Add(40 * time.Millisecond))
	bp.tick(now.Add(60 * time.Millisecond))
	if got := drainQueries(qr, backgroundOSCQuery); got != backgroundOSCQuery {
		t.Fatalf("expired round must allow a new query, wrote %q", got)
	}
}

func TestProbeTickAppliesCapturedResponse(t *testing.T) {
	t.Cleanup(resetAutoBackground)
	bp, _, _ := testProbe(t, time.Second, time.Second)
	bp.enabled.Store(true)
	bp.armOpenRound(time.Second)
	bp.capture(true, true)
	testassert.False(t, testassert.OkOf(runtimeBackground()), "capture alone must not change the applied classification")
	bp.tick(time.Now())
	dark, ok := runtimeBackground()
	testassert.False(t, !ok || !dark, "captured dark response must apply on the next tick")
}

func TestProbeTickDropsStaleAndInvalidResults(t *testing.T) {
	t.Cleanup(resetAutoBackground)
	bp, _, _ := testProbe(t, time.Second, time.Second)
	bp.enabled.Store(true)
	bp.armOpenRound(time.Second)
	// An invalid response closes the round without changing the theme.
	bp.capture(false, false)
	bp.tick(time.Now())
	testassert.False(t, testassert.OkOf(runtimeBackground()), "invalid response must not apply a classification")
	// A late capture without an open round is dropped entirely.
	bp.capture(true, true)
	bp.tick(time.Now())
	testassert.False(t, testassert.OkOf(runtimeBackground()), "stale response must not apply a classification")
	// An older generation never moves a newer applied result backwards.
	bp.armOpenRound(time.Second)
	bp.capture(true, true)
	bp.tick(time.Now())
	bp.pendingGen.Store(bp.appliedGen - 1)
	bp.pendingDark.Store(false)
	bp.pendingOk.Store(true)
	bp.tick(time.Now())
	dark, ok := runtimeBackground()
	testassert.False(t, !ok || !dark, "an older generation must not revert the newer classification")
}

func TestProbeDisabledIssuesNothing(t *testing.T) {
	bp, qr, _ := testProbe(t, time.Millisecond, time.Second)
	bp.tick(time.Now())
	if got := drainQueries(qr, ""); got != "" {
		t.Fatalf("disabled probe must not query, wrote %q", got)
	}
}

// pipeInput returns a probeInput reading one end of a pipe and the write end.
func pipeInput(t *testing.T, bp *backgroundProbe) (*probeInput, *os.File) {
	t.Helper()
	rd, wr, err := os.Pipe()
	testassert.NoErr(t, err)
	t.Cleanup(func() { rd.Close(); wr.Close() })
	return newProbeInput(rd, bp), wr
}

func readAll(r *probeInput, want int, timeout time.Duration) (string, error) {
	out := make([]byte, 0, want)
	buf := make([]byte, 64)
	deadline := time.Now().Add(timeout)
	for len(out) < want {
		n, err := r.Read(buf)
		if err != nil {
			return string(out), err
		}
		out = append(out, buf[:n]...)
		if time.Now().After(deadline) {
			return string(out), errTimeout
		}
	}
	return string(out), nil
}

var errTimeout = errorString("probe input read timed out")

type errorString string

func (e errorString) Error() string { return string(e) }

func TestProbeInputPassesInputUnchanged(t *testing.T) {
	bp := newBackgroundProbe(time.Second, time.Second, 40*time.Millisecond, 10*time.Second, true)
	in, wr := pipeInput(t, bp)
	want := "plain input \x1b[A more"
	testassert.NoErr(t, testassert.ErrOf(wr.WriteString(want)))
	got, err := readAll(in, len(want), 2*time.Second)
	testassert.False(t, err != nil || got != want, "passthrough = %q err=%v, want %q", got, err, want)
}

func TestProbeInputStripsResponseAndKeepsKeys(t *testing.T) {
	t.Cleanup(resetAutoBackground)
	bp, _, _ := testProbe(t, time.Second, 5*time.Second)
	bp.armOpenRound(5 * time.Second)
	in, wr := pipeInput(t, bp)
	_, err := wr.WriteString("a\x1b]11;rgb:ffff/ffff/ffff\x1b\\b")
	testassert.NoErr(t, err)
	got, err := readAll(in, 2, 2*time.Second)
	testassert.False(t, err != nil || got != "ab", "keys around a response = %q err=%v, want %q", got, err, "ab")
	bp.tick(time.Now())
	dark, ok := runtimeBackground()
	testassert.False(t, !ok || dark, "stripped light response must apply as light, got dark=%v ok=%v", dark, ok)
}

func TestProbeInputAssemblesSplitResponse(t *testing.T) {
	if !waitReadableWorks {
		t.Skip("the runtime background probe is disabled on this platform")
	}
	t.Cleanup(resetAutoBackground)
	bp, _, _ := testProbe(t, time.Second, 5*time.Second)
	bp.armOpenRound(5 * time.Second)
	in, wr := pipeInput(t, bp)
	first := "ab\x1b]11;rg"
	testassert.NoErr(t, testassert.ErrOf(wr.WriteString(first)))
	got, err := readAll(in, 2, 2*time.Second)
	testassert.False(t, err != nil || got != "ab", "first chunk must emit only the keys, got %q err=%v", got, err)
	testassert.NoErr(t, testassert.ErrOf(wr.WriteString("b:0000/0000/0000\x07c")))
	got, err = readAll(in, 1, 2*time.Second)
	testassert.False(t, err != nil || got != "c", "split response must be stripped, got %q err=%v", got, err)
	bp.tick(time.Now())
	dark, ok := runtimeBackground()
	testassert.False(t, !ok || !dark, "split dark response must apply as dark, got dark=%v ok=%v", dark, ok)
}

func TestProbeInputFlushesHeldFragment(t *testing.T) {
	bp, _, _ := testProbe(t, time.Second, 5*time.Second)
	bp.holdFor = 30 * time.Millisecond
	bp.armOpenRound(5 * time.Second)
	in, wr := pipeInput(t, bp)
	frag := "\x1b]11;rg"
	testassert.NoErr(t, testassert.ErrOf(wr.WriteString(frag)))
	got, err := readAll(in, len(frag), 2*time.Second)
	testassert.False(t, err != nil || got != frag, "incomplete fragment must be flushed after holdFor, got %q err=%v", got, err)
}

func TestProbeInputKeepsPasteBytes(t *testing.T) {
	bp, _, _ := testProbe(t, time.Second, 5*time.Second)
	bp.armOpenRound(5 * time.Second)
	in, wr := pipeInput(t, bp)
	paste := "\x1b[200~text \x1b]11;rgb:0000/0000/0000\x07 content\x1b[201~"
	testassert.NoErr(t, testassert.ErrOf(wr.WriteString(paste)))
	got, err := readAll(in, len(paste), 2*time.Second)
	testassert.False(t, err != nil || got != paste, "pasted bytes must pass through untouched, got %q err=%v", got, err)
	testassert.Eq(t, bp.pendingGen.Load(), 0, "a response inside bracketed paste must not reach the probe")
}

func TestProbeInputKeepsSplitPasteBytes(t *testing.T) {
	bp, _, _ := testProbe(t, time.Second, 5*time.Second)
	bp.armOpenRound(5 * time.Second)
	in, wr := pipeInput(t, bp)
	// The paste start marker and a response-looking payload are both split;
	// pasted bytes must pass through untouched and never reach the probe.
	chunks := []string{"\x1b[20", "0~text ", "\x1b]11;rgb:0000/0000/0000\x07", " more\x1b[201", "~"}
	for _, chunk := range chunks {
		testassert.NoErr(t, testassert.ErrOf(wr.WriteString(chunk)))
		time.Sleep(60 * time.Millisecond)
	}
	want := strings.Join(chunks, "")
	got, err := readAll(in, len(want), 2*time.Second)
	testassert.False(t, err != nil || got != want, "split paste must pass through untouched, got %q err=%v want %q", got, err, want)
	testassert.Eq(t, bp.pendingGen.Load(), 0, "pasted bytes must never reach the probe")
}

func TestProbeInputStripsInvalidResponse(t *testing.T) {
	bp, _, _ := testProbe(t, time.Second, 5*time.Second)
	bp.armOpenRound(5 * time.Second)
	in, wr := pipeInput(t, bp)
	testassert.NoErr(t, testassert.ErrOf(wr.WriteString("x\x1b]11;rgba:ffff\x07y")))
	got, err := readAll(in, 2, 2*time.Second)
	testassert.False(t, err != nil || got != "xy", "invalid response must be stripped, got %q err=%v", got, err)
	testassert.False(t, bp.pendingGen.Load() == 0 || bp.pendingOk.Load(), "invalid response must close the round as invalid")
}

func TestProbeTickSwitchesResolvedTheme(t *testing.T) {
	t.Cleanup(resetAutoBackground)
	app := newApp(false, 30, tuiPageContext(), nil, nil, "auto", 3, nil, nil)
	bp, qr, _ := testProbe(t, time.Millisecond, 5*time.Second)
	app.probe = bp
	if app.resolvedTheme == "" {
		app.resolvedTheme = resolveTheme(app.Theme)
	}
	app.probeTick()
	if got := drainQueries(qr, backgroundOSCQuery); got != backgroundOSCQuery {
		t.Fatalf("auto theme must probe, wrote %q", got)
	}
	bp.capture(true, true)
	app.probeTick()
	testassert.Eq(t, app.resolvedTheme, "dark", "resolved theme must switch to dark, got %q", app.resolvedTheme)
}

func TestProbeTickSkipsNamedTheme(t *testing.T) {
	t.Cleanup(resetAutoBackground)
	app := newApp(false, 30, tuiPageContext(), nil, nil, "dark", 3, nil, nil)
	bp, qr, _ := testProbe(t, time.Millisecond, 5*time.Second)
	app.probe = bp
	app.probeTick()
	if got := drainQueries(qr, ""); got != "" {
		t.Fatalf("named theme must not probe, wrote %q", got)
	}
	testassert.Eq(t, app.resolvedTheme, "dark", "named theme must stay fixed, got %q", app.resolvedTheme)
}

func TestResolveThemePrefersRuntimeBackground(t *testing.T) {
	t.Cleanup(resetAutoBackground)
	original := detectDarkBackground
	t.Cleanup(func() { detectDarkBackground = original })
	detectDarkBackground = func() bool { return false }
	testassert.Eq(t, resolveTheme("auto"), "light", "startup fallback must apply before runtime results")
	autoBackground.Store(2<<1 | 1)
	testassert.Eq(t, resolveTheme("auto"), "dark", "runtime dark must win over the startup probe")
	autoBackground.Store(3 << 1)
	testassert.Eq(t, resolveTheme("auto"), "light", "runtime light must win over the startup probe")
	testassert.Eq(t, resolveTheme("dark"), "dark", "named themes never consult probing")
	testassert.Eq(t, resolveTheme("tide"), "tide", "named themes never consult probing")
}

func TestApplyThemeSwitchUpdatesHuhForms(t *testing.T) {
	t.Cleanup(resetAutoBackground)
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })
	app := newApp(false, 30, tuiPageContext(), nil, nil, "auto", 3, nil, nil)
	dialog := &taskActions{}
	dialog.formTheme = huhTheme(themePalette("light"))
	dialog.form = huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().Title("action").Options(huh.NewOption("start", "start")),
	)).WithTheme(dialog.formTheme).WithShowHelp(false)
	app.TaskActions = dialog
	autoBackground.Store(4<<1 | 1)
	app.applyThemeSwitch()
	want := termenv.TrueColor.Color(string(themePalette("dark").Bg)).Sequence(true)
	if got := dialog.formTheme.Focused.Base.Render("x"); !strings.Contains(got, want) {
		t.Fatalf("task action form theme must follow the resolved palette, want %q in %q", want, got)
	}
	testassert.
		// The open form's viewport must repaint without waiting for a real input
		// message, or one frame mixes the old form palette with the new popup one.
		Contains(t, dialog.form.View(), "38;2;230;232;235", "form viewport kept the light palette after the switch")
}

type eventFixture struct {
	app     *App
	session *remote.Session
	started chan struct{}
	fail    atomic.Bool
}

func newEventFixture(t *testing.T) *eventFixture {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), TTL: 2 * time.Second, RenewInterval: 100 * time.Millisecond, Logger: logger})
	testassert.NoErr(t, err)
	fixture := &eventFixture{started: make(chan struct{})}
	started := sync.OnceFunc(func() { close(fixture.started) })
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			started()
			if fixture.fail.Load() {
				http.Error(w, `{"code":"internal","message":"event endpoint unavailable"}`, http.StatusInternalServerError)
				return
			}
		}
		srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	connection, err := client.New(httpServer.URL, "event-host")
	testassert.NoErr(t, err)
	connection.Retries = 0
	info, err := connection.Register(t.Context(), "events-fixture", "")
	testassert.NoErr(t, err)
	fixture.session = &remote.Session{Client: connection, Project: connection.Project(info.ID), Info: info, Home: t.TempDir(), ServerURL: httpServer.URL}
	fixture.app = newPanelApp(t)
	fixture.app.RefreshSecs = 3600
	attachRemoteBoard(fixture.app, fixture.session)
	initial, err := fixture.app.GetBoardCtx(t.Context())
	testassert.NoErr(t, err)
	fixture.app.Model.SetBoard(initial)
	fixture.app.LastRefresh = fixture.app.Now()
	t.Cleanup(fixture.app.requestQuit)
	return fixture
}
func eventMessage(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	testassert.NotNil(t, cmd, "event read was not scheduled")
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case result := <-done:
		return result
	case <-time.After(5 * time.Second):
		t.Fatal("event read did not finish")
		return nil
	}
}
func applyEventSnapshot(t *testing.T, app *App) {
	t.Helper()
	cmd := app.takeBoardRead()
	testassert.NotNil(t, cmd, "event did not schedule a board snapshot")
	app.applyWork(cmd().(workMsg).payload)
}
func TestRemoteEventsWakeTheBoardBeforeItsPeriodicRefresh(t *testing.T) {
	fixture := newEventFixture(t)
	app, session := fixture.app, fixture.session
	cursor := app.Model.Cursor
	cmd := app.takeBoardEvents()
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "event-wakeup", Title: "Remote event wakeup", Language: "en"})
	testassert.NoErr(t, err)
	message := eventMessage(t, cmd)
	app.applyWork(message.(workMsg).payload)
	testassert.False(t, len(app.Model.Tasks) != 0 || app.Model.Cursor != cursor, "an event directly mutated the board snapshot")
	applyEventSnapshot(t, app)
	testassert.False(t, len(app.Model.Tasks) != 1 || app.Model.Tasks[0].TaskID != task.TaskID || app.Model.Cursor == cursor, "remote change did not refresh the board")
	testassert.False(t, app.boardEvents.waitingSnapshot || app.takeBoardEvents() == nil, "event polling did not resume from the fresh snapshot")
}
func TestRemoteEventResetWaitsForACompleteSnapshotCursor(t *testing.T) {
	fixture := newEventFixture(t)
	app, session := fixture.app, fixture.session
	app.Model.Cursor = "previous-service-epoch:0"
	message := eventMessage(t, app.takeBoardEvents()).(workMsg)
	page := message.payload.(boardEventResult).page
	testassert.True(t, page.Reset, "service did not reset the old cursor")
	app.applyWork(message.payload)
	testassert.False(t, app.Model.Cursor != "previous-service-epoch:0" || !app.boardEvents.waitingSnapshot, "reset adopted an event cursor before its snapshot")
	// This change is after the reset response and must also be in the snapshot.
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "after-reset", Title: "After reset", Language: "en"})
	testassert.NoErr(t, err)
	applyEventSnapshot(t, app)
	testassert.False(t, len(app.Model.Tasks) != 1 || app.Model.Tasks[0].TaskID != task.TaskID || app.Model.Cursor == page.Cursor, "reset skipped a change between response and snapshot")
}
func TestEventErrorsKeepTheirBackoffAfterASuccessfulSnapshot(t *testing.T) {
	fixture := newEventFixture(t)
	app := fixture.app
	now := time.Now()
	app.Now = func() time.Time { return now }
	fixture.fail.Store(true)
	app.applyWork(eventMessage(t, app.takeBoardEvents()).(workMsg).payload)
	applyEventSnapshot(t, app)
	testassert.Nil(t, app.takeBoardEvents(), "a successful list erased the failed event endpoint's backoff")
	now = now.Add(3 * time.Second)
	testassert.NotNil(t, app.takeBoardEvents(), "event backoff did not allow recovery")
}
func TestQuittingTheTUIDoesNotStopWorkerRenewals(t *testing.T) {
	fixture := newEventFixture(t)
	app, session := fixture.app, fixture.session
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "renew-after-ui", Title: "Keep worker ownership", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	task, err = session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	task, err = session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	grant, err := session.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: session.Client.ClientID(), ExecutionID: "ui-independent-worker", Owner: "codex"})
	testassert.NoErr(t, err)
	credential := remote.Credential{ServerURL: session.ServerURL, ClientID: session.Client.ClientID(), ProjectID: session.Info.ID, TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token, TTL: grant.TTL, RenewInterval: grant.RenewInterval, RenewedAt: time.Now()}
	testassert.NoErr(t, session.SaveCredential(credential))
	payload, err := app.GetBoardCtx(t.Context())
	testassert.NoErr(t, err)
	app.Model.SetBoard(payload)
	workerCtx, stopWorker := context.WithCancel(t.Context())
	workerDone := make(chan error, 1)
	go func() {
		workerDone <- worker.Serve(workerCtx, worker.Options{Home: session.Home, Tick: 20 * time.Millisecond, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Observe: func(context.Context, remote.Credential) api.AgentObservation {
			return api.AgentObservation{Status: "unknown"}
		}})
	}()
	t.Cleanup(func() {
		stopWorker()
		testassert.CheckNoErr(t, <-workerDone, "worker")
	})
	cmd := app.takeBoardEvents()
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case <-fixture.started:
	case <-time.After(5 * time.Second):
		t.Fatal("HTTP event poll did not start")
	}
	app.requestQuit()
	select {
	case result := <-done:
		app.applyWork(result.(workMsg).payload)
	case <-time.After(5 * time.Second):
		t.Fatal("quit did not cancel its HTTP event poll")
	}
	testassert.False(t, app.boardReadQueued || app.takeBoardEvents() != nil, "a cancelled event result restarted UI work")
	baseline, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		current, err := session.Project.Show(t.Context(), task.TaskID)
		testassert.NoErr(t, err)
		if current.Claim.RenewedAt.After(baseline.Claim.RenewedAt) {
			testassert.False(t, current.Revision != grant.Task.Revision || current.Claim.Generation != grant.Claim.Generation || current.Claim.Status != api.ClaimActive, "UI shutdown changed ownership or card content")
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("worker did not renew after the UI quit")
}

func refreshTestApp(getBoard func() (BoardPayload, error), getTask func(string) (Task, error)) *App {
	if getBoard == nil {
		getBoard = func() (BoardPayload, error) {
			return BoardPayload{Tasks: []Task{{TaskID: "20260915-one-task", Title: "one", State: "todo"}}}, nil
		}
	}
	if getTask == nil {
		getTask = func(id string) (Task, error) {
			return Task{TaskID: id, Title: id, State: "todo", Document: "body"}, nil
		}
	}
	app := newApp(true, 1, pageContext{}, getBoard, getTask, "auto", 40, nil, nil)
	app.Width, app.Height = 100, 24
	app.Now = func() time.Time { return time.Unix(1_700_000_000, 0) }
	app.LastRefresh = app.Now().Add(-time.Hour)
	app.Model.SetBoard(BoardPayload{Tasks: []Task{{TaskID: "20260915-one-task", Title: "one", State: "todo"}}})
	return app
}

func TestBoardRefreshDoesNotBlockUpdate(t *testing.T) {
	var queued atomic.Int32
	tickApp := refreshTestApp(func() (BoardPayload, error) {
		queued.Add(1)
		return BoardPayload{Tasks: []Task{{TaskID: "20260915-one-task", Title: "one", State: "todo"}}}, nil
	}, nil)
	program{app: tickApp}.Update(tickMsg(tickApp.Now()))
	testassert.False(t, queued.Load() != 0 || tickApp.boardInFlightSeq == 0, "tick Update must queue without reading")

	started, release := make(chan struct{}), make(chan struct{})
	app := refreshTestApp(func() (BoardPayload, error) {
		close(started)
		<-release
		return BoardPayload{GeneratedAt: "new", Tasks: []Task{{TaskID: "20260915-one-task", Title: "updated", State: "todo"}}}, nil
	}, nil)
	p := program{app: app}
	app.requestBoardRefresh(true)
	cmd := app.takePending()
	testassert.NotNil(t, cmd, "board read was not started")
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	<-started
	p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	p.Update(tea.MouseMsg{X: 2, Y: 2, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	p.Update(tea.WindowSizeMsg{Width: 90, Height: 26})
	testassert.False(t, !app.Searching || app.Width != 90, "blocked read captured input or resize")
	close(release)
	p.Update(<-done)
	testassert.Eq(t, app.Model.Tasks[0].Title, "updated", "fresh snapshot was not applied")
}

func TestBoardRefreshDropsStaleResultsAndKeepsLastData(t *testing.T) {
	var which atomic.Int32
	app := refreshTestApp(func() (BoardPayload, error) {
		n := which.Add(1)
		if n == 1 {
			return BoardPayload{Tasks: []Task{{TaskID: "20260915-one-task", Title: "stale", State: "backlog"}}}, nil
		}
		return BoardPayload{Tasks: []Task{{TaskID: "20260915-one-task", Title: "fresh", State: "todo"}}}, nil
	}, nil)
	app.Model.SetBoard(BoardPayload{Tasks: []Task{{TaskID: "20260915-one-task", Title: "original", State: "todo"}}})
	app.requestBoardRefresh(true)
	old := app.takePending()
	app.requestBoardRefresh(true)
	testassert.True(t, app.boardReadQueued, "second request must coalesce")
	app.applyWork(old().(workMsg).payload)
	testassert.NotEq(t, app.Model.Tasks[0].Title, "stale", "stale in-flight result replaced the board")
	finishQueuedWork(t, app)
	if app.Model.Tasks[0].Title != "fresh" || app.Model.Tasks[0].State != "todo" {
		t.Fatalf("want fresh todo, got %+v", app.Model.Tasks[0])
	}

	app.GetBoard = func() (BoardPayload, error) { return BoardPayload{}, errors.New("read failed") }
	previous := app.Model.Tasks[0]
	app.requestBoardRefresh(true)
	finishQueuedWork(t, app)
	testassert.False(t, app.Model.RefreshError == "" || app.Model.Tasks[0].Title != previous.Title || app.Model.Tasks[0].State != previous.State, "failed read must keep the last snapshot")
}

func TestDetailSwitchDropsPreviousRead(t *testing.T) {
	first, second := make(chan struct{}), make(chan struct{})
	app := refreshTestApp(nil, func(id string) (Task, error) {
		if id == "20260915-one-task" {
			<-first
			return Task{TaskID: id, Title: "one-body", Document: "old"}, nil
		}
		<-second
		return Task{TaskID: id, Title: "two-body", Document: "new"}, nil
	})
	app.Model.SetBoard(BoardPayload{Tasks: []Task{
		{TaskID: "20260915-one-task", Title: "one", State: "todo"},
		{TaskID: "20260915-two-task", Title: "two", State: "todo"},
	}})
	app.Model.FocusState("todo")
	app.openDetail()
	old := app.takePending()
	app.Model.MoveTask(1)
	app.openDetail()
	close(first)
	app.applyWork(old().(workMsg).payload)
	testassert.False(t, app.Detail != nil && app.Detail.Document == "old", "previous card body landed on the new selection")
	close(second)
	finishQueuedWork(t, app)
	testassert.False(t, app.Detail == nil || app.Detail.TaskID != "20260915-two-task" || app.Detail.Document != "new", "detail %+v", app.Detail)
}

func TestWriteInFlightSkipsUIBoardRead(t *testing.T) {
	app := refreshTestApp(func() (BoardPayload, error) {
		t.Fatal("UI refresh must not read during write")
		return BoardPayload{}, nil
	}, nil)
	app.TaskActions = &taskActions{id: "20260915-one-task", running: true}
	app.requestBoardRefresh(true)
	testassert.Nil(t, app.takePending(), "queued board read during write")
	p := program{app: app}
	p.Update(tickMsg(app.Now()))
	p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	testassert.False(t, app.refreshBoard(), "sync refresh ran during write")
}

func TestQuitCancelsInFlightBoardRead(t *testing.T) {
	started := make(chan struct{})
	finished := make(chan struct{})
	app := refreshTestApp(nil, nil)
	app.GetBoardCtx = func(ctx context.Context) (BoardPayload, error) {
		close(started)
		<-ctx.Done()
		close(finished)
		return BoardPayload{}, ctx.Err()
	}
	app.requestBoardRefresh(true)
	cmd := app.takePending()
	go func() { _ = cmd() }()
	<-started
	app.requestQuit()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("quit left the board reader running")
	}
	testassert.False(t, app.Running, "quit did not stop the app")
}

func TestPendingWorkStillRunsBesideBoardRefresh(t *testing.T) {
	app := refreshTestApp(func() (BoardPayload, error) {
		return BoardPayload{Tasks: []Task{{TaskID: "20260915-one-task", Title: "board", State: "todo"}}}, nil
	}, nil)
	ran := false
	app.pendingWork = func() any {
		ran = true
		return focusResult{message: "kept"}
	}
	app.requestBoardRefresh(true)
	finishQueuedWork(t, app)
	testassert.False(t, !ran || app.CopyNotice != "kept" || app.Model.Tasks[0].Title != "board", "ran=%v notice=%q tasks=%v", ran, app.CopyNotice, app.Model.Tasks)
}

func newTUIService(t *testing.T, source string) string {
	t.Helper()
	srv, err := server.Open(server.Options{Version: version.String(), DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })
	if source != "" {
		testassert.NoErr(t, testassert.ErrOf(srv.Import("tui-fixture", "", source)))
	}
	connection := httptest.NewServer(srv.Handler())
	t.Cleanup(connection.Close)
	return connection.URL
}
func bindStartupService(t *testing.T) {
	t.Helper()
	// This fixture supplies the explicit service binding independently of the
	// scope config, so first-launch doctor and language checks remain exercised.
	payload, err := json.Marshal(map[string]any{"server": map[string]string{"url": newTUIService(t, "")}, "project": map[string]string{"name": "tui-fixture"}})
	testassert.NoErr(t, err)
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(cwd, config.OverlayFilename), payload, 0600))
}
