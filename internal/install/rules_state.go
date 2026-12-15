package install

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/rules"
)

const stateFileName = "kander-rules-state.json"

// previousOfficialHashes are SHA-256 digests of rule files shipped by install.sh /
// install.ps1 immediately before self-install, the final Chinese originals shipped
// before the rules became English-only, and official versions replaced by later
// updates. Doctor distinguishes outdated official copies from local edits with
// these hashes when kander-rules-state.json is absent.
var previousOfficialHashes = map[string][]string{
	"KANDER-AGENTS.md":              {"2b4acbb0278eca67217ec1b8a7c0fc023f425992895b6594435becde4ee16656", "aa3bd6f2c4a48f8fe77262b5c0a60ece0edfcc7eccfa0a91341ef8f84337f235"},
	"KANDER-BASE-RULES.md":          {"519b5b65e3c147b98185b0374e5c51365e3dfbe19be1d57b73694a78183e4935", "a31cefdcfd6530563354255eb18479045d487fc356757e593518c3c30209ed61", "1537fe76d6c3a59dc2b0c92ad97fade6497ec4630d763d5fa46e5046e297e504"},
	"KANDER-CODE-RULES.md":          {"3b1f82396e4f646721ef8ae4c57ba98e0caa9731faea8ba42309677e583525b4"},
	"KANDER-COLLABORATION-RULES.md": {"9a5be4f188c7a5ee5721d074420027c016fc2d4139da18976ebc4c3f8da958fc"},
	"KANDER-GIT-RULES.md":           {"65b51a2ed0f474d275c43715998a50a08f285c469aaf696c1c6867ec79aeab75"},
	"KANDER-KANBAN-RULES.md":        {"aa8fe364854ccce3b82494d70cb61e53c7eeb21227a1d326cdecb39e396d5662", "c113e309a00931769400b0016f4df8e2e0d5722a9b6a278db34ec97b8f34aaa9", "74e8271a30f7dfa64ecd1a820ffc70a71d6321687a1b932284ced91d754e1637", "d2f97a71fab9dabd787ec2b1f8f643ab3e453f0551db3140c5621ca55de96a5d"},
	"KANDER-LOADING-RULES.md":       {"e65cfb500af39e4322585afe8bf5048bd939549080f8b9f5018869b3758ee428"},
	"KANDER-REPORTING-RULES.md":     {"5743b7f4ae40a2d665ad89e00243f65b8ddaab6b3c20833be8c100922172ac62", "3c7f47254f74e095abacdb759b18fe2807dee83a3ef03c876ea2c4233498a151"},
	"KANDER-REVIEW-RULES.md":        {"84f31f4dcc2cfc4d44eefe811f60f523c08be3e4d62d85ba303ce54f4d177abf", "9a22020d079d00247ed3cfcf6e2cd2c9ab1894170cdb4e1663896f6781cbe938", "2ff960a64ed466aef5aecb83718ac259b36bdb208f6a750d141ef6e2cc8c8de8", "a5c8fa41578b00dd8fba3f254c6e24b115f57f04238d114eb888f2de14780090", "67c458ce55ace7eede3fef807cf2fefed8d6899861cfc74176375d3533db8176"},
	"KANDER-TASK-GROUP-RULES.md":    {"dfcacf126b2766018d8010055fc7e9e95b88407c17c47b31299788c85d52b251", "0fbb6ca5a497d23769f5e82dcda08803b91ff18caf00d984536daed693428e12"},
	"KANDER-TASK-INTAKE-RULES.md":   {"9596d928014a15746a8d088775045674c09b9461e077458d022cbb306a0c002d"},
}

func isPreviousOfficial(name, digest string) bool {
	return slices.Contains(previousOfficialHashes[name], digest)
}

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

// RuleReplacement records one modified rule file ReplaceModifiedRules restored: Backup is
// the absolute path that now holds the exact pre-replacement content.
type RuleReplacement struct {
	Name   string
	Backup string
}

// RuleReplaceFailure records one modified rule file that could not be restored. The file
// and its rules-state stamp are left untouched, so InspectRules still reports it modified.
type RuleReplaceFailure struct {
	Name string
	Err  error
}

// ModifiedRulesResult reports the per-file outcome of ReplaceModifiedRules.
type ModifiedRulesResult struct {
	Replaced []RuleReplacement
	Failed   []RuleReplaceFailure
}

// ReplaceModifiedRules backs up every named locally modified rule file and then installs
// the embedded copy, converging the file's rules-state stamp. Each file is independent: a
// backup or replace failure is recorded under Failed and the remaining files still run. The
// stamp file is saved once after the loop, so a save failure is the function error while the
// per-file results stay returned for diagnosis. Names are processed in the given order.
func ReplaceModifiedRules(paths config.InstallPaths, names []string) (ModifiedRulesResult, error) {
	var result ModifiedRulesResult
	state, err := loadRulesState(paths)
	if err != nil {
		return result, err
	}
	if err := fs.EnsureInheritedDirectoryPath(paths.RulesDir); err != nil {
		return result, err
	}
	if state.Files == nil {
		state.Files = map[string]string{}
	}
	changed := false
	for _, name := range names {
		replacement, fail := replaceModifiedRule(paths, name)
		if fail != nil {
			result.Failed = append(result.Failed, *fail)
			continue
		}
		data, err := rules.File(name)
		if err != nil {
			result.Failed = append(result.Failed, RuleReplaceFailure{Name: name, Err: err})
			continue
		}
		state.Files[name] = fileHash(data)
		changed = true
		result.Replaced = append(result.Replaced, *replacement)
	}
	if !changed {
		return result, nil
	}
	return result, saveRulesState(paths, state)
}

// replaceModifiedRule backs up the installed copy of name and replaces it with the embedded
// file. The backup must exist before the destination is touched, so a failed backup leaves
// the local edit in place. A reparse point stays user-managed: the file is not
// backed up or replaced and the failure names that boundary.
func replaceModifiedRule(paths config.InstallPaths, name string) (*RuleReplacement, *RuleReplaceFailure) {
	fail := func(err error) (*RuleReplacement, *RuleReplaceFailure) {
		return nil, &RuleReplaceFailure{Name: name, Err: err}
	}
	data, ok, err := readInstalledRule(paths, name)
	if err != nil {
		return fail(err)
	}
	if !ok {
		return fail(fmt.Errorf("%s", config.Text("install.rule_replace_missing", name)))
	}
	dest := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
	if fs.IsReparsePoint(dest) {
		return fail(fmt.Errorf("%s", config.Text("install.rule_backup_refused_link", name)))
	}
	backup, err := uniqueRuleBackupPath(paths.RulesDir, name)
	if err != nil {
		return fail(err)
	}
	anchor, err := fileAnchor(backup)
	if err != nil {
		return fail(err)
	}
	// replace=false publishes exclusively: a backup path taken between the uniqueness
	// check and the write fails instead of overwriting somebody else's file.
	if err := fs.WriteBytesAtomicInherited(anchor, backup, data, false); err != nil {
		return fail(err)
	}
	embedded, err := rules.File(name)
	if err != nil {
		return fail(err)
	}
	wrote, err := writeRule(paths, name, embedded)
	if err != nil {
		return fail(err)
	}
	if !wrote {
		return fail(fmt.Errorf("%s", config.Text("install.rule_backup_refused_link", name)))
	}
	return &RuleReplacement{Name: name, Backup: backup}, nil
}

// uniqueRuleBackupPath picks a timestamped backup name for name inside dir that no existing
// entry claims, including earlier backups from the same second.
func uniqueRuleBackupPath(dir, name string) (string, error) {
	stamp := time.Now().Format("20060102-150405")
	base := name + ".backup-" + stamp
	candidate := filepath.Join(dir, filepath.FromSlash(base))
	for suffix := 1; ; suffix++ {
		_, err := os.Lstat(candidate)
		if err != nil {
			if os.IsNotExist(err) {
				return candidate, nil
			}
			return "", err
		}
		candidate = filepath.Join(dir, filepath.FromSlash(fmt.Sprintf("%s-%d", base, suffix)))
	}
}
