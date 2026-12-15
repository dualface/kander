package server

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

type liveFixture struct {
	*gcFixture
	p          *client.Project
	proj       *project
	task       string
	taskGrant  api.ClaimGrant
	taskProof  client.Claim
	group      string
	members    []string
	groupGrant api.GroupGrant
	groupProof client.Claim
}

func newLiveFixture(t *testing.T) *liveFixture {
	t.Helper()
	f := &liveFixture{gcFixture: newGCFixture(t), group: "20261101-live-group"}
	f.p = f.project("demo")
	info, _ := f.s.projectByName("demo")
	f.proj, _ = f.s.project(info.ID)
	ctx := t.Context()
	f.task = gcTodoTask(t, f.p, "alpha", "").TaskID
	var err error
	if f.taskGrant, err = f.p.Claim(ctx, "", f.task, api.ClaimRequest{BranchMode: "main-develop", ClientID: "gc-host", ExecutionID: "exec-a", Owner: "claude"}); err != nil {
		t.Fatal(err)
	}
	f.taskProof = client.Claim{Token: f.taskGrant.Token, Generation: f.taskGrant.Claim.Generation}
	for _, slug := range []string{"one", "two"} {
		f.members = append(f.members, gcTodoTask(t, f.p, slug, f.group).TaskID)
	}
	claim := api.GroupClaim{BranchMode: "main-develop", ExecutionID: "coordinator-a", Request: board.CoordinatorClaim{GroupID: f.group, Owner: "codex", Token: "public-session", Basis: "confirmed group fixture", Members: f.members}}
	if f.groupGrant, err = f.p.ClaimGroup(ctx, "", f.group, claim, nil); err != nil {
		t.Fatal(err)
	}
	f.groupProof = client.Claim{Token: f.groupGrant.Token, Generation: f.groupGrant.Claim.Generation}
	return f
}

func (f *liveFixture) livenessReceipts(t *testing.T, operation string) []string {
	t.Helper()
	var names []string
	if err := f.proj.readTx(t.Context(), func(rd *board.ReadTx) error {
		rows, err := rd.ListReceipts()
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.Operation == operation {
				names = append(names, strings.TrimPrefix(row.ReceiptKey, "receipts/"))
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return names
}

func (f *liveFixture) claim(t *testing.T) claimRecord {
	t.Helper()
	r, found, err := f.proj.readClaim(f.task)
	if err != nil || !found {
		t.Fatalf("claim of %s: %v", f.task, err)
	}
	return r
}

func (f *liveFixture) groupClaim(t *testing.T) claimRecord {
	t.Helper()
	r, found, err := f.proj.readGroupClaim(f.group)
	if err != nil || !found {
		t.Fatalf("group claim of %s: %v", f.group, err)
	}
	return r
}

func sameLease(a, b claimRecord) bool {
	a.Observation, b.Observation = nil, nil
	return reflect.DeepEqual(a, b)
}

func alive(reason string) api.AgentObservation {
	return api.AgentObservation{Status: "alive", Reason: reason}
}

func TestLivenessObservationsKeepOneReceiptPerExecution(t *testing.T) {
	f := newLiveFixture(t)
	ctx := t.Context()
	for i := range 100 {
		round := strconv.Itoa(i)
		if _, err := f.p.ObserveAgent(ctx, "observe-"+round, f.task, alive("round "+round), f.taskProof); err != nil {
			t.Fatal(err)
		}
		if _, err := f.p.ObserveGroup(ctx, "group-observe-"+round, f.group, alive("round "+round), f.groupProof); err != nil {
			t.Fatal(err)
		}
	}
	for _, operation := range []string{"observation:" + f.task, "group-observation:" + f.group} {
		names := f.livenessReceipts(t, operation)
		if len(names) != 1 || !strings.HasPrefix(names[0], liveReceiptDir+"/") {
			t.Fatalf("%s: 100 observations of one execution left %v, want one slot", operation, names)
		}
	}

	f.clock.advance(91 * time.Second)
	successor, err := f.p.Takeover(ctx, "", f.task, api.ClaimRequest{BranchMode: "main-develop", ClientID: "gc-host", ExecutionID: "exec-b", Owner: "codex", Decision: "explicit takeover", ExpectedGeneration: f.taskGrant.Claim.Generation})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.ObserveAgent(ctx, "successor-observe", f.task, alive("successor"), client.Claim{Token: successor.Token, Generation: successor.Claim.Generation}); err != nil {
		t.Fatal(err)
	}
	if names := f.livenessReceipts(t, "observation:"+f.task); len(names) != 2 {
		t.Fatalf("two executions must keep one slot each: %v", names)
	}

	if names := f.livenessReceipts(t, "takeover:"+f.task); len(names) != 1 || strings.Contains(names[0], "/") {
		t.Fatalf("a takeover receipt must stay where it was: %v", names)
	}
}

func TestLivenessReplayOfTheLatestKeyReturnsTheFirstResponse(t *testing.T) {
	f := newLiveFixture(t)
	ctx := t.Context()
	first, err := f.p.ObserveAgent(ctx, "latest", f.task, alive("latest"), f.taskProof)
	if err != nil {
		t.Fatal(err)
	}
	firstGroup, err := f.p.ObserveGroup(ctx, "group-latest", f.group, alive("latest"), f.groupProof)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.advance(time.Second)
	var beforeDigest string
	if err := f.proj.readTx(ctx, func(rd *board.ReadTx) error {
		var e error
		beforeDigest, e = rd.SnapshotDigest()
		return e
	}); err != nil {
		t.Fatal(err)
	}
	again, err := f.p.ObserveAgent(ctx, "latest", f.task, alive("latest"), f.taskProof)
	if err != nil || !reflect.DeepEqual(first, again) {
		t.Fatalf("replay = %+v %v, want the first response %+v", again, err, first)
	}
	againGroup, err := f.p.ObserveGroup(ctx, "group-latest", f.group, alive("latest"), f.groupProof)
	if err != nil || !reflect.DeepEqual(firstGroup, againGroup) {
		t.Fatalf("group replay = %+v %v, want the first response %+v", againGroup, err, firstGroup)
	}
	if err := f.proj.readTx(ctx, func(rd *board.ReadTx) error {
		afterDigest, e := rd.SnapshotDigest()
		if e != nil {
			return e
		}
		if afterDigest != beforeDigest {
			t.Fatal("a replay of the latest key must not change the board")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := f.p.ObserveAgent(ctx, "latest", f.task, alive("changed"), f.taskProof); !api.IsCode(err, api.CodeIdempotencyMismatch) {
		t.Fatalf("a reused key with another body: %v", err)
	}
}

func TestLivenessReplayOfAnOlderKeyNeverMovesTheClaimBack(t *testing.T) {
	f := newLiveFixture(t)
	ctx := t.Context()
	for _, key := range []string{"old", "new"} {
		if _, err := f.p.ObserveAgent(ctx, key, f.task, alive(key), f.taskProof); err != nil {
			t.Fatal(err)
		}
	}
	f.clock.advance(30 * time.Second)
	if _, err := f.p.Renew(ctx, f.task, f.taskProof); err != nil {
		t.Fatal(err)
	}
	renewed := f.claim(t)
	_, err := f.p.ObserveAgent(ctx, "old", f.task, alive("old"), f.taskProof)
	notServerError(t, "older key", err)
	replayed := f.claim(t)
	if !sameLease(renewed, replayed) {
		t.Fatalf("an older key moved the claim: %+v, want %+v", replayed, renewed)
	}
	if replayed.Observation == nil || replayed.Observation.Reason != "old" {
		t.Fatalf("the older key runs as a new observation: %+v", replayed.Observation)
	}
	if _, err := f.p.ObserveAgent(ctx, "next", f.task, alive("next"), f.taskProof); err != nil {
		t.Fatal(err)
	}
	if next := f.claim(t); next.Observation == nil || next.Observation.Reason != "next" || !sameLease(renewed, next) {
		t.Fatalf("the next observation must restore the latest values: %+v", next)
	}

	f.clock.advance(91 * time.Second)
	if _, err := f.p.Takeover(ctx, "", f.task, api.ClaimRequest{BranchMode: "main-develop", ClientID: "gc-host", ExecutionID: "exec-b", Owner: "codex", Decision: "explicit takeover", ExpectedGeneration: f.taskGrant.Claim.Generation}); err != nil {
		t.Fatal(err)
	}
	successor := f.claim(t)
	_, err = f.p.ObserveAgent(ctx, "old", f.task, alive("old"), f.taskProof)
	notServerError(t, "older key after a takeover", err)
	if err == nil {
		t.Fatal("the earlier execution's observation must be refused after a takeover")
	}
	if after := f.claim(t); !reflect.DeepEqual(successor, after) || after.Generation != f.taskGrant.Claim.Generation+1 || after.ExecutionID != "exec-b" {
		t.Fatalf("a refused older key changed the successor's claim: %+v, want %+v", after, successor)
	}
}

func TestGroupLivenessReplayOfAnOlderKeyNeverMovesTheLeaseBack(t *testing.T) {
	f := newLiveFixture(t)
	ctx := t.Context()
	for _, key := range []string{"old", "new"} {
		if _, err := f.p.ObserveGroup(ctx, "group-"+key, f.group, alive(key), f.groupProof); err != nil {
			t.Fatal(err)
		}
	}
	f.clock.advance(30 * time.Second)
	if _, err := f.p.RenewGroup(ctx, f.group, f.groupProof); err != nil {
		t.Fatal(err)
	}
	renewed := f.groupClaim(t)
	_, err := f.p.ObserveGroup(ctx, "group-old", f.group, alive("old"), f.groupProof)
	notServerError(t, "older group key", err)
	if replayed := f.groupClaim(t); !sameLease(renewed, replayed) {
		t.Fatalf("an older key moved the group lease: %+v, want %+v", replayed, renewed)
	}
	if _, err := f.p.ObserveGroup(ctx, "group-next", f.group, alive("next"), f.groupProof); err != nil {
		t.Fatal(err)
	}
	if next := f.groupClaim(t); next.Observation == nil || next.Observation.Reason != "next" || !sameLease(renewed, next) {
		t.Fatalf("the next observation must restore the latest values: %+v", next)
	}

	f.clock.advance(91 * time.Second)
	c := f.groupGrant.Checkpoint
	claim := api.GroupClaim{BranchMode: "main-develop", ExecutionID: "coordinator-b", ExpectedGeneration: f.groupGrant.Claim.Generation, Decision: "explicit coordinator handoff after lease loss", Request: board.CoordinatorClaim{GroupID: f.group, ExpectedRevision: c.Revision, ExpectedEpoch: c.Authority.Epoch, Owner: "codex", Token: "successor-session", Basis: "confirmed group fixture", Members: f.members}}
	if _, err := f.p.ClaimGroup(ctx, "group-takeover", f.group, claim, nil); err != nil {
		t.Fatal(err)
	}
	successor := f.groupClaim(t)
	_, err = f.p.ObserveGroup(ctx, "group-old", f.group, alive("old"), f.groupProof)
	notServerError(t, "older group key after a takeover", err)
	if !api.IsCode(err, api.CodeTakenOver) {
		t.Fatalf("the earlier coordinator's observation after a takeover: %v", err)
	}
	if after := f.groupClaim(t); !reflect.DeepEqual(successor, after) || after.ExecutionID != "coordinator-b" {
		t.Fatalf("a refused older key changed the successor's lease: %+v, want %+v", after, successor)
	}
}

func TestServerGCExpiresLivenessSlots(t *testing.T) {
	f := newLiveFixture(t)
	stubCompaction(t, noCompaction)
	ctx := t.Context()
	if _, err := f.p.ObserveAgent(ctx, "observe", f.task, alive("x"), f.taskProof); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.ObserveGroup(ctx, "group-observe", f.group, alive("x"), f.groupProof); err != nil {
		t.Fatal(err)
	}
	slots := append(f.livenessReceipts(t, "observation:"+f.task), f.livenessReceipts(t, "group-observation:"+f.group)...)
	if len(slots) != 2 {
		t.Fatalf("slots = %v", slots)
	}
	request := api.ServerGCRequest{Project: "demo", OlderThan: "168h", LogKeep: 1 << 20}

	f.clock.advance(23 * time.Hour)
	report, err := f.gc(request)
	if err != nil || report.Projects[0].Receipts.Files != 0 || report.Incomplete() || len(report.Projects[0].Errors) != 0 {
		t.Fatalf("23h: %+v %v", report.Projects[0], err)
	}

	f.clock.advance(2 * time.Hour)
	report, err = f.gc(request)
	if err != nil || report.Projects[0].Receipts.Files != 2 || report.Incomplete() {
		t.Fatalf("25h gc must expire both liveness slots: %+v %v", report.Projects[0], err)
	}
	if left := append(f.livenessReceipts(t, "observation:"+f.task), f.livenessReceipts(t, "group-observation:"+f.group)...); len(left) != 0 {
		t.Fatalf("slots left: %v", left)
	}
	_, err = f.p.ObserveAgent(ctx, "observe", f.task, alive("x"), f.taskProof)
	notServerError(t, "replay after the slot expired", err)
}

func (f *liveFixture) legacyReceipt(t *testing.T, operation, key string) {
	t.Helper()
	names := f.livenessReceipts(t, operation)
	if len(names) != 1 || !strings.HasPrefix(names[0], liveReceiptDir+"/") {
		t.Fatalf("%s: slots %v", operation, names)
	}
	slotKey := "receipts/" + names[0]
	if err := f.proj.writeTx(t.Context(), func(tx *board.Tx) error {
		sr, found, err := tx.GetReceipt(slotKey)
		if err != nil || !found {
			t.Fatalf("read slot %s: found=%t err=%v", slotKey, found, err)
		}
		if _, err := tx.DeleteReceipt(slotKey); err != nil {
			return err
		}
		sr.ReceiptKey = legacyReceipt(key).key()
		sr.IsLive = false
		return tx.PutReceipt(sr)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLivenessReplaysTheReceiptOfAServerBeforeTheSlots(t *testing.T) {
	f := newLiveFixture(t)
	ctx := t.Context()
	first, err := f.p.ObserveAgent(ctx, "legacy", f.task, alive("legacy"), f.taskProof)
	if err != nil {
		t.Fatal(err)
	}
	f.legacyReceipt(t, "observation:"+f.task, "legacy")
	stopped := api.AgentObservation{Status: "stopped", Reason: "coordinator ended"}
	firstGroup, err := f.p.ObserveGroup(ctx, "group-legacy", f.group, stopped, f.groupProof)
	if err != nil {
		t.Fatal(err)
	}
	f.legacyReceipt(t, "group-observation:"+f.group, "group-legacy")
	f.clock.advance(time.Second)
	var beforeDigest string
	if err := f.proj.readTx(ctx, func(rd *board.ReadTx) error {
		var e error
		beforeDigest, e = rd.SnapshotDigest()
		return e
	}); err != nil {
		t.Fatal(err)
	}

	again, err := f.p.ObserveAgent(ctx, "legacy", f.task, alive("legacy"), f.taskProof)
	if err != nil || !reflect.DeepEqual(first, again) {
		t.Fatalf("replay of an older server's receipt = %+v %v, want %+v", again, err, first)
	}
	againGroup, err := f.p.ObserveGroup(ctx, "group-legacy", f.group, stopped, f.groupProof)
	if err != nil || !reflect.DeepEqual(firstGroup, againGroup) {
		t.Fatalf("replay of an older server's stopped answer = %+v %v, want %+v", againGroup, err, firstGroup)
	}
	if err := f.proj.readTx(ctx, func(rd *board.ReadTx) error {
		afterDigest, e := rd.SnapshotDigest()
		if e != nil {
			return e
		}
		if afterDigest != beforeDigest {
			t.Fatal("a replay of an older server's receipt must not change the board")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"observation:" + f.task, "group-observation:" + f.group} {
		if names := f.livenessReceipts(t, operation); len(names) != 1 || strings.Contains(names[0], "/") {
			t.Fatalf("%s: the older receipt must stay at the top, alone: %v", operation, names)
		}
	}

	_, err = f.p.ObserveAgent(ctx, "legacy", f.task, alive("changed"), f.taskProof)
	notServerError(t, "an older server's key with another body", err)
}
