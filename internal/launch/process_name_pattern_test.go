package launch

import (
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestWatchPaneEntryMatchesProcessNamePattern(t *testing.T) {
	resetLang(t)
	terminal.Register(scriptedPane{})
	shortPaneEntryTimeout(t, 200*time.Millisecond)
	dir, other := t.TempDir(), t.TempDir()

	var plan LaunchPlan
	plan.Launcher = "pane-entry-test"
	testassert.NoErr(t, applyAgentDelivery(&plan, config.DefaultConfig(), "claude"))

	t.Run("version process name marks pane entered", func(t *testing.T) {
		paneEntryScript.directories = []string{other}
		paneEntryScript.facts = []terminal.PaneFacts{{Command: "2.1.358", Dead: "0"}}
		paneEntryScript.factsErr = nil
		paneEntryScript.polls, paneEntryScript.blocked = 0, false
		got, err := watchPaneEntry(plan, "%1", dir)
		testassert.NoErr(t, err)
		testassert.Eq(t, got, paneEntered)
		testassert.Eq(t, paneEntryScript.polls, 1)
	})

	t.Run("non-matching process name stays unconfirmed", func(t *testing.T) {
		paneEntryScript.directories = []string{other}
		paneEntryScript.facts = []terminal.PaneFacts{{Command: "v2.1.358", Dead: "0"}}
		paneEntryScript.factsErr = nil
		paneEntryScript.polls, paneEntryScript.blocked = 0, false
		got, err := watchPaneEntry(plan, "%1", dir)
		testassert.NoErr(t, err)
		testassert.Eq(t, got, paneUnconfirmed)
	})
}
