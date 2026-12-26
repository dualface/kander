package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) waitContains(t *testing.T, text string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(b.String(), text) {
		testassert.False(t, time.Now().After(deadline), "stderr never held %q:\n%s", text, b.String())

		time.Sleep(5 * time.Millisecond)
	}
}

func TestImportReporterWritesPlainLinesWithoutATerminal(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	r := newImportReporter(&out, false)
	testassert.False(t, r.Seen(), "nothing was reported yet")

	r.Report(api.ImportProgress{Phase: api.ImportPhaseLock})
	testassert.False(t, !r.Seen() || r.PastCopy(), "a report was seen and the copy has not finished")

	r.Report(api.ImportProgress{Phase: api.ImportPhaseCopy, Total: 10, TotalBytes: 2048})
	r.Report(api.ImportProgress{Phase: api.ImportPhaseCopy, Done: 1, Total: 10, Bytes: 100, TotalBytes: 2048})
	r.Report(api.ImportProgress{Phase: api.ImportPhaseVerify})
	r.Notice("done")
	r.Finish()
	testassert.False(t, strings.ContainsAny(out.String(), "\r\x1b"), "control characters in %q", out.String())

	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	want := []string{config.Text("server.import_progress_lock"), config.Text("server.import_progress_copy", 0, 10, "0 B", "2.0 KB"), config.Text("server.import_progress_verify"), "done"}
	testassert.Eq(t, strings.Join(lines, "|"), strings.Join(want, "|"), "lines:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	testassert.True(t, r.PastCopy(), "verify is past the copy")
}

func TestImportReporterRewritesOneLineOnATerminal(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	r := newImportReporter(&out, true)
	r.Report(api.ImportProgress{Phase: api.ImportPhaseScan, Done: 1000, Total: 20000})
	r.Report(api.ImportProgress{Phase: api.ImportPhaseCheck})
	testassert.NoErr(t, testassert.ErrOf(r.Write([]byte("log line\n"))))

	r.Notice("cancelled")
	r.Finish()
	got := out.String()
	testassert.False(t, strings.Count(got, "\n") != 3 || strings.Count(got, "\r") != 2 || !strings.Contains(got, "\nlog line\n"), "two status rewrites, then a log line and a notice on their own lines: %q", got)

	short := config.Text("server.import_progress_check")
	long := config.Text("server.import_progress_scan_count", 1000, 20000)
	testassert.Contains(t, got, "\r"+short+strings.Repeat(" ", len([]rune(long))-len([]rune(short))), "the shorter text must cover the longer one: %q", got)
	testassert.Eq(t, r.PastCopy(), true, "check is past the copy")
}

func TestFormatImportBytes(t *testing.T) {
	t.Parallel()
	for in, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KB", 3 << 20: "3.0 MB", 5 << 30: "5.0 GB"} {
		if got := formatImportBytes(in); got != want {
			t.Fatalf("%d: %q want %q", in, got, want)
		}
	}
}

func runImportCommand(t *testing.T, dir, source string, signals chan os.Signal) (code int, stdout, stderr *syncBuffer) {
	t.Helper()
	stdout, stderr = &syncBuffer{}, &syncBuffer{}
	code = runImportCommandForTest(importOptions{data: dir, name: "demo", from: source}, stdout, stderr, false, signals)
	return code, stdout, stderr
}

func TestImportCommandPrintsProgressOnStderrAndOnlyTheResultOnStdout(t *testing.T) {
	t.Parallel()
	source := v1Board(t)
	stripSize(t, source)
	code, stdout, stderr := runImportCommand(t, FastTempDir(t), source, make(chan os.Signal, 1))
	testassert.Eq(t, code, 0, "exit %d:\n%s", code, stderr.String())

	var result api.ImportResult
	decoder := json.NewDecoder(strings.NewReader(stdout.String()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil || decoder.More() || result.Tasks != 2 || len(result.DefaultedSize) != 2 {
		t.Fatalf("stdout is one JSON result: %q %v", stdout.String(), err)
	}
	testassert.NotContains(t, stderr.String(), "\r", "carriage return on a stream that is not a terminal: %q", stderr.String())

	copyLine := strings.SplitN(config.Text("server.import_progress_copy", 0, 0, "", ""), "0", 2)[0]
	last := -1
	for _, text := range []string{config.Text("server.import_progress_lock"), config.Text("server.import_progress_scan"), copyLine, config.Text("server.import_progress_verify"), config.Text("server.import_progress_check"), config.Text("server.import_progress_publish")} {
		at := strings.Index(stderr.String(), text)
		testassert.False(t, at <= last, "%q is missing or out of order in:\n%s", text, stderr.String())

		last = at
	}
}

func pauseOffline(t *testing.T, step string, onReach func()) {
	t.Helper()
	previous := importOpen
	t.Cleanup(func() { importOpen = previous })
	importOpen = func(o Options) (*Server, error) {
		s, err := Open(o)
		if err != nil {
			return nil, err
		}
		fired := false
		s.importFault = func(current string) error {
			if current == step && !fired {
				fired = true
				onReach()
			}
			return nil
		}
		return s, nil
	}
}

func TestImportCommandCancelsAnOfflineImportBeforeTheCopyEnds(t *testing.T) {
	source := v1Board(t)
	dir := FastTempDir(t)
	signals := make(chan os.Signal, 1)
	stderr := &syncBuffer{}
	pauseOffline(t, "copying", func() {
		signals <- os.Interrupt
		stderr.waitContains(t, config.Text("server.import_interrupt_cancelling"))
	})
	stdout := &syncBuffer{}
	code := runImportCommandForTest(importOptions{data: dir, name: "demo", from: source}, stdout, stderr, false, signals)
	testassert.False(t, code != 130 || stdout.String() != "", "exit %d stdout %q\n%s", code, stdout.String(), stderr.String())
	testassert.Contains(t, stderr.String(), config.Text("server.import_cancelled"), "stderr:\n%s", stderr.String())

	s, err := Open(Options{DataDir: dir})
	testassert.NoErr(t, err)

	defer s.Close()
	if info, err := s.projectByName("demo"); err == nil {
		p, _ := s.project(info.ID)
		if view := loadProjectBoard(t, p); len(view.Entries) != 0 {
			t.Fatalf("a cancelled import published: %+v", view.Entries)
		}
	}
}

func TestImportCommandFinishesAnOfflineImportInterruptedAfterTheCopy(t *testing.T) {
	source := v1Board(t)
	signals := make(chan os.Signal, 1)
	stderr := &syncBuffer{}
	pauseOffline(t, "prepared", func() {
		signals <- os.Interrupt
		stderr.waitContains(t, config.Text("server.import_interrupt_finishing"))
	})
	stdout := &syncBuffer{}
	code := runImportCommandForTest(importOptions{data: FastTempDir(t), name: "demo", from: source}, stdout, stderr, false, signals)
	var result api.ImportResult
	testassert.False(t, code != 0 || json.Unmarshal([]byte(stdout.String()), &result) != nil || result.Tasks != 2, "exit %d stdout %q\n%s", code, stdout.String(), stderr.String())
	testassert.NotContains(t, stderr.String(), config.Text("server.import_cancelled"), "the import was not cancelled:\n%s", stderr.String())
}

func onlineServer(t *testing.T, dir string) (*Server, *httptest.Server, func() context.Context) {
	t.Helper()
	s, err := Open(Options{DataDir: dir})
	testassert.NoErr(t, err)

	var mu sync.Mutex
	var request context.Context
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/server/import" {
			mu.Lock()
			request = r.Context()
			mu.Unlock()
		}
		s.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(func() { h.Close(); s.Close() })
	useImportTarget(t, h.URL)
	return s, h, func() context.Context {
		mu.Lock()
		defer mu.Unlock()
		return request
	}
}

func TestImportCommandCancelsAnOnlineImportBeforeTheCopyEnds(t *testing.T) {
	source := v1Board(t)
	dir := FastTempDir(t)
	s, _, requestContext := onlineServer(t, dir)
	reached := make(chan struct{})
	fired := false
	s.importFault = func(step string) error {
		if step == "copying" && !fired {
			fired = true
			close(reached)

			<-requestContext().Done()
		}
		return nil
	}
	signals := make(chan os.Signal, 1)
	go func() {
		<-reached
		signals <- os.Interrupt
	}()
	stdout, stderr := &syncBuffer{}, &syncBuffer{}
	code := runImportCommandForTest(importOptions{data: dir, name: "demo", from: source}, stdout, stderr, false, signals)
	testassert.False(t, code != 130 || stdout.String() != "" || !strings.Contains(stderr.String(), config.Text("server.import_cancelled")) || strings.Contains(stderr.String(), config.Text("server.import_cancelled_late")), "exit %d stdout %q\n%s", code, stdout.String(), stderr.String())

	p, _ := s.project(mustProject(t, s, "demo"))
	waitFor(t, importSettled(p), "the server to end the cancelled import")
	if view := loadProjectBoard(t, p); len(view.Entries) != 0 {
		t.Fatalf("a cancelled import published: %+v", view.Entries)
	}
}

func importSettled(p *project) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		p.mu.Lock()
		p.mu.Unlock()
		close(done)
	}()
	return done
}

func TestImportCommandTellsAnInterruptedOnlineImportToCheckTheResult(t *testing.T) {
	source := v1Board(t)
	dir := FastTempDir(t)
	s, _, requestContext := onlineServer(t, dir)
	reached, release := pauseImport(t, s, "prepared")
	defer release()
	signals := make(chan os.Signal, 1)
	stdout, stderr := &syncBuffer{}, &syncBuffer{}
	go func() {
		<-reached
		stderr.waitContains(t, config.Text("server.import_progress_publish"))
		signals <- os.Interrupt
	}()
	code := runImportCommandForTest(importOptions{data: dir, name: "demo", from: source}, stdout, stderr, false, signals)
	testassert.False(t, code != 130 || stdout.String() != "" || !strings.Contains(stderr.String(), config.Text("server.import_cancelled_late")), "exit %d stdout %q\n%s", code, stdout.String(), stderr.String())

	waitFor(t, requestContext().Done(), "the server to observe request cancellation")
	release()
	p, _ := s.project(mustProject(t, s, "demo"))
	waitFor(t, importSettled(p), "the server to settle the canceled import")

	again, err := s.Import("demo", "", source)
	testassert.False(t, err != nil || again.Existing || again.Tasks != 2, "rerun after rollback: %+v %v", again, err)
}

func TestImportCommandPrintsOnlineProgress(t *testing.T) {
	source := v1Board(t)
	dir := FastTempDir(t)
	onlineServer(t, dir)
	code, stdout, stderr := runImportCommand(t, dir, source, make(chan os.Signal, 1))
	var result api.ImportResult
	testassert.False(t, code != 0 || json.Unmarshal([]byte(stdout.String()), &result) != nil || result.Tasks != 2, "exit %d stdout %q\n%s", code, stdout.String(), stderr.String())

	for _, text := range []string{config.Text("server.import_progress_lock"), config.Text("server.import_progress_check"), config.Text("server.import_progress_publish")} {
		testassert.Contains(t, stderr.String(), text, "stderr lacks the server's %q:\n%s", text, stderr.String())
	}
}

func TestImportCommandTreatsAnOnlineCancelWithoutProgressAsUnknown(t *testing.T) {
	source := v1Board(t)
	dir := FastTempDir(t)
	holder, err := Open(Options{DataDir: dir})
	testassert.NoErr(t, err)

	defer holder.Close()
	reached := make(chan struct{})
	var once sync.Once

	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/server/import" {
			writeJSONResponse(w, http.StatusOK, api.ServerInfo{DataDir: dir})
			return
		}

		_, _ = io.Copy(io.Discard, r.Body)
		once.Do(func() { close(reached) })
		<-r.Context().Done()
	}))
	defer old.Close()
	useImportTarget(t, old.URL)
	signals := make(chan os.Signal, 1)
	go func() {
		<-reached
		signals <- os.Interrupt
	}()
	stdout, stderr := &syncBuffer{}, &syncBuffer{}
	code := runImportCommandForTest(importOptions{data: dir, name: "demo", from: source}, stdout, stderr, false, signals)
	testassert.False(t, code != 130 || stdout.String() != "" || !strings.Contains(stderr.String(), config.Text("server.import_cancelled_late")) || strings.Contains(stderr.String(), config.Text("server.import_cancelled")+"\n"), "exit %d stdout %q\n%s", code, stdout.String(), stderr.String())
}

func runImportCommandForTest(o importOptions, stdout, stderr io.Writer, tty bool, signals chan os.Signal) int {
	target, err := importTarget()
	if err != nil {
		panic(err)
	}
	return importCommand(o, target, stdout, stderr, tty, signals)
}

func TestImportCommandSendsTheGitRemoteFlagAsTheRequestRemote(t *testing.T) {
	source := v1Board(t)
	useImportTarget(t, "http://127.0.0.1:1")
	const remote = "https://example.com/demo.git"
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewImportCommand(), "--data", FastTempDir(t), "--project", "demo", "--git-remote", remote, "--from", source)
	})
	var result api.ImportResult
	if err := json.Unmarshal([]byte(stdout), &result); code != 0 || err != nil || result.Project.Remote != remote {
		t.Fatalf("import: code=%d remote=%q err=%v stdout=%q stderr=%q", code, result.Project.Remote, err, stdout, stderr)
	}
}
