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
	HooksDirName = "hooks"

	defDirPlaceholder  = "{def_dir}"
	defDirPrefix       = "{def_dir}/"
	maxSecretFileBytes = 64 * 1024
)

var UserHooksDir = DefaultUserHooksDir

func DefaultUserHooksDir() (string, error) {
	global, err := config.GlobalInstallPaths()
	if err != nil {
		return "", err
	}
	return filepath.Join(global.ShareDir, HooksDirName), nil
}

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
