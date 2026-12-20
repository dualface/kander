package server_test

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

const (
	handoffBaseSHA2 = "4444444444444444444444444444444444444444"
	handoffHeadSHA2 = "5555555555555555555555555555555555555555"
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

	h.hb.OrderProtocol = api.FinishOrderProtocol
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

func TestHandoffSuccessorInheritsFrozenSnapshotAfterPolicySwitch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	origin := f.project("host-pol-switch")

	rev1 := putPolicy(t, origin, enforcedPolicy{mode: "main-develop", smallPMQA: "auto", largePM: "auto"})

	tail := makeHandoffTodo(t, origin, "pol-tail", nil)
	head := makeHandoffTodo(t, origin, "pol-head", func(s string) string {
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})

	headGrant, err := origin.Claim(ctx, "", head.TaskID, api.ClaimRequest{
		ClientID:       "host-pol-switch",
		ExecutionID:    "exec-pol-head",
		Owner:          "claude",
		PolicyRevision: rev1,
		BranchMode:     "main-develop",
	})
	testassert.NoErr(t, err)
	testassert.True(t, headGrant.Claim.BranchSnapshot != nil)
	testassert.Eq(t, headGrant.Claim.BranchSnapshot.BranchMode, "main-develop")
	headClaim := claimOfGrant(headGrant)

	putPolicy(t, origin, enforcedPolicy{mode: "main-only", smallPMQA: "auto", largePM: "auto"})

	hoRes, err := origin.CommitHandoff(ctx, "", head.TaskID, api.HandoffCommitRequest{
		ToTaskID:       tail.TaskID,
		HeadBaseCommit: handoffBaseSHA1,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-pol-switch",
		HostClientID:   "host-pol-switch",
	}, headClaim)
	testassert.NoErr(t, err)

	_, err = origin.ConfirmHandoffStopWriteWithToken(ctx, "", head.TaskID, api.HandoffStopWriteRequest{
		ToTaskID:       tail.TaskID,
		FromGeneration: headGrant.Claim.Generation,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-pol-switch",
	}, hoRes.StopWriteToken)
	testassert.NoErr(t, err)

	tailGrant, err := origin.Claim(ctx, "", tail.TaskID, api.ClaimRequest{
		ClientID:    "host-pol-switch",
		ExecutionID: "exec-pol-tail",
		Owner:       "claude",
		BranchMode:  "main-only",
	})
	testassert.NoErr(t, err)
	testassert.True(t, tailGrant.Claim.BranchSnapshot != nil)
	testassert.Eq(t, tailGrant.Claim.BranchSnapshot.BranchMode, "main-develop")

	tailShown, err := origin.Show(ctx, tail.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, tailShown.Claim != nil && tailShown.Claim.BranchSnapshot != nil)
	testassert.Eq(t, tailShown.Claim.BranchSnapshot.BranchMode, "main-develop")
}

func TestHandoffBaselineDeliveryBoundToFrozenHeadBaseCommit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	p := f.project("host-base-bind")

	extMember, extGrant := integrationTask(t, f, p, "host-base-bind", "ext-prereq-b")
	cExt := claimOfGrant(extGrant)
	intIn := integrationInput(t, p, extMember, extGrant.Claim.ExecutionID, "base-bind-b")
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
	ext := extGrant.Task

	tail := makeHandoffTodo(t, p, "base-tail", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecPrereqs(s, ext.TaskID)
	})
	head := makeHandoffTodo(t, p, "base-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})
	headLatest, err := p.Show(ctx, head.TaskID)
	testassert.NoErr(t, err)

	headGrant, err := p.Claim(ctx, "", head.TaskID, api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    "host-base-bind",
		ExecutionID: "exec-base-head",
		Owner:       "claude",
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TaskRevision: headLatest.Revision,
			TargetBranch: "v2",
			BaseCommit:   handoffBaseSHA1,
			VerifiedIDs:  []string{ext.TaskID},
		},
	})
	testassert.NoErr(t, err)
	headClaim := claimOfGrant(headGrant)
	headAfter, err := p.Show(ctx, head.TaskID)
	testassert.NoErr(t, err)

	_, err = p.PublishDelivery(ctx, "", api.DeliveryEvidence{
		TaskID:       head.TaskID,
		Generation:   headGrant.Claim.Generation,
		ExecutionID:  headGrant.Claim.ExecutionID,
		CardRevision: headAfter.Revision,
		Remote:       "git@example.invalid:demo.git",
		Commit:       handoffBaseSHA2,
		Ref:          api.DeliveryRef(p.ID(), head.TaskID, headGrant.Claim.Generation, handoffBaseSHA2),
		Purpose:      "baseline",
		ObservedAt:   f.clock.now(),
	}, headClaim)
	expectCode(t, err, api.CodeHandoffConflict)

	_, err = p.PublishDelivery(ctx, "", api.DeliveryEvidence{
		TaskID:       head.TaskID,
		Generation:   headGrant.Claim.Generation,
		ExecutionID:  headGrant.Claim.ExecutionID,
		CardRevision: headAfter.Revision,
		Remote:       "git@example.invalid:demo.git",
		Commit:       handoffBaseSHA1,
		Ref:          api.DeliveryRef(p.ID(), head.TaskID, headGrant.Claim.Generation, handoffBaseSHA1),
		Purpose:      "baseline",
		ObservedAt:   f.clock.now(),
	}, headClaim)
	testassert.NoErr(t, err)

	tail2 := makeHandoffTodo(t, p, "base2-tail", func(s string) string {
		return setSpecField(s, board.FieldIntegrationTarget, "v2")
	})
	head2 := makeHandoffTodo(t, p, "base2-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, tail2.TaskID)
	})
	head2Grant, err := claim(t, p, head2.TaskID, "host-base-bind")
	testassert.NoErr(t, err)
	head2Claim := claimOfGrant(head2Grant)
	head2Shown, err := p.Show(ctx, head2.TaskID)
	testassert.NoErr(t, err)

	_, err = p.PublishDelivery(ctx, "", api.DeliveryEvidence{
		TaskID:       head2.TaskID,
		Generation:   head2Grant.Claim.Generation,
		ExecutionID:  head2Grant.Claim.ExecutionID,
		CardRevision: head2Shown.Revision,
		Remote:       "git@example.invalid:demo.git",
		Commit:       handoffBaseSHA1,
		Ref:          api.DeliveryRef(p.ID(), head2.TaskID, head2Grant.Claim.Generation, handoffBaseSHA1),
		Purpose:      "baseline",
		ObservedAt:   f.clock.now(),
	}, head2Claim)
	testassert.NoErr(t, err)

	_, err = p.CommitHandoff(ctx, "", head2.TaskID, api.HandoffCommitRequest{
		ToTaskID:       tail2.TaskID,
		HeadBaseCommit: handoffBaseSHA2,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-base2",
		HostClientID:   "host-base-bind",
	}, head2Claim)
	expectCode(t, err, api.CodeHandoffConflict)
}

func TestHandoffRecoveryRejectsExpiredStopWriteAndRefreshesWithProofToken(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	origin := f.project("host-exp-sw")

	tail := makeHandoffTodo(t, origin, "expsw-tail", func(s string) string {
		return setSpecField(s, board.FieldIntegrationTarget, "v2")
	})
	head := makeHandoffTodo(t, origin, "expsw-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})

	headGrant, err := claim(t, origin, head.TaskID, "host-exp-sw")
	testassert.NoErr(t, err)
	headClaim := claimOfGrant(headGrant)

	hoRes, err := origin.CommitHandoff(ctx, "", head.TaskID, api.HandoffCommitRequest{
		ToTaskID:       tail.TaskID,
		HeadBaseCommit: handoffBaseSHA1,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-expsw",
		HostClientID:   "host-exp-sw",
	}, headClaim)
	testassert.NoErr(t, err)
	testassert.True(t, hoRes.StopWriteToken != "", "handoff commit must return dedicated stop-write proof token")

	_, err = origin.Renew(ctx, head.TaskID, client.Claim{Token: hoRes.StopWriteToken, Generation: headGrant.Claim.Generation})
	testassert.True(t, err != nil, "stop-write token must never grant task claim write authority")

	home := t.TempDir()
	cred := remote.Credential{
		ServerURL:   f.http.URL,
		ProjectID:   origin.ID(),
		TaskID:      head.TaskID,
		ExecutionID: headGrant.Claim.ExecutionID,
		ClientID:    "host-exp-sw",
		Generation:  headGrant.Claim.Generation,
		Token:       headGrant.Token,
	}
	testassert.NoErr(t, remote.WriteCredential(home, cred))
	testassert.NoErr(t, remote.WriteHandoffStopWriteProof(home, remote.HandoffStopWriteProof{
		ServerURL:      f.http.URL,
		ProjectID:      origin.ID(),
		TaskID:         head.TaskID,
		ToTaskID:       tail.TaskID,
		FromGeneration: headGrant.Claim.Generation,
		HostClientID:   "host-exp-sw",
		WorktreeID:     "wt-expsw",
		HandoffCommit:  handoffHeadSHA1,
		Token:          hoRes.StopWriteToken,
	}))
	testassert.NoErr(t, remote.RemoveCredential(home, cred))
	loadedProof, ok, err := remote.ReadHandoffStopWriteProof(home, f.http.URL, origin.ID(), head.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, ok, "stop-write proof must survive released claim credential removal")
	testassert.Eq(t, loadedProof.Token, hoRes.StopWriteToken)

	foreign := f.project("host-foreign-sw")
	_, err = foreign.ConfirmHandoffStopWriteWithToken(ctx, "", head.TaskID, api.HandoffStopWriteRequest{
		ToTaskID:       tail.TaskID,
		FromGeneration: headGrant.Claim.Generation,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-expsw",
	}, loadedProof.Token)
	expectCode(t, err, api.CodeForbidden)

	_, err = origin.ConfirmHandoffStopWriteWithToken(ctx, "", head.TaskID, api.HandoffStopWriteRequest{
		ToTaskID:       tail.TaskID,
		FromGeneration: headGrant.Claim.Generation,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-expsw",
		TTL:            api.DurationOf(30 * time.Second),
	}, loadedProof.Token)
	testassert.NoErr(t, err)

	tailGrant, err := claim(t, origin, tail.TaskID, "host-exp-sw")
	testassert.NoErr(t, err)
	f.clock.advance(2 * time.Minute)

	tailNow, err := origin.Show(ctx, tail.TaskID)
	testassert.NoErr(t, err)
	_, err = origin.Takeover(ctx, "", tail.TaskID, api.ClaimRequest{
		ClientID:           "host-exp-sw",
		ExecutionID:        "exec-tail-tk-expired",
		Owner:              "claude",
		Decision:           "DEC-TK-EXP",
		ExpectedRevision:   tailNow.Revision,
		ExpectedGeneration: tailGrant.Claim.Generation,
	})
	expectCode(t, err, api.CodeStopWriteExpired)

	_, err = origin.ConfirmHandoffStopWriteWithToken(ctx, "", head.TaskID, api.HandoffStopWriteRequest{
		ToTaskID:       tail.TaskID,
		FromGeneration: headGrant.Claim.Generation,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-expsw",
		TTL:            api.DurationOf(30 * time.Second),
	}, loadedProof.Token)
	testassert.NoErr(t, err)

	tkGrant, err := origin.Takeover(ctx, "", tail.TaskID, api.ClaimRequest{
		ClientID:           "host-exp-sw",
		ExecutionID:        "exec-tail-tk-fresh",
		Owner:              "claude",
		Decision:           "DEC-TK-FRESH",
		ExpectedRevision:   tailNow.Revision,
		ExpectedGeneration: tailGrant.Claim.Generation,
	})
	testassert.NoErr(t, err)
	tkClaim := claimOfGrant(tkGrant)

	tkShown, err := origin.Show(ctx, tail.TaskID)
	testassert.NoErr(t, err)
	tkShown, err = origin.PutDocument(ctx, "", tail.TaskID, api.Document{
		Path:             "spec.md",
		Text:             setSpecField(tkShown.Text, "TASK_BRANCH", api.ExecutionBranch(origin.ID(), tail.TaskID, tkGrant.Claim.Generation)),
		ExpectedRevision: tkShown.Revision,
	}, &tkClaim)
	testassert.NoErr(t, err)
	_, err = origin.PublishDelivery(ctx, "", api.DeliveryEvidence{
		TaskID:       tail.TaskID,
		Generation:   tkGrant.Claim.Generation,
		ExecutionID:  tkGrant.Claim.ExecutionID,
		CardRevision: tkShown.Revision,
		Remote:       "git@example.invalid:demo.git",
		Commit:       handoffHeadSHA2,
		Ref:          api.DeliveryRef(origin.ID(), tail.TaskID, tkGrant.Claim.Generation, handoffHeadSHA2),
		Purpose:      "delivery",
		ObservedAt:   f.clock.now(),
	}, tkClaim)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	_, err = origin.Move(ctx, "", tail.TaskID, api.Move{State: "review", DeliveryCommit: handoffHeadSHA2}, &tkClaim)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	f.stop()
	store, err := board.OpenStore(filepath.Join(f.dir, "projects", api.ProjectDirName("demo"), board.ProjectStoreFilename))
	testassert.NoErr(t, err)
	err = store.Write(ctx, func(tx *board.Tx) error {
		snap, err := tx.Snapshot(tail.TaskID)
		if err != nil {
			return err
		}
		_, err = tx.MoveEntry(snap.Entry, "review", board.MoveOptions{ServiceCompletion: true})
		return err
	})
	testassert.NoErr(t, store.Close())
	testassert.NoErr(t, err)
	f = start(t, f.dir, f.clock)
	origin = f.project("host-exp-sw")

	f.clock.advance(2 * time.Minute)
	revShown, err := origin.Show(ctx, tail.TaskID)
	testassert.NoErr(t, err)
	_, err = origin.Reclaim(ctx, "", tail.TaskID, api.ClaimRequest{
		ClientID:           "host-exp-sw",
		ExecutionID:        "exec-tail-reclaim-exp",
		Owner:              "claude",
		Decision:           "DEC-RECLAIM-EXP",
		ExpectedRevision:   revShown.Revision,
		ExpectedGeneration: tkGrant.Claim.Generation,
	})
	expectCode(t, err, api.CodeStopWriteExpired)

	_, err = origin.ConfirmHandoffStopWriteWithToken(ctx, "", head.TaskID, api.HandoffStopWriteRequest{
		ToTaskID:       tail.TaskID,
		FromGeneration: headGrant.Claim.Generation,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-expsw",
		TTL:            api.DurationOf(5 * time.Minute),
	}, loadedProof.Token)
	testassert.NoErr(t, err)

	reclaimGrant, err := origin.Reclaim(ctx, "", tail.TaskID, api.ClaimRequest{
		ClientID:           "host-exp-sw",
		ExecutionID:        "exec-tail-reclaim-ok",
		Owner:              "claude",
		Decision:           "DEC-RECLAIM-OK",
		ExpectedRevision:   revShown.Revision,
		ExpectedGeneration: tkGrant.Claim.Generation,
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, reclaimGrant.Claim.ClientID, "host-exp-sw")
}

func TestHandoffDowngradedHostBlocksFailAndClaimAndAuthParamsWithManualOrder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()

	h := f.host("c-000000000040-origin", "origin40")
	h.hb.Projects[0].Agents = []string{"claude", "codex"}
	h.hb.Projects[0].Launchers = []string{"tmux", "herdr"}
	h.beat()
	p := f.project("c-000000000040-origin")

	tail := makeHandoffTodo(t, p, "ord40-tail", func(s string) string {
		return setSpecField(s, board.FieldIntegrationTarget, "v2")
	})
	head := makeHandoffTodo(t, p, "ord40-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})

	auth, err := p.CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
		Scope:          board.AuthorizationScopeChain,
		Source:         board.AuthorizationSourceUser,
		DecisionRef:    "DEC-AUTH-40",
		TargetHost:     "origin40",
		TargetClientID: "c-000000000040-origin",
		Agent:          "claude",
		Launcher:       "tmux",
		Cards: []board.AuthorizedCardBinding{
			{TaskID: head.TaskID, ContractDigest: board.ContractDigest(head.Text), IntegrationTarget: "v2"},
			{TaskID: tail.TaskID, ContractDigest: board.ContractDigest(tail.Text), IntegrationTarget: "v2"},
		},
	})
	testassert.NoErr(t, err)

	headGrant, err := claim(t, p, head.TaskID, "c-000000000040-origin")
	testassert.NoErr(t, err)
	headClaim := claimOfGrant(headGrant)
	hoRes, err := p.CommitHandoff(ctx, "", head.TaskID, api.HandoffCommitRequest{
		ToTaskID:       tail.TaskID,
		HeadBaseCommit: handoffBaseSHA1,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-ord40",
		HostClientID:   "c-000000000040-origin",
	}, headClaim)
	testassert.NoErr(t, err)
	dedupeKey := hoRes.Intent.DedupeKey

	_, err = p.ConfirmHandoffStopWriteWithToken(ctx, "", head.TaskID, api.HandoffStopWriteRequest{
		ToTaskID:       tail.TaskID,
		FromGeneration: headGrant.Claim.Generation,
		HandoffCommit:  handoffHeadSHA1,
		WorktreeID:     "wt-ord40",
	}, hoRes.StopWriteToken)
	testassert.NoErr(t, err)

	_, err = p.Claim(ctx, "", tail.TaskID, api.ClaimRequest{
		BranchMode:      "main-develop",
		ClientID:        "c-000000000040-origin",
		ExecutionID:     "exec-direct-no-launcher",
		Owner:           "claude",
		StartMode:       api.StartModeAutoAdvance,
		AuthorizationID: auth.ID,
		IntentDedupeKey: dedupeKey,
	})
	expectCode(t, err, api.CodeForbidden)

	_, err = p.CreateStartOrder(ctx, "", api.NewStartOrder{
		TaskID:          tail.TaskID,
		Host:            "origin40",
		Agent:           "claude",
		Launcher:        "herdr",
		StartMode:       api.StartModeAutoAdvance,
		AuthorizationID: auth.ID,
		IntentDedupeKey: dedupeKey,
	})
	expectCode(t, err, api.CodeForbidden)

	autoOrder, err := p.CreateStartOrder(ctx, "", api.NewStartOrder{
		TaskID:          tail.TaskID,
		Host:            "origin40",
		StartMode:       api.StartModeAutoAdvance,
		AuthorizationID: auth.ID,
		IntentDedupeKey: dedupeKey,
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, autoOrder.Agent, "claude")
	testassert.Eq(t, autoOrder.Launcher, "tmux")

	_, err = p.AcceptStartOrder(ctx, "", autoOrder.ID)
	testassert.NoErr(t, err)

	_, err = p.Claim(ctx, "", tail.TaskID, api.ClaimRequest{
		BranchMode:   "main-develop",
		ClientID:     "c-000000000040-origin",
		ExecutionID:  "exec-owner-mismatch",
		Owner:        "codex",
		StartOrderID: autoOrder.ID,
	})
	expectCode(t, err, api.CodeHandoffConflict)

	h.hb.OrderProtocol = api.PrerequisiteStartOrderProtocol
	h.beat()
	_, err = p.FailStartOrder(ctx, "", autoOrder.ID, api.StartOrderFailure{Code: "launch_failed", Message: "downgraded fail"})
	expectCode(t, err, api.CodeHostUnsupported)

	_, err = p.Claim(ctx, "", tail.TaskID, api.ClaimRequest{
		BranchMode:   "main-develop",
		ClientID:     "c-000000000040-origin",
		ExecutionID:  "exec-downgraded-claim",
		Owner:        "claude",
		StartOrderID: autoOrder.ID,
	})
	expectCode(t, err, api.CodeHostUnsupported)

	_, err = p.CancelStartOrder(ctx, "", autoOrder.ID)
	testassert.NoErr(t, err)

	h.hb.OrderProtocol = api.FinishOrderProtocol
	h.beat()

	manualOrder, err := p.CreateStartOrder(ctx, "", api.NewStartOrder{
		TaskID:    tail.TaskID,
		Host:      "origin40",
		Agent:     "codex",
		Launcher:  "herdr",
		StartMode: api.StartModeManual,
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, manualOrder.AuthorizationID, "")
	testassert.Eq(t, manualOrder.IntentDedupeKey, "")

	_, err = p.AcceptStartOrder(ctx, "", manualOrder.ID)
	testassert.NoErr(t, err)

	manualGrant, err := p.Claim(ctx, "", tail.TaskID, api.ClaimRequest{
		BranchMode:   "main-develop",
		ClientID:     "c-000000000040-origin",
		ExecutionID:  "exec-manual-codex",
		Owner:        "codex",
		StartOrderID: manualOrder.ID,
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, manualGrant.Claim.Owner, "codex")
}

func TestHandoffHeadReclaimRejectsConflictingBaseAndAllowsFrozenBase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	p := f.project("host-reclaim-base")

	ext := completeDeliveredExternalPrereq(t, f, p, "host-reclaim-base", "reclaim-ext")
	tail := makeHandoffTodo(t, p, "reclaim-tail", func(s string) string {
		return setSpecPrereqs(setSpecField(s, board.FieldIntegrationTarget, "v2"), ext.TaskID)
	})
	head := makeHandoffTodo(t, p, "reclaim-head", func(s string) string {
		return setSpecField(setSpecField(s, board.FieldIntegrationTarget, "v2"), board.FieldHandoffTo, tail.TaskID)
	})

	grant1, err := claimHeadWithBase(t, p, head.TaskID, "host-reclaim-base", "exec-reclaim-1", head.Revision, handoffBaseSHA1, []string{ext.TaskID}, "")
	testassert.NoErr(t, err)
	claim1 := claimOfGrant(grant1)
	_, err = p.Execution(ctx, "", head.TaskID, api.ExecutionUpdate{Action: api.ExecutionRollback, Reason: "launch failed"}, claim1)
	testassert.NoErr(t, err)

	beforeHead, err := p.Show(ctx, head.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, beforeHead.State, "todo")
	testassert.True(t, beforeHead.Revision > head.Revision)
	beforeHeadFreeze := mustMemberFreeze(t, p, head.TaskID)
	beforeTailFreeze := mustMemberFreeze(t, p, tail.TaskID)
	testassert.Eq(t, beforeHeadFreeze.HeadBaseCommit, handoffBaseSHA1)
	testassert.Eq(t, beforeTailFreeze.HeadBaseCommit, handoffBaseSHA1)

	_, err = claimHeadWithBase(t, p, head.TaskID, "host-reclaim-base", "exec-reclaim-conflict-b", beforeHead.Revision, handoffBaseSHA2, []string{ext.TaskID}, "")
	expectCode(t, err, api.CodeHandoffConflict)

	afterHead, err := p.Show(ctx, head.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, afterHead.State, "todo")
	testassert.Eq(t, afterHead.Revision, beforeHead.Revision)
	testassert.True(t, afterHead.Claim != nil && afterHead.Claim.Status == api.ClaimReleased && afterHead.Claim.Generation == grant1.Claim.Generation)
	testassert.DeepEq(t, mustMemberFreeze(t, p, head.TaskID), beforeHeadFreeze)
	testassert.DeepEq(t, mustMemberFreeze(t, p, tail.TaskID), beforeTailFreeze)

	grant2, err := claimHeadWithBase(t, p, head.TaskID, "host-reclaim-base", "exec-reclaim-match-a", beforeHead.Revision, handoffBaseSHA1, []string{ext.TaskID}, "")
	testassert.NoErr(t, err)
	testassert.Eq(t, grant2.Task.State, "working")
	testassert.Eq(t, grant2.Claim.Generation, grant1.Claim.Generation+1)
	testassert.Eq(t, mustMemberFreeze(t, p, head.TaskID).HeadBaseCommit, handoffBaseSHA1)
	testassert.Eq(t, mustMemberFreeze(t, p, tail.TaskID).HeadBaseCommit, handoffBaseSHA1)
}
