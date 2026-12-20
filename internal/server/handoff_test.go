package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

const (
	handoffBaseSHA1 = "1111111111111111111111111111111111111111"
	handoffHeadSHA1 = "2222222222222222222222222222222222222222"
	handoffMidSHA1  = "3333333333333333333333333333333333333333"
	handoffOtherSHA = "4444444444444444444444444444444444444444"
)

func setSpecField(text, field, value string) string {
	re := board.FieldLineRe(field)
	line := board.RenderField(field, value)
	if re.MatchString(text) {
		return re.ReplaceAllString(text, line)
	}
	return strings.Replace(text, "- TASK_GROUP:", "- "+field+": "+value+"\n- TASK_GROUP:", 1)
}

func setSpecPrereqs(text string, ids ...string) string {
	line := "PREREQUISITES: " + strings.Join(ids, ", ")
	return strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\n```text\n"+line+"\n```\n", 1)
}

func makeHandoffTodo(t *testing.T, p *client.Project, slug string, mutate func(string) string) api.Task {
	t.Helper()
	ctx := t.Context()
	task := backlogTask(t, p, slug)
	if mutate != nil {
		text := mutate(task.Text)
		var err error
		task, err = p.PutDocument(ctx, "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
		testassert.NoErr(t, err)
	}
	moved, err := p.Move(ctx, "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	return moved
}

func claimOfGrant(g api.ClaimGrant) client.Claim {
	return client.Claim{Token: g.Token, Generation: g.Claim.Generation}
}

func sendRawProtocolRequest(t *testing.T, method, url, clientID, protocol string, body any) (*http.Response, []byte) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		testassert.NoErr(t, json.NewEncoder(&buf).Encode(body))
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, &buf)
	testassert.NoErr(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(api.HeaderClientID, clientID)
	req.Header.Set(api.HeaderProtocol, protocol)
	req.Header.Set(api.HeaderIdempotencyKey, "op-raw-"+clientID+"-"+method)
	resp, err := http.DefaultClient.Do(req)
	testassert.NoErr(t, err)
	defer resp.Body.Close()
	var out bytes.Buffer
	_, err = out.ReadFrom(resp.Body)
	testassert.NoErr(t, err)
	return resp, out.Bytes()
}

func TestHandoffThreeCardLifecycleAndImmutability(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	origin := f.project("host-origin")
	other := f.project("host-other")

	tail := makeHandoffTodo(t, origin, "hc-tail", func(s string) string {
		return setSpecField(s, board.FieldIntegrationTarget, "v2")
	})
	mid := makeHandoffTodo(t, origin, "hc-mid", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})
	head := makeHandoffTodo(t, origin, "hc-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, mid.TaskID)
	})
	bystander := makeHandoffTodo(t, origin, "hc-bystander", nil)

	hv, err := origin.TaskHandoff(ctx, head.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, hv.Role, board.HandoffRoleHead)
	testassert.DeepEq(t, hv.Members, []string{head.TaskID, mid.TaskID, tail.TaskID})

	mv, err := origin.TaskHandoff(ctx, mid.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, mv.Role, board.HandoffRoleMiddle)

	tv, err := origin.TaskHandoff(ctx, tail.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, tv.Role, board.HandoffRoleTail)

	_, err = claim(t, origin, mid.TaskID, "host-origin")
	expectCode(t, err, api.CodeHandoffInvalid)
	_, err = claim(t, origin, tail.TaskID, "host-origin")
	expectCode(t, err, api.CodeHandoffInvalid)

	headGrant, err := claim(t, origin, head.TaskID, "host-origin")
	testassert.NoErr(t, err)
	headClaim := claimOfGrant(headGrant)

	hv, err = origin.TaskHandoff(ctx, head.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, hv.Freeze != nil && hv.Freeze.HeadTaskID == head.TaskID && hv.Freeze.TailTaskID == tail.TaskID)

	_, err = origin.PutDocument(ctx, "", bystander.TaskID, api.Document{
		Path:             "spec.md",
		Text:             setSpecField(bystander.Text, board.FieldHandoffTo, head.TaskID),
		ExpectedRevision: bystander.Revision,
		ContractDecision: "DEC-BAD-EDGE",
	}, nil)
	expectCode(t, err, api.CodeBoardRejected)

	_, err = origin.PutDocument(ctx, "", mid.TaskID, api.Document{
		Path:             "spec.md",
		Text:             setSpecField(mid.Text, board.FieldIntegrationTarget, "main"),
		ExpectedRevision: mid.Revision,
		ContractDecision: "DEC-BAD-TGT",
	}, nil)
	expectCode(t, err, api.CodeBoardRejected)

	_, err = origin.Move(ctx, "", head.TaskID, api.Move{State: "handed_off"}, &headClaim)
	expectCode(t, err, api.CodeBoardRejected)

	headWithBranch := setSpecField(headGrant.Task.Text, board.FieldTaskBranch, "kander-task/"+origin.ID()+"/"+head.TaskID+"/g1")
	headUpdated, err := origin.PutDocument(ctx, "", head.TaskID, api.Document{Path: "spec.md", Text: headWithBranch, ExpectedRevision: headGrant.Task.Revision}, &headClaim)
	testassert.NoErr(t, err)
	_, err = origin.PublishDelivery(ctx, "", api.DeliveryEvidence{
		TaskID: head.TaskID, ExecutionID: headGrant.Claim.ExecutionID, Generation: headGrant.Claim.Generation,
		Purpose: "delivery", Commit: handoffHeadSHA1, Ref: api.DeliveryRef(origin.ID(), head.TaskID, headGrant.Claim.Generation, handoffHeadSHA1),
		Remote: "git@example.invalid:demo.git", CardRevision: headUpdated.Revision, ObservedAt: f.clock.now(),
	}, headClaim)
	testassert.NoErr(t, err)
	_, err = origin.Move(ctx, "", head.TaskID, api.Move{State: "review", DeliveryCommit: handoffHeadSHA1}, &headClaim)
	expectCode(t, err, api.CodeBoardRejected)

	commitReq := api.HandoffCommitRequest{
		ToTaskID:       mid.TaskID,
		HeadBaseCommit: handoffBaseSHA1,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-chain-1",
		HostClientID:   "host-origin",
	}
	hoRes, err := origin.CommitHandoff(ctx, "", head.TaskID, commitReq, headClaim)
	testassert.NoErr(t, err)
	testassert.Eq(t, hoRes.Task.State, "handed_off")
	testassert.False(t, hoRes.Replayed)
	testassert.Eq(t, hoRes.Record.FromTaskID, head.TaskID)
	testassert.Eq(t, hoRes.Record.ToTaskID, mid.TaskID)
	testassert.Eq(t, hoRes.Record.FromGeneration, headGrant.Claim.Generation)
	testassert.Eq(t, hoRes.Record.WorktreeID, "wt-chain-1")

	_, err = origin.Renew(ctx, head.TaskID, headClaim)
	expectCode(t, err, api.CodeLeaseInvalid)

	replayRes, err := origin.CommitHandoff(ctx, "", head.TaskID, commitReq, headClaim)
	testassert.NoErr(t, err)
	testassert.True(t, replayRes.Replayed)

	conflictReq := commitReq
	conflictReq.HandoffCommit = handoffOtherSHA
	_, err = origin.CommitHandoff(ctx, "", head.TaskID, conflictReq, headClaim)
	expectCode(t, err, api.CodeHandoffConflict)

	_, err = claim(t, origin, mid.TaskID, "host-origin")
	expectCode(t, err, api.CodeStopWriteRequired)

	swReq := api.HandoffStopWriteRequest{
		ToTaskID:       mid.TaskID,
		FromGeneration: headGrant.Claim.Generation,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-chain-1",
		TTL:            api.Duration((30 * time.Second).Milliseconds()),
	}
	_, err = other.ConfirmHandoffStopWrite(ctx, "", head.TaskID, swReq, headClaim)
	expectCode(t, err, api.CodeForbidden)

	_, err = origin.ConfirmHandoffStopWrite(ctx, "", head.TaskID, swReq, client.Claim{Token: strings.Repeat("f", 64), Generation: headGrant.Claim.Generation})
	expectCode(t, err, api.CodeForbidden)

	badSw := swReq
	badSw.WorktreeID = "wt-wrong"
	_, err = origin.ConfirmHandoffStopWrite(ctx, "", head.TaskID, badSw, headClaim)
	expectCode(t, err, api.CodeHandoffConflict)

	swRes, err := origin.ConfirmHandoffStopWrite(ctx, "", head.TaskID, swReq, headClaim)
	testassert.NoErr(t, err)
	testassert.Eq(t, swRes.Confirmation.HostClientID, "host-origin")

	_, err = claim(t, other, mid.TaskID, "host-other")
	expectCode(t, err, api.CodeHeldByOther)

	f.clock.advance(31 * time.Second)
	_, err = claim(t, origin, mid.TaskID, "host-origin")
	expectCode(t, err, api.CodeStopWriteExpired)

	swRes2, err := origin.ConfirmHandoffStopWrite(ctx, "", head.TaskID, swReq, headClaim)
	testassert.NoErr(t, err)

	_, err = origin.Claim(ctx, "", mid.TaskID, api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    "host-origin",
		ExecutionID: "exec-mid-badcheck",
		Owner:       "claude",
		HandoffCheck: &api.HandoffClaimCheck{
			FromTaskID:     head.TaskID,
			FromGeneration: headGrant.Claim.Generation,
			HandoffCommit:  handoffOtherSHA,
			WorktreeID:     "wt-chain-1",
			ConfirmationID: swRes2.Confirmation.ConfirmationID,
		},
	})
	expectCode(t, err, api.CodeHandoffConflict)

	midGrant, err := origin.Claim(ctx, "", mid.TaskID, api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    "host-origin",
		ExecutionID: "exec-mid-1",
		Owner:       "claude",
		HandoffCheck: &api.HandoffClaimCheck{
			FromTaskID:     head.TaskID,
			FromGeneration: headGrant.Claim.Generation,
			HandoffCommit:  handoffHeadSHA1,
			WorktreeID:     "wt-chain-1",
			ConfirmationID: swRes2.Confirmation.ConfirmationID,
		},
	})
	testassert.NoErr(t, err)
	midClaim := claimOfGrant(midGrant)

	hoMid, err := origin.CommitHandoff(ctx, "", mid.TaskID, api.HandoffCommitRequest{
		ToTaskID:       tail.TaskID,
		HeadBaseCommit: handoffBaseSHA1,
		HandoffCommit:  handoffMidSHA1,
		WorktreeID:     "wt-chain-1",
		HostClientID:   "host-origin",
	}, midClaim)
	testassert.NoErr(t, err)
	testassert.Eq(t, hoMid.Task.State, "handed_off")

	_, err = origin.ConfirmHandoffStopWrite(ctx, "", mid.TaskID, api.HandoffStopWriteRequest{
		ToTaskID:       tail.TaskID,
		FromGeneration: midGrant.Claim.Generation,
		HandoffCommit:  handoffMidSHA1,
		WorktreeID:     "wt-chain-1",
	}, midClaim)
	testassert.NoErr(t, err)

	tailGrant, err := origin.Claim(ctx, "", tail.TaskID, api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    "host-origin",
		ExecutionID: "exec-tail-1",
		Owner:       "claude",
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, tailGrant.Task.State, "working")
}

func TestHandoffFullChainPrerequisitesAndExternalTailRule(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	p := f.project("host-a")

	extNoDel := makeHandoffTodo(t, p, "ext-nodel", nil)
	extDelMember, extDelGrant := integrationTask(t, f, p, "host-a", "ext-del")
	extDel := extDelGrant.Task

	tail := makeHandoffTodo(t, p, "pr-tail", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecPrereqs(s, extDel.TaskID)
	})
	head := makeHandoffTodo(t, p, "pr-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		s = setSpecField(s, board.FieldHandoffTo, tail.TaskID)
		return setSpecPrereqs(s, extNoDel.TaskID)
	})

	_, err := claim(t, p, head.TaskID, "host-a")
	expectCode(t, err, api.CodeBoardRejected)

	gNoDel, err := claim(t, p, extNoDel.TaskID, "host-a")
	testassert.NoErr(t, err)
	cNoDel := claimOfGrant(gNoDel)
	completeNoDeliveryTask(t, p, gNoDel.Task, &cNoDel)

	_, err = claim(t, p, head.TaskID, "host-a")
	expectCode(t, err, api.CodeBoardRejected)

	cDel := claimOfGrant(extDelGrant)
	intIn := integrationInput(t, p, extDelMember, extDelGrant.Claim.ExecutionID, "handoff-prereq-del")
	intGrant, err := p.ClaimIntegration(ctx, "", intIn, cDel)
	testassert.NoErr(t, err)
	intProof := client.Claim{Token: intGrant.Token, Generation: intGrant.Integration.Generation}
	obs, err := p.IntegrationObservation(ctx, intGrant.Integration.ID)
	testassert.NoErr(t, err)
	pushing, err := p.IntegrationAction(ctx, "", intGrant.Integration.ID, api.IntegrationCommand{
		Action: "pushing", ExpectedRevision: intGrant.Integration.Revision, ObservedTarget: intIn.ExpectedTarget, ObservationTicket: obs.Ticket,
	}, intProof)
	testassert.NoErr(t, err)
	obs, err = p.IntegrationObservation(ctx, intGrant.Integration.ID)
	testassert.NoErr(t, err)
	_, err = p.IntegrationAction(ctx, "", intGrant.Integration.ID, api.IntegrationCommand{
		Action: "confirm", ExpectedRevision: pushing.Revision, ObservedTarget: intIn.Commit, ObservedAt: f.clock.now(),
		ObservationTicket: obs.Ticket, Edges: []api.IntegrationEdge{{Ancestor: intIn.Commit, Descendant: intIn.Commit}},
	}, intProof)
	testassert.NoErr(t, err)
	_, err = p.RecordResiduals(ctx, "", extDel.TaskID, api.ResidualRecord{None: true}, &cDel)
	testassert.NoErr(t, err)
	_, err = p.Move(ctx, "", extDel.TaskID, api.Move{State: "done", Result: "completed"}, &cDel)
	testassert.NoErr(t, err)

	_, err = claim(t, p, head.TaskID, "host-a")
	expectCode(t, err, api.CodeBoardRejected)

	headLatest, err := p.Show(ctx, head.TaskID)
	testassert.NoErr(t, err)
	_, err = p.Claim(ctx, "", head.TaskID, api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    "host-a",
		ExecutionID: "exec-head-prereq-ok",
		Owner:       "claude",
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TargetBranch: "v2",
			BaseCommit:   handoffBaseSHA1,
			TaskRevision: headLatest.Revision,
			VerifiedIDs:  []string{extDel.TaskID},
		},
	})
	testassert.NoErr(t, err)

	extBad := makeHandoffTodo(t, p, "ext-ref-head", func(s string) string {
		return setSpecPrereqs(s, head.TaskID)
	})
	_, err = claim(t, p, extBad.TaskID, "host-a")
	expectCode(t, err, api.CodeBoardRejected)

	extGood := makeHandoffTodo(t, p, "ext-ref-tail", func(s string) string {
		return setSpecPrereqs(s, tail.TaskID)
	})
	_, err = claim(t, p, extGood.TaskID, "host-a")
	expectCode(t, err, api.CodeBoardRejected)
}

func TestHandoffRebindBlockedAndHandedOffNotTerminal(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	p := f.project("host-a")

	tail := makeHandoffTodo(t, p, "nt-tail", func(s string) string {
		return setSpecField(s, board.FieldIntegrationTarget, "v2")
	})
	head := makeHandoffTodo(t, p, "nt-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})

	_, err := p.CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
		Scope:       board.AuthorizationScopeChain,
		Source:      board.AuthorizationSourceUser,
		DecisionRef: "DEC-NT-AUTH",
		Cards: []board.AuthorizedCardBinding{
			{TaskID: head.TaskID, ContractDigest: board.ContractDigest(head.Text), IntegrationTarget: "v2"},
			{TaskID: tail.TaskID, ContractDigest: board.ContractDigest(tail.Text), IntegrationTarget: "v2"},
		},
	})
	testassert.NoErr(t, err)

	headGrant, err := claim(t, p, head.TaskID, "host-a")
	testassert.NoErr(t, err)
	hoRes, err := p.CommitHandoff(ctx, "", head.TaskID, api.HandoffCommitRequest{
		ToTaskID:       tail.TaskID,
		HeadBaseCommit: handoffBaseSHA1,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-nt",
		HostClientID:   "host-a",
	}, claimOfGrant(headGrant))
	testassert.NoErr(t, err)
	testassert.True(t, hoRes.Intent != nil && hoRes.Intent.Status == board.IntentPending)

	_, err = p.Rebind(ctx, "", api.ProjectBindingUpdate{
		ExpectedRemote: "git@example.invalid:demo.git",
		Remote:         "git@example.invalid:rebound.git",
	})
	expectCode(t, err, api.CodeBindingBusy)

	cleanup, err := p.TaskEvidenceCleanup(ctx, head.TaskID)
	testassert.NoErr(t, err)
	testassert.False(t, cleanup.Ready, "handed_off card must not be eligible for evidence cleanup")

	ws := issue.WorkSet{
		Anchor:   issue.WorkCard{TaskID: head.TaskID, State: "handed_off", Result: ""},
		Siblings: []issue.WorkCard{{TaskID: tail.TaskID, State: "todo", Result: ""}},
	}
	testassert.False(t, ws.Ready(), "handed_off must never satisfy issue completion")

	_, err = p.Move(ctx, "", tail.TaskID, api.Move{State: "trash", Result: "trashed", Reason: "cancelled", Decision: "DEC-BREAK"}, nil)
	testassert.NoErr(t, err)

	headNow, err := p.Show(ctx, head.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, headNow.State, "handed_off", "broken successor must preserve predecessor in handed_off")

	intents, err := p.HandoffIntents(ctx, tail.TaskID, "")
	testassert.NoErr(t, err)
	testassert.Eq(t, len(intents.Intents), 1)
	testassert.Eq(t, intents.Intents[0].Status, board.IntentCancelled)

	_, err = p.Move(ctx, "", head.TaskID, api.Move{State: "done", Result: "completed"}, nil)
	expectCode(t, err, api.CodeBoardRejected)
}

func TestHandoffProtocolVersionAndLegacyCompatibility(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	p := f.project("host-a")

	solo := makeHandoffTodo(t, p, "p12-solo", nil)
	groupCard := todoTask(t, p, "p12-group", "20261219-legacy-group")
	tail := makeHandoffTodo(t, p, "p12-tail", func(s string) string {
		return setSpecField(s, board.FieldIntegrationTarget, "v2")
	})
	head := makeHandoffTodo(t, p, "p12-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})

	baseURL := f.http.URL + "/api/v1/projects/" + p.ID()

	resp, raw := sendRawProtocolRequest(t, http.MethodGet, baseURL+"/tasks/"+head.TaskID+"/handoff", "old-client", "12", nil)
	testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed, "body=%s", string(raw))

	resp, raw = sendRawProtocolRequest(t, http.MethodPut, baseURL+"/tasks/"+solo.TaskID+"/documents/spec.md", "old-client", "12", api.Document{
		Path:             "spec.md",
		Text:             setSpecField(solo.Text, board.FieldHandoffTo, tail.TaskID),
		ExpectedRevision: solo.Revision,
		ContractDecision: "DEC-OLD",
	})
	testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed, "body=%s", string(raw))

	resp, raw = sendRawProtocolRequest(t, http.MethodPost, baseURL+"/tasks/"+head.TaskID+"/claim", "old-client", "12", api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    "old-client",
		ExecutionID: "exec-old-head",
		Owner:       "claude",
	})
	testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed, "body=%s", string(raw))

	resp, raw = sendRawProtocolRequest(t, http.MethodPost, baseURL+"/tasks/"+solo.TaskID+"/claim", "old-client", "12", api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    "old-client",
		ExecutionID: "exec-old-solo",
		Owner:       "claude",
	})
	testassert.Eq(t, resp.StatusCode, http.StatusOK, "standalone claim must stay compatible with protocol 12, body=%s", string(raw))

	resp, raw = sendRawProtocolRequest(t, http.MethodPost, baseURL+"/tasks/"+groupCard.TaskID+"/claim", "old-client", "12", api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    "old-client",
		ExecutionID: "exec-old-grp",
		Owner:       "claude",
	})
	testassert.Eq(t, resp.StatusCode, http.StatusOK, "legacy group claim must stay compatible with protocol 12, body=%s", string(raw))

	oldWorker := f.host("c-000000000010-oldw", "oldw")
	oldWorker.hb.OrderProtocol = api.PrerequisiteStartOrderProtocol
	oldWorker.beat()
	_, err := p.CreateStartOrder(ctx, "", api.NewStartOrder{TaskID: head.TaskID, Host: "oldw"})
	expectCode(t, err, api.CodeHostUnsupported)

	newWorker := f.host("c-000000000011-neww", "neww")
	newWorker.hb.OrderProtocol = api.HandoffStartOrderProtocol
	newWorker.beat()
	_, err = p.CreateStartOrder(ctx, "", api.NewStartOrder{TaskID: head.TaskID, Host: "neww"})
	expectCode(t, err, api.CodeHostUnsupported)
	newWorker.hb.OrderProtocol = api.FinishOrderProtocol
	newWorker.beat()
	o, err := p.CreateStartOrder(ctx, "", api.NewStartOrder{TaskID: head.TaskID, Host: "neww"})
	testassert.NoErr(t, err)
	testassert.Eq(t, o.State, api.StartOrderPending)
}

func TestHandoffStartAuthorizationIntentRecoveryDriftAndRevocation(t *testing.T) {
	t.Parallel()
	dir := server.FastTempDir(t)
	clk := &clock{}
	clk.at.Store(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC).UnixNano())
	f := start(t, dir, clk)
	ctx := t.Context()

	h := f.host("c-000000000020-origin", "origin")
	h.beat()
	p := f.project("c-000000000020-origin")

	draft := backlogTask(t, p, "auth-draft")
	_, err := p.CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
		Scope:       board.AuthorizationScopeSingleCard,
		Source:      board.AuthorizationSourceUser,
		DecisionRef: "DEC-DRAFT",
		Cards:       []board.AuthorizedCardBinding{{TaskID: draft.TaskID, ContractDigest: board.ContractDigest(draft.Text), IntegrationTarget: "v2"}},
	})
	expectCode(t, err, api.CodeAuthorizationRequired)

	tail := makeHandoffTodo(t, p, "auth-tail", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return strings.Replace(s, "- [ ] filled", "- [ ] check one\n- [ ] check two", 1)
	})
	head := makeHandoffTodo(t, p, "auth-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})

	auths, err := p.StartAuthorizations(ctx, "", "")
	testassert.NoErr(t, err)
	testassert.Eq(t, len(auths.Authorizations), 0, "creating cards and handoff links must never self-create authorization")

	_, err = p.CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
		Scope:       board.AuthorizationScopeChain,
		Source:      board.AuthorizationSourceUser,
		DecisionRef: "DEC-BAD-DIGEST",
		Cards: []board.AuthorizedCardBinding{
			{TaskID: head.TaskID, ContractDigest: "wrong-digest", IntegrationTarget: "v2"},
			{TaskID: tail.TaskID, ContractDigest: board.ContractDigest(tail.Text), IntegrationTarget: "v2"},
		},
	})
	expectCode(t, err, api.CodeContractDrift)

	auth, err := p.CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
		Scope:          board.AuthorizationScopeChain,
		Source:         board.AuthorizationSourceLeader,
		DecisionRef:    "DEC-AUTO-1",
		TargetHost:     "origin",
		TargetClientID: "c-000000000020-origin",
		Cards: []board.AuthorizedCardBinding{
			{TaskID: head.TaskID, ContractDigest: board.ContractDigest(head.Text), IntegrationTarget: "v2"},
			{TaskID: tail.TaskID, ContractDigest: board.ContractDigest(tail.Text), IntegrationTarget: "v2"},
		},
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, auth.Status, board.AuthorizationStatusActive)

	tailControlled := strings.Replace(tail.Text, "## IMPLEMENTATION\n\nfilled", "## IMPLEMENTATION\n\nControlled note before handoff.", 1)
	tail, err = p.PutDocument(ctx, "", tail.TaskID, api.Document{Path: "spec.md", Text: tailControlled, ExpectedRevision: tail.Revision}, nil)
	testassert.NoErr(t, err)

	headGrant, err := claim(t, p, head.TaskID, "c-000000000020-origin")
	testassert.NoErr(t, err)
	hoRes, err := p.CommitHandoff(ctx, "", head.TaskID, api.HandoffCommitRequest{
		ToTaskID:       tail.TaskID,
		HeadBaseCommit: handoffBaseSHA1,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-auth-1",
		HostClientID:   "c-000000000020-origin",
	}, claimOfGrant(headGrant))
	testassert.NoErr(t, err)
	testassert.True(t, hoRes.Intent != nil)
	wantKey := board.HandoffIntentDedupeKey(p.ID(), head.TaskID, headGrant.Claim.Generation, tail.TaskID)
	testassert.Eq(t, hoRes.Intent.DedupeKey, wantKey)

	ensured, err := p.EnsureHandoffIntent(ctx, "", api.EnsureHandoffIntentRequest{
		FromTaskID:      head.TaskID,
		ToTaskID:        tail.TaskID,
		AuthorizationID: auth.ID,
	})
	testassert.NoErr(t, err)
	testassert.True(t, ensured.Replayed)
	testassert.Eq(t, ensured.Intent.DedupeKey, wantKey)

	_, err = p.Claim(ctx, "", tail.TaskID, api.ClaimRequest{
		BranchMode:      "main-develop",
		ClientID:        "c-000000000020-origin",
		ExecutionID:     "exec-tail-nostop",
		Owner:           "claude",
		StartMode:       api.StartModeAutoAdvance,
		AuthorizationID: auth.ID,
		IntentDedupeKey: wantKey,
	})
	expectCode(t, err, api.CodeStopWriteRequired)

	projectID := p.ID()
	f.stop()
	f = start(t, dir, clk)
	h = f.host("c-000000000020-origin", "origin")
	h.beat()
	p = h.project(projectID)

	intentsAfterRestart, err := p.HandoffIntents(ctx, tail.TaskID, "")
	testassert.NoErr(t, err)
	testassert.Eq(t, len(intentsAfterRestart.Intents), 1)
	testassert.Eq(t, intentsAfterRestart.Intents[0].DedupeKey, wantKey)
	testassert.Eq(t, intentsAfterRestart.Intents[0].Status, board.IntentPending)

	_, err = p.ConfirmHandoffStopWrite(ctx, "", head.TaskID, api.HandoffStopWriteRequest{
		ToTaskID:       tail.TaskID,
		FromGeneration: headGrant.Claim.Generation,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-auth-1",
	}, claimOfGrant(headGrant))
	testassert.NoErr(t, err)

	order, err := p.CreateStartOrder(ctx, "", api.NewStartOrder{
		TaskID:          tail.TaskID,
		Host:            "origin",
		StartMode:       api.StartModeAutoAdvance,
		AuthorizationID: auth.ID,
		IntentDedupeKey: wantKey,
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, order.State, api.StartOrderPending)
	testassert.Eq(t, order.AuthorizationID, auth.ID)
	testassert.Eq(t, order.IntentDedupeKey, wantKey)

	revoked, err := p.RevokeStartAuthorization(ctx, "", auth.ID, api.RevokeStartAuthorization{Reason: "user paused auto-advance"})
	testassert.NoErr(t, err)
	testassert.Eq(t, revoked.Status, board.AuthorizationStatusRevoked)

	cancelledOrder := orderState(t, p, order.ID)
	testassert.Eq(t, cancelledOrder.State, api.StartOrderCancelled)

	intentsRevoked, err := p.HandoffIntents(ctx, tail.TaskID, "")
	testassert.NoErr(t, err)
	testassert.Eq(t, intentsRevoked.Intents[0].Status, board.IntentCancelled)

	_, err = p.Claim(ctx, "", tail.TaskID, api.ClaimRequest{
		BranchMode:      "main-develop",
		ClientID:        "c-000000000020-origin",
		ExecutionID:     "exec-tail-revoked",
		Owner:           "claude",
		StartMode:       api.StartModeAutoAdvance,
		AuthorizationID: auth.ID,
		IntentDedupeKey: wantKey,
	})
	expectCode(t, err, api.CodeAuthorizationRevoked)

	auth2, err := p.CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
		Scope:          board.AuthorizationScopeSingleCard,
		Source:         board.AuthorizationSourceUser,
		DecisionRef:    "DEC-AUTO-2",
		TargetHost:     "origin",
		TargetClientID: "c-000000000020-origin",
		Cards: []board.AuthorizedCardBinding{
			{TaskID: tail.TaskID, ContractDigest: board.ContractDigest(tail.Text), IntegrationTarget: "v2"},
		},
	})
	testassert.NoErr(t, err)

	tailDrifted := strings.Replace(tail.Text, "- [ ] check one", "- [ ] changed requirement", 1)
	testassert.NotEq(t, board.ContractDigest(tailDrifted), board.ContractDigest(tail.Text))
	tail, err = p.PutDocument(ctx, "", tail.TaskID, api.Document{
		Path:             "spec.md",
		Text:             tailDrifted,
		ExpectedRevision: tail.Revision,
		ContractDecision: "DEC-DRIFT",
	}, nil)
	testassert.NoErr(t, err)

	_, err = p.CreateStartOrder(ctx, "", api.NewStartOrder{
		TaskID:          tail.TaskID,
		Host:            "origin",
		StartMode:       api.StartModeAutoAdvance,
		AuthorizationID: auth2.ID,
		IntentDedupeKey: wantKey,
	})
	expectCode(t, err, api.CodeContractDrift)

	auth3, err := p.CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
		Scope:          board.AuthorizationScopeSingleCard,
		Source:         board.AuthorizationSourceUser,
		DecisionRef:    "DEC-AUTO-3",
		TargetHost:     "origin",
		TargetClientID: "c-000000000020-origin",
		Cards: []board.AuthorizedCardBinding{
			{TaskID: tail.TaskID, ContractDigest: board.ContractDigest(tail.Text), IntegrationTarget: "v2"},
		},
	})
	testassert.NoErr(t, err)

	order3, err := p.CreateStartOrder(ctx, "", api.NewStartOrder{
		TaskID:          tail.TaskID,
		Host:            "origin",
		StartMode:       api.StartModeAutoAdvance,
		AuthorizationID: auth3.ID,
		IntentDedupeKey: wantKey,
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, order3.State, api.StartOrderPending)

	_, err = p.AcceptStartOrder(ctx, "", order3.ID)
	testassert.NoErr(t, err)

	tailGrant, err := p.Claim(ctx, "", tail.TaskID, api.ClaimRequest{
		BranchMode:      "main-develop",
		ClientID:        "c-000000000020-origin",
		ExecutionID:     "exec-tail-auto-ok",
		Owner:           "claude",
		StartOrderID:    order3.ID,
		StartMode:       api.StartModeAutoAdvance,
		AuthorizationID: auth3.ID,
		IntentDedupeKey: wantKey,
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, tailGrant.Task.State, "working")

	intentsClaimed, err := p.HandoffIntents(ctx, tail.TaskID, "")
	testassert.NoErr(t, err)
	testassert.Eq(t, intentsClaimed.Intents[0].Status, board.IntentClaimed)
	testassert.Eq(t, intentsClaimed.Intents[0].ClaimGeneration, tailGrant.Claim.Generation)
}

func TestHandoffConcurrentIncomingEdgeVsHeadClaim(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	p := f.project("host-a")

	tail := makeHandoffTodo(t, p, "race-tail", nil)
	head := makeHandoffTodo(t, p, "race-head", func(s string) string {
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})
	interloper := makeHandoffTodo(t, p, "race-interloper", nil)

	var wg sync.WaitGroup
	var claimErr, edgeErr error
	wg.Go(func() {
		_, claimErr = claim(t, p, head.TaskID, "host-a")
	})
	wg.Go(func() {
		_, edgeErr = p.PutDocument(ctx, "", interloper.TaskID, api.Document{
			Path:             "spec.md",
			Text:             setSpecField(interloper.Text, board.FieldHandoffTo, head.TaskID),
			ExpectedRevision: interloper.Revision,
			ContractDecision: "DEC-RACE-EDGE",
		}, nil)
	})
	wg.Wait()

	testassert.False(t, claimErr == nil && edgeErr == nil, "concurrent head claim and incoming edge to head must not both succeed")
	if claimErr == nil {
		hv, err := p.TaskHandoff(ctx, head.TaskID)
		testassert.NoErr(t, err)
		testassert.True(t, hv.Freeze != nil && hv.Freeze.HeadTaskID == head.TaskID && hv.Freeze.IncomingTaskID == "")
	} else {
		testassert.NoErr(t, edgeErr)
		hv, err := p.TaskHandoff(ctx, head.TaskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, hv.Role, board.HandoffRoleMiddle)
		testassert.Eq(t, hv.HeadTaskID, interloper.TaskID)
	}
}
