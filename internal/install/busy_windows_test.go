//go:build windows

package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestWriteBinaryOccupiedExecutableRenameAside(t *testing.T) {
	home := setupInstallHome(t)
	dest := filepath.Join(home, ".local", "bin", binaryName())
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(dest), 0o755))
	build := exec.Command("go", "build", "-o", dest, filepath.Join("testdata", "hold.go"))
	if out, err := build.CombinedOutput(); err != nil {
		t.Skipf("go build helper: %v\n%s", err, out)
	}
	old := testkit.ReadFile(t, dest)
	proc := exec.Command(dest)
	testassert.NoErr(t, proc.Start())
	defer func() {
		_ = proc.Process.Kill()
		_ = proc.Wait()
	}()
	time.Sleep(200 * time.Millisecond)
	testassert.NoErr(t, writeBinary(dest, []byte("new-bytes")))
	testassert.Eq(t, testkit.ReadFile(t, dest), "new-bytes")
	testassert.Eq(t, testkit.ReadFile(t, dest+".old"), old, "aside did not keep the occupied executable")
}
