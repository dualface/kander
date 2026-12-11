package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/statemachine/serverclaim"
)

type reclaimTestServer struct {
	t    *testing.T
	s    *Server
	http *httptest.Server
	at   *atomic.Int64
}

func newReclaimTestServer(t *testing.T) *reclaimTestServer {
	t.Helper()
	var at atomic.Int64
	at.Store(time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC).UnixNano())
	now := func() time.Time { return time.Unix(0, at.Load()) }
	s, err := Open(Options{
		DataDir: t.TempDir(), TTL: 90 * time.Second, RenewInterval: 15 * time.Second, Now: now,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.IndexDifferentialHandler(t))
	t.Cleanup(func() {
		h.Close()
		_ = s.Close()
	})
	return &reclaimTestServer{t: t, s: s, http: h, at: &at}
}

func (f *reclaimTestServer) advance(d time.Duration) { f.at.Add(int64(d)) }

func (f *reclaimTestServer) client(clientID string, remote ...string) (*client.Client, *client.Project) {
	f.t.Helper()
	c, err := client.New(f.http.URL, clientID)
	if err != nil {
		f.t.Fatal(err)
	}
	c.Backoff = time.Millisecond
	repo := ""
	if len(remote) > 0 {
		repo = remote[0]
	}
	info, err := c.Register(f.t.Context(), "demo", repo)
	if err != nil {
		f.t.Fatal(err)
	}
	return c, c.Project(info.ID)
}

func (f *reclaimTestServer) todo(p *client.Project, slug, group string) api.Task {
	f.t.Helper()
	ctx := f.t.Context()
	card, err := p.NewTask(ctx, "", api.NewTask{Type: "bug", Slug: slug, Title: "Reclaim " + slug, Language: "en"})
	if err != nil {
		f.t.Fatal(err)
	}
	text := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: feat/"+slug, 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	if group != "" {
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nCARD_REVIEW: PASS\n", 1)
	}
	if card, err = p.PutDocument(ctx, "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil); err != nil {
		f.t.Fatal(err)
	}
	if card, err = p.Move(ctx, "", card.TaskID, api.Move{State: "todo"}, nil); err != nil {
		f.t.Fatal(err)
	}
	return card
}

func TestReclaimMovesReviewCardClearsSessionAndSupersedesPriorWork(t *testing.T) {
	f := newReclaimTestServer(t)
	ctx := t.Context()
	cA, pA := f.client("c-000000000001-hosta", "https://example.invalid/demo.git")
	_, pB := f.client("c-000000000002-hostb", "https://example.invalid/demo.git")

	// Register host A so we can bind a start order to generation 1 and verify
	// reclaim supersedes both the unconfirmed start order and open requests.
	hb := api.HostHeartbeat{
		ClientID: "c-000000000001-hosta", Name: "hosta", WorkerID: "w-hosta", Version: "test",
		Accepting: true, OrderProtocol: api.StartOrderProtocol,
		Projects: []api.HostProject{{Project: "demo", Agents: []string{"claude", "codex"}, Launchers: []string{"tmux-session"}}},
	}
	if _, err := cA.Heartbeat(ctx, hb, 0); err != nil {
		t.Fatal(err)
	}

	card := f.todo(pA, "launcher-review", "")
	order, err := pA.CreateStartOrder(ctx, "", api.NewStartOrder{TaskID: card.TaskID, Host: "hosta"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pA.AcceptStartOrder(ctx, "", order.ID); err != nil {
		t.Fatal(err)
	}
	grant1, err := pA.Claim(ctx, "", card.TaskID, api.ClaimRequest{
		BranchMode: "main-only", ClientID: "c-000000000001-hosta", ExecutionID: "exec-1", Owner: "claude",
		StartOrderID: order.ID,
		Start:        &api.StartInput{Session: "claude sess-1", Window: "tmux:$1:@1:%1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	proof1 := client.Claim{Token: grant1.Token, Generation: grant1.Claim.Generation}
	if grant1.Claim.BranchSnapshot == nil || grant1.Claim.BranchSnapshot.BranchMode != "main-only" {
		t.Fatalf("unexpected branch snapshot on claim 1: %+v", grant1.Claim.BranchSnapshot)
	}
	// Move card into review while start order stays claimed (unconfirmed), and
	// create an open collaboration request targeting generation 1.
	deliveryCommit := strings.Repeat("a", 40)
	if _, err := pA.PublishDelivery(ctx, "", api.DeliveryEvidence{
		Purpose: "delivery", TaskID: card.TaskID, ExecutionID: grant1.Claim.ExecutionID,
		Generation: grant1.Claim.Generation, CardRevision: grant1.Task.Revision,
		Commit: deliveryCommit, Ref: api.DeliveryRef(pA.ID(), card.TaskID, grant1.Claim.Generation, deliveryCommit),
		Remote: "https://example.invalid/demo.git", ObservedAt: f.atTime(),
	}, proof1); err != nil {
		t.Fatal(err)
	}
	reviewCard, err := pA.Move(ctx, "", card.TaskID, api.Move{
		State: "review", DeliveryCommit: deliveryCommit,
	}, &proof1)
	if err != nil {
		t.Fatal(err)
	}
	openReq, err := pB.CreateRequest(ctx, "", card.TaskID, api.NewCollabRequest{
		Kind: api.RequestNote, Message: "old generation note", FromClient: "c-000000000002-hostb",
		TargetGeneration: grant1.Claim.Generation,
	})
	if err != nil {
		t.Fatal(err)
	}

	proj, err := f.s.project(pA.ID())
	if err != nil {
		t.Fatal(err)
	}
	if _, hasStart := proj.starts[card.TaskID]; !hasStart {
		t.Fatal("expected start cursor to exist before reclaim")
	}
	beforeClaimLines := strings.Count(reviewCard.Text, `"kind":"claim"`)

	// Active lease refuses reclaim with lease_active and leaves state untouched.
	probe := claimProbe{t: t, s: f.s, p: pB}
	reclaimReq := api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "c-000000000002-hostb", ExecutionID: "exec-2", Owner: "codex",
		Decision: "user 2026-12-06: reclaim review card", ExpectedRevision: reviewCard.Revision,
		ExpectedGeneration: grant1.Claim.Generation,
	}
	probe.refines(card.TaskID, serverclaim.Takeover{Expected: 1, Fresh: true, Restart: false, G: 2, Tg: 2}, false, func() error {
		_, err := pB.Reclaim(ctx, "active-reclaim", card.TaskID, reclaimReq)
		if !api.IsCode(err, api.CodeLeaseActive) {
			t.Fatalf("active lease reclaim: want lease_active, got %v", err)
		}
		return err
	})

	// Let generation 1's lease lapse; reclaim now succeeds and refines ServerClaim.Takeover(restart=false).
	f.advance(95 * time.Second)
	reclaimKey := client.NewKey()
	var grant2 api.ClaimGrant
	probe.refines(card.TaskID, serverclaim.Takeover{Expected: 1, Fresh: true, Restart: false, G: 2, Tg: 2}, true, func() error {
		var rerr error
		grant2, rerr = pB.Reclaim(ctx, reclaimKey, card.TaskID, reclaimReq)
		return rerr
	})

	if grant2.Task.State != "working" || grant2.Claim.Generation != 2 || grant2.Claim.Status != api.ClaimActive || grant2.Token == "" {
		t.Fatalf("unexpected reclaim grant: %+v", grant2)
	}
	if board.MetadataFrom(grant2.Task.Text, board.FieldOwner) != "codex" {
		t.Fatalf("owner = %q, want codex", board.MetadataFrom(grant2.Task.Text, board.FieldOwner))
	}
	if board.MetadataFrom(grant2.Task.Text, board.FieldSession) != "" || board.MetadataFrom(grant2.Task.Text, board.FieldWindow) != "" {
		t.Fatalf("reclaim kept stale SESSION/WINDOW:\n%s", grant2.Task.Text)
	}
	if !strings.Contains(grant2.Task.Text, `"kind":"reclaim"`) || strings.Count(grant2.Task.Text, `"kind":"claim"`) != beforeClaimLines+1 {
		t.Fatalf("reclaim missed handoff or fresh claim identity:\n%s", grant2.Task.Text)
	}
	if grant2.Claim.BranchSnapshot == nil || grant2.Claim.BranchSnapshot.BranchMode != "main-only" {
		t.Fatalf("reclaim did not preserve BranchSnapshot: %+v", grant2.Claim.BranchSnapshot)
	}
	record, err := pB.ExecutionRecord(ctx, card.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if record.Kind != board.ExecutionReclaim || record.Status != board.ExecutionRunning || record.Session != "" || record.Window != "" || record.Owner != "codex" {
		t.Fatalf("unexpected execution record after reclaim: %+v", record)
	}

	// Stored claim record has empty LaunchRecordID, appended handoff, and cleared p.starts.
	stored, found, err := proj.readClaim(card.TaskID)
	if err != nil || !found {
		t.Fatalf("readClaim: found=%t err=%v", found, err)
	}
	if stored.LaunchRecordID != "" || len(stored.Handoffs) != 1 || stored.Handoffs[0].FromGeneration != 1 || stored.Handoffs[0].ToGeneration != 2 || stored.Handoffs[0].Decision != reclaimReq.Decision {
		t.Fatalf("unexpected stored claim record: %+v", stored)
	}
	if _, hasStart := proj.starts[card.TaskID]; hasStart {
		t.Fatal("p.starts was not cleared after reclaim")
	}

	// Start order and open collaboration request from generation 1 are superseded.
	gotOrder, err := pB.StartOrder(ctx, order.ID)
	if err != nil || gotOrder.State != api.StartOrderFailed || gotOrder.Reason == nil || gotOrder.Reason.Code != api.OrderReasonSuperseded {
		t.Fatalf("start order after reclaim: %+v %v", gotOrder, err)
	}
	reqs, err := pB.Requests(ctx, card.TaskID)
	if err != nil || len(reqs) != 1 || reqs[0].ID != openReq.ID || reqs[0].Status != api.RequestSuperseded {
		t.Fatalf("requests after reclaim: %+v %v", reqs, err)
	}

	// Same idempotency key replays the exact same generation and a valid derived token,
	// even after a subsequent edit advances the card's revision.
	proof2 := client.Claim{Token: grant2.Token, Generation: grant2.Claim.Generation}
	if _, err := pB.PutDocument(ctx, "", card.TaskID, api.Document{
		Path:             "spec.md",
		Text:             grant2.Task.Text + "\n- replay-check\n",
		ExpectedRevision: grant2.Task.Revision,
	}, &proof2); err != nil {
		t.Fatalf("advance card revision before replay: %v", err)
	}
	replayed, err := pB.Reclaim(ctx, reclaimKey, card.TaskID, reclaimReq)
	if err != nil {
		t.Fatalf("idempotent replay: %v", err)
	}
	if replayed.Claim.Generation != grant2.Claim.Generation || replayed.Token != grant2.Token || replayed.Task.Revision != grant2.Task.Revision {
		t.Fatalf("replay mismatch:\ngot  %+v\nwant %+v", replayed, grant2)
	}
	// Derived token works for holder writes.
	if _, err := pB.Renew(ctx, card.TaskID, client.Claim{Token: replayed.Token, Generation: replayed.Claim.Generation}); err != nil {
		t.Fatalf("renew with replayed token: %v", err)
	}
}

func TestReclaimRefusalsAndMigratedReviewCard(t *testing.T) {
	f := newReclaimTestServer(t)
	ctx := t.Context()
	_, pA := f.client("host-a")
	_, pB := f.client("host-b")

	// 1. Source state checks run before lease check: working card returns invalid_request
	// mentioning resume --agent, NOT lease_active (both while active and after lapse).
	workingCard := f.todo(pA, "working-refusal", "")
	grantW, err := pA.Claim(ctx, "", workingCard.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-w1", Owner: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = pB.Reclaim(ctx, "", workingCard.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-w2", Owner: "codex",
		Decision: "user: reclaim working", ExpectedRevision: grantW.Task.Revision, ExpectedGeneration: grantW.Claim.Generation,
	})
	if !api.IsCode(err, api.CodeInvalidRequest) || !strings.Contains(err.Error(), "kander resume") || !strings.Contains(err.Error(), "--agent") {
		t.Fatalf("working card (active lease): want invalid_request mentioning resume --agent, got %v", err)
	}

	// 2. Non-claimed states (todo, backlog, done) return claim_required.
	todoCard := f.todo(pA, "todo-refusal", "")
	_, err = pB.Reclaim(ctx, "", todoCard.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-t1", Owner: "codex",
		Decision: "user: reclaim todo", ExpectedRevision: todoCard.Revision,
	})
	if !api.IsCode(err, api.CodeClaimRequired) {
		t.Fatalf("todo card: want claim_required, got %v", err)
	}
	backlogCard, err := pA.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: "backlog-refusal", Title: "Backlog", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = pB.Reclaim(ctx, "", backlogCard.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-b1", Owner: "codex",
		Decision: "user: reclaim backlog", ExpectedRevision: backlogCard.Revision,
	})
	if !api.IsCode(err, api.CodeClaimRequired) {
		t.Fatalf("backlog card: want claim_required, got %v", err)
	}

	// 3. Invalid request fields rejected before touching the board.
	reviewSource := f.todo(pA, "invalid-fields", "")
	grantR, err := pA.Claim(ctx, "", reviewSource.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-r1", Owner: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	proofR := client.Claim{Token: grantR.Token, Generation: grantR.Claim.Generation}
	inReview, err := pA.Move(ctx, "", reviewSource.TaskID, api.Move{State: "review"}, &proofR)
	if err != nil {
		t.Fatal(err)
	}
	f.advance(95 * time.Second)

	baseValid := api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-r2", Owner: "codex",
		Decision: "user: reclaim", ExpectedRevision: inReview.Revision, ExpectedGeneration: grantR.Claim.Generation,
	}
	invalidCases := []struct {
		name string
		edit func(*api.ClaimRequest)
	}{
		{"blank decision", func(r *api.ClaimRequest) { r.Decision = "   " }},
		{"with start", func(r *api.ClaimRequest) { r.Start = &api.StartInput{Session: "codex"} }},
		{"with start order", func(r *api.ClaimRequest) { r.StartOrderID = "order-1" }},
		{"with dispatch", func(r *api.ClaimRequest) { r.Dispatch = &board.DispatchTakeover{Mode: "retain"} }},
		{"with previous presence", func(r *api.ClaimRequest) { r.PreviousPresence = &api.AgentObservation{Status: "stopped"} }},
		{"with observation ticket", func(r *api.ClaimRequest) { r.ObservationTicket = "ticket-1" }},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			req := baseValid
			tc.edit(&req)
			if _, err := pB.Reclaim(ctx, "", reviewSource.TaskID, req); !api.IsCode(err, api.CodeInvalidRequest) {
				t.Fatalf("%s: want invalid_request, got %v", tc.name, err)
			}
		})
	}

	// Project.Reclaim requires callers to supply ExpectedRevision (never auto-fills
	// from Show, which would break cross-call idempotent retries).
	zeroRevReq := baseValid
	zeroRevReq.ExpectedRevision = 0
	if _, err := pB.Reclaim(ctx, client.NewKey(), reviewSource.TaskID, zeroRevReq); !api.IsCode(err, api.CodeRevisionConflict) {
		t.Fatalf("zero expected_revision via Project.Reclaim: want revision_conflict, got %v", err)
	}

	// Missing ExpectedRevision over raw HTTP also returns revision_conflict.
	rawReq := baseValid
	rawReq.ExpectedRevision = 0
	body, _ := json.Marshal(rawReq)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, f.http.URL+"/api/v1/projects/"+pB.ID()+"/tasks/"+reviewSource.TaskID+"/reclaim", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	httpReq.Header.Set(api.HeaderClientID, "host-b")
	httpReq.Header.Set(api.HeaderIdempotencyKey, client.NewKey())
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		t.Fatal(err)
	}
	var apiErr api.Error
	_ = json.NewDecoder(resp.Body).Decode(&apiErr)
	_ = resp.Body.Close()
	if apiErr.Code != api.CodeRevisionConflict {
		t.Fatalf("zero expected_revision: want revision_conflict, got %d %+v", resp.StatusCode, apiErr)
	}

	// Stale generation and reused execution ID return lease_invalid.
	staleGen := baseValid
	staleGen.ExpectedGeneration = 99
	if _, err := pB.Reclaim(ctx, "", reviewSource.TaskID, staleGen); !api.IsCode(err, api.CodeLeaseInvalid) {
		t.Fatalf("stale generation: want lease_invalid, got %v", err)
	}
	sameExec := baseValid
	sameExec.ExecutionID = "exec-r1"
	if _, err := pB.Reclaim(ctx, "", reviewSource.TaskID, sameExec); !api.IsCode(err, api.CodeLeaseInvalid) {
		t.Fatalf("same execution ID: want lease_invalid, got %v", err)
	}

	// 4. Migrated review card with no claim record can be reclaimed with ExpectedGeneration 0.
	proj, err := f.s.project(pA.ID())
	if err != nil {
		t.Fatal(err)
	}
	migrated := f.todo(pA, "migrated-review", "")
	snap, err := board.ReadSnapshot(proj.board, migrated.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := board.MoveWithOptions(snap.Entry, proj.board, "working", board.MoveOptions{Owner: "claude"}); err != nil {
		t.Fatal(err)
	}
	snap, err = board.ReadSnapshot(proj.board, migrated.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := board.MoveEntry(snap.Entry, proj.board, "review"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ReconcileIndexForSeed(pA.ID()); err != nil {
		t.Fatal(err)
	}
	shownMigrated, err := pB.Show(ctx, migrated.TaskID)
	if err != nil || shownMigrated.State != "review" || shownMigrated.Claim != nil {
		t.Fatalf("migrated review card: %+v %v", shownMigrated, err)
	}
	migratedGrant, err := pB.Reclaim(ctx, "", migrated.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-migrated", Owner: "codex",
		Decision: "user: reclaim migrated", ExpectedRevision: shownMigrated.Revision, ExpectedGeneration: 0,
	})
	if err != nil {
		t.Fatalf("reclaim migrated review card: %v", err)
	}
	if migratedGrant.Task.State != "working" || migratedGrant.Claim.Generation != 1 {
		t.Fatalf("unexpected migrated grant: %+v", migratedGrant)
	}

	// 5. A review card whose previous claim status is released can also be reclaimed.
	releasedCard := f.todo(pA, "released-review", "")
	grantRel, err := pA.Claim(ctx, "", releasedCard.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-rel1", Owner: "claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	proofRel := client.Claim{Token: grantRel.Token, Generation: grantRel.Claim.Generation}
	revRel, err := pA.Move(ctx, "", releasedCard.TaskID, api.Move{State: "review"}, &proofRel)
	if err != nil {
		t.Fatal(err)
	}
	storedRel, found, err := proj.readClaim(releasedCard.TaskID)
	if err != nil || !found {
		t.Fatalf("readClaim released fixture: found=%t err=%v", found, err)
	}
	storedRel.Status = api.ClaimReleased
	storedRel.ExpiresAt = f.atTime()
	if err := proj.writeClaim(storedRel); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ReconcileIndexForSeed(pA.ID()); err != nil {
		t.Fatal(err)
	}
	reclaimedRel, err := pB.Reclaim(ctx, "", releasedCard.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-rel2", Owner: "codex",
		Decision: "user: reclaim released", ExpectedRevision: revRel.Revision, ExpectedGeneration: grantRel.Claim.Generation,
	})
	if err != nil {
		t.Fatalf("reclaim released review card: %v", err)
	}
	if reclaimedRel.Task.State != "working" || reclaimedRel.Claim.Generation != 2 || reclaimedRel.Claim.Status != api.ClaimActive {
		t.Fatalf("unexpected released reclaim grant: %+v", reclaimedRel)
	}
}

func TestReclaimGroupMemberDispatchAndReconcile(t *testing.T) {
	for _, endMode := range []string{"fail", "cancel", "settle"} {
		t.Run(endMode, func(t *testing.T) {
			f := newReclaimTestServer(t)
			ctx := t.Context()
			_, coord := f.client("coordinator")
			_, pA := f.client("host-a")
			_, pB := f.client("host-b")

			const groupID = "20261206-reclaim-group"
			card := f.todo(pA, "member-"+endMode, groupID)
			groupGrant, err := coord.ClaimGroup(ctx, "", groupID, api.GroupClaim{
				BranchMode: "main-develop", ExecutionID: "coord-exec",
				Request: board.CoordinatorClaim{
					GroupID: groupID, Owner: "codex", Token: "coord-session",
					Basis: "group reclaim test", Members: []string{card.TaskID},
				},
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			groupProof := client.Claim{Token: groupGrant.Token, Generation: groupGrant.Claim.Generation}

			grant1, err := pA.Claim(ctx, "", card.TaskID, api.ClaimRequest{
				BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-g1", Owner: "claude",
				Start: &api.StartInput{Session: "claude g1", Window: "tmux:$2:@1:%1"},
			})
			if err != nil {
				t.Fatal(err)
			}
			proof1 := client.Claim{Token: grant1.Token, Generation: grant1.Claim.Generation}
			if _, err := pA.Execution(ctx, "", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, proof1); err != nil {
				t.Fatal(err)
			}
			if _, err := pA.Move(ctx, "", card.TaskID, api.Move{State: "review"}, &proof1); err != nil {
				t.Fatal(err)
			}
			// Reconcile initial review cycle.
			reviewedCard, err := pA.Show(ctx, card.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			cp, err := coord.CoordinatorAction(ctx, "", groupID, "reconcile", api.GroupReconcile{
				Request: board.CoordinatorReconcile{
					GroupID: groupID, ExpectedRevision: groupGrant.Checkpoint.Revision,
					Authority: groupGrant.Checkpoint.Authority,
					Members:   map[string]board.CoordinatorObservation{card.TaskID: {Revision: reviewedCard.Revision}},
				},
			}, groupProof)
			if err != nil {
				t.Fatal(err)
			}

			// Prepare a sync dispatch on the review card so DISPATCH_ID is bound.
			dispID := "20261206-disp-" + endMode
			disp, err := pA.DispatchAction(ctx, "", card.TaskID, "prepare", api.DispatchCommand{
				CardRevision: reviewedCard.Revision,
				Input: &board.DispatchInput{
					ID: dispID, TaskID: card.TaskID, Kind: "sync",
					Base:      "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
					Message:   "sync round",
					CreatedAt: time.Now().UTC(),
					ConfirmBy: time.Now().Add(10 * time.Minute).UTC(),
				},
			}, proof1)
			if err != nil {
				t.Fatal(err)
			}
			if endMode == "settle" {
				// Accept and complete the dispatch into review so the card has a completed, unsettled binding.
				if _, err := pA.Move(ctx, "", card.TaskID, api.Move{
					State: "working", Authorization: disp.Authorization,
				}, &proof1); err != nil {
					t.Fatal(err)
				}
				if _, err := pA.Move(ctx, "", card.TaskID, api.Move{
					State: "review", Authorization: disp.Authorization,
					DeliveryCommit: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
				}, &proof1); err != nil {
					t.Fatal(err)
				}
			}

			// Let lease lapse while binding is still present; reclaim MUST be refused.
			f.advance(95 * time.Second)
			boundCard, err := pB.Show(ctx, card.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := pB.Reclaim(ctx, "", card.TaskID, api.ClaimRequest{
				BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-g2", Owner: "codex",
				Decision: "user: reclaim while bound", ExpectedRevision: boundCard.Revision, ExpectedGeneration: grant1.Claim.Generation,
			}); err == nil {
				t.Fatalf("%s: reclaim succeeded while DISPATCH_ID was still bound", endMode)
			}

			// Unbind the dispatch via fail/cancel or settle (using host-a's proof after renewing).
			if _, err := pA.Renew(ctx, card.TaskID, proof1); err != nil {
				t.Fatal(err)
			}
			latestDisp, err := pA.Dispatch(ctx, card.TaskID, dispID)
			if err != nil {
				t.Fatal(err)
			}
			switch endMode {
			case "fail":
				if _, err := pA.DispatchAction(ctx, "", card.TaskID, "end", api.DispatchCommand{
					DispatchID: dispID, State: board.DispatchFailed, Revision: latestDisp.Revision,
					Reason: "failed before reclaim", Decision: "user: fail dispatch",
				}, proof1); err != nil {
					t.Fatal(err)
				}
			case "cancel":
				if _, err := pA.DispatchAction(ctx, "", card.TaskID, "end", api.DispatchCommand{
					DispatchID: dispID, State: board.DispatchCancelled, Revision: latestDisp.Revision,
					Reason: "cancelled before reclaim", Decision: "user: cancel dispatch",
				}, proof1); err != nil {
					t.Fatal(err)
				}
			default:
				if _, err := pA.DispatchAction(ctx, "", card.TaskID, "settle", api.DispatchCommand{
					DispatchID: dispID, Revision: latestDisp.Revision,
				}, proof1); err != nil {
					t.Fatal(err)
				}
			}

			// Now let lease lapse again and reclaim into working.
			f.advance(95 * time.Second)
			unboundCard, err := pB.Show(ctx, card.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			grant2, err := pB.Reclaim(ctx, "", card.TaskID, api.ClaimRequest{
				BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-g2", Owner: "codex",
				Decision: "user: reclaim after unbind", ExpectedRevision: unboundCard.Revision, ExpectedGeneration: grant1.Claim.Generation,
			})
			if err != nil {
				t.Fatalf("%s: reclaim after unbind: %v", endMode, err)
			}
			if grant2.Task.State != "working" || board.MetadataFrom(grant2.Task.Text, board.FieldSession) != "" || board.MetadataFrom(grant2.Task.Text, board.FieldWindow) != "" {
				t.Fatalf("%s: unexpected reclaimed card:\n%s", endMode, grant2.Task.Text)
			}

			// Renew group lease and reconcile: coordinator must accept the reclaim handoff without blocking.
			if _, err := coord.RenewGroup(ctx, groupID, groupProof); err != nil {
				t.Fatal(err)
			}
			cp2, err := coord.CoordinatorAction(ctx, "", groupID, "reconcile", api.GroupReconcile{
				Request: board.CoordinatorReconcile{
					GroupID: groupID, ExpectedRevision: cp.Revision,
					Authority: cp.Authority,
					Members:   map[string]board.CoordinatorObservation{card.TaskID: {Revision: grant2.Task.Revision}},
				},
			}, groupProof)
			if err != nil {
				t.Fatalf("%s: coordinator reconcile after reclaim: %v", endMode, err)
			}
			member := cp2.Members[card.TaskID]
			if member.Blocked != nil || len(member.Handoffs) == 0 {
				t.Fatalf("%s: coordinator did not consume reclaim handoff: %+v", endMode, member)
			}
		})
	}
}

func (f *reclaimTestServer) atTime() time.Time { return time.Unix(0, f.at.Load()) }

func TestReclaimPendingReceiptRecovery(t *testing.T) {
	t.Run("intervening takeover with same execution ID is never mistaken for committed reclaim", func(t *testing.T) {
		f := newReclaimTestServer(t)
		ctx := t.Context()
		_, pA := f.client("host-a")
		_, pB := f.client("host-b")

		card := f.todo(pA, "pending-takeover", "")
		grant1, err := pA.Claim(ctx, "", card.TaskID, api.ClaimRequest{
			BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-1", Owner: "claude",
		})
		if err != nil {
			t.Fatal(err)
		}
		proof1 := client.Claim{Token: grant1.Token, Generation: grant1.Claim.Generation}
		inReview, err := pA.Move(ctx, "", card.TaskID, api.Move{State: "review"}, &proof1)
		if err != nil {
			t.Fatal(err)
		}
		f.advance(95 * time.Second)

		// Simulate crash after writing the pending reclaim receipt, before redo staging.
		proj, err := f.s.project(pB.ID())
		if err != nil {
			t.Fatal(err)
		}
		const key = "reclaim-pending-takeover-key"
		req := api.ClaimRequest{
			BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-shared", Owner: "codex",
			Decision: "user: reclaim", ExpectedRevision: inReview.Revision, ExpectedGeneration: grant1.Claim.Generation,
		}
		digestReq := req
		digestReq.PolicyRevision, digestReq.BranchMode = 0, ""
		op := "reclaim:" + card.TaskID
		pending := receipt{
			Schema: receiptSchema, Key: key, Operation: op,
			Digest: requestDigest(op, digestReq), Status: receiptPending, CreatedAt: f.atTime().UTC(),
		}
		scope := receiptScope{key: key}
		if err := writeJSON(proj.root, scope.receipt(op).rel(), pending); err != nil {
			t.Fatal(err)
		}

		// A compatible client performs an in-place /takeover with the exact same ExecutionID,
		// advancing generation to ExpectedGeneration+1 while leaving the card in review.
		takeoverGrant, err := pB.Takeover(ctx, client.NewKey(), card.TaskID, api.ClaimRequest{
			BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-shared", Owner: "codex",
			Decision: "user: legacy takeover", ExpectedRevision: inReview.Revision, ExpectedGeneration: grant1.Claim.Generation,
		})
		if err != nil {
			t.Fatalf("intervening takeover: %v", err)
		}
		if takeoverGrant.Task.State != "review" || takeoverGrant.Claim.Generation != 2 {
			t.Fatalf("unexpected takeover result: %+v", takeoverGrant)
		}

		// Retrying the interrupted /reclaim must NOT mistake the takeover claim for its own commit.
		if _, err := pB.Reclaim(ctx, key, card.TaskID, req); !api.IsCode(err, api.CodeRevisionConflict) {
			t.Fatalf("pending reclaim retry after takeover: want revision_conflict, got %v", err)
		}
		shown, err := pB.Show(ctx, card.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if shown.State != "review" || strings.Contains(shown.Text, `"kind":"reclaim"`) {
			t.Fatalf("card mutated on refused pending reclaim retry:\n%s", shown.Text)
		}
	})

	t.Run("uncommitted pending receipt completes cleanly on retry", func(t *testing.T) {
		f := newReclaimTestServer(t)
		ctx := t.Context()
		_, pA := f.client("host-a")
		_, pB := f.client("host-b")

		card := f.todo(pA, "pending-retry", "")
		grant1, err := pA.Claim(ctx, "", card.TaskID, api.ClaimRequest{
			BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-1", Owner: "claude",
		})
		if err != nil {
			t.Fatal(err)
		}
		proof1 := client.Claim{Token: grant1.Token, Generation: grant1.Claim.Generation}
		inReview, err := pA.Move(ctx, "", card.TaskID, api.Move{State: "review"}, &proof1)
		if err != nil {
			t.Fatal(err)
		}
		f.advance(95 * time.Second)

		proj, err := f.s.project(pB.ID())
		if err != nil {
			t.Fatal(err)
		}
		const key = "reclaim-pending-retry-key"
		req := api.ClaimRequest{
			BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "exec-2", Owner: "codex",
			Decision: "user: reclaim retry", ExpectedRevision: inReview.Revision, ExpectedGeneration: grant1.Claim.Generation,
		}
		digestReq := req
		digestReq.PolicyRevision, digestReq.BranchMode = 0, ""
		op := "reclaim:" + card.TaskID
		pending := receipt{
			Schema: receiptSchema, Key: key, Operation: op,
			Digest: requestDigest(op, digestReq), Status: receiptPending, CreatedAt: f.atTime().UTC(),
		}
		scope := receiptScope{key: key}
		if err := writeJSON(proj.root, scope.receipt(op).rel(), pending); err != nil {
			t.Fatal(err)
		}

		grant2, err := pB.Reclaim(ctx, key, card.TaskID, req)
		if err != nil {
			t.Fatalf("pending reclaim retry: %v", err)
		}
		if grant2.Task.State != "working" || grant2.Claim.Generation != 2 || grant2.Token == "" {
			t.Fatalf("unexpected retry grant: %+v", grant2)
		}
		// Replay after completion returns the same grant and valid derived token.
		replayed, err := pB.Reclaim(ctx, key, card.TaskID, req)
		if err != nil {
			t.Fatalf("replay after pending recovery: %v", err)
		}
		if replayed.Claim.Generation != grant2.Claim.Generation || replayed.Token != grant2.Token || replayed.Task.Revision != grant2.Task.Revision {
			t.Fatalf("replay mismatch:\ngot  %+v\nwant %+v", replayed, grant2)
		}
		if _, err := pB.Renew(ctx, card.TaskID, client.Claim{Token: replayed.Token, Generation: replayed.Claim.Generation}); err != nil {
			t.Fatalf("renew with recovered token: %v", err)
		}
	})
}
