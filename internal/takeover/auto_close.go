package takeover

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

const autoCloseDismissTimeout = 120.0

func init() { remote.RegisterMoveObserver(observeAutoCloseSession) }

func observeAutoCloseSession(ctx context.Context, session *remote.Session, _ api.Task, target string) func(io.Writer, api.Task) {
	if target != "done" {
		return nil
	}
	cfg, err := config.Load(false)
	if err != nil || !cfg.AutoCloseSessionOnDone {
		return nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil
	}
	return func(w io.Writer, after api.Task) {
		local, err := session.RetainedForDismiss(after)
		if err != nil {
			return
		}
		backend, _, parsed := parseDismissWindow(local.Window)
		if !parsed || !backend.Capabilities().Container {
			return
		}
		if _, _, err := dismissCard(ctx, cfg, session, cwd, after.TaskID, autoCloseDismissTimeout); err != nil {
			fmt.Fprintln(w, t("takeover.auto_close_failed", after.TaskID, err.Error()))
		}
	}
}
