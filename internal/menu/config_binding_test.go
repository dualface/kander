//go:build unix

package menu

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
)

func TestConfigShowsRepositoryBindingFromItsSingleProjectLookup(t *testing.T) {
	for _, tc := range []struct{ kind, binding string }{
		{"local", api.LocalRemote("client", strings.Repeat("a", 64))},
		{"origin", "https://example.invalid/project.git"},
		{"unbound", ""},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			h := newHarness(t)
			h.writeConfig(defaultPayload(map[string]any{"language": "en"}))
			var calls atomic.Int32
			hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/projects" {
					t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				}
				calls.Add(1)
				_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("golf"), Name: "golf", Remote: tc.binding, BoardPath: configBoardPath})
			}))
			defer hs.Close()
			cwd := bindProject(t, h, hs.URL, "golf")
			code, out, errOut := h.runIn(cwd, "config")
			if code != 0 || !strings.Contains(out, "Repository binding: "+tc.kind) {
				t.Fatalf("config %d %s %s", code, out, errOut)
			}
			if n := calls.Load(); n != 1 {
				t.Fatalf("project lookups: %d", n)
			}
			code, out, errOut = h.runIn(cwd, "config", "--json")
			if code != 0 {
				t.Fatalf("JSON config %d %s %s", code, out, errOut)
			}
			if n := calls.Load(); n != 1 {
				t.Fatalf("JSON config queried service: %d", n)
			}
		})
	}
}
