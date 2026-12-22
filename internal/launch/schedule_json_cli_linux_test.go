package launch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func runStartJSON(t *testing.T, cwd string, args ...string) map[string]any {
	t.Helper()
	old, err := os.Getwd()
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.Chdir(cwd))
	defer func() { _ = os.Chdir(old) }()
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewStartCommand(), append([]string{"--json"}, args...)...)
	})
	if code != 0 {
		t.Fatalf("start %v failed (code=%d)\nstdout:\n%s\nstderr:\n%s", args, code, stdout, stderr)
	}
	var out map[string]any
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &out))
	return out
}

func TestScheduledStartCLIEndToEndJSONContracts(t *testing.T) {
	f, bin, _, dropped := newScheduledFixture(t, nil)
	dropped.Store(true)
	s, ctx := f.session, t.Context()

	tail := f.todo(t, "cli-tail", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:")
	head := f.todo(t, "cli-head", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:", "- HANDOFF_TO: "+tail.TaskID)

	planOut := runStartJSON(t, f.cwd, "plan", head.TaskID, tail.TaskID)
	assertKeysMatchContractBullet(t, "plan", planOut, []string{"request", "titles", "parallel", "digest"}, nil)
	reqMap, ok := planOut["request"].(map[string]any)
	testassert.True(t, ok)
	assertKeysMatchContractBullet(t, "plan", reqMap, []string{"scope", "source", "decision_ref", "cards"}, []string{"schedule", "agent", "launcher", "policy_epoch", "policy_revision", "target_host", "target_client_id", "expected_repository", "granted_by"})
	_, hasAgent := reqMap["agent"]
	_, hasLauncher := reqMap["launcher"]
	testassert.False(t, hasAgent)
	testassert.False(t, hasLauncher)
	digest, _ := planOut["digest"].(string)
	testassert.True(t, digest != "")

	authOut := runStartJSON(t, f.cwd, "authorize", "--confirm", digest, "--by", "alice", "--source", "user", "--decision", "confirmed-plan", head.TaskID, tail.TaskID)
	assertKeysMatchContractBullet(t, "authorize", authOut, []string{"schema_version", "id", "project_id", "scope", "source", "decision_ref", "granted_by", "cards", "status", "created_at", "updated_at"}, []string{"target_host", "target_client_id", "agent", "launcher", "policy_epoch", "policy_revision", "schedule", "repository", "revoked_reason", "revoked_by", "revoked_at"})
	authID, _ := authOut["id"].(string)
	testassert.True(t, authID != "")
	_, hasWrongKey := authOut["authorization_id"]
	testassert.False(t, hasWrongKey)

	statusOut := runStartJSON(t, f.cwd, "status", head.TaskID)
	assertKeysMatchContractBullet(t, "status", statusOut, []string{"task_id", "state", "role"}, []string{"head_task_id", "tail_task_id", "incoming_task_id", "outgoing_task_id", "members", "flow", "authorizations", "freeze", "record", "incoming_record", "intent", "review", "completion", "finish", "outcome", "retry_attempt", "repository", "dependencies", "dependency_error"})
	testassert.Eq(t, statusOut["task_id"].(string), head.TaskID)

	revokeOut := runStartJSON(t, f.cwd, "revoke", authID, "--reason", "paused")
	assertKeysMatchContractBullet(t, "authorize", revokeOut, []string{"schema_version", "id", "project_id", "scope", "source", "decision_ref", "granted_by", "cards", "status", "created_at", "updated_at", "revoked_reason", "revoked_at"}, []string{"target_host", "target_client_id", "agent", "launcher", "policy_epoch", "policy_revision", "schedule", "repository", "revoked_by"})
	testassert.Eq(t, revokeOut["id"].(string), authID)
	testassert.Eq(t, revokeOut["status"].(string), board.AuthorizationStatusRevoked)
	testassert.Eq(t, revokeOut["revoked_reason"].(string), "paused")

	hostName, err := remote.HostName(s.Home)
	testassert.NoErr(t, err)
	hb := api.HostHeartbeat{
		ClientID:      s.Client.ClientID(),
		Name:          hostName,
		WorkerID:      "w-cli-contract",
		Version:       "dev",
		Accepting:     true,
		OrderProtocol: api.FinishOrderProtocol,
		Projects:      []api.HostProject{{Project: s.Info.Name, ProjectID: s.Info.ID, Agents: []string{"claude"}, Launchers: []string{"foreground", "tmux"}}},
	}
	_, err = s.Client.Heartbeat(ctx, hb, 0)
	testassert.NoErr(t, err)

	tail2 := f.todo(t, "rec-tail", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:")
	head2 := f.todo(t, "rec-head", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:", "- HANDOFF_TO: "+tail2.TaskID)
	plan2 := runStartJSON(t, f.cwd, "plan", "--agent", "claude", head2.TaskID, tail2.TaskID)
	auth2 := runStartJSON(t, f.cwd, "authorize", "--agent", "claude", "--confirm", plan2["digest"].(string), "--by", "alice", "--source", "user", "--decision", "confirmed-recover", head2.TaskID, tail2.TaskID)
	auth2ID := auth2["id"].(string)
	_, err = s.Client.Heartbeat(ctx, hb, 0)
	testassert.NoErr(t, err)

	host, err := s.ScheduledSharedHost(f.cwd)
	testassert.NoErr(t, err)
	dataRoot, err := s.LocalDataRoot()
	testassert.NoErr(t, err)

	req1, err := s.PrepareScheduledStart(ctx, f.cwd, f.cfg, api.StartCheck{ProjectID: s.Info.ID, AuthorizationID: auth2ID, TaskID: head2.TaskID, Attempt: 1})
	testassert.NoErr(t, err)
	ord1, err := s.Project.CreateStartOrder(ctx, "", req1)
	testassert.NoErr(t, err)
	ord1, err = s.Project.AcceptStartOrder(ctx, "", ord1.ID)
	testassert.NoErr(t, err)
	run1, err := host.ScheduledExecution(ctx, f.cwd, ord1, remote.SharedStart{Owner: "claude", Launcher: "foreground", OrderID: ord1.ID, AuthorizationID: auth2ID, Start: api.StartInput{Session: "claude sess-1", Window: "foreground:managed"}})
	testassert.NoErr(t, err)

	stageScript := filepath.Join(bin, "stage-writer")
	testassert.NoErr(t, os.WriteFile(stageScript, []byte("#!/bin/sh\nset -eu\necho stage > stage.txt\ngit add stage.txt\ngit -c user.name=Agent -c user.email=agent@example.invalid commit -m 'Finish stage'\nprintf '{\"acceptance\":\"stage done\",\"known_issues\":\"none\",\"interfaces\":\"ok\"}' > \"$KANDER_HANDOFF_STAGE\"\n"), 0700))
	_, err = host.RunSharedWriter(ctx, run1, "", process.ProcessInvocation{Argv: []string{stageScript}, Env: map[string]string{"KANDER_HANDOFF_STAGE": filepath.Join(dataRoot, "handoff-"+run1.ExecutionID+".json")}})
	testassert.NoErr(t, err)

	stageRecoverOut := runStartJSON(t, f.cwd, "recover", head2.TaskID)
	assertKeysMatchContractBullet(t, "status", stageRecoverOut, []string{"task_id", "state", "role"}, []string{"head_task_id", "tail_task_id", "incoming_task_id", "outgoing_task_id", "members", "flow", "authorizations", "freeze", "record", "incoming_record", "intent", "review", "completion", "finish", "outcome", "retry_attempt", "repository", "dependencies", "dependency_error"})
	testassert.Eq(t, stageRecoverOut["state"].(string), "handed_off")
	testassert.Eq(t, stageRecoverOut["outgoing_task_id"].(string), tail2.TaskID)

	_, err = s.Client.Heartbeat(ctx, hb, 0)
	testassert.NoErr(t, err)
	req2, err := s.PrepareScheduledStart(ctx, f.cwd, f.cfg, api.StartCheck{ProjectID: s.Info.ID, AuthorizationID: auth2ID, TaskID: tail2.TaskID, Attempt: 1})
	testassert.NoErr(t, err)
	ord2, err := s.Project.CreateStartOrder(ctx, "", req2)
	testassert.NoErr(t, err)
	ord2, err = s.Project.AcceptStartOrder(ctx, "", ord2.ID)
	testassert.NoErr(t, err)
	run2, err := host.ScheduledExecution(ctx, f.cwd, ord2, remote.SharedStart{Owner: "claude", Launcher: "foreground", OrderID: ord2.ID, AuthorizationID: auth2ID, Start: api.StartInput{Session: "claude sess-2", Window: "foreground:managed"}})
	testassert.NoErr(t, err)

	tailScript := filepath.Join(bin, "tail-writer")
	testassert.NoErr(t, os.WriteFile(tailScript, []byte("#!/bin/sh\nset -eu\nexit 0\n"), 0700))
	_, err = host.RunSharedWriter(ctx, run2, "", process.ProcessInvocation{Argv: []string{tailScript}, Env: map[string]string{"KANDER_HANDOFF_TAIL": tail2.TaskID}})
	testassert.NoErr(t, err)

	v2, err := s.Project.TaskHandoff(ctx, tail2.TaskID)
	testassert.NoErr(t, err)
	cred2, ok, err := s.Credential(tail2.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, ok)
	own2 := cred2.Claim()
	tip := lifecycleGit(t, run2.Path, "rev-parse", "HEAD")
	shown2, err := s.Project.Show(ctx, tail2.TaskID)
	testassert.NoErr(t, err)
	results := board.HandoffResults{Commit: tip}
	for _, card := range v2.Review.Cards {
		a := board.HandoffAssessment{TaskID: card.TaskID, Digest: card.Digest, Verification: "tested", Risks: "none"}
		for range strings.Count(card.Contract[board.SectionAcceptanceCriteria], "- [ ]") {
			a.Criteria = append(a.Criteria, board.HandoffCriterion{Passed: true, Evidence: "ok"})
		}
		results.Cards = append(results.Cards, a)
	}
	rawRes, err := json.Marshal(results)
	testassert.NoErr(t, err)
	shown2, err = s.Project.PutDocument(ctx, "", tail2.TaskID, api.Document{Path: board.HandoffResultsPath(tip), Text: string(rawRes), ExpectedRevision: shown2.Revision}, own2)
	testassert.NoErr(t, err)
	body2 := strings.ReplaceAll(shown2.Text, "- [ ]", "- [x]")
	body2 = strings.Replace(body2, "## SUMMARY\n", "## SUMMARY\n\nChain complete.\n", 1)
	_, err = s.Project.PutDocument(ctx, "", tail2.TaskID, api.Document{Path: "spec.md", Text: body2, ExpectedRevision: shown2.Revision}, own2)
	testassert.NoErr(t, err)
	_, err = s.Client.Project(s.Info.ID).RecordResiduals(ctx, "", tail2.TaskID, api.ResidualRecord{None: true}, own2)
	testassert.NoErr(t, err)
	rPlan := board.ReviewPlan{Schema: 1, PlanID: "plan-" + tail2.TaskID, Sealed: true, Author: "claude", Basis: "cli json contract", CWD: "project:" + s.Info.ID, ReportLanguage: "en", TaskIDs: []string{tail2.TaskID}, PolicyRevision: s.PolicyRevision(), Batches: []board.ReviewPlanBatch{{BatchID: "batch-" + tail2.TaskID, TaskIDs: []string{tail2.TaskID}, Base: v2.Review.Base, TargetCommit: tip, Requirements: map[string]string{"PMQA": "N/A: test", "Security": "N/A: test"}}}}
	_, err = s.Project.ReviewPlan(ctx, "", rPlan, own2)
	testassert.NoErr(t, err)
	bData, err := s.Project.ReviewBatchView(ctx, "batch-"+tail2.TaskID)
	testassert.NoErr(t, err)
	var bView board.ReviewBatchView
	testassert.NoErr(t, json.Unmarshal(bData, &bView))
	cReq := board.ReviewCloseRequest{BatchID: bView.Batch.BatchID, ExpectedRevision: bView.Batch.Revision, ViewHash: board.ReviewViewDigest(bView), Author: "claude", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(bView, cReq)
	testassert.NoErr(t, err)
	ev := board.ReviewGitEvidence{CWD: rPlan.CWD, Head: tip, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
	if board.ReviewNoDelivery(rPlan.Batches[0]) {
		ev.NoDelivery = true
		ev.ObservedHead = tip
	}
	_, err = s.Project.ReviewClose(ctx, "", map[string]any{"request": cReq, "evidence": ev}, own2)
	testassert.NoErr(t, err)

	tailRecoverOut := runStartJSON(t, f.cwd, "recover", tail2.TaskID)
	assertKeysMatchContractBullet(t, "report", tailRecoverOut, []string{"revision", "state", "updated_at"}, []string{"summary", "reason", "dismissals", "worktree", "branch", "evidence", "report"})
	testassert.Eq(t, tailRecoverOut["state"].(string), "complete")

	reportOut := runStartJSON(t, f.cwd, "report", tail2.TaskID)
	assertKeysMatchContractBullet(t, "report", reportOut, []string{"revision", "state", "updated_at"}, []string{"summary", "reason", "dismissals", "worktree", "branch", "evidence", "report"})
	testassert.Eq(t, reportOut["state"].(string), "complete")
	testassert.True(t, strings.TrimSpace(reportOut["report"].(string)) != "")
}
