package liveness

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/remote"
)

const subscriptionReadTimeout = 2 * time.Second

type subscriptionFacts struct {
	flows map[string]*api.TaskFlow

	claims    map[string]*api.ClaimView
	cursor    string
	serverNow time.Time
	scanned   board.Board
	states    map[string]string
	revisions map[string]uint64

	watched   []string
	monitored []string

	observedAt time.Time
}

type subscription struct {
	service        *remote.Session
	cursor         string
	pageCursor     string
	opts           subscribeOptions
	id             string
	seq            uint64
	reconciliation bool
	last           subscriptionFacts

	probes    *subscriptionProbes
	heartbeat time.Duration
}

func newSubscription(opts subscribeOptions) (*subscription, error) {
	if len(opts.Watch) == 0 {
		return nil, fmt.Errorf("%s", t("liveness.subscription_members_required"))
	}
	opts.Watch = slices.Clone(opts.Watch)
	session := &subscription{opts: opts}
	for i, value := range opts.Watch {
		id, err := board.NormalizeTaskID(value)
		if err != nil {
			return nil, err
		}
		session.opts.Watch[i] = id
	}
	if !uniqueStrings(session.opts.Watch) {
		return nil, fmt.Errorf("%s", t("liveness.watched_task_ids_must_not_be_repeated", "--watch"))
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	session.id = hex.EncodeToString(id[:])
	return session, nil
}

func (s *subscription) readContext(ctx context.Context, _ string) (facts subscriptionFacts, err error) {
	if s.service == nil {
		return facts, fmt.Errorf("service session required")
	}
	return s.readRemote(ctx)
}

func (s *subscription) expandFacts(facts subscriptionFacts) (subscriptionFacts, error) {
	facts.states = map[string]string{}
	facts.revisions = map[string]uint64{}
	if len(facts.scanned.Problems) > 0 {
		return facts, fmt.Errorf("%s", facts.scanned.Problems[0].Message)
	}
	facts.watched = slices.Clone(s.opts.Watch)
	slices.Sort(facts.watched)
	facts.monitored = facts.watched
	for _, id := range facts.monitored {
		if _, err := facts.scanned.Document(id); err != nil {
			return facts, err
		}
		facts.states[id] = facts.scanned.Entries[id].State
		revision, err := facts.scanned.Revision(id)
		if err != nil {
			return facts, err
		}
		facts.revisions[id] = revision
	}
	return facts, nil
}
func (f subscriptionFacts) needsProbe(id string) bool {
	return f.states[id] == "working"
}
func (s *subscription) payload(event string, facts subscriptionFacts) subscriptionEvent {
	s.seq++
	return subscriptionEvent{
		SchemaVersion: 1, SubscriptionID: s.id, Seq: s.seq, ObservedAt: facts.observedAt,
		Claims: facts.claims, Flows: facts.flows, Cursor: facts.cursor,
		Event: event, Tasks: facts.states, TaskRevisions: facts.revisions,
		Watched: facts.watched, WatchReferences: s.opts.Watch,
		MembershipComplete:     true,
		ReconciliationRequired: s.reconciliation, ReadStatus: "committed",
	}
}

func (s *subscription) emit(w io.Writer, event string, facts subscriptionFacts, changed []changeEvent, updated, removed []string) error {
	payload := s.payload(event, facts)
	payload.Changed = changed
	payload.Updated = updated
	payload.Removed = removed
	if event == "heartbeat" {
		payload.Liveness = s.probes.liveness(facts, s.heartbeat)
	}
	if err := emitEvent(w, payload); err != nil {
		return err
	}
	s.last = facts
	return nil
}

func (s *subscription) emitStartOrders(w io.Writer, facts subscriptionFacts, orders []startOrderJSON) error {
	payload := s.payload("start-order-change", facts)
	payload.StartOrders = orders
	for _, o := range orders {
		if !slices.Contains(payload.Updated, o.TaskID) {
			payload.Updated = append(payload.Updated, o.TaskID)
		}
	}
	if err := emitEvent(w, payload); err != nil {
		return err
	}
	s.last = facts
	return nil
}

func (s *subscription) unavailable(w io.Writer, facts subscriptionFacts, cause error) error {
	observed := facts.observedAt
	facts = s.last
	if facts.states == nil {
		facts.states = map[string]string{}
		facts.revisions = map[string]uint64{}
	}
	facts.observedAt = observed
	event := "read-error"
	status := subscriptionReadStatus(cause)
	if status == "invalid" {
		event = "membership-unknown"
	}
	payload := s.payload(event, facts)
	payload.ReadStatus = status
	payload.MembershipComplete = false
	payload.ReconciliationRequired = true
	payload.Detail = t("liveness.subscription_facts_unavailable", cause.Error())
	if err := emitEvent(w, payload); err != nil {
		return err
	}
	return cause
}
