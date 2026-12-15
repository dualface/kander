package config

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/projectpolicy"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func validPolicyDocument() map[string]any {
	return map[string]any{
		"git":            map[string]any{"branch_mode": "main-only"},
		"review_stages":  map[string]any{"large": map[string]any{"PMQA": "required", "Security": "skip"}, "small": map[string]any{"PMQA": "auto", "Security": "auto"}},
		"agent_language": "zh-CN",
		"issue":          map[string]any{"result_on_done": "ask"},
	}
}

func TestValidatePolicyValuesAcceptsTheFourValues(t *testing.T) {
	testassert.DeepEq(t, PolicyKeys, []string{"git", "review_stages", "agent_language", "issue"})
	values, err := ValidatePolicyValues(testkit.MarshalJSON(t, validPolicyDocument()))
	testassert.NoErr(t, err)
	testassert.False(t, values.Git.BranchMode != "main-only" || values.ReviewStages["large"]["PMQA"] != "required" || values.AgentLanguage != "zh-CN" || values.Issue.ResultOnDone != "ask", "values = %+v", values)
}

func TestValidatePolicyValuesListsEveryMissingValue(t *testing.T) {
	for _, key := range PolicyKeys {
		doc := validPolicyDocument()
		delete(doc, key)
		problems := testassert.ErrAs[*PolicyProblems](t, testassert.ErrOf(ValidatePolicyValues(testkit.MarshalJSON(t, doc))))
		testassert.CheckDeepEq(t, problems.Missing, []string{key}, "without %s", key)
	}
	doc := validPolicyDocument()
	doc["git"] = map[string]any{}
	doc["review_stages"].(map[string]any)["small"] = map[string]any{"PMQA": "auto"}
	problems := testassert.ErrAs[*PolicyProblems](t, testassert.ErrOf(ValidatePolicyValues(testkit.MarshalJSON(t, doc))))
	testassert.DeepEq(t, problems.Missing, []string{"git.branch_mode", "review_stages.small.Security"})
}

func TestValidatePolicyValuesRefusesAndListsUnknownKeys(t *testing.T) {
	doc := validPolicyDocument()
	doc["launcher"] = "tmux"
	doc["git"].(map[string]any)["future"] = true
	doc["issue"].(map[string]any)["future"] = true
	doc["review_stages"].(map[string]any)["medium"] = map[string]any{"PMQA": "auto"}
	doc["review_stages"].(map[string]any)["large"].(map[string]any)["Design"] = "auto"
	_, err := ValidatePolicyValues(testkit.MarshalJSON(t, doc))
	problems := testassert.ErrAs[*PolicyProblems](t, err)
	want := []string{"launcher", "git.future", "issue.future", "review_stages.medium", "review_stages.large.Design"}
	testassert.DeepEq(t, problems.Unknown, want)
	for _, key := range want {
		testassert.CheckErrContains(t, err, key)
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
		problems := testassert.ErrAs[*PolicyProblems](t, testassert.ErrOf(ValidatePolicyValues(testkit.MarshalJSON(t, doc))))
		testassert.CheckNotEq(t, len(problems.Invalid), 0, "%s: no invalid value reported: %+v", name, problems)
	}
	testassert.Err(t, testassert.ErrOf(ValidatePolicyValues([]byte(`["git"]`))), "an array document was accepted")
}

func TestValidatePolicyValuesNormalizesStages(t *testing.T) {
	doc := validPolicyDocument()
	doc["review_stages"] = map[string]any{"PMQA": "required", "Security": "skip"}
	values, err := ValidatePolicyValues(testkit.MarshalJSON(t, doc))
	testassert.NoErr(t, err)
	for _, scale := range TaskScales {
		testassert.Eq(t, values.ReviewStages[scale]["PMQA"], "required", scale)
		testassert.Eq(t, values.ReviewStages[scale]["Security"], "skip", scale)
	}
}

// A policy that an earlier version wrote carries the retired rule module
// switches; every policy path accepts it with any value and drops the key.
func TestPolicyValuesDropTheRetiredRulesKey(t *testing.T) {
	for name, value := range retiredRulesValues {
		doc := validPolicyDocument()
		doc["rules"] = value
		data := testkit.MarshalJSON(t, doc)
		values, err := ValidatePolicyValues(data)
		testassert.NoErr(t, err, "%s: ValidatePolicyValues", name)
		testassert.NotContains(t, string(testkit.MarshalJSON(t, values)), `"rules"`, "%s: validated values keep rules", name)
		_, ignored, err := ReadPolicyValues(data)
		testassert.NoErr(t, err, "%s: ReadPolicyValues", name)
		testassert.Len(t, ignored, 0, "%s: ReadPolicyValues ignored", name)
		merged, err := MergePolicyValues(data, values)
		testassert.NoErr(t, err)
		testassert.NotContains(t, string(merged), `"rules"`, "%s: merged write keeps rules", name)
		stripped := WithoutRetiredPolicyKeys(data)
		testassert.NotContains(t, string(stripped), `"rules"`, "%s: WithoutRetiredPolicyKeys kept rules", name)
		testassert.NoErr(t, testassert.ErrOf(ValidatePolicyValues(stripped)), "%s: stripped document no longer validates", name)
	}
	for _, path := range PolicyLeafPaths() {
		testassert.False(t, strings.HasPrefix(path, "rules"), "policy leaf path %s", path)
	}
	plain := testkit.MarshalJSON(t, validPolicyDocument())
	testassert.Eq(t, string(WithoutRetiredPolicyKeys(plain)), string(plain), "a document without rules changed")
}

func TestReadPolicyValuesIgnoresUnknownKeysButNotMissingValues(t *testing.T) {
	doc := validPolicyDocument()
	doc["git"].(map[string]any)["future"] = true
	doc["future_section"] = map[string]any{"a": 1}
	values, ignored, err := ReadPolicyValues(testkit.MarshalJSON(t, doc))
	testassert.NoErr(t, err)
	testassert.DeepEq(t, ignored, []string{"future_section", "git.future"})
	testassert.Eq(t, values.Git.BranchMode, "main-only")
	delete(doc, "agent_language")
	testassert.Err(t, testassert.ErrOf3(ReadPolicyValues(testkit.MarshalJSON(t, doc))), "a missing value was accepted")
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
	return testassert.Must(t, stored, err)
}

func policySnapshot(t *testing.T, epoch string, revision uint64, doc map[string]any) PolicySnapshot {
	return PolicySnapshot{Epoch: epoch, Revision: revision, Values: testkit.MarshalJSON(t, doc), UpdatedAt: time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC), UpdatedBy: "dev"}
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	return testassert.Must(t, dir, err)
}

func hasPolicyNotice(cfg *Config, code string) bool {
	return slices.ContainsFunc(cfg.Policy.Notices, func(n PolicyNotice) bool { return n.Code == code })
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
	cfg := mustLoad(t, false)
	want, _ := ValidatePolicyValues(testkit.MarshalJSON(t, validPolicyDocument()))
	testassert.DeepEq(t, PolicyValuesOf(cfg), want)
	testassert.Eq(t, cfg.Launcher, "auto")
	testassert.Eq(t, cfg.Policy.Status(), PolicyStatus{Epoch: "e1", Revision: 3, Source: PolicySourceServerCache})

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
		testassert.CheckEq(t, overrides[check.Path], check, "override %s", check.Path)
	}
	testassert.CheckEq(t, len(overrides), len(checks), "overrides %+v", cfg.Policy.Overrides)
	testassert.True(t, hasPolicyNotice(cfg, NoticePolicyOverride), "no override notice")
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
			testkit.WriteFile(t, PolicyCachePath(home, "http://example.test:7878", ProjectIDForName("golf")), "{not json")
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
			cfg := mustLoad(t, false)
			testassert.Eq(t, cfg.Git.BranchMode, "main-develop")
			testassert.Eq(t, cfg.Policy.Status().Source, PolicySourceLocal)
			testassert.True(t, hasPolicyNotice(cfg, c.notice), "policy %+v", cfg.Policy)
			// The next refresh replaces whatever the cache held.
			testassert.True(t, storePolicy(t, home, policySnapshot(t, "e9", 1, validPolicyDocument())), "the refresh did not replace the cache")
			refreshed := mustLoad(t, false)
			testassert.Eq(t, refreshed.Git.BranchMode, "main-only")
			testassert.Eq(t, refreshed.Policy.Revision, uint64(1))
		})
	}
}

func TestLoadWithoutAProjectHasNoPolicyRemark(t *testing.T) {
	isolatePolicyClient(t, map[string]any{"project": map[string]any{}})
	cfg := mustLoad(t, false)
	testassert.Len(t, cfg.Policy.Notices, 0)
	testassert.Eq(t, cfg.Policy.Status(), PolicyStatus{Source: PolicySourceLocal})
}

func TestLoadIgnoresUnknownCachedKeysAndTheRetiredRulesKey(t *testing.T) {
	home, _ := isolatePolicyClient(t, nil)
	doc := validPolicyDocument()
	doc["rules"] = map[string]any{"review": false, "future_module": true}
	storePolicy(t, home, policySnapshot(t, "e1", 2, doc))
	cfg := mustLoad(t, false)
	testassert.Eq(t, cfg.Git.BranchMode, "main-only")
	testassert.Eq(t, cfg.Policy.Source, PolicySourceServerCache)
	testassert.False(t, hasPolicyNotice(cfg, NoticePolicyIgnored), "retired rules key must not emit ignored notice")

	doc["future_section"] = map[string]any{"a": 1}
	storePolicy(t, home, policySnapshot(t, "e1", 3, doc))
	cfg = mustLoad(t, false)
	testassert.Eq(t, cfg.Policy.Source, PolicySourceServerCache)
	testassert.True(t, hasPolicyNotice(cfg, NoticePolicyIgnored))
	for _, notice := range cfg.Policy.Notices {
		testassert.NotContains(t, notice.Message, "rules", "a notice names the retired rules key: %+v", notice)
	}
}

func TestStorePolicyWritesOnlyANewerPolicyVersion(t *testing.T) {
	home, _ := isolatePolicyClient(t, nil)
	read := func() PolicyCache {
		return ReadPolicyCache(home, "http://EXAMPLE.test:7878/", ProjectIDForName("golf"))
	}
	testassert.True(t, storePolicy(t, home, policySnapshot(t, "e1", 2, validPolicyDocument())), "first policy not stored")
	testassert.False(t, storePolicy(t, home, policySnapshot(t, "e1", 1, validPolicyDocument())), "older version replaced cache")
	testassert.False(t, storePolicy(t, home, policySnapshot(t, "e1", 2, validPolicyDocument())), "equal version replaced cache")
	got := read()
	testassert.Eq(t, got.Status, PolicyCacheSet)
	testassert.Eq(t, got.Snapshot.Revision, uint64(2))
	testassert.True(t, storePolicy(t, home, policySnapshot(t, "e1", 3, validPolicyDocument())), "newer revision not stored")
	testassert.True(t, storePolicy(t, home, policySnapshot(t, "e2", 1, validPolicyDocument())), "other epoch not stored")
	testassert.True(t, storePolicy(t, home, PolicySnapshot{}), "unset answer did not replace cached policy")
	got = read()
	testassert.Eq(t, got.Status, PolicyCacheUnset)
	testassert.Len(t, got.Snapshot.Values, 0)
	testassert.False(t, storePolicy(t, home, PolicySnapshot{}), "second unset answer written again")
}

func TestPolicyCacheIsPrivateAtomicAndRefusesLinks(t *testing.T) {
	home, _ := isolatePolicyClient(t, nil)
	storePolicy(t, home, policySnapshot(t, "e1", 1, validPolicyDocument()))
	path := PolicyCachePath(home, "http://example.test:7878", ProjectIDForName("golf"))
	entries, err := os.ReadDir(filepath.Dir(path))
	testassert.NoErr(t, err)
	for _, entry := range entries {
		name := entry.Name()
		testassert.CheckTrue(t, name == filepath.Base(path) || name == filepath.Base(path)+".lock", "temporary file stayed behind: %s", name)
	}
	if runtime.GOOS != "windows" {
		for _, check := range []struct {
			path string
			mode os.FileMode
		}{{path, 0o600}, {filepath.Dir(path), 0o700}, {home, 0o700}} {
			info, err := os.Stat(check.path)
			testassert.NoErr(t, err)
			testassert.CheckEq(t, info.Mode().Perm(), check.mode, check.path)
		}
	}
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	data := testkit.ReadFile(t, path)
	testkit.WriteFile(t, target, data)
	testassert.NoErr(t, os.Remove(path))
	if err := os.Symlink(target, path); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	testassert.Eq(t, ReadPolicyCache(home, "http://example.test:7878", ProjectIDForName("golf")).Status, PolicyCacheInvalid, "symlinked cache")
	if _, err := StorePolicy(home, "http://example.test:7878", ProjectIDForName("golf"), policySnapshot(t, "e1", 2, validPolicyDocument())); err == nil {
		info, lerr := os.Lstat(path)
		testassert.False(t, lerr == nil && info.Mode()&os.ModeSymlink != 0, "store wrote through the symlink")
	}
	testassert.Eq(t, testkit.ReadFile(t, target), data, "symlink target changed")
}

func TestPolicyCacheKeysByCanonicalOriginAndProjectID(t *testing.T) {
	base := PolicyCachePath("/h", "http://example.test:7878", "p-1")
	testassert.Eq(t, PolicyCachePath("/h", "HTTP://Example.TEST:7878/", "p-1"), base, "two spellings of one server do not share a cache")
	testassert.NotEq(t, base, PolicyCachePath("/h", "http://example.test:7879", "p-1"), "different servers share a cache")
	testassert.NotEq(t, base, PolicyCachePath("/h", "http://example.test:7878", "p-2"), "different projects share a cache")

	home, _ := isolatePolicyClient(t, nil)
	storePolicy(t, home, policySnapshot(t, "e1", 1, validPolicyDocument()))
	// A cache file copied under the name of another project is never applied.
	source := PolicyCachePath(home, "http://example.test:7878", ProjectIDForName("golf"))
	other := PolicyCachePath(home, "http://example.test:7878", ProjectIDForName("chess"))
	testkit.WriteFile(t, other, testkit.ReadFile(t, source))
	testassert.Eq(t, ReadPolicyCache(home, "http://example.test:7878", ProjectIDForName("chess")).Status, PolicyCacheInvalid, "foreign cache")
}

func TestConfigWritesNeverStoreCachedPolicyValues(t *testing.T) {
	home, scopePath := isolatePolicyClient(t, map[string]any{"git": map[string]any{"branch_mode": "main-develop"}})
	overlayPath := filepath.Join(mustGetwd(t), OverlayFilename)
	writeJSONFile(t, overlayPath, map[string]any{"agent_language": "ja"})
	storePolicy(t, home, policySnapshot(t, "e1", 1, validPolicyDocument()))
	testassert.Eq(t, mustLoad(t, false).Git.BranchMode, "main-only", "policy not applied")

	// Update, Save of a scope read, the sparse overlay write and the doctor repair start from
	// the files themselves.
	testassert.NoErr(t, testassert.ErrOf(Update(func(cfg *Config) error { cfg.Launcher = "auto"; return nil })))
	testassert.NoErr(t, testassert.ErrOf(Save(mustLoadScope(t, false))))
	overlay := mustReadOverlay(t, overlayPath)
	edited := CloneOverlay(overlay)
	OverlaySet(edited, "tmux", "launcher")
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(overlayPath, edited, overlay)))
	mustRepair(t)
	for _, path := range []string{scopePath, overlayPath} {
		data := testkit.ReadFile(t, path)
		for _, value := range []string{"main-only", "zh-CN", `"required"`, `"ask"`} {
			testassert.CheckNotContains(t, data, value, "%s holds policy value %s", path, value)
		}
	}
}

// Save refuses a configuration that holds more than the scope file: a Load result with an
// overlay or a policy, and the display of kander config. The scope file stays as it was, and
// Update still changes a host setting.
func TestSaveRefusesLoadedAndDisplayedConfigurations(t *testing.T) {
	home, scopePath := isolatePolicyClient(t, map[string]any{"git": map[string]any{"branch_mode": "main-develop"}})
	before := testkit.ReadFile(t, scopePath)
	refused := func(name string, cfg *Config) {
		t.Helper()
		cfg.TUI.Columns = 4
		err := testassert.ErrOf(Save(cfg))
		testassert.Err(t, err, name)
		testassert.Eq(t, err.Error(), Text("config.save_layered_config"), name)
		testassert.Eq(t, testkit.ReadFile(t, scopePath), before, "%s: scope file changed", name)
	}
	// A project overlay, no policy.
	writeJSONFile(t, filepath.Join(mustGetwd(t), OverlayFilename), map[string]any{"agent_language": "ja"})
	refused("overlay", mustLoad(t, false))
	// A cached policy.
	storePolicy(t, home, policySnapshot(t, "e1", 1, validPolicyDocument()))
	refused("policy", mustLoad(t, false))
	layered, err := LoadWithDisplay(false)
	testassert.NoErr(t, err)
	refused("display", layered.Display)
	refused("loaded", layered.Loaded)
	// A configuration a server policy was applied to.
	scope := mustLoadScope(t, false)
	ApplyServerPolicy(scope, policySnapshot(t, "e1", 2, validPolicyDocument()))
	refused("server policy", scope)
	// The scope read and Update still save.
	testassert.NoErr(t, testassert.ErrOf(Update(func(cfg *Config) error { cfg.TUI.Columns = 4; return nil })))
	plain := mustLoadScope(t, false)
	testassert.Eq(t, plain.TUI.Columns, 4)
	testassert.Eq(t, plain.Git.BranchMode, "main-develop")
	testassert.NotEq(t, plain.AgentLanguage, "ja")
	testassert.NoErr(t, testassert.ErrOf(Save(plain)), "a scope read could not be saved")
}

// A review_stages section with both scale and role keys is refused and still names its unknown keys.
func TestValidatePolicyValuesNamesUnknownStageKeysOfAMixedSection(t *testing.T) {
	doc := validPolicyDocument()
	doc["review_stages"] = map[string]any{"large": map[string]any{"PMQA": "auto", "Security": "auto", "future": "auto"}, "PMQA": "auto", "future": "x"}
	problems := testassert.ErrAs[*PolicyProblems](t, testassert.ErrOf(ValidatePolicyValues(testkit.MarshalJSON(t, doc))))
	testassert.DeepEq(t, problems.Unknown, []string{"review_stages.future", "review_stages.large.future"})
	testassert.NotEq(t, len(problems.Invalid), 0)
}

// TestPolicyCacheKernelRefinement verifies that PolicyCache.Behind and
// PolicyRefresh.Store match the formally proved projectpolicy CacheBehind and
// CacheStore transitions across all four PolicyCacheStatus values, including
// the Missing/Invalid rev=0 contrast and uint64 boundary revisions.
func TestPolicyCacheKernelRefinement(t *testing.T) {
	t.Run("Behind matches CacheBehind across all statuses and boundaries", func(t *testing.T) {
		for _, c := range []struct {
			name   string
			cache  PolicyCache
			epoch  string
			rev    uint64
			wantOK bool
		}{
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
		} {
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
				testassert.Eq(t, got, c.wantOK)
				testassert.Eq(t, got, kernelOK)
			})
		}
	})

	t.Run("Store matches CacheStore including Missing/Invalid rev=0 writes and monotonicity", func(t *testing.T) {
		home := t.TempDir()
		const serverURL, projectID = "http://127.0.0.1:18080", "p-cache-kernel"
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
			testassert.Eq(t, wrote, wantWrite)
			testassert.Eq(t, wrote, kernelOK)
		}

		// Missing + rev=0: CacheStore writes the unset record (unlike CacheBehind which returns false).
		checkStore(t, PolicySnapshot{Revision: 0}, true)
		testassert.Eq(t, ReadPolicyCache(home, serverURL, projectID).Status, PolicyCacheUnset)
		// Unset + rev=0 again: skipped.
		checkStore(t, PolicySnapshot{Revision: 0}, false)

		// Corrupt cache -> Invalid + rev=0: CacheStore replaces invalid cache.
		cachePath := PolicyCachePath(home, serverURL, projectID)
		testkit.WriteFile(t, cachePath, "{corrupt")
		testassert.Eq(t, ReadPolicyCache(home, serverURL, projectID).Status, PolicyCacheInvalid)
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
		testassert.Eq(t, ReadPolicyCache(home, serverURL, projectID).Status, PolicyCacheUnset)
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
	got, ok := rememberedPolicy(home, url, project)
	testassert.True(t, ok)
	testassert.Eq(t, got.Revision, uint64(64), "stale answer replaced the newest revision")
	remember("next", 1)
	got, ok = rememberedPolicy(home, url, project)
	testassert.True(t, ok)
	testassert.Eq(t, got.Epoch, "next")
	testassert.Eq(t, got.Revision, uint64(1))
}

func TestRemovePolicyCacheLockAndOwnership(t *testing.T) {
	home := t.TempDir()
	const server, project = "http://retired.invalid", "p-forget"
	testassert.NoErr(t, testassert.ErrOf(StorePolicy(home, server, project, PolicySnapshot{})))
	files, err := ListPolicyCacheFiles(home)
	testassert.NoErr(t, err)
	testassert.Len(t, files, 1)
	testassert.Eq(t, files[0].Origin, server)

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
	assertNotExist(t, path, "cache remains")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(path+".lock")), "lock deleted")

	// A record with a mismatched owner under this key is retained.
	testkit.WriteFile(t, path, `{"schema":1,"origin":"http://other.invalid","project_id":"p-forget","revision":0}`)
	testassert.Err(t, RemovePolicyCache(t.Context(), home, server, project), "foreign cache removed")
}
