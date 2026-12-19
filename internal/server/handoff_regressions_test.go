package server_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestHandoffImplicitTargetWithoutPolicyCompletesStopWriteAndClaim(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	origin := f.project("host-implicit")

	tail := makeHandoffTodo(t, origin, "imp-tail", nil)
	head := makeHandoffTodo(t, origin, "imp-head", func(s string) string {
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})

	headGrant, err := claim(t, origin, head.TaskID, "host-implicit")
	testassert.NoErr(t, err)
	headClaim := claimOfGrant(headGrant)

	hv, err := origin.TaskHandoff(ctx, head.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, hv.Freeze != nil && hv.Freeze.IntegrationTarget == "develop" && hv.Freeze.BranchMode == "main-develop")

	_, err = origin.CommitHandoff(ctx, "", head.TaskID, api.HandoffCommitRequest{
		ToTaskID:       tail.TaskID,
		HeadBaseCommit: handoffBaseSHA1,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-imp",
		HostClientID:   "host-implicit",
	}, headClaim)
	testassert.NoErr(t, err)

	_, err = origin.ConfirmHandoffStopWrite(ctx, "", head.TaskID, api.HandoffStopWriteRequest{
		ToTaskID:       tail.TaskID,
		FromGeneration: headGrant.Claim.Generation,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-imp",
	}, headClaim)
	testassert.NoErr(t, err)

	tailGrant, err := claim(t, origin, tail.TaskID, "host-implicit")
	testassert.NoErr(t, err)
	testassert.Eq(t, tailGrant.Task.State, "working")
}

func TestHandoffStartedStandaloneCannotAddHandoffToAndBaseCommitBound(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	p := f.project("host-a")

	todoDst := makeHandoffTodo(t, p, "late-dst", nil)
	solo := makeHandoffTodo(t, p, "late-src", nil)
	soloGrant, err := claim(t, p, solo.TaskID, "host-a")
	testassert.NoErr(t, err)
	soloClaim := claimOfGrant(soloGrant)

	_, err = p.PutDocument(ctx, "", solo.TaskID, api.Document{
		Path:             "spec.md",
		Text:             setSpecField(soloGrant.Task.Text, board.FieldHandoffTo, todoDst.TaskID),
		ExpectedRevision: soloGrant.Task.Revision,
		ContractDecision: "DEC-LATE-EDGE",
	}, &soloClaim)
	expectCode(t, err, api.CodeBoardRejected)

	extMember, extGrant := integrationTask(t, f, p, "host-a", "base-ext")
	cExt := claimOfGrant(extGrant)
	intIn := integrationInput(t, p, extMember, extGrant.Claim.ExecutionID, "base-bind")
	intGrant, err := p.ClaimIntegration(ctx, "", intIn, cExt)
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
	_, err = p.RecordResiduals(ctx, "", extGrant.Task.TaskID, api.ResidualRecord{None: true}, &cExt)
	testassert.NoErr(t, err)
	_, err = p.Move(ctx, "", extGrant.Task.TaskID, api.Move{State: "done", Result: "completed"}, &cExt)
	testassert.NoErr(t, err)

	tail := makeHandoffTodo(t, p, "base-tail", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecPrereqs(s, extGrant.Task.TaskID)
	})
	head := makeHandoffTodo(t, p, "base-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})

	_, err = p.Claim(ctx, "", head.TaskID, api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    "host-a",
		ExecutionID: "exec-missing-base-sha",
		Owner:       "claude",
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TargetBranch: "v2",
			TaskRevision: head.Revision,
			VerifiedIDs:  []string{extGrant.Task.TaskID},
		},
	})
	expectCode(t, err, api.CodeBoardRejected)

	headGrant, err := p.Claim(ctx, "", head.TaskID, api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    "host-a",
		ExecutionID: "exec-with-base-sha",
		Owner:       "claude",
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TargetBranch: "v2",
			BaseCommit:   handoffBaseSHA1,
			TaskRevision: head.Revision,
			VerifiedIDs:  []string{extGrant.Task.TaskID},
		},
	})
	testassert.NoErr(t, err)
	headClaim := claimOfGrant(headGrant)

	_, err = p.CommitHandoff(ctx, "", head.TaskID, api.HandoffCommitRequest{
		ToTaskID:       tail.TaskID,
		HeadBaseCommit: handoffOtherSHA,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-base",
		HostClientID:   "host-a",
	}, headClaim)
	expectCode(t, err, api.CodeHandoffConflict)
}

func TestHandoffTakeoverRestrictedToOriginHostAndIntactChain(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	origin := f.project("host-origin")
	foreign := f.project("host-foreign")

	tail := makeHandoffTodo(t, origin, "tk-tail", func(s string) string {
		return setSpecField(s, board.FieldIntegrationTarget, "v2")
	})
	head := makeHandoffTodo(t, origin, "tk-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})

	headGrant, err := claim(t, origin, head.TaskID, "host-origin")
	testassert.NoErr(t, err)
	headClaim := claimOfGrant(headGrant)
	_, err = origin.CommitHandoff(ctx, "", head.TaskID, api.HandoffCommitRequest{
		ToTaskID:       tail.TaskID,
		HeadBaseCommit: handoffBaseSHA1,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-tk",
		HostClientID:   "host-origin",
	}, headClaim)
	testassert.NoErr(t, err)
	_, err = origin.ConfirmHandoffStopWrite(ctx, "", head.TaskID, api.HandoffStopWriteRequest{
		ToTaskID:       tail.TaskID,
		FromGeneration: headGrant.Claim.Generation,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-tk",
	}, headClaim)
	testassert.NoErr(t, err)

	tailGrant, err := claim(t, origin, tail.TaskID, "host-origin")
	testassert.NoErr(t, err)

	f.clock.advance(2 * time.Minute)
	tailNow, err := origin.Show(ctx, tail.TaskID)
	testassert.NoErr(t, err)

	_, err = foreign.Takeover(ctx, "", tail.TaskID, api.ClaimRequest{
		ClientID:           "host-foreign",
		ExecutionID:        "exec-foreign-steal",
		Owner:              "claude",
		Decision:           "DEC-STEAL",
		ExpectedRevision:   tailNow.Revision,
		ExpectedGeneration: tailGrant.Claim.Generation,
	})
	expectCode(t, err, api.CodeHeldByOther)

	sameHostGrant, err := origin.Takeover(ctx, "", tail.TaskID, api.ClaimRequest{
		ClientID:           "host-origin",
		ExecutionID:        "exec-origin-recover",
		Owner:              "claude",
		Decision:           "DEC-ORIGIN-RECOVER",
		ExpectedRevision:   tailNow.Revision,
		ExpectedGeneration: tailGrant.Claim.Generation,
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, sameHostGrant.Claim.ClientID, "host-origin")
}

func TestHandoffOrderMutationsProtocolCheckBoundAuthDriftAndIntentRecovery(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()

	h := f.host("c-000000000030-origin", "origin")
	h.beat()
	p := f.project("c-000000000030-origin")

	tail := makeHandoffTodo(t, p, "rec-tail", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return strings.Replace(s, "- [ ] filled", "- [ ] req one", 1)
	})
	head := makeHandoffTodo(t, p, "rec-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})

	auth, err := p.CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
		Scope:          board.AuthorizationScopeChain,
		Source:         board.AuthorizationSourceUser,
		DecisionRef:    "DEC-REC-AUTH",
		TargetHost:     "origin",
		TargetClientID: "c-000000000030-origin",
		Cards: []board.AuthorizedCardBinding{
			{TaskID: head.TaskID, ContractDigest: board.ContractDigest(head.Text), IntegrationTarget: "v2"},
			{TaskID: tail.TaskID, ContractDigest: board.ContractDigest(tail.Text), IntegrationTarget: "v2"},
		},
	})
	testassert.NoErr(t, err)

	headGrant, err := claim(t, p, head.TaskID, "c-000000000030-origin")
	testassert.NoErr(t, err)
	headClaim := claimOfGrant(headGrant)
	hoRes, err := p.CommitHandoff(ctx, "", head.TaskID, api.HandoffCommitRequest{
		ToTaskID:       tail.TaskID,
		HeadBaseCommit: handoffBaseSHA1,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-rec",
		HostClientID:   "c-000000000030-origin",
	}, headClaim)
	testassert.NoErr(t, err)
	dedupeKey := hoRes.Intent.DedupeKey

	_, err = p.ConfirmHandoffStopWrite(ctx, "", head.TaskID, api.HandoffStopWriteRequest{
		ToTaskID:       tail.TaskID,
		FromGeneration: headGrant.Claim.Generation,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-rec",
	}, headClaim)
	testassert.NoErr(t, err)

	order1, err := p.CreateStartOrder(ctx, "", api.NewStartOrder{
		TaskID:          tail.TaskID,
		Host:            "origin",
		StartMode:       api.StartModeAutoAdvance,
		AuthorizationID: auth.ID,
		IntentDedupeKey: dedupeKey,
	})
	testassert.NoErr(t, err)

	baseURL := f.http.URL + "/api/v1/projects/" + p.ID()
	resp, raw := sendRawProtocolRequest(t, http.MethodPost, baseURL+"/start-orders/"+order1.ID+"/accept", "c-000000000030-origin", "12", nil)
	testassert.Eq(t, resp.StatusCode, http.StatusPreconditionFailed, "protocol 12 accept must fail, body=%s", string(raw))

	h.hb.OrderProtocol = api.PrerequisiteStartOrderProtocol
	h.beat()
	_, err = p.AcceptStartOrder(ctx, "", order1.ID)
	expectCode(t, err, api.CodeHostUnsupported)

	h.hb.OrderProtocol = api.HandoffStartOrderProtocol
	h.beat()
	_, err = p.AcceptStartOrder(ctx, "", order1.ID)
	testassert.NoErr(t, err)

	_, err = p.FailStartOrder(ctx, "", order1.ID, api.StartOrderFailure{Code: "launch_failed", Message: "transient failure"})
	testassert.NoErr(t, err)

	intents, err := p.HandoffIntents(ctx, tail.TaskID, "")
	testassert.NoErr(t, err)
	testassert.Eq(t, len(intents.Intents), 1)
	testassert.Eq(t, intents.Intents[0].DedupeKey, dedupeKey)
	testassert.Eq(t, intents.Intents[0].Status, board.IntentPending, "failed order must recover intent to pending")

	order2, err := p.CreateStartOrder(ctx, "", api.NewStartOrder{
		TaskID:          tail.TaskID,
		Host:            "origin",
		StartMode:       api.StartModeAutoAdvance,
		AuthorizationID: auth.ID,
		IntentDedupeKey: dedupeKey,
	})
	testassert.NoErr(t, err)
	_, err = p.AcceptStartOrder(ctx, "", order2.ID)
	testassert.NoErr(t, err)

	tailGrant, err := p.Claim(ctx, "", tail.TaskID, api.ClaimRequest{
		BranchMode:   "main-develop",
		ClientID:     "c-000000000030-origin",
		ExecutionID:  "exec-order2-rollback",
		Owner:        "claude",
		StartOrderID: order2.ID,
		Start:        &api.StartInput{Session: "claude pending"},
	})
	testassert.NoErr(t, err)
	tailClaim := claimOfGrant(tailGrant)

	_, err = p.Execution(ctx, "", tail.TaskID, api.ExecutionUpdate{
		Action: api.ExecutionRollback,
		Reason: "launch failed before agent started",
	}, tailClaim)
	testassert.NoErr(t, err)

	intents, err = p.HandoffIntents(ctx, tail.TaskID, "")
	testassert.NoErr(t, err)
	testassert.Eq(t, len(intents.Intents), 1)
	testassert.Eq(t, intents.Intents[0].Status, board.IntentPending, "execution rollback must recover intent to pending")

	order3, err := p.CreateStartOrder(ctx, "", api.NewStartOrder{
		TaskID:          tail.TaskID,
		Host:            "origin",
		StartMode:       api.StartModeAutoAdvance,
		AuthorizationID: auth.ID,
		IntentDedupeKey: dedupeKey,
	})
	testassert.NoErr(t, err)
	_, err = p.AcceptStartOrder(ctx, "", order3.ID)
	testassert.NoErr(t, err)

	tailLatest, err := p.Show(ctx, tail.TaskID)
	testassert.NoErr(t, err)
	drifted := strings.Replace(tailLatest.Text, "- [ ] req one", "- [ ] drifted requirement", 1)
	_, err = p.PutDocument(ctx, "", tail.TaskID, api.Document{
		Path:             "spec.md",
		Text:             drifted,
		ExpectedRevision: tailLatest.Revision,
		ContractDecision: "DEC-DRIFT-AFTER-ORDER",
	}, nil)
	testassert.NoErr(t, err)

	_, err = p.Claim(ctx, "", tail.TaskID, api.ClaimRequest{
		BranchMode:   "main-develop",
		ClientID:     "c-000000000030-origin",
		ExecutionID:  "exec-order3-drifted",
		Owner:        "claude",
		StartOrderID: order3.ID,
	})
	expectCode(t, err, api.CodeContractDrift)
}

func TestHandoffStandaloneAuthorizationInvalidatedByNewIncomingEdge(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	p := f.project("host-a")

	cardB := makeHandoffTodo(t, p, "role-b", func(s string) string {
		return setSpecField(s, board.FieldIntegrationTarget, "v2")
	})

	soloAuth, err := p.CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
		Scope:       board.AuthorizationScopeSingleCard,
		Source:      board.AuthorizationSourceUser,
		DecisionRef: "DEC-SOLO-B",
		Cards: []board.AuthorizedCardBinding{
			{TaskID: cardB.TaskID, ContractDigest: board.ContractDigest(cardB.Text), IntegrationTarget: "v2"},
		},
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, soloAuth.Cards[0].Role, board.HandoffRoleStandalone)

	cardA := makeHandoffTodo(t, p, "role-a", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, cardB.TaskID)
	})

	aGrant, err := claim(t, p, cardA.TaskID, "host-a")
	testassert.NoErr(t, err)
	aClaim := claimOfGrant(aGrant)
	hoRes, err := p.CommitHandoff(ctx, "", cardA.TaskID, api.HandoffCommitRequest{
		ToTaskID:       cardB.TaskID,
		HeadBaseCommit: handoffBaseSHA1,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-role",
		HostClientID:   "host-a",
	}, aClaim)
	testassert.NoErr(t, err)
	testassert.True(t, hoRes.Intent == nil, "standalone authorization must not auto-create successor intent after incoming edge added")

	_, err = p.ConfirmHandoffStopWrite(ctx, "", cardA.TaskID, api.HandoffStopWriteRequest{
		ToTaskID:       cardB.TaskID,
		FromGeneration: aGrant.Claim.Generation,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-role",
	}, aClaim)
	testassert.NoErr(t, err)

	_, err = p.EnsureHandoffIntent(ctx, "", api.EnsureHandoffIntentRequest{
		FromTaskID:      cardA.TaskID,
		ToTaskID:        cardB.TaskID,
		AuthorizationID: soloAuth.ID,
	})
	expectCode(t, err, api.CodeContractDrift)
}
