package liveness

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

// subscriptionContentionLimit bounds the unavailable window: how long
// consecutive tolerated failures (lock wait timeouts and refusals for an
// unfinished board transaction) may keep a subscription retrying before it
// reports a terminal read-error.
const subscriptionContentionLimit = 30 * time.Second

// transactionPendingCode is the board code of a read refused because a board
// transaction is prepared but not yet committed.
const transactionPendingCode = "board.transaction_pending"

// readSubscriptionFacts is the single read seam; tests replace it to inject
// lock wait timeouts without holding the board lock for the whole limit.
var readSubscriptionFacts = (*subscription).readContext

// subscriptionReadStatus classifies a failed subscription read. A service
// refusal for an unfinished board transaction is recoverable even when the
// read budget also expired during the client's retry wait (errors.Join of
// context.DeadlineExceeded and the refusal), so it is checked before the
// deadline; everything else keeps the board classification.
func subscriptionReadStatus(err error) string {
	var refusal *api.Error
	if errors.As(err, &refusal) && refusal.Code == api.CodeNotReady && refusal.BoardCode == transactionPendingCode {
		return "recoverable"
	}
	return board.SnapshotReadStatus(err)
}

// readTolerant returns the next committed facts. A tolerated failure, a lock
// wait timeout (the read budget expired while the caller context is still
// live) or a refusal for an unfinished board transaction, is retried after
// refresh until consecutive tolerated failures span
// subscriptionContentionLimit. Both kinds share one window start; it lives
// only in this call, so any success clears it. The terminal event takes the
// classification of the failure that crossed the window. Every other failure,
// and the end of the caller context during a read, is reported through
// unavailable at once.
func (s *subscription) readTolerant(ctx context.Context, root string, refresh time.Duration, w io.Writer, output *subscriptionOutputQueue) (subscriptionFacts, error) {
	var unavailableSince time.Time
	for {
		facts, err := readSubscriptionFacts(s, ctx, root)
		if err == nil {
			return facts, nil
		}
		tolerated := ctx.Err() == nil &&
			(errors.Is(err, context.DeadlineExceeded) || subscriptionReadStatus(err) == "recoverable")
		if !tolerated {
			return facts, s.unavailable(w, facts, err)
		}
		now := nowFn()
		if unavailableSince.IsZero() {
			unavailableSince = now
		}
		if now.Sub(unavailableSince) >= subscriptionContentionLimit {
			return facts, s.unavailable(w, facts, err)
		}
		if err := waitContentionRetry(ctx, refresh, output); err != nil {
			return facts, err
		}
	}
}

// waitContentionRetry waits a full refresh. Due heartbeats and dispatch
// confirmation deadlines do not shorten it, and probe results stay in their
// buffered slot until the next successful read polls them.
func waitContentionRetry(ctx context.Context, refresh time.Duration, output *subscriptionOutputQueue) error {
	timer := time.NewTimer(refresh)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-output.done:
		return output.err
	case <-timer.C:
		return nil
	}
}
