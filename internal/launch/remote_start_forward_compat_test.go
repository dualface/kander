package launch

import (
	"os"
	"strings"
	"testing"
)

// kander start in server mode refuses an unknown agent with the same error as
// the local start. The card stays in todo and no terminal is touched.
func TestRemoteStartRefusesUnknownAgents(t *testing.T) {
	skipOnWindows(t)
	cfg, direct, task, _, _ := remoteLifecycleFixture(t, "remote-unavailable-agent")
	log := os.Getenv("KANBAN_TMUX_LOG")
	before, _ := os.ReadFile(log)
	for _, agent := range []string{"futureagent", "newagent"} {
		_, err := StartRemote(agent, "tmux", task.TaskID)
		if err == nil {
			t.Fatalf("%s: start succeeded", agent)
		}
		if err.Error() != unavailableAgentError(cfg, agent).Error() {
			t.Fatalf("%s: %v", agent, err)
		}
		if !strings.Contains(err.Error(), agent) {
			t.Fatalf("%s: the error must name the agent: %v", agent, err)
		}
		if strings.Contains(err.Error(), "Unsupported Agent") {
			t.Fatalf("%s: the generic refusal text leaked: %v", agent, err)
		}
	}
	after, _ := os.ReadFile(log)
	if string(before) != string(after) {
		t.Fatal("a refused start touched a terminal")
	}
	current, err := direct.Project.Show(t.Context(), task.TaskID)
	if err != nil || current.State != "todo" || current.Claim != nil {
		t.Fatalf("a refused start changed the card: %+v %v", current, err)
	}
}
