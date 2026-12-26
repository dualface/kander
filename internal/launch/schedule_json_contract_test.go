package launch

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/rules"
)

func marshalJSONMap(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	testassert.NoErr(t, err)
	var m map[string]any
	testassert.NoErr(t, json.Unmarshal(raw, &m))
	return m
}

func startOutputBullet(t *testing.T, sub string) string {
	t.Helper()
	data, err := rules.File("snippets/commands/start.md")
	testassert.NoErr(t, err)
	_, outputSection, ok := strings.Cut(string(data), "\n## Output\n")
	testassert.True(t, ok)
	outputSection, _, _ = strings.Cut(outputSection, "\n## Rejections\n")
	testassert.NotContains(t, outputSection, "`authorization_id`")
	prefix := "  - `" + sub + "`:"
	for line := range strings.SplitSeq(outputSection, "\n") {
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	t.Fatalf("missing start.md Output bullet for %s", sub)
	return ""
}

func assertKeysMatchContractBullet(t *testing.T, sub string, got map[string]any, required, optional []string) {
	t.Helper()
	bullet := startOutputBullet(t, sub)
	allowed := map[string]bool{}
	for _, k := range required {
		allowed[k] = true
		_, ok := got[k]
		testassert.True(t, ok, "%s JSON missing required key %s (got=%v)", sub, k, got)
		testassert.Contains(t, bullet, "`"+k+"`")
	}
	for _, k := range optional {
		allowed[k] = true
		testassert.Contains(t, bullet, "`"+k+"`")
	}
	for k := range got {
		testassert.True(t, allowed[k], "%s JSON emitted undocumented key %s", sub, k)
	}
}

func TestScheduledStartJSONContractMatchesActualWireTypes(t *testing.T) {
	now := time.Now().UTC()
	minPlan := StartPlan{
		Request: api.NewStartAuthorization{
			Scope: board.AuthorizationScopeTaskSet,
			Cards: []api.AuthorizedCardBinding{{TaskID: "t-1", ContractDigest: "d", IntegrationTarget: "v2"}},
		},
		Titles:   []string{"Title"},
		Parallel: [][]string{{"t-1"}},
		Digest:   "abc",
	}
	assertKeysMatchContractBullet(t, "plan", marshalJSONMap(t, minPlan), []string{"request", "titles", "parallel", "digest"}, nil)
	minReq := marshalJSONMap(t, minPlan.Request)
	reqRequired := []string{"scope", "source", "decision_ref", "cards"}
	reqOptional := []string{"schedule", "agent", "launcher", "policy_epoch", "policy_revision", "target_host", "target_client_id", "expected_repository", "granted_by"}
	assertKeysMatchContractBullet(t, "plan", minReq, reqRequired, reqOptional)
	_, hasAgent := minReq["agent"]
	_, hasLauncher := minReq["launcher"]
	testassert.False(t, hasAgent)
	testassert.False(t, hasLauncher)

	fullReq := marshalJSONMap(t, api.NewStartAuthorization{
		Scope:              board.AuthorizationScopeTaskSet,
		Schedule:           true,
		Source:             "user",
		DecisionRef:        "ref",
		GrantedBy:          "alice",
		Agent:              "claude",
		Launcher:           "auto",
		PolicyEpoch:        "ep",
		PolicyRevision:     1,
		TargetHost:         "host-a",
		TargetClientID:     "c-1",
		ExpectedRepository: &api.HandoffBindingFact{Remote: "origin"},
		Cards:              []api.AuthorizedCardBinding{{TaskID: "t-1", ContractDigest: "d", IntegrationTarget: "v2"}},
	})
	assertKeysMatchContractBullet(t, "plan", fullReq, append(reqRequired, reqOptional...), nil)

	authRequired := []string{"schema_version", "id", "project_id", "scope", "source", "decision_ref", "granted_by", "cards", "status", "created_at", "updated_at"}
	authOptional := []string{"target_host", "target_client_id", "agent", "launcher", "policy_epoch", "policy_revision", "schedule", "repository", "revoked_reason", "revoked_by", "revoked_at"}
	minAuth := board.StartAuthorization{SchemaVersion: 1, ID: "sa-1", ProjectID: "p-1", Scope: board.AuthorizationScopeTaskSet, Source: "user", DecisionRef: "ref", GrantedBy: "alice", Cards: []board.AuthorizedCardBinding{}, Status: board.AuthorizationStatusActive, CreatedAt: now, UpdatedAt: now}
	assertKeysMatchContractBullet(t, "authorize", marshalJSONMap(t, minAuth), authRequired, authOptional)
	fullAuth := minAuth
	fullAuth.TargetHost, fullAuth.TargetClientID, fullAuth.Agent, fullAuth.Launcher = "host-a", "c-1", "claude", "auto"
	fullAuth.PolicyEpoch, fullAuth.PolicyRevision = "ep", 1
	fullAuth.Schedule = map[string]board.ScheduledStart{"t-1": {State: board.ScheduleConfirmed}}
	fullAuth.Repository = &board.HandoffBindingFact{Remote: "origin"}
	fullAuth.Status, fullAuth.RevokedReason, fullAuth.RevokedBy, fullAuth.RevokedAt = board.AuthorizationStatusRevoked, "paused", "alice", &now
	assertKeysMatchContractBullet(t, "authorize", marshalJSONMap(t, fullAuth), append(authRequired, authOptional...), nil)

	statusRequired := []string{"task_id", "state", "role"}
	statusOptional := []string{"head_task_id", "tail_task_id", "incoming_task_id", "outgoing_task_id", "members", "flow", "authorizations", "freeze", "record", "incoming_record", "intent", "review", "completion", "finish", "outcome", "retry_attempt", "repository", "dependencies", "dependency_error"}
	minView := api.TaskHandoffView{TaskID: "t-1", State: "todo", Role: board.HandoffRoleStandalone}
	assertKeysMatchContractBullet(t, "status", marshalJSONMap(t, minView), statusRequired, statusOptional)
	fullView := api.TaskHandoffView{
		TaskID: "t-1", State: "working", Role: board.HandoffRoleHead, HeadTaskID: "t-1", TailTaskID: "t-2",
		IncomingTaskID: "t-0", OutgoingTaskID: "t-2", Members: []string{"t-1", "t-2"},
		Flow: &api.TaskFlow{Role: board.HandoffRoleHead}, Authorizations: []board.StartAuthorization{fullAuth},
		Freeze: &board.HandoffChainFreeze{}, Record: &board.HandoffRecord{FromTaskID: "t-1"},
		IncomingRecord: &board.HandoffRecord{FromTaskID: "t-0"}, Intent: &board.SuccessorStartIntent{},
		Review: &board.HandoffReview{}, Completion: &board.HandoffCompletion{},
		Finish: &api.HandoffFinish{State: "complete"}, Outcome: "delivered", RetryAttempt: "att-1",
		Repository: &board.HandoffBindingFact{Remote: "origin"}, Dependencies: []string{"t-dep"}, DependencyError: "missing",
	}
	assertKeysMatchContractBullet(t, "status", marshalJSONMap(t, fullView), append(statusRequired, statusOptional...), nil)

	reportRequired := []string{"revision", "state", "updated_at"}
	reportOptional := []string{"summary", "reason", "dismissals", "worktree", "branch", "evidence", "report"}
	minFinish := board.HandoffFinish{Revision: 1, State: "complete", UpdatedAt: now}
	assertKeysMatchContractBullet(t, "report", marshalJSONMap(t, minFinish), reportRequired, reportOptional)
	fullFinish := board.HandoffFinish{
		Revision: 2, State: "complete", Summary: "done", Reason: "ok",
		Dismissals: []board.HandoffDismissal{{TaskID: "t-1"}}, Worktree: "removed",
		Branch: "removed", Evidence: "removed", Report: "report text", UpdatedAt: now,
	}
	assertKeysMatchContractBullet(t, "report", marshalJSONMap(t, fullFinish), append(reportRequired, reportOptional...), nil)
}
