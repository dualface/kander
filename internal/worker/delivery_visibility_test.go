package worker

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// proposal creates a dispatch proposal for the card. A zero window gives it no
// acceptance window.
func (h *harness) proposal(c remote.Credential, id string, window time.Duration) api.CollabRequest {
	h.t.Helper()
	card, err := h.project("host-a").Show(h.t.Context(), c.TaskID)
	testassert.NoErr(h.t, err)
	input := board.DispatchInput{ID: id, TaskID: c.TaskID, Kind: "sync", Base: strings.Repeat("a", 40), Message: "Inspect this version"}
	r, err := h.project("host-b").CreateRequest(h.t.Context(), "proposal-"+id, c.TaskID, api.NewCollabRequest{Kind: api.RequestSync, Message: input.Message, Dispatch: &input, CardRevision: card.Revision, TargetGeneration: c.Generation, AcceptWithin: api.DurationOf(window)})
	testassert.NoErr(h.t, err)
	return r
}

// offsets returns the times of the calls as offsets from start.
func offsets(calls []time.Time, start time.Time) []time.Duration {
	var out []time.Duration
	for _, at := range calls {
		out = append(out, at.Sub(start))
	}
	return out
}

func TestAProposalIsTriedInTheLastTwoIntervalsOfItsWindow(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("window", true)
	start := h.now()
	r := h.proposal(c, "window", 120*time.Second)
	pr, sink := h.target(errNoIdentity), h.logs()
	for range 8 {
		h.workAfter(15 * time.Second)
	}
	var got []int
	for _, d := range offsets(pr.calls, start) {
		got = append(got, int(d/time.Second))
	}
	// 15: first try. 45: the backoff of 30 seconds ends. 90 and 105: the window
	// of 120 seconds minus two renewal intervals has come.
	want := []int{15, 45, 90, 105}
	testassert.False(t, len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] || got[3] != want[3], "resolutions at %v seconds, want %v", got, want)
	rejected := h.requests(c)[0]
	testassert.False(t, rejected.ID != r.ID || rejected.Status != api.RequestRejected, "the expired proposal is rejected: %+v", rejected)
	since := start.Add(15 * time.Second).UTC().Format(time.RFC3339)
	testassert.False(t, !strings.Contains(rejected.Note, "acceptance window elapsed") || !strings.Contains(rejected.Note, since) || !strings.Contains(rejected.Note, "no session identity value"), "the note names the block start and the reason: %q", rejected.Note)
	warn := sink.findAll("dispatch proposal expired while request delivery was blocked")
	testassert.False(t, len(warn) != 1 || warn[0]["request"] != r.ID || warn[0]["blocked_since"] == nil || warn[0]["reason"] == nil, "one WARN with the request, the start and the reason: %v", warn)
	state, blocked := h.blockOf()
	testassert.False(t, !blocked || !state.since.Equal(start.Add(15*time.Second)), "an expired proposal does not end or restart the block: %+v %v", state, blocked)
}

func TestAProposalWithoutAWindowFollowsTheBackoff(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("no-window", true)
	h.proposal(c, "no-window", 0)
	pr := h.target(errNoIdentity)
	h.workAfter(15 * time.Second)
	h.workAfter(15 * time.Second)
	testassert.Eq(t, pr.count(), 1, "no acceptance window gives no deadline")
	h.workAfter(15 * time.Second)
	testassert.Eq(t, pr.count(), 2, "the backoff ends after 30 seconds")
	request := h.requests(c)[0]
	testassert.False(t, request.Status != api.RequestOpen, "the proposal stays open: %+v", request)
}

func TestAStaleProposalIsRejectedWhileTheDeliveryBacksOff(t *testing.T) {
	h := newHarness(t)
	p, c := h.claimed("stale-in-backoff", true)
	h.request(c, "plain")
	pr := h.target(errNoIdentity)
	h.workAfter(15 * time.Second)
	r := h.proposal(c, "stale-in-backoff", 0)
	card, err := p.Show(t.Context(), c.TaskID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.PutDocument(t.Context(), "progress", c.TaskID, api.Document{Path: "progress.md", Text: "Later version", ExpectedRevision: card.Revision}, c.Claim())))
	h.workAfter(5 * time.Second)
	testassert.Eq(t, pr.count(), 1, "the backoff still holds")
	for _, request := range h.requests(c) {
		testassert.False(t, request.ID == r.ID && request.Status != api.RequestRejected, "the stale proposal is rejected during the backoff: %+v", request)
	}
}

func TestExpiredRejectionKeyHasAFixedLengthAndFollowsTheNote(t *testing.T) {
	long := strings.Repeat("e", 128)
	key := expiredKey(long, "request-1", "note")
	testassert.False(t, len(key) != len("expired-")+32 || !strings.HasPrefix(key, "expired-") || !api.ValidIdentity(key), "key %q", key)
	testassert.False(t, key != expiredKey(long, "request-1", "note") || key == expiredKey(long, "request-1", "other note") || key == expiredKey("e", "request-1", "note") || key == expiredKey(long, "request-2", "note"), "the key is the digest of the execution, the request and the note")
}

// A rejection that ends in a server error, followed by a worker that starts
// again, still ends with the proposal rejected: the second note differs from the
// first and gets its own key.
func TestAnExpiredProposalIsRejectedAfterAServerErrorAndARestart(t *testing.T) {
	var armed atomic.Bool
	failExpired := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if armed.Load() && strings.HasPrefix(r.Header.Get(api.HeaderIdempotencyKey), "expired-") {
				http.Error(w, `{"code":"internal","message":"injected"}`, http.StatusInternalServerError)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	h := newHarnessWrapped(t, 0, failExpired)
	_, c := h.claimed("expired-error", true)
	r := h.proposal(c, "expired-error", 30*time.Second)
	h.target(errNoIdentity)
	h.workAfter(15 * time.Second)
	armed.Store(true)
	h.workAfter(15 * time.Second)
	testassert.Eq(t, h.requests(c)[0].Status, api.RequestOpen, "the failed rejection leaves the proposal open")
	h.restartLoop()
	armed.Store(false)
	h.workAfter(time.Second)
	got := h.requests(c)[0]
	testassert.False(t, got.ID != r.ID || got.Status != api.RequestRejected, "the proposal is rejected after the restart: %+v", got)
}

func TestTheBlockStaysWhenNoRequestWaits(t *testing.T) {
	h := newHarness(t)
	p, c := h.claimed("no-waiting", true)
	r := h.request(c, "x")
	h.target(errNoIdentity)
	h.workAfter(15 * time.Second)
	want, _ := h.blockOf()
	testassert.NoErr(t, testassert.ErrOf(p.AnswerRequest(t.Context(), "holder-answer", c.TaskID, r.ID, api.CollabAnswer{Status: api.RequestRejected, ExpectedRevision: r.Revision}, *c.Claim())))
	h.workAfter(5 * time.Second)
	got, blocked := h.blockOf()
	testassert.False(t, !blocked || got.pending != 0 || !got.since.Equal(want.since) || got.attempts != want.attempts, "no waiting request: the block stays with nothing pending: %+v", got)
}

func TestBlockedDeliveryIsReportedInTheObservationReason(t *testing.T) {
	h := newHarness(t)
	p, c := h.claimed("suffix", true)
	r := h.request(c, "x")
	base := "agent is waiting for input"
	h.loop.o.Observe = func(context.Context, remote.Credential) api.AgentObservation {
		return api.AgentObservation{Status: "alive", Reason: base}
	}
	pr := h.target(errNoIdentity)
	reported := func() string {
		view, err := p.Show(t.Context(), c.TaskID)
		testassert.False(t, err != nil || view.Claim == nil || view.Claim.Observation == nil, "no observation: %+v %v", view.Claim, err)
		return view.Claim.Observation.Reason
	}
	h.workAfter(15 * time.Second)
	testassert.Eq(t, reported(), base, "the report precedes the first failure: %q", reported())
	state, _ := h.blockOf()
	suffix := config.Text("worker.request_delivery_blocked", 1, r.ID, state.since.UTC().Format(time.RFC3339), state.reason)
	h.workAfter(5 * time.Second)
	first := reported()
	testassert.Eq(t, first, base+"; "+suffix, "the reason carries the suffix after the base: %q, want %q", first, base+"; "+suffix)
	h.workAfter(5 * time.Second)
	testassert.Eq(t, reported(), first, "an unchanged block gives an unchanged suffix: %q", reported())
	base = ""
	h.workAfter(5 * time.Second)
	testassert.Eq(t, reported(), suffix, "an empty base gives the suffix alone: %q", reported())
	base = "agent is waiting for input"
	pr.set(nil)
	h.workAfter(30 * time.Second)
	h.workAfter(5 * time.Second)
	testassert.Eq(t, reported(), base, "a typed line ends the suffix: %q", reported())
}

func TestTheObservationReasonKeepsToItsLimitAndHoldsNoControlCharacters(t *testing.T) {
	h := newHarness(t)
	p, c := h.claimed("limit", true)
	r := h.request(c, "x")
	h.loop.o.Observe = func(context.Context, remote.Credential) api.AgentObservation {
		return api.AgentObservation{Status: "alive", Reason: strings.Repeat("é", 3000)}
	}
	h.target(errNoIdentity)
	h.workAfter(15 * time.Second)
	h.workAfter(5 * time.Second)
	view, err := p.Show(t.Context(), c.TaskID)
	testassert.NoErr(t, err)
	reason := view.Claim.Observation.Reason
	state, _ := h.blockOf()
	if len(reason) > 4096 || !strings.Contains(reason, r.ID) || !strings.HasSuffix(reason, state.reason) {
		t.Fatalf("%d bytes, suffix kept whole: %q", len(reason), reason[max(0, len(reason)-200):])
	}
	// A reason that is long and holds control characters is cut and cleaned.
	cleaned := cleanReason("bad\x00thing\x1b[31m\nline two " + strings.Repeat("x", 2000))
	testassert.False(t, strings.ContainsFunc(cleaned, func(r rune) bool { return r < ' ' || r == 0x7f || r == ' ' }) || len(cleaned) > blockReasonLimit, "not cleaned: %q", cleaned)
}

func TestAnErrorIsLoggedOnceAfterTenMinutesWithRequestsWaiting(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("error-log", true)
	h.request(c, "x")
	sink := h.logs()
	h.target(errNoIdentity)
	h.workAfter(15 * time.Second)
	h.workAfter(300 * time.Second)
	testassert.Eq(t, len(sink.findAll("request delivery still blocked")), 0, "no ERROR before ten minutes")
	h.workAfter(300 * time.Second)
	errs := sink.findAll("request delivery still blocked")
	testassert.False(t, len(errs) != 1 || errs[0]["level"] != "ERROR", "one ERROR at ten minutes: %v", errs)
	h.workAfter(300 * time.Second)
	testassert.Eq(t, len(sink.findAll("request delivery still blocked")), 1, "at most one ERROR in a blocked period")
}

func TestAProposalSentAgainAfterTenMinutesGetsTheError(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("resent", true)
	h.proposal(c, "first", 30*time.Second)
	sink := h.logs()
	h.target(errNoIdentity)
	h.workAfter(15 * time.Second)
	h.workAfter(15 * time.Second)
	testassert.Eq(t, h.requests(c)[0].Status, api.RequestRejected, "the first proposal expired")
	testassert.Eq(t, len(sink.findAll("request delivery still blocked")), 0, "nothing waits, so no ERROR yet")
	h.workAfter(600 * time.Second)
	h.proposal(c, "second", 120*time.Second)
	h.workAfter(5 * time.Second)
	testassert.Eq(t, len(sink.findAll("request delivery still blocked")), 1, "the block is over ten minutes old")
}

func TestTheBlockedSuffixIsInEveryCatalog(t *testing.T) {
	args := []any{2, "req-77", "2026-11-04T12:00:15Z", "no session identity value"}
	for _, lang := range []string{"en", "ja", "cn"} {
		text := i18n.Text(lang, "worker.request_delivery_blocked", args...)
		for _, want := range []string{"2", "req-77", "2026-11-04T12:00:15Z", "no session identity value"} {
			testassert.Contains(t, text, want, "%s text %q lacks %q", lang, text, want)
		}
	}
	if got, want := i18n.Text("en", "worker.request_delivery_blocked", args...), "delivery blocked before sending since 2026-11-04T12:00:15Z; 2 request(s) waiting (first req-77): no session identity value"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestWorkerRejectsStaleDispatchBeforeAnyPaneEffect(t *testing.T) {
	h := newHarness(t)
	p, credential := h.claimed("stale-dispatch-request", true)
	card, err := p.Show(t.Context(), credential.TaskID)
	testassert.NoErr(t, err)
	sender := h.project("host-b")
	input := board.DispatchInput{ID: "stale-request", TaskID: card.TaskID, Kind: "sync", Base: strings.Repeat("a", 40), Message: "Inspect this version"}
	request, err := sender.CreateRequest(t.Context(), "proposal", card.TaskID, api.NewCollabRequest{Kind: api.RequestSync, Message: input.Message, Dispatch: &input, CardRevision: card.Revision, TargetGeneration: credential.Generation})
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.PutDocument(t.Context(), "progress", card.TaskID, api.Document{Path: "progress.md", Text: "Later executor version", ExpectedRevision: card.Revision}, credential.Claim())))
	h.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	testassert.Eq(t, len(h.lines), 0, "stale proposal reached a pane")
	requests, err := sender.Requests(t.Context(), card.TaskID)
	testassert.False(t, err != nil || len(requests) != 1 || requests[0].ID != request.ID || requests[0].Status != api.RequestRejected, "stale outcome: %+v %v", requests, err)
}

const noteWarning = "no dispatch is attached: handle the message within the card contract; do not run kander dispatch prepare for it and do not use it as the grant of a dispatch-bound move"
const proposalWarning = "this is a proposal of dispatch dispatch-7: do not run a bare kander move; first write the dispatch object of the request unchanged to an intent file, run kander dispatch prepare on it, then run kander move with --dispatch-id and --execution-epoch from its output"

func TestRequestFileKeepsDispatchInstructions(t *testing.T) {
	for _, tc := range []struct {
		name     string
		kind     string
		dispatch *board.DispatchInput
		warning  string
	}{
		{"note", api.RequestNote, nil, noteWarning},
		{"proposal", api.RequestSync, &board.DispatchInput{ID: "dispatch-7"}, proposalWarning},
		{"manual sync", api.RequestSync, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := api.CollabRequest{ID: "req-1", Kind: tc.kind, Message: "one\u2028two\u2029three\u0085four\nfive\rsix", Dispatch: tc.dispatch}
			body := requestBody("task", r, newAckMarker())
			testassert.False(t, !strings.Contains(body, "\n\n"+r.Message+"\n\n") || strings.Contains(body, noteWarning) != (tc.warning == noteWarning) || strings.Contains(body, proposalWarning) != (tc.warning == proposalWarning), "request body changed the message or dispatch instructions: %q", body)
		})
	}
}

func TestWorkerTypesTheNoteLineIntoThePane(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("note-delivery", true)
	r, err := h.project("host-b").CreateRequest(t.Context(), "", c.TaskID, api.NewCollabRequest{Kind: api.RequestNote, Message: "the group branch advanced", TargetGeneration: 1})
	testassert.NoErr(t, err)
	h.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	testassert.False(t, len(h.lines) != 1 || !strings.Contains(h.lines[0], "# kander-request "+r.ID+" note for ") || strings.Contains(h.lines[0], r.Message), "note delivery: %q", h.lines)
}

func TestWorkerNeverRoutesToAChangedServerPane(t *testing.T) {
	h := newHarness(t)
	p, credential := h.claimed("changed-routing", true)
	testassert.NoErr(t, testassert.ErrOf(p.Execution(t.Context(), "changed-window", credential.TaskID, api.ExecutionUpdate{Action: api.ExecutionWindow, Window: "tmux:$1:@1:%99"}, *credential.Claim())))
	sender := h.project("host-b")
	testassert.NoErr(t, testassert.ErrOf(sender.CreateRequest(t.Context(), "new-message", credential.TaskID, api.NewCollabRequest{Kind: api.RequestSync, TargetGeneration: credential.Generation, Message: "Inspect current work"})))
	h.advance(16 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	testassert.Eq(t, len(h.lines), 0, "server address replaced local routing identity")
	requests, err := sender.Requests(t.Context(), credential.TaskID)
	testassert.False(t, err != nil || len(requests) != 1 || requests[0].Status != api.RequestOpen, "request was reserved without a local target: %+v %v", requests, err)
}

func TestMaximumRequestInPrivateFileDoesNotEnlargePrompt(t *testing.T) {
	task := strings.Repeat("t", 80)
	message := "中\n" + strings.Repeat("界", (api.MaxRequestMessage-4)/3)
	request := api.CollabRequest{ID: "req-" + strings.Repeat("a", 16), Kind: api.RequestNote, Message: message, TargetGeneration: 3}
	testassert.Eq(t, len(message), api.MaxRequestMessage, "payload fixture has")
	marker, otherMarker := newAckMarker(), newAckMarker()
	testassert.False(t, !regexp.MustCompile(`^KANDER-NOTIFY-ACK:[0-9a-f]{32}$`).MatchString(marker) || marker == otherMarker, "each delivery needs a fresh 128-bit marker")
	body := requestBody(task, request, marker)
	dir, path, err := testRequestFiles(t)(body)
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = dir.Close() })
	data := []byte(testkit.ReadFile(t, path))
	text := string(data)
	bodyStart := strings.Index(text, "generation 3\n\n")
	testassert.NotEq(t, bodyStart, -1, "request file lacks the generation")
	bodyStart += len("generation 3\n\n")
	testassert.Eq(t, text[bodyStart:bodyStart+len(message)], message, "full request body did not survive byte for byte")
	show := "kander request show " + task + " " + request.ID + " --json"
	answer := "kander request answer " + task + " " + request.ID + " done|rejected [note]"
	testassert.False(t, !strings.HasPrefix(text, ackInstruction+"\n"+marker+"\n") || !strings.Contains(text, show) || !strings.Contains(text, answer), "file lacks the acknowledgement, show or answer instructions")
	shortPath := filepath.Join(string(os.PathSeparator), "tmp", "kander-request-"+strings.Repeat("a", 32), "request.md")
	line := requestPointer(task, request, shortPath)
	testassert.False(t, len(line) > 512 || strings.ContainsAny(line, "中界\n\r") || strings.Contains(line, marker), "private message or marker in prompt, or prompt exceeds 512 bytes: %q (%d)", line, len(line))
	testassert.False(t, !strings.Contains(line, process.AgentPath(shortPath)) || !strings.HasSuffix(line, show), "short instruction lacks rendered path or fallback: %q", line)
	request.Message = "another message"
	testassert.Eq(t, requestPointer(task, request, shortPath), line, "prompt must not depend on the message")
}

func pathFromRequestPointer(t *testing.T, line string) string {
	t.Helper()
	_, rest, ok := strings.Cut(line, ": read ")
	testassert.True(t, ok, "request pointer lacks the path: %q", line)
	quoted, _, _ := strings.Cut(rest, " and follow it;")
	path, err := strconv.Unquote(quoted)
	testassert.NoErr(t, err, "request path is not quoted")
	return filepath.FromSlash(path)
}

func TestRequestFileIsClosedOnNormalWorkerExit(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("close-on-exit", true)
	h.request(c, "normal shutdown must close the retained file")
	o := h.workerOptions()
	o.Tick = 10 * time.Millisecond
	h.advance(16 * time.Second)
	stop := sync.OnceFunc(serveWorker(t, o))
	defer stop()
	waitFor(t, "one typed request", func() bool { return len(h.deliveredLines()) == 1 })
	dir := filepath.Dir(pathFromRequestPointer(t, h.deliveredLines()[0]))
	testassert.NoErr(t, testassert.ErrOf(os.Stat(dir)), "file is not present while worker is running")
	stop()
	requireRequestDirRemoved(t, dir)
}

func TestRequestFileCreationFailureKeepsReservationRecoverable(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("recoverable-file", true)
	r := h.request(c, "the request body must survive recovery")
	create := h.loop.o.CreateRequestFile
	h.loop.o.CreateRequestFile = func(string) (*fs.TempDir, string, error) {
		return nil, "", errors.New("simulated private file error")
	}
	h.workAfter(16 * time.Second)
	got := h.requests(c)[0]
	testassert.False(t, got.Note != reservationNote || len(h.lines) != 0 || slices.Contains(h.credential().Delivered, r.ID), "failed file write started typing or changed reservation: %+v", got)
	h.loop.o.CreateRequestFile = create
	h.workAfter(16 * time.Second)
	if got := h.requests(c)[0]; len(h.lines) != 1 || got.Note != typedNote {
		t.Fatalf("reservation was not recovered via the private file: %+v", got)
	}
	data, err := os.ReadFile(pathFromRequestPointer(t, h.lines[0]))
	testassert.False(t, err != nil || !strings.Contains(string(data), r.Message) || strings.Contains(h.lines[0], r.Message), "the recovered request did not keep its body in the file: %v", err)
}

// writeScanPath records the scan's PATH in the host record of home.
func writeScanPath(t *testing.T, home, path string) {
	t.Helper()
	testassert.NoErr(t, remote.UpdateHostRecord(home, func(r *remote.HostRecord) error { r.Scan = &remote.HostScan{Path: path}; return nil }))
}

// stubPlatformResolver makes kander worker resolve with a resolver that fails at once, so no
// login shell of the machine runs in a test.
func stubPlatformResolver(t *testing.T) {
	t.Helper()
	saved := platformResolver
	platformResolver = func() EnvironmentResolver {
		return func(context.Context, []string) (Resolution, error) {
			return Resolution{}, errors.New("no resolution in tests")
		}
	}
	t.Cleanup(func() { platformResolver = saved })
}

// posixEnv applies the POSIX rules on any platform, so the tests with POSIX paths pass on
// Windows too.
var posixEnv = envPlatform{separator: ":", isAbs: func(p string) bool { return strings.HasPrefix(p, "/") }, clean: path.Clean}

// windowsEnv applies the Windows rules on any platform: `;` lists, names and directories that
// ignore case, drive-letter absolute paths.
var windowsEnv = envPlatform{
	separator: ";",
	foldCase:  true,
	isAbs: func(p string) bool {
		return len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') || strings.HasPrefix(p, `\\`)
	},
	clean: func(p string) string {
		p = strings.ReplaceAll(p, "/", `\`)
		if len(p) > 3 {
			p = strings.TrimRight(p, `\`)
		}
		return p
	},
}

func value(t *testing.T, env []string, name string, fold bool) (string, bool) {
	t.Helper()
	return lookupEnv(env, name, fold)
}

func requireValue(t *testing.T, env []string, name, want string) {
	t.Helper()
	got, ok := value(t, env, name, false)
	testassert.False(t, !ok || got != want, "%s = %q (present %v), want %q in %v", name, got, ok, want, env)
}

func requireAbsent(t *testing.T, env []string, names ...string) {
	t.Helper()
	for _, name := range names {
		got, ok := value(t, env, name, false)
		testassert.False(t, ok, "%s=%q is in the base environment %v", name, got, env)
	}
}

func TestResolvedUserVariablesEnterTheBase(t *testing.T) {
	resolved := []string{"PATH=/a", "ANDROID_HOME=/x", "DSH_HOME=/x", "HC_SOCKET=/hc.sock", "HC_SESSION=work", "HERDR_SOCKET_PATH=/herdr.sock", "GITHUB_TOKEN=t"}
	for _, managed := range []bool{true, false} {
		base := baseFromResolution(posixEnv, resolved, []string{"PATH=/usr/bin"}, "", managed)
		requireValue(t, base, "ANDROID_HOME", "/x")
		requireValue(t, base, "DSH_HOME", "/x")
		requireValue(t, base, "HC_SOCKET", "/hc.sock")
		requireValue(t, base, "HC_SESSION", "work")
		requireValue(t, base, "HERDR_SOCKET_PATH", "/herdr.sock")
		requireValue(t, base, "GITHUB_TOKEN", "t")
	}
}

func TestResolvedExcludedVariablesStayOut(t *testing.T) {
	resolved := []string{"PATH=/a"}
	var names []string
	for _, name := range []string{"TERM", "PWD", "TMUX", "TMUX_PANE", "HC_TERMINAL_ID", "HERDR_PANE_ID", "LUVUS_ENV", "DISPLAY", "SSH_AUTH_SOCK", "STARSHIP_SHELL", "CLAUDECODE", "KANDER_ENV_MARK", "KANDER_RESOLVING_ENVIRONMENT", "VIRTUAL_ENV", "CONDA_PREFIX", "NVM_BIN", "PYENV_VERSION"} {
		resolved = append(resolved, name+"=resolved")
		names = append(names, name)
	}
	requireAbsent(t, baseFromResolution(posixEnv, resolved, []string{"PATH=/usr/bin"}, "", true), names...)
}

func TestManagedServiceEnvironment(t *testing.T) {
	service := []string{"PATH=/usr/bin", "TMUX=/tmp/t,1,0", "HC_TERMINAL_ID=t1", "VIRTUAL_ENV=/v", "SSH_AUTH_SOCK=/a", "KANDER_CLIENT_HOME=/home/c", "DISPLAY=:0"}
	resolved := []string{"PATH=/a", "SSH_AUTH_SOCK=/b"}
	base := baseFromResolution(posixEnv, resolved, service, "", true)
	requireAbsent(t, base, "TMUX", "HC_TERMINAL_ID", "VIRTUAL_ENV")
	requireValue(t, base, "SSH_AUTH_SOCK", "/a")
	requireValue(t, base, "KANDER_CLIENT_HOME", "/home/c")
	requireValue(t, base, "DISPLAY", ":0")
	fallback, _ := fallbackBase(posixEnv, service, "/scan", true)
	requireAbsent(t, fallback, "TMUX", "HC_TERMINAL_ID", "VIRTUAL_ENV")
	requireValue(t, fallback, "SSH_AUTH_SOCK", "/a")
}

func TestUnmanagedServiceEnvironment(t *testing.T) {
	service := []string{
		"PATH=/usr/bin", "SSH_AUTH_SOCK=/a", "DISPLAY=:0", "TMUX_PANE=%3", "HC_TERMINAL_ID=t1",
		"HC_SOCKET=/hc.sock", "HC_SESSION=svc", "HERDR_SOCKET_PATH=/herdr.sock", "TMUX=/tmp/t,1,0", "KANDER_CLIENT_HOME=/home/c",
	}
	base := baseFromResolution(posixEnv, []string{"PATH=/a"}, service, "", false)
	requireAbsent(t, base, "SSH_AUTH_SOCK", "DISPLAY", "TMUX_PANE", "HC_TERMINAL_ID")
	requireValue(t, base, "HC_SOCKET", "/hc.sock")
	requireValue(t, base, "HC_SESSION", "svc")
	requireValue(t, base, "HERDR_SOCKET_PATH", "/herdr.sock")
	requireValue(t, base, "TMUX", "/tmp/t,1,0")
	requireValue(t, base, "KANDER_CLIENT_HOME", "/home/c")
	// A value the resolution has wins over the worker's own.
	base = baseFromResolution(posixEnv, []string{"PATH=/a", "HC_SESSION=resolved"}, service, "", false)
	requireValue(t, base, "HC_SESSION", "resolved")
	fallback, _ := fallbackBase(posixEnv, service, "", false)
	requireAbsent(t, fallback, "SSH_AUTH_SOCK", "DISPLAY", "TMUX_PANE", "HC_TERMINAL_ID")
	requireValue(t, fallback, "TMUX", "/tmp/t,1,0")
}

func TestBasePathOrder(t *testing.T) {
	base := baseFromResolution(posixEnv, []string{"PATH=/r1:/r2:relative::/shared/"}, []string{"PATH=/s1:/r1:/shared"}, "/scan:/r2:/scan2", true)
	requireValue(t, base, "PATH", "/r1:/r2:/shared/:/scan:/scan2:/s1")
	fallback, source := fallbackBase(posixEnv, []string{"PATH=/s1:/scan"}, "/scan:/scan2", true)
	testassert.Eq(t, source, envSourceScanPath, "source")
	requireValue(t, fallback, "PATH", "/scan:/scan2:/s1")
	inherited, source := fallbackBase(posixEnv, []string{"PATH=/s1"}, "", true)
	testassert.Eq(t, source, envSourceInherited, "source")
	requireValue(t, inherited, "PATH", "/s1")
}

func TestWindowsRules(t *testing.T) {
	registry := []string{`=C:=C:\Users\u`, `Path=C:\Windows;c:\tools\`, "ANDROID_HOME=C:\\sdk", "WT_SESSION=x"}
	service := []string{`PATH=C:\Tools;D:\old`, "STALE=1", "KANDER_CLIENT_HOME=C:\\c", `=D:=D:\`}
	base := baseFromResolution(windowsEnv, registry, service, `C:\scan;c:\windows`, true)
	requireAbsent(t, base, "STALE", "WT_SESSION", "PATH")
	for _, entry := range base {
		testassert.False(t, strings.HasPrefix(entry, "="), "%s reached the base environment", entry)
	}
	// Path and PATH are one variable: the registry's spelling stays, the lists merge.
	requireValue(t, base, "Path", `C:\Windows;c:\tools\;C:\scan;D:\old`)
	requireValue(t, base, "ANDROID_HOME", `C:\sdk`)
	requireValue(t, base, "KANDER_CLIENT_HOME", `C:\c`)
}

func TestRegistryResolverFailureFallsBackToTheScan(t *testing.T) {
	h := newHarness(t)
	writeScanPath(t, h.home, `C:\scan`)
	sink := &logSink{}
	o := h.workerOptions()
	o.Logger = slog.New(slog.NewJSONHandler(sink, nil))
	o.ResolveEnvironment = registryResolver(func() ([]string, error) { return nil, errors.New("CreateEnvironmentBlock failed") })
	t.Cleanup(func() { process.SetBaseEnvironment(nil) })
	env := newEnvironment(o, windowsEnv)
	env.resolve(t.Context())
	testassert.False(t, env.state.source != envSourceScanPath || !strings.Contains(env.state.errText, "CreateEnvironmentBlock failed"), "state %+v", env.state)
	// A registry environment without Path is no result either.
	o.ResolveEnvironment = registryResolver(func() ([]string, error) { return []string{"A=1"}, nil })
	testassert.Err(t, testassert.ErrOf(o.ResolveEnvironment(t.Context(), nil)), "a registry environment without Path resolved")
	o.ResolveEnvironment = registryResolver(func() ([]string, error) { return []string{"Path=C:\\x"}, nil })
	r, err := o.ResolveEnvironment(t.Context(), nil)
	testassert.False(t, err != nil || r.Source != envSourceUserRegistry, "resolution %+v, %v", r, err)
}

func TestParseEnvDump(t *testing.T) {
	const mark = "0123abcd"
	m := "\x00" + mark + "\x00"
	for _, tc := range []struct {
		name string
		out  string
		ok   bool
	}{
		{"text before the first mark", "welcome to the shell" + m + "PATH=/a\x00A=1\x00" + m + "tail", true},
		{"no second mark", m + "PATH=/a\x00", false},
		{"no mark", "PATH=/a\x00", false},
		{"no PATH", m + "A=1\x00" + m, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, err := parseEnvDump([]byte(tc.out), mark)
			testassert.Eq(t, (err == nil), tc.ok, "env %v, err %v", env, err)
			testassert.False(t, tc.ok && !slices.Equal(env, []string{"PATH=/a", "A=1"}), "env %v", env)
		})
	}
	env, err := parseEnvDump([]byte(m+"PATH=/a\x00=bad\x00noequals\x00\x00B=x=y\x00"+m), mark)
	testassert.False(t, err != nil || !slices.Equal(env, []string{"PATH=/a", "B=x=y"}), "env %v, err %v", env, err)
}

func TestEnvErrorSummary(t *testing.T) {
	got := envErrorSummary("line one\nline\ttwo\x1b[31m" + strings.Repeat("é", 400))
	testassert.False(t, len(got) > envErrorLimit, "%d bytes", len(got))
	for _, r := range got {
		testassert.False(t, r < 0x20 || r == 0x7f, "control character in %q", got)
	}
	testassert.True(t, strings.HasPrefix(got, "line one line two [31m"), "summary %q", got)
}

// The kander start of an order keeps the PATH of a base environment a resolution or the
// interactive snapshot produced and uses the scan's PATH otherwise.
func TestStartEnvironmentPathFollowsTheSource(t *testing.T) {
	record := remote.HostRecord{Scan: &remote.HostScan{Path: "/scanned/bin"}}
	base := []string{"PATH=/login/bin:/scanned/bin", "ANDROID_HOME=/x", "KANDER_MANAGED=1"}
	for _, tc := range []struct{ source, path string }{
		{envSourceLoginShell, "/login/bin:/scanned/bin"},
		{envSourceUserRegistry, "/login/bin:/scanned/bin"},
		{envSourceSnapshot, "/login/bin:/scanned/bin"},
		{envSourceScanPath, "/scanned/bin"},
		{envSourceInherited, "/scanned/bin"},
	} {
		env := startEnvironment("/client/home", "so-1", record, remote.ProjectScan{}, base, tc.source)
		requireValue(t, env, "PATH", tc.path)
		requireValue(t, env, "ANDROID_HOME", "/x")
		requireAbsent(t, env, "KANDER_MANAGED")
	}
}
