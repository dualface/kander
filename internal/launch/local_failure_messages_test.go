package launch

import (
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

func TestLaunchFailureMessagesFollowRepositoryBinding(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "origin", true: "local"}[local], func(t *testing.T) {
			resetLang(t)
			config.ApplyLanguageArgument([]string{"--lang", "en"})
			t.Setenv(remote.EnvExecutionID, "")
			binding := "https://example.invalid/project.git"
			if local {
				binding = api.LocalRemote("host", strings.Repeat("a", 64))
			}
			session := &remote.Session{Home: t.TempDir(), ServerURL: "http://127.0.0.1:7979", Info: api.Project{ID: "p-messages", Remote: binding}}
			id := "remote.takeover_source_missing"
			if local {
				id = "remote.local_takeover_source_missing"
			}
			_, err := prepareRemoteRestart(t.Context(), session, api.Task{TaskID: "missing-base", State: "working"}, t.TempDir(), remoteLaunchInput{Decision: "explicitly take over"})
			if err == nil || err.Error() != config.Text(id) {
				t.Fatalf("takeover=%v", err)
			}
			id = "remote.reconcile_verify_interrupted"
			if local {
				id = "remote.local_reconcile_verify_interrupted"
			}
			args := []any{"member", "deadline expired", time.Second, "request.json"}
			if got := reconcileInterruptedMessage(session, args...); got != config.Text(id, args...) {
				t.Fatalf("reconcile=%s", got)
			}
		})
	}
}
