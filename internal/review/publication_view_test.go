//go:build unix

package review

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestMemberConfirmedNeedsARecordThatMatchesThePublicationAndTheMember(t *testing.T) {
	member := api.PublicationMember{TaskID: "task", Revision: 4, Generation: 2}
	approval := api.PublicationApproval{TaskID: "task", Digest: "digest", Revision: 4, Generation: 2}
	publication := func(a *api.PublicationApproval) api.Publication {
		p := api.Publication{Digest: "digest", Approvals: map[string]api.PublicationApproval{}}
		if a != nil {
			p.Approvals["task"] = *a
		}
		return p
	}
	other := func(change func(*api.PublicationApproval)) *api.PublicationApproval {
		a := approval
		change(&a)
		return &a
	}
	for name, c := range map[string]struct {
		publication api.Publication
		want        bool
	}{
		"no record":          {publication(nil), false},
		"matching record":    {publication(&approval), true},
		"another digest":     {publication(other(func(a *api.PublicationApproval) { a.Digest = "changed" })), false},
		"another revision":   {publication(other(func(a *api.PublicationApproval) { a.Revision = 5 })), false},
		"another generation": {publication(other(func(a *api.PublicationApproval) { a.Generation = 3 })), false},
	} {
		got := remote.MemberConfirmed(c.publication, member)
		testassert.CheckFalse(t, got != c.want, "%s: confirmed=%v, want %v", name, got, c.want)
	}
}

func ms(v float64) time.Duration { return time.Duration(v * float64(time.Millisecond)) }

type simRead struct {
	start, budget time.Duration
	completed     bool
}

type recheckSim struct {
	at        time.Duration
	snapshot  func(start time.Duration, call int) time.Duration
	exitAt    time.Duration
	overshoot time.Duration
	failAt    map[int]error
	readDelay time.Duration
	reads     []simRead
}

func constSnapshot(d time.Duration) func(time.Duration, int) time.Duration {
	return func(time.Duration, int) time.Duration { return d }
}

func newSim(snapshot time.Duration, exitAt time.Duration) *recheckSim {
	return &recheckSim{snapshot: constSnapshot(snapshot), exitAt: exitAt}
}

var simBase = time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)

func (s *recheckSim) clock() recheckClock {
	return recheckClock{
		now: func() time.Time { return simBase.Add(s.at) },
		sleep: func(d time.Duration) {
			s.at += d + s.overshoot
		},
		table: s.table,
	}
}

func (s *recheckSim) table(limit time.Duration, hard time.Time) (map[int]procInfo, error) {
	call := len(s.reads)
	s.at += s.readDelay
	start := s.at
	if !hard.IsZero() {
		limit = min(limit, hard.Sub(simBase.Add(start)))
	}
	if err := s.failAt[call]; err != nil {
		s.reads = append(s.reads, simRead{start: start, budget: limit})
		return nil, err
	}
	took := s.snapshot(start, call)
	if limit <= 0 || took == hangs || took >= limit {
		s.reads = append(s.reads, simRead{start: start, budget: limit})
		s.at += max(limit, 0)
		return nil, context.DeadlineExceeded
	}
	s.reads = append(s.reads, simRead{start: start, budget: limit, completed: true})
	s.at += took
	if start >= s.exitAt {
		return map[int]procInfo{}, nil
	}
	return map[int]procInfo{100: member("a")}, nil
}

func (s *recheckSim) completed() int {
	n := 0
	for _, r := range s.reads {
		if r.completed {
			n++
		}
	}
	return n
}

func (s *recheckSim) positiveReads() []simRead {
	var reads []simRead
	for _, r := range s.reads {
		if r.budget > 0 {
			reads = append(reads, r)
		}
	}
	return reads
}

func baselineRecheck(c recheckClock) bool {
	deadline := c.now().Add(reviewerRecheckLimit)
	for {
		table, err := c.table(min(recheckSnapshotLimit, deadline.Sub(c.now())), time.Time{})
		if err != nil {
			return true
		}
		if len(table) == 0 {
			return false
		}
		if deadline.Sub(c.now()) < recheckPollInterval+recheckSnapshotLimit {
			return true
		}
		c.sleep(recheckPollInterval)
	}
}

func runRecheck(s *recheckSim) (collection processCollection, empty bool) {
	return newGroupObserver(fakeGroup(), s.clock()).collect(true)
}

func baselineRejects(s *recheckSim) bool { return baselineRecheck(s.clock()) }

func TestRecheckUsesTheFullWindow(t *testing.T) {
	for _, tc := range []struct {
		name         string
		sim          func() *recheckSim
		baselineFail bool
		completed    int
	}{
		{"fast snapshot, exit at 700", func() *recheckSim { return newSim(ms(5), ms(700)) }, true, 0},
		{"snapshot 201, exit at 400", func() *recheckSim { return newSim(ms(201), ms(400)) }, true, 0},
		{"slow first snapshot 465, then fast", func() *recheckSim {
			s := newSim(ms(5), ms(100))
			s.snapshot = func(_ time.Duration, call int) time.Duration {
				if call == 0 {
					return ms(465)
				}
				return ms(5)
			}
			return s
		}, true, 2},
		{"snapshot 480 each", func() *recheckSim { return newSim(ms(480), ms(100)) }, true, 2},
		{"snapshot 400, exit at 430", func() *recheckSim { return newSim(ms(400), ms(430)) }, false, 0},
		{"first snapshot 449.5 with 1 ms overshoot", func() *recheckSim {
			s := newSim(ms(5), ms(100))
			s.overshoot = ms(1)
			s.snapshot = func(_ time.Duration, call int) time.Duration {
				if call == 0 {
					return ms(449.5)
				}
				return ms(460)
			}
			return s
		}, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testassert.Eq(t, baselineRejects(tc.sim()), tc.baselineFail, "baseline rejects")
			s := tc.sim()
			collection, empty := runRecheck(s)
			testassert.False(t, collection.lingering || !empty || collection.evidence.Observation.Failed, "%+v reads=%+v", collection, s.reads)
			if tc.completed != 0 && s.completed() != tc.completed {
				t.Fatalf("completed observations = %d, want %d: %+v", s.completed(), tc.completed, s.reads)
			}
		})
	}
}

func TestRecheckKeepsAnAliveMemberRejected(t *testing.T) {
	s := newSim(ms(5), time.Hour)
	collection, empty := runRecheck(s)
	got := outcomes(collection.evidence)
	testassert.False(t, !collection.lingering || empty || collection.evidence.Observation.Failed || got["100/a"] != memberLeftover, "%+v %v", collection, got)
	testassert.False(t, s.at > reviewerRecheckLimit || s.at < reviewerRecheckLimit-recheckSnapshotLimit, "recheck ended at %v", s.at)
}

func TestRecheckWithSlowSnapshotsReadsTwice(t *testing.T) {
	s := newSim(ms(400), time.Hour)
	collection, _ := runRecheck(s)
	testassert.False(t, !collection.lingering || len(s.reads) != 2 || s.at != ms(850), "reads=%+v end=%v", s.reads, s.at)
}

func TestTruncatedObservationJudgesTheLastCompletedOne(t *testing.T) {
	for _, tc := range []struct {
		name  string
		sim   func() *recheckSim
		reads int
	}{
		{"single completed observation", func() *recheckSim {
			s := newSim(ms(5), time.Hour)
			s.overshoot = ms(40)
			s.snapshot = func(_ time.Duration, call int) time.Duration {
				if call == 0 {
					return ms(440)
				}
				return hangs
			}
			return s
		}, 2},
		{"several completed observations", func() *recheckSim {
			s := newSim(ms(5), time.Hour)
			s.snapshot = func(start time.Duration, _ int) time.Duration {
				if start > ms(600) {
					return hangs
				}
				return ms(5)
			}
			return s
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.sim()
			collection, empty := runRecheck(s)
			got := outcomes(collection.evidence)
			testassert.False(t, !collection.lingering || empty || collection.evidence.Observation.Failed || got["100/a"] != memberLeftover, "%+v %v", collection, got)
			last := s.reads[len(s.reads)-1]
			testassert.False(t, last.completed || last.budget >= recheckSnapshotLimit || last.start+last.budget != reviewerRecheckLimit, "the last read must be canceled at the limit: %+v", s.reads)
			testassert.False(t, tc.reads != 0 && (len(s.reads) != tc.reads || s.completed() != 1), "%+v", s.reads)
		})
	}
}

func TestOvershootPastTheLimitReadsNothingMore(t *testing.T) {
	s := newSim(ms(440), time.Hour)
	s.overshoot = ms(600)
	collection, _ := runRecheck(s)
	got := outcomes(collection.evidence)
	testassert.False(t, len(s.reads) != 1 || !collection.lingering || collection.evidence.Observation.Failed || got["100/a"] != memberLeftover, "%+v %+v", s.reads, collection)
}

func TestFailedObservationIsNotATruncation(t *testing.T) {
	t.Run("hung read with a full budget", func(t *testing.T) {
		s := newSim(ms(5), time.Hour)
		s.snapshot = func(_ time.Duration, call int) time.Duration {
			if call == 0 {
				return ms(5)
			}
			return hangs
		}
		collection, _ := runRecheck(s)
		testassert.False(t, !collection.lingering || !collection.evidence.Observation.Failed || s.reads[1].budget != recheckSnapshotLimit, "%+v %+v", collection, s.reads)
	})
	t.Run("another error after two completed observations", func(t *testing.T) {
		s := newSim(ms(205), time.Hour)
		s.failAt = map[int]error{2: errors.New("snapshot refused")}
		collection, _ := runRecheck(s)
		testassert.False(t, s.completed() != 2 || s.reads[2].budget >= recheckSnapshotLimit, "%+v", s.reads)
		testassert.False(t, !collection.lingering || !collection.evidence.Observation.Failed, "%+v", collection)
	})
}

func TestExtendedScheduleKeepsTheBaselinePrefix(t *testing.T) {
	var snapshots, exits []time.Duration
	for v := 1; v <= 500; v += 5 {
		snapshots = append(snapshots, ms(float64(v)))
	}
	snapshots = append(snapshots, ms(500))
	for v := 1; v <= 1100; v += 5 {
		exits = append(exits, ms(float64(v)))
	}
	exits = append(exits, ms(1100))
	for _, overshoot := range []time.Duration{0, ms(1), ms(10), ms(25)} {
		for _, snapshot := range snapshots {
			for _, exit := range exits {
				base := &recheckSim{snapshot: constSnapshot(snapshot), exitAt: exit, overshoot: overshoot}
				baselineRejected := baselineRejects(base)
				s := &recheckSim{snapshot: constSnapshot(snapshot), exitAt: exit, overshoot: overshoot}
				o := newGroupObserver(fakeGroup(), s.clock())
				live, err := o.recheck()
				rejected := err != nil || o.hasUnattributed(live)
				testassert.False(t, !baselineRejected && rejected, "snapshot %v exit %v overshoot %v: baseline passed, recheck rejected", snapshot, exit, overshoot)
				want, got := base.positiveReads(), s.positiveReads()
				testassert.False(t, len(got) < len(want), "snapshot %v exit %v overshoot %v: reads %+v, baseline %+v", snapshot, exit, overshoot, got, want)
				for i := range want {
					testassert.Eq(t, got[i], want[i], "snapshot %v exit %v overshoot %v: read %d is %+v, baseline %+v", snapshot, exit, overshoot, i, got[i], want[i])
				}
				end := s.at
				testassert.False(t, end > reviewerRecheckLimit+overshoot, "snapshot %v exit %v overshoot %v: ended at %v", snapshot, exit, overshoot, end)
			}
		}
	}
}

func TestDelayBeforeAReadDoesNotMoveTheEndOfTheRecheck(t *testing.T) {
	s := newSim(ms(5), ms(890))
	s.readDelay = ms(1)
	s.snapshot = func(start time.Duration, _ int) time.Duration {
		if start >= ms(890) {
			return ms(103.5)
		}
		return ms(5)
	}
	collection, empty := runRecheck(s)
	got := outcomes(collection.evidence)
	last := s.reads[len(s.reads)-1]
	testassert.False(t, !collection.lingering || empty || collection.evidence.Observation.Failed || got["100/a"] != memberLeftover, "%+v %v reads=%+v", collection, got, s.reads)
	testassert.False(t, last.completed || last.start < ms(890) || last.start+last.budget != reviewerRecheckLimit, "the last read must start late and be canceled at the limit: %+v", s.reads)
}

func TestCutOffByTheEndOfTheRecheckIsNotAFailure(t *testing.T) {
	s := newSim(ms(5), time.Hour)
	s.readDelay = ms(1)
	s.snapshot = func(_ time.Duration, call int) time.Duration {
		if call == 0 {
			return ms(448.5)
		}
		return hangs
	}
	collection, empty := runRecheck(s)
	got := outcomes(collection.evidence)
	testassert.False(t, len(s.reads) != 2 || s.reads[1].budget >= recheckSnapshotLimit, "the second read must be clamped by the end of the recheck: %+v", s.reads)
	testassert.False(t, !collection.lingering || empty || collection.evidence.Observation.Failed || got["100/a"] != memberLeftover || s.at != reviewerRecheckLimit, "%+v %v end=%v reads=%+v", collection, got, s.at, s.reads)
}

func TestReadEndsAtTheEndOfTheRecheck(t *testing.T) {
	deadlines := make(chan time.Time, 3)
	injectRead(t, func(ctx context.Context) (map[int]procInfo, error) {
		deadline, _ := ctx.Deadline()
		deadlines <- deadline
		return map[int]procInfo{}, nil
	})
	hard := time.Now().Add(250 * time.Millisecond)
	testassert.NoErr(t, testassert.ErrOf(boundedProcessTable(recheckSnapshotLimit, hard)))
	if got := <-deadlines; !got.Equal(hard) {
		t.Fatalf("the read deadline is %v, want %v", got, hard)
	}
	for _, hard := range []time.Time{time.Now().Add(time.Hour), {}} {
		before := time.Now()
		testassert.NoErr(t, testassert.ErrOf(boundedProcessTable(recheckSnapshotLimit, hard)))
		got := <-deadlines
		testassert.False(t, got.Before(before.Add(recheckSnapshotLimit)) || got.After(time.Now().Add(recheckSnapshotLimit)), "the read deadline for limit %v is %v, want a deadline within the snapshot budget", hard, got)
	}
}

func TestSnapshotReadErrorAfterTheDeadlineIsTheDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()
	deadline, _ := ctx.Deadline()
	before := deadline.Add(-time.Millisecond)
	_, err := settleTableRead(ctx, before, nil, errors.New("signal: killed"))
	testassert.ErrIs(t, err, context.DeadlineExceeded)
	failure := errors.New("snapshot refused")
	testassert.ErrIs(t, testassert.ErrOf(settleTableRead(t.Context(), before, nil, failure)), failure)
	table := map[int]procInfo{1: member("a")}
	if got, err := settleTableRead(ctx, before, table, nil); err != nil || len(got) != 1 {
		t.Fatalf("a read that finished inside its budget stays completed when it is received late: %v %v", got, err)
	}
	if got, err := settleTableRead(ctx, deadline.Add(time.Millisecond), map[int]procInfo{}, nil); !errors.Is(err, context.DeadlineExceeded) || got != nil {
		t.Fatalf("a read that finished after the deadline is the deadline: %v %v", got, err)
	}
}

func at(t *testing.T, value any, path ...string) any {
	t.Helper()
	for _, step := range path {
		switch v := value.(type) {
		case map[string]any:
			next, found := v[step]
			testassert.True(t, found, "no %q in %v", step, v)
			value = next
		case []any:
			index, err := strconv.Atoi(step)
			testassert.False(t, err != nil || index < 0 || index >= len(v), "no index %q in %v", step, v)
			value = v[index]
		default:
			t.Fatalf("cannot step into %v at %q", value, step)
		}
	}
	return value
}

func stringsOf(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, item := range v {
			out = append(out, stringsOf(item)...)
		}
		return out
	case map[string]any:
		var out []string
		for key, item := range v {
			out = append(out, key)
			out = append(out, stringsOf(item)...)
		}
		return out
	}
	return nil
}

const hangs = time.Duration(-1)
