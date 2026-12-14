package server_test

// Reviewed control paths, arguments and destinations of the required effects.
var workflowEffectPaths = map[string][]string{
	"http.go \"POST \" + task + \"/move\"": {
		"call p.move @ after 1 / return p.move(scopeOf(r), r.PathValue(\"task\"), req, holderOf(r))",
	},
	"project.go move": {
		"call p.holderDecision @ after 2 / after 3 / if claimedState(from) / after 1 / r, found, err := p.holderDecision(entry.TaskID, h, true, event)",
		"call p.supersedeOrders @ after 2 / after 4 / if claimed && !claimedState(req.State) / init err != nil / orders, err = p.supersedeOrders(claim, \"a move to \"+req.State)",
		"call p.refuseBareMoveOfProposal @ after 2 / after 6 / if from == \"review\" && req.State == \"working\" && req.Authorization.DispatchID == \"\" / after 1 / return p.refuseBareMoveOfProposal(tx, entry.TaskID, claim)",
		"call p.deliveryGuard @ after 2 / after 7 / if p.info.Remote != \"\" && from == \"working\" && req.State == \"review\" / after 1 / return p.deliveryGuard(entry.TaskID, req.DeliveryCommit, h)(tx)",
		"call p.completionIntegration @ after 2 / after 8 / if p.info.Remote != \"\" && req.State == \"done\" && from != \"done\" / after 1 / _, err := p.completionIntegration(tx, entry.TaskID, h.generation)",
		"call board.MoveWithOptions @ after 2 / after 10 / _, err = board.MoveWithOptions(entry, p.board, req.State, board.MoveOptions{Transaction: p.taskTransaction(scope, \"move:\"+id, req, id, validate, nextClaim, false, <callback>, p.moveOutboxDecorator(&outbox, orders, scope, moveActor)), Replayed: &replayed, ServiceCompletion: true, ResidualActivation: p.residualActivation, Result: req.Result, Reason: req.Reason, Decision: req.Decision, DuplicateOf: req.DuplicateOf, ExpectedRevision: req.ExpectedRevision, Authorization: req.Authorization, DeliveryCommit: businessCommit, Disposition: req.Disposition})",
		"call p.stageCompletedProposal @ after 2 / after 10 / callback p.taskTransaction / if req.Authorization.DispatchID != \"\" / after 1 / if req.State == \"done\" / init err != nil / err := p.stageCompletedProposal(tx, id, d)",
	},
	"http.go \"POST \" + task + \"/requests\"": {
		"call p.createRequest @ after 1 / return p.createRequest(scopeOf(r), r.PathValue(\"task\"), req)",
	},
	"http.go \"POST \" + task + \"/requests/{request}/answer\"": {
		"call p.answerRequest @ after 1 / return p.answerRequest(scopeOf(r), r.PathValue(\"task\"), r.PathValue(\"request\"), req, holderOf(r))",
	},
	"requests.go createRequest": {
		"call checkRequestShape @ init err != nil / err := checkRequestShape(input)",
		"call p.requestWriteScoped @ after 4 / return p.requestWriteScoped(scope, \"request:\"+normalized, normalized, input, p.proposalScope(input), <callback>, http.StatusCreated)",
		"call p.proposalScope @ after 4 / return p.requestWriteScoped(scope, \"request:\"+normalized, normalized, input, p.proposalScope(input), <callback>, http.StatusCreated)",
		"call frame.bindEvent @ after 4 / callback p.requestWriteScoped / after 1 / if input.Dispatch != nil / after 1 / guard !newRequestKernel(frame, nil).accepts(frame.bindEvent(input.Dispatch.TaskID == normalized, input.CardRevision)) / frame.bindEvent(input.Dispatch.TaskID == normalized, input.CardRevision)",
		"call frame.createEvent @ after 4 / callback p.requestWriteScoped / after 4 / create := frame.createEvent(facts, input.TargetGeneration, input.Dispatch != nil, input.CardRevision)",
		"call newProposalSlot @ after 4 / callback p.requestWriteScoped / after 6 / if input.Dispatch != nil / after 1 / init !slot.step(serverproposal.Admit{}) / slot := newProposalSlot(len(found))",
		"call oldFrame.recreateEvent @ after 4 / callback p.requestWriteScoped / after 6 / if input.Dispatch != nil / after 1 / if !slot.step(serverproposal.Admit{}) / after 1 / guard !newRequestKernel(oldFrame, &old).accepts(oldFrame.recreateEvent(facts, input.TargetGeneration, same)) / oldFrame.recreateEvent(facts, input.TargetGeneration, same)",
		"call checkFixProposal @ after 4 / callback p.requestWriteScoped / after 6 / if input.Dispatch != nil / after 2 / if input.Dispatch.Kind == \"fix\" / init err != nil / err := checkFixProposal(tx, *input.Dispatch)",
	},
	"requests.go answerRequest": {
		"call p.requestWrite @ after 3 / return p.requestWrite(scope, \"answer:\"+normalized+\":\"+requestID, normalized, answer, <callback>, http.StatusOK)",
		"call p.requireHolder @ after 3 / callback p.requestWrite / claim, err := p.requireHolder(normalized, h)",
		"require firstAcceptance := request.Dispatch != nil && request.Status == api.RequestOpen && answer.Status == api.RequestAccepted @ after 3 / callback p.requestWrite / after 4 / firstAcceptance := request.Dispatch != nil && request.Status == api.RequestOpen && answer.Status == api.RequestAccepted",
		"require window := request.Dispatch == nil || request.Dispatch.ConfirmBy.IsZero() || now.Before(request.Dispatch.ConfirmBy) @ after 3 / callback p.requestWrite / after 4 / window := request.Dispatch == nil || request.Dispatch.ConfirmBy.IsZero() || now.Before(request.Dispatch.ConfirmBy)",
		"call frame.answerEvents @ after 3 / callback p.requestWrite / after 5 / same, change := frame.answerEvents(answerFacts{answer: answer, request: request, window: window, claim: claim.Generation, cardRevision: card})",
	},
	"requests.go stageSupersedeRequests": {
		"call frame.supersedeEvent @ after 1 / range requests / guard !newRequestKernel(frame, &request).step(frame.supersedeEvent()) / frame.supersedeEvent()",
		"call stageJSON @ after 1 / range requests / after 1 / init err != nil / err := stageJSON(tx, requestName(task, request.ID), request)",
	},
	"requests.go proposalScope": {
		"call board.FixProposalScope @ after 1 / read := board.FixProposalScope(p.board, input.Dispatch.Evidence.Fix)",
	},
	"integration.go \"POST \" + base + \"/claim\"": {
		"call p.claimIntegration @ after 2 / return p.claimIntegration(scopeOf(r), r.PathValue(\"integration\"), input, holderOf(r))",
	},
	"integration.go claimIntegration": {
		"call p.integrationFacts @ after 4 / callback p.idempotentChecked / after 3 / if ticket && guardErr == nil / factsErr = p.integrationFacts(tx, input, true)",
		"call p.stageIntegration @ after 4 / callback p.idempotentChecked / after 3 / callback p.boardTransaction / after 2 / init err != nil / err := p.stageIntegration(tx, old, next)",
	},
	"integration_validation.go integrationActor": {
		"call p.requireGroup @ if input.GroupID != \"\" / return p.requireGroup(input.GroupID, h)",
		"call p.requireHolder @ after 1 / return p.requireHolder(input.Members[0].TaskID, h)",
	},
	"integration_validation.go integrationFacts": {
		"call integrationIDs @ ids, err := integrationIDs(input)",
		"call memberdelivery.Step @ after 3 / range input.Members / after 5 / next, _ := memberdelivery.Step(memberdelivery.State{}, memberdelivery.MemberAction{Purpose: purpose, Named: member.DeliveryCommit != \"\", Excluded: progress.Status == \"excluded\", Closed: progress.Status == \"closed\", SameTarget: progress.PlanTarget == input.Commit, Grouped: input.GroupID != \"\", Historical: board.HistoricalDelivery(snapshot.Entry.State, snapshot.Text)}, memberdelivery.Params{})",
	},
	"http.go \"POST \" + task + \"/takeover\"": {
		"call p.takeover @ after 1 / return p.takeover(scopeOf(r), r.PathValue(\"task\"), req, holderOf(r))",
	},
	"project.go takeover": {
		"require ownedRestart := serverclaim.Valid(k.state, k.params) @ after 6 / after 5 / ownedRestart := serverclaim.Valid(k.state, k.params)",
		"call p.validObservationTicket @ after 6 / after 5 / if ownedRestart / evidence := req.ClientID == previous.ClientID && req.ExpectedRevision == t.Revision && req.PreviousPresence != nil && req.PreviousPresence.Status == \"stopped\" && p.validObservationTicket(t.TaskID, req.ExpectedRevision, previous.Generation, req.ObservationTicket)",
		"call board.BindExecutionCursor @ after 6 / after 11 / init err != nil / _, err := board.BindExecutionCursor(p.board, snapshot.Entry)",
		"call board.BeginTakeoverWithTransaction @ after 6 / after 15 / init err != nil / _, err := board.BeginTakeoverWithTransaction(p.board, snapshot.Entry, in, p.taskTransaction(scope, \"takeover:\"+id, req, r.TaskID, <callback>, &r, true, p.orderDecorator(orders, &outbox, scope.origin, takeoverActor), <callback>), board.TransactionExtension{Before: <callback>})",
		"call p.validObservationTicket @ after 6 / after 15 / init err != nil / callback p.taskTransaction / after 1 / if ownedRestart / after 1 / guard !p.validObservationTicket(r.TaskID, req.ExpectedRevision, previous.Generation, req.ObservationTicket) / p.validObservationTicket(r.TaskID, req.ExpectedRevision, previous.Generation, req.ObservationTicket)",
		"call p.stageSupersedeRequests @ after 6 / after 15 / init err != nil / return p.recordSupersededRequests(r.Generation, scope.origin, takeoverActor, &outbox)(p.stageSupersedeRequests(tx, r.TaskID, r.Generation))",
	},
	"http.go \"POST \" + task + \"/claim\"": {
		"call p.claim @ after 1 / return p.claim(scopeOf(r), r.PathValue(\"task\"), req)",
	},
	"project.go claim": {
		"call p.claimOrders @ after 3 / after 7 / orders, err := p.claimOrders(entry.TaskID, req, r.Generation)",
		"call board.BeginTaskStartWithTransaction @ after 3 / after 8 / if req.Start != nil / moved, err = board.BeginTaskStartWithTransaction(entry, p.board, board.TaskStartInput{Owner: req.Owner, Session: req.Start.Session, Window: req.Start.Window, ExecResolved: req.Start.ExecResolved}, extension)",
		"call board.MoveWithOptions @ after 3 / after 8 / else req.Start != nil / moved, err = board.MoveWithOptions(entry, p.board, \"working\", board.MoveOptions{Owner: req.Owner, Transaction: extension})",
	},
	"groups.go \"POST \" + base + \"/claim\"": {
		"call p.claimGroup @ after 1 / return p.claimGroup(r.Context(), scopeOf(r), r.PathValue(\"group\"), r.Header.Get(api.HeaderClientID), input, holderOf(r))",
	},
	"group_leases.go claimGroup": {
		"call p.groupClaim @ after 2 / callback p.idempotentChecked / after 2 / reuse, err := p.groupClaim(previous, found, client, input, h, \"the coordinator lease is still active\")",
		"call p.groupClaim @ after 2 / callback p.idempotentChecked / after 4 / after 2 / init err != nil / _, err := p.groupClaim(current, exists, client, input, h, \"coordinator lease became active before takeover\")",
		"call board.ClaimCoordinatorWithTransaction @ after 2 / callback p.idempotentChecked / after 4 / checkpoint, err := board.ClaimCoordinatorWithTransaction(ctx, p.board, request, extension)",
	},
	"group_lease_kernel.go groupClaim": {
		"call c.claimError @ if !c.step(claim) / return false, c.claimError(sameExec, sameClient, input, activeMessage)",
	},
	"groups.go \"POST \" + base + \"/observation\"": {
		"call p.observeGroup @ return p.observeGroup(r)",
	},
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
	"group_observation.go updateGroupLease": {
		"call p.stageReceiptAt @ after 1 / callback p.idempotentAt / callback p.boardTransaction / after 5 / return p.stageReceiptAt(tx, at, scope, operation, input, http.StatusOK, api.Renewal{Claim: view})",
	},
	"reviews.go reviewRoutes": {
		"call board.CreateReviewPlanWithTransaction @ callback s.projectRoute / after 2 / callback p.reviewWriteChecked / return map[string]string{\"plan_id\": plan.PlanID}, board.CreateReviewPlanWithTransaction(p.board, plan, attest, extension)",
		"call board.PublishReviewDispositionWithTransaction @ callback s.projectRoute / callback p.reviewWrite / return board.PublishReviewDispositionWithTransaction(p.board, id, extension)",
		"call board.ReadReviewBatchView @ callback s.projectRoute / v, err := board.ReadReviewBatchView(p.board, r.PathValue(\"batch\"))",
		"call board.CloseReviewBatchWithTransaction @ callback s.projectRoute / after 1 / callback p.reviewWrite / return board.CloseReviewBatchWithTransaction(p.board, req.Request, req.Evidence, extension)",
		"call board.ReviewTaskProgress @ callback s.projectRoute / progress, err := board.ReviewTaskProgress(p.board, r.PathValue(\"task\"))",
	},
	"reviews.go reviewWriteChecked": {
		"call p.coordinatorAuthority @ after 3 / else h.publication != \"\" / if h.basis != nil / group, err := p.coordinatorAuthority(operation, authorityIDs, h, <callback>, <callback>)",
		"call p.requireHolders @ after 3 / else h.publication != \"\" / else h.basis != nil / init err != nil / err := p.requireHolders(authorityIDs, h)",
		"call p.validatePublication @ after 4 / if publication != nil / return p.validatePublication(tx, *publication)",
		"call p.coordinatorAuthority @ after 4 / after 1 / if h.basis != nil / _, err := p.coordinatorAuthority(operation, authorityIDs, h, tx.Snapshot, nil)",
		"call p.validatePublication @ after 4 / if publication != nil / init err != nil / err := p.validatePublication(tx, *publication)",
		"call p.commitPublication @ after 4 / after 2 / if publication != nil / status, err := p.commitPublication(publication, true, scopeOk, hasResult)",
	},
	"review_actions.go \"POST \" + base + \"/actions/{action}\"": {
		"call p.resolveReview @ switch action / case \"resolve-batch\" / return p.resolveReview(scope, request, h)",
		"call board.ExtendReviewPlanWithTransaction @ switch action / case \"extend-plan\" / callback p.reviewWriteChecked / return map[string]string{\"plan_id\": request.PlanID}, board.ExtendReviewPlanWithTransaction(p.board, request, attest, extension)",
		"call board.AdvanceReviewBatchWithTransaction @ switch action / case \"advance\" / callback p.reviewWrite / return map[string]string{\"batch_id\": request.BatchID}, board.AdvanceReviewBatchWithTransaction(p.board, request, extension)",
	},
	"review_runtime.go \"POST \" + base + \"/prepare\"": {
		"call board.LookupReviewRun @ after 4 / existing, found, lookupErr := board.LookupReviewRun(p.board, request.Input.RunID)",
		"call board.LookupReviewRun @ after 6 / batch, exists, err := board.LookupReviewRun(p.board, request.Input.RunID)",
		"call board.LookupReviewRun @ after 6 / init err != nil || exists / _, exists, err := board.LookupReviewRun(p.board, request.Input.RunID)",
		"call board.PrepareReviewRunWithTransaction @ after 6 / callback p.reviewWriteCheckedLocked / run, fresh, err := board.PrepareReviewRunWithTransaction(p.board, request.Input, request.Requirements, attest, request.Advance, request.Originals, request.Version, extension, bind)",
	},
	"review_evidence.go \"POST /api/v1/projects/{project}/reviews/members\"": {
		"call board.ReviewRemainingMembers @ after 2 / remaining, err := board.ReviewRemainingMembers(p.board, ids)",
	},
	"review_runtime.go \"POST \" + base + \"/{run}/{action}\"": {
		"call board.PublishReviewRunAtomic @ after 2 / if action == \"publish\" / callback p.reviewWrite / after 1 / return board.PublishReviewRunAtomic(p.board, id, guard, extension)",
		"call board.FinalizeUploadedReview @ after 5 / callback p.idempotent / after 1 / switch action / case \"finalize\" / value, err := board.FinalizeUploadedReview(p.board, run, request.Report, files, extension)",
	},
	"publications.go publicationRoutes": {
		"call p.compactedPublicationRuns @ callback s.projectRoute / if err == nil / value.CompactedRuns, value.CompactionErrors = p.compactedPublicationRuns(value)",
		"call p.readPublicationRoster @ callback s.projectRoute / after 3 / if request.Roster != nil / after 1 / request, rosterErr = p.readPublicationRoster(request, holderOf(r).clientID)",
		"call p.preparePublication @ callback s.projectRoute / after 4 / return p.preparePublication(request, rosterOk, rosterErr)",
		"call p.stepPublication @ callback s.projectRoute / after 3 / init !ok / _, ok := p.stepPublication(st, reviewpublication.Confirm{DigestMatch: digestMatch, MemberMatch: memberMatch, RevMatch: true, HolderOk: true, GenMatch: true, RosterRevMatch: true, RosterStanding: true, SameApproval: true})",
		"call p.stepPublication @ callback s.projectRoute / after 4 / callback p.boardTransaction / after 3 / next, ok := p.stepPublication(st, ev)",
	},
	"publications.go preparePublication": {
		"call p.decidePrepareNew @ after 3 / init err != nil / _, err := p.decidePrepareNew(pre, preCause)",
		"call p.decidePrepareRetry @ after 4 / callback p.boardTransaction / if err == nil / init err != nil / err := p.decidePrepareRetry(existing, sameMaterial)",
		"call p.decidePrepareNew @ after 4 / callback p.boardTransaction / after 2 / status, err := p.decidePrepareNew(ev, cause)",
	},
	"publication_roster.go publicationRosterRoute": {
		"call p.storePublicationPart @ callback s.projectRoute / after 2 / err := p.storePublicationPart(r.PathValue(\"publication\"), holderOf(r).clientID, part)",
	},
	"publication_roster.go storePublicationPart": {
		"call checkRosterPartCount @ after 1 / init err != nil / err := checkRosterPartCount(part.Count)",
		"call p.checkRosterProjectQuota @ after 7 / init err != nil / err := p.checkRosterProjectQuota(dir, part.Count, partBytes, 0)",
	},
	"integration_roster.go storeIntegrationPart": {
		"call checkRosterPartCount @ after 1 / init err != nil / err := checkRosterPartCount(part.Count)",
		"call p.checkRosterProjectQuota @ after 13 / init err != nil / err := p.checkRosterProjectQuota(dir, part.Count, partBytes+headBytes, oldHeadBytes)",
	},
	"http.go \"POST /api/v1/projects\"": {
		"call s.register @ callback s.domain / after 1 / info, created, err := s.register(req, registerMeta{ctx: r.Context(), clientID: validClientID(r.Header.Get(api.HeaderClientID))})",
	},
	"server.go register": {
		"require modeValid := req.Mode == \"\" || req.Mode == \"local\" @ modeValid := req.Mode == \"\" || req.Mode == \"local\"",
		"require modeLocal := req.Mode == \"local\" @ modeLocal := req.Mode == \"local\"",
		"call s.decideRegisterNew @ if !remoteValid / _, err := s.decideRegisterNew(baseEv, req, apiError(api.CodeInvalidRequest, \"Git remote must not contain credentials or query parameters\"))",
		"call s.decideRegisterNew @ after 1 / if !localValid || !modeValid || (modeLocal && !hasLocal) / _, err := s.decideRegisterNew(baseEv, req, apiError(api.CodeInvalidRequest, \"invalid local repository binding or mode\"))",
		"call s.decideRegisterNew @ after 2 / if !nameValid / _, err := s.decideRegisterNew(baseEv, req, apiError(api.CodeInvalidRequest, \"invalid project name: \"+api.ProjectNameRule))",
		"call s.decideRegisterNew @ after 3 / if s.closing.Load() / _, err := s.decideRegisterNew(ev, req, closingError())",
		"call s.bindRepository @ after 4 / if ok / return s.bindRepository(p, req, meta...)",
		"call s.decideRegisterNew @ after 5 / if u != nil && u.info.Name == req.Name / _, err := s.decideRegisterNew(ev, req, unopenedError(u.info.Name))",
		"call s.decideRegisterNew @ after 6 / if ok / _, err := s.decideRegisterNew(ev, req, apiError(api.CodeProjectMismatch, \"project \"+req.Name+\" derives ID \"+id+\", which project \"+other.info.Name+\" already uses\"))",
		"call s.decideRegisterNew @ after 7 / if other != nil / _, err := s.decideRegisterNew(ev, req, apiError(api.CodeProjectMismatch, \"project \"+req.Name+\" derives ID \"+id+\", which project \"+other.info.Name+\" already uses\"))",
		"call s.decideRegisterNew @ after 8 / if err != nil / _, err = s.decideRegisterNew(ev, req, err)",
		"call s.decideRegisterNew @ after 9 / binding, err := s.decideRegisterNew(baseEv, req, nil)",
		"call s.writeRegistry @ after 12 / init err != nil / err := s.writeRegistry()",
	},
	"repository_binding.go bindRepository": {
		"call p.decideRegisterExisting @ after 2 / next, params, err := p.decideRegisterExisting(req, blockers, scanErr)",
	},
	"binding.go bindingRoutes": {
		"call p.rebind @ callback s.projectRoute / after 1 / return p.rebind(scopeOf(r), req, r.Header.Get(api.HeaderClientID))",
	},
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
	"admin.go \"POST /api/v1/server/import\"": {
		"require s.importRoute @ s.importRoute",
	},
	"http.go \"POST \" + api.ImportUploadRoute": {
		"require s.importUploadRoute @ s.importUploadRoute",
	},
	"import_stream.go importRoute": {
		"call s.importV1Board @ after 3 / if !strings.Contains(r.Header.Get(\"Accept\"), api.ImportStreamType) / value, err := s.importV1Board(ctx, req, nil)",
		"call s.streamImport @ after 4 / return s.streamImport(w, r, <callback>)",
		"call s.importV1Board @ after 4 / callback s.streamImport / return s.importV1Board(ctx, req, report)",
	},
	"import_upload.go importUploadRoute": {
		"call s.handleImportUpload @ after 2 / return s.handleImportUpload(w, r, name, s.upload)",
	},
	"import_upload.go handleImportUpload": {
		"call receiveUpload @ after 9 / init err != nil / err := receiveUpload(ctx, r.Body, tree, m, receive, limits.idle)",
		"call s.importPreparedSource @ after 13 / value, err := s.importPreparedSource(importCtx, m.ImportRequest, tree, m.From, &src, progress)",
		"call s.streamImport @ after 13 / if strings.Contains(r.Header.Get(\"Accept\"), api.ImportStreamType) / return s.streamImport(w, r, run)",
	},
	"migrate.go importPreparedSource": {
		"call p.recoverImport @ after 4 / init err != nil / err := p.recoverImport()",
		"require p.planImport(source, displaySource, src, req.SkipConflicts, uploaded) @ after 5 / after 4 / plan, err := p.planImport(source, displaySource, src, req.SkipConflicts, uploaded)",
		"call p.stageImport @ after 5 / after 5 / pending, err = p.stageImport(ctx, source, displaySource, plan, progress, uploaded)",
		"call p.publishImport @ after 10 / init err != nil / err := p.publishImport(pending)",
	},
	"admin.go \"POST /api/v1/server/gc\"": {
		"require s.gcRoute @ s.gcRoute",
	},
	"gc.go gcRoute": {
		"call validGC @ after 2 / o, err := validGC(req, <callback>)",
		"require run.run(s.shutdown, o) @ after 6 / callback <callback> / callback <callback> / return run.run(s.shutdown, o)",
	},
	"gc.go validGC": {
		"require dryRun: req.DryRun @ o := gcOptions{project: req.Project, dryRun: req.DryRun, logKeep: req.LogKeep}",
	},
	"gc.go run": {
		"call g.compact @ range g.targets / after 1 / else err != nil / else err != nil / g.compact(ctx, target, o, &project)",
		"call g.expireReceipts @ range g.targets / after 1 / else err != nil / else err != nil / g.expireReceipts(ctx, target, o, &project)",
		"call g.expireRosters @ range g.targets / after 1 / else err != nil / else err != nil / g.expireRosters(ctx, target, o, &project)",
		"call servicectl.TrimLog @ if o.project == \"\" && ctx.Err() == nil / trim, err := servicectl.TrimLog(g.data, o.logKeep, o.dryRun)",
		"call g.pruneEvents @ if o.project == \"\" && ctx.Err() == nil / after 1 / g.pruneEvents(ctx, o, &report)",
	},
	"residuals.go registerResidualRoutes": {
		"call p.recordResiduals @ callback s.projectRoute / after 2 / return p.recordResiduals(scopeOf(r), r.PathValue(\"task\"), input, holderOf(r))",
		"call board.ListResiduals @ callback s.projectRoute / after 1 / items, err := board.ListResiduals(p.board, filter)",
		"call board.ReadResidual @ callback s.projectRoute / detail, err := board.ReadResidual(p.board, r.PathValue(\"item\"))",
		"call tx.TriageResiduals @ range []string{api.ResidualAuthorAgent, api.ResidualAuthorHuman, api.ResidualAuthorLeader} / callback s.projectRoute / after 2 / callback p.writeResiduals / records, err := tx.TriageResiduals(kind, input.Records, actor, input.Decision, s.now())",
		"call tx.AcceptResidualProposals @ range []string{api.ResidualAuthorHuman, api.ResidualAuthorLeader} / callback s.projectRoute / after 2 / callback p.writeResiduals / records, err := tx.AcceptResidualProposals(kind, filter, actor, input.Decision, s.now())",
	},
	"residuals.go recordResiduals": {
		"call tx.RecordResiduals @ after 2 / callback p.boardTransaction / after 1 / items, err := tx.RecordResiduals(id, board.ResidualRecordInput{None: input.None, Items: input.Items, RecordedBy: input.RecordedBy, Authorization: input.Authorization}, p.server.now())",
	},
	"http.go \"POST \" + task + \"/execution\"": {
		"call p.execution @ after 1 / return p.execution(scopeOf(r), r.PathValue(\"task\"), req, holderOf(r))",
	},
	"execution.go execution": {
		"call p.confirmOrders @ after 2 / after 9 / switch u.Action / case api.ExecutionConfirm / orders, err = p.confirmOrders(claim)",
		"call board.ConfirmTaskStartSessionWithTransaction @ after 2 / after 11 / switch u.Action / case api.ExecutionConfirm / if u.SessionBefore != \"\" || u.SessionAfter != \"\" / err = board.ConfirmTaskStartSessionWithTransaction(p.board, entry, u.SessionBefore, u.SessionAfter, extension)",
		"call board.ConfirmTaskStartWithTransaction @ after 2 / after 11 / switch u.Action / case api.ExecutionConfirm / else u.SessionBefore != \"\" || u.SessionAfter != \"\" / err = board.ConfirmTaskStartWithTransaction(p.board, entry, extension)",
	},
	"http.go \"POST \" + task + \"/confirm\"": {
		"require confirmRequest @ confirmRequest",
	},
	"confirm.go confirmRequest": {
		"call p.confirm @ after 5 / return p.confirm(scopeOf(r), id, req, actor)",
	},
	"confirm.go confirm": {
		"call board.ConfirmRequest @ after 1 / err := board.ConfirmRequest(p.board, id, input, extension)",
	},
	"requests.go checkFixProposal": {
		"require board.CheckDispatchFixProposal @ board.CheckDispatchFixProposal",
	},
}
