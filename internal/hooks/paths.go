package hooks

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

const (
	// HooksDirName is the directory name under the share dir or server data dir
	// holding declarative Schema v1 hook definition files (<name>.json).
	HooksDirName = "hooks"

	defDirPlaceholder  = "{def_dir}"
	defDirPrefix       = "{def_dir}/"
	maxSecretFileBytes = 64 * 1024
)

// UserHooksDir resolves the workstation user's hooks directory
// (<global share dir>/hooks). Tests may replace it to isolate from the host
// share directory.
var UserHooksDir = DefaultUserHooksDir

// DefaultUserHooksDir returns <global share dir>/hooks, mirroring the global
// agent definitions directory layout.
func DefaultUserHooksDir() (string, error) {
	global, err := config.GlobalInstallPaths()
	if err != nil {
		return "", err
	}
	return filepath.Join(global.ShareDir, HooksDirName), nil
}

// NormalizeServerKey normalizes a server key or URL for consistent storage in
// dispatch.sqlite and matching against match.servers.
func NormalizeServerKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == "local" {
		return s
	}
	u, err := url.Parse(strings.TrimRight(s, "/"))
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		u.Scheme = strings.ToLower(u.Scheme)
		u.Host = strings.ToLower(u.Host)
		u.Path = strings.TrimRight(u.Path, "/")
		u.RawQuery = ""
		u.Fragment = ""
		return u.String()
	}
	return strings.TrimRight(s, "/")
}

// ExpandHookDefDirPath expands a hook path starting with "{def_dir}/" against
// defDir using config.ExpandDefDirPath and wraps any error with hook-specific
// wording so agent-definition terminology never leaks to callers.
func ExpandHookDefDirPath(defDir, raw string) (string, error) {
	cleaned, err := config.ExpandDefDirPath(defDir, raw)
	if err != nil {
		msg := err.Error()
		msg = strings.ReplaceAll(msg, "agent definition directory", "hook definition directory")
		msg = strings.ReplaceAll(msg, "built-in agent definitions", "hook definitions without a definition directory")
		msg = strings.ReplaceAll(msg, "executable path", "hook path")
		return "", fmt.Errorf("hook path: %s", msg)
	}
	return cleaned, nil
}

// ResolveHookPath resolves rawPath when it is either "{def_dir}/<rel>" or an
// absolute path. It returns the cleaned path and the trust root to pass into
// internal/fs.
func ResolveHookPath(defDir, rawPath string) (resolved string, root string, err error) {
	if strings.TrimSpace(rawPath) == "" {
		return "", "", errors.New("path is empty")
	}
	if strings.Contains(rawPath, defDirPlaceholder) {
		expanded, err := ExpandHookDefDirPath(defDir, rawPath)
		if err != nil {
			return "", "", err
		}
		return expanded, filepath.Clean(defDir), nil
	}
	if strings.ContainsAny(rawPath, "{}") {
		return "", "", fmt.Errorf("hook path %q contains invalid placeholder syntax", rawPath)
	}
	if !filepath.IsAbs(rawPath) {
		return "", "", fmt.Errorf("hook path %q must be absolute or start with {def_dir}/", rawPath)
	}
	cleaned := filepath.Clean(rawPath)
	return cleaned, filepath.Dir(cleaned), nil
}

// VerifySecretFile verifies that rawPath (absolute or "{def_dir}/<rel>") names
// an existing regular non-symlink file readable via internal/fs, and on Unix
// verifies its mode has no group or world permission bits (mode & 0o077 == 0).
func VerifySecretFile(defDir, rawPath string) (string, error) {
	resolved, root, err := ResolveHookPath(defDir, rawPath)
	if err != nil {
		return "", fmt.Errorf("secret_file: %w", err)
	}
	f, err := openVerifiedSecretFile(root, resolved)
	if err != nil {
		return "", err
	}
	_ = f.Close()
	return resolved, nil
}

// ReadSecretFile validates and reads a webhook signing secret from rawPath.
// Trailing CR/LF line endings are trimmed; an empty secret is rejected.
func ReadSecretFile(defDir, rawPath string) (string, error) {
	resolved, root, err := ResolveHookPath(defDir, rawPath)
	if err != nil {
		return "", fmt.Errorf("secret_file: %w", err)
	}
	f, err := openVerifiedSecretFile(root, resolved)
	if err != nil {
		return "", err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxSecretFileBytes+1))
	if err != nil {
		return "", fmt.Errorf("read secret_file %q: %w", resolved, err)
	}
	if len(data) > maxSecretFileBytes {
		return "", fmt.Errorf("secret_file %q exceeds maximum size of %d bytes", resolved, maxSecretFileBytes)
	}
	secret := strings.TrimRight(string(data), "\r\n")
	if secret == "" {
		return "", fmt.Errorf("secret_file %q is empty", resolved)
	}
	return secret, nil
}

func openVerifiedSecretFile(root, resolved string) (*os.File, error) {
	f, err := fs.OpenRegularFileIfExists(root, resolved)
	if err != nil {
		return nil, fmt.Errorf("secret_file %q: %w", resolved, err)
	}
	if f == nil {
		return nil, fmt.Errorf("secret_file %q does not exist", resolved)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("stat secret_file %q: %w", resolved, err)
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("secret_file %q is not a regular file", resolved)
	}
	if err := checkSecretFileMode(resolved, info.Mode()); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
