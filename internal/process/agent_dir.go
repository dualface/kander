package process

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
)

func Packaged() bool { return detectPackaged() }

func PackageFamilyName() (string, bool) { return detectPackageFamilyName() }

func PackageFullName() (string, bool) { return detectPackageFullName() }

func PackagedAgentDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(home) {
		return "", os.ErrInvalid
	}
	share := filepath.Join(home, ".local", "share", "kander")
	if err := fs.EnsureInheritedDirectoryPath(share); err != nil {
		return "", err
	}
	dir := filepath.Join(share, "agent-tmp")
	if err := fs.EnsurePrivateDirectory(share, dir, true); err != nil {
		return "", err
	}
	return dir, nil
}

func CreateChildTempDir(prefix string) (string, error) {
	if !Packaged() {
		return os.MkdirTemp("", prefix)
	}
	if strings.ContainsAny(prefix, `/\\`) {
		return "", os.ErrInvalid
	}
	root, err := PackagedAgentDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, prefix+rand.Text())
	if err := fs.CreatePrivateDirectory(root, dir); err != nil {
		return "", err
	}
	return dir, nil
}
