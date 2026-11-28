package install

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

// ExtensionStatus reports what InspectExtension found at the retired pi
// rules-extension target.
type ExtensionStatus int

const (
	// ExtensionMissing means no file exists at the target.
	ExtensionMissing ExtensionStatus = iota
	// ExtensionReleased means the file matches a released Kander payload and can be removed.
	ExtensionReleased
	// ExtensionModified means the file matches no known payload: a local edit kept untouched.
	ExtensionModified
)

// ExtensionOutcome records the inspection result of one retired extension target.
type ExtensionOutcome struct {
	Agent  string
	Target string
	Status ExtensionStatus
}

// piExtensionTarget resolves the retired global pi rules-extension target below
// pi's resolved configuration directory (config_dir, PI_CODING_AGENT_DIR, or ~/.pi/agent).
func piExtensionTarget(paths config.InstallPaths) (string, error) {
	return globalAgentTarget("pi", piGlobalExtensionRelative, paths)
}

// rejectReparseChain refuses to read or remove through a symlink, junction,
// or other reparse point: every existing component between the base directory
// and the target file is checked.
func rejectReparseChain(base, target string) error {
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("%s", config.Text("install.rules_target_symlink_escapes_project", target))
	}
	current := base
	for part := range strings.SplitSeq(rel, string(os.PathSeparator)) {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if fs.IsReparsePoint(current) {
			return fmt.Errorf("%s", config.Text("install.target_is_symlink", current))
		}
		if !info.IsDir() && current != target {
			return fmt.Errorf("%s", config.Text("menu.cannot_read", current))
		}
	}
	return nil
}

// extensionBase is the trusted anchor the target must stay under: the home
// directory for a default config directory. A relocated config directory may be
// outside home, so check its entire chain from the filesystem anchor, including
// that directory itself.
func extensionBase(agent, target string, paths config.InstallPaths) (string, error) {
	_, relocated, err := agentConfigRoot(agent, paths)
	if err != nil {
		return "", err
	}
	if relocated {
		return fileAnchor(target)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("%s", config.Text("config.cannot_resolve_home_directory"))
	}
	return home, nil
}

// classifyExtensionContent maps file bytes to a released payload or a local edit.
func classifyExtensionContent(data []byte) ExtensionStatus {
	if isPreviousExtensionVersion(fileHash(data)) {
		return ExtensionReleased
	}
	return ExtensionModified
}

// inspectPiExtension reports the state of the retired global pi rules-extension
// file without writing: missing, matching a released digest, or locally modified.
func inspectPiExtension(paths config.InstallPaths) (ExtensionOutcome, error) {
	outcome := ExtensionOutcome{Agent: "pi"}
	target, err := piExtensionTarget(paths)
	if err != nil {
		return outcome, err
	}
	if target == "" {
		return outcome, nil
	}
	outcome.Target = target
	base, err := extensionBase("pi", target, paths)
	if err != nil {
		return outcome, err
	}
	if err := rejectReparseChain(base, target); err != nil {
		return outcome, err
	}
	anchor, err := fileAnchor(target)
	if err != nil {
		return outcome, err
	}
	data, found, err := fs.ReadRegularFileIfExists(anchor, target)
	if err != nil {
		return outcome, err
	}
	if !found {
		outcome.Status = ExtensionMissing
		return outcome, nil
	}
	outcome.Status = classifyExtensionContent(data)
	return outcome, nil
}
