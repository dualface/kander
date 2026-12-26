package worker

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
)

const (
	blockBackoffFirst = 30 * time.Second
	blockBackoffMax   = 300 * time.Second

	blockErrorAfter = 10 * time.Minute

	resolveRoundBudget = 30 * time.Second

	serverCallTimeout = 10 * time.Second

	blockReasonLimit = 512

	observationReasonLimit = 4096
)

type blockState struct {
	since time.Time

	attempts int
	next     time.Time
	reason   string

	window, session string

	pending     int
	first       string
	errorLogged bool

	pathGen int
}

func blockBackoff(attempts int) time.Duration {
	wait := blockBackoffFirst
	for i := 1; i < attempts && wait < blockBackoffMax; i++ {
		wait *= 2
	}
	return min(wait, blockBackoffMax)
}

type resolveBudget struct{ spent time.Duration }

func (b *resolveBudget) exhausted() bool { return b.spent >= resolveRoundBudget }

func (w *loop) canResolve(key credentialKey, now time.Time, window, session string) bool {
	generation := w.env.pathGeneration()
	w.mu.Lock()
	defer w.mu.Unlock()
	state, blocked := w.blocked[key]
	return evalCanResolveGate(
		blocked,
		blocked && (state.window != window || state.session != session),
		blocked && !now.Before(state.next),
		blocked && generation > state.pathGen,
	)
}

func (w *loop) failResolution(key credentialKey, window, session, reason string, now time.Time, pathGen int) blockState {
	w.mu.Lock()
	defer w.mu.Unlock()
	state, blocked := w.blocked[key]
	if !blocked {
		state = blockState{since: now}
	}
	if blocked && state.window == window && state.session == session {
		state.attempts++
	} else {
		state.attempts = 1
	}
	state.window, state.session, state.reason, state.pathGen = window, session, reason, pathGen
	state.next = now.Add(blockBackoff(state.attempts))
	w.blocked[key] = state
	return state
}

func (w *loop) endBlock(key credentialKey) (blockState, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	state, blocked := w.blocked[key]
	delete(w.blocked, key)
	return state, blocked
}

func (w *loop) blockOf(key credentialKey) (blockState, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	state, blocked := w.blocked[key]
	return state, blocked
}

func (w *loop) noteWaiting(key credentialKey, pending int, first string, now time.Time) (blockState, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	state, blocked := w.blocked[key]
	if !blocked {
		return state, false
	}
	state.pending, state.first = pending, first
	due := pending > 0 && !state.errorLogged && now.Sub(state.since) >= blockErrorAfter
	if due {
		state.errorLogged = true
	}
	w.blocked[key] = state
	return state, due
}

func (w *loop) forgetBlocks(live map[credentialKey]struct{}) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for key := range w.blocked {
		if _, ok := live[key]; !ok {
			delete(w.blocked, key)
		}
	}
}

func (w *loop) withBlockedSuffix(key credentialKey, reason string) string {
	state, blocked := w.blockOf(key)
	if !blocked || state.pending == 0 {
		return reason
	}
	suffix := config.Text("worker.request_delivery_blocked", state.pending, state.first, state.since.UTC().Format(time.RFC3339), state.reason)
	if reason == "" {
		return suffix
	}
	room := observationReasonLimit - len(suffix) - len("; ")
	if room <= 0 {
		return suffix
	}
	return truncateUTF8(reason, room) + "; " + suffix
}

func cleanReason(text string) string {
	return truncateUTF8(strings.Join(strings.Fields(stripControl(text)), " "), blockReasonLimit)
}

func stripControl(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return ' '
		}
		return r
	}, text)
}

func truncateUTF8(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

func waiting(ready []api.CollabRequest, delivered []string) (int, string) {
	count, first := 0, ""
	for _, r := range ready {
		if slices.Contains(delivered, r.ID) {
			continue
		}
		if count == 0 {
			first = r.ID
		}
		count++
	}
	return count, first
}
