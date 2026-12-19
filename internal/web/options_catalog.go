package web

import (
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
)

const (
	optionsSectionInterface    = "interface"
	optionsSectionExecution    = "execution"
	optionsSectionReview       = "review"
	optionsSectionReviewStages = "review_stages"
	optionsSectionWorkflow     = "workflow"

	optionTypeBool   = "bool"
	optionTypeEnum   = "enum"
	optionTypeString = "string"
	optionTypeInt    = "int"

	optionSourceGlobal    = "global"
	optionSourceProject   = "project"
	optionSourceInherited = "inherited"
	optionSourcePolicy    = "policy"

	optionScopeGlobal  = "global"
	optionScopeProject = "project"
)

var optionsSectionOrder = []string{
	optionsSectionInterface, optionsSectionExecution, optionsSectionReview, optionsSectionReviewStages, optionsSectionWorkflow,
}

type optionChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type optionTarget struct {
	Tier  string `json:"tier,omitempty"`
	Scale string `json:"scale,omitempty"`
	Role  string `json:"role,omitempty"`
	Agent string `json:"agent,omitempty"`
}

type optionField struct {
	ID           string         `json:"id"`
	Section      string         `json:"section"`
	Type         string         `json:"type"`
	Value        any            `json:"value"`
	Choices      []optionChoice `json:"choices"`
	AllowCustom  bool           `json:"allow_custom"`
	Source       string         `json:"source"`
	PolicyBacked bool           `json:"policy_backed"`
	Overridden   bool           `json:"overridden"`
	Target       *optionTarget  `json:"target,omitempty"`

	path  []string
	write func(value any) error
}

type optionSection struct {
	ID           string        `json:"id"`
	HasOverrides bool          `json:"has_overrides"`
	Fields       []optionField `json:"fields"`
}

type optionWarning struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

type optionIgnored struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

type optionPolicyInfo struct {
	Bound     bool       `json:"bound"`
	Backed    bool       `json:"backed"`
	Revision  uint64     `json:"revision"`
	Epoch     string     `json:"epoch,omitempty"`
	UpdatedBy string     `json:"updated_by,omitempty"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

type optionFiles struct {
	Global        string `json:"global"`
	Project       string `json:"project,omitempty"`
	ProjectExists bool   `json:"project_exists"`
}

type optionsCatalog struct {
	Scope          string           `json:"scope"`
	Project        string           `json:"project"`
	PolicyBacked   bool             `json:"policy_backed"`
	PolicyRevision uint64           `json:"policy_revision"`
	Policy         optionPolicyInfo `json:"policy"`
	Files          optionFiles      `json:"files"`
	Sections       []optionSection  `json:"sections"`
	Warnings       []optionWarning  `json:"warnings"`
	Ignored        []optionIgnored  `json:"ignored"`
}

type optionBuilder struct {
	session *menu.Session
	project bool
}

func newOptionBuilder(session *menu.Session, scope string) optionBuilder {
	return optionBuilder{session: session, project: scope == optionScopeProject}
}

func isOptionPolicyPath(path []string) bool {
	if len(path) == 0 {
		return false
	}
	switch path[0] {
	case config.PolicyKeyAgentLanguage, config.PolicyKeyReviewStages:
		return true
	case config.PolicyKeyGit:
		return len(path) == 2 && path[1] == "branch_mode"
	case config.PolicyKeyIssue:
		return len(path) == 2 && path[1] == "result_on_done"
	}
	return false
}

func toOptionChoices(choices []menu.Choice, skip ...string) []optionChoice {
	out := make([]optionChoice, 0, len(choices))
	for _, choice := range choices {
		if slices.Contains(skip, choice.Value) {
			continue
		}
		out = append(out, optionChoice{Value: choice.Value, Label: choice.Label})
	}
	return out
}

func (b optionBuilder) make(id, section, kind string, value any, choices []optionChoice, path []string, target *optionTarget, write func(any) error) optionField {
	if choices == nil {
		choices = []optionChoice{}
	}
	backed := b.session.PolicyBacked() && isOptionPolicyPath(path)
	overridden := b.project && b.session.FieldOverridden(path...)
	source := optionSourceGlobal
	switch {
	case backed:
		source = optionSourcePolicy
	case b.project && overridden:
		source = optionSourceProject
	case b.project:
		source = optionSourceInherited
	}
	return optionField{
		ID: id, Section: section, Type: kind, Value: value, Choices: choices, Source: source,
		PolicyBacked: backed, Overridden: overridden, Target: target, path: path, write: write,
	}
}

func (b optionBuilder) enumField(id, section, current string, choices []menu.Choice, path []string, target *optionTarget, write func(string) error, skip ...string) optionField {
	return b.make(id, section, optionTypeEnum, current, toOptionChoices(choices, skip...), path, target, func(v any) error { return write(v.(string)) })
}

func (b optionBuilder) boolField(id, section string, current bool, path []string, write func(bool) error) optionField {
	return b.make(id, section, optionTypeBool, current, nil, path, nil, func(v any) error { return write(v.(bool)) })
}

func optionModelPath(field menu.ModelField) []string {
	if field.Agent == "" || field.FieldName() == "" {
		return nil
	}
	switch field.Kind() {
	case "chat":
		return []string{"models", "chat", field.Agent, field.FieldName()}
	case "orchestrator":
		return []string{"models", "orchestrator", field.Agent, field.FieldName()}
	case "review":
		if field.Agent == config.CombinedReviewRole {
			scale, key, _ := strings.Cut(field.FieldName(), "_")
			return []string{"combined_review", scale, key}
		}
		return []string{"models", "review_roles", field.Agent, field.FieldName()}
	}
	name := field.FieldName()
	if name == "model" || name == "effort" || slices.Contains(config.ReviewRoles, field.Agent) {
		return []string{"models", "review_roles", field.Agent, name}
	}
	return []string{"models", "kanban", field.Agent, name}
}

func (b optionBuilder) modelField(id, section string, field menu.ModelField, target *optionTarget) optionField {
	path := optionModelPath(field)
	choices := toOptionChoices(field.Choices(), menu.CustomChoiceValue)
	built := b.make(id, section, optionTypeString, field.Value(), choices, path, target, func(v any) error {
		next := v.(string)
		if next == field.Value() {
			return nil
		}
		field.Set(next)
		b.session.NoteModelOverride(field, next)
		return nil
	})
	built.AllowCustom = true
	return built
}

func modelFieldKind(field menu.ModelField) string {
	if field.IsEffort() {
		return "effort"
	}
	return "model"
}

func (b optionBuilder) interfaceFields() []optionField {
	cfg := b.session.Config
	return []optionField{
		b.enumField("language", optionsSectionInterface, cfg.Language, b.session.LanguageChoices(), []string{"language"}, nil, func(v string) error {
			if v == b.session.Config.Language {
				return nil
			}
			previous := config.BoundConfigLanguage()
			defer func() {
				if previous == "" {
					config.BindConfigLanguage(nil)
					return
				}
				config.BindConfigLanguage(&config.Config{Language: previous})
			}()
			b.session.SetLanguage(v)
			return nil
		}),
		b.enumField("agent_language", optionsSectionInterface, cfg.AgentLanguage, b.session.AgentLanguageChoices(), []string{"agent_language"}, nil, func(v string) error {
			if v == b.session.Config.AgentLanguage {
				return nil
			}
			b.session.SetAgentLanguage(v)
			return nil
		}),
	}
}

func (b optionBuilder) tierFields(tier string) []optionField {
	session := b.session
	current := session.Config.KanbanAgents[tier]
	target := &optionTarget{Tier: tier}
	fields := []optionField{b.enumField("execution.agent."+tier, optionsSectionExecution, current, session.ExecutionChoicesFor(current),
		[]string{"kanban_agents", tier}, target, func(v string) error {
			if session.Config.KanbanAgents[tier] != v {
				session.SetExecutionAgent(tier, v)
			}
			return nil
		})}
	for _, field := range session.ExecutionModelFieldsFor(tier) {
		fieldTarget := &optionTarget{Tier: tier, Agent: field.Agent}
		fields = append(fields, b.modelField("execution."+modelFieldKind(field)+"."+tier, optionsSectionExecution, field, fieldTarget))
	}
	return fields
}

func optionChatAgent(cfg *config.Config) string {
	if cfg.ChatAgent != "" {
		return cfg.ChatAgent
	}
	return cfg.KanbanAgents["hard"]
}

func (b optionBuilder) chatFields() []optionField {
	session := b.session
	current := optionChatAgent(session.Config)
	fields := []optionField{b.enumField("chat.agent", optionsSectionExecution, current, session.ExecutionChoicesFor(current),
		[]string{"chat_agent"}, nil, func(v string) error {
			if v != "" && optionChatAgent(session.Config) != v {
				session.SetChatAgent(v)
			}
			return nil
		})}
	for _, field := range session.ChatModelFieldsFor() {
		fields = append(fields, b.modelField("chat."+modelFieldKind(field), optionsSectionExecution, field, &optionTarget{Agent: field.Agent}))
	}
	return fields
}

func (b optionBuilder) orchestratorFields() []optionField {
	session := b.session
	current := config.OrchestratorAgentFor(session.Config)
	fields := []optionField{b.enumField("orchestrator.agent", optionsSectionExecution, current, session.ExecutionChoicesFor(current),
		[]string{"orchestrator_agent"}, nil, func(v string) error {
			if v != "" && config.OrchestratorAgentFor(session.Config) != v {
				session.SetOrchestratorAgent(v)
			}
			return nil
		})}
	for _, field := range session.OrchestratorModelFieldsFor() {
		fields = append(fields, b.modelField("orchestrator."+modelFieldKind(field), optionsSectionExecution, field, &optionTarget{Agent: field.Agent}))
	}
	return fields
}

func (b optionBuilder) launcherField() optionField {
	session := b.session
	return b.enumField("launcher", optionsSectionExecution, session.Config.Launcher, session.LauncherChoices(), []string{"launcher"}, nil, func(v string) error {
		if session.Config.Launcher != v {
			session.SetLauncher(v)
		}
		return nil
	}, menu.LauncherInstallValue)
}

func (b optionBuilder) timeoutsField() optionField {
	session := b.session
	return b.boolField("extended_launch_timeouts", optionsSectionExecution, session.Config.ExtendedLaunchTimeouts, []string{"extended_launch_timeouts"}, func(v bool) error {
		if session.Config.ExtendedLaunchTimeouts != v {
			session.SetExtendedLaunchTimeouts(v)
		}
		return nil
	})
}

func (b optionBuilder) codeModeField() optionField {
	session := b.session
	return b.boolField("executor_code_mode", optionsSectionExecution, config.ExecutorCodeMode(session.Config), []string{"agents", config.CodeModeAgent, "executor_code_mode"}, func(v bool) error {
		if config.ExecutorCodeMode(session.Config) != v {
			session.SetExecutorCodeMode(v)
		}
		return nil
	})
}

func optionReviewRoles(cfg *config.Config, scale string) []string {
	if config.ReviewModeFor(cfg, scale) == config.ReviewModeCombined {
		return []string{config.CombinedReviewRole}
	}
	return config.ReviewRoles
}

func optionReviewerPath(scale, role string) []string {
	if role == config.CombinedReviewRole {
		return []string{"combined_review", scale, "agent"}
	}
	return []string{"reviewers", scale, role}
}

func (b optionBuilder) reviewModeField(scale string) optionField {
	session := b.session
	modes := make([]menu.Choice, len(config.ReviewModes))
	for i, mode := range config.ReviewModes {
		modes[i] = menu.Choice{Value: mode, Label: mode}
	}
	return b.enumField("review.mode."+scale, optionsSectionReview, config.ReviewModeFor(session.Config, scale), modes,
		[]string{"review_mode", scale}, &optionTarget{Scale: scale}, func(v string) error {
			if config.ReviewModeFor(session.Config, scale) != v {
				session.SetReviewMode(scale, v)
			}
			return nil
		})
}

func (b optionBuilder) reviewRoleFields(scale, role string) []optionField {
	session := b.session
	current := config.ReviewerFor(session.Config, scale, role)
	target := &optionTarget{Scale: scale, Role: role}
	fields := []optionField{b.enumField("review.reviewer."+scale+"."+role, optionsSectionReview, current, session.ReviewerChoicesFor(current),
		optionReviewerPath(scale, role), target, func(v string) error {
			if config.ReviewerFor(session.Config, scale, role) != v {
				session.SetReviewer(scale, role, v)
			}
			return nil
		})}
	for _, field := range session.ReviewModelFieldsFor(role, scale) {
		fields = append(fields, b.modelField("review."+modelFieldKind(field)+"."+scale+"."+role, optionsSectionReview, field,
			&optionTarget{Scale: scale, Role: role, Agent: config.ReviewerFor(session.Config, scale, role)}))
	}
	return fields
}

func (b optionBuilder) stageField(scale, role string) optionField {
	session := b.session
	current, err := config.ReviewStageFor(session.Config, scale, role)
	if err != nil {
		current = "auto"
	}
	choices := make([]menu.Choice, len(config.ReviewStageModes))
	for i, mode := range config.ReviewStageModes {
		choices[i] = menu.Choice{Value: mode, Label: mode}
	}
	return b.enumField("review_stages."+scale+"."+role, optionsSectionReviewStages, current, choices,
		[]string{"review_stages", scale, role}, &optionTarget{Scale: scale, Role: role}, func(v string) error {
			if cur, _ := config.ReviewStageFor(session.Config, scale, role); cur != v {
				session.SetReviewStage(scale, role, v)
			}
			return nil
		})
}

func optionWorkflowChoices(modes []string, label func(string) string) []menu.Choice {
	choices := make([]menu.Choice, len(modes))
	for i, mode := range modes {
		choices[i] = menu.Choice{Value: mode, Label: label(mode)}
	}
	return choices
}

func (b optionBuilder) gitField() optionField {
	session := b.session
	return b.enumField("git.branch_mode", optionsSectionWorkflow, session.Config.Git.BranchMode,
		optionWorkflowChoices(config.GitBranchModes, config.GitBranchModeLabel), []string{"git", "branch_mode"}, nil, session.SetGitBranchMode)
}

func (b optionBuilder) issueField() optionField {
	session := b.session
	return b.enumField("issue.result_on_done", optionsSectionWorkflow, session.Config.Issue.ResultOnDone,
		optionWorkflowChoices(config.IssueResultModes, config.IssueResultLabel), []string{"issue", "result_on_done"}, nil, session.SetIssueResultOnDone)
}

func (b optionBuilder) sectionFields(section string) []optionField {
	session := b.session
	var fields []optionField
	switch section {
	case optionsSectionInterface:
		fields = b.interfaceFields()
	case optionsSectionExecution:
		for _, tier := range config.ExecutionTierDisplayOrder {
			fields = append(fields, b.tierFields(tier)...)
		}
		fields = append(fields, b.chatFields()...)
		fields = append(fields, b.orchestratorFields()...)
		fields = append(fields, b.launcherField(), b.timeoutsField())
		if !b.project {
			fields = append(fields, b.codeModeField())
		}
	case optionsSectionReview:
		for _, scale := range config.TaskScales {
			fields = append(fields, b.reviewModeField(scale))
			for _, role := range optionReviewRoles(session.Config, scale) {
				fields = append(fields, b.reviewRoleFields(scale, role)...)
			}
		}
	case optionsSectionReviewStages:
		for _, scale := range config.TaskScales {
			for _, role := range config.ReviewRoles {
				fields = append(fields, b.stageField(scale, role))
			}
		}
	case optionsSectionWorkflow:
		fields = []optionField{b.gitField(), b.issueField()}
	}
	return fields
}

func (b optionBuilder) resolve(id string) (optionField, bool) {
	parts := strings.Split(id, ".")
	var group []optionField
	switch {
	case id == "language" || id == "agent_language":
		group = b.interfaceFields()
	case id == "launcher":
		group = []optionField{b.launcherField()}
	case id == "extended_launch_timeouts":
		group = []optionField{b.timeoutsField()}
	case id == "executor_code_mode" && !b.project:
		group = []optionField{b.codeModeField()}
	case id == "git.branch_mode":
		group = []optionField{b.gitField()}
	case id == "issue.result_on_done":
		group = []optionField{b.issueField()}
	case parts[0] == "chat" && len(parts) == 2:
		group = b.chatFields()
	case parts[0] == "orchestrator" && len(parts) == 2:
		group = b.orchestratorFields()
	case parts[0] == "execution" && len(parts) == 3 && slices.Contains(config.ExecutionTiers, parts[2]):
		group = b.tierFields(parts[2])
	case parts[0] == "review" && len(parts) == 3 && parts[1] == "mode" && slices.Contains(config.TaskScales, parts[2]):
		group = []optionField{b.reviewModeField(parts[2])}
	case parts[0] == "review" && len(parts) == 4 && slices.Contains([]string{"reviewer", "model", "effort"}, parts[1]) &&
		slices.Contains(config.TaskScales, parts[2]) && slices.Contains(optionReviewRoles(b.session.Config, parts[2]), parts[3]):
		group = b.reviewRoleFields(parts[2], parts[3])
	case parts[0] == "review_stages" && len(parts) == 3 && slices.Contains(config.TaskScales, parts[1]) && slices.Contains(config.ReviewRoles, parts[2]):
		group = []optionField{b.stageField(parts[1], parts[2])}
	}
	for _, field := range group {
		if field.ID == id {
			return field, true
		}
	}
	return optionField{}, false
}

func (b optionBuilder) catalog(scope, project string, snapshot config.PolicySnapshot) optionsCatalog {
	session := b.session
	catalog := optionsCatalog{
		Scope: scope, Project: project, PolicyBacked: session.PolicyBacked(), PolicyRevision: session.PolicyRevision(),
		Policy: optionPolicyInfo{
			Bound: true, Backed: session.PolicyBacked(), Revision: session.PolicyRevision(),
			Epoch: snapshot.Epoch, UpdatedBy: snapshot.UpdatedBy,
		},
		Files:    optionFiles{Global: session.BasePath, Project: session.OverlayLocation.Path, ProjectExists: session.OverlayLocation.Exists},
		Sections: make([]optionSection, 0, len(optionsSectionOrder)),
		Warnings: []optionWarning{},
		Ignored:  []optionIgnored{},
	}
	if !snapshot.UpdatedAt.IsZero() {
		updated := snapshot.UpdatedAt
		catalog.Policy.UpdatedAt = &updated
	}
	for _, id := range optionsSectionOrder {
		fields := b.sectionFields(id)
		if fields == nil {
			fields = []optionField{}
		}
		catalog.Sections = append(catalog.Sections, optionSection{ID: id, HasOverrides: session.SectionHasOverrides(id), Fields: fields})
	}
	for _, line := range session.Warnings {
		catalog.Warnings = append(catalog.Warnings, optionWarning{Level: line.Level, Text: line.Text})
	}
	if session.Config != nil {
		for _, item := range session.Config.Ignored {
			catalog.Ignored = append(catalog.Ignored, optionIgnored{Path: item.PathString(), Kind: item.Kind})
		}
	}
	return catalog
}
