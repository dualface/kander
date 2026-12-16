package server_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func residualCard(t *testing.T, p *client.Project, slug, host string) (string, *client.Claim) {
	t.Helper()
	task := todoTask(t, p, slug)
	grant, err := claim(t, p, task.TaskID, host)
	testassert.NoErr(t, err)

	return task.TaskID, &client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
}

func recordNoResiduals(t *testing.T, p *client.Project, id string, proof client.Claim) {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(p.RecordResiduals(t.Context(), "", id, api.ResidualRecord{None: true}, &proof)))
}

func residualRecord(texts ...string) api.ResidualRecord {
	r := api.ResidualRecord{RecordedBy: "agent"}
	for _, text := range texts {
		r.Items = append(r.Items, api.ResidualInput{Category: "environment", Text: text})
	}
	return r
}

func TestResidualRecordNeedsTheHolderAndReplaces(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()
	id, proof := residualCard(t, p, "residual-holder", "host-a")
	testassert.Err(t, testassert.ErrOf(p.RecordResiduals(ctx, "", id, residualRecord("no device"), nil)), "record without the claim accepted")
	testassert.Err(t, testassert.ErrOf(p.RecordResiduals(ctx, "", id, residualRecord("no device"), &client.Claim{Token: "forged", Generation: proof.Generation})), "record with a forged claim accepted")

	first, err := p.RecordResiduals(ctx, "", id, residualRecord("no device", "no Windows host"), proof)
	testassert.False(t, err != nil || len(first.Items) != 2, "first record = %+v, %v", first, err)

	second, err := p.RecordResiduals(ctx, "", id, residualRecord("only the iOS device check is left"), proof)
	testassert.False(t, err != nil || len(second.Items) != 1 || second.Items[0].ItemID != id+".003", "second record = %+v, %v", second, err)

	list, err := p.Residuals(ctx, client.ResidualFilter{})
	testassert.False(t, err != nil || len(list.Items) != 1 || list.Items[0].TaskTitle != "Demo residual-holder" || list.Items[0].TaskState != "working", "list = %+v, %v", list, err)

	old, err := p.Residual(ctx, id+".001")
	testassert.False(t, err != nil || !old.Item.Superseded, "superseded item = %+v, %v", old, err)
}

func TestResidualTriageRoutesAreIndependentlyAuthorized(t *testing.T) {
	t.Parallel()
	requests := make(chan server.Request, 8)
	f := newFixtureWithHooks(t, server.Hooks{Authorize: func(_ context.Context, req server.Request) error {
		if strings.Contains(req.Pattern, "/residuals/") {
			requests <- req
			return errors.New("private denial")
		}
		return nil
	}})
	p := f.project("host-a")
	ctx := t.Context()
	batch := api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: "20261129-x-task.001", State: "open"}}}
	for _, kind := range []string{api.ResidualAuthorAgent, api.ResidualAuthorHuman, api.ResidualAuthorLeader} {
		_, err := p.TriageResiduals(ctx, "", kind, batch)
		expectCode(t, err, api.CodeForbidden)
	}
	for _, kind := range []string{api.ResidualAuthorHuman, api.ResidualAuthorLeader} {
		_, err := p.AcceptResidualProposals(ctx, "", kind, api.ResidualAcceptRequest{})
		expectCode(t, err, api.CodeForbidden)
	}
	const base = "POST /api/v1/projects/{project}/residuals/"
	seen := map[string]bool{}
	for range 5 {
		select {
		case req := <-requests:
			seen[req.Pattern] = true
		default:
			t.Fatal("missing authorization request")
		}
	}
	for _, want := range []string{"triage/agent", "triage/human", "triage/leader", "accept/human", "accept/leader"} {
		testassert.True(t, seen[base+want], "no separate route for %s: %v", want, seen)
	}
}

func TestResidualTriageUsesHostAttributionAndIdempotencyKeys(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	id, proof := residualCard(t, p, "residual-attribution", "host-a")
	testassert.NoErr(t, testassert.ErrOf(p.RecordResiduals(t.Context(), "", id, residualRecord("no device"), proof)))

	f.stop()
	p = startWithHooks(t, f.dir, f.clock, server.Hooks{Attribution: func(context.Context) (string, bool) { return "Host User", true }}).project("host-a")
	ctx := t.Context()
	req := api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: id + ".001", State: "batched", Ref: "device-verification"}}, RecordedBy: "Forged User"}
	key := client.NewKey()
	first, err := p.TriageResiduals(ctx, key, api.ResidualAuthorAgent, req)
	testassert.False(t, err != nil || len(first.Records) != 1 || first.Records[0].Author != "Host User" || first.Records[0].AuthorKind != api.ResidualAuthorAgent, "triage = %+v, %v", first, err)

	again, err := p.TriageResiduals(ctx, key, api.ResidualAuthorAgent, req)
	testassert.False(t, err != nil || len(again.Records) != 1 || again.Records[0].RecordID != first.Records[0].RecordID, "retry = %+v, %v", again, err)

	detail, err := p.Residual(ctx, id+".001")
	testassert.False(t, err != nil || len(detail.Records) != 1, "retry duplicated a record: %+v, %v", detail, err)

	accepted, err := p.AcceptResidualProposals(ctx, "", api.ResidualAuthorHuman, api.ResidualAcceptRequest{})
	testassert.False(t, err != nil || len(accepted.Records) != 1 || accepted.Records[0].Author != "Host User" || accepted.Records[0].State != "batched", "accept = %+v, %v", accepted, err)
	testassert.Err(t, testassert.ErrOf(p.AcceptResidualProposals(ctx, "", api.ResidualAuthorLeader, api.ResidualAcceptRequest{})), "leader accept without a decision reference")
}

func TestResidualDecisionsByHumanAndLeader(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()
	id, proof := residualCard(t, p, "residual-decisions", "host-a")
	testassert.NoErr(t, testassert.ErrOf(p.RecordResiduals(ctx, "", id, residualRecord("no device", "no Windows host"), proof)))

	human, err := p.TriageResiduals(ctx, "", api.ResidualAuthorHuman, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: id + ".001", State: "no-action", Reason: "handled later"}}, RecordedBy: "user"})
	testassert.False(t, err != nil || len(human.Records) != 1 || human.Records[0].AuthorKind != api.ResidualAuthorHuman, "human decision = %+v, %v", human, err)
	testassert.Err(t, testassert.ErrOf(p.TriageResiduals(ctx, "", api.ResidualAuthorLeader, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: id + ".002", State: "open"}}, RecordedBy: "leader"})), "leader decision without a decision reference accepted")

	leader, err := p.TriageResiduals(ctx, "", api.ResidualAuthorLeader, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: id + ".002", State: "batched", Ref: "windows-run"}}, Decision: "user 2026-11-29: leader may triage", RecordedBy: "leader"})
	testassert.False(t, err != nil || len(leader.Records) != 1 || leader.Records[0].Decision == "", "leader decision = %+v, %v", leader, err)
	testassert.NoErr(t, testassert.ErrOf(p.TriageResiduals(ctx, "", api.ResidualAuthorAgent, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: id + ".002", State: "covered", Ref: id}}, RecordedBy: "agent"})))

	accepted, err := p.AcceptResidualProposals(ctx, "", api.ResidualAuthorLeader, api.ResidualAcceptRequest{Task: id, Decision: "user 2026-11-29: accept the triage", RecordedBy: "leader"})
	testassert.False(t, err != nil || len(accepted.Records) != 1 || accepted.Records[0].State != "covered" || accepted.Records[0].AuthorKind != api.ResidualAuthorLeader, "leader accept = %+v, %v", accepted, err)

	decided, err := p.Residuals(ctx, client.ResidualFilter{State: "decided"})
	testassert.False(t, err != nil || len(decided.Items) != 2, "decided items = %+v, %v", decided, err)
}

func TestResidualActivationIsWrittenOnceOnOpen(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	testassert.NoErr(t, testassert.ErrOf(p.Residuals(t.Context(), client.ResidualFilter{})))

	dbPath, err := f.srv.BoardRoot(p.ID())
	testassert.NoErr(t, err)

	readActivation := func() string {
		st, err := board.OpenStore(dbPath)
		testassert.NoErr(t, err)

		defer st.Close()
		var val string
		var found bool
		if err := st.Read(t.Context(), func(r *board.ReadTx) error {
			var e error
			val, found, e = r.GetMeta("residual_activation")
			return e
		}); err != nil || !found || val == "" {
			t.Fatalf("residual_activation meta: found=%v val=%q err=%v", found, val, err)
		}
		return val
	}
	before := readActivation()
	f.stop()
	f.clock.at.Add(int64(48 * 3600 * 1e9))
	again := start(t, f.dir, f.clock)
	testassert.NoErr(t, testassert.ErrOf(again.project("host-a").Residuals(t.Context(), client.ResidualFilter{})))

	if after := readActivation(); after != before {
		t.Fatalf("activation changed on reopen: %s -> %s", before, after)
	}
}

func TestResidualListRejectsBadFilters(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	for _, filter := range []client.ResidualFilter{{State: "closed"}, {Source: "chat"}, {Categories: []string{"bogus"}}} {
		testassert.Err(t, testassert.ErrOf(p.Residuals(t.Context(), filter)), "filter %+v accepted", filter)
	}
	if _, err := p.Residual(t.Context(), "not-an-item"); err == nil || !api.IsCode(err, api.CodeBoardRejected) {
		t.Fatalf("unknown item: %v", err)
	}
}
