package config

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

const (
	defDirPlaceholder = "{def_dir}"
	defDirPrefix      = "{def_dir}/"
	pathPlaceholder   = "{path}"
)

var (
	envVarNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	envNamePattern    = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
)

func pathWithinDir(base, cleaned string) bool {
	r, err := filepath.Rel(base, cleaned)
	return err == nil && r != "." && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) && !filepath.IsAbs(r)
}

// ExpandDefDirPath expands an executable path starting with "{def_dir}/" against
// defDir and verifies the cleaned path stays strictly inside defDir without
// traversal or backslashes.
func ExpandDefDirPath(defDir, raw string) (string, error) {
	if strings.TrimSpace(defDir) == "" {
		return "", fmt.Errorf("{def_dir} is not allowed in built-in agent definitions")
	}
	if !strings.HasPrefix(raw, defDirPrefix) {
		return "", fmt.Errorf("executable path %q using {def_dir} must start with {def_dir}/", raw)
	}
	if strings.Contains(raw, `\`) {
		return "", fmt.Errorf("executable path %q must use forward slashes", raw)
	}
	rel := strings.TrimPrefix(raw, defDirPrefix)
	if rel == "" || strings.ContainsAny(rel, "{}") {
		return "", fmt.Errorf("executable path %q has invalid {def_dir} usage", raw)
	}
	base := filepath.Clean(defDir)
	cleaned := filepath.Clean(filepath.Join(base, filepath.FromSlash(rel)))
	if !pathWithinDir(base, cleaned) {
		return "", fmt.Errorf("executable path %q escapes agent definition directory", raw)
	}
	return cleaned, nil
}

// validateAgentProgramForDef checks the syntax of an executable field (path,
// review.path, session.allocate.command[0], session.discovery.command[0]).
func validateAgentProgramForDef(raw, defDir string, allowPathPlaceholder bool) bool {
	if allowPathPlaceholder && raw == pathPlaceholder {
		return true
	}
	if !validAgentText(raw) {
		return false
	}
	if strings.Contains(raw, defDirPlaceholder) {
		_, err := ExpandDefDirPath(defDir, raw)
		return err == nil
	}
	if strings.ContainsAny(raw, "{}") {
		return false
	}
	return !strings.ContainsAny(raw, `/\`) || filepath.IsAbs(raw)
}

// ResolveExecutablePath resolves an executable field from def at runtime
// without mutating def. When raw uses "{def_dir}", the target is verified
// against symlinks, reparse points, and non-regular files through internal/fs.
// Missing programs return (nil, nil); safety or validation failures return a
// non-nil error.
func ResolveExecutablePath(def AgentDefinition, raw string, agentPathResolved *process.AgentProgram) (*process.AgentProgram, error) {
	return resolveExecutablePathWith(def, raw, agentPathResolved, process.ResolveAgentProgram)
}

func resolveExecutablePathWith(def AgentDefinition, raw string, agentPathResolved *process.AgentProgram, resolve func(string) *process.AgentProgram) (*process.AgentProgram, error) {
	if raw == "" {
		return nil, nil
	}
	if raw == pathPlaceholder {
		if agentPathResolved != nil {
			return agentPathResolved, nil
		}
		return resolveExecutablePathWith(def, def.Path, nil, resolve)
	}
	if strings.Contains(raw, defDirPlaceholder) {
		expanded, err := ExpandDefDirPath(def.DefinitionDir, raw)
		if err != nil {
			return nil, err
		}
		base := filepath.Clean(def.DefinitionDir)
		file, err := fs.OpenRegularFileIfExists(base, expanded)
		if err != nil {
			return nil, err
		}
		if file != nil {
			_ = file.Close()
		}
		// On Windows, a definition may omit .exe/.cmd/.bat; resolve and still
		// verify the resolved file stays inside defDir and is a regular file.
		prog := resolve(expanded)
		if prog == nil {
			return nil, nil
		}
		if file == nil || prog.Path != expanded {
			if err := verifyDefDirRegularFile(base, prog.Path); err != nil {
				return nil, err
			}
		}
		return prog, nil
	}
	return resolve(raw), nil
}

func verifyDefDirRegularFile(base, target string) error {
	cleaned := filepath.Clean(target)
	if !pathWithinDir(base, cleaned) {
		return fmt.Errorf("resolved executable %q escapes agent definition directory", target)
	}
	file, err := fs.OpenRegularFileIfExists(base, cleaned)
	if err != nil {
		return err
	}
	if file == nil {
		return fmt.Errorf("resolved executable %q does not exist", target)
	}
	_ = file.Close()
	return nil
}

// ResolveAgentProgram resolves def.Path using the current process PATH.
func ResolveAgentProgram(def AgentDefinition) (*process.AgentProgram, error) {
	return resolveExecutablePathWith(def, def.Path, nil, process.ResolveAgentProgram)
}

// ResolveAgentProgramIn resolves def.Path using pathList instead of os.Getenv("PATH").
func ResolveAgentProgramIn(def AgentDefinition, pathList string) (*process.AgentProgram, error) {
	return resolveExecutablePathWith(def, def.Path, nil, func(name string) *process.AgentProgram {
		return process.ResolveAgentProgramIn(name, pathList)
	})
}

// ResolveReviewProgram resolves the review executable for def using the
// precedence: <NAME>_REVIEW_BIN env > def.Review.Path > def.Path.
func ResolveReviewProgram(def AgentDefinition) (*process.AgentProgram, error) {
	return resolveReviewProgramWith(def, process.ResolveAgentProgram)
}

// ResolveReviewProgramIn resolves the review executable for def using pathList.
func ResolveReviewProgramIn(def AgentDefinition, pathList string) (*process.AgentProgram, error) {
	return resolveReviewProgramWith(def, func(name string) *process.AgentProgram {
		return process.ResolveAgentProgramIn(name, pathList)
	})
}

func resolveReviewProgramWith(def AgentDefinition, resolve func(string) *process.AgentProgram) (*process.AgentProgram, error) {
	if override := getenvReviewBin(def.Name); override != "" {
		return resolve(override), nil
	}
	if def.Review != nil && def.Review.Path != "" {
		return resolveExecutablePathWith(def, def.Review.Path, nil, resolve)
	}
	return resolveExecutablePathWith(def, def.Path, nil, resolve)
}

// ResolveHelperProgram resolves session.allocate.command[0] or
// session.discovery.command[0], supporting "{path}" and "{def_dir}/...".
func ResolveHelperProgram(def AgentDefinition, rawCmd0 string, agentBin *process.AgentProgram) (*process.AgentProgram, error) {
	return resolveExecutablePathWith(def, rawCmd0, agentBin, process.ResolveAgentProgram)
}

// AgentEnvValues holds placeholder values for AgentDefinition.Env expansion.
type AgentEnvValues struct {
	Model           string
	Effort          string
	Session         string
	SessionSettings string
	CWD             string
	TaskID          string
	DefDir          string
	Path            string
}

func isReservedLaunchEnvKey(key string) bool {
	return strings.EqualFold(key, "KANDER_EXECUTION_ID") ||
		strings.EqualFold(key, "KANDER_COORDINATOR_EXECUTION_ID")
}

func validateAgentEnv(filePath, defDir string, env map[string]string) error {
	for k, v := range env {
		if !envVarNamePattern.MatchString(k) || isReservedLaunchEnvKey(k) ||
			strings.IndexFunc(v, unicode.IsControl) >= 0 ||
			(defDir == "" && strings.Contains(v, defDirPlaceholder)) ||
			hasUnknownPlaceholder(v, agentEnvPlaceholders...) {
			return embedAgentError(filePath, "env."+k)
		}
	}
	return nil
}

// ExpandAgentEnv expands placeholders in def.Env in a single non-recursive
// pass. Any entry referencing a placeholder whose value is empty (other than
// "{session=}") is omitted from the result.
func ExpandAgentEnv(template map[string]string, values AgentEnvValues) map[string]string {
	if len(template) == 0 {
		return nil
	}
	pairs := []templatePair{
		{key: "{session=}", value: values.Session, keepEmpty: true},
		{key: "{session_settings}", value: values.SessionSettings},
		{key: "{model}", value: values.Model},
		{key: "{effort}", value: values.Effort},
		{key: "{session}", value: values.Session},
		{key: "{cwd}", value: values.CWD},
		{key: "{task_id}", value: values.TaskID},
		{key: "{def_dir}", value: values.DefDir},
		{key: "{path}", value: values.Path},
	}
	replPairs := make([]string, 0, len(pairs)*2)
	for _, p := range pairs {
		replPairs = append(replPairs, p.key, p.value)
	}
	replacer := strings.NewReplacer(replPairs...)
	out := make(map[string]string, len(template))
	for k, raw := range template {
		omit := false
		for _, p := range pairs {
			if !p.keepEmpty && p.value == "" && strings.Contains(raw, p.key) {
				omit = true
				break
			}
		}
		if !omit {
			out[k] = replacer.Replace(raw)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ExpandHelperArgs expands placeholders in session.allocate or
// session.discovery command arguments (command[1:]) in a single non-recursive
// pass. An element referencing an empty placeholder is omitted along with its
// immediately preceding literal flag.
func ExpandHelperArgs(template []string, values map[string]string) []string {
	pairs := make([]templatePair, 0, len(values))
	for k, v := range values {
		pairs = append(pairs, templatePair{key: "{" + k + "}", value: v})
	}
	return expandArgvTemplate(template, pairs)
}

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
	slices.Sort(names)
	return file, names, nil
}
