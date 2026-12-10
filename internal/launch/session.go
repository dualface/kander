package launch

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
)

var sessionReferenceRe = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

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

// newAgentSession gives a new launch its session: the id the provider allocates
// before the agent starts, or an empty reference the launch fills in later.
func newAgentSession(agent string, program *process.AgentProgram, configs ...*config.Config) (AgentSession, error) {
	var cfg *config.Config
	if len(configs) > 0 {
		cfg = configs[0]
	}
	return newAgentSessionWithContext(sessionLaunch{AgentName: agent, Program: program}, cfg)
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

// parseSessionValue parses a SESSION value; it returns nil when the value is
// empty or malformed.
func parseSessionValue(value string) *AgentSession {
	if value == "" {
		return nil
	}
	parts := strings.Fields(value)
	if len(parts) == 0 {
		return nil
	}
	agent := parts[0]
	reference := ""
	if len(parts) > 1 {
		reference = parts[1]
	}
	if !config.ValidAgentName(agent) || len(parts) > 2 || (reference != "" && !sessionReferenceRe.MatchString(reference)) {
		return nil
	}
	return &AgentSession{Agent: agent, Reference: reference}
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

func agentArguments(agent string, model map[string]string, kind string, session AgentSession, resume bool, configs ...*config.Config) ([]string, error) {
	var cfg *config.Config
	if len(configs) > 0 {
		cfg = configs[0]
	}
	scale := "small"
	if kind == "large" {
		scale = "large"
	}
	// The model is picked per task scale; an empty scale model falls back to the shared "model" key of legacy configs.
	modelID := config.KanbanModelFor(model, scale)
	return expandAgentInvocation(agent, modelID, model[scale+"_effort"], session, resume, cfg)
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
	// Resuming without a session ID either passes an empty session argument or
	// drops the session flag, and neither continues a session.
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

func itoa(n int) string { return strconv.Itoa(n) }
