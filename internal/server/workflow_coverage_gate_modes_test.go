package server_test

var workflowSites = []workflowSite{

	{"http.go", `"POST " + task + "/move"`, 1, 0, map[string][]string{
		"move/transition": {`call p.move`},
	}},

	{"project.go", `move`, 13, 0, map[string][]string{
		"move/transition": {
			`req.State == "working" && from != "review" && !(from == "working" && req.Authorization.DispatchID != "")`,
			`!replayed`,
			`call tx.MoveEntry`,
		},
		"move/release": {
			`claimedState(from)`,
			`!claimedState(req.State)`,
			`claimed && !claimedState(req.State)`,
			`call p.holderDecisionTx`,
			`call p.supersedeOrdersTx`,
		},
		"move/dispatch": {
			`from == "done" && req.State == "done" && req.Authorization.DispatchID != ""`,
			`else`,
			`snap.Entry.State != "done"`,
			`from == "review" && req.State == "working" && req.Authorization.DispatchID == ""`,
			`req.Authorization.DispatchID == ""`,
			`req.Authorization.DispatchID != ""`,
			`call p.stageCompletedProposal`,
			`call p.refuseBareMoveOfProposal`,
		},
		"move/delivery": {`req.State == "done"`, `call p.guardDeliveryMove`},
		"move/recovery": {
			`err != nil || t.State != req.State || req.ExpectedRevision == nil || t.Revision <= *req.ExpectedRevision`,
			`req.State == "todo" && !allowMoveAppliedToTodo(t, true)`,
		},
	}},

	{"handoff_delivery.go", `guardDeliveryMove`, 4, 0, map[string][]string{
		"move/delivery": {
			`p.info.Remote == "" && (req.State == "done" || req.State == "review")`,
			`else`,
			`frozen || req.Handoff != nil`,
			`p.info.Remote != "" && from == "working" && req.State == "review"`,
			`p.info.Remote != "" && req.State == "done" && from != "done"`,
			`call p.deliveryGuard`, `call p.completionIntegration`, `call p.stageHandoffCompletion`,
		},
	}},
	{"http.go", `"POST " + task + "/requests"`, 1, 0, map[string][]string{
		"requests/create": {`s.groupsRetired && (req.Dispatch != nil || req.Kind == api.RequestWrapUp)`, `call p.createRequest`},
	}},

	{"http.go", `"POST " + task + "/requests/{request}/answer"`, 1, 0, map[string][]string{
		"requests/answer": {`call p.answerRequest`},
	}},

	{"requests.go", `requestKinds`, 0, 0, map[string][]string{
		"requests/fix":     {`api.RequestFix`},
		"requests/sync":    {`api.RequestSync`},
		"requests/wrap-up": {`api.RequestWrapUp`},
		"requests/review":  {`api.RequestReview`},
		"requests/stop":    {`api.RequestStop`},
		"requests/note":    {`api.RequestNote`},
	}},

	{"requests.go", `checkRequestShape`, 0, 0, map[string][]string{
		"requests/create": {
			`switch`,
			`case !slices.Contains(requestKinds, input.Kind)`,
			`case !api.ValidIdentity(input.FromClient)`,
			`case strings.TrimSpace(input.Message) == ""`,
			`case len(input.Message) > api.MaxRequestMessage`,
		},
		"requests/note": {`case input.Kind == api.RequestNote && input.Dispatch != nil`},
		"requests/wrap-up": {
			`case input.Kind == api.RequestWrapUp && (input.Dispatch == nil || input.Dispatch.Kind != "wrap-up")`,
		},
	}},

	{"requests.go", `createRequest`, 8, 1, map[string][]string{
		"requests/create": {
			`err != nil || len(raw) > 512<<10`,
			`!newRequestKernel(frame, nil).step(create)`,
			`!facts.held || !facts.active`,
			`err != nil || taken`,
			`call checkRequestShape`,
			`call p.requestWrite`,
		},
		"requests/deadline": {
			`input.AcceptWithin != 0 && (input.Dispatch == nil || input.AcceptWithin <= 0 || input.AcceptWithin > api.DurationOf(24*time.Hour) || !input.Dispatch.CreatedAt.IsZero() || !input.Dispatch.ConfirmBy.IsZero())`,
			`dispatch != nil && input.AcceptWithin != 0`,
		},
		"requests/proposal": {
			`input.Dispatch != nil`,
			`input.Dispatch.Message != input.Message`,
			`!newRequestKernel(frame, nil).accepts(frame.bindEvent(input.Dispatch.TaskID == normalized, input.CardRevision))`,
			`input.Dispatch != nil`,
			`!slot.step(serverproposal.Admit{})`,
			`!slot.accepts(serverproposal.Repeat{})`,
			`!newRequestKernel(oldFrame, &old).accepts(oldFrame.recreateEvent(facts, input.TargetGeneration, same))`,
			`input.Dispatch.Kind == "fix"`,
		},
		"collab/create": {`call frame.createEvent`},
		"collab/bind":   {`call frame.bindEvent`},
		"collab/slot": {
			`call newProposalSlot`,
			`call oldFrame.recreateEvent`,
		},
		"collab/fix": {`call checkFixProposal`},
	}},

	{"requests.go", `answerRequest`, 6, 0, map[string][]string{
		"requests/answer": {
			`!slices.Contains([]string{api.RequestAccepted, api.RequestDone, api.RequestRejected}, answer.Status) || !api.ValidIdentity(requestID)`,
			`!found`,
			`switch`,
			`case k.step(same)`,
			`case k.step(change)`,
			`case leaseBad`,
			`case expectedBad`,
			`call p.requireHolderTx`,
			`call p.requestWrite`,
		},
		"requests/accept": {
			`firstAcceptance && !leaseBad && !expectedBad && window`,
			`case firstAcceptance && !window`,
			`case firstAcceptance && card != request.CardRevision`,
			`require firstAcceptance := request.Dispatch != nil && request.Status == api.RequestOpen && answer.Status == api.RequestAccepted`,
			`require window := request.Dispatch == nil || request.Dispatch.ConfirmBy.IsZero() || now.Before(request.Dispatch.ConfirmBy)`,
		},
		"collab/answer": {`call frame.answerEvents`},
	}},

	{"requests.go", `stageSupersedeRequests`, 2, 0, map[string][]string{
		"collab/supersede": {
			`range requests`,
			`!newRequestKernel(frame, &request).step(frame.supersedeEvent())`,
			`call frame.supersedeEvent`,
			`call p.putServiceJSON`,
		},
	}},

	{"integration.go", `"POST " + base + "/claim"`, 1, 0, map[string][]string{
		"integrations/claim/lease": {
			`len(input.Members) > api.RosterPartLimit`,
			`call p.claimIntegration`,
		},
	}},

	{"integration.go", `claimIntegration`, 7, 1, map[string][]string{
		"integrations/claim/lease": {
			`id != api.IntegrationID(input.TargetRef) || !api.ValidIdentity(h.clientID)`,
			`p.info.Remote == ""`,
			`!k.step(decision.event())`,
			`switch`,
			`found`,
			`call p.stageIntegration`,
		},
		"integrations/claim/guard": {
			`ticket && guardErr == nil`,
			`!k.accepts(serverintegration.ClaimGuard{Ticket: ticket, Actor: guardErr == nil, Facts: ticket && guardErr == nil && factsErr == nil})`,
			`case !ticket`,
			`len(input.Members) > api.RosterPartLimit && input.GroupID != ""`,
			`case guardErr != nil`,
			`call p.integrationFacts`,
		},
	}},

	{"integration_kernel.go", `integrationPurposes`, 0, 0, map[string][]string{
		"integrations/claim/initialize": {`"initialize": serverintegration.PurposeInitialize`},
		"integrations/claim/assemble":   {`"assemble": serverintegration.PurposeAssemble`},
		"integrations/claim/deliver":    {`"deliver": serverintegration.PurposeDeliver`},
	}},

	{"integration_validation.go", `integrationActorTx`, 0, 0, map[string][]string{
		"integrations/claim/actor": {
			`input.GroupID != ""`,
			`call p.requireHolderTx`,
			`call p.requireGroupTx`,
		},
	}},

	{"integration_validation.go", `integrationFacts`, 9, 0, map[string][]string{
		"integrations/claim/deliver": {
			`input.GroupID != ""`,
			`range input.Members`,
			`board.TaskGroupFrom(snapshot.Text) != input.GroupID`,
			`found && input.GroupID == ""`, `call p.checkHandoffIntegration`,
			`!workflow.Allows(memberdelivery.SameVersion{Bound: binds, Revision: snapshot.Revision == member.Revision, Generation: claim.Generation == member.Generation})`,
			`purpose == memberdelivery.PurposeDeliver`,
			`switch next.Action`,
			`case memberdelivery.ActionSkip`,
			`case memberdelivery.ActionUnexpectedInit`,
			`case memberdelivery.ActionUnexpectedExcluded`,
			`case memberdelivery.ActionWrongTarget`,
			`case memberdelivery.ActionMissingDelivery`,
			`!workflow.Allows(memberdelivery.ContributorStanding{InReview: snapshot.Entry.State == "review", Standing: standing})`,
			`!delivery.MatchesContribution(member.DeliveryCommit, claim.ExecutionID, member.Generation)`,
			`!workflow.Allows(memberdelivery.SufficientDeliveries{Initialize: input.Purpose == "initialize", HasContributor: len(deliveries) > 0})`,
			`!integrationEdgesMatch(input, edges, deliveries)`,
			`call integrationIDs`,
			`call memberdelivery.Step`,
		},
	}},

	{"integration_validation.go", `integrationIDs`, 2, 0, map[string][]string{
		"integrations/claim/lease": {
			`!api.IntegrationTarget(input.TargetRef) || !api.CommitSHA(input.BaseCommit) || !api.CommitSHA(input.Commit) || input.ExpectedTarget != "" && !api.CommitSHA(input.ExpectedTarget) || !api.ValidIdentity(input.ExecutionID) || !api.ValidIdentity(input.ActorExecutionID) || strings.TrimSpace(input.Decision) == "" || len(input.Members) == 0`,
			`!known`,
			`input.GroupID != "" && !board.ValidTaskGroup(input.GroupID)`,
			`range input.Members`,
			`len(slices.Compact(slices.Clone(ids))) != len(ids)`,
			`!workflow.Allows(memberdelivery.Topology{Grouped: input.GroupID != "", Single: len(ids) == 1})`,
		},
		"integrations/claim/deliver": {
			`!workflow.Allows(memberdelivery.TargetScope{Deliver: input.Purpose == "deliver", Grouped: input.GroupID != "", GroupTarget: strings.HasPrefix(input.TargetRef, "refs/heads/group/"), OwnBranch: input.TargetRef == "refs/heads/group/"+input.GroupID})`,
			`input.Purpose == "deliver"`,
		},
		"integrations/claim/initialize": {
			`!workflow.Allows(memberdelivery.BaseBinding{Initialize: input.Purpose == "initialize", Expected: input.ExpectedTarget != "", BaseMatchesExpected: input.BaseCommit == input.ExpectedTarget, Anchor: input.Commit == input.BaseCommit, ExpectedMatchesAnchor: input.ExpectedTarget == input.Commit})`,
			`input.Purpose == "initialize"`,
		},
	}},

	{"http.go", `"POST " + task + "/takeover"`, 1, 0, map[string][]string{
		"takeover/replace": {`call p.takeover`},
	}},

	{"project.go", `takeover`, 18, 0, map[string][]string{
		"takeover/replace": {
			`strings.TrimSpace(req.Decision) == ""`,
			`req.StartOrderID != ""`,
			`!claimedState(t.State)`,
			`req.ExpectedRevision == 0 || req.ExpectedRevision != t.Revision`,
			`switch`,
			`refusal == nil && previous.Generation != req.ExpectedGeneration`,
			`refusal == nil && !fresh`,
			`req.ExpectedGeneration != previous.Generation`,
			`!k.step(serverclaim.Takeover{Expected: expected, Fresh: fresh, Restart: restart, G: hg, Tg: htg})`,
			`refusal == nil`,
			`board.MetadataFrom(snapshot.Text, "DISPATCH_ID") != "" && req.Dispatch == nil`,
			`!p.validObservationTicket(r.TaskID, req.ExpectedRevision, previous.Generation, req.ObservationTicket)`,
			`err != nil || !found || r.ExecutionID != req.ExecutionID || r.Generation != req.ExpectedGeneration+1`,
			`call tx.BeginTakeoverEntry`,
			`call p.validObservationTicket`,
		},
		"takeover/restart": {
			`ownedRestart`,
			`case h.token == ""`,
			`case h.clientID != previous.ClientID`,
			`case herr != nil`,
			`case hg != k.state.Gen || htg != k.state.Gen`,
			`case !evidence`,
			`ownedRestart`,
			`require ownedRestart := serverclaim.Valid(k.state, k.params)`,
		},
		"takeover/start": {
			`req.Start != nil`,
			`call tx.BindExecutionCursor`,
		},
		"collab/supersede": {`call p.stageSupersedeRequests`},
	}},

	{"http.go", `"POST " + task + "/claim"`, 1, 0, map[string][]string{
		"claim/reserve": {`call p.claim`},
	}},

	{"project.go", `claim`, 11, 0, map[string][]string{
		"claim/reserve": {
			`!k.step(serverclaim.Claim{Fresh: fresh})`,
			`claimedState(entry.State)`,
			`found`,
			`else`,
			`board.TaskGroupFrom(snap.Text) == ""`,
			`req.ExpectedRevision != 0 && req.ExpectedRevision != snap.Revision`,
			`snap.Entry.State != "todo"`,
			`else`,
			`call tx.MoveEntry`,
			`call p.claimOrdersTx`,
		},
		"claim/start": {
			`req.Start != nil`,
			`req.Start != nil`,
			`req.Start != nil`,
			`call tx.BeginTaskStartEntry`,
		},
		"claim/replay": {
			`err != nil || !found || r.ExecutionID != req.ExecutionID || r.Status == api.ClaimReleased`,
			`err != nil || !claimedState(t.State)`,
		},
	}},

	{"groups.go", `"POST " + base + "/claim"`, 1, 0, map[string][]string{
		"groups/claim/new": {`call p.claimGroup`},
	}},

	{"group_leases.go", `claimGroup`, 11, 0, map[string][]string{
		"groups/claim/new": {
			`!api.ValidIdentity(input.ExecutionID) || !api.ValidIdentity(client) || input.Request.GroupID != group`,
			`!found`,
			`out.err == nil && out.status == http.StatusOK`,
			`call p.groupClaim`,
			`call tx.ClaimCoordinatorFull`,
		},
		"groups/claim/reuse": {
			`!reuse`,
			`!reuse`,
			`else`,
		},
		"groups/claim/takeover": {
			`found`,
		},
	}},

	{"group_lease_kernel.go", `groupClaim`, 0, 0, map[string][]string{
		"groups/claim/reuse": {
			`!c.step(claim)`,
			`call c.claimError`,
		},
	}},

	{"group_lease_kernel.go", `claimError`, 0, 0, map[string][]string{
		"groups/claim/reuse": {
			`switch`,
			`case sameExec && !sameClient`,
			`case sameExec && c.record.Status == api.ClaimReleased`,
			`case sameExec && c.record.Status != api.ClaimActive`,
			`case sameExec`,
		},
		"groups/claim/takeover": {
			`case valid`,
			`case c.record.Generation != input.ExpectedGeneration || c.record.Generation == ^uint64(0)`,
		},
	}},

	{"groups.go", `"POST " + base + "/observation"`, 0, 0, map[string][]string{
		"groups/observation/record": {`call p.observeGroup`},
	}},

	{"group_observation.go", `observeGroup`, 1, 0, map[string][]string{
		"groups/observation/record": {
			`!checkObservationInput(observation)`,
			`call p.updateGroupLease`,
			`call liveReceipt`,
		},
		"groups/observation/stopped": {
			`observation.Status == "stopped"`,
			`require observeGroupEvent(observation.Status == "stopped")`,
			`require claim.Status = api.ClaimLost`,
		},
	}},

	{"receipt_kernel.go", `checkObservationInput`, 0, 0, map[string][]string{
		"groups/observation/record": {
			`call serverreceipt.Step`,
			`require StatusValid: slices.Contains([]string{"alive", "stopped", "unknown"}, in.Status)`,
		},
	}},

	{"group_observation.go", `updateGroupLease`, 5, 0, map[string][]string{
		"groups/observation/record": {
			`!c.step(event)`,
			`emit`,
			`call p.stageReceiptAtTx`,
		},
	}},

	{"reviews.go", `reviewRoutes`, 4, 1, map[string][]string{
		"reviews/plan": {
			`route "POST " + base + "/plan"`,
			`call tx.CreateReviewPlanFull`,
		},
		"reviews/aggregate": {
			`route "POST " + base + "/batches/{batch}/aggregate"`,
			`call tx.PublishReviewDisposition`,
		},
		"reviews/close": {
			`route "POST " + base + "/close"`,
			`call tx.CloseReviewBatchFull`,
		},
		"reviews/read": {
			`route "GET " + base + "/batches/{batch}/view"`,
			`route "GET " + base + "/progress/{task}"`,
			`call rd.ReadReviewBatchView`,
			`call rd.ReviewTaskProgress`,
		},
	}},

	{"reviews.go", `reviewWriteChecked`, 19, 0, map[string][]string{
		"reviews/authority": {
			`range ids`,
			`claimedState(snapshot.Entry.State)`,
			`else`,
			`h.basis != nil`,
			`else`,
			`len(authorityIDs) > 1`,
			`range tx.ChangedTaskIDs()`,
			`else`,
			`h.basis != nil && claimedState(snapshot.Entry.State)`,
			`else`,
			`!slices.ContainsFunc(h.basis.members, func(member api.PublicationMember) bool {
	return member.TaskID == id
})`,
			`claimedState(snapshot.Entry.State)`,
			`scopeOk`,
			`resBody == nil`,
			`resBody != nil`,
			`else`,
			`h.basis != nil`,
			`emit`,
			`else`,
			`call p.requireHoldersTx`,
			`call p.coordinatorAuthority`,
		},
		"reviews/publication": {
			`h.publication != ""`,
			`publicationIsPublished(&existing)`,
			`h.publication != ""`,
			`publicationIsPublished(&value)`,
			`replayedPublished`,
			`publication != nil && claimedState(snapshot.Entry.State)`,
			`!confirmed`,
			`publication == nil`,
			`publication != nil`,
			`call p.validatePublication`,
			`call p.commitPublication`,
		},
	}},

	{"reviews.go", `reviewStaticResult`, 0, 0, map[string][]string{
		"reviews/static-result": {
			`type value := request.(type)`,
			`case board.ReviewPlan`,
			`case board.ReviewPlanExtension`,
			`case board.ReviewBatchAdvance`,
			`case board.ReviewAssignment`,
			`case ReviewDispositionSubmission`,
			`case board.ReviewInterpretation`,
			`case board.LegacyFindingMap`,
			`case board.ReviewAbandonRequest`,
		},
	}},

	{"review_actions.go", `"POST " + base + "/actions/{action}"`, 12, 1, map[string][]string{
		"reviews/actions": {
			`switch action`,
			`case "resolution-facts"`,
			`case "resolve-batch"`,
			`case "extend-plan"`,
			`request.Batch != nil`,
			`request.Batch == nil`,
			`case "advance"`,
			`batch.PlanID == ""`,
			`case "assign"`,
			`case "disposition"`,
			`case "interpret"`,
			`case "abandon"`,
			`case "map-legacy"`,
			`default`,
			`call p.resolveReview`,
			`call tx.ExtendReviewPlanFull`,
			`call tx.AdvanceReviewBatchFull`,
		},
	}},

	{"review_runtime.go", `"POST " + base + "/prepare"`, 11, 0, map[string][]string{
		"reviews/prepare": {
			`err != nil || len(hash) != 32 || len(secret) != 64 || request.WriterHash != tokenHash(secret) || !api.ValidIdentity(client)`,
			`lookupErr != nil`,
			`exists`,
			`err == nil && b.PlanID != ""`,
			`err != nil || exists`,
			`err != nil || ok`,
			`found`,
			`old.ClientID != client || old.Hash != writer.Hash`,
			`range request.Input.TaskIDs`,
			`!standing`,
			`else`,
			`call tx.CheckHandoffReviewInput`,
			`call tx.PrepareReviewRunFull`,
		},
		"reviews/retry": {
			`found`,
			`err != nil || !found`,
			`writer.PrepareDigest != prepareIdentityDigest(request, existing.KanderVersion)`,
			`call rd.LookupReviewRun`,
		},
	}},

	{"review_evidence.go", `"POST /api/v1/projects/{project}/reviews/members"`, 1, 0, map[string][]string{
		"reviews/members": {`call rd.ReviewRemainingMembers`},
	}},

	{"review_runtime.go", `"POST " + base + "/{run}/{action}"`, 15, 0, map[string][]string{
		"reviews/runtime": {
			`!board.ValidReviewID(id)`,
			`action == "publish"`,
			`action == "finalize"`,
			`len(run.TaskIDs) > 0`,
			`snapErr == nil`,
			`switch action`,
			`case "update"`,
			`!reflect.DeepEqual(run.ReviewInput, incoming.ReviewInput) || !slices.Contains([]string{"prepared", "launching", "running", "collecting", "cleaning"}, incoming.Phase) || !slices.Contains([]string{"not_started", "unknown", "started"}, incoming.LaunchStatus)`,
			`case "artifact"`,
			`err != nil || board.ReviewDigest(request.Data) != request.Digest`,
			`case "finalize"`,
			`!reflect.DeepEqual(run.ReviewInput, request.Run.ReviewInput)`,
			`range request.Files`,
			`duplicate || board.ReviewDigest(file.Data) != file.Digest`,
			`range []string{"output.raw", "stdout.log", "error.log"}`,
			`!ok`,
			`!slices.Contains([]string{"not_started", "started", "unknown"}, run.LaunchStatus) || !slices.Contains([]string{"ok", "failed", "not_started", "interrupted"}, run.ExecutionStatus)`,
			`default`,
			`call tx.PublishReviewRunFull`,
			`call tx.FinalizeUploadedReview`,
		},
	}},

	{"publications.go", `publicationRoutes`, 10, 0, map[string][]string{
		"publications/inline": {
			`route "GET " + base + "/{publication}"`,
			`route "POST " + base`,
			`e == nil`,
			`len(request.Members) > api.RosterPartLimit`,
			`else`,
			`else`,
			`else`,
			`call p.preparePublication`,
			`call p.compactedPublicationRunsTx`,
		},
		"publications/roster": {
			`request.Roster != nil`,
			`peer < 8 || len(request.Members) != 0`,
			`call p.readPublicationRoster`,
		},
		"publications/confirm": {
			`route "POST " + base + "/{publication}/confirm"`,
			`range value.Members`,
			`value.Members[i].TaskID == request.TaskID`,
			`!ok`,
			`!publicationIsPrepared(&value) || !digestMatch`,
			`claim.Generation != request.Generation`,
			`!claimedState(snap.Entry.State)`,
			`cause == nil`,
			`range value.Members`,
			`m.TaskID == request.TaskID`,
			`!claimedState(mSnap.Entry.State) || !standing`,
			`cause == nil`,
			`!ok`,
			`cause != nil`,
			`call p.stepPublication`,
		},
		"publications/repeat": {
			`st.Approved && !ev.SameApproval`,
			`st.Approved && ev.SameApproval`,
			`value.Approvals == nil`,
		},
	}},

	{"publications.go", `preparePublication`, 7, 1, map[string][]string{
		"publications/prepare": {
			`!rosterOk`,
			`pre.RosterOk`,
			`!api.ValidIdentity(request.ID) || !strings.HasPrefix(request.Operation, "review-") || len(request.Members) == 0 || len(request.Payload) == 0`,
			`else`,
			`pre.RosterOk && pre.Valid`,
			`range request.Members`,
			`!api.ValidIdentity(member.TaskID) || seen[member.TaskID] || member.Revision == 0 || member.Generation == 0`,
			`!api.IsCode(err, api.CodeNotFound)`,
			`range request.Members`,
			`!claimedState(snapshot.Entry.State) || !standing`,
			`call p.decidePrepareNew`,
			`call p.decidePrepareRetry`,
		},
	}},

	{"publication_roster.go", `publicationRosterRoute`, 1, 0, map[string][]string{
		"publications/roster": {
			`route "POST " + base + "/{publication}/roster-parts"`,
			`peer < 8`,
			`call p.storePublicationPart`,
		},
	}},

	{"publication_roster.go", `storePublicationPart`, 10, 0, map[string][]string{
		"publications/roster": {
			`!rosterAllows(rosterassembly.PublicationPage{Size: sizeOK, InRange: part.Index < part.Count, Last: part.Index+1 == part.Count, Full: len(part.Members) == api.RosterPartLimit})`,
			`found`,
			`!rosterAllows(rosterassembly.Repeat{Stored: found, Identical: old.PublicationRosterBinding == part.PublicationRosterBinding && old.Index == part.Index && slices.Equal(old.Members, part.Members)})`,
			`range part.Members`,
			`!api.ValidIdentity(m.TaskID) || m.Generation == 0 || m.Revision == 0`,
			`range part.Members`,
			`!standing`,
			`call checkRosterPartCount`,
			`call p.checkRosterProjectQuotaTx`,
		},
	}},

	{"integration_roster.go", `storeIntegrationPart`, 13, 0, map[string][]string{
		"integrations/roster": {
			`!rosterAllows(size) || part.Index >= part.Count || !api.ValidIdentity(part.ExecutionID) || !api.ValidIdentity(part.ActorExecutionID)`,
			`actor.ExecutionID != part.ActorExecutionID`,
			`found`,
			`else`,
			`!rosterAllows(rosterassembly.SameSubject{Group: head.Group == part.GroupID, Client: head.Client == h.clientID, Actor: head.Actor == actor.ExecutionID, Execution: head.Execution == part.ExecutionID, Generation: head.Generation == actor.Generation, Count: head.Count == part.Count})`,
			`part.Index < head.Next`,
			`partFound`,
			`!rosterAllows(rosterassembly.Repeat{Stored: partFound, Identical: slices.Equal(old.Members, part.Members) && slices.Equal(old.Edges, part.Edges)})`,
			`range part.Members`,
			`member.TaskID <= last`,
			`!rosterAllows(rosterassembly.Append{NextIndex: part.Index == head.Next, InRange: part.Index < head.Count, Ordered: ordered})`,
			`call checkRosterPartCount`,
			`call p.checkRosterProjectQuotaTx`,
		},
	}},

	{"publication_roster.go", `readPublicationRoster`, 4, 0, map[string][]string{
		"publications/roster": {
			`range binding.Count`,
			`!found`,
			`!rosterAllows(rosterassembly.PartBinding{Index: part.Index == i, Count: part.Count == binding.Count, Subject: part.Digest == binding.Digest})`,
			`!rosterAllows(rosterassembly.Material{Digest: digest == binding.Digest})`,
		},
	}},

	{"http.go", `"POST /api/v1/projects"`, 2, 0, map[string][]string{
		"projects/create": {
			`created`,
			`call s.register`,
		},
	}},

	{"server.go", `register`, 5, 0, map[string][]string{
		"projects/create": {
			`!remoteValid`,
			`!localValid || !modeValid || (modeLocal && !hasLocal)`,
			`!nameValid`,
			`s.closing.Load()`,
			`call s.decideRegisterNew`,
			`call s.writeRegistry`,
			`require modeValid := req.Mode == "" || req.Mode == "local"`,
			`require modeLocal := req.Mode == "local"`,
		},
		"projects/existing": {
			`ok`,
			`u != nil && u.info.Name == req.Name`,
			`ok`,
			`other != nil`,
			`call s.bindRepository`,
		},
	}},

	{"repository_binding.go", `bindRepository`, 4, 0, map[string][]string{
		"projects/existing": {
			`switch next.LastAction`,
			`default`,
			`call p.decideRegisterExisting`,
		},
		"projects/origin": {`case projectbinding.RegActionBindOrigin`},
		"projects/local": {
			`!p.bindingIsBound() && (req.Mode == "local" || req.Remote == "") && req.Local != ""`,
			`case projectbinding.RegActionBindLocal`,
		},
	}},

	{"binding.go", `bindingRoutes`, 1, 0, map[string][]string{
		"binding/update": {
			`route "POST /api/v1/projects/{project}/binding"`,
			`call p.rebind`,
		},
	}},

	{"binding.go", `rebind`, 3, 0, map[string][]string{
		"binding/update": {
			`!api.ValidIdentity(clientID) || (!api.IsLocalRemote(req.Remote) && !api.SafeGitRemote(req.Remote))`,
			`p.bindingIsBroken()`,
			`req.ExpectedRemote == p.info.Remote && p.bindingIsBound() && req.Remote != p.info.Remote`,
			`call p.bindingBlockers`,
			`call p.decideRebindCheck`,
			`call p.writeBinding`,
		},
		"binding/noop": {
			`req.Remote == p.info.Remote`,
			`range records`,
			`r.Void != ""`,
			`p.decideBindingApplied(r, voided[r.Attempt], r.Receipt == wantReceipt)`,
			`call p.decideRebindNoop`,
		},
	}},

	{"binding.go", `writeBinding`, 5, 0, map[string][]string{
		"binding/persist": {
			`!ok`,
			`call p.appendBindingAudit`,
			`call p.server.writeRegistry`,
			`call p.voidBinding`,
		},
	}},

	{"admin.go", `"POST /api/v1/server/import"`, 0, 0, map[string][]string{
		"import/local": {`require s.importRoute`},
	}},

	{"http.go", `"POST " + api.ImportUploadRoute`, 0, 0, map[string][]string{
		"import/upload": {`require s.importUploadRoute`},
	}},

	{"import_stream.go", `importRoute`, 1, 0, map[string][]string{
		"import/local": {
			`!s.administrator(r)`,
			`!filepath.IsAbs(req.From)`,
			`call s.importV1Board`,
		},
		"import/stream": {
			`!strings.Contains(r.Header.Get("Accept"), api.ImportStreamType)`,
			`call s.streamImport`,
		},
	}},

	{"import_upload.go", `importUploadRoute`, 0, 0, map[string][]string{
		"import/upload": {
			`!api.ValidProjectName(name)`,
			`mediaType != api.ImportUploadType`,
			`call s.handleImportUpload`,
		},
	}},

	{"import_upload.go", `handleImportUpload`, 15, 0, map[string][]string{
		"import/upload": {
			`!received && r.ProtoMajor == 1`,
			`errors.As(err, &refused)`,
			`r.ContentLength > limits.wireBytes()`,
			`s.closing.Load()`,
			`case s.uploadSlots <- struct{}{}`,
			`default`,
			`!stopShutdown()`,
			`m.Project != name`,
			`range board.States`,
			`!ok`,
			`call receiveUpload`,
			`call s.importPreparedSource`,
		},
		"import/stream": {
			`strings.Contains(r.Header.Get("Accept"), api.ImportStreamType)`,
			`call s.streamImport`,
		},
	}},

	{"migrate.go", `importPreparedSource`, 31, 0, map[string][]string{
		"import/stage": {
			`!api.ValidProjectName(req.Project)`,
			`req.Remote != "" && !api.SafeGitRemote(req.Remote)`,
			`existsErr == nil`,
			`!api.IsCode(existsErr, api.CodeNotFound)`,
			`else`,
			`lockedProj != p`,
			`errors.As(err, &be) && be.Code == "board.transaction_pending"`,
			`ctx.Err() != nil`,
			`!uploaded`,
			`else`,
			`s.groupsRetired`,
			`range snap.Cards`,
			`range card.Documents`,
			`strings.HasPrefix(name, "dispatches/")`,
			`range snap.SharedFiles`,
			`ok && (group == serviceGroup || group == "00000000-dispatch-group" || board.ValidTaskGroup(group) && !strings.HasPrefix(group, "00000000-"))`,
			`uploaded && upload.digest != "" && len(snap.Remnants) == 0`,
			`ctx == nil || ctx.Value(eventOriginKey{}) == nil`,
			`range plan.addedCards`,
			`rev == 0`,
			`range slices.Sorted(maps.Keys(card.Documents))`,
			`docPath == "spec.md"`,
			`range slices.Sorted(maps.Keys(snap.SharedFiles))`,
			`!plan.copyRecords[key]`,
			`!ok`,
			`len(check.Blocking) > 0`,
			`range check.Blocking`,
			`range check.Warnings`,
			`range snap.Remnants`,
			`txErr != nil`,
			`s.closing.Load()`,
			`plan.merge`,
			`uploaded`,
			`call board.ReadV1Directory`,
			`call planSQLiteImport`,
		},
		"import/replay": {
			`previous.Snapshot != ""`,
			`uploaded && previous.Source != displaySource`,
			`range result.Warnings`,
			`repeated`,
			`call p.readImportRecordTx`,
		},
	}},

	{"admin.go", `"POST /api/v1/server/gc"`, 0, 0, map[string][]string{
		"server/gc/admit": {`require s.gcRoute`},
	}},

	{"gc.go", `gcRoute`, 3, 0, map[string][]string{
		"server/gc/admit": {
			`!s.administrator(r)`,
			`req.Project != ""`,
			`!s.gcBusy.CompareAndSwap(false, true)`,
			`s.closing.Load()`,
			`s.gcReported != nil`,
			`call validGC`,
		},
		"server/gc/disconnect": {
			`case report := <-done`,
			`case <-r.Context().Done()`,
			`require run.run(s.shutdown, o)`,
		},
	}},

	{"gc.go", `validGC`, 0, 0, map[string][]string{
		"server/gc/preview": {
			`req.Project != "" && !api.ValidProjectName(req.Project)`,
			`req.Project != "" && !known(req.Project)`,
			`err != nil || olderThan < command.MinRetention`,
			`req.LogKeep < command.MinLogKeep`,
			`require dryRun: req.DryRun`,
		},
	}},

	{"gc.go", `run`, 3, 0, map[string][]string{
		"server/gc/projects": {
			`range g.targets`,
			`else`,
			`o.project == "" && ctx.Err() == nil`,
			`call g.runProject`,
			`call g.pruneEvents`,
			`call servicectl.TrimLog`,
		},
	}},

	{"residuals.go", `registerResidualRoutes`, 7, 0, map[string][]string{
		"residuals/record": {
			`route "PUT " + task + "/residuals"`,
			`call p.recordResiduals`,
		},
		"residuals/read": {
			`route "GET " + residualsRoute`,
			`route "GET " + residualsRoute + "/{item}"`,
			`call rd.ListResiduals`,
			`call rd.ReadResidual`,
		},
		"residuals/triage": {
			`range []string{api.ResidualAuthorAgent, api.ResidualAuthorHuman, api.ResidualAuthorLeader}`,
			`route "POST " + residualsRoute + "/triage/" + kind`,
			`call tx.TriageResiduals`,
		},
		"residuals/accept": {
			`range []string{api.ResidualAuthorHuman, api.ResidualAuthorLeader}`,
			`route "POST " + residualsRoute + "/accept/" + kind`,
			`call tx.AcceptResidualProposals`,
		},
	}},

	{"residuals.go", `recordResiduals`, 7, 0, map[string][]string{
		"residuals/record": {`call tx.RecordResiduals`},
	}},

	{"http.go", `"POST " + task + "/execution"`, 1, 0, map[string][]string{
		"execution/confirm/order": {`call p.execution`},
	}},

	{"execution.go", `execution`, 19, 1, map[string][]string{
		"execution/confirm/order": {
			`switch u.Action`,
			`case api.ExecutionRelease`,
			`case api.ExecutionRollback`,
			`u.Action == api.ExecutionConfirm || u.Action == api.ExecutionAdopt`,
			`u.Action == api.ExecutionRelease`,
			`u.Presence != nil`,
			`u.Action == api.ExecutionRollback`,
			`u.Action == api.ExecutionRollback || u.Action == api.ExecutionRelease || u.Action == api.ExecutionAdopt`,
			`err != nil`,
			`else`,
			`ok && freeze.WorktreeGeneration != 0`,
			`u.Action == api.ExecutionRollback`,
			`claim.ExecutorEvidence || claim.LaunchRevision == 0 || current.Revision != claim.LaunchRevision`,
			`u.Action == api.ExecutionAdopt || u.Action == api.ExecutionWorkspace || u.Action == api.ExecutionRelease`,
			`(u.Action == api.ExecutionAdopt || u.Action == api.ExecutionRelease) && !p.validObservationTicket(id, u.ExpectedRevision, claim.Generation, u.ObservationTicket)`,
			`switch u.Action`,
			`case api.ExecutionConfirm`,
			`case api.ExecutionRollback`,
			`case api.ExecutionRelease`,
			`switch u.Action`,
			`case api.ExecutionRelease`,
			`u.ExpectedRevision == 0 || strings.TrimSpace(u.Decision) == "" || u.Presence == nil || u.Presence.Status != "stopped"`,
			`err != nil || found`,
			`case api.ExecutionWorkspace`,
			`err != nil`,
			`p.info.Remote == "" || u.ExpectedRevision == 0 || !valid`,
			`case api.ExecutionUnresolve`,
			`case api.ExecutionAdopt`,
			`u.ExpectedRevision == 0 || strings.TrimSpace(u.Decision) == "" || u.Presence == nil || u.Presence.Status != "alive" || u.Presence.ObservedAt.IsZero()`,
			`case api.ExecutionWindow`,
			`case api.ExecutionSession`,
			`case api.ExecutionRollback`,
			`claim.OriginalText == ""`,
			`default`,
			`clearCursor`,
			`call p.confirmOrdersTx`,
		},
		"execution/confirm/session": {
			`case api.ExecutionConfirm`,
			`u.SessionBefore != "" || u.SessionAfter != ""`,
			`else`,
			`call tx.ConfirmTaskStartEntry`,
			`call tx.ConfirmTaskStartSessionEntry`,
		},
	}},

	{"http.go", `"POST " + task + "/confirm"`, 0, 0, map[string][]string{
		"execution/confirm/caller": {`require confirmRequest`},
	}},

	{"confirm.go", `confirmRequest`, 2, 0, map[string][]string{
		"execution/confirm/caller": {
			`!checkConfirmHTTPGuard(true, req.ExpectedRevision != 0, true)`,
			`!checkConfirmHTTPGuard(err == nil, true, true)`,
			`!checkConfirmHTTPGuard(true, true, strings.TrimSpace(actor) != "")`,
			`hooked`,
			`call p.confirm`,
		},
	}},

	{"confirm.go", `confirm`, 3, 0, map[string][]string{
		"execution/confirm/commit": {
			`call tx.ConfirmRequest`,
		},
	}},

	{"requests.go", `sameRequestedDispatch`, 0, 0, map[string][]string{
		"requests/proposal": {`input.AcceptWithin != 0`},
	}},

	{"requests.go", `checkFixProposal`, 0, 0, map[string][]string{
		"collab/fix": {`require (*board.Tx).CheckDispatchFixProposal`},
	}},
}
