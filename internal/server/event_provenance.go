package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

type eventOriginKey struct{}

type eventOrigin struct {
	source string
	hop    int
}

var (
	defaultAPIOrigin  = eventOrigin{source: "api", hop: 0}
	serverEventOrigin = eventOrigin{source: "server", hop: 0}
)

const (
	maxEventTextBytes       = 1024
	pendingControlEventsDir = "pending-events"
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
	return ctx, validClientID(meta[0].clientID)
}

func validClientID(raw string) string {
	if api.ValidIdentity(raw) {
		return raw
	}
	return ""
}

func sanitizeFallbackActor(fallback string) string {
	trimmed := strings.TrimSpace(fallback)
	if trimmed == "" || !utf8.ValidString(trimmed) || strings.ContainsFunc(trimmed, unicode.IsControl) {
		return ""
	}
	return boundEventText(trimmed, 256)
}

func boundEventText(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	if len(s) <= limit {
		return s
	}
	const ellipsis = "..."
	cutoff, suffix := limit, ""
	if limit > len(ellipsis) {
		cutoff, suffix = limit-len(ellipsis), ellipsis
	}
	for cutoff > 0 && !utf8.RuneStart(s[cutoff]) {
		cutoff--
	}
	return s[:cutoff] + suffix
}

var nonMutatingDomainRoutes = map[string]bool{
	"POST /api/v1/projects/{project}/reviews/members":     true,
	"POST /api/v1/projects/{project}/check":               true,
	"POST /api/v1/projects/{project}/snapshot":            true,
	"POST /api/v1/projects/{project}/issues/results/view": true,
	"POST /api/v1/server/import":                          true,
	"POST /api/v1/server/gc":                              true,
}

func requiresEventProvenance(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || nonMutatingDomainRoutes[r.Pattern] {
		return false
	}
	return !(r.Pattern == "POST /api/v1/projects/{project}/reviews/actions/{action}" && r.PathValue("action") == "resolution-facts")
}

func parseEventOrigin(r *http.Request) (eventOrigin, *api.Error) {
	source := cmp.Or(r.Header.Get(api.HeaderEventSource), "api")
	if !api.ValidIdentity(source) {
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

func resolveEventActor(ctx context.Context, fallback string) string {
	if ctx != nil {
		if caller, ok := ctx.Value(attributionKey{}).(callerAttribution); ok && caller.found {
			return caller.value
		}
	}
	return sanitizeFallbackActor(fallback)
}

type stagedOutboxBatch struct {
	Seq          uint64      `json:"seq,omitzero"`
	OpID         string      `json:"op_id"`
	Events       []api.Event `json:"events"`
	ResetProject bool        `json:"reset_project,omitzero"`
}

type outboxCollector struct{ events []api.Event }

func (c *outboxCollector) add(events ...api.Event) { c.events = append(c.events, events...) }

func (c *outboxCollector) stage(p *project, tx *board.Tx) error {
	if c == nil || len(c.events) == 0 {
		return nil
	}
	return p.stageOutboxBatch(tx, c.events)
}

func (p *project) stageOutboxBatch(tx *board.Tx, events []api.Event) error {
	return p.stageOutboxBatchWithOptions(tx, "", events, false)
}

func (p *project) checkPublicationFault(stage string) error {
	if p.server != nil && p.server.publicationFault != nil {
		return p.server.publicationFault(stage)
	}
	return nil
}

func (p *project) stageOutboxBatchWithOptions(tx *board.Tx, customOpID string, events []api.Event, resetProject bool) error {
	if len(events) == 0 {
		return nil
	}
	if err := p.checkPublicationFault("outbox-stage"); err != nil {
		return err
	}
	for i := range events {
		if err := validateStagedEvent(events[i]); err != nil {
			return err
		}
	}
	opID := cmp.Or(customOpID, tx.OperationID())
	if opID == "" {
		return apiError(api.CodeInternal, "board transaction has no operation ID for outbox")
	}
	payload, err := json.Marshal(stagedOutboxBatch{Seq: p.outboxSeq.Add(1), OpID: opID, Events: events, ResetProject: resetProject})
	if err != nil {
		return err
	}
	if _, err := tx.EnqueueOutbox(opID, payload); err != nil {
		return err
	}
	p.outboxPending = true
	return nil
}

func outboxRecordID(projectID, opID string, idx int, resetProject bool) string {
	if resetProject && idx == 0 {
		return projectID + ":" + opID
	}
	return fmt.Sprintf("%s:%s:%d", projectID, opID, idx)
}

func buildOutboxRecords(info api.Project, opID string, batch stagedOutboxBatch) []eventstore.Record {
	records := make([]eventstore.Record, len(batch.Events))
	for i, ev := range batch.Events {
		ev.ProjectID, ev.ProjectName, ev.Source = cmp.Or(ev.ProjectID, info.ID), cmp.Or(ev.ProjectName, info.Name), cmp.Or(ev.Source, "api")
		ev.Data = compactEventData(ev.Data)
		records[i] = eventstore.OutboxRecord(outboxRecordID(info.ID, opID, i, batch.ResetProject), ev)
	}
	return records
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
	if compact.Len() > api.MaxEventDataBytes {
		return nil, apiError(api.CodeInternal, fmt.Sprintf("event data size %d exceeds %d bytes", compact.Len(), api.MaxEventDataBytes))
	}
	return json.RawMessage(compact.Bytes()), nil
}

func compactMemberIDs(ids []string) (int, []string, bool) {
	if len(ids) == 0 {
		return 0, []string{}, false
	}
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	if len(sorted) > api.MaxEventMemberIDs {
		return len(sorted), sorted[:api.MaxEventMemberIDs], true
	}
	return len(sorted), sorted, false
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

func (p *project) initOutboxAndDrainFromSnapshot(pendingRows []board.StoredPendingControlEvent, outboxRows []board.StoredOutboxEntry) {
	p.seedControlEventSeqFromRows(pendingRows)
	if len(outboxRows) > 0 || p.server.publicationFault != nil {
		p.drainOutbox()
	} else {
		p.outboxPending = false
	}
	if p.server.maintenance == nil && len(pendingRows) > 0 {
		p.drainPendingControlEvents(true)
	}
}

func (p *project) seedControlEventSeqFromRows(rows []board.StoredPendingControlEvent) {
	var maxSeq uint64
	for _, row := range rows {
		maxSeq = max(maxSeq, uint64(row.Seq))
		var ev pendingControlEvent
		if json.Unmarshal(row.Payload, &ev) == nil {
			maxSeq = max(maxSeq, ev.Seq)
		}
	}
	if maxSeq > p.controlEventSeq.Load() {
		p.controlEventSeq.Store(maxSeq)
	}
}

func (p *project) drainOutbox() {
	if p.server.events == nil || p.store == nil {
		p.outboxPending = false
		return
	}
	if err := p.checkPublicationFault("outbox-before-drain"); err != nil {
		p.log().Error("outbox drain interrupted before read", "error", err)
		return
	}
	var rows []board.StoredOutboxEntry
	if err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		var e error
		rows, e = r.ListOutbox(0)
		return e
	}); err != nil {
		p.log().Error("list outbox entries", "error", err)
		return
	}
	if len(rows) == 0 {
		p.outboxPending = false
		return
	}
	allDrained := true
	for _, row := range rows {
		var batch stagedOutboxBatch
		if err := json.Unmarshal(row.Payload, &batch); err != nil {
			p.log().Error("read outbox batch", "seq", row.Seq, "error", err)
			allDrained = false
			continue
		}
		opID := cmp.Or(batch.OpID, row.OpID, strconv.FormatInt(row.Seq, 10))
		if len(batch.Events) > 0 {
			records := buildOutboxRecords(p.info, opID, batch)
			var appendErr error
			if batch.ResetProject {
				_, appendErr = p.server.events.recordProjectReset(context.Background(), p.info.ID, records[0])
			} else {
				_, appendErr = p.server.events.appendBatch(context.Background(), records)
			}
			if appendErr != nil {
				if !errors.Is(appendErr, eventstore.ErrClosed) {
					p.log().Error("append outbox batch to event store", "seq", row.Seq, "op_id", opID, "error", appendErr)
				}
				return
			}
		}
		if err := p.checkPublicationFault("outbox-before-unlink"); err != nil {
			p.log().Error("outbox drain interrupted before unlink", "seq", row.Seq, "error", err)
			return
		}
		if err := p.writeTx(context.Background(), func(tx *board.Tx) error { return tx.DeleteOutbox([]int64{row.Seq}) }); err != nil {
			p.log().Error("remove drained outbox batch", "seq", row.Seq, "error", err)
			allDrained = false
		}
	}
	if allDrained {
		p.outboxPending = false
	}
}

type pendingCommitCheck struct {
	Kind            string `json:"kind"`
	Epoch           string `json:"epoch,omitempty"`
	Revision        uint64 `json:"revision,omitzero"`
	Attempt         string `json:"attempt,omitempty"`
	BindingRevision uint64 `json:"binding_revision,omitzero"`
	RenameRevision  uint64 `json:"rename_revision,omitzero"`
	Remote          string `json:"remote,omitempty"`
	CreatedAtNano   int64  `json:"created_at_nano,omitzero"`
}

type pendingControlEvent struct {
	Seq      uint64             `json:"seq"`
	OutboxID string             `json:"outbox_id"`
	Check    pendingCommitCheck `json:"check"`
	Event    api.Event          `json:"event"`
}

func (p *project) stagePendingControlEvent(kind string, check pendingCommitCheck, rec eventstore.Record) (string, error) {
	if p.server.events == nil || p.store == nil {
		return "", nil
	}
	rec.Event.ProjectID, rec.Event.ProjectName, rec.Event.Source = cmp.Or(rec.Event.ProjectID, p.info.ID), cmp.Or(rec.Event.ProjectName, p.info.Name), cmp.Or(rec.Event.Source, "api")
	seq := p.controlEventSeq.Add(1)
	key := fmt.Sprintf("%020d-%s", seq, kind)
	payload, err := json.Marshal(pendingControlEvent{Seq: seq, OutboxID: rec.OutboxID, Check: check, Event: rec.Event})
	if err != nil {
		return "", err
	}
	if err := p.checkPublicationFault("pending-control-stage"); err != nil {
		return "", err
	}
	if err := p.writeTx(context.Background(), func(tx *board.Tx) error {
		_, err := tx.PutPendingControlEvent(key, payload)
		return err
	}); err != nil {
		return "", err
	}
	if p.server.controlStageHook != nil {
		p.server.controlStageHook(kind)
	}
	return key, nil
}

func (p *project) discardPendingControlEvent(key string) {
	if key == "" || p.store == nil {
		return
	}
	_ = p.writeTx(context.Background(), func(tx *board.Tx) error { _, err := tx.DeletePendingControlEvent(key); return err })
}

func (p *project) stageRegisterEvent(meta []registerMeta, info api.Project) (string, error) {
	ctx, clientID := extractRegisterMeta(meta)
	ev, err := newProjectRegisteredEvent(info, eventOriginOf(ctx), resolveEventActor(ctx, clientID), info.CreatedAt)
	if err != nil {
		return "", err
	}
	nano := info.CreatedAt.UTC().UnixNano()
	return p.stagePendingControlEvent("register", pendingCommitCheck{Kind: "register", Remote: info.Remote, CreatedAtNano: nano}, eventstore.Record{
		OutboxID: fmt.Sprintf("%s:register:%d", info.ID, nano), Event: ev,
	})
}

func (p *project) stageFirstBindEvent(meta []registerMeta, bindingRev uint64, binding string) (string, error) {
	ctx, clientID := extractRegisterMeta(meta)
	info := p.info
	info.Remote = binding
	ev, err := newProjectReboundEvent(info, bindingRev, "", binding, eventOriginOf(ctx), resolveEventActor(ctx, clientID), p.server.now())
	if err != nil {
		return "", err
	}
	return p.stagePendingControlEvent("first-bind", pendingCommitCheck{Kind: "first_bind", BindingRevision: bindingRev, Remote: binding}, eventstore.Record{
		OutboxID: fmt.Sprintf("%s:binding:first:%d", p.info.ID, bindingRev), Event: ev,
	})
}

func (p *project) stageBindingEvent(record bindingAudit, oldRemote, remote string, scope receiptScope, clientID string) (string, error) {
	info := p.info
	info.Remote = remote
	ev, err := newProjectReboundEvent(info, record.Revision, oldRemote, remote, scope.origin, scope.eventActor(validClientID(clientID)), record.At)
	if err != nil {
		return "", err
	}
	return p.stagePendingControlEvent("binding", pendingCommitCheck{Kind: "binding", BindingRevision: record.Revision, Attempt: record.Attempt, Remote: remote}, eventstore.Record{
		OutboxID: fmt.Sprintf("%s:binding:%d", p.info.ID, record.Revision), Event: ev,
	})
}

func (p *project) stageRenameEvent(record renameAudit, oldName, newName string, scope receiptScope, clientID string) (string, error) {
	info := p.info
	info.Name = newName
	ev, err := newProjectRenamedEvent(info, record.Revision, oldName, newName, scope.origin, scope.eventActor(validClientID(clientID)), record.At)
	if err != nil {
		return "", err
	}
	return p.stagePendingControlEvent("rename", pendingCommitCheck{Kind: "rename", RenameRevision: record.Revision, Attempt: record.Attempt}, eventstore.Record{
		OutboxID: fmt.Sprintf("%s:rename:%d", p.info.ID, record.Revision), Event: ev,
	})
}

func (p *project) isPendingControlCommitted(check pendingCommitCheck) (bool, bool) {
	switch check.Kind {
	case "register":
		ok := p.registeredCommitted.Load() && (check.CreatedAtNano == 0 || p.registeredCreatedAt.Load() == check.CreatedAtNano)
		return ok, !ok
	case "first_bind":
		ok := p.committedBound.Load()
		return ok, !ok
	case "policy":
		if check.Attempt != "" {
			records, err := p.readPolicyAudit()
			if err != nil {
				return false, false
			}
			found := false
			for _, r := range records {
				if r.Void != nil && r.Void.Attempt == check.Attempt {
					return false, true
				}
				found = found || (r.Void == nil && r.Attempt == check.Attempt)
			}
			if !found {
				return false, true
			}
		}
		cur := p.policyView()
		ok := cur.Epoch == check.Epoch && cur.Revision >= check.Revision
		return ok, !ok
	case "binding":
		if check.Attempt != "" {
			records, err := p.readBindingAudit()
			if err != nil {
				return false, false
			}
			if bindingVoids(records)[check.Attempt] || !slices.ContainsFunc(records, func(r bindingAudit) bool { return r.Void == "" && r.Attempt == check.Attempt }) {
				return false, true
			}
		}
		ok := p.committedBindingRev.Load() >= check.BindingRevision
		return ok, !ok
	case "rename":
		if check.Attempt != "" {
			records, err := p.readRenameAudit()
			if err != nil {
				return false, false
			}
			if renameVoids(records)[check.Attempt] || !slices.ContainsFunc(records, func(r renameAudit) bool { return r.Void == "" && r.Attempt == check.Attempt }) {
				return false, true
			}
		}
		ok := p.committedRenameRev.Load() >= check.RenameRevision
		return ok, !ok
	default:
		return true, false
	}
}

func (p *project) drainPendingControlEvents(allowDiscard bool) {
	if p.server.events == nil || p.store == nil {
		return
	}
	var rows []board.StoredPendingControlEvent
	if err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		var e error
		rows, e = r.ListPendingControlEvents()
		return e
	}); err != nil {
		p.log().Error("list pending control events", "error", err)
		return
	}
	for _, row := range rows {
		var pending pendingControlEvent
		if err := json.Unmarshal(row.Payload, &pending); err != nil {
			p.log().Error("read pending control event", "key", row.EventKey, "error", err)
			continue
		}
		if committed, discard := p.isPendingControlCommitted(pending.Check); !committed {
			if allowDiscard && discard {
				p.discardPendingControlEvent(row.EventKey)
			}
			continue
		}
		if err := p.checkPublicationFault("outbox-before-drain"); err != nil {
			p.log().Error("pending control event drain interrupted before append", "key", row.EventKey, "error", err)
			return
		}
		pending.Event.Data = compactEventData(pending.Event.Data)
		if _, err := p.server.events.appendBatch(context.Background(), []eventstore.Record{{OutboxID: pending.OutboxID, Event: pending.Event}}); err != nil {
			if !errors.Is(err, eventstore.ErrClosed) {
				p.log().Error("append pending control event", "key", row.EventKey, "outbox_id", pending.OutboxID, "error", err)
			}
			return
		}
		if err := p.checkPublicationFault("outbox-before-unlink"); err != nil {
			p.log().Error("pending control event drain interrupted before unlink", "key", row.EventKey, "error", err)
			return
		}
		if err := p.writeTx(context.Background(), func(tx *board.Tx) error { _, err := tx.DeletePendingControlEvent(row.EventKey); return err }); err != nil {
			p.log().Error("remove drained pending control event", "key", row.EventKey, "error", err)
		}
	}
}
