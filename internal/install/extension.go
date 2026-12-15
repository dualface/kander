package install

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

// agentConfigRoot resolves the global config directory of one embedded agent:
// the scope config's agents.<name>.config_dir first, then the environment
// variables the agent itself reads, then the embedded default below the home
// directory. relocated reports that the result did not come from that default,
// so callers cannot trust the home directory as the anchor of its path chain.
func agentConfigRoot(agent string, paths config.InstallPaths) (root string, relocated bool, err error) {
	spec, ok := config.RulesSpec(agent)
	if !ok {
		return "", false, nil
	}
	configured, err := config.ScopeAgentConfigDir(paths, agent)
	if err != nil {
		return "", false, err
	}
	if configured != "" {
		root, err := config.ExpandConfigDir(configured)
		return root, true, err
	}
	configEnv := spec.LegacyConfigEnv
	configHome := spec.LegacyConfigHome
	if configHome == "" {
		configHome = spec.ConfigHome
		configEnv = spec.ConfigEnv
	}
	for _, env := range configEnv {
		value := os.Getenv(env.Name)
		if value == "" || (env.AbsoluteOnly && !filepath.IsAbs(value)) {
			continue
		}
		root, err := config.ExpandConfigDir(value)
		if err != nil {
			return "", false, err
		}
		return filepath.Join(root, filepath.FromSlash(env.Join)), true, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false, fmt.Errorf("%s", config.Text("config.cannot_resolve_home_directory"))
	}
	return filepath.Join(home, filepath.FromSlash(configHome)), false, nil
}

// globalAgentTarget maps an embedded home-relative target, which always lives
// below the agent's immutable built-in default config directory, onto the
// resolved config directory, so the rules file and the extension move together.
func globalAgentTarget(agent, relative string, paths config.InstallPaths) (string, error) {
	spec, _ := config.RulesSpec(agent)
	root, _, err := agentConfigRoot(agent, paths)
	if err != nil || root == "" {
		return "", err
	}
	configHome := spec.LegacyConfigHome
	if configHome == "" {
		configHome = spec.ConfigHome
	}
	return filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(relative, configHome+"/"))), nil
}

const (
	// piGlobalExtensionRelative is the home-relative path of the pi rules extension
	// earlier Kander releases installed; globalAgentTarget maps it onto pi's resolved
	// config directory (PI_CODING_AGENT_DIR or agents.pi.config_dir).
	piGlobalExtensionRelative = ".pi/agent/extensions/kander-rules.ts"
	// piProjectExtensionRelative is the project-relative path of the pi rules extension
	// retired project installs wrote.
	piProjectExtensionRelative = ".pi/extensions/kander-rules.ts"
)

// previousExtensionHashes lists SHA-256 digests of the pi rules-extension
// payloads shipped by earlier Kander releases, in the order they shipped.
// Legacy cleanup and uninstall remove only files matching a released digest;
// locally edited files stay untouched and are reported.
var previousExtensionHashes = []string{
	// kander-extension-version 1: resolved a project .kander/rules/ before the global root.
	"c5c09cbbc002632ca2ebfde1f24e9601505c199d9462803446a431d7ba352222",
	// kander-extension-version 2: final embedded pi rules extension before Kander stopped writing agent directories.
	"22ef440b91d7af4e064743bdf01576e7e47e6d9e9a4562936cd60c23d9054ff6",
}

func isPreviousExtensionVersion(digest string) bool {
	return slices.Contains(previousExtensionHashes, digest)
}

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
	if !within(target, base) {
		return fmt.Errorf("%s", config.Text("install.rules_target_symlink_escapes_project", target))
	}
	rel, err := filepath.Rel(base, target)
	if err != nil {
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
