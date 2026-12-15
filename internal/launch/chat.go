package launch

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal"
)

type ChatPreview struct {
	Agent    string
	Launcher string
}

type ChatRequest struct {
	Root    string
	Message string
}

type ChatResult struct {
	Agent    string
	Launcher string
	Address  string
	Warnings []string
}

func PreviewChat() (ChatPreview, error) {
	cfg, err := loadEffective()
	if err != nil {
		return ChatPreview{}, err
	}
	settings, launcher, err := chatDefaults(cfg)
	if err != nil {
		return ChatPreview{}, err
	}
	return ChatPreview{Agent: settings.Agent, Launcher: launcher}, nil
}

func StartChat(request ChatRequest) (result ChatResult, err error) {
	if strings.TrimSpace(request.Message) == "" {
		return result, launchError("launch.message_must_not_be_empty", "chat")
	}
	if strings.TrimSpace(request.Root) == "" {
		return result, launchError("launch.board_root_is_required")
	}
	cfg, err := loadEffective()
	if err != nil {
		return result, err
	}
	settings, launcher, err := chatDefaults(cfg)
	if err != nil {
		return result, err
	}
	agent := settings.Agent
	warn := func(message string) { result.Warnings = append(result.Warnings, message) }
	plan, program, err := prepareAgentLaunch(launcher, parentDir(request.Root), "chat", agent, cfg, warn, nil)
	if err != nil {
		return result, err
	}
	agentDef := config.AgentFor(agent)
	sessionVal := agentDef.Session
	launchFacts := sessionLaunch{
		AgentName:  agent,
		AgentDef:   agentDef,
		Kind:       launchKindChat,
		Model:      settings.Model,
		Effort:     settings.Effort,
		CWD:        filepath.Dir(request.Root),
		Program:    program,
		Definition: &sessionVal,
		Budget:     plan.launchTimeout,
	}
	session, err := newAgentSessionWithContext(launchFacts, cfg)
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
	directive, err := promptLanguageDirective(paths, cfg.AgentLanguage)
	if err != nil {
		return result, err
	}
	taskFile, err := createTaskFile(directive+"\n\n"+request.Message, "kander-chat-", taskFileTrailer(paths))
	if err != nil {
		return result, err
	}
	handedOff := false
	defer func() {
		if !handedOff {
			_ = removeTaskFile(taskFile)
		}
	}()
	prompt, err := headedTaskFileInstruction(paths, "chat", "", "", 0, taskFile)
	if err != nil {
		return result, err
	}
	window := chatWindowName()
	prepared, inv, err := buildAgentLaunchInvocation(&plan, *program, agent, settings.Model, settings.Effort, launchKindChat, session, false, cfg, sessionSettingsSpec{
		LaunchDir:        filepath.Dir(request.Root),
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
	paneSession := discovered.paneSession(prompt, prepared.PromptFile)
	plan.skipSessionMarker = true
	outcome, err := launchAgent(plan, request.Root, window, inv, nil, paneSession, nil)
	if err != nil {
		keepSessionSettings = !shouldRemoveSessionSettings(err)
		var failure *LaunchFailure
		if errors.As(err, &failure) && failure.CloseError != "" {
			return result, launchError("launch.value", failure.Err.Error(), failure.CloseError)
		}
		return result, err
	}
	handedOff = true
	keepSessionSettings = true
	result.Agent, result.Launcher = agent, plan.Launcher
	result.Address = terminal.FormatAddress(plan.backend(), plan.address(outcome))
	return result, nil
}

func chatDefaults(cfg *config.Config) (config.ChatSettings, string, error) {
	settings := config.ChatSettingsFor(cfg)
	if !config.HasAgent(settings.Agent) {
		return config.ChatSettings{}, "", unavailableAgentError(cfg, settings.Agent)
	}
	launcher, err := sessionLauncher(cfg, "")
	if err != nil {
		return config.ChatSettings{}, "", err
	}
	if !terminal.HasCapability(launcher, func(c terminal.Capabilities) bool { return c.Container }) {
		return config.ChatSettings{}, "", launchError("launch.chat_requires_container_launcher", launcher)
	}
	return settings, launcher, nil
}

func chatWindowName() string {
	return "chat-" + nowFn().Format("20060102-150405")
}
