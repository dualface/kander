package liveness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"reflect"
	"slices"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

const (
	defaultRefresh              = 1.0
	defaultHeartbeat            = 900.0
	policyRefreshTimeout        = 15 * time.Second
	policyRefreshFailed         = "project_policy_refresh_failed"
	subscriptionContentionLimit = 30 * time.Second
	transactionPendingCode      = "board.transaction_pending"
)

var readSubscriptionFacts = (*subscription).readContext

type subscribeOptions struct {
	Group     string
	Members   []string
	Watch     []string
	Refresh   float64
	Heartbeat float64
	Follow    bool
}

type changeEvent struct {
	From   string `json:"from"`
	TaskID string `json:"task_id"`
	To     string `json:"to"`
}

type livenessJSON struct {
	Agent            string              `json:"agent"`
	Status           string              `json:"status"`
	Channel          string              `json:"channel"`
	Detail           string              `json:"detail"`
	ObservedAt       *time.Time          `json:"observed_at,omitempty"`
	AgeSeconds       float64             `json:"age_seconds"`
	RuntimeState     string              `json:"runtime_state"`
	ObservationValid bool                `json:"observation_valid"`
	Identity         ObservationIdentity `json:"identity"`
	Revision         uint64              `json:"revision"`
	CollectionState  string              `json:"collection_state"`
	Collecting       bool                `json:"collecting"`
	Stale            bool                `json:"stale"`
	NewWindow        string              `json:"new_window,omitempty"`
}

type groupEvent struct {
	Flows                  map[string]*api.TaskFlow          `json:"flows,omitempty"`
	Coordinators           map[string]api.CoordinatorSummary `json:"coordinators,omitempty"`
	Claims                 map[string]*api.ClaimView         `json:"claims,omitempty"`
	Cursor                 string                            `json:"cursor,omitempty"`
	Dispatches             map[string]dispatchJSON           `json:"dispatches,omitempty"`
	Attention              []string                          `json:"attention,omitempty"`
	Blocked                map[string]string                 `json:"blocked,omitempty"`
	SchemaVersion          int                               `json:"schema_version"`
	SubscriptionID         string                            `json:"subscription_id"`
	Seq                    uint64                            `json:"seq"`
	ObservedAt             time.Time                         `json:"observed_at"`
	TaskRevisions          map[string]uint64                 `json:"task_revisions"`
	Updated                []string                          `json:"updated,omitempty"`
	WatchReferences        []string                          `json:"watch_references,omitempty"`
	MembershipVersions     map[string]string                 `json:"membership_versions,omitempty"`
	Memberships            map[string][]string               `json:"memberships,omitempty"`
	MembershipComplete     bool                              `json:"membership_complete"`
	ReconciliationRequired bool                              `json:"reconciliation_required"`
	ReadStatus             string                            `json:"read_status"`
	Detail                 string                            `json:"detail,omitempty"`
	Removed                []string                          `json:"removed,omitempty"`
	Event                  string                            `json:"event"`
	GroupID                string                            `json:"group_id"`
	Tasks                  map[string]string                 `json:"tasks"`
	Changed                []changeEvent                     `json:"changed,omitempty"`
	Watched                []string                          `json:"watched,omitempty"`
	Liveness               map[string]livenessJSON           `json:"liveness,omitempty"`
	PolicyRevision         *uint64                           `json:"policy_revision,omitempty"`
	StartOrders            []startOrderJSON                  `json:"start_orders,omitempty"`
}

type startOrderJSON struct {
	OrderID string `json:"order_id"`
	TaskID  string `json:"task_id"`
	State   string `json:"state"`
}

var nowFn = time.Now

func subscriptionInterval(seconds float64) (time.Duration, bool) {
	nanoseconds := seconds * float64(time.Second)
	if math.IsNaN(nanoseconds) || nanoseconds < 1 || nanoseconds >= float64(math.MaxInt64) {
		return 0, false
	}
	return time.Duration(nanoseconds), true
}

func validInterval(seconds float64) bool {
	_, valid := subscriptionInterval(seconds)
	return valid
}

func NewSubscribeCommand() *cobra.Command {
	return command.Streaming(command.RequireProject(newSubscribeCommand(runSubscribe)))
}

func newSubscribeCommand(run func(subscribeOptions) int) *cobra.Command {
	opts := subscribeOptions{}
	c := &cobra.Command{
		Use: "subscribe [<task-group> <task-id>...]",
		Args: func(c *cobra.Command, args []string) error {
			if len(args) == 0 && len(opts.Watch) > 0 {
				return nil
			}
			return command.Args(2, -1)(c, args)
		},
	}
	c.RunE = func(_ *cobra.Command, args []string) error {
		if len(args) > 0 {
			opts.Group, opts.Members = args[0], args[1:]
		}
		return command.Exit(run(opts))
	}
	command.Float(c.Flags(), &opts.Refresh, "refresh", defaultRefresh, validInterval, "", "liveness.refresh_interval_must_be_greater_than_0")
	command.Float(c.Flags(), &opts.Heartbeat, "heartbeat", defaultHeartbeat, validInterval, "", "liveness.heartbeat_interval_must_be_greater_than_0")
	c.Flags().StringArrayVar(&opts.Watch, "watch", nil, "")
	c.Flags().BoolVar(&opts.Follow, "follow", false, "")
	return c
}

func uniqueStrings(values []string) bool {
	seen := map[string]struct{}{}
	for _, value := range values {
		if _, ok := seen[value]; ok {
			return false
		}
		seen[value] = struct{}{}
	}
	return true
}

func emitEvent(w io.Writer, payload groupEvent) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}

func subscribeContext(ctx context.Context, root string, opts subscribeOptions, w io.Writer, service *remote.Session) (result error) {
	refresh, valid := subscriptionInterval(opts.Refresh)
	if !valid {
		return fmt.Errorf("%s", t("liveness.refresh_interval_must_be_greater_than_0"))
	}
	heartbeat, valid := subscriptionInterval(opts.Heartbeat)
	if !valid {
		return fmt.Errorf("%s", t("liveness.heartbeat_interval_must_be_greater_than_0"))
	}
	session, err := newSubscription(opts)
	if err != nil {
		return err
	}
	session.service = service
	writer, cleanup, err := subscriptionWriter(w)
	if err != nil {
		return err
	}
	defer func() {
		if cleanupErr := cleanup(); cleanupErr != nil {
			result = errors.Join(result, cleanupErr)
		}
	}()
	output := newSubscriptionOutput(ctx, writer)
	probes := newSubscriptionProbes(ctx)
	defer func() { probes.finish(); result = subscriptionResult(ctx, result, output.finish()) }()
	session.probes = probes
	session.heartbeat = heartbeat
	w = output
	snapshot, err := session.readTolerant(ctx, root, refresh, w, output)
	if err != nil {
		return err
	}
	if err := session.emit(w, "snapshot", snapshot, nil, nil, nil); err != nil {
		return err
	}
	probes.start(snapshot)
	session.recordOverdueBaseline(snapshot)
	if _, err := session.dispatchAttention(w, snapshot, false); err != nil {
		return err
	}
	heartbeatDue := nowFn().Add(heartbeat)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-output.done:
			return output.err
		default:
		}
		heartbeatRemaining := heartbeatDue.Sub(nowFn())
		wait := refresh
		if heartbeatRemaining < wait {
			if heartbeatRemaining < 0 {
				wait = 0
			} else {
				wait = heartbeatRemaining
			}
		}
		wait = session.dispatchWait(snapshot, nowFn(), wait)
		probeCompleted := false
		reset := false
		readPolicy, announced := false, uint64(0)
		var orders []startOrderJSON
		timerWait := wait
		if service != nil {
			timerWait = 0
		}
		timer := time.NewTimer(timerWait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-output.done:
			timer.Stop()
			return output.err
		case batch := <-probes.results:
			timer.Stop()
			probes.accept(batch)
			if len(session.attention) == 0 {
				continue
			}
			probeCompleted = true
		case <-timer.C:
			if service != nil {
				cursor := session.pageCursor
				if cursor == "" {
					cursor = session.cursor
				}
				page, err := service.Project.Events(output.ctx, cursor, min(wait, time.Minute))
				if err != nil {
					return session.unavailable(w, snapshot, err)
				}
				session.pageCursor = page.Cursor
				if page.Reset {
					session.reconciliation = true
					reset = true
				}
				for _, e := range page.Events {
					if e.Kind == api.EventStartOrderChanged {
						orders = append(orders, startOrderJSON{OrderID: e.OrderID, TaskID: e.TaskID, State: e.State})
					}
				}
				announced, readPolicy = session.policyAnnounced(page)
				readPolicy = readPolicy || page.Reset
			}
		}
		current, err := session.readTolerant(ctx, root, refresh, w, output)
		if err != nil {
			return err
		}
		if service != nil {
			probes.start(current)
		}
		woke := false
		if reset {
			if err := session.emit(w, "snapshot-reset", current, nil, nil, nil); err != nil {
				return err
			}
			woke = true
		}
		if readPolicy {
			changed, err := session.refreshPolicy(output.ctx, w, current, announced)
			if err != nil {
				return err
			}
			woke = woke || changed
		}

		var changed []changeEvent
		var updated []string
		for _, taskID := range current.monitored {
			if previous, ok := snapshot.states[taskID]; ok {
				if current.states[taskID] != previous {
					changed = append(changed, changeEvent{From: previous, TaskID: taskID, To: current.states[taskID]})
				}
				if current.revisions[taskID] != snapshot.revisions[taskID] || !reflect.DeepEqual(snapshot.flows[taskID], current.flows[taskID]) {
					updated = append(updated, taskID)
				}
			}
		}
		if membershipChanged(snapshot, current) {
			removed := removedMembers(snapshot, current)
			if len(removed) > 0 {
				session.reconciliation = true
			}
			if err := session.emit(w, "membership-change", current, nil, nil, removed); err != nil {
				return err
			}
			woke = true
		}
		if len(changed) > 0 {
			if err := session.emit(w, "state-change", current, changed, updated, nil); err != nil {
				return err
			}
			woke = true
		} else if len(updated) > 0 {
			if err := session.emit(w, "task-update", current, nil, updated, nil); err != nil {
				return err
			}
			woke = true
		}
		if changed, takenOver := changedCoordinators(snapshot, current); changed {
			session.reconciliation = session.reconciliation || takenOver
			if err := session.emit(w, "coordinator-change", current, nil, nil, nil); err != nil {
				return err
			}
			woke = true
		}
		if ids := changedClaims(snapshot, current); len(ids) > 0 {
			if err := session.emit(w, "claim-change", current, nil, ids, nil); err != nil {
				return err
			}
			woke = true
		}
		if !maps.Equal(snapshot.blocked, current.blocked) {
			if err := session.emit(w, "member-blocked", current, nil, nil, nil); err != nil {
				return err
			}
			woke = true
		}
		if monitoredOrders := ordersOf(orders, current.monitored); len(monitoredOrders) > 0 {
			if err := session.emitStartOrders(w, current, monitoredOrders); err != nil {
				return err
			}
			woke = true
		}
		attentionWoke, err := session.dispatchAttention(w, current, probeCompleted)
		if err != nil {
			return err
		}
		woke = woke || attentionWoke
		snapshot = current
		if !nowFn().Before(heartbeatDue) {
			if err := session.emit(w, "heartbeat", current, nil, nil, nil); err != nil {
				return err
			}
			woke = true
			probes.start(current)
			heartbeatDue = nowFn().Add(heartbeat)
		}
		if woke && !opts.Follow {
			return nil
		}
	}
}

func writeSubscriptionDiagnostic(w io.Writer, message string) error {
	return writeSubscriptionDiagnosticContext(context.Background(), w, message)
}

func writeSubscriptionDiagnosticContext(parent context.Context, w io.Writer, message string) error {
	writer, cleanup, err := subscriptionWriter(w)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, subscriptionWriteTimeout)
	defer cancel()
	data := []byte(message + "\n")
	n, err := writer.WriteContext(ctx, data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	return errors.Join(err, cleanup())
}

func bindStreamNotices(ctx context.Context) (restore func()) {
	return command.SetStreamLineWriter(func(line string) error {
		return writeSubscriptionDiagnosticContext(ctx, os.Stderr, line)
	})
}

func runSubscribe(opts subscribeOptions) int {
	fail := func(err error) int {
		_ = writeSubscriptionDiagnostic(os.Stderr, command.ErrorLine(err))
		return command.FailReported(err)
	}
	if _, err := config.Load(false); err != nil {
		return fail(err)
	}
	cfg, err := config.Effective(nil)
	if err != nil {
		return fail(err)
	}
	if err := remote.RequireBinding(cfg); err != nil {
		return fail(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	ctx, cancel := subscriptionSignalContext()
	defer cancel()
	defer bindStreamNotices(ctx)()
	service, err := remote.Open(ctx, cfg, cwd)
	if err == nil {
		err = subscribeContext(ctx, service.Location(""), opts, os.Stdout, service)
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		return fail(err)
	}
	return 0
}

func ordersOf(orders []startOrderJSON, monitored []string) []startOrderJSON {
	var out []startOrderJSON
	for _, o := range orders {
		if slices.Contains(monitored, o.TaskID) {
			out = append(out, o)
		}
	}
	return out
}

func (s *subscription) policyAnnounced(page api.EventPage) (uint64, bool) {
	announced := uint64(0)
	if s.service.PolicyAnnounced(page.PolicyEpoch, page.PolicyRevision) {
		announced = page.PolicyRevision
	}
	known := s.service.PolicyRevision()
	for _, e := range page.Events {
		if e.Kind == api.EventProjectPolicyChanged && e.Revision > known && e.Revision > announced {
			announced = e.Revision
		}
	}
	return announced, announced > 0
}

func (s *subscription) refreshPolicy(ctx context.Context, w io.Writer, facts subscriptionFacts, announced uint64) (bool, error) {
	before := s.service.CurrentPolicy()
	readCtx, cancel := context.WithTimeout(ctx, policyRefreshTimeout)
	err := s.service.RefreshPolicy(readCtx)
	cancel()
	revision := announced
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		command.Notify(policyRefreshFailed, t("liveness.policy_refresh_failed", err.Error()))
		if announced == 0 {
			return false, nil
		}
	} else {
		after := s.service.CurrentPolicy()
		if after.Epoch == before.Epoch && after.Revision == before.Revision {
			return false, nil
		}
		revision = after.Revision
	}
	payload := s.payload("policy-change", facts)
	payload.PolicyRevision = &revision
	if err := emitEvent(w, payload); err != nil {
		return false, err
	}
	s.last = facts
	return true, nil
}

func subscriptionReadStatus(err error) string {
	var refusal *api.Error
	if errors.As(err, &refusal) && refusal.Code == api.CodeNotReady && refusal.BoardCode == transactionPendingCode {
		return "recoverable"
	}
	return board.SnapshotReadStatus(err)
}

func (s *subscription) readTolerant(ctx context.Context, root string, refresh time.Duration, w io.Writer, output *subscriptionOutputQueue) (subscriptionFacts, error) {
	var unavailableSince time.Time
	for {
		facts, err := readSubscriptionFacts(s, ctx, root)
		if err == nil {
			return facts, nil
		}
		tolerated := ctx.Err() == nil &&
			(errors.Is(err, context.DeadlineExceeded) || subscriptionReadStatus(err) == "recoverable")
		if !tolerated {
			return facts, s.unavailable(w, facts, err)
		}
		now := nowFn()
		if unavailableSince.IsZero() {
			unavailableSince = now
		}
		if now.Sub(unavailableSince) >= subscriptionContentionLimit {
			return facts, s.unavailable(w, facts, err)
		}
		if err := waitContentionRetry(ctx, refresh, output); err != nil {
			return facts, err
		}
	}
}

func waitContentionRetry(ctx context.Context, refresh time.Duration, output *subscriptionOutputQueue) error {
	timer := time.NewTimer(refresh)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-output.done:
		return output.err
	case <-timer.C:
		return nil
	}
}
