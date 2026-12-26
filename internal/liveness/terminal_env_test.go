package liveness

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
)

var (
	testInjectedReadMu  sync.Mutex
	testInjectedReadErr = map[string]error{}
)

func init() {
	readSubscriptionFacts = func(s *subscription, ctx context.Context, root string) (subscriptionFacts, error) {
		if s.service != nil {
			return s.readContext(ctx, root)
		}
		testInjectedReadMu.Lock()
		injected := testInjectedReadErr[root]
		testInjectedReadMu.Unlock()
		if injected != nil {
			return subscriptionFacts{}, injected
		}
		var facts subscriptionFacts
		facts.observedAt = nowFn().UTC()
		ctx, cancel := context.WithTimeout(ctx, subscriptionReadTimeout)
		defer cancel()
		var err error
		ids := s.opts.Watch
		if !uniqueStrings(ids) {
			return facts, fmt.Errorf("%s", t("liveness.watched_target_duplicates_a_member_task", "--watch"))
		}
		err = boardtest.Read(root, func(r *board.ReadTx) error {
			facts.scanned, err = r.ScanDispatches(ids)
			return err
		})
		facts.observedAt = nowFn().UTC()
		if err != nil {
			return facts, err
		}
		facts, err = s.expandFacts(facts)
		if err != nil {
			return facts, err
		}
		return facts, nil
	}
}

func TestMain(m *testing.M) {
	terminaltest.ClearEnv()
	os.Exit(m.Run())
}
