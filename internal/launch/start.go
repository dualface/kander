package launch

import (
	"errors"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

// StartResult describes a started task. Foreground callers must consume Outcome.Wait.
type StartResult struct {
	executionID string
	TaskID      string
	Size        string
	Tier        string
	Agent       string
	Plan        LaunchPlan
	Outcome     LaunchOutcome
	// Superseded: a takeover, an adoption, or a release ended this start attempt
	// first. The start stepped aside and that is not a failure.
	Superseded bool
	Warnings   []string
}

// Start starts one explicit todo task without printing. It preserves the CLI's
// preflight, claim and rollback protocol; the caller owns result presentation. A
// late failure with executor evidence returns an *UnresolvedError.
func Start(root, agentOverride, launcherOverride, taskID string) (result StartResult, err error) {
	if taskID == "" {
		return result, launchError("launch.task_id_is_required")
	}
	var warnings board.WarningLog
	defer func() { result.Warnings = append(warnings.Messages(), result.Warnings...) }()
	loaded, err := board.LoadBoardWithWarnings(root, &warnings)
	if err != nil {
		return result, err
	}
	entry, err := selectTodo(loaded, taskID)
	if err != nil {
		return result, err
	}
	cfg, err := loadEffective()
	if err != nil {
		return result, err
	}
	original, err := readDocumentFn(entry)
	if err != nil {
		return result, err
	}
	if problem := board.ValidateMutable(entry, original); problem != nil {
		return result, problem
	}
	tier := executionTier(entry.Kind, original)
	choice, err := resolveExecution(cfg, original, tier, agentOverride, execStart)
	if err != nil {
		return result, err
	}
	agentName := choice.Agent
	if !config.HasAgent(agentName) {
		return result, unavailableAgentError(cfg, agentName)
	}
	launcher := launcherOverride
	if launcher == "" {
		launcher = cfg.Launcher
	}
	plan, err := prepareLaunch(launcher, parentDir(root), "start")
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
	agentDef := config.AgentFor(agentName)
	session, err := newAgentSessionWithContext(sessionLaunch{
		AgentName: agentName,
		AgentDef:  agentDef,
		TaskID:    entry.TaskID,
		Kind:      launchKindCard,
		Model:     choice.Model,
		Effort:    choice.Effort,
		CWD:       parentDir(root),
		Program:   program,
		Budget:    plan.launchTimeout,
	}, cfg)
	if err != nil {
		return result, err
	}
	sessionVal := agentDef.Session
	sessionDef := &sessionVal
	provider, err := sessionProviderFor(cfg, agentName, sessionDef)
	if err != nil {
		return result, err
	}
	initialSession := session.Render()
	persistSession := sessionPersists(provider) || (plan.capabilities().SessionReport && sessionDiscovers(provider))
	discoverSession := plan.capabilities().PaneMetadata || persistSession
	launchFacts := sessionLaunch{
		AgentName: agentName, AgentDef: agentDef, TaskID: entry.TaskID, Kind: launchKindCard,
		Model: choice.Model, Effort: choice.Effort, CWD: parentDir(root), Program: program,
		Definition: sessionDef, Budget: plan.launchTimeout,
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
	body, err := startAgentPrompt(entry.TaskID, paths, taskGroupFrom(original), original)
	if err != nil {
		return result, err
	}
	taskFile, err := createTaskFile(body, "kander-"+entry.TaskID+"-start-", taskFileTrailer(paths))
	if err != nil {
		return result, err
	}
	taskFileHandedOff := false
	defer func() {
		if !taskFileHandedOff {
			_ = removeTaskFile(taskFile)
		}
	}()
	prompt, err := headedTaskFileInstruction(paths, "start", entry.TaskID, "", 0, taskFile)
	if err != nil {
		return result, err
	}
	launchFacts.Prompt = prompt
	prepared, err := prepareExecArguments(choice, session, false, cfg, sessionSettingsSpec{
		LaunchDir:        filepath.Dir(root),
		Prefix:           entry.TaskID,
		TaskID:           entry.TaskID,
		Prompt:           prompt,
		MovePromptToPane: plan.renameMovesPrompt(),
	})
	if err != nil {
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
		return result, err
	}
	inv = withInvocationEnvironment(plan, inv, agentLaunchEnvironment(
		config.AgentFor(agentName), *program, filepath.Dir(root), entry.TaskID, launchKindCard,
		session.Reference, choice.Model, choice.Effort, prepared.SettingsFile,
	))
	moved, err := beginStartFn(entry, root, board.TaskStartInput{Owner: agentName, Session: initialSession, Window: window, ExecResolved: choice.record})
	if err != nil {
		return result, err
	}
	plan.judge = lateFailureJudge(root, moved)
	if !plan.capabilities().Container {
		plan.processRecord = processRecorder(root, moved, plan, taskFile)
	}
	name := windowName(entry, original)
	var launchStart time.Time
	paneCB := (func() (AgentSession, error))(nil)
	if discoverSession {
		paneCB = func() (AgentSession, error) {
			if session.Reference != "" {
				return session, nil
			}
			if !sessionDiscovers(provider) {
				return session, nil
			}
			launchFacts.TaskID, launchFacts.Start = moved.TaskID, launchStart
			ref, err := discoverLaunchSession(provider, launchFacts, previous)
			if err != nil {
				return AgentSession{}, err
			}
			return AgentSession{Agent: session.Agent, Reference: ref}, nil
		}
	}
	if persistSession {
		plan.sessionFinalize = func(effective AgentSession) error {
			return board.ConfirmTaskStartSession(root, moved, initialSession, effective.Render())
		}
	}
	loc := (func(LaunchOutcome) error)(nil)
	if plan.capabilities().Container {
		loc = recordWindowLocation(root, plan, moved, execChoice{})
	}
	launchStart = nowFn()
	outcome, err := launchAgent(plan, root, name, inv, loc, paneCB, &session)
	result.TaskID, result.Size, result.Tier, result.Agent = moved.TaskID, moved.Kind, tier, agentName
	result.Plan, result.Outcome = plan, outcome
	if err != nil {
		failure := asLaunchFailure(err)
		result.Outcome = failure.Outcome
		err = settleFailedLaunch(root, plan, moved, entry.State, failure, original)
		// Only a finished rollback leaves no executor to read the task file.
		taskFileHandedOff = err != failure.Err
		keepSessionSettings = !shouldRemoveSessionSettings(failure) || taskFileHandedOff
	} else {
		taskFileHandedOff = true
		keepSessionSettings = true
		if !persistSession {
			if err = confirmStartFn(root, moved); err != nil {
				err = settleAfterLaunch(root, plan, moved, entry.State, outcome, err, original)
			}
		}
	}
	if errors.Is(err, board.ErrExecutionSuperseded) {
		result.Superseded = true
		return result, nil
	}
	return result, err
}

// StartPreview contains read-only defaults for a start confirmation.
type StartPreview struct {
	Warnings []string
	TaskID   string
	State    string
	Size     string
	Tier     string
	Agent    string
	Launcher string
}

// PreviewStart resolves task size, configured agent and launcher without claiming
// a task, allocating a session or creating a terminal container.
func PreviewStart(root, taskID string) (preview StartPreview, err error) {
	var warnings board.WarningLog
	defer func() { preview.Warnings = warnings.Messages() }()
	snapshot, err := board.ReadSnapshotWithWarnings(root, taskID, &warnings)
	if err != nil {
		return StartPreview{}, err
	}
	cfg, err := loadEffective()
	if err != nil {
		return StartPreview{}, err
	}
	tier := executionTier(snapshot.Entry.Kind, snapshot.Text)
	choice, err := resolveExecution(cfg, snapshot.Text, tier, "", execStart)
	if err != nil {
		return StartPreview{}, err
	}
	agent := choice.Agent
	launcher, err := resolveStartLauncher(cfg.Launcher)
	if err != nil {
		return StartPreview{}, err
	}
	// The TUI moves a backlog card to todo after this preview, so an agent
	// this version cannot use is refused here, before that move.
	if err := agentPreflight(cfg, agent); err != nil {
		return StartPreview{}, err
	}
	return StartPreview{TaskID: taskID, State: snapshot.Entry.State, Size: snapshot.Entry.Kind, Tier: tier, Agent: agent, Launcher: launcher}, nil
}

// StartProblem runs, read-only, the checks the TUI start path makes for one
// backlog card: the todo gate of the backlog -> todo move, then the card form
// check of Start. It returns the first check the card fails, or nil. It reads
// no configuration, and nothing is moved, written or launched.
func StartProblem(entry board.Entry, text string) error {
	if problem := board.ValidateTodoContract(entry.Kind, text); problem != nil {
		return problem
	}
	return board.ValidateMutable(entry, text)
}
