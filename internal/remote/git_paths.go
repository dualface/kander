package remote

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func gitPathArgs(query ...string) []string {
	return append([]string{"rev-parse", "--no-flags", "--path-format=absolute"}, query...)
}

func gitCommonDir(ctx context.Context, run gitRunner, dir string) (string, error) {
	path, err := run(ctx, dir, gitPathArgs("--git-common-dir")...)
	if err != nil {
		return "", err
	}
	return canonicalGitCommonDir(dir, path)
}

func canonicalGitCommonDir(dir, path string) (string, error) {
	abs, err := absoluteGitPath(dir, path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func GitAdminPath(ctx context.Context, run gitRunner, dir, name string) (string, error) {
	path, err := run(ctx, dir, gitPathArgs("--git-path", name)...)
	if err != nil {
		return "", err
	}
	return absoluteGitPath(dir, path)
}

func absoluteGitPath(dir, path string) (string, error) {
	if strings.TrimSpace(path) == "" || strings.HasPrefix(path, "--") || strings.ContainsAny(path, "\r\n\x00") {
		return "", fmt.Errorf("git rev-parse: %w", os.ErrInvalid)
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	if filepath.VolumeName(path) != "" || os.IsPathSeparator(path[0]) {
		return "", fmt.Errorf("git rev-parse: %w", os.ErrInvalid)
	}
	if strings.HasPrefix(filepath.ToSlash(path), "../") {
		var err error
		dir, err = filepath.EvalSymlinks(dir)
		if err != nil {
			return "", err
		}
	}
	return filepath.Abs(filepath.Join(dir, path))
}
