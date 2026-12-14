package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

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

const (
	// maxEventTextBytes bounds free-text string fields projected into event
	// data payloads so legitimate board writes with long reasons/messages never
	// fail the 16 KiB event data ceiling, even under worst-case JSON escaping.
	maxEventTextBytes = 1024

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

// validClientID returns raw if it is a valid Kander identity, or empty.
func validClientID(raw string) string {
	if api.ValidIdentity(raw) {
		return raw
	}
	return ""
}

// sanitizeFallbackActor validates a route-selected fallback actor string
// (already validated by its owning route or header check), rejecting control
// characters and bounding length cleanly.
func sanitizeFallbackActor(fallback string) string {
	trimmed := strings.TrimSpace(fallback)
	if trimmed == "" || !utf8.ValidString(trimmed) {
		return ""
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) {
			return ""
		}
	}
	return boundEventText(trimmed, 256)
}

// boundEventText truncates s to at most limit UTF-8 bytes without splitting
// a multi-byte rune, appending "..." when truncated.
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
	if limit <= len(ellipsis) {
		cutoff := limit
		for cutoff > 0 && !utf8.RuneStart(s[cutoff]) {
			cutoff--
		}
		return s[:cutoff]
	}
	cutoff := limit - len(ellipsis)
	for cutoff > 0 && !utf8.RuneStart(s[cutoff]) {
		cutoff--
	}
	return s[:cutoff] + ellipsis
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
// Hooks.Attribution reported one; otherwise it returns the validated fallback.
func resolveEventActor(ctx context.Context, fallback string) string {
	if ctx != nil {
		if caller, ok := ctx.Value(attributionKey{}).(callerAttribution); ok && caller.found {
			return caller.value
		}
	}
	return sanitizeFallbackActor(fallback)
}

// stagedOutboxBatch is written inside serviceGroup/outbox/<seq>-<opID>.json
// within the same board redo transaction as the domain mutation.
type stagedOutboxBatch struct {
	Seq    uint64      `json:"seq,omitzero"`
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

func (c *outboxCollector) stage(p *project, tx *board.Transaction) error {
	if c == nil || len(c.events) == 0 {
		return nil
	}
	return p.stageOutboxBatch(tx, c.events)
}

func outboxFileRel(seq uint64, opID string) string {
	return fmt.Sprintf("outbox/%020d-%s.json", seq, opID)
}

func outboxBoardPrefix() string {
	return strings.TrimPrefix(filepath.ToSlash(servicePath("outbox"))+"/", "board/")
}

func parseSeqPrefix(name string) uint64 {
	prefix, _, ok := strings.Cut(name, "-")
	if !ok || len(prefix) == 0 {
		return 0
	}
	v, err := strconv.ParseUint(prefix, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func (p *project) nextOutboxSeq() uint64 {
	return p.outboxSeq.Add(1)
}

func (p *project) nextControlEventSeq() uint64 {
	return p.controlEventSeq.Add(1)
}

func (p *project) stageOutboxBatch(tx *board.Transaction, events []api.Event) error {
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
	seq := p.nextOutboxSeq()
	return stageJSON(tx, outboxFileRel(seq, opID), stagedOutboxBatch{
		Seq:    seq,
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

// initOutboxAndDrain seeds per-project sequence counters from any undrained
// files left by an earlier run and drains committed outbox and control events.
func (p *project) initOutboxAndDrain() {
	p.seedOutboxSeq()
	p.drainOutbox()
	if p.server.maintenance == nil {
		p.seedControlEventSeq()
		p.drainPendingControlEvents(true)
	}
}

func (p *project) seedOutboxSeq() {
	dir := filepath.Join(p.root, servicePath("outbox"))
	exists, err := fs.DirectoryExists(p.root, dir)
	if err != nil || !exists {
		return
	}
	entries, err := fs.ListDirectory(p.root, dir)
	if err != nil {
		return
	}
	var maxSeq uint64
	for _, entry := range entries {
		if entry.Kind == fs.KindFile && strings.HasSuffix(entry.Name, ".json") {
			if seq := parseSeqPrefix(entry.Name); seq > maxSeq {
				maxSeq = seq
			}
		}
	}
	if maxSeq > p.outboxSeq.Load() {
		p.outboxSeq.Store(maxSeq)
	}
}

// drainOutbox appends every committed outbox batch under serviceGroup/outbox/
// to events.sqlite in strict commit-sequence order idempotently and unlinks
// drained files. The caller holds p.mu (or runs during single-threaded open).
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
					OutboxID: fmt.Sprintf("%s:%s:%d", p.info.ID, opID, i),
					Event:    ev,
				}
			}
			if _, err := p.server.events.appendBatch(context.Background(), records); err != nil {
				if !errors.Is(err, eventstore.ErrClosed) {
					p.log().Error("append outbox batch to event store", "file", name, "op_id", opID, "error", err)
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

type pendingCommitCheck struct {
	Kind            string `json:"kind"` // "policy" | "binding" | "register" | "first_bind"
	Epoch           string `json:"epoch,omitempty"`
	Revision        uint64 `json:"revision,omitzero"`
	Attempt         string `json:"attempt,omitempty"`
	BindingRevision uint64 `json:"binding_revision,omitzero"`
	Remote          string `json:"remote,omitempty"`
	CreatedAtNano   int64  `json:"created_at_nano,omitzero"`
}

type pendingControlEvent struct {
	Seq      uint64             `json:"seq"`
	OutboxID string             `json:"outbox_id"`
	Check    pendingCommitCheck `json:"check"`
	Event    api.Event          `json:"event"`
}

func pendingControlDirRel() string {
	return filepath.Join("control", pendingControlEventsDir)
}

func (p *project) seedControlEventSeq() {
	dir := filepath.Join(p.root, pendingControlDirRel())
	exists, err := fs.DirectoryExists(p.root, dir)
	if err != nil || !exists {
		return
	}
	entries, err := fs.ListDirectory(p.root, dir)
	if err != nil {
		return
	}
	var maxSeq uint64
	for _, entry := range entries {
		if entry.Kind == fs.KindFile && strings.HasSuffix(entry.Name, ".json") {
			if seq := parseSeqPrefix(entry.Name); seq > maxSeq {
				maxSeq = seq
			}
		}
	}
	if maxSeq > p.controlEventSeq.Load() {
		p.controlEventSeq.Store(maxSeq)
	}
}

// stagePendingControlEvent persists a per-operation write-ahead pending event
// BEFORE committing the non-board business state (policy, binding, register).
// Multiple pending operations keep distinct sequence-prefixed files and never
// overwrite each other. Any staging error is returned so the caller aborts the
// business commit cleanly.
func (p *project) stagePendingControlEvent(kind string, check pendingCommitCheck, rec eventstore.Record) (string, error) {
	if p.server.events == nil {
		return "", nil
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
	seq := p.nextControlEventSeq()
	rel := filepath.Join(pendingControlDirRel(), fmt.Sprintf("%020d-%s.json", seq, kind))
	if err := writeJSON(p.root, rel, pendingControlEvent{
		Seq:      seq,
		OutboxID: rec.OutboxID,
		Check:    check,
		Event:    rec.Event,
	}); err != nil {
		return "", err
	}
	if p.server.controlStageHook != nil {
		p.server.controlStageHook(kind)
	}
	return rel, nil
}

func (p *project) discardPendingControlEvent(rel string) {
	if rel == "" {
		return
	}
	_, _ = fs.RemoveRegularFileIfExists(p.root, filepath.Join(p.root, rel))
	_ = os.Remove(filepath.Join(p.root, pendingControlDirRel()))
}

func (p *project) stageRegisterEvent(meta []registerMeta, info api.Project) (string, error) {
	ctx, clientID := extractRegisterMeta(meta)
	ev, err := newProjectRegisteredEvent(info, eventOriginOf(ctx), resolveEventActor(ctx, clientID), info.CreatedAt)
	if err != nil {
		return "", err
	}
	createdAtNano := info.CreatedAt.UTC().UnixNano()
	return p.stagePendingControlEvent("register", pendingCommitCheck{
		Kind:          "register",
		Remote:        info.Remote,
		CreatedAtNano: createdAtNano,
	}, eventstore.Record{
		OutboxID: fmt.Sprintf("%s:register:%d", info.ID, createdAtNano),
		Event:    ev,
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
	return p.stagePendingControlEvent("first-bind", pendingCommitCheck{
		Kind:            "first_bind",
		BindingRevision: bindingRev,
		Remote:          binding,
	}, eventstore.Record{
		OutboxID: fmt.Sprintf("%s:binding:first:%d", p.info.ID, bindingRev),
		Event:    ev,
	})
}

func (p *project) stagePolicyEvent(oldValues json.RawMessage, next api.ProjectPolicy, attempt string, scope receiptScope, updatedBy string) (string, error) {
	ev, err := newProjectPolicyUpdatedEvent(p.info, oldValues, next, scope.origin, scope.eventActor(updatedBy))
	if err != nil {
		return "", err
	}
	return p.stagePendingControlEvent("policy", pendingCommitCheck{
		Kind:     "policy",
		Epoch:    next.Epoch,
		Revision: next.Revision,
		Attempt:  attempt,
	}, eventstore.Record{
		OutboxID: fmt.Sprintf("%s:policy:%s:%d", p.info.ID, next.Epoch, next.Revision),
		Event:    ev,
	})
}

func (p *project) stageBindingEvent(record bindingAudit, oldRemote, remote string, scope receiptScope, clientID string) (string, error) {
	info := p.info
	info.Remote = remote
	ev, err := newProjectReboundEvent(info, record.Revision, oldRemote, remote, scope.origin, scope.eventActor(validClientID(clientID)), record.At)
	if err != nil {
		return "", err
	}
	return p.stagePendingControlEvent("binding", pendingCommitCheck{
		Kind:            "binding",
		BindingRevision: record.Revision,
		Attempt:         record.Attempt,
		Remote:          remote,
	}, eventstore.Record{
		OutboxID: fmt.Sprintf("%s:binding:%d", p.info.ID, record.Revision),
		Event:    ev,
	})
}

// isPendingControlCommitted checks authoritative business state to determine
// whether a write-ahead pending control event actually committed. Returns
// (true, false) when committed, (false, true) when definitively aborted so the
// orphaned intent file should be discarded without emitting, or (false, false)
// if verification temporarily failed.
func (p *project) isPendingControlCommitted(check pendingCommitCheck) (committed, discard bool) {
	switch check.Kind {
	case "register":
		if !p.registeredCommitted.Load() {
			return false, true
		}
		if check.CreatedAtNano != 0 && p.registeredCreatedAt.Load() != check.CreatedAtNano {
			return false, true
		}
		return true, false
	case "first_bind":
		if p.committedBound.Load() {
			return true, false
		}
		return false, true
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
				if r.Void == nil && r.Attempt == check.Attempt {
					found = true
				}
			}
			if !found {
				return false, true
			}
		}
		cur := p.policyView()
		if cur.Epoch == check.Epoch && cur.Revision >= check.Revision {
			return true, false
		}
		return false, true
	case "binding":
		if check.Attempt != "" {
			records, err := p.readBindingAudit()
			if err != nil {
				return false, false
			}
			voided := bindingVoids(records)
			if voided[check.Attempt] {
				return false, true
			}
			found := false
			for _, r := range records {
				if r.Void == "" && r.Attempt == check.Attempt {
					found = true
					break
				}
			}
			if !found {
				return false, true
			}
		}
		if p.committedBindingRev.Load() >= check.BindingRevision {
			return true, false
		}
		return false, true
	default:
		return true, false
	}
}

func (p *project) drainPendingControlEvents(allowDiscard bool) {
	if p.server.events == nil {
		return
	}
	dir := filepath.Join(p.root, pendingControlDirRel())
	exists, err := fs.DirectoryExists(p.root, dir)
	if err != nil || !exists {
		return
	}
	entries, err := fs.ListDirectory(p.root, dir)
	if err != nil {
		p.log().Error("list pending control events", "error", err)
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
		_ = os.Remove(dir)
		return
	}
	allHandled := true
	for _, name := range names {
		rel := filepath.Join(pendingControlDirRel(), name)
		var pending pendingControlEvent
		found, err := readJSON(p.root, rel, &pending)
		if err != nil {
			p.log().Error("read pending control event", "file", rel, "error", err)
			allHandled = false
			continue
		}
		if !found {
			continue
		}
		committed, discard := p.isPendingControlCommitted(pending.Check)
		if !committed {
			if allowDiscard && discard {
				_, _ = fs.RemoveRegularFileIfExists(p.root, filepath.Join(p.root, rel))
			} else {
				allHandled = false
			}
			continue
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
			allHandled = false
		}
	}
	if allHandled {
		_ = os.Remove(dir)
	}
}
