package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
)

const AgentDefinitionFileMaxBytes = 1 << 20

const agentIssueSentinel = "\x01definition\x01"

type AgentDefinitionIssue struct {
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
	Detail  string `json:"detail,omitempty"`
}

var reservedDeviceNames = map[string]struct{}{
	"con": {}, "prn": {}, "aux": {}, "nul": {},
	"com1": {}, "com2": {}, "com3": {}, "com4": {}, "com5": {}, "com6": {}, "com7": {}, "com8": {}, "com9": {},
	"lpt1": {}, "lpt2": {}, "lpt3": {}, "lpt4": {}, "lpt5": {}, "lpt6": {}, "lpt7": {}, "lpt8": {}, "lpt9": {},
}

func SafeAgentFileName(name string) bool {
	if !ValidAgentName(name) {
		return false
	}
	_, reserved := reservedDeviceNames[name]
	return !reserved
}

func EmbeddedAgentJSON(name string) ([]byte, bool) {
	if !ValidAgentName(name) || !isBuiltinAgent(name) {
		return nil, false
	}
	data, err := embeddedAgentFS.ReadFile(path.Join("agents", name+".json"))
	if err != nil {
		return nil, false
	}
	return data, true
}

func UserAgentDefinitionDir() (root, dir string, err error) {
	for _, candidate := range AgentDefinitionDirs() {
		if candidate.Source == AgentSourceGlobal {
			return firstNonEmpty(candidate.Root, candidate.Path), candidate.Path, nil
		}
	}
	return "", "", errors.New("no user agent definition directory")
}

func firstNonEmpty(root, fallback string) string {
	if root != "" {
		return root
	}
	return fallback
}

func ValidateAgentDefinitionFile(name, defDir string, data []byte) (AgentDefinition, []AgentDefinitionIssue) {
	var issues []AgentDefinitionIssue
	if len(data) > AgentDefinitionFileMaxBytes {
		return AgentDefinition{}, []AgentDefinitionIssue{{Message: "definition is larger than 1 MiB"}}
	}
	if !SafeAgentFileName(name) {
		issues = append(issues, AgentDefinitionIssue{Field: "name", Message: "agent name must match ^[a-z][a-z0-9_-]{0,63}$ and must not be a reserved device name"})
	}
	var probe struct {
		SchemaVersion int    `json:"schema_version"`
		Name          string `json:"name"`
	}
	if err := json.Unmarshal(data, &probe); err == nil {
		if probe.SchemaVersion != AgentSchemaVersion {
			issues = append(issues, AgentDefinitionIssue{Field: "schema_version", Message: fmt.Sprintf("schema_version must be %d", AgentSchemaVersion)})
		}
		if probe.Name != name {
			issues = append(issues, AgentDefinitionIssue{Field: "name", Message: "name in the definition must equal the agent name of the file"})
		}
	}
	def, err := parseAgentDefinitionFileWithDir(agentIssueSentinel, name, defDir, data)
	if err == nil {
		if len(issues) > 0 {
			return AgentDefinition{}, issues
		}
		return def, nil
	}
	issue := agentIssueFromError(err)
	for _, existing := range issues {
		if issue.Field != "" && existing.Field == issue.Field {
			return AgentDefinition{}, issues
		}
	}
	return AgentDefinition{}, append(issues, issue)
}

var unknownJSONFieldPattern = regexp.MustCompile(`json: unknown field "([^"]*)"`)

func agentIssueFromError(err error) AgentDefinitionIssue {
	message := err.Error()
	if field, ok := templateSlot(message, "config.agent_embed_invalid"); ok {
		return fieldIssue(field)
	}
	if detail, ok := templateSlot(message, "config.agent_definition_invalid"); ok {
		return AgentDefinitionIssue{Message: "definition is invalid", Detail: detail}
	}
	return AgentDefinitionIssue{Message: "definition is invalid", Detail: strings.ReplaceAll(message, agentIssueSentinel, "definition")}
}

func fieldIssue(field string) AgentDefinitionIssue {
	if match := unknownJSONFieldPattern.FindStringSubmatch(field); match != nil {
		return AgentDefinitionIssue{Field: match[1], Message: "unknown field"}
	}
	if strings.ContainsAny(field, " \t\n:") {
		return AgentDefinitionIssue{Message: "definition is not valid JSON for Schema v2", Detail: field}
	}
	return AgentDefinitionIssue{Field: field, Message: "missing, invalid, or unsupported value"}
}

func templateSlot(message, id string) (string, bool) {
	const first, second = "\x02first\x02", "\x02second\x02"
	template := Text(id, first, second)
	prefix, rest, ok := strings.Cut(template, first)
	if !ok {
		return "", false
	}
	middle, suffix, ok := strings.Cut(rest, second)
	if !ok {
		return "", false
	}
	head := prefix + agentIssueSentinel + middle
	if !strings.HasPrefix(message, head) || !strings.HasSuffix(message, suffix) || len(message) < len(head)+len(suffix) {
		return "", false
	}
	return message[len(head) : len(message)-len(suffix)], true
}

func DecodeAgentDefinitionObject(data []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var object map[string]any
	if err := dec.Decode(&object); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("trailing JSON")
	}
	if object == nil {
		return nil, errors.New("definition must be a JSON object")
	}
	return object, nil
}
