package terminal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
)

// hanging outlasts every deadline of these tests, so a command ends early only
// when SpawnRunner kills it.
var hanging = terminaltest.Reply{Sleep: 10 * time.Second}

func TestSpawnRunnerExpiredDeadlineDoesNotStart(t *testing.T) {
	fake := terminaltest.New(t, hanging)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	started := time.Now()
	_, err := SpawnRunner(ctx, fake.Program, []string{"run"})
	if elapsed := time.Since(started); elapsed >= time.Second {
		t.Errorf("returned after %v, want under 1s", elapsed)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want context.DeadlineExceeded", err)
	}
	if calls := fake.Calls(t); len(calls) != 0 {
		t.Errorf("the program was started: %v", calls)
	}
}

// A remaining time shorter than the process start once made the kill timer fire
// before cmd.Process existed and crashed the whole process.
func TestSpawnRunnerDeadlineShorterThanStart(t *testing.T) {
	fake := terminaltest.New(t, hanging)
	for _, remaining := range []time.Duration{100 * time.Microsecond, 300 * time.Microsecond, 600 * time.Microsecond, time.Millisecond} {
		t.Run(remaining.String(), func(t *testing.T) {
			for range 100 {
				ctx, cancel := context.WithTimeout(context.Background(), remaining)
				res, err := SpawnRunner(ctx, fake.Program, []string{"run"})
				cancel()
				expired := errors.Is(err, context.DeadlineExceeded)
				killed := err == nil && res.Code != 0
				if !expired && !killed {
					t.Fatalf("code = %d, err = %v, want an expired or killed command", res.Code, err)
				}
			}
		})
	}
}

func TestSpawnRunnerKillsAtDeadline(t *testing.T) {
	fake := terminaltest.New(t, hanging)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	started := time.Now()
	res, err := SpawnRunner(ctx, fake.Program, []string{"run"})
	if elapsed := time.Since(started); elapsed >= 5*time.Second {
		t.Errorf("returned after %v, want under 5s", elapsed)
	}
	if err != nil || res.Code == 0 {
		t.Errorf("code = %d, err = %v, want a non-zero code without error", res.Code, err)
	}
}

func TestSpawnRunnerWithoutDeadlineRunsToCompletion(t *testing.T) {
	fake := terminaltest.New(t, terminaltest.Reply{Sleep: 100 * time.Millisecond, Stdout: "out", Stderr: "err", Code: 7})
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, ctx := range map[string]context.Context{"background": context.Background(), "canceled": canceled} {
		t.Run(name, func(t *testing.T) {
			res, err := SpawnRunner(ctx, fake.Program, []string{"run"})
			if err != nil || res.Code != 7 || res.Stdout != "out" || res.Stderr != "err" {
				t.Errorf("result = %+v, err = %v", res, err)
			}
		})
	}
}
