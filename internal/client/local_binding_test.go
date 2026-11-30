package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
)

func TestLocalRegistrationProtocolGate(t *testing.T) {
	for _, protocol := range []int{5, 6} {
		t.Run(strconv.Itoa(protocol), func(t *testing.T) {
			var bodies []map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/version" {
					_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: protocol, MinProtocol: 5})
					return
				}
				if got := r.Header.Get(api.HeaderProtocol); got != strconv.Itoa(protocol) {
					t.Errorf("negotiated protocol header %q, want %d", got, protocol)
					w.WriteHeader(http.StatusPreconditionFailed)
					_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeProtocolIncompatible, Message: "bad protocol header"})
					return
				}
				if r.Method == http.MethodGet {
					_ = json.NewEncoder(w).Encode(api.Project{Name: "golf"})
					return
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				bodies = append(bodies, body)
				_ = json.NewEncoder(w).Encode(api.Project{Name: "golf"})
			}))
			defer server.Close()
			c, err := New(server.URL, "client")
			if err != nil {
				t.Fatal(err)
			}
			request := api.RegisterProject{Name: "golf", Remote: "https://example.invalid/golf", Local: api.LocalRemote("client", strings.Repeat("a", 64))}
			if _, err := c.RegisterBinding(t.Context(), request); err != nil {
				t.Fatal(err)
			}
			if _, found := bodies[0]["local"]; found != (protocol >= 6) {
				t.Fatalf("protocol %d: %#v", protocol, bodies)
			}
			if _, err := c.ProjectByName(t.Context(), "golf"); err != nil {
				t.Fatal(err)
			}
			request.Mode = "local"
			_, err = c.RegisterBinding(t.Context(), request)
			if protocol == 5 {
				if !api.IsCode(err, api.CodeProtocolIncompatible) || len(bodies) != 1 {
					t.Fatalf("protocol 5 explicit local: %v %#v", err, bodies)
				}
				if _, found := bodies[0]["mode"]; found {
					t.Fatal("mode sent to protocol 5")
				}
			} else if err != nil || bodies[1]["mode"] != "local" {
				t.Fatalf("protocol 6: %v %#v", err, bodies)
			}
		})
	}
}
