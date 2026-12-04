package remote

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

// NewGuardWriteCommand builds kander guard-write, an advisory guard for client-side writes.
// Formal task documents are published through REST; KANBAN_DIR never selects a write root.
//
// It declares no project binding: an unbound checkout is allowed, and only a task process
// contacts the service, so a hook that calls it on every write keeps working while the
// service is down for everything that has no claim to lose.
func NewGuardWriteCommand() *cobra.Command {
	return &cobra.Command{
		Use:  "guard-write <path>",
		Args: command.Args(1, 1),
		RunE: func(_ *cobra.Command, args []string) error { return runGuardWrite(args[0]) },
	}
}

// runGuardWrite decides one write; the first step that applies decides it. Every step
// before the claim confirmation uses local facts only: it sends no request, starts no
// server or worker, and creates no file in the client directory.
func runGuardWrite(target string) error {
	// A missing scope file is no error, as for config.Effective; the project overlay may
	// still bind the checkout. The same configuration opens the session below.
	cfg, err := config.Load(true)
	if err != nil {
		return fail(err)
	}
	path, err := filepath.Abs(target)
	if err != nil {
		return fail(err)
	}
	// An unbound checkout may not use Kander at all, and a v1 board there is only
	// migration input, so not even its kanban/ is refused.
	if cfg.Project.Name == "" {
		return allowWrite(path)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	legacy := filepath.Join(ProjectDir(cwd), "kanban")
	rel, err := filepath.Rel(legacy, path)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fail(errors.New(config.Text("remote.guard_service_documents")))
	}
	// A managed task process is fixed to one execution. This advisory check
	// cannot prevent arbitrary filesystem writes, but never borrows a successor.
	execution := os.Getenv(EnvExecutionID)
	if execution == "" {
		return allowWrite(path)
	}
	serverURL := config.ServerURL(cfg)
	credentials, err := guardTaskCredentials(execution, config.ProjectIDForName(cfg.Project.Name), serverURL)
	if err != nil {
		return fail(err)
	}
	// Board-free sessions (chat, issue takeover, orchestration) have no task credential and
	// no claim to lose. This permits local code inspection only; every formal mutation still
	// requires service authority.
	if len(credentials) == 0 {
		return allowWrite(path)
	}
	for _, credential := range credentials {
		if credential.Lost {
			return fail(guardExecutionLost(credential))
		}
	}
	ctx, cancel := commandContext()
	defer cancel()
	session, err := Open(ctx, cfg, cwd)
	if err != nil {
		return fail(guardServiceFailure(err, credentials[0], serverURL))
	}
	operationCtx, finishOperation := session.OperationContext(ctx)
	defer finishOperation()
	// The process may write in the worktree of any card its execution holds, so every one
	// of them must still be held.
	for _, credential := range credentials {
		if err := session.checkExecution(operationCtx, credential); err != nil {
			return fail(guardServiceFailure(err, credential, serverURL))
		}
	}
	return allowWrite(path)
}

// guardTaskCredentials returns the task credentials of execution for the project and server of
// this checkout, sorted by task ID so that the same records always give the same answer. It
// reads only: a missing client directory or client identity means no credential can match,
// because a new identity would never match an old credential.
func guardTaskCredentials(execution, projectID, serverURL string) ([]Credential, error) {
	home, err := Home()
	if err != nil {
		return nil, err
	}
	clientID, err := existingClientID(home)
	if err != nil || clientID == "" {
		return nil, err
	}
	all, err := Credentials(home)
	if err != nil {
		return nil, err
	}
	var matched []Credential
	for _, credential := range all {
		if credential.ExecutionID == execution && credential.ResourceKind == "" && credential.ProjectID == projectID && credential.ServerURL == serverURL && credential.ClientID == clientID {
			matched = append(matched, credential)
		}
	}
	slices.SortFunc(matched, func(a, b Credential) int { return cmp.Compare(a.TaskID, b.TaskID) })
	return matched, nil
}

// guardExecutionLost refuses a write of an execution this host already recorded as lost,
// without asking the service.
func guardExecutionLost(credential Credential) error {
	if reason := lostReasonText(credential.LostReason); reason != "" {
		return &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text("remote.guard_execution_lost_reason", credential.TaskID, credential.ExecutionID, reason)}
	}
	return &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text("remote.guard_execution_lost", credential.TaskID, credential.ExecutionID)}
}

// guardServiceFailure gives an unreachable service, which leaves the claim of credential
// unconfirmed, the reason and the next step. Any other failure keeps its own code and text.
func guardServiceFailure(err error, credential Credential, serverURL string) error {
	if !unreachable(err) {
		return err
	}
	return &command.Failure{Code: CodeUnreachable, Message: config.Text("remote.guard_execution_unconfirmed", credential.TaskID, credential.ExecutionID, serverURL), Err: err}
}

// allowWrite ends a guard-write check that found nothing to refuse.
func allowWrite(path string) error {
	if command.JSON() {
		return command.Exit(command.Result(guardResult{Path: path, Allowed: true}))
	}
	return nil
}
