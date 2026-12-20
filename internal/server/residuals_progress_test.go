package server_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func boardSnapshotFiles(t *testing.T, dir, sub string) []string {
	t.Helper()
	dbs, err := filepath.Glob(filepath.Join(dir, "projects", "*", board.ProjectStoreFilename))
	testassert.NoErr(t, err)

	var out []string
	for _, db := range dbs {
		st, err := board.OpenStore(db)
		testassert.NoErr(t, err)

		_ = st.Read(t.Context(), func(r *board.ReadTx) error {
			paths, err := r.ListGroupDocuments(sub, "")
			if err != nil {
				return err
			}
			for _, p := range paths {
				data, ok, err := r.ReadGroupDocument(sub, p)
				if err == nil && ok {
					out = append(out, db+"/"+p+"\n"+string(data))
				}
			}
			return nil
		})
		_ = st.Close()
	}
	slices.Sort(out)
	return out
}

func assertRefusedReceipt(t *testing.T, dir, key, wantOp, wantBoardCode string) {
	t.Helper()
	dbs, err := filepath.Glob(filepath.Join(dir, "projects", "*", board.ProjectStoreFilename))
	testassert.NoErr(t, err)

	var found int
	for _, db := range dbs {
		st, err := board.OpenStore(db)
		testassert.NoErr(t, err)

		err = st.Read(t.Context(), func(rd *board.ReadTx) error {
			recs, err := rd.ListReceipts()
			if err != nil {
				return err
			}
			for _, rec := range recs {
				var r struct {
					Key       string          `json:"key"`
					Operation string          `json:"operation"`
					Status    string          `json:"status"`
					HTTP      int             `json:"http"`
					Body      json.RawMessage `json:"body"`
				}
				if err := json.Unmarshal(rec.Payload, &r); err != nil {
					continue
				}
				if r.Key != key {
					continue
				}
				found++
				testassert.False(t, r.Operation != wantOp || r.Status != "done" || r.HTTP != http.StatusUnprocessableEntity, "refused receipt %s for key %s = {op:%q status:%q http:%d}, want {op:%q status:\"done\" http:%d}: %s", rec.ReceiptKey, key, r.Operation, r.Status, r.HTTP, wantOp, http.StatusUnprocessableEntity, string(rec.Payload))

				var bodyErr api.Error
				if err := json.Unmarshal(r.Body, &bodyErr); err != nil {
					t.Fatalf("decode refused receipt body %s: %v", string(r.Body), err)
				}
				testassert.False(t, bodyErr.Code != api.CodeBoardRejected || bodyErr.BoardCode != wantBoardCode, "refused receipt body = {code:%q board_code:%q}, want {%q %q}", bodyErr.Code, bodyErr.BoardCode, api.CodeBoardRejected, wantBoardCode)
			}
			return nil
		})
		_ = st.Close()
		testassert.NoErr(t, err)
	}
	testassert.Eq(t, found, 1, "expected exactly 1 persisted refusal receipt for key %s under %v, found %d", key, dbs, found)
}

func TestResidualWorkflowProgressDonePendingProposalAndCancel(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newFixture(t)
	p := f.project("host-a")
	task := todoTask(t, p, "pending")
	grant, err := claim(t, p, task.TaskID, "host-a")
	testassert.NoErr(t, err)
	own := claimOfGrant(grant)
	rec1, err := p.RecordResiduals(ctx, "", task.TaskID, residualRecord("device check deferred"), &own)
	testassert.False(t, err != nil || len(rec1.Items) != 1, "member 1 record = %+v, %v", rec1, err)

	item1 := rec1.Items[0].ItemID
	propRes, err := p.TriageResiduals(ctx, "", api.ResidualAuthorAgent, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: item1, State: "batched", Ref: "device-run"}}, RecordedBy: "triage-agent"})
	testassert.False(t, err != nil || len(propRes.Records) != 1 || propRes.Records[0].AuthorKind != api.ResidualAuthorAgent, "agent proposal = %+v, %v", propRes, err)

	closeNoDeliveryPlan(t, p, grant, "")
	_, err = p.Move(ctx, "", task.TaskID, api.Move{State: "done", Result: "completed"}, &own)
	testassert.NoErr(t, err)
	extra := todoTask(t, p, "cancel-peer")
	cancelled, err := p.Move(ctx, "", extra.TaskID, api.Move{State: "archived", Result: "cancelled", Reason: "cancel peer", Decision: "fixture"}, nil)
	testassert.NoErr(t, err)
	testassert.False(t, cancelled.State != "archived" || !strings.Contains(cancelled.Text, "- RESULT: cancelled") || !strings.Contains(cancelled.Text, "## LIFECYCLE_DECISION") || !strings.Contains(cancelled.Text, `"decision_reference":"fixture"`), "cancelled card missing archived/result/decision: state=%s text=%s", cancelled.State, cancelled.Text)

	_, err = p.TaskIntegration(ctx, extra.TaskID)
	expectCode(t, err, api.CodeNotFound)

	detail, err := p.Residual(ctx, item1)
	testassert.False(t, err != nil || detail.Item.Superseded || detail.Item.TaskState != "done" || detail.Item.EffectiveState != board.ResidualStateOpen || detail.Item.Proposal == nil || detail.Item.Decision != nil, "pending proposal after card done = %+v, %v", detail, err)

	acc, err := p.AcceptResidualProposals(ctx, "", api.ResidualAuthorHuman, api.ResidualAcceptRequest{RecordedBy: "human-user"})
	testassert.False(t, err != nil || len(acc.Records) != 1 || acc.Records[0].State != "batched", "post-done human accept = %+v, %v", acc, err)

	afterDetail, err := p.Residual(ctx, item1)
	testassert.False(t, err != nil || afterDetail.Item.EffectiveState != "batched" || afterDetail.Item.Proposal != nil || afterDetail.Item.Decision == nil, "detail after post-done accept = %+v, %v", afterDetail, err)
}

func TestResidualCrossCardStaleRefAndTargetDeletionHTTP(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()

	cardA, proofA := residualCard(t, p, "stale-http-a", "host-a")
	cardB, proofB := residualCard(t, p, "stale-http-b", "host-a")
	cardC := todoTask(t, p, "stale-http-c")
	testassert.NoErr(t, testassert.ErrOf(p.RecordResiduals(ctx, "", cardA, residualRecord("a1", "a2"), proofA)))
	testassert.NoErr(t, testassert.ErrOf(p.RecordResiduals(ctx, "", cardB, residualRecord("b1"), proofB)))
	testassert.NoErr(t, testassert.ErrOf(p.TriageResiduals(ctx, "", api.ResidualAuthorAgent, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: cardA + ".001", State: "duplicate", Ref: cardB + ".001"}, {ItemID: cardA + ".002", State: "batched", Ref: "device-run"}}, RecordedBy: "triage-agent"})))
	testassert.NoErr(t, testassert.ErrOf(p.RecordResiduals(ctx, "", cardB, api.ResidualRecord{None: true, RecordedBy: "agent"}, proofB)))

	ledgerBefore := boardSnapshotFiles(t, f.dir, board.ResidualControlGroup)
	failKey := client.NewKey()
	_, err := p.AcceptResidualProposals(ctx, failKey, api.ResidualAuthorHuman, api.ResidualAcceptRequest{RecordedBy: "human-user"})
	expectCode(t, err, api.CodeBoardRejected)
	testassert.True(t, slices.Equal(boardSnapshotFiles(t, f.dir, board.ResidualControlGroup), ledgerBefore), "refused cross-card stale accept mutated ledger files")

	assertRefusedReceipt(t, f.dir, failKey, "residual-accept-"+api.ResidualAuthorHuman, "board.residual_ref_invalid")

	_, err = p.AcceptResidualProposals(ctx, failKey, api.ResidualAuthorHuman, api.ResidualAcceptRequest{RecordedBy: "human-user"})
	expectCode(t, err, api.CodeBoardRejected)
	testassert.True(t, slices.Equal(boardSnapshotFiles(t, f.dir, board.ResidualControlGroup), ledgerBefore), "replayed refused cross-card stale accept mutated ledger files")

	listA, err := p.Residuals(ctx, client.ResidualFilter{Task: cardA})
	testassert.False(t, err != nil || len(listA.Items) != 2 || listA.Items[0].Decision != nil || listA.Items[1].Decision != nil, "refused cross-card stale accept wrote partial decisions: %+v, %v", listA, err)
	testassert.NoErr(t, testassert.ErrOf(p.TriageResiduals(ctx, "", api.ResidualAuthorAgent, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: cardA + ".001", State: "covered", Ref: cardC.TaskID}}, RecordedBy: "triage-agent"})))

	f.stop()
	dbs, err := filepath.Glob(filepath.Join(f.dir, "projects", "*", board.ProjectStoreFilename))
	testassert.False(t, err != nil || len(dbs) != 1, "locate project.sqlite: %v, %v", dbs, err)

	rawDB, err := sql.Open("sqlite", dbs[0])
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(rawDB.ExecContext(ctx, `DELETE FROM task_documents WHERE task_id = ?`, cardC.TaskID)))
	testassert.NoErr(t, testassert.ErrOf(rawDB.ExecContext(ctx, `DELETE FROM tasks WHERE task_id = ?`, cardC.TaskID)))

	_ = rawDB.Close()
	f = start(t, f.dir, f.clock)
	p = f.project("host-a")
	ledgerBefore = boardSnapshotFiles(t, f.dir, board.ResidualControlGroup)
	delFailKey := client.NewKey()
	_, err = p.AcceptResidualProposals(ctx, delFailKey, api.ResidualAuthorLeader, api.ResidualAcceptRequest{Decision: "user 2026-12-10: accept proposals", RecordedBy: "leader"})

	expectCode(t, err, api.CodeBoardRejected)
	testassert.True(t, slices.Equal(boardSnapshotFiles(t, f.dir, board.ResidualControlGroup), ledgerBefore), "refused deleted-target accept mutated ledger files")

	assertRefusedReceipt(t, f.dir, delFailKey, "residual-accept-"+api.ResidualAuthorLeader, "board.residual_ref_invalid")

	_, err = p.AcceptResidualProposals(ctx, delFailKey, api.ResidualAuthorLeader, api.ResidualAcceptRequest{Decision: "user 2026-12-10: accept proposals", RecordedBy: "leader"})

	expectCode(t, err, api.CodeBoardRejected)
	testassert.True(t, slices.Equal(boardSnapshotFiles(t, f.dir, board.ResidualControlGroup), ledgerBefore), "replayed refused deleted-target accept mutated ledger files")

	listA, err = p.Residuals(ctx, client.ResidualFilter{Task: cardA})
	testassert.False(t, err != nil || len(listA.Items) != 2 || listA.Items[0].Decision != nil || listA.Items[1].Decision != nil, "refused deleted-target accept wrote partial decisions: %+v, %v", listA, err)
	testassert.NoErr(t, testassert.ErrOf(p.TriageResiduals(ctx, "", api.ResidualAuthorAgent, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: cardA + ".001", State: "no-action", Reason: "cardC removed"}}, RecordedBy: "triage-agent"})))

	okAcc, err := p.AcceptResidualProposals(ctx, client.NewKey(), api.ResidualAuthorLeader, api.ResidualAcceptRequest{Decision: "user 2026-12-10: accept refreshed proposals", RecordedBy: "leader"})
	testassert.False(t, err != nil || len(okAcc.Records) != 2, "recovery accept = %+v, %v", okAcc, err)

	repeat, err := p.AcceptResidualProposals(ctx, client.NewKey(), api.ResidualAuthorHuman, api.ResidualAcceptRequest{RecordedBy: "human-user"})
	testassert.False(t, err != nil || len(repeat.Records) != 0, "repeat accept = %+v, %v", repeat, err)

	_, err = p.AcceptResidualProposals(ctx, client.NewKey(), api.ResidualAuthorAgent, api.ResidualAcceptRequest{RecordedBy: "agent"})
	testassert.Err(t, err, "agent accept-proposed succeeded")
}

func TestResidualActivationDamagedAndAttributionKernelHTTP(t *testing.T) {
	t.Parallel()
	t.Run("damaged activation refuses project open without overwriting", func(t *testing.T) {
		f := newFixture(t)
		p := f.project("host-a")
		projID := p.ID()
		testassert.NoErr(t, testassert.ErrOf(p.Residuals(t.Context(), client.ResidualFilter{})))

		dbPath, err := f.srv.BoardRoot(projID)
		testassert.NoErr(t, err)

		f.stop()
		damaged := `{"schema":1,"activated_at":"not-a-timestamp"}`
		st, err := board.OpenStore(dbPath)
		testassert.NoErr(t, err)
		testassert.NoErr(t, st.Write(t.Context(), func(tx *board.Tx) error {
			return tx.SetMeta("residual_activation", damaged)
		}))

		_ = st.Close()
		reopened := start(t, f.dir, f.clock)
		c, err := client.New(reopened.http.URL, "host-a")
		testassert.NoErr(t, err)

		_, err = c.Register(t.Context(), "demo", "git@example.invalid:demo.git")
		expectCode(t, err, api.CodeNotReady)
		_, err = c.Project(projID).Residuals(t.Context(), client.ResidualFilter{})
		expectCode(t, err, api.CodeNotReady)
		st2, err := board.OpenStore(dbPath)
		testassert.NoErr(t, err)

		var after string
		if err := st2.Read(t.Context(), func(r *board.ReadTx) error {
			after, _, err = r.GetMeta("residual_activation")
			return err
		}); err != nil || after != damaged {
			t.Fatalf("damaged activation was overwritten: %q (%v)", after, err)
		}
		_ = st2.Close()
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
				testassert.NoErr(t, testassert.ErrOf(p.RecordResiduals(t.Context(), "", id, residualRecord("item"), proof)))

				f.stop()
				p = startWithHooks(t, f.dir, f.clock, server.Hooks{
					Attribution: func(context.Context) (string, bool) { return tc.value, tc.found },
				}).project("host-a")
				_, err := p.RecordResiduals(t.Context(), "", id, residualRecord("forged"), proof)
				expectCode(t, err, api.CodeAttributionRequired)
				_, err = p.TriageResiduals(t.Context(), "", api.ResidualAuthorHuman, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: id + ".001", State: "batched", Ref: "run"}}, RecordedBy: "ClientFallback"})

				expectCode(t, err, api.CodeAttributionRequired)
				_, err = p.AcceptResidualProposals(t.Context(), "", api.ResidualAuthorHuman, api.ResidualAcceptRequest{RecordedBy: "ClientFallback"})

				expectCode(t, err, api.CodeAttributionRequired)
			})
		}
	})
}

func TestResidualReviewDeferredHTTPListVsAccept(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()
	id, proof := residualCard(t, p, "deferred-http", "host-a")
	testassert.NoErr(t, testassert.ErrOf(p.RecordResiduals(ctx, "", id, residualRecord("ordinary"), proof)))

	dbPath, err := f.srv.BoardRoot(p.ID())
	testassert.NoErr(t, err)

	st, err := board.OpenStore(dbPath)
	testassert.NoErr(t, err)

	defer st.Close()
	testassert.NoErr(t, st.Write(ctx, func(tx *board.Tx) error {
		raw, found, err := tx.ReadGroupDocument(board.ResidualControlGroup, "cards/"+id+".json")
		if err != nil || !found {
			t.Fatalf("card ledger doc: found=%v err=%v", found, err)
		}
		var cardDoc map[string]any
		if err := json.Unmarshal(raw, &cardDoc); err != nil {
			return err
		}
		itemsSlice := cardDoc["items"].([]any)
		itemsSlice = append(itemsSlice, map[string]any{"item_id": id + ".002", "task_id": id, "source": map[string]any{"kind": board.ResidualSourceReview, "run_id": "r1", "finding_id": "PM-02"}, "category": board.ResidualCategoryReviewDeferred, "text": "deferred finding", "superseded": false, "recorded_at": "2026-12-09T10:00:00Z", "seq": 10})
		cardDoc["items"] = itemsSlice
		cardDoc["next"] = 3
		updated, err := json.MarshalIndent(cardDoc, "", "  ")
		if err != nil {
			return err
		}
		return tx.PutGroupDocument(board.ResidualControlGroup, "cards/"+id+".json", append(updated, '\n'))
	}))
	testassert.NoErr(t, testassert.ErrOf(p.TriageResiduals(ctx, "", api.ResidualAuthorAgent, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: id + ".002", State: "no-action", Reason: "deferred"}}, RecordedBy: "agent"})))

	defList, err := p.Residuals(ctx, client.ResidualFilter{})
	testassert.False(t, err != nil || len(defList.Items) != 1 || defList.Items[0].ItemID != id+".001", "default GET /residuals = %+v, %v", defList, err)

	incList, err := p.Residuals(ctx, client.ResidualFilter{IncludeDeferred: true})
	testassert.False(t, err != nil || len(incList.Items) != 2, "include_deferred GET /residuals = %+v, %v", incList, err)

	acc, err := p.AcceptResidualProposals(ctx, "", api.ResidualAuthorHuman, api.ResidualAcceptRequest{RecordedBy: "human"})
	testassert.False(t, err != nil || len(acc.Records) != 1 || acc.Records[0].ItemID != id+".002" || acc.Records[0].State != "no-action", "POST /residuals/accept/human = %+v, %v", acc, err)
}
