package server_test

import (
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

type claimLauncherSnapshot struct {
	task   api.Task
	auths  api.StartAuthorizationList
	order  api.StartOrder
	freeze *board.HandoffChainFreeze
	intent *board.SuccessorStartIntent
}

func captureClaimLauncherSnapshot(t *testing.T, p *client.Project, taskID, orderID string, checkFreeze, checkIntent bool) claimLauncherSnapshot {
	t.Helper()
	ctx := t.Context()
	task, err := p.Show(ctx, taskID)
	testassert.NoErr(t, err)
	auths, err := p.StartAuthorizations(ctx, taskID, "")
	testassert.NoErr(t, err)
	order, err := p.StartOrder(ctx, orderID)
	testassert.NoErr(t, err)
	snap := claimLauncherSnapshot{task: task, auths: auths, order: order}
	if checkFreeze {
		hv, err := p.TaskHandoff(ctx, taskID)
		testassert.NoErr(t, err)
		snap.freeze = hv.Freeze
	}
	if checkIntent {
		intents, err := p.HandoffIntents(ctx, taskID, "")
		testassert.NoErr(t, err)
		testassert.Eq(t, len(intents.Intents), 1)
		cp := intents.Intents[0]
		snap.intent = &cp
	}
	return snap
}

func assertClaimLauncherUnchanged(t *testing.T, before, after claimLauncherSnapshot) {
	t.Helper()
	testassert.Eq(t, after.task.State, "todo")
	testassert.Eq(t, after.task.Revision, before.task.Revision)
	testassert.DeepEq(t, after.task.Claim, before.task.Claim)
	testassert.DeepEq(t, after.auths, before.auths)
	testassert.Eq(t, after.order.State, api.StartOrderAccepted)
	testassert.Eq(t, after.order.Generation, uint64(0))
	testassert.DeepEq(t, after.order, before.order)
	testassert.DeepEq(t, after.freeze, before.freeze)
	testassert.DeepEq(t, after.intent, before.intent)
}

func TestHandoffAutoOrderLauncherConstraintsNonScheduled(t *testing.T) {
	t.Parallel()
	type testCase struct {
		name           string
		role           string
		authLauncher   string
		orderLauncher  string
		wantOmitCode   string
	}
	cases := []testCase{
		{name: "standalone/auth-constrained", role: "standalone", authLauncher: "tmux", orderLauncher: "", wantOmitCode: api.CodeForbidden},
		{name: "standalone/order-only-constrained", role: "standalone", authLauncher: "", orderLauncher: "tmux", wantOmitCode: api.CodeHandoffConflict},
		{name: "head/auth-constrained", role: "head", authLauncher: "tmux", orderLauncher: "", wantOmitCode: api.CodeForbidden},
		{name: "head/order-only-constrained", role: "head", authLauncher: "", orderLauncher: "tmux", wantOmitCode: api.CodeHandoffConflict},
		{name: "successor/auth-constrained", role: "successor", authLauncher: "tmux", orderLauncher: "", wantOmitCode: api.CodeForbidden},
		{name: "successor/order-only-constrained", role: "successor", authLauncher: "", orderLauncher: "tmux", wantOmitCode: api.CodeHandoffConflict},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			ctx := t.Context()

			clientID := "c-000000000061-origin"
			hostName := "origin61"
			h := f.host(clientID, hostName)
			h.hb.OrderProtocol = api.FinishOrderProtocol
			h.hb.Projects[0].Agents = []string{"claude"}
			h.hb.Projects[0].Launchers = []string{"tmux", "herdr"}
			h.beat()
			p := f.project(clientID)

			var target api.Task
			var orderReq api.NewStartOrder
			checkFreeze := tc.role == "head"
			checkIntent := tc.role == "successor"

			switch tc.role {
			case "standalone":
				target = makeHandoffTodo(t, p, "solo-lc", func(s string) string {
					return setSpecField(s, board.FieldIntegrationTarget, "v2")
				})
				auth, err := p.CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
					Scope:          board.AuthorizationScopeSingleCard,
					Source:         board.AuthorizationSourceUser,
					DecisionRef:    "DEC-SOLO-LC",
					TargetHost:     hostName,
					TargetClientID: clientID,
					Agent:          "claude",
					Launcher:       tc.authLauncher,
					Cards: []board.AuthorizedCardBinding{
						{TaskID: target.TaskID, ContractDigest: board.ContractDigest(target.Text), IntegrationTarget: "v2"},
					},
				})
				testassert.NoErr(t, err)
				orderReq = api.NewStartOrder{
					TaskID:          target.TaskID,
					Host:            hostName,
					Agent:           "claude",
					Launcher:        tc.orderLauncher,
					StartMode:       api.StartModeAutoAdvance,
					AuthorizationID: auth.ID,
				}
			case "head":
				tail := makeHandoffTodo(t, p, "head-lc-tail", func(s string) string {
					return setSpecField(s, board.FieldIntegrationTarget, "v2")
				})
				target = makeHandoffTodo(t, p, "head-lc", func(s string) string {
					s = setSpecField(s, board.FieldIntegrationTarget, "v2")
					return setSpecField(s, board.FieldHandoffTo, tail.TaskID)
				})
				auth, err := p.CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
					Scope:          board.AuthorizationScopeChain,
					Source:         board.AuthorizationSourceUser,
					DecisionRef:    "DEC-HEAD-LC",
					TargetHost:     hostName,
					TargetClientID: clientID,
					Agent:          "claude",
					Launcher:       tc.authLauncher,
					Cards: []board.AuthorizedCardBinding{
						{TaskID: target.TaskID, ContractDigest: board.ContractDigest(target.Text), IntegrationTarget: "v2"},
						{TaskID: tail.TaskID, ContractDigest: board.ContractDigest(tail.Text), IntegrationTarget: "v2"},
					},
				})
				testassert.NoErr(t, err)
				orderReq = api.NewStartOrder{
					TaskID:          target.TaskID,
					Host:            hostName,
					Agent:           "claude",
					Launcher:        tc.orderLauncher,
					StartMode:       api.StartModeAutoAdvance,
					AuthorizationID: auth.ID,
				}
			case "successor":
				target = makeHandoffTodo(t, p, "succ-lc-tail", func(s string) string {
					return setSpecField(s, board.FieldIntegrationTarget, "v2")
				})
				head := makeHandoffTodo(t, p, "succ-lc-head", func(s string) string {
					s = setSpecField(s, board.FieldIntegrationTarget, "v2")
					return setSpecField(s, board.FieldHandoffTo, target.TaskID)
				})
				auth, err := p.CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
					Scope:          board.AuthorizationScopeChain,
					Source:         board.AuthorizationSourceUser,
					DecisionRef:    "DEC-SUCC-LC",
					TargetHost:     hostName,
					TargetClientID: clientID,
					Agent:          "claude",
					Launcher:       tc.authLauncher,
					Cards: []board.AuthorizedCardBinding{
						{TaskID: head.TaskID, ContractDigest: board.ContractDigest(head.Text), IntegrationTarget: "v2"},
						{TaskID: target.TaskID, ContractDigest: board.ContractDigest(target.Text), IntegrationTarget: "v2"},
					},
				})
				testassert.NoErr(t, err)
				headGrant, err := claim(t, p, head.TaskID, clientID)
				testassert.NoErr(t, err)
				headClaim := claimOfGrant(headGrant)
				hoRes, err := p.CommitHandoff(ctx, "", head.TaskID, api.HandoffCommitRequest{
					ToTaskID:       target.TaskID,
					HeadBaseCommit: handoffBaseSHA1,
					HandoffCommit:  handoffHeadSHA1,
					WorktreeID:     "wt-succ-lc",
					HostClientID:   clientID,
				}, headClaim)
				testassert.NoErr(t, err)
				testassert.NotNil(t, hoRes.Intent)
				_, err = p.ConfirmHandoffStopWriteWithToken(ctx, "", head.TaskID, api.HandoffStopWriteRequest{
					ToTaskID:       target.TaskID,
					FromGeneration: headGrant.Claim.Generation,
					HandoffCommit:  handoffHeadSHA1,
					WorktreeID:     "wt-succ-lc",
				}, hoRes.StopWriteToken)
				testassert.NoErr(t, err)
				orderReq = api.NewStartOrder{
					TaskID:          target.TaskID,
					Host:            hostName,
					Agent:           "claude",
					Launcher:        tc.orderLauncher,
					StartMode:       api.StartModeAutoAdvance,
					AuthorizationID: auth.ID,
					IntentDedupeKey: hoRes.Intent.DedupeKey,
				}
			}

			order, err := p.CreateStartOrder(ctx, "", orderReq)
			testassert.NoErr(t, err)
			testassert.Eq(t, order.ScheduleAttempt, 0)
			testassert.Eq(t, order.Launcher, "tmux")
			_, err = p.AcceptStartOrder(ctx, "", order.ID)
			testassert.NoErr(t, err)

			before := captureClaimLauncherSnapshot(t, p, target.TaskID, order.ID, checkFreeze, checkIntent)
			if checkFreeze {
				testassert.True(t, before.freeze == nil)
			}
			if checkIntent {
				testassert.Eq(t, before.intent.Status, board.IntentOrdered)
				testassert.Eq(t, before.intent.ClaimGeneration, uint64(0))
			}

			_, err = p.Claim(ctx, "", target.TaskID, api.ClaimRequest{
				BranchMode:       "main-develop",
				ClientID:         clientID,
				ExecutionID:      "exec-omit-launcher",
				Owner:            "claude",
				ExpectedRevision: before.task.Revision,
				StartOrderID:     order.ID,
				Start:            &api.StartInput{Session: "claude pending"},
			})
			expectCode(t, err, tc.wantOmitCode)
			afterOmit := captureClaimLauncherSnapshot(t, p, target.TaskID, order.ID, checkFreeze, checkIntent)
			assertClaimLauncherUnchanged(t, before, afterOmit)

			_, err = p.Claim(ctx, "", target.TaskID, api.ClaimRequest{
				BranchMode:       "main-develop",
				ClientID:         clientID,
				ExecutionID:      "exec-wrong-launcher",
				Owner:            "claude",
				Launcher:         "herdr",
				ExpectedRevision: before.task.Revision,
				StartOrderID:     order.ID,
				Start:            &api.StartInput{Session: "claude pending"},
			})
			expectCode(t, err, api.CodeHandoffConflict)
			afterWrong := captureClaimLauncherSnapshot(t, p, target.TaskID, order.ID, checkFreeze, checkIntent)
			assertClaimLauncherUnchanged(t, before, afterWrong)

			grant, err := p.Claim(ctx, "", target.TaskID, api.ClaimRequest{
				BranchMode:       "main-develop",
				ClientID:         clientID,
				ExecutionID:      "exec-match-launcher",
				Owner:            "claude",
				Launcher:         "tmux",
				ExpectedRevision: before.task.Revision,
				StartOrderID:     order.ID,
				Start:            &api.StartInput{Session: "claude pending"},
			})
			testassert.NoErr(t, err)
			testassert.Eq(t, grant.Task.State, "working")
			testassert.Eq(t, grant.Claim.Generation, uint64(1))
			afterOK := captureClaimLauncherSnapshot(t, p, target.TaskID, order.ID, checkFreeze, checkIntent)
			testassert.Eq(t, afterOK.order.Generation, grant.Claim.Generation)
			if checkFreeze {
				testassert.NotNil(t, afterOK.freeze)
			}
			if checkIntent {
				testassert.Eq(t, afterOK.intent.Status, board.IntentClaimed)
				testassert.Eq(t, afterOK.intent.ClaimGeneration, grant.Claim.Generation)
			}
		})
	}
}

func TestHandoffAutoOrderLauncherControlsAndScheduledStrictness(t *testing.T) {
	t.Parallel()

	t.Run("manual-order-allows-omitted-and-rejects-mismatch", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		ctx := t.Context()
		clientID := "c-000000000062-manual"
		h := f.host(clientID, "manual62")
		h.hb.OrderProtocol = api.FinishOrderProtocol
		h.hb.Projects[0].Agents = []string{"claude"}
		h.hb.Projects[0].Launchers = []string{"tmux", "herdr"}
		h.beat()
		p := f.project(clientID)

		card := makeHandoffTodo(t, p, "manual-lc", func(s string) string {
			return setSpecField(s, board.FieldIntegrationTarget, "v2")
		})
		order, err := p.CreateStartOrder(ctx, "", api.NewStartOrder{
			TaskID:    card.TaskID,
			Host:      "manual62",
			Agent:     "claude",
			Launcher:  "herdr",
			StartMode: api.StartModeManual,
		})
		testassert.NoErr(t, err)
		_, err = p.AcceptStartOrder(ctx, "", order.ID)
		testassert.NoErr(t, err)

		before := captureClaimLauncherSnapshot(t, p, card.TaskID, order.ID, false, false)
		_, err = p.Claim(ctx, "", card.TaskID, api.ClaimRequest{
			BranchMode:       "main-develop",
			ClientID:         clientID,
			ExecutionID:      "exec-manual-mismatch",
			Owner:            "claude",
			Launcher:         "tmux",
			ExpectedRevision: before.task.Revision,
			StartOrderID:     order.ID,
			Start:            &api.StartInput{Session: "claude pending"},
		})
		expectCode(t, err, api.CodeHandoffConflict)
		assertClaimLauncherUnchanged(t, before, captureClaimLauncherSnapshot(t, p, card.TaskID, order.ID, false, false))

		grant, err := p.Claim(ctx, "", card.TaskID, api.ClaimRequest{
			BranchMode:       "main-develop",
			ClientID:         clientID,
			ExecutionID:      "exec-manual-omit",
			Owner:            "claude",
			ExpectedRevision: before.task.Revision,
			StartOrderID:     order.ID,
			Start:            &api.StartInput{Session: "claude pending"},
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, grant.Task.State, "working")
	})

	t.Run("unconstrained-auto-order-allows-omitted-launcher", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		ctx := t.Context()
		clientID := "c-000000000063-unconstrained"
		h := f.host(clientID, "free63")
		h.hb.OrderProtocol = api.FinishOrderProtocol
		h.hb.Projects[0].Agents = []string{"claude"}
		h.hb.Projects[0].Launchers = []string{"tmux", "herdr"}
		h.beat()
		p := f.project(clientID)

		card := makeHandoffTodo(t, p, "free-lc", func(s string) string {
			return setSpecField(s, board.FieldIntegrationTarget, "v2")
		})
		auth, err := p.CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
			Scope:          board.AuthorizationScopeSingleCard,
			Source:         board.AuthorizationSourceUser,
			DecisionRef:    "DEC-FREE-LC",
			TargetHost:     "free63",
			TargetClientID: clientID,
			Agent:          "claude",
			Cards: []board.AuthorizedCardBinding{
				{TaskID: card.TaskID, ContractDigest: board.ContractDigest(card.Text), IntegrationTarget: "v2"},
			},
		})
		testassert.NoErr(t, err)
		order, err := p.CreateStartOrder(ctx, "", api.NewStartOrder{
			TaskID:          card.TaskID,
			Host:            "free63",
			Agent:           "claude",
			StartMode:       api.StartModeAutoAdvance,
			AuthorizationID: auth.ID,
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, order.Launcher, "")
		_, err = p.AcceptStartOrder(ctx, "", order.ID)
		testassert.NoErr(t, err)

		grant, err := p.Claim(ctx, "", card.TaskID, api.ClaimRequest{
			BranchMode:       "main-develop",
			ClientID:         clientID,
			ExecutionID:      "exec-free-omit",
			Owner:            "claude",
			ExpectedRevision: card.Revision,
			StartOrderID:     order.ID,
			Start:            &api.StartInput{Session: "claude pending"},
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, grant.Task.State, "working")
	})

	t.Run("downgraded-host-precedes-omitted-launcher-rejection", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t)
		ctx := t.Context()
		clientID := "c-000000000064-downgrade"
		h := f.host(clientID, "down64")
		h.hb.OrderProtocol = api.FinishOrderProtocol
		h.hb.Projects[0].Agents = []string{"claude"}
		h.hb.Projects[0].Launchers = []string{"tmux", "herdr"}
		h.beat()
		p := f.project(clientID)

		card := makeHandoffTodo(t, p, "down-lc", func(s string) string {
			return setSpecField(s, board.FieldIntegrationTarget, "v2")
		})
		auth, err := p.CreateStartAuthorization(ctx, "", api.NewStartAuthorization{
			Scope:          board.AuthorizationScopeSingleCard,
			Source:         board.AuthorizationSourceUser,
			DecisionRef:    "DEC-DOWN-LC",
			TargetHost:     "down64",
			TargetClientID: clientID,
			Agent:          "claude",
			Launcher:       "tmux",
			Cards: []board.AuthorizedCardBinding{
				{TaskID: card.TaskID, ContractDigest: board.ContractDigest(card.Text), IntegrationTarget: "v2"},
			},
		})
		testassert.NoErr(t, err)
		order, err := p.CreateStartOrder(ctx, "", api.NewStartOrder{
			TaskID:          card.TaskID,
			Host:            "down64",
			StartMode:       api.StartModeAutoAdvance,
			AuthorizationID: auth.ID,
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, order.Launcher, "tmux")
		_, err = p.AcceptStartOrder(ctx, "", order.ID)
		testassert.NoErr(t, err)

		before := captureClaimLauncherSnapshot(t, p, card.TaskID, order.ID, false, false)
		h.hb.OrderProtocol = api.PrerequisiteStartOrderProtocol
		h.beat()

		_, err = p.Claim(ctx, "", card.TaskID, api.ClaimRequest{
			BranchMode:       "main-develop",
			ClientID:         clientID,
			ExecutionID:      "exec-downgraded-omit",
			Owner:            "claude",
			ExpectedRevision: before.task.Revision,
			StartOrderID:     order.ID,
			Start:            &api.StartInput{Session: "claude pending"},
		})
		expectCode(t, err, api.CodeHostUnsupported)
		assertClaimLauncherUnchanged(t, before, captureClaimLauncherSnapshot(t, p, card.TaskID, order.ID, false, false))

		h.hb.OrderProtocol = api.FinishOrderProtocol
		h.beat()

		_, err = p.Claim(ctx, "", card.TaskID, api.ClaimRequest{
			BranchMode:       "main-develop",
			ClientID:         clientID,
			ExecutionID:      "exec-restored-omit",
			Owner:            "claude",
			ExpectedRevision: before.task.Revision,
			StartOrderID:     order.ID,
			Start:            &api.StartInput{Session: "claude pending"},
		})
		expectCode(t, err, api.CodeForbidden)
		assertClaimLauncherUnchanged(t, before, captureClaimLauncherSnapshot(t, p, card.TaskID, order.ID, false, false))

		grant, err := p.Claim(ctx, "", card.TaskID, api.ClaimRequest{
			BranchMode:       "main-develop",
			ClientID:         clientID,
			ExecutionID:      "exec-restored-match",
			Owner:            "claude",
			Launcher:         "tmux",
			ExpectedRevision: before.task.Revision,
			StartOrderID:     order.ID,
			Start:            &api.StartInput{Session: "claude pending"},
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, grant.Task.State, "working")
	})

	t.Run("scheduled-order-keeps-strict-launcher-checks", func(t *testing.T) {
		t.Parallel()
		for _, authLauncher := range []string{"tmux", ""} {
			name := "unconstrained"
			if authLauncher != "" {
				name = "constrained"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				f := newFixture(t)
				ctx := t.Context()
				p, h := f.project("node-id"), f.host("node-id", "node")
				h.hb.Projects[0].Agents = []string{"claude"}
				h.hb.Projects[0].Launchers = []string{"tmux", "herdr"}
				h.beat()

				task := todoTask(t, p, "sched-lc-"+name)
				req := scheduleRequest(t, p, task)
				req.Agent = "claude"
				req.Launcher = authLauncher
				auth, err := p.CreateStartAuthorization(ctx, "", req)
				testassert.NoErr(t, err)
				testassert.Eq(t, len(h.beat().Checks), 1)

				orderReq := scheduledOrder(auth.ID, task.TaskID, 1)
				orderReq.Agent = "claude"
				orderReq.Launcher = authLauncher
				order, err := p.CreateStartOrder(ctx, "", orderReq)
				testassert.NoErr(t, err)
				testassert.Eq(t, order.ScheduleAttempt, 1)
				_, err = p.AcceptStartOrder(ctx, "", order.ID)
				testassert.NoErr(t, err)

				before := captureClaimLauncherSnapshot(t, p, task.TaskID, order.ID, false, false)

				_, err = p.Claim(ctx, "", task.TaskID, api.ClaimRequest{
					BranchMode:       "main-develop",
					ClientID:         "node-id",
					ExecutionID:      "exec-sched-omit",
					Owner:            "claude",
					ExpectedRevision: before.task.Revision,
					StartOrderID:     order.ID,
					Start:            &api.StartInput{Session: "claude pending"},
				})
				expectCode(t, err, api.CodeStartOrderRefused)
				assertClaimLauncherUnchanged(t, before, captureClaimLauncherSnapshot(t, p, task.TaskID, order.ID, false, false))

				if authLauncher != "" {
					_, err = p.Claim(ctx, "", task.TaskID, api.ClaimRequest{
						BranchMode:       "main-develop",
						ClientID:         "node-id",
						ExecutionID:      "exec-sched-wrong",
						Owner:            "claude",
						Launcher:         "herdr",
						ExpectedRevision: before.task.Revision,
						StartOrderID:     order.ID,
						Start:            &api.StartInput{Session: "claude pending"},
					})
					expectCode(t, err, api.CodeHandoffConflict)
					assertClaimLauncherUnchanged(t, before, captureClaimLauncherSnapshot(t, p, task.TaskID, order.ID, false, false))
				}

				grant, err := p.Claim(ctx, "", task.TaskID, api.ClaimRequest{
					BranchMode:       "main-develop",
					ClientID:         "node-id",
					ExecutionID:      "exec-sched-ok",
					Owner:            "claude",
					Launcher:         "tmux",
					ExpectedRevision: before.task.Revision,
					StartOrderID:     order.ID,
					Start:            &api.StartInput{Session: "claude pending", Window: "tmux:$1:@1:%1"},
				})
				testassert.NoErr(t, err)
				testassert.Eq(t, grant.Task.State, "working")
				testassert.Eq(t, grant.Claim.Generation, uint64(1))
				testassert.Eq(t, orderState(t, p, order.ID).Generation, grant.Claim.Generation)
			})
		}
	})
}
