package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

const leaderName = "kander-leader"
const leaderReceipt = ".kander-install.json"

// Fixed payload names written by earlier Kander releases under skills/kander-leader/.
var leaderFiles = []string{"references/deployment.md", "references/handover.md", "references/server-mode.md", "SKILL.md"}

type skillReceipt struct {
	Target string            `json:"target"`
	Scope  string            `json:"scope"`
	Files  map[string]string `json:"files"`
}

type leaderSkill struct {
	dir, anchor string
	exists      bool
	managed     bool
	keepReason  error
	receipt     skillReceipt
}

func leaderTarget(agent string, paths config.InstallPaths) (string, error) {
	base, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch agent {
	case "codex":
		base = filepath.Join(base, ".agents")
	case "claude":
		root, _, err := agentConfigRoot(agent, paths)
		if err != nil {
			return "", err
		}
		// Only inspect an existing Claude configuration directory.
		if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
			return "", nil
		} else if err != nil {
			return "", err
		}
		base = root
	default:
		return "", nil
	}
	return filepath.Join(base, "skills", leaderName), nil
}

// A directory without a receipt for this scope and exact destination stays user-owned
// and is never removed.
func inspectLeaderSkill(dir string, paths config.InstallPaths) (leaderSkill, error) {
	s := leaderSkill{dir: dir}
	var err error
	s.anchor, err = fileAnchor(dir)
	if err != nil {
		return s, err
	}
	if err := rejectReparseChain(s.anchor, filepath.Dir(dir)); err != nil {
		s.keepReason = err
		return s, nil
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.exists = true
	if !info.IsDir() || fs.IsReparsePoint(dir) {
		return s, nil
	}
	data, found, err := fs.ReadRegularFileIfExists(s.anchor, filepath.Join(dir, leaderReceipt))
	if err != nil || !found {
		return s, err
	}
	s.managed = json.Unmarshal(data, &s.receipt) == nil && sameSkillDirectory(s.receipt.Target, dir) && sameSkillDirectory(s.receipt.Scope, paths.RulesDir) && s.receipt.Files != nil
	return s, nil
}

// Case can differ on a case-insensitive volume. Compare pinned directory
// identities before accepting a variant; unrelated receipt paths are never opened.
func sameSkillDirectory(recorded, target string) bool {
	if recorded == target {
		return true
	}
	if !strings.EqualFold(recorded, target) {
		return false
	}
	anchor, err := fileAnchor(target)
	if err != nil {
		return false
	}
	actual, err := fs.DirectoryIdentity(anchor, target)
	if err != nil {
		return false
	}
	original, err := fs.DirectoryIdentity(anchor, recorded)
	return err == nil && actual == original
}

// Receipt paths verify directory identity. Removal targets come from the current
// install directory and fixed payload names, and must match their recorded digests.
// Keep a modified skill together with its references.
func planLeaderRemoval(dir string, paths config.InstallPaths) ([]UninstallItem, []string) {
	keep := func(reason string) ([]UninstallItem, []string) {
		return []UninstallItem{{Action: UninstallKeep, Path: dir, Reason: reason}}, nil
	}
	s, err := inspectLeaderSkill(dir, paths)
	if err != nil {
		return keep(err.Error())
	}
	if s.keepReason != nil {
		return keep(s.keepReason.Error())
	}
	if !s.exists {
		return nil, nil
	}
	if !s.managed {
		return keep(config.Text("install.uninstall_not_kander_file"))
	}
	var items []UninstallItem
	for _, name := range leaderFiles {
		target := filepath.Join(dir, filepath.FromSlash(name))
		data, found, err := fs.ReadRegularFileIfExists(s.anchor, target)
		if err != nil {
			return keep(err.Error())
		}
		if !found {
			continue
		}
		if fileHash(data) != s.receipt.Files[name] {
			return keep(config.Text("install.leader_skill_modified"))
		}
		items = append(items, UninstallItem{Action: UninstallRemove, Path: target, skillDigest: fileHash(data)})
	}
	stamp := filepath.Join(dir, leaderReceipt)
	data, err := fs.ReadRegularFile(s.anchor, stamp)
	if err != nil {
		return keep(err.Error())
	}
	items = append(items, UninstallItem{Action: UninstallRemove, Path: stamp, skillDigest: fileHash(data)})
	return items, []string{filepath.Join(dir, "references"), dir}
}

func verifySkillRemoval(item UninstallItem) error {
	anchor, err := fileAnchor(item.Path)
	if err != nil {
		return err
	}
	current, err := fs.ReadRegularFile(anchor, item.Path)
	if err != nil {
		return err
	}
	if fileHash(current) != item.skillDigest {
		return fmt.Errorf("%s: %s", item.Path, config.Text("install.leader_skill_modified"))
	}
	return nil
}

func removeSkillFile(item UninstallItem) error {
	if err := verifySkillRemoval(item); err != nil {
		return err
	}
	anchor, err := fileAnchor(item.Path)
	if err != nil {
		return err
	}
	observeUninstallWrite(item.Path)
	_, err = fs.RemoveRegularFileIfExists(anchor, item.Path)
	return err
}
