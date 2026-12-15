package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dualface/kander/v2/api"
)

func TestServerHooksAdminRoutes(t *testing.T) {
	const wantToken = "secret-admin-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(api.HeaderAdminToken) != wantToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case api.ServerHooksRoute:
			if r.Method != http.MethodGet {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			_ = json.NewEncoder(w).Encode(api.ServerHookList{
				HeadSeq: 42,
				Epoch:   "ep-1",
				Hooks:   []api.ServerHookSummary{{Name: "notify", Mode: "webhook", Enabled: true, Active: true}},
			})
		case api.ServerHookDeliveriesRoute:
			if r.Method != http.MethodGet {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			if r.URL.Query().Get("hook") != "notify" || r.URL.Query().Get("status") != "dead" || r.URL.Query().Get("limit") != "25" || r.URL.Query().Get("before_id") != "99" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(api.ServerHookDeliveryPage{
				Deliveries: []api.ServerHookDelivery{{ID: 12, HookName: "notify", Status: "dead"}},
			})
		case api.ServerHookRetryRoute:
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			var req api.ServerHookRetryRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(api.ServerHookRetryResult{
				Requeued:    len(req.DeliveryIDs),
				DeliveryIDs: req.DeliveryIDs,
			})
		case api.ServerHookReloadRoute:
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			_ = json.NewEncoder(w).Encode(api.ServerHookReloadResult{
				Loaded: 1,
				Failed: 0,
				Hooks:  []api.ServerHookSummary{{Name: "notify", Mode: "webhook", Enabled: true, Active: true}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c, err := New(srv.URL, "c-test")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	list, err := c.ServerHooks(ctx, wantToken)
	if err != nil {
		t.Fatalf("ServerHooks: %v", err)
	}
	if list.HeadSeq != 42 || len(list.Hooks) != 1 || list.Hooks[0].Name != "notify" {
		t.Fatalf("unexpected hook list: %+v", list)
	}

	page, err := c.ServerHookDeliveries(ctx, wantToken, ServerHookDeliveriesOptions{
		Hook:     "notify",
		Status:   "dead",
		BeforeID: 99,
		Limit:    25,
	})
	if err != nil {
		t.Fatalf("ServerHookDeliveries: %v", err)
	}
	if len(page.Deliveries) != 1 || page.Deliveries[0].ID != 12 {
		t.Fatalf("unexpected deliveries page: %+v", page)
	}

	retry, err := c.ServerHookRetry(ctx, wantToken, api.ServerHookRetryRequest{DeliveryIDs: []int64{12}})
	if err != nil {
		t.Fatalf("ServerHookRetry: %v", err)
	}
	if retry.Requeued != 1 || len(retry.DeliveryIDs) != 1 || retry.DeliveryIDs[0] != 12 {
		t.Fatalf("unexpected retry result: %+v", retry)
	}

	reloaded, err := c.ServerHookReload(ctx, wantToken)
	if err != nil {
		t.Fatalf("ServerHookReload: %v", err)
	}
	if reloaded.Loaded != 1 || reloaded.Failed != 0 {
		t.Fatalf("unexpected reload result: %+v", reloaded)
	}
}

func TestServerHooksAdminNoRedirectAndUnsupported(t *testing.T) {
	redirected := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected = true
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case api.ServerHooksRoute:
			http.Redirect(w, r, target.URL, http.StatusFound)
		case api.ServerHookReloadRoute:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("404 page not found\n"))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
			_, _ = w.Write([]byte("method not allowed\n"))
		}
	}))
	defer srv.Close()

	c, err := New(srv.URL, "c-test")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if _, err := c.ServerHooks(ctx, "secret"); err == nil {
		t.Fatal("expected redirect refusal error")
	}
	if redirected {
		t.Fatal("ServerHooks followed redirect")
	}

	if _, err := c.ServerHookReload(ctx, "secret"); !errors.Is(err, ErrHooksUnsupported) {
		t.Fatalf("ServerHookReload 404 error = %v, want ErrHooksUnsupported", err)
	}
	if _, err := c.ServerHookRetry(ctx, "secret", api.ServerHookRetryRequest{Dead: true}); !errors.Is(err, ErrHooksUnsupported) {
		t.Fatalf("ServerHookRetry 405 error = %v, want ErrHooksUnsupported", err)
	}
}
