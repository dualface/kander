package fs

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func absolutePath(path string) (string, error) {
	if path == "" {
		return "", failClosed("abs", path, "empty path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", wrap("abs", path, err)
	}
	return abs, nil
}

func pathAnchor(abs string) (string, error) {
	vol := filepath.VolumeName(abs)
	if runtime.GOOS == "windows" {
		if vol == "" {
			return "", failClosed("anchor", abs, "protected path has no absolute anchor")
		}
		return vol + `\`, nil
	}
	if !strings.HasPrefix(abs, string(os.PathSeparator)) {
		return "", failClosed("anchor", abs, "protected path has no absolute anchor")
	}
	return string(os.PathSeparator), nil
}

func relativeParts(root, path string) (rootAbs, candidate string, parts []string, err error) {
	rootAbs, err = absolutePath(root)
	if err != nil {
		return "", "", nil, err
	}
	if filepath.IsAbs(path) {
		candidate, err = absolutePath(path)
	} else {
		candidate, err = absolutePath(filepath.Join(rootAbs, path))
	}
	if err != nil {
		return "", "", nil, err
	}
	if !lexicalInside(rootAbs, candidate) {
		return "", "", nil, failClosed("rel", candidate, "path escapes protected root")
	}
	rel, err := filepath.Rel(rootAbs, candidate)
	if err != nil {
		return "", "", nil, failClosed("rel", candidate, "path escapes protected root")
	}
	if rel == "." || rel == "" {
		return rootAbs, candidate, nil, nil
	}
	cleaned := filepath.Clean(rel)
	if strings.HasPrefix(cleaned, "..") {
		return "", "", nil, failClosed("rel", candidate, "path escapes protected root")
	}
	if trimmed := strings.Trim(cleaned, string(os.PathSeparator)); trimmed != "" {
		for part := range strings.SplitSeq(trimmed, string(os.PathSeparator)) {
			if part == "" || part == "." || part == ".." {
				return "", "", nil, failClosed("rel", candidate, "invalid protected path")
			}
			parts = append(parts, part)
		}
	}
	return rootAbs, candidate, parts, nil
}

func lexicalInside(root, candidate string) bool {
	root = filepath.Clean(root)
	candidate = filepath.Clean(candidate)
	sep := string(os.PathSeparator)
	if runtime.GOOS == "windows" {
		root = strings.ToLower(root)
		candidate = strings.ToLower(candidate)
	}
	if candidate == root {
		return true
	}
	if !strings.HasSuffix(root, sep) {
		root += sep
	}
	return strings.HasPrefix(candidate+sep, root)
}

func validateComponent(name, path string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`+"\x00") || (runtime.GOOS == "windows" && strings.Contains(name, ":")) {
		return failClosed("component", path, "invalid protected path component")
	}
	return nil
}
