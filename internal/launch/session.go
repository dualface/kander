package launch

import (
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/process"
)

func randomUUID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return hex.EncodeToString(buf[:])
	}
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	h := hex.EncodeToString(buf[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func newAgentSessionWithContext(l sessionLaunch, cfg *config.Config) (AgentSession, error) {
	agent := l.agentName()
	provider, err := sessionProviderOf(cfg, agent)
	if err != nil {
		return AgentSession{}, err
	}
	definition := config.AgentFor(agent)
	l.AgentName = agent
	l.AgentDef = definition
	l.Definition = &definition.Session
	id, err := allocateSession(provider, l)
	return AgentSession{Agent: agent, Reference: id}, err
}

func parseTaskSession(text string) *AgentSession {
	return parseSessionValue(metadataFrom(text, sessionField))
}

func parseSessionValue(value string) *AgentSession {
	parsed := liveness.ParseSessionValue(value)
	if parsed == nil {
		return nil
	}
	return &AgentSession{Agent: parsed.Agent, Reference: parsed.Reference}
}

func sessionFrom(text string) (AgentSession, error) {
	value := metadataFrom(text, sessionField)
	if value == "" {
		return AgentSession{}, launchError(
			"launch.task_has_no_metadata_only_tasks_launched_by_kander", sessionField,
		)
	}
	session := parseTaskSession(text)
	if session == nil {
		return AgentSession{}, launchError("launch.task_session_metadata_is_invalid", value)
	}
	return *session, nil
}

func resolveAgentTemplate(agent string, session AgentSession, resume bool, cfg *config.Config) (config.AgentDefinition, []string, string, error) {
	provider, err := sessionProviderOf(cfg, agent)
	if err != nil {
		return config.AgentDefinition{}, nil, "", err
	}
	definition := config.AgentFor(agent)
	if definition.Args.Start == nil {
		return config.AgentDefinition{}, nil, "", launchError("launch.unsupported_agent", agent)
	}
	if resume && provider.Resumable() && session.Reference == "" {
		return config.AgentDefinition{}, nil, "", launchError("launch.resume_session_reference_missing", agent)
	}
	template := definition.Args.Start
	if resume && provider.Resumable() {
		template = definition.Args.Resume
	}
	reference := session.Reference
	if !provider.Resumable() {
		reference = ""
		template = config.RewriteKeepSession(template, true)
	}
	return definition, template, reference, nil
}

func expandAgentInvocation(agent, modelID, effort string, session AgentSession, resume bool, cfg *config.Config) ([]string, error) {
	definition, template, reference, err := resolveAgentTemplate(agent, session, resume, cfg)
	if err != nil {
		return nil, err
	}
	values := config.AgentArgValues{
		Model:   modelID,
		Effort:  effort,
		Session: reference,
		DefDir:  definition.DefinitionDir,
	}
	if config.TemplateUsesPromptFile(template) {
		values.PromptFile = "preview-prompt-file"
	}
	return config.ExpandAgentArgs(template, values), nil
}

func requireAgentProgram(agentName string, configs ...*config.Config) (*process.AgentProgram, error) {
	if !config.HasAgent(agentName) {
		return nil, unavailableAgentError(nil, agentName)
	}
	def := config.AgentFor(agentName)
	if strings.Contains(def.Path, "{def_dir}") {
		program, err := config.ResolveAgentProgram(def)
		if err != nil {
			return nil, err
		}
		if program != nil {
			return program, nil
		}
		return nil, agentNotInPathError(def.Path)
	}
	program := resolveAgent(def.Path)
	if program != nil {
		return program, nil
	}
	return nil, agentNotInPathError(def.Path)
}

func agentPreflight(cfg *config.Config, agent string) error {
	if !config.HasAgent(agent) {
		return unavailableAgentError(cfg, agent)
	}
	return nil
}

func itoa(n int) string { return strconv.Itoa(n) }
