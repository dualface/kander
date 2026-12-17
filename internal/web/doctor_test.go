package web

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type doctorFake struct {
	Backend
	run func(ctx context.Context, show func(level, section, text string)) doctorOutcome
}

func (d *doctorFake) StreamDoctor(ctx context.Context, show func(level, section, text string)) doctorOutcome {
	return d.run(ctx, show)
}

func newDoctorHarness(t *testing.T, run func(ctx context.Context, show func(level, section, text string)) doctorOutcome) *harness {
	t.Helper()
	h := newHarnessWrapped(t, func(b *fakeBackend) Backend { return &doctorFake{Backend: b, run: run} })
	h.login()
	t.Cleanup(func() {
		h.cancel()
		waitDoctorGroup(t, &h.web.doctor().wg)
	})
	return h
}

func waitDoctorGroup(t *testing.T, wg *sync.WaitGroup) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("doctor goroutine did not exit")
	}
}

type doctorFrame struct {
	event string
	id    string
	data  string
}

func openDoctorStream(t *testing.T, h *harness, ctx context.Context, run string, lastID string) (*http.Response, <-chan doctorFrame) {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, h.server.URL+"/api/doctor/stream/"+run, nil)
	if err != nil {
		t.Fatal(err)
	}
	if lastID != "" {
		request.Header.Set("Last-Event-ID", lastID)
	}
	client := &http.Client{Jar: h.client.Jar}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	frames := make(chan doctorFrame, 64)
	go func() {
		defer close(frames)
		defer response.Body.Close()
		scanner := bufio.NewScanner(response.Body)
		var frame doctorFrame
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case line == "":
				if frame.event != "" {
					frames <- frame
				}
				frame = doctorFrame{}
			case strings.HasPrefix(line, "event: "):
				frame.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "id: "):
				frame.id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "data: "):
				frame.data = strings.TrimPrefix(line, "data: ")
			}
		}
	}()
	return response, frames
}

func nextDoctorFrame(t *testing.T, frames <-chan doctorFrame) doctorFrame {
	t.Helper()
	select {
	case frame, ok := <-frames:
		if !ok {
			t.Fatal("stream closed")
		}
		return frame
	case <-time.After(5 * time.Second):
		t.Fatal("no frame")
	}
	return doctorFrame{}
}

func startDoctor(t *testing.T, h *harness) string {
	t.Helper()
	response := h.post("/api/doctor/run", "{}")
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("run status = %d", response.StatusCode)
	}
	var body doctorRunResponse
	if err := decodeJSON(response, &body); err != nil {
		t.Fatal(err)
	}
	if body.RunID == "" {
		t.Fatal("no run id")
	}
	return body.RunID
}

func waitDoctorLines(t *testing.T, h *harness, id string, count int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if run := h.web.doctor().lookup(id); run != nil && len(run.view(0).lines) >= count {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("run did not produce %d lines", count)
}

func decodeDoctorFrame[T any](t *testing.T, frame doctorFrame) T {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(frame.data), &value); err != nil {
		t.Fatalf("frame %q: %v", frame.data, err)
	}
	return value
}

func TestDoctorStreamsLinesInOrderAndDone(t *testing.T) {
	h := newDoctorHarness(t, func(_ context.Context, show func(level, section, text string)) doctorOutcome {
		show("note", "header", "kander doctor  v")
		show("ok", "services", "  ✓ worker \x1b[32mrunning\x1b[0m")
		show("warn", "environment", "  ! token=abc123secret leaked\ttab")
		show("action", "environment", "Authorization: Bearer abcdefghijklmnop")
		show("ok", "result", "ready")
		return doctorOutcome{Healthy: true}
	})
	id := startDoctor(t, h)
	response, frames := openDoctorStream(t, h, context.Background(), id, "")
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream = %d %s", response.StatusCode, response.Header.Get("Content-Type"))
	}
	var lines []doctorLine
	var done doctorDone
	for {
		frame := nextDoctorFrame(t, frames)
		if frame.event == "done" {
			done = decodeDoctorFrame[doctorDone](t, frame)
			break
		}
		if frame.event != "line" {
			t.Fatalf("unexpected event %q", frame.event)
		}
		line := decodeDoctorFrame[doctorLine](t, frame)
		if frame.id != "" && frame.id != doctorItoa(line.Seq) {
			t.Fatalf("id %q seq %d", frame.id, line.Seq)
		}
		lines = append(lines, line)
	}
	if len(lines) != 5 {
		t.Fatalf("lines = %+v", lines)
	}
	for index, line := range lines {
		if line.Seq != index+1 {
			t.Fatalf("seq order: %+v", lines)
		}
	}
	if lines[0].Section != "header" || lines[1].Section != "services" || lines[1].Level != "ok" {
		t.Fatalf("fields: %+v", lines[:2])
	}
	if lines[1].Text != "  ✓ worker running" {
		t.Fatalf("ansi not stripped: %q", lines[1].Text)
	}
	if strings.Contains(lines[2].Text, "abc123secret") || strings.Contains(lines[2].Text, "\t") || !strings.Contains(lines[2].Text, "token=***") {
		t.Fatalf("secret or tab kept: %q", lines[2].Text)
	}
	if strings.Contains(lines[3].Text, "abcdefghijklmnop") {
		t.Fatalf("bearer kept: %q", lines[3].Text)
	}
	if !done.Healthy || done.Canceled || done.Summary.Lines != 5 || done.Summary.OK != 2 || done.Summary.Warnings != 1 || done.Summary.Actions != 1 || done.Summary.Conclusion != "ready" {
		t.Fatalf("done = %+v", done)
	}
}

func doctorItoa(value int) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func TestDoctorSecondRunWhileActiveIs409(t *testing.T) {
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	h := newDoctorHarness(t, func(ctx context.Context, show func(level, section, text string)) doctorOutcome {
		show("info", "header", "start")
		select {
		case <-gate:
		case <-ctx.Done():
		}
		return doctorOutcome{Healthy: true}
	})
	id := startDoctor(t, h)
	second := h.post("/api/doctor/run", "{}")
	if second.StatusCode != http.StatusConflict || errorCode(t, second) != "doctor_running" {
		t.Fatalf("second run status = %d", second.StatusCode)
	}
	response, frames := openDoctorStream(t, h, context.Background(), id, "")
	defer response.Body.Close()
	nextDoctorFrame(t, frames)
	release()
	for {
		if nextDoctorFrame(t, frames).event == "done" {
			break
		}
	}
	third := h.post("/api/doctor/run", "{}")
	defer third.Body.Close()
	if third.StatusCode != http.StatusOK {
		t.Fatalf("run after finish = %d", third.StatusCode)
	}
}

func TestDoctorClientDisconnectCancelsAndReleasesSlot(t *testing.T) {
	started := make(chan struct{})
	returned := make(chan error, 1)
	var runs int
	var mu sync.Mutex
	h := newDoctorHarness(t, func(ctx context.Context, show func(level, section, text string)) doctorOutcome {
		mu.Lock()
		runs++
		first := runs == 1
		mu.Unlock()
		if !first {
			return doctorOutcome{Healthy: true}
		}
		show("info", "header", "start")
		close(started)
		<-ctx.Done()
		show("info", "header", "after cancel")
		returned <- ctx.Err()
		return doctorOutcome{}
	})
	id := startDoctor(t, h)
	ctx, cancel := context.WithCancel(context.Background())
	response, frames := openDoctorStream(t, h, ctx, id, "")
	defer response.Body.Close()
	nextDoctorFrame(t, frames)
	<-started
	cancel()
	select {
	case err := <-returned:
		if err == nil {
			t.Fatal("run context was not canceled")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run kept going after the client disconnected")
	}
	waitDoctorGroup(t, &h.web.doctor().wg)
	run := h.web.doctor().lookup(id)
	if lines := run.view(0).lines; len(lines) != 1 {
		t.Fatalf("a line was forwarded after cancel: %+v", lines)
	}
	if view := run.view(0); view.done == nil || !view.done.Canceled || view.done.Healthy {
		t.Fatalf("done = %+v", view.done)
	}
	next := h.post("/api/doctor/run", "{}")
	defer next.Body.Close()
	if next.StatusCode != http.StatusOK {
		t.Fatalf("slot not released: %d", next.StatusCode)
	}
}

func TestDoctorLateAttachReplaysAndResumes(t *testing.T) {
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	h := newDoctorHarness(t, func(ctx context.Context, show func(level, section, text string)) doctorOutcome {
		show("info", "header", "one")
		show("ok", "services", "two")
		select {
		case <-gate:
		case <-ctx.Done():
		}
		show("ok", "agents", "three")
		return doctorOutcome{Healthy: true}
	})
	id := startDoctor(t, h)
	waitDoctorLines(t, h, id, 2)
	response, frames := openDoctorStream(t, h, context.Background(), id, "")
	first := decodeDoctorFrame[doctorLine](t, nextDoctorFrame(t, frames))
	second := decodeDoctorFrame[doctorLine](t, nextDoctorFrame(t, frames))
	if first.Text != "one" || second.Text != "two" {
		t.Fatalf("replay = %+v %+v", first, second)
	}
	release()
	third := decodeDoctorFrame[doctorLine](t, nextDoctorFrame(t, frames))
	if third.Text != "three" || third.Seq != 3 {
		t.Fatalf("live line = %+v", third)
	}
	if nextDoctorFrame(t, frames).event != "done" {
		t.Fatal("no done")
	}
	response.Body.Close()

	resumed, resumedFrames := openDoctorStream(t, h, context.Background(), id, "2")
	defer resumed.Body.Close()
	only := decodeDoctorFrame[doctorLine](t, nextDoctorFrame(t, resumedFrames))
	if only.Seq != 3 {
		t.Fatalf("resume from 2 replayed %+v", only)
	}
	if nextDoctorFrame(t, resumedFrames).event != "done" {
		t.Fatal("resume without done")
	}
}

func TestDoctorUnknownRunIs404(t *testing.T) {
	h := newDoctorHarness(t, func(context.Context, func(level, section, text string)) doctorOutcome { return doctorOutcome{} })
	response := h.do(http.MethodGet, "/api/doctor/stream/deadbeef", "", nil)
	if response.StatusCode != http.StatusNotFound || errorCode(t, response) != "not_found" {
		t.Fatalf("status = %d", response.StatusCode)
	}
	id := startDoctor(t, h)
	waitDoctorLines(t, h, id, 0)
	h.web.doctor().wg.Wait()
	startDoctor(t, h)
	h.web.doctor().wg.Wait()
	replaced := h.do(http.MethodGet, "/api/doctor/stream/"+id, "", nil)
	if replaced.StatusCode != http.StatusNotFound {
		t.Fatalf("replaced run status = %d", replaced.StatusCode)
	}
	replaced.Body.Close()
}

func TestDoctorServerShutdownEndsStreamAndRun(t *testing.T) {
	returned := make(chan struct{})
	h := newDoctorHarness(t, func(ctx context.Context, show func(level, section, text string)) doctorOutcome {
		show("info", "header", "start")
		<-ctx.Done()
		close(returned)
		return doctorOutcome{}
	})
	id := startDoctor(t, h)
	response, frames := openDoctorStream(t, h, context.Background(), id, "")
	defer response.Body.Close()
	nextDoctorFrame(t, frames)
	h.cancel()
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("run survived the server shutdown")
	}
	select {
	case _, open := <-frames:
		for open {
			select {
			case _, open = <-frames:
			case <-time.After(5 * time.Second):
				t.Fatal("stream stayed open")
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stream stayed open")
	}
	refused := h.post("/api/doctor/run", "{}")
	if refused.StatusCode != http.StatusServiceUnavailable || errorCode(t, refused) != "shutting_down" {
		t.Fatalf("run after shutdown = %d", refused.StatusCode)
	}
}

func TestDoctorRunNeverAttachedIsCanceled(t *testing.T) {
	old := doctorAttachGrace
	doctorAttachGrace = 20 * time.Millisecond
	t.Cleanup(func() { doctorAttachGrace = old })
	returned := make(chan struct{})
	h := newDoctorHarness(t, func(ctx context.Context, _ func(level, section, text string)) doctorOutcome {
		<-ctx.Done()
		close(returned)
		return doctorOutcome{}
	})
	startDoctor(t, h)
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("orphaned run was not canceled")
	}
}

func TestDoctorUnavailableWithoutBackendSupport(t *testing.T) {
	h := newHarness(t)
	h.login()
	response := h.post("/api/doctor/run", "{}")
	if response.StatusCode != http.StatusNotImplemented || errorCode(t, response) != "not_available" {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

func TestDoctorRoutesAreGuarded(t *testing.T) {
	h := newDoctorHarness(t, func(context.Context, func(level, section, text string)) doctorOutcome { return doctorOutcome{} })
	anonymous := &http.Client{Timeout: 5 * time.Second}
	for _, path := range []string{"/api/doctor/stream/x"} {
		request, _ := http.NewRequest(http.MethodGet, h.server.URL+path, nil)
		response, err := anonymous.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusUnauthorized {
			t.Fatalf("anonymous stream = %d", response.StatusCode)
		}
	}
	request, _ := http.NewRequest(http.MethodPost, h.server.URL+"/api/doctor/run", strings.NewReader("{}"))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", h.server.URL)
	request.Header.Set(csrfHeader, h.guard.csrfToken)
	response, err := anonymous.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous run = %d", response.StatusCode)
	}
	noCSRF := h.do(http.MethodPost, "/api/doctor/run", "{}", map[string]string{"Content-Type": "application/json", "Origin": h.server.URL})
	if noCSRF.StatusCode != http.StatusForbidden || errorCode(t, noCSRF) != "csrf" {
		t.Fatalf("missing csrf = %d", noCSRF.StatusCode)
	}
	foreign := h.do(http.MethodPost, "/api/doctor/run", "{}", map[string]string{"Content-Type": "application/json", "Origin": "http://evil.example", csrfHeader: h.guard.csrfToken})
	if foreign.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign origin = %d", foreign.StatusCode)
	}
	foreign.Body.Close()
}

func TestSanitizeDoctorText(t *testing.T) {
	cases := map[string]string{
		"\x1b[1;31mred\x1b[0m":              "red",
		"a\x07b\x00c":                       "abc",
		"\x1b]0;title\x07shown":             "shown",
		"  keep  indent  ":                  "  keep  indent",
		"line\r\nbreak":                     "linebreak",
		"password: hunter2":                 "password: ***",
		"GITHUB_TOKEN=ghp_abcdefghijklmnop": "GITHUB_TOKEN=***",
	}
	for input, want := range cases {
		if got := sanitizeDoctorText(input); got != want {
			t.Errorf("sanitize(%q) = %q, want %q", input, got, want)
		}
	}
	long := strings.Repeat("x", doctorMaxText+10)
	if got := []rune(sanitizeDoctorText(long)); len(got) != doctorMaxText+1 {
		t.Errorf("long text kept %d runes", len(got))
	}
}

func TestDoctorLineCapMarksTruncation(t *testing.T) {
	h := newDoctorHarness(t, func(_ context.Context, show func(level, section, text string)) doctorOutcome {
		for i := 0; i < doctorMaxLines+10; i++ {
			show("info", "header", "x")
		}
		return doctorOutcome{Healthy: true}
	})
	id := startDoctor(t, h)
	h.web.doctor().wg.Wait()
	view := h.web.doctor().lookup(id).view(0)
	if len(view.lines) != doctorMaxLines || view.done == nil || !view.done.Summary.Truncated {
		t.Fatalf("lines=%d done=%+v", len(view.lines), view.done)
	}
}
