package server_test

var workflowEffectPaths = map[string][]string{
	"http.go \"POST \" + task + \"/move\"": {"call p.move @ after 1 / return p.move(scopeOf(r), r.PathValue(\"task\"), req, holderOf(r))"},

	"handoff_delivery.go guardDeliveryMove": {
		"call p.deliveryGuard @ after 1 / if p.info.Remote != \"\" && from == \"working\" && req.State == \"review\" / init err != nil / err := p.deliveryGuard(tx, id, req.DeliveryCommit, h)",
		"call p.completionIntegration @ after 2 / if p.info.Remote != \"\" && req.State == \"done\" && from != \"done\" / receipt, err := p.completionIntegration(tx, id, h.generation)",
		"call p.stageHandoffCompletion @ after 2 / if p.info.Remote != \"\" && req.State == \"done\" && from != \"done\" / after 1 / init err != nil / err := p.stageHandoffCompletion(tx, snap, claim, req, receipt)",
	},
	"project.go move": {
		"call p.holderDecisionTx @ after 2 / callback p.writeTx / after 2 / if claimedState(from) / after 1 / r, found, err := p.holderDecisionTx(&tx.ReadTx, entry.TaskID, h, true, event)",
		"call p.supersedeOrdersTx @ after 2 / callback p.writeTx / after 3 / if claimed && !claimedState(req.State) / init err != nil / orders, err = p.supersedeOrdersTx(&tx.ReadTx, claim, \"a move to \"+req.State)",
		"call p.refuseBareMoveOfProposal @ after 2 / callback p.writeTx / after 4 / else from == \"done\" && req.State == \"done\" && req.Authorization.DispatchID != \"\" / after 1 / if from == \"review\" && req.State == \"working\" && req.Authorization.DispatchID == \"\" / init err != nil / err := p.refuseBareMoveOfProposal(tx, entry.TaskID, claim)",
		"call p.guardDeliveryMove @ after 2 / callback p.writeTx / after 4 / else from == \"done\" && req.State == \"done\" && req.Authorization.DispatchID != \"\" / after 2 / init err != nil / err := p.guardDeliveryMove(tx, snap, claim, req, h)",
		"call tx.MoveEntry @ after 2 / callback p.writeTx / after 6 / init err != nil / _, err := tx.MoveEntry(entry, req.State, board.MoveOptions{Replayed: &replayed, ServiceCompletion: true, ResidualActivation: p.residualActivation, Result: req.Result, Reason: req.Reason, Decision: req.Decision, DuplicateOf: req.DuplicateOf, ExpectedRevision: req.ExpectedRevision, Authorization: req.Authorization, DeliveryCommit: businessCommit, Disposition: req.Disposition})",
		"call p.stageCompletedProposal @ after 2 / callback p.writeTx / after 7 / callback p.commitTaskWrite / if req.Authorization.DispatchID != \"\" / after 1 / if req.State == \"done\" / init err != nil / err := p.stageCompletedProposal(tx, id, d)",
	},
	"http.go \"POST \" + task + \"/requests\"": {"call p.createRequest @ after 2 / return p.createRequest(scopeOf(r), r.PathValue(\"task\"), req)"},

	"http.go \"POST \" + task + \"/requests/{request}/answer\"": {"call p.answerRequest @ after 1 / return p.answerRequest(scopeOf(r), r.PathValue(\"task\"), r.PathValue(\"request\"), req, holderOf(r))"},

	"requests.go createRequest": {
		"call checkRequestShape @ init err != nil / err := checkRequestShape(input)",
		"call p.requestWrite @ after 4 / return p.requestWrite(scope, \"request:\"+normalized, normalized, input, <callback>, http.StatusCreated)",
		"call frame.bindEvent @ after 4 / callback p.requestWrite / after 1 / if input.Dispatch != nil / after 1 / guard !newRequestKernel(frame, nil).accepts(frame.bindEvent(input.Dispatch.TaskID == normalized, input.CardRevision)) / frame.bindEvent(input.Dispatch.TaskID == normalized, input.CardRevision)",
		"call frame.createEvent @ after 4 / callback p.requestWrite / after 4 / create := frame.createEvent(facts, input.TargetGeneration, input.Dispatch != nil, input.CardRevision)",
		"call newProposalSlot @ after 4 / callback p.requestWrite / after 6 / if input.Dispatch != nil / after 1 / init !slot.step(serverproposal.Admit{}) / slot := newProposalSlot(len(found))",
		"call oldFrame.recreateEvent @ after 4 / callback p.requestWrite / after 6 / if input.Dispatch != nil / after 1 / if !slot.step(serverproposal.Admit{}) / after 1 / guard !newRequestKernel(oldFrame, &old).accepts(oldFrame.recreateEvent(facts, input.TargetGeneration, same)) / oldFrame.recreateEvent(facts, input.TargetGeneration, same)",
		"call checkFixProposal @ after 4 / callback p.requestWrite / after 6 / if input.Dispatch != nil / after 2 / if input.Dispatch.Kind == \"fix\" / init err != nil / err := checkFixProposal(tx, *input.Dispatch)",
	},
	"requests.go answerRequest": {
		"call p.requestWrite @ after 3 / return p.requestWrite(scope, \"answer:\"+normalized+\":\"+requestID, normalized, answer, <callback>, http.StatusOK)",
		"call p.requireHolderTx @ after 3 / callback p.requestWrite / claim, err := p.requireHolderTx(&tx.ReadTx, normalized, h)",
		"require firstAcceptance := request.Dispatch != nil && request.Status == api.RequestOpen && answer.Status == api.RequestAccepted @ after 3 / callback p.requestWrite / after 3 / firstAcceptance := request.Dispatch != nil && request.Status == api.RequestOpen && answer.Status == api.RequestAccepted",
		"require window := request.Dispatch == nil || request.Dispatch.ConfirmBy.IsZero() || now.Before(request.Dispatch.ConfirmBy) @ after 3 / callback p.requestWrite / after 3 / window := request.Dispatch == nil || request.Dispatch.ConfirmBy.IsZero() || now.Before(request.Dispatch.ConfirmBy)",
		"call frame.answerEvents @ after 3 / callback p.requestWrite / after 4 / same, change := frame.answerEvents(answerFacts{answer: answer, request: request, window: window, claim: claim.Generation, cardRevision: card})",
	},
	"requests.go stageSupersedeRequests": {
		"call frame.supersedeEvent @ after 1 / range requests / guard !newRequestKernel(frame, &request).step(frame.supersedeEvent()) / frame.supersedeEvent()",
		"call p.putServiceJSON @ after 1 / range requests / after 1 / init err != nil / err := p.putServiceJSON(tx, requestName(task, request.ID), request)",
	},
	"integration.go \"POST \" + base + \"/claim\"": {"call p.claimIntegration @ after 2 / return p.claimIntegration(scopeOf(r), r.PathValue(\"integration\"), input, holderOf(r))"},

	"integration.go claimIntegration": {
		"call p.integrationFacts @ after 4 / callback p.idempotentChecked / callback p.writeTx / after 3 / if ticket && guardErr == nil / factsErr = p.integrationFacts(tx, input, true)",
		"call p.stageIntegration @ after 4 / callback p.idempotentChecked / callback p.writeTx / after 6 / init err != nil / err := p.stageIntegration(tx, old, next)",
	},
	"integration_validation.go integrationActorTx": {"call p.requireGroupTx @ if input.GroupID != \"\" / return p.requireGroupTx(r, input.GroupID, h)", "call p.requireHolderTx @ after 1 / return p.requireHolderTx(r, input.Members[0].TaskID, h)"},

	"integration_validation.go integrationFacts": {
		"call integrationIDs @ ids, err := integrationIDs(input)",
		"call p.checkHandoffIntegration @ after 3 / range input.Members / after 3 / if found && input.GroupID == \"\" / init err != nil / err := p.checkHandoffIntegration(&tx.ReadTx, claim, input)",
		"call memberdelivery.Step @ after 3 / range input.Members / after 6 / next, _ := memberdelivery.Step(memberdelivery.State{}, memberdelivery.MemberAction{Purpose: purpose, Named: member.DeliveryCommit != \"\", Excluded: progress.Status == \"excluded\", Closed: progress.Status == \"closed\", SameTarget: progress.PlanTarget == input.Commit, Grouped: input.GroupID != \"\", Historical: board.HistoricalDelivery(snapshot.Entry.State, snapshot.Text)}, memberdelivery.Params{})",
	},
	"http.go \"POST \" + task + \"/takeover\"": {"call p.takeover @ after 1 / return p.takeover(scopeOf(r), r.PathValue(\"task\"), req, holderOf(r))"},

	"project.go takeover": {
		"require ownedRestart := serverclaim.Valid(k.state, k.params) @ after 6 / callback p.writeTx / after 5 / ownedRestart := serverclaim.Valid(k.state, k.params)",
		"call p.validObservationTicket @ after 6 / callback p.writeTx / after 5 / if ownedRestart / evidence := req.ClientID == previous.ClientID && req.ExpectedRevision == t.Revision && req.PreviousPresence != nil && req.PreviousPresence.Status == \"stopped\" && p.validObservationTicket(t.TaskID, req.ExpectedRevision, previous.Generation, req.ObservationTicket)",
		"call tx.BindExecutionCursor @ after 6 / callback p.writeTx / after 12 / init err != nil / _, err := tx.BindExecutionCursor(snapshot.Entry)",
		"call p.validObservationTicket @ after 6 / callback p.writeTx / after 16 / if ownedRestart / after 1 / guard !p.validObservationTicket(r.TaskID, req.ExpectedRevision, previous.Generation, req.ObservationTicket) / p.validObservationTicket(r.TaskID, req.ExpectedRevision, previous.Generation, req.ObservationTicket)",
		"call p.stageSupersedeRequests @ after 6 / callback p.writeTx / after 17 / init err != nil / err := p.recordSupersededRequests(r.Generation, scope.origin, takeoverActor, &outbox)(p.stageSupersedeRequests(tx, r.TaskID, r.Generation))",
		"call tx.BeginTakeoverEntry @ after 6 / callback p.writeTx / after 19 / init err != nil / _, _, err := tx.BeginTakeoverEntry(snapshot.Entry, in)",
	},
	"http.go \"POST \" + task + \"/claim\"": {"call p.claim @ after 1 / return p.claim(scopeOf(r), r.PathValue(\"task\"), req)"},

	"project.go claim": {
		"call p.claimOrdersTx @ after 3 / callback p.writeTx / after 6 / orders, err = p.claimOrdersTx(&tx.ReadTx, entry.TaskID, req, r.Generation)",
		"call tx.BeginTaskStartEntry @ after 3 / callback p.writeTx / after 10 / if req.Start != nil / moved, _, err = tx.BeginTaskStartEntry(entry, board.TaskStartInput{Owner: req.Owner, Session: req.Start.Session, Window: req.Start.Window, ExecResolved: req.Start.ExecResolved})",
		"call tx.MoveEntry @ after 3 / callback p.writeTx / after 10 / else req.Start != nil / moved, err = tx.MoveEntry(entry, \"working\", board.MoveOptions{Owner: req.Owner})",
	},
	"groups.go \"POST \" + base + \"/claim\"": {"call p.claimGroup @ after 1 / return p.claimGroup(r.Context(), scopeOf(r), r.PathValue(\"group\"), r.Header.Get(api.HeaderClientID), input, holderOf(r))"},

	"group_leases.go claimGroup": {
		"call p.groupClaim @ after 2 / callback p.idempotentChecked / callback p.writeTx / after 2 / reuse, err := p.groupClaim(previous, found, client, input, h, \"the coordinator lease is still active\")",
		"call tx.ClaimCoordinatorFull @ after 2 / callback p.idempotentChecked / callback p.writeTx / after 4 / checkpoint, err := tx.ClaimCoordinatorFull(request)",
	},
	"group_lease_kernel.go groupClaim": {"call c.claimError @ if !c.step(claim) / return false, c.claimError(sameExec, sameClient, input, activeMessage)"},

	"groups.go \"POST \" + base + \"/observation\"": {"call p.observeGroup @ return p.observeGroup(r)"},

	"group_observation.go observeGroup": {
		"call p.updateGroupLease @ after 2 / return p.updateGroupLease(liveReceipt(operation, h.token), scope, group, operation, observation, h, observeGroupEvent(observation.Status == \"stopped\"), <callback>)",
		"call liveReceipt @ after 2 / return p.updateGroupLease(liveReceipt(operation, h.token), scope, group, operation, observation, h, observeGroupEvent(observation.Status == \"stopped\"), <callback>)",
		"require observeGroupEvent(observation.Status == \"stopped\") @ after 2 / return p.updateGroupLease(liveReceipt(operation, h.token), scope, group, operation, observation, h, observeGroupEvent(observation.Status == \"stopped\"), <callback>)",
		"require claim.Status = api.ClaimLost @ after 2 / callback p.updateGroupLease / if observation.Status == \"stopped\" / claim.Status = api.ClaimLost",
	},
	"receipt_kernel.go checkObservationInput": {
		"require StatusValid: slices.Contains([]string{\"alive\", \"stopped\", \"unknown\"}, in.Status) @ ev := serverreceipt.CheckObservation{StatusValid: slices.Contains([]string{\"alive\", \"stopped\", \"unknown\"}, in.Status), ReasonOk: len(in.Reason) <= 4096, RuntimeOk: len(in.RuntimeState) <= 32, StateClaimed: true}",
		"call serverreceipt.Step @ _, ok := serverreceipt.Step(serverreceipt.Initial(receiptKernelParams), ev, receiptKernelParams)",
	},
	"group_observation.go updateGroupLease": {"call p.stageReceiptAtTx @ after 1 / callback p.idempotentAt / callback p.writeTx / after 5 / return p.stageReceiptAtTx(tx, at, scope, operation, input, http.StatusOK, api.Renewal{Claim: view})"},

	"reviews.go reviewRoutes": {
		"call tx.CreateReviewPlanFull @ callback s.projectRoute / after 2 / callback p.reviewWriteChecked / return map[string]string{\"plan_id\": plan.PlanID}, tx.CreateReviewPlanFull(plan, attest)",
		"call tx.PublishReviewDisposition @ callback s.projectRoute / callback p.reviewWrite / return tx.PublishReviewDisposition(id)",
		"call rd.ReadReviewBatchView @ callback s.projectRoute / callback p.readTx / v, e = rd.ReadReviewBatchView(r.PathValue(\"batch\"))",
		"call tx.CloseReviewBatchFull @ callback s.projectRoute / after 1 / callback p.reviewWrite / return tx.CloseReviewBatchFull(req.Request, req.Evidence)",
		"call rd.ReviewTaskProgress @ callback s.projectRoute / callback p.readTx / progress, e = rd.ReviewTaskProgress(r.PathValue(\"task\"))",
	},
	"reviews.go reviewWriteChecked": {
		"call p.validatePublication @ after 1 / callback p.writeTx / after 2 / if h.publication != \"\" / after 2 / init err != nil / err := p.validatePublication(tx, *publication)",
		"call p.coordinatorAuthority @ after 1 / callback p.writeTx / after 2 / else h.publication != \"\" / if h.basis != nil / group, err := p.coordinatorAuthority(&tx.ReadTx, operation, authorityIDs, h, tx.Snapshot, tx.ReadDispatchFull)",
		"call p.requireHoldersTx @ after 1 / callback p.writeTx / after 2 / else h.publication != \"\" / else h.basis != nil / init err != nil / err := p.requireHoldersTx(&tx.ReadTx, authorityIDs, h)",
		"call p.commitPublication @ after 1 / callback p.writeTx / after 5 / if publication != nil / status, err := p.commitPublication(publication, true, scopeOk, hasResult)",
	},
	"review_actions.go \"POST \" + base + \"/actions/{action}\"": {
		"call p.resolveReview @ switch action / case \"resolve-batch\" / return p.resolveReview(scope, request, h)",
		"call tx.ExtendReviewPlanFull @ switch action / case \"extend-plan\" / callback p.reviewWriteChecked / return map[string]string{\"plan_id\": request.PlanID}, tx.ExtendReviewPlanFull(request, attest)",
		"call tx.AdvanceReviewBatchFull @ switch action / case \"advance\" / callback p.reviewWrite / return map[string]string{\"batch_id\": request.BatchID}, tx.AdvanceReviewBatchFull(request)",
	},
	"review_runtime.go \"POST \" + base + \"/prepare\"": {
		"call rd.LookupReviewRun @ after 4 / callback p.readTx / existing, found, err = rd.LookupReviewRun(request.Input.RunID)",
		"call rd.LookupReviewRun @ after 6 / batch, exists, err := rd.LookupReviewRun(request.Input.RunID)",
		"call rd.LookupReviewRun @ after 6 / init err != nil || exists / callback p.readTx / _, ok, err := rd.LookupReviewRun(request.Input.RunID)",
		"call tx.CheckHandoffReviewInput @ after 6 / callback p.reviewWriteCheckedLocked / init err != nil / err := tx.CheckHandoffReviewInput(request.Input, request.Originals)",
		"call tx.PrepareReviewRunFull @ after 6 / callback p.reviewWriteCheckedLocked / after 3 / run, fresh, err := tx.PrepareReviewRunFull(request.Input, request.Requirements, attest, request.Advance, request.Originals, request.Version)",
	},
	"review_evidence.go \"POST /api/v1/projects/{project}/reviews/members\"": {"call rd.ReviewRemainingMembers @ after 1 / callback p.readTx / remaining, e = rd.ReviewRemainingMembers(ids)"},

	"review_runtime.go \"POST \" + base + \"/{run}/{action}\"": {
		"call tx.PublishReviewRunFull @ after 2 / if action == \"publish\" / callback p.reviewWrite / after 2 / return tx.PublishReviewRunFull(id)",
		"call tx.FinalizeUploadedReview @ after 5 / callback p.idempotent / callback p.writeTx / after 2 / switch action / case \"finalize\" / value, err := tx.FinalizeUploadedReview(run, request.Report, files)",
	},
	"publications.go publicationRoutes": {
		"call p.compactedPublicationRunsTx @ callback s.projectRoute / callback p.readTx / if e == nil / value.CompactedRuns, value.CompactionErrors = p.compactedPublicationRunsTx(rd, value)",
		"call p.readPublicationRoster @ callback s.projectRoute / after 3 / if request.Roster != nil / after 1 / request, rosterErr = p.readPublicationRoster(request, holderOf(r).clientID)",
		"call p.preparePublication @ callback s.projectRoute / after 4 / return p.preparePublication(request, rosterOk, rosterErr)",
		"call p.stepPublication @ callback s.projectRoute / after 2 / callback p.writeTx / after 1 / init !ok / _, ok := p.stepPublication(st, reviewpublication.Confirm{DigestMatch: digestMatch, MemberMatch: memberMatch, RevMatch: true, HolderOk: true, GenMatch: true, RosterRevMatch: true, RosterStanding: true, SameApproval: true})",
		"call p.stepPublication @ callback s.projectRoute / after 2 / callback p.writeTx / after 5 / next, ok := p.stepPublication(st, ev)",
	},
	"publications.go preparePublication": {
		"call p.decidePrepareNew @ after 3 / init err != nil / _, err := p.decidePrepareNew(pre, preCause)",
		"call p.decidePrepareRetry @ after 4 / callback p.writeTx / if err == nil / init err != nil / err := p.decidePrepareRetry(existing, sameMaterial)",
		"call p.decidePrepareNew @ after 4 / callback p.writeTx / after 2 / status, err := p.decidePrepareNew(ev, cause)",
	},
	"publication_roster.go publicationRosterRoute": {"call p.storePublicationPart @ callback s.projectRoute / after 2 / err := p.storePublicationPart(r.PathValue(\"publication\"), holderOf(r).clientID, part)"},

	"publication_roster.go storePublicationPart": {
		"call checkRosterPartCount @ after 1 / init err != nil / err := checkRosterPartCount(part.Count)",
		"call p.checkRosterProjectQuotaTx @ after 4 / callback p.writeTx / after 3 / init err != nil / err := p.checkRosterProjectQuotaTx(&tx.ReadTx, rosterKindPublication, subject, part.Count, int64(len(partPayload)), 0)",
	},
	"integration_roster.go storeIntegrationPart": {
		"call checkRosterPartCount @ after 1 / init err != nil / err := checkRosterPartCount(part.Count)",
		"call p.checkRosterProjectQuotaTx @ after 4 / callback p.writeTx / after 9 / init err != nil / err := p.checkRosterProjectQuotaTx(&tx.ReadTx, rosterKindIntegration, subject, part.Count, int64(len(partPayload)+len(headPayload)), oldHeadBytes)",
	},
	"http.go \"POST /api/v1/projects\"": {"call s.register @ callback s.domain / after 1 / info, created, err := s.register(req, registerMeta{ctx: r.Context(), clientID: validClientID(r.Header.Get(api.HeaderClientID))})"},

	"server.go register": {
		"require modeValid := req.Mode == \"\" || req.Mode == \"local\" @ modeValid := req.Mode == \"\" || req.Mode == \"local\"",
		"require modeLocal := req.Mode == \"local\" @ modeLocal := req.Mode == \"local\"",
		"call s.decideRegisterNew @ if !remoteValid / _, err := s.decideRegisterNew(baseEv, req, apiError(api.CodeInvalidRequest, \"Git remote must not contain credentials or query parameters\"))",
		"call s.decideRegisterNew @ after 1 / if !localValid || !modeValid || (modeLocal && !hasLocal) / _, err := s.decideRegisterNew(baseEv, req, apiError(api.CodeInvalidRequest, \"invalid local repository binding or mode\"))",
		"call s.decideRegisterNew @ after 2 / if !nameValid / _, err := s.decideRegisterNew(baseEv, req, apiError(api.CodeInvalidRequest, \"invalid project name: \"+api.ProjectNameRule))",
		"call s.decideRegisterNew @ after 3 / if s.closing.Load() / _, err := s.decideRegisterNew(ev, req, closingError())",
		"call s.bindRepository @ after 4 / if ok / return s.bindRepository(p, req, meta...)",
		"call s.decideRegisterNew @ after 5 / if u != nil && u.info.Name == req.Name / _, err := s.decideRegisterNew(ev, req, unopenedProjectError(u))",
		"call s.decideRegisterNew @ after 6 / if ok / _, err := s.decideRegisterNew(ev, req, apiError(api.CodeProjectMismatch, \"project \"+req.Name+\" derives ID \"+id+\", which project \"+other.info.Name+\" already uses\"))",
		"call s.decideRegisterNew @ after 7 / if other != nil / _, err := s.decideRegisterNew(ev, req, apiError(api.CodeProjectMismatch, \"project \"+req.Name+\" derives ID \"+id+\", which project \"+other.info.Name+\" already uses\"))",
		"call s.decideRegisterNew @ after 8 / if err != nil / _, err = s.decideRegisterNew(ev, req, err)",
		"call s.decideRegisterNew @ after 9 / binding, err := s.decideRegisterNew(baseEv, req, nil)",
		"call s.writeRegistry @ after 12 / init err != nil / err := s.writeRegistry()",
	},
	"repository_binding.go bindRepository": {"call p.decideRegisterExisting @ after 2 / next, params, err := p.decideRegisterExisting(req, blockers, scanErr)"},

	"binding.go bindingRoutes": {"call p.rebind @ callback s.projectRoute / after 1 / return p.rebind(scopeOf(r), req, r.Header.Get(api.HeaderClientID))"},

	"binding.go rebind": {
		"call p.decideRebindCheck @ after 2 / if p.bindingIsBroken() / return outcome{err: p.decideRebindCheck(req, BindingBlockers{}, nil)}",
		"call p.bindingBlockers @ after 3 / if req.ExpectedRemote == p.info.Remote && p.bindingIsBound() && req.Remote != p.info.Remote / blockers, scanErr = p.bindingBlockers()",
		"call p.decideRebindCheck @ after 3 / after 1 / return p.decideRebindCheck(req, blockers, scanErr)",
		"call p.decideRebindNoop @ after 3 / if req.Remote == p.info.Remote / init err != nil / err := p.decideRebindNoop(req)",
		"call p.writeBinding @ after 3 / after 1 / return p.writeBinding(scope, req.ExpectedRemote, req.Remote, clientID)",
	},
	"binding.go writeBinding": {
		"call p.appendBindingAudit @ after 2 / init err != nil / err := p.appendBindingAudit(record)",
		"call p.voidBinding @ after 2 / if err != nil / p.voidBinding(st, params, record)",
		"call p.voidBinding @ after 3 / if err != nil / p.voidBinding(st, params, record)",
		"call p.server.writeRegistry @ after 4 / init err != nil / err := p.server.writeRegistry()",
		"call p.voidBinding @ after 4 / if err != nil / p.voidBinding(st, params, record)",
	},
	"admin.go \"POST /api/v1/server/import\"": {"require s.importRoute @ s.importRoute"},

	"http.go \"POST \" + api.ImportUploadRoute": {"require s.importUploadRoute @ s.importUploadRoute"},

	"import_stream.go importRoute": {
		"call s.importV1Board @ after 3 / if !strings.Contains(r.Header.Get(\"Accept\"), api.ImportStreamType) / value, err := s.importV1Board(ctx, req, nil)",
		"call s.streamImport @ after 4 / return s.streamImport(w, r, <callback>)",
		"call s.importV1Board @ after 4 / callback s.streamImport / return s.importV1Board(ctx, req, report)",
	},
	"import_upload.go importUploadRoute": {"call s.handleImportUpload @ after 2 / return s.handleImportUpload(w, r, name, s.upload)"},

	"import_upload.go handleImportUpload": {
		"call receiveUpload @ after 9 / init err != nil / err := receiveUpload(ctx, r.Body, tree, m, receive, limits.idle)",
		"call s.importPreparedSource @ after 13 / after 2 / value, err := s.importPreparedSource(importCtx, m.ImportRequest, tree, m.From, &src, progress)",
		"call s.streamImport @ after 13 / if strings.Contains(r.Header.Get(\"Accept\"), api.ImportStreamType) / return s.streamImport(w, r, run)",
	},
	"migrate.go importPreparedSource": {
		"call board.ReadV1Directory @ after 4 / after 2 / s, err := board.ReadV1Directory(ctx, source, progress.counter(api.ImportPhaseScan, 0))",
		"call p.readImportRecordTx @ after 13 / callback p.writeTx / after 1 / previous, err := p.readImportRecordTx(&tx.ReadTx, snapshotKey)",
		"call planSQLiteImport @ after 13 / callback p.writeTx / after 3 / plan, err := planSQLiteImport(&tx.ReadTx, snap, req.SkipConflicts)",
	},
	"admin.go \"POST /api/v1/server/gc\"": {"require s.gcRoute @ s.gcRoute"},

	"gc.go gcRoute": {"call validGC @ after 2 / o, err := validGC(req, <callback>)", "require run.run(s.shutdown, o) @ after 6 / callback <callback> / callback <callback> / return run.run(s.shutdown, o)"},

	"gc.go validGC": {"require dryRun: req.DryRun @ o := gcOptions{project: req.Project, dryRun: req.DryRun, logKeep: req.LogKeep}"},

	"gc.go run": {
		"call g.runProject @ range g.targets / after 1 / else err != nil / g.runProject(ctx, target, o, &project)",
		"call servicectl.TrimLog @ if o.project == \"\" && ctx.Err() == nil / trim, err := servicectl.TrimLog(g.data, o.logKeep, o.dryRun)",
		"call g.pruneEvents @ if o.project == \"\" && ctx.Err() == nil / after 1 / g.pruneEvents(ctx, o, &report)",
	},
	"residuals.go registerResidualRoutes": {
		"call p.recordResiduals @ callback s.projectRoute / after 2 / return p.recordResiduals(scopeOf(r), r.PathValue(\"task\"), input, holderOf(r))",
		"call rd.ListResiduals @ callback s.projectRoute / after 1 / callback p.readTx / items, e = rd.ListResiduals(filter)",
		"call rd.ReadResidual @ callback s.projectRoute / callback p.readTx / detail, e = rd.ReadResidual(r.PathValue(\"item\"))",
		"call tx.TriageResiduals @ range []string{api.ResidualAuthorAgent, api.ResidualAuthorHuman, api.ResidualAuthorLeader} / callback s.projectRoute / after 2 / callback p.writeResiduals / records, err := tx.TriageResiduals(kind, input.Records, actor, input.Decision, s.now())",
		"call tx.AcceptResidualProposals @ range []string{api.ResidualAuthorHuman, api.ResidualAuthorLeader} / callback s.projectRoute / after 2 / callback p.writeResiduals / records, err := tx.AcceptResidualProposals(kind, filter, actor, input.Decision, s.now())",
	},
	"residuals.go recordResiduals": {"call tx.RecordResiduals @ after 2 / callback p.writeTx / after 1 / items, err := tx.RecordResiduals(id, board.ResidualRecordInput{None: input.None, Items: input.Items, RecordedBy: input.RecordedBy, Authorization: input.Authorization}, p.server.now())"},

	"http.go \"POST \" + task + \"/execution\"": {"call p.execution @ after 1 / return p.execution(scopeOf(r), r.PathValue(\"task\"), req, holderOf(r))"},

	"execution.go execution": {
		"call p.confirmOrdersTx @ after 2 / callback p.writeTx / after 11 / switch u.Action / case api.ExecutionConfirm / orders, err = p.confirmOrdersTx(&tx.ReadTx, claim)",
		"call tx.ConfirmTaskStartSessionEntry @ after 2 / callback p.writeTx / after 13 / switch u.Action / case api.ExecutionConfirm / if u.SessionBefore != \"\" || u.SessionAfter != \"\" / err = tx.ConfirmTaskStartSessionEntry(entry, u.SessionBefore, u.SessionAfter)",
		"call tx.ConfirmTaskStartEntry @ after 2 / callback p.writeTx / after 13 / switch u.Action / case api.ExecutionConfirm / else u.SessionBefore != \"\" || u.SessionAfter != \"\" / err = tx.ConfirmTaskStartEntry(entry)",
	},
	"http.go \"POST \" + task + \"/confirm\"": {"require confirmRequest @ confirmRequest"},

	"confirm.go confirmRequest": {"call p.confirm @ after 5 / return p.confirm(scopeOf(r), id, req, actor)"},

	"confirm.go confirm": {"call tx.ConfirmRequest @ after 1 / callback p.writeTx / init err != nil / _, err := tx.ConfirmRequest(id, input)"},

	"requests.go checkFixProposal": {"require (*board.Tx).CheckDispatchFixProposal @ (*board.Tx).CheckDispatchFixProposal"},
}
