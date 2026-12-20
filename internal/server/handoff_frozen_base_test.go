package server_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/handoffproof"
	"github.com/dualface/kander/v2/internal/testassert"
)

func completeDeliveredExternalPrereq(t *testing.T, f *fixture, p *client.Project, hostID, slug string) api.Task {
	t.Helper()
	ctx := t.Context()
	member, grant := integrationTask(t, f, p, hostID, slug)
	c := claimOfGrant(grant)
	in := integrationInput(t, p, member, grant.Claim.ExecutionID, slug+"-int")
	ig, err := p.ClaimIntegration(ctx, "", in, c)
	testassert.NoErr(t, err)
	proof := client.Claim{Token: ig.Token, Generation: ig.Integration.Generation}
	obs, err := p.IntegrationObservation(ctx, ig.Integration.ID)
	testassert.NoErr(t, err)
	pushing, err := p.IntegrationAction(ctx, "", ig.Integration.ID, api.IntegrationCommand{
		Action: "pushing", ExpectedRevision: ig.Integration.Revision, ObservedTarget: in.ExpectedTarget, ObservationTicket: obs.Ticket,
	}, proof)
	testassert.NoErr(t, err)
	obs, err = p.IntegrationObservation(ctx, ig.Integration.ID)
	testassert.NoErr(t, err)
	_, err = p.IntegrationAction(ctx, "", ig.Integration.ID, api.IntegrationCommand{
		Action: "confirm", ExpectedRevision: pushing.Revision, ObservedTarget: in.Commit, ObservedAt: f.clock.now(),
		ObservationTicket: obs.Ticket, Edges: []api.IntegrationEdge{{Ancestor: in.Commit, Descendant: in.Commit}},
	}, proof)
	testassert.NoErr(t, err)
	_, err = p.RecordResiduals(ctx, "", grant.Task.TaskID, api.ResidualRecord{None: true}, &c)
	testassert.NoErr(t, err)
	done, err := p.Move(ctx, "", grant.Task.TaskID, api.Move{State: "done", Result: "completed"}, &c)
	testassert.NoErr(t, err)
	return done
}

func mustMemberFreeze(t *testing.T, p *client.Project, taskID string) board.HandoffChainFreeze {
	t.Helper()
	hv, err := p.TaskHandoff(t.Context(), taskID)
	testassert.NoErr(t, err)
	testassert.NotNil(t, hv.Freeze)
	return *hv.Freeze
}

func claimHeadWithBase(t *testing.T, p *client.Project, taskID, clientID, execID string, rev uint64, base string, prereqs []string, orderID string) (api.ClaimGrant, error) {
	t.Helper()
	req := api.ClaimRequest{
		BranchMode:       "main-develop",
		ClientID:         clientID,
		ExecutionID:      execID,
		Owner:            "claude",
		ExpectedRevision: rev,
		StartOrderID:     orderID,
		Start:            &api.StartInput{Session: "claude pending"},
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TaskRevision: rev,
			TargetBranch: "v2",
			BaseCommit:   base,
			VerifiedIDs:  prereqs,
		},
	}
	if orderID != "" {
		req.Launcher = "tmux"
	}
	return p.Claim(t.Context(), "", taskID, req)
}

func pinSharedHostKey(t *testing.T, dataDir, projectID, clientID string) ed25519.PrivateKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	testassert.NoErr(t, err)
	path := handoffproof.PublicKeyPath(dataDir, projectID, clientID)
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o700))
	testassert.NoErr(t, os.WriteFile(path, pub, 0o600))
	return priv
}

func signSharedClaim(projectID, clientID, taskID, key string, priv ed25519.PrivateKey, req api.ClaimRequest) api.ClaimRequest {
	req.SharedHostProof = ""
	subject := handoffproof.Subject{Project: projectID, Host: clientID, Task: taskID, Execution: req.ExecutionID}
	req.SharedHostProof = subject.Sign(priv, "claim", key, req)
	return req
}

func TestHandoffHeadReclaimWithOrderAndStartOrderRefusalPreservesSnapshot(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()

	clientID := "c-000000000051-origin"
	h := f.host(clientID, "origin51")
	h.hb.OrderProtocol = api.FinishOrderProtocol
	h.hb.Projects[0].Agents = []string{"claude"}
	h.hb.Projects[0].Launchers = []string{"tmux"}
	h.beat()
	p := f.project(clientID)

	ext := completeDeliveredExternalPrereq(t, f, p, clientID, "ord-base-ext")
	tail := makeHandoffTodo(t, p, "ord-base-tail", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecPrereqs(s, ext.TaskID)
	})
	head := makeHandoffTodo(t, p, "ord-base-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})

	grant1, err := p.Claim(ctx, "", head.TaskID, api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    clientID,
		ExecutionID: "exec-ord-base-1",
		Owner:       "claude",
		Start:       &api.StartInput{Session: "claude pending"},
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TaskRevision: head.Revision,
			TargetBranch: "v2",
			BaseCommit:   handoffBaseSHA1,
			VerifiedIDs:  []string{ext.TaskID},
		},
	})
	testassert.NoErr(t, err)
	claim1 := claimOfGrant(grant1)

	_, err = p.Execution(ctx, "", head.TaskID, api.ExecutionUpdate{
		Action: api.ExecutionRollback,
		Reason: "launch rolled back",
	}, claim1)
	testassert.NoErr(t, err)

	afterRollback, err := p.Show(ctx, head.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, afterRollback.State, "todo")
	beforeHeadFreeze := mustMemberFreeze(t, p, head.TaskID)
	beforeTailFreeze := mustMemberFreeze(t, p, tail.TaskID)

	_, err = p.CreateStartOrder(ctx, "", api.NewStartOrder{
		TaskID:    head.TaskID,
		Host:      "origin51",
		Agent:     "claude",
		Launcher:  "tmux",
		StartMode: api.StartModeManual,
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TaskRevision: afterRollback.Revision,
			TargetBranch: "v2",
			BaseCommit:   handoffBaseSHA2,
			VerifiedIDs:  []string{ext.TaskID},
		},
	})
	expectCode(t, err, api.CodeHandoffConflict)

	order, err := p.CreateStartOrder(ctx, "", api.NewStartOrder{
		TaskID:    head.TaskID,
		Host:      "origin51",
		Agent:     "claude",
		Launcher:  "tmux",
		StartMode: api.StartModeManual,
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TaskRevision: afterRollback.Revision,
			TargetBranch: "v2",
			BaseCommit:   handoffBaseSHA1,
			VerifiedIDs:  []string{ext.TaskID},
		},
	})
	testassert.NoErr(t, err)
	accepted, err := p.AcceptStartOrder(ctx, "", order.ID)
	testassert.NoErr(t, err)
	testassert.Eq(t, accepted.State, api.StartOrderAccepted)
	testassert.Eq(t, accepted.Generation, uint64(0))

	_, err = p.Claim(ctx, "", head.TaskID, api.ClaimRequest{
		BranchMode:       "main-develop",
		ClientID:         clientID,
		ExecutionID:      "exec-ord-base-conflict-b",
		Owner:            "claude",
		Launcher:         "tmux",
		StartOrderID:     order.ID,
		ExpectedRevision: afterRollback.Revision,
		Start:            &api.StartInput{Session: "claude pending"},
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TaskRevision: afterRollback.Revision,
			TargetBranch: "v2",
			BaseCommit:   handoffBaseSHA2,
			VerifiedIDs:  []string{ext.TaskID},
		},
	})
	expectCode(t, err, api.CodeHandoffConflict)

	shownAfterConflict, err := p.Show(ctx, head.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, shownAfterConflict.State, "todo")
	testassert.Eq(t, shownAfterConflict.Revision, afterRollback.Revision)
	testassert.True(t, shownAfterConflict.Claim != nil && shownAfterConflict.Claim.Status == api.ClaimReleased && shownAfterConflict.Claim.Generation == grant1.Claim.Generation)
	testassert.DeepEq(t, mustMemberFreeze(t, p, head.TaskID), beforeHeadFreeze)
	testassert.DeepEq(t, mustMemberFreeze(t, p, tail.TaskID), beforeTailFreeze)

	orderAfterConflict, err := p.StartOrder(ctx, order.ID)
	testassert.NoErr(t, err)
	testassert.Eq(t, orderAfterConflict.State, api.StartOrderAccepted)
	testassert.Eq(t, orderAfterConflict.Generation, uint64(0))

	grant2, err := p.Claim(ctx, "", head.TaskID, api.ClaimRequest{
		BranchMode:       "main-develop",
		ClientID:         clientID,
		ExecutionID:      "exec-ord-base-match-a",
		Owner:            "claude",
		Launcher:         "tmux",
		StartOrderID:     order.ID,
		ExpectedRevision: afterRollback.Revision,
		Start:            &api.StartInput{Session: "claude pending"},
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TaskRevision: afterRollback.Revision,
			TargetBranch: "v2",
			BaseCommit:   handoffBaseSHA1,
			VerifiedIDs:  []string{ext.TaskID},
		},
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, grant2.Task.State, "working")
	testassert.Eq(t, grant2.Claim.Generation, grant1.Claim.Generation+1)
	orderAfterGrant, err := p.StartOrder(ctx, order.ID)
	testassert.NoErr(t, err)
	testassert.Eq(t, orderAfterGrant.State, api.StartOrderAccepted)
	testassert.Eq(t, orderAfterGrant.Generation, grant2.Claim.Generation)
}

func TestHandoffHeadFrozenBaseNoProofAndSharedWorktreeRefusal(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()

	clientID := "c-000000000052-origin"
	p := f.project(clientID)
	priv := pinSharedHostKey(t, f.dir, p.ID(), clientID)

	tail := makeHandoffTodo(t, p, "noproof-tail", func(s string) string {
		return setSpecField(s, board.FieldIntegrationTarget, "v2")
	})
	head := makeHandoffTodo(t, p, "noproof-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
	})

	grant1, err := p.Claim(ctx, "", head.TaskID, api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    clientID,
		ExecutionID: "exec-noproof-1",
		Owner:       "claude",
		Start:       &api.StartInput{Session: "claude pending"},
	})
	testassert.NoErr(t, err)
	claim1 := claimOfGrant(grant1)
	testassert.Eq(t, mustMemberFreeze(t, p, head.TaskID).HeadBaseCommit, "")

	_, err = p.PublishDelivery(ctx, "", api.DeliveryEvidence{
		TaskID:       head.TaskID,
		Generation:   grant1.Claim.Generation,
		ExecutionID:  grant1.Claim.ExecutionID,
		CardRevision: grant1.Task.Revision,
		Remote:       "git@example.invalid:demo.git",
		Commit:       handoffBaseSHA1,
		Ref:          api.DeliveryRef(p.ID(), head.TaskID, grant1.Claim.Generation, handoffBaseSHA1),
		Purpose:      "baseline",
		ObservedAt:   f.clock.now(),
	}, claim1)
	testassert.NoErr(t, err)

	_, err = p.Execution(ctx, "", head.TaskID, api.ExecutionUpdate{
		Action: api.ExecutionRollback,
		Reason: "launch failed after baseline publish",
	}, claim1)
	testassert.NoErr(t, err)

	afterRollback, err := p.Show(ctx, head.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, afterRollback.State, "todo")
	frozenHead := mustMemberFreeze(t, p, head.TaskID)
	frozenTail := mustMemberFreeze(t, p, tail.TaskID)
	testassert.Eq(t, frozenHead.HeadBaseCommit, handoffBaseSHA1)
	testassert.Eq(t, frozenTail.HeadBaseCommit, handoffBaseSHA1)

	_, err = p.Claim(ctx, "", head.TaskID, api.ClaimRequest{
		BranchMode:       "main-develop",
		ClientID:         clientID,
		ExecutionID:      "exec-noproof-bad-base",
		Owner:            "claude",
		ExpectedRevision: afterRollback.Revision,
		Start:            &api.StartInput{Session: "claude pending"},
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TaskRevision: afterRollback.Revision,
			TargetBranch: "v2",
			BaseCommit:   handoffBaseSHA2,
		},
	})
	expectCode(t, err, api.CodeHandoffConflict)
	testassert.DeepEq(t, mustMemberFreeze(t, p, head.TaskID), frozenHead)
	testassert.DeepEq(t, mustMemberFreeze(t, p, tail.TaskID), frozenTail)

	dupKey := client.NewKey()
	dupSharedReq := signSharedClaim(p.ID(), clientID, head.TaskID, dupKey, priv, api.ClaimRequest{
		BranchMode:       "main-develop",
		ClientID:         clientID,
		ExecutionID:      "exec-shared-on-frozen",
		Owner:            "claude",
		ExpectedRevision: afterRollback.Revision,
		Start:            &api.StartInput{Session: "claude pending"},
		SharedWorktreeID: "wt-dup-on-frozen",
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TaskRevision: afterRollback.Revision,
			TargetBranch: "v2",
			BaseCommit:   handoffBaseSHA1,
		},
	})
	_, err = p.Claim(ctx, dupKey, head.TaskID, dupSharedReq)
	expectCode(t, err, api.CodeHandoffConflict)
	testassert.DeepEq(t, mustMemberFreeze(t, p, head.TaskID), frozenHead)
	testassert.DeepEq(t, mustMemberFreeze(t, p, tail.TaskID), frozenTail)

	grant2, err := p.Claim(ctx, "", head.TaskID, api.ClaimRequest{
		BranchMode:       "main-develop",
		ClientID:         clientID,
		ExecutionID:      "exec-noproof-reclaim-ok",
		Owner:            "claude",
		ExpectedRevision: afterRollback.Revision,
		Start:            &api.StartInput{Session: "claude pending"},
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, grant2.Task.State, "working")
	testassert.Eq(t, mustMemberFreeze(t, p, head.TaskID).HeadBaseCommit, handoffBaseSHA1)
	testassert.Eq(t, mustMemberFreeze(t, p, tail.TaskID).HeadBaseCommit, handoffBaseSHA1)
	claim2 := claimOfGrant(grant2)

	_, err = p.PublishDelivery(ctx, "", api.DeliveryEvidence{
		TaskID:       head.TaskID,
		Generation:   grant2.Claim.Generation,
		ExecutionID:  grant2.Claim.ExecutionID,
		CardRevision: grant2.Task.Revision,
		Remote:       "git@example.invalid:demo.git",
		Commit:       handoffBaseSHA2,
		Ref:          api.DeliveryRef(p.ID(), head.TaskID, grant2.Claim.Generation, handoffBaseSHA2),
		Purpose:      "baseline",
		ObservedAt:   f.clock.now(),
	}, claim2)
	expectCode(t, err, api.CodeHandoffConflict)

	_, err = p.PublishDelivery(ctx, "", api.DeliveryEvidence{
		TaskID:       head.TaskID,
		Generation:   grant2.Claim.Generation,
		ExecutionID:  grant2.Claim.ExecutionID,
		CardRevision: grant2.Task.Revision,
		Remote:       "git@example.invalid:demo.git",
		Commit:       handoffBaseSHA1,
		Ref:          api.DeliveryRef(p.ID(), head.TaskID, grant2.Claim.Generation, handoffBaseSHA1),
		Purpose:      "baseline",
		ObservedAt:   f.clock.now(),
	}, claim2)
	testassert.NoErr(t, err)

	sharedTail := makeHandoffTodo(t, p, "shared-dup-tail", func(s string) string {
		return setSpecField(s, board.FieldIntegrationTarget, "v2")
	})
	sharedHead := makeHandoffTodo(t, p, "shared-dup-head", func(s string) string {
		s = setSpecField(s, board.FieldIntegrationTarget, "v2")
		return setSpecField(s, board.FieldHandoffTo, sharedTail.TaskID)
	})
	firstSharedKey := client.NewKey()
	firstSharedReq := signSharedClaim(p.ID(), clientID, sharedHead.TaskID, firstSharedKey, priv, api.ClaimRequest{
		BranchMode:       "main-develop",
		ClientID:         clientID,
		ExecutionID:      "exec-shared-1",
		Owner:            "claude",
		ExpectedRevision: sharedHead.Revision,
		Start:            &api.StartInput{Session: "claude pending"},
		SharedWorktreeID: "wt-shared-1",
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TaskRevision: sharedHead.Revision,
			TargetBranch: "v2",
			BaseCommit:   handoffBaseSHA1,
		},
	})
	sharedGrant, err := p.Claim(ctx, firstSharedKey, sharedHead.TaskID, firstSharedReq)
	testassert.NoErr(t, err)
	testassert.Eq(t, sharedGrant.Task.SharedWorktreeID, "wt-shared-1")
	sharedClaim := claimOfGrant(sharedGrant)
	testassert.Eq(t, mustMemberFreeze(t, p, sharedHead.TaskID).WorktreeGeneration, sharedGrant.Claim.Generation)
	testassert.Eq(t, mustMemberFreeze(t, p, sharedHead.TaskID).HeadBaseCommit, handoffBaseSHA1)

	_, err = p.Execution(ctx, "", sharedHead.TaskID, api.ExecutionUpdate{
		Action: api.ExecutionRollback,
		Reason: "shared worktree cannot roll back",
	}, sharedClaim)
	expectCode(t, err, api.CodeHandoffConflict)

	secondSharedKey := client.NewKey()
	secondSharedReq := signSharedClaim(p.ID(), clientID, sharedHead.TaskID, secondSharedKey, priv, api.ClaimRequest{
		BranchMode:       "main-develop",
		ClientID:         clientID,
		ExecutionID:      "exec-shared-2",
		Owner:            "claude",
		ExpectedRevision: sharedGrant.Task.Revision,
		Start:            &api.StartInput{Session: "claude pending"},
		SharedWorktreeID: "wt-shared-2",
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TaskRevision: sharedGrant.Task.Revision,
			TargetBranch: "v2",
			BaseCommit:   handoffBaseSHA1,
		},
	})
	_, err = p.Claim(ctx, secondSharedKey, sharedHead.TaskID, secondSharedReq)
	expectCode(t, err, api.CodeHeldByOther)
}
