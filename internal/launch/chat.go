package launch

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal"
)

// ChatPreview contains the execution agent and launcher a chat session would
// use. The TUI resolves it when the chat box opens, so an unusable launcher is
// reported before the user submits anything.
type ChatPreview struct {
	Agent    string
	Launcher string
}

// ChatRequest is one message the user typed into the chat box.
type ChatRequest struct {
	Root    string
	Message string
}

// ChatResult describes one started chat session. Address is the complete
// terminal address (launcher prefix included) the focus path accepts.
type ChatResult struct {
	Agent    string
	Launcher string
	Address  string
	Warnings []string
}

// PreviewChat resolves the Chat Agent and the configured launcher without
// allocating a session or creating a container.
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

// StartChat starts one session that owns no card and hands it the message. The
// message is preserved verbatim after the language requirement in a temporary
// task file, and the agent receives
// only the one-line instruction to read it. The board is never read or
// written. A failed start closes the container it created and removes the
// task file.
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
	plan, err := prepareLaunch(launcher, parentDir(request.Root), "chat")
	if err != nil {
		return result, err
	}
	if err := applyAgentDelivery(&plan, cfg, agent); err != nil {
		return result, err
	}
	plan.warning = func(message string) { result.Warnings = append(result.Warnings, message) }
	program, err := requireAgentProgram(agent, cfg)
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
	prepared, err := prepareAgentArguments(agent, settings.Model, settings.Effort, session, false, cfg, sessionSettingsSpec{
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
			removeSessionSettingsFile(prepared.SettingsFile)
			removeLaunchPromptFile(prepared.PromptFile)
		}
	}()
	inv, err := launchInvocation(plan, *program, attachPromptWithTemplate(&plan, prepared.Template, prepared.Args, prompt))
	if err != nil {
		return result, err
	}
	inv = withInvocationEnvironment(plan, inv, agentLaunchEnvironment(
		agentDef, *program, filepath.Dir(request.Root), "", launchKindChat,
		session.Reference, settings.Model, settings.Effort, prepared.SettingsFile,
	))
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
	// A chat session owns no card, so it records no pane session marker and
	// reports no Herdr agent session; those identities belong to card launches.
	plan.skipSessionMarker = true
	outcome, err := launchAgent(plan, request.Root, window, inv, nil, paneSession, nil)
	if err != nil {
		keepSessionSettings = !shouldRemoveSessionSettings(err)
		// A container that could not be closed is left behind, so its close
		// error is reported next to the start error.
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

// chatDefaults resolves the Chat Agent/model/effort and the configured launcher.
// The session has no card, so it uses ChatSettingsFor, and it must start in a
// terminal container: a launcher that occupies the caller's terminal would take
// the board's terminal away and leave nothing to focus.
func chatDefaults(cfg *config.Config) (config.ChatSettings, string, error) {
	// The Chat Agent is its own role: an unusable large-scale agent must not block it.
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

// chatWindowName names the container after the local start time, so repeated
// chats stay distinguishable: chat-YYYYMMDD-HHMMSS.
func chatWindowName() string {
	return "chat-" + nowFn().Format("20060102-150405")
}
