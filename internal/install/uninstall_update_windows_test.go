package install

import (
	"io"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestUninstallUpdateLockBlocksWaitingWriter(t *testing.T) {
	f := newUninstallFixture(t)
	path := filepath.Join(f.paths.BinDir, ".kander-update.lock")
	testkit.WriteFile(t, path, "")
	anchor, err := fileAnchor(path)
	testassert.NoErr(t, err)
	plan := PlanUninstall(t.Context(), f.paths)
	var blocked bool
	uninstallWriteObserver = func(target string) {
		if target == f.entry {
			file, err := fs.OpenLockFile(anchor, path)
			if file != nil {
				t.Cleanup(func() { file.Close() })
			}
			blocked = fs.IsSharingViolation(err)
		}
	}
	testassert.NoErr(t, ApplyUninstall(t.Context(), plan, io.Discard))
	testassert.True(t, blocked, "waiting updater could open the lock during uninstall")
	assertNotExist(t, path)
}
