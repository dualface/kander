package commands

import (
	"context"
	"os"

	"golang.org/x/term"

	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/migrate"
)

func init() {
	cli.Register(migrate.NewCommand)
	menu.PostV1InstallGuide = func(ui install.WizardUI, preSummary *config.V1ConfigSummary, cwd string) menu.PostV1GuideResult {
		res, _ := migrate.Run(context.Background(), migrate.RunOptions{
			UI:               ui,
			PreRepairSummary: preSummary,
			FirstRun:         true,
			CWD:              cwd,
			Out:              os.Stderr,
			Err:              os.Stderr,
			ErrTTY:           term.IsTerminal(int(os.Stderr.Fd())),
		})
		var imported []string
		for _, item := range res.Imported {
			if item.Err == nil && item.Root != "" {
				imported = append(imported, item.Root)
			}
		}
		return menu.PostV1GuideResult{
			Ran:       true,
			Cancelled: res.Cancelled,
			BoundCWD:  res.BoundCWD,
			Imported:  imported,
		}
	}
}
