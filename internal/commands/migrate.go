package commands

import (
	"context"
	"fmt"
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
	menu.InspectAutoImport = func(ctx context.Context, opts menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
		return migrate.InspectAuto(ctx, migrate.AutoInspectOptions{Dir: opts.Dir})
	}
	menu.RunAutoImport = func(ctx context.Context, plan menu.AutoImportPlan, opts menu.AutoImportRunOptions) (menu.AutoImportResult, error) {
		return migrate.RunAuto(ctx, plan, migrate.AutoRunOptions{
			OnProgress: opts.OnProgress,
			OnRemark:   opts.OnRemark,
		})
	}
	menu.RecordAutoImport = migrate.RecordAuto
	menu.PostV1InstallGuide = func(ui install.WizardUI, in menu.PostV1GuideInput) menu.PostV1GuideResult {
		res, err := migrate.Run(context.Background(), migrate.RunOptions{
			UI:                ui,
			PreRepairSummary:  in.PreSummary,
			ConfigRepaired:    in.ConfigRepaired,
			BackupPath:        in.BackupPath,
			LocalServerListen: in.LocalServerListen,
			FirstRun:          true,
			CWD:               in.CWD,
			Out:               os.Stderr,
			Err:               os.Stderr,
			ErrTTY:            term.IsTerminal(int(os.Stderr.Fd())),
		})
		if err != nil && res.GuideRecordErr == nil {
			fmt.Fprintln(os.Stderr, config.Text("migrate.first_run_error", err.Error()))
		}
		var imported []string
		for _, item := range res.Imported {
			if item.Err == nil && !item.Skipped && item.Root != "" {
				imported = append(imported, item.Root)
			}
		}
		return menu.PostV1GuideResult{
			Ran:            true,
			Cancelled:      res.Cancelled,
			BoundCWD:       res.BoundCWD,
			Imported:       imported,
			GuideRecordErr: res.GuideRecordErr,
		}
	}
}
