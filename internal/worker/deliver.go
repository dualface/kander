package worker

import (
	"cmp"
	"context"
	"log/slog"
	"slices"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workerdelivery"
	"github.com/dualface/kander/v2/internal/statemachine/workerguards"
)

const (
	reservationNote = "automatic delivery reserved before typing; outcome is uncertain until observed"

	reservationKeyPrefix = "reserve-"
)

func bounded(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, serverCallTimeout)
}

func (w *loop) deliver(ctx context.Context, log *slog.Logger, project *client.Project, c *remote.Credential, budget *resolveBudget) {
	if w.o.Resolve == nil || w.o.CreateRequestFile == nil {
		return
	}
	readCtx, stopRead := bounded(ctx)
	requests, err := project.Requests(readCtx, c.TaskID)
	stopRead()
	if err != nil {
		log.Warn("reading requests failed", "error", err)
		return
	}
	w.closeSettledRequestFiles(keyOf(*c), requests)
	ready, window, session, ok := w.readyRequests(ctx, log, project, c, requests)
	if !ok {
		return
	}
	key := keyOf(*c)
	var rejected []string

	waitingNow := func() []api.CollabRequest {
		return slices.DeleteFunc(slices.Clone(ready), func(r api.CollabRequest) bool { return slices.Contains(rejected, r.ID) })
	}
	for _, r := range ready {
		if !w.canResolve(key, w.o.Now(), window, session) {
			break
		}
		if budget.exhausted() {
			log.Debug("target resolution postponed: the budget of this round is spent")
			break
		}
		started := w.o.Now()

		generation := w.env.pathGeneration()
		target, err := w.o.Resolve(AgentAddress{Window: window, Session: session})
		failedAt := w.o.Now()
		budget.spent += failedAt.Sub(started)
		if err != nil {
			state := w.failResolution(key, window, session, cleanReason(err.Error()), failedAt, generation)
			pending, first := waiting(waitingNow(), c.Delivered)
			log.Warn("request delivery blocked before sending; retrying later",
				"request", first, "pending", pending, "reason", state.reason, "attempt", state.attempts,
				"blocked_since", state.since, "next_attempt", state.next)
			break
		}
		if w.deliverResolved(ctx, log, project, c, r, target, window) {
			rejected = append(rejected, r.ID)
		}
	}
	w.settleBlock(log, key, waitingNow(), c.Delivered)
}

func (w *loop) readyRequests(ctx context.Context, log *slog.Logger, project *client.Project, c *remote.Credential, requests []api.CollabRequest) (ready []api.CollabRequest, window, session string, ok bool) {
	var task *api.Task
	for _, r := range requests {
		if !workerRequest(r) || evalCandidateFilter(r, c) == workerguards.CandidateVerdictSkip {
			continue
		}
		if task == nil {
			showCtx, stopShow := bounded(ctx)
			t, err := project.Show(showCtx, c.TaskID)
			stopShow()
			if err != nil {
				log.Warn("reading the task failed", "error", err)
				return nil, "", "", false
			}
			task = &t
			window, session = board.MetadataFrom(task.Text, board.FieldWindow), board.MetadataFrom(task.Text, board.FieldSession)
		}
		switch evalRouteEligible(window, session, c.Window, c.Session) {
		case workerguards.RouteVerdictMissingRoute:
			continue
		case workerguards.RouteVerdictRouteMismatch:
			log.Warn("request routing differs from this execution's local facts", "request", r.ID)
			continue
		}
		ready = append(ready, r)
	}
	return ready, window, session, true
}

func workerRequest(r api.CollabRequest) bool {
	return r.Dispatch == nil && (r.Kind == api.RequestNote || r.Kind == api.RequestReview || r.Kind == api.RequestStop)
}
func reservedUntyped(r api.CollabRequest, c *remote.Credential) bool {
	return evalCandidateFilter(r, c) == workerguards.CandidateVerdictResumeReserved
}

func markDelivered(c *remote.Credential, id string, save func(remote.Credential) error) error {
	c.Delivered = append(c.Delivered, id)
	if err := save(*c); err != nil {
		c.Delivered = c.Delivered[:len(c.Delivered)-1]
		return err
	}
	return nil
}

func abortDelivery(log *slog.Logger, id string, deliv workerdelivery.State) {
	if _, ok := stepWorkerDelivery(deliv, workerdelivery.AbortBeforeMark{}); !ok {
		log.Error("delivery abort rejected", "request", id)
	}
}

func (w *loop) deliverResolved(ctx context.Context, log *slog.Logger, project *client.Project, c *remote.Credential, r api.CollabRequest, target *Target, window string) (rejected bool) {
	deliv := projectWorkerDelivery(r, slices.Contains(c.Delivered, r.ID), workerdelivery.DelivStageIdle, 0)
	if !workerdelivery.Deliverable(deliv, workerDeliveryParams) {
		return false
	}
	resumed := reservedUntyped(r, c)
	key := reservationKeyPrefix + c.ExecutionID + "-" + r.ID
	if resumed {

		key = client.NewKey()
	}
	reserveCtx, stopReserve := bounded(ctx)
	accepted, err := project.AnswerRequest(reserveCtx, key, c.TaskID, r.ID, api.CollabAnswer{Status: api.RequestAccepted, ExpectedRevision: r.Revision, Note: reservationNote}, *c.Claim())
	stopReserve()
	if err != nil {
		log.Warn("reserving request delivery failed", "request", r.ID, "resumed", resumed, "error", err)
		return false
	}
	var ok bool
	if resumed {
		deliv, ok = stepWorkerDelivery(deliv, workerdelivery.Resume{})
	} else {
		deliv, ok = stepWorkerDelivery(deliv, workerdelivery.Reserve{})
	}
	if !ok {
		return false
	}
	if resumed {
		log.Warn("request reserved earlier and never typed; typing it now", "request", r.ID, "revision", accepted.Revision)
	}
	marker := newAckMarker()
	dir, path, err := w.o.CreateRequestFile(requestBody(c.TaskID, r, marker))
	if err != nil {
		abortDelivery(log, r.ID, deliv)
		log.Error("private request file could not be created; nothing was typed", "request", r.ID, "error", err)
		return false
	}
	save := func(saved remote.Credential) error { return remote.WriteCredential(w.o.Home, saved) }
	if err := markDelivered(c, r.ID, save); err != nil {
		abortDelivery(log, r.ID, deliv)
		w.closeRequestDir(log, r.ID, dir)
		log.Error("request delivery intent could not be saved", "request", r.ID, "error", err)
		return false
	}
	deliv, ok = stepWorkerDelivery(deliv, workerdelivery.MarkDelivered{})
	if !ok || !workerdelivery.CanType(deliv, workerDeliveryParams) {
		w.closeRequestDir(log, r.ID, dir)
		return false
	}
	err = target.Prompt(requestPointer(c.TaskID, r, path))
	typedAt := w.o.Now()
	deliv, ok = stepWorkerDelivery(deliv, workerdelivery.TypePrompt{Ok: err == nil})
	scope := w.keepRequestFile(ctx, keyOf(*c), r.ID, dir, typedAt.Add(requestFileRetention))
	if !ok {
		log.Error("delivery prompt transition rejected; automatic retry suppressed", "request", r.ID)
		return false
	}
	if err != nil {
		log.Warn("request delivery outcome unresolved; automatic retry suppressed", "request", r.ID, "error", err)
		return false
	}
	if state, blocked := w.endBlock(keyOf(*c)); blocked {
		log.Info("request delivery unblocked", "blocked_for", w.o.Now().Sub(state.since))
	}
	body := api.CollabAnswer{Status: api.RequestAccepted, ExpectedRevision: accepted.Revision, Note: typedNote}
	typed, outcome, _ := w.submitAnswer(ctx, log, project, *c, &answerAttempt{
		request: r.ID, kind: answerTyped, key: contentKey(c.ExecutionID, r.ID, body), body: body,
		srvState: deliv.Srv,
	})

	revision := accepted.Revision
	if outcome == answerSent {
		revision = typed.Revision
	}
	srvState := w.deliverySrvState(keyOf(*c), r.ID, workerdelivery.SrvStateReserved)
	w.startAckObserver(scope, r.ID, revision, srvState, typedAt, cmp.Or(target.Window, window), marker, target.Seen)
	log.Info("request typed", "request", r.ID, "kind", r.Kind)
	return false
}

func (w *loop) settleBlock(log *slog.Logger, key credentialKey, ready []api.CollabRequest, delivered []string) {
	if _, blocked := w.blockOf(key); !blocked {
		return
	}
	pending, first := waiting(ready, delivered)
	state, due := w.noteWaiting(key, pending, first, w.o.Now())
	if due {
		log.Error("request delivery still blocked", "request", state.first, "pending", state.pending, "reason", state.reason,
			"attempt", state.attempts, "blocked_since", state.since, "next_attempt", state.next)
	}
}
