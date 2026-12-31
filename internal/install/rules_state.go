package install

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/dualface/kander/v2/rules"
)

const stateFileName = rulespack.StateFileName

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
	return slices.Contains(previousOfficialHashes[name], digest) || slices.Contains(retiredOfficialHashes[name], digest)
}

type rulesState struct {
	KanderVersion string            `json:"kander_version,omitempty"`
	Source        string            `json:"source,omitempty"`
	Files         map[string]string `json:"files"`
	Pending       map[string]string `json:"pending,omitempty"`
}

type RulesReport struct {
	Missing  []string
	Outdated []string
	Modified []string
}

func loadRulesState(paths config.InstallPaths) (rulesState, error) {
	state := rulesState{Files: map[string]string{}}
	data, ok, err := readAnchoredIfExists(filepath.Join(paths.RulesDir, stateFileName))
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
	return writeAnchored(filepath.Join(paths.RulesDir, stateFileName), append(payload, '\n'), true)
}

func fileHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func readInstalledRule(paths config.InstallPaths, name string) ([]byte, bool, error) {
	path := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
	if fs.IsReparsePoint(path) {
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return data, err == nil, err
	}
	return readAnchoredIfExists(path)
}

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
		if fs.IsReparsePoint(dest) {
			if got != want {
				report.Modified = append(report.Modified, name)
			}
			continue
		}
		stamped := state.Files[name]
		pending := state.Pending[name]
		if stamped != "" || pending != "" {
			if got != stamped && got != pending {
				report.Modified = append(report.Modified, name)
			} else if got != want {
				report.Outdated = append(report.Outdated, name)
			}
			continue
		}
		if got != want {
			if isPreviousOfficial(name, got) {
				report.Outdated = append(report.Outdated, name)
			} else {
				report.Modified = append(report.Modified, name)
			}
		}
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
	return digest, digest == fileHash(embedded)
}

func writeRule(paths config.InstallPaths, name string, data []byte) (bool, error) {
	dest := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
	if err := rejectDest(dest); err != nil {
		return false, err
	}
	if fs.IsReparsePoint(dest) {
		return false, nil
	}
	if err := fs.EnsureInheritedDirectoryPath(filepath.Dir(dest)); err != nil {
		return false, err
	}
	if err := writeAnchored(dest, data, true); err != nil {
		return false, err
	}
	return true, nil
}

type RulesRepair struct {
	Removed      []string
	Rewritten    []string
	Created      []string
	Updated      []string
	StateChanged bool
}

var retiredRuleNames = []string{
	"KANDER-TASK-GROUP-RULES.md",
	"snippets/commands/README.md",
	"snippets/commands/coordinator.md",
	"snippets/commands/dispatch.md",
	"snippets/commands/events.md",
	"snippets/commands/orchestrate.md",
	"snippets/commands/policy.md",
	"snippets/coordinator-checkpoints.md",
	"snippets/execute-group-member.md",
	"snippets/orchestrate-integrate.md",
	"snippets/orchestrate-review.md",
	"snippets/orchestrate-sessions.md",
	"snippets/orchestrate-start.md",
	"snippets/report-orchestration.md",
	"snippets/self-executed-group.md",
	"snippets/wrap-up.md",
	"templates/README.md",
	"templates/prompt/dispatch-bound.md",
	"templates/prompt/dispatch.md",
	"templates/prompt/orchestrate.md",
}

func (r *RulesRepair) removeRetired(paths config.InstallPaths, state rulesState) (bool, error) {
	changed := false
	for _, name := range retiredRuleNames {
		digest, managed := state.Files[name]
		path := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
		info, err := os.Lstat(path)
		if err != nil && !os.IsNotExist(err) {
			return false, err
		}
		if err == nil && info.Mode().IsRegular() && !fs.IsReparsePoint(path) {
			data, exists, err := readAnchoredIfExists(path)
			if err != nil {
				return false, err
			}
			if exists {
				got := fileHash(data)
				if (managed && got == digest) || (!managed && isPreviousOfficial(name, got)) {
					removed, err := removeAnchored(path)
					if err != nil {
						return false, err
					}
					if removed {
						r.Removed = append(r.Removed, name)
					}
				}
			}
		}
		if managed {
			delete(state.Files, name)
			changed = true
		}
	}
	return changed, nil
}

func (r *RulesRepair) removePackageExtras(paths config.InstallPaths, state *rulesState, extraVersionFiles map[string]string) (bool, error) {
	if state.Source != rulesSourcePackage && len(state.Pending) == 0 && len(extraVersionFiles) == 0 {
		return false, nil
	}
	embedded := make(map[string]struct{}, len(rules.Names()))
	for _, name := range rules.Names() {
		embedded[name] = struct{}{}
	}
	candidates := map[string]struct{}{}
	for name := range state.Files {
		if _, ok := embedded[name]; !ok && rulespack.ValidateRuleName(name) == nil {
			candidates[name] = struct{}{}
		}
	}
	for name := range state.Pending {
		if _, ok := embedded[name]; !ok && rulespack.ValidateRuleName(name) == nil {
			candidates[name] = struct{}{}
		}
	}
	for name := range extraVersionFiles {
		if _, ok := embedded[name]; !ok && rulespack.ValidateRuleName(name) == nil {
			candidates[name] = struct{}{}
		}
	}
	changed := false
	for _, name := range slices.Sorted(maps.Keys(candidates)) {
		path := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
		info, err := os.Lstat(path)
		if err != nil && !os.IsNotExist(err) {
			return false, err
		}
		if err == nil && info.Mode().IsRegular() && !fs.IsReparsePoint(path) {
			data, exists, err := readAnchoredIfExists(path)
			if err != nil {
				return false, err
			}
			if exists {
				got := fileHash(data)
				if (state.Files[name] != "" && got == state.Files[name]) ||
					(state.Pending[name] != "" && got == state.Pending[name]) ||
					(extraVersionFiles[name] != "" && got == extraVersionFiles[name]) {
					removed, err := removeAnchored(path)
					if err != nil {
						return false, err
					}
					if removed {
						r.Removed = append(r.Removed, name)
					}
				}
			}
		}
		if _, ok := state.Files[name]; ok {
			delete(state.Files, name)
			changed = true
		}
	}
	if len(state.Pending) > 0 {
		state.Pending = nil
		changed = true
	}
	if state.Source != "" {
		state.Source = ""
		changed = true
	}
	return changed, nil
}

func RepairRules(paths config.InstallPaths) (RulesRepair, error) {
	return repairRulesWithExtras(paths, nil)
}

func RepairEmbeddedRulesFromVersion(paths config.InstallPaths, extraVersionFiles map[string]string) (RulesRepair, error) {
	return repairRulesWithExtras(paths, extraVersionFiles)
}

func repairRulesWithExtras(paths config.InstallPaths, extraVersionFiles map[string]string) (RulesRepair, error) {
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
	changed, err := result.removeRetired(paths, state)
	if err != nil {
		return result, err
	}
	extrasChanged, err := result.removePackageExtras(paths, &state, extraVersionFiles)
	if err != nil {
		return result, err
	}
	if extrasChanged {
		changed = true
	}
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
		want, err := rules.Hash(name)
		if err != nil {
			return result, err
		}
		if state.Files[name] == want {
			continue
		}
		data, ok, err := readInstalledRule(paths, name)
		if err != nil {
			return result, err
		}
		if !ok {
			continue
		}
		if fileHash(data) != want {
			continue
		}
		state.Files[name] = want
		changed = true
	}
	if running := version.String(); state.KanderVersion != running {
		state.KanderVersion = running
		changed = true
	}
	if !changed {
		return result, nil
	}
	result.StateChanged = true
	return result, saveRulesState(paths, state)
}

func RulesStatePath(paths config.InstallPaths) string {
	return filepath.Join(paths.RulesDir, stateFileName)
}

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
	if removed, _ := removeAnchored(link); removed {
		return link
	}
	return ""
}

type RuleReplacement struct {
	Name   string
	Backup string
}

type RuleReplaceFailure struct {
	Name string
	Err  error
}

type ModifiedRulesResult struct {
	Replaced []RuleReplacement
	Failed   []RuleReplaceFailure
}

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
	state.KanderVersion = version.String()
	state.Pending = nil
	state.Source = ""
	return result, saveRulesState(paths, state)
}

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
	if err := writeAnchored(backup, data, false); err != nil {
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
