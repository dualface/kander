package install

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// The WinGet packages of kander: releases go to WingetPackageStable, prereleases to
// WingetPackageBeta (scripts/sync-winget.sh), like the Homebrew formulas kander and kander-beta.
const (
	WingetPackageStable = "Dualface.Kander"
	WingetPackageBeta   = "Dualface.Kander.Beta"
)

// WingetKander is a kander that WinGet installed as a portable package: the executable in the
// package directory <root>\<package ID>_<source ID>\kander.exe. WinGet replaces that file in
// place on an upgrade, so the path stays the global entry across versions.
type WingetKander struct {
	Exe       string
	PackageID string
}

// wingetPackageDir matches the directory WinGet creates for one portable package of kander;
// the suffix after the underscore is the source identifier.
var wingetPackageDir = regexp.MustCompile(`(?i)^(Dualface\.Kander(?:\.Beta)?)_[^\\/]+$`)

// wingetPackageRoots lists the default portable package roots: the user scope below
// %LOCALAPPDATA% and the machine scope below %ProgramFiles%. A root moved with
// portablePackageUserRoot, portablePackageMachineRoot, or `winget install --location` is not
// recognized; such a kander counts as a direct install. Tests replace this.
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

// HideWingetKanderForTests makes this process find no WinGet kander. The TestMain of a package
// whose tests reach the lookup calls it, so no test there sees the WinGet kander of the host.
func HideWingetKanderForTests() {
	wingetPackageRoots = func() []string { return nil }
}

// SetWingetPackageRootsForTest makes the lookup search roots for the rest of t.
func SetWingetPackageRootsForTest(t testing.TB, roots ...string) {
	t.Helper()
	previous := wingetPackageRoots
	wingetPackageRoots = func() []string { return roots }
	t.Cleanup(func() { wingetPackageRoots = previous })
}

// wingetPackageOf reports the WinGet package of the resolved executable path: the file is the
// kander binary in a kander package directory directly below one of the package roots.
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

// canonicalWingetPackage spells a package ID as the manifests do; the directory name may differ
// in case.
func canonicalWingetPackage(id string) string {
	if strings.EqualFold(id, WingetPackageBeta) {
		return WingetPackageBeta
	}
	return WingetPackageStable
}

// sameDirectory reports whether two paths name one directory: the same file, or equal paths
// when one does not exist.
func sameDirectory(left, right string) bool {
	a, errA := os.Stat(left)
	b, errB := os.Stat(right)
	if errA == nil && errB == nil {
		return os.SameFile(a, b)
	}
	return sameFile(left, right)
}

// runningWingetPackage reports the WinGet package of the running binary.
func runningWingetPackage() (string, bool) {
	resolved, err := resolvedExecutable()
	if err != nil {
		return "", false
	}
	return wingetPackageOf(resolved)
}

// FindWingetKander reports the WinGet kander of this host, whatever runs. The running binary
// wins when WinGet installed it; otherwise the package roots are searched, the release package
// before the prerelease one. It only reads file metadata; it never runs a binary it finds, nor
// winget.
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

// wingetKanderIn returns the kander binary of package id below root, if one is installed there.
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

// wingetInstalled reports a WinGet kander on this host: the installer then never copies a
// binary, because the WinGet kander is the global entry.
func wingetInstalled() bool {
	_, ok := FindWingetKander()
	return ok
}

// wingetPackageMatchesChannel reports whether package id publishes channel.
func wingetPackageMatchesChannel(id string, channel updateChannel) bool {
	switch channel {
	case channelRelease:
		return id == WingetPackageStable
	case channelPrerelease:
		return id == WingetPackageBeta
	default:
		return false
	}
}

// WingetUpgradeCommand is the command that upgrades the WinGet kander of package id.
func WingetUpgradeCommand(id string) string {
	return "winget upgrade --id " + id
}

// WingetUninstallCommand is the command that removes the WinGet kander of package id.
func WingetUninstallCommand(id string) string {
	return "winget uninstall --id " + id
}
