// Package remote binds a kander client process to its server project: it
// reads server.url and project.name, keeps the persistent client identity and
// the execution credentials of this host in a private directory, and opens
// the REST client. It never touches a board directory.
package remote

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	"github.com/dualface/kander/v2/internal/statemachine/clientcredential"
	"github.com/dualface/kander/v2/internal/statemachine/integrationaction"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclient"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclientguards"
)

// Environment variables. EnvExecutionID binds a process to one execution, so
// an agent started for an earlier generation can never pick up the
// credential of a later one. EnvClientHome relocates the private client
// directory (tests, several identities on one machine).
const (
	EnvExecutionID            = process.EnvExecutionID
	EnvCoordinatorExecutionID = process.EnvCoordinatorExecutionID
	EnvClientHome             = config.EnvClientHome
)

// ErrNotConfigured reports a client without project.name.
var ErrNotConfigured error = bindingError{}

type bindingError struct{}

func (bindingError) Error() string { return config.Text("remote.not_configured") }

// ErrUnsafeOrigin reports an origin that is ambiguous or carries credentials.
var ErrUnsafeOrigin error = unsafeOriginError{}

type unsafeOriginError struct{}

func (unsafeOriginError) Error() string { return config.Text("remote.git_unsafe_origin") }

type unsafeUnboundOriginError struct{}

func (unsafeUnboundOriginError) Error() string {
	return config.Text("remote.git_unsafe_origin_unbound")
}
func (unsafeUnboundOriginError) Is(target error) bool { return target == ErrUnsafeOrigin }

// RequireBinding validates the mandatory runtime service boundary: a client
// without a project binding reaches no board command.
func RequireBinding(cfg *config.Config) error {
	if cfg == nil || cfg.Project.Name == "" {
		return ErrNotConfigured
	}
	return nil
}

// Session is one opened project on one server.
type Session struct {
	afterQuestion        bool
	operationBudget      time.Duration
	ServerURL            string
	Client               *client.Client
	Project              ProjectService
	Info                 api.Project
	Home                 string
	WorkerStarter        func(string) error
	localBindingDeferred bool
	// config is the configuration Open applied the project policy to. A
	// refresh after a stale policy revision applies the new policy to it, so
	// the rest of the command works with the server's values. nil for a
	// session built without a configuration.
	config *config.Config
	// Optional test-only observers recording production kernel transitions.
	integrationClientObserver func(before integrationclient.State, ev integrationclient.Event, expected integrationclient.State, actual integrationclient.State, ok bool)
	integrationActionObserver func(action string, before integrationaction.State, ev integrationaction.Event, expected integrationaction.State, actual integrationaction.State, ok bool)
	integrationGuardObserver  func(ev integrationclientguards.Event, next integrationclientguards.State, ok bool)
	// Optional test-only hook invoked right after git update-ref creates a
	// private auto-merge ref and before state.Attempts is persisted.
	afterAutoMergeRefHook func(executionID string) error
}

// Home returns the private client directory of this user.
func Home() (string, error) { return config.ClientHome() }

func ensureHome(home string) error {
	if err := os.MkdirAll(filepath.Dir(home), 0o700); err != nil {
		return err
	}
	return fs.EnsurePrivateDirectory(filepath.Dir(home), home, true)
}

// ClientID returns the persistent identity of this host, creating it once.
func ClientID(home string) (string, error) {
	if err := ensureHome(home); err != nil {
		return "", err
	}
	path := filepath.Join(home, "client-id")
	data, ok, err := fs.ReadRegularFileIfExists(home, path)
	if err != nil {
		return "", err
	}
	if ok {
		id := strings.TrimSpace(string(data))
		if !api.ValidIdentity(id) {
			return "", errors.New("client identity file " + path + " is damaged")
		}
		return id, nil
	}
	host, _ := os.Hostname()
	host = sanitize(host)
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := "c-" + hex.EncodeToString(b)
	if host != "" {
		id += "-" + host
	}
	if err := fs.WriteTextAtomic(home, path, id+"\n", false); err != nil {
		// A concurrent first run may have won the exclusive create.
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

// ResolveGitRemote permits board reads outside a checkout, but refuses remote
// values that would leak credentials or ambiguously identify several origins.
// An unsafe origin returns an empty string and ErrUnsafeOrigin.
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
	value := strings.TrimSpace(string(out))
	if !api.SafeGitRemote(value) {
		return "", ErrUnsafeOrigin
	}
	return value, nil
}

// gitProcess is a git command found through the PATH of process.LookPath, with process.Environ:
// in the worker the base environment, anywhere else the process environment. A git that cannot
// be found keeps its name, so running it reports that.
func gitProcess(ctx context.Context, args ...string) *exec.Cmd {
	program, err := process.LookPath("git")
	if err != nil {
		program = "git"
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = process.Environ()
	return cmd
}

// ProjectDir returns the main worktree of the repository at dir, or dir when
// it is not in a Git repository. Agents start there, as in v1.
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

// OpenOptions adjusts OpenWith.
type OpenOptions struct {
	// QuietPolicy keeps the remarks about the project policy back, for a
	// command that reports the policy itself.
	QuietPolicy bool
	// LocalBinding explicitly selects a local repository, requiring protocol 6.
	LocalBinding bool
}

// Open resolves the project of cfg and checks protocol compatibility. The
// project policy the registration answers is written to the policy cache and
// applied to cfg, so the rest of the command uses the server's values.
func Open(ctx context.Context, cfg *config.Config, dir string) (*Session, error) {
	return OpenWith(ctx, cfg, dir, OpenOptions{})
}

// OpenWith is Open with options. A failure to reach the server names the
// server.url of the project overlay and of the scope file (unreachableWithSources).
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
	id, err := ClientID(home)
	if err != nil {
		return nil, err
	}
	c, err := client.New(config.ServerURL(cfg), id)
	if err != nil {
		return nil, err
	}
	prompted, err := prepareServer(ctx, c, cfg)
	if err != nil {
		return nil, err
	}
	// The question or the start replaces the budget below, never an explicit
	// cancellation: a canceled command starts no worker and registers nothing.
	if err := ctx.Err(); errors.Is(err, context.Canceled) {
		return nil, err
	}
	if prompted {
		fresh, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		ctx = fresh
	}
	// Only a reachable server is worth renewing leases for. After a reboot
	// this is what brings the worker back, with the server above.
	if err := ensureCredentialWorker(home); err != nil {
		remark("worker_start_failed", config.Text("remote.worker_start_failed", err.Error()))
	}
	repository, err := ResolveRepositoryBinding(ctx, home, dir, false)
	unsafeOrigin := errors.Is(err, ErrUnsafeOrigin)
	if err != nil && !unsafeOrigin {
		return nil, err
	}
	if unsafeOrigin && !options.LocalBinding {
		current, lookupErr := c.ProjectByName(ctx, cfg.Project.Name)
		switch {
		case lookupErr == nil && api.IsLocalRemote(current.Remote):
			// Only an existing local binding can register without a safe origin.
		case lookupErr == nil && current.Remote != "":
			return nil, ErrUnsafeOrigin
		case lookupErr == nil || api.IsCode(lookupErr, api.CodeNotFound):
			return nil, unsafeUnboundOriginError{}
		default:
			return nil, lookupErr
		}
	}
	if options.LocalBinding && repository.Local == "" {
		return nil, errors.New(config.Text("remote.local_requires_checkout"))
	}
	request := api.RegisterProject{Name: cfg.Project.Name, Remote: repository.Origin, Local: repository.Local}
	if options.LocalBinding {
		request.Mode = "local"
	}
	// The registration answers the project policy, so it runs as the request of the policy
	// refresh, under the lock of the project's policy cache; no separate policy request is sent.
	var info api.Project
	cacheErr, err := RefreshPolicy(ctx, home, config.ServerURL(cfg), config.ProjectIDForName(cfg.Project.Name), func() (*api.ProjectPolicy, error) {
		var err error
		info, err = c.RegisterBinding(ctx, request)
		return info.Policy, err
	})
	if err != nil {
		if options.LocalBinding && api.IsCode(err, api.CodeProtocolIncompatible) {
			return nil, errors.New(config.Text("remote.local_server_old"))
		}
		return nil, localizedBindingMismatch(ctx, c, cfg.Project.Name, err)
	}
	// A concurrent rebind may have changed the binding after the lookup.
	if unsafeOrigin && !api.IsLocalRemote(info.Remote) {
		if info.Remote == "" {
			return nil, unsafeUnboundOriginError{}
		}
		return nil, ErrUnsafeOrigin
	}
	applySessionPolicy(cfg, info, cacheErr, options.QuietPolicy)
	return &Session{afterQuestion: prompted, operationBudget: operationBudget, ServerURL: config.ServerURL(cfg), Client: c, Project: c.Project(info.ID), Info: info, Home: home, config: cfg, localBindingDeferred: c.Protocol() >= 6 && repository.Local != "" && info.Remote == ""}, nil
}

// Credential is one execution's claim on this host. The worker renews it
// until the server releases the claim or the lease is lost; a lost credential
// is kept, marked, so its worktree and branch stay for manual handling.
type Credential struct {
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
	// AgentPID is the managed agent process the worker stops when the lease
	// is lost; zero when the claim was taken by hand.
	AgentPID     int      `json:"agent_pid,omitzero"`
	AgentStart   string   `json:"agent_start,omitempty"`
	BootID       string   `json:"boot_id,omitempty"`
	Window       string   `json:"window,omitempty"`
	Session      string   `json:"session,omitempty"`
	StopAttempts []string `json:"stop_attempts,omitempty"`
	StopResult   string   `json:"stop_result,omitempty"`
	Lost         bool     `json:"lost,omitzero"`
	// Delivered lists the collaboration requests the worker already typed
	// into the agent.
	Delivered  []string `json:"delivered,omitempty"`
	LostReason string   `json:"lost_reason,omitempty"`
	// ProjectDir is kept for deserialization compatibility with existing
	// in-flight credential files.
	ProjectDir string `json:"project_dir,omitempty"`
	// CodeMode is the Code Mode injection intent frozen for this execution
	// before its agent started: "on", "off", or "none". It is empty for an
	// execution that predates the field. A native resume reuses it.
	CodeMode string `json:"code_mode,omitempty"`
}

// Claim returns the headers form of the credential.
func (c Credential) Claim() *client.Claim {
	return &client.Claim{Token: c.Token, Generation: c.Generation}
}

// projectNamespace isolates host-private records by server and project.
// Project IDs derive from the project name, so one ID can name projects on
// two servers that this client home talks to.
func projectNamespace(serverURL, projectID string) string {
	sum := sha256.Sum256([]byte(serverURL + "\x00" + projectID))
	return hex.EncodeToString(sum[:])
}

func credentialDir(home, serverURL, project, task string) string {
	return filepath.Join(home, "executions", projectNamespace(serverURL, project), task)
}

// Credentials lists every credential record below home.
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

// Credential returns the credential this process may present for task. A
// process started for one execution (EnvExecutionID set) gets only that
// execution's credential; an interactive process gets the latest claim this
// host made. found=false means this host holds no claim the process may use.
func (s *Session) Credential(task string) (Credential, bool, error) {
	return s.credentialFor(task, os.Getenv(EnvExecutionID))
}
func (s *Session) CoordinatorCredential(group string) (Credential, bool, error) {
	execution := os.Getenv(EnvCoordinatorExecutionID)
	if execution == "" {
		execution = os.Getenv(EnvExecutionID)
	}
	return s.credentialFor(group, execution)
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

// credentialFault classifies a credential file that exists but cannot be
// trusted, so callers can tell the cases apart without matching the text.
type credentialFault struct {
	kind    credentialFaultKind
	message string
}

func (e *credentialFault) Error() string { return e.message }

// NewExecutionID returns a fresh execution identity.
func NewExecutionID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "x-" + hex.EncodeToString(b)
}

// CheckProject refuses a command that needs a project binding in a checkout without one: it
// reports the reason and returns the exit status, 0 when the checkout is bound.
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
