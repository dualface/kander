package hooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/version"
)

// Webhook delivery HTTP headers.
const (
	HeaderWebhookTimestamp = "Kander-Webhook-Timestamp"
	HeaderWebhookSignature = "Kander-Webhook-Signature"
	HeaderHookEventID      = "Kander-Event-Id"
	HeaderHookEventType    = "Kander-Event-Type"
	HeaderDeliveryID       = "Kander-Delivery-Id"
	HeaderDeliveryAttempt  = "Kander-Delivery-Attempt"
)

var errPrivateWebhookTarget = errors.New("webhook target IP is blocked by private-network SSRF policy")

// DeliveryInput carries the event, persisted delivery identity, and host
// metadata for one hook execution attempt.
type DeliveryInput struct {
	DeliveryID  int64
	Attempt     int
	MaxAttempts int
	ServerURL   string
	ProjectRoot string
	Event       api.Event
	RawPayload  []byte
}

// DeliveryResult summarizes one delivery attempt across Webhook and Exec drivers.
type DeliveryResult struct {
	Succeeded  bool
	Retryable  bool
	StatusCode int
	RetryAfter time.Duration
	Duration   time.Duration
	Error      string
}

// WebhookDriverOptions configures the HTTP webhook delivery driver.
// The zero value is fail-safe: AllowPrivateWebhookTargets == false denies
// private, loopback, link-local, metadata, CGNAT, and multicast target IPs.
type WebhookDriverOptions struct {
	AllowPrivateWebhookTargets bool
	LookupEnv                  func(string) (string, bool)
	Now                        func() time.Time
	Version                    string
}

// WebhookDriver delivers events over HTTP(S) with send-time env expansion,
// optional HMAC-SHA256 signing, zero redirects, and SSRF dial control.
type WebhookDriver struct {
	allowPrivate bool
	lookupEnv    func(string) (string, bool)
	now          func() time.Time
	userAgent    string
	transport    *http.Transport
}

// NewWebhookDriver constructs a WebhookDriver from opts.
func NewWebhookDriver(opts WebhookDriverOptions) *WebhookDriver {
	lookup := opts.LookupEnv
	if lookup == nil {
		lookup = os.LookupEnv
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	ver := strings.TrimSpace(opts.Version)
	if ver == "" {
		ver = version.String()
	}

	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	var proxyFn func(*http.Request) (*url.URL, error)
	if opts.AllowPrivateWebhookTargets {
		proxyFn = http.ProxyFromEnvironment
	} else {
		dialer.Control = rejectPrivateTargetControl
	}
	transport := &http.Transport{
		Proxy:                 proxyFn,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &WebhookDriver{
		allowPrivate: opts.AllowPrivateWebhookTargets,
		lookupEnv:    lookup,
		now:          now,
		userAgent:    "kander-hook/" + ver,
		transport:    transport,
	}
}

// CloseIdleConnections releases idle HTTP connections held by the driver.
func (d *WebhookDriver) CloseIdleConnections() {
	if d != nil && d.transport != nil {
		d.transport.CloseIdleConnections()
	}
}

// WebhookPreview describes a sanitized dry-run HTTP request for kander hook test.
type WebhookPreview struct {
	Method        string            `json:"method"`
	URL           string            `json:"url"`
	Headers       map[string]string `json:"headers"`
	Signed        bool              `json:"signed"`
	AllowPrivate  bool              `json:"allow_private"`
	PayloadLength int               `json:"payload_length"`
}

// PreviewWebhook constructs a sanitized dry-run representation of the webhook
// request without expanding any ${ENV_VAR} values or reading signing secrets.
func (d *WebhookDriver) PreviewWebhook(def Definition, input DeliveryInput) WebhookPreview {
	headers := make(map[string]string)
	if def.Webhook != nil {
		for k, v := range def.Webhook.Headers {
			headers[k] = SanitizeEnvTemplate(v)
		}
	}
	std := standardWebhookHeaders(def, input, d.userAgent)
	for k, v := range std {
		headers[k] = v
	}
	signed := def.Webhook != nil && def.Webhook.Signing != nil
	if signed {
		headers[HeaderWebhookTimestamp] = "<unix-timestamp>"
		headers[HeaderWebhookSignature] = "sha256=<redacted>"
	}
	payload, _ := canonicalEventPayload(input)
	return WebhookPreview{
		Method:        def.Webhook.EffectiveMethod(),
		URL:           SanitizeEnvTemplate(def.Webhook.URL),
		Headers:       headers,
		Signed:        signed,
		AllowPrivate:  d.allowPrivate,
		PayloadLength: len(payload),
	}
}

// Deliver sends one webhook HTTP request and classifies the outcome.
func (d *WebhookDriver) Deliver(ctx context.Context, def Definition, input DeliveryInput) DeliveryResult {
	start := d.now()
	if def.Webhook == nil {
		return DeliveryResult{
			Succeeded: false,
			Retryable: false,
			Duration:  d.now().Sub(start),
			Error:     "webhook configuration is missing",
		}
	}

	expandedURL, err := ExpandEnvTemplate(def.Webhook.URL, d.lookupEnv)
	if err != nil {
		return DeliveryResult{
			Retryable: true,
			Duration:  d.now().Sub(start),
			Error:     fmt.Sprintf("expand webhook.url: %v", err),
		}
	}
	parsedURL, err := url.Parse(expandedURL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return DeliveryResult{
			Retryable: false,
			Duration:  d.now().Sub(start),
			Error:     fmt.Sprintf("expanded webhook.url %q is not a valid http/https URL", SanitizeEnvTemplate(def.Webhook.URL)),
		}
	}

	customHeaders := make(map[string]string, len(def.Webhook.Headers))
	for k, rawVal := range def.Webhook.Headers {
		val, err := ExpandEnvTemplate(rawVal, d.lookupEnv)
		if err != nil {
			return DeliveryResult{
				Retryable: true,
				Duration:  d.now().Sub(start),
				Error:     fmt.Sprintf("expand webhook.headers[%q]: %v", k, err),
			}
		}
		customHeaders[k] = val
	}

	payload, err := canonicalEventPayload(input)
	if err != nil {
		return DeliveryResult{
			Retryable: false,
			Duration:  d.now().Sub(start),
			Error:     fmt.Sprintf("marshal event payload: %v", err),
		}
	}

	var signTS, signHeader string
	if def.Webhook.Signing != nil {
		secret, err := d.resolveSigningSecret(def.DefinitionDir, def.Webhook.Signing, d.lookupEnv)
		if err != nil {
			return DeliveryResult{
				Retryable: false,
				Duration:  d.now().Sub(start),
				Error:     fmt.Sprintf("resolve webhook signing secret: %v", err),
			}
		}
		ts := d.now().UTC().Unix()
		signTS = strconv.FormatInt(ts, 10)
		signHeader = ComputeWebhookSignature(secret, ts, payload)
	}

	reqCtx, cancel := context.WithTimeout(ctx, def.Webhook.EffectiveTimeout())
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, def.Webhook.EffectiveMethod(), expandedURL, bytes.NewReader(payload))
	if err != nil {
		return DeliveryResult{
			Retryable: false,
			Duration:  d.now().Sub(start),
			Error:     fmt.Sprintf("build webhook request for %q failed: invalid request", SanitizeEnvTemplate(def.Webhook.URL)),
		}
	}
	for k, v := range customHeaders {
		req.Header.Set(k, v)
	}
	for k, v := range standardWebhookHeaders(def, input, d.userAgent) {
		req.Header.Set(k, v)
	}
	if signHeader != "" {
		req.Header.Set(HeaderWebhookTimestamp, signTS)
		req.Header.Set(HeaderWebhookSignature, signHeader)
	}

	httpClient := &http.Client{
		Transport: d.transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := httpClient.Do(req)
	duration := d.now().Sub(start)
	if err != nil {
		if errors.Is(err, errPrivateWebhookTarget) {
			return DeliveryResult{
				Retryable: false,
				Duration:  duration,
				Error:     errPrivateWebhookTarget.Error(),
			}
		}
		return DeliveryResult{
			Retryable: true,
			Duration:  duration,
			Error:     classifyWebhookTransportError(err),
		}
	}
	defer resp.Body.Close()

	// Drain up to MaxErrorBodyBytes to allow HTTP keep-alive connection reuse
	// without retaining or persisting any untrusted remote response body bytes.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxErrorBodyBytes))

	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		return DeliveryResult{
			Succeeded:  true,
			StatusCode: resp.StatusCode,
			Duration:   duration,
		}
	}

	errMsg := formatWebhookStatusError(resp.StatusCode)

	retryable := resp.StatusCode == http.StatusRequestTimeout ||
		resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode >= 500 && resp.StatusCode <= 599)

	var retryAfter time.Duration
	if resp.StatusCode == http.StatusTooManyRequests {
		retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), d.now(), def.EffectiveMaxBackoff())
	}

	return DeliveryResult{
		Succeeded:  false,
		Retryable:  retryable,
		StatusCode: resp.StatusCode,
		RetryAfter: retryAfter,
		Duration:   duration,
		Error:      errMsg,
	}
}

// ComputeWebhookSignature computes the canonical timestamp-bound HMAC-SHA256
// header value ("sha256=<hex>") over "<unix_ts>.<body>".
func ComputeWebhookSignature(secret string, unixTimestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(strconv.AppendInt(nil, unixTimestamp, 10))
	mac.Write([]byte{'.'})
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (d *WebhookDriver) resolveSigningSecret(defDir string, signing *WebhookSigning, lookup func(string) (string, bool)) (string, error) {
	if signing.SecretEnv != "" {
		val, ok := lookup(signing.SecretEnv)
		if !ok || val == "" {
			return "", fmt.Errorf("signing secret_env %q is not set or empty", signing.SecretEnv)
		}
		return val, nil
	}
	return ReadSecretFile(defDir, signing.SecretFile)
}

func standardWebhookHeaders(def Definition, input DeliveryInput, userAgent string) map[string]string {
	eventID := input.Event.EventID
	if eventID == "" {
		eventID = fmt.Sprintf("seq:%d", input.Event.Seq)
	}
	attempt := max(input.Attempt, 1)
	return map[string]string{
		"Content-Type":        "application/json; charset=utf-8",
		"User-Agent":          userAgent,
		HeaderHookEventID:     eventID,
		HeaderHookEventType:   input.Event.Type,
		api.HeaderEventSource: "hook:" + def.Name,
		api.HeaderEventHop:    strconv.Itoa(input.Event.Hop + 1),
		HeaderDeliveryID:      strconv.FormatInt(input.DeliveryID, 10),
		HeaderDeliveryAttempt: strconv.Itoa(attempt),
	}
}

func canonicalEventPayload(input DeliveryInput) ([]byte, error) {
	if len(input.RawPayload) > 0 {
		return input.RawPayload, nil
	}
	return json.Marshal(input.Event)
}

func parseRetryAfter(raw string, now time.Time, maxBackoff time.Duration) time.Duration {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0
	}
	if secs, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		d := time.Duration(secs) * time.Second
		if maxBackoff > 0 && d > maxBackoff {
			return maxBackoff
		}
		return d
	}
	if at, err := http.ParseTime(trimmed); err == nil {
		d := at.Sub(now)
		if d <= 0 {
			return 0
		}
		if maxBackoff > 0 && d > maxBackoff {
			return maxBackoff
		}
		return d
	}
	return 0
}

// formatWebhookStatusError builds a persisted diagnostic summary strictly from
// the local HTTP status code, RFC status text, and error category so untrusted
// remote response bodies or status lines can never leak expanded credentials.
func formatWebhookStatusError(statusCode int) string {
	var category string
	switch {
	case statusCode >= 300 && statusCode <= 399:
		category = "redirects disabled"
	case statusCode == http.StatusRequestTimeout:
		category = "request timeout"
	case statusCode == http.StatusTooManyRequests:
		category = "rate limited"
	case statusCode >= 400 && statusCode <= 499:
		category = "client error"
	case statusCode >= 500 && statusCode <= 599:
		category = "server error"
	default:
		category = "unexpected status"
	}
	if text := http.StatusText(statusCode); text != "" {
		return fmt.Sprintf("HTTP %d %s (%s)", statusCode, text, category)
	}
	return fmt.Sprintf("HTTP %d (%s)", statusCode, category)
}

// classifyWebhookTransportError maps a transport failure to a fixed local
// diagnostic category without interpolating expanded URLs, hostnames, TLS
// certificates, or proxy responses.
func classifyWebhookTransportError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "webhook request timed out"
	}
	if errors.Is(err, context.Canceled) {
		return "webhook request canceled"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "webhook transport timeout"
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "webhook DNS lookup failed"
	}
	var (
		unknownAuth x509.UnknownAuthorityError
		hostErr     x509.HostnameError
		certErr     x509.CertificateInvalidError
		recErr      tls.RecordHeaderError
		alertErr    tls.AlertError
	)
	if errors.As(err, &unknownAuth) || errors.As(err, &hostErr) || errors.As(err, &certErr) ||
		errors.As(err, &recErr) || errors.As(err, &alertErr) {
		return "webhook TLS handshake failed"
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "webhook connection closed unexpectedly"
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		switch opErr.Op {
		case "dial", "read", "write":
			return "webhook network " + opErr.Op + " failed"
		default:
			return "webhook network error"
		}
	}
	return "webhook transport error"
}

// --- SSRF IP classification & net.Dialer.Control ---

var extraBlockedPrefixes = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),      // RFC 1122 "this network"
	netip.MustParsePrefix("100.64.0.0/10"),  // RFC 6598 CGNAT
	netip.MustParsePrefix("192.0.0.0/24"),   // RFC 6890 IETF protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"),  // RFC 2544 benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),    // RFC 1112 reserved & broadcast
	netip.MustParsePrefix("64:ff9b::/96"),   // RFC 6052 NAT64 well-known
	netip.MustParsePrefix("64:ff9b:1::/48"), // RFC 8215 NAT64 local-use
	netip.MustParsePrefix("100::/64"),       // RFC 6666 discard-only
}

func isDisallowedWebhookAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	addr = addr.Unmap()
	if addr.IsUnspecified() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() {
		return true
	}
	for _, prefix := range extraBlockedPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func rejectPrivateTargetControl(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: invalid address %q", errPrivateWebhookTarget, address)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: unparseable IP %q", errPrivateWebhookTarget, host)
	}
	if isDisallowedWebhookAddr(addr) {
		return fmt.Errorf("%w: %s", errPrivateWebhookTarget, addr.Unmap())
	}
	return nil
}
