package migrate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/servicectl"
)

type RunOptions struct {
	UI                install.WizardUI
	PreRepairSummary  *config.V1ConfigSummary
	ConfigRepaired    bool
	BackupPath        string
	LocalServerListen string
	ScanDir           string
	FromDir           string
	FirstRun          bool
	CWD               string
	Out               io.Writer
	Err               io.Writer
	ErrTTY            bool
	RunImport         func(context.Context, server.ImportOptions) (server.ImportOutcome, error)
	RunInit           func(context.Context, remote.InitOptions) (remote.InitOutcome, error)
	StartLocalServer  func(context.Context, servicectl.StartOptions) (api.ServerInfo, error)
	MarkGuided        func(time.Time) error
}

type RunResult struct {
	Imported       []ProjectImportResult
	BoundCWD       bool
	Cancelled      bool
	Completed      bool
	GuideRecordErr error
}

func (r RunResult) HasFailure() bool {
	for _, item := range r.Imported {
		if item.Err != nil {
			return true
		}
	}
	return false
}

func Run(ctx context.Context, opts RunOptions) (RunResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.UI == nil {
		opts.UI = install.TerminalWizardUI{}
	}
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	errOut := opts.Err
	if errOut == nil {
		errOut = os.Stderr
	}
	cwd := opts.CWD
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	opts.CWD = cwd

	var result RunResult
	mark := func() error {
		fn := opts.MarkGuided
		if fn == nil {
			fn = defaultMarkGuided
		}
		if err := fn(time.Now().UTC()); err != nil {
			result.GuideRecordErr = err
			fmt.Fprintln(errOut, config.Text("migrate.mark_guided_failed", err.Error()))
			return err
		}
		return nil
	}
	handleCancel := func(err error) (RunResult, error) {
		result.BoundCWD = isCWDBound(cwd, result.Imported)
		if errors.Is(err, install.ErrWizardCancelled) {
			result.Cancelled = true
			fmt.Fprintln(errOut, config.Text("migrate.cancelled_hint"))
			if opts.FirstRun {
				_ = mark()
			}
			return result, nil
		}
		return result, err
	}

	if opts.FromDir == "" && opts.ScanDir == "" {
		if err := runConfigStep(opts.UI, opts.PreRepairSummary, opts.ConfigRepaired, opts.BackupPath, out); err != nil {
			return handleCancel(err)
		}
	}

	imported, err := runProjectStep(ctx, opts.UI, opts, out, errOut)
	result.Imported = imported
	result.BoundCWD = isCWDBound(cwd, imported)
	if err != nil {
		return handleCancel(err)
	}

	if opts.FromDir == "" && opts.ScanDir == "" {
		guide := FormatGuide(BuildGuide())
		if err := opts.UI.Note(config.Text("migrate.step_guide_title"), guide); err != nil {
			return handleCancel(err)
		}
	}

	result.Completed = true
	if opts.FirstRun || (opts.FromDir == "" && opts.ScanDir == "") {
		if markErr := mark(); markErr != nil {
			return result, markErr
		}
	}
	return result, nil
}

func defaultMarkGuided(now time.Time) error {
	home, err := remote.Home()
	if err != nil {
		return err
	}
	return remote.UpdateHostRecord(home, func(r *remote.HostRecord) error {
		r.V1MigrationPending = false
		r.V1MigrationBackupPath = ""
		r.V1MigrationSummary = nil
		r.V1MigrationGuidedAt = now.UTC().Format(time.RFC3339)
		return nil
	})
}

func isCWDBound(cwd string, imported []ProjectImportResult) bool {
	if cwd == "" {
		return false
	}
	cwdTarget := cwd
	if mainRoot, err := safeMainWorktree(cwd); err == nil && mainRoot != "" {
		cwdTarget = mainRoot
	}
	for _, item := range imported {
		if item.Err == nil && !item.Skipped && (sameDir(item.Root, cwdTarget) || isSubdir(item.Root, cwd)) {
			return true
		}
	}
	if boundProjectName(cwdTarget) != "" {
		return true
	}
	if loc, err := config.ResolveOverlayLocation(cwd); err == nil && loc.Path != "" {
		return boundProjectNameAt(loc.Path) != ""
	}
	return false
}

func isSubdir(parent, child string) bool {
	rel, err := filepath.Rel(filepath.Clean(parent), filepath.Clean(child))
	if err != nil || rel == "." {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func sameDir(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
