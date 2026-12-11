package config

import (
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

func validDiscoveryPlaceholder(arg string) bool {
	rest := strings.NewReplacer("{cwd}", "", "{task_id}", "").Replace(arg)
	return !strings.ContainsAny(rest, "{}")
}

func invalidDiscoveryArgPlaceholder(arg string) bool {
	rest := strings.NewReplacer(
		"{cwd}", "",
		"{task_id}", "",
		"{agent}", "",
		"{phase}", "",
		"{launch_start}", "",
		"{prompt_file}", "",
		"{def_dir}", "",
	).Replace(arg)
	return strings.ContainsAny(rest, "{}")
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
	d := s.Discovery
	if d == nil || len(d.Command) == 0 {
		return agentDefinitionError(name, Text("config.agent_discovery"))
	}
	if !validateAgentProgramForDef(d.Command[0], defDir, true) {
		return agentDefinitionError(name, Text("config.agent_discovery"))
	}
	for _, arg := range d.Command[1:] {
		if !validAgentText(arg) || invalidDiscoveryArgPlaceholder(arg) {
			return agentDefinitionError(name, Text("config.agent_discovery"))
		}
		if defDir == "" && strings.Contains(arg, defDirPlaceholder) {
			return agentDefinitionError(name, Text("config.agent_discovery"))
		}
	}
	switch d.Format {
	case "json", "jsonl":
		if !sessionFieldName.MatchString(d.IDField) {
			return agentDefinitionError(name, Text("config.agent_discovery"))
		}
	case "lines":
		if d.IDField != "" || len(d.Match) != 0 {
			return agentDefinitionError(name, Text("config.agent_discovery"))
		}
	default:
		return agentDefinitionError(name, Text("config.agent_discovery"))
	}
	for _, m := range d.Match {
		if !sessionFieldName.MatchString(m.Field) || !validAgentText(m.Equals) || !validDiscoveryPlaceholder(m.Equals) {
			return agentDefinitionError(name, Text("config.agent_discovery"))
		}
	}
	if d.TimeoutMS != 0 && (d.TimeoutMS < sessionDiscoveryMinTimeoutMS || d.TimeoutMS > sessionDiscoveryMaxTimeoutMS) {
		return agentDefinitionError(name, Text("config.agent_discovery"))
	}
	if d.IntervalMS != 0 && (d.IntervalMS < sessionDiscoveryMinIntervalMS || d.IntervalMS > sessionDiscoveryMaxIntervalMS || d.IntervalMS >= int(d.Timeout()/time.Millisecond)) {
		return agentDefinitionError(name, Text("config.agent_discovery"))
	}
	if d.MaxBytes != 0 && (d.MaxBytes < sessionDiscoveryMinMaxBytes || d.MaxBytes > sessionDiscoveryMaxMaxBytes) {
		return agentDefinitionError(name, Text("config.agent_discovery"))
	}
	return nil
}

// validateSessionFile checks an optional session.file declaration.
func validateSessionFile(name string, s *AgentSessionDefinition) error {
	if s == nil || s.File == nil {
		return nil
	}
	f := s.File
	if !contains(SessionFileFormats, f.Format) {
		return agentDefinitionError(name, Text("config.agent_session_file"))
	}
	if !sessionFieldName.MatchString(f.IDField) {
		return agentDefinitionError(name, Text("config.agent_session_file"))
	}
	if (f.TypeField == "") != (f.TypeValue == "") {
		return agentDefinitionError(name, Text("config.agent_session_file"))
	}
	if f.TypeField != "" && (!sessionFieldName.MatchString(f.TypeField) || !validAgentText(f.TypeValue)) {
		return agentDefinitionError(name, Text("config.agent_session_file"))
	}
	if f.MaxBytes < 0 || f.MaxBytes > MaxSessionFileMaxBytes {
		return agentDefinitionError(name, Text("config.agent_session_file"))
	}
	return nil
}

func cloneDiscovery(src *SessionDiscovery) *SessionDiscovery {
	if src == nil {
		return nil
	}
	out := *src
	out.Command = slices.Clone(src.Command)
	out.Match = slices.Clone(src.Match)
	return &out
}

// canonicalSessionDir normalizes a directory for the {cwd} match on untrusted
// CLI output: both sides are cleaned and symlink-resolved so a different
// spelling of the same directory still binds.
func canonicalSessionDir(p string) string {
	abs, err := filepath.Abs(p)
	if err == nil {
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
