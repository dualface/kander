package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ErrSessionListInvalid means a session.discovery command produced malformed
// output, missed its declared id_field, or emitted an invalid session id.
var ErrSessionListInvalid = errors.New("session list output is invalid")

var sessionReferenceRe = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// ValidSessionReference reports whether id is a valid session reference.
func ValidSessionReference(id string) bool {
	return sessionReferenceRe.MatchString(id)
}

// SessionDiscovery declares how an agent CLI enumerates its own sessions, so a
// launch can identify the session it created without a Go hook. Command is the
// full argv array (Command[0] may be "{path}" to refer to the agent program),
// spawned directly with no shell.
type SessionDiscovery struct {
	Command    []string         `json:"command"`
	Format     string           `json:"format"`
	IDField    string           `json:"id_field,omitempty"`
	Match      []DiscoveryMatch `json:"match,omitempty"`
	TimeoutMS  int              `json:"timeout_ms,omitzero"`
	IntervalMS int              `json:"interval_ms,omitzero"`
	MaxBytes   int64            `json:"max_bytes,omitzero"`
}

// DiscoveryMatch filters enumerated records: Field must be a string equal to
// Equals after placeholder expansion. Supported placeholders are {cwd} for the
// launch project directory and {task_id} for the card's task ID.
type DiscoveryMatch struct {
	Field  string `json:"field"`
	Equals string `json:"equals"`
}

const (
	sessionDiscoveryDefaultTimeoutMS  = 10000
	sessionDiscoveryDefaultIntervalMS = 100
	sessionDiscoveryDefaultMaxBytes   = 1 << 20

	sessionDiscoveryMinTimeoutMS  = 1000
	sessionDiscoveryMaxTimeoutMS  = 120000
	sessionDiscoveryMinIntervalMS = 20
	sessionDiscoveryMaxIntervalMS = 10000
	sessionDiscoveryMinMaxBytes   = 4096
	sessionDiscoveryMaxMaxBytes   = 16 << 20

	sessionHookPrefix = "hook:"
)

var sessionFieldName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.\-]{0,63}$`)

// Timeout returns the total discovery budget after a launch.
func (d *SessionDiscovery) Timeout() time.Duration {
	if d.TimeoutMS <= 0 {
		return time.Duration(sessionDiscoveryDefaultTimeoutMS) * time.Millisecond
	}
	return time.Duration(d.TimeoutMS) * time.Millisecond
}

// Interval returns the pause between two enumerations.
func (d *SessionDiscovery) Interval() time.Duration {
	if d.IntervalMS <= 0 {
		return time.Duration(sessionDiscoveryDefaultIntervalMS) * time.Millisecond
	}
	return time.Duration(d.IntervalMS) * time.Millisecond
}

// OutputLimit returns the maximum accepted enumerate output in bytes.
func (d *SessionDiscovery) OutputLimit() int64 {
	if d.MaxBytes <= 0 {
		return sessionDiscoveryDefaultMaxBytes
	}
	return d.MaxBytes
}

// validateSessionDiscovery checks the session mode/discovery combination of one
// agent definition.
func validateSessionDiscovery(name, defDir string, s *AgentSessionDefinition) error {
	if s == nil {
		return nil
	}
	if s.Mode != "discovered" {
		if s.Discovery != nil {
			return agentDefinitionError(name, Text("config.agent_discovery_only"))
		}
		return nil
	}
	invalid := func() error { return agentDefinitionError(name, Text("config.agent_discovery")) }
	d := s.Discovery
	if d == nil || !validateHelperCommand(d.Command, defDir, discoveryArgPlaceholders) {
		return invalid()
	}
	switch d.Format {
	case "json", "jsonl":
		if !sessionFieldName.MatchString(d.IDField) {
			return invalid()
		}
	case "lines":
		if d.IDField != "" || len(d.Match) != 0 {
			return invalid()
		}
	default:
		return invalid()
	}
	for _, m := range d.Match {
		if !sessionFieldName.MatchString(m.Field) || !validAgentText(m.Equals) || hasUnknownPlaceholder(m.Equals, "{cwd}", "{task_id}") {
			return invalid()
		}
	}
	if d.TimeoutMS != 0 && (d.TimeoutMS < sessionDiscoveryMinTimeoutMS || d.TimeoutMS > sessionDiscoveryMaxTimeoutMS) {
		return invalid()
	}
	if d.IntervalMS != 0 && (d.IntervalMS < sessionDiscoveryMinIntervalMS || d.IntervalMS > sessionDiscoveryMaxIntervalMS || d.IntervalMS >= int(d.Timeout()/time.Millisecond)) {
		return invalid()
	}
	if d.MaxBytes != 0 && (d.MaxBytes < sessionDiscoveryMinMaxBytes || d.MaxBytes > sessionDiscoveryMaxMaxBytes) {
		return invalid()
	}
	return nil
}

// validateSessionFile checks an optional session.file declaration.
func validateSessionFile(name string, s *AgentSessionDefinition) error {
	if s == nil || s.File == nil {
		return nil
	}
	invalid := func() error { return agentDefinitionError(name, Text("config.agent_session_file")) }
	f := s.File
	if !contains(SessionFileFormats, f.Format) || !sessionFieldName.MatchString(f.IDField) {
		return invalid()
	}
	if (f.TypeField == "") != (f.TypeValue == "") {
		return invalid()
	}
	if f.TypeField != "" && (!sessionFieldName.MatchString(f.TypeField) || !validAgentText(f.TypeValue)) {
		return invalid()
	}
	if f.MaxBytes < 0 || f.MaxBytes > MaxSessionFileMaxBytes {
		return invalid()
	}
	return nil
}

// canonicalSessionDir normalizes a directory for the {cwd} match on untrusted
// CLI output: both sides are cleaned and symlink-resolved so a different
// spelling of the same directory still binds.
func canonicalSessionDir(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	return filepath.Clean(p)
}

func discoveryMatchEquals(template, cwd, taskID string) string {
	return strings.NewReplacer("{cwd}", canonicalSessionDir(cwd), "{task_id}", taskID).Replace(template)
}

func recordMatches(match []DiscoveryMatch, record map[string]any, cwd, taskID string) bool {
	for _, m := range match {
		value, ok := record[m.Field].(string)
		if !ok {
			return false
		}
		want := m.Equals
		if strings.Contains(want, "{cwd}") {
			if canonicalSessionDir(value) != discoveryMatchEquals(want, cwd, taskID) {
				return false
			}
			continue
		}
		if value != discoveryMatchEquals(want, cwd, taskID) {
			return false
		}
	}
	return true
}

// ParseSessionList decodes one session.discovery output into validated session
// ids. Malformed output, a missing id field, and an invalid id all fail closed
// with ErrSessionListInvalid.
func ParseSessionList(disc *SessionDiscovery, stdout, cwd, taskID string) ([]string, error) {
	if disc == nil {
		return nil, ErrSessionListInvalid
	}
	var records []map[string]any
	switch disc.Format {
	case "json":
		if err := json.Unmarshal([]byte(stdout), &records); err != nil {
			return nil, ErrSessionListInvalid
		}
	case "jsonl":
		for line := range strings.SplitSeq(stdout, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var record map[string]any
			if err := json.Unmarshal([]byte(line), &record); err != nil || record == nil {
				return nil, ErrSessionListInvalid
			}
			records = append(records, record)
		}
	case "lines":
		seen := map[string]struct{}{}
		var sessions []string
		for line := range strings.SplitSeq(stdout, "\n") {
			id := strings.TrimSpace(line)
			if id == "" {
				continue
			}
			if !ValidSessionReference(id) {
				return nil, ErrSessionListInvalid
			}
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				sessions = append(sessions, id)
			}
		}
		return sessions, nil
	default:
		return nil, ErrSessionListInvalid
	}
	if disc.Format == "json" && records == nil {
		return nil, ErrSessionListInvalid
	}
	seen := map[string]struct{}{}
	var sessions []string
	for _, record := range records {
		if !recordMatches(disc.Match, record, cwd, taskID) {
			continue
		}
		id, ok := record[disc.IDField].(string)
		if !ok || !ValidSessionReference(id) {
			return nil, ErrSessionListInvalid
		}
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			sessions = append(sessions, id)
		}
	}
	return sessions, nil
}

// SessionHook is a named Go capability that argv templates cannot express.
type SessionHook struct {
	Name string
	// DiscoverAfterStart waits for a new session id after launch. The hook picks
	// the new session itself; codex-rollout selects the rollout created after the
	// launch began and reads no rollout before it.
	DiscoverAfterStart bool
	// ResolveEmptyReference scans for an existing session when SESSION has no id.
	ResolveEmptyReference bool
	// AllocateBeforeStart obtains a session id before the agent process starts.
	AllocateBeforeStart bool
	// PersistAfterStart writes a discovered session id back to the task card.
	PersistAfterStart bool
}

var registeredSessionHooks = []SessionHook{
	{Name: "codex-rollout", DiscoverAfterStart: true, ResolveEmptyReference: true},
	{Name: "droid-sessions", DiscoverAfterStart: true, PersistAfterStart: true},
	{Name: "agy-transcript", DiscoverAfterStart: true, PersistAfterStart: true},
}

// RegisteredSessionHooks returns the built-in hook list in registration order.
func RegisteredSessionHooks() []SessionHook {
	return slices.Clone(registeredSessionHooks)
}

// ParseSessionHook reports the hook name when mode is hook:<name>.
func ParseSessionHook(mode string) (string, bool) {
	name, ok := strings.CutPrefix(mode, sessionHookPrefix)
	if !ok || name == "" || strings.Contains(name, ":") {
		return "", false
	}
	return name, true
}

// LookupSessionHook resolves a registered hook from session.mode.
func LookupSessionHook(mode string) (SessionHook, bool) {
	name, ok := ParseSessionHook(mode)
	if !ok {
		return SessionHook{}, false
	}
	for _, hook := range registeredSessionHooks {
		if hook.Name == name {
			return hook, true
		}
	}
	return SessionHook{}, false
}

func validDeclaredSessionMode(mode string) bool {
	if contains([]string{"generated", "allocated", "none", "discovered"}, mode) {
		return true
	}
	_, ok := LookupSessionHook(mode)
	return ok
}

// SessionDiscoversAfterStart reports whether launch must identify the new
// session after start. Discovered mode snapshots the existing sessions before
// start; a hook selects the new session by its own rule, and a hook such as
// droid-sessions or agy-transcript also snapshots the existing sessions first.
func SessionDiscoversAfterStart(s *AgentSessionDefinition) bool {
	if s == nil {
		return false
	}
	if s.Mode == "discovered" {
		return true
	}
	hook, ok := LookupSessionHook(s.Mode)
	return ok && hook.DiscoverAfterStart
}

func SessionResolvesEmptyReference(s *AgentSessionDefinition) bool {
	if s == nil {
		return false
	}
	hook, ok := LookupSessionHook(s.Mode)
	return ok && hook.ResolveEmptyReference
}

func SessionAllocatesBeforeStart(s *AgentSessionDefinition) bool {
	if s == nil {
		return false
	}
	hook, ok := LookupSessionHook(s.Mode)
	return ok && hook.AllocateBeforeStart
}

// SessionPersistsAfterStart reports whether a discovered id must replace the
// provisional task-card session value.
func SessionPersistsAfterStart(s *AgentSessionDefinition) bool {
	if s == nil {
		return false
	}
	if s.Mode == "discovered" {
		return true
	}
	hook, ok := LookupSessionHook(s.Mode)
	return ok && hook.PersistAfterStart
}

func cloneSessionSettings(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	return cloneRawObjectDeep(src)
}

func validateSessionSettingsValue(v any) bool {
	switch typed := v.(type) {
	case string:
		return !hasUnknownPlaceholder(typed, "{cwd}")
	case map[string]any:
		// Keys stay literal and are neither expanded nor checked for braces.
		for _, elem := range typed {
			if !validateSessionSettingsValue(elem) {
				return false
			}
		}
		return true
	case []any:
		for _, elem := range typed {
			if !validateSessionSettingsValue(elem) {
				return false
			}
		}
		return true
	case []string:
		return !slices.ContainsFunc(typed, func(elem string) bool {
			return hasUnknownPlaceholder(elem, "{cwd}")
		})
	default:
		return true
	}
}

// TemplateUsesSessionSettings reports whether any argv element references the
// {session_settings} placeholder.
func TemplateUsesSessionSettings(template []string) bool {
	return argsContainPlaceholder(template, "{session_settings}")
}

func argsUseSessionSettings(args *AgentArgs) bool {
	if args == nil {
		return false
	}
	return TemplateUsesSessionSettings(args.Start) || TemplateUsesSessionSettings(args.Resume)
}

// RenderSessionSettings expands {cwd} in every string value of settings (nested
// objects and arrays included, leaving object keys unchanged) and encodes the
// resulting object as JSON.
func RenderSessionSettings(settings map[string]any, cwd string) ([]byte, error) {
	if settings == nil {
		return nil, errors.New("session_settings is nil")
	}
	rendered := renderSessionSettingsObject(settings, cwd)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rendered); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func renderSessionSettingsObject(src map[string]any, cwd string) map[string]any {
	out := make(map[string]any, len(src))
	for key, value := range src {
		out[key] = renderSessionSettingsValue(value, cwd)
	}
	return out
}

func renderSessionSettingsValue(v any, cwd string) any {
	switch typed := v.(type) {
	case string:
		return strings.ReplaceAll(typed, "{cwd}", cwd)
	case map[string]any:
		return renderSessionSettingsObject(typed, cwd)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = renderSessionSettingsValue(item, cwd)
		}
		return out
	case []string:
		out := make([]string, len(typed))
		for i, item := range typed {
			out[i] = strings.ReplaceAll(item, "{cwd}", cwd)
		}
		return out
	default:
		return v
	}
}
