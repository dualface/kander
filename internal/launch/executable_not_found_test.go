package launch

import (
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
)

// probe.Error and launch.Error unwrap to their cause, so errors.Is finds the sentinel.
func TestErrorsUnwrapToExecutableNotFound(t *testing.T) {
	for _, err := range []interface {
		error
		Unwrap() error
	}{
		&probe.Error{Message: "probe", Err: process.ErrExecutableNotFound},
		&Error{Message: "launch", Err: process.ErrExecutableNotFound},
	} {
		if err.Unwrap() != process.ErrExecutableNotFound || !errors.Is(err, process.ErrExecutableNotFound) {
			t.Fatalf("%T does not reach the sentinel: %v", err, err)
		}
	}
	if errors.Is(launchError("launch.task_id_is_required"), process.ErrExecutableNotFound) {
		t.Fatal("an error without a cause reached the sentinel")
	}
}

// kander start --json reports an agent or a terminal program missing from PATH with the code
// executable_not_found, and a missing environment variable of the terminal definition with
// another code.
func TestStartJSONCodeOfMissingExecutables(t *testing.T) {
	skipOnWindows(t)
	for _, tc := range []struct {
		name, agent string
		setup       func(t *testing.T, cfg *config.Config, fakeRoot string)
		want        bool
	}{
		{"agent", "custom", func(t *testing.T, _ *config.Config, fakeRoot string) {
			installGlobalAgent(t, "custom", map[string]any{
				"path":    filepath.Join(fakeRoot, "missing-agent"),
				"args":    map[string]any{"start": []string{}, "resume": []string{"resume", "{session}"}},
				"session": map[string]any{"mode": "none"},
			})
		}, true},
		{"terminal", "codex", func(t *testing.T, _ *config.Config, _ string) {
			previous := lookPath
			lookPath = func(name string) (string, error) {
				if name == "tmux" {
					return "", exec.ErrNotFound
				}
				return previous(name)
			}
			t.Cleanup(func() { lookPath = previous })
		}, true},
		{"environment", "codex", func(t *testing.T, _ *config.Config, _ string) {
			t.Setenv("TMUX", "")
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _, task, _, fakeRoot := remoteLifecycleFixture(t, "missing-executable-"+tc.name)
			tc.setup(t, cfg, fakeRoot)
			status, stdout, stderr := runJSON(func() int { return runStart(tc.agent, "tmux", []string{task.TaskID}) })
			var object struct {
				Error command.Notice `json:"error"`
			}
			if status != 1 || stdout != "" || json.Unmarshal([]byte(stderr), &object) != nil || object.Error.Code == "" {
				t.Fatalf("status=%d stdout=%q stderr=%q", status, stdout, stderr)
			}
			if got := object.Error.Code == CodeExecutableNotFound; got != tc.want {
				t.Fatalf("code=%q message=%q, want executable_not_found=%t", object.Error.Code, object.Error.Message, tc.want)
			}
		})
	}
}
