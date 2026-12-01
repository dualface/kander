package servicectl

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
)

func TestWorkerLogCapReusesTrimAndIdentity(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "worker.log")
	data := logData(5000)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	held, err := fs.OpenAppendFile(dir, path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	writer := NewLogWriter(held.File)
	var logs bytes.Buffer
	capper := LogCapper{DataDir: dir, Name: "worker.log", Label: "worker", Log: writer, Logger: slog.New(slog.NewTextHandler(&logs, nil))}
	limit := int64(len(data) / 4)
	capper.check(limit)
	if !bytes.Contains(logs.Bytes(), []byte("worker log trimmed")) {
		t.Fatalf("wrong log label: %s", logs.String())
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data[expectedCut(data, limit):]) {
		t.Fatal("wrong worker tail", err)
	}
	if got := gunzip(t, filepath.Join(dir, "worker.log.1.gz")); !bytes.Equal(got, data[:expectedCut(data, limit)]) {
		t.Fatal("wrong worker archive")
	}
	if own, err := WritesLog(dir, held.File, "worker.log"); err != nil || !own {
		t.Fatal("worker identity", own, err)
	}
	if own, err := WritesLog(dir, held.File); err != nil || own {
		t.Fatal("worker mistaken for server", own, err)
	}
	linked := t.TempDir()
	if err := os.Symlink(path, filepath.Join(linked, "worker.log")); err == nil {
		if own, err := WritesLog(linked, held.File, "worker.log"); err != nil || own {
			t.Fatal("symlink was treated as own log", own, err)
		}
	}
}

// Parameterized filenames use the same hold boundary, including descriptors
// without O_APPEND: a write during tail movement follows the retained tail.
func TestWorkerTrimHoldsLinesAndSeeksNonAppendWriter(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "worker.log")
	data := logData(5000)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	writer := NewLogWriter(f)
	line := []byte("during trim\n")
	done := make(chan error, 1)
	logTrimStep = func(step string) error {
		if step == "tail" {
			go func() { _, err := writer.Write(line); done <- err }()
			select {
			case <-done:
				t.Fatal("write escaped hold")
			case <-time.After(20 * time.Millisecond):
			}
		}
		return nil
	}
	defer func() { logTrimStep = nil }()
	limit := int64(len(data) / 4)
	if _, err := trimNamedLog(logFile{dir, "worker.log"}, limit, false, writer); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	want := append(bytes.Clone(data[expectedCut(data, limit):]), line...)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatal("worker lines were lost, reordered or left a hole", err)
	}
}
