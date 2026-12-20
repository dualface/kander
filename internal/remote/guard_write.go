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

const maxLostReason = 200

func lostReasonText(reason string) string {
	reason = strings.Join(strings.Fields(reason), " ")
	if runes := []rune(reason); len(runes) > maxLostReason {
		reason = string(runes[:maxLostReason]) + "..."
	}
	return reason
}

func NewGuardWriteCommand() *cobra.Command {
	return &cobra.Command{
		Use:  "guard-write <path>",
		Args: command.Args(1, 1),
		RunE: func(_ *cobra.Command, args []string) error { return runGuardWrite(args[0]) },
	}
}

func runGuardWrite(target string) error {
	if os.Getenv(EnvCoordinatorExecutionID) != "" {
		return fail(errors.New(config.Text("board.groups_retired")))
	}

	cfg, err := config.Load(true)
	if err != nil {
		return fail(err)
	}
	path, err := filepath.Abs(target)
	if err != nil {
		return fail(err)
	}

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

	execution := os.Getenv(EnvExecutionID)
	if execution == "" {
		return allowWrite(path)
	}
	serverURL := config.ServerURL(cfg)
	credentials, err := guardTaskCredentials(execution, config.ProjectIDForName(cfg.Project.Name), serverURL)
	if err != nil {
		return fail(err)
	}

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

	for _, credential := range credentials {
		if err := session.checkExecution(operationCtx, credential); err != nil {
			return fail(guardServiceFailure(err, credential, serverURL))
		}
	}
	return allowWrite(path)
}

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

func guardExecutionLost(credential Credential) error {
	if reason := lostReasonText(credential.LostReason); reason != "" {
		return &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text("remote.guard_execution_lost_reason", credential.TaskID, credential.ExecutionID, reason)}
	}
	return &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text("remote.guard_execution_lost", credential.TaskID, credential.ExecutionID)}
}

func guardServiceFailure(err error, credential Credential, serverURL string) error {
	if !unreachable(err) {
		return err
	}
	return &command.Failure{Code: CodeUnreachable, Message: config.Text("remote.guard_execution_unconfirmed", credential.TaskID, credential.ExecutionID, serverURL), Err: err}
}

func allowWrite(path string) error {
	if command.JSON() {
		return emitResult(guardResult{Path: path, Allowed: true})
	}
	return nil
}
