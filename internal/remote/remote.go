package remote

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/statemachine/clientcredential"
	"github.com/dualface/kander/v2/internal/statemachine/integrationaction"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclient"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclientguards"
)

const (
	EnvExecutionID            = process.EnvExecutionID
	EnvCoordinatorExecutionID = process.EnvCoordinatorExecutionID
	EnvClientHome             = config.EnvClientHome
)

var ErrNotConfigured error = bindingError{}

type bindingError struct{}

func (bindingError) Error() string { return notConfiguredMessage() }

var ErrUnsafeOrigin error = unsafeOriginError{}

type unsafeOriginError struct{}

func (unsafeOriginError) Error() string { return config.Text("remote.git_unsafe_origin") }

type unsafeUnboundOriginError struct{}

func (unsafeUnboundOriginError) Error() string {
	return config.Text("remote.git_unsafe_origin_unbound")
}

func (unsafeUnboundOriginError) Is(target error) bool { return target == ErrUnsafeOrigin }

func RequireBinding(cfg *config.Config) error {
	if cfg == nil || cfg.Project.Name == "" {
		return ErrNotConfigured
	}
	return nil
}

type Session struct {
	tail                 *tailAuthority
	afterQuestion        bool
	operationBudget      time.Duration
	ServerURL            string
	Client               *client.Client
	Project              ProjectService
	Info                 api.Project
	Home                 string
	WorkerStarter        func(string) error
	localBindingDeferred bool

	config *config.Config

	integrationClientObserver func(before integrationclient.State, ev integrationclient.Event, expected integrationclient.State, actual integrationclient.State, ok bool)
	integrationActionObserver func(action string, before integrationaction.State, ev integrationaction.Event, expected integrationaction.State, actual integrationaction.State, ok bool)
	integrationGuardObserver  func(ev integrationclientguards.Event, next integrationclientguards.State, ok bool)

	afterAutoMergeRefHook func(executionID string) error
}

func Home() (string, error) { return config.ClientHome() }

func ensureHome(home string) error {
	if err := os.MkdirAll(filepath.Dir(home), 0o700); err != nil {
		return err
	}
	return fs.EnsurePrivateDirectory(filepath.Dir(home), home, true)
}

func ClientID(home string) (string, error) {
	if err := ensureHome(home); err != nil {
		return "", err
	}
	path := filepath.Join(home, "client-id")
	id, ok, err := readClientID(home, false)
	if err != nil || ok {
		return id, err
	}
	host, _ := os.Hostname()
	host = sanitize(host)
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id = "c-" + hex.EncodeToString(b)
	if host != "" {
		id += "-" + host
	}
	if err := fs.WriteTextAtomic(home, path, id+"\n", false); err != nil {

		if data, ok, rerr := fs.ReadRegularFileIfExists(home, path); rerr == nil && ok {
			return strings.TrimSpace(string(data)), nil
		}
		return "", err
	}
	return id, nil
}

func sanitize(value string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(value) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			b.WriteRune(r)
		}
		if b.Len() >= 40 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

func NormalizeGitRemote(raw string) string {
	if raw == "" || strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, "\x00\r\n") || strings.HasPrefix(raw, "-") || strings.Contains(raw, "::") {
		return raw
	}
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return raw
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return raw
	}
	if _, hasPassword := u.User.Password(); hasPassword || u.User.Username() == "" {
		return raw
	}
	authority := rest
	if slash := strings.IndexByte(authority, '/'); slash >= 0 {
		authority = authority[:slash]
	}
	if strings.Count(authority, "@") != 1 {
		return raw
	}
	rawUserinfo, afterAt, found := strings.Cut(rest, "@")
	if !found || rawUserinfo == "" || strings.ContainsAny(rawUserinfo, " \t\\:") {
		return raw
	}
	candidate := scheme + "://" + afterAt
	check, err := url.Parse(candidate)
	if err != nil || check.User != nil || check.Scheme != u.Scheme || check.Host != u.Host || check.Path != u.Path || check.RawPath != u.RawPath || check.RawQuery != "" || check.Fragment != "" {
		return raw
	}
	return candidate
}

func ResolveGitRemote(ctx context.Context, dir string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := gitProcess(ctx, "-C", dir, "remote", "get-url", "--all", "origin").Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", nil
	}
	value := NormalizeGitRemote(strings.TrimSpace(string(out)))
	if !api.SafeGitRemote(value) {
		return "", ErrUnsafeOrigin
	}
	return value, nil
}

func gitProcess(ctx context.Context, args ...string) *exec.Cmd {
	program, err := process.LookPath("git")
	if err != nil {
		program = "git"
	}
	cmd := process.CommandContext(ctx, program, args...)
	cmd.Env = process.NonInteractiveGitEnv(process.Environ())
	return cmd
}

func ProjectDir(dir string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := gitProcess(ctx, "-C", dir, "worktree", "list", "--porcelain").Output()
	if err == nil {
		first, _, _ := strings.Cut(string(out), "\n")
		if main, ok := strings.CutPrefix(first, "worktree "); ok && filepath.IsAbs(main) {
			return main
		}
	}
	return dir
}

type OpenOptions struct {
	QuietPolicy bool

	LocalBinding bool

	ReplaceMissingProject bool

	SkipWorkerStart bool

	StopAfterStartDeadline bool

	OnRemark func(code, text string)
}

func Open(ctx context.Context, cfg *config.Config, dir string) (*Session, error) {
	return OpenWith(ctx, cfg, dir, OpenOptions{})
}

func OpenWith(ctx context.Context, cfg *config.Config, dir string, options OpenOptions) (*Session, error) {
	s, err := openWith(ctx, cfg, dir, options)
	if err != nil {
		return nil, unreachableWithSources(err, cfg, dir)
	}
	return s, nil
}

func openWith(ctx context.Context, cfg *config.Config, dir string, options OpenOptions) (*Session, error) {
	if cfg == nil || cfg.Project.Name == "" {
		return nil, ErrNotConfigured
	}
	var operationBudget time.Duration
	if deadline, ok := ctx.Deadline(); ok {
		operationBudget = max(time.Until(deadline), time.Millisecond)
	}
	home, err := Home()
	if err != nil {
		return nil, err
	}
	known, err := existingClientID(home)
	if err != nil {
		return nil, err
	}
	c, err := client.New(config.ServerURL(cfg), cmp.Or(known, client.NewKey()))
	if err != nil {
		return nil, err
	}
	prompted, err := prepareServerWith(ctx, c, cfg, options)
	if err != nil {
		return nil, err
	}
	id, err := ClientID(home)
	if err != nil {
		return nil, err
	}
	if c, err = c.WithIdentity(id); err != nil {
		return nil, err
	}

	if err := servicectl.CancelErr(ctx); errors.Is(err, context.Canceled) {
		return nil, err
	}
	if options.StopAfterStartDeadline && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if prompted && !options.StopAfterStartDeadline {
		fresh, cancel := servicectl.FreshTimeoutContext(ctx, 2*time.Minute)
		defer cancel()
		ctx = fresh
	}

	if !options.SkipWorkerStart {
		if err := ensureCredentialWorker(home); err != nil {
			emitRemark(options.OnRemark, "worker_start_failed", config.Text("remote.worker_start_failed", err.Error()))
		}
	}
	repository, err := ResolveRepositoryBinding(ctx, home, dir, false)
	unsafeOrigin := errors.Is(err, ErrUnsafeOrigin)
	if err != nil && !unsafeOrigin {
		return nil, err
	}
	if options.LocalBinding && repository.Local == "" {
		return nil, errors.New(config.Text("remote.local_requires_checkout"))
	}
	current, lookupErr := configuredProject(ctx, c, cfg)
	if api.IsCode(lookupErr, api.CodeForbidden) && (!unsafeOrigin || options.LocalBinding) {
		current, lookupErr = api.Project{ID: cfg.Project.ID}, nil
	}
	if lookupErr != nil && (!api.IsCode(lookupErr, api.CodeNotFound) || cfg.Project.ID != "" && !options.ReplaceMissingProject) {
		return nil, lookupErr
	}
	if unsafeOrigin && !options.LocalBinding && !api.IsLocalRemote(current.Remote) {
		if current.Remote != "" {
			return nil, ErrUnsafeOrigin
		}
		return nil, unsafeUnboundOriginError{}
	}
	request := api.RegisterProject{Name: cfg.Project.Name, ProjectID: current.ID, Remote: repository.Origin, Local: repository.Local}
	if options.LocalBinding {
		request.Mode = "local"
	}

	if options.StopAfterStartDeadline && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	info, cacheErr, err := registerProject(ctx, c, home, config.ServerURL(cfg), request)
	if err != nil {
		if options.LocalBinding && api.IsCode(err, api.CodeProtocolIncompatible) {
			return nil, errors.New(config.Text("remote.local_server_old"))
		}
		return nil, localizedBindingMismatch(ctx, c, cfg, err)
	}

	if unsafeOrigin && !api.IsLocalRemote(info.Remote) {
		if info.Remote == "" {
			return nil, unsafeUnboundOriginError{}
		}
		return nil, ErrUnsafeOrigin
	}
	applySessionPolicyWith(cfg, info, cacheErr, options.QuietPolicy, options.OnRemark)
	return &Session{afterQuestion: prompted, operationBudget: operationBudget, ServerURL: config.ServerURL(cfg), Client: c, Project: c.Project(info.ID), Info: info, Home: home, config: cfg, localBindingDeferred: c.Protocol() >= 6 && repository.Local != "" && info.Remote == ""}, nil
}

func registerProject(ctx context.Context, c *client.Client, home, serverURL string, request api.RegisterProject) (info api.Project, cacheErr, err error) {
	if request.ProjectID == "" {
		if info, err = c.RegisterBinding(ctx, request); err != nil {
			return api.Project{}, nil, err
		}
		cacheErr, err = RefreshPolicy(ctx, home, serverURL, info.ID, func() (*api.ProjectPolicy, error) { return info.Policy, nil })
		return info, cacheErr, err
	}
	cacheErr, err = RefreshPolicy(ctx, home, serverURL, request.ProjectID, func() (*api.ProjectPolicy, error) {
		var err error
		info, err = c.RegisterBinding(ctx, request)
		return info.Policy, err
	})
	return info, cacheErr, err
}

func configuredProject(ctx context.Context, c *client.Client, cfg *config.Config) (api.Project, error) {
	if cfg.Project.ID == "" {
		return c.ProjectByName(ctx, cfg.Project.Name)
	}
	info, status, err := fetchProjectByID(ctx, c, cfg.Project.ID, false)
	switch {
	case status == ProjectLookupNotFound:
		return api.Project{}, projectIDMissingError(cfg, err)
	case err != nil:
		return api.Project{}, err
	case info.Name != cfg.Project.Name:
		return api.Project{}, projectRenamedError(cfg.Project.Name, info)
	}
	return info, nil
}

func projectIDMissingError(cfg *config.Config, err error) error {
	missing := &api.Error{Code: api.CodeNotFound, Message: config.Text("remote.project_id_missing", cfg.Project.Name, cfg.Project.ID)}
	if refused := (*api.Error)(nil); errors.As(err, &refused) {
		missing.Status = refused.Status
	}
	return missing
}

func projectRenamedError(oldName string, info api.Project) error {
	return &api.Error{Code: api.CodeProjectMismatch, Message: config.Text("remote.project_renamed", oldName, info.ID, info.Name)}
}

func projectRenamedNoIDError(oldName string, info api.Project) error {
	return &api.Error{Code: api.CodeProjectMismatch, Message: config.Text("remote.project_renamed_no_id", oldName, info.ID, info.Name)}
}

type Credential struct {
	SharedWorktreeID     string       `json:"shared_worktree_id,omitempty"`
	AuthorityExecutionID string       `json:"authority_execution_id,omitempty"`
	Worktree             string       `json:"worktree,omitempty"`
	Branch               string       `json:"branch,omitempty"`
	BaseCommit           string       `json:"base_commit,omitempty"`
	ResourceKind         string       `json:"resource_kind,omitempty"`
	ServerURL            string       `json:"server_url"`
	ClientID             string       `json:"client_id"`
	ProjectID            string       `json:"project_id"`
	TaskID               string       `json:"task_id"`
	ExecutionID          string       `json:"execution_id"`
	Generation           uint64       `json:"generation"`
	Token                string       `json:"token"`
	RenewInterval        api.Duration `json:"renew_interval"`
	TTL                  api.Duration `json:"ttl"`
	RenewedAt            time.Time    `json:"renewed_at"`

	AgentPID     int      `json:"agent_pid,omitzero"`
	AgentStart   string   `json:"agent_start,omitempty"`
	BootID       string   `json:"boot_id,omitempty"`
	Window       string   `json:"window,omitempty"`
	Session      string   `json:"session,omitempty"`
	StopAttempts []string `json:"stop_attempts,omitempty"`
	StopResult   string   `json:"stop_result,omitempty"`
	Lost         bool     `json:"lost,omitzero"`

	Delivered  []string `json:"delivered,omitempty"`
	LostReason string   `json:"lost_reason,omitempty"`

	ProjectDir string `json:"project_dir,omitempty"`

	CodeMode string `json:"code_mode,omitempty"`
}

func (c Credential) Claim() *client.Claim {
	return &client.Claim{Token: c.Token, Generation: c.Generation}
}

func projectNamespace(serverURL, projectID string) string {
	sum := sha256.Sum256([]byte(serverURL + "\x00" + projectID))
	return hex.EncodeToString(sum[:])
}

func credentialDir(home, serverURL, project, task string) string {
	return filepath.Join(home, "executions", projectNamespace(serverURL, project), task)
}

func Credentials(home string) ([]Credential, error) {
	root := filepath.Join(home, "executions")
	exists, err := fs.DirectoryExists(home, root)
	if err != nil || !exists {
		return nil, err
	}
	var out []Credential
	projects, err := fs.ListDirectory(home, root)
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		if p.Kind != fs.KindDirectory {
			continue
		}
		tasks, err := fs.ListDirectory(home, filepath.Join(root, p.Name))
		if err != nil {
			return nil, err
		}
		for _, t := range tasks {
			if t.Kind != fs.KindDirectory {
				continue
			}
			dir := filepath.Join(root, p.Name, t.Name)
			files, err := fs.ListDirectory(home, dir)
			if err != nil {
				return nil, err
			}
			for _, f := range files {
				if f.Kind != fs.KindFile || !strings.HasSuffix(f.Name, ".json") {
					continue
				}
				data, err := readSharedFile(home, filepath.Join(dir, f.Name))
				if err != nil {
					return nil, err
				}
				released, err := fs.RegularFileExists(home, filepath.Join(dir, strings.TrimSuffix(f.Name, ".json")+".released"))
				if err != nil {
					return nil, err
				}
				if clientcredential.IsReleased(projectCredentialFileState(true, released), clientCredentialParams) {
					continue
				}
				var c Credential
				if err := json.Unmarshal(data, &c); err != nil {
					return nil, errors.New("execution credential " + filepath.Join(dir, f.Name) + " is damaged")
				}
				out = append(out, c)
			}
		}
	}
	return out, nil
}

func (s *Session) Credential(task string) (Credential, bool, error) {
	return s.credentialFor(task, os.Getenv(EnvExecutionID))
}

func (s *Session) credentialFor(task, execution string) (Credential, bool, error) {
	var indexedGeneration uint64
	if !api.ValidIdentity(task) || !api.ValidIdentity(s.Info.ID) {
		return Credential{}, false, errors.New("invalid execution credential location")
	}
	dir := credentialDir(s.Home, s.ServerURL, s.Info.ID, task)
	if execution == "" {
		head, found, err := readSharedCredentialHead(s.Home, dir)
		if err != nil {
			return Credential{}, false, err
		}
		if found {
			execution, indexedGeneration = head.ExecutionID, head.Generation
		} else {
			data, ok, err := readSharedFileIfExists(s.Home, filepath.Join(dir, "latest"))
			if err != nil || !ok {
				return Credential{}, false, err
			}
			execution = strings.TrimSpace(string(data))
		}
	}
	if !api.ValidIdentity(execution) {
		return Credential{}, false, nil
	}
	released, err := fs.RegularFileExists(s.Home, filepath.Join(dir, execution+".released"))
	if err != nil {
		return Credential{}, false, err
	}
	if clientcredential.IsReleased(projectCredentialFileState(false, released), clientCredentialParams) {
		return Credential{}, false, nil
	}
	data, ok, err := readSharedFileIfExists(s.Home, filepath.Join(dir, execution+".json"))
	if err != nil || !clientcredential.IsActive(projectCredentialFileState(ok, false), clientCredentialParams) {
		return Credential{}, false, err
	}
	var c Credential
	if err := json.Unmarshal(data, &c); err != nil {
		return Credential{}, false, &credentialFault{kind: faultDamaged, message: "execution credential of " + task + " is damaged"}
	}
	if indexedGeneration != 0 && c.Generation != indexedGeneration {
		return Credential{}, false, errors.New(config.Text("remote.credential_head_damaged"))
	}
	if c.ProjectID != s.Info.ID || c.TaskID != task || c.ExecutionID != execution || s.ServerURL != "" && c.ServerURL != s.ServerURL || s.Client != nil && c.ClientID != s.Client.ClientID() {
		return Credential{}, false, &credentialFault{kind: faultIdentity, message: "execution credential identity does not match its private location"}
	}
	return c, true, nil
}

type credentialFaultKind int

const (
	faultDamaged credentialFaultKind = iota + 1
	faultIdentity
)

type credentialFault struct {
	kind    credentialFaultKind
	message string
}

func (e *credentialFault) Error() string { return e.message }

func NewExecutionID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "x-" + hex.EncodeToString(b)
}

func CheckProject() int {
	cfg, err := config.Load(false)
	if err == nil && cfg.Project.Name == "" {
		err = ErrNotConfigured
	}
	if err == nil {
		return 0
	}
	return command.Fail(err)
}

func (s *Session) OperationContext(parent context.Context) (context.Context, context.CancelFunc) {
	if !s.afterQuestion || s.operationBudget <= 0 || errors.Is(parent.Err(), context.Canceled) {
		return parent, func() {}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), s.operationBudget)
	stop := context.AfterFunc(parent, func() {
		if errors.Is(parent.Err(), context.Canceled) {
			cancel()
		}
	})
	return ctx, func() { stop(); cancel() }
}

const clientIDRandomLength = 12

func ClientHost(id string) string {
	rest, ok := strings.CutPrefix(id, "c-")
	if !ok || len(rest) < clientIDRandomLength+2 || rest[clientIDRandomLength] != '-' {
		return ""
	}
	for _, r := range rest[:clientIDRandomLength] {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return ""
		}
	}
	return rest[clientIDRandomLength+1:]
}

func unreachableWithSources(err error, cfg *config.Config, dir string) error {
	if !unreachable(err) {
		return err
	}
	code, message := command.Describe(err)
	return &command.Failure{Code: code, Message: config.WithServerURLSources(message, config.ServerURL(cfg), dir), Err: err}
}

func unreachable(err error) bool {
	if client.IsUnreachable(err) {
		return true
	}
	var failure *command.Failure
	return errors.As(err, &failure) && failure.Code == CodeUnreachable
}

const projectIdentityName = "project.json"

type projectIdentity struct {
	Schema    int    `json:"schema"`
	ServerURL string `json:"server_url"`
	ProjectID string `json:"project_id"`
}

func writeProjectIdentity(home, root, serverURL, projectID string) error {
	path := filepath.Join(root, projectIdentityName)
	found, err := fs.RegularFileExists(home, path)
	if err != nil || found {
		return err
	}
	data, err := json.Marshal(projectIdentity{Schema: 1, ServerURL: serverURL, ProjectID: projectID})
	if err != nil {
		return err
	}
	if err := fs.WriteTextAtomic(home, path, string(data)+"\n", false); err != nil {

		if found, statErr := fs.RegularFileExists(home, path); statErr == nil && found {
			return nil
		}
		return err
	}
	return nil
}

func readProjectIdentity(home, root string) (projectIdentity, bool, error) {
	identity, found, err := readJSONIfExists[projectIdentity](home, filepath.Join(root, projectIdentityName))
	if err != nil {
		if isJSONDecodeError(err) {
			return projectIdentity{}, false, nil
		}
		return projectIdentity{}, false, err
	}
	if !found || identity.Schema != 1 {
		return projectIdentity{}, false, nil
	}
	return identity, true, nil
}

var sharedReadWaits = []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond, 80 * time.Millisecond, 160 * time.Millisecond, 320 * time.Millisecond}

var (
	sharedReadBusy  = fs.IsSharingViolation
	sharedReadSleep = time.Sleep
)

func retrySharedRead[T any](read func() (T, error)) (T, error) {
	value, err := read()
	for _, wait := range sharedReadWaits {
		if err == nil || !sharedReadBusy(err) {
			return value, err
		}
		sharedReadSleep(wait)
		value, err = read()
	}
	if err != nil && sharedReadBusy(err) {
		return value, fmt.Errorf("%s: %w", config.Text("remote.credential_busy"), err)
	}
	return value, err
}

func readSharedFile(home, path string) ([]byte, error) {
	return retrySharedRead(func() ([]byte, error) { return fs.ReadRegularFile(home, path) })
}

func removeSharedFileIfExists(home, path string) (bool, error) {
	return retrySharedRead(func() (bool, error) { return fs.RemoveRegularFileIfExists(home, path) })
}

func readSharedFileIfExists(home, path string) (data []byte, found bool, err error) {
	type result struct {
		data  []byte
		found bool
	}
	r, err := retrySharedRead(func() (result, error) {
		data, found, err := fs.ReadRegularFileIfExists(home, path)
		return result{data, found}, err
	})
	return r.data, r.found, err
}

func readSharedCredentialHead(home, dir string) (head credentialHead, found bool, err error) {
	type result struct {
		head  credentialHead
		found bool
	}
	r, err := retrySharedRead(func() (result, error) {
		head, found, err := readCredentialHead(home, dir)
		return result{head, found}, err
	})
	return r.head, r.found, err
}
