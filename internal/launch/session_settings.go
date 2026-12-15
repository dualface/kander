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
	"github.com/dualface/kander/v2/internal/process"
)

const (
	launchSettingsDirName    = "launch-settings"
	sessionSettingsRetention = 24 * time.Hour
	launchPromptsDirName     = "launch-prompts"
	launchPromptsRetention   = 24 * time.Hour
)

type ephemeralFileDir struct {
	subdir    string
	ext       string
	retention time.Duration
}

var (
	sessionSettingsDir = ephemeralFileDir{subdir: launchSettingsDirName, ext: ".json", retention: sessionSettingsRetention}
	launchPromptsDir   = ephemeralFileDir{subdir: launchPromptsDirName, ext: ".txt", retention: launchPromptsRetention}
)

func (d ephemeralFileDir) ensureDir(home string) (string, error) {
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
	dir := filepath.Join(home, d.subdir)
	if err := fs.EnsurePrivateDirectory(home, dir, true); err != nil {
		return "", err
	}
	return dir, nil
}

func (d ephemeralFileDir) prune(dir string, now time.Time) {
	entries, err := fs.ListDirectoryWithLinks(dir, dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.Kind != fs.KindFile || !strings.HasSuffix(entry.Name, d.ext) {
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
		if now.Sub(info.ModTime()) > d.retention {
			_, _ = fs.RemoveRegularFileIfExists(dir, path)
		}
	}
}

func (d ephemeralFileDir) fileName(prefix string) (string, error) {
	safe := sanitizeSettingsPrefix(prefix)
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return safe + "-" + hex.EncodeToString(buf[:]) + d.ext, nil
}

func (d ephemeralFileDir) write(content, prefix, clientHome string) (string, error) {
	dir, err := d.ensureDir(clientHome)
	if err != nil {
		return "", err
	}
	d.prune(dir, nowFn())
	name, err := d.fileName(prefix)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if err := fs.WriteTextAtomicPrivate(dir, path, content, false); err != nil {
		return "", err
	}
	return path, nil
}

func removeEphemeralFile(path string) {
	if path == "" {
		return
	}
	_, _ = fs.RemoveRegularFileIfExists(filepath.Dir(path), path)
}

type sessionSettingsSpec struct {
	LaunchDir        string
	Prefix           string
	ClientHome       string
	TaskID           string
	Prompt           string
	MovePromptToPane bool
}

type preparedArgs struct {
	Args         []string
	Template     []string
	SettingsFile string
	PromptFile   string
}

func (p preparedArgs) removeFiles() {
	removeEphemeralFile(p.SettingsFile)
	removeEphemeralFile(p.PromptFile)
}

func prepareAgentArguments(agent, modelID, effort string, session AgentSession, resume bool, cfg *config.Config, spec sessionSettingsSpec) (preparedArgs, error) {
	definition, template, reference, err := resolveAgentTemplate(agent, session, resume, cfg)
	if err != nil {
		return preparedArgs{}, err
	}
	settingsFile := ""
	if config.TemplateUsesSessionSettings(template) {
		settingsFile, err = writeSessionSettingsFile(definition.SessionSettings, spec)
		if err != nil {
			return preparedArgs{}, err
		}
	}
	promptVal := ""
	promptFile := ""
	if !spec.MovePromptToPane && spec.Prompt != "" {
		promptVal = spec.Prompt
		if config.TemplateUsesPromptFile(template) {
			promptFile, err = writeLaunchPromptFile(spec.Prompt, spec.Prefix, spec.ClientHome)
			if err != nil {
				removeSessionSettingsFile(settingsFile)
				return preparedArgs{}, err
			}
		}
	}
	args := config.ExpandAgentArgs(template, config.AgentArgValues{
		Model:           modelID,
		Effort:          effort,
		Session:         reference,
		SessionSettings: settingsFile,
		CWD:             spec.LaunchDir,
		TaskID:          spec.TaskID,
		DefDir:          definition.DefinitionDir,
		Prompt:          promptVal,
		PromptFile:      promptFile,
	})
	return preparedArgs{
		Args:         args,
		Template:     template,
		SettingsFile: settingsFile,
		PromptFile:   promptFile,
	}, nil
}

func prepareKanbanArguments(agent string, model map[string]string, tier string, session AgentSession, resume bool, cfg *config.Config, spec sessionSettingsSpec) (preparedArgs, error) {
	modelID := config.KanbanModelFor(model, tier)
	return prepareAgentArguments(agent, modelID, config.KanbanEffortFor(model, tier), session, resume, cfg, spec)
}

func prepareExecArguments(choice execChoice, session AgentSession, resume bool, cfg *config.Config, spec sessionSettingsSpec) (preparedArgs, error) {
	return prepareAgentArguments(choice.Agent, choice.Model, choice.Effort, session, resume, cfg, spec)
}

func buildAgentLaunchInvocation(plan *LaunchPlan, program process.AgentProgram, agent, modelID, effort, kind string, session AgentSession, resume bool, cfg *config.Config, spec sessionSettingsSpec) (preparedArgs, process.ProcessInvocation, error) {
	prepared, err := prepareAgentArguments(agent, modelID, effort, session, resume, cfg, spec)
	if err != nil {
		return preparedArgs{}, process.ProcessInvocation{}, err
	}
	inv, err := launchInvocation(*plan, program, attachPromptWithTemplate(plan, prepared.Template, prepared.Args, spec.Prompt))
	if err != nil {
		prepared.removeFiles()
		return preparedArgs{}, process.ProcessInvocation{}, err
	}
	inv = withInvocationEnvironment(*plan, inv, agentLaunchEnvironment(
		config.AgentFor(agent), program, spec.LaunchDir, spec.TaskID, kind,
		session.Reference, modelID, effort, prepared.SettingsFile,
	))
	return prepared, inv, nil
}

func writeSessionSettingsFile(settings map[string]any, spec sessionSettingsSpec) (string, error) {
	data, err := config.RenderSessionSettings(settings, spec.LaunchDir)
	if err != nil {
		return "", err
	}
	return sessionSettingsDir.write(string(data), spec.Prefix, spec.ClientHome)
}

func writeLaunchPromptFile(prompt, prefix, clientHome string) (string, error) {
	return launchPromptsDir.write(prompt, prefix, clientHome)
}

func ensureSessionSettingsDir(home string) (string, error) {
	return sessionSettingsDir.ensureDir(home)
}

func pruneSessionSettingsDir(dir string, now time.Time) {
	sessionSettingsDir.prune(dir, now)
}

func pruneLaunchPromptsDir(dir string, now time.Time) {
	launchPromptsDir.prune(dir, now)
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

func removeSessionSettingsFile(path string) { removeEphemeralFile(path) }

func removeLaunchPromptFile(path string) { removeEphemeralFile(path) }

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
