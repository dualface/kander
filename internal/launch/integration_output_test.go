package launch

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
)

func TestIntegrationOutputKeepsLogicalSourceAndAddsLocalSource(t *testing.T) {
	ref := "refs/heads/kander/project/integrations/execution/commit"
	value := api.Integration{SourceRef: ref}
	for _, local := range []bool{false, true} {
		binding := "https://example.invalid/repo.git"
		if local {
			binding = api.LocalRemote("host", strings.Repeat("a", 64))
		}
		session := &remote.Session{Info: api.Project{Remote: binding}}
		data, err := json.Marshal(integrationResult(session, value))
		if err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
		if result["source_ref"] != ref {
			t.Fatalf("logical ref changed: %s", data)
		}
		physical, found := result["local_source_ref"]
		if found != local || local && physical != "refs/kander/evidence/project/integrations/execution/commit" {
			t.Fatalf("output: %s", data)
		}
	}
}
