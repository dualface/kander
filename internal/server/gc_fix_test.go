package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/servicectl"
)

func stubCompaction(t *testing.T, fn func(context.Context, string, board.CompactionOptions) (board.CompactionReport, error)) {
	t.Helper()
	previous := gcCompact
	t.Cleanup(func() { gcCompact = previous })
	gcCompact = fn
}

func noCompaction(context.Context, string, board.CompactionOptions) (board.CompactionReport, error) {
	return board.CompactionReport{}, nil
}

func receiptFile(root, key string) string { return filepath.Join(root, legacyReceiptPath(key)) }

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestServerGCAndImportExcludeEachOther(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	info, _ := f.s.projectByName("demo")
	p, _ := f.s.project(info.ID)

	p.maintenance.Lock()
	calls := 0
	stubCompaction(t, func(context.Context, string, board.CompactionOptions) (board.CompactionReport, error) {
		calls++
		return board.CompactionReport{}, nil
	})
	started := time.Now()
	report, err := f.gc(api.ServerGCRequest{OlderThan: "1h", LogKeep: 1 << 20})
	p.maintenance.Unlock()
	if err != nil || calls != 0 || !report.Incomplete() || len(report.Projects) != 1 ||
		!slices.Contains(report.Projects[0].Errors, errGCProjectBusy.Error()) || time.Since(started) > 5*time.Second {
		t.Fatalf("a busy project must be skipped without waiting: %+v %v (compactions %d)", report, err, calls)
	}

	entered, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var order []string
	note := func(event string) {
		mu.Lock()
		order = append(order, event)
		mu.Unlock()
	}
	stubCompaction(t, func(context.Context, string, board.CompactionOptions) (board.CompactionReport, error) {
		close(entered)
		<-release
		note("compaction ended")
		return board.CompactionReport{}, nil
	})
	gcDone := make(chan error, 1)
	go func() {
		_, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
		gcDone <- err
	}()
	<-entered
	source := v1Board(t)
	scanned := make(chan struct{})
	var once sync.Once
	importDone := make(chan error, 1)
	go func() {
		_, err := f.s.ImportWithProgress(context.Background(), "demo", "", source, func(progress api.ImportProgress) {
			if progress.Phase == api.ImportPhaseScan {
				once.Do(func() { note("import scanned"); close(scanned) })
			}
		})
		importDone <- err
	}()
	select {
	case <-scanned:
		t.Fatal("an import reached the board while a gc of the project ran")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := <-gcDone; err != nil {
		t.Fatal(err)
	}
	if err := <-importDone; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(order, []string{"compaction ended", "import scanned"}) {
		t.Fatalf("order = %v", order)
	}
}

func TestReceiptDueWaitsUntilALateRetryCannotWrite(t *testing.T) {
	const doneID, trashID, archivedID = "20261101-done-task", "20261101-trash-task", "20261101-archived-task"
	entries := map[string]board.Entry{
		doneID: {TaskID: doneID, State: "done"}, trashID: {TaskID: trashID, State: "trash"}, archivedID: {TaskID: archivedID, State: "archived"},
	}
	now := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	facts := &receiptBindingFacts{view: &board.Board{Entries: entries}}
	for operation, want := range map[string]bool{
		"assign:" + doneID: false, "decision-mode:" + doneID: false, "decision-human:" + trashID: false,
		"put:" + doneID + ":spec.md": false, "move:" + doneID: false, "move:" + trashID: false,
		"request:" + doneID: false, "dispatch:" + doneID + ":accept": false, "execution:" + doneID: false,
		"claim:" + doneID: true, "takeover:" + trashID: true, "confirm:" + doneID: true,
		"assign:" + archivedID: true, "move:" + archivedID: true, "put:" + archivedID + ":spec.md": true,
	} {
		r := receipt{Operation: operation, Status: receiptDone, CreatedAt: now.Add(-48 * time.Hour)}
		if got, err := receiptDueSQLite(r, now, time.Hour, facts); err != nil || got != want {
			t.Errorf("%s: due %v (%v), want %v", operation, got, err, want)
		}
	}
}

func TestServerGCRouteRefusesBeforeTheHandshake(t *testing.T) {
	f := newGCFixture(t)
	request := api.ServerGCRequest{OlderThan: "1h", LogKeep: 1 << 20}
	plain := func(peer, token string) *http.Request {
		r := gcRequest(nil, peer, token, request)
		r.Header.Del(api.HeaderProtocol)
		return r
	}
	for label, r := range map[string]*http.Request{
		"no protocol, no token":   plain("127.0.0.1:4567", ""),
		"no protocol, remote":     plain("192.0.2.1:4567", f.s.adminToken),
		"no protocol, wrong key":  plain("127.0.0.1:4567", strings.Repeat("b", 64)),
		"with protocol, no token": gcRequest(nil, "127.0.0.1:4567", "", request),
	} {
		out := httptest.NewRecorder()
		f.s.Handler().ServeHTTP(out, r)
		if out.Code != http.StatusForbidden {
			t.Fatalf("%s: %d %s", label, out.Code, out.Body.String())
		}
	}
	f.s.ready.Store(false)
	defer f.s.ready.Store(true)
	out := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(out, gcRequest(nil, "192.0.2.1:4567", f.s.adminToken, request))
	if out.Code != http.StatusForbidden {
		t.Fatalf("a remote peer of a server that is not ready: %d", out.Code)
	}
	out = httptest.NewRecorder()
	f.s.Handler().ServeHTTP(out, gcRequest(nil, "127.0.0.1:4567", f.s.adminToken, request))
	if out.Code != http.StatusServiceUnavailable {
		t.Fatalf("the administrator of a server that is not ready: %d", out.Code)
	}
}

func TestServerGCCommandFindsAServerThroughItsRecordedAddress(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	gcCommandEnv(t, unusedTarget, "")
	calls := 0
	stubCompaction(t, func(context.Context, string, board.CompactionOptions) (board.CompactionReport, error) {
		calls++
		return board.CompactionReport{}, nil
	})
	previous := gcDiscoverPatience
	t.Cleanup(func() { gcDiscoverPatience = previous })
	gcDiscoverPatience = 300 * time.Millisecond
	code, stdout, stderr := runGCCommand("--data", f.s.data, "--yes", "--json")
	if code != 1 || calls != 0 {
		t.Fatalf("without a record no server is found: exit %d, compactions %d\n%s\n%s", code, calls, stdout, stderr)
	}
	if err := writeJSON(f.s.data, servicectl.ListenRecordName, servicectl.ListenRecord{Listen: f.http.Listener.Addr().String()}); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = runGCCommand("--data", f.s.data, "--yes", "--json")
	if code != 0 || calls != 2 {
		t.Fatalf("the recorded address (a plan and a run): exit %d, compactions %d\n%s\n%s", code, calls, stdout, stderr)
	}
}

func TestRunForegroundRecordsItsListenAddress(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- RunForeground(ctx, Options{DataDir: dir, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Ready: func(listen string) { ready <- listen }}, "127.0.0.1:0")
	}()
	listen := <-ready
	recorded, err := servicectl.RecordedURL(dir)
	if want, _ := servicectl.ProbeURL(listen); err != nil || recorded != want {
		t.Fatalf("recorded %q %v, want %q", recorded, err, want)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if fileExists(filepath.Join(dir, servicectl.ListenRecordName)) {
		t.Fatal("a stopped server must remove its record")
	}
}

func TestServerGCCommandStopsAtAnInterruptDuringThePrompt(t *testing.T) {
	dir, log := offlineData(t)
	gcCommandEnv(t, unusedTarget, "tty:")
	in, writer := io.Pipe()
	t.Cleanup(func() { writer.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	previousIn, previousOut, previousInterrupt := gcPromptIn, gcPromptOut, gcInterrupt
	t.Cleanup(func() { gcPromptIn, gcPromptOut, gcInterrupt = previousIn, previousOut, previousInterrupt })
	gcPromptIn = in
	gcPromptOut = writerFunc(func(p []byte) (int, error) {
		if bytes.Contains(p, []byte("[y/N]")) {
			cancel()
		}
		return len(p), nil
	})
	gcInterrupt = func() (context.Context, context.CancelFunc) { return ctx, cancel }
	finished := make(chan int, 1)
	go func() {
		code, _, _ := runGCCommand("--data", dir, "--log-keep", "1MiB")
		finished <- code
	}()
	select {
	case code := <-finished:
		if code != 1 {
			t.Fatalf("an interrupted prompt: exit %d, want 1", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the command kept waiting for an answer after the interrupt")
	}
	if kept, _ := os.ReadFile(filepath.Join(dir, "server.log")); !bytes.Equal(kept, log) {
		t.Fatal("an interrupted prompt must not trim the log")
	}
	offline, err := OpenOfflineGC(dir, "test")
	if err != nil {
		t.Fatalf("the lock must be free after the command ended: %v", err)
	}
	offline.Close()
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestServerGCCommandPrintsThePlanBeforeAYesRun(t *testing.T) {
	dir, _ := offlineData(t)
	gcCommandEnv(t, unusedTarget, "")
	code, stdout, stderr := runGCCommand("--data", dir, "--yes", "--log-keep", "1MiB")
	plan, result := strings.Index(stdout, "gc plan"), strings.Index(stdout, "gc result")
	if code != 0 || plan < 0 || result < plan {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
}

func TestServerGCCommandOffersTheRecoveryOfASavedLogTail(t *testing.T) {
	dir, _ := offlineData(t)
	if err := os.WriteFile(filepath.Join(dir, "server.log"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	tail := []byte("{\"kept\":\"tail\"}\n")
	if err := os.WriteFile(filepath.Join(dir, "server.log.tail"), tail, 0o600); err != nil {
		t.Fatal(err)
	}
	stubCompaction(t, noCompaction)
	gcCommandEnv(t, unusedTarget, "")
	code, stdout, _ := runGCCommand("--data", dir, "--dry-run", "--json")
	var plan api.ServerGCReport
	if code != 0 || json.Unmarshal([]byte(stdout), &plan) != nil || plan.Log == nil || plan.Log.Recovered != int64(len(tail)) {
		t.Fatalf("the plan must report the saved tail: exit %d %s", code, stdout)
	}
	prompt := gcCommandEnv(t, unusedTarget, "tty:y\n")
	code, stdout, stderr := runGCCommand("--data", dir)
	if code != 0 || !strings.Contains(prompt.String(), "[y/N]") {
		t.Fatalf("a pending recovery must be confirmed and run: exit %d, prompt %q\n%s\n%s", code, prompt.String(), stdout, stderr)
	}
	if kept, _ := os.ReadFile(filepath.Join(dir, "server.log")); !bytes.Equal(kept, tail) || fileExists(filepath.Join(dir, "server.log.tail")) {
		t.Fatalf("the saved tail must be back in server.log: %q", kept)
	}
}

func TestServerGCRefusesAnOverlappingRequest(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	entered, release := make(chan struct{}), make(chan struct{})
	stubCompaction(t, func(context.Context, string, board.CompactionOptions) (board.CompactionReport, error) {
		close(entered)
		<-release
		return board.CompactionReport{}, nil
	})
	first := make(chan error, 1)
	go func() {
		_, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
		first <- err
	}()
	<-entered
	gcCommandEnv(t, f.http.URL, "")
	code, stdout, stderr := runGCCommand("--data", f.s.data, "--yes", "--json", "--project", "demo")
	close(release)
	if code != 2 || !strings.Contains(stdout+stderr, api.CodeGCRunning) {
		t.Fatalf("an overlapping gc: exit %d\n%s\n%s", code, stdout, stderr)
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}

func TestServerGCCommandTurnsOnlineWhenTheLockIsHeld(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	gcCommandEnv(t, f.http.URL, "")
	stubCompaction(t, noCompaction)
	probes := 0
	previous := gcProbe
	t.Cleanup(func() { gcProbe = previous })
	gcProbe = func(ctx context.Context, target, dir string) (api.ServerInfo, error) {
		probes++
		if probes == 1 {
			return api.ServerInfo{}, servicectl.ErrNoServer
		}
		return previous(ctx, target, dir)
	}
	code, stdout, stderr := runGCCommand("--data", f.s.data, "--yes", "--json")
	var result api.ServerGCReport
	if code != 0 || probes != 2 || json.Unmarshal([]byte(stdout), &result) != nil || len(result.Projects) != 1 {
		t.Fatalf("exit %d, probes %d\n%s\n%s", code, probes, stdout, stderr)
	}
}

func TestServerGCSkipsABusyProjectWithoutWaiting(t *testing.T) {
	f := newGCFixture(t)
	f.project("busy")
	f.project("free")
	info, _ := f.s.projectByName("busy")
	p, _ := f.s.project(info.ID)
	writeReceipt(t, f.s, "busy", receipt{Key: "due", Operation: "observation:20261101-a-task", Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})
	p.mu.Lock()
	started := time.Now()
	report, err := f.gc(api.ServerGCRequest{Project: "busy", OlderThan: "1h", LogKeep: 1 << 20})
	p.mu.Unlock()
	if err != nil || time.Since(started) > 5*time.Second || report.Projects[0].Receipts.Files != 0 ||
		!slices.ContainsFunc(report.Projects[0].Errors, func(e string) bool { return strings.Contains(e, "busy") }) {
		t.Fatalf("a busy project lock: %+v %v", report, err)
	}
}

func TestServerGCCommandWaitsForAStartingServer(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	gcCommandEnv(t, unusedTarget, "")
	stubCompaction(t, noCompaction)
	previous := gcProbe
	t.Cleanup(func() { gcProbe = previous })
	probes := 0
	gcProbe = func(ctx context.Context, target, dir string) (api.ServerInfo, error) {
		probes++
		if probes == 3 {

			if err := writeJSON(f.s.data, servicectl.ListenRecordName, servicectl.ListenRecord{Listen: f.http.Listener.Addr().String()}); err != nil {
				t.Error(err)
			}
		}
		return previous(ctx, target, dir)
	}
	code, stdout, stderr := runGCCommand("--data", f.s.data, "--yes", "--json")
	if code != 0 || probes < 4 {
		t.Fatalf("exit %d after %d probes\n%s\n%s", code, probes, stdout, stderr)
	}
}
