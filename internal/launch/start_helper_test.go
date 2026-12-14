package launch

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

var testBeginStartFn = board.BeginTaskStart

// selectTodoForTest resolves one explicit todo card or prompts on stdin for
// tests that drive the local launch harness.
func selectTodoForTest(b board.Board, task string) (board.Entry, error) {
	if task != "" {
		entry, err := board.Locate(b, task)
		if err != nil {
			return board.Entry{}, err
		}
		if entry.State != "todo" {
			return board.Entry{}, launchError("launch.start_only_accepts_tasks_in_todo_is_in", entry.TaskID, entry.State)
		}
		return entry, nil
	}
	var candidates []board.Entry
	for _, entry := range b.Entries {
		if entry.State == "todo" {
			candidates = append(candidates, entry)
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].TaskID < candidates[j].TaskID })
	if len(candidates) == 0 {
		return board.Entry{}, launchError("launch.no_tasks_in_todo")
	}
	for i, entry := range candidates {
		text, err := board.ReadDocument(entry)
		if err != nil {
			return board.Entry{}, err
		}
		fmt.Printf("%d. %s\t%s\n", i+1, entry.TaskID, board.TitleFrom(text))
	}
	reader := bufio.NewReader(os.Stdin)
	for {
		fmt.Print(t("board.choose_a_task_number"))
		line, err := reader.ReadString('\n')
		if err != nil {
			return board.Entry{}, launchError("board.no_task_selected_specify_task_id")
		}
		n, convErr := strconv.Atoi(strings.TrimSpace(line))
		if convErr == nil && n >= 1 && n <= len(candidates) {
			return candidates[n-1], nil
		}
		fmt.Print(t("board.enter_a_number_from_1_to", strconv.Itoa(len(candidates))))
	}
}

// localPreviewStart drives the live execution-resolution and launcher-preflight
// functions against a test board directory without a server.
func localPreviewStart(root, taskID string) (preview StartPreview, err error) {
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
	launcher, err := resolveStartLauncher(cfg.Launcher)
	if err != nil {
		return StartPreview{}, err
	}
	if err := agentPreflight(cfg, choice.Agent); err != nil {
		return StartPreview{}, err
	}
	return StartPreview{TaskID: taskID, State: snapshot.Entry.State, Size: snapshot.Entry.Kind, Tier: tier, Agent: choice.Agent, Launcher: launcher}, nil
}

// localStart drives the live agent-launch pipeline against a test board
// directory for unit tests of argv templates, prompt delivery, session
// discovery, and launcher contracts.
func localStart(root, agentOverride, launcherOverride, taskID string) (result StartResult, err error) {
	if taskID == "" {
		return result, launchError("launch.task_id_is_required")
	}
	var warnings board.WarningLog
	defer func() { result.Warnings = append(warnings.Messages(), result.Warnings...) }()
	loaded, err := board.LoadBoardWithWarnings(root, &warnings)
	if err != nil {
		return result, err
	}
	entry, err := selectTodoForTest(loaded, taskID)
	if err != nil {
		return result, err
	}
	cfg, err := loadEffective()
	if err != nil {
		return result, err
	}
	original, err := board.ReadDocument(entry)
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
		AgentName: agentName, AgentDef: agentDef, TaskID: entry.TaskID, Kind: launchKindCard,
		Model: choice.Model, Effort: choice.Effort, CWD: parentDir(root), Program: program, Budget: plan.launchTimeout,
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
		LaunchDir: filepath.Dir(root), Prefix: entry.TaskID, TaskID: entry.TaskID,
		Prompt: prompt, MovePromptToPane: plan.renameMovesPrompt(),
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
	moved, err := testBeginStartFn(entry, root, board.TaskStartInput{Owner: agentName, Session: initialSession, Window: window, ExecResolved: choice.record})
	if err != nil {
		return result, err
	}
	name := windowName(entry, original)
	var launchStart time.Time
	var paneCB func() (AgentSession, error)
	if discoverSession {
		paneCB = func() (AgentSession, error) {
			if session.Reference != "" || !sessionDiscovers(provider) {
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
	var loc func(LaunchOutcome) error
	if plan.capabilities().Container {
		loc = func(outcome LaunchOutcome) error {
			_, err := board.RecordExecutionWindow(root, moved, locationOf(plan, outcome), "")
			return err
		}
	}
	launchStart = nowFn()
	outcome, err := launchAgent(plan, root, name, inv, loc, paneCB, &session)
	result.TaskID, result.Size, result.Tier, result.Agent = moved.TaskID, moved.Kind, tier, agentName
	result.Plan, result.Outcome = plan, outcome
	if err != nil {
		failure := asLaunchFailure(err)
		result.Outcome = failure.Outcome
		_ = board.RollbackDocument(root, moved, original, entry.State)
		keepSessionSettings = !shouldRemoveSessionSettings(failure)
		err = failure.Err
	} else {
		taskFileHandedOff = true
		keepSessionSettings = true
		if !persistSession {
			err = board.ConfirmTaskStart(root, moved)
		}
	}
	if errors.Is(err, board.ErrExecutionSuperseded) {
		result.Superseded = true
		return result, nil
	}
	return result, err
}

// commandStart starts one card of a local test board and reports the result.
func commandStart(root, agentOverride, launcherOverride, taskID string) error {
	if taskID == "" {
		loaded, err := board.LoadBoard(root)
		if err != nil {
			return err
		}
		entry, err := selectTodoForTest(loaded, "")
		if err != nil {
			return err
		}
		taskID = entry.TaskID
	}
	result, err := localStart(root, agentOverride, launcherOverride, taskID)
	for _, warning := range result.Warnings {
		fmt.Fprint(os.Stderr, warning)
	}
	if err != nil {
		return err
	}
	if result.Superseded {
		stepAside(result.TaskID, result.Plan, result.Outcome)
		return nil
	}
	return reportLaunch(t("launch.started"), board.Entry{TaskID: result.TaskID, Kind: result.Size}, result.Tier, result.Agent, result.Plan, result.Outcome)
}

// startOrchestratorLocal runs the orchestrator start against the cards of a
// local board root, without a server session.
func startOrchestratorLocal(request OrchestrateRequest) (OrchestrateResult, error) {
	var warnings board.WarningLog
	cfg, err := loadEffective()
	if err != nil {
		return OrchestrateResult{}, err
	}
	loaded, err := board.LoadBoardWithWarnings(request.Root, &warnings)
	if err != nil {
		return OrchestrateResult{}, err
	}
	result, err := startOrchestrator(request, cfg, loaded, nil)
	result.Warnings = append(warnings.Messages(), result.Warnings...)
	return result, err
}
