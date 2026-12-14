package config

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/projectpolicy"
	"github.com/dualface/kander/v2/internal/testassert"
)

func validPolicyDocument() map[string]any {
	return map[string]any{
		"git":            map[string]any{"branch_mode": "main-only"},
		"review_stages":  map[string]any{"large": map[string]any{"PMQA": "required", "Security": "skip"}, "small": map[string]any{"PMQA": "auto", "Security": "auto"}},
		"agent_language": "zh-CN",
		"issue":          map[string]any{"result_on_done": "ask"},
	}
}

func policyJSON(t *testing.T, doc map[string]any) []byte {
	t.Helper()
	data, err := json.Marshal(doc)
	testassert.NoErr(t, err)
	return data
}

func policyProblems(t *testing.T, err error) *PolicyProblems {
	t.Helper()
	var problems *PolicyProblems
	testassert.True(t, errors.As(err, &problems), "error %v is not a *PolicyProblems", err)
	return problems
}

func TestValidatePolicyValuesAcceptsTheFourValues(t *testing.T) {
	testassert.True(t, slices.Equal(PolicyKeys, []string{"git", "review_stages", "agent_language", "issue"}), "policy keys %v", PolicyKeys)
	values, err := ValidatePolicyValues(policyJSON(t, validPolicyDocument()))
	testassert.NoErr(t, err)
	testassert.False(t, values.Git.BranchMode != "main-only" || values.ReviewStages["large"]["PMQA"] != "required" || values.AgentLanguage != "zh-CN" || values.Issue.ResultOnDone != "ask", "values = %+v", values)
}

func TestValidatePolicyValuesListsEveryMissingValue(t *testing.T) {
	for _, key := range PolicyKeys {
		doc := validPolicyDocument()
		delete(doc, key)
		problems := policyProblems(t, func() error { _, err := ValidatePolicyValues(policyJSON(t, doc)); return err }())
		testassert.CheckTrue(t, slices.Equal(problems.Missing, []string{key}), "without %s: missing %v", key, problems.Missing)
	}
	doc := validPolicyDocument()
	doc["git"] = map[string]any{}
	doc["review_stages"].(map[string]any)["small"] = map[string]any{"PMQA": "auto"}
	problems := policyProblems(t, func() error { _, err := ValidatePolicyValues(policyJSON(t, doc)); return err }())
	testassert.True(t, slices.Equal(problems.Missing, []string{"git.branch_mode", "review_stages.small.Security"}), "missing %v", problems.Missing)
}

func TestValidatePolicyValuesRefusesAndListsUnknownKeys(t *testing.T) {
	doc := validPolicyDocument()
	doc["launcher"] = "tmux"
	doc["git"].(map[string]any)["future"] = true
	doc["issue"].(map[string]any)["future"] = true
	doc["review_stages"].(map[string]any)["medium"] = map[string]any{"PMQA": "auto"}
	doc["review_stages"].(map[string]any)["large"].(map[string]any)["Design"] = "auto"
	_, err := ValidatePolicyValues(policyJSON(t, doc))
	problems := policyProblems(t, err)
	want := []string{"launcher", "git.future", "issue.future", "review_stages.medium", "review_stages.large.Design"}
	testassert.True(t, slices.Equal(problems.Unknown, want), "unknown %v, want %v", problems.Unknown, want)
	for _, key := range want {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("message %q does not name %s", err.Error(), key)
		}
	}
}

func TestValidatePolicyValuesRefusesInvalidValues(t *testing.T) {
	cases := map[string]func(map[string]any){
		"branch mode": func(d map[string]any) { d["git"] = map[string]any{"branch_mode": "trunk"} },
		"stage mode": func(d map[string]any) {
			d["review_stages"].(map[string]any)["small"].(map[string]any)["PMQA"] = "always"
		},
		"stage structure":  func(d map[string]any) { d["review_stages"] = "auto" },
		"mixed stages":     func(d map[string]any) { d["review_stages"] = map[string]any{"large": map[string]any{}, "PMQA": "auto"} },
		"agent language":   func(d map[string]any) { d["agent_language"] = "" },
		"result on done":   func(d map[string]any) { d["issue"] = map[string]any{"result_on_done": "always"} },
		"section is array": func(d map[string]any) { d["issue"] = []any{"auto"} },
	}
	for name, mutate := range cases {
		doc := validPolicyDocument()
		mutate(doc)
		_, err := ValidatePolicyValues(policyJSON(t, doc))
		if problems := policyProblems(t, err); len(problems.Invalid) == 0 {
			t.Errorf("%s: no invalid value reported: %+v", name, problems)
		}
	}
	testassert.Err(t, testassert.ErrOf(ValidatePolicyValues([]byte(`["git"]`))), "an array document was accepted")
}

func TestValidatePolicyValuesNormalizesStages(t *testing.T) {
	doc := validPolicyDocument()
	doc["review_stages"] = map[string]any{"PMQA": "required", "Security": "skip"}
	values, err := ValidatePolicyValues(policyJSON(t, doc))
	testassert.NoErr(t, err)
	for _, scale := range TaskScales {
		testassert.False(t, values.ReviewStages[scale]["PMQA"] != "required" || values.ReviewStages[scale]["Security"] != "skip", "stages %v", values.ReviewStages)
	}
}

// A policy that an earlier version wrote carries the retired rule module
// switches; every policy path accepts it with any value and drops the key.
func TestPolicyValuesDropTheRetiredRulesKey(t *testing.T) {
	for name, value := range retiredRulesValues {
		doc := validPolicyDocument()
		doc["rules"] = value
		data := policyJSON(t, doc)
		values, err := ValidatePolicyValues(data)
		testassert.NoErr(t, err, "%s: ValidatePolicyValues", name)
		encoded, err := json.Marshal(values)
		testassert.NoErr(t, err)
		testassert.NotContains(t, string(encoded), `"rules"`, "%s: validated values keep rules: %s", name, encoded)
		_, ignored, err := ReadPolicyValues(data)
		testassert.False(t, err != nil || len(ignored) != 0, "%s: ReadPolicyValues ignored %v err %v", name, ignored, err)
		merged, err := MergePolicyValues(data, values)
		testassert.NoErr(t, err)
		testassert.NotContains(t, string(merged), `"rules"`, "%s: a merged write keeps rules: %s", name, merged)
		stripped := WithoutRetiredPolicyKeys(data)
		testassert.NotContains(t, string(stripped), `"rules"`, "%s: WithoutRetiredPolicyKeys kept rules: %s", name, stripped)
		testassert.NoErr(t, testassert.ErrOf(ValidatePolicyValues(stripped)), "%s: the stripped document no longer validates", name)
	}
	for _, path := range PolicyLeafPaths() {
		testassert.False(t, strings.HasPrefix(path, "rules"), "policy leaf path %s", path)
	}
	plain := policyJSON(t, validPolicyDocument())
	if got := WithoutRetiredPolicyKeys(plain); string(got) != string(plain) {
		t.Fatalf("a document without rules changed: %s", got)
	}
}

func TestReadPolicyValuesIgnoresUnknownKeysButNotMissingValues(t *testing.T) {
	doc := validPolicyDocument()
	doc["git"].(map[string]any)["future"] = true
	doc["future_section"] = map[string]any{"a": 1}
	values, ignored, err := ReadPolicyValues(policyJSON(t, doc))
	testassert.NoErr(t, err)
	testassert.False(t, !slices.Equal(ignored, []string{"future_section", "git.future"}) || values.Git.BranchMode != "main-only", "ignored %v values %+v", ignored, values)
	delete(doc, "agent_language")
	if _, _, err := ReadPolicyValues(policyJSON(t, doc)); err == nil {
		t.Fatal("a missing value was accepted")
	}
}

// isolatePolicyClient gives a test its own scope config, client home and working directory, and
// returns the client home.
func isolatePolicyClient(t *testing.T, scope map[string]any) (home, scopePath string) {
	t.Helper()
	root := t.TempDir()
	home = filepath.Join(root, "client")
	t.Setenv(EnvClientHome, home)
	scopePath = filepath.Join(root, "scope", "config.json")
	t.Setenv(EnvConfig, scopePath)
	doc := map[string]any{
		"schema_version": SchemaVersion, "welcome_complete": true, "kanban_agent": "codex", "launcher": "auto",
		"reviewers": map[string]any{}, "server": map[string]any{"url": "http://Example.test:7878/"}, "project": map[string]any{"name": "golf"},
	}
	for key, value := range scope {
		doc[key] = value
	}
	writeJSONFile(t, scopePath, doc)
	work := filepath.Join(root, "work")
	testassert.NoErr(t, os.MkdirAll(work, 0o755))
	t.Chdir(work)
	return home, scopePath
}

func storePolicy(t *testing.T, home string, snapshot PolicySnapshot) bool {
	t.Helper()
	stored, err := StorePolicy(home, "http://example.test:7878", ProjectIDForName("golf"), snapshot)
	testassert.NoErr(t, err)
	return stored
}

func policySnapshot(t *testing.T, epoch string, revision uint64, doc map[string]any) PolicySnapshot {
	return PolicySnapshot{Epoch: epoch, Revision: revision, Values: policyJSON(t, doc), UpdatedAt: time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC), UpdatedBy: "dev"}
}

func TestLoadAppliesTheCachedPolicyOverTheFilesAndListsReplacedValues(t *testing.T) {
	home, scopePath := isolatePolicyClient(t, map[string]any{
		"git":           map[string]any{"branch_mode": "main-develop"},
		"review_stages": map[string]any{"large": map[string]any{"PMQA": "auto", "Security": "auto"}},
		"launcher":      "auto",
	})
	overlayPath := filepath.Join(mustGetwd(t), OverlayFilename)
	writeJSONFile(t, overlayPath, map[string]any{"agent_language": "ja", "issue": map[string]any{"result_on_done": "off"}})
	storePolicy(t, home, policySnapshot(t, "e1", 3, validPolicyDocument()))
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	want, _ := ValidatePolicyValues(policyJSON(t, validPolicyDocument()))
	if !reflect.DeepEqual(PolicyValuesOf(cfg), want) {
		t.Fatalf("values %+v, want %+v", PolicyValuesOf(cfg), want)
	}
	if cfg.Launcher != "auto" || cfg.Policy.Status() != (PolicyStatus{Epoch: "e1", Revision: 3, Source: PolicySourceServerCache}) {
		t.Fatalf("launcher %q status %+v", cfg.Launcher, cfg.Policy.Status())
	}
	overrides := map[string]PolicyOverride{}
	for _, o := range cfg.Policy.Overrides {
		overrides[o.Path] = o
	}
	checks := []PolicyOverride{
		{Path: "git.branch_mode", Source: scopePath, Local: "main-develop", Policy: "main-only"},
		{Path: "review_stages.large.PMQA", Source: scopePath, Local: "auto", Policy: "required"},
		{Path: "review_stages.large.Security", Source: scopePath, Local: "auto", Policy: "skip"},
		{Path: "agent_language", Source: overlayPath, Local: "ja", Policy: "zh-CN"},
		{Path: "issue.result_on_done", Source: overlayPath, Local: "off", Policy: "ask"},
	}
	for _, check := range checks {
		if got := overrides[check.Path]; got != check {
			t.Errorf("override %s = %+v, want %+v", check.Path, got, check)
		}
	}
	testassert.CheckEq(t, len(overrides), len(checks), "overrides %+v", cfg.Policy.Overrides)
	testassert.True(t, hasPolicyNotice(cfg, NoticePolicyOverride), "no override notice")
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	testassert.NoErr(t, err)
	return dir
}

func hasPolicyNotice(cfg *Config, code string) bool {
	return slices.ContainsFunc(cfg.Policy.Notices, func(n PolicyNotice) bool { return n.Code == code })
}

func TestLoadKeepsLocalValuesWithoutAUsablePolicy(t *testing.T) {
	cases := []struct {
		name   string
		cache  func(t *testing.T, home string)
		notice string
	}{
		{"missing", func(*testing.T, string) {}, NoticePolicyCacheMissing},
		{"unset", func(t *testing.T, home string) { storePolicy(t, home, PolicySnapshot{}) }, NoticePolicyUnset},
		{"damaged", func(t *testing.T, home string) {
			path := PolicyCachePath(home, "http://example.test:7878", ProjectIDForName("golf"))
			testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o700))
			testassert.NoErr(t, os.WriteFile(path, []byte("{not json"), 0o600))
		}, NoticePolicyCacheInvalid},
		{"invalid values", func(t *testing.T, home string) {
			doc := validPolicyDocument()
			delete(doc, "agent_language")
			storePolicy(t, home, policySnapshot(t, "e1", 1, doc))
		}, NoticePolicyCacheInvalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home, _ := isolatePolicyClient(t, map[string]any{"git": map[string]any{"branch_mode": "main-develop"}})
			c.cache(t, home)
			cfg, err := Load(false)
			testassert.NoErr(t, err)
			testassert.False(t, cfg.Git.BranchMode != "main-develop" || cfg.Policy.Status().Source != PolicySourceLocal || !hasPolicyNotice(cfg, c.notice), "branch mode %q policy %+v", cfg.Git.BranchMode, cfg.Policy)
			testassert.True(t, // The next refresh replaces whatever the cache held.
				storePolicy(t, home, policySnapshot(t, "e9", 1, validPolicyDocument())), "the refresh did not replace the cache")
			if cfg := loadedPolicyConfig(t); cfg.Git.BranchMode != "main-only" || cfg.Policy.Revision != 1 {
				t.Fatalf("after the refresh: %q %+v", cfg.Git.BranchMode, cfg.Policy)
			}
		})
	}
}

func TestLoadWithoutAProjectHasNoPolicyRemark(t *testing.T) {
	isolatePolicyClient(t, map[string]any{"project": map[string]any{}})
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	testassert.False(t, len(cfg.Policy.Notices) != 0 || cfg.Policy.Status() != (PolicyStatus{Source: PolicySourceLocal}), "policy %+v", cfg.Policy)
}

func TestLoadIgnoresUnknownCachedKeysAndTheRetiredRulesKey(t *testing.T) {
	home, _ := isolatePolicyClient(t, nil)
	doc := validPolicyDocument()
	doc["rules"] = map[string]any{"review": false, "future_module": true}
	storePolicy(t, home, policySnapshot(t, "e1", 2, doc))
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	testassert.False(t, cfg.Git.BranchMode != "main-only" || cfg.Policy.Source != PolicySourceServerCache || hasPolicyNotice(cfg, NoticePolicyIgnored), "a cached policy with only the retired rules key: branch mode %q policy %+v", cfg.Git.BranchMode, cfg.Policy)
	doc["future_section"] = map[string]any{"a": 1}
	storePolicy(t, home, policySnapshot(t, "e1", 3, doc))
	cfg, err = Load(false)
	testassert.NoErr(t, err)
	testassert.False(t, cfg.Policy.Source != PolicySourceServerCache || !hasPolicyNotice(cfg, NoticePolicyIgnored), "policy %+v", cfg.Policy)
	for _, notice := range cfg.Policy.Notices {
		testassert.NotContains(t, notice.Message, "rules", "a notice names the retired rules key: %+v", notice)
	}
}

func TestStorePolicyWritesOnlyANewerPolicyVersion(t *testing.T) {
	home, _ := isolatePolicyClient(t, nil)
	read := func() PolicyCache {
		return ReadPolicyCache(home, "http://EXAMPLE.test:7878/", ProjectIDForName("golf"))
	}
	testassert.True(t, storePolicy(t, home, policySnapshot(t, "e1", 2, validPolicyDocument())), "the first policy was not stored")
	testassert.False(t, storePolicy(t, home, policySnapshot(t, "e1", 1, validPolicyDocument())) || storePolicy(t, home, policySnapshot(t, "e1", 2, validPolicyDocument())), "an older or equal policy version replaced the cache")
	if got := read(); got.Status != PolicyCacheSet || got.Snapshot.Revision != 2 {
		t.Fatalf("cache %+v", got)
	}
	testassert.False(t, !storePolicy(t, home, policySnapshot(t, "e1", 3, validPolicyDocument())) || !storePolicy(t, home, policySnapshot(t, "e2", 1, validPolicyDocument())), "a newer revision or another epoch was not stored")
	testassert.True(t, storePolicy(t, home, PolicySnapshot{}), "an unset answer did not replace the cached policy")
	if got := read(); got.Status != PolicyCacheUnset || len(got.Snapshot.Values) != 0 {
		t.Fatalf("cache %+v", got)
	}
	testassert.False(t, storePolicy(t, home, PolicySnapshot{}), "a second unset answer was written again")
}

func TestPolicyCacheIsPrivateAtomicAndRefusesLinks(t *testing.T) {
	home, _ := isolatePolicyClient(t, nil)
	storePolicy(t, home, policySnapshot(t, "e1", 1, validPolicyDocument()))
	path := PolicyCachePath(home, "http://example.test:7878", ProjectIDForName("golf"))
	entries, err := os.ReadDir(filepath.Dir(path))
	testassert.NoErr(t, err)
	for _, entry := range entries {
		if name := entry.Name(); name != filepath.Base(path) && name != filepath.Base(path)+".lock" {
			t.Errorf("a temporary file stayed behind: %s", name)
		}
	}
	if runtime.GOOS != "windows" {
		for _, check := range []struct {
			path string
			mode os.FileMode
		}{{path, 0o600}, {filepath.Dir(path), 0o700}, {home, 0o700}} {
			info, err := os.Stat(check.path)
			testassert.NoErr(t, err)
			if info.Mode().Perm() != check.mode {
				t.Errorf("%s has mode %v, want %v", check.path, info.Mode().Perm(), check.mode)
			}
		}
	}
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(target, data, 0o600))
	testassert.NoErr(t, os.Remove(path))
	if err := os.Symlink(target, path); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if got := ReadPolicyCache(home, "http://example.test:7878", ProjectIDForName("golf")); got.Status != PolicyCacheInvalid {
		t.Fatalf("a symlinked cache read as %v", got.Status)
	}
	if _, err := StorePolicy(home, "http://example.test:7878", ProjectIDForName("golf"), policySnapshot(t, "e1", 2, validPolicyDocument())); err == nil {
		if info, lerr := os.Lstat(path); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			t.Fatal("the store wrote through the symlink")
		}
	}
	if after, _ := os.ReadFile(target); string(after) != string(data) {
		t.Fatal("the symlink target changed")
	}
}

func TestPolicyCacheKeysByCanonicalOriginAndProjectID(t *testing.T) {
	testassert.Eq(t, PolicyCachePath("/h", "HTTP://Example.TEST:7878/", "p-1"), PolicyCachePath("/h", "http://example.test:7878", "p-1"), "two spellings of one server do not share a cache")
	testassert.False(t, PolicyCachePath("/h", "http://example.test:7878", "p-1") == PolicyCachePath("/h", "http://example.test:7879", "p-1") ||
		PolicyCachePath("/h", "http://example.test:7878", "p-1") == PolicyCachePath("/h", "http://example.test:7878", "p-2"), "different servers or projects share a cache")
	home, _ := isolatePolicyClient(t, nil)
	storePolicy(t, home, policySnapshot(t, "e1", 1, validPolicyDocument()))
	// A cache file copied under the name of another project is never applied.
	source := PolicyCachePath(home, "http://example.test:7878", ProjectIDForName("golf"))
	other := PolicyCachePath(home, "http://example.test:7878", ProjectIDForName("chess"))
	data, err := os.ReadFile(source)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(other, data, 0o600))
	if got := ReadPolicyCache(home, "http://example.test:7878", ProjectIDForName("chess")); got.Status != PolicyCacheInvalid {
		t.Fatalf("a foreign cache read as %v", got.Status)
	}
}

func TestConfigWritesNeverStoreCachedPolicyValues(t *testing.T) {
	home, scopePath := isolatePolicyClient(t, map[string]any{"git": map[string]any{"branch_mode": "main-develop"}})
	overlayPath := filepath.Join(mustGetwd(t), OverlayFilename)
	writeJSONFile(t, overlayPath, map[string]any{"agent_language": "ja"})
	storePolicy(t, home, policySnapshot(t, "e1", 1, validPolicyDocument()))
	loaded, err := Load(false)
	testassert.False(t, err != nil || loaded.Git.BranchMode != "main-only", "policy not applied: %v %+v", err, loaded)
	testassert.NoErr(t, testassert.
		// Update, Save of a scope read, the sparse overlay write and the doctor repair start from
		// the files themselves.
		ErrOf(Update(func(cfg *Config) error { cfg.Launcher = "auto"; return nil })))
	scope, err := LoadScope(false)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(Save(scope)))
	overlay, err := ReadOverlayFile(overlayPath)
	testassert.NoErr(t, err)
	edited := CloneOverlay(overlay)
	OverlaySet(edited, "tmux", "launcher")
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(overlayPath, edited, overlay)))
	if _, _, err := Repair(nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{scopePath, overlayPath} {
		data, err := os.ReadFile(path)
		testassert.NoErr(t, err)
		for _, value := range []string{"main-only", "zh-CN", `"required"`, `"ask"`} {
			testassert.CheckNotContains(t, string(data), value, "%s holds the policy value %s:\n%s", path, value, data)
		}
	}
}

func loadedPolicyConfig(t *testing.T) *Config {
	t.Helper()
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	return cfg
}

// Save refuses a configuration that holds more than the scope file: a Load result with an
// overlay or a policy, and the display of kander config. The scope file stays as it was, and
// Update still changes a host setting.
func TestSaveRefusesLoadedAndDisplayedConfigurations(t *testing.T) {
	home, scopePath := isolatePolicyClient(t, map[string]any{"git": map[string]any{"branch_mode": "main-develop"}})
	before, err := os.ReadFile(scopePath)
	testassert.NoErr(t, err)
	refused := func(name string, cfg *Config) {
		t.Helper()
		cfg.TUI.Columns = 4
		if _, err := Save(cfg); err == nil || err.Error() != Text("config.save_layered_config") {
			t.Fatalf("%s: Save returned %v", name, err)
		}
		if after, _ := os.ReadFile(scopePath); string(after) != string(before) {
			t.Fatalf("%s: the scope file changed:\n%s", name, after)
		}
	}
	// A project overlay, no policy.
	writeJSONFile(t, filepath.Join(mustGetwd(t), OverlayFilename), map[string]any{"agent_language": "ja"})
	refused("overlay", loadedPolicyConfig(t))
	// A cached policy.
	storePolicy(t, home, policySnapshot(t, "e1", 1, validPolicyDocument()))
	refused("policy", loadedPolicyConfig(t))
	layered, err := LoadWithDisplay(false)
	testassert.NoErr(t, err)
	refused("display", layered.Display)
	refused("loaded", layered.Loaded)
	// A configuration a server policy was applied to.
	scope, err := LoadScope(false)
	testassert.NoErr(t, err)
	ApplyServerPolicy(scope, policySnapshot(t, "e1", 2, validPolicyDocument()))
	refused("server policy", scope)
	testassert.
		// The scope read and Update still save.
		NoErr(t, testassert.ErrOf(Update(func(cfg *Config) error { cfg.TUI.Columns = 4; return nil })))
	plain, err := LoadScope(false)
	testassert.NoErr(t, err)
	testassert.False(t, plain.TUI.Columns != 4 || plain.Git.BranchMode != "main-develop" || plain.AgentLanguage == "ja", "scope after update: %+v", plain)
	testassert.NoErr(t, testassert.ErrOf(Save(plain)), "a scope read could not be saved")
}

// A review_stages section with both scale and role keys is refused and still names its unknown keys.
func TestValidatePolicyValuesNamesUnknownStageKeysOfAMixedSection(t *testing.T) {
	doc := validPolicyDocument()
	doc["review_stages"] = map[string]any{"large": map[string]any{"PMQA": "auto", "Security": "auto", "future": "auto"}, "PMQA": "auto", "future": "x"}
	_, err := ValidatePolicyValues(policyJSON(t, doc))
	problems := policyProblems(t, err)
	testassert.False(t, !slices.Equal(problems.Unknown, []string{"review_stages.future", "review_stages.large.future"}) || len(problems.Invalid) == 0, "problems %+v", problems)
}

// TestPolicyCacheKernelRefinement verifies that PolicyCache.Behind and
// PolicyRefresh.Store match the formally proved projectpolicy CacheBehind and
// CacheStore transitions across all four PolicyCacheStatus values, including
// the Missing/Invalid rev=0 contrast and uint64 boundary revisions.
func TestPolicyCacheKernelRefinement(t *testing.T) {
	t.Run("Behind matches CacheBehind across all statuses and boundaries", func(t *testing.T) {
		type tc struct {
			name   string
			cache  PolicyCache
			epoch  string
			rev    uint64
			wantOK bool
		}
		cases := []tc{
			{"missing_rev0", PolicyCache{Status: PolicyCacheMissing}, "", 0, false},
			{"missing_rev1", PolicyCache{Status: PolicyCacheMissing}, "e1", 1, true},
			{"invalid_rev0", PolicyCache{Status: PolicyCacheInvalid}, "", 0, false},
			{"invalid_rev1", PolicyCache{Status: PolicyCacheInvalid}, "e1", 1, true},
			{"unset_same_rev0", PolicyCache{Status: PolicyCacheUnset}, "", 0, false},
			{"unset_to_set", PolicyCache{Status: PolicyCacheUnset}, "e1", 1, true},
			{"set_older_same_epoch", PolicyCache{Status: PolicyCacheSet, Snapshot: PolicySnapshot{Epoch: "e1", Revision: 5}}, "e1", 4, false},
			{"set_equal_same_epoch", PolicyCache{Status: PolicyCacheSet, Snapshot: PolicySnapshot{Epoch: "e1", Revision: 5}}, "e1", 5, false},
			{"set_newer_same_epoch", PolicyCache{Status: PolicyCacheSet, Snapshot: PolicySnapshot{Epoch: "e1", Revision: 5}}, "e1", 6, true},
			{"set_diff_epoch_smaller", PolicyCache{Status: PolicyCacheSet, Snapshot: PolicySnapshot{Epoch: "e1", Revision: 5}}, "e2", 1, true},
			{"set_diff_epoch_unset", PolicyCache{Status: PolicyCacheSet, Snapshot: PolicySnapshot{Epoch: "e1", Revision: 5}}, "", 0, true},
			{"set_max_uint64_equal", PolicyCache{Status: PolicyCacheSet, Snapshot: PolicySnapshot{Epoch: "e1", Revision: math.MaxUint64}}, "e1", math.MaxUint64, false},
			{"set_max_uint64_newer", PolicyCache{Status: PolicyCacheSet, Snapshot: PolicySnapshot{Epoch: "e1", Revision: math.MaxUint64 - 1}}, "e1", math.MaxUint64, true},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				got := c.cache.Behind(c.epoch, c.rev)
				_, kernelOK := projectpolicy.Step(
					projectpolicy.Initial(projectpolicy.Params{}),
					projectpolicy.CacheBehind{
						Status:          kernelCacheStatus(c.cache.Status),
						SameEpoch:       c.epoch == c.cache.Snapshot.Epoch,
						NextRevGtBase:   c.rev > c.cache.Snapshot.Revision,
						NextRevPositive: c.rev > 0,
					},
					projectpolicy.Params{},
				)
				testassert.False(t, got != c.wantOK || got != kernelOK, "Behind=%v kernel=%v want=%v", got, kernelOK, c.wantOK)
			})
		}
	})

	t.Run("Store matches CacheStore including Missing/Invalid rev=0 writes and monotonicity", func(t *testing.T) {
		home := t.TempDir()
		const (
			serverURL = "http://127.0.0.1:18080"
			projectID = "p-cache-kernel"
		)
		validValues := []byte(`{"git":{"branch_mode":"main-only"},"review_stages":{"large":{"PMQA":"required","Security":"auto"},"small":{"PMQA":"auto","Security":"skip"}},"agent_language":"zh-CN","issue":{"result_on_done":"ask"}}`)

		checkStore := func(t *testing.T, snap PolicySnapshot, wantWrite bool) {
			t.Helper()
			before := ReadPolicyCache(home, serverURL, projectID)
			_, kernelOK := projectpolicy.Step(
				projectpolicy.Initial(projectpolicy.Params{}),
				projectpolicy.CacheStore{
					Status:        kernelCacheStatus(before.Status),
					SameEpoch:     snap.Epoch == before.Snapshot.Epoch,
					NextRevGtBase: snap.Revision > before.Snapshot.Revision,
				},
				projectpolicy.Params{},
			)
			wrote, err := StorePolicy(home, serverURL, projectID, snap)
			testassert.NoErr(t, err, "StorePolicy(%+v)", snap)
			testassert.False(t, wrote != wantWrite || wrote != kernelOK, "status=%v snap=%+v: wrote=%v kernel=%v want=%v", before.Status, snap, wrote, kernelOK, wantWrite)
		}

		// Missing + rev=0: CacheStore writes the unset record (unlike CacheBehind which returns false).
		checkStore(t, PolicySnapshot{Revision: 0}, true)
		if cur := ReadPolicyCache(home, serverURL, projectID); cur.Status != PolicyCacheUnset {
			t.Fatalf("after missing->unset write, status=%v", cur.Status)
		}
		// Unset + rev=0 again: skipped.
		checkStore(t, PolicySnapshot{Revision: 0}, false)

		// Corrupt cache -> Invalid + rev=0: CacheStore replaces invalid cache.
		cachePath := PolicyCachePath(home, serverURL, projectID)
		testassert.NoErr(t, os.WriteFile(cachePath, []byte("{corrupt"), 0o600))
		if cur := ReadPolicyCache(home, serverURL, projectID); cur.Status != PolicyCacheInvalid {
			t.Fatalf("expected PolicyCacheInvalid, got %v", cur.Status)
		}
		checkStore(t, PolicySnapshot{Revision: 0}, true)

		// Advance to high uint64 revision and verify monotonicity.
		const highRev uint64 = (uint64(1) << 33) + 10
		checkStore(t, PolicySnapshot{Epoch: "e1", Revision: highRev, Values: validValues}, true)
		checkStore(t, PolicySnapshot{Epoch: "e1", Revision: highRev, Values: validValues}, false)
		checkStore(t, PolicySnapshot{Epoch: "e1", Revision: highRev - 1, Values: validValues}, false)
		checkStore(t, PolicySnapshot{Epoch: "e1", Revision: math.MaxUint64, Values: validValues}, true)
		checkStore(t, PolicySnapshot{Epoch: "e1", Revision: math.MaxUint64, Values: validValues}, false)

		// Different epoch (even smaller rev) replaces; rev=0 replaces set with unset.
		checkStore(t, PolicySnapshot{Epoch: "e2", Revision: 1, Values: validValues}, true)
		checkStore(t, PolicySnapshot{Revision: 0}, true)
		if cur := ReadPolicyCache(home, serverURL, projectID); cur.Status != PolicyCacheUnset {
			t.Fatalf("expected PolicyCacheUnset after clear, got %v", cur.Status)
		}
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Dir(cachePath))))
	})
}

func TestRememberServerPolicySerializesRevisionChecks(t *testing.T) {
	home := t.TempDir()
	const url, project = "http://127.0.0.1", "p-1"
	remember := func(epoch string, rev uint64) {
		RememberServerPolicy(home, url, project, PolicySnapshot{Epoch: epoch, Revision: rev})
	}
	var wg sync.WaitGroup
	for rev := range uint64(64) {
		wg.Go(func() { remember("first", rev+1) })
	}
	wg.Wait()
	remember("first", 1)
	if got, ok := rememberedPolicy(home, url, project); !ok || got.Revision != 64 {
		t.Fatalf("stale answer replaced the newest revision: %+v", got)
	}
	remember("next", 1)
	if got, ok := rememberedPolicy(home, url, project); !ok || got.Epoch != "next" || got.Revision != 1 {
		t.Fatalf("reimported policy was ignored: %+v", got)
	}
}

func TestRemovePolicyCacheLockAndOwnership(t *testing.T) {
	home := t.TempDir()
	server := "http://retired.invalid"
	project := "p-forget"
	testassert.NoErr(t, testassert.ErrOf(StorePolicy(home, server, project, PolicySnapshot{})))
	files, err := ListPolicyCacheFiles(home)
	testassert.False(t, err != nil || len(files) != 1 || files[0].Origin != server, "%+v %v", files, err)
	lock, err := BeginPolicyRefresh(t.Context(), home, server, project)
	testassert.NoErr(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	err = RemovePolicyCache(ctx, home, server, project)
	cancel()
	testassert.ErrIs(t, err, context.DeadlineExceeded, "lock timeout")
	lock.End()
	path := PolicyCachePath(home, server, project)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(path)), "locked cache deleted")
	testassert.NoErr(t, RemovePolicyCache(t.Context(), home, server, project))
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("cache remains")
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(path+".lock")), "lock deleted")
	testassert.NoErr(t, // A record with a mismatched owner under this key is retained.
		os.WriteFile(path, []byte(`{"schema":1,"origin":"http://other.invalid","project_id":"p-forget","revision":0}`), 0600))
	testassert.Err(t, RemovePolicyCache(t.Context(), home, server, project), "foreign cache removed")
}
