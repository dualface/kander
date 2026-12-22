package review

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

type evidenceSession struct {
	*remote.Session
	cfg *config.Config
	cwd string
}

func runEvidenceSession(cwd string, run func(context.Context, evidenceSession) (any, error)) error {
	fail := func(err error) error { return command.Exit(dispositionFailure(err)) }
	cfg, err := config.Load(true)
	if err != nil {
		return fail(err)
	}
	if err := remote.RequireBinding(cfg); err != nil {
		return fail(err)
	}
	if !filepath.IsAbs(cwd) {
		return fail(archiveError("absolute CWD required"))
	}
	cwd = canonicalEvidenceCWD(cwd)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	session, err := remote.Open(ctx, cfg, cwd)
	if err != nil {
		return fail(err)
	}
	ctx, finish := session.OperationContext(ctx)
	defer finish()
	result, err := run(ctx, evidenceSession{Session: session, cfg: cfg, cwd: cwd})
	if err != nil {
		if usage := (*command.UsageError)(nil); errors.As(err, &usage) {
			return err
		}
		return fail(err)
	}
	return command.Exit(printDisposition(result))
}
