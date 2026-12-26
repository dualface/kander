package server_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/server"
)

func readAdminToken(t *testing.T, dataDir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dataDir, api.AdminTokenFile))
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	return rec.Token
}

func writeEmbeddedHook(t *testing.T, dataDir, name string, def any) {
	t.Helper()
	dir := filepath.Join(dataDir, hooks.HooksDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func doEmbeddedRequest(t *testing.T, handler http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	req.Header.Set(api.HeaderClientID, "c-test-embed")
	if token != "" {
		req.Header.Set(api.HeaderAdminToken, token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestEmbeddedServerHooksFailSafePolicy(t *testing.T) {
	var hits atomic.Int32
	loopbackTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer loopbackTarget.Close()

	t.Run("disabled_by_default", func(t *testing.T) {
		dataDir := t.TempDir()
		writeEmbeddedHook(t, dataDir, "wh", map[string]any{
			"schema_version": 1,
			"name":           "wh",
			"mode":           "webhook",
			"match":          map[string]any{"events": []string{"project.registered"}},
			"webhook":        map[string]any{"url": loopbackTarget.URL},
		})
		s, err := server.Open(server.Options{
			DataDir: dataDir,
			Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()

		if _, err := os.Stat(filepath.Join(dataDir, hooks.DispatchDBName)); !os.IsNotExist(err) {
			t.Fatalf("expected dispatch.sqlite not to be created when hooks disabled, stat err=%v", err)
		}
		token := readAdminToken(t, dataDir)
		rec := doEmbeddedRequest(t, s.Handler(), http.MethodGet, api.ServerHooksRoute, token, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /server/hooks status=%d body=%s", rec.Code, rec.Body.String())
		}
		var list api.ServerHookList
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		if len(list.Hooks) != 0 {
			t.Fatalf("expected 0 hooks when disabled, got %+v", list.Hooks)
		}
	})

	t.Run("enabled_zero_defaults_deny_exec_and_private_ssrf", func(t *testing.T) {
		hits.Store(0)
		dataDir := t.TempDir()
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		writeEmbeddedHook(t, dataDir, "denied-exec", map[string]any{
			"schema_version": 1,
			"name":           "denied-exec",
			"mode":           "exec",
			"match":          map[string]any{"events": []string{"project.registered"}},
			"exec":           map[string]any{"command": []string{exe}},
		})
		writeEmbeddedHook(t, dataDir, "private-wh", map[string]any{
			"schema_version": 1,
			"name":           "private-wh",
			"mode":           "webhook",
			"match":          map[string]any{"events": []string{"project.registered"}},
			"webhook":        map[string]any{"url": loopbackTarget.URL},
			"retry":          map[string]any{"max_attempts": 1},
		})

		s, err := server.Open(server.Options{
			DataDir: dataDir,
			Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			HooksPolicy: server.ServerHooksPolicy{
				Enabled: true,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()

		handler := s.Handler()
		token := readAdminToken(t, dataDir)

		listRec := doEmbeddedRequest(t, handler, http.MethodGet, api.ServerHooksRoute, token, nil)
		if listRec.Code != http.StatusOK {
			t.Fatalf("GET /server/hooks status=%d body=%s", listRec.Code, listRec.Body.String())
		}
		var list api.ServerHookList
		if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		var foundExecErr bool
		for _, h := range list.Hooks {
			if h.Name == "denied-exec" {
				if h.Active || !strings.Contains(h.Error, "exec hooks are disabled") {
					t.Fatalf("expected denied-exec to fail server policy, got %+v", h)
				}
				foundExecErr = true
			}
		}
		if !foundExecErr {
			t.Fatalf("denied-exec missing from hook list: %+v", list.Hooks)
		}

		regRec := doEmbeddedRequest(t, handler, http.MethodPost, "/api/v1/projects", "", api.RegisterProject{Name: "ssrf-proj"})
		if regRec.Code != http.StatusCreated {
			t.Fatalf("register project status=%d body=%s", regRec.Code, regRec.Body.String())
		}

		deadline := time.Now().Add(10 * time.Second)
		var sawBlocked bool
		for time.Now().Before(deadline) {
			delRec := doEmbeddedRequest(t, handler, http.MethodGet, api.ServerHookDeliveriesRoute+"?hook=private-wh&status=dead", token, nil)
			if delRec.Code == http.StatusOK {
				var page api.ServerHookDeliveryPage
				if json.Unmarshal(delRec.Body.Bytes(), &page) == nil && len(page.Deliveries) == 1 {
					if strings.Contains(page.Deliveries[0].LastError, "private-network SSRF") {
						sawBlocked = true
						break
					}
				}
			}
			time.Sleep(25 * time.Millisecond)
		}
		if !sawBlocked {
			t.Fatalf("expected loopback webhook delivery to fail with private-network SSRF error")
		}
		if hits.Load() != 0 {
			t.Fatalf("loopback webhook received %d requests despite SSRF policy", hits.Load())
		}
	})

	t.Run("explicit_opt_in_allows_private_webhook", func(t *testing.T) {
		hits.Store(0)
		dataDir := t.TempDir()
		writeEmbeddedHook(t, dataDir, "allowed-wh", map[string]any{
			"schema_version": 1,
			"name":           "allowed-wh",
			"mode":           "webhook",
			"match":          map[string]any{"events": []string{"project.registered"}},
			"webhook":        map[string]any{"url": loopbackTarget.URL},
		})

		s, err := server.Open(server.Options{
			DataDir: dataDir,
			Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			HooksPolicy: server.ServerHooksPolicy{
				Enabled:                    true,
				AllowExecHooks:             true,
				AllowPrivateWebhookTargets: true,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()

		regRec := doEmbeddedRequest(t, s.Handler(), http.MethodPost, "/api/v1/projects", "", api.RegisterProject{Name: "optin-proj"})
		if regRec.Code != http.StatusCreated {
			t.Fatalf("register project status=%d body=%s", regRec.Code, regRec.Body.String())
		}

		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) && hits.Load() == 0 {
			time.Sleep(25 * time.Millisecond)
		}
		if hits.Load() == 0 {
			t.Fatalf("expected private webhook delivery when AllowPrivateWebhookTargets is true")
		}
	})
}
