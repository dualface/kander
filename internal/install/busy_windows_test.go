//go:build windows

package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestWriteBinaryOccupiedExecutableRenameAside(t *testing.T) {
	home := setupInstallHome(t)
	dest := filepath.Join(home, ".local", "bin", binaryName())
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(dest), 0o755))
	build := exec.Command("go", "build", "-o", dest, filepath.Join("testdata", "hold.go"))
	if out, err := build.CombinedOutput(); err != nil {
		t.Skipf("go build helper: %v\n%s", err, out)
	}
	old, err := os.ReadFile(dest)
	testassert.NoErr(t, err)
	proc := exec.Command(dest)
	testassert.NoErr(t, proc.Start())
	defer func() {
		_ = proc.Process.Kill()
		_ = proc.Wait()
	}()
	time.Sleep(200 * time.Millisecond)
	testassert.NoErr(t, writeBinary(dest, []byte("new-bytes")))
	got, err := os.ReadFile(dest)
	testassert.False(t, err != nil || string(got) != "new-bytes", "dest=%q err=%v", got, err)
	aside, err := os.ReadFile(dest + ".old")
	testassert.NoErr(t, err, "expected rename-aside file")
	testassert.Eq(t, string(aside), string(old), "aside did not keep the occupied executable")
}
