// Package hooks implements Kander's declarative Schema v1 event hooks,
// persistent dispatch.sqlite delivery ledger, concurrent dispatcher engine,
// and Webhook / Exec CLI drivers shared by kander server and kander worker.
package hooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
)

// Schema and runtime bounds for declarative hook definitions.
const (
	SchemaVersion = 1

	ModeWebhook = "webhook"
	ModeExec    = "exec"

	StdinEventJSON = "event_json"
	StdinNone      = "none"

	CWDDefDir  = "def_dir"
	CWDProject = "project"

	SigningAlgorithmHMACSHA256 = "hmac-sha256"

	DefaultConcurrency = 1
	MaxConcurrency     = 8

	DefaultMaxHop = 4

	DefaultWebhookTimeout = 10 * time.Second
	MinWebhookTimeout     = 1 * time.Second
	MaxWebhookTimeout     = 60 * time.Second

	DefaultExecTimeout = 30 * time.Second
	MinExecTimeout     = 1 * time.Second
	MaxExecTimeout     = 10 * time.Minute

	DefaultWebhookMaxAttempts = 5
	DefaultExecMaxAttempts    = 1
	MaxRetryAttempts          = 20

	DefaultInitialBackoff = 2 * time.Second
	DefaultMaxBackoff     = 5 * time.Minute
	MinBackoff            = 100 * time.Millisecond
	MaxAllowedBackoff     = 1 * time.Hour

	MaxMatchEvents   = api.MaxEventTypeFilters
	MaxMatchProjects = api.MaxEventProjectFilters
	MaxMatchItems    = 64

	MaxErrorBodyBytes = 8 * 1024

	maxHookFileBytes = 1 << 20
)

// HostRole identifies which host runtime loads and executes a hook definition.
type HostRole string

const (
	HostRoleServer HostRole = "server"
	HostRoleWorker HostRole = "worker"
)

// LoadOptions configures host-role validation when loading hook definitions.
type LoadOptions struct {
	Role HostRole
	// AllowExecHooks gates mode="exec" on HostRoleServer. Its zero value false
	// fails safe for embedded server hosts; HostRoleWorker always permits exec.
	AllowExecHooks bool
}

// Definition is a declarative Schema v1 hook definition loaded from
// <hooks-dir>/<name>.json.
type Definition struct {
	SchemaVersion int            `json:"schema_version"`
	Name          string         `json:"name"`
	DisplayName   string         `json:"display_name,omitempty"`
	Enabled       *bool          `json:"enabled,omitempty"`
	Mode          string         `json:"mode"`
	Match         MatchRule      `json:"match"`
	Concurrency   int            `json:"concurrency,omitzero"`
	IgnoreSelf    *bool          `json:"ignore_self,omitempty"`
	MaxHop        int            `json:"max_hop,omitzero"`
	Webhook       *WebhookConfig `json:"webhook,omitempty"`
	Exec          *ExecConfig    `json:"exec,omitempty"`
	Retry         *RetryConfig   `json:"retry,omitempty"`

	// Runtime metadata populated by the loader, never read from JSON.
	DefinitionDir string `json:"-"`
	Path          string `json:"-"`
}

// MatchRule selects which events trigger a hook and applies source exclusions.
type MatchRule struct {
	Events         []string `json:"events"`
	Projects       []string `json:"projects,omitempty"`
	Servers        []string `json:"servers,omitempty"`
	States         []string `json:"states,omitempty"`
	PrevStates     []string `json:"prev_states,omitempty"`
	ExcludeSources []string `json:"exclude_sources,omitempty"`
}

// WebhookConfig configures an HTTP webhook delivery target.
type WebhookConfig struct {
	URL     string            `json:"url"`
	Method  string            `json:"method,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Timeout string            `json:"timeout,omitempty"`
	Signing *WebhookSigning   `json:"signing,omitempty"`
}

// WebhookSigning configures timestamp-bound HMAC-SHA256 webhook signing.
type WebhookSigning struct {
	Algorithm  string `json:"algorithm,omitempty"`
	SecretEnv  string `json:"secret_env,omitempty"`
	SecretFile string `json:"secret_file,omitempty"`
}

// ExecConfig configures a direct OS exec delivery target (no shell).
type ExecConfig struct {
	Command []string          `json:"command"`
	CWD     string            `json:"cwd,omitempty"`
	Stdin   string            `json:"stdin,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Timeout string            `json:"timeout,omitempty"`
}

// RetryConfig controls attempt limits, exponential backoff, and exec exit-code
// retry eligibility.
type RetryConfig struct {
	MaxAttempts      int    `json:"max_attempts,omitzero"`
	InitialBackoff   string `json:"initial_backoff,omitempty"`
	MaxBackoff       string `json:"max_backoff,omitempty"`
	RetryOnExitCodes []int  `json:"retry_on_exit_codes,omitempty"`
}

var (
	hookNameRe   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	envVarNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	headerNameRe = regexp.MustCompile(`^[!#$%&'*+\-.^_` + "`" + `|~0-9A-Za-z]+$`)
)

// ValidHookName reports whether name matches the Schema v1 hook identifier rule.
func ValidHookName(name string) bool {
	return hookNameRe.MatchString(name)
}

// IsEnabled returns whether the hook is enabled (default true when omitted).
func (d Definition) IsEnabled() bool {
	if d.Enabled == nil {
		return true
	}
	return *d.Enabled
}

// IsIgnoreSelf returns whether self-originated events (source == "hook:<name>")
// are skipped (default true when omitted).
func (d Definition) IsIgnoreSelf() bool {
	if d.IgnoreSelf == nil {
		return true
	}
	return *d.IgnoreSelf
}

// EffectiveDisplayName returns DisplayName when set, or Name otherwise.
func (d Definition) EffectiveDisplayName() string {
	if d.DisplayName != "" {
		return d.DisplayName
	}
	return d.Name
}

// EffectiveConcurrency returns the per-hook concurrency limit (default 1).
func (d Definition) EffectiveConcurrency() int {
	if d.Concurrency <= 0 {
		return DefaultConcurrency
	}
	return d.Concurrency
}

// EffectiveMaxHop returns the maximum accepted event hop cutoff (default 4).
func (d Definition) EffectiveMaxHop() int {
	if d.MaxHop <= 0 {
		return DefaultMaxHop
	}
	return d.MaxHop
}

// EffectiveMaxAttempts returns the maximum delivery attempts for d.
func (d Definition) EffectiveMaxAttempts() int {
	if d.Retry != nil && d.Retry.MaxAttempts > 0 {
		return d.Retry.MaxAttempts
	}
	if d.Mode == ModeExec {
		return DefaultExecMaxAttempts
	}
	return DefaultWebhookMaxAttempts
}

// EffectiveInitialBackoff returns the initial retry backoff duration.
func (d Definition) EffectiveInitialBackoff() time.Duration {
	if d.Retry != nil && d.Retry.InitialBackoff != "" {
		if dur, err := time.ParseDuration(d.Retry.InitialBackoff); err == nil && dur > 0 {
			return dur
		}
	}
	return DefaultInitialBackoff
}

// EffectiveMaxBackoff returns the maximum retry backoff cap.
func (d Definition) EffectiveMaxBackoff() time.Duration {
	if d.Retry != nil && d.Retry.MaxBackoff != "" {
		if dur, err := time.ParseDuration(d.Retry.MaxBackoff); err == nil && dur > 0 {
			return dur
		}
	}
	return max(DefaultMaxBackoff, d.EffectiveInitialBackoff())
}

// EffectiveMethod returns the HTTP method for a webhook hook (default POST).
func (w *WebhookConfig) EffectiveMethod() string {
	if w == nil || w.Method == "" {
		return http.MethodPost
	}
	return w.Method
}

// EffectiveTimeout returns the HTTP request timeout for a webhook hook.
func (w *WebhookConfig) EffectiveTimeout() time.Duration {
	if w != nil && w.Timeout != "" {
		if dur, err := time.ParseDuration(w.Timeout); err == nil && dur > 0 {
			return dur
		}
	}
	return DefaultWebhookTimeout
}

// EffectiveAlgorithm returns the webhook signing algorithm (default hmac-sha256).
func (s *WebhookSigning) EffectiveAlgorithm() string {
	if s == nil || s.Algorithm == "" {
		return SigningAlgorithmHMACSHA256
	}
	return s.Algorithm
}

// EffectiveCWD returns the working directory mode or path (default def_dir).
func (e *ExecConfig) EffectiveCWD() string {
	if e == nil || e.CWD == "" {
		return CWDDefDir
	}
	return e.CWD
}

// EffectiveStdin returns the stdin mode (default event_json).
func (e *ExecConfig) EffectiveStdin() string {
	if e == nil || e.Stdin == "" {
		return StdinEventJSON
	}
	return e.Stdin
}

// EffectiveTimeout returns the process timeout for an exec hook.
func (e *ExecConfig) EffectiveTimeout() time.Duration {
	if e != nil && e.Timeout != "" {
		if dur, err := time.ParseDuration(e.Timeout); err == nil && dur > 0 {
			return dur
		}
	}
	return DefaultExecTimeout
}

// Clone returns a detached deep copy of d.
func (d Definition) Clone() Definition {
	out := d
	if d.Enabled != nil {
		v := *d.Enabled
		out.Enabled = &v
	}
	if d.IgnoreSelf != nil {
		v := *d.IgnoreSelf
		out.IgnoreSelf = &v
	}
	out.Match = MatchRule{
		Events:         slices.Clone(d.Match.Events),
		Projects:       slices.Clone(d.Match.Projects),
		Servers:        slices.Clone(d.Match.Servers),
		States:         slices.Clone(d.Match.States),
		PrevStates:     slices.Clone(d.Match.PrevStates),
		ExcludeSources: slices.Clone(d.Match.ExcludeSources),
	}
	if d.Webhook != nil {
		w := *d.Webhook
		w.Headers = maps.Clone(d.Webhook.Headers)
		if d.Webhook.Signing != nil {
			s := *d.Webhook.Signing
			w.Signing = &s
		}
		out.Webhook = &w
	}
	if d.Exec != nil {
		e := *d.Exec
		e.Command = slices.Clone(d.Exec.Command)
		e.Env = maps.Clone(d.Exec.Env)
		out.Exec = &e
	}
	if d.Retry != nil {
		r := *d.Retry
		r.RetryOnExitCodes = slices.Clone(d.Retry.RetryOnExitCodes)
		out.Retry = &r
	}
	return out
}

// ParseDefinition decodes and validates a single Schema v1 hook JSON document.
func ParseDefinition(filePath, expectedName, defDir string, data []byte, opts LoadOptions) (Definition, error) {
	if len(data) > maxHookFileBytes {
		return Definition{}, fmt.Errorf("%s: hook definition exceeds %d bytes", filePath, maxHookFileBytes)
	}
	var def Definition
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&def); err != nil {
		return Definition{}, fmt.Errorf("%s: invalid JSON: %w", filePath, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return Definition{}, fmt.Errorf("%s: unexpected trailing JSON content", filePath)
	}
	def.DefinitionDir = filepath.Clean(defDir)
	def.Path = filePath
	if err := ValidateDefinition(def, expectedName, opts); err != nil {
		return Definition{}, fmt.Errorf("%s: %w", filePath, err)
	}
	return def, nil
}

// ValidateDefinition validates all Schema v1 invariants and host-role policies
// on def. When expectedName is non-empty, def.Name must equal expectedName.
func ValidateDefinition(def Definition, expectedName string, opts LoadOptions) error {
	if opts.Role != HostRoleServer && opts.Role != HostRoleWorker {
		return fmt.Errorf("invalid host role %q", opts.Role)
	}
	if def.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported schema_version %d (supported: %d)", def.SchemaVersion, SchemaVersion)
	}
	if !ValidHookName(def.Name) {
		return fmt.Errorf("name %q must match ^[a-z][a-z0-9_-]{0,63}$", def.Name)
	}
	if expectedName != "" && def.Name != expectedName {
		return fmt.Errorf("name %q does not match file name %q", def.Name, expectedName+".json")
	}
	if def.DisplayName != "" {
		if !utf8.ValidString(def.DisplayName) || strings.TrimSpace(def.DisplayName) == "" ||
			strings.IndexFunc(def.DisplayName, unicode.IsControl) >= 0 || len([]rune(def.DisplayName)) > 128 {
			return errors.New("display_name must be a valid single-line UTF-8 string of at most 128 characters")
		}
	}
	if def.Concurrency < 0 || def.Concurrency > MaxConcurrency {
		return fmt.Errorf("concurrency %d must be between 1 and %d", def.Concurrency, MaxConcurrency)
	}
	if def.MaxHop < 0 || def.MaxHop > api.MaxEventHop {
		return fmt.Errorf("max_hop %d must be between 1 and %d", def.MaxHop, api.MaxEventHop)
	}
	if err := validateMatchRule(def.Match, opts.Role); err != nil {
		return err
	}

	switch def.Mode {
	case ModeWebhook:
		if def.Webhook == nil {
			return errors.New("webhook configuration is required when mode is \"webhook\"")
		}
		if def.Exec != nil {
			return errors.New("exec configuration is not allowed when mode is \"webhook\"")
		}
		if err := validateWebhookConfig(def.DefinitionDir, def.Webhook); err != nil {
			return err
		}
	case ModeExec:
		if opts.Role == HostRoleServer && !opts.AllowExecHooks {
			return errors.New("exec hooks are disabled by server policy")
		}
		if def.Exec == nil {
			return errors.New("exec configuration is required when mode is \"exec\"")
		}
		if def.Webhook != nil {
			return errors.New("webhook configuration is not allowed when mode is \"exec\"")
		}
		if err := validateExecConfig(def.DefinitionDir, def.Exec, opts.Role); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported mode %q (expected %q or %q)", def.Mode, ModeWebhook, ModeExec)
	}

	if err := validateRetryConfig(def.Mode, def.Retry); err != nil {
		return err
	}
	return nil
}

func validateMatchRule(m MatchRule, role HostRole) error {
	if len(m.Events) == 0 {
		return errors.New("match.events must contain at least one event filter")
	}
	if len(m.Events) > MaxMatchEvents {
		return fmt.Errorf("match.events has %d entries (max %d)", len(m.Events), MaxMatchEvents)
	}
	for _, ev := range m.Events {
		if !api.ValidEventTypeFilter(ev) {
			return fmt.Errorf("match.events contains invalid event filter %q", ev)
		}
	}
	if len(m.Projects) > MaxMatchProjects {
		return fmt.Errorf("match.projects has %d entries (max %d)", len(m.Projects), MaxMatchProjects)
	}
	for _, proj := range m.Projects {
		if strings.TrimSpace(proj) == "" || strings.TrimSpace(proj) != proj || strings.IndexFunc(proj, unicode.IsControl) >= 0 {
			return fmt.Errorf("match.projects contains invalid entry %q", proj)
		}
	}
	if len(m.Servers) > 0 {
		if role == HostRoleServer {
			return errors.New("match.servers is not allowed for server hooks")
		}
		if len(m.Servers) > MaxMatchItems {
			return fmt.Errorf("match.servers has %d entries (max %d)", len(m.Servers), MaxMatchItems)
		}
		for _, raw := range m.Servers {
			u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return fmt.Errorf("match.servers entry %q must be an http or https server URL", raw)
			}
		}
	}
	if len(m.States) > MaxMatchItems {
		return fmt.Errorf("match.states has %d entries (max %d)", len(m.States), MaxMatchItems)
	}
	for _, st := range m.States {
		if !api.ValidIdentity(st) {
			return fmt.Errorf("match.states contains invalid state %q", st)
		}
	}
	if len(m.PrevStates) > MaxMatchItems {
		return fmt.Errorf("match.prev_states has %d entries (max %d)", len(m.PrevStates), MaxMatchItems)
	}
	for _, st := range m.PrevStates {
		if !api.ValidIdentity(st) {
			return fmt.Errorf("match.prev_states contains invalid state %q", st)
		}
	}
	if len(m.ExcludeSources) > MaxMatchItems {
		return fmt.Errorf("match.exclude_sources has %d entries (max %d)", len(m.ExcludeSources), MaxMatchItems)
	}
	for _, src := range m.ExcludeSources {
		if !api.ValidIdentity(src) {
			return fmt.Errorf("match.exclude_sources contains invalid identity %q", src)
		}
	}
	return nil
}

func validateWebhookConfig(defDir string, w *WebhookConfig) error {
	if strings.TrimSpace(w.URL) == "" || strings.IndexFunc(w.URL, unicode.IsControl) >= 0 {
		return errors.New("webhook.url is required and must not contain control characters")
	}
	if err := validateEnvTemplate(w.URL); err != nil {
		return fmt.Errorf("webhook.url: %w", err)
	}
	if err := validateWebhookURLTemplate(w.URL); err != nil {
		return err
	}
	if w.Method != "" && w.Method != http.MethodPost && w.Method != http.MethodPut {
		return fmt.Errorf("webhook.method %q must be POST or PUT", w.Method)
	}
	if w.Timeout != "" {
		dur, err := time.ParseDuration(w.Timeout)
		if err != nil {
			return fmt.Errorf("webhook.timeout %q: %w", w.Timeout, err)
		}
		if dur < MinWebhookTimeout || dur > MaxWebhookTimeout {
			return fmt.Errorf("webhook.timeout %s must be between %s and %s", dur, MinWebhookTimeout, MaxWebhookTimeout)
		}
	}
	for k, v := range w.Headers {
		if !headerNameRe.MatchString(k) {
			return fmt.Errorf("webhook.headers has invalid header name %q", k)
		}
		if isReservedWebhookHeader(k) {
			return fmt.Errorf("webhook.headers cannot set reserved header %q", k)
		}
		if !utf8.ValidString(v) || strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return fmt.Errorf("webhook.headers[%q] contains invalid characters", k)
		}
		if err := validateEnvTemplate(v); err != nil {
			return fmt.Errorf("webhook.headers[%q]: %w", k, err)
		}
	}
	if w.Signing != nil {
		if w.Signing.Algorithm != "" && w.Signing.Algorithm != SigningAlgorithmHMACSHA256 {
			return fmt.Errorf("webhook.signing.algorithm %q is unsupported (expected %q)", w.Signing.Algorithm, SigningAlgorithmHMACSHA256)
		}
		hasEnv := w.Signing.SecretEnv != ""
		hasFile := w.Signing.SecretFile != ""
		if hasEnv == hasFile {
			return errors.New("webhook.signing must specify exactly one of secret_env or secret_file")
		}
		if hasEnv && !envVarNameRe.MatchString(w.Signing.SecretEnv) {
			return fmt.Errorf("webhook.signing.secret_env %q is not a valid environment variable name", w.Signing.SecretEnv)
		}
		if hasFile {
			if _, err := VerifySecretFile(defDir, w.Signing.SecretFile); err != nil {
				return fmt.Errorf("webhook.signing.%w", err)
			}
		}
	}
	return nil
}

func validateWebhookURLTemplate(raw string) error {
	// Allow a standalone ${VAR} URL template (validated again after expansion
	// at send time), or a concrete http/https URL with embedded ${VAR} segments.
	if isSingleEnvTemplate(raw) {
		return nil
	}
	sample := replaceEnvTemplates(raw, "placeholder")
	u, err := url.Parse(sample)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("webhook.url %q must be an http or https URL", SanitizeEnvTemplate(raw))
	}
	return nil
}

func validateExecConfig(defDir string, e *ExecConfig, role HostRole) error {
	if len(e.Command) == 0 {
		return errors.New("exec.command must contain at least one element")
	}
	cmd0 := e.Command[0]
	if strings.TrimSpace(cmd0) == "" || !utf8.ValidString(cmd0) || strings.IndexFunc(cmd0, unicode.IsControl) >= 0 {
		return errors.New("exec.command[0] must be a non-empty valid path or executable name")
	}
	if isWindowsBatchPath(cmd0) {
		return fmt.Errorf("exec.command[0] %q is a Windows batch script; exec hooks require direct OS executables without a shell", cmd0)
	}
	if strings.Contains(cmd0, defDirPlaceholder) {
		if _, err := ExpandHookDefDirPath(defDir, cmd0); err != nil {
			return fmt.Errorf("exec.command[0]: %w", err)
		}
	} else if strings.ContainsAny(cmd0, "{}") {
		return fmt.Errorf("exec.command[0] %q contains unsupported placeholder", cmd0)
	} else if strings.ContainsAny(cmd0, `/\`) && !filepath.IsAbs(cmd0) {
		return fmt.Errorf("exec.command[0] %q must be a bare executable name, an absolute path, or start with {def_dir}/", cmd0)
	}
	for i, arg := range e.Command[1:] {
		if !utf8.ValidString(arg) || strings.ContainsRune(arg, 0) {
			return fmt.Errorf("exec.command[%d] contains invalid UTF-8 or NUL byte", i+1)
		}
	}

	switch e.CWD {
	case "", CWDDefDir:
	case CWDProject:
		if role == HostRoleServer {
			return errors.New("exec.cwd \"project\" is not allowed for server hooks")
		}
	default:
		if !utf8.ValidString(e.CWD) || strings.IndexFunc(e.CWD, unicode.IsControl) >= 0 {
			return errors.New("exec.cwd contains invalid characters")
		}
		if strings.Contains(e.CWD, defDirPlaceholder) {
			if _, err := ExpandHookDefDirPath(defDir, e.CWD); err != nil {
				return fmt.Errorf("exec.cwd: %w", err)
			}
		} else if strings.ContainsAny(e.CWD, "{}") || !filepath.IsAbs(e.CWD) {
			return fmt.Errorf("exec.cwd %q must be %q, %q, an absolute path, or start with {def_dir}/", e.CWD, CWDDefDir, CWDProject)
		}
	}

	if e.Stdin != "" && e.Stdin != StdinEventJSON && e.Stdin != StdinNone {
		return fmt.Errorf("exec.stdin %q must be %q or %q", e.Stdin, StdinEventJSON, StdinNone)
	}

	if e.Timeout != "" {
		dur, err := time.ParseDuration(e.Timeout)
		if err != nil {
			return fmt.Errorf("exec.timeout %q: %w", e.Timeout, err)
		}
		if dur < MinExecTimeout || dur > MaxExecTimeout {
			return fmt.Errorf("exec.timeout %s must be between %s and %s", dur, MinExecTimeout, MaxExecTimeout)
		}
	}

	for k, v := range e.Env {
		if !envVarNameRe.MatchString(k) {
			return fmt.Errorf("exec.env key %q is not a valid environment variable name", k)
		}
		if isReservedExecEnvKey(k) {
			return fmt.Errorf("exec.env cannot set reserved variable %q", k)
		}
		if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			return fmt.Errorf("exec.env[%q] contains invalid UTF-8 or NUL byte", k)
		}
		if err := validateEnvTemplate(v); err != nil {
			return fmt.Errorf("exec.env[%q]: %w", k, err)
		}
	}
	return nil
}

func validateRetryConfig(mode string, r *RetryConfig) error {
	if r == nil {
		return nil
	}
	if r.MaxAttempts < 0 || r.MaxAttempts > MaxRetryAttempts {
		return fmt.Errorf("retry.max_attempts %d must be between 1 and %d", r.MaxAttempts, MaxRetryAttempts)
	}
	initial := DefaultInitialBackoff
	if r.InitialBackoff != "" {
		dur, err := time.ParseDuration(r.InitialBackoff)
		if err != nil {
			return fmt.Errorf("retry.initial_backoff %q: %w", r.InitialBackoff, err)
		}
		if dur < MinBackoff || dur > MaxAllowedBackoff {
			return fmt.Errorf("retry.initial_backoff %s must be between %s and %s", dur, MinBackoff, MaxAllowedBackoff)
		}
		initial = dur
	}
	if r.MaxBackoff != "" {
		dur, err := time.ParseDuration(r.MaxBackoff)
		if err != nil {
			return fmt.Errorf("retry.max_backoff %q: %w", r.MaxBackoff, err)
		}
		if dur < MinBackoff || dur > MaxAllowedBackoff {
			return fmt.Errorf("retry.max_backoff %s must be between %s and %s", dur, MinBackoff, MaxAllowedBackoff)
		}
		if dur < initial {
			return fmt.Errorf("retry.max_backoff %s must be >= retry.initial_backoff %s", dur, initial)
		}
	}
	if len(r.RetryOnExitCodes) > 0 {
		if mode != ModeExec {
			return errors.New("retry.retry_on_exit_codes is only allowed when mode is \"exec\"")
		}
		for _, code := range r.RetryOnExitCodes {
			if code < 1 || code > 255 {
				return fmt.Errorf("retry.retry_on_exit_codes entry %d must be between 1 and 255", code)
			}
		}
	}
	return nil
}

func isWindowsBatchPath(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	base := trimmed
	if idx := strings.LastIndexAny(base, `/\`); idx >= 0 {
		base = base[idx+1:]
	}
	ext := strings.ToLower(filepath.Ext(base))
	return ext == ".cmd" || ext == ".bat"
}

func isReservedWebhookHeader(name string) bool {
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, "kander-") {
		return true
	}
	switch lower {
	case "content-type", "host", "content-length":
		return true
	}
	return false
}

func isReservedExecEnvKey(name string) bool {
	upper := strings.ToUpper(name)
	if strings.HasPrefix(upper, "KANDER_EVENT_") ||
		strings.HasPrefix(upper, "KANDER_HOOK_") ||
		strings.HasPrefix(upper, "KANDER_DELIVERY_") {
		return true
	}
	switch upper {
	case "KANDER_EXECUTION_ID", "KANDER_COORDINATOR_EXECUTION_ID", "KANDER_START_ORDER", "KANDER_MANAGED":
		return true
	}
	return false
}

func validateEnvTemplate(raw string) error {
	for i := 0; i < len(raw); i++ {
		if raw[i] == '$' && i+1 < len(raw) && raw[i+1] == '{' {
			end := strings.IndexByte(raw[i+2:], '}')
			if end < 0 {
				return errors.New("unclosed ${...} environment variable placeholder")
			}
			name := raw[i+2 : i+2+end]
			if !envVarNameRe.MatchString(name) {
				return fmt.Errorf("invalid environment variable name %q in placeholder", name)
			}
			i = i + 2 + end
		}
	}
	return nil
}

func isSingleEnvTemplate(raw string) bool {
	if !strings.HasPrefix(raw, "${") || !strings.HasSuffix(raw, "}") {
		return false
	}
	name := raw[2 : len(raw)-1]
	return envVarNameRe.MatchString(name)
}

func replaceEnvTemplates(raw, replacement string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '$' && i+1 < len(raw) && raw[i+1] == '{' {
			if end := strings.IndexByte(raw[i+2:], '}'); end >= 0 {
				b.WriteString(replacement)
				i = i + 2 + end
				continue
			}
		}
		b.WriteByte(raw[i])
	}
	return b.String()
}

// SanitizeEnvTemplate replaces every ${VAR} reference with "<redacted>" so
// dry-run output and diagnostic messages never disclose secret values.
func SanitizeEnvTemplate(raw string) string {
	return replaceEnvTemplates(raw, "<redacted>")
}

// ExpandEnvTemplate expands ${VAR} placeholders in a single non-recursive pass.
// Missing environment variables return an error naming only the variable name,
// never any expanded secret value.
func ExpandEnvTemplate(raw string, lookup func(string) (string, bool)) (string, error) {
	if err := validateEnvTemplate(raw); err != nil {
		return "", err
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '$' && i+1 < len(raw) && raw[i+1] == '{' {
			end := strings.IndexByte(raw[i+2:], '}')
			name := raw[i+2 : i+2+end]
			val, ok := lookup(name)
			if !ok {
				return "", fmt.Errorf("environment variable %q is not set", name)
			}
			b.WriteString(val)
			i = i + 2 + end
			continue
		}
		b.WriteByte(raw[i])
	}
	return b.String(), nil
}
