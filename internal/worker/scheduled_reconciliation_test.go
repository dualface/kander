package worker

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestScheduleReconciliationBackoff(t *testing.T) {
	now := time.Unix(400, 0)
	c, err := client.New("http://127.0.0.1:1", "host")
	testassert.NoErr(t, err)
	order := api.StartOrder{ID: "so-replay", TaskID: "20261219-join-task", State: api.StartOrderAccepted, ScheduleAttempt: 1, TargetClientID: c.ClientID(), Generation: 2}
	h := hostAgent{o: Options{Now: func() time.Time { return now }}, known: map[string]string{order.ID: c.ServerURL()}, queue: make(chan queuedOrder, 3)}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	beat := func(o api.StartOrder) { h.takeOrders(t.Context(), log, c, []api.StartOrder{o}) }
	for _, seconds := range []int{5, 10, 20, 40, 60, 60} {
		h.deferReconciliation(order)
		now = now.Add(time.Duration(seconds)*time.Second - time.Millisecond)
		h.deferReconciliation(order)
		beat(order)
		testassert.Eq(t, len(h.queue), 0)
		now = now.Add(time.Millisecond)
		other := order
		other.Generation++
		beat(other)
		testassert.Eq(t, len(h.queue), 0)
		beat(order)
		beat(order)
		testassert.Eq(t, len(h.queue), 1)
		testassert.Eq(t, (<-h.queue).order.ID, order.ID)
	}
	h.forgetFinished(c.ServerURL(), nil)
	testassert.Eq(t, len(h.reconcile), 0)
}
