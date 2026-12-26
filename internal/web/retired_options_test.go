package web

import (
	"net/http"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRetiredAgentOptionsAreUnavailable(t *testing.T) {
	env := setupOptionsEnv(t, baseGlobalConfigJSON(t), `{"orchestrator_agent":"codex","models":{"orchestrator":{"codex":{"model":"retired"}}}}`, config.PolicySnapshot{})
	for _, scope := range []string{"global", "project"} {
		var catalog optionsCatalog
		resp := getJSON(t, env.harness, "/api/options?scope="+scope+"&project=demo", &catalog)
		testassert.Eq(t, resp.StatusCode, http.StatusOK)
		for _, id := range []string{"execution.agent.frontier", "execution.agent.hard", "execution.agent.standard", "execution.agent.routine", "chat.agent", "review.reviewer.large.PMQA", "review.reviewer.large.Security"} {
			_, ok := findField(t, catalog, id)
			testassert.True(t, ok, "missing %s setting %s", scope, id)
		}
		for _, id := range []string{"orchestrator.agent", "orchestrator.model", "orchestrator.effort"} {
			_, ok := findField(t, catalog, id)
			testassert.False(t, ok, "retired %s setting %s", scope, id)
			resp := env.put(`{"scope":"` + scope + `","project":"demo","changes":[{"id":"` + id + `","value":"codex"}]}`)
			testassert.Eq(t, resp.StatusCode, http.StatusBadRequest)
			testassert.Eq(t, errorCode(t, resp), "unknown_option")
		}
	}
}
