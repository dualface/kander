package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/worker"
)

func setResidualCLIFixtureAuthor(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "user.name")
	t.Setenv("GIT_CONFIG_VALUE_0", "Residual fixture author")
}

func closeResidualCLIFixturePlan(t *testing.T, session *remote.Session, task api.Task) {
	t.Helper()
	credential, found, err := session.Credential(task.TaskID)
	if err != nil || !found {
		t.Fatalf("credential: %v", err)
	}
	policy, err := session.Project.Policy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	planID := task.TaskID + "-plan"
	batchID := task.TaskID + "-batch"
	plan := board.ReviewPlan{
		Schema: 1, Sealed: true, PlanID: planID, Author: "codex",
		Basis: "isolated non-Git CLI fixture", CWD: "project:" + session.Info.ID,
		ReportLanguage: "en", PolicyRevision: policy.Revision, TaskIDs: []string{task.TaskID},
		Batches: []board.ReviewPlanBatch{{
			BatchID: batchID, TaskIDs: []string{task.TaskID}, Base: "N/A", TargetCommit: "N/A",
			Requirements: map[string]string{"PMQA": "N/A: isolated fixture", "Security": "N/A: isolated fixture"},
		}},
	}
	if _, err := session.Project.ReviewPlan(t.Context(), "", plan, credential.Claim()); err != nil {
		t.Fatal(err)
	}
	raw, err := session.Project.ReviewAggregate(t.Context(), "", batchID, credential.Claim())
	if err != nil {
		t.Fatal(err)
	}
	var view board.ReviewBatchView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	request := board.ReviewCloseRequest{
		BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision,
		ViewHash: board.ReviewViewDigest(view), Author: "codex",
		Roles: map[string]board.ReviewRoleConclusion{},
	}
	edges, _, err := board.ReviewClosureEdges(view, request)
	if err != nil {
		t.Fatal(err)
	}
	evidence := board.ReviewGitEvidence{
		CWD: plan.CWD, Head: "N/A", NotApplicable: "isolated non-Git fixture",
		VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges,
	}
	if _, err := session.Project.ReviewClose(t.Context(), "", map[string]any{"request": request, "evidence": evidence}, credential.Claim()); err != nil {
		t.Fatal(err)
	}
}

func writeTempJSON(t *testing.T, name string, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func decodeCLIResult[T any](t *testing.T, raw string) T {
	t.Helper()
	var out T
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("decode CLI result %q: %v", raw, err)
	}
	return out
}

// TestServiceCLIResidualProgressLifecycle exercises the end-to-end residual
// ledger workflow through normal CLI commands on an isolated service fixture:
//   - missing completion record blocks move done;
//   - --none completion record lets a card reach done;
//   - a card with recorded open residuals AND a waiting agent proposal still
//     reaches done without prior human/leader decision;
//   - ordinary replacement marks old items superseded while keeping them
//     readable via `kander residual show`;
//   - cross-card stale duplicate refusal writes zero decisions, then recovery
//     with a fresh proposal lets `--accept-proposed` succeed and repeat accept
//     returns 0 records;
//   - explicit cancellation archives a card with result=cancelled and decision.
func TestServiceCLIResidualProgressLifecycle(t *testing.T) {
	setResidualCLIFixtureAuthor(t)
	session, _ := moveServiceFixture(t)
	ctx := t.Context()

	// 1. Card A: missing record blocks done, --none unblocks done.
	cardA, err := session.Project.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: "cli-res-none", Title: "CLI residual none", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	cardA = readyServiceCard(t, session, cardA)
	closeResidualCLIFixturePlan(t, session, cardA)
	blocked := runKander(t, "move", cardA.TaskID, "done", "--result", "completed")
	if blocked.code == 0 {
		t.Fatalf("move done succeeded without completion record: stdout=%q stderr=%q", blocked.stdout, blocked.stderr)
	}
	recNone := runKander(t, "residual", "record", "--json", cardA.TaskID, "--none").require(t, "record --none")
	noneResult := decodeCLIResult[api.ResidualRecordResult](t, recNone.stdout)
	if noneResult.TaskID != cardA.TaskID || len(noneResult.Items) != 0 {
		t.Fatalf("record --none result = %+v", noneResult)
	}
	runKander(t, "move", cardA.TaskID, "done", "--result", "completed").require(t, "move A done")
	shownA, err := session.Project.Show(ctx, cardA.TaskID)
	if err != nil || shownA.State != "done" {
		t.Fatalf("card A after done = %+v, %v", shownA, err)
	}

	// 2. Card B: record items, replace items (keeping old readable), agent proposes
	// triage, yet Card B still completes to done without human triage beforehand.
	cardB, err := session.Project.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: "cli-res-open", Title: "CLI residual open", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	cardB = readyServiceCard(t, session, cardB)
	closeResidualCLIFixturePlan(t, session, cardB)

	initialFile := writeTempJSON(t, "initial.json", map[string]any{
		"items": []map[string]any{
			{"category": "environment", "text": "initial item to be replaced"},
		},
	})
	runKander(t, "residual", "record", "--json", cardB.TaskID, "--file", initialFile).require(t, "record B initial")

	replaceFile := writeTempJSON(t, "replace.json", map[string]any{
		"items": []map[string]any{
			{"category": "verification-gap", "text": "device check left"},
			{"category": "scope", "text": "follow-up cleanup"},
		},
	})
	recB := runKander(t, "residual", "record", "--json", cardB.TaskID, "--file", replaceFile).require(t, "record B replace")
	bRes := decodeCLIResult[api.ResidualRecordResult](t, recB.stdout)
	if len(bRes.Items) != 2 || bRes.Items[0].ItemID != cardB.TaskID+".002" || bRes.Items[1].ItemID != cardB.TaskID+".003" {
		t.Fatalf("replaced items = %+v", bRes)
	}
	// Superseded item .001 remains readable via `kander residual show`.
	oldShow := runKander(t, "residual", "show", "--json", cardB.TaskID+".001").require(t, "show superseded")
	oldDetail := decodeCLIResult[api.ResidualDetail](t, oldShow.stdout)
	if !oldDetail.Item.Superseded || oldDetail.Item.Text != "initial item to be replaced" {
		t.Fatalf("superseded detail = %+v", oldDetail)
	}

	// Card C holds an item that Card B's agent proposal points to via duplicate.
	cardC, err := session.Project.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: "cli-res-peer", Title: "CLI residual peer", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	cardC = readyServiceCard(t, session, cardC)
	cFile := writeTempJSON(t, "card-c.json", map[string]any{
		"items": []map[string]any{{"category": "scope", "text": "peer item"}},
	})
	runKander(t, "residual", "record", "--json", cardC.TaskID, "--file", cFile).require(t, "record C")

	propFile := writeTempJSON(t, "prop.json", []map[string]any{
		{"item_id": cardB.TaskID + ".002", "state": "duplicate", "ref": cardC.TaskID + ".001"},
		{"item_id": cardB.TaskID + ".003", "state": "batched", "ref": "device-run"},
	})
	runKander(t, "residual", "triage", "--json", "--file", propFile, "--proposal").require(t, "agent proposal")

	// Card B completes to done while its items remain open with pending proposals.
	runKander(t, "move", cardB.TaskID, "done", "--result", "completed").require(t, "move B done")
	shownB, err := session.Project.Show(ctx, cardB.TaskID)
	if err != nil || shownB.State != "done" {
		t.Fatalf("card B after done = %+v, %v", shownB, err)
	}
	listBefore := decodeCLIResult[api.ResidualList](t, runKander(t, "residual", "list", "--json", "--task", cardB.TaskID).require(t, "list B").stdout)
	if len(listBefore.Items) != 2 || listBefore.Items[0].EffectiveState != "open" || listBefore.Items[0].Proposal == nil {
		t.Fatalf("B items after done = %+v", listBefore)
	}

	// 3. Card C replaces its record with --none, making B.002's duplicate proposal stale.
	runKander(t, "residual", "record", "--json", cardC.TaskID, "--none").require(t, "replace C with --none")

	// Accept-proposed must refuse atomically and leave both B.002 and B.003 undecided.
	refusedAcc := runKander(t, "residual", "triage", "--accept-proposed", "--kind", "human")
	if refusedAcc.code == 0 {
		t.Fatalf("stale --accept-proposed succeeded: stdout=%q stderr=%q", refusedAcc.stdout, refusedAcc.stderr)
	}
	listAfterRefusal := decodeCLIResult[api.ResidualList](t, runKander(t, "residual", "list", "--json", "--task", cardB.TaskID).require(t, "list B after refusal").stdout)
	if len(listAfterRefusal.Items) != 2 || listAfterRefusal.Items[0].Decision != nil || listAfterRefusal.Items[1].Decision != nil {
		t.Fatalf("refused accept wrote partial decisions: %+v", listAfterRefusal)
	}

	// Refusal checks on bad CLI triage inputs: leader without --decision, agent with --accept-proposed.
	if res := runKander(t, "residual", "triage", "--accept-proposed", "--kind", "leader"); res.code == 0 {
		t.Fatal("leader --accept-proposed without --decision succeeded")
	}
	if res := runKander(t, "residual", "triage", "--accept-proposed", "--kind", "agent"); res.code == 0 {
		t.Fatal("agent --accept-proposed succeeded")
	}

	// 4. Recovery: submit a fresh valid proposal for B.002, then leader accepts with --decision.
	freshPropFile := writeTempJSON(t, "fresh-prop.json", []map[string]any{
		{"item_id": cardB.TaskID + ".002", "state": "no-action", "reason": "peer item superseded"},
	})
	runKander(t, "residual", "triage", "--json", "--file", freshPropFile, "--proposal").require(t, "fresh proposal")
	accOut := runKander(t, "residual", "triage", "--json", "--accept-proposed", "--kind", "leader", "--decision", "user 2026-12-10: accept triage").require(t, "leader accept")
	accRes := decodeCLIResult[api.ResidualTriageResult](t, accOut.stdout)
	if len(accRes.Records) != 2 {
		t.Fatalf("expected 2 accepted records, got %+v", accRes)
	}
	// Repeating accept returns 0 records cleanly.
	repOut := runKander(t, "residual", "triage", "--json", "--accept-proposed", "--kind", "human").require(t, "repeat accept")
	repRes := decodeCLIResult[api.ResidualTriageResult](t, repOut.stdout)
	if len(repRes.Records) != 0 {
		t.Fatalf("repeat accept = %+v, want 0 records", repRes)
	}

	// 5. Explicit cancellation of Card C from working into archived with result=cancelled and decision.
	runKander(t, "move", cardC.TaskID, "archived", "--result", "cancelled", "--reason", "scope withdrawn", "--decision", "user 2026-12-10: cancel peer").require(t, "cancel C")
	shownC, err := session.Project.Show(ctx, cardC.TaskID)
	if err != nil || shownC.State != "archived" || !strings.Contains(shownC.Text, "- RESULT: cancelled") ||
		!strings.Contains(shownC.Text, "## LIFECYCLE_DECISION") ||
		!strings.Contains(shownC.Text, `"decision_reference":"user 2026-12-10: cancel peer"`) {
		t.Fatalf("cancelled card C = %+v, %v", shownC, err)
	}
}

func snapshotCLILedgerFiles(t *testing.T, dataDir string) []string {
	t.Helper()
	roots, err := filepath.Glob(filepath.Join(dataDir, "projects", "*", "board", ".kander", "groups", board.ResidualControlGroup))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out = append(out, path+"\n"+string(b))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(out)
	return out
}

func startIsolatedCLIServer(t *testing.T, dataDir string, cfg *config.Config, remoteURL string) (*server.Server, *httptest.Server, *remote.Session) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.Open(server.Options{DataDir: dataDir, TTL: 20 * time.Second, RenewInterval: time.Second, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(srv.Handler())
	if remoteURL != "" {
		rawClient, err := client.New(httpServer.URL, "fixture-reg")
		if err != nil {
			httpServer.Close()
			_ = srv.Close()
			t.Fatal(err)
		}
		if _, err := rawClient.Register(t.Context(), cfg.Project.Name, remoteURL); err != nil {
			httpServer.Close()
			_ = srv.Close()
			t.Fatal(err)
		}
	}
	cfg.Server.URL = httpServer.URL
	if _, err := config.Save(cfg); err != nil {
		httpServer.Close()
		_ = srv.Close()
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		httpServer.Close()
		_ = srv.Close()
		t.Fatal(err)
	}
	session, err := remote.Open(t.Context(), cfg, cwd)
	if err != nil {
		httpServer.Close()
		_ = srv.Close()
		t.Fatal(err)
	}
	return srv, httpServer, session
}

// TestServiceCLIResidualWrapUpGrantAndTargetDeletion exercises the two CLI
// paths highlighted in PMQA-006 on an isolated service fixture:
//  1. Wrap-up grant recording via `kander residual record --dispatch-id --execution-epoch`
//     for both `--none` (preserving existing items) and `--file` (appending without
//     superseding), plus refusal on missing/invalid authorization;
//  2. Target-card deletion invalidating an existing `covered` proposal, causing
//     `kander residual triage --accept-proposed` to refuse atomically with zero
//     ledger writes, followed by recovery with a fresh valid proposal.
func TestServiceCLIResidualWrapUpGrantAndTargetDeletion(t *testing.T) {
	setResidualCLIFixtureAuthor(t)
	t.Chdir(t.TempDir())
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	forbidden := filepath.Join(t.TempDir(), "forbidden-board")
	t.Setenv(board.EnvBoardDir, forbidden)
	t.Cleanup(func() {
		if _, err := os.Lstat(forbidden); !os.IsNotExist(err) {
			t.Errorf("CLI used local board: %v", err)
		}
	})
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")

	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.AgentLanguage = "en"
	cfg.Project.Name = "cli-residual-wrap-del"
	dataDir := t.TempDir()

	const fixtureRemote = "git@example.invalid:demo.git"
	srv, httpServer, session := startIsolatedCLIServer(t, dataDir, cfg, fixtureRemote)
	// Hold the worker lock in-process so CLI calls do not spawn a detached worker.
	wCtx, wCancel := context.WithCancel(t.Context())
	wDone := make(chan error, 1)
	go func() {
		wDone <- worker.Serve(wCtx, worker.Options{Home: session.Home, Tick: 20 * time.Millisecond, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	}()
	t.Cleanup(func() {
		wCancel()
		if err := <-wDone; err != nil {
			t.Errorf("worker: %v", err)
		}
	})
	var activeSrv = srv
	var activeHTTP = httpServer
	t.Cleanup(func() {
		if activeHTTP != nil {
			activeHTTP.Close()
		}
		if activeSrv != nil {
			_ = activeSrv.Close()
		}
	})

	ctx := t.Context()

	// Part 1: Wrap-up grant `--none` preservation and append via normal CLI.
	cardW, err := session.Project.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: "cli-wrap-grant", Title: "CLI wrap-up grant residual", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	todoServiceCard(t, session, cardW)
	grant, err := session.Project.Claim(ctx, "", cardW.TaskID, api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    session.Client.ClientID(),
		ExecutionID: "exec-cli-wrap-grant",
		Owner:       "codex",
		Start:       &api.StartInput{Session: "codex cli-wrap-grant", Window: "tmux:$1:@1:%1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cred := remote.Credential{
		ServerURL:   httpServer.URL,
		ClientID:    session.Client.ClientID(),
		ProjectID:   session.Info.ID,
		TaskID:      cardW.TaskID,
		ExecutionID: grant.Claim.ExecutionID,
		Generation:  grant.Claim.Generation,
		Token:       grant.Token,
	}
	if err := session.SaveCredential(cred); err != nil {
		t.Fatal(err)
	}
	proof := *cred.Claim()
	if grant.Task, err = session.Project.Execution(ctx, "", cardW.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, proof); err != nil {
		t.Fatal(err)
	}
	baseCommit := strings.Repeat("a", 40)
	delivCommit := strings.Repeat("c", 40)
	if _, err := session.Project.PublishDelivery(ctx, "", api.DeliveryEvidence{
		Purpose: "delivery", TaskID: cardW.TaskID, ExecutionID: grant.Claim.ExecutionID,
		Generation: grant.Claim.Generation, CardRevision: grant.Task.Revision, Commit: delivCommit,
		Ref:    api.DeliveryRef(session.Info.ID, cardW.TaskID, grant.Claim.Generation, delivCommit),
		Remote: "git@example.invalid:demo.git", ObservedAt: time.Now().UTC(),
	}, proof); err != nil {
		t.Fatal(err)
	}
	// Record initial pre-wrap item via normal CLI before entering review.
	preWrapFile := writeTempJSON(t, "pre-wrap.json", map[string]any{
		"items": []map[string]any{{"category": "environment", "text": "pre-wrap item to preserve"}},
	})
	preWrapOut := decodeCLIResult[api.ResidualRecordResult](t,
		runKander(t, "residual", "record", "--json", cardW.TaskID, "--file", preWrapFile).require(t, "pre-wrap record").stdout)
	if len(preWrapOut.Items) != 1 {
		t.Fatalf("pre-wrap record = %+v", preWrapOut)
	}
	item1 := preWrapOut.Items[0].ItemID

	cardW, err = session.Project.Move(ctx, "", cardW.TaskID, api.Move{State: "review", DeliveryCommit: delivCommit}, &proof)
	if err != nil {
		t.Fatal(err)
	}
	// Close sealed review plan on delivCommit.
	policy, err := session.Project.Policy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	plan := board.ReviewPlan{
		Schema: 1, Sealed: true, PlanID: cardW.TaskID + "-plan", Author: "coordinator",
		Basis: "isolated CLI wrap-up fixture", CWD: "project:" + session.Info.ID,
		ReportLanguage: "en", PolicyRevision: policy.Revision, TaskIDs: []string{cardW.TaskID},
		Batches: []board.ReviewPlanBatch{{
			BatchID: cardW.TaskID + "-batch", TaskIDs: []string{cardW.TaskID}, Base: baseCommit, TargetCommit: delivCommit,
			Requirements: map[string]string{"PMQA": "N/A: isolated CLI fixture", "Security": "N/A: repository policy"},
		}},
	}
	if _, err := session.Project.ReviewPlan(ctx, "", plan, &proof); err != nil {
		t.Fatal(err)
	}
	rawView, err := session.Project.ReviewBatchView(ctx, plan.Batches[0].BatchID)
	if err != nil {
		t.Fatal(err)
	}
	var view board.ReviewBatchView
	if err := json.Unmarshal(rawView, &view); err != nil {
		t.Fatal(err)
	}
	closeReq := board.ReviewCloseRequest{
		BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision,
		ViewHash: board.ReviewViewDigest(view), Author: "coordinator",
		Roles: map[string]board.ReviewRoleConclusion{},
	}
	edges, _, err := board.ReviewClosureEdges(view, closeReq)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.Project.ReviewClose(ctx, "", map[string]any{
		"request": closeReq,
		"evidence": board.ReviewGitEvidence{
			CWD: plan.CWD, Head: delivCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges,
		},
	}, &proof); err != nil {
		t.Fatal(err)
	}
	// Complete integration and authorize a wrap-up grant on cardW.
	cardW, err = session.Project.Show(ctx, cardW.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	targetRef := "refs/heads/v2"
	obs, err := session.Project.IntegrationObservation(ctx, api.IntegrationID(targetRef))
	if err != nil {
		t.Fatal(err)
	}
	member := api.IntegrationMember{TaskID: cardW.TaskID, Revision: cardW.Revision, Generation: grant.Claim.Generation, DeliveryCommit: delivCommit}
	intInput := api.IntegrationRequest{
		Purpose: "deliver", TargetRef: targetRef, BaseCommit: baseCommit, ExpectedTarget: baseCommit,
		Commit: delivCommit, ExecutionID: "cli-wrap-int", ActorExecutionID: grant.Claim.ExecutionID,
		Decision: "integrate reviewed CLI wrap-up fixture into v2", Members: []api.IntegrationMember{member},
		ObservationTicket: obs.Ticket,
		Edges:             []api.IntegrationEdge{{Ancestor: baseCommit, Descendant: delivCommit}, {Ancestor: delivCommit, Descendant: delivCommit}},
	}
	intGrant, err := session.Project.ClaimIntegration(ctx, "cli-wrap-claim", intInput, proof)
	if err != nil {
		t.Fatal(err)
	}
	intProof := client.Claim{Token: intGrant.Token, Generation: intGrant.Integration.Generation}
	if obs, err = session.Project.IntegrationObservation(ctx, intGrant.Integration.ID); err != nil {
		t.Fatal(err)
	}
	pushing, err := session.Project.IntegrationAction(ctx, "cli-wrap-pushing", intGrant.Integration.ID, api.IntegrationCommand{
		Action: "pushing", ExpectedRevision: intGrant.Integration.Revision, ObservedTarget: baseCommit, ObservationTicket: obs.Ticket,
	}, intProof)
	if err != nil {
		t.Fatal(err)
	}
	if obs, err = session.Project.IntegrationObservation(ctx, intGrant.Integration.ID); err != nil {
		t.Fatal(err)
	}
	integration, err := session.Project.IntegrationAction(ctx, "cli-wrap-confirm", intGrant.Integration.ID, api.IntegrationCommand{
		Action: "confirm", ExpectedRevision: pushing.Revision, ObservedTarget: delivCommit, ObservedAt: time.Now().UTC(),
		ObservationTicket: obs.Ticket, Edges: []api.IntegrationEdge{{Ancestor: delivCommit, Descendant: delivCommit}},
	}, intProof)
	if err != nil || integration.Phase != "integrated" {
		t.Fatalf("integration = %+v, %v", integration, err)
	}
	dispatchID := "cli-wrap-dispatch"
	wrapBinding := board.DispatchWrapUpBinding{
		Artifact: board.ArtifactReference{TaskID: cardW.TaskID, Path: "dispatches/" + dispatchID + "/integration.json"},
		Git: board.DispatchIntegration{
			IntegrationID: integration.ID, IntegrationExecution: integration.Request.ExecutionID, IntegrationGeneration: integration.Generation,
			DispatchID: dispatchID, TaskID: cardW.TaskID, CWD: "project:" + session.Info.ID,
			SourceCommit: delivCommit, ReviewTarget: delivCommit, ReviewBase: baseCommit,
			TargetCommit: integration.ObservedTarget, TargetRef: targetRef,
			Author: "coordinator", Basis: "CLI wrap-up fixture", VerifiedAt: time.Now().UTC().Add(-time.Second),
		},
	}
	wrapInput := board.DispatchInput{
		ID: dispatchID, TaskID: cardW.TaskID, Kind: "wrap-up",
		Message: "Record wrap-up residuals and complete", Base: delivCommit,
		Evidence: board.DispatchEvidence{WrapUp: &wrapBinding},
	}
	cardW, err = session.Project.Show(ctx, cardW.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	round, err := session.Project.DispatchAction(ctx, "", cardW.TaskID, "prepare", api.DispatchCommand{Input: &wrapInput, CardRevision: cardW.Revision}, proof)
	if err != nil {
		t.Fatal(err)
	}
	cardW, err = session.Project.Show(ctx, cardW.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	exit := board.WrapUpExitEvidence{
		Outcome: "stopped", CardRevision: cardW.Revision, ObservedAt: time.Now().UTC(),
		Session: board.MetadataFrom(cardW.Text, board.FieldSession), Window: board.MetadataFrom(cardW.Text, board.FieldWindow),
		Owner: board.MetadataFrom(cardW.Text, board.FieldOwner), StartedAt: board.MetadataFrom(cardW.Text, board.FieldStartedAt),
	}
	restricted, err := session.Project.DispatchAction(ctx, "", cardW.TaskID, "authorize-wrap-up", api.DispatchCommand{
		DispatchID: dispatchID, Revision: round.Revision, Exit: &exit, Author: "coordinator", Reason: "executor stopped",
	}, proof)
	if err != nil || restricted.WrapUpAuthority == nil {
		t.Fatalf("authorize-wrap-up = %+v, %v", restricted, err)
	}
	if _, err := session.Project.Move(ctx, "", cardW.TaskID, api.Move{State: "working", Authorization: restricted.Authorization}, &proof); err != nil {
		t.Fatal(err)
	}
	epochStr := strconv.FormatUint(restricted.Authorization.Epoch, 10)

	// CLI must refuse partial or mismatched wrap-up authorization flags.
	if badFlags := runKander(t, "residual", "record", cardW.TaskID, "--none", "--dispatch-id", dispatchID); badFlags.code == 0 {
		t.Fatal("CLI accepted --dispatch-id without --execution-epoch")
	}
	if badEpoch := runKander(t, "residual", "record", cardW.TaskID, "--none", "--dispatch-id", dispatchID, "--execution-epoch", "999"); badEpoch.code == 0 {
		t.Fatal("CLI accepted wrong wrap-up --execution-epoch")
	}

	// Normal CLI `--none` with wrap-up authorization preserves pre-wrap item1 unsuperseded.
	noneOut := decodeCLIResult[api.ResidualRecordResult](t,
		runKander(t, "residual", "record", "--json", cardW.TaskID, "--none", "--dispatch-id", dispatchID, "--execution-epoch", epochStr).require(t, "CLI wrap-up --none").stdout)
	if len(noneOut.Items) != 1 || noneOut.Items[0].ItemID != item1 {
		t.Fatalf("CLI wrap-up --none = %+v, want [%s]", noneOut, item1)
	}

	// Normal CLI `--file` with wrap-up authorization appends item2 without superseding item1.
	appendFile := writeTempJSON(t, "wrap-append.json", map[string]any{
		"items": []map[string]any{{"category": "scope", "text": "wrap-up appended item via CLI"}},
	})
	appOut := decodeCLIResult[api.ResidualRecordResult](t,
		runKander(t, "residual", "record", "--json", cardW.TaskID, "--file", appendFile, "--dispatch-id", dispatchID, "--execution-epoch", epochStr).require(t, "CLI wrap-up append").stdout)
	if len(appOut.Items) != 2 || appOut.Items[0].ItemID != item1 || appOut.Items[1].ItemID != cardW.TaskID+".002" {
		t.Fatalf("CLI wrap-up append = %+v", appOut)
	}
	show1 := decodeCLIResult[api.ResidualDetail](t, runKander(t, "residual", "show", "--json", item1).require(t, "CLI show item1").stdout)
	if show1.Item.Superseded {
		t.Fatalf("item1 was superseded under CLI wrap-up grant: %+v", show1)
	}
	if _, err := session.Project.Move(ctx, "", cardW.TaskID, api.Move{State: "done", Result: "completed", DeliveryCommit: delivCommit, Authorization: restricted.Authorization}, &proof); err != nil {
		t.Fatal(err)
	}
	shownW, err := session.Project.Show(ctx, cardW.TaskID)
	if err != nil || shownW.State != "done" {
		t.Fatalf("cardW after wrap-up done = %+v, %v", shownW, err)
	}
	listW := decodeCLIResult[api.ResidualList](t, runKander(t, "residual", "list", "--json", "--task", cardW.TaskID).require(t, "CLI list cardW after done").stdout)
	if len(listW.Items) != 2 || listW.Items[0].ItemID != item1 || listW.Items[1].ItemID != cardW.TaskID+".002" {
		t.Fatalf("CLI list cardW after wrap-up done = %+v", listW)
	}

	// Part 2: Target-card disappearance invalidates a covered proposal -> CLI
	// `--accept-proposed` refuses atomically with zero writes -> fresh proposal recovers.
	cardD, err := session.Project.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: "cli-del-src", Title: "CLI target delete source", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	cardD = readyServiceCard(t, session, cardD)
	cardE, err := session.Project.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: "cli-del-target", Title: "CLI target delete peer", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	todoServiceCard(t, session, cardE)

	dFile := writeTempJSON(t, "card-d.json", map[string]any{
		"items": []map[string]any{
			{"category": "scope", "text": "covered by cardE"},
			{"category": "verification-gap", "text": "batched peer item"},
		},
	})
	runKander(t, "residual", "record", "--json", cardD.TaskID, "--file", dFile).require(t, "CLI record cardD")
	propD := writeTempJSON(t, "prop-d.json", []map[string]any{
		{"item_id": cardD.TaskID + ".001", "state": "covered", "ref": cardE.TaskID},
		{"item_id": cardD.TaskID + ".002", "state": "batched", "ref": "device-run"},
	})
	runKander(t, "residual", "triage", "--json", "--file", propD, "--proposal").require(t, "CLI propose covered cardE")

	// Remove target cardE on disk while server is stopped, drop rebuildable index, and restart.
	activeHTTP.Close()
	activeHTTP = nil
	if err := activeSrv.Close(); err != nil {
		t.Fatal(err)
	}
	activeSrv = nil
	cardEDirs, err := filepath.Glob(filepath.Join(dataDir, "projects", "*", "board", "todo", cardE.TaskID))
	if err != nil || len(cardEDirs) != 1 {
		t.Fatalf("locate cardE dir: %v, %v", cardEDirs, err)
	}
	if err := os.RemoveAll(cardEDirs[0]); err != nil {
		t.Fatal(err)
	}
	indexFiles, _ := filepath.Glob(filepath.Join(dataDir, "projects", "*", "index.sqlite*"))
	for _, idx := range indexFiles {
		_ = os.Remove(idx)
	}
	activeSrv, activeHTTP, session = startIsolatedCLIServer(t, dataDir, cfg, "")

	ledgerBefore := snapshotCLILedgerFiles(t, dataDir)
	refused := runKander(t, "residual", "triage", "--accept-proposed", "--kind", "human", "--task", cardD.TaskID)
	if refused.code == 0 {
		t.Fatalf("CLI accepted stale covered proposal after target deletion: stdout=%q stderr=%q", refused.stdout, refused.stderr)
	}
	if ledgerAfter := snapshotCLILedgerFiles(t, dataDir); !slices.Equal(ledgerAfter, ledgerBefore) {
		t.Fatal("refused CLI --accept-proposed mutated residual ledger files")
	}
	listD := decodeCLIResult[api.ResidualList](t, runKander(t, "residual", "list", "--json", "--task", cardD.TaskID).require(t, "CLI list cardD after refusal").stdout)
	if len(listD.Items) != 2 || listD.Items[0].Decision != nil || listD.Items[1].Decision != nil {
		t.Fatalf("refused CLI --accept-proposed wrote partial decisions: %+v", listD)
	}

	// Replace stale covered proposal with a fresh valid proposal and recover cleanly via CLI.
	freshD := writeTempJSON(t, "fresh-d.json", []map[string]any{
		{"item_id": cardD.TaskID + ".001", "state": "no-action", "reason": "target card removed"},
	})
	runKander(t, "residual", "triage", "--json", "--file", freshD, "--proposal").require(t, "CLI fresh proposal")
	recovered := decodeCLIResult[api.ResidualTriageResult](t,
		runKander(t, "residual", "triage", "--json", "--accept-proposed", "--kind", "leader", "--task", cardD.TaskID, "--decision", "user 2026-12-10: target deleted").require(t, "CLI recover accept").stdout)
	if len(recovered.Records) != 2 {
		t.Fatalf("CLI recovered accept = %+v, want 2 records", recovered)
	}
	repeat := decodeCLIResult[api.ResidualTriageResult](t,
		runKander(t, "residual", "triage", "--json", "--accept-proposed", "--kind", "human", "--task", cardD.TaskID).require(t, "CLI repeat accept").stdout)
	if len(repeat.Records) != 0 {
		t.Fatalf("CLI repeat accept = %+v, want 0 records", repeat)
	}
}
