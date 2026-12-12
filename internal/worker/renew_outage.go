package worker

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workerschedule"
)

const (
	outageSummary   = 10 * time.Minute
	renewBackoffCap = 5 * time.Minute
)

type renewalKind int

const (
	renewalCanceled renewalKind = iota
	renewalLocal
	renewalTransport
	renewalAnswered
)

type renewalResult struct {
	credential remote.Credential
	probe      bool
	kind       renewalKind
	err        error
}
type serverOutage struct {
	startEligible                   bool
	since, nextAttempt, lastSummary time.Time
	step                            time.Duration
	attempts, credentials           int
	lastErr                         string
	startLogged                     bool
}
type serverLogState struct {
	lastStart     time.Time
	mutedEpisodes int
}

func (w *loop) summaryInterval() time.Duration { return cmp.Or(w.o.OutageSummary, outageSummary) }

// gateRenewals selects one due failed credential per unreachable server. A
// credential not yet failed in this episode always gets its normal attempt.
func (w *loop) gateRenewals(due []remote.Credential, now time.Time) []remote.Credential {
	slices.SortFunc(due, func(a, b remote.Credential) int {
		if n := a.RenewedAt.Compare(b.RenewedAt); n != 0 {
			return n
		}
		return cmp.Compare(credentialOrder(a), credentialOrder(b))
	})
	w.mu.Lock()
	defer w.mu.Unlock()
	selected := map[string]bool{}
	kept := due[:0]
	for _, c := range due {
		s := w.servers[c.ServerURL]
		o, failed := w.disconnected[keyOf(c)]
		failedHere := s != nil && failed && !o.last.Before(s.since)
		if !scheduleAllows(workerschedule.AllowRenewal{
			FailedHere: failedHere, Due: s != nil && !now.Before(s.nextAttempt), Selected: selected[c.ServerURL],
		}) {
			continue
		}
		if failedHere {
			selected[c.ServerURL] = true
		}
		kept = append(kept, c)
	}
	return kept
}
func credentialOrder(c remote.Credential) string {
	return c.ServerURL + "\x00" + c.ProjectID + "\x00" + c.ResourceKind + "\x00" + c.TaskID + "\x00" + c.ExecutionID
}

// serverAnswered removes the gate as soon as a response arrives, before any
// slower request of the same round finishes.
func (w *loop) serverAnswered(url string, now time.Time) {
	w.mu.Lock()
	s := w.servers[url]
	if s == nil {
		w.mu.Unlock()
		return
	}
	state := w.serverLogs[url]
	var event *outageLog
	if s.startLogged {
		event = &outageLog{slog.LevelInfo, "renewal server answers again", []any{"server", url, "disconnected_for", now.Sub(s.since), "attempts", s.attempts, "muted_episodes", state.mutedEpisodes}}
		state.mutedEpisodes = 0
	} else {
		state.mutedEpisodes++
	}
	delete(w.servers, url)
	w.mu.Unlock()
	if event != nil {
		event.write(w.o.Logger)
	}
}

// Log I/O runs after releasing the bookkeeping mutex: a slow stderr must not
// hold up a confirmed renewal or the work loop's view of a lost claim.
type outageLog struct {
	level   slog.Level
	message string
	fields  []any
}

func (e outageLog) write(log *slog.Logger) {
	log.Log(context.Background(), e.level, e.message, e.fields...)
}

type serverTiming struct {
	interval, ttl time.Duration
	count         int
}

func renewalTimings(credentials []remote.Credential) map[string]serverTiming {
	timings := map[string]serverTiming{}
	for _, c := range credentials {
		if c.Lost {
			continue
		}
		t := timings[c.ServerURL]
		interval, ttl := renewInterval(c), cmp.Or(c.TTL.Std(), api.DefaultTTL)
		if t.count == 0 {
			t.interval, t.ttl = interval, ttl
		} else {
			t.interval, t.ttl = min(t.interval, interval), min(t.ttl, ttl)
		}
		t.count++
		timings[c.ServerURL] = t
	}
	return timings
}

func (w *loop) recordRenewalResults(started time.Time, credentials []remote.Credential, results []renewalResult) {
	timings := renewalTimings(credentials)
	byServer := map[string][]renewalResult{}
	for _, r := range results {
		if r.kind != renewalCanceled {
			byServer[r.credential.ServerURL] = append(byServer[r.credential.ServerURL], r)
		}
	}
	var events []outageLog
	w.mu.Lock()
	for url, rs := range byServer {
		allTransport := true
		for _, r := range rs {
			if r.kind != renewalTransport {
				allTransport = false
			}
		}
		if !scheduleAllows(workerschedule.EnterOutage{Observed: len(rs) > 0, AllTransport: allTransport}) {
			continue
		}
		t := timings[url]
		s := w.servers[url]
		entering := s == nil
		if entering {
			s = &serverOutage{since: started, lastSummary: started, attempts: len(rs)}
			w.servers[url] = s
			if w.serverLogs[url] == nil {
				w.serverLogs[url] = &serverLogState{}
			}
			s.startEligible = w.serverLogs[url].lastStart.IsZero() || started.Sub(w.serverLogs[url].lastStart) >= w.summaryInterval()
		}
		s.credentials = t.count
		s.lastErr = rs[len(rs)-1].err.Error()
		probeFailed := false
		for _, r := range rs {
			probeFailed = probeFailed || r.probe
		}
		// A newly stored credential gets its own attempt, but must not postpone
		// or advance the failed credentials' existing probe schedule.
		if scheduleAllows(workerschedule.MoveProbe{Entering: entering, ProbeFailed: probeFailed}) {
			cap := w.o.RenewBackoffCap
			if cap <= 0 {
				cap = renewBackoffCap
			}
			delay, ok := nextProbeDelay(s.step, cap, started.Sub(s.since) >= t.ttl)
			if !ok {
				events = append(events, outageLog{slog.LevelError, "renewal backoff rejected", []any{"server", url}})
				continue
			}
			s.step = delay
			s.nextAttempt = started.Add(cmp.Or(delay, t.interval))
		}
	}
	// Log summaries even on ticks with no probe. A muted long episode gets a
	// paired start before its first summary, including with unusually long TTLs.
	now := w.o.Now()
	for url, s := range w.servers {
		t := timings[url]
		state := w.serverLogs[url]
		late := now.Sub(s.since) >= t.ttl
		summaryDue := now.Sub(s.lastSummary) >= w.summaryInterval()
		if !s.startLogged && (s.startEligible || late || summaryDue) {
			events = append(events, outageLog{slog.LevelWarn, "renewal server unreachable; renewals back off", []any{"server", url, "error", s.lastErr, "credentials", s.credentials, "since", s.since, "next_attempt", s.nextAttempt, "muted_episodes", state.mutedEpisodes, "late", late}})
			s.startLogged = true
			state.lastStart = now
			state.mutedEpisodes = 0
			s.lastSummary = now
		} else if s.startLogged && summaryDue {
			events = append(events, outageLog{slog.LevelWarn, "renewal server still unreachable", []any{"server", url, "since", s.since, "attempts", s.attempts, "credentials", s.credentials, "error", s.lastErr, "next_attempt", s.nextAttempt, "muted_episodes", state.mutedEpisodes}})
			state.mutedEpisodes = 0
			s.lastSummary = now
		}
	}
	// The round's transport errors only get credential logs when this server
	// was not classified as unreachable.
	var logCredentials []remote.Credential
	for _, r := range results {
		if r.kind == renewalTransport && w.servers[r.credential.ServerURL] == nil {
			logCredentials = append(logCredentials, r.credential)
		}
	}
	w.mu.Unlock()
	for _, event := range events {
		event.write(w.o.Logger)
	}
	for _, c := range logCredentials {
		w.logRetry(c, now)
	}
}

func (w *loop) logRetry(c remote.Credential, now time.Time) {
	w.mu.Lock()
	o, known := w.disconnected[keyOf(c)]
	if !known || !o.lastLog.IsZero() && now.Sub(o.lastLog) < w.summaryInterval() {
		w.mu.Unlock()
		return
	}
	message := "renewal still failing"
	if o.lastLog.IsZero() {
		message = "renewal failed; retrying"
	}
	o.lastLog = now
	w.disconnected[keyOf(c)] = o
	w.mu.Unlock()
	w.credentialLog(c).Log(context.Background(), slog.LevelWarn, message, "error", o.reason, "disconnected_since", o.since, "attempts", o.attempts)
}

// forgetServers ends an outage once no non-lost credential can use it.
func (w *loop) forgetServers(credentials []remote.Credential) {
	timings := renewalTimings(credentials)
	var events []outageLog
	w.mu.Lock()
	for url, s := range w.servers {
		if t, ok := timings[url]; ok {
			s.credentials = t.count
			continue
		}
		state := w.serverLogs[url]
		events = append(events, outageLog{slog.LevelInfo, "renewal outage ended: no credentials left", []any{"server", url, "disconnected_for", w.o.Now().Sub(s.since), "muted_episodes", state.mutedEpisodes}})
		state.mutedEpisodes = 0
		delete(w.servers, url)
	}
	w.mu.Unlock()
	for _, event := range events {
		event.write(w.o.Logger)
	}
}
