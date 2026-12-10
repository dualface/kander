package config

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// AgentConfigEnv is one environment variable an agent itself reads to relocate
// its global config directory.
type AgentConfigEnv struct {
	Name string `json:"name"`
	// Join is the subdirectory below the variable's directory, such as
	// "opencode" under XDG_CONFIG_HOME; empty means the variable names the
	// config directory itself.
	Join string `json:"join,omitempty"`
	// AbsoluteOnly ignores relative values, as the XDG base directory
	// specification requires.
	AbsoluteOnly bool `json:"absolute_only,omitzero"`
}

// AgentConfigHome declares an agent's default global config directory relative
// to the home directory and the environment sources that relocate it, highest
// precedence first.
type AgentConfigHome struct {
	Default string           `json:"default,omitempty"`
	Env     []AgentConfigEnv `json:"env,omitempty"`
	// Fixed marks a directory the agent only reads at its default place, so
	// neither variables nor agents.<name>.config_dir may relocate it.
	Fixed bool `json:"fixed,omitzero"`
}

var envNamePattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

func validateConfigHome(fileName string, home *AgentConfigHome) error {
	if home == nil {
		return nil
	}
	if home.Default != "" && !cleanRelativeSlashPath(home.Default) {
		return embedAgentError(fileName, "config_home.default")
	}
	if home.Fixed && len(home.Env) > 0 {
		return embedAgentError(fileName, "config_home.fixed")
	}
	for _, env := range home.Env {
		if !envNamePattern.MatchString(env.Name) {
			return embedAgentError(fileName, "config_home.env.name")
		}
		if env.Join != "" && !cleanRelativeSlashPath(env.Join) {
			return embedAgentError(fileName, "config_home.env.join")
		}
	}
	return nil
}

func cleanRelativeSlashPath(p string) bool {
	return validAgentText(p) && !strings.Contains(p, `\`) && !path.IsAbs(p) &&
		path.Clean(p) == p && p != "." && p != ".." && !strings.HasPrefix(p, "../")
}

// validConfigDirValue accepts an absolute path or a ~ / ~/ path; a relative
// value would depend on the directory kander happens to run from.
func validConfigDirValue(value string) bool {
	if !validAgentText(value) {
		return false
	}
	return value == "~" || strings.HasPrefix(value, "~/") || filepath.IsAbs(value)
}

// ExpandConfigDir expands a leading ~ or ~/ to the home directory and resolves
// any other relative value from the current working directory.
func ExpandConfigDir(value string) (string, error) {
	if value == "~" || strings.HasPrefix(value, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", configErrorfWrap(err, "config.cannot_resolve_home_directory")
		}
		value = home + value[1:]
	}
	return filepath.Abs(value)
}

// ScopeConfigFile is the config file that holds the scope-only keys of paths:
// KANDER_CONFIG when set, otherwise the scope's config.json.
func ScopeConfigFile(paths InstallPaths) string {
	if override := os.Getenv(EnvConfig); override != "" {
		return expandUser(override)
	}
	return paths.ConfigPath
}

// ScopeAgentConfigDir returns agents.<name>.config_dir from the scope config
// file of paths (KANDER_CONFIG when set). A project overlay is never read: it
// ships with a repository and must not redirect writes to the user's global
// agent files. Paths without a config file yield no override.
func ScopeAgentConfigDir(paths InstallPaths, name string) (string, error) {
	file := ScopeConfigFile(paths)
	if file == "" {
		return "", nil
	}
	cfg, _, err := loadScopeRawAt(file, true)
	if err != nil {
		return "", err
	}
	return cfg.Agents[name].ConfigDir, nil
}

// scanMisplacedConfigDir lists well-formed config_dir entries placed on
// non-built-in agents or built-in agents whose config_home is fixed. They are
// ignored and preserved on save without blocking configuration load.
func scanMisplacedConfigDir(raw any) []Ignored {
	obj, ok := asObject(raw)
	if !ok {
		return nil
	}
	var out []Ignored
	for name, value := range obj {
		fields, ok := asObject(value)
		if !ok {
			continue
		}
		v, declared := fields["config_dir"]
		if !declared {
			continue
		}
		if !isBuiltinAgent(name) {
			out = append(out, Ignored{
				Path:   []string{"agents", name, "config_dir"},
				Kind:   IgnoredMisplacedField,
				Reason: Text("config.agent_config_dir_builtin_only"),
				Value:  v,
			})
		} else if isBuiltinFixedConfigHome(name) {
			out = append(out, Ignored{
				Path:   []string{"agents", name, "config_dir"},
				Kind:   IgnoredMisplacedField,
				Reason: Text("config.agent_config_dir_fixed"),
				Value:  v,
			})
		}
	}
	return out
}

// dropOverlayScopeOnlyFields removes agents.<name>.config_dir and
// agents.<name>.executor_code_mode from an overlay copy before the merge: the
// effective config never carries an overlay value of a host setting, and an
// invalid one cannot fail Load while doctor reports it as ignored.
func dropOverlayScopeOnlyFields(overlay map[string]any) {
	for _, field := range ScopeOnlyAgentFields {
		dropOverlayAgentField(overlay, field)
	}
}

// ScopeOnlyAgentFields are the agents.<name> keys only the scope config file
// sets; a project overlay value is dropped before the merge.
var ScopeOnlyAgentFields = []string{"config_dir", executorCodeModeKey}

// retiredTopLevelKeys are top-level keys that earlier versions wrote and this
// version accepts with any value and drops: install_rules, the switch for
// writing rules into agent directories, and rules, the rule module switches
// (every rule module now applies).
var retiredTopLevelKeys = []string{"install_rules", "rules"}

// DropRetiredKeys removes the retired top-level keys and the retired
// agents.<name>.install_rules keys from a raw configuration document. An agent
// entry or agents map left empty solely by dropping install_rules is removed too.
func DropRetiredKeys(doc map[string]any) {
	if doc == nil {
		return
	}
	for _, key := range retiredTopLevelKeys {
		delete(doc, key)
	}
	dropOverlayAgentField(doc, "install_rules")
}

// withoutRetiredKeys returns doc unchanged when it carries no retired keys, or
// a deep copy with them removed so callers' maps stay untouched.
func withoutRetiredKeys(doc map[string]any) map[string]any {
	if !hasRetiredKeys(doc) {
		return doc
	}
	cleaned := cloneRawObjectDeep(doc)
	DropRetiredKeys(cleaned)
	return cleaned
}

func hasRetiredKeys(doc map[string]any) bool {
	if doc == nil {
		return false
	}
	for _, key := range retiredTopLevelKeys {
		if _, ok := doc[key]; ok {
			return true
		}
	}
	agents, ok := asObject(doc["agents"])
	if !ok {
		return false
	}
	for _, value := range agents {
		if fields, ok := asObject(value); ok {
			if _, ok := fields["install_rules"]; ok {
				return true
			}
		}
	}
	return false
}

// dropOverlayAgentField removes one scope-only field from every agent entry of
// an overlay copy. An agent entry left empty by the removal goes too.
func dropOverlayAgentField(overlay map[string]any, field string) {
	agents, ok := asObject(overlay["agents"])
	if !ok {
		return
	}
	for name, value := range agents {
		fields, ok := asObject(value)
		if !ok {
			continue
		}
		if _, declared := fields[field]; !declared {
			continue
		}
		delete(fields, field)
		if len(fields) == 0 {
			delete(agents, name)
		}
	}
	if len(agents) == 0 {
		delete(overlay, "agents")
	}
}

// OverlayAgentFieldOwners returns the project overlay path and the agents whose
// entry there declares field, one of ScopeOnlyAgentFields; the merge drops
// those values.
func OverlayAgentFieldOwners(field string) (string, []string, error) {
	file, raw, err := readOverlay("")
	if err != nil || raw == nil {
		return "", nil, err
	}
	agents, _ := asObject(raw["agents"])
	var names []string
	for name, value := range agents {
		fields, _ := asObject(value)
		if _, ok := fields[field]; ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return file, names, nil
}
