package terminal

import (
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/process"
)

var (
	definitionNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	storeNamePattern      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	envNamePattern        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// implicitStoreFields are set on every stored step result.
var implicitStoreFields = []string{"ok", "detail", "text"}

// stepMessageNames are available only while a failed step renders its message.
var stepMessageNames = []string{"detail", "error", "output"}

type opFlag uint8

const (
	opCandidates opFlag = 1 << iota
	opFocus
	opGoneWhen
	opRowSession
	opMatched
	opRequireCreate
	opRequireRows
)

// opSpec declares the validation schema of one Backend operation.
type opSpec struct {
	inputs     []string
	results    []string
	rowResults []string
	flags      opFlag
}

func (s opSpec) has(flag opFlag) bool { return s.flags&flag != 0 }

var opSpecs = map[string]opSpec{
	OpPrepare:          {inputs: []string{"project", "project_key", "command"}, results: []string{"session", "session_exists", "workspace"}, flags: opCandidates},
	OpCreateContainer:  {inputs: []string{"session", "session_exists", "workspace", "project", "project_key", "cwd", "cwd_resolved", "label", "label_name", "title", "posix"}, results: []string{"session", "container", "pane"}, flags: opCandidates | opRequireCreate},
	OpWaitReady:        {inputs: []string{"pane", "timeout_ms"}},
	OpRunCommand:       {inputs: []string{"pane", "cwd_quoted", "command", "posix", "powershell_env"}},
	OpSetSessionMarker: {inputs: []string{"pane", "value"}},
	OpPaneFacts:        {inputs: []string{"pane"}, results: []string{"command", "in_mode", "dead", "session_marker", "agent", "agent_app", "agent_status", "agent_session", "agent_session_kind", "container"}, flags: opGoneWhen},
	OpProcessFacts:     {inputs: []string{"pane"}, results: []string{"pane", "processes"}},
	OpPaneDirectory:    {inputs: []string{"pane"}, results: []string{"directory"}},
	OpAgentList:        {rowResults: []string{"pane", "agent", "agent_app", "agent_status", "agent_session", "agent_session_kind", "session_marker"}, flags: opRequireRows},
	OpReadOutput:       {inputs: []string{"pane"}, results: []string{"text"}},
	OpWaitOutput:       {inputs: []string{"pane", "marker", "marker_literal", "marker_regex", "timeout_ms"}, flags: opMatched},
	OpDeliverText:      {inputs: []string{"pane", "text"}},
	OpTopology:         {inputs: []string{"session", "container", "pane"}, results: []string{"session", "container", "pane_count"}, rowResults: []string{"pane"}},
	OpContainerExists:  {inputs: []string{"session", "container", "pane"}, flags: opGoneWhen},
	OpReverseLookup:    {inputs: []string{"agent", "reference", "process_name"}, rowResults: []string{"session", "container", "pane"}, flags: opRequireRows | opRowSession},
	OpFocus:            {inputs: []string{"session", "container", "pane"}, flags: opFocus},
	OpCloseContainer:   {inputs: []string{"session", "container", "pane"}},
}

var startedLineNames = []string{"head", "session", "session_exists", "workspace", "project", "container", "pane"}

var paneFactNames = []string{
	"facts.command", "facts.in_mode", "facts.dead", "facts.session_marker",
	"facts.agent", "facts.agent_app", "facts.agent_status", "facts.agent_session", "facts.agent_session_kind", "facts.container",
}

// ValidateDefinition checks a decoded definition. Hooks named by the
// definition must already be registered.
func ValidateDefinition(source string, def *Definition) error {
	v := validator{source: source}
	if def.SchemaVersion != DefinitionSchemaVersion {
		return v.fieldErr("schema_version", "unknown schema version %d (this binary reads %d)", def.SchemaVersion, DefinitionSchemaVersion)
	}
	if !definitionNamePattern.MatchString(def.Name) {
		return v.fieldErr("name", "must match %s", definitionNamePattern)
	}
	if base := strings.TrimSuffix(filepath.Base(source), ".json"); strings.HasSuffix(source, ".json") && base != def.Name {
		return v.fieldErr("name", "%q does not match the file name %q", def.Name, base)
	}
	if err := validateBinary(def.Binary); err != nil {
		return v.fieldErr("binary", "%s", err.Error())
	}
	for index, element := range def.VersionArgs {
		if placeholders, err := process.TemplatePlaceholders(element); err != nil || len(placeholders) > 0 {
			return v.fieldErr("version_args["+strconv.Itoa(index)+"]", "must be literal: version arguments take no placeholders")
		}
	}
	if err := v.argv("version_args", def.VersionArgs, newScope()); err != nil {
		return err
	}
	if !def.Capabilities.Container {
		return v.fieldErr("capabilities.container", "must be true: a definition provides container launchers")
	}
	if def.Capabilities.ProgramStatus && !def.Capabilities.AgentIdentity {
		return v.fieldErr("capabilities.program_status", "requires agent_identity")
	}
	if err := v.address(def.Address); err != nil {
		return err
	}
	if err := v.errorRules(def.Errors); err != nil {
		return err
	}
	if err := v.hooks(def); err != nil {
		return err
	}
	if len(def.Launchers) == 0 {
		return v.fieldErr("launchers", "must name at least one launcher")
	}
	if err := v.knownOps("ops.", def.Ops); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(def.Launchers)) {
		if err := v.launcher(def, name, def.Launchers[name]); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(def.Ops)) {
		if err := v.op(name, name, def.Ops[name]); err != nil {
			return err
		}
	}
	return nil
}

func validateBinary(binary string) error {
	switch {
	case strings.TrimSpace(binary) == "":
		return fmt.Errorf("must not be empty")
	case strings.ContainsFunc(binary, unicode.IsControl):
		return fmt.Errorf("must not contain control characters")
	case strings.ContainsAny(binary, `/\`) && !filepath.IsAbs(binary):
		return fmt.Errorf("must be a PATH command name or an absolute path")
	}
	return nil
}

type validator struct {
	source    string
	opLabel   string
	stepLabel string
}

func (v validator) fieldErr(field, format string, args ...any) error {
	return &DefinitionError{Source: v.source, Op: v.opLabel, Step: v.stepLabel, Field: field, Detail: fmt.Sprintf(format, args...)}
}

func (v validator) inOp(op string) validator      { v.opLabel, v.stepLabel = op, ""; return v }
func (v validator) atStep(label string) validator { v.stepLabel = label; return v }

// scope is the set of names a template or condition may reference.
type scope map[string]bool

func newScope(names ...string) scope { return (scope(nil)).with(names...) }

func (s scope) with(names ...string) scope {
	out := maps.Clone(s)
	if out == nil {
		out = make(scope, len(names))
	}
	for _, name := range names {
		out[name] = true
	}
	return out
}

func (s scope) allows(name string) bool {
	if env, ok := strings.CutPrefix(name, "env."); ok {
		return envNamePattern.MatchString(env)
	}
	return s[name]
}

func (s scope) withStore(store string, fields []string) scope {
	out := maps.Clone(s)
	if out == nil {
		out = make(scope, len(implicitStoreFields)+len(fields))
	}
	for _, list := range [][]string{implicitStoreFields, fields} {
		for _, field := range list {
			out["step."+store+"."+field] = true
		}
	}
	return out
}

func (v validator) knownOps(prefix string, ops map[string]Op) error {
	for _, name := range slices.Sorted(maps.Keys(ops)) {
		if _, ok := opSpecs[name]; !ok {
			return v.fieldErr(prefix+name, "unknown operation")
		}
	}
	return nil
}

func (v validator) template(field, template string, names scope, kind process.TemplateKind) error {
	placeholders, err := process.TemplatePlaceholders(template)
	if err != nil {
		return v.fieldErr(field, "%s", err.Error())
	}
	for _, name := range placeholders {
		if !names.allows(name) {
			return v.fieldErr(field, "unknown placeholder {%s}", name)
		}
	}
	// The title comes from card text, so it never joins other text in a
	// template: a definition passes it as one whole argv element.
	if template != "{title}" && slices.Contains(placeholders, "title") {
		return v.fieldErr(field, "{title} must be the whole template, not part of other text")
	}
	if err := process.ValidateTemplate(template, placeholders, kind); err != nil {
		return v.fieldErr(field, "%s", err.Error())
	}
	return nil
}

func (v validator) argv(field string, argv []string, names scope) error {
	for index, element := range argv {
		label := field + "[" + strconv.Itoa(index) + "]"
		if element == "" {
			return v.fieldErr(label, "empty argv element")
		}
		if err := v.template(label, element, names, process.TemplateArgvTab); err != nil {
			return err
		}
	}
	return nil
}

func (v validator) message(field string, message *Message, names scope) error {
	forms := 0
	for _, present := range []bool{message.Template != "", message.ID != "", message.Or != nil} {
		if present {
			forms++
		}
	}
	if forms != 1 {
		return v.fieldErr(field, "a message is a non-empty template, an id with args, or an or list")
	}
	switch {
	case message.Template != "":
		return v.template(field, message.Template, names, process.TemplateText)
	case message.ID != "":
		if !i18n.Has(message.ID) {
			return v.fieldErr(field, "unknown message id %q", message.ID)
		}
		return v.messageSlice(field+".args", message.Args, names)
	default:
		if len(message.Or) == 0 {
			return v.fieldErr(field, "or needs at least one message")
		}
		return v.messageSlice(field+".or", message.Or, names)
	}
}

func (v validator) messageSlice(field string, items []Message, names scope) error {
	for index := range items {
		if err := v.message(field+"["+strconv.Itoa(index)+"]", &items[index], names); err != nil {
			return err
		}
	}
	return nil
}

func (v validator) optionalMessage(field string, message *Message, names scope) error {
	if message == nil {
		return nil
	}
	return v.message(field, message, names)
}

type optionalMsg struct {
	label   string
	message *Message
	extra   string
}

func (v validator) optionalMessages(prefix string, names scope, items ...optionalMsg) error {
	for _, item := range items {
		scopeNames := names
		if item.extra != "" {
			scopeNames = names.with(item.extra)
		}
		if err := v.optionalMessage(prefix+item.label, item.message, scopeNames); err != nil {
			return err
		}
	}
	return nil
}

func (v validator) messageLines(field string, lines []MessageLine, names scope, requireWhen bool) error {
	for index := range lines {
		line, label := &lines[index], field+"["+strconv.Itoa(index)+"]"
		if requireWhen && len(line.When) == 0 {
			return v.fieldErr(label+".when", "must not be empty")
		}
		if err := v.conditions(label+".when", line.When, names); err != nil {
			return err
		}
		if err := v.message(label+".message", &line.Message, names); err != nil {
			return err
		}
	}
	return nil
}

func (v validator) resultTemplates(prefix, op string, templates map[string]string, allowed, names scope, detailFmt string) error {
	for _, key := range slices.Sorted(maps.Keys(templates)) {
		if !allowed[key] {
			return v.fieldErr(prefix+key, detailFmt, op)
		}
		if err := v.template(prefix+key, templates[key], names, process.TemplateText); err != nil {
			return err
		}
	}
	return nil
}

func (v validator) conditions(field string, set Conditions, names scope) error {
	for groupIndex, group := range set {
		if len(group) == 0 {
			return v.fieldErr(field, "condition group %d is empty", groupIndex)
		}
		for _, condition := range group {
			if err := v.condition(field, condition, names); err != nil {
				return err
			}
		}
	}
	return nil
}

func (v validator) condition(field, condition string, names scope) error {
	body := strings.TrimPrefix(condition, "!")
	switch {
	case body == "prev_ok" || body == "prev_failed":
		return nil
	case strings.HasPrefix(body, "field_missing:"):
		if name := strings.TrimPrefix(body, "field_missing:"); !names.allows(name) {
			return v.fieldErr(field, "condition %q references unknown name %q", condition, name)
		}
		return nil
	case strings.HasPrefix(body, "field:"):
		name, value, ok := strings.Cut(strings.TrimPrefix(body, "field:"), "=")
		if !ok {
			return v.fieldErr(field, "condition %q must be field:<name>=<value>", condition)
		}
		if !names.allows(name) {
			return v.fieldErr(field, "condition %q references unknown name %q", condition, name)
		}
		return v.template(field, value, names, process.TemplateArgvTab)
	default:
		return v.fieldErr(field, "unknown condition %q (prev_ok, prev_failed, field:<name>=<value>, field_missing:<name>, optionally prefixed with !)", condition)
	}
}

func (v validator) address(fields []AddressField) error {
	if len(fields) == 0 || len(fields) > 3 {
		return v.fieldErr("address", "must list one to three fields")
	}
	seen := map[string]bool{}
	for index, field := range fields {
		label := "address[" + strconv.Itoa(index) + "]"
		if field.Name != "session" && field.Name != "container" && field.Name != "pane" {
			return v.fieldErr(label+".name", "must be session, container or pane")
		}
		if seen[field.Name] {
			return v.fieldErr(label+".name", "duplicate field %q", field.Name)
		}
		seen[field.Name] = true
		if field.Pattern != "" {
			re, err := regexp.Compile(field.Pattern)
			if err != nil {
				return v.fieldErr(label+".pattern", "does not compile: %s", err.Error())
			}
			if re.NumSubexp() != 0 {
				return v.fieldErr(label+".pattern", "must not contain capturing groups")
			}
		}
	}
	if !seen["pane"] {
		return v.fieldErr("address", "must include pane")
	}
	return nil
}

func (v validator) errorRules(rules ErrorRules) error {
	for _, group := range []struct {
		class string
		list  []string
	}{{"errors.gone", rules.Gone}, {"errors.meta_missing", rules.MetaMissing}} {
		for index, rule := range group.list {
			if _, err := parseErrorRule(rule); err != nil {
				return v.fieldErr(group.class+"["+strconv.Itoa(index)+"]", "%s", err.Error())
			}
		}
	}
	return nil
}

func (v validator) hooks(def *Definition) error {
	for point, name := range def.Hooks {
		if point != HookPointReportSession && point != HookPointFocusPane && point != HookPointPlaceContainer {
			return v.fieldErr("hooks."+point, "unknown mount point (report_session, focus_pane, place_container)")
		}
		if _, ok := LookupHook(name); !ok {
			return v.fieldErr("hooks."+point, "hook %q is not registered", name)
		}
	}
	if def.Capabilities.SessionReport != (def.Hooks[HookPointReportSession] != "") {
		return v.fieldErr("hooks.report_session", "is required exactly when capabilities.session_report is true")
	}
	if def.Hooks[HookPointFocusPane] != "" && !def.Capabilities.Focus {
		return v.fieldErr("hooks.focus_pane", "requires capabilities.focus")
	}
	return nil
}

func (v validator) launcher(def *Definition, name string, launcher LauncherDefinition) error {
	field := "launchers." + name
	if !definitionNamePattern.MatchString(name) {
		return v.fieldErr(field, "launcher name must match %s", definitionNamePattern)
	}
	if launcher.Requires.Platform != "posix" && launcher.Requires.Platform != "windows" && launcher.Requires.Platform != "any" {
		return v.fieldErr(field+".requires.platform", "must be posix, windows or any")
	}
	if launcher.AutoPriority < 0 {
		return v.fieldErr(field+".auto_priority", "must not be negative")
	}
	if launcher.AutoPriority > 0 && !launcher.Requires.InsideSession {
		return v.fieldErr(field+".auto_priority", "auto resolution needs requires.inside_session")
	}
	messageNames := newScope("launcher", "binary", "platform", "name")
	for index, env := range launcher.Requires.Env {
		label := field + ".requires.env[" + strconv.Itoa(index) + "]"
		if !envNamePattern.MatchString(env.Name) {
			return v.fieldErr(label+".name", "invalid environment variable name")
		}
		if env.AutoOnly && (env.SkipAuto || env.BeforeBinary) {
			return v.fieldErr(label+".auto_only", "excludes skip_auto and before_binary")
		}
		if err := v.optionalMessage(label+".message", env.Message, messageNames); err != nil {
			return err
		}
	}
	messages := launcher.Requires.Messages
	if err := v.optionalMessages(field+".requires.messages.", messageNames,
		optionalMsg{"platform", messages.Platform, ""}, optionalMsg{"binary", messages.Binary, ""}, optionalMsg{"env", messages.Env, ""},
	); err != nil {
		return err
	}
	if err := v.messageLines(field+".started_lines", launcher.StartedLines, newScope(startedLineNames...), false); err != nil {
		return err
	}
	if err := v.knownOps(field+".ops.", launcher.Ops); err != nil {
		return err
	}
	for _, op := range slices.Sorted(maps.Keys(launcher.Ops)) {
		if err := v.op(field+".ops."+op, op, launcher.Ops[op]); err != nil {
			return err
		}
	}
	return v.requiredOps(def, name, launcher)
}

func (v validator) requiredOps(def *Definition, name string, launcher LauncherDefinition) error {
	has := func(op string) bool {
		_, ok := launcher.Ops[op]
		if !ok {
			_, ok = def.Ops[op]
		}
		return ok
	}
	required := []string{OpCreateContainer, OpRunCommand, OpPaneFacts, OpReadOutput, OpDeliverText, OpTopology, OpContainerExists, OpReverseLookup, OpCloseContainer}
	for _, entry := range []struct {
		op     string
		needed bool
	}{
		{OpSetSessionMarker, def.Capabilities.PaneMetadata},
		{OpWaitOutput, def.Capabilities.WaitOutput},
		{OpFocus, def.Capabilities.Focus},
	} {
		if entry.needed {
			required = append(required, entry.op)
		} else if has(entry.op) {
			return v.fieldErr("launchers."+name+".ops", "operation %s is declared but its capability is false", entry.op)
		}
	}
	// agent_list is optional, but it reports agent identity facts only an
	// AgentIdentity backend has.
	if has(OpAgentList) && !def.Capabilities.AgentIdentity {
		return v.fieldErr("launchers."+name+".ops", "operation %s is declared but agent_identity is false", OpAgentList)
	}
	slices.Sort(required)
	for _, op := range required {
		if !has(op) {
			return v.fieldErr("launchers."+name+".ops", "required operation %s is missing", op)
		}
	}
	return nil
}

// op validates one operation; label names it in errors, including the
// launcher for an override.
func (v validator) op(label, name string, op Op) error {
	v = v.inOp(label)
	spec := opSpecs[name]
	if len(op.Steps) == 0 && op.Candidates == nil {
		return v.fieldErr("steps", "must not be empty")
	}
	names, results := newScope(spec.inputs...), newScope(spec.results...)
	if (op.Unavailable != nil || op.ClosedWhen != nil) && !spec.has(opFocus) {
		return v.fieldErr("unavailable", "only the focus operation declares unavailable and closed_when")
	}
	if err := v.messageLines("unavailable", op.Unavailable, names, false); err != nil {
		return err
	}
	if err := v.conditions("closed_when", op.ClosedWhen, names.with(paneFactNames...)); err != nil {
		return err
	}
	names, err := v.steps("steps", name, op.Steps, names)
	if err != nil {
		return err
	}
	if op.Candidates != nil {
		if !spec.has(opCandidates) {
			return v.fieldErr("candidates", "only prepare and create_container declare candidates")
		}
		if names, err = v.candidates(name, op.Candidates, names, results); err != nil {
			return err
		}
	}
	if (op.Rows == nil && spec.has(opRequireRows)) || (op.Rows != nil && spec.rowResults == nil) {
		return v.fieldErr("rows", "reverse_lookup and agent_list require rows, and only they and topology declare them")
	}
	if op.Rows != nil {
		if err := v.rows(name, op.Rows, names); err != nil {
			return err
		}
	}
	if err := v.resultTemplates("result.", name, op.Result, results, names, "is not a result field of %s"); err != nil {
		return err
	}
	if spec.has(opRequireCreate) && (op.Result["container"] == "" || op.Result["pane"] == "") {
		return v.fieldErr("result", "create_container must map container and pane")
	}
	return nil
}

// steps validates a step list in order and returns the scope extended with
// the stores the steps define.
func (v validator) steps(field, op string, steps []Step, names scope) (scope, error) {
	for index := range steps {
		next, err := v.atStep(field+"["+strconv.Itoa(index)+"]").step(op, &steps[index], names)
		if err != nil {
			return nil, err
		}
		names = next
	}
	return names, nil
}

// maxUnsetEnv bounds the unset_env list of one step.
const maxUnsetEnv = 16

// unsetEnv checks a step's unset_env: portable variable names, no duplicates,
// a bounded count, and no stdin (RunEnv carries no input).
func (v validator) unsetEnv(step *Step) error {
	if step.UnsetEnv == nil {
		return nil
	}
	if len(step.UnsetEnv) == 0 || len(step.UnsetEnv) > maxUnsetEnv {
		return v.fieldErr("unset_env", "must hold 1 to %d names", maxUnsetEnv)
	}
	if step.Stdin != "" {
		return v.fieldErr("unset_env", "cannot be combined with stdin")
	}
	seen := make(map[string]bool, len(step.UnsetEnv))
	for _, name := range step.UnsetEnv {
		if !envNamePattern.MatchString(name) {
			return v.fieldErr("unset_env", "%q is not a valid environment variable name", name)
		}
		if seen[name] {
			return v.fieldErr("unset_env", "%q is listed twice", name)
		}
		seen[name] = true
	}
	return nil
}

func (v validator) step(op string, step *Step, names scope) (scope, error) {
	spec := opSpecs[op]
	if err := v.conditions("when", step.When, names); err != nil {
		return nil, err
	}
	if (step.Fail != nil) == (step.Argv != nil) {
		return nil, v.fieldErr("argv", "a step declares exactly one of argv and fail")
	}
	if step.Fail != nil {
		if step.Stdin != "" || step.Store != "" || step.Output != nil || step.Fields != nil || step.Expect != nil || step.Poll != nil ||
			step.OnError != "" || step.Timeout != "" || step.Delay != "" || step.StopOnSuccess || step.Messages != (StepMessages{}) || step.UnsetEnv != nil {
			return nil, v.fieldErr("fail", "a fail step declares only when and fail")
		}
		return names, v.message("fail", step.Fail, names)
	}
	if len(step.Argv) == 0 {
		return nil, v.fieldErr("argv", "must not be empty")
	}
	if len(step.Stdin) > 64<<10 || strings.ContainsRune(step.Stdin, '\x00') {
		return nil, v.fieldErr("stdin", "must be at most 64 KiB and contain no NUL")
	}
	if err := v.unsetEnv(step); err != nil {
		return nil, err
	}
	if err := v.argv("argv", step.Argv, names); err != nil {
		return nil, err
	}
	if step.Output != nil {
		if err := process.ValidateTerminalOutput(*step.Output); err != nil {
			return nil, v.fieldErr("output", "%s", err.Error())
		}
		if step.Output.Format != "" && step.Output.Format != process.FormatJSON {
			return nil, v.fieldErr("output.format", "terminal definitions use the whole-document form only")
		}
	}
	if step.OnError != "" && step.OnError != OnErrorFail && step.OnError != OnErrorContinue && step.OnError != OnErrorMetaMissing {
		return nil, v.fieldErr("on_error", "must be fail, continue or meta_missing")
	}
	if step.Timeout != "" {
		if _, err := positiveDuration(step.Timeout); err != nil {
			return nil, v.fieldErr("timeout", "%s", err.Error())
		}
	}
	if step.Delay != "" {
		if err := stepDelay(step.Delay); err != nil {
			return nil, v.fieldErr("delay", "%s", err.Error())
		}
	}
	if err := v.poll(spec, step.Poll, names); err != nil {
		return nil, err
	}
	m := step.Messages
	if err := v.optionalMessages("messages.", names.with(stepMessageNames...),
		optionalMsg{"exec", m.Exec, ""}, optionalMsg{"exit", m.Exit, ""}, optionalMsg{"invalid", m.Invalid, ""},
		optionalMsg{"not_json", m.NotJSON, ""}, optionalMsg{"not_object", m.NotObject, ""},
		optionalMsg{"missing_result", m.MissingResult, ""}, optionalMsg{"gone", m.Gone, ""},
	); err != nil {
		return nil, err
	}
	if (step.Fields != nil || step.Expect != nil || step.GoneWhen != nil) && step.Store == "" {
		return nil, v.fieldErr("store", "fields, expect and gone_when need a store name")
	}
	if step.GoneWhen != nil && !spec.has(opGoneWhen) {
		return nil, v.fieldErr("gone_when", "only pane_facts and container_exists steps declare gone_when")
	}
	if step.Messages.Gone != nil && step.GoneWhen == nil {
		return nil, v.fieldErr("messages.gone", "is only used with gone_when")
	}
	if step.Store == "" {
		return names, nil
	}
	if !storeNamePattern.MatchString(step.Store) {
		return nil, v.fieldErr("store", "must match %s", storeNamePattern)
	}
	fields, err := v.fields("fields", step.Fields)
	if err != nil {
		return nil, err
	}
	names = names.withStore(step.Store, fields)
	if err := v.conditions("expect", step.Expect, names); err != nil {
		return nil, err
	}
	return names, v.conditions("gone_when", step.GoneWhen, names)
}

func (v validator) fields(field string, fields map[string]string) ([]string, error) {
	names := slices.Sorted(maps.Keys(fields))
	for _, name := range names {
		if !storeNamePattern.MatchString(name) {
			return nil, v.fieldErr(field+"."+name, "field name must match %s", storeNamePattern)
		}
		if slices.Contains(implicitStoreFields, name) {
			return nil, v.fieldErr(field+"."+name, "field name is reserved")
		}
		if err := validateFieldParser(fields[name]); err != nil {
			return nil, v.fieldErr(field+"."+name, "%s", err.Error())
		}
	}
	return names, nil
}

func (v validator) poll(spec opSpec, poll *Poll, names scope) error {
	if poll == nil {
		return nil
	}
	if _, err := positiveDuration(poll.Interval); err != nil {
		return v.fieldErr("poll.interval", "%s", err.Error())
	}
	if poll.Timeout == "{timeout_ms}" {
		if !names.allows("timeout_ms") {
			return v.fieldErr("poll.timeout", "{timeout_ms} is only available to wait_ready and wait_output")
		}
	} else if _, err := positiveDuration(poll.Timeout); err != nil {
		return v.fieldErr("poll.timeout", "%s", err.Error())
	}
	switch {
	case poll.Until == "matched":
		if !spec.has(opMatched) {
			return v.fieldErr("poll.until", "matched compares the wait_output marker and is only valid there")
		}
	case poll.Until == "nonempty":
	case strings.HasPrefix(poll.Until, "json_field:"):
		path, _, ok := strings.Cut(strings.TrimPrefix(poll.Until, "json_field:"), "=")
		if !ok || process.ValidateTerminalOutput(process.OutputSpec{Source: process.SourceStdout, Parse: "json_field:" + path}) != nil {
			return v.fieldErr("poll.until", "must be json_field:<dotted.path>=<value>")
		}
	default:
		return v.fieldErr("poll.until", "must be matched, nonempty or json_field:<dotted.path>=<value>")
	}
	return nil
}

func (v validator) candidates(op string, candidates *Candidates, names scope, results scope) (scope, error) {
	if len(candidates.Values) == 0 {
		return nil, v.fieldErr("candidates.values", "must not be empty")
	}
	for index, value := range candidates.Values {
		if err := v.template("candidates.values["+strconv.Itoa(index)+"]", value, names, process.TemplateArgvTab); err != nil {
			return nil, err
		}
	}
	if len(candidates.Steps) == 0 {
		return nil, v.fieldErr("candidates.steps", "must not be empty")
	}
	candidateNames, err := v.steps("candidates.steps", op, candidates.Steps, names.with("candidate"))
	if err != nil {
		return nil, err
	}
	if len(candidates.Select) == 0 {
		return nil, v.fieldErr("candidates.select", "must not be empty")
	}
	for index, entry := range candidates.Select {
		label := "candidates.select[" + strconv.Itoa(index) + "]"
		if len(entry.When) == 0 {
			return nil, v.fieldErr(label+".when", "must not be empty")
		}
		if err := v.conditions(label+".when", entry.When, candidateNames); err != nil {
			return nil, err
		}
		if err := v.resultTemplates(label+".result.", op, entry.Result, results, candidateNames, "is not a result field of %s"); err != nil {
			return nil, err
		}
	}
	// Candidate stores are discarded when no candidate is picked, so the
	// fallback sees only the stores of the operation steps.
	return v.steps("candidates.fallback", op, candidates.Fallback, names)
}

func (v validator) rows(op string, rows *Rows, names scope) error {
	spec := opSpecs[op]
	if !names["step."+rows.From+".text"] {
		return v.fieldErr("rows.from", "must name a store of an earlier step")
	}
	if rows.Split != "" && rows.Split != "lines" {
		path, ok := strings.CutPrefix(rows.Split, "json_array:")
		if !ok || process.ValidateTerminalOutput(process.OutputSpec{Source: process.SourceStdout, Parse: "json_field:" + path}) != nil {
			return v.fieldErr("rows.split", "must be lines or json_array:<dotted.path>")
		}
	}
	if len(rows.Fields) == 0 {
		return v.fieldErr("rows.fields", "must not be empty")
	}
	fields, err := v.fields("rows.fields", rows.Fields)
	if err != nil {
		return err
	}
	rowNames := names
	for _, field := range fields {
		rowNames = rowNames.with("row." + field)
	}
	if err := v.conditions("rows.expect", rows.Expect, rowNames); err != nil {
		return err
	}
	if err := v.messageLines("rows.checks", rows.Checks, rowNames, true); err != nil {
		return err
	}
	if len(rows.Match) == 0 {
		return v.fieldErr("rows.match", "must not be empty")
	}
	if err := v.conditions("rows.match", rows.Match, rowNames); err != nil {
		return err
	}
	if rows.Session != nil {
		if !spec.has(opRowSession) {
			return v.fieldErr("rows.session", "only reverse_lookup declares a session identity")
		}
		if !slices.Contains(fields, rows.Session.Kind) || !slices.Contains(fields, rows.Session.Value) {
			return v.fieldErr("rows.session", "kind and value must name extracted rows.fields")
		}
	}
	if err := v.resultTemplates("rows.result.", op, rows.Result, newScope(spec.rowResults...), rowNames, "is not a row result field of %s"); err != nil {
		return err
	}
	if rows.Result["pane"] == "" || (spec.has(opRowSession) && rows.Result["container"] == "") {
		return v.fieldErr("rows.result", "must map the pane (and the container for reverse_lookup)")
	}
	m := rows.Messages
	return v.optionalMessages("rows.messages.", names,
		optionalMsg{"missing", m.Missing, ""}, optionalMsg{"invalid", m.Invalid, ""}, optionalMsg{"none", m.None, ""},
		optionalMsg{"ambiguous", m.Ambiguous, "count"}, optionalMsg{"incomplete", m.Incomplete, "detail"},
	)
}

func positiveDuration(text string) (time.Duration, error) {
	duration, err := time.ParseDuration(text)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q", text)
	}
	if duration <= 0 {
		return 0, fmt.Errorf("duration %q must be positive", text)
	}
	return duration, nil
}

// MaxStepDelay bounds a step delay, so a definition cannot stall an
// operation whose caller passes no deadline.
const MaxStepDelay = 5 * time.Second

func stepDelay(text string) error {
	duration, err := positiveDuration(text)
	if err != nil {
		return err
	}
	if duration > MaxStepDelay {
		return fmt.Errorf("duration %q exceeds %s", text, MaxStepDelay)
	}
	return nil
}
