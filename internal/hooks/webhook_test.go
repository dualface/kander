package hooks

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

func TestWebhookDriverHMACHeadersAndSecretRedaction(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	secretFile := filepath.Join(dir, "webhook.secret")
	const signingSecret = "whsec_super_secret_key_999"
	if err := os.WriteFile(secretFile, []byte(signingSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	fixedNow := time.Date(2026, 12, 15, 11, 22, 33, 0, time.UTC)

	var (
		gotMethod  string
		gotPath    string
		gotHeaders http.Header
		gotBody    []byte
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotHeaders = r.Header.Clone()
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	env := map[string]string{
		"PATH_TOKEN":  "tok_url_secret_abc",
		"AUTH_SECRET": "bearer_secret_xyz",
	}
	driver := NewWebhookDriver(WebhookDriverOptions{
		AllowPrivateWebhookTargets: true,
		LookupEnv: func(k string) (string, bool) {
			v, ok := env[k]
			return v, ok
		},
		Now:     func() time.Time { return fixedNow },
		Version: "2.0.0-test",
	})

	def := Definition{
		Name:          "notify-ci",
		Mode:          ModeWebhook,
		DefinitionDir: dir,
		Webhook: &WebhookConfig{
			URL:    srv.URL + "/hooks/${PATH_TOKEN}",
			Method: http.MethodPut,
			Headers: map[string]string{
				"Authorization": "Bearer ${AUTH_SECRET}",
			},
			Signing: &WebhookSigning{
				SecretFile: "{def_dir}/webhook.secret",
			},
		},
	}
	ev := api.Event{
		EventID:   "ep-7:88",
		Seq:       88,
		Type:      api.EventTypeTaskMoved,
		ProjectID: "p-demo",
		State:     "review",
		Hop:       2,
		At:        fixedNow,
	}
	input := DeliveryInput{
		DeliveryID: 55,
		Attempt:    2,
		Event:      ev,
	}

	// Dry-run preview must redact all ${ENV} secrets.
	preview := driver.PreviewWebhook(def, input)
	if strings.Contains(preview.URL, "tok_url_secret_abc") || strings.Contains(preview.Headers["Authorization"], "bearer_secret_xyz") {
		t.Fatalf("PreviewWebhook leaked secret: %+v", preview)
	}
	if !strings.Contains(preview.URL, "<redacted>") || preview.Headers["Authorization"] != "Bearer <redacted>" {
		t.Fatalf("unexpected PreviewWebhook redaction: %+v", preview)
	}

	res := driver.Deliver(ctx, def, input)
	if !res.Succeeded || res.StatusCode != http.StatusAccepted {
		t.Fatalf("Deliver = %+v, want Succeeded=true StatusCode=202", res)
	}
	if gotMethod != http.MethodPut || gotPath != "/hooks/tok_url_secret_abc" {
		t.Fatalf("request = %s %s", gotMethod, gotPath)
	}
	if gotHeaders.Get("Authorization") != "Bearer bearer_secret_xyz" {
		t.Fatalf("Authorization = %q", gotHeaders.Get("Authorization"))
	}
	if gotHeaders.Get(HeaderHookEventID) != "ep-7:88" ||
		gotHeaders.Get(HeaderHookEventType) != api.EventTypeTaskMoved ||
		gotHeaders.Get(api.HeaderEventSource) != "hook:notify-ci" ||
		gotHeaders.Get(api.HeaderEventHop) != "3" ||
		gotHeaders.Get(HeaderDeliveryID) != "55" ||
		gotHeaders.Get(HeaderDeliveryAttempt) != "2" ||
		gotHeaders.Get("User-Agent") != "kander-hook/2.0.0-test" {
		t.Fatalf("unexpected standard headers: %+v", gotHeaders)
	}
	wantSig := ComputeWebhookSignature(signingSecret, fixedNow.Unix(), gotBody)
	if gotHeaders.Get(HeaderWebhookTimestamp) != "1797333753" || gotHeaders.Get(HeaderWebhookSignature) != wantSig {
		t.Fatalf("signature mismatch: ts=%q sig=%q want=%q",
			gotHeaders.Get(HeaderWebhookTimestamp), gotHeaders.Get(HeaderWebhookSignature), wantSig)
	}

	// Verify secret redaction when endpoint fails and echoes secret or transport fails.
	echoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "rejected "+r.URL.Path+" "+r.Header.Get("Authorization")+" "+signingSecret)
	}))
	defer echoSrv.Close()
	def.Webhook.URL = echoSrv.URL + "/hooks/${PATH_TOKEN}"
	echoRes := driver.Deliver(ctx, def, input)
	if echoRes.Succeeded || echoRes.Retryable || echoRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("400 response classification = %+v", echoRes)
	}
	for _, secret := range []string{"tok_url_secret_abc", "bearer_secret_xyz", signingSecret} {
		if strings.Contains(echoRes.Error, secret) {
			t.Fatalf("error leaked secret %q: %q", secret, echoRes.Error)
		}
	}

	// Closed server transport error must also never leak expanded URL token.
	echoSrv.Close()
	netRes := driver.Deliver(ctx, def, input)
	if netRes.Succeeded || !netRes.Retryable {
		t.Fatalf("closed server should be retryable transport failure: %+v", netRes)
	}
	if strings.Contains(netRes.Error, "tok_url_secret_abc") {
		t.Fatalf("transport error leaked URL token: %q", netRes.Error)
	}
}

func TestWebhookDriverZeroValueSSRFProtection(t *testing.T) {
	ctx := t.Context()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Zero-value WebhookDriverOptions MUST block loopback/private targets.
	failSafeDriver := NewWebhookDriver(WebhookDriverOptions{})
	def := Definition{
		Name:    "ssrf-test",
		Mode:    ModeWebhook,
		Webhook: &WebhookConfig{URL: srv.URL},
	}
	ev := api.Event{EventID: "ep1:1", Seq: 1, Type: api.EventTypeTaskMoved}
	res := failSafeDriver.Deliver(ctx, def, DeliveryInput{DeliveryID: 1, Attempt: 1, Event: ev})
	if res.Succeeded || res.Retryable || hits.Load() != 0 {
		t.Fatalf("fail-safe driver must block loopback target without hitting server: res=%+v hits=%d", res, hits.Load())
	}
	if !strings.Contains(res.Error, "SSRF") {
		t.Fatalf("expected SSRF error diagnostic, got %q", res.Error)
	}

	// Verify IP classifier directly across all private/loopback/link-local/metadata/CGNAT/mapped ranges.
	blocked := []string{
		"127.0.0.1", "127.255.255.254", "::1",
		"10.0.0.1", "172.16.0.1", "192.168.1.10", "fc00::1", "fd12:3456::1",
		"169.254.169.254", "fe80::1",
		"100.64.0.1", "0.0.0.0", "::",
		"224.0.0.1", "ff02::1",
		"::ffff:127.0.0.1", "::ffff:169.254.169.254", "::ffff:10.0.0.5",
	}
	for _, raw := range blocked {
		addr := netip.MustParseAddr(raw)
		if !isDisallowedWebhookAddr(addr) {
			t.Errorf("isDisallowedWebhookAddr(%s) = false, want true", raw)
		}
	}
	allowed := []string{"1.1.1.1", "8.8.8.8", "93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946"}
	for _, raw := range allowed {
		addr := netip.MustParseAddr(raw)
		if isDisallowedWebhookAddr(addr) {
			t.Errorf("isDisallowedWebhookAddr(%s) = true, want false", raw)
		}
	}
}

func TestWebhookDriverZeroRedirectsStatusCodesAndBodyCap(t *testing.T) {
	ctx := t.Context()
	var redirectTargetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectTargetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, target.URL, http.StatusFound)
		case "/429":
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, "slow down")
		case "/429-cap":
			w.Header().Set("Retry-After", "9999")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/503":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, strings.Repeat("X", 20*1024))
		case "/408":
			w.WriteHeader(http.StatusRequestTimeout)
		case "/404":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "not found")
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	driver := NewWebhookDriver(WebhookDriverOptions{AllowPrivateWebhookTargets: true})
	ev := api.Event{EventID: "ep1:2", Seq: 2, Type: api.EventTypeTaskMoved}
	makeDef := func(path string) Definition {
		return Definition{
			Name:    "status-test",
			Mode:    ModeWebhook,
			Webhook: &WebhookConfig{URL: srv.URL + path},
			Retry:   &RetryConfig{MaxBackoff: "2m"},
		}
	}

	// 302 redirect must NOT be followed and is permanent (non-retryable).
	r302 := driver.Deliver(ctx, makeDef("/redirect"), DeliveryInput{DeliveryID: 1, Attempt: 1, Event: ev})
	if r302.Succeeded || r302.Retryable || r302.StatusCode != http.StatusFound || redirectTargetHits.Load() != 0 {
		t.Fatalf("redirect handling failed: res=%+v targetHits=%d", r302, redirectTargetHits.Load())
	}

	// 429 parses Retry-After and caps at max_backoff.
	r429 := driver.Deliver(ctx, makeDef("/429"), DeliveryInput{DeliveryID: 2, Attempt: 1, Event: ev})
	if r429.Succeeded || !r429.Retryable || r429.StatusCode != http.StatusTooManyRequests || r429.RetryAfter != 45*time.Second {
		t.Fatalf("429 handling failed: %+v", r429)
	}
	r429Cap := driver.Deliver(ctx, makeDef("/429-cap"), DeliveryInput{DeliveryID: 3, Attempt: 1, Event: ev})
	if !r429Cap.Retryable || r429Cap.RetryAfter != 2*time.Minute {
		t.Fatalf("429 Retry-After cap failed: %+v", r429Cap)
	}

	// 503 is retryable and truncates response body to 8 KiB.
	r503 := driver.Deliver(ctx, makeDef("/503"), DeliveryInput{DeliveryID: 4, Attempt: 1, Event: ev})
	if r503.Succeeded || !r503.Retryable || r503.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("503 handling failed: %+v", r503)
	}
	if len(r503.Error) > MaxErrorBodyBytes {
		t.Fatalf("503 error length = %d, exceeds %d", len(r503.Error), MaxErrorBodyBytes)
	}

	// 408 is retryable.
	r408 := driver.Deliver(ctx, makeDef("/408"), DeliveryInput{DeliveryID: 5, Attempt: 1, Event: ev})
	if !r408.Retryable || r408.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("408 handling failed: %+v", r408)
	}

	// 404 is permanent dead.
	r404 := driver.Deliver(ctx, makeDef("/404"), DeliveryInput{DeliveryID: 6, Attempt: 1, Event: ev})
	if r404.Succeeded || r404.Retryable || r404.StatusCode != http.StatusNotFound {
		t.Fatalf("404 handling failed: %+v", r404)
	}
}
