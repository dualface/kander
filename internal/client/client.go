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

type transportValue struct{ transport http.RoundTripper }

var defaultTransport atomic.Pointer[transportValue]

func SetDefaultTransport(transport http.RoundTripper) {
	if transport == nil {
		defaultTransport.Store(nil)
		return
	}
	defaultTransport.Store(&transportValue{transport: transport})
}

func configuredTransport() http.RoundTripper {
	if current := defaultTransport.Load(); current != nil {
		return current.transport
	}
	return nil
}

type Client struct {
	base     *url.URL
	http     *http.Client
	clientID string
	protocol *atomic.Int64

	Retries int
	Backoff time.Duration
}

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

func (c *Client) ClientID() string { return c.clientID }

func (c *Client) WithIdentity(clientID string) (*Client, error) {
	if !api.ValidIdentity(clientID) {
		return nil, fmt.Errorf("client id %q is not a valid identity", clientID)
	}
	identified := *c
	identified.clientID = clientID
	return &identified, nil
}

func (c *Client) ServerURL() string { return c.base.String() }

func (c *Client) ProxyConfigured() (bool, error) {
	transport := c.http.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	direct, ok := transport.(*http.Transport)
	if !ok {
		return true, nil
	}
	if direct.Proxy == nil {
		return false, nil
	}
	proxy, err := direct.Proxy(&http.Request{URL: c.base})
	return proxy != nil, err
}

type Claim struct {
	ReviewWriter       string
	PublicationPayload json.RawMessage
	PublicationID      string
	Members            map[string]api.ClaimProof
	Token              string
	Generation         uint64
}

func (c *Claim) WithPolicyRevision(revision uint64) (*Claim, error) {
	if c == nil || len(c.PublicationPayload) == 0 || revision == 0 {
		return c, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(c.PublicationPayload, &fields); err != nil || fields == nil {
		return nil, errors.New("frozen publication payload is not a JSON object")
	}
	fields["policy_revision"] = json.RawMessage(strconv.FormatUint(revision, 10))
	payload, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	copied := *c
	copied.PublicationPayload = payload
	return &copied, nil
}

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

func doJSON[T any](ctx context.Context, c *Client, in call) (T, error) {
	var out T
	err := c.do(ctx, in, &out)
	return out, err
}

func (c *Client) do(ctx context.Context, in call, out any) error {
	return c.send(ctx, in, out)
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

func (c *Client) once(ctx context.Context, in call, target string, payload []byte, out any) (bool, error) {
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, in.method, target, body)
	if err != nil {
		return false, err
	}
	c.setBaseHeaders(req)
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
		if json.Unmarshal(data, e) != nil || strings.TrimSpace(e.Code) == "" {
			e.Code, e.Message = api.CodeInternal, strings.TrimSpace(string(data))
			return resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusGatewayTimeout, &NonKanderHTTPError{API: e}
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

func (c *Client) applyEventLoopHeaders(req *http.Request) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead && c.requestProtocol() >= api.EventProtocolVersion {
		applyEventLoopEnvHeaders(req.Header)
	}
}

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

type TransportError struct{ Err error }

func (e *TransportError) Error() string { return "server unreachable: " + e.Err.Error() }
func (e *TransportError) Unwrap() error { return e.Err }

func IsUnreachable(err error) bool {
	var t *TransportError
	return errors.As(err, &t)
}

type NonKanderHTTPError struct{ API *api.Error }

func (e *NonKanderHTTPError) Error() string { return e.API.Error() }
func (e *NonKanderHTTPError) Unwrap() error { return e.API }

func IsNonKanderHTTP(err error) bool {
	var nonKander *NonKanderHTTPError
	return errors.As(err, &nonKander)
}

func IsKanderAPIError(err error) bool {
	if IsNonKanderHTTP(err) {
		return false
	}
	var apiErr *api.Error
	return errors.As(err, &apiErr)
}

func IsValidVersionInfo(v api.VersionInfo) bool {
	return v.Protocol > 0 && v.MinProtocol > 0 && strings.TrimSpace(v.ServerVersion) != ""
}

type VersionProbeResult struct {
	Status int
	Body   []byte
}

func (c *Client) ProbeVersion(ctx context.Context) (VersionProbeResult, error) {
	u := *c.base
	u.RawPath = c.base.EscapedPath() + "/api/v1/version"
	var err error
	if u.Path, err = url.PathUnescape(u.RawPath); err != nil {
		return VersionProbeResult{}, fmt.Errorf("request path %q: %w", "/api/v1/version", err)
	}
	u.RawQuery = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return VersionProbeResult{}, err
	}
	c.setBaseHeaders(req)
	req.Header.Set(api.HeaderOperationID, operationID(""))
	resp, err := c.http.Do(req)
	if err != nil {
		return VersionProbeResult{}, &TransportError{Err: err}
	}
	defer resp.Body.Close()
	const probeBodyLimit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, probeBodyLimit+1))
	if err != nil {
		return VersionProbeResult{Status: resp.StatusCode}, &TransportError{Err: err}
	}
	if len(data) > probeBodyLimit {
		return VersionProbeResult{Status: resp.StatusCode}, &TransportError{Err: errors.New("probe response exceeds size limit")}
	}
	return VersionProbeResult{Status: resp.StatusCode, Body: data}, nil
}

func (c *Client) Version(ctx context.Context) (api.VersionInfo, error) {
	return doJSON[api.VersionInfo](ctx, c, call{method: http.MethodGet, path: "/api/v1/version"})
}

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

func (c *Client) Protocol() int { return int(c.protocol.Load()) }

func (c *Client) requestProtocol() int {
	if protocol := c.Protocol(); protocol > 0 {
		return min(protocol, api.ProtocolVersion)
	}
	return api.ProtocolVersion
}

func (c *Client) Ready(ctx context.Context) (api.Health, error) {
	return doJSON[api.Health](ctx, c, call{method: http.MethodGet, path: "/api/v1/ready"})
}

func (c *Client) Register(ctx context.Context, name, remote string) (api.Project, error) {
	return c.register(ctx, api.RegisterProject{Name: name, Remote: remote})
}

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
	return doJSON[api.Project](ctx, c, call{method: http.MethodPost, path: "/api/v1/projects", body: request})
}

func (c *Client) Projects(ctx context.Context) (api.ProjectList, error) {
	return doJSON[api.ProjectList](ctx, c, call{method: http.MethodGet, path: "/api/v1/projects"})
}

func (c *Client) ProjectByName(ctx context.Context, name string) (api.Project, error) {
	return doJSON[api.Project](ctx, c, call{method: http.MethodGet, path: "/api/v1/projects", query: url.Values{"name": {name}}})
}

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
	if opts.TaskID != "" {
		q.Set("task_id", opts.TaskID)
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

func (c *Client) Events(ctx context.Context, opts api.EventStreamOptions) (api.EventPage, error) {
	if err := c.requireEventProtocol(ctx); err != nil {
		return api.EventPage{}, err
	}
	return doJSON[api.EventPage](ctx, c, call{method: http.MethodGet, path: "/api/v1/events", query: encodeEventStreamQuery(opts, true)})
}

func (c *Client) EventsHistory(ctx context.Context, opts api.EventHistoryOptions) (api.EventHistoryPage, error) {
	if err := c.requireEventProtocol(ctx); err != nil {
		return api.EventHistoryPage{}, err
	}
	return doJSON[api.EventHistoryPage](ctx, c, call{method: http.MethodGet, path: "/api/v1/events/history", query: encodeEventHistoryQuery(opts, true)})
}

func (c *Client) Heartbeat(ctx context.Context, hb api.HostHeartbeat, wait time.Duration) (api.HostHeartbeatResult, error) {
	q := url.Values{"wait": {strconv.Itoa(int(wait / time.Second))}}
	return doJSON[api.HostHeartbeatResult](ctx, c, call{method: http.MethodPost, path: api.HostHeartbeatRoute, query: q, body: hb})
}

func (c *Client) Hosts(ctx context.Context) (api.HostList, error) {
	return doJSON[api.HostList](ctx, c, call{method: http.MethodGet, path: api.HostsRoute})
}
