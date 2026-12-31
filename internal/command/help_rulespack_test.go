package command

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/dualface/kander/v2/rules"
)

func TestNotifyContractUsesActiveRulesPackageHashes(t *testing.T) {
	home := testkit.IsolatedHome(t)
	rulesDir := filepath.Join(home, ".agents", "kander")
	contractFile := rules.ContractFile("show")
	pkgContent := []byte("# Updated show contract from rules package\n")
	pkgHash := rulespack.SHA256Hex(pkgContent)

	testkit.WriteFile(t, filepath.Join(rulesDir, filepath.FromSlash(contractFile)), string(pkgContent))
	vf := rulespack.VersionFile{
		Schema:           rulespack.SchemaVersion,
		RulesVersion:     "2.1.0",
		Revision:         1,
		MinKanderVersion: "2.1.0",
		PackageSHA256:    strings.Repeat("a", 64),
		Files:            map[string]string{contractFile: pkgHash},
	}
	vfBytes, err := json.Marshal(vf)
	testassert.NoErr(t, err)
	stateBytes, err := json.Marshal(map[string]any{
		"kander_version": "2.1.0",
		"files":          vf.Files,
	})
	testassert.NoErr(t, err)
	testkit.WriteFile(t, filepath.Join(rulesDir, rulespack.VersionFileName), string(vfBytes))
	testkit.WriteFile(t, filepath.Join(rulesDir, rulespack.StateFileName), string(stateBytes))

	prevVersion := version.Version
	version.Version = "2.1.0"
	t.Cleanup(func() { version.Version = prevVersion })

	t.Cleanup(current.reset)

	captureNotices := func() []Notice {
		current.reset()
		current.mu.Lock()
		current.json = true
		current.mu.Unlock()
		notifyContract(contractFile)
		current.mu.Lock()
		defer current.mu.Unlock()
		return append([]Notice(nil), current.notices...)
	}

	t.Run("unmodified package contract produces no contract_outdated", func(t *testing.T) {
		notices := captureNotices()
		testassert.Len(t, notices, 0, "unexpected notices: %+v", notices)
	})

	t.Run("locally modified package contract emits contract_outdated", func(t *testing.T) {
		testkit.WriteFile(t, filepath.Join(rulesDir, filepath.FromSlash(contractFile)), "# User edited\n")
		notices := captureNotices()
		testassert.Len(t, notices, 1)
		testassert.Eq(t, notices[0].Code, "contract_outdated")
	})

	t.Run("inapplicable version falls back to embedded comparison", func(t *testing.T) {
		testkit.WriteFile(t, filepath.Join(rulesDir, filepath.FromSlash(contractFile)), string(pkgContent))
		version.Version = "2.2.0"
		notices := captureNotices()
		testassert.Len(t, notices, 1)
		testassert.Eq(t, notices[0].Code, "contract_outdated")
	})

	t.Run("missing contract listed in active rules package suggests kander update", func(t *testing.T) {
		version.Version = "2.1.0"
		testassert.NoErr(t, os.Remove(filepath.Join(rulesDir, filepath.FromSlash(contractFile))))
		notices := captureNotices()
		testassert.Len(t, notices, 1)
		testassert.Eq(t, notices[0].Code, "contract_missing")
		testassert.Contains(t, notices[0].Message, "kander update")
		testassert.NotContains(t, notices[0].Message, "kander doctor")
	})

	t.Run("missing contract when rules package inactive still suggests kander doctor", func(t *testing.T) {
		version.Version = "2.2.0"
		notices := captureNotices()
		testassert.Len(t, notices, 1)
		testassert.Eq(t, notices[0].Code, "contract_missing")
		testassert.Contains(t, notices[0].Message, "kander doctor")
		testassert.NotContains(t, notices[0].Message, "kander update")
	})
}
