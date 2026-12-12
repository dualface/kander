package worker

import (
	"math"
	"time"

	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workerschedule"
)

func scheduleStep(before workerschedule.State, event workerschedule.Event) (workerschedule.State, bool) {
	next, ok := workerschedule.Step(before, event, workerschedule.Params{Limit: math.MaxUint32})
	emitWorkerKernelTrace("workerschedule", before, event, next, ok)
	return next, ok
}

func scheduleAllows(event workerschedule.Event) bool {
	_, ok := scheduleStep(workerschedule.State{}, event)
	return ok
}

// Durations in the kernel are bounded natural numbers. Round elapsed time
// up so one nanosecond beyond a whole-unit budget is never admitted.
func durationUnits(d, unit time.Duration) uint64 {
	if d <= 0 {
		return 0
	}
	return uint64(1 + (d-1)/unit)
}

func admitReclaimCard(cancelled bool, elapsed time.Duration) bool {
	return scheduleAllows(workerschedule.AdmitCard{
		Cancelled: cancelled, Elapsed: durationUnits(elapsed, time.Second),
		Timeout: uint64(remote.TaskWorktreeTimeout / time.Second), Budget: uint64(reclaimRoundBudget / time.Second),
	})
}

// Every uncapped delay after TTL is a multiple of 30 seconds. Encode the
// ceiling of the cap, then decode that one value to the exact cap, even
// for a sub-second test override. All time.Duration values fit in these units.
func nextProbeDelay(previous, cap time.Duration, pastTTL bool) (time.Duration, bool) {
	const unit = 30 * time.Second
	limit := durationUnits(cap, unit)
	before := workerschedule.State{Delay: durationUnits(previous, unit)}
	next, ok := scheduleStep(before, workerschedule.Backoff{PastTTL: pastTTL, First: 1, Cap: limit})
	if !ok || limit == 0 {
		return 0, false
	}
	if next.Delay == limit {
		return cap, true
	}
	return time.Duration(next.Delay) * unit, true
}
