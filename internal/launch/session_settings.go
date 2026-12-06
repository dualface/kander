package launch

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

const (
	launchSettingsDirName    = "launch-settings"
	sessionSettingsRetention = 24 * time.Hour
)

// sessionSettingsSpec provides the launch directory, filename prefix, and
// optional client home used when an agent's argv template consumes
// {session_settings}.
type sessionSettingsSpec struct {
	LaunchDir  string
	Prefix     string
	ClientHome string
}

func prepareAgentArguments(agent, modelID, effort string, session AgentSession, resume bool, cfg *config.Config, spec sessionSettingsSpec) ([]string, string, error) {
	definition, template, reference, err := resolveAgentTemplate(agent, session, resume, cfg)
	if err != nil {
		return nil, "", err
	}
	settingsFile := ""
	if config.TemplateUsesSessionSettings(template) {
		settingsFile, err = writeSessionSettingsFile(definition.SessionSettings, spec)
		if err != nil {
			return nil, "", err
		}
	}
	return config.ExpandAgentArgs(template, modelID, effort, reference, settingsFile), settingsFile, nil
}

func prepareKanbanArguments(agent string, model map[string]string, kind string, session AgentSession, resume bool, cfg *config.Config, spec sessionSettingsSpec) ([]string, string, error) {
	scale := kindScale(kind)
	modelID := config.KanbanModelFor(model, scale)
	return prepareAgentArguments(agent, modelID, model[scale+"_effort"], session, resume, cfg, spec)
}

func prepareExecArguments(choice execChoice, session AgentSession, resume bool, cfg *config.Config, spec sessionSettingsSpec) ([]string, string, error) {
	return prepareAgentArguments(choice.Agent, choice.Model, choice.Effort, session, resume, cfg, spec)
}

func writeSessionSettingsFile(settings map[string]any, spec sessionSettingsSpec) (string, error) {
	data, err := config.RenderSessionSettings(settings, spec.LaunchDir)
	if err != nil {
		return "", err
	}
	dir, err := ensureSessionSettingsDir(spec.ClientHome)
	if err != nil {
		return "", err
	}
	pruneSessionSettingsDir(dir, nowFn())
	name, err := sessionSettingsFileName(spec.Prefix)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if err := fs.WriteTextAtomicPrivate(dir, path, string(data), false); err != nil {
		return "", err
	}
	return path, nil
}

func ensureSessionSettingsDir(home string) (string, error) {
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
	dir := filepath.Join(home, launchSettingsDirName)
	if err := fs.EnsurePrivateDirectory(home, dir, true); err != nil {
		return "", err
	}
	return dir, nil
}

// pruneSessionSettingsDir deletes regular .json files older than 24 hours from
// dir without following links. Errors are ignored so cleanup never blocks a launch.
func pruneSessionSettingsDir(dir string, now time.Time) {
	entries, err := fs.ListDirectoryWithLinks(dir, dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.Kind != fs.KindFile || !strings.HasSuffix(entry.Name, ".json") {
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
		if now.Sub(info.ModTime()) > sessionSettingsRetention {
			_, _ = fs.RemoveRegularFileIfExists(dir, path)
		}
	}
}

func sessionSettingsFileName(prefix string) (string, error) {
	safe := sanitizeSettingsPrefix(prefix)
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return safe + "-" + hex.EncodeToString(buf[:]) + ".json", nil
}

func sanitizeSettingsPrefix(prefix string) string {
	var b strings.Builder
	for _, r := range prefix {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	clean := strings.Trim(b.String(), "-_")
	if len(clean) > 80 {
		clean = strings.TrimRight(clean[:80], "-_")
	}
	if clean == "" {
		return "launch"
	}
	return clean
}

func removeSessionSettingsFile(path string) {
	if path == "" {
		return
	}
	_, _ = fs.RemoveRegularFileIfExists(filepath.Dir(path), path)
}

// shouldRemoveSessionSettings reports whether a failed launchAgent outcome
// proves no container or agent process remains that could still read the
// settings file: the verdict is cleanup, delivery is not unknown, and the
// container or process was closed cleanly.
func shouldRemoveSessionSettings(err error) bool {
	if err == nil {
		return false
	}
	var failure *LaunchFailure
	if !errors.As(err, &failure) {
		return true
	}
	return !failure.DeliveryUnknown && failure.Verdict == verdictCleanup && failure.CloseError == ""
}
