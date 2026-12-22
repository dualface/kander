package client

import (
	"encoding/json"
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
