package eventstore

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

func TestConcurrentAppendReadHistoryAndPrune(t *testing.T) {
	dir := t.TempDir()
	baseTime := time.Date(2026, 12, 14, 19, 0, 0, 0, time.UTC)
	var tick atomic.Int64
	store, err := Open(dir, func() time.Time {
		n := tick.Add(1)
		return baseTime.Add(time.Duration(n) * time.Millisecond)
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	const (
		writerCount  = 4
		batchesEach  = 25
		recordsBatch = 4
	)

	var (
		wg          sync.WaitGroup
		writersDone atomic.Bool
		errMu       sync.Mutex
		firstErr    error
	)
	recordErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
	}

	// Concurrent writers.
	for w := range writerCount {
		wg.Go(func() {
			projectID := fmt.Sprintf("p-%d", w%2)
			for b := range batchesEach {
				recs := make([]Record, recordsBatch)
				for k := range recordsBatch {
					recs[k] = Record{
						OutboxID: fmt.Sprintf("w%d-b%d-k%d", w, b, k),
						Event: api.Event{
							ProjectID: projectID,
							Kind:      api.EventTaskChanged,
							Type:      api.EventTypeTaskCreated,
							TaskID:    fmt.Sprintf("task-%d-%d", w, b),
							Data:      []byte(`{"ok":true}`),
						},
					}
				}
				inserted, err := store.AppendBatch(ctx, recs)
				if err != nil {
					recordErr(fmt.Errorf("writer %d batch %d: %w", w, b, err))
					return
				}
				if len(inserted) != recordsBatch {
					recordErr(fmt.Errorf("writer %d batch %d inserted %d; want %d", w, b, len(inserted), recordsBatch))
					return
				}
				for i := 1; i < len(inserted); i++ {
					if inserted[i].Seq <= inserted[i-1].Seq {
						recordErr(fmt.Errorf("non-monotonic seq inside batch: %d <= %d", inserted[i].Seq, inserted[i-1].Seq))
						return
					}
				}
			}
		})
	}

	// Concurrent ReadPage readers checking snapshot consistency.
	var readerWG sync.WaitGroup
	for r := range 3 {
		readerWG.Go(func() {
			cursor := ""
			for !writersDone.Load() {
				page, err := store.ReadPage(ctx, ReadPageRequest{
					Cursor: cursor,
					Types:  []string{"task.*"},
					Limit:  16,
				})
				if err != nil {
					recordErr(fmt.Errorf("reader %d ReadPage: %w", r, err))
					return
				}
				// Verify strict monotonicity within every returned page.
				for i := 1; i < len(page.Events); i++ {
					if page.Events[i].Seq <= page.Events[i-1].Seq {
						recordErr(fmt.Errorf("reader %d non-monotonic page seqs %d <= %d", r, page.Events[i].Seq, page.Events[i-1].Seq))
						return
					}
				}
				_, curSeq, ok := ParseCursor(page.Cursor)
				if !ok {
					recordErr(fmt.Errorf("reader %d got malformed cursor %q", r, page.Cursor))
					return
				}
				if len(page.Events) > 0 && page.Events[len(page.Events)-1].Seq > curSeq {
					recordErr(fmt.Errorf("reader %d event seq %d exceeds cursor seq %d", r, page.Events[len(page.Events)-1].Seq, curSeq))
					return
				}
				cursor = page.Cursor
			}
		})
	}

	// Concurrent QueryHistory reader verifying snapshot consistency.
	readerWG.Go(func() {
		for !writersDone.Load() {
			hist, err := store.QueryHistory(ctx, HistoryRequest{Order: "desc", Limit: 20})
			if err != nil {
				recordErr(fmt.Errorf("QueryHistory: %w", err))
				return
			}
			for i, ev := range hist.Events {
				if ev.Seq > hist.HeadSeq {
					recordErr(fmt.Errorf("history event seq %d exceeds snapshot head_seq %d", ev.Seq, hist.HeadSeq))
					return
				}
				if i > 0 && ev.Seq >= hist.Events[i-1].Seq {
					recordErr(fmt.Errorf("desc history not strictly decreasing: %d >= %d", ev.Seq, hist.Events[i-1].Seq))
					return
				}
			}
		}
	})

	// Concurrent pruner trimming old rows while writers and readers run.
	readerWG.Go(func() {
		var lastThrough uint64
		for !writersDone.Load() {
			res, err := store.Prune(ctx, PruneRequest{
				MaxRows:   60,
				BatchSize: 15,
			})
			if err != nil {
				recordErr(fmt.Errorf("Prune: %w", err))
				return
			}
			if res.PrunedThrough < lastThrough {
				recordErr(fmt.Errorf("pruned_through_seq regressed: %d < %d", res.PrunedThrough, lastThrough))
				return
			}
			lastThrough = res.PrunedThrough
		}
	})

	wg.Wait()
	writersDone.Store(true)
	readerWG.Wait()

	if firstErr != nil {
		t.Fatal(firstErr)
	}

	_, headSeq, err := store.HeadCursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantTotal := uint64(writerCount * batchesEach * recordsBatch)
	if headSeq != wantTotal {
		t.Fatalf("final headSeq = %d; want %d", headSeq, wantTotal)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Reopen runs PRAGMA quick_check to confirm DB integrity after concurrent load.
	verified, err := Open(dir, nil)
	if err != nil {
		t.Fatalf("reopen after concurrent load: %v", err)
	}
	if err := verified.Close(); err != nil {
		t.Fatal(err)
	}
}
