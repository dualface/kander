package launch

import (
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

type TriagePreview struct {
	Agent    string
	Launcher string
}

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
	warn := func(message string) { result.Warnings = append(result.Warnings, message) }
	plan, program, err := prepareAgentLaunch(launcher, projectDir, "triage", agent, cfg, warn, func(p LaunchPlan) error {
		if request.RefineCard && p.OccupiesTerminal() {
			return launchError("launch.refinement_requires_container")
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	triageModels := cfg.Models.Kanban[agent]
	modelID := config.KanbanModelFor(triageModels, "standard")
	effort := config.KanbanEffortFor(triageModels, "standard")
	agentDef := config.AgentFor(agent)
	sessionVal := agentDef.Session
	launchFacts := sessionLaunch{
		AgentName:  agent,
		AgentDef:   agentDef,
		Kind:       launchKindTriage,
		Model:      modelID,
		Effort:     effort,
		CWD:        projectDir,
		Program:    program,
		Definition: &sessionVal,
		Budget:     plan.launchTimeout,
	}
	session, err := journalAgentSession(request.Action, launchFacts, cfg)
	if err != nil {
		return result, err
	}
	discovered, err := snapshotDiscoveredSession(cfg, launchFacts, session)
	if err != nil {
		return result, err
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
	prepared, inv, err := buildAgentLaunchInvocation(&plan, *program, agent, modelID, effort, launchKindTriage, session, false, cfg, sessionSettingsSpec{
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
			prepared.removeFiles()
		}
	}()
	var location func(LaunchOutcome) error
	if request.Action != nil {
		location = func(outcome LaunchOutcome) error {
			request.Action.Value.Window, request.Action.Value.Phase = locationOf(plan, outcome), "scene-created"
			return request.Action.Save()
		}
		bindDirectProcessRecorder(&plan, nil, func(facts process.ProcessFacts, bootID string) error {
			request.Action.Value.AgentPID, request.Action.Value.AgentStart, request.Action.Value.BootID = facts.PID, facts.Start, bootID
			return request.Action.Save()
		}, plan.warning)
		request.Action.Value.TaskFile, request.Action.Value.Phase = taskFile, "launching"
		if err := request.Action.Save(); err != nil {
			return result, err
		}
		inv = withExecutionIdentity(plan, inv, request.Action.Value.ExecutionID)
		bindLaunchPromptReceipt(&plan, request.Action)
	}
	paneSession := discovered.paneSession(prompt, prepared.PromptFile)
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
		if err := waitForegroundExit(outcome, "launch.triage_agent_exited_with_status"); err != nil {
			return result, err
		}
	}
	result.Agent, result.Launcher = agent, plan.Launcher
	result.Address = OpaqueAddress(plan, outcome)
	return result, nil
}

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

func triageTarget(repository issue.Repository, number int) string {
	return repository.Owner + "/" + repository.Name + "#" + strconv.Itoa(number)
}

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
