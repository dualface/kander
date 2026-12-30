package launch

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestAutoDismissIsBoundToTheLaunchedExecution(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	for _, mode := range []string{"on", "off"} {
		t.Run(mode, func(t *testing.T) {
			cfg, session, card, _, root := remoteLifecycleFixture(t, "auto-dismiss-"+mode)
			t.Setenv(process.EnvAutoDismiss, "inherited")
			cfg.AutoDismiss = mode == "on"
			result, err := StartRemote("claude", "tmux", card.TaskID)
			testassert.NoErr(t, err)
			cfg.AutoDismiss = !cfg.AutoDismiss
			command := lastCommand(t, root)
			body := testkit.ReadFile(t, taskFileFromCommand(t, command))
			testassert.Eq(t, strings.Contains(command, process.EnvAutoDismiss+"="+result.executionID), mode == "on", command)
			testassert.Eq(t, strings.Contains(body, "This terminal needs a completion signal"), mode == "on", body)
			testassert.Eq(t, strings.Contains(body, "Keep this task session open"), mode == "off", body)
			markRemoteExecutorStopped(t, session, card.TaskID)
			next, err := ResumeRemote("claude", "tmux", card.TaskID, "Continue work", "user-approved", "", mode == "on")
			testassert.NoErr(t, err)
			testassert.False(t, next.executionID == result.executionID)
			command = lastCommand(t, root)
			body = testkit.ReadFile(t, taskFileFromCommand(t, command))
			testassert.Eq(t, strings.Contains(command, process.EnvAutoDismiss+"="+next.executionID), mode == "off", command)
			testassert.Eq(t, strings.Contains(body, "Keep this task session open"), mode == "on", body)
		})
	}
}
