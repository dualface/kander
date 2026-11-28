package install

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/rules"
)

const stateFileName = "kander-rules-state.json"

// rulesState stamps the digest of every rule file the installer wrote. Older state files also
// carried a "language" key from the bilingual era; it is ignored on read and dropped on write.
type rulesState struct {
	Files map[string]string `json:"files"`
}

// RulesReport is doctor's view of installed rule files versus the embedded copies.
type RulesReport struct {
	Missing  []string
	Outdated []string
	Modified []string
}

func loadRulesState(paths config.InstallPaths) (rulesState, error) {
	state := rulesState{Files: map[string]string{}}
	path := filepath.Join(paths.RulesDir, stateFileName)
	anchor, err := fileAnchor(path)
	if err != nil {
		return state, err
	}
	data, ok, err := fs.ReadRegularFileIfExists(anchor, path)
	if err != nil || !ok {
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return rulesState{Files: map[string]string{}}, nil
	}
	if state.Files == nil {
		state.Files = map[string]string{}
	}
	return state, nil
}

func saveRulesState(paths config.InstallPaths, state rulesState) error {
	if state.Files == nil {
		state.Files = map[string]string{}
	}
	payload, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(paths.RulesDir, stateFileName)
	anchor, err := fileAnchor(path)
	if err != nil {
		return err
	}
	return fs.WriteBytesAtomicInherited(anchor, path, append(payload, '\n'), true)
}

func fileHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func readInstalledRule(paths config.InstallPaths, name string) ([]byte, bool, error) {
	path := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
	anchor, err := fileAnchor(path)
	if err != nil {
		return nil, false, err
	}
	if fs.IsReparsePoint(path) {
		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, false, nil
			}
			return nil, false, err
		}
		return data, true, nil
	}
	return fs.ReadRegularFileIfExists(anchor, path)
}

// InspectRules compares installed markdown rules with the embedded copies.
func InspectRules(paths config.InstallPaths) (RulesReport, error) {
	var report RulesReport
	state, err := loadRulesState(paths)
	if err != nil {
		return report, err
	}
	for _, name := range rules.Names() {
		data, ok, err := readInstalledRule(paths, name)
		if err != nil {
			return report, err
		}
		if !ok {
			report.Missing = append(report.Missing, name)
			continue
		}
		got := fileHash(data)
		want, err := rules.Hash(name)
		if err != nil {
			return report, err
		}
		dest := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
		// Rule symlinks are user-managed; doctor must not classify them as outdated because
		// writeRule will not replace a reparse point.
		if fs.IsReparsePoint(dest) {
			if got != want {
				report.Modified = append(report.Modified, name)
			}
			continue
		}
		stamped := state.Files[name]
		if stamped != "" {
			if got != stamped {
				report.Modified = append(report.Modified, name)
				continue
			}
			if got != want {
				report.Outdated = append(report.Outdated, name)
			}
			continue
		}
		if got == want {
			continue
		}
		if isPreviousOfficial(name, got) {
			report.Outdated = append(report.Outdated, name)
			continue
		}
		report.Modified = append(report.Modified, name)
	}
	return report, nil
}

func stampDigest(paths config.InstallPaths, name string, embedded []byte, wrote bool) (string, bool) {
	if wrote {
		return fileHash(embedded), true
	}
	installed, ok, err := readInstalledRule(paths, name)
	if err != nil || !ok {
		return "", false
	}
	digest := fileHash(installed)
	if digest != fileHash(embedded) {
		return "", false
	}
	return digest, true
}

func writeRule(paths config.InstallPaths, name string, data []byte) (bool, error) {
	dest := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
	if err := rejectDest(dest); err != nil {
		return false, err
	}
	if fs.IsReparsePoint(dest) {
		return false, nil
	}
	// templates/ and snippets/ files live below the rules root; their directory may not
	// exist yet on an installation made by an earlier release.
	if err := fs.EnsureInheritedDirectoryPath(filepath.Dir(dest)); err != nil {
		return false, err
	}
	anchor, err := fileAnchor(dest)
	if err != nil {
		return false, err
	}
	if err := fs.WriteBytesAtomicInherited(anchor, dest, data, true); err != nil {
		return false, err
	}
	return true, nil
}

// RulesRepair reports what RepairRules changed: Rewritten names every rule file restored
// from the embedded copy, Created the ones that were missing and Updated the outdated ones.
// StateChanged reports a rewritten kander-rules-state.json.
type RulesRepair struct {
	Rewritten    []string
	Created      []string
	Updated      []string
	StateChanged bool
}

// RepairRules restores missing and outdated rule files below the rules root and reports
// every file it rewrote. Locally edited files are left untouched.
func RepairRules(paths config.InstallPaths) (RulesRepair, error) {
	return repairRuleFiles(paths)
}

// repairRuleFiles rewrites every Missing or Outdated rule file from the embedded copy and
// reports the names actually written, in InspectRules order. Files the write gate skipped
// (a global reparse point) are not reported.
func repairRuleFiles(paths config.InstallPaths) (RulesRepair, error) {
	var result RulesRepair
	report, err := InspectRules(paths)
	if err != nil {
		return result, err
	}
	state, err := loadRulesState(paths)
	if err != nil {
		return result, err
	}
	if err := fs.EnsureInheritedDirectoryPath(paths.RulesDir); err != nil {
		return result, err
	}
	missing := map[string]bool{}
	for _, name := range report.Missing {
		missing[name] = true
	}
	if state.Files == nil {
		state.Files = map[string]string{}
	}
	changed := false
	repair := append(append([]string{}, report.Missing...), report.Outdated...)
	for _, name := range repair {
		data, err := rules.File(name)
		if err != nil {
			return result, err
		}
		wrote, err := writeRule(paths, name, data)
		if err != nil {
			return result, err
		}
		if digest, ok := stampDigest(paths, name, data, wrote); ok {
			state.Files[name] = digest
			changed = true
		}
		if !wrote {
			continue
		}
		result.Rewritten = append(result.Rewritten, name)
		if missing[name] {
			result.Created = append(result.Created, name)
		} else {
			result.Updated = append(result.Updated, name)
		}
	}
	for _, name := range rules.Names() {
		if _, ok := state.Files[name]; ok {
			continue
		}
		data, ok, err := readInstalledRule(paths, name)
		if err != nil {
			return result, err
		}
		if !ok {
			continue
		}
		want, err := rules.Hash(name)
		if err != nil {
			return result, err
		}
		if fileHash(data) != want {
			continue
		}
		state.Files[name] = want
		changed = true
	}
	if !changed {
		return result, nil
	}
	result.StateChanged = true
	return result, saveRulesState(paths, state)
}

// RulesStatePath is the stamp file the rules repair rewrites.
func RulesStatePath(paths config.InstallPaths) string {
	return filepath.Join(paths.RulesDir, stateFileName)
}

// cleanupAgentsEntryLink removes the AGENTS.md entry earlier installers placed next to
// KANDER-AGENTS.md: a symlink pointing at it, or a copy of an official KANDER-AGENTS.md
// (the Windows hard-link fallback, which every rules upgrade left stale). Agents now reach
// the entry through references in their own rules files, so the extra entry only risks
// serving outdated content. User-authored files are kept. Best effort: never fails install.
func cleanupAgentsEntryLink(paths config.InstallPaths) string {
	return cleanupAgentsEntryLinkIn(paths.RulesDir)
}

// cleanupAgentsEntryLinkIn returns the path it removed, or "" when it removed nothing.
func cleanupAgentsEntryLinkIn(dir string) string {
	link := filepath.Join(dir, "AGENTS.md")
	info, err := os.Lstat(link)
	if err != nil {
		return ""
	}
	remove := false
	if info.Mode()&os.ModeSymlink != 0 || fs.IsReparsePoint(link) {
		if target, err := os.Readlink(link); err == nil && target == "KANDER-AGENTS.md" {
			remove = true
		}
	} else if info.Mode().IsRegular() {
		data, err := os.ReadFile(link)
		if err != nil {
			return ""
		}
		digest := fileHash(data)
		current, err := rules.Hash("KANDER-AGENTS.md")
		if err == nil && (digest == current || isPreviousOfficial("KANDER-AGENTS.md", digest)) {
			remove = true
		}
	}
	if !remove {
		return ""
	}
	if anchor, err := fileAnchor(link); err == nil {
		if removed, _ := fs.RemoveNonDirectoryIfExists(anchor, link); removed {
			return link
		}
	}
	return ""
}
