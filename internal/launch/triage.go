package launch

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/process"
)

// TriagePreview contains the configured execution agent and launcher an
// unstarted takeover would use. The TUI resolves it before confirming a
// session, so it can point the user at the CLI for launchers that need the
// terminal of the caller.
type TriagePreview struct {
	Agent    string
	Launcher string
}

// PreviewTriage resolves the configured standard-tier agent and launcher without
// allocating a session or creating a container. A card does not exist yet, so
// the standard tier is the documented default of the takeover entry.
func PreviewTriage(agentOverride, launcherOverride string) (TriagePreview, error) {
	cfg, err := loadEffective()
	if err != nil {
		return TriagePreview{}, err
	}
	agent, launcher, err := sessionDefaults(cfg, "standard", agentOverride, launcherOverride)
	if err != nil {
		return TriagePreview{}, err
	}
	return TriagePreview{Agent: agent, Launcher: launcher}, nil
}

// StartTriage starts a prepared issue session without writing board state.
// Refinement reads the existing backlog card for its language and state. The
// selected prompt defines investigation, refinement, or result authority. A
// failed start closes its container and removes its temporary task file.
func StartTriage(request issue.TriageLaunch) (result issue.TriageOutcome, err error) {
	if journal := request.Action; journal != nil && journal.Value.Phase != "prepared" && journal.Value.Phase != "starting" && journal.Value.Phase != "session-ready" {
		if journal.Value.Phase == "complete" && json.Unmarshal(journal.Value.Result, &result) == nil {
			return result, nil
		}
		return result, launchError("remote.launch_reconciliation_required", journal.Path)
	}
	var warnings board.WarningLog
	defer func() { result.Warnings = append(warnings.Messages(), result.Warnings...) }()

	if err := request.Repository.Validate(); err != nil {
		return result, err
	}
	if request.Number <= 0 {
		return result, issue.NewError(issue.ErrorInvalidQuery, "number", strconv.Itoa(request.Number))
	}
	if strings.TrimSpace(request.Root) == "" {
		return result, launchError("launch.board_root_is_required")
	}
	if err := validateTriageEvidence(request); err != nil {
		return result, err
	}
	cfg, err := loadEffective()
	if err != nil {
		return result, err
	}
	agent, launcher, err := sessionDefaults(cfg, "standard", request.Agent, request.Launcher)
	if err != nil {
		return result, err
	}
	projectDir := request.ProjectDir
	if projectDir == "" {
		projectDir = parentDir(request.Root)
	}
	plan, err := prepareLaunch(launcher, projectDir, "triage")
	if err != nil {
		return result, err
	}
	if request.RefineCard && plan.OccupiesTerminal() {
		return result, launchError("launch.refinement_requires_container")
	}
	if err := applyAgentDelivery(&plan, cfg, agent); err != nil {
		return result, err
	}
	plan.warning = func(message string) { result.Warnings = append(result.Warnings, message) }
	program, err := requireAgentProgram(agent, cfg)
	if err != nil {
		return result, err
	}
	triageModels := cfg.Models.Kanban[agent]
	agentDef := config.AgentFor(agent)
	sessionVal := agentDef.Session
	launchFacts := sessionLaunch{
		AgentName:  agent,
		AgentDef:   agentDef,
		Kind:       launchKindTriage,
		Model:      config.KanbanModelFor(triageModels, "standard"),
		Effort:     config.KanbanEffortFor(triageModels, "standard"),
		CWD:        projectDir,
		Program:    program,
		Definition: &sessionVal,
		Budget:     plan.launchTimeout,
	}
	session, err := journalAgentSession(request.Action, launchFacts, cfg)
	if err != nil {
		return result, err
	}
	var discoverProvider sessionProvider
	var previous map[string]struct{}
	if agentDef.Session.Mode == "discovered" && session.Reference == "" {
		discoverProvider, err = sessionProviderFor(cfg, agent, launchFacts.Definition)
		if err != nil {
			return result, err
		}
		previous, err = snapshotSessions(discoverProvider, launchFacts, true)
		if err != nil {
			return result, err
		}
	}
	paths, err := currentInstallPaths()
	if err != nil {
		return result, err
	}
	body, err := triageAgentPrompt(request, paths)
	if err != nil {
		return result, err
	}
	prefix := "kander-issue-" + issue.TriageDirectoryName(request.Repository, request.Number) + "-triage-"
	taskFile, err := createTaskFile(body, prefix, taskFileTrailer(paths))
	if err != nil {
		return result, err
	}
	handedOff := false
	defer func() {
		if !handedOff {
			_ = removeTaskFile(taskFile)
		}
	}()
	kind := "triage"
	if request.ResultSync {
		kind = "result"
	} else if request.RefineCard {
		kind = "refine"
	}
	prompt, err := headedTaskFileInstruction(paths, kind, "", triageTarget(request.Repository, request.Number), 0, taskFile)
	if err != nil {
		return result, err
	}
	launchRoot := filepath.Join(projectDir, "task-context")
	window := triageWindowName(request.Repository, request.Number)
	prepared, err := prepareKanbanArguments(agent, cfg.Models.Kanban[agent], "standard", session, false, cfg, sessionSettingsSpec{
		LaunchDir:        filepath.Dir(launchRoot),
		Prefix:           window,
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
	inv, err := launchInvocation(plan, *program, attachPromptWithTemplate(&plan, prepared.Template, prepared.Args, prompt))
	if err != nil {
		return result, err
	}
	inv = withInvocationEnvironment(plan, inv, agentLaunchEnvironment(
		config.AgentFor(agent), *program, filepath.Dir(launchRoot), "", launchKindTriage,
		session.Reference, config.KanbanModelFor(triageModels, "standard"), config.KanbanEffortFor(triageModels, "standard"), prepared.SettingsFile,
	))
	var location func(LaunchOutcome) error
	if request.Action != nil {
		location = func(outcome LaunchOutcome) error {
			request.Action.Value.Window, request.Action.Value.Phase = locationOf(plan, outcome), "scene-created"
			return request.Action.Save()
		}
		if !plan.capabilities().Container {
			plan.processRecord = func(pid int, running func() bool) <-chan struct{} {
				done := make(chan struct{})
				defer close(done)
				facts, err := process.ObserveStarted(context.Background(), pid, running)
				if err == nil {
					request.Action.Value.AgentPID, request.Action.Value.AgentStart = facts.PID, facts.Start
					request.Action.Value.BootID, err = process.BootIdentity()
				}
				if err == nil {
					err = request.Action.Save()
				}
				if err != nil && plan.warning != nil {
					plan.warning(err.Error() + "\n")
				}
				return done
			}
		}
		request.Action.Value.TaskFile, request.Action.Value.Phase = taskFile, "launching"
		if err := request.Action.Save(); err != nil {
			return result, err
		}
		inv = withExecutionIdentity(plan, inv, request.Action.Value.ExecutionID)
		bindLaunchPromptReceipt(&plan, request.Action)
	}
	var paneSession func() (AgentSession, error)
	if discoverProvider != nil {
		launchFacts.Prompt = prompt
		launchFacts.PromptFile = prepared.PromptFile
		launchStart := nowFn()
		paneSession = func() (AgentSession, error) {
			launchFacts.Start = launchStart
			ref, err := discoverLaunchSession(discoverProvider, launchFacts, previous)
			if err != nil {
				return AgentSession{}, err
			}
			return AgentSession{Agent: agent, Reference: ref}, nil
		}
	}
	// A takeover session owns no card, so it records no pane session marker and
	// reports no Herdr agent session; those identities belong to card launches.
	plan.skipSessionMarker = true
	outcome, err := launchAgent(plan, launchRoot, window, inv, location, paneSession, nil)
	if err != nil {
		keepSessionSettings = !shouldRemoveSessionSettings(err)
		if request.Action != nil {
			handedOff, err = recordLaunchPromptFailure(plan, request.Action, err)
		}
		return result, err
	}
	handedOff = true
	keepSessionSettings = true
	if request.Action != nil {
		request.Action.Value.Window, request.Action.Value.Phase = OpaqueAddress(plan, outcome), "launched"
		if err := request.Action.Save(); err != nil {
			return result, err
		}
	}
	if plan.OccupiesTerminal() {
		code, waitErr := outcome.Wait()
		if waitErr != nil {
			return result, launchError("launch.failed_to_start_agent", waitErr.Error())
		}
		if code != 0 {
			return result, launchError("launch.triage_agent_exited_with_status", itoa(code))
		}
	}
	result.Agent, result.Launcher = agent, plan.Launcher
	result.Address = OpaqueAddress(plan, outcome)
	return result, nil
}

// sessionDefaults resolves the agent and launcher of a session that owns no
// card. Overrides win over the configuration; the caller names the agent tier:
// a takeover uses standard because no card exists yet.
func sessionDefaults(cfg *config.Config, tier, agentOverride, launcherOverride string) (string, string, error) {
	agent := strings.TrimSpace(agentOverride)
	if agent == "" {
		var err error
		agent, err = config.KanbanAgentFor(cfg, tier)
		if err != nil {
			return "", "", err
		}
	}
	if !config.HasAgent(agent) {
		return "", "", unavailableAgentError(cfg, agent)
	}
	resolved, err := sessionLauncher(cfg, launcherOverride)
	if err != nil {
		return "", "", err
	}
	return agent, resolved, nil
}

// sessionLauncher resolves the launcher of a session that owns no card; an
// override wins over the configuration.
func sessionLauncher(cfg *config.Config, launcherOverride string) (string, error) {
	launcher := strings.TrimSpace(launcherOverride)
	if launcher == "" {
		launcher = cfg.Launcher
	}
	if !config.ValidLauncherName(launcher) {
		return "", launchError("launch.unknown_launcher", launcher)
	}
	return resolveStartLauncher(launcher)
}

// validateTriageEvidence refuses to start a session whose prompt would point at
// evidence files that are missing or empty.
func validateTriageEvidence(request issue.TriageLaunch) error {
	for _, path := range []string{request.JSONPath, request.MarkdownPath} {
		if strings.TrimSpace(path) == "" {
			return launchError("launch.triage_evidence_is_missing")
		}
		data, found, err := fs.ReadRegularFileIfExists(request.Root, path)
		if err != nil || !found || len(data) == 0 {
			return launchError("launch.triage_evidence_is_missing")
		}
	}
	return nil
}

// triageAgentPrompt builds the takeover prompt from local paths and the
// confirmed identity only. The remote title, body and comments never enter the
// prompt; the agent reads them from the evidence files as untrusted data.
func triageAgentPrompt(request issue.TriageLaunch, paths config.InstallPaths) (string, error) {
	if request.ResultSync {
		return resultAgentPrompt(request, paths)
	}
	if request.RefineCard {
		return refinementAgentPrompt(request, paths)
	}
	lang, err := resolvePromptLanguage("", paths)
	if err != nil {
		return "", err
	}
	// The import instruction belongs to the unbound branch only: a session
	// started for a bound card continues that card and must never be told to
	// import the issue again.
	f := &fragments{paths: paths}
	head := f.render("head.md", map[string]any{"Kind": "triage", "TaskID": "", "Target": triageTarget(request.Repository, request.Number), "Count": 0})
	preamble, err := rulesAndLanguage(paths, lang)
	if err != nil {
		return "", err
	}
	agents, err := promptAgents(paths)
	if err != nil {
		return "", err
	}
	if f.err != nil {
		return "", f.err
	}
	body, err := render(paths, "triage.md", map[string]any{
		"Head":         head,
		"Preamble":     preamble,
		"IssueRules":   rulesPath(paths, "KANDER-ISSUE-RULES.md"),
		"JSONPath":     process.AgentPath(request.JSONPath),
		"MarkdownPath": process.AgentPath(request.MarkdownPath),
		"CardID":       request.CardID,
		"Command":      commandName,
		"Number":       request.Number,
		"Agents":       agents,
	})
	return body, err
}

// triageTarget renders the confirmed identity of one issue from the validated
// repository fields and the issue number.
func triageTarget(repository issue.Repository, number int) string {
	return repository.Owner + "/" + repository.Name + "#" + strconv.Itoa(number)
}

// triageWindowName builds the container name of a takeover session:
// issue-<owner>-<repo>-<number>. The name is reduced to the task-ID alphabet
// and capped at 50 runes with the issue number kept visible, so a very long
// identity can never create an oversized or ambiguous window name.
func triageWindowName(repository issue.Repository, number int) string {
	name := issue.TriageDirectoryName(repository, number)
	suffix := "-" + strconv.Itoa(number)
	if len([]rune("issue-"+name)) <= 50 {
		return "issue-" + name
	}
	head := strings.TrimSuffix(name, suffix)
	budget := 50 - len([]rune("issue-"+suffix))
	runes := []rune(head)
	if len(runes) > budget {
		runes = runes[:budget]
	}
	head = strings.TrimRight(string(runes), "-")
	return "issue-" + head + suffix
}
