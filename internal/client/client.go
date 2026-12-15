// Package client is the kander side of /api/v1. It speaks only the typed
// contract of the public api package, retries transport failures with the same
// idempotency key, and never touches a local board.
package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dualface/kander/v2/api"
)

// Client talks to one server for one client identity.
type Client struct {
	base     *url.URL
	http     *http.Client
	clientID string
	protocol *atomic.Int64
	// Retries bounds the attempts of one call after a transport failure or a
	// not-ready answer; each retry reuses the idempotency key.
	Retries int
	Backoff time.Duration
}

// New validates the server URL and the client identity.
func New(serverURL, clientID string) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(serverURL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("server.url %q must be an http or https URL", serverURL)
	}
	if !api.ValidIdentity(clientID) {
		return nil, fmt.Errorf("client id %q is not a valid identity", clientID)
	}
	return &Client{base: u, http: &http.Client{Timeout: 90 * time.Second, Transport: configuredTransport()}, clientID: clientID, protocol: &atomic.Int64{}, Retries: 3, Backoff: 200 * time.Millisecond}, nil
}

// ClientID returns the identity this client sends.
func (c *Client) ClientID() string { return c.clientID }

// ServerURL returns the server URL the client was created with, without a
// trailing slash.
func (c *Client) ServerURL() string { return c.base.String() }

// Claim is the context a holder presents on every write of a claimed task.
type Claim struct {
	ReviewWriter       string
	PublicationPayload json.RawMessage
	PublicationID      string
	Members            map[string]api.ClaimProof
	Token              string
	Generation         uint64
	// CoordinatorBasis, when not nil, declares the live members of a review
	// write that Token and Generation prove as the group lease, not a card claim.
	CoordinatorBasis api.CoordinatorBasis
	// CoordinatorNote is the next step added to a refusal of that write: the
	// server's refusal is final, so the caller reads the cards and starts again.
	CoordinatorNote string
}

// NewKey returns a fresh idempotency key.
func NewKey() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "k-" + hex.EncodeToString(b)
}

type call struct {
	method  string
	path    string
	query   url.Values
	body    any
	key     string
	claim   *Claim
	headers http.Header
}

func (c *Client) do(ctx context.Context, in call, out any) error {
	return explainCoordinatorRefusal(in, c.send(ctx, in, out))
}

// explainCoordinatorRefusal adds the note of a coordinator write to a refusal
// that can come from its authority. The code stays the server's.
func explainCoordinatorRefusal(in call, err error) error {
	var refusal *api.Error
	if in.claim == nil || in.claim.CoordinatorNote == "" || !errors.As(err, &refusal) {
		return err
	}
	switch refusal.Code {
	case api.CodeHeldByOther, api.CodeRevisionConflict, api.CodeLeaseInvalid, api.CodeTakenOver, api.CodeEvidenceIncomplete, api.CodeInvalidRequest:
		explained := *refusal
		explained.Message += " " + in.claim.CoordinatorNote
		return &explained
	}
	return err
}

func (c *Client) send(ctx context.Context, in call, out any) error {
	var payload []byte
	if in.claim != nil && in.claim.PublicationID != "" && len(in.claim.PublicationPayload) != 0 {
		if !strings.Contains(in.path, "/reviews/") || !json.Valid(in.claim.PublicationPayload) {
			return errors.New("frozen publication payload requires a review operation")
		}
		in.body = in.claim.PublicationPayload
	}
	if in.body != nil {
		var err error
		if payload, err = json.Marshal(in.body); err != nil {
			return err
		}
	}
	if in.method != http.MethodGet && in.key == "" {
		in.key = NewKey()
	}
	// in.path is already escaped segment by segment, so it goes into RawPath;
	// assigning it to Path alone would escape every "%" a second time.
	u := *c.base
	u.RawPath = c.base.EscapedPath() + in.path
	var err error
	if u.Path, err = url.PathUnescape(u.RawPath); err != nil {
		return fmt.Errorf("request path %q: %w", in.path, err)
	}
	u.RawQuery = in.query.Encode()
	var last error
	for attempt := 0; attempt <= c.Retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return errors.Join(ctx.Err(), last)
			case <-time.After(c.Backoff << (attempt - 1)):
			}
		}
		retry, err := c.once(ctx, in, u.String(), payload, out)
		if err == nil || !retry {
			return err
		}
		last = err
	}
	return last
}

// once performs one attempt and reports whether a failure is safe to retry
// with the same key: transport failures and not-ready answers are.
func (c *Client) once(ctx context.Context, in call, target string, payload []byte, out any) (bool, error) {
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, in.method, target, body)
	if err != nil {
		return false, err
	}
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(c.requestProtocol()))
	req.Header.Set(api.HeaderClientID, c.clientID)
	req.Header.Set(api.HeaderOperationID, operationID(in.key))
	for k, vals := range in.headers {
		if len(vals) == 0 {
			req.Header[textproto.CanonicalMIMEHeaderKey(k)] = []string{}
			continue
		}
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	c.applyEventLoopHeaders(req)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if in.key != "" {
		req.Header.Set(api.HeaderIdempotencyKey, in.key)
	}
	if in.claim != nil {
		req.Header.Set(api.HeaderReviewWriter, in.claim.ReviewWriter)
		req.Header.Set(api.HeaderPublication, in.claim.PublicationID)
		if len(in.claim.Members) != 0 {
			proofs, err := json.Marshal(in.claim.Members)
			if err != nil {
				return false, err
			}
			req.Header.Set(api.HeaderClaims, string(proofs))
		}
		if in.claim.CoordinatorBasis != nil {
			basis, err := json.Marshal(in.claim.CoordinatorBasis)
			if err != nil {
				return false, err
			}
			if len(in.claim.CoordinatorBasis) > api.RosterPartLimit || len(basis) > 64<<10 {
				if c.requestProtocol() < 8 {
					return false, &api.Error{Code: api.CodeProtocolIncompatible, Message: "large coordinator review rosters require server protocol 8"}
				}
				digest, err := api.CoordinatorRosterDigest(in.claim.CoordinatorBasis)
				if err != nil {
					return false, err
				}
				req.Header.Set(api.HeaderCoordinatorBasis, digest)
			} else {
				req.Header.Set(api.HeaderCoordinatorBasis, string(basis))
			}
		}
		req.Header.Set(api.HeaderClaimToken, in.claim.Token)
		req.Header.Set(api.HeaderClaimGen, strconv.FormatUint(in.claim.Generation, 10))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return ctx.Err() == nil, &TransportError{Err: err}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return true, &TransportError{Err: err}
	}
	if resp.StatusCode >= 300 {
		e := &api.Error{Status: resp.StatusCode}
		if json.Unmarshal(data, e) != nil || e.Code == "" {
			e.Code, e.Message = api.CodeInternal, strings.TrimSpace(string(data))
		}
		return e.Code == api.CodeNotReady || resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusGatewayTimeout, e
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return false, fmt.Errorf("server answer is malformed: %w", err)
		}
	}
	return false, nil
}

func operationID(key string) string {
	if key == "" {
		return NewKey()
	}
	sum := sha256.Sum256([]byte(key))
	return "op-" + hex.EncodeToString(sum[:8])
}

var (
	canonicalEventSourceHeader = textproto.CanonicalMIMEHeaderKey(api.HeaderEventSource)
	canonicalEventHopHeader    = textproto.CanonicalMIMEHeaderKey(api.HeaderEventHop)
)

// applyEventLoopHeaders attaches KANDER_EVENT_SOURCE and KANDER_EVENT_HOP to
// non-GET/HEAD requests whenever the effective server protocol supports events.
func (c *Client) applyEventLoopHeaders(req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead && c.requestProtocol() >= api.EventProtocolVersion {
		applyEventLoopEnvHeaders(req.Header)
	}
}

// applyEventLoopEnvHeaders forwards KANDER_EVENT_SOURCE and KANDER_EVENT_HOP
// from the process environment to Protocol 11 mutating requests so CLI calls
// invoked by exec hooks preserve provenance and hop counts automatically.
// Explicit caller-supplied headers (including explicit empty values) take
// precedence, and malformed or out-of-range environment values are silently ignored.
func applyEventLoopEnvHeaders(h http.Header) {
	if _, present := h[canonicalEventSourceHeader]; !present {
		if src := os.Getenv("KANDER_EVENT_SOURCE"); src != "" && api.ValidIdentity(src) {
			h.Set(api.HeaderEventSource, src)
		}
	}
	if _, present := h[canonicalEventHopHeader]; !present {
		if raw := os.Getenv("KANDER_EVENT_HOP"); raw != "" {
			if hop, err := strconv.ParseInt(raw, 10, 64); err == nil && hop >= 0 && hop <= api.MaxEventHop && strconv.FormatInt(hop, 10) == raw {
				h.Set(api.HeaderEventHop, raw)
			}
		}
	}
}

// TransportError is a failure to reach the server or read its answer. The
// effect of a write that ended this way is unknown until a retry with the
// same idempotency key or a read settles it.
type TransportError struct{ Err error }

func (e *TransportError) Error() string { return "server unreachable: " + e.Err.Error() }
func (e *TransportError) Unwrap() error { return e.Err }

// IsUnreachable reports a transport failure.
func IsUnreachable(err error) bool {
	var t *TransportError
	return errors.As(err, &t)
}

// Version reads the server protocol range.
func (c *Client) Version(ctx context.Context) (api.VersionInfo, error) {
	var v api.VersionInfo
	err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/version"}, &v)
	return v, err
}

// CheckCompatible refuses a server whose protocol range excludes this client.
func (c *Client) CheckCompatible(ctx context.Context) (api.VersionInfo, error) {
	v, err := c.Version(ctx)
	if err != nil {
		return v, err
	}
	if api.ProtocolVersion < v.MinProtocol || v.Protocol < api.MinProtocolVersion {
		return v, &api.Error{Code: api.CodeProtocolIncompatible, Message: fmt.Sprintf("server protocol %d-%d, client protocol %d-%d", v.MinProtocol, v.Protocol, api.MinProtocolVersion, api.ProtocolVersion)}
	}
	c.protocol.Store(int64(v.Protocol))
	return v, nil
}

// Protocol returns the server protocol of the last successful handshake, or zero.
func (c *Client) Protocol() int { return int(c.protocol.Load()) }

// requestProtocol selects the highest shared protocol after a handshake. Version
// probes and callers that have not negotiated still announce this build's version.
func (c *Client) requestProtocol() int {
	if protocol := c.Protocol(); protocol > 0 {
		return min(protocol, api.ProtocolVersion)
	}
	return api.ProtocolVersion
}

// Ready reads the readiness probe.
func (c *Client) Ready(ctx context.Context) (api.Health, error) {
	var h api.Health
	err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/ready"}, &h)
	return h, err
}

// Register binds a name to an origin, preserving the protocol 5 call contract.
func (c *Client) Register(ctx context.Context, name, remote string) (api.Project, error) {
	return c.register(ctx, api.RegisterProject{Name: name, Remote: remote})
}

// RegisterBinding gates protocol 6 fields on the last successful handshake.
// An unknown protocol is probed before any project registration is sent.
func (c *Client) RegisterBinding(ctx context.Context, request api.RegisterProject) (api.Project, error) {
	if c.protocol.Load() == 0 {
		if _, err := c.CheckCompatible(ctx); err != nil {
			return api.Project{}, err
		}
	}
	if c.protocol.Load() < 6 {
		if request.Mode == "local" {
			return api.Project{}, &api.Error{Code: api.CodeProtocolIncompatible, Message: "local binding requires server protocol 6"}
		}
		request.Local, request.Mode = "", ""
	}
	return c.register(ctx, request)
}

func (c *Client) register(ctx context.Context, request api.RegisterProject) (api.Project, error) {
	var p api.Project
	err := c.do(ctx, call{method: http.MethodPost, path: "/api/v1/projects", body: request}, &p)
	return p, err
}

// ProjectByName resolves a registered project without registering it: it
// sends only GET, so a missing project stays missing.
func (c *Client) ProjectByName(ctx context.Context, name string) (api.Project, error) {
	var p api.Project
	err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/projects", query: url.Values{"name": {name}}}, &p)
	return p, err
}

// Project returns a Project handle for an already resolved project ID.
func (c *Client) Project(id string) *Project { return &Project{c: c, id: id} }

func (c *Client) requireEventProtocol(ctx context.Context) error {
	if c.protocol.Load() == 0 {
		if _, err := c.CheckCompatible(ctx); err != nil {
			return err
		}
	}
	if c.protocol.Load() < api.EventProtocolVersion {
		return &api.Error{
			Code:    api.CodeProtocolIncompatible,
			Message: fmt.Sprintf("event query APIs require server protocol %d", api.EventProtocolVersion),
		}
	}
	return nil
}

func encodeEventStreamQuery(opts api.EventStreamOptions, includeProjects bool) url.Values {
	q := url.Values{}
	if opts.Cursor != "" {
		q.Set("cursor", opts.Cursor)
	}
	if opts.Wait != 0 {
		secs := int(opts.Wait / time.Second)
		if opts.Wait < 0 && secs == 0 {
			secs = -1
		}
		q.Set("wait", strconv.Itoa(secs))
	}
	if opts.Limit != 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if includeProjects && len(opts.Projects) > 0 {
		q.Set("projects", strings.Join(opts.Projects, ","))
	}
	if len(opts.Types) > 0 {
		q.Set("types", strings.Join(opts.Types, ","))
	}
	return q
}

func encodeEventHistoryQuery(opts api.EventHistoryOptions, includeProjects bool) url.Values {
	q := url.Values{}
	if includeProjects && len(opts.Projects) > 0 {
		q.Set("projects", strings.Join(opts.Projects, ","))
	}
	if opts.TaskID != "" {
		q.Set("task_id", opts.TaskID)
	}
	if opts.GroupID != "" {
		q.Set("group_id", opts.GroupID)
	}
	if len(opts.Types) > 0 {
		q.Set("types", strings.Join(opts.Types, ","))
	}
	if opts.Since != nil {
		q.Set("since", opts.Since.UTC().Format(time.RFC3339Nano))
	}
	if opts.Until != nil {
		q.Set("until", opts.Until.UTC().Format(time.RFC3339Nano))
	}
	if opts.AfterSeq != 0 {
		q.Set("after_seq", strconv.FormatUint(opts.AfterSeq, 10))
	}
	if opts.BeforeSeq != 0 {
		q.Set("before_seq", strconv.FormatUint(opts.BeforeSeq, 10))
	}
	if opts.Order != "" {
		q.Set("order", opts.Order)
	}
	if opts.Limit != 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	return q
}

// Events reads the server-wide incremental event stream, requiring Protocol 11.
func (c *Client) Events(ctx context.Context, opts api.EventStreamOptions) (api.EventPage, error) {
	if err := c.requireEventProtocol(ctx); err != nil {
		return api.EventPage{}, err
	}
	var page api.EventPage
	err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/events", query: encodeEventStreamQuery(opts, true)}, &page)
	return page, err
}

// EventsHistory queries historical events across the server, requiring Protocol 11.
func (c *Client) EventsHistory(ctx context.Context, opts api.EventHistoryOptions) (api.EventHistoryPage, error) {
	if err := c.requireEventProtocol(ctx); err != nil {
		return api.EventHistoryPage{}, err
	}
	var page api.EventHistoryPage
	err := c.do(ctx, call{method: http.MethodGet, path: "/api/v1/events/history", query: encodeEventHistoryQuery(opts, true)}, &page)
	return page, err
}

// Project scopes calls to one project.
type Project struct {
	c  *Client
	id string
}

// ID is the server-assigned project ID.
func (p *Project) ID() string { return p.id }

func (p *Project) path(parts ...string) string {
	escaped := make([]string, 0, len(parts)+2)
	escaped = append(escaped, "/api/v1/projects", url.PathEscape(p.id))
	escaped = append(escaped, parts...)
	return strings.Join(escaped, "/")
}

func taskPath(id string, rest ...string) []string {
	return append([]string{"tasks", url.PathEscape(id)}, rest...)
}

// Info reads the project itself by its ID; it registers nothing.
func (p *Project) Info(ctx context.Context) (api.Project, error) {
	var info api.Project
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path()}, &info)
	return info, err
}

// List reads the task list, optionally limited to one state.
func (p *Project) List(ctx context.Context, state string) (api.TaskList, error) {
	return p.ListWithOptions(ctx, api.TaskListOptions{State: state})
}

// ListWithOptions lists tasks with optional filters, title search and pagination.
func (p *Project) ListWithOptions(ctx context.Context, options api.TaskListOptions) (api.TaskList, error) {
	var l api.TaskList
	q := url.Values{}
	for name, value := range map[string]string{
		"state": options.State, "assignee": options.Assignee, "submitter": options.Submitter,
		"group": options.Group, "q": options.Search, "cursor": options.Cursor, "decision_mode": string(options.DecisionMode),
	} {
		if value != "" {
			q.Set(name, value)
		}
	}
	if options.Limit != 0 {
		q.Set("limit", strconv.Itoa(options.Limit))
	}
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("tasks"), query: q}, &l)
	return l, err
}

// Show reads one task.
func (p *Project) Show(ctx context.Context, id string) (api.Task, error) {
	var t api.Task
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path(taskPath(id)...)}, &t)
	return t, err
}

// NewTask creates a backlog card.
func (p *Project) NewTask(ctx context.Context, key string, req api.NewTask) (api.Task, error) {
	var t api.Task
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("tasks"), body: req, key: key}, &t)
	return t, err
}

// Assign changes the person assigned to a task, independently of its claim.
func (p *Project) Assign(ctx context.Context, key, id string, req api.Assign) (api.Task, error) {
	var t api.Task
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path(taskPath(id, "assignee")...), body: req, key: key}, &t)
	return t, err
}

// Confirm admits a request card to todo at the expected revision.
func (p *Project) Confirm(ctx context.Context, key, id string, req api.Confirm) (api.Task, error) {
	var t api.Task
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path(taskPath(id, "confirm")...), body: req, key: key}, &t)
	return t, err
}

func documentPath(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// Document reads one card document.
func (p *Project) Document(ctx context.Context, id, path string) (api.Document, error) {
	var d api.Document
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path(taskPath(id, "documents", documentPath(path))...)}, &d)
	return d, err
}

// PutDocument publishes a document under compare-and-swap; claim is required
// while the task is claimed.
func (p *Project) PutDocument(ctx context.Context, key, id string, doc api.Document, claim *Claim) (api.Task, error) {
	sum := sha256.Sum256([]byte(doc.Text))
	doc.SHA256 = hex.EncodeToString(sum[:])
	var t api.Task
	err := p.c.do(ctx, call{method: http.MethodPut, path: p.path(taskPath(id, "documents", documentPath(doc.Path))...), body: doc, key: key, claim: claim}, &t)
	return t, err
}

// Move changes the state of a task outside of claims.
func (p *Project) Move(ctx context.Context, key, id string, req api.Move, claim *Claim) (api.Task, error) {
	var t api.Task
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path(taskPath(id, "move")...), body: req, key: key, claim: claim}, &t)
	return t, err
}

// Claim moves a todo task into working for one execution.
func (p *Project) Claim(ctx context.Context, key, id string, req api.ClaimRequest) (api.ClaimGrant, error) {
	var g api.ClaimGrant
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path(taskPath(id, "claim")...), body: req, key: key}, &g)
	return g, err
}

// Takeover hands a lost claim to a new execution.
func (p *Project) Takeover(ctx context.Context, key, id string, req api.ClaimRequest) (api.ClaimGrant, error) {
	if req.ExpectedRevision == 0 {
		observed, err := p.Show(ctx, id)
		if err != nil {
			return api.ClaimGrant{}, err
		}
		req.ExpectedRevision = observed.Revision
	}
	var g api.ClaimGrant
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path(taskPath(id, "takeover")...), body: req, key: key}, &g)
	return g, err
}

// Reclaim moves a review task back into working for a new execution after its
// previous lease ended. Callers must pass the observed ExpectedRevision so
// retries with the same idempotency key send an identical request body.
func (p *Project) Reclaim(ctx context.Context, key, id string, req api.ClaimRequest) (api.ClaimGrant, error) {
	var g api.ClaimGrant
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path(taskPath(id, "reclaim")...), body: req, key: key}, &g)
	return g, err
}

// Execution records a launcher fact of the holder's execution.
func (p *Project) Execution(ctx context.Context, key, id string, update api.ExecutionUpdate, claim Claim) (api.Task, error) {
	var t api.Task
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path(taskPath(id, "execution")...), body: update, key: key, claim: &claim}, &t)
	return t, err
}

// Renew extends the lease of claim.
func (p *Project) Renew(ctx context.Context, id string, claim Claim) (api.Renewal, error) {
	var r api.Renewal
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path(taskPath(id, "renew")...), claim: &claim, key: NewKey()}, &r)
	return r, err
}

// Requests lists the collaboration requests of a task.
func (p *Project) Requests(ctx context.Context, id string) ([]api.CollabRequest, error) {
	var out []api.CollabRequest
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path(taskPath(id, "requests")...)}, &out)
	return out, err
}

// CreateRequest asks the holder of a task to act.
func (p *Project) CreateRequest(ctx context.Context, key, id string, req api.NewCollabRequest) (api.CollabRequest, error) {
	if req.FromClient == "" {
		req.FromClient = p.c.clientID
	}
	var r api.CollabRequest
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path(taskPath(id, "requests")...), body: req, key: key}, &r)
	return r, err
}

// AnswerRequest settles a request as its holder.
func (p *Project) AnswerRequest(ctx context.Context, key, id, requestID string, answer api.CollabAnswer, claim Claim) (api.CollabRequest, error) {
	var r api.CollabRequest
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path(taskPath(id, "requests", url.PathEscape(requestID), "answer")...), body: answer, key: key, claim: &claim}, &r)
	return r, err
}

// Events long-polls the change log after cursor for up to wait.
func (p *Project) Events(ctx context.Context, cursor string, wait time.Duration) (api.EventPage, error) {
	var page api.EventPage
	q := url.Values{"cursor": {cursor}, "wait": {strconv.Itoa(int(wait / time.Second))}}
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("events"), query: q}, &page)
	return page, err
}

// EventsWithOptions reads the project's incremental event stream with Protocol 11
// limit and type filter options.
func (p *Project) EventsWithOptions(ctx context.Context, opts api.EventStreamOptions) (api.EventPage, error) {
	if err := p.c.requireEventProtocol(ctx); err != nil {
		return api.EventPage{}, err
	}
	var page api.EventPage
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("events"), query: encodeEventStreamQuery(opts, false)}, &page)
	return page, err
}

// EventsHistory queries keyset-paginated historical events for this project,
// requiring Protocol 11.
func (p *Project) EventsHistory(ctx context.Context, opts api.EventHistoryOptions) (api.EventHistoryPage, error) {
	if err := p.c.requireEventProtocol(ctx); err != nil {
		return api.EventHistoryPage{}, err
	}
	var page api.EventHistoryPage
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("events", "history"), query: encodeEventHistoryQuery(opts, false)}, &page)
	return page, err
}

// ReviewPlan publishes a review plan; body is the board plan JSON.
func (p *Project) ReviewPlan(ctx context.Context, key string, plan any, claim *Claim) (json.RawMessage, error) {
	var out json.RawMessage
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("reviews", "plan"), body: plan, key: key, claim: claim}, &out)
	return out, err
}

// ReviewAggregate publishes the disposition view of a batch.
func (p *Project) ReviewAggregate(ctx context.Context, key, batch string, claim *Claim) (json.RawMessage, error) {
	var out json.RawMessage
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("reviews", "batches", url.PathEscape(batch), "aggregate"), key: key, claim: claim}, &out)
	return out, err
}

// ReviewBatchView reads the published view of a batch.
func (p *Project) ReviewBatchView(ctx context.Context, batch string) (json.RawMessage, error) {
	var out json.RawMessage
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("reviews", "batches", url.PathEscape(batch), "view")}, &out)
	return out, err
}

// ReviewClose closes a batch with the closure request and client Git evidence.
func (p *Project) ReviewClose(ctx context.Context, key string, request any, claim *Claim) (json.RawMessage, error) {
	var out json.RawMessage
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("reviews", "close"), body: request, key: key, claim: claim}, &out)
	return out, err
}

// ReviewProgress reads the review gate progress of a task.
func (p *Project) ReviewProgress(ctx context.Context, task string) (json.RawMessage, error) {
	var out json.RawMessage
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("reviews", "progress", url.PathEscape(task))}, &out)
	return out, err
}

// ImportIssue publishes an issue snapshot through the server's atomic importer.
func (p *Project) ImportIssue(ctx context.Context, key string, request api.IssueImport) (json.RawMessage, error) {
	var out json.RawMessage
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("issues", "import"), body: request, key: key}, &out)
	return out, err
}

// IssueIndex reads the canonical issue-to-card bindings of the server board.
func (p *Project) IssueIndex(ctx context.Context) (json.RawMessage, error) {
	var out json.RawMessage
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("issues", "index")}, &out)
	return out, err
}

// ReviewAction invokes a controlled evidence producer. The server accepts only
// the declared review actions and decodes each payload into its domain type.
func (p *Project) ReviewAction(ctx context.Context, key, action string, payload any, claim *Claim) (json.RawMessage, error) {
	var out json.RawMessage
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("reviews", "actions", url.PathEscape(action)), body: payload, key: key, claim: claim}, &out)
	return out, err
}

// ReviewResource reads published review metadata, independent of a client CWD.
func (p *Project) ReviewResource(ctx context.Context, kind, id string) (json.RawMessage, error) {
	var out json.RawMessage
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("reviews", kind, url.PathEscape(id))}, &out)
	return out, err
}

// PreparePublication stores immutable material before holder confirmation.
func (p *Project) PreparePublication(ctx context.Context, request api.PublicationPrepare) (api.Publication, error) {
	if len(request.Members) > api.RosterPartLimit && request.Roster == nil {
		return p.preparePublicationRoster(ctx, request)
	}
	var out api.Publication
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("publications"), body: request}, &out)
	return out, err
}

// Publication reads a prepared or completed joint publication.
func (p *Project) Publication(ctx context.Context, id string) (api.Publication, error) {
	var out api.Publication
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("publications", url.PathEscape(id))}, &out)
	return out, err
}

// ConfirmPublication binds this holder's approval to the exact version/digest.
func (p *Project) ConfirmPublication(ctx context.Context, id string, approval api.PublicationApproval, proof Claim) (api.Publication, error) {
	var out api.Publication
	err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("publications", url.PathEscape(id), "confirm"), body: approval, claim: &proof}, &out)
	return out, err
}

// Policy reads the project policy; revision 0 when the project has none.
func (p *Project) Policy(ctx context.Context) (api.ProjectPolicy, error) {
	var policy api.ProjectPolicy
	err := p.c.do(ctx, call{method: http.MethodGet, path: p.path("policy")}, &policy)
	return policy, err
}

// PutPolicy writes the whole project policy while its revision is
// write.ExpectedRevision. A retry with the same key returns the first answer.
func (p *Project) PutPolicy(ctx context.Context, key string, write api.PolicyWrite) (api.ProjectPolicy, error) {
	var policy api.ProjectPolicy
	err := p.c.do(ctx, call{method: http.MethodPut, path: p.path("policy"), body: write, key: key}, &policy)
	return policy, err
}
