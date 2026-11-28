package server_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server"
)

// residualCard returns a claimed card and the proof of its claim.
func residualCard(t *testing.T, p *client.Project, slug, host string) (string, *client.Claim) {
	t.Helper()
	task := todoTask(t, p, slug)
	grant, err := claim(t, p, task.TaskID, host)
	if err != nil {
		t.Fatal(err)
	}
	return task.TaskID, &client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
}

// recordNoResiduals writes the empty completion record a card started after
// the residual ledger's activation needs before done.
func recordNoResiduals(t *testing.T, p *client.Project, id string, proof client.Claim) {
	t.Helper()
	if _, err := p.RecordResiduals(t.Context(), "", id, api.ResidualRecord{None: true}, &proof); err != nil {
		t.Fatal(err)
	}
}

func residualRecord(texts ...string) api.ResidualRecord {
	r := api.ResidualRecord{RecordedBy: "agent"}
	for _, text := range texts {
		r.Items = append(r.Items, api.ResidualInput{Category: "environment", Text: text})
	}
	return r
}

func TestResidualRecordNeedsTheHolderAndReplaces(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()
	id, proof := residualCard(t, p, "residual-holder", "host-a")
	if _, err := p.RecordResiduals(ctx, "", id, residualRecord("no device"), nil); err == nil {
		t.Fatal("record without the claim accepted")
	}
	if _, err := p.RecordResiduals(ctx, "", id, residualRecord("no device"), &client.Claim{Token: "forged", Generation: proof.Generation}); err == nil {
		t.Fatal("record with a forged claim accepted")
	}
	first, err := p.RecordResiduals(ctx, "", id, residualRecord("no device", "no Windows host"), proof)
	if err != nil || len(first.Items) != 2 {
		t.Fatalf("first record = %+v, %v", first, err)
	}
	second, err := p.RecordResiduals(ctx, "", id, residualRecord("only the iOS device check is left"), proof)
	if err != nil || len(second.Items) != 1 || second.Items[0].ItemID != id+".003" {
		t.Fatalf("second record = %+v, %v", second, err)
	}
	list, err := p.Residuals(ctx, client.ResidualFilter{})
	if err != nil || len(list.Items) != 1 || list.Items[0].TaskTitle != "Demo residual-holder" || list.Items[0].TaskState != "working" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	old, err := p.Residual(ctx, id+".001")
	if err != nil || !old.Item.Superseded {
		t.Fatalf("superseded item = %+v, %v", old, err)
	}
}

func TestResidualTriageRoutesAreIndependentlyAuthorized(t *testing.T) {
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
		if !seen[base+want] {
			t.Fatalf("no separate route for %s: %v", want, seen)
		}
	}
}

func TestResidualTriageUsesHostAttributionAndIdempotencyKeys(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	id, proof := residualCard(t, p, "residual-attribution", "host-a")
	if _, err := p.RecordResiduals(t.Context(), "", id, residualRecord("no device"), proof); err != nil {
		t.Fatal(err)
	}
	f.stop()
	p = startWithHooks(t, f.dir, f.clock, server.Hooks{Attribution: func(context.Context) (string, bool) { return "Host User", true }}).project("host-a")
	ctx := t.Context()
	req := api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: id + ".001", State: "batched", Ref: "device-verification"}}, RecordedBy: "Forged User"}
	key := client.NewKey()
	first, err := p.TriageResiduals(ctx, key, api.ResidualAuthorAgent, req)
	if err != nil || len(first.Records) != 1 || first.Records[0].Author != "Host User" || first.Records[0].AuthorKind != api.ResidualAuthorAgent {
		t.Fatalf("triage = %+v, %v", first, err)
	}
	again, err := p.TriageResiduals(ctx, key, api.ResidualAuthorAgent, req)
	if err != nil || len(again.Records) != 1 || again.Records[0].RecordID != first.Records[0].RecordID {
		t.Fatalf("retry = %+v, %v", again, err)
	}
	detail, err := p.Residual(ctx, id+".001")
	if err != nil || len(detail.Records) != 1 {
		t.Fatalf("retry duplicated a record: %+v, %v", detail, err)
	}
	accepted, err := p.AcceptResidualProposals(ctx, "", api.ResidualAuthorHuman, api.ResidualAcceptRequest{})
	if err != nil || len(accepted.Records) != 1 || accepted.Records[0].Author != "Host User" || accepted.Records[0].State != "batched" {
		t.Fatalf("accept = %+v, %v", accepted, err)
	}
	if _, err := p.AcceptResidualProposals(ctx, "", api.ResidualAuthorLeader, api.ResidualAcceptRequest{}); err == nil {
		t.Fatal("leader accept without a decision reference")
	}
}

func TestResidualDecisionsByHumanAndLeader(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()
	id, proof := residualCard(t, p, "residual-decisions", "host-a")
	if _, err := p.RecordResiduals(ctx, "", id, residualRecord("no device", "no Windows host"), proof); err != nil {
		t.Fatal(err)
	}
	human, err := p.TriageResiduals(ctx, "", api.ResidualAuthorHuman, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: id + ".001", State: "no-action", Reason: "handled later"}}, RecordedBy: "user"})
	if err != nil || len(human.Records) != 1 || human.Records[0].AuthorKind != api.ResidualAuthorHuman {
		t.Fatalf("human decision = %+v, %v", human, err)
	}
	if _, err := p.TriageResiduals(ctx, "", api.ResidualAuthorLeader, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: id + ".002", State: "open"}}, RecordedBy: "leader"}); err == nil {
		t.Fatal("leader decision without a decision reference accepted")
	}
	leader, err := p.TriageResiduals(ctx, "", api.ResidualAuthorLeader, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: id + ".002", State: "batched", Ref: "windows-run"}}, Decision: "user 2026-11-29: leader may triage", RecordedBy: "leader"})
	if err != nil || len(leader.Records) != 1 || leader.Records[0].Decision == "" {
		t.Fatalf("leader decision = %+v, %v", leader, err)
	}
	if _, err := p.TriageResiduals(ctx, "", api.ResidualAuthorAgent, api.ResidualTriageRequest{Records: []api.ResidualTriageInput{{ItemID: id + ".002", State: "covered", Ref: id}}, RecordedBy: "agent"}); err != nil {
		t.Fatal(err)
	}
	accepted, err := p.AcceptResidualProposals(ctx, "", api.ResidualAuthorLeader, api.ResidualAcceptRequest{Task: id, Decision: "user 2026-11-29: accept the triage", RecordedBy: "leader"})
	if err != nil || len(accepted.Records) != 1 || accepted.Records[0].State != "covered" || accepted.Records[0].AuthorKind != api.ResidualAuthorLeader {
		t.Fatalf("leader accept = %+v, %v", accepted, err)
	}
	decided, err := p.Residuals(ctx, client.ResidualFilter{State: "decided"})
	if err != nil || len(decided.Items) != 2 {
		t.Fatalf("decided items = %+v, %v", decided, err)
	}
}

func TestResidualActivationIsWrittenOnceOnOpen(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	if _, err := p.Residuals(t.Context(), client.ResidualFilter{}); err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(filepath.Join(f.dir, "projects", "*", "control", "residual-activation.json"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("activation after registration: %v %v", matches, err)
	}
	// The board of an empty project stays empty, so an import into it is not a merge.
	if inBoard, _ := filepath.Glob(filepath.Join(f.dir, "projects", "*", "board", ".kander", "groups", board.ResidualControlGroup, "*")); len(inBoard) != 0 {
		t.Fatalf("activation wrote into the board: %v", inBoard)
	}
	before, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	f.stop()
	f.clock.at.Add(int64(48 * 3600 * 1e9))
	again := start(t, f.dir, f.clock)
	if _, err := again.project("host-a").Residuals(t.Context(), client.ResidualFilter{}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(matches[0])
	if err != nil || string(after) != string(before) {
		t.Fatalf("activation changed on reopen: %s -> %s (%v)", before, after, err)
	}
}

func TestResidualListRejectsBadFilters(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	for _, filter := range []client.ResidualFilter{{State: "closed"}, {Source: "chat"}, {Categories: []string{"bogus"}}} {
		if _, err := p.Residuals(t.Context(), filter); err == nil {
			t.Fatalf("filter %+v accepted", filter)
		}
	}
	if _, err := p.Residual(t.Context(), "not-an-item"); err == nil || !api.IsCode(err, api.CodeBoardRejected) {
		t.Fatalf("unknown item: %v", err)
	}
}
