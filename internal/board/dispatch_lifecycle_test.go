package board

import (
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestDecisionOnlyAppliesToReclaim(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorTodo(t, root, "ordinary-claim")
	testassert.NotEq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "codex", Decision: "unused"}), 0, "ordinary claim accepted decision")
	testassert.Eq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "codex"}), 0, "ordinary claim failed")

	first := transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(first.Entry, root, "review")))
	testassert.NotEq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "codex"}), 0, "never-bound reclaim skipped decision")
	testassert.Eq(t, moveCardWith(s.Entry.TaskID, "working", MoveOptions{Owner: "codex", Decision: "reclaim"}), 0, "never-bound reclaim failed")

	second := transactionSnapshot(t, root, s.Entry.TaskID)

	second.Text = strings.Replace(second.Text, MetadataFrom(second.Text, FieldStartedAt), MetadataFrom(first.Text, FieldStartedAt), 1)
	testassert.False(t, planCycle(first) == planCycle(second) || claimIdentity(first.Text) == claimIdentity(second.Text), "same-minute claim reused cycle")

	legacy := Snapshot{Entry: s.Entry, Text: "- STARTED_AT: 2026-01-01 00:00\n"}
	testassert.Eq(t, planCycle(legacy), ReviewDigest([]byte(s.Entry.TaskID+"\n2026-01-01 00:00")), "legacy cycle changed")
}

func TestOrderLegacyDispatchesPlacesRoundsWithoutReceipts(t *testing.T) {
	t.Parallel()
	at := func(minute int) time.Time { return time.Date(2026, 10, 1, 12, minute, 0, 0, time.UTC) }
	receipted := func(id string, revision uint64, created time.Time) Dispatch {
		return Dispatch{Schema: 1, Input: DispatchInput{ID: id, CreatedAt: created}, Accepted: &DispatchReceipt{CardRevision: revision}}
	}
	silent := func(id string, created time.Time) Dispatch {
		return Dispatch{Schema: 1, Input: DispatchInput{ID: id, CreatedAt: created}}
	}
	cases := []struct {
		name    string
		records []Dispatch
		want    string
	}{
		{"middle", []Dispatch{receipted("a", 3, at(1)), receipted("c", 9, at(3)), silent("b", at(2))}, "a b c"},
		{"first", []Dispatch{receipted("b", 3, at(2)), silent("a", at(1))}, "a b"},
		{"last", []Dispatch{silent("b", at(2)), receipted("a", 3, at(1))}, "a b"},
		{"several", []Dispatch{silent("c", at(3)), receipted("d", 9, at(4)), silent("b", at(2)), receipted("a", 3, at(1))}, "a b c d"},
		{"a release is a receipt", []Dispatch{{Schema: 1, Input: DispatchInput{ID: "a", CreatedAt: at(9)}, Release: &DispatchRelease{CardRevision: 3}}, receipted("b", 9, at(1))}, "a b"},
		{"equal times beside receipts only", []Dispatch{receipted("a", 3, at(1)), receipted("b", 9, at(1)), silent("c", at(2))}, "a b c"},
		{"missing time", []Dispatch{receipted("a", 3, at(1)), silent("b", time.Time{})}, ""},
		{"same time as the next round", []Dispatch{receipted("a", 3, at(1)), silent("b", at(2)), receipted("c", 9, at(2))}, ""},
		{"same time as the previous round", []Dispatch{receipted("a", 3, at(2)), silent("b", at(2)), receipted("c", 9, at(3))}, ""},
		{"same time as another silent round", []Dispatch{silent("a", at(1)), silent("b", at(1))}, ""},
		{"times disagree with the receipts", []Dispatch{receipted("a", 3, at(5)), receipted("c", 9, at(1)), silent("b", at(3))}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ordered, err := orderLegacyDispatches("task", c.records)
			if c.want == "" {
				testassert.ErrContains(t, err, "legacy dispatch order unknown", "ordered %+v", ordered)

				return
			}
			var got []string
			for _, d := range ordered {
				got = append(got, d.Input.ID)
			}
			testassert.False(t, err != nil || strings.Join(got, " ") != c.want, "ordered %v, want %s, err=%v", got, c.want, err)
		})
	}
}
