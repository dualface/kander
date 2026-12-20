package eventcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

const eventsSubprocessEnv = "KANDER_EVENTCMD_TEST_SUBPROCESS"

var errEventsSubprocessTimeout = errors.New("events subprocess timeout")

func TestMain(m *testing.M) {
	if os.Getenv(eventsSubprocessEnv) == "1" {
		initialReconnectBackoff = 10 * time.Millisecond
		maxReconnectBackoff = 40 * time.Millisecond
		os.Exit(commandtest.Run(NewCommand(), os.Args[1:]...))
	}
	os.Exit(m.Run())
}

type boundedEventsResult struct {
	code     int
	stdout   string
	stderr   string
	elapsed  time.Duration
	timedOut bool
	reaped   bool
	err      error
}

func runEventsBounded(t *testing.T, timeout time.Duration, args ...string) boundedEventsResult {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("resolve test executable: %v", err)
	}
	ctx, cancel := context.WithTimeoutCause(t.Context(), timeout, errEventsSubprocessTimeout)
	defer cancel()

	var killed atomic.Bool
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		err := cmd.Process.Kill()
		if err == nil {
			killed.Store(true)
		}
		return err
	}
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), eventsSubprocessEnv+"=1")
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	started := time.Now()
	runErr := cmd.Run()
	elapsed := time.Since(started)

	res := boundedEventsResult{
		stdout:  stdout.String(),
		stderr:  stderr.String(),
		elapsed: elapsed,
		reaped:  cmd.ProcessState != nil,
	}
	if runErr == nil {
		return res
	}
	if killed.Load() && errors.Is(context.Cause(ctx), errEventsSubprocessTimeout) {
		res.code = -1
		res.timedOut = true
		res.err = fmt.Errorf("events subprocess exceeded %v after %v: %w", timeout, elapsed, errors.Join(context.Cause(ctx), runErr))
		return res
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		res.code = exitErr.ExitCode()
		return res
	}
	if errors.Is(context.Cause(ctx), errEventsSubprocessTimeout) {
		res.code = -1
		res.timedOut = true
		res.err = fmt.Errorf("events subprocess exceeded %v after %v: %w", timeout, elapsed, errors.Join(context.Cause(ctx), runErr))
		return res
	}
	res.code = -1
	res.err = runErr
	return res
}

func TestTailLiveHeadAnchorNoFalseResetAndLiveResetNotice(t *testing.T) {
	setupIsolatedEnv(t)

	var calls atomic.Int32
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" {
			writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
			return
		}
		n := calls.Add(1)
		switch n {
		case 1:
			if r.URL.Query().Get("cursor") != "" {
				t.Errorf("call 1 cursor=%q, want empty", r.URL.Query().Get("cursor"))
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-1:5",
				Reset:  true,
				Events: []api.Event{},
			})
		case 2:
			if r.URL.Query().Get("cursor") != "ep-1:5" {
				t.Errorf("call 2 cursor=%q, want ep-1:5", r.URL.Query().Get("cursor"))
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-1:6",
				Events: []api.Event{{
					Seq:         6,
					At:          t0,
					EventID:     "ep-1:6",
					ProjectName: "demo",
					Kind:        api.EventTaskChanged,
					Type:        api.EventTypeTaskMoved,
					TaskID:      "20261217-a-task",
				}},
			})
		case 3:
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-2:1",
				Reset:  true,
				Events: []api.Event{},
			})
		default:
			if r.URL.Query().Get("cursor") != "ep-2:1" {
				t.Errorf("call %d cursor=%q, want ep-2:1", n, r.URL.Query().Get("cursor"))
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-2:2",
				Events: []api.Event{{
					Seq:         2,
					At:          t0.Add(time.Second),
					EventID:     "ep-2:2",
					ProjectName: "demo",
					Kind:        api.EventTaskChanged,
					Type:        api.EventTypeTaskCreated,
					TaskID:      "20261217-b-task",
				}},
			})
		}
	}))
	defer srv.Close()

	code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--limit", "2", "--json")
	if code != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 ndjson lines, got %d: %q", len(lines), stdout)
	}
	var ev1, ev2 api.Event
	if err := json.Unmarshal([]byte(lines[0]), &ev1); err != nil || ev1.EventID != "ep-1:6" {
		t.Fatalf("ev1=%+v err=%v", ev1, err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &ev2); err != nil || ev2.EventID != "ep-2:2" {
		t.Fatalf("ev2=%+v err=%v", ev2, err)
	}
	errLines := strings.Split(strings.TrimSpace(stderr), "\n")
	if len(errLines) != 1 {
		t.Fatalf("want exactly 1 reset notice line (not on bootstrap anchor), got %d: %q", len(errLines), stderr)
	}
	var notice struct {
		Notice struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"notice"`
	}
	if err := json.Unmarshal([]byte(errLines[0]), &notice); err != nil {
		t.Fatalf("notice unmarshal %q: %v", errLines[0], err)
	}
	if notice.Notice.Code != "event_stream_reset" || !strings.Contains(notice.Notice.Message, "ep-2:1") {
		t.Fatalf("unexpected notice: %+v", notice)
	}
}

func TestTailSinceHandoffDedupAndEmptyHeadAndMidReplayEpochChange(t *testing.T) {
	setupIsolatedEnv(t)
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

	t.Run("history deduped into live", func(t *testing.T) {
		var streamCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
				return
			}
			if r.URL.Path == "/api/v1/events/history" {
				writeJSONResponse(w, http.StatusOK, api.EventHistoryPage{
					Epoch:   "ep-s",
					HeadSeq: 3,
					Events: []api.Event{{
						Seq:     3,
						At:      t0,
						EventID: "ep-s:3",
						Kind:    api.EventTaskChanged,
						Type:    api.EventTypeTaskCreated,
						TaskID:  "20261217-t1",
					}},
				})
				return
			}
			streamCalls.Add(1)
			if r.URL.Query().Get("cursor") != "ep-s:3" {
				t.Errorf("live cursor=%q, want ep-s:3", r.URL.Query().Get("cursor"))
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-s:4",
				Events: []api.Event{
					{Seq: 3, At: t0, EventID: "ep-s:3", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, TaskID: "20261217-t1"},
					{Seq: 4, At: t0.Add(time.Second), EventID: "ep-s:4", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, TaskID: "20261217-t1"},
				},
			})
		}))
		defer srv.Close()

		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--since", "2026-12-17T09:00:00Z", "--limit", "2", "--json")
		if code != 0 || stderr != "" {
			t.Fatalf("code=%d stderr=%q", code, stderr)
		}
		lines := strings.Split(strings.TrimSpace(stdout), "\n")
		if len(lines) != 2 {
			t.Fatalf("lines=%d want 2: %q", len(lines), stdout)
		}
		var ev1, ev2 api.Event
		_ = json.Unmarshal([]byte(lines[0]), &ev1)
		_ = json.Unmarshal([]byte(lines[1]), &ev2)
		if ev1.Seq != 3 || ev2.Seq != 4 {
			t.Fatalf("seqs=%d,%d want 3,4", ev1.Seq, ev2.Seq)
		}
	})

	t.Run("empty history head zero hands off cleanly", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
				return
			}
			if r.URL.Path == "/api/v1/events/history" {
				writeJSONResponse(w, http.StatusOK, api.EventHistoryPage{
					Epoch:   "ep-zero",
					HeadSeq: 0,
					Events:  []api.Event{},
				})
				return
			}
			if got := r.URL.Query().Get("cursor"); got != eventstore.FormatCursor("ep-zero", 0) {
				t.Errorf("cursor=%q, want ep-zero:0", got)
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-zero:1",
				Events: []api.Event{{Seq: 1, At: t0, EventID: "ep-zero:1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated}},
			})
		}))
		defer srv.Close()

		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--since", "2026-12-17T09:00:00Z", "--limit", "1", "--json")
		if code != 0 || stderr != "" {
			t.Fatalf("code=%d stderr=%q stdout=%q", code, stderr, stdout)
		}
		if !strings.Contains(stdout, `"event_id":"ep-zero:1"`) {
			t.Fatalf("stdout=%q", stdout)
		}
	})

	t.Run("mid-replay epoch change resets after_seq and replays new epoch", func(t *testing.T) {
		var (
			mu            sync.Mutex
			histCalls     int
			observedAfter []string
			observedSince []string
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
				return
			}
			if r.URL.Path == "/api/v1/events/history" {
				mu.Lock()
				histCalls++
				callNum := histCalls
				afterParam := r.URL.Query().Get("after_seq")
				observedAfter = append(observedAfter, afterParam)
				observedSince = append(observedSince, r.URL.Query().Get("since"))
				mu.Unlock()
				switch callNum {
				case 1:
					writeJSONResponse(w, http.StatusOK, api.EventHistoryPage{
						Epoch:        "ep-old",
						HeadSeq:      10,
						HasMore:      true,
						NextAfterSeq: 5,
						Events:       []api.Event{{Seq: 5, At: t0, EventID: "ep-old:5", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated}},
					})
					return
				case 2:
					if afterParam != "5" {
						t.Errorf("call 2 after_seq=%q, want 5", afterParam)
					}
					writeJSONResponse(w, http.StatusOK, api.EventHistoryPage{
						Epoch:   "ep-new",
						HeadSeq: 2,
						Events:  []api.Event{},
					})
					return
				default:
					if afterParam != "" {
						t.Errorf("call %d after_seq=%q, want empty after epoch reset", callNum, afterParam)
					}
					writeJSONResponse(w, http.StatusOK, api.EventHistoryPage{
						Epoch:   "ep-new",
						HeadSeq: 2,
						Events: []api.Event{
							{Seq: 1, At: t0.Add(time.Second), EventID: "ep-new:1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated},
							{Seq: 2, At: t0.Add(2 * time.Second), EventID: "ep-new:2", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved},
						},
					})
					return
				}
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{Cursor: "ep-new:2", Events: []api.Event{}})
		}))
		defer srv.Close()

		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--since", "2026-12-17T09:00:00Z", "--limit", "3", "--json")
		if code != 0 {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		if !strings.Contains(stderr, `"event_stream_reset"`) {
			t.Fatalf("expected event_stream_reset notice in stderr=%q", stderr)
		}
		mu.Lock()
		gotAfter := slices.Clone(observedAfter)
		gotSince := slices.Clone(observedSince)
		mu.Unlock()
		if !slices.Equal(gotAfter, []string{"", "5", ""}) {
			t.Fatalf("observed after_seq=%v, want [\"\" \"5\" \"\"]", gotAfter)
		}
		for i, s := range gotSince {
			if s != "2026-12-17T09:00:00Z" {
				t.Fatalf("call %d since=%q, want 2026-12-17T09:00:00Z", i+1, s)
			}
		}
		lines := strings.Split(strings.TrimSpace(stdout), "\n")
		if len(lines) != 3 {
			t.Fatalf("want 3 events, got %d: %q", len(lines), stdout)
		}
		if !strings.Contains(lines[0], `"ep-old:5"`) || !strings.Contains(lines[1], `"ep-new:1"`) || !strings.Contains(lines[2], `"ep-new:2"`) {
			t.Fatalf("unexpected event order/content:\n%s", stdout)
		}
	})
}

func TestTailDefensiveClientSideFiltering(t *testing.T) {
	setupIsolatedEnv(t)
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" {
			writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
			return
		}
		writeJSONResponse(w, http.StatusOK, api.EventPage{
			Cursor: "ep-f:4",
			Events: []api.Event{
				{Seq: 2, At: t0, EventID: "ep-f:2", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, TaskID: "other-task", GroupID: "grp-1"},
				{Seq: 3, At: t0, EventID: "ep-f:3", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, TaskID: "target-task", GroupID: "other-grp"},
				{Seq: 4, At: t0, EventID: "ep-f:4", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, TaskID: "target-task", GroupID: "grp-1"},
			},
		})
	}))
	defer srv.Close()

	code, stdout, stderr := runEvents(t,
		"tail", "--server", srv.URL, "--all-projects",
		"--cursor", "ep-f:1",
		"--task", "target-task",

		"--type", "task.moved",
		"--limit", "1",
		"--json",
	)
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `"ep-f:4"`) {
		t.Fatalf("expected only ep-f:4 after client-side defensive filtering, got %q", stdout)
	}
}

func TestTailSilentReconnectBackoffAndHardError(t *testing.T) {
	setupIsolatedEnv(t)
	oldInit, oldMax := initialReconnectBackoff, maxReconnectBackoff
	initialReconnectBackoff = 10 * time.Millisecond
	maxReconnectBackoff = 40 * time.Millisecond
	t.Cleanup(func() {
		initialReconnectBackoff = oldInit
		maxReconnectBackoff = oldMax
	})

	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

	t.Run("transient transport errors recover silently", func(t *testing.T) {
		var streamCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
				return
			}
			n := streamCalls.Add(1)
			if n <= 2 {
				if hj, ok := w.(http.Hijacker); ok {
					conn, _, err := hj.Hijack()
					if err == nil {
						_ = conn.Close()
						return
					}
				}
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-r:2",
				Events: []api.Event{{Seq: 2, At: t0, EventID: "ep-r:2", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved}},
			})
		}))
		defer srv.Close()

		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--cursor", "ep-r:1", "--limit", "1", "--json")
		if code != 0 {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		if stderr != "" {
			t.Fatalf("transient reconnect should stay silent, got stderr=%q", stderr)
		}
		if !strings.Contains(stdout, `"ep-r:2"`) {
			t.Fatalf("stdout=%q", stdout)
		}
	})

	t.Run("non-transient 403 fails immediately", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
				return
			}
			writeJSONResponse(w, http.StatusForbidden, api.Error{Code: api.CodeForbidden, Message: "denied"})
		}))
		defer srv.Close()

		code, _, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--cursor", "ep-r:1", "--json")
		if code != 1 {
			t.Fatalf("code=%d, want 1; stderr=%q", code, stderr)
		}
		if !strings.Contains(stderr, `"code":"forbidden"`) {
			t.Fatalf("stderr=%q", stderr)
		}
	})
}

func TestTailTimeoutAndSignalCancellation(t *testing.T) {
	setupIsolatedEnv(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" {
			writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
			return
		}
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()

	t.Run("timeout with limit exits 3 with timeout code", func(t *testing.T) {
		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--cursor", "ep-t:1", "--limit", "2", "--timeout", "1", "--json")
		if code != 3 {
			t.Fatalf("code=%d, want 3; stdout=%q stderr=%q", code, stdout, stderr)
		}
		var payload struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(stderr)), &payload); err != nil {
			t.Fatalf("stderr=%q err=%v", stderr, err)
		}
		if payload.Error.Code != "timeout" {
			t.Fatalf("error.code=%q, want timeout", payload.Error.Code)
		}
	})

	t.Run("timeout without limit exits 0", func(t *testing.T) {
		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--cursor", "ep-t:1", "--timeout", "1", "--json")
		if code != 0 || stdout != "" || stderr != "" {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
	})

	t.Run("signal cancellation exits 0", func(t *testing.T) {
		prev := tailSignalContext
		t.Cleanup(func() { tailSignalContext = prev })
		tailSignalContext = func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(120*time.Millisecond, cancel)
			return ctx, cancel
		}

		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--cursor", "ep-t:1", "--limit", "5", "--json")
		if code != 0 || stdout != "" || stderr != "" {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
	})
}

func TestTailTransientRecoveryInAnchorAndHistory(t *testing.T) {
	setupIsolatedEnv(t)
	oldInit, oldMax := initialReconnectBackoff, maxReconnectBackoff
	initialReconnectBackoff = 10 * time.Millisecond
	maxReconnectBackoff = 40 * time.Millisecond
	t.Cleanup(func() {
		initialReconnectBackoff = oldInit
		maxReconnectBackoff = oldMax
	})

	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

	t.Run("initial live head anchor recovers from transient errors", func(t *testing.T) {
		var (
			mu          sync.Mutex
			anchorTries int
			seenParams  []string
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
				return
			}
			cur := r.URL.Query().Get("cursor")
			if cur == "" {
				mu.Lock()
				anchorTries++
				tryNum := anchorTries
				seenParams = append(seenParams, r.URL.RawQuery)
				mu.Unlock()
				if tryNum <= 2 {
					writeJSONResponse(w, http.StatusServiceUnavailable, api.Error{Code: api.CodeNotReady, Message: "recovering"})
					return
				}
				writeJSONResponse(w, http.StatusOK, api.EventPage{Cursor: "ep-a:5", Reset: true, Events: []api.Event{}})
				return
			}
			if cur != "ep-a:5" {
				t.Errorf("live cursor=%q, want ep-a:5", cur)
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-a:6",
				Events: []api.Event{{Seq: 6, At: t0, EventID: "ep-a:6", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, TaskID: "t-anchor"}},
			})
		}))
		defer srv.Close()

		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--task", "t-anchor", "--type", "task.moved", "--limit", "1", "--json")
		if code != 0 || stderr != "" {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		if !strings.Contains(stdout, `"ep-a:6"`) {
			t.Fatalf("stdout=%q", stdout)
		}
		mu.Lock()
		tries := anchorTries
		params := slices.Clone(seenParams)
		mu.Unlock()
		if tries != 3 {
			t.Fatalf("anchorTries=%d, want 3", tries)
		}
		for i, q := range params {
			if !strings.Contains(q, "task_id=t-anchor") || !strings.Contains(q, "types=task.moved") || !strings.Contains(q, "limit=1") {
				t.Fatalf("anchor retry %d lost params: %q", i+1, q)
			}
		}
	})

	t.Run("since history pages recover from transient errors preserving params", func(t *testing.T) {
		var (
			mu          sync.Mutex
			page1Tries  int
			page2Tries  int
			page2Params []string
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
				return
			}
			if r.URL.Path == "/api/v1/events/history" {
				after := r.URL.Query().Get("after_seq")
				if after == "" {
					mu.Lock()
					page1Tries++
					tryNum := page1Tries
					mu.Unlock()
					if tryNum == 1 {
						w.WriteHeader(http.StatusBadGateway)
						return
					}
					writeJSONResponse(w, http.StatusOK, api.EventHistoryPage{
						Epoch:        "ep-h",
						HeadSeq:      10,
						HasMore:      true,
						NextAfterSeq: 5,
						Events:       []api.Event{{Seq: 5, At: t0, EventID: "ep-h:5", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, TaskID: "t-hist"}},
					})
					return
				}
				mu.Lock()
				page2Tries++
				tryNum := page2Tries
				page2Params = append(page2Params, r.URL.RawQuery)
				mu.Unlock()
				if tryNum <= 2 {
					if hj, ok := w.(http.Hijacker); ok {
						conn, _, err := hj.Hijack()
						if err == nil {
							_ = conn.Close()
							return
						}
					}
					w.WriteHeader(http.StatusGatewayTimeout)
					return
				}
				writeJSONResponse(w, http.StatusOK, api.EventHistoryPage{
					Epoch:   "ep-h",
					HeadSeq: 10,
					Events:  []api.Event{{Seq: 10, At: t0.Add(time.Second), EventID: "ep-h:10", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, TaskID: "t-hist"}},
				})
				return
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-h:11",
				Events: []api.Event{{Seq: 11, At: t0.Add(2 * time.Second), EventID: "ep-h:11", Kind: api.EventTaskChanged, Type: api.EventTypeTaskAssigned, TaskID: "t-hist"}},
			})
		}))
		defer srv.Close()

		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--since", "2026-12-17T09:00:00Z", "--task", "t-hist", "--type", "task.*", "--limit", "3", "--json")
		if code != 0 || stderr != "" {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		lines := strings.Split(strings.TrimSpace(stdout), "\n")
		if len(lines) != 3 || !strings.Contains(lines[0], `"ep-h:5"`) || !strings.Contains(lines[1], `"ep-h:10"`) || !strings.Contains(lines[2], `"ep-h:11"`) {
			t.Fatalf("unexpected events:\n%s", stdout)
		}
		mu.Lock()
		p1, p2, params := page1Tries, page2Tries, slices.Clone(page2Params)
		mu.Unlock()
		if p1 != 2 || p2 != 3 {
			t.Fatalf("page1Tries=%d page2Tries=%d, want 2 and 3", p1, p2)
		}
		for i, q := range params {
			if !strings.Contains(q, "after_seq=5") || !strings.Contains(q, "since=2026-12-17T09%3A00%3A00Z") || !strings.Contains(q, "task_id=t-hist") {
				t.Fatalf("page2 retry %d lost params: %q", i+1, q)
			}
		}
	})
}

func TestTailUntrustedTLSFailsImmediatelyWithDiagnostic(t *testing.T) {
	setupIsolatedEnv(t)
	oldInit, oldMax := initialReconnectBackoff, maxReconnectBackoff
	initialReconnectBackoff = 10 * time.Millisecond
	maxReconnectBackoff = 40 * time.Millisecond
	t.Cleanup(func() {
		initialReconnectBackoff = oldInit
		maxReconnectBackoff = oldMax
	})

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
	}))
	defer tlsSrv.Close()

	cases := []struct {
		name    string
		args    []string
		bounded bool
	}{
		{
			name:    "initial anchor without timeout",
			args:    []string{"tail", "--server", tlsSrv.URL, "--all-projects", "--json"},
			bounded: true,
		},
		{
			name: "initial anchor with timeout only",
			args: []string{"tail", "--server", tlsSrv.URL, "--all-projects", "--timeout", "5", "--json"},
		},
		{
			name: "since replay with timeout only",
			args: []string{"tail", "--server", tlsSrv.URL, "--all-projects", "--since", "2026-12-17T09:00:00Z", "--timeout", "5", "--json"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var (
				code    int
				stdout  string
				stderr  string
				elapsed time.Duration
			)
			if tc.bounded {
				res := runEventsBounded(t, 5*time.Second, tc.args...)
				if res.timedOut {
					t.Fatalf("bounded events subprocess timed out after %v: %v (stdout=%q stderr=%q)", res.elapsed, res.err, res.stdout, res.stderr)
				}
				if res.err != nil {
					t.Fatalf("bounded events subprocess failed: %v (stdout=%q stderr=%q)", res.err, res.stdout, res.stderr)
				}
				if !res.reaped {
					t.Fatalf("expected bounded events subprocess to be reaped")
				}
				code, stdout, stderr, elapsed = res.code, res.stdout, res.stderr, res.elapsed
			} else {
				started := time.Now()
				code, stdout, stderr = runEvents(t, tc.args...)
				elapsed = time.Since(started)
			}
			if code != 1 {
				t.Fatalf("code=%d, want 1; stdout=%q stderr=%q", code, stdout, stderr)
			}
			if stdout != "" {
				t.Fatalf("unexpected stdout=%q", stdout)
			}
			if elapsed >= 3*time.Second {
				t.Fatalf("expected immediate TLS failure, took %v", elapsed)
			}
			var payload struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(strings.TrimSpace(stderr)), &payload); err != nil {
				t.Fatalf("invalid json error %q: %v", stderr, err)
			}
			if payload.Error.Code != "unreachable" {
				t.Fatalf("error.code=%q, want unreachable; stderr=%q", payload.Error.Code, stderr)
			}
			if !strings.Contains(payload.Error.Message, "certificate") && !strings.Contains(payload.Error.Message, "x509") {
				t.Fatalf("expected TLS certificate diagnostic in message, got %q", payload.Error.Message)
			}
		})
	}

	t.Run("independent timeout reaps blocking subprocess without timeout", func(t *testing.T) {
		entered := make(chan struct{})
		markEntered := sync.OnceFunc(func() { close(entered) })
		connCanceled := make(chan struct{})
		markCanceled := sync.OnceFunc(func() { close(connCanceled) })
		releaseBlock := make(chan struct{})
		closeBlock := sync.OnceFunc(func() { close(releaseBlock) })

		blockingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
				return
			}
			markEntered()
			select {
			case <-r.Context().Done():
				markCanceled()
			case <-releaseBlock:
			}
		}))
		t.Cleanup(blockingSrv.Close)
		t.Cleanup(closeBlock)

		res := runEventsBounded(t, 1200*time.Millisecond, "tail", "--server", blockingSrv.URL, "--all-projects", "--json")
		if !res.timedOut {
			t.Fatalf("expected subprocess timeout, got code=%d elapsed=%v err=%v stdout=%q stderr=%q", res.code, res.elapsed, res.err, res.stdout, res.stderr)
		}
		if !errors.Is(res.err, errEventsSubprocessTimeout) {
			t.Fatalf("expected timeout sentinel error, got %v", res.err)
		}
		if !res.reaped {
			t.Fatalf("expected timed-out subprocess to be reaped")
		}
		if res.elapsed >= 5*time.Second {
			t.Fatalf("bounded timeout took too long: %v", res.elapsed)
		}
		select {
		case <-entered:
		default:
			t.Fatal("blocking server did not receive initial anchor request before timeout")
		}
		select {
		case <-connCanceled:
		case <-time.After(2 * time.Second):
			t.Fatal("blocking server request context was not canceled after subprocess kill")
		}
	})
}
