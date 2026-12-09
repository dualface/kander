package board

import (
	"errors"
	"strings"
	"testing"
)

func TestMoveResultPolicy(t *testing.T) {
	const target = "20260101-original-task"
	cases := []struct {
		name, to string
		options  MoveOptions
		refusal  *Error
	}{
		{"cancel", "archived", MoveOptions{Result: "cancelled", Reason: "reason", Decision: "decision"}, nil},
		{"duplicate", "archived", MoveOptions{Result: "duplicate", Reason: "reason", Decision: "decision", DuplicateOf: target}, nil},
		{"wontfix", "archived", MoveOptions{Result: "wontfix", Reason: "reason", Decision: "decision"}, nil},
		{"trash", "trash", MoveOptions{Result: "trashed", Reason: "reason", Decision: "decision"}, nil},
		{"owner before result", "archived", MoveOptions{Owner: "agent", Result: "unknown"}, kanbanError("board.transaction_invalid", "--owner")},
		{"result before decision", "archived", MoveOptions{Result: "unknown"}, kanbanError("board.transaction_invalid", "--result")},
		{"completed from backlog", "archived", MoveOptions{Result: "completed"}, kanbanError("board.transaction_invalid", "--result")},
		{"decision before duplicate target", "archived", MoveOptions{Result: "duplicate", Reason: "reason", Decision: " "}, kanbanError("board.transaction_decision_required")},
		{"missing duplicate target", "archived", MoveOptions{Result: "duplicate", Reason: "reason", Decision: "decision"}, kanbanError("board.invalid_task_id", "")},
		{"empty stored result", "archived", MoveOptions{Reason: "reason", Decision: "decision"}, kanbanError("board.before_moving_to_archived_set_a_valid_result", "cancelled, completed, duplicate, wontfix")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			before := transactionCard(t, root, "result", false)
			_, err := MoveWithOptions(before.Entry, root, tc.to, tc.options)
			after := transactionSnapshot(t, root, before.Entry.TaskID)
			if tc.refusal != nil {
				var got *Error
				if !errors.As(err, &got) || *got != *tc.refusal {
					t.Fatalf("move returned %v, want %v", err, tc.refusal)
				}
				if after.Entry.State != before.Entry.State || after.Revision != before.Revision || after.Text != before.Text {
					t.Fatal("refused move changed the card")
				}
				return
			}
			if err != nil || after.Entry.State != tc.to || after.Revision != before.Revision+1 ||
				resultFrom(after.Text) != tc.options.Result || !strings.Contains(after.Text, `"decision_reference":"decision"`) {
				t.Fatalf("move returned %v, state %s, revision %d, result %q", err, after.Entry.State, after.Revision, resultFrom(after.Text))
			}
		})
	}
}

func TestMoveInheritsStoredResult(t *testing.T) {
	const id = "20260101-inherited-task"
	const duplicate = "20260101-original-task"
	for _, tc := range []struct {
		from, to, result, duplicateOf, wantError string
	}{
		{"done", "archived", "completed", "", ""},
		{"done", "archived", "wontfix", "", ""},
		{"backlog", "archived", "wontfix", "", ""},
		{"backlog", "archived", "completed", "", "board.transaction_invalid"},
		{"backlog", "archived", "unknown", "", "board.before_moving_to_archived_set_a_valid_result"},
		{"backlog", "trash", "unknown", "", "board.before_moving_to_trash_set_trashed"},
		{"backlog", "archived", "duplicate", duplicate, ""},
		{"backlog", "trash", "duplicate", "", "board.invalid_task_id"},
		{"backlog", "trash", "duplicate", duplicate, "board.before_moving_to_trash_set_trashed"},
	} {
		t.Run(tc.from+"-"+tc.to+"-"+tc.result+"-"+tc.duplicateOf, func(t *testing.T) {
			root := tempBoard(t)
			writeGroupCard(t, root, tc.from, id, "- RESULT: "+tc.result, "")
			before := transactionSnapshot(t, root, id)
			_, err := MoveWithOptions(before.Entry, root, tc.to, MoveOptions{
				Reason: "reason", Decision: "decision", DuplicateOf: tc.duplicateOf,
			})
			after := transactionSnapshot(t, root, id)
			if tc.wantError != "" {
				var got *Error
				if !errors.As(err, &got) || got.Code != tc.wantError {
					t.Fatalf("move returned %v, want %s", err, tc.wantError)
				}
				if after.Revision != before.Revision || after.Text != before.Text || after.Entry.State != tc.from {
					t.Fatal("refused move changed the card")
				}
				return
			}
			if err != nil || resultFrom(after.Text) != tc.result || after.Entry.State != tc.to || after.Revision != before.Revision+1 {
				t.Fatalf("move returned %v, state %s, revision %d, result %q", err, after.Entry.State, after.Revision, resultFrom(after.Text))
			}
		})
	}
}

func TestOrdinaryMoveDecision(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "reclaim-options", false)
	for _, tc := range []struct {
		name, from, to string
		options        MoveOptions
		allowed        bool
	}{
		{"reclaim", "review", "working", MoveOptions{Decision: "resume", Owner: "executor"}, true},
		{"no owner", "review", "working", MoveOptions{Decision: "resume"}, false},
		{"first start", "todo", "working", MoveOptions{Decision: "resume", Owner: "executor"}, false},
		{"with reason", "review", "working", MoveOptions{Decision: "resume", Owner: "executor", Reason: " "}, false},
		{"with duplicate", "review", "working", MoveOptions{Decision: "resume", Owner: "executor", DuplicateOf: "other"}, false},
		{"ordinary move", "working", "review", MoveOptions{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, err := moveMetadata(s.Text, tc.from, tc.to, tc.options)
			if tc.allowed {
				if err != nil || MetadataFrom(text, FieldOwner) != tc.options.Owner {
					t.Fatalf("move metadata returned %v, owner %q", err, MetadataFrom(text, FieldOwner))
				}
				return
			}
			var got *Error
			if !errors.As(err, &got) || *got != *kanbanError("board.transaction_invalid", "termination options") {
				t.Fatalf("expected termination options refusal, got %v", err)
			}
		})
	}
}
