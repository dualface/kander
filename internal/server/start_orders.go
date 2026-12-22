package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/startorder"
)

var startOrderSweepInterval = 10 * time.Second

const maxOrderReason = 2000

func storedStartOrderFromAPI(o api.StartOrder) (board.StoredStartOrder, error) {
	payload, err := json.Marshal(o)
	if err != nil {
		return board.StoredStartOrder{}, err
	}
	return board.StoredStartOrder{
		OrderID: o.ID, TaskID: o.TaskID, TargetClientID: o.TargetClientID, Status: o.State, Payload: payload, UpdatedAt: formatOptionalTime(o.UpdatedAt),
	}, nil
}

func startOrderFromStored(so board.StoredStartOrder) (api.StartOrder, error) {
	var o api.StartOrder
	if err := json.Unmarshal(so.Payload, &o); err != nil {
		return api.StartOrder{}, errors.Join(errors.New("control record start-orders/"+so.OrderID+".json is damaged"), err)
	}
	return o, nil
}

func (p *project) readOrderTx(r *board.ReadTx, id string) (api.StartOrder, bool, error) {
	if !api.ValidIdentity(id) {
		return api.StartOrder{}, false, nil
	}
	so, found, err := r.GetStartOrder(id)
	if err != nil || !found {
		return api.StartOrder{}, false, err
	}
	o, err := startOrderFromStored(so)
	return o, true, err
}

func (p *project) readOrder(id string) (api.StartOrder, bool, error) {
	var o api.StartOrder
	var found bool
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		var e error
		o, found, e = p.readOrderTx(r, id)
		return e
	})
	return o, found, err
}

func (p *project) openOrdersTx(r *board.ReadTx) (map[string]api.StartOrder, error) {
	if p.openOrders != nil {
		return p.openOrders, nil
	}
	stored, err := r.ListStartOrders("", "")
	if err != nil {
		return nil, err
	}
	open := map[string]api.StartOrder{}
	for _, so := range stored {
		o, err := startOrderFromStored(so)
		if err != nil {
			return nil, err
		}
		if orderOpen(o) {
			open[o.ID] = o
		}
	}
	p.openOrders = open
	return open, nil
}

func (p *project) openOrdersLocked() (map[string]api.StartOrder, error) {
	if p.openOrders != nil {
		return p.openOrders, nil
	}
	var open map[string]api.StartOrder
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		var e error
		open, e = p.openOrdersTx(r)
		return e
	})
	return open, err
}

func (p *project) openOrdersOf(clientID string, shared bool) ([]api.StartOrder, error) {
	if err := p.lockBoard(); err != nil {
		return nil, err
	}
	defer p.unlockBoard()
	open, err := p.openOrdersLocked()
	if err != nil {
		return nil, err
	}
	var out []api.StartOrder
	for _, o := range open {
		if o.TargetClientID != clientID {
			continue
		}
		if !shared {
			participant, err := p.sharedOrderLocked(o)
			if err != nil {
				return nil, err
			}
			if participant {
				continue
			}
		}
		out = append(out, o)
	}
	return out, nil
}

type orderChange struct {
	prevState string
	order     api.StartOrder
}

type orderChanges []orderChange

func (c orderChanges) stage(tx *board.Tx) error {
	for _, item := range c {
		so, err := storedStartOrderFromAPI(item.order)
		if err != nil {
			return err
		}
		if err := tx.PutStartOrder(so); err != nil {
			return err
		}
	}
	return nil
}

func (c orderChanges) events(info api.Project, origin eventOrigin, actor string, at time.Time) ([]api.Event, error) {
	if len(c) == 0 {
		return nil, nil
	}
	events := make([]api.Event, 0, len(c))
	for _, item := range c {
		var ev api.Event
		var err error
		if item.prevState == "" {
			ev, err = newStartOrderCreatedEvent(info, item.order, origin, actor, at)
		} else {
			ev, err = newStartOrderChangedEvent(info, item.prevState, item.order, origin, actor, at)
		}
		if err != nil {
			return nil, err
		}
		events = append(events, ev)
	}
	return events, nil
}

func (p *project) orderPublished(changes orderChanges) {
	for _, item := range changes {
		o := item.order
		if p.openOrders != nil {
			if orderOpen(o) {
				p.openOrders[o.ID] = o
			} else {
				delete(p.openOrders, o.ID)
			}
		}
		reason := ""
		if o.Reason != nil {
			reason = o.Reason.Code
		}
		p.log().Info("start order changed", "order", o.ID, "task", o.TaskID, "state", o.State, "host", o.TargetHost, "generation", o.Generation, "reason", reason)
	}
	if len(changes) > 0 {
		p.server.hosts.notify()
	}
}

func (p *project) commitOrders(changes orderChanges, origin eventOrigin, actor string, after func(*board.Tx) error) error {
	err := p.writeTx(context.Background(), func(tx *board.Tx) error {
		if err := p.scheduleOrdersTx(tx, changes); err != nil {
			return err
		}
		if err := changes.stage(tx); err != nil {
			return err
		}
		events, err := changes.events(p.info, origin, actor, p.server.now())
		if err != nil {
			return err
		}
		if err := p.stageOutboxBatch(tx, events); err != nil {
			return err
		}
		if after != nil {
			return after(tx)
		}
		return nil
	})
	if err == nil {
		p.orderPublished(changes)
	}
	return err
}

func newOrderID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "so-" + hex.EncodeToString(b), nil
}

func refused(o api.StartOrder, message string) *api.Error {
	return apiError(api.CodeStartOrderRefused, "start order "+o.ID+" is "+o.State+": "+message)
}

func (p *project) orderTarget(req *api.NewStartOrder) (api.Task, hostRecord, *board.SuccessorStartIntent, bool, bool, error) {
	if !api.ValidHostName(req.Host) {
		return api.Task{}, hostRecord{}, nil, false, false, apiError(api.CodeInvalidRequest, "invalid host name")
	}
	if (req.Agent != "" && !api.ValidIdentity(req.Agent)) || (req.Launcher != "" && !api.ValidIdentity(req.Launcher)) {
		return api.Task{}, hostRecord{}, nil, false, false, apiError(api.CodeInvalidRequest, "invalid agent or launcher name")
	}
	if err := p.requireBoundForStartOrder(); err != nil {
		return api.Task{}, hostRecord{}, nil, false, false, err
	}
	task, err := p.show(req.TaskID)
	if err != nil {
		return api.Task{}, hostRecord{}, nil, false, false, err
	}
	if task.State != "todo" {
		return api.Task{}, hostRecord{}, nil, false, false, apiError(api.CodeTaskNotTodo, "task "+task.TaskID+" is in "+task.State+", not in todo")
	}
	host, found := p.server.hostByName(req.Host)
	if !found {
		return api.Task{}, hostRecord{}, nil, false, false, apiError(api.CodeHostUnknown, "no host named "+req.Host+" has sent a heartbeat to this server")
	}
	if err := p.decideAllowStartHost(host); err != nil {
		return api.Task{}, hostRecord{}, nil, false, false, err
	}
	var intent *board.SuccessorStartIntent
	var hasDeliveryPrereqs, needsHandoffProto bool
	err = p.readTx(context.Background(), func(r *board.ReadTx) error {
		snap, err := r.Snapshot(task.TaskID)
		if err != nil {
			return err
		}
		intent, hasDeliveryPrereqs, needsHandoffProto, err = p.checkStartOrderHandoffTx(r, snap, host, req)
		return err
	})
	if err != nil {
		return api.Task{}, hostRecord{}, nil, false, false, err
	}
	return task, host, intent, hasDeliveryPrereqs, needsHandoffProto, nil
}

func (p *project) createOrder(scope receiptScope, req api.NewStartOrder, requester string, peerProtocol int) outcome {
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	if peerProtocol > 0 && peerProtocol < api.FinishProtocolVersion {
		if err := p.readTx(context.Background(), func(r *board.ReadTx) error {
			return p.requireHandoffPeerTx(r, req.TaskID, peerProtocol)
		}); err != nil {
			return outcome{err: err}
		}
	}
	run := func() outcome {
		resolved := req
		task, host, intent, hasDeliveryPrereqs, needsHandoffProto, err := p.orderTarget(&resolved)
		if err != nil {
			return outcome{err: err}
		}
		shared := task.Flow != nil && task.Flow.Role != board.HandoffRoleStandalone
		minimum, requiredOrderProtocol := orderProtocols(shared, needsHandoffProto, hasDeliveryPrereqs)
		if peerProtocol > 0 && peerProtocol < minimum {
			return outcome{err: apiError(api.CodeProtocolIncompatible, "handoff start orders require protocol "+strconv.Itoa(minimum))}
		}
		now := p.server.now()
		if now.Sub(host.LastHeartbeat) >= api.HostOnlineWindow {
			return outcome{err: apiError(api.CodeHostOffline, "host "+host.Name+" sent its last heartbeat at "+host.LastHeartbeat.Format(time.RFC3339))}
		}
		if !host.Accepting || host.OrderProtocol < requiredOrderProtocol {
			return outcome{err: apiError(api.CodeHostUnsupported, "host "+host.Name+" does not take start orders")}
		}
		index := slices.IndexFunc(host.Projects, func(hp api.HostProject) bool { return hp.Project == p.info.Name })
		if index < 0 {
			return outcome{err: apiError(api.CodeHostProjectMissing, "host "+host.Name+" did not report project "+p.info.Name)}
		}
		reported := host.Projects[index]
		if resolved.Agent != "" && !slices.Contains(reported.Agents, resolved.Agent) {
			return outcome{err: apiError(api.CodeHostAgentUnavailable, "host "+host.Name+" did not report agent "+resolved.Agent)}
		}
		if resolved.Launcher == "auto" && !shared {
			if len(reported.Launchers) == 0 {
				return outcome{err: apiError(api.CodeHostLauncherUnavailable, "host "+host.Name+" reported no background launchers")}
			}
		} else if resolved.Launcher != "" && (!shared || resolved.Launcher != "foreground") && !slices.Contains(reported.Launchers, resolved.Launcher) {
			return outcome{err: apiError(api.CodeHostLauncherUnavailable, "host "+host.Name+" did not report launcher "+resolved.Launcher)}
		}
		open, err := p.openOrdersLocked()
		if err != nil {
			return outcome{err: err}
		}
		for _, o := range open {
			if o.TaskID == task.TaskID {
				return outcome{err: apiError(api.CodeStartOrderOpen, "task "+task.TaskID+" already has open start order "+o.ID)}
			}
		}
		id, err := newOrderID()
		if err != nil {
			return outcome{err: err}
		}
		isAuto := resolved.StartMode == api.StartModeAutoAdvance || resolved.AuthorizationID != "" || resolved.IntentDedupeKey != ""
		authID := ""
		intentKey := ""
		if isAuto {
			authID = resolved.AuthorizationID
			intentKey = resolved.IntentDedupeKey
			if intent != nil {
				if authID == "" {
					authID = intent.AuthorizationID
				}
				if intentKey == "" {
					intentKey = intent.DedupeKey
				}
			}
		}
		o := api.StartOrder{
			ID: id, ProjectID: p.info.ID, TaskID: task.TaskID, TargetClientID: host.ClientID, TargetHost: host.Name,
			Agent: resolved.Agent, Launcher: resolved.Launcher, RequesterClientID: requester,
			StartMode: resolved.StartMode, AuthorizationID: authID, IntentDedupeKey: intentKey, HandoffCheck: resolved.HandoffCheck,
			CreatedAt: now, UpdatedAt: now,
		}
		if !stepOrder(&o, startorder.Create{}, 0) {
			return outcome{err: apiError(api.CodeInternal, "the start order kernel refused a new order")}
		}
		o.ScheduleAttempt = resolved.ScheduleAttempt
		if o.ScheduleAttempt != 0 || o.AuthorizationID != "" {
			err = p.readTx(context.Background(), func(r *board.ReadTx) error {
				if err := p.checkScheduledOrderTx(r, o, peerProtocol, requester, true); err != nil {
					return err
				}
				if o.ScheduleAttempt != 0 {
					shared, err := r.IsHandoffParticipant(o.TaskID)
					if err != nil {
						return err
					}
					o.Shared = shared
					if shared && intent != nil && (o.HandoffCheck == nil || o.IntentDedupeKey != intent.DedupeKey) {
						return apiError(api.CodeStopWriteRequired, "scheduled successor requires stop-write evidence")
					}
				}
				return nil
			})
			if err != nil {
				return outcome{err: err}
			}
		}
		err = p.commitOrders(orderChanges{{order: o}}, scope.origin, scope.eventActor(requester), func(tx *board.Tx) error {
			if intent != nil && isAuto {
				updatedIntent := *intent
				updatedIntent.Status = board.IntentOrdered
				updatedIntent.StartOrderID = o.ID
				updatedIntent.UpdatedAt = now
				if err := tx.PutSuccessorStartIntent(updatedIntent); err != nil {
					return err
				}
				if iev, err := newHandoffIntentEvent(p.info, updatedIntent, scope.origin, scope.eventActor(requester), now); err != nil {
					return err
				} else if err := p.stageOutboxBatch(tx, []api.Event{iev}); err != nil {
					return err
				}
			}
			return p.stageOperationReceiptStatusTx(tx, scope, "start-order", req, http.StatusCreated, o)
		})
		return result(http.StatusCreated, o, err)
	}
	check := func() error {
		if !p.bindingIsLocal() {
			return nil
		}
		cp := req
		_, _, _, _, _, err := p.orderTarget(&cp)
		return err
	}
	return p.idempotentChecked(scope, "start-order", req, check, run, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) orderTransition(scope receiptScope, operation, id, fallbackActor string, request any, requireAccepting, requireHostProto bool, decide func(o *api.StartOrder) (event startorder.Event, applied bool, err error)) outcome {
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	o, found, err := p.readOrder(id)
	if err != nil {
		return outcome{err: err}
	}
	if !found {
		return outcome{err: apiError(api.CodeNotFound, "start order "+id+" does not exist")}
	}
	accepting, err := p.orderPeerAcceptingLocked(o, scope.peerProtocol, requireHostProto, fallbackActor)
	if err != nil {
		return outcome{err: err}
	}
	run := func() outcome {
		if requireAccepting && !accepting {
			return outcome{err: apiError(api.CodeHostUnsupported, "host does not support handoff start orders")}
		}
		if requireAccepting && o.ScheduleAttempt != 0 {
			if err := p.readTx(context.Background(), func(r *board.ReadTx) error {
				return p.checkScheduledOrderTx(r, o, scope.peerProtocol, fallbackActor, false)
			}); err != nil {
				return outcome{err: err}
			}
		}
		event, applied, err := decide(&o)
		if err != nil {
			return outcome{err: err}
		}
		if applied {
			return outcome{status: http.StatusOK, body: o}
		}
		before := o
		if !stepOrder(&o, event, 0) {
			if accept, ok := event.(startorder.Accept); ok && !accept.Target {
				return outcome{err: refused(before, "only its target host takes it")}
			}
			return outcome{err: refused(before, "the request does not apply")}
		}
		o.UpdatedAt = p.server.now()
		changes := orderChanges{{prevState: before.State, order: o}}
		actor := scope.eventActor(fallbackActor)
		err = p.commitOrders(changes, scope.origin, actor, func(tx *board.Tx) error {
			if err := p.recoverHandoffIntentsForOrdersTx(tx, changes, scope.origin, actor, o.UpdatedAt); err != nil {
				return err
			}
			return p.stageOperationReceiptTx(tx, scope, operation, request, o)
		})
		return result(http.StatusOK, o, err)
	}
	return p.idempotent(scope, operation, request, run, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) acceptOrder(scope receiptScope, id, clientID string) outcome {
	return p.orderTransition(scope, "start-order-accept:"+id, id, clientID, clientID, true, true, func(o *api.StartOrder) (startorder.Event, bool, error) {
		target := o.TargetClientID == clientID
		if target && startorder.RetryAccept(orderState(*o, 0), startOrderParams) {
			return nil, true, nil
		}
		return startorder.Accept{Target: target}, false, nil
	})
}

func (p *project) failOrder(scope receiptScope, id, clientID string, failure api.StartOrderFailure) outcome {
	return p.orderTransition(scope, "start-order-fail:"+id, id, clientID, failure, false, true, func(o *api.StartOrder) (startorder.Event, bool, error) {
		if !api.ValidIdentity(failure.Code) || len(failure.Message) > maxOrderReason {
			return nil, false, apiError(api.CodeInvalidRequest, "a failure needs an identity code and a message of at most 2000 bytes")
		}
		if o.TargetClientID != clientID {
			return nil, false, refused(*o, "only its target host reports its failure")
		}
		o.Reason = &api.OrderReason{Code: failure.Code, Message: singleLine(failure.Message)}
		return startorder.Fail{Target: true}, false, nil
	})
}

func (p *project) cancelOrder(scope receiptScope, id, clientID string) outcome {
	return p.orderTransition(scope, "start-order-cancel:"+id, id, clientID, clientID, false, false, func(o *api.StartOrder) (startorder.Event, bool, error) {
		if startorder.RetryCancel(orderState(*o, 0), startOrderParams) {
			return nil, true, nil
		}
		if !orderCancellable(*o) {
			return nil, false, refused(*o, "only a pending order or an accepted order no claim took yet can be cancelled")
		}
		o.Reason = &api.OrderReason{Code: api.OrderReasonCancelled, Message: "cancelled by client " + clientID}
		return startorder.Cancel{}, false, nil
	})
}

func singleLine(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

func (p *project) claimOrdersTx(r *board.ReadTx, task string, req api.ClaimRequest, gen uint64) (orderChanges, error) {
	now := p.server.now()
	var changes orderChanges
	if req.StartOrderID != "" {
		o, found, err := p.readOrderTx(r, req.StartOrderID)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, apiError(api.CodeStartOrderRefused, "start order "+req.StartOrderID+" does not exist")
		}
		before := o
		if !stepOrder(&o, startorder.Claim{Target: o.TargetClientID == req.ClientID, Task: o.TaskID == task, Gen: 1}, gen) {
			return nil, refused(before, "it does not allow this claim")
		}
		o.UpdatedAt = now
		changes = append(changes, orderChange{prevState: before.State, order: o})
	}
	open, err := p.openOrdersTx(r)
	if err != nil {
		return nil, err
	}
	for _, id := range slices.Sorted(maps.Keys(open)) {
		o := open[id]
		if o.TaskID != task || o.ID == req.StartOrderID {
			continue
		}
		prevState := o.State
		if stepOrder(&o, startorder.Preempt{}, 0) {
			o.Reason = &api.OrderReason{Code: api.OrderReasonAlreadyClaimed, Message: "task " + task + " was claimed by execution " + req.ExecutionID + " of client " + req.ClientID}
			o.UpdatedAt = now
			changes = append(changes, orderChange{prevState: prevState, order: o})
		}
	}
	return changes, nil
}

func (p *project) generationOrdersTx(r *board.ReadTx, orderID string, gen uint64, event startorder.Event, reason *api.OrderReason) (orderChanges, error) {
	if orderID == "" {
		return nil, nil
	}
	o, found, err := p.readOrderTx(r, orderID)
	if err != nil || !found {
		return nil, err
	}
	prevState := o.State
	if !stepOrder(&o, event, gen) {
		return nil, nil
	}
	o.Reason, o.UpdatedAt = reason, p.server.now()
	return orderChanges{{prevState: prevState, order: o}}, nil
}

func (p *project) confirmOrdersTx(r *board.ReadTx, claim claimRecord) (orderChanges, error) {
	return p.generationOrdersTx(r, claim.StartOrderID, claim.Generation, startorder.Confirm{Gen: 1}, nil)
}

func (p *project) rollbackOrdersTx(r *board.ReadTx, claim claimRecord) (orderChanges, error) {
	return p.generationOrdersTx(r, claim.StartOrderID, claim.Generation, startorder.Rollback{Gen: 1}, &api.OrderReason{Code: api.OrderReasonRolledBack, Message: "the start of generation " + strconv.FormatUint(claim.Generation, 10) + " failed and returned the card to todo"})
}

func (p *project) supersedeOrdersTx(r *board.ReadTx, claim claimRecord, how string) (orderChanges, error) {
	return p.generationOrdersTx(r, claim.StartOrderID, claim.Generation, startorder.Supersede{Gen: 1}, &api.OrderReason{Code: api.OrderReasonSuperseded, Message: "the claim of generation " + strconv.FormatUint(claim.Generation, 10) + " ended by " + how + " before its start was confirmed"})
}

func (p *project) orderDecorator(changes orderChanges, collector *outboxCollector, origin eventOrigin, actor string) func(*board.Tx, *api.Task) error {
	return func(tx *board.Tx, task *api.Task) error {
		for i := range changes {
			if changes[i].order.State == api.StartOrderStarted {
				changes[i].order.Window = board.MetadataFrom(task.Text, board.FieldWindow)
			}
		}
		if err := changes.stage(tx); err != nil {
			return err
		}
		if err := p.scheduleOrdersTx(tx, changes); err != nil {
			return err
		}
		if collector != nil && len(changes) > 0 {
			events, err := changes.events(p.info, origin, actor, p.server.now())
			if err != nil {
				return err
			}
			collector.add(events...)
		}
		return nil
	}
}

func (p *project) sweepOrders() error {
	shouldRefresh, err := p.sweepOpenOrders()
	if shouldRefresh {
		p.refreshSchedules()
	}
	return err
}

func (p *project) sweepOpenOrders() (bool, error) {
	if err := p.lockBoard(); err != nil {
		return false, err
	}
	defer p.unlockBoard()
	open, err := p.openOrdersLocked()
	if err != nil {
		return false, err
	}
	now := p.server.now()
	var changes orderChanges
	for _, id := range slices.Sorted(maps.Keys(open)) {
		o := open[id]
		prevState := o.State
		var reason *api.OrderReason
		if o.ScheduleAttempt != 0 && orderCancellable(o) {
			var blocked string
			err := p.readTx(context.Background(), func(r *board.ReadTx) error {
				a, ok, err := r.GetStartAuthorization(o.AuthorizationID)
				if err != nil {
					return err
				}
				c, found := a.BindingFor(o.TaskID)
				if !ok || !found || a.Schedule[o.TaskID].OrderID != o.ID {
					return apiError(api.CodeStartOrderRefused, "scheduled order lost its authorization")
				}
				if st := a.Schedule[o.TaskID]; st.State == board.ScheduleBlocked {
					blocked = st.Reason
				} else if state, reason := p.scheduleGate(r, a, c, now); state == board.ScheduleBlocked {
					blocked = reason
				}
				return nil
			})
			if err != nil {
				return true, err
			}
			if blocked != "" && stepOrder(&o, cancelOrderEvent(), 0) {
				o.UpdatedAt = now
				o.Reason = &api.OrderReason{Code: api.OrderReasonCancelled, Message: blocked}
				changes = append(changes, orderChange{prevState: prevState, order: o})
				continue
			}
		}
		switch {
		case stepOrder(&o, startorder.Expire{Due: now.Sub(o.CreatedAt) >= api.StartOrderAcceptWindow}, 0):
			reason = &api.OrderReason{Code: api.OrderReasonExpired, Message: "host " + o.TargetHost + " did not take the order within " + api.StartOrderAcceptWindow.String()}
		case stepOrder(&o, startorder.HostLost{Lost: p.hostLost(o.TargetClientID, now)}, 0):
			reason = &api.OrderReason{Code: api.OrderReasonHostLost, Message: "host " + o.TargetHost + " sent no heartbeat within " + api.HostOnlineWindow.String() + " before it claimed the card"}
		default:
			continue
		}
		o.Reason, o.UpdatedAt = reason, now
		changes = append(changes, orderChange{prevState: prevState, order: o})
	}
	if len(changes) == 0 {
		return true, nil
	}
	return true, p.commitOrders(changes, serverEventOrigin, "server", func(tx *board.Tx) error {
		return p.recoverHandoffIntentsForOrdersTx(tx, changes, serverEventOrigin, "server", now)
	})
}

func (p *project) hostLost(clientID string, now time.Time) bool {
	host, found := p.server.hostByClient(clientID)
	return !found || now.Sub(host.LastHeartbeat) >= api.HostOnlineWindow
}

func (s *Server) sweepStartOrders() {
	s.sweepOfflineHosts()
	s.mu.Lock()
	projects := slices.Collect(maps.Values(s.projects))
	s.mu.Unlock()
	for _, p := range projects {
		if err := p.sweepOrders(); err != nil && !s.closing.Load() {
			s.log.Error("start order sweep failed", "project", p.info.ID, "error", err)
		}
	}
}

func (s *Server) runStartOrderSweeps() {
	defer s.sweepWorkers.Done()
	ticker := time.NewTicker(startOrderSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.shutdown.Done():
			return
		case <-ticker.C:
			s.sweepStartOrders()
		}
	}
}

func (s *Server) startOrderRoutes(mux *routeTable) {
	s.projectRoute(mux, "POST "+api.StartOrdersRoute, func(p *project, r *http.Request) outcome {
		var req api.NewStartOrder
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		return p.createOrder(scopeOf(r), req, r.Header.Get(api.HeaderClientID), peerProtocolOf(r))
	})
	s.projectRoute(mux, "GET "+api.StartOrderRoute, func(p *project, r *http.Request) outcome {
		o, found, err := p.readOrder(r.PathValue("order"))
		if err == nil && !found {
			err = apiError(api.CodeNotFound, "start order "+r.PathValue("order")+" does not exist")
		}
		if err == nil && peerProtocolOf(r) < api.FinishProtocolVersion {
			err = p.readTx(r.Context(), func(rd *board.ReadTx) error {
				return p.requireHandoffPeerTx(rd, o.TaskID, peerProtocolOf(r))
			})
		}
		return result(http.StatusOK, o, err)
	})
	client := func(r *http.Request) (string, error) {
		id := r.Header.Get(api.HeaderClientID)
		if !api.ValidIdentity(id) {
			return "", apiError(api.CodeInvalidRequest, "the client ID header is required")
		}
		return id, nil
	}
	s.projectRoute(mux, "POST "+api.StartOrderRoute+"/accept", func(p *project, r *http.Request) outcome {
		id, err := client(r)
		if err != nil {
			return outcome{err: err}
		}
		return p.acceptOrder(scopeOf(r), r.PathValue("order"), id)
	})
	s.projectRoute(mux, "POST "+api.StartOrderRoute+"/fail", func(p *project, r *http.Request) outcome {
		id, err := client(r)
		if err != nil {
			return outcome{err: err}
		}
		var failure api.StartOrderFailure
		if err := decode(r, &failure); err != nil {
			return outcome{err: err}
		}
		return p.failOrder(scopeOf(r), r.PathValue("order"), id, failure)
	})
	s.projectRoute(mux, "POST "+api.StartOrderRoute+"/cancel", func(p *project, r *http.Request) outcome {
		id, err := client(r)
		if err != nil {
			return outcome{err: err}
		}
		return p.cancelOrder(scopeOf(r), r.PathValue("order"), id)
	})
}
