package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

const (
	replayConflictMessage = "unfinished board transaction cannot be replayed; the service operator must inspect the evidence"
	replayProgressMessage = "unfinished board transaction recovered in process"
)

type recoveryLog struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (l *recoveryLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.data.Write(p)
}

func (l *recoveryLog) logger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

type recoveryLogEntry struct {
	Level        string    `json:"level"`
	Message      string    `json:"msg"`
	Error        string    `json:"error"`
	Operations   []string  `json:"operations"`
	Attempts     int       `json:"attempts"`
	FailingSince time.Time `json:"failing_since"`
}

func (l *recoveryLog) entries(t *testing.T, level, msg string) []recoveryLogEntry {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	var result []recoveryLogEntry
	for line := range bytes.SplitSeq(l.data.Bytes(), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var entry recoveryLogEntry
		if err := json.Unmarshal(line, &entry); err != nil {
			t.Fatalf("invalid log line %s: %v", line, err)
		}
		if entry.Level == level && (msg == "" || entry.Message == msg) {
			result = append(result, entry)
		}
	}
	return result
}

func TestTaskIndexRebuildBoundsFailureLogs(t *testing.T) {
	var log recoveryLog
	s, h, clock := openRecoveryTest(t, log.logger())
	proj, p, _ := recoveryProject(t, s, h)
	start := clock.now()
	s.indexRetryDelay = func(int) time.Duration { return time.Nanosecond }
	attempt := 0 // Only the worker writes this value.
	firstErr, secondErr := errors.New("first index error"), errors.New("changed index error")
	s.indexFault = func(_ *project, phase string) error {
		if phase != "rebuild" {
			return nil
		}
		attempt++
		if attempt >= 38 {
			return nil
		}
		clock.seconds.Add(60)
		if attempt <= 35 {
			return firstErr
		}
		return secondErr
	}
	proj.mu.Lock()
	proj.invalidateIndex(firstErr)
	proj.unlockBoard()
	waitForRecoveryList(t, p)
	s.indexWorkers.Wait() // The success log follows index publication.

	// Attempt k fails at start+k minutes. Failures 1 and 36 introduce a
	// changed error. The first error is summarized at 11, 21 and 31, each
	// ten minutes from the last ERROR. Attempt 37 is DEBUG and 38 succeeds.
	first := log.entries(t, "ERROR", "task index rebuild failed")
	summaries := log.entries(t, "ERROR", "task index rebuild still failing")
	recovered := log.entries(t, "INFO", "task index rebuild recovered")
	if len(first) != 2 || first[0].Error != firstErr.Error() || first[1].Error != secondErr.Error() {
		t.Fatalf("first/changed failure logs = %+v", first)
	}
	if len(summaries) != 3 || summaries[0].Attempts != 11 || summaries[1].Attempts != 21 || summaries[2].Attempts != 31 {
		t.Fatalf("summary logs = %+v; want attempts 11, 21, 31", summaries)
	}
	if len(recovered) != 1 || recovered[0].Attempts != 38 || !recovered[0].FailingSince.Equal(start.Add(time.Minute)) {
		t.Fatalf("recovery logs = %+v", recovered)
	}
}

type recoveryRetryGate struct {
	finished chan int
	retry    chan struct{}
}

func holdRecoveryRetries(s *Server) recoveryRetryGate {
	g := recoveryRetryGate{finished: make(chan int, 1), retry: make(chan struct{})}
	s.indexRetryDelay = func(attempt int) time.Duration {
		select {
		case g.finished <- attempt:
		case <-s.shutdown.Done():
			return 0
		}
		select {
		case <-g.retry:
		case <-s.shutdown.Done():
		}
		return time.Nanosecond
	}
	return g
}

func (g recoveryRetryGate) expectAttempt(t *testing.T, want int) {
	t.Helper()
	if got := waitFor(t, g.finished, "failed recovery attempt"); got != want {
		t.Fatalf("failed attempt = %d; want %d", got, want)
	}
}

func (g recoveryRetryGate) next(t *testing.T) {
	t.Helper()
	select {
	case g.retry <- struct{}{}:
	case <-time.After(10 * time.Second):
		t.Fatal("recovery worker did not wait to retry")
	}
}

type preparedCardEdit struct {
	id, operation, path, original string
	revision                      uint64
}

func stagePreparedCardEdit(t *testing.T, p *project, id string) preparedCardEdit {
	t.Helper()
	s, err := board.ReadSnapshot(p.board, id)
	if err != nil {
		t.Fatal(err)
	}
	edit := preparedCardEdit{id: id, path: s.Entry.Document, original: s.Text, revision: s.Revision}
	err = board.WithTransaction(p.board, board.LockScope{Tasks: []string{id}}, func(tx *board.Transaction) error {
		if err := tx.Put(id, "spec.md", s.Text+"\nPrepared edit.\n"); err != nil {
			return err
		}
		staged, err := tx.StagedSnapshot(id)
		edit.operation = staged.OperationID
		return err
	}, board.TransactionExtension{Checkpoint: func(stage string) error {
		if stage == "prepared" {
			return errInterruptedPublication
		}
		return nil
	}})
	if !errors.Is(err, errInterruptedPublication) || edit.operation == "" {
		t.Fatalf("staging task-only prepared edit: %+v %v", edit, err)
	}
	return edit
}

func writeRecoveryTestFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func claimBytes(t *testing.T, p *project, id string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(p.root, claimPath(id)))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func requireClaimUnchanged(t *testing.T, p *project, id string, before []byte) {
	t.Helper()
	if !bytes.Equal(claimBytes(t, p, id), before) {
		t.Fatal("claim bytes changed without settlement")
	}
}

func requireHostChange(t *testing.T, ch <-chan struct{}, want bool) {
	t.Helper()
	changed := false
	select {
	case <-ch:
		changed = true
	default:
	}
	if changed != want {
		t.Fatalf("host changed = %v; want %v", changed, want)
	}
}

func TestBoardRecoveryAlignsPartialProgressAndSettlesOnce(t *testing.T) {
	originalInterval := startOrderSweepInterval
	startOrderSweepInterval = time.Hour
	t.Cleanup(func() { startOrderSweepInterval = originalInterval }) // Runs after Server.Close.
	var log recoveryLog
	s, h, clock := openRecoveryTest(t, log.logger())
	proj, p, x := recoveryProject(t, s, h)
	other, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "other-crash", Title: "Other crash", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(other.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	y := other.TaskID
	if _, err := p.PutDocument(t.Context(), "", y, api.Document{Path: "spec.md", Text: text, ExpectedRevision: other.Revision}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Move(t.Context(), "", y, api.Move{State: "todo"}, nil); err != nil {
		t.Fatal(err)
	}
	task, holder := recoveryClaim(t, p, x)
	before := readRecoveryClaim(t, proj, x)
	originalClaim := claimBytes(t, proj, x)
	e0 := recoveryEvents(t, p, "", true)
	h0 := s.hosts.changed()

	sentinel := map[string]api.StartOrder{}
	sentinelPointer := reflect.ValueOf(sentinel).UnsafePointer()
	proj.mu.Lock()
	proj.starts[x] = startCursor{}
	proj.openOrders = sentinel
	proj.mu.Unlock()

	blocked := true // The retry gate orders this flag with the recovery hook.
	s.indexFault = func(_ *project, phase string) error {
		if phase == "recover" && blocked {
			return errInterruptedPublication
		}
		return nil
	}
	gate := holdRecoveryRetries(s)
	a, b := stagePreparedCardEdit(t, proj, x), stagePreparedCardEdit(t, proj, y)
	wantIDs := []string{a.operation, b.operation}
	slices.Sort(wantIDs)
	if ids := preparedIDs(t, proj); !slices.Equal(ids, wantIDs) {
		t.Fatalf("prepared IDs = %v; want %v", ids, wantIDs)
	}
	// RequireNoPendingOperations and recovery enumerate the journal in the
	// same order. The sorted PreparedOperationIDs do not tell us that order.
	err = board.RequireNoPendingOperations(proj.board)
	var pending *board.Error
	if !errors.As(err, &pending) || pending.Code != "board.transaction_pending" {
		t.Fatalf("expected the first prepared operation: %v", err)
	}
	if strings.Contains(pending.Message, b.operation) {
		a, b = b, a
	} else if !strings.Contains(pending.Message, a.operation) {
		t.Fatalf("first operation not one of the staged edits: %v", err)
	}
	writeRecoveryTestFile(t, b.path, b.original+"\nConflicting content.\n")
	clock.seconds.Add(int64(2 * s.ttl / time.Second))

	doc := api.Document{Path: "report.md", Text: "triggers handoff", ExpectedRevision: task.Revision}
	_, err = p.PutDocument(t.Context(), "", x, doc, &holder)
	opOnX := a.operation
	if b.id == x {
		opOnX = b.operation
	}
	requirePending(t, err, opOnX)
	gate.expectAttempt(t, 1)
	blocked = false
	gate.next(t)
	gate.expectAttempt(t, 2)

	if id := onlyPreparedID(t, proj); id != b.operation {
		t.Fatalf("wrong operation remains: %s, want %s", id, b.operation)
	}
	shown, err := p.Show(t.Context(), a.id)
	if err != nil || shown.Revision != a.revision+1 || shown.OperationID != a.operation {
		t.Fatalf("first task did not recover: %+v %v", shown, err)
	}
	progress := log.entries(t, "WARN", replayProgressMessage)
	if len(progress) != 1 || !slices.Equal(progress[0].Operations, []string{a.operation}) {
		t.Fatalf("partial replay log = %+v", progress)
	}
	conflicts := log.entries(t, "ERROR", replayConflictMessage)
	if len(conflicts) != 1 || !strings.Contains(conflicts[0].Error, b.operation) {
		t.Fatalf("conflict log = %+v", conflicts)
	}
	if _, err := p.List(t.Context(), ""); !api.IsCode(err, api.CodeIndexRebuilding) {
		t.Fatalf("list while a transaction remains prepared: %v", err)
	}
	proj.mu.Lock()
	_, cachedStart := proj.starts[x]
	cachedOpenOrders := reflect.ValueOf(proj.openOrders).UnsafePointer() == sentinelPointer
	proj.mu.Unlock()
	if cachedStart || cachedOpenOrders {
		t.Fatalf("partial replay left stale caches: starts=%v, orders=%v", cachedStart, cachedOpenOrders)
	}
	e1 := recoveryEvents(t, p, e0, false)
	requireHostChange(t, h0, true)
	h1 := s.hosts.changed()
	requireClaimUnchanged(t, proj, x, originalClaim)

	gate.next(t)
	gate.expectAttempt(t, 3)
	recoveryEvents(t, p, e1, false)
	requireHostChange(t, h1, false)
	requireClaimUnchanged(t, proj, x, originalClaim)

	writeRecoveryTestFile(t, b.path, b.original)
	gate.next(t)
	waitForRecoveryList(t, p)
	if ids := preparedIDs(t, proj); len(ids) != 0 {
		t.Fatalf("operations after full recovery: %v", ids)
	}
	requireRecoveryLease(t, proj, before, clock.now())
	settled := clock.now()
	e2 := recoveryEvents(t, p, e1, false)
	h2 := s.hosts.changed()

	proj.mu.Lock()
	clock.seconds.Add(60)
	proj.invalidateIndex(errors.New("unrelated index invalidation"))
	proj.unlockBoard()
	waitForRecoveryList(t, p)
	recoveryEvents(t, p, e2, false)
	requireHostChange(t, h2, false)
	requireRecoveryLease(t, proj, before, settled)
}

func TestBoardRecoveryDoesNotSettleConflictedServiceTransaction(t *testing.T) {
	var log recoveryLog
	s, h, clock := openRecoveryTest(t, log.logger())
	proj, p, id := recoveryProject(t, s, h)
	task, holder := recoveryClaim(t, p, id)
	originalClaim := claimBytes(t, proj, id)
	cursor := recoveryEvents(t, p, "", true)
	snapshot, err := board.ReadSnapshot(proj.board, id)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	letReplay := sync.OnceFunc(func() { close(start) })
	defer letReplay()
	s.indexFault = func(_ *project, phase string) error {
		if phase == "rebuild" {
			<-start
		}
		return nil
	}
	gate := holdRecoveryRetries(s)
	failPublicationOnce(s, "files")
	doc := api.Document{Path: "spec.md", Text: task.Text + "\nInterrupted edit.\n", ExpectedRevision: task.Revision}
	if _, err := p.PutDocument(t.Context(), "", id, doc, &holder); err != nil {
		t.Fatalf("interrupted put must return its staged receipt: %v", err)
	}
	op := onlyPreparedID(t, proj)
	writeRecoveryTestFile(t, snapshot.Entry.Document, task.Text+"\nConflicting content.\n")
	clock.seconds.Add(int64(2 * s.ttl / time.Second))
	letReplay()
	gate.expectAttempt(t, 1)
	gate.next(t)
	gate.expectAttempt(t, 2)
	requireClaimUnchanged(t, proj, id, originalClaim)
	recoveryEvents(t, p, cursor, false)
	logged := log.entries(t, "ERROR", "")
	if len(logged) != 1 || logged[0].Message != replayConflictMessage || !strings.Contains(logged[0].Error, op) {
		t.Fatalf("conflicted recovery errors = %+v", logged)
	}
}

func TestBoardRecoveryHandsOffAfterReadUnlock(t *testing.T) {
	s, h, _ := openRecoveryTest(t, quietIndexLogger())
	proj, p, id := recoveryProject(t, s, h)
	edit := stagePreparedCardEdit(t, proj, id)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, err := p.Show(ctx, id)
	requirePending(t, err, edit.operation)
	waitForRecoveryList(t, p)
	shown, err := p.Show(t.Context(), id)
	if err != nil || shown.OperationID != edit.operation || shown.Revision != edit.revision+1 {
		t.Fatalf("show did not trigger recovery: %+v %v", shown, err)
	}
}

func TestBoardRecoveryStartsWhenRegistrationScanIsBlocked(t *testing.T) {
	s, h, _ := openRecoveryTest(t, quietIndexLogger())
	proj, p, id := recoveryProject(t, s, h)
	edit := stagePreparedCardEdit(t, proj, id)
	c, err := client.New(h.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	c.Retries = 0
	request := api.RegisterProject{Name: "demo", Mode: "local", Local: api.LocalRemote("host-a", strings.Repeat("a", 64))}
	_, err = c.RegisterBinding(t.Context(), request)
	requirePending(t, err, edit.operation)

	waitForRecoveryList(t, p)
	info, err := c.RegisterBinding(t.Context(), request)
	if err != nil || info.Remote != request.Local {
		t.Fatalf("registration did not recover: %+v %v", info, err)
	}
}
