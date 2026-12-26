package install

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestRetiredPolicyAndEventsContractsAreCleanedUp(t *testing.T) {
	for _, name := range []string{"snippets/commands/policy.md", "snippets/commands/events.md"} {
		for _, edited := range []bool{false, true} {
			content := "official " + name
			original := retiredOfficialHashes[name]
			retiredOfficialHashes[name] = append(original[:len(original):len(original)], fileHash([]byte(content)))
			t.Cleanup(func() { retiredOfficialHashes[name] = original })
			if edited {
				content += " edited"
			}
			paths := config.InstallPaths{RulesDir: t.TempDir()}
			path := filepath.Join(paths.RulesDir, name)
			testkit.WriteFile(t, path, content)

			want := UninstallRemove
			if edited {
				want = UninstallKeep
			}
			items, _ := planRulesDirRemoval(paths.RulesDir)
			found := false
			for _, item := range items {
				if item.Path == path {
					found = true
					testassert.Eq(t, item.Action, want, "%s edited=%v", name, edited)
				}
			}
			testassert.True(t, found, "uninstall does not plan %s", name)

			_, err := RepairRules(paths)
			testassert.NoErr(t, err)
			_, err = os.Stat(path)
			testassert.Eq(t, os.IsNotExist(err), !edited, "upgrade of %s edited=%v", name, edited)
		}
	}
}
