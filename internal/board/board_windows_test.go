//go:build windows

package board

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestJournalPartitionsRejectWindowsJunction(t *testing.T) {
	for _, partition := range []string{"pending", "committed"} {
		t.Run(partition, func(t *testing.T) {
			root := tempBoard(t)
			testassert.NoErr(t, ensureControl(root))
			path := control(root, "operations", partition)
			testassert.NoErr(t, os.Remove(path))
			outside := t.TempDir()
			if output, err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", path, outside).CombinedOutput(); err != nil {
				t.Fatalf("create junction: %v %s", err, output)
			}
			testassert.Err(t, testassert.ErrOf(Scan(root)), "scan followed junction")
			testassert.Err(t, testassert.ErrOf(MigrateCards(root, InitOptions{})), "init followed junction")
			testassert.NoErr(t, testassert.ErrOf(os.Lstat(path)), "junction evidence removed")
		})
	}
}

func TestMigrationRejectsWindowsStagingJunction(t *testing.T) {
	root := tempBoard(t)
	r := migrationRecord(t, root)
	parent := control(root, "migrations", r.ID)
	testassert.NoErr(t, os.Mkdir(parent, 0700))
	outside := t.TempDir()
	marker := filepath.Join(outside, "spec.md")
	testassert.NoErr(t, os.WriteFile(marker, []byte("outside"), 0600))
	stage := filepath.Join(parent, filepath.Base(r.Migrations[0].To))
	if output, err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", stage, outside).CombinedOutput(); err != nil {
		t.Fatalf("create junction: %v %s", err, output)
	}
	testassert.Err(t, testassert.ErrOf(MigrateCards(root, InitOptions{})), "migration followed junction")
	data, err := os.ReadFile(marker)
	testassert.False(t, err != nil || string(data) != "outside", "junction target changed")
	testassert.NoErr(t, testassert.ErrOf(os.Lstat(stage)), "junction removed")
}

func TestMigrationWindowsLinkPathCase(t *testing.T) {
	root := linkMigrationFixture(t)
	path := filepath.Join(root, "backlog", linkA+".md")
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	body := strings.ReplaceAll(string(data), "../done/", "../DONE/")
	testassert.NoErr(t, os.WriteFile(path, []byte(body), 0600))
	testassert.NoErr(t, testassert.ErrOf(MigrateCards(root, InitOptions{})))
	assertLinkTargets(t, root)
}
