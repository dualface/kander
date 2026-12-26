package servicecmd

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

// homebrewHost lays a Homebrew prefix with a kander-beta Cellar binary and its bin link out in a
// temporary directory, names it with HOMEBREW_PREFIX, and lets the service definition take the
// real global entry. It returns the link.
func homebrewHost(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Homebrew links are POSIX")
	}
	prefix := t.TempDir()
	cellar := filepath.Join(prefix, "Cellar", install.BrewFormulaBeta, "2.0.0-beta.4", "bin")
	if err := os.MkdirAll(cellar, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cellar, "kander"), []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(prefix, "bin", "kander")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "Cellar", install.BrewFormulaBeta, "2.0.0-beta.4", "bin", "kander"), link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOMEBREW_PREFIX", prefix)
	globalEntry = install.GlobalEntry
	return link
}

// copiedEntry writes the entry kander install copies into ~/.local/bin and puts it first on PATH.
func copiedEntry(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	entry := filepath.Join(home, ".local", "bin", "kander")
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(entry))
	return entry
}

func workerUnit(t *testing.T, h *workerHost) string {
	t.Helper()
	unit, err := os.ReadFile(filepath.Join(h.unitDir, "kander-worker.service"))
	if err != nil {
		t.Fatal(err)
	}
	return string(unit)
}

// On a host with a Homebrew kander the worker service starts the Homebrew link, even when the
// copied entry comes first on PATH.
func TestInstallWorkerStartsTheHomebrewKander(t *testing.T) {
	h := newWorkerHost(t)
	copied := copiedEntry(t)
	link := homebrewHost(t)
	result, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{})
	if err != nil || result.Executable != link {
		t.Fatalf("install: %+v %v", result, err)
	}
	if unit := workerUnit(t, h); !strings.Contains(unit, link) || strings.Contains(unit, copied) {
		t.Fatalf("unit:\n%s", unit)
	}
}

// A definition an earlier install wrote for the copied entry is rewritten for the Homebrew link,
// and the running service restarts.
func TestInstallWorkerMovesAnExistingDefinitionToHomebrew(t *testing.T) {
	h := newWorkerHost(t)
	copied := copiedEntry(t)
	globalEntry = func() (string, error) { return copied, nil }
	if result, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{}); err != nil || !result.Changed {
		t.Fatalf("first install: %+v %v", result, err)
	}
	h.commands()
	link := homebrewHost(t)
	result, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{})
	if err != nil || !result.Changed || !result.Restarted || result.Executable != link {
		t.Fatalf("install with Homebrew: %+v %v", result, err)
	}
	if unit := workerUnit(t, h); !strings.Contains(unit, link) || strings.Contains(unit, copied) {
		t.Fatalf("unit:\n%s", unit)
	}
	if got := h.commands(); !slices.Contains(got, "systemctl --user restart kander-worker.service") {
		t.Fatalf("commands %q", got)
	}
}
