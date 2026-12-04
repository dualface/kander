package liveness

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func TestSubscriptionReadStatusClassifiesServiceRefusals(t *testing.T) {
	refusal := transactionPendingRefusal()
	for _, test := range []struct {
		name string
		err  error
		want string
	}{
		{"transaction pending refusal", refusal, "recoverable"},
		{"refusal joined with the read deadline", errors.Join(context.DeadlineExceeded, refusal), "recoverable"},
		{"wrapped refusal", fmt.Errorf("read: %w", refusal), "recoverable"},
		{"not ready without board code", &api.Error{Code: api.CodeNotReady}, "invalid"},
		{"internal", &api.Error{Code: api.CodeInternal}, "invalid"},
		{"local unfinished transaction", &board.Error{Code: "board.transaction_pending"}, "recoverable"},
		{"deadline", context.DeadlineExceeded, "maintenance"},
		{"canceled", context.Canceled, "maintenance"},
		{"other", errors.New("x"), "invalid"},
	} {
		if got := subscriptionReadStatus(test.err); got != test.want {
			t.Errorf("%s: %q, want %q", test.name, got, test.want)
		}
	}
}
