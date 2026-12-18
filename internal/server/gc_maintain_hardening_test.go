package server

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestServerGCJSONCancelledEmitsStructuredError(t *testing.T) {
	dir := t.TempDir()
	oldInterrupt := gcInterrupt
	oldServerURL := gcServerURL
	defer func() {
		gcInterrupt = oldInterrupt
		gcServerURL = oldServerURL
	}()
	gcServerURL = func() (string, error) { return "http://127.0.0.1:1", nil }

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	gcInterrupt = func() (context.Context, context.CancelFunc) { return ctx, func() {} }

	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewGCCommand(), "--data", dir, "--yes", "--json")
	})
	testassert.Eq(t, code, 1, "stderr=%q", stderr)
	testassert.Eq(t, stdout, "")
	var envelope struct {
		Error command.Notice `json:"error"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(stderr), &envelope), "stderr=%q", stderr)
	testassert.Eq(t, envelope.Error.Code, "cancelled")
}

func TestServerGCInvalidBoolBeforeJSONEmitsJSONUsage(t *testing.T) {
	for _, args := range [][]string{
		{"--yes=maybe", "--json"},
		{"--json", "--yes=maybe"},
	} {
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(NewGCCommand(), args...)
		})
		testassert.Eq(t, code, 2, "args=%v stderr=%q", args, stderr)
		testassert.Eq(t, stdout, "")
		var envelope struct {
			Error command.Notice `json:"error"`
		}
		testassert.NoErr(t, json.Unmarshal([]byte(stderr), &envelope), "args=%v stderr=%q", args, stderr)
		testassert.Eq(t, envelope.Error.Code, command.CodeUsage)
	}
}

func TestMaintainUsageErrorsAreLocalized(t *testing.T) {
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	t.Setenv(config.EnvLang, "cn")
	config.BindEffectiveLanguage()

	code, _, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewMaintainCommand(), "--reset-events", "--project", "demo", "--maintenance")
	})
	testassert.Eq(t, code, 2)
	testassert.Contains(t, stderr, config.Text("server.maintain_reset_events_project_conflict"), "stderr=%q", stderr)

	code, _, stderr = commandtest.Capture(func() int {
		return commandtest.Run(NewMaintainCommand(), "--reset-events")
	})
	testassert.Eq(t, code, 2)
	testassert.Contains(t, stderr, config.Text("server.maintain_reset_events_requires_maintenance"), "stderr=%q", stderr)
}
