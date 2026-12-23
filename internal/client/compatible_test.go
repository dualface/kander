package client

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dualface/kander/v2/api"
)

func TestCheckCompatibleRefusesOlderServers(t *testing.T) {
	for _, protocol := range []int{2, 18} {
		old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: protocol, MinProtocol: protocol, ServerVersion: "old"})
		}))
		defer old.Close()
		c, err := New(old.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		c.Retries = 0
		if _, err := c.CheckCompatible(t.Context()); !api.IsCode(err, api.CodeProtocolIncompatible) {
			t.Fatalf("a protocol %d server was accepted: %v", protocol, err)
		}
	}
}

func TestClassifyKanderAndNonKanderHTTPErrors(t *testing.T) {
	cases := []struct {
		name           string
		status         int
		body           string
		wantKander     bool
		wantNonKander  bool
		wantAPICode    string
		wantAPIMessage string
	}{
		{
			name:           "structured kander forbidden",
			status:         http.StatusForbidden,
			body:           `{"code":"forbidden","message":"denied"}`,
			wantKander:     true,
			wantNonKander:  false,
			wantAPICode:    api.CodeForbidden,
			wantAPIMessage: "denied",
		},
		{
			name:           "non-kander unauthorized json",
			status:         http.StatusUnauthorized,
			body:           `{"error":"unauthorized"}`,
			wantKander:     false,
			wantNonKander:  true,
			wantAPICode:    api.CodeInternal,
			wantAPIMessage: `{"error":"unauthorized"}`,
		},
		{
			name:           "blank code json",
			status:         http.StatusUnauthorized,
			body:           `{"code":"   ","message":"nope"}`,
			wantKander:     false,
			wantNonKander:  true,
			wantAPICode:    api.CodeInternal,
			wantAPIMessage: `{"code":"   ","message":"nope"}`,
		},
		{
			name:           "html not found",
			status:         http.StatusNotFound,
			body:           `<html><body>Not Found</body></html>`,
			wantKander:     false,
			wantNonKander:  true,
			wantAPICode:    api.CodeInternal,
			wantAPIMessage: `<html><body>Not Found</body></html>`,
		},
		{
			name:           "plain text bad gateway",
			status:         http.StatusBadGateway,
			body:           "Bad Gateway",
			wantKander:     false,
			wantNonKander:  true,
			wantAPICode:    api.CodeInternal,
			wantAPIMessage: "Bad Gateway",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c, err := New(srv.URL, "host-a")
			if err != nil {
				t.Fatal(err)
			}
			c.Retries = 0
			_, err = c.Hosts(t.Context())
			if err == nil {
				t.Fatalf("expected error for status %d", tc.status)
			}
			if got := IsKanderAPIError(err); got != tc.wantKander {
				t.Fatalf("IsKanderAPIError(%v) = %v, want %v", err, got, tc.wantKander)
			}
			if got := IsNonKanderHTTP(err); got != tc.wantNonKander {
				t.Fatalf("IsNonKanderHTTP(%v) = %v, want %v", err, got, tc.wantNonKander)
			}
			var apiErr *api.Error
			if !errors.As(err, &apiErr) {
				t.Fatalf("errors.As(*api.Error) failed for %v", err)
			}
			if apiErr.Status != tc.status || apiErr.Code != tc.wantAPICode || apiErr.Message != tc.wantAPIMessage {
				t.Fatalf("api.Error = %+v, want status=%d code=%q message=%q", apiErr, tc.status, tc.wantAPICode, tc.wantAPIMessage)
			}
		})
	}
}

func TestIsValidVersionInfo(t *testing.T) {
	if !IsValidVersionInfo(api.VersionInfo{Protocol: 19, MinProtocol: 19, ServerVersion: "2.0.0-beta.32"}) {
		t.Fatal("valid VersionInfo rejected")
	}
	for _, invalid := range []api.VersionInfo{
		{},
		{Protocol: 19, MinProtocol: 0, ServerVersion: "2.0.0"},
		{Protocol: 0, MinProtocol: 19, ServerVersion: "2.0.0"},
		{Protocol: 19, MinProtocol: 19, ServerVersion: "   "},
	} {
		if IsValidVersionInfo(invalid) {
			t.Fatalf("invalid VersionInfo accepted: %+v", invalid)
		}
	}
}
