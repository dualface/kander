package issue

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
)

func CacheRoot(root string) string {
	return filepath.Join(root, ".kander", "caches")
}

func EnsureCacheDir(root string, parts ...string) (string, error) {
	return EnsurePrivateDataDir(root, append([]string{"caches"}, parts...)...)
}

func EnsurePrivateDataDir(root string, parts ...string) (string, error) {
	path, err := PrivateDataPath(root, parts...)
	if err != nil {
		return "", err
	}
	if err := fs.EnsurePrivateDirectory(root, path, true); err != nil {
		return "", err
	}
	return path, nil
}

func PrivateDataPath(root string, parts ...string) (string, error) {
	path := filepath.Join(root, ".kander")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || part != filepath.Base(part) || strings.ContainsAny(part, `/\`) {
			return "", fmt.Errorf("invalid private data path: %s", path)
		}
		path = filepath.Join(path, part)
	}
	return path, nil
}
