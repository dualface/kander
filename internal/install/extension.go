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
	piGlobalExtensionRelative  = ".pi/agent/extensions/kander-rules.ts"
	piProjectExtensionRelative = ".pi/extensions/kander-rules.ts"
)

var previousExtensionHashes = []string{
	"c5c09cbbc002632ca2ebfde1f24e9601505c199d9462803446a431d7ba352222",
	"22ef440b91d7af4e064743bdf01576e7e47e6d9e9a4562936cd60c23d9054ff6",
}

func isPreviousExtensionVersion(digest string) bool {
	return slices.Contains(previousExtensionHashes, digest)
}

type ExtensionStatus int

const (
	ExtensionMissing ExtensionStatus = iota
	ExtensionReleased
	ExtensionModified
)

type ExtensionOutcome struct {
	Agent  string
	Target string
	Status ExtensionStatus
}

func piExtensionTarget(paths config.InstallPaths) (string, error) {
	return globalAgentTarget("pi", piGlobalExtensionRelative, paths)
}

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

func classifyExtensionContent(data []byte) ExtensionStatus {
	if isPreviousExtensionVersion(fileHash(data)) {
		return ExtensionReleased
	}
	return ExtensionModified
}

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
	data, found, err := readAnchoredIfExists(target)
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
