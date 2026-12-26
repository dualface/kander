package launch

import (
	"context"
	"os"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

var ensureRemoteWorker = remote.EnsureWorkerChecked

func startRemoteWorker(home string) error {
	_, err := ensureRemoteWorker(home)
	return err
}

func openRemoteOperation(ctx context.Context, cfg *config.Config) (context.Context, *remote.Session, string, func(), error) {
	cwd, err := os.Getwd()
	if err != nil {
		return ctx, nil, "", func() {}, err
	}
	session, err := remote.Open(ctx, cfg, cwd)
	if err != nil {
		return ctx, nil, "", func() {}, err
	}
	operationCtx, finish := session.OperationContext(ctx)
	return operationCtx, session, cwd, finish, nil
}
