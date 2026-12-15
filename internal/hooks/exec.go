package hooks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

// ExecDriverOptions configures the direct OS exec delivery driver.
type ExecDriverOptions struct {
	// BaseEnv supplies the host base environment (for example process.Environ
	// on worker). Defaults to process.Environ when nil.
	BaseEnv func() []string
	// Now provides clock readings for duration measurement. Defaults to time.Now.
	Now func() time.Time
}

// ExecDriver runs hook commands via direct OS exec (never a shell), scrubbing
// execution/worker control variables, injecting KANDER_EVENT_* provenance, and
// terminating the full process group/job tree on timeout.
type ExecDriver struct {
	baseEnv func() []string
	now     func() time.Time
}

// NewExecDriver constructs an ExecDriver from opts.
func NewExecDriver(opts ExecDriverOptions) *ExecDriver {
	baseEnv := opts.BaseEnv
	if baseEnv == nil {
		baseEnv = process.Environ
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &ExecDriver{
		baseEnv: baseEnv,
		now:     now,
	}
}

// ExecPreview describes a sanitized dry-run exec invocation for kander hook test.
type ExecPreview struct {
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	CWD         string            `json:"cwd"`
	Stdin       string            `json:"stdin"`
	CustomEnv   map[string]string `json:"custom_env,omitempty"`
	InjectedEnv map[string]string `json:"injected_env"`
}

// PreviewExec constructs a sanitized dry-run representation of the exec
// invocation without expanding ${ENV_VAR} values or launching a process.
func (d *ExecDriver) PreviewExec(def Definition, input DeliveryInput) (ExecPreview, error) {
	if def.Exec == nil {
		return ExecPreview{}, errors.New("exec configuration is missing")
	}
	cwd, err := resolveExecCWD(def, input.ProjectRoot, false)
	if err != nil {
		return ExecPreview{}, err
	}
	cmd0 := def.Exec.Command[0]
	if strings.Contains(cmd0, defDirPlaceholder) {
		expanded, err := ExpandHookDefDirPath(def.DefinitionDir, cmd0)
		if err != nil {
			return ExecPreview{}, err
		}
		cmd0 = expanded
	}
	customEnv := make(map[string]string, len(def.Exec.Env))
	for k, v := range def.Exec.Env {
		customEnv[k] = SanitizeEnvTemplate(v)
	}
	return ExecPreview{
		Command:     cmd0,
		Args:        ExpandExecArgs(def.Exec.Command[1:], def, input),
		CWD:         cwd,
		Stdin:       def.Exec.EffectiveStdin(),
		CustomEnv:   customEnv,
		InjectedEnv: buildInjectedExecEnv(def, input),
	}, nil
}

// Deliver runs one exec hook attempt and classifies its outcome.
func (d *ExecDriver) Deliver(ctx context.Context, def Definition, input DeliveryInput) DeliveryResult {
	start := d.now()
	if def.Exec == nil {
		return DeliveryResult{
			Retryable: false,
			Duration:  d.now().Sub(start),
			Error:     "exec configuration is missing",
		}
	}

	scrubbedSlice := process.DaemonEnvironmentOf(d.baseEnv())
	baseMap := envSliceToMap(scrubbedSlice)
	pathList := lookupEnvMap(baseMap, "PATH")

	prog, err := ResolveExecProgram(def.DefinitionDir, def.Exec.Command[0], pathList)
	if err != nil {
		return DeliveryResult{
			Retryable: false,
			Duration:  d.now().Sub(start),
			Error:     err.Error(),
		}
	}
	if prog == nil {
		return DeliveryResult{
			Retryable: false,
			Duration:  d.now().Sub(start),
			Error:     fmt.Sprintf("executable %q not found", def.Exec.Command[0]),
		}
	}

	cwd, err := resolveExecCWD(def, input.ProjectRoot, true)
	if err != nil {
		return DeliveryResult{
			Retryable: false,
			Duration:  d.now().Sub(start),
			Error:     err.Error(),
		}
	}

	var secrets []string
	lookup := func(name string) (string, bool) {
		val, ok := lookupEnvMapWithPresence(baseMap, name)
		if ok && val != "" {
			secrets = append(secrets, val)
		}
		return val, ok
	}

	childEnv := maps.Clone(baseMap)
	for k, rawVal := range def.Exec.Env {
		expanded, err := ExpandEnvTemplate(rawVal, lookup)
		if err != nil {
			return DeliveryResult{
				Retryable: false,
				Duration:  d.now().Sub(start),
				Error:     redactSecrets(fmt.Sprintf("expand exec.env[%q]: %v", k, err), secrets),
			}
		}
		setEnvMap(childEnv, k, expanded)
	}
	// Apply injected Kander provenance/delivery variables last so exec.env
	// or inherited variables can never override them.
	for k, v := range buildInjectedExecEnv(def, input) {
		setEnvMap(childEnv, k, v)
	}

	args := ExpandExecArgs(def.Exec.Command[1:], def, input)
	inv, err := process.NewProcessInvocation(*prog, args, childEnv)
	if err != nil {
		return DeliveryResult{
			Retryable: false,
			Duration:  d.now().Sub(start),
			Error:     fmt.Sprintf("build process invocation: %v", err),
		}
	}

	var stdinData []byte
	if def.Exec.EffectiveStdin() == StdinEventJSON {
		payload, err := canonicalEventPayload(input)
		if err != nil {
			return DeliveryResult{
				Retryable: false,
				Duration:  d.now().Sub(start),
				Error:     fmt.Sprintf("marshal event payload: %v", err),
			}
		}
		stdinData = append(bytes.TrimRight(payload, "\r\n"), '\n')
	}

	timeout := def.Exec.EffectiveTimeout()
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	output := newTailBuffer(MaxErrorBodyBytes)
	runErr, timedOut := runProcessGroup(execCtx, inv, cwd, stdinData, output)
	duration := d.now().Sub(start)

	if runErr == nil && !timedOut {
		return DeliveryResult{
			Succeeded:  true,
			StatusCode: 0,
			Duration:   duration,
		}
	}

	maxAttempts := input.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = def.EffectiveMaxAttempts()
	}
	attempt := max(input.Attempt, 1)
	var retryCodes []int
	if def.Retry != nil {
		retryCodes = def.Retry.RetryOnExitCodes
	}

	tail := strings.TrimSpace(redactSecrets(output.String(), secrets))

	if timedOut {
		return DeliveryResult{
			Succeeded:  false,
			Retryable:  attempt < maxAttempts && len(retryCodes) == 0,
			StatusCode: -1,
			Duration:   duration,
			Error:      formatTailError(fmt.Sprintf("exec hook timed out after %s", timeout), tail, MaxErrorBodyBytes),
		}
	}

	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		code := exitErr.ExitCode()
		retryable := attempt < maxAttempts && (len(retryCodes) == 0 || slices.Contains(retryCodes, code))
		return DeliveryResult{
			Succeeded:  false,
			Retryable:  retryable,
			StatusCode: code,
			Duration:   duration,
			Error:      formatTailError(fmt.Sprintf("exit status %d", code), tail, MaxErrorBodyBytes),
		}
	}

	return DeliveryResult{
		Succeeded:  false,
		Retryable:  false,
		StatusCode: -1,
		Duration:   duration,
		Error:      formatTailError(redactSecrets(runErr.Error(), secrets), tail, MaxErrorBodyBytes),
	}
}

// ResolveExecProgram resolves exec.command[0] against defDir (for "{def_dir}/...")
// or pathList, refusing symlinks/reparse points and directory escapes for
// "{def_dir}/..." paths.
func ResolveExecProgram(defDir, cmd0, pathList string) (*process.AgentProgram, error) {
	if strings.Contains(cmd0, defDirPlaceholder) {
		expanded, err := ExpandHookDefDirPath(defDir, cmd0)
		if err != nil {
			return nil, err
		}
		base := filepath.Clean(defDir)
		file, err := fs.OpenRegularFileIfExists(base, expanded)
		if err != nil {
			return nil, fmt.Errorf("exec.command[0] %q: %w", cmd0, err)
		}
		if file != nil {
			_ = file.Close()
			prog := process.ResolveAgentProgramIn(expanded, pathList)
			if prog == nil {
				return nil, nil
			}
			if prog.Path != expanded {
				if err := verifyHookDefDirRegularFile(base, prog.Path); err != nil {
					return nil, err
				}
			}
			return prog, nil
		}
		// On Windows, a hook definition may omit .exe/.cmd/.bat; resolve and
		// still verify the resolved file stays inside defDir and is regular.
		prog := process.ResolveAgentProgramIn(expanded, pathList)
		if prog == nil {
			return nil, nil
		}
		if err := verifyHookDefDirRegularFile(base, prog.Path); err != nil {
			return nil, err
		}
		return prog, nil
	}
	return process.ResolveAgentProgramIn(cmd0, pathList), nil
}

func verifyHookDefDirRegularFile(base, target string) error {
	cleaned := filepath.Clean(target)
	rel, err := filepath.Rel(base, cleaned)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("resolved executable %q escapes hook definition directory", target)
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

// ExpandExecArgs expands the 14 literal placeholders in command[1:] in a single
// non-recursive pass. Empty placeholder values expand to "" without dropping or
// shifting neighboring argv elements.
func ExpandExecArgs(template []string, def Definition, input DeliveryInput) []string {
	if len(template) == 0 {
		return nil
	}
	ev := input.Event
	eventID := ev.EventID
	if eventID == "" {
		eventID = fmt.Sprintf("seq:%d", ev.Seq)
	}
	replacer := strings.NewReplacer(
		"{event_id}", eventID,
		"{event_type}", ev.Type,
		"{event_kind}", ev.Kind,
		"{project}", ev.ProjectName,
		"{project_id}", ev.ProjectID,
		"{task_id}", ev.TaskID,
		"{group_id}", ev.GroupID,
		"{state}", ev.State,
		"{prev_state}", ev.PrevState,
		"{actor}", ev.Actor,
		"{source}", ev.Source,
		"{hop}", strconv.Itoa(ev.Hop),
		"{def_dir}", def.DefinitionDir,
		"{project_root}", input.ProjectRoot,
	)
	out := make([]string, len(template))
	for i, arg := range template {
		out[i] = replacer.Replace(arg)
	}
	return out
}

func resolveExecCWD(def Definition, projectRoot string, verifyExists bool) (string, error) {
	raw := def.Exec.EffectiveCWD()
	var resolved, root string
	switch raw {
	case "", CWDDefDir:
		resolved = filepath.Clean(def.DefinitionDir)
		root = resolved
	case CWDProject:
		if strings.TrimSpace(projectRoot) == "" {
			return "", errors.New("exec.cwd \"project\" requires a registered project root")
		}
		resolved = filepath.Clean(projectRoot)
		root = resolved
	default:
		if strings.Contains(raw, defDirPlaceholder) {
			expanded, err := ExpandHookDefDirPath(def.DefinitionDir, raw)
			if err != nil {
				return "", fmt.Errorf("exec.cwd: %w", err)
			}
			resolved = expanded
			root = filepath.Clean(def.DefinitionDir)
		} else {
			resolved = filepath.Clean(raw)
			root = resolved
		}
	}
	if verifyExists {
		exists, err := fs.DirectoryExists(root, resolved)
		if err != nil {
			return "", fmt.Errorf("exec.cwd %q: %w", resolved, err)
		}
		if !exists {
			return "", fmt.Errorf("exec.cwd %q does not exist", resolved)
		}
	}
	return resolved, nil
}

func buildInjectedExecEnv(def Definition, input DeliveryInput) map[string]string {
	ev := input.Event
	eventID := ev.EventID
	if eventID == "" {
		eventID = fmt.Sprintf("seq:%d", ev.Seq)
	}
	attempt := max(input.Attempt, 1)
	var eventAt string
	if !ev.At.IsZero() {
		eventAt = ev.At.UTC().Format(time.RFC3339Nano)
	}
	return map[string]string{
		"KANDER_EVENT_ID":         eventID,
		"KANDER_EVENT_SEQ":        strconv.FormatUint(ev.Seq, 10),
		"KANDER_EVENT_TYPE":       ev.Type,
		"KANDER_EVENT_KIND":       ev.Kind,
		"KANDER_EVENT_AT":         eventAt,
		"KANDER_EVENT_PROJECT_ID": ev.ProjectID,
		"KANDER_EVENT_PROJECT":    ev.ProjectName,
		"KANDER_EVENT_TASK_ID":    ev.TaskID,
		"KANDER_EVENT_GROUP_ID":   ev.GroupID,
		"KANDER_EVENT_STATE":      ev.State,
		"KANDER_EVENT_PREV_STATE": ev.PrevState,
		"KANDER_EVENT_ACTOR":      ev.Actor,
		"KANDER_EVENT_SOURCE":     "hook:" + def.Name,
		"KANDER_EVENT_HOP":        strconv.Itoa(ev.Hop + 1),
		"KANDER_HOOK_NAME":        def.Name,
		"KANDER_DELIVERY_ID":      strconv.FormatInt(input.DeliveryID, 10),
		"KANDER_DELIVERY_ATTEMPT": strconv.Itoa(attempt),
		"KANDER_SERVER_URL":       input.ServerURL,
		"KANDER_PROJECT_ROOT":     input.ProjectRoot,
	}
}

func envSliceToMap(entries []string) map[string]string {
	out := make(map[string]string, len(entries))
	for _, entry := range entries {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		setEnvMap(out, k, v)
	}
	return out
}

func setEnvMap(env map[string]string, key, value string) {
	if runtime.GOOS == "windows" {
		for existing := range env {
			if strings.EqualFold(existing, key) && existing != key {
				delete(env, existing)
			}
		}
	}
	env[key] = value
}

func lookupEnvMap(env map[string]string, key string) string {
	val, _ := lookupEnvMapWithPresence(env, key)
	return val
}

func lookupEnvMapWithPresence(env map[string]string, key string) (string, bool) {
	if val, ok := env[key]; ok {
		return val, true
	}
	if runtime.GOOS == "windows" {
		for k, v := range env {
			if strings.EqualFold(k, key) {
				return v, true
			}
		}
	}
	return "", false
}

func flattenExecEnv(env map[string]string) []string {
	keys := slices.Sorted(maps.Keys(env))
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+env[k])
	}
	return out
}

// formatTailError combines prefix and the trailing bytes of tail within limit
// UTF-8 bytes, keeping the end of the process output intact.
func formatTailError(prefix, tail string, limit int) string {
	if tail == "" {
		return truncateErrorText(prefix, limit)
	}
	sep := prefix + ": "
	budget := limit - len(sep)
	if budget <= 0 {
		return truncateErrorText(prefix, limit)
	}
	if len(tail) > budget {
		raw := tail[len(tail)-budget:]
		for len(raw) > 0 && !utf8.RuneStart(raw[0]) {
			raw = raw[1:]
		}
		tail = raw
	}
	return sep + tail
}
