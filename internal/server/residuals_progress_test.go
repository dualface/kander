package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server"
)

func boardSnapshotFiles(t *testing.T, dir, sub string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "projects", "*", "board", ".kander", "groups", sub))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, root := range matches {
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				b, _ := os.ReadFile(path)
				out = append(out, path+"\n"+string(b))
			}
			return nil
		})
	}
	slices.Sort(out)
	return out
}

func assertRefusedReceipt(t *testing.T, dir, key, wantOp, wantBoardCode string) {
	t.Helper()
	roots, err := filepath.Glob(filepath.Join(dir, "projects", "*", "board", ".kander", "groups", "00000000-service-group", "receipts"))
	if err != nil {
		t.Fatal(err)
	}
	var found int
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || filepath.Ext(path) != ".json" {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			var r struct {
				Key       string          `json:"key"`
				Operation string          `json:"operation"`
				Status    string          `json:"status"`
				HTTP      int             `json:"http"`
				Body      json.RawMessage `json:"body"`
			}
			if err := json.Unmarshal(b, &r); err != nil {
				return nil
			}
			if r.Key != key {
				return nil
			}
			found++
			if r.Operation != wantOp || r.Status != "done" || r.HTTP != http.StatusUnprocessableEntity {
				t.Fatalf("refused receipt %s for key %s = {op:%q status:%q http:%d}, want {op:%q status:\"done\" http:%d}: %s",
					path, key, r.Operation, r.Status, r.HTTP, wantOp, http.StatusUnprocessableEntity, string(b))
			}
			var bodyErr api.Error
			if err := json.Unmarshal(r.Body, &bodyErr); err != nil {
				t.Fatalf("decode refused receipt body %s: %v", string(r.Body), err)
			}
			if bodyErr.Code != api.CodeBoardRejected || bodyErr.BoardCode != wantBoardCode {
				t.Fatalf("refused receipt body = {code:%q board_code:%q}, want {%q %q}",
					bodyErr.Code, bodyErr.BoardCode, api.CodeBoardRejected, wantBoardCode)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if found != 1 {
		t.Fatalf("expected exactly 1 persisted refusal receipt for key %s under %v, found %d", key, roots, found)
	}
}

// TestResidualWorkflowProgressDonePendingProposalAndCancel exercises the
// unified workflow through ordinary HTTP calls:
//   - member 0 records --none and reaches done with an integration receipt;
//   - member 1 records an open residual and receives a pending agent proposal,
//     yet still reaches done without any human/leader triage decision beforehand;
//     the card state, receipt, and pending proposal are observed separately, and
//     a human decision later settles the residual item;
//   - member 2 is explicitly cancelled from working into archived with result=cancelled
//     and its stored decision reference, holding no integration receipt.
func TestResidualWorkflowProgressDonePendingProposalAndCancel(t *testing.T) {
	ctx := t.Context()
	var extra api.Task
	w := newCoordWorld(t, func(s *worldSpec) {
		s.working = [2]bool{true, true}
		s.additionalMember = func(p *client.Project) string {
			extra = withTaskBranch(t, p, todoTask(t, p, "cancel-peer", coordGroup))
			return extra.TaskID
		}
	})
	extraGrant, err := claim(t, w.f.project("host-c"), extra.TaskID, "host-c")
	if err != nil {
		t.Fatal(err)
	}
	extraProof := client.Claim{Token: extraGrant.Token, Generation: extraGrant.Claim.Generation}

	// Member 0 declares --none; member 1 records an open residual and gets a pending agent proposal.
	recordNoResiduals(t, w.hosts[0], w.tasks[0], w.holder(0))
	rec1, err := w.hosts[1].RecordResiduals(ctx, "", w.tasks[1], residualRecord("device check deferred"), func() *client.Claim { h := w.holder(1); return &h }())
	if err != nil || len(rec1.Items) != 1 {
		t.Fatalf("member 1 record = %+v, %v", rec1, err)
	}
	item1 := rec1.Items[0].ItemID
	propRes, err := w.hosts[1].TriageResiduals(ctx, "", api.ResidualAuthorAgent, api.ResidualTriageRequest{
		Records:    []api.ResidualTriageInput{{ItemID: item1, State: "batched", Ref: "device-run"}},
		RecordedBy: "triage-agent",
	})
	if err != nil || len(propRes.Records) != 1 || propRes.Records[0].AuthorKind != api.ResidualAuthorAgent {
		t.Fatalf("agent proposal = %+v, %v", propRes, err)
	}

	var members []groupDeliveryMember
	for i, id := range w.tasks {
		w.toReview(i)
		card := w.show(id)
		members = append(members, groupDeliveryMember{taskID: id, delivery: card.Delivery.Commit})
	}
	plan := w.plan("residual-progress-plan", required(), coordBase, coordTarget)
	plan.Sealed = false
	if err := w.writePlan(plan, "residual-progress-plan", w.proof()); err != nil {
		t.Fatal(err)
	}
	withdrawWorkingMember(t, w, extra.TaskID, extraProof)
	members = append(members, groupDeliveryMember{taskID: extra.TaskID, done: true})

	batch := plan.Batches[0].BatchID
	clean := w.prepareRequest("residual-pmqa", batch, 0, required())
	run := w.finalize(w.prepare(clean), cleanReviewReport)
	publishAssigned(t, w, run, map[string][]string{})
	w.closeBatch(batch, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: run.RunID, PassedAt: coordTarget, Basis: "clean review"}})
	seal := board.ReviewPlanExtension{PlanID: plan.PlanID, ExpectedRevision: readPlan(t, w.coordinator, plan.PlanID).Revision, Seal: true, Author: "coordinator", Basis: "review complete"}
	if _, err := w.coordinator.ReviewAction(ctx, "", "extend-plan", seal, w.proof()); err != nil {
		t.Fatal(err)
	}

	input := groupDeliverInput(t, w.coordinator, coordGroup, w.request.ExecutionID, "residual-delivery", coordBase, coordTarget, members)
	input.Containment = api.IntegrationFastForward
	input.Edges = []api.IntegrationEdge{edge(coordBase, coordTarget)}
	for _, m := range members {
		if !m.done {
			input.Edges = append(input.Edges, edge(m.delivery, coordTarget))
		}
	}
	final := integrate(t, w.coordinator, input, "residual-progress", *w.proof())
	finishGroupMembers(t, w, final)

	// Observe card states, integration receipts, and residual ledger separately.
	for _, id := range w.tasks {
		card := w.show(id)
		if card.State != "done" || !strings.Contains(card.Text, "- RESULT: completed") {
			t.Fatalf("deliver card %s not done: state=%s text=%s", id, card.State, card.Text)
		}
		if _, err := w.coordinator.TaskIntegration(ctx, id); err != nil {
			t.Fatalf("missing integration receipt for %s: %v", id, err)
		}
	}
	cancelled := w.show(extra.TaskID)
	if cancelled.State != "archived" || !strings.Contains(cancelled.Text, "- RESULT: cancelled") ||
		!strings.Contains(cancelled.Text, "## LIFECYCLE_DECISION") ||
		!strings.Contains(cancelled.Text, `"decision_reference":"fixture"`) {
		t.Fatalf("cancelled card missing archived/result/decision: state=%s text=%s", cancelled.State, cancelled.Text)
	}
	_, err = w.coordinator.TaskIntegration(ctx, extra.TaskID)
	expectCode(t, err, api.CodeNotFound)

	// Member 1's item is still open with its pending agent proposal intact after done.
	detail, err := w.coordinator.Residual(ctx, item1)
	if err != nil || detail.Item.Superseded || detail.Item.TaskState != "done" || detail.Item.EffectiveState != board.ResidualStateOpen || detail.Item.Proposal == nil || detail.Item.Decision != nil {
		t.Fatalf("pending proposal after card done = %+v, %v", detail, err)
	}
	// A later human accept settles item1 without altering the completed card.
	acc, err := w.coordinator.AcceptResidualProposals(ctx, "", api.ResidualAuthorHuman, api.ResidualAcceptRequest{RecordedBy: "human-user"})
	if err != nil || len(acc.Records) != 1 || acc.Records[0].State != "batched" {
		t.Fatalf("post-done human accept = %+v, %v", acc, err)
	}
	afterDetail, err := w.coordinator.Residual(ctx, item1)
	if err != nil || afterDetail.Item.EffectiveState != "batched" || afterDetail.Item.Proposal != nil || afterDetail.Item.Decision == nil {
		t.Fatalf("detail after post-done accept = %+v, %v", afterDetail, err)
	}
}

// TestResidualWrapUpGrantNoneAndAppendHTTP verifies over HTTP that under an
// authorized wrap-up grant, recording --none preserves existing live items
// (does not supersede them) and recording new items appends without superseding.
func TestResidualWrapUpGrantNoneAndAppendHTTP(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()
	commit := strings.Repeat("c", 40)
	member, grant := integrationTaskPlan(t, f, p, "host-a", "grant-residual", commit, commit, true,
		api.StartInput{Session: "claude grant-residual", Window: "tmux:$1:@1:%1"})
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}

	// Record an initial residual item while the card is in review before wrap-up grant.
	initRec, err := p.RecordResiduals(ctx, "", member.TaskID, residualRecord("pre-wrap item"), &proof)
	if err != nil || len(initRec.Items) != 1 {
		t.Fatalf("initial record = %+v, %v", initRec, err)
	}
	item1 := initRec.Items[0].ItemID

	integration := integrate(t, p, integrationInput(t, p, member, grant.Claim.ExecutionID, "grant-residual-int"), "grant-int", proof)
	input := wrapUpRound(t, p, member, integration, "grant-wrap")
	round, err := p.DispatchAction(ctx, "", member.TaskID, "prepare", api.DispatchCommand{Input: &input, CardRevision: member.Revision}, proof)
	if err != nil {
		t.Fatal(err)
	}
	card, err := p.Show(ctx, member.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	exit := board.WrapUpExitEvidence{
		Outcome: "stopped", CardRevision: card.Revision, ObservedAt: time.Now().UTC(),
		Session: board.MetadataFrom(card.Text, board.FieldSession), Window: board.MetadataFrom(card.Text, board.FieldWindow),
		Owner: board.MetadataFrom(card.Text, board.FieldOwner), StartedAt: board.MetadataFrom(card.Text, board.FieldStartedAt),
	}
	restricted, err := p.DispatchAction(ctx, "", member.TaskID, "authorize-wrap-up", api.DispatchCommand{
		DispatchID: input.ID, Revision: round.Revision, Exit: &exit, Author: "coordinator", Reason: "executor stopped",
	}, proof)
	if err != nil || restricted.WrapUpAuthority == nil {
		t.Fatalf("authorize-wrap-up = %+v, %v", restricted, err)
	}
	if _, err := p.Move(ctx, "", member.TaskID, api.Move{State: "working", Authorization: restricted.Authorization}, &proof); err != nil {
		t.Fatal(err)
	}
	// Under the wrap-up grant, --none must preserve item1 without superseding it.
	noneRes, err := p.RecordResiduals(ctx, "", member.TaskID, api.ResidualRecord{None: true, RecordedBy: "agent", Authorization: restricted.Authorization}, &proof)
	if err != nil || len(noneRes.Items) != 1 || noneRes.Items[0].ItemID != item1 {
		t.Fatalf("wrap-up grant --none = %+v, %v", noneRes, err)
	}
	// Appending under the wrap-up grant adds item2 while preserving item1 live.
	appRes, err := p.RecordResiduals(ctx, "", member.TaskID, api.ResidualRecord{
		Items:         []api.ResidualInput{{Category: "scope", Text: "wrap-up appended item"}},
		RecordedBy:    "agent",
		Authorization: restricted.Authorization,
	}, &proof)
	if err != nil || len(appRes.Items) != 2 || appRes.Items[0].ItemID != item1 {
		t.Fatalf("wrap-up grant append = %+v, %v", appRes, err)
	}
	detail1, err := p.Residual(ctx, item1)
	if err != nil || detail1.Item.Superseded {
		t.Fatalf("item1 superseded under wrap-up grant: %+v, %v", detail1, err)
	}
	if _, err := p.Move(ctx, "", member.TaskID, api.Move{State: "done", Result: "completed", DeliveryCommit: integration.Request.Commit, Authorization: restricted.Authorization}, &proof); err != nil {
		t.Fatal(err)
	}
}

// TestResidualCrossCardStaleRefAndTargetDeletionHTTP verifies atomic zero-write
// refusal (both ledger files and operation receipts untouched) when a previously
// valid reference becomes stale via cross-card replacement or target deletion,
// followed by recovery with a fresh authorized proposal and idempotent repeat.
func TestResidualCrossCardStaleRefAndTargetDeletionHTTP(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()

	cardA, proofA := residualCard(t, p, "stale-http-a", "host-a")
	cardB, proofB := residualCard(t, p, "stale-http-b", "host-a")
	cardC := todoTask(t, p, "stale-http-c")

	if _, err := p.RecordResiduals(ctx, "", cardA, residualRecord("a1", "a2"), proofA); err != nil {
		t.Fatal(err)
	}
	if _, err := p.RecordResiduals(ctx, "", cardB, residualRecord("b1"), proofB); err != nil {
		t.Fatal(err)
	}
	// Propose cross-card duplicate (a1 -> b1) and batched (a2 -> device-run).
	if _, err := p.TriageResiduals(ctx, "", api.ResidualAuthorAgent, api.ResidualTriageRequest{
		Records: []api.ResidualTriageInput{
			{ItemID: cardA + ".001", State: "duplicate", Ref: cardB + ".001"},
			{ItemID: cardA + ".002", State: "batched", Ref: "device-run"},
		},
		RecordedBy: "triage-agent",
	}); err != nil {
		t.Fatal(err)
	}
	// Card B replaces its record with --none, superseding b1.
	if _, err := p.RecordResiduals(ctx, "", cardB, api.ResidualRecord{None: true, RecordedBy: "agent"}, proofB); err != nil {
		t.Fatal(err)
	}
	ledgerBefore := boardSnapshotFiles(t, f.dir, board.ResidualControlGroup)
	failKey := client.NewKey()
	_, err := p.AcceptResidualProposals(ctx, failKey, api.ResidualAuthorHuman, api.ResidualAcceptRequest{RecordedBy: "human-user"})
	expectCode(t, err, api.CodeBoardRejected)
	if !slices.Equal(boardSnapshotFiles(t, f.dir, board.ResidualControlGroup), ledgerBefore) {
		t.Fatal("refused cross-card stale accept mutated ledger files")
	}
	assertRefusedReceipt(t, f.dir, failKey, "residual-accept-"+api.ResidualAuthorHuman, "board.residual_ref_invalid")
	// Replaying the failed idempotency key replays the refusal without touching the ledger.
	_, err = p.AcceptResidualProposals(ctx, failKey, api.ResidualAuthorHuman, api.ResidualAcceptRequest{RecordedBy: "human-user"})
	expectCode(t, err, api.CodeBoardRejected)
	if !slices.Equal(boardSnapshotFiles(t, f.dir, board.ResidualControlGroup), ledgerBefore) {
		t.Fatal("replayed refused cross-card stale accept mutated ledger files")
	}
	listA, err := p.Residuals(ctx, client.ResidualFilter{Task: cardA})
	if err != nil || len(listA.Items) != 2 || listA.Items[0].Decision != nil || listA.Items[1].Decision != nil {
		t.Fatalf("refused cross-card stale accept wrote partial decisions: %+v, %v", listA, err)
	}

	// Recover via fresh valid proposal pointing to cardC (covered), then delete cardC on disk
	// to test target-card disappearance invalidating a previously valid covered proposal.
	if _, err := p.TriageResiduals(ctx, "", api.ResidualAuthorAgent, api.ResidualTriageRequest{
		Records:    []api.ResidualTriageInput{{ItemID: cardA + ".001", State: "covered", Ref: cardC.TaskID}},
		RecordedBy: "triage-agent",
	}); err != nil {
		t.Fatal(err)
	}
	f.stop()
	cardCDirs, err := filepath.Glob(filepath.Join(f.dir, "projects", "*", "board", "todo", cardC.TaskID))
	if err != nil || len(cardCDirs) != 1 {
		t.Fatalf("locate cardC dir: %v, %v", cardCDirs, err)
	}
	if err := os.RemoveAll(cardCDirs[0]); err != nil {
		t.Fatal(err)
	}
	indexFiles, _ := filepath.Glob(filepath.Join(f.dir, "projects", "*", "index.sqlite*"))
	for _, idx := range indexFiles {
		_ = os.Remove(idx)
	}
	f = start(t, f.dir, f.clock)
	p = f.project("host-a")
	ledgerBefore = boardSnapshotFiles(t, f.dir, board.ResidualControlGroup)
	delFailKey := client.NewKey()
	_, err = p.AcceptResidualProposals(ctx, delFailKey, api.ResidualAuthorLeader, api.ResidualAcceptRequest{
		Decision:   "user 2026-12-10: accept proposals",
		RecordedBy: "leader",
	})
	expectCode(t, err, api.CodeBoardRejected)
	if !slices.Equal(boardSnapshotFiles(t, f.dir, board.ResidualControlGroup), ledgerBefore) {
		t.Fatal("refused deleted-target accept mutated ledger files")
	}
	assertRefusedReceipt(t, f.dir, delFailKey, "residual-accept-"+api.ResidualAuthorLeader, "board.residual_ref_invalid")
	// Replaying the failed idempotency key replays the refusal without touching the ledger.
	_, err = p.AcceptResidualProposals(ctx, delFailKey, api.ResidualAuthorLeader, api.ResidualAcceptRequest{
		Decision:   "user 2026-12-10: accept proposals",
		RecordedBy: "leader",
	})
	expectCode(t, err, api.CodeBoardRejected)
	if !slices.Equal(boardSnapshotFiles(t, f.dir, board.ResidualControlGroup), ledgerBefore) {
		t.Fatal("replayed refused deleted-target accept mutated ledger files")
	}
	listA, err = p.Residuals(ctx, client.ResidualFilter{Task: cardA})
	if err != nil || len(listA.Items) != 2 || listA.Items[0].Decision != nil || listA.Items[1].Decision != nil {
		t.Fatalf("refused deleted-target accept wrote partial decisions: %+v, %v", listA, err)
	}

	// Replace stale covered proposal with a fresh valid decision/proposal and retry accept.
	if _, err := p.TriageResiduals(ctx, "", api.ResidualAuthorAgent, api.ResidualTriageRequest{
		Records:    []api.ResidualTriageInput{{ItemID: cardA + ".001", State: "no-action", Reason: "cardC removed"}},
		RecordedBy: "triage-agent",
	}); err != nil {
		t.Fatal(err)
	}
	okAcc, err := p.AcceptResidualProposals(ctx, client.NewKey(), api.ResidualAuthorLeader, api.ResidualAcceptRequest{
		Decision:   "user 2026-12-10: accept refreshed proposals",
		RecordedBy: "leader",
	})
	if err != nil || len(okAcc.Records) != 2 {
		t.Fatalf("recovery accept = %+v, %v", okAcc, err)
	}
	// Idempotent repeat returns zero records.
	repeat, err := p.AcceptResidualProposals(ctx, client.NewKey(), api.ResidualAuthorHuman, api.ResidualAcceptRequest{RecordedBy: "human-user"})
	if err != nil || len(repeat.Records) != 0 {
		t.Fatalf("repeat accept = %+v, %v", repeat, err)
	}
	// Agent cannot accept proposals (no route / rejected).
	_, err = p.AcceptResidualProposals(ctx, client.NewKey(), api.ResidualAuthorAgent, api.ResidualAcceptRequest{RecordedBy: "agent"})
	if err == nil {
		t.Fatal("agent accept-proposed succeeded")
	}
}

// TestResidualActivationDamagedAndAttributionKernelHTTP verifies that:
//  1. a damaged control/residual-activation.json refuses project open without overwriting it;
//  2. a configured Attribution hook that returns missing or blank caller refuses residual writes
//     with CodeAttributionRequired instead of falling back to client RecordedBy.
func TestResidualActivationDamagedAndAttributionKernelHTTP(t *testing.T) {
	t.Run("damaged activation refuses project open without overwriting", func(t *testing.T) {
		f := newFixture(t)
		p := f.project("host-a")
		projID := p.ID()
		if _, err := p.Residuals(t.Context(), client.ResidualFilter{}); err != nil {
			t.Fatal(err)
		}
		matches, err := filepath.Glob(filepath.Join(f.dir, "projects", "*", "control", "residual-activation.json"))
		if err != nil || len(matches) != 1 {
			t.Fatalf("activation file: %v %v", matches, err)
		}
		f.stop()
		damaged := `{"schema":1,"activated_at":"not-a-timestamp"}` + "\n"
		if err := os.WriteFile(matches[0], []byte(damaged), 0o600); err != nil {
			t.Fatal(err)
		}
		reopened := start(t, f.dir, f.clock)
		c, err := client.New(reopened.http.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Register(t.Context(), "demo", "git@example.invalid:demo.git")
		expectCode(t, err, api.CodeNotReady)
		_, err = c.Project(projID).Residuals(t.Context(), client.ResidualFilter{})
		expectCode(t, err, api.CodeNotReady)
		after, err := os.ReadFile(matches[0])
		if err != nil || string(after) != damaged {
			t.Fatalf("damaged activation was overwritten: %q", string(after))
		}
	})

	t.Run("hooked missing and blank attribution refuse without client fallback", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			value string
			found bool
		}{
			{"missing caller", "", false},
			{"blank caller", "   \t ", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := newFixture(t)
				p := f.project("host-a")
				id, proof := residualCard(t, p, "attr-hook", "host-a")
				if _, err := p.RecordResiduals(t.Context(), "", id, residualRecord("item"), proof); err != nil {
					t.Fatal(err)
				}
				f.stop()
				p = startWithHooks(t, f.dir, f.clock, server.Hooks{
					Attribution: func(context.Context) (string, bool) { return tc.value, tc.found },
				}).project("host-a")
				_, err := p.RecordResiduals(t.Context(), "", id, residualRecord("forged"), proof)
				expectCode(t, err, api.CodeAttributionRequired)
				_, err = p.TriageResiduals(t.Context(), "", api.ResidualAuthorHuman, api.ResidualTriageRequest{
					Records:    []api.ResidualTriageInput{{ItemID: id + ".001", State: "batched", Ref: "run"}},
					RecordedBy: "ClientFallback",
				})
				expectCode(t, err, api.CodeAttributionRequired)
				_, err = p.AcceptResidualProposals(t.Context(), "", api.ResidualAuthorHuman, api.ResidualAcceptRequest{
					RecordedBy: "ClientFallback",
				})
				expectCode(t, err, api.CodeAttributionRequired)
			})
		}
	})
}

// TestResidualReviewDeferredHTTPListVsAccept checks the HTTP contract contrast
// on review-deferred items between GET /residuals and POST /residuals/accept/human.
func TestResidualReviewDeferredHTTPListVsAccept(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()
	id, proof := residualCard(t, p, "deferred-http", "host-a")
	if _, err := p.RecordResiduals(ctx, "", id, residualRecord("ordinary"), proof); err != nil {
		t.Fatal(err)
	}
	// Seed a review-deferred snapshot item on the card file in the ledger, as a done move produces.
	cardPaths, err := filepath.Glob(filepath.Join(f.dir, "projects", "*", "board", ".kander", "groups", board.ResidualControlGroup, "cards", id+".json"))
	if err != nil || len(cardPaths) != 1 {
		t.Fatalf("card ledger path: %v %v", cardPaths, err)
	}
	raw, err := os.ReadFile(cardPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	var cardDoc map[string]any
	if err := json.Unmarshal(raw, &cardDoc); err != nil {
		t.Fatal(err)
	}
	itemsSlice := cardDoc["items"].([]any)
	itemsSlice = append(itemsSlice, map[string]any{
		"item_id":     id + ".002",
		"task_id":     id,
		"source":      map[string]any{"kind": board.ResidualSourceReview, "run_id": "r1", "finding_id": "PM-02"},
		"category":    board.ResidualCategoryReviewDeferred,
		"text":        "deferred finding",
		"superseded":  false,
		"recorded_at": "2026-12-09T10:00:00Z",
		"seq":         10,
	})
	cardDoc["items"] = itemsSlice
	cardDoc["next"] = 3
	updated, err := json.MarshalIndent(cardDoc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cardPaths[0], append(updated, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	// Propose no-action on the review-deferred item.
	if _, err := p.TriageResiduals(ctx, "", api.ResidualAuthorAgent, api.ResidualTriageRequest{
		Records:    []api.ResidualTriageInput{{ItemID: id + ".002", State: "no-action", Reason: "deferred"}},
		RecordedBy: "agent",
	}); err != nil {
		t.Fatal(err)
	}
	// Default GET /residuals hides review-deferred (returns only item .001).
	defList, err := p.Residuals(ctx, client.ResidualFilter{})
	if err != nil || len(defList.Items) != 1 || defList.Items[0].ItemID != id+".001" {
		t.Fatalf("default GET /residuals = %+v, %v", defList, err)
	}
	// include_deferred=true shows both.
	incList, err := p.Residuals(ctx, client.ResidualFilter{IncludeDeferred: true})
	if err != nil || len(incList.Items) != 2 {
		t.Fatalf("include_deferred GET /residuals = %+v, %v", incList, err)
	}
	// POST /residuals/accept/human with empty categories accepts the review-deferred proposal!
	acc, err := p.AcceptResidualProposals(ctx, "", api.ResidualAuthorHuman, api.ResidualAcceptRequest{RecordedBy: "human"})
	if err != nil || len(acc.Records) != 1 || acc.Records[0].ItemID != id+".002" || acc.Records[0].State != "no-action" {
		t.Fatalf("POST /residuals/accept/human = %+v, %v", acc, err)
	}
}
