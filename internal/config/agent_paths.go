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

func ResolveAgentProgram(def AgentDefinition) (*process.AgentProgram, error) {
	return resolveExecutablePathWith(def, def.Path, nil, process.ResolveAgentProgram)
}

func ResolveAgentProgramIn(def AgentDefinition, pathList string) (*process.AgentProgram, error) {
	return resolveExecutablePathWith(def, def.Path, nil, func(name string) *process.AgentProgram {
		return process.ResolveAgentProgramIn(name, pathList)
	})
}

func ResolveReviewProgram(def AgentDefinition) (*process.AgentProgram, error) {
	return resolveReviewProgramWith(def, process.ResolveAgentProgram)
}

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

func ResolveHelperProgram(def AgentDefinition, rawCmd0 string, agentBin *process.AgentProgram) (*process.AgentProgram, error) {
	return resolveExecutablePathWith(def, rawCmd0, agentBin, process.ResolveAgentProgram)
}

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

func ExpandHelperArgs(template []string, values map[string]string) []string {
	pairs := make([]templatePair, 0, len(values))
	for k, v := range values {
		pairs = append(pairs, templatePair{key: "{" + k + "}", value: v})
	}
	return expandArgvTemplate(template, pairs)
}

type AgentConfigEnv struct {
	Name string `json:"name"`

	Join string `json:"join,omitempty"`

	AbsoluteOnly bool `json:"absolute_only,omitzero"`
}

type AgentConfigHome struct {
	Default string           `json:"default,omitempty"`
	Env     []AgentConfigEnv `json:"env,omitempty"`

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

func validConfigDirValue(value string) bool {
	if !validAgentText(value) {
		return false
	}
	return value == "~" || strings.HasPrefix(value, "~/") || filepath.IsAbs(value)
}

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

func ScopeConfigFile(paths InstallPaths) string {
	if override := os.Getenv(EnvConfig); override != "" {
		return expandUser(override)
	}
	return paths.ConfigPath
}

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

func dropOverlayScopeOnlyTreeFields(overlay *jsonTree) {
	overlay.deleteKey("rules_auto_update")
	for _, field := range ScopeOnlyAgentFields {
		dropOverlayAgentTreeField(overlay, field)
	}
}

var ScopeOnlyAgentFields = []string{"config_dir", executorCodeModeKey}

var retiredTopLevelKeys = []string{"install_rules", "rules"}

func DropRetiredKeys(doc map[string]any) {
	if doc == nil {
		return
	}
	for _, key := range retiredTopLevelKeys {
		delete(doc, key)
	}
	dropOverlayAgentField(doc, "install_rules")
}

func dropRetiredTreeKeys(tree *jsonTree) {
	if tree == nil || tree.kind != '{' {
		return
	}
	for _, key := range retiredTopLevelKeys {
		tree.deleteKey(key)
	}
	dropOverlayAgentTreeField(tree, "install_rules")
}

func hasRetiredTreeKeys(tree *jsonTree) bool {
	if tree == nil || tree.kind != '{' {
		return false
	}
	for _, key := range retiredTopLevelKeys {
		if tree.has(key) {
			return true
		}
	}
	agents, ok := tree.get("agents")
	if !ok || agents.kind != '{' {
		return false
	}
	for _, name := range agents.keys {
		if agents.attrs[name].has("install_rules") {
			return true
		}
	}
	return false
}

func dropOverlayAgentTreeField(tree *jsonTree, field string) {
	agents, ok := tree.get("agents")
	if !ok || agents.kind != '{' {
		return
	}
	for _, name := range slices.Clone(agents.keys) {
		fields := agents.attrs[name]
		if fields == nil || fields.kind != '{' {
			continue
		}
		if fields.deleteKey(field) && len(fields.keys) == 0 {
			agents.deleteKey(name)
		}
	}
	if len(agents.keys) == 0 {
		tree.deleteKey("agents")
	}
}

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

func OverlayAgentFieldOwners(field string) (string, []string, error) {
	file, tree, err := readOverlayTree("")
	if err != nil || tree == nil {
		return "", nil, err
	}
	agents, ok := tree.get("agents")
	if !ok || agents.kind != '{' {
		return file, nil, nil
	}
	var names []string
	for _, name := range agents.keys {
		if agents.attrs[name].has(field) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return file, names, nil
}
