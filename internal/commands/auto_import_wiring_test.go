package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestAutoImportMenuHooksWired(t *testing.T) {
	testassert.True(t, menu.InspectAutoImport != nil, "menu.InspectAutoImport must be wired")
	testassert.True(t, menu.RunAutoImport != nil, "menu.RunAutoImport must be wired")
	testassert.True(t, menu.RecordAutoImport != nil, "menu.RecordAutoImport must be wired")

	home := filepath.Join(t.TempDir(), "home")
	clientHome := filepath.Join(t.TempDir(), "client-home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(config.EnvClientHome, clientHome)
	t.Setenv(config.EnvConfig, filepath.Join(home, ".config", "kander", "config.json"))

	repo := filepath.Join(home, "works", "hook-demo")
	testkit.InitGitRepo(t, testkit.WithDir(repo), testkit.WithInitialCommit())
	boardDir := filepath.Join(repo, "kanban")
	for _, st := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(boardDir, st), 0o755))
	}
	testkit.WriteFile(t, filepath.Join(boardDir, "todo", "20261225-hook-task", "spec.md"), "# Hook task\n")

	dec, err := menu.InspectAutoImport(t.Context(), menu.AutoImportInspectOptions{Dir: repo})
	testassert.NoErr(t, err)
	testassert.Eq(t, dec.Status, menu.AutoImportNeeded)

	testassert.NoErr(t, menu.RecordAutoImport(menu.AutoImportRecordOptions{
		BoardDir: dec.BoardDir,
		Status:   remote.V1ImportStatusDismissed,
	}))
	decAfter, err := menu.InspectAutoImport(t.Context(), menu.AutoImportInspectOptions{Dir: repo})
	testassert.NoErr(t, err)
	testassert.Eq(t, decAfter.Status, menu.AutoImportNone)
}
