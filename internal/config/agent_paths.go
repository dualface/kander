package config

import (
	"fmt"
	"path/filepath"
	"regexp"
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

var envVarNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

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
	r, err := filepath.Rel(base, cleaned)
	if err != nil || r == "." || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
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
			prog := resolve(expanded)
			if prog == nil {
				return nil, nil
			}
			if prog.Path != expanded {
				if err := verifyDefDirRegularFile(base, prog.Path); err != nil {
					return nil, err
				}
			}
			return prog, nil
		}
		// On Windows, a definition may omit .exe/.cmd/.bat; resolve and still
		// verify the resolved file stays inside defDir and is a regular file.
		prog := resolve(expanded)
		if prog == nil {
			return nil, nil
		}
		if err := verifyDefDirRegularFile(base, prog.Path); err != nil {
			return nil, err
		}
		return prog, nil
	}
	return resolve(raw), nil
}

func verifyDefDirRegularFile(base, target string) error {
	cleaned := filepath.Clean(target)
	rel, err := filepath.Rel(base, cleaned)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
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
		if !envVarNamePattern.MatchString(k) || isReservedLaunchEnvKey(k) {
			return embedAgentError(filePath, "env."+k)
		}
		if strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return embedAgentError(filePath, "env."+k)
		}
		if defDir == "" && strings.Contains(v, defDirPlaceholder) {
			return embedAgentError(filePath, "env."+k)
		}
		if invalidEnvPlaceholder(v) {
			return embedAgentError(filePath, "env."+k)
		}
	}
	return nil
}

func invalidEnvPlaceholder(val string) bool {
	rest := strings.NewReplacer(
		"{session=}", "",
		"{session_settings}", "",
		"{model}", "",
		"{effort}", "",
		"{session}", "",
		"{cwd}", "",
		"{task_id}", "",
		"{def_dir}", "",
		"{path}", "",
	).Replace(val)
	return strings.ContainsAny(rest, "{}")
}

// ExpandAgentEnv expands placeholders in def.Env in a single non-recursive
// pass. Any entry referencing a placeholder whose value is empty (other than
// "{session=}") is omitted from the result.
func ExpandAgentEnv(template map[string]string, values AgentEnvValues) map[string]string {
	if len(template) == 0 {
		return nil
	}
	checks := []struct {
		key   string
		value string
	}{
		{"{model}", values.Model},
		{"{effort}", values.Effort},
		{"{session}", values.Session},
		{"{session_settings}", values.SessionSettings},
		{"{cwd}", values.CWD},
		{"{task_id}", values.TaskID},
		{"{def_dir}", values.DefDir},
		{"{path}", values.Path},
	}
	replacer := strings.NewReplacer(
		"{session=}", values.Session,
		"{session_settings}", values.SessionSettings,
		"{model}", values.Model,
		"{effort}", values.Effort,
		"{session}", values.Session,
		"{cwd}", values.CWD,
		"{task_id}", values.TaskID,
		"{def_dir}", values.DefDir,
		"{path}", values.Path,
	)
	out := make(map[string]string, len(template))
	for k, raw := range template {
		omit := false
		for _, c := range checks {
			if c.value == "" && strings.Contains(raw, c.key) {
				omit = true
				break
			}
		}
		if omit {
			continue
		}
		out[k] = replacer.Replace(raw)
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
	if len(template) == 0 {
		return nil
	}
	pairs := make([]string, 0, len(values)*2)
	for k, v := range values {
		pairs = append(pairs, "{"+k+"}", v)
	}
	replacer := strings.NewReplacer(pairs...)
	var out []string
	for i, arg := range template {
		omit := false
		for k, v := range values {
			if v == "" && strings.Contains(arg, "{"+k+"}") {
				omit = true
				break
			}
		}
		if omit {
			if i > 0 && strings.HasPrefix(template[i-1], "-") && !strings.ContainsAny(template[i-1], "{}=") && len(out) > 0 && out[len(out)-1] == template[i-1] {
				out = out[:len(out)-1]
			}
			continue
		}
		out = append(out, replacer.Replace(arg))
	}
	return out
}
