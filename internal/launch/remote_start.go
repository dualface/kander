package launch

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	receipt "github.com/dualface/kander/v2/internal/statemachine/clientlaunchreceipt"
)

// remoteCall bounds one server call of a start.
const remoteCall = 30 * time.Second

// StartRemote is kander start in server mode. The server claims the todo card
// for a new execution in one step with the start metadata; this host launches
// the agent with that execution's identity, reports the window and session
// back, and confirms the start. A launch failure rolls the claim back so the
// card returns to todo. The agent's own kander calls carry
// KANDER_EXECUTION_ID, so they present only this execution's credential.
func StartRemote(agentOverride, launcherOverride, taskID string) (StartResult, error) {
	return launchRemote(remoteLaunchInput{Agent: agentOverride, Launcher: launcherOverride, TaskID: taskID})
}

// launchReceiptInput is the logical input of the receipt of one launch: the identity of the
// receipt that launchRemote begins and the pre-session check reads.
type launchReceiptInput struct {
	Task  string
	Input remoteLaunchInput
}

func launchRemote(input remoteLaunchInput) (result StartResult, err error) {
	agentOverride, launcherOverride, taskID := input.Agent, input.Launcher, input.TaskID
	verb := "start"
	if input.Takeover {
		verb = "resume"
	}
	if taskID == "" {
		return result, launchError("launch.task_id_is_required")
	}
	cfg, err := loadEffective()
	if err != nil {
		return result, err
	}
	// Before the session is opened (which creates the client identity and registers the
	// project) a call that certainly starts an agent is refused for its launcher, by the exact
	// key of its receipt in this project; otherwise the receipt decides below. A caller that
	// opened the session already has the project registered, so it skips this check.
	if !input.SessionChecked {
		if err := refuseBeforeSession(cfg, launcherOverride, "task-launch", !input.Native, launchReceiptInput{taskID, input}); err != nil {
			return result, err
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return result, err
	}
	projectDir := remote.ProjectDir(cwd)
	ctx, cancel := context.WithTimeout(context.Background(), remoteCall)
	session, err := remote.Open(ctx, cfg, cwd)
	cancel()
	if err != nil {
		return result, err
	}
	call := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), remoteCall)
	}
	ctx, cancel = call()
	task, err := session.Project.Show(ctx, taskID)
	cancel()
	if err != nil {
		return result, err
	}
	// The receipt of this launch is read without writing; a launch that starts an agent is refused
	// for its launcher before anything is written, and again under the lock of the receipt.
	retryFailed := !input.Native
	var current *remote.LocalAction
	if stored, found, err := session.PeekAction("task-launch", launchReceiptInput{task.TaskID, input}); err != nil {
		return result, err
	} else if found {
		current = &stored
	}
	if err := gateLaunch(cfg, launcherOverride, launchWouldStart(current, retryFailed)); err != nil {
		return result, err
	}
	journal, _, err := session.BeginActionGated("task-launch", launchReceiptInput{task.TaskID, input}, retryFailed, actionGate(cfg, launcherOverride, retryFailed))
	if err != nil {
		return result, err
	}
	defer journal.Close()
	snapshot := launchSnapshot(journal.Value)
	params := receipt.Params{}
	if receipt.Replay(snapshot, params) {
		if len(journal.Value.Result) == 0 {
			return result, launchError("remote.launch_reconciliation_required", journal.Path)
		}
		return completedRemoteLaunch(journal)
	}
	if receipt.Settled(snapshot, params) {
		return result, launchError("remote.native_attempt_settled", journal.Path)
	}
	if !receipt.Startable(snapshot, params) {
		ctx, cancel := call()
		defer cancel()
		return result, recoverRemoteLaunch(ctx, session, journal)
	}
	// stopBeforeClaim is a checkpoint before the claim request of this attempt. The receipt was
	// classified first: a replayed, settled, or recovered earlier attempt keeps its own result, so
	// from here the server has no change of this attempt and the interruption proves the card
	// unclaimed. The deferred removal deletes the task file.
	stopBeforeClaim := func() error {
		err := input.Interrupt.checkpoint()
		proveCancelled(err, task.TaskID, cancelUnclaimed)
		return err
	}
	if err := stopBeforeClaim(); err != nil {
		return result, err
	}
	if !input.Takeover && task.State != "todo" {
		return result, launchError("launch.start_only_accepts_tasks_in_todo_is_in", task.TaskID, task.State)
	}
	original := task.Text
	kind, err := board.CardTextSize(original)
	if err != nil {
		return result, err
	}
	// A new execution starts from the start branch on the registered remote,
	// resolved before the claim so a refusal leaves the card in todo with no
	// generation, baseline, worktree or task branch. A takeover keeps the base
	// its restart chose.
	startBase, branch := "", ""
	// references checks the start base for the project reference of the executing agent,
	// once the agent is known; the takeover keeps the base and is not checked.
	var references *startReferenceCheck
	// resolveStartBase resolves the start branch and its base. It runs again
	// when a stale policy revision refreshed the policy before the claim, so
	// the base follows the branch model the claim's snapshot will record.
	resolveStartBase := func() error {
		if input.Takeover || session.Info.Remote == "" {
			return nil
		}
		ctx, cancel := call()
		snapshot, err := branchSnapshotOf(ctx, session, task)
		cancel()
		if err != nil {
			return err
		}
		next, err := startBranch(cfg, original, snapshot)
		if err != nil || next == branch {
			return err
		}
		ctx, cancel = context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		base, err := session.ResolveStartBase(ctx, cwd, next)
		if err != nil {
			return err
		}
		if references != nil {
			if err := references.check(ctx, base, next); err != nil {
				return err
			}
		}
		startBase, branch = base, next
		return nil
	}
	if err := resolveStartBase(); err != nil {
		return result, err
	}
	var restart remoteRestart
	if input.Takeover {
		ctx, cancel := call()
		restart, err = prepareRemoteRestart(ctx, session, task, cwd, input)
		cancel()
		if err != nil {
			return result, err
		}
		if input.Native {
			agentOverride = restart.Session.Agent
		}
	}
	if session.Info.Remote != "" {
		sourceDir := cwd
		if restart.SourceDir != "" {
			sourceDir = restart.SourceDir
		}
		ctx, cancel := call()
		err := checkMainWorktree(ctx, sourceDir)
		cancel()
		if err != nil {
			return result, err
		}
	}
	mode := execStart
	if input.Takeover {
		mode = execTakeover
	}
	if input.Native {
		mode = execContinue
	}
	tier := executionTier(kind, original)
	choice, err := resolveExecution(cfg, original, tier, agentOverride, mode)
	if err != nil {
		return result, err
	}
	agentName := choice.Agent
	if !config.HasAgent(agentName) {
		return result, unavailableAgentError(cfg, agentName)
	}
	if !input.Takeover {
		// The base is checked before the claim, so a refusal leaves the card in todo with no
		// generation, baseline, worktree or task branch.
		references = &startReferenceCheck{cwd: cwd, agent: agentName, local: session.Info.Remote == "" || api.IsLocalRemote(session.Info.Remote)}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		err := references.check(ctx, startBase, branch)
		cancel()
		if err != nil {
			return result, err
		}
	}
	launcher := launcherOverride
	if launcher == "" {
		launcher = cfg.Launcher
	}
	plan, err := prepareLaunch(launcher, projectDir, verb)
	if err != nil {
		return result, err
	}
	if err := applyAgentDelivery(&plan, cfg, agentName); err != nil {
		return result, err
	}
	plan.warning = func(message string) { result.Warnings = append(result.Warnings, message) }
	program, err := requireAgentProgram(agentName, cfg)
	if err != nil {
		return result, err
	}
	// The Code Mode intent is decided before the claim and frozen with the
	// session; every invocation of this launch below injects the same value.
	codeMode := launchCodeMode(journal, input.Native, restart.Subject, agentName, program, cfg, func(message string) { result.Warnings = append(result.Warnings, message+"\n") })
	if err := stopBeforeClaim(); err != nil {
		return result, err
	}
	agentDef := config.AgentFor(agentName)
	sessionVal := agentDef.Session
	sessionDef := &sessionVal
	provider, err := sessionProviderFor(cfg, agentName, sessionDef)
	if err != nil {
		return result, err
	}
	deferAllocate := !input.Native && session.Info.Remote != "" && agentDef.Session.Mode == "allocated"
	agentSession := restart.Session
	if !input.Native {
		allocLaunch := sessionLaunch{
			AgentName:  agentName,
			AgentDef:   agentDef,
			TaskID:     task.TaskID,
			Kind:       launchKindCard,
			Model:      choice.Model,
			Effort:     choice.Effort,
			CWD:        projectDir,
			ClientHome: session.Home,
			Program:    program,
			Definition: sessionDef,
			Budget:     plan.launchTimeout,
		}
		if deferAllocate {
			// Preflight the allocator before claiming; the actual allocation
			// runs once PrepareWorktree establishes the final launchDir so
			// cwd-bound allocators bind to the generation worktree.
			if err = requireSessionAllocator(provider, allocLaunch); err == nil {
				agentSession = AgentSession{Agent: agentName}
			}
		} else {
			agentSession, err = journalAgentSession(journal, allocLaunch, cfg)
		}
	}
	if input.Native {
		if err := refuseNativeResume(task.TaskID, original, plan); err != nil {
			return result, err
		}
	}
	if err != nil {
		return result, err
	}
	if err := stopBeforeClaim(); err != nil {
		return result, err
	}
	// A native resume of a bare session proves the session first; when it
	// cannot, it starts a new session and records it as a start does.
	newSessionWarning := ""
	if input.Native && provider.Resumable() && agentSession.Reference == "" {
		ctx, cancel := call()
		agentSession, newSessionWarning = proveNativeResumeSession(ctx, provider, session, *restart.Subject, agentSession, board.MetadataFrom(original, board.FieldStartedAt), cwd)
		cancel()
	}
	// resumeSession says that this launch continues the recorded session with its
	// context. It selects both the resume argv template and the resume prompt.
	resumeSession := input.Native && provider.Resumable() && newSessionWarning == ""
	initialSession := agentSession.Render()
	// A launch that discovers the session on a launcher that marks or reports
	// it records the discovered id on the server card, the execution record,
	// the journal, and the credential alike. Otherwise routing, dismiss, and
	// native resume compare a bare agent name against the full identity.
	caps := plan.capabilities()
	persistSession := !resumeSession && sessionDiscovers(provider) && (sessionPersists(provider) || caps.SessionReport || caps.PaneMetadata)
	discoverSession := caps.PaneMetadata || persistSession
	launchFacts := sessionLaunch{
		AgentName: agentName, AgentDef: agentDef, TaskID: task.TaskID, Kind: launchKindCard,
		Model: choice.Model, Effort: choice.Effort, ClientHome: session.Home,
		CWD: projectDir, Program: program, Definition: sessionDef, Budget: plan.launchTimeout,
	}
	previous, err := snapshotSessions(provider, launchFacts, discoverSession)
	if err != nil {
		return result, err
	}
	window := ""
	if !plan.capabilities().Container {
		window = plan.Launcher
	}
	paths, err := currentInstallPaths()
	if err != nil {
		return result, err
	}
	var body string
	switch {
	case resumeSession:
		body, err = resumeAgentPrompt(task.TaskID, input.Message, paths, task.State, original)
	case input.Takeover:
		body, err = takeoverAgentPrompt(task.TaskID, input.Message, paths, board.MetadataFrom(original, board.FieldOwner), task.State, original)
	default:
		body, err = startAgentPrompt(task.TaskID, paths, taskGroupFrom(original), original)
	}
	if err != nil {
		return result, err
	}
	if input.Takeover {
		body = "Read the current task from the configured server before writing. The embedded card is a pre-handoff snapshot. Reconcile existing receipts and pending external effects before continuing; never repeat an already accepted or completed action blindly.\n\n" + body
		if restart.Dispatch != nil {
			if restart.Request.Dispatch.Mode == "settle-completed" {
				body += "\nThe previous dispatch is completed and is settled atomically with this handoff. Do not reuse its authorization or repeat its work.\n"
			} else {
				instruction, instructionErr := DispatchInstruction(paths, *restart.Dispatch)
				if instructionErr != nil {
					return result, instructionErr
				}
				body += "\n\n" + instruction + "\nOriginal dispatch message:\n" + restart.Dispatch.Input.Message + "\n"
			}
		}
		if input.PendingRequest != "" {
			body = "Begin with read-only reconciliation. Wait for this generation's proposal before any new code changes or external actions: kander request show " + task.TaskID + " " + input.PendingRequest + " --json. It is published after this session is confirmed. Inspect its version and generation, prepare it through the controlled dispatch producer, and accept its business authorization before starting the new round. If it remains absent or is superseded, report the facts and stop; do not invent a replacement.\n\n" + body
		}
	}
	if session.Info.Remote != "" {
		body += "\n\nThe current directory is the worktree and branch prepared for this execution generation. Use this worktree for implementation and keep all predecessor worktrees intact. Task documents and execution authority belong to the configured server project; do not create a local kanban directory.\n"
		if resumeSession {
			body += "Your earlier context may name the worktree and branch of an earlier generation; keep them intact and work only in the current directory.\n"
		}
	}
	body += localRepositoryPrompt(session.Info.Remote)
	taskFile, err := createTaskFile(body, "kander-"+task.TaskID+"-"+verb+"-", taskFileTrailer(paths))
	if err != nil {
		return result, err
	}
	taskFileHandedOff := false
	defer func() {
		if !taskFileHandedOff {
			_ = removeTaskFile(taskFile)
		}
	}()
	prompt, err := headedTaskFileInstruction(paths, verb, task.TaskID, "", 0, taskFile)
	if err != nil {
		return result, err
	}
	launchFacts.Prompt = prompt
	// Validate the template and invocation before claiming; the real session
	// settings and prompt files and final argv are built below once launchDir is final.
	previewDef, previewTemplate, _, err := resolveAgentTemplate(choice.Agent, agentSession, resumeSession, cfg)
	if err != nil {
		return result, err
	}
	previewArgs, err := execArguments(choice, agentSession, resumeSession, cfg)
	if err != nil {
		return result, err
	}
	if _, err := launchInvocation(plan, *program, attachPromptWithTemplate(&plan, previewTemplate, previewArgs, prompt)); err != nil {
		return result, err
	}
	_ = previewDef
	execution := journal.Value.ExecutionID
	result.executionID = execution

	ctx, cancel = call()
	if restart.Continuation != nil {
		if err := remote.VerifyContinuation(ctx, restart.SourceDir, *restart.Continuation); err != nil {
			cancel()
			return result, err
		}
	}
	if restart.Proof != nil {
		state, verifyErr := session.Project.ExecutionState(ctx, task.TaskID, *restart.Proof)
		if verifyErr != nil {
			cancel()
			return result, verifyErr
		}
		if state.Task.Revision != task.Revision {
			cancel()
			return result, &api.Error{Code: api.CodeRevisionConflict, Message: t("remote.delivery_card_changed")}
		}
		observed := observeLocalExecutionEvidence(ctx, session, *restart.Subject)
		if err := refuseUnprovenStop(task.TaskID, observed, input.Native); err != nil {
			cancel()
			return result, err
		}
		presence := observed.Presence
		restart.Request.ObservationTicket, restart.Request.PreviousPresence = state.ObservationTicket, &presence
	}
	// The last checkpoint before the claim, handoff, or takeover request.
	if err := stopBeforeClaim(); err != nil {
		cancel()
		return result, err
	}
	request := api.ClaimRequest{ClientID: session.Client.ClientID(), ExecutionID: execution, Owner: agentName, ExpectedRevision: task.Revision, Start: &api.StartInput{Session: initialSession, Window: window, ExecResolved: choice.record}, PolicyRevision: session.PolicyRevision(), BranchMode: session.BranchMode(), StartOrderID: input.StartOrder}
	var grant api.ClaimGrant
	if input.Takeover {
		request.Decision, request.Dispatch, request.ExpectedGeneration = restart.Request.Decision, restart.Request.Dispatch, restart.Request.ExpectedGeneration
		request.ObservationTicket, request.PreviousPresence = restart.Request.ObservationTicket, restart.Request.PreviousPresence
		if err := freezeRemoteLaunch(journal, task.TaskID, request, restart.Proof, true, taskFile); err != nil {
			cancel()
			return result, err
		}
		if restart.Proof != nil {
			grant, err = session.Project.Handoff(ctx, journal.Value.ClaimKey, task.TaskID, request, *restart.Proof)
		} else {
			grant, err = session.Project.Takeover(ctx, journal.Value.ClaimKey, task.TaskID, request)
		}
	} else {
		if err := freezeRemoteLaunch(journal, task.TaskID, request, nil, false, taskFile); err != nil {
			cancel()
			return result, err
		}
		grant, err = claimJournaled(ctx, session, journal, resolveStartBase)
	}
	cancel()
	if err != nil {
		return result, err
	}
	credential := remote.Credential{
		ServerURL: session.ServerURL, ClientID: session.Client.ClientID(), ProjectID: session.Info.ID, TaskID: grant.Task.TaskID,
		ExecutionID: execution, Generation: grant.Claim.Generation, Token: grant.Token,
		RenewInterval: grant.RenewInterval, TTL: grant.TTL, RenewedAt: time.Now().UTC(), Session: initialSession, Window: window,
		ProjectDir: projectDir, CodeMode: codeMode,
	}
	// The credential carries the Code Mode intent to the next native resume; it is
	// saved before the agent starts, and a failed save stops the launch.
	if err := session.SaveCredential(credential); err != nil {
		return result, err
	}
	if notice, err := ensureRemoteWorker(session.Home); err != nil {
		result.Warnings = append(result.Warnings, t("remote.worker_start_failed", err.Error())+"\n")
	} else if notice != "" {
		result.Warnings = append(result.Warnings, notice+"\n")
	}
	// stopAfterClaim is a checkpoint after the claim and before launchAgent: like a failed
	// workspace preparation it abandons the unlaunched generation with an empty reason. Only a
	// successful rollback or release proves the card state; a failed one keeps the joined error.
	stopAfterClaim := func() error {
		err := input.Interrupt.checkpoint()
		if err == nil {
			return nil
		}
		ctx, cancel := call()
		rollbackErr := abandonUnlaunchedGeneration(ctx, session, credential, input.Takeover, journal, "")
		cancel()
		if rollbackErr != nil {
			return errors.Join(err, rollbackErr)
		}
		proveCancelled(err, task.TaskID, releasedOutcome(input.Takeover))
		return err
	}
	if err := stopAfterClaim(); err != nil {
		return result, err
	}
	own := *credential.Claim()
	executionUpdate := func(u api.ExecutionUpdate) error {
		ctx, cancel := call()
		defer cancel()
		var unresolved remote.LocalAction
		if u.Action == api.ExecutionUnresolve {
			// A lost cleanup response must replay its own frozen update first.
			if len(journal.Value.Result) != 0 {
				return nil
			}
			next, err := nextLaunchReceipt(journal, receipt.Unresolve{})
			if err != nil {
				return err
			}
			unresolved = next
		}
		_, err := session.Project.Execution(ctx, client.NewKey(), task.TaskID, u, own)
		if err == nil && u.Action == api.ExecutionUnresolve {
			journal.Value = unresolved
			return journal.SaveDurable()
		}
		return err
	}
	launchDir := projectDir
	if session.Info.Remote != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		sourceDir := cwd
		if restart.SourceDir != "" {
			sourceDir = restart.SourceDir
		}
		base := restart.Base
		if !input.Takeover {
			base = startBase
		}
		// A checkpoint follows every workspace step; its interruption takes the failure path of
		// the steps below, which abandons the generation.
		baseline, workspaceErr := session.PublishBaseline(ctx, sourceDir, task.TaskID, base, credential)
		if workspaceErr == nil {
			workspaceErr = input.Interrupt.checkpoint()
		}
		var workspace remote.ExecutionWorktree
		if workspaceErr == nil {
			workspace, workspaceErr = session.PrepareWorktree(ctx, sourceDir, baseline.Commit, credential)
		}
		if workspaceErr == nil {
			workspaceErr = input.Interrupt.checkpoint()
		}
		if workspaceErr == nil && restart.Continuation != nil {
			workspaceErr = session.RestoreContinuation(ctx, workspace, *restart.Continuation, credential)
			if workspaceErr == nil {
				workspaceErr = input.Interrupt.checkpoint()
			}
		}
		cancel()
		if workspaceErr == nil {
			launchDir = workspace.Path
			credential.Worktree, credential.Branch, credential.BaseCommit = workspace.Path, workspace.Branch, workspace.Base
			// Keep projectDir as the terminal project key so every task of the
			// same project shares one session (such as tmux-session) while the
			// agent starts in its generation worktree (launchDir). On native
			// restart, restart.SourceDir is the previous generation's worktree
			// in the same repository, so projectDir is still this project's
			// main worktree.
			plan, workspaceErr = prepareLaunch(launcher, projectDir, verb)
		}
		if workspaceErr == nil {
			workspaceErr = applyAgentDelivery(&plan, cfg, agentName)
		}
		if workspaceErr == nil {
			plan.warning = func(message string) { result.Warnings = append(result.Warnings, message) }
		}
		if workspaceErr == nil {
			workspaceErr = executionUpdate(api.ExecutionUpdate{Action: api.ExecutionWorkspace, Branch: workspace.Branch, ExpectedRevision: grant.Task.Revision})
		}
		if workspaceErr == nil {
			workspaceErr = input.Interrupt.checkpoint()
		}
		if workspaceErr == nil {
			launchFacts.CWD, launchFacts.Budget = launchDir, plan.launchTimeout
			if deferAllocate {
				agentSession, workspaceErr = journalDeferredAgentSession(journal, launchFacts, cfg)
				if workspaceErr == nil {
					credential.Session = agentSession.Render()
					workspaceErr = remote.WriteCredential(session.Home, credential)
				}
			}
		}
		if workspaceErr == nil {
			previous, workspaceErr = snapshotSessions(provider, launchFacts, discoverSession)
		}
		if workspaceErr == nil {
			workspaceErr = input.Interrupt.checkpoint()
		}
		if workspaceErr != nil {
			ctx, cancel := call()
			rollbackErr := abandonUnlaunchedGeneration(ctx, session, credential, input.Takeover, journal, "")
			cancel()
			workspaceErr = codeMainWorktree(workspaceErr)
			if rollbackErr != nil {
				return result, errors.Join(workspaceErr, rollbackErr)
			}
			// Only an interruption is proved cancelled here; a step's own error keeps its result.
			proveCancelled(workspaceErr, task.TaskID, releasedOutcome(input.Takeover))
			return result, workspaceErr
		}
	}
	promptAttempted := false
	// The delivery point is the first moment the agent may receive the task: the prompt of a
	// pane delivery, otherwise the agent command that carries it in argv. A signal that came
	// first fails the hook, so nothing is sent and the judgement below cleans up.
	panePrompt, foreground := plan.usesPanePrompt(), plan.OccupiesTerminal()
	plan.beforePrompt = func() error {
		if err := input.Interrupt.deliver(false); err != nil {
			return err
		}
		promptAttempted = true
		return saveLaunchTransition(journal, receipt.EnterPromptAttempted{}, false)
	}
	// The receipt must say sent before the command goes out, also after a system crash: the
	// receipt stop proof reads a pending value as a command that was never sent.
	plan.beforeAgentCommand = func() error {
		check := input.Interrupt.checkpoint
		if !panePrompt {
			check = func() error { return input.Interrupt.deliver(foreground) }
		}
		if err := check(); err != nil {
			return err
		}
		return saveLaunchTransition(journal, receipt.MarkCommandSent{}, true)
	}
	if input.Interrupt != nil {
		plan.interrupted = input.Interrupt.checkpoint
	}
	plan.judge = func() launchVerdict {
		ctx, cancel := call()
		defer cancel()
		state, err := session.Project.ExecutionState(ctx, task.TaskID, own)
		superseded := api.IsCode(err, api.CodeHeldByOther) || api.IsCode(err, api.CodeLeaseInvalid) || api.IsCode(err, api.CodeTakenOver) || (err == nil && state.Standing.Superseded)
		return judgeLaunchPlan(superseded, err == nil, err == nil && state.Standing.Evidence, promptAttempted)
	}

	if !plan.capabilities().Container {
		plan.processRecord = func(pid int, running func() bool) <-chan struct{} {
			done := make(chan struct{})
			defer close(done)
			facts, err := process.ObserveStarted(context.Background(), pid, running)
			if err == nil {
				promptAttempted = true
				credential.AgentPID, credential.AgentStart = facts.PID, facts.Start
				credential.BootID, err = process.BootIdentity()
			}
			if err == nil {
				err = remote.WriteCredential(session.Home, credential)
			}
			if err != nil {
				result.Warnings = append(result.Warnings, err.Error()+"\n")
			}
			return done
		}
	}
	var launchStart time.Time
	var paneCB func() (AgentSession, error)
	if discoverSession {
		paneCB = func() (AgentSession, error) {
			if agentSession.Reference != "" || !sessionDiscovers(provider) {
				return agentSession, nil
			}
			launchFacts.Start = launchStart
			ref, err := discoverLaunchSession(provider, launchFacts, previous)
			if err != nil {
				return AgentSession{}, err
			}
			return AgentSession{Agent: agentSession.Agent, Reference: ref}, nil
		}
	}
	if persistSession {
		plan.sessionFinalize = func(effective AgentSession) error {
			credential.Session = effective.Render()
			journal.Value.Session = credential.Session
			if err := journal.Save(); err != nil {
				return err
			}
			if err := remote.WriteCredential(session.Home, credential); err != nil {
				return err
			}
			_ = startRemoteWorker(session.Home)
			return executionUpdate(api.ExecutionUpdate{Action: api.ExecutionConfirm, SessionBefore: initialSession, SessionAfter: effective.Render()})
		}
	}
	var location func(LaunchOutcome) error
	if plan.capabilities().Container {
		location = func(outcome LaunchOutcome) error {
			next, err := nextLaunchReceipt(journal, receipt.RecordWindow{})
			if err != nil {
				return err
			}
			credential.Window = locationOf(plan, outcome)
			next.Window = credential.Window
			journal.Value = next
			if err := journal.Save(); err != nil {
				return err
			}
			if err := remote.WriteCredential(session.Home, credential); err != nil {
				return err
			}
			return executionUpdate(api.ExecutionUpdate{Action: api.ExecutionWindow, Window: credential.Window})
		}
	}
	if err := stopAfterClaim(); err != nil {
		return result, err
	}
	// launchAgent starts the agent in the parent of root; the server-mode
	// root is only that anchor, never a board. Render session_settings only now
	// that launchDir equals the generation worktree (or projectDir without a
	// remote) so the settings file carries the actual launch directory.
	launchRoot := filepath.Join(launchDir, "task-context")
	prepared, err := prepareExecArguments(choice, agentSession, resumeSession, cfg, sessionSettingsSpec{
		LaunchDir:        filepath.Dir(launchRoot),
		Prefix:           task.TaskID,
		ClientHome:       session.Home,
		TaskID:           task.TaskID,
		Prompt:           prompt,
		MovePromptToPane: plan.renameMovesPrompt(),
	})
	if err != nil {
		ctx, cancel := call()
		rollbackErr := abandonUnlaunchedGeneration(ctx, session, credential, input.Takeover, journal, "")
		cancel()
		if rollbackErr != nil {
			return result, errors.Join(err, rollbackErr)
		}
		return result, err
	}
	keepSessionSettings := false
	defer func() {
		if !keepSessionSettings {
			removeSessionSettingsFile(prepared.SettingsFile)
			removeLaunchPromptFile(prepared.PromptFile)
		}
	}()
	launchFacts.PromptFile = prepared.PromptFile
	inv, err := launchInvocation(plan, *program, attachPromptWithTemplate(&plan, prepared.Template, prepared.Args, prompt))
	if err != nil {
		ctx, cancel := call()
		rollbackErr := abandonUnlaunchedGeneration(ctx, session, credential, input.Takeover, journal, "")
		cancel()
		if rollbackErr != nil {
			return result, errors.Join(err, rollbackErr)
		}
		return result, err
	}
	inv = withInvocationEnvironment(plan, inv, agentLaunchEnvironment(
		config.AgentFor(agentName), *program, filepath.Dir(launchRoot), task.TaskID, launchKindCard,
		agentSession.Reference, choice.Model, choice.Effort, prepared.SettingsFile,
	))
	inv = withInvocationEnvironment(plan, inv, agentStartEnvironment(execution, input.StartOrder, agentName, codeMode))
	if err := saveLaunchTransition(journal, receipt.EnterLaunching{}, true); err != nil {
		return result, err
	}
	name := windowName(board.Entry{TaskID: task.TaskID}, original)
	launchStart = nowFn()
	plan.diagnostics = &launchDiagnostics{}
	outcome, err := launchAgent(plan, launchRoot, name, inv, location, paneCB, &agentSession, true)
	result.TaskID, result.Size, result.Tier, result.Agent = task.TaskID, kind, tier, agentName
	result.Plan, result.Outcome = plan, outcome
	if err != nil {
		failure := asLaunchFailure(err)
		result.Outcome = failure.Outcome
		if failure.Verdict == verdictSuperseded {
			keepSessionSettings = true
			result.Superseded = true
			taskFileHandedOff = true
			return result, nil
		}
		diagnosticOutcome := "unresolved"
		if liveLaunchCleanup(failure) {
			ctx, cancel := call()
			rollbackErr := abandonUnlaunchedGenerationFn(ctx, session, credential, input.Takeover, journal, plan.diagnostics.rollbackReason(failure.Err))
			cancel()
			if rollbackErr == nil {
				proveCancelled(failure.Err, task.TaskID, releasedOutcome(input.Takeover))
				diagnostic := plan.diagnostics.persist(session, credential, plan, failure.Outcome, verb, input.Takeover, "rolled_back", failure.Err, &result.Warnings)
				diagnostic.err = failure.Err
				return result, diagnostic
			}
			diagnosticOutcome = "rollback_failed"
			err = errors.Join(failure.Err, rollbackErr)
		}
		keepSessionSettings = true
		taskFileHandedOff = true
		if failure.CloseError != "" {
			diagnosticOutcome = "rollback_failed"
			err = errors.Join(failure.Err, errors.New(failure.CloseError))
		}
		reason := failure.Err.Error()
		if err != nil {
			reason = err.Error()
		}
		reason = unresolvedReason(reason, unresolvedPaneStatus(plan, failure.Outcome.Pane))
		window := credential.Window
		if failure.Outcome.Container != "" {
			window = locationOf(plan, failure.Outcome)
		}
		if recordErr := executionUpdate(api.ExecutionUpdate{Action: api.ExecutionUnresolve, Window: window, Reason: reason}); recordErr != nil {
			result.Warnings = append(result.Warnings, recordErr.Error()+"\n")
		}
		unresolved := &UnresolvedError{TaskID: task.TaskID, Window: window, Reason: reason, Command: "kander"}
		unresolved.Unmarked = plan.capabilities().PaneMetadata && failure.Outcome.Container != "" && !failure.Outcome.SessionMarked
		unresolved.Repairable = unresolved.Unmarked && markerRepairable(agentSession.Render())
		if plan.OccupiesTerminal() && failure.Outcome.Wait != nil {
			unresolved.hold = func() { _, _ = failure.Outcome.Wait() }
		}
		diagnostic := plan.diagnostics.persist(session, credential, plan, failure.Outcome, verb, input.Takeover, diagnosticOutcome, failure.Err, &result.Warnings)
		diagnostic.err = unresolved
		return result, diagnostic
	}
	taskFileHandedOff = true
	keepSessionSettings = true
	if input.Native && !provider.Resumable() {
		result.Warnings = append(result.Warnings, t("launch.native_resume_new_session", agentName)+"\n")
	}
	if newSessionWarning != "" {
		result.Warnings = append(result.Warnings, newSessionWarning+"\n")
	}
	if outcome.Process != nil {
		credential.AgentPID = outcome.Process.Pid
		if facts, observeErr := process.ObserveProcess(context.Background(), credential.AgentPID); observeErr == nil {
			credential.AgentStart = facts.Start
			credential.BootID, _ = process.BootIdentity()
		}
		credential.Session = agentSession.Render()
		if credential.Window == "" {
			credential.Window = window
		}
		if err := remote.WriteCredential(session.Home, credential); err != nil {
			result.Warnings = append(result.Warnings, err.Error()+"\n")
		}
	}
	_ = startRemoteWorker(session.Home)
	if !persistSession {
		credential.Session = agentSession.Render()
		if err := remote.WriteCredential(session.Home, credential); err != nil {
			return result, err
		}
		confirm := api.ExecutionUpdate{Action: api.ExecutionConfirm}
		if deferAllocate && agentSession.Render() != initialSession {
			confirm.SessionBefore = initialSession
			confirm.SessionAfter = agentSession.Render()
		}
		if err := executionUpdate(confirm); err != nil {
			// A takeover, an adoption, or a release ended this attempt first.
			if plan.judgeFailure() == verdictSuperseded {
				result.Superseded = true
				return result, nil
			}
			reason := issue.Sanitize(err.Error())
			if recordErr := executionUpdate(api.ExecutionUpdate{Action: api.ExecutionUnresolve, Window: credential.Window, Reason: reason}); recordErr != nil {
				result.Warnings = append(result.Warnings, recordErr.Error()+"\n")
			}
			unresolved := &UnresolvedError{TaskID: task.TaskID, Window: credential.Window, Reason: reason, Command: "kander"}
			if plan.OccupiesTerminal() && outcome.Wait != nil {
				unresolved.hold = func() { _, _ = outcome.Wait() }
			}
			return result, unresolved
		}
	}
	completed, err := nextLaunchReceipt(journal, receipt.Complete{})
	if err != nil {
		return result, err
	}
	completed.Result, err = json.Marshal(taskLaunchReceipt{TaskID: task.TaskID, Size: kind, Tier: tier, Agent: agentName, Launcher: plan.Launcher, Target: plan.Target, Container: outcome.Container, Pane: outcome.Pane, SessionMarked: outcome.SessionMarked})
	if err != nil {
		return result, err
	}
	journal.Value = completed
	if err := journal.Save(); err != nil {
		return result, &UnresolvedError{TaskID: task.TaskID, Window: credential.Window, Reason: err.Error(), Command: "kander"}
	}
	return result, nil
}

// withExecutionIdentity passes KANDER_EXECUTION_ID to the agent. A spawned
// process takes it from the environment; a terminal container only receives
// one typed command, so POSIX prefixes `env NAME=value` and PowerShell
// assigns the variable first.
func withExecutionIdentity(plan LaunchPlan, inv process.ProcessInvocation, execution string) process.ProcessInvocation {
	return withInvocationEnvironment(plan, inv, map[string]string{remote.EnvExecutionID: execution, remote.EnvCoordinatorExecutionID: ""})
}

// agentStartEnvironment is the environment a start passes to its agent: the
// execution identity, the Code Mode variable of the intent, and, for the start
// of a start order, the PATH and the set config_home.env variables of the agent
// that the worker gave this start from its host scan. A terminal container that
// already runs starts a new pane with its own environment, so the pane command
// has to carry them.
func agentStartEnvironment(execution, order, agent, codeMode string) map[string]string {
	values := map[string]string{remote.EnvExecutionID: execution, remote.EnvCoordinatorExecutionID: ""}
	addCodeModeEnvironment(values, codeMode)
	if order == "" {
		return values
	}
	if path := os.Getenv("PATH"); path != "" {
		values["PATH"] = path
	}
	if spec, ok := config.RulesSpec(agent); ok {
		for _, variable := range spec.ConfigEnv {
			if value := os.Getenv(variable.Name); value != "" {
				values[variable.Name] = value
			}
		}
	}
	return values
}
func withInvocationEnvironment(plan LaunchPlan, inv process.ProcessInvocation, values map[string]string) process.ProcessInvocation {
	inv.Env = mergeEnvLayer(maps.Clone(inv.Env), values)
	if !plan.capabilities().Container {
		return inv
	}
	inv.ShellEnv = mergeEnvLayer(maps.Clone(inv.ShellEnv), values)
	return inv
}

// PreviewRemoteStart resolves a server task's local execution configuration
// without claiming it or creating a local card.
func PreviewRemoteStart(ctx context.Context, session *remote.Session, taskID string) (StartPreview, error) {
	task, err := session.Project.Show(ctx, taskID)
	if err != nil {
		return StartPreview{}, err
	}
	cfg, err := loadEffective()
	if err != nil {
		return StartPreview{}, err
	}
	size, err := board.CardTextSize(task.Text)
	if err != nil {
		return StartPreview{}, err
	}
	tier := executionTier(size, task.Text)
	choice, err := resolveExecution(cfg, task.Text, tier, "", execStart)
	if err != nil {
		return StartPreview{}, err
	}
	launcher, err := resolveStartLauncher(cfg.Launcher)
	if err != nil {
		return StartPreview{}, err
	}
	if err := agentPreflight(cfg, choice.Agent); err != nil {
		return StartPreview{}, err
	}
	return StartPreview{TaskID: task.TaskID, State: task.State, Size: size, Tier: tier, Agent: choice.Agent, Launcher: launcher}, nil
}
