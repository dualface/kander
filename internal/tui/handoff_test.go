package tui

import (
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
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
	lines := (&App{Model: m}).boardCardLines(card, 100)
	testassert.Len(t, lines, 4, "handoff card should have status line")
	testassert.Contains(t, lines[3], "stop_write_required")
	f.Reason, f.Finish, f.Action = "", "complete", "kander start report next"
	testassert.True(t, m.SetBoard(payload))
	testassert.Contains(t, remote.FlowText(f), f.Action)
}

func TestCardFlowStatusLineRulesAndText(t *testing.T) {
	app := labelTestApp()
	base := Task{
		TaskID: "20261222-web-uiv2-board-v2-task", Title: "Redesign the Web board", State: "todo",
		Type: "Feature", Time: "2026-12-22 11:40", Difficulty: "hard", Risk: "medium", Scale: "M",
	}
	baseLines := app.boardCardLines(base, 44)
	testassert.Len(t, baseLines, 3, "card without flow")
	testassert.Eq(t, baseLines[2], "12-22 11:40 · Fe/Ha/Me/M")

	for _, tc := range []struct {
		name       string
		flow       *board.TaskFlow
		wantFourth bool
		wantText   string
	}{
		{
			name:       "standalone without start or reason",
			flow:       &board.TaskFlow{Role: board.HandoffRoleStandalone, Status: "active"},
			wantFourth: false,
		},
		{
			name:       "standalone confirmed without reason",
			flow:       &board.TaskFlow{Role: board.HandoffRoleStandalone, Status: "active", Start: &board.ScheduledStart{State: board.ScheduleConfirmed}},
			wantFourth: false,
		},
		{
			name:       "standalone waiting with reason",
			flow:       &board.TaskFlow{Role: board.HandoffRoleStandalone, Status: "active", Reason: "awaiting_completion", Start: &board.ScheduledStart{State: board.ScheduleWaiting}},
			wantFourth: true,
			wantText:   "! awaiting_completion · active · waiting",
		},
		{
			name:       "standalone confirmed with reason",
			flow:       &board.TaskFlow{Role: board.HandoffRoleStandalone, Status: "active", Reason: "manual_hold", Start: &board.ScheduledStart{State: board.ScheduleConfirmed}},
			wantFourth: true,
			wantText:   "! manual_hold · active · confirmed",
		},
		{
			name:       "standalone waiting without reason",
			flow:       &board.TaskFlow{Role: board.HandoffRoleStandalone, Status: "active", Start: &board.ScheduledStart{State: board.ScheduleWaiting}},
			wantFourth: true,
			wantText:   "active · waiting",
		},
		{
			name:       "head confirmed without reason",
			flow:       &board.TaskFlow{Role: board.HandoffRoleHead, Status: "active", Next: "next-card", Start: &board.ScheduledStart{State: board.ScheduleConfirmed}},
			wantFourth: true,
			wantText:   "active · confirmed → next-card",
		},
		{
			name:       "middle without status falls back to not authorized",
			flow:       &board.TaskFlow{Role: board.HandoffRoleMiddle, Previous: "prev-card", Next: "next-card"},
			wantFourth: true,
			wantText:   config.Text("handoff.not_authorized") + " → next-card",
		},
		{
			name:       "tail with finish and previous",
			flow:       &board.TaskFlow{Role: board.HandoffRoleTail, Status: "active", Outcome: "completed", Finish: "complete", Previous: "prev-card"},
			wantFourth: true,
			wantText:   "completed · complete ← prev-card",
		},
		{
			name:       "sanitizes terminal escapes",
			flow:       &board.TaskFlow{Role: board.HandoffRoleTail, Status: "active", Reason: "bad\x1b[31m\nreason", Previous: "prev\x1b[0m"},
			wantFourth: true,
			wantText:   "! bad reason · active ← prev",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			card := base
			card.Flow = tc.flow
			lines := app.boardCardLines(card, 100)
			testassert.Eq(t, lines[2], app.boardCardLines(base, 100)[2], "meta line changed by Flow")
			if !tc.wantFourth {
				testassert.Len(t, lines, 3, "unexpected status line: %v", lines)
				return
			}
			testassert.Len(t, lines, 4, "missing status line: %v", lines)
			testassert.Eq(t, lines[3], tc.wantText)
		})
	}
}
