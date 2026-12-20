package remote_test

import (
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRetirementChecksCompletedHandoffReceipt(t *testing.T) {
	f := newSharedFixture(t, true)
	s := f.a
	run, h, tip := f.tail(t, [3]string{"", "stage", ""})
	check := func(done bool) {
		t.Helper()
		f.legacyStore(t, func(tx *board.Tx) error {
			view, err := tx.RetirementView(true)
			if err != nil {
				return err
			}
			if (len(view.Blockers) == 0) != done {
				t.Fatalf("done=%t blockers=%+v", done, view.Blockers)
			}
			return nil
		})
	}
	check(false)
	f.reviewTail(t, h, tip)
	_, err := launch.DeliverShared(t.Context(), s, nil, run, "approved", "", nil)
	testassert.NoErr(t, err)
	_, err = s.CompleteTail(t.Context(), run, nil)
	testassert.NoErr(t, err)
	finish, err := s.FinishHandoff(t.Context(), h.Tail)
	testassert.NoErr(t, err)
	testassert.Eq(t, finish.State, "complete")
	check(true)
}
