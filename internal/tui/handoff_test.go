package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestHandoffFlowRefresh(t *testing.T) {
	m := newBoardModel(false)
	f := &board.TaskFlow{Role: board.HandoffRoleHead, Status: "active", Next: "next", Outcome: "pending", Action: "kander start status next"}
	card := Task{TaskID: "head", State: "handed_off", Flow: f}
	payload := BoardPayload{Tasks: []Task{card}}
	testassert.True(t, m.SetBoard(payload))
	testassert.True(t, slices.Contains(m.States(), "handed_off"))
	testassert.True(t, !m.SetBoard(payload))
	f.Reason = "stop_write_required"
	testassert.True(t, m.SetBoard(payload))
	testassert.Contains(t, strings.Join((&App{Model: m}).boardCardLines(card, 100), " "), "stop_write_required")
	f.Reason, f.Finish, f.Action = "", "complete", "kander start report next"
	testassert.True(t, m.SetBoard(payload))
	testassert.Contains(t, remote.FlowText(f), f.Action)
}
