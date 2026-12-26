package liveness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func closeSubscriptionFixture(t *testing.T, root, id string) {
	t.Helper()
	p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "subscription-plan", Author: "fixture", Basis: "lifecycle-only test",
		CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []board.ReviewPlanBatch{{BatchID: "subscription-batch", TaskIDs: []string{id},
			Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: map[string]string{"PMQA": "N/A: lifecycle fixture", "Security": "N/A: lifecycle fixture"}}}}
	testassert.NoErr(t, boardtest.CreateReviewPlan(root, p))
	v, err := boardtest.ReadReviewBatchView(root, "subscription-batch")
	testassert.NoErr(t, err)
	r := board.ReviewCloseRequest{BatchID: v.Batch.BatchID, ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "fixture", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(v, r)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(boardtest.CloseReviewBatch(root, r, board.ReviewGitEvidence{CWD: "/repo", Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges})))
}

func fullSubscriptionPipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	reader, writer, err := os.Pipe()
	testassert.NoErr(t, err)
	t.Cleanup(func() { reader.Close(); writer.Close() })
	adapter, cleanup, err := subscriptionFileWriter(writer)
	testassert.NoErr(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	_, err = adapter.WriteContext(ctx, bytes.Repeat([]byte("x"), 4<<20))
	testassert.ErrIs(t, err, context.DeadlineExceeded, "pipe did not block")

	for _, size := range []int{4096, 1} {
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			_, err = adapter.WriteContext(ctx, bytes.Repeat([]byte("x"), size))
			cancel()
			if errors.Is(err, context.DeadlineExceeded) {
				break
			}
			testassert.NoErr(t, err)
		}
	}
	testassert.NoErr(t, cleanup())
	return reader, writer
}

func TestAuditBlockedWriterIgnoresStop(t *testing.T) {
	root, opts, _ := factsMember(t)
	_, writer := fullSubscriptionPipe(t)
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- Subscribe(root, opts, writer, stop) }()
	time.Sleep(20 * time.Millisecond)
	started := time.Now()
	close(stop)
	select {
	case err := <-done:
		testassert.NoErr(t, err)
	case <-time.After(400 * time.Millisecond):
		t.Fatal("blocked writer survived stop")
	}
	t.Logf("full pipe cancellation and writer join: %s", time.Since(started))
}

func TestSubscriptionPipeDeadlineAndFailure(t *testing.T) {
	for _, mode := range []string{"deadline", "broken", "caller-context"} {
		t.Run(mode, func(t *testing.T) {
			root, opts, _ := factsMember(t)
			opts.Heartbeat = 30
			reader, writer := fullSubscriptionPipe(t)
			if mode == "broken" {
				reader.Close()
			}
			ctx := context.Background()
			cancel := func() {}
			if mode == "caller-context" {
				ctx, cancel = context.WithTimeout(ctx, 50*time.Millisecond)
			}
			defer cancel()
			started := time.Now()
			err := subscribeContext(ctx, root, opts, writer, nil)
			testassert.Err(t, err, "output failure reported success")
			testassert.False(t, mode != "broken" && !errors.Is(err, context.DeadlineExceeded), "deadline lost: %v", err)
			bound := subscriptionWriteTimeout + 500*time.Millisecond
			if mode != "deadline" {
				bound = 500 * time.Millisecond
			}
			testassert.False(t, time.Since(started) > bound, "exit exceeded %s: %v", bound, err)
		})
	}
}

func TestSubscriptionSlowConsumerPreservesLines(t *testing.T) {
	reader, writer, err := os.Pipe()
	testassert.NoErr(t, err)
	defer reader.Close()
	defer writer.Close()
	adapter, cleanup, err := subscriptionFileWriter(writer)
	testassert.NoErr(t, err)
	defer cleanup()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q := newSubscriptionOutput(ctx, adapter)
	line := append(bytes.Repeat([]byte("x"), 8191), '\n')
	received := make(chan []byte, 1)
	go func() {
		var out bytes.Buffer
		buf := make([]byte, 1024)
		for out.Len() < 4*len(line) {
			n, err := reader.Read(buf)
			if n > 0 {
				out.Write(buf[:n])
			}
			if err != nil {
				break
			}
			time.Sleep(time.Millisecond)
		}
		received <- out.Bytes()
	}()
	for n := 0; n < 4; n++ {
		testassert.NoErr(t, testassert.ErrOf(q.Write(line)))
	}
	testassert.NoErr(t, q.finish())
	select {
	case data := <-received:
		testassert.True(t, bytes.Equal(data, bytes.Repeat(line, 4)), "slow consumer lost or reordered bytes")
	case <-time.After(time.Second):
		reader.Close()
		<-received
		t.Fatal("slow consumer did not finish")
	}
}

func TestSubscriptionShortWriteFails(t *testing.T) {
	q := newSubscriptionOutput(context.Background(), contextWriteFunc(func(_ context.Context, p []byte) (int, error) { return len(p) - 1, nil }))
	testassert.NoErr(t, testassert.ErrOf(q.Write([]byte("line\n"))))
	testassert.ErrIs(t, q.finish(), io.ErrShortWrite, "short write")
}

func TestSubscriptionBlockedDiagnosticHasDeadline(t *testing.T) {
	_, writer := fullSubscriptionPipe(t)
	started := time.Now()
	testassert.ErrIs(t, writeSubscriptionDiagnostic(writer, "subscription output failed"), context.DeadlineExceeded, "diagnostic deadline")
	testassert.False(t, time.Since(started) > subscriptionWriteTimeout+500*time.Millisecond, "diagnostic blocked exit")
}

type clockEvents struct {
	events  []subscriptionEvent
	onEvent func(subscriptionEvent) error
}

func (w *clockEvents) Write(p []byte) (int, error) {
	var event subscriptionEvent
	if err := json.Unmarshal(p, &event); err != nil {
		return 0, err
	}
	w.events = append(w.events, event)
	if err := w.onEvent(event); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *clockEvents) WriteContext(ctx context.Context, p []byte) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return w.Write(p)
}

func TestAuditChangesSuppressLiveness(t *testing.T) {
	for _, watched := range []bool{false, true} {
		for _, working := range []bool{false, true} {
			name := "watched=" + strconv.FormatBool(watched) + "/working=" + strconv.FormatBool(working)
			t.Run(name, func(t *testing.T) {
				root := tempBoard(t)
				group := time.Now().Format("20060102") + "-clock-group"
				testassert.NoErr(t, testassert.ErrOf(boardtest.NewTask(root, "chore", "clock-moving", "Moving task", "en", false)))
				movingID := todayID("clock-moving")
				movingPath := currentEntry(t, root, movingID).Document
				makeReady(t, movingPath)
				idleID, idlePath := makeWorking(t, "clock-idle", "Unchanged task")
				setTaskGroup(t, idlePath, group)
				setLocation(t, idlePath, "codex", "foreground")
				if !working {
					testassert.NoErr(t, testassert.ErrOf(boardtest.MoveEntry(currentEntry(t, root, idleID), root, "review")))
				}
				opts := subscribeOptions{Watch: []string{idleID}, Refresh: .000001, Heartbeat: .1, Follow: true}
				if watched {
					opts.Watch = []string{movingID, idleID}
				} else {
					setTaskGroup(t, movingPath, group)
					opts.Watch = append(opts.Watch, movingID)
				}
				movingEntry := currentEntry(t, root, movingID)
				state := movingEntry.State

				oldNow := nowFn
				clock := time.Now()
				var clockMu sync.Mutex
				nowFn = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return clock }
				t.Cleanup(func() { nowFn = oldNow })
				stop := make(chan struct{})
				var stopOnce sync.Once
				finish := func() { stopOnce.Do(func() { close(stop) }) }

				moves := make(chan string, 1)
				movesDone := make(chan struct{})
				go func() {
					defer close(movesDone)
					for next := range moves {
						moved, err := boardtest.MoveEntry(movingEntry, root, next)
						if err != nil {
							t.Errorf("move to %s: %v", next, err)
							finish()
							continue
						}
						movingEntry = moved
					}
				}()
				changes, heartbeats := 0, 0
				writer := &clockEvents{}
				writer.onEvent = func(event subscriptionEvent) error {
					switch event.Event {
					case "heartbeat":
						heartbeats++
						testassert.CheckFalse(t, changes < 3*heartbeats, "heartbeat %d after %d changes; want %d", heartbeats, changes, 3*heartbeats)
						if working {
							live, ok := event.Liveness[idleID]
							testassert.CheckFalse(t, !ok || live.Status != Unknown || len(event.Liveness) != 1, "missing unchanged task liveness: %+v", event)
						} else if event.Liveness != nil {
							t.Errorf("unexpected liveness without working tasks: %+v", event)
						}
						if heartbeats == 2 {
							finish()
						}
						return nil
					case "state-change":
						changes++
						clockMu.Lock()
						clock = clock.Add(40 * time.Millisecond)
						clockMu.Unlock()
						testassert.CheckFalse(t, len(event.Changed) != 1 || event.Changed[0].TaskID != movingID || event.Tasks[movingID] != state, "incorrect state change: %+v", event)
						if changes == 12 {
							finish()
							return nil
						}
					}
					testassert.CheckNil(t, event.Liveness, "non-heartbeat contains liveness")
					next := "todo"
					if state == "todo" {
						next = "backlog"
					}

					state = next
					moves <- next
					return nil
				}
				err := Subscribe(root, opts, writer, stop)
				close(moves)
				<-movesDone
				testassert.NoErr(t, err)
				testassert.False(t, heartbeats != 2 || changes < 6, "heartbeats=%d changes=%d; want 2 and 6", heartbeats, changes)
			})
		}
	}
}

func TestSubscribePureHeartbeatBeforeRefresh(t *testing.T) {
	root := tempBoard(t)
	group := time.Now().Format("20060102") + "-pure-clock-group"
	id, path := makeWorking(t, "pure-clock", "Idle task")
	setTaskGroup(t, path, group)
	testassert.NoErr(t, testassert.ErrOf(boardtest.MoveEntry(currentEntry(t, root, id), root, "review")))
	stop := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(stop) }) }
	timeout := time.AfterFunc(time.Second, finish)
	defer timeout.Stop()
	writer := &clockEvents{onEvent: func(event subscriptionEvent) error {
		if event.Event == "heartbeat" {
			finish()
		}
		return nil
	}}
	testassert.NoErr(t, Subscribe(root, subscribeOptions{Watch: []string{id}, Refresh: 3600, Heartbeat: .002, Follow: true}, writer, stop))
	testassert.False(

		t, len(writer.events) < 2, "want at least 2 events, got %d: %+v", len(writer.events), writer.events)
	testassert.Eq(t, writer.events[0].Event, "snapshot", "first event is %q, want snapshot: %+v", writer.events[0].Event, writer.events)
	testassert.False(t, writer.events[1].Event != "heartbeat" || writer.events[1].Liveness != nil, "second event is not a pure heartbeat: %+v", writer.events)
}

func TestAuditRefreshDurationOverflow(t *testing.T) {
	for _, flag := range []string{"--refresh", "--heartbeat"} {
		for _, raw := range []string{"1e300", "9223372036.854776", "1e-300", "0.0000000009", "0", "-1", "NaN", "Inf", "-Inf", "invalid"} {
			t.Run(flag+"/"+raw, func(t *testing.T) {
				_, errText := parseSubscribeArgs([]string{flag, raw, "--watch", "20260907-clock-task"})
				testassert.NotEq(t, errText, "", "invalid interval %s %s accepted: %q", flag, raw, errText)
			})
		}
	}
}

func TestSubscribeIntervalBoundariesAndDefaults(t *testing.T) {
	args := []string{"--watch", "20260907-clock-task"}
	opts, errText := parseSubscribeArgs(args)
	testassert.False(t, errText != "" || opts.Refresh != 1 || opts.Heartbeat != 900, "defaults: %+v %q", opts, errText)
	upper := math.Nextafter(float64(math.MaxInt64)/float64(time.Second), 0)
	for _, raw := range []string{"1e-9", "1.9e-9", ".25", strconv.FormatFloat(upper, 'g', -1, 64)} {
		for _, flag := range []string{"--refresh=", "--heartbeat="} {
			opts, errText := parseSubscribeArgs(append([]string{flag + raw}, args...))
			testassert.Eq(t, errText, "", "valid %s%s rejected: %s", flag, raw, errText)
			for _, value := range []float64{opts.Refresh, opts.Heartbeat} {
				duration, valid := subscriptionInterval(value)
				testassert.False(t, !valid || duration <= 0, "unsafe duration for %g: %s", value, duration)
			}
		}
	}
	if duration, valid := subscriptionInterval(1.9e-9); !valid || duration != time.Nanosecond {
		t.Fatalf("fractional nanosecond truncation: %s, %t", duration, valid)
	}
}

func TestSubscribeRejectsInvalidIntervalsBeforeBoardAccess(test *testing.T) {
	for _, value := range []float64{0, -1, 1e-300, 1e300, math.NaN(), math.Inf(1), math.Inf(-1)} {
		for _, refresh := range []bool{false, true} {
			opts := subscribeOptions{Refresh: defaultRefresh, Heartbeat: defaultHeartbeat}
			if refresh {
				opts.Refresh = value
			} else {
				opts.Heartbeat = value
			}
			var output bytes.Buffer
			err := Subscribe(filepath.Join(test.TempDir(), "missing"), opts, &output, make(chan struct{}))
			id := "liveness.heartbeat_interval_must_be_greater_than_0"
			if refresh {
				id = "liveness.refresh_interval_must_be_greater_than_0"
			}
			if err == nil || err.Error() != t(id) || output.Len() != 0 {
				test.Fatalf("interval %g: err=%v output=%q", value, err, output.String())
			}
		}
	}
}
