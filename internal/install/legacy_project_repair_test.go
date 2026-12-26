package install

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/rules"
)

func seedOfficialRuleFiles(t *testing.T, rulesDir string, count int) []string {
	t.Helper()
	names := rules.Names()
	testassert.True(t, len(names) >= count, "need at least %d official rule names, got %d", count, len(names))
	paths := make([]string, 0, count)
	for i := range count {
		name := names[i]
		p := filepath.Join(rulesDir, filepath.FromSlash(name))
		testkit.WriteFile(t, p, mustRuleFile(t, name))
		paths = append(paths, p)
	}
	return paths
}

func TestRepairLegacyProjectInstallRemovalFailureNotReportedAsKept(t *testing.T) {
	projectRoot := t.TempDir()
	rulesDir := filepath.Join(projectRoot, ".kander", "rules")
	seeded := seedOfficialRuleFiles(t, rulesDir, 1)
	target := seeded[0]
	original := testkit.ReadFile(t, target)

	plan := InspectLegacyProjectInstall(projectRoot)
	var planned bool
	for _, item := range plan.Items {
		if item.Path == target {
			testassert.Eq(t, item.Action, UninstallRemove)
			testassert.True(t, item.verifiedDigest != "")
			planned = true
		}
	}
	testassert.True(t, planned)

	savedRemove := removeEntry
	t.Cleanup(func() { removeEntry = savedRemove })
	denied := errors.New("removal denied")
	removeEntry = func(root, path string) (bool, error) {
		if path == target {
			return false, denied
		}
		return savedRemove(root, path)
	}

	repair, err := RepairLegacyProjectInstall(plan)
	testassert.True(t, errors.Is(err, denied), "expected removal error, got %v", err)
	testassert.Contains(t, err.Error(), target)
	testassert.False(t, slices.Contains(repair.Removed, target))
	for _, item := range repair.Kept {
		testassert.False(t, item.Path == target, "unexpected kept entry for removal failure: %+v", item)
	}
	testassert.Eq(t, testkit.ReadFile(t, target), original)
}

func TestRepairLegacyProjectInstallTypeChangeAndMissingPaths(t *testing.T) {
	projectRoot := t.TempDir()
	rulesDir := filepath.Join(projectRoot, ".kander", "rules")
	seeded := seedOfficialRuleFiles(t, rulesDir, 3)
	dirReplaced := seeded[0]
	missingVerified := seeded[1]
	symlinkReplaced := seeded[2]
	missingState := filepath.Join(rulesDir, stateFileName)
	testkit.WriteFile(t, missingState, "{}\n")

	plan := InspectLegacyProjectInstall(projectRoot)

	testassert.NoErr(t, os.Remove(dirReplaced))
	testassert.NoErr(t, os.Mkdir(dirReplaced, 0o755))
	testassert.NoErr(t, os.Remove(missingVerified))
	testassert.NoErr(t, os.Remove(missingState))

	if runtime.GOOS != "windows" {
		outside := filepath.Join(t.TempDir(), "external.md")
		testkit.WriteFile(t, outside, "external\n")
		testassert.NoErr(t, os.Remove(symlinkReplaced))
		mustSymlink(t, outside, symlinkReplaced)
	} else {
		testkit.WriteFile(t, symlinkReplaced, "modified on windows\n")
	}

	repair, err := RepairLegacyProjectInstall(plan)
	testassert.NoErr(t, err)
	testassert.Len(t, repair.Removed, 0)

	keptByPath := map[string]UninstallItem{}
	for _, item := range repair.Kept {
		keptByPath[item.Path] = item
	}
	wantReason := config.Text("install.uninstall_not_kander_file")
	for _, keptPath := range []string{dirReplaced, symlinkReplaced} {
		item, ok := keptByPath[keptPath]
		testassert.True(t, ok, "expected %s in Kept: %+v", keptPath, repair.Kept)
		testassert.Eq(t, item.Action, UninstallKeep)
		testassert.Eq(t, item.Reason, wantReason)
	}
	for _, absentPath := range []string{missingVerified, missingState} {
		_, kept := keptByPath[absentPath]
		testassert.False(t, kept, "missing path %s reported in Kept", absentPath)
		testassert.False(t, slices.Contains(repair.Removed, absentPath), "missing path %s reported in Removed", absentPath)
	}
	info, statErr := os.Lstat(dirReplaced)
	testassert.NoErr(t, statErr)
	testassert.True(t, info.IsDir())
	_, statErr = os.Lstat(symlinkReplaced)
	testassert.NoErr(t, statErr)
}

func TestRepairLegacyProjectInstallMixedBatchClassification(t *testing.T) {
	projectRoot := t.TempDir()
	rulesDir := filepath.Join(projectRoot, ".kander", "rules")
	seeded := seedOfficialRuleFiles(t, rulesDir, 5)
	normalVerified := seeded[0]
	missingVerified := seeded[1]
	modifiedVerified := seeded[2]
	typeChangedVerified := seeded[3]
	failedVerified := seeded[4]
	failedContent := testkit.ReadFile(t, failedVerified)

	normalState := filepath.Join(rulesDir, stateFileName)
	missingState := filepath.Join(rulesDir, startupStateFileName)
	userFile := filepath.Join(rulesDir, "custom.md")
	testkit.WriteFile(t, normalState, "{}\n")
	testkit.WriteFile(t, missingState, "{}\n")
	testkit.WriteFile(t, userFile, "keep me\n")

	plan := InspectLegacyProjectInstall(projectRoot)

	testassert.NoErr(t, os.Remove(missingVerified))
	testassert.NoErr(t, os.Remove(missingState))
	testkit.WriteFile(t, modifiedVerified, "edited after plan\n")
	testassert.NoErr(t, os.Remove(typeChangedVerified))
	testassert.NoErr(t, os.Mkdir(typeChangedVerified, 0o755))

	savedRemove := removeEntry
	t.Cleanup(func() { removeEntry = savedRemove })
	denied := errors.New("unlink blocked")
	removeEntry = func(root, path string) (bool, error) {
		if path == failedVerified {
			return false, denied
		}
		return savedRemove(root, path)
	}

	repair, err := RepairLegacyProjectInstall(plan)
	testassert.True(t, errors.Is(err, denied), "expected removal error, got %v", err)
	testassert.Contains(t, err.Error(), failedVerified)

	slices.Sort(repair.Removed)
	wantRemoved := []string{normalState, normalVerified}
	slices.Sort(wantRemoved)
	testassert.DeepEq(t, repair.Removed, wantRemoved)

	keptByPath := map[string]UninstallItem{}
	for _, item := range repair.Kept {
		keptByPath[item.Path] = item
	}
	testassert.Len(t, repair.Kept, 2)
	wantReason := config.Text("install.uninstall_not_kander_file")
	for _, keptPath := range []string{modifiedVerified, typeChangedVerified} {
		item, ok := keptByPath[keptPath]
		testassert.True(t, ok, "expected %s in Kept: %+v", keptPath, repair.Kept)
		testassert.Eq(t, item.Action, UninstallKeep)
		testassert.Eq(t, item.Reason, wantReason)
	}
	for _, notKept := range []string{normalVerified, normalState, missingVerified, missingState, failedVerified} {
		_, ok := keptByPath[notKept]
		testassert.False(t, ok, "unexpected %s in Kept", notKept)
	}

	assertNotExist(t, normalVerified, "normal verified rule should be removed")
	assertNotExist(t, normalState, "normal state file should be removed")
	testassert.Eq(t, testkit.ReadFile(t, modifiedVerified), "edited after plan\n")
	testassert.Eq(t, testkit.ReadFile(t, failedVerified), failedContent)
	testassert.Eq(t, testkit.ReadFile(t, userFile), "keep me\n")
	info, statErr := os.Lstat(typeChangedVerified)
	testassert.NoErr(t, statErr)
	testassert.True(t, info.IsDir())
}

func TestApplyUninstallItemsMixedCountsAndOutput(t *testing.T) {
	dir := t.TempDir()
	normalRule := filepath.Join(dir, "normal.md")
	missingRule := filepath.Join(dir, "missing.md")
	modifiedRule := filepath.Join(dir, "modified.md")
	failedRule := filepath.Join(dir, "failed.md")
	nonRuleFile := filepath.Join(dir, "plain.txt")
	missingNonRule := filepath.Join(dir, "gone.txt")

	testkit.WriteFile(t, normalRule, "v1")
	testkit.WriteFile(t, modifiedRule, "v1")
	testkit.WriteFile(t, failedRule, "v1")
	testkit.WriteFile(t, nonRuleFile, "plain")

	items := []UninstallItem{
		{Action: UninstallRemove, Path: normalRule, rules: true, verifiedDigest: fileHash([]byte("v1"))},
		{Action: UninstallRemove, Path: missingRule, rules: true, verifiedDigest: fileHash([]byte("v1"))},
		{Action: UninstallRemove, Path: modifiedRule, rules: true, verifiedDigest: fileHash([]byte("v1"))},
		{Action: UninstallRemove, Path: failedRule, rules: true, verifiedDigest: fileHash([]byte("v1"))},
		{Action: UninstallRemove, Path: nonRuleFile},
		{Action: UninstallRemove, Path: missingNonRule},
	}

	testkit.WriteFile(t, modifiedRule, "v2")

	savedRemove := removeEntry
	t.Cleanup(func() { removeEntry = savedRemove })
	denied := errors.New("permission denied")
	removeEntry = func(root, path string) (bool, error) {
		if path == failedRule {
			return false, denied
		}
		return savedRemove(root, path)
	}

	var out strings.Builder
	applied, err := applyUninstallItems(items, &out)
	testassert.True(t, errors.Is(err, denied), "expected error, got %v", err)
	testassert.Contains(t, err.Error(), failedRule)
	testassert.Eq(t, applied.removedRules, 1)
	testassert.DeepEq(t, applied.changed, []string{normalRule, nonRuleFile})
	testassert.Len(t, applied.kept, 1)
	testassert.Eq(t, applied.kept[0].Path, modifiedRule)
	testassert.Eq(t, applied.kept[0].Action, UninstallKeep)
	testassert.Eq(t, applied.kept[0].Reason, config.Text("install.uninstall_not_kander_file"))

	output := out.String()
	testassert.Contains(t, output, config.Text("install.uninstall_removed", nonRuleFile))
	testassert.False(t, strings.Contains(output, missingNonRule), "missing non-rule printed in output: %s", output)
	testassert.False(t, strings.Contains(output, failedRule), "failed rule printed in output: %s", output)
	assertNotExist(t, normalRule, "normal rule should be removed")
	assertNotExist(t, nonRuleFile, "plain file should be removed")
	testassert.Eq(t, testkit.ReadFile(t, modifiedRule), "v2")
	testassert.Eq(t, testkit.ReadFile(t, failedRule), "v1")
}
