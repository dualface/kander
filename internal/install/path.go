package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

type pathCheck struct {
	Current string
	Found   string
	Matches bool
	Err     error
}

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

type PathKanderBinary struct {
	Path     string
	Resolved string
	Version  string
	Brew     bool
}

var pathKanderVersion = probeKanderVersion

func PathKanderBinaries() []PathKanderBinary {
	return pathKanderBinaries(os.Getenv("PATH"), true)
}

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
	BrewFormulaStable = "kander"
	BrewFormulaBeta   = "kander-beta"
)

func isBrewManaged(resolved string) bool {
	return strings.Contains(filepath.ToSlash(resolved), "/Cellar/")
}

func BrewFormulaName(resolved string) string {
	slash := filepath.ToSlash(resolved)
	if idx := strings.LastIndex(slash, "/Cellar/"); idx >= 0 {
		if name, _, ok := strings.Cut(slash[idx+len("/Cellar/"):], "/"); ok && name == BrewFormulaBeta {
			return BrewFormulaBeta
		}
	}
	return BrewFormulaStable
}

func probeKanderVersion(path string) string {
	line, err := probeVersionLine(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(line, "kander"))
}

func RemoveKanderBinary(path string) error {
	removed, err := removeAnchored(path)
	if err != nil {
		return err
	}
	if !removed {
		return os.ErrNotExist
	}
	return nil
}
