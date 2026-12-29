package install

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestUninstallUpdateLock(t *testing.T) {
	f := newUninstallFixture(t)
	path := filepath.Join(f.paths.BinDir, ".kander-update.lock")
	original, err := os.Stat(f.entry)
	testassert.NoErr(t, err)
	u := updater{probe: func(path string) string { return testkit.ReadFile(t, path) }}
	testassert.NoErr(t, u.replaceDirect(t.Context(), f.entry, original, "binary", "2.0.1", []byte("2.0.1")))
	plan := PlanUninstall(t.Context(), f.paths)
	testassert.Contains(t, planText(plan), config.Text("install.uninstall_plan_remove", path))
	testassert.Eq(t, testkit.ReadFile(t, path), "")

	anchor, err := fileAnchor(path)
	testassert.NoErr(t, err)
	file, err := fs.OpenExistingLockFile(anchor, path)
	testassert.NoErr(t, err)
	t.Cleanup(func() { file.Close() })
	lock, err := fs.LockExclusive(file)
	testassert.NoErr(t, err)
	if err := ApplyUninstall(t.Context(), plan, io.Discard); err == nil || len(f.bg.stopped) != 0 || len(f.writes) != 0 {
		t.Fatalf("active update: err=%v stopped=%v writes=%v", err, f.bg.stopped, f.writes)
	}
	testassert.NoErr(t, lock.Unlock())
	testassert.NoErr(t, file.Close())
	testassert.Eq(t, testkit.ReadFile(t, path), "")
	testassert.Eq(t, testkit.ReadFile(t, f.entry), "2.0.1")

	code, stdout, _ := commandtest.Capture(func() int { return commandtest.Run(NewUninstallCommand(), "--json", "--yes") })
	testassert.Eq(t, code, 0, stdout)
	var result struct{ Items []uninstallItem }
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &result))
	found := false
	for _, item := range result.Items {
		if item.Path == path && item.Action == "remove" {
			found = true
		}
	}
	testassert.True(t, found, "lock removal missing from JSON")
	assertNotExist(t, path)
	assertNotExist(t, f.entry)
}

func TestUninstallUpdateLockOwnership(t *testing.T) {
	for _, kind := range []string{"changed", "replaced", "nonempty", "link", "foreign", "packaged"} {
		t.Run(kind, func(t *testing.T) {
			f := newUninstallFixture(t)
			path := filepath.Join(f.paths.BinDir, ".kander-update.lock")
			testkit.WriteFile(t, path, "")
			switch kind {
			case "nonempty":
				testkit.WriteFile(t, path, "user data")
			case "link":
				testassert.NoErr(t, os.Rename(path, path+".target"))
				symlinkOrSkip(t, path+".target", path)
			case "foreign":
				f.version = "other 1.0.0"
			case "packaged":
				uninstallPackaged = func() bool { return true }
			}
			plan := PlanUninstall(t.Context(), f.paths)
			switch kind {
			case "changed":
				testkit.WriteFile(t, path, "user data")
			case "replaced":
				testassert.NoErr(t, os.Rename(path, path+".previous"))
				testkit.WriteFile(t, path, "")
			}
			err := ApplyUninstall(t.Context(), plan, io.Discard)
			if kind == "changed" || kind == "replaced" {
				if err == nil || len(f.writes) != 0 {
					t.Fatalf("obsolete plan: err=%v writes=%d", err, len(f.writes))
				}
			} else {
				testassert.NoErr(t, err)
			}
			_, err = os.Lstat(path)
			testassert.NoErr(t, err)
			if kind == "link" {
				assertSymlink(t, path)
				testassert.Eq(t, testkit.ReadFile(t, path+".target"), "")
			}
		})
	}
}
