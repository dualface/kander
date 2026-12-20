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

func jsonKeys(t *testing.T, v any) map[string]bool {
	t.Helper()
	raw, err := json.Marshal(v)
	testassert.NoErr(t, err)
	var m map[string]any
	testassert.NoErr(t, json.Unmarshal(raw, &m))
	keys := make(map[string]bool, len(m))
	for k := range m {
		keys[k] = true
	}
	return keys
}

func TestScheduledStartJSONContractMatchesActualWireTypes(t *testing.T) {
	data, err := rules.File("snippets/commands/start.md")
	testassert.NoErr(t, err)
	contract := string(data)
	_, outputSection, ok := strings.Cut(contract, "\n## Output\n")
	testassert.True(t, ok)
	outputSection, _, _ = strings.Cut(outputSection, "\n## Rejections\n")
	testassert.NotContains(t, outputSection, "`authorization_id`")

	now := time.Now().UTC()
	plan := StartPlan{
		Request: api.NewStartAuthorization{
			Scope:              board.AuthorizationScopeTaskSet,
			Schedule:           true,
			Agent:              "claude",
			Launcher:           "auto",
			PolicyEpoch:        "ep",
			PolicyRevision:     1,
			TargetHost:         "host-a",
			TargetClientID:     "c-1",
			ExpectedRepository: &api.HandoffBindingFact{Remote: "origin"},
			Cards:              []api.AuthorizedCardBinding{{TaskID: "t-1", ContractDigest: "d", IntegrationTarget: "v2"}},
		},
		Titles:   []string{"Title"},
		Parallel: [][]string{{"t-1"}},
		Digest:   "abc",
	}
	planKeys := jsonKeys(t, plan)
	for _, key := range []string{"request", "titles", "parallel", "digest"} {
		testassert.True(t, planKeys[key], "StartPlan missing %s", key)
		testassert.Contains(t, outputSection, "`"+key+"`")
	}

	auth := board.StartAuthorization{
		SchemaVersion:  1,
		ID:             "sa-1",
		ProjectID:      "p-1",
		Scope:          board.AuthorizationScopeTaskSet,
		Source:         "user",
		DecisionRef:    "ref",
		GrantedBy:      "alice",
		TargetHost:     "host-a",
		TargetClientID: "c-1",
		Agent:          "claude",
		Launcher:       "auto",
		PolicyEpoch:    "ep",
		PolicyRevision: 1,
		Cards:          []board.AuthorizedCardBinding{{TaskID: "t-1", ContractDigest: "d", IntegrationTarget: "v2"}},
		Status:         board.AuthorizationStatusRevoked,
		Schedule:       map[string]board.ScheduledStart{"t-1": {State: board.ScheduleConfirmed}},
		Repository:     &board.HandoffBindingFact{Remote: "origin"},
		RevokedReason:  "paused",
		RevokedBy:      "alice",
		CreatedAt:      now,
		UpdatedAt:      now,
		RevokedAt:      &now,
	}
	authKeys := jsonKeys(t, auth)
	for _, key := range []string{"schema_version", "id", "project_id", "scope", "source", "decision_ref", "granted_by", "target_host", "target_client_id", "agent", "launcher", "policy_epoch", "policy_revision", "cards", "status", "schedule", "repository", "revoked_reason", "revoked_by", "revoked_at", "created_at", "updated_at"} {
		testassert.True(t, authKeys[key], "StartAuthorization missing %s", key)
		testassert.Contains(t, outputSection, "`"+key+"`")
	}

	view := api.TaskHandoffView{
		TaskID:          "t-1",
		State:           "working",
		Role:            board.HandoffRoleHead,
		HeadTaskID:      "t-1",
		TailTaskID:      "t-2",
		IncomingTaskID:  "t-0",
		OutgoingTaskID:  "t-2",
		Members:         []string{"t-1", "t-2"},
		Flow:            &api.TaskFlow{Role: board.HandoffRoleHead},
		Authorizations:  []board.StartAuthorization{auth},
		Freeze:          &board.HandoffChainFreeze{},
		Record:          &board.HandoffRecord{FromTaskID: "t-1"},
		IncomingRecord:  &board.HandoffRecord{FromTaskID: "t-0"},
		Intent:          &board.SuccessorStartIntent{},
		Review:          &board.HandoffReview{},
		Completion:      &board.HandoffCompletion{},
		Finish:          &api.HandoffFinish{State: "complete"},
		Outcome:         "delivered",
		RetryAttempt:    "att-1",
		Repository:      &api.HandoffBindingFact{Remote: "origin"},
		Dependencies:    []string{"t-dep"},
		DependencyError: "missing",
	}
	viewKeys := jsonKeys(t, view)
	for _, key := range []string{"task_id", "state", "role", "head_task_id", "tail_task_id", "incoming_task_id", "outgoing_task_id", "members", "flow", "authorizations", "freeze", "record", "incoming_record", "intent", "review", "completion", "finish", "outcome", "retry_attempt", "repository", "dependencies", "dependency_error"} {
		testassert.True(t, viewKeys[key], "TaskHandoffView missing %s", key)
		testassert.Contains(t, outputSection, "`"+key+"`")
	}

	finish := board.HandoffFinish{
		Revision:   2,
		State:      "complete",
		Summary:    "done",
		Reason:     "ok",
		Dismissals: []board.HandoffDismissal{{TaskID: "t-1"}},
		Worktree:   "removed",
		Branch:     "removed",
		Evidence:   "removed",
		Report:     "report text",
		UpdatedAt:  now,
	}
	finishKeys := jsonKeys(t, finish)
	for _, key := range []string{"revision", "state", "summary", "reason", "dismissals", "worktree", "branch", "evidence", "report", "updated_at"} {
		testassert.True(t, finishKeys[key], "HandoffFinish missing %s", key)
		testassert.Contains(t, outputSection, "`"+key+"`")
	}
}
