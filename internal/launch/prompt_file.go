package launch

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

const (
	launchPromptsDirName   = "launch-prompts"
	launchPromptsRetention = 24 * time.Hour
)

func writeLaunchPromptFile(prompt, prefix, clientHome string) (string, error) {
	dir, err := ensureLaunchPromptsDir(clientHome)
	if err != nil {
		return "", err
	}
	pruneLaunchPromptsDir(dir, nowFn())
	name, err := launchPromptFileName(prefix)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if err := fs.WriteTextAtomicPrivate(dir, path, prompt, false); err != nil {
		return "", err
	}
	return path, nil
}

func ensureLaunchPromptsDir(home string) (string, error) {
	if home == "" {
		var err error
		home, err = config.ClientHome()
		if err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(filepath.Dir(home), 0o700); err != nil {
		return "", err
	}
	if err := fs.EnsurePrivateDirectory(filepath.Dir(home), home, true); err != nil {
		return "", err
	}
	dir := filepath.Join(home, launchPromptsDirName)
	if err := fs.EnsurePrivateDirectory(home, dir, true); err != nil {
		return "", err
	}
	return dir, nil
}

// pruneLaunchPromptsDir deletes regular .txt files older than 24 hours from
// dir without following links. Errors are ignored so cleanup never blocks a launch.
func pruneLaunchPromptsDir(dir string, now time.Time) {
	entries, err := fs.ListDirectoryWithLinks(dir, dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.Kind != fs.KindFile || !strings.HasSuffix(entry.Name, ".txt") {
			continue
		}
		path := filepath.Join(dir, entry.Name)
		file, err := fs.OpenRegularFileIfExists(dir, path)
		if err != nil || file == nil {
			continue
		}
		info, statErr := file.Stat()
		_ = file.Close()
		if statErr != nil {
			continue
		}
		if now.Sub(info.ModTime()) > launchPromptsRetention {
			_, _ = fs.RemoveRegularFileIfExists(dir, path)
		}
	}
}

func launchPromptFileName(prefix string) (string, error) {
	safe := sanitizeSettingsPrefix(prefix)
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return safe + "-" + hex.EncodeToString(buf[:]) + ".txt", nil
}

func removeLaunchPromptFile(path string) {
	if path == "" {
		return
	}
	_, _ = fs.RemoveRegularFileIfExists(filepath.Dir(path), path)
}
