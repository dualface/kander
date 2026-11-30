package worker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

// logMessages lists the messages of the log lines in order.
func (s *logSink) messages() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for line := range strings.SplitSeq(s.buf.String(), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil {
			msg, _ := record["msg"].(string)
			out = append(out, msg)
		}
	}
	return out
}

func (s *logSink) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func (s *logSink) environmentWarnings() int {
	n := 0
	for _, msg := range s.messages() {
		if strings.Contains(msg, "user environment could not be resolved") {
			n++
		}
	}
	return n
}

func recordBytes(t *testing.T, home string) string {
	t.Helper()
	deadline := time.Now().Add(workerRecordReadTimeout)
	for {
		data, err := os.ReadFile(filepath.Join(home, remote.WorkerRecordName))
		if err == nil {
			return string(data)
		}
		if errors.Is(err, os.ErrNotExist) || !time.Now().Before(deadline) {
			t.Fatal(err)
		}
		// Match readRecord's tolerance for reads during atomic replacement.
		time.Sleep(min(workerRecordReadRetryInterval, time.Until(deadline)))
	}
}

// The record is written and renewals run while the first resolution runs; the work loop and the
// host agent start once it ended, and the record is written again with its result.
func TestFirstResolutionOrdersTheStart(t *testing.T) {
	r := newRig(t)
	r.claimed("env-order")
	// Native absolute directories: the worker merges with the rules of the platform it runs on.
	scanDir, loginDir := filepath.Join(t.TempDir(), "scan"), filepath.Join(t.TempDir(), "login")
	sep := string(os.PathListSeparator)
	writeScanPath(t, r.home, scanDir)
	release := make(chan struct{})
	opts := r.options()
	opts.AcceptOrders = true
	opts.ResolveEnvironment = func(ctx context.Context, service []string) (Resolution, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return Resolution{}, ctx.Err()
		}
		return Resolution{Env: []string{"PATH=" + loginDir, "KANDER_UNIQUE_PROBE=unique-4c2e9a", "ANDROID_HOME=/x"}, Source: envSourceLoginShell, Shell: "/bin/zsh"}, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, opts) }()
	waitFor(t, "the worker start", func() bool { return r.sink.find("worker started") != nil })
	record := readRecord(t, r.home)
	if record.EnvSource != envSourceScanPath || !record.EnvAttemptedAt.IsZero() || record.Schema != 1 {
		t.Fatalf("the record before the resolution: %+v", record)
	}
	if path := process.Getenv("PATH"); !strings.HasPrefix(path, scanDir) {
		t.Fatalf("the fallback PATH is %q", path)
	}
	// The start reads the identity of the executable once; every work round reads it again.
	before := r.identities.Load()
	r.expectRenewal()
	if n := r.identities.Load(); n != before {
		t.Fatalf("the work loop ran %d rounds before the resolution ended", n-before)
	}
	if r.sink.find("host agent started") != nil {
		t.Fatal("the host agent started before the resolution ended")
	}
	close(release)
	r.ticks(1)
	waitFor(t, "the second record", func() bool {
		record, _, _ := remote.ReadWorkerRecord(r.home)
		return record.EnvSource == envSourceLoginShell
	})
	record = readRecord(t, r.home)
	if record.EnvAttemptedAt.IsZero() || !record.EnvResolvedAt.Equal(record.EnvAttemptedAt) || record.EnvError != "" || record.Schema != 1 {
		t.Fatalf("the record after the resolution: %+v", record)
	}
	if path := process.Getenv("PATH"); !strings.HasPrefix(path, loginDir+sep+scanDir) || process.Getenv("ANDROID_HOME") != "/x" {
		t.Fatalf("base environment PATH=%q", path)
	}
	waitFor(t, "the host agent", func() bool { return r.sink.find("host agent started") != nil })
	finish(t, done, cancel)
	messages := strings.Join(r.sink.messages(), "\n")
	if !strings.Contains(messages, "worker environment\nhost agent started") {
		t.Fatalf("the host agent starts right after the resolution: %s", messages)
	}
	info := r.sink.find("worker environment")
	if info["level"] != "INFO" || info["source"] != envSourceLoginShell || info["shell"] != "/bin/zsh" {
		t.Fatalf("environment log %v", info)
	}
	if n := r.sink.environmentWarnings(); n != 0 {
		t.Fatalf("%d environment warnings after a resolution", n)
	}
	for name, text := range map[string]string{"worker.json": recordBytes(t, r.home), "worker.log": r.sink.text()} {
		if strings.Contains(text, "unique-4c2e9a") {
			t.Fatalf("%s holds a variable value", name)
		}
	}
	if process.Getenv("KANDER_UNIQUE_PROBE") != os.Getenv("KANDER_UNIQUE_PROBE") {
		t.Fatal("the base environment outlived Serve")
	}
}

func TestFailedResolutionFallsBack(t *testing.T) {
	for _, tc := range []struct {
		name   string
		scan   string
		source string
	}{
		{"with a scan", filepath.Join(os.TempDir(), "kander-scan", "bin"), envSourceScanPath},
		{"without a scan", "", envSourceInherited},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			if tc.scan != "" {
				writeScanPath(t, r.home, tc.scan)
			}
			opts := r.options()
			opts.ResolveEnvironment = func(context.Context, []string) (Resolution, error) {
				return Resolution{Source: envSourceLoginShell, Shell: "/bin/sh"}, errors.New("rc failed\x1b[0m\n" + strings.Repeat("x", 2000))
			}
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- Serve(ctx, opts) }()
			waitFor(t, "the worker start", func() bool { return r.sink.find("worker started") != nil })
			r.ticks(1)
			record := readRecord(t, r.home)
			finish(t, done, cancel)
			if record.EnvSource != tc.source || record.EnvAttemptedAt.IsZero() || !record.EnvResolvedAt.IsZero() {
				t.Fatalf("record %+v", record)
			}
			if len(record.EnvError) == 0 || len(record.EnvError) > envErrorLimit || strings.ContainsAny(record.EnvError, "\x1b\n") {
				t.Fatalf("env_error %q", record.EnvError)
			}
			if n := r.sink.environmentWarnings(); n != 1 {
				t.Fatalf("%d environment warnings", n)
			}
			if got := r.sink.find("worker environment"); got["source"] != tc.source {
				t.Fatalf("environment log %v", got)
			}
		})
	}
}

// A stop request during the first resolution ends it, and the worker exits without a work round
// and without the host agent: a round with the ended context would spend the stop attempt of a
// lost agent.
func TestStopDuringTheFirstResolution(t *testing.T) {
	r := newRig(t)
	r.claimed("env-stop")
	opts := r.options()
	opts.AcceptOrders = true
	stops := 0
	opts.Stop = func(int) error { stops++; return nil }
	canceled := make(chan struct{})
	opts.ResolveEnvironment = func(ctx context.Context, _ []string) (Resolution, error) {
		<-ctx.Done()
		close(canceled)
		return Resolution{}, ctx.Err()
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, opts) }()
	waitFor(t, "the worker start", func() bool { return r.sink.find("worker started") != nil })
	before := r.identities.Load()
	cancel()
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("the resolution was not canceled")
	}
	finish(t, done, cancel)
	if n := r.identities.Load(); n != before || stops != 0 {
		t.Fatalf("a work round ran after the stop: %d rounds, %d stops", n-before, stops)
	}
	if r.sink.find("host agent started") != nil {
		t.Fatal("the host agent started after the stop")
	}
}

// A record an older worker wrote, without the environment fields, still reads as recorded.
func TestOlderWorkerRecordWithoutEnvironmentFields(t *testing.T) {
	home := t.TempDir()
	old := `{"schema":1,"version":"2.0.0-beta.8","pid":7,"executable":"/k","handover":true,"managed":true,"started_at":"2026-11-30T00:00:00Z"}` + "\n"
	if err := os.WriteFile(filepath.Join(home, remote.WorkerRecordName), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	record, state, err := remote.ReadWorkerRecord(home)
	if err != nil || state != remote.WorkerRecordRecorded || record.EnvSource != "" || record.Version != "2.0.0-beta.8" {
		t.Fatalf("record %+v, state %v, err %v", record, state, err)
	}
}
