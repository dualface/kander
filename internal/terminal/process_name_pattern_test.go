package terminal

import (
	"errors"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestReverseLookupProcessMatchInCustomTerminalDefinition(t *testing.T) {
	resetLanguage(t)
	backend := declarativeOp(t, OpReverseLookup, `{
		"steps": [{"store": "list", "argv": ["list"]}],
		"rows": {
			"from": "list",
			"fields": {
				"pane": "regex:^([^\\t]+)\\t",
				"proc": "regex:^[^\\t]+\\t([^\\t]+)\\t",
				"marker": "regex:^[^\\t]+\\t[^\\t]+\\t([^\\t]+)$"
			},
			"match": [["field:row.marker={reference}", "field:row.proc={process_name}"]],
			"result": {"container": "{row.pane}", "pane": "{row.pane}"},
			"messages": {"none": {"or": ["no {process_name} pane"]}}
		}
	}`, nil)

	claude, ok := config.LookupAgent("claude")
	testassert.True(t, ok)
	identity := Identity{
		Agent:        "claude",
		Reference:    "session-1",
		ProcessName:  func() (string, error) { return claude.ProcessName, nil },
		ProcessMatch: claude.MatchesProcessName,
	}

	fake := terminaltest.New(t, reply("p1\t2.1.358\tsession-1\n", "list"))
	found, err := backend.ReverseLookup(t.Context(), fakeConn(fake), identity)
	testassert.NoErr(t, err)
	testassert.Eq(t, found.Pane, "p1")

	fakeBadMarker := terminaltest.New(t, reply("p1\t2.1.358\tsession-other\n", "list"))
	_, err = backend.ReverseLookup(t.Context(), fakeConn(fakeBadMarker), identity)
	testassert.Err(t, err)
	testassert.Eq(t, err.Error(), "no claude pane")

	fakeNonMatch := terminaltest.New(t, reply("p1\tzsh\tsession-1\n", "list"))
	_, err = backend.ReverseLookup(t.Context(), fakeConn(fakeNonMatch), identity)
	testassert.Err(t, err)
	testassert.Eq(t, err.Error(), "no claude pane")

	exactOnly := Identity{
		Agent:       "claude",
		Reference:   "session-1",
		ProcessName: func() (string, error) { return "claude", nil },
	}
	_, err = backend.ReverseLookup(t.Context(), fakeConn(fake), exactOnly)
	testassert.Err(t, err)

	negated := declarativeOp(t, OpReverseLookup, `{
		"steps": [{"store": "list", "argv": ["list"]}],
		"rows": {
			"from": "list",
			"fields": {
				"pane": "regex:^([^\\t]+)\\t",
				"proc": "regex:^[^\\t]+\\t([^\\t]+)$"
			},
			"match": [["!field:row.proc={process_name}"]],
			"result": {"container": "{row.pane}", "pane": "{row.pane}"}
		}
	}`, nil)
	fakeNeg := terminaltest.New(t, reply("p1\t2.1.358\np2\tzsh\n", "list"))
	foundNeg, err := negated.ReverseLookup(t.Context(), fakeConn(fakeNeg), identity)
	testassert.NoErr(t, err)
	testassert.Eq(t, foundNeg.Pane, "p2")

	failing := Identity{
		Agent:        "claude",
		Reference:    "session-1",
		ProcessName:  func() (string, error) { return "", errors.New("def missing") },
		ProcessMatch: claude.MatchesProcessName,
	}
	_, err = backend.ReverseLookup(t.Context(), fakeConn(fake), failing)
	testassert.Err(t, err)
	testassert.Eq(t, err.Error(), "def missing")
}
