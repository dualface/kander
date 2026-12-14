package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

type eventOriginKey struct{}

// eventOrigin holds the validated Kander-Event-Source and Kander-Event-Hop
// headers for one request or background server sweep.
type eventOrigin struct {
	source string
	hop    int
}

var (
	defaultAPIOrigin  = eventOrigin{source: "api", hop: 0}
	serverEventOrigin = eventOrigin{source: "server", hop: 0}
)

var (
	pendingPolicyEventFile   = filepath.Join("control", "pending-policy-event.json")
	pendingBindingEventFile  = filepath.Join("control", "pending-binding-event.json")
	pendingRegisterEventFile = filepath.Join("control", "pending-register-event.json")
)

type registerMeta struct {
	ctx      context.Context
	clientID string
}

func extractRegisterMeta(meta []registerMeta) (context.Context, string) {
	if len(meta) == 0 {
		return context.Background(), ""
	}
	ctx := meta[0].ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return ctx, meta[0].clientID
}

func (p *project) emitProjectRegistered(meta []registerMeta, info api.Project) {
	ctx, clientID := extractRegisterMeta(meta)
	ev, err := newProjectRegisteredEvent(info, eventOriginOf(ctx), resolveEventActor(ctx, clientID), info.CreatedAt)
	if err != nil {
		p.log().Error("build project registered event", "error", err)
		return
	}
	p.emitPendingControlEvent(pendingRegisterEventFile, eventstore.Record{
		OutboxID: info.ID + ":register:1",
		Event:    ev,
	})
}

func (p *project) emitProjectFirstBound(meta []registerMeta, bindingRev uint64, binding string) {
	ctx, clientID := extractRegisterMeta(meta)
	ev, err := newProjectReboundEvent(p.info, bindingRev, "", binding, eventOriginOf(ctx), resolveEventActor(ctx, clientID), p.server.now())
	if err != nil {
		p.log().Error("build project first-bound event", "error", err)
		return
	}
	p.emitPendingControlEvent(pendingBindingEventFile, eventstore.Record{
		OutboxID: fmt.Sprintf("%s:binding:first:%d", p.info.ID, bindingRev),
		Event:    ev,
	})
}

// nonMutatingDomainRoutes lists POST routes registered through s.domain that
// are read-only queries or admin routes and must NOT be gated by event
// provenance/hop headers.
var nonMutatingDomainRoutes = map[string]bool{
	"POST /api/v1/projects/{project}/reviews/members":      true,
	"POST /api/v1/projects/{project}/check":                true,
	"POST /api/v1/projects/{project}/snapshot":             true,
	"POST /api/v1/projects/{project}/groups/{group}/facts": true,
	"POST /api/v1/projects/{project}/issues/results/view":  true,
	"POST /api/v1/server/import":                           true,
	"POST /api/v1/server/gc":                               true,
}

func requiresEventProvenance(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return false
	}
	if nonMutatingDomainRoutes[r.Pattern] {
		return false
	}
	if r.Pattern == "POST /api/v1/projects/{project}/reviews/actions/{action}" && r.PathValue("action") == "resolution-facts" {
		return false
	}
	return true
}

func parseEventOrigin(r *http.Request) (eventOrigin, *api.Error) {
	source := r.Header.Get(api.HeaderEventSource)
	if source == "" {
		source = "api"
	} else if !api.ValidIdentity(source) {
		return eventOrigin{}, apiError(api.CodeInvalidRequest, api.HeaderEventSource+" header must be a valid identity")
	}
	hop := 0
	if raw := r.Header.Get(api.HeaderEventHop); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 || strconv.FormatInt(parsed, 10) != raw {
			return eventOrigin{}, apiError(api.CodeInvalidRequest, api.HeaderEventHop+" header must be a non-negative integer")
		}
		if parsed > api.MaxEventHop {
			return eventOrigin{}, apiError(api.CodeEventHopLimit, fmt.Sprintf("%s %d exceeds maximum %d", api.HeaderEventHop, parsed, api.MaxEventHop))
		}
		hop = int(parsed)
	}
	return eventOrigin{source: source, hop: hop}, nil
}

func withEventOrigin(r *http.Request, origin eventOrigin) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), eventOriginKey{}, origin))
}

func eventOriginOf(ctx context.Context) eventOrigin {
	if ctx != nil {
		if origin, ok := ctx.Value(eventOriginKey{}).(eventOrigin); ok && origin.source != "" {
			return origin
		}
	}
	return defaultAPIOrigin
}

// resolveEventActor returns the host-attributed caller unconditionally when
// Hooks.Attribution reported one; otherwise it falls back to fallback.
func resolveEventActor(ctx context.Context, fallback string) string {
	if ctx != nil {
		if caller, ok := ctx.Value(attributionKey{}).(callerAttribution); ok && caller.found {
			return caller.value
		}
	}
	return strings.TrimSpace(fallback)
}

// stagedOutboxBatch is written inside serviceGroup/outbox/<opID>.json within
// the same board redo transaction as the domain mutation.
type stagedOutboxBatch struct {
	OpID   string      `json:"op_id"`
	Events []api.Event `json:"events"`
}

// outboxCollector accumulates domain events across compound transaction hooks
// and flushes them as a single ordered outbox file inside TransactionExtension.After.
type outboxCollector struct {
	events []api.Event
}

func (c *outboxCollector) add(events ...api.Event) {
	c.events = append(c.events, events...)
}

func (c *outboxCollector) stage(tx *board.Transaction) error {
	if c == nil || len(c.events) == 0 {
		return nil
	}
	return stageOutboxBatch(tx, c.events)
}

func outboxFileRel(opID string) string {
	return "outbox/" + opID + ".json"
}

func outboxBoardPrefix() string {
	return strings.TrimPrefix(filepath.ToSlash(servicePath("outbox"))+"/", "board/")
}

func stageOutboxBatch(tx *board.Transaction, events []api.Event) error {
	if len(events) == 0 {
		return nil
	}
	for i := range events {
		if err := validateStagedEvent(events[i]); err != nil {
			return err
		}
	}
	opID := tx.OperationID()
	if opID == "" {
		return apiError(api.CodeInternal, "board transaction has no operation ID for outbox")
	}
	return stageJSON(tx, outboxFileRel(opID), stagedOutboxBatch{
		OpID:   opID,
		Events: events,
	})
}

func validateStagedEvent(ev api.Event) error {
	if strings.TrimSpace(ev.Kind) == "" {
		return apiError(api.CodeInternal, "staged event missing kind")
	}
	if !api.ValidEventType(ev.Type) {
		return apiError(api.CodeInternal, "staged event has invalid type "+ev.Type)
	}
	if len(ev.Data) > api.MaxEventDataBytes {
		return apiError(api.CodeInternal, fmt.Sprintf("staged event data exceeds %d bytes", api.MaxEventDataBytes))
	}
	return nil
}

// marshalEventData encodes payload as a compact JSON object bounded by
// api.MaxEventDataBytes.
func marshalEventData(payload any) (json.RawMessage, error) {
	if payload == nil {
		return json.RawMessage("{}"), nil
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var compact bytes.Buffer
	compact.Grow(len(raw))
	if err := json.Compact(&compact, raw); err != nil {
		return nil, err
	}
	out := compact.Bytes()
	if len(out) > api.MaxEventDataBytes {
		return nil, apiError(api.CodeInternal, fmt.Sprintf("event data size %d exceeds %d bytes", len(out), api.MaxEventDataBytes))
	}
	return json.RawMessage(out), nil
}

// compactMemberIDs deduplicates, sorts, and truncates IDs to api.MaxEventMemberIDs.
func compactMemberIDs(ids []string) (count int, limited []string, truncated bool) {
	if len(ids) == 0 {
		return 0, []string{}, false
	}
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	count = len(sorted)
	if count > api.MaxEventMemberIDs {
		return count, sorted[:api.MaxEventMemberIDs], true
	}
	return count, sorted, false
}

func compactEventData(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var compacted bytes.Buffer
	compacted.Grow(len(raw))
	if err := json.Compact(&compacted, raw); err != nil {
		return raw
	}
	return json.RawMessage(compacted.Bytes())
}

// drainOutbox appends every committed outbox batch under serviceGroup/outbox/
// to events.sqlite idempotently and unlinks drained files. The caller holds
// p.mu (or runs during single-threaded project.open).
func (p *project) drainOutbox() {
	if p.server.events == nil {
		p.outboxPending = false
		return
	}
	if fault := p.server.publicationFault; fault != nil {
		if err := fault("outbox-before-drain"); err != nil {
			p.log().Error("outbox drain interrupted before read", "error", err)
			return
		}
	}
	dir := filepath.Join(p.root, servicePath("outbox"))
	exists, err := fs.DirectoryExists(p.root, dir)
	if err != nil {
		p.log().Error("inspect outbox directory", "error", err)
		return
	}
	if !exists {
		p.outboxPending = false
		return
	}
	entries, err := fs.ListDirectory(p.root, dir)
	if err != nil {
		p.log().Error("list outbox directory", "error", err)
		return
	}
	var names []string
	for _, entry := range entries {
		if entry.Kind == fs.KindFile && strings.HasSuffix(entry.Name, ".json") {
			names = append(names, entry.Name)
		}
	}
	slices.Sort(names)
	if len(names) == 0 {
		p.outboxPending = false
		return
	}
	allDrained := true
	for _, name := range names {
		rel := servicePath("outbox", name)
		var batch stagedOutboxBatch
		found, err := readJSON(p.root, rel, &batch)
		if err != nil {
			p.log().Error("read outbox batch", "file", name, "error", err)
			allDrained = false
			continue
		}
		if !found {
			continue
		}
		opID := batch.OpID
		if opID == "" {
			opID = strings.TrimSuffix(name, ".json")
		}
		if err := board.RequirePublishedOperation(p.board, opID); err != nil {
			allDrained = false
			continue
		}
		if len(batch.Events) > 0 {
			records := make([]eventstore.Record, len(batch.Events))
			for i, ev := range batch.Events {
				if ev.ProjectID == "" {
					ev.ProjectID = p.info.ID
				}
				if ev.ProjectName == "" {
					ev.ProjectName = p.info.Name
				}
				if ev.Source == "" {
					ev.Source = "api"
				}
				ev.Data = compactEventData(ev.Data)
				records[i] = eventstore.Record{
					OutboxID: fmt.Sprintf("%s:%s:%d", p.info.ID, batch.OpID, i),
					Event:    ev,
				}
			}
			if _, err := p.server.events.appendBatch(context.Background(), records); err != nil {
				if !errors.Is(err, eventstore.ErrClosed) {
					p.log().Error("append outbox batch to event store", "file", name, "op_id", batch.OpID, "error", err)
				}
				allDrained = false
				return
			}
		}
		if fault := p.server.publicationFault; fault != nil {
			if err := fault("outbox-before-unlink"); err != nil {
				p.log().Error("outbox drain interrupted before unlink", "file", name, "error", err)
				allDrained = false
				return
			}
		}
		if _, err := fs.RemoveRegularFileIfExists(p.root, filepath.Join(p.root, rel)); err != nil {
			p.log().Error("remove drained outbox batch", "file", name, "error", err)
			allDrained = false
		}
	}
	if allDrained {
		p.outboxPending = false
	}
}

type pendingControlEvent struct {
	OutboxID string    `json:"outbox_id"`
	Event    api.Event `json:"event"`
}

// emitPendingControlEvent persists a crash-safe pending event file beside the
// non-board control state (policy, binding, registration), immediately appends
// it to events.sqlite, and unlinks the pending file on success.
func (p *project) emitPendingControlEvent(rel string, rec eventstore.Record) {
	if p.server.events == nil {
		return
	}
	if rec.Event.ProjectID == "" {
		rec.Event.ProjectID = p.info.ID
	}
	if rec.Event.ProjectName == "" {
		rec.Event.ProjectName = p.info.Name
	}
	if rec.Event.Source == "" {
		rec.Event.Source = "api"
	}
	if err := writeJSON(p.root, rel, pendingControlEvent{OutboxID: rec.OutboxID, Event: rec.Event}); err != nil {
		p.log().Error("write pending control event", "file", rel, "error", err)
		return
	}
	p.drainPendingControlEvent(rel)
}

func (p *project) drainPendingControlEvents() {
	for _, rel := range []string{pendingRegisterEventFile, pendingPolicyEventFile, pendingBindingEventFile} {
		p.drainPendingControlEvent(rel)
	}
}

func (p *project) drainPendingControlEvent(rel string) {
	if p.server.events == nil {
		return
	}
	var pending pendingControlEvent
	found, err := readJSON(p.root, rel, &pending)
	if err != nil {
		p.log().Error("read pending control event", "file", rel, "error", err)
		return
	}
	if !found {
		return
	}
	if fault := p.server.publicationFault; fault != nil {
		if err := fault("outbox-before-drain"); err != nil {
			p.log().Error("pending control event drain interrupted before append", "file", rel, "error", err)
			return
		}
	}
	pending.Event.Data = compactEventData(pending.Event.Data)
	if _, err := p.server.events.appendBatch(context.Background(), []eventstore.Record{{
		OutboxID: pending.OutboxID,
		Event:    pending.Event,
	}}); err != nil {
		if !errors.Is(err, eventstore.ErrClosed) {
			p.log().Error("append pending control event", "file", rel, "outbox_id", pending.OutboxID, "error", err)
		}
		return
	}
	if fault := p.server.publicationFault; fault != nil {
		if err := fault("outbox-before-unlink"); err != nil {
			p.log().Error("pending control event drain interrupted before unlink", "file", rel, "error", err)
			return
		}
	}
	if _, err := fs.RemoveRegularFileIfExists(p.root, filepath.Join(p.root, rel)); err != nil {
		p.log().Error("remove drained pending control event", "file", rel, "error", err)
	}
}
