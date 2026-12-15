package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
)

type pathCheck struct {
	Current string
	Found   string
	Matches bool
	Err     error
}

// inspectPath compares file identities, following links for this read-only check.
// It never executes a candidate or treats equal binary contents as identity.
func inspectPath(current string) pathCheck {
	check := pathCheck{Current: current}
	if current == "" {
		var err error
		current, err = lookupExecutable()
		check.Current, check.Err = current, err
		if err != nil {
			return check
		}
	}
	currentInfo, err := os.Stat(current)
	if err != nil {
		check.Err = err
		return check
	}
	check.Found, check.Err = firstPathBinary(os.Getenv("PATH"), pathNames())
	if check.Err != nil || check.Found == "" {
		return check
	}
	foundInfo, err := os.Stat(check.Found)
	check.Err = err
	check.Matches = err == nil && os.SameFile(currentInfo, foundInfo)
	return check
}

func pathNames() []string {
	if runtime.GOOS != "windows" {
		return []string{"kander"}
	}
	ext := os.Getenv("PATHEXT")
	if ext == "" {
		ext = ".COM;.EXE;.BAT;.CMD"
	}
	var names []string
	for suffix := range strings.SplitSeq(ext, ";") {
		if strings.HasPrefix(suffix, ".") && !strings.ContainsAny(suffix, `/\`) {
			names = append(names, "kander"+strings.ToLower(suffix))
		}
	}
	return names
}

// walkPathCandidates iterates over executable regular files matching names across pathList,
// excluding Windows' implicit current-directory lookup. When stopOnErr is true, filepath.Abs
// and non-ENOENT os.Stat errors abort the walk.
func walkPathCandidates(pathList string, names []string, stopOnErr bool, visit func(candidate string, info os.FileInfo) (bool, error)) error {
	if pathList == "" {
		return nil
	}
	for _, dir := range filepath.SplitList(pathList) {
		if dir == "" {
			if runtime.GOOS == "windows" {
				continue
			}
			dir = "."
		}
		for _, name := range names {
			candidate, err := filepath.Abs(filepath.Join(dir, name))
			if err != nil {
				if stopOnErr {
					return err
				}
				continue
			}
			info, err := os.Stat(candidate)
			if err != nil {
				if stopOnErr && !os.IsNotExist(err) {
					return err
				}
				continue
			}
			if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode()&0o111 == 0) {
				continue
			}
			stop, err := visit(candidate, info)
			if err != nil || stop {
				return err
			}
		}
	}
	return nil
}

// firstPathBinary searches PATH only, excluding Windows' implicit current-directory
// lookup. Unknown inspection failures stop the search instead of claiming a match.
func firstPathBinary(path string, names []string) (string, error) {
	var found string
	err := walkPathCandidates(path, names, true, func(candidate string, _ os.FileInfo) (bool, error) {
		if runtime.GOOS != "windows" {
			if _, err := exec.LookPath(candidate); err != nil {
				return true, err
			}
		}
		found = candidate
		return true, nil
	})
	return found, err
}

// PathKanderBinary is one distinct kander executable reachable through PATH.
type PathKanderBinary struct {
	Path     string // absolute path as found in a PATH directory
	Resolved string // symlink-resolved path when known
	Version  string // version reported by `kander version`, "" when probing failed
	Brew     bool   // managed by Homebrew (resolves into a Cellar path)
}

// pathKanderVersion runs `kander version` for one candidate and returns the raw version
// string; tests replace it to avoid executing binaries.
var pathKanderVersion = probeKanderVersion

// PathKanderBinaries lists every distinct kander executable reachable through PATH,
// deduplicated by file identity, in PATH precedence order. Version probing failures
// leave Version empty instead of dropping the entry.
func PathKanderBinaries() []PathKanderBinary {
	return pathKanderBinaries(os.Getenv("PATH"), true)
}

// PathKanderExecutables is PathKanderBinaries for pathList without the version probe: no
// candidate is executed, and Version stays empty.
func PathKanderExecutables(pathList string) []PathKanderBinary {
	return pathKanderBinaries(pathList, false)
}

func pathKanderBinaries(pathList string, probe bool) []PathKanderBinary {
	var binaries []PathKanderBinary
	seen := make([]os.FileInfo, 0, 8)
	_ = walkPathCandidates(pathList, pathNames(), false, func(candidate string, info os.FileInfo) (bool, error) {
		if slices.ContainsFunc(seen, func(kept os.FileInfo) bool { return os.SameFile(info, kept) }) {
			return false, nil
		}
		seen = append(seen, info)
		resolved, resErr := filepath.EvalSymlinks(candidate)
		if resErr != nil {
			resolved = candidate
		}
		binary := PathKanderBinary{Path: candidate, Resolved: resolved, Brew: isBrewManaged(resolved)}
		if probe {
			binary.Version = pathKanderVersion(candidate)
		}
		binaries = append(binaries, binary)
		return false, nil
	})
	return binaries
}

const (
	// BrewFormulaStable is the Homebrew formula name for stable releases.
	BrewFormulaStable = "kander"
	// BrewFormulaBeta is the Homebrew formula name for v2 prereleases.
	BrewFormulaBeta = "kander-beta"
)

// isBrewManaged reports whether the resolved binary lives in a Homebrew Cellar,
// which covers cellar symlinks and direct cellar paths on macOS and Linux.
func isBrewManaged(resolved string) bool {
	return strings.Contains(filepath.ToSlash(resolved), "/Cellar/")
}

// BrewFormulaName returns the Homebrew formula name inferred from a resolved
// binary path inside a Cellar: "kander-beta" for .../Cellar/kander-beta/...,
// "kander" for .../Cellar/kander/... or any other Cellar name or path.
func BrewFormulaName(resolved string) string {
	slash := filepath.ToSlash(resolved)
	if idx := strings.LastIndex(slash, "/Cellar/"); idx >= 0 {
		if name, _, ok := strings.Cut(slash[idx+len("/Cellar/"):], "/"); ok && name == BrewFormulaBeta {
			return BrewFormulaBeta
		}
	}
	return BrewFormulaStable
}

// probeKanderVersion runs `kander version` with a short deadline and returns the
// reported version, e.g. "1.2.3"; empty when the binary cannot report one.
func probeKanderVersion(path string) string {
	line, err := probeVersionLine(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(line, "kander"))
}

// RemoveKanderBinary deletes one non-directory executable through the anchored fs layer.
// Deleting the running binary fails on Windows; the caller reports the error.
func RemoveKanderBinary(path string) error {
	anchor, err := fileAnchor(path)
	if err != nil {
		return err
	}
	removed, err := fs.RemoveNonDirectoryIfExists(anchor, path)
	if err != nil {
		return err
	}
	if !removed {
		return os.ErrNotExist
	}
	return nil
}
