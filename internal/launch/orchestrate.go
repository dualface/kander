package launch

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

type OrchestrateRequest struct {
	Root        string
	References  []string
	Handover    string
	Agent       string
	Launcher    string
	OperationID string
}

type OrchestrateTask struct {
	TaskID    string
	State     string
	TaskGroup string
}

type OrchestrateResult struct {
	Agent    string
	Launcher string
	Address  string
	Tasks    []OrchestrateTask
	Warnings []string
}

func StartOrchestrator(request OrchestrateRequest) (OrchestrateResult, error) {
	config.MigrateProjectOverlayIfReady("")
	cfg, err := loadEffective()
	if err != nil {
		return OrchestrateResult{}, err
	}
	if err := remote.RequireBinding(cfg); err != nil {
		return OrchestrateResult{}, err
	}
	if err := refuseBeforeSession(cfg, request.Launcher, "orchestrate", true, orchestrateReceiptInput{request.References, request.Handover, request.Agent, request.Launcher, request.OperationID}); err != nil {
		return OrchestrateResult{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), remoteCall)
	loaded, service, root, err := remoteOrchestrateBoard(ctx, cfg)
	cancel()
	if err != nil {
		return OrchestrateResult{}, err
	}
	request.Root = root
	return startOrchestrator(request, cfg, loaded, service)
}

type orchestrateReceiptInput struct {
	References                             []string
	Handover, Agent, Launcher, OperationID string
}

func startOrchestrator(request OrchestrateRequest, cfg *config.Config, loaded board.Board, service *remote.Session) (result OrchestrateResult, err error) {
	if strings.TrimSpace(request.Handover) == "" {
		return result, launchError("launch.message_must_not_be_empty", "orchestrate")
	}
	var journal *remote.ActionJournal
	if service == nil {
		if err := gateLaunch(cfg, request.Launcher, true); err != nil {
			return result, err
		}
	} else {
		var fresh bool
		logical := orchestrateReceiptInput{request.References, request.Handover, request.Agent, request.Launcher, request.OperationID}
		journal, fresh, err = beginGatedAction(service, cfg, request.Launcher, "orchestrate", logical, true)
		if err != nil {
			return result, err
		}
		defer journal.Close()
		if !fresh && journal.Value.Phase != "prepared" && journal.Value.Phase != "session-ready" {
			if journal.Value.Phase == "complete" && json.Unmarshal(journal.Value.Result, &result) == nil {
				return result, nil
			}
			return result, launchError("remote.launch_reconciliation_required", journal.Path)
		}
	}
	tasks, texts, err := resolveOrchestrateTasks(loaded, request.References)
	if err != nil {
		return result, err
	}
	for i, task := range tasks {
		if task.State == "backlog" {
			if err := board.ValidateTodoContract(loaded.Entries[task.TaskID].Kind, texts[i]); err != nil {
				return result, launchError("orchestrate.task_not_ready", task.TaskID, err.Error())
			}
		}
	}
	if err := validateOrchestrateStandalonePrerequisites(loaded, tasks, texts, cfg, parentDir(request.Root), service); err != nil {
		return result, err
	}
	agent, launcher, err := orchestratorSessionDefaults(cfg, request.Agent, request.Launcher)
	if err != nil {
		return result, err
	}
	warn := func(message string) { result.Warnings = append(result.Warnings, message) }
	plan, program, err := prepareAgentLaunch(launcher, parentDir(request.Root), "orchestrate", agent, cfg, warn, nil)
	if err != nil {
		return result, err
	}
	modelID, effort := config.OrchestratorModelFor(cfg, agent)
	clientHome := ""
	if service != nil {
		clientHome = service.Home
	}
	session, err := journalAgentSession(journal, sessionLaunch{
		AgentName:  agent,
		AgentDef:   config.AgentFor(agent),
		TaskID:     tasks[0].TaskID,
		Kind:       launchKindOrchestrate,
		Model:      modelID,
		Effort:     effort,
		CWD:        filepath.Dir(request.Root),
		ClientHome: clientHome,
		Program:    program,
		Budget:     plan.launchTimeout,
	}, cfg)
	if err != nil {
		return result, err
	}
	paths, err := currentInstallPaths()
	if err != nil {
		return result, err
	}
	body, err := orchestratorAgentPrompt(tasks, texts, request.Handover, paths)
	if err != nil {
		return result, err
	}
	if service != nil {
		body += localRepositoryPrompt(service.Info.Remote)
	}
	taskFile, err := createTaskFile(body, "kander-orchestrate-"+tasks[0].TaskID+"-", taskFileTrailer(paths))
	if err != nil {
		return result, err
	}
	handedOff := false
	defer func() {
		if !handedOff {
			_ = removeTaskFile(taskFile)
		}
	}()
	prompt, err := headedTaskFileInstruction(paths, "orchestrate", "", "", len(tasks), taskFile)
	if err != nil {
		return result, err
	}
	window := orchestratorWindowName(tasks[0].TaskID)
	prepared, inv, err := buildAgentLaunchInvocation(&plan, *program, agent, modelID, effort, launchKindOrchestrate, session, false, cfg, sessionSettingsSpec{
		LaunchDir:        filepath.Dir(request.Root),
		Prefix:           window,
		ClientHome:       clientHome,
		TaskID:           tasks[0].TaskID,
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
	var paneSession func() (AgentSession, error)
	if service != nil {
		taskIDs := make([]string, len(tasks))
		for i, task := range tasks {
			taskIDs[i] = task.TaskID
		}
		inv, location, paneSession, err = bindRemoteOrchestrator(&plan, inv, &session, service, program, taskIDs, parentDir(request.Root), prompt, journal)
		if err != nil {
			return result, err
		}
	}
	if journal != nil {
		journal.Value.TaskFile, journal.Value.Phase = taskFile, "launching"
		if err := journal.Save(); err != nil {
			return result, err
		}
		bindLaunchPromptReceipt(&plan, journal)
	}
	outcome, err := launchAgent(plan, request.Root, window, inv, location, paneSession, &session, service != nil)
	if err != nil {
		keepSessionSettings = !shouldRemoveSessionSettings(err)
		if journal != nil {
			handedOff, err = recordLaunchPromptFailure(plan, journal, err)
		}
		return result, err
	}
	handedOff = true
	keepSessionSettings = true
	if plan.Launcher == "foreground" {
		if err := waitForegroundExit(outcome, "orchestrate.agent_exited_with_status"); err != nil {
			return result, err
		}
	}
	result.Agent, result.Launcher, result.Tasks = agent, plan.Launcher, tasks
	result.Address = OpaqueAddress(plan, outcome)
	if journal != nil {
		journal.Value.Phase = "complete"
		journal.Value.Result, err = json.Marshal(result)
		if err == nil {
			err = journal.Save()
		}
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

func orchestratorSessionDefaults(cfg *config.Config, agentOverride, launcherOverride string) (string, string, error) {
	agent := strings.TrimSpace(agentOverride)
	if agent == "" {
		agent = config.OrchestratorAgentFor(cfg)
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

func resolveOrchestrateTasks(loaded board.Board, references []string) ([]OrchestrateTask, []string, error) {
	var membership board.Membership
	var referencedGroups []string
	for _, reference := range references {
		if board.ValidTaskGroup(reference) {
			referencedGroups = append(referencedGroups, reference)
		}
	}
	if len(referencedGroups) > 0 {
		membership = loaded.GroupMembership()
		if err := membership.ErrFor(referencedGroups...); err != nil {
			return nil, nil, err
		}
	}
	var ids []string
	for _, reference := range references {
		if board.ValidTaskGroup(reference) {
			members := membership.Groups[reference]
			if len(members) == 0 {
				return nil, nil, launchError("orchestrate.task_group_has_no_members", reference)
			}
			ids = append(ids, members...)
			continue
		}
		entry, err := board.Locate(loaded, reference)
		if err != nil {
			return nil, nil, err
		}
		ids = append(ids, entry.TaskID)
	}
	if len(ids) == 0 {
		return nil, nil, launchError("orchestrate.requires_at_least_one_task")
	}
	seen := map[string]bool{}
	tasks := make([]OrchestrateTask, 0, len(ids))
	texts := make([]string, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			return nil, nil, launchError("orchestrate.task_repeated", id)
		}
		seen[id] = true
		entry := loaded.Entries[id]
		if entry.State != "backlog" && entry.State != "todo" {
			return nil, nil, launchError("orchestrate.task_already_started", id, entry.State)
		}
		text, err := loaded.Document(id)
		if err != nil {
			return nil, nil, err
		}
		tasks = append(tasks, OrchestrateTask{TaskID: id, State: entry.State, TaskGroup: board.TaskGroupFrom(text)})
		texts = append(texts, text)
	}
	return tasks, texts, nil
}

func validateOrchestrateStandalonePrerequisites(loaded board.Board, tasks []OrchestrateTask, texts []string, cfg *config.Config, dir string, service *remote.Session) error {
	planned := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		planned[task.TaskID] = true
	}
	for i, task := range tasks {
		if task.TaskGroup != "" {
			continue
		}
		deps, err := board.ValidateTaskDependencyGraph(loaded, task.TaskID, nil)
		if err != nil {
			return err
		}
		if len(deps.ExpandedTaskIDs) == 0 {
			continue
		}
		if service != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			_, err := service.VerifyStandalonePrerequisitesExcluding(ctx, dir, cfg, api.Task{TaskID: task.TaskID, State: task.State, Text: texts[i]}, planned)
			cancel()
			if err != nil {
				return err
			}
			continue
		}
		for _, prereqID := range deps.ExpandedTaskIDs {
			if planned[prereqID] {
				continue
			}
			prereqEntry := loaded.Entries[prereqID]
			prereqText, err := loaded.Document(prereqID)
			if err != nil {
				return err
			}
			if !board.TaskSatisfiesPrerequisite(prereqEntry.State, prereqText) {
				res := strings.TrimSpace(board.MetadataFrom(prereqText, board.FieldResult))
				if res == "" {
					res = "-"
				}
				return &api.Error{Code: api.CodeBoardRejected, Message: config.Text("board.task_prerequisite_not_completed", task.TaskID, prereqID, prereqEntry.State, res)}
			}
		}
	}
	return nil
}

func orchestrateLanguage(texts []string, paths config.InstallPaths) (string, error) {
	shared := strings.TrimSpace(metadataFrom(texts[0], board.FieldLanguage))
	for _, text := range texts[1:] {
		if strings.TrimSpace(metadataFrom(text, board.FieldLanguage)) != shared {
			shared = ""
			break
		}
	}
	if shared != "" {
		return shared, nil
	}
	return resolvePromptLanguage("", paths)
}

func orchestratorAgentPrompt(tasks []OrchestrateTask, texts []string, handover string, paths config.InstallPaths) (string, error) {
	lang, err := orchestrateLanguage(texts, paths)
	if err != nil {
		return "", err
	}
	var list strings.Builder
	for _, task := range tasks {
		group := task.TaskGroup
		if group == "" {
			group = "no task group"
		}
		fmt.Fprintf(&list, "- %s (%s, %s)\n", task.TaskID, task.State, group)
	}
	preamble, err := rulesAndLanguage(paths, lang)
	if err != nil {
		return "", err
	}
	agents, err := promptAgents(paths)
	if err != nil {
		return "", err
	}
	return render(paths, "orchestrate.md", map[string]any{
		"Preamble":      preamble,
		"Tasks":         strings.TrimRight(list.String(), "\n"),
		"Handover":      handover,
		"Agents":        agents,
		"PhaseSnippets": phaseSnippets(paths, orchestrateSnippets(tasks)...),
	})
}

func orchestrateSnippets(tasks []OrchestrateTask) []snippetRef {
	refs := []snippetRef{orchestrateSessionSnippet}
	for _, task := range tasks {
		if task.TaskGroup != "" {
			return append(refs, orchestrateStartSnippet)
		}
	}
	return refs
}

func orchestratorWindowName(firstTaskID string) string {
	name := []rune("or-" + firstTaskID)
	if len(name) > 50 {
		name = name[:50]
	}
	return strings.TrimRight(string(name), "-")
}

func NewOrchestrateCommand() *cobra.Command {
	var agent, launcher, handover, handoverFile, operationID string
	c := command.RequireProject(&cobra.Command{
		Use:  "orchestrate <task-id|task-group-id>...",
		Args: command.Args(1, -1),
	})
	c.PreRunE = func(c *cobra.Command, _ []string) error { return RequireMessage(c, "orchestrate") }
	c.RunE = func(_ *cobra.Command, references []string) error {
		return command.Exit(runOrchestrate(OrchestrateRequest{OperationID: operationID, References: references, Agent: agent, Launcher: launcher}, handover, c.Flags().Changed("message"), handoverFile))
	}
	AddAgentFlags(c, &agent, &launcher)
	command.Checked(c.Flags(), &operationID, "operation-id", "", func(id string) error {
		if !api.ValidIdentity(id) {
			return command.Usage("remote.launch_operation_id_invalid")
		}
		return nil
	})
	c.Flags().StringVar(&handover, "message", "", "")
	c.Flags().StringVar(&handoverFile, "message-file", "", "")
	return c
}

func runOrchestrate(request OrchestrateRequest, handover string, handoverSet bool, handoverFile string) int {
	text, err := readTaskMessage(handover, handoverSet, handoverFile, "orchestrate")
	if err != nil {
		return fail(err)
	}
	cfg, err := config.Load(false)
	if err != nil {
		return fail(err)
	}
	if err := remote.RequireBinding(cfg); err != nil {
		return fail(err)
	}
	request.Handover = text
	result, err := StartOrchestrator(request)
	for _, warning := range result.Warnings {
		command.Notify("launch_warning", warning)
	}
	if err != nil {
		return fail(err)
	}
	if command.JSON() {
		tasks := make([]string, 0, len(result.Tasks))
		for _, task := range result.Tasks {
			tasks = append(tasks, task.TaskID)
		}
		return command.Result(struct {
			Agent    string   `json:"agent"`
			Launcher string   `json:"launcher"`
			Address  string   `json:"address"`
			Tasks    []string `json:"tasks"`
		}{result.Agent, result.Launcher, result.Address, tasks})
	}
	if result.Address == "" {
		fmt.Println(t("orchestrate.started_no_address", result.Agent, result.Launcher, strconv.Itoa(len(result.Tasks))))
	} else {
		fmt.Println(t("orchestrate.started", result.Agent, result.Launcher, strconv.Itoa(len(result.Tasks)), result.Address))
	}
	return 0
}
