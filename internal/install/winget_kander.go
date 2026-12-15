package install

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

const (
	WingetPackageStable = "Dualface.Kander"
	WingetPackageBeta   = "Dualface.Kander.Beta"
)

type WingetKander struct {
	Exe       string
	PackageID string
}

var wingetPackageDir = regexp.MustCompile(`(?i)^(Dualface\.Kander(?:\.Beta)?)_[^\\/]+$`)

var wingetPackageRoots = defaultWingetPackageRoots

func defaultWingetPackageRoots() []string {
	if runtime.GOOS != "windows" {
		return nil
	}
	var roots []string
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		roots = append(roots, filepath.Join(local, "Microsoft", "WinGet", "Packages"))
	}
	if programs := os.Getenv("ProgramFiles"); programs != "" {
		roots = append(roots, filepath.Join(programs, "WinGet", "Packages"))
	}
	return roots
}

func HideWingetKanderForTests() {
	wingetPackageRoots = func() []string { return nil }
}

func SetWingetPackageRootsForTest(t testing.TB, roots ...string) {
	t.Helper()
	previous := wingetPackageRoots
	wingetPackageRoots = func() []string { return roots }
	t.Cleanup(func() { wingetPackageRoots = previous })
}

func wingetPackageOf(resolved string) (string, bool) {
	if !strings.EqualFold(filepath.Base(resolved), binaryName()) {
		return "", false
	}
	packageDir := filepath.Dir(resolved)
	match := wingetPackageDir.FindStringSubmatch(filepath.Base(packageDir))
	if match == nil {
		return "", false
	}
	parent := filepath.Dir(packageDir)
	for _, root := range wingetPackageRoots() {
		if sameDirectory(parent, root) {
			return canonicalWingetPackage(match[1]), true
		}
	}
	return "", false
}

func canonicalWingetPackage(id string) string {
	if strings.EqualFold(id, WingetPackageBeta) {
		return WingetPackageBeta
	}
	return WingetPackageStable
}

func sameDirectory(left, right string) bool {
	return sameResolvedFile(left, right) || sameFile(left, right)
}

func FindWingetKander() (WingetKander, bool) {
	if running, err := lookupExecutable(); err == nil {
		resolved, err := filepath.EvalSymlinks(running)
		if err != nil {
			resolved = running
		}
		if id, ok := wingetPackageOf(resolved); ok {
			return WingetKander{Exe: resolved, PackageID: id}, true
		}
	}
	for _, id := range []string{WingetPackageStable, WingetPackageBeta} {
		for _, root := range wingetPackageRoots() {
			if found, ok := wingetKanderIn(root, id); ok {
				return found, true
			}
		}
	}
	return WingetKander{}, false
}

func wingetKanderIn(root, id string) (WingetKander, bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return WingetKander{}, false
	}
	for _, entry := range entries {
		match := wingetPackageDir.FindStringSubmatch(entry.Name())
		if !entry.IsDir() || match == nil || canonicalWingetPackage(match[1]) != id {
			continue
		}
		exe := filepath.Join(root, entry.Name(), binaryName())
		if info, err := os.Lstat(exe); err == nil && info.Mode().IsRegular() {
			return WingetKander{Exe: exe, PackageID: id}, true
		}
	}
	return WingetKander{}, false
}

func wingetInstalled() bool {
	_, ok := FindWingetKander()
	return ok
}

func WingetUninstallCommand(id string) string {
	return "winget uninstall --id " + id
}
