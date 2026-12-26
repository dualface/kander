package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workeranswerreplay"
	"github.com/dualface/kander/v2/internal/statemachine/workerdelivery"
	"github.com/dualface/kander/v2/internal/statemachine/workerguards"
)

const (
	answerRetention = 30 * time.Minute

	answerBackoffFirst = 5 * time.Second
	answerBackoffMax   = 60 * time.Second

	answerWarnEvery = 5 * time.Minute
)

type answerKind string

const (
	answerTyped  answerKind = "typed"
	answerResult answerKind = "acknowledgement"
)

type answerAttempt struct {
	request   string
	kind      answerKind
	key       string
	body      api.CollabAnswer
	firstSent time.Time

	rebuilt bool

	failures int
	next     time.Time
	warnedAt time.Time

	typedAt time.Time
	window  string

	srvState workerdelivery.SrvState
}

type replayTable struct {
	attempts []*answerAttempt
	rebuilt  bool
}

func contentKey(execution, request string, answer api.CollabAnswer) string {
	material := strings.Join([]string{execution, request, strconv.FormatUint(answer.ExpectedRevision, 10), answer.Status, answer.Note}, "\x00")
	sum := sha256.Sum256([]byte(material))
	return "answer-" + hex.EncodeToString(sum[:])[:32]
}

func answerBackoff(failures int) time.Duration {
	wait := answerBackoffFirst
	for i := 1; i < failures && wait < answerBackoffMax; i++ {
		wait *= 2
	}
	return min(wait, answerBackoffMax)
}

func (w *loop) replayTableOf(key credentialKey) *replayTable {
	table := w.replays[key]
	if table == nil {
		table = &replayTable{}
		w.replays[key] = table
	}
	return table
}

func (t *replayTable) pending(request string, kind answerKind) *answerAttempt {
	i := slices.IndexFunc(t.attempts, func(a *answerAttempt) bool { return a.request == request && a.kind == kind })
	if i == -1 {
		return nil
	}
	return t.attempts[i]
}

func (t *replayTable) remove(a *answerAttempt) {
	t.attempts = slices.DeleteFunc(t.attempts, func(open *answerAttempt) bool { return open == a })

}

func (t *replayTable) replace(old, next *answerAttempt) {
	if i := slices.Index(t.attempts, old); i != -1 {
		t.attempts[i] = next
		return
	}
	t.attempts = append(t.attempts, next)
}

func (w *loop) forgetReplays(key credentialKey) { delete(w.replays, key) }

type answerOutcome int

const (
	answerSent answerOutcome = iota
	answerRefusedNow
	answerKept

	answerAbandoned

	answerDuplicate
)

func (w *loop) submitAnswer(ctx context.Context, log *slog.Logger, project *client.Project, c remote.Credential, a *answerAttempt) (api.CollabRequest, answerOutcome, error) {
	table := w.replayTableOf(keyOf(c))
	slot := projectReplaySlot(table, a.request, a.kind, false, false, workeranswerreplay.SrvViewActiveNote)
	if _, ok := stepWorkerAnswerReplay(slot, workeranswerreplay.Submit{Kind: replayAnsKindOf(a.kind)}); !ok {
		return api.CollabRequest{}, answerDuplicate, nil
	}
	a.firstSent = w.o.Now()
	table.attempts = append(table.attempts, a)
	return w.sendAnswer(ctx, log, project, c, table, a, true)
}

var errAnswerTransition = errors.New("worker rejected the answer transition")

func (w *loop) sendAnswer(ctx context.Context, log *slog.Logger, project *client.Project, c remote.Credential, table *replayTable, a *answerAttempt, fallback bool) (api.CollabRequest, answerOutcome, error) {

	if table.pending(a.request, a.kind) != a {
		return api.CollabRequest{}, answerDuplicate, errAnswerTransition
	}
	if w.abandonExpired(log, table, a) {
		return api.CollabRequest{}, answerAbandoned, nil
	}
	callCtx, cancel := bounded(ctx)
	answered, err := project.AnswerRequest(callCtx, a.key, c.TaskID, a.request, a.body, *c.Claim())
	cancel()
	_, refusalClass := evalAnswerRefusal(err)
	slot := projectReplaySlot(table, a.request, a.kind, false, !fallback, workeranswerreplay.SrvViewActiveNote)
	action := evalAnswerSend(err == nil, refusalClass, fallback, a.kind, a.rebuilt)
	switch action {
	case workerguards.SendActionSettleOk:
		if w.settleAnswer(ctx, project, c, table, a, slot) {
			table.remove(a)
			w.logSettled(log, a)
			return answered, answerSent, nil
		}
	case workerguards.SendActionFallback:
		if _, ok := stepWorkerAnswerReplay(slot, workeranswerreplay.SendRevConflict{}); ok {
			w.fallBack(ctx, log, project, c, table, a)
			return answered, answerRefusedNow, err
		}
	case workerguards.SendActionDropIdempotency, workerguards.SendActionDropRefused:
		if _, ok := stepWorkerAnswerReplay(slot, workeranswerreplay.SettleDrop{}); ok {
			table.remove(a)
			if action == workerguards.SendActionDropIdempotency {
				log.Error("request answer key reused with another body", "request", a.request, "kind", a.kind, "key", a.key, "error", err)
			} else {
				log.Debug("request answer refused", "request", a.request, "kind", a.kind, "rebuilt", a.rebuilt, "error", err)
			}
			return answered, answerRefusedNow, err
		}
	default:
		w.keepFailed(log, a, err)
		return answered, answerKept, err
	}
	w.keepFailed(log, a, errAnswerTransition)
	return answered, answerKept, errAnswerTransition
}

func (w *loop) keepFailed(log *slog.Logger, a *answerAttempt, err error) {
	now := w.o.Now()
	a.failures++
	a.next = now.Add(answerBackoff(a.failures))
	if a.failures == 1 || now.Sub(a.warnedAt) >= answerWarnEvery {
		a.warnedAt = now
		log.Warn("writing the request answer failed; retrying later", "request", a.request, "kind", a.kind,
			"attempt", a.failures, "next_attempt", a.next, "error", err)
		return
	}
	log.Debug("writing the request answer failed; retrying later", "request", a.request, "kind", a.kind,
		"attempt", a.failures, "next_attempt", a.next, "error", err)
}

func (w *loop) logSettled(log *slog.Logger, a *answerAttempt) {
	switch {
	case a.rebuilt:
		log.Debug("rebuilt request answer settled", "request", a.request, "kind", a.kind)
	case a.kind != answerResult:
	case a.body.Note == ackedNote:
		log.Info("request acknowledged", "request", a.request)
	default:
		log.Warn("request not acknowledged", "request", a.request, "reason", unconfirmedNote,
			"typed_at", a.typedAt, "window", ackWindow, "target", a.window)
	}
}

func (w *loop) abandonExpired(log *slog.Logger, table *replayTable, a *answerAttempt) bool {
	if w.o.Now().Before(a.firstSent.Add(answerRetention)) {
		return false
	}
	slot := projectReplaySlot(table, a.request, a.kind, false, false, workeranswerreplay.SrvViewActiveNote)
	if _, ok := stepWorkerAnswerReplay(slot, workeranswerreplay.SettleDrop{}); !ok || table.pending(a.request, a.kind) != a {
		log.Error("cannot drop expired answer", "request", a.request, "error", errAnswerTransition)
		return true
	}
	table.remove(a)
	log.Warn("request answer abandoned: still unsettled after its retention", "request", a.request, "kind", a.kind,
		"key", a.key, "first_sent", a.firstSent, "retention", answerRetention)
	return true
}

func (w *loop) replayAnswers(ctx context.Context, log *slog.Logger, project *client.Project, c remote.Credential) {
	table := w.replays[keyOf(c)]
	if table == nil {
		return
	}
	for _, a := range slices.Clone(table.attempts) {
		if ctx.Err() != nil {
			return
		}
		if w.abandonExpired(log, table, a) || w.o.Now().Before(a.next) {
			continue
		}
		w.sendAnswer(ctx, log, project, c, table, a, true)
	}
}

func (w *loop) fallBack(ctx context.Context, log *slog.Logger, project *client.Project, c remote.Credential, table *replayTable, a *answerAttempt) {
	readCtx, stopRead := bounded(ctx)
	requests, err := project.Requests(readCtx, c.TaskID)
	stopRead()
	if err != nil {
		w.keepFailed(log, a, err)
		return
	}
	key := keyOf(c)
	curSrv := w.deliverySrvState(key, a.request, a.srvState)
	next := fallbackAttempt(c, a, requests)
	srv := workeranswerreplay.SrvViewHolderFinal
	if next != nil {
		srv = workeranswerreplay.SrvViewActiveNote
	}
	slot := projectReplaySlot(table, a.request, a.kind, true, false, srv)
	resolved, ok := stepWorkerAnswerReplay(slot, workeranswerreplay.FallbackResolve{})
	if !ok || (resolved.Attempt == workeranswerreplay.AttemptSlotOpen) != (next != nil) {
		w.keepFailed(log, a, errAnswerTransition)
		return
	}
	if next == nil {
		if !w.recordDelivery(c, table, a, workerdelivery.HolderFinish{}) {
			w.keepFailed(log, a, errAnswerTransition)
			return
		}
		w.closeSettledRequestFiles(key, requests)
		table.remove(a)
		log.Debug("request acknowledgement dropped: the request was answered otherwise", "request", a.request)
		return
	}
	if next.srvState == workerdelivery.SrvStateTyped && curSrv == workerdelivery.SrvStateReserved && !w.recordDelivery(c, table, a, workerdelivery.RecordTyped{}) {
		w.keepFailed(log, a, errAnswerTransition)
		return
	}
	w.closeSettledRequestFiles(key, requests)
	table.replace(a, next)

	w.sendAnswer(ctx, log, project, c, table, next, false)
}

func (w *loop) updateDeliverySrvState(key credentialKey, table *replayTable, request string, srv workerdelivery.SrvState) {
	w.setDeliverySrvState(key, request, srv)
	if table == nil {
		return
	}
	for _, open := range table.attempts {
		if open.request == request {
			open.srvState = srv
		}
	}
}

func (w *loop) recordDelivery(c remote.Credential, table *replayTable, a *answerAttempt, event workerdelivery.Event) bool {
	key := keyOf(c)
	cur := w.deliverySrvState(key, a.request, a.srvState)
	if cur == workerdelivery.SrvStateFinished || cur == workerdelivery.SrvStateRejected {
		return true
	}
	deliv := workerdelivery.State{Srv: cur, Delivered: slices.Contains(c.Delivered, a.request), Stage: workerdelivery.DelivStagePrompted, TypedCount: 1}
	if event == nil {
		switch a.kind {
		case answerTyped:
			if cur == workerdelivery.SrvStateTyped || cur == workerdelivery.SrvStateAcked {
				return true
			}
			event = workerdelivery.RecordTyped{}
		case answerResult:
			if cur == workerdelivery.SrvStateAcked {
				return true
			}
			event = workerdelivery.RecordAck{}
		default:
			return false
		}
	}
	next, ok := stepWorkerDelivery(deliv, event)
	if !ok {
		return false
	}
	w.updateDeliverySrvState(key, table, a.request, next.Srv)
	return true
}

func (w *loop) settleAnswer(ctx context.Context, project *client.Project, c remote.Credential, table *replayTable, a *answerAttempt, slot workeranswerreplay.State) bool {
	var event workeranswerreplay.Event = workeranswerreplay.SendOk{}
	var delivery workerdelivery.Event
	record := !a.rebuilt
	var requests []api.CollabRequest
	if record && a.failures > 0 {
		readCtx, cancel := bounded(ctx)
		var err error
		requests, err = project.Requests(readCtx, c.TaskID)
		cancel()
		if err != nil {

			_, ok := stepWorkerAnswerReplay(slot, event)
			return ok
		}
		i := slices.IndexFunc(requests, func(r api.CollabRequest) bool { return r.ID == a.request })
		if i < 0 || requests[i].Status == api.RequestDone || requests[i].Status == api.RequestSuperseded ||
			requests[i].Status == api.RequestRejected {
			slot.Srv = workeranswerreplay.SrvViewHolderFinal
			event = workeranswerreplay.SettleDrop{}
			delivery = workerdelivery.HolderFinish{}
		} else {
			r := requests[i]
			record = r.Status == api.RequestAccepted && ((a.kind == answerTyped && r.Note == typedNote) ||
				(a.kind == answerResult && (r.Note == ackedNote || r.Note == unconfirmedNote)))
		}
	}
	if _, ok := stepWorkerAnswerReplay(slot, event); !ok || (record && !w.recordDelivery(c, table, a, delivery)) {
		return false
	}
	if !a.rebuilt && a.failures > 0 {
		w.closeSettledRequestFiles(keyOf(c), requests)
	}
	return true
}

func fallbackAttempt(c remote.Credential, a *answerAttempt, requests []api.CollabRequest) *answerAttempt {
	i := slices.IndexFunc(requests, func(r api.CollabRequest) bool { return r.ID == a.request })
	found := i != -1 && workerRequest(requests[i])
	var current api.CollabRequest
	if found {
		current = requests[i]
	}
	if !evalFallbackEligible(
		found,
		found && current.TargetGeneration == c.Generation,
		found && current.Status == api.RequestAccepted,
		found && (current.Note == typedNote || current.Note == reservationNote),
	) {
		return nil
	}
	obsSrv := workerdelivery.SrvStateReserved
	if current.Note == typedNote {
		obsSrv = workerdelivery.SrvStateTyped
	}
	body := api.CollabAnswer{Status: api.RequestAccepted, ExpectedRevision: current.Revision, Note: a.body.Note}
	return &answerAttempt{
		request: a.request, kind: answerResult, key: contentKey(c.ExecutionID, a.request, body), body: body,
		firstSent: a.firstSent, typedAt: a.typedAt, window: a.window, srvState: obsSrv,
	}
}

func (w *loop) rebuildAnswers(ctx context.Context, log *slog.Logger, project *client.Project, c remote.Credential) {
	table := w.replayTableOf(keyOf(c))
	if table.rebuilt {
		return
	}
	readCtx, stopRead := bounded(ctx)
	requests, err := project.Requests(readCtx, c.TaskID)
	stopRead()
	if err != nil {
		log.Debug("reading requests to rebuild answers failed; retrying next round", "error", err)
		return
	}
	now := w.o.Now()
	for _, r := range requests {
		for _, a := range rebuiltAttempts(c, r, now) {
			srv := workeranswerreplay.SrvViewActiveNote
			switch a.kind {
			case answerResult:
				srv = workeranswerreplay.SrvViewAcked

			}
			slot := projectReplaySlot(table, a.request, a.kind, false, false, srv)
			if _, ok := stepWorkerAnswerReplay(slot, workeranswerreplay.Rebuild{}); !ok {
				continue
			}
			a.firstSent, a.rebuilt = now, true
			table.attempts = append(table.attempts, a)
		}
	}
	table.rebuilt = true
}

func rebuiltAttempts(c remote.Credential, r api.CollabRequest, now time.Time) []*answerAttempt {
	if !workerRequest(r) {
		return nil
	}
	action := evalRebuildClassify(c, r, now)
	if action == workerguards.RebuildActionNone {
		return nil
	}
	last := api.CollabAnswer{Status: r.Status, ExpectedRevision: r.Revision - 1, Note: r.Note}
	switch action {
	case workerguards.RebuildActionTypedOnly:
		return []*answerAttempt{{request: r.ID, kind: answerTyped, key: contentKey(c.ExecutionID, r.ID, last), body: last}}
	case workerguards.RebuildActionResultOnly:
		return []*answerAttempt{{request: r.ID, kind: answerResult, key: contentKey(c.ExecutionID, r.ID, last), body: last}}
	case workerguards.RebuildActionTypedAndResult:
		typed := api.CollabAnswer{Status: api.RequestAccepted, ExpectedRevision: r.Revision - 2, Note: typedNote}
		return []*answerAttempt{
			{request: r.ID, kind: answerTyped, key: contentKey(c.ExecutionID, r.ID, typed), body: typed},
			{request: r.ID, kind: answerResult, key: contentKey(c.ExecutionID, r.ID, last), body: last},
		}

	}
	return nil
}
