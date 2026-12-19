package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/dualface/kander/v2/internal/fs"
)

const (
	OverlayFilename = ".kander-config.json"

	TargetScope = "scope"

	TargetOverlay = "overlay"
)

var overlayForbiddenKeys = map[string]struct{}{
	"schema_version":   {},
	"welcome_complete": {},
}

var overlayBindingKeys = []string{"server", "project"}

type OverlayLocation struct {
	ProjectRoot string
	Path        string
	Exists      bool
}

func OptionsTargets() []string {
	return []string{TargetScope, TargetOverlay}
}

func CloneOverlay(src map[string]any) map[string]any {
	if src == nil {
		return map[string]any{}
	}
	return cloneRawObjectDeep(src)
}

func OverlayHasCustomization(overlay map[string]any) bool {

	cleaned := CloneOverlay(overlay)
	DropRetiredKeys(cleaned)
	for key := range cleaned {
		if !slices.Contains(overlayBindingKeys, key) {
			return true
		}
	}
	return false
}

func OverlayHas(overlay map[string]any, path ...string) bool {
	_, ok := OverlayGet(overlay, path...)
	return ok
}

func OverlayGet(overlay map[string]any, path ...string) (any, bool) {
	if overlay == nil || len(path) == 0 {
		return nil, false
	}
	current := overlay
	for i, key := range path {
		value, ok := current[key]
		if !ok {
			return nil, false
		}
		if i == len(path)-1 {
			return value, true
		}
		next, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		current = next
	}
	return nil, false
}

func OverlaySet(overlay map[string]any, value any, path ...string) {
	if overlay == nil || len(path) == 0 {
		return
	}
	current := overlay
	for _, key := range path[:len(path)-1] {
		next, ok := current[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			current[key] = next
		}
		current = next
	}
	current[path[len(path)-1]] = overlayJSONValue(value)
}

func OverlayDelete(overlay map[string]any, path ...string) {
	if overlay == nil || len(path) == 0 {
		return
	}
	overlayDelete(overlay, path)
}

func overlayDelete(current map[string]any, path []string) bool {
	key := path[0]
	if len(path) == 1 {
		delete(current, key)
		return len(current) == 0
	}
	child, ok := current[key].(map[string]any)
	if !ok {
		return false
	}
	if overlayDelete(child, path[1:]) && len(child) == 0 {
		delete(current, key)
	}
	return len(current) == 0
}

func overlayJSONValue(value any) any {
	switch typed := value.(type) {
	case int:
		return json.Number(strconv.Itoa(typed))
	case bool, string:
		return typed
	default:
		return cloneRawValue(typed)
	}
}

func validateOverlayTreeKeys(path string, tree *jsonTree) error {
	if tree == nil || tree.kind != '{' {
		return nil
	}
	var forbidden []string
	for _, key := range tree.keys {
		if containsKey(overlayForbiddenKeys, key) {
			forbidden = append(forbidden, key)
		}
	}
	if len(forbidden) > 0 {
		slices.Sort(forbidden)
		return configErrorf("config.overlay_has_forbidden_keys", path, strings.Join(forbidden, ", "))
	}
	return nil
}

func overlayPathSafe(path string) error {
	if runtime.GOOS == "windows" {
		_, err := ensureWindowsPathNofollowSafe(path)
		return err
	}
	return rejectLeafReparse(path)
}

func inspectOverlayCandidate(path string) (string, error) {
	abs, err := lexicalAbsolute(path)
	if err != nil {
		return "", err
	}
	if err := overlayPathSafe(abs); err != nil {
		return "", err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", configErrorfWrap(err, "config.failed_to_inspect_path", abs)
	}
	if fs.IsReparsePoint(abs) {
		return "", unsafePathError(abs)
	}
	if !info.Mode().IsRegular() {
		return "", configErrorf("config.overlay_is_not_a_regular_file", abs)
	}
	return abs, nil
}

func walkOverlay(start string) (string, error) {
	current := start
	for {
		path, err := inspectOverlayCandidate(filepath.Join(current, OverlayFilename))
		if err != nil || path != "" {
			return path, err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", nil
		}
		current = parent
	}
}

func resolveOverlayStart(cwd string) (start, main string, err error) {
	if cwd == "" {
		cwd, err = os.Getwd()
		if err != nil {
			return "", "", configErrorfWrap(err, "config.failed_to_inspect_path", ".")
		}
	}
	start, err = lexicalAbsolute(cwd)
	if err != nil {
		return "", "", err
	}
	main, err = gitMainWorktree(start)
	if err != nil {
		return "", "", err
	}
	return start, main, nil
}

func OverlayPath(cwd string) (string, error) {
	start, main, err := resolveOverlayStart(cwd)
	if err != nil {
		return "", err
	}
	if main != "" {
		return inspectOverlayCandidate(filepath.Join(main, OverlayFilename))
	}
	return walkOverlay(start)
}

func ResolveOverlayLocation(cwd string) (OverlayLocation, error) {
	start, main, err := resolveOverlayStart(cwd)
	if err != nil {
		return OverlayLocation{}, err
	}
	if main != "" {
		return overlayLocationAt(main)
	}
	existing, err := walkOverlay(start)
	if err != nil {
		return OverlayLocation{}, err
	}
	if existing != "" {
		return OverlayLocation{
			ProjectRoot: filepath.Dir(existing),
			Path:        existing,
			Exists:      true,
		}, nil
	}
	return overlayLocationAt(start)
}

func overlayLocationAt(root string) (OverlayLocation, error) {
	path := filepath.Join(root, OverlayFilename)
	found, err := inspectOverlayCandidate(path)
	if err != nil {
		return OverlayLocation{}, err
	}
	abs, err := lexicalAbsolute(path)
	if err != nil {
		return OverlayLocation{}, err
	}
	return OverlayLocation{
		ProjectRoot: root,
		Path:        abs,
		Exists:      found != "",
	}, nil
}

func ReadOverlay(cwd string) (string, map[string]any, error) {
	return readOverlay(cwd)
}

func ReadOverlayFile(path string) (map[string]any, error) {
	if path == "" {
		return map[string]any{}, nil
	}
	if err := overlayPathSafe(path); err != nil {
		return nil, err
	}
	tree, _, err := readOverlayTreeAt(path)
	if err != nil {
		return nil, err
	}
	return tree.objectMap(), nil
}

func readOverlayTreeAt(path string) (*jsonTree, bool, error) {
	data, err := readConfigBytesWrapped(path)
	if err != nil {
		return nil, false, err
	}
	if data == nil {
		return newObjectTree(), false, nil
	}
	tree, err := decodeOverlayTree(path, data)
	if err != nil {
		return nil, true, err
	}
	if err := validateOverlayTreeKeys(path, tree); err != nil {
		return nil, true, err
	}
	return tree, true, nil
}

var emptyOverlayKept atomic.Bool

func KeepEmptyOverlay() (restore func()) {
	previous := emptyOverlayKept.Swap(true)
	return func() { emptyOverlayKept.Store(previous) }
}

func readOverlayTree(cwd string) (string, *jsonTree, error) {
	path, err := OverlayPath(cwd)
	if err != nil || path == "" {
		return path, nil, err
	}
	tree, exists, err := readOverlayTreeAt(path)
	if err != nil || !exists {
		return "", nil, err
	}
	if len(tree.keys) == 0 {
		if !emptyOverlayKept.Load() {
			if err := removeEmptyOverlay(path); err != nil {
				return "", nil, err
			}
		}
		return "", nil, nil
	}
	return path, tree, nil
}

func readOverlay(cwd string) (string, map[string]any, error) {
	path, tree, err := readOverlayTree(cwd)
	if err != nil || tree == nil {
		return path, nil, err
	}
	return path, tree.objectMap(), nil
}

func decodeOverlayTree(path string, data []byte) (*jsonTree, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return newObjectTree(), nil
	}
	tree, err := parseJSONTree(data)
	if err != nil {
		return nil, configErrorfWrap(err, "config.overlay_invalid_json", path, err.Error())
	}
	if tree.kind != '{' {
		return nil, configErrorf("config.overlay_root_must_be_a_json_object", path)
	}
	return tree, nil
}

func ValidateOverlayMerge(scopeRaw map[string]any, overlay map[string]any) error {
	if overlay == nil {
		return nil
	}
	if scopeRaw == nil {
		return configErrorf("config.config_root_must_be_a_json_object")
	}
	scopeTree, err := treeFromObject(scopeRaw)
	if err != nil {
		return err
	}
	overlayTree, err := treeFromObject(overlay)
	if err != nil {
		return err
	}
	merged, err := mergeOverlayTrees(scopeTree, overlayTree)
	if err != nil {
		return err
	}
	_, err = Validate(merged.objectMap())
	return err
}

func ApplyOverlay(scope *Config, overlay map[string]any) (*Config, error) {
	if scope == nil {
		return nil, configErrorf("config.config_root_must_be_a_json_object")
	}
	if overlay == nil {
		return Clone(scope), nil
	}
	return MergeScopeAndOverlay(scope, overlay)
}

func OverlayIgnored(scopeRaw, overlay map[string]any) []Ignored {
	scopeTree, err := treeFromObject(scopeRaw)
	if err != nil {
		return nil
	}
	overlayTree, err := treeFromObject(overlay)
	if err != nil {
		return nil
	}
	merged := scopeTree.merge(overlayTree)
	var out []Ignored
	for _, item := range ignoredOfTree(merged) {
		if value, ok := OverlayGet(overlay, item.Path...); ok {
			item.Value = value
			out = append(out, item)
		}
	}
	return out
}

func OverlayKeep(overlay map[string]any, items []Ignored) {
	for _, item := range items {
		if !OverlayHas(overlay, item.Path...) {
			OverlaySet(overlay, item.Value, item.Path...)
		}
	}
}

func LoadScopeDocument(missingOK bool) (map[string]any, error) {
	_, raw, err := LoadScopeRaw(missingOK)
	return raw, err
}

func MergeOverlayOnRaw(scopeRaw, overlay map[string]any) (*Config, error) {
	cfg, _, err := validateLayers(scopeRaw, overlay)
	return cfg, err
}

func MergeScopeAndOverlay(scope *Config, overlay map[string]any) (*Config, error) {
	raw, err := DocumentFromConfig(scope)
	if err != nil {
		return nil, err
	}
	merged, err := MergeOverlayOnRaw(raw, overlay)
	if err != nil {
		return nil, err
	}
	carryIgnored(merged, scope)
	return merged, nil
}

func mergeOverlayTrees(scope, overlay *jsonTree) (*jsonTree, error) {
	scopeCopy := scope.clone()
	if err := reviewStagesSpec.normalizeTreeField(scopeCopy); err != nil {
		return nil, err
	}
	if err := reviewersSpec.normalizeTreeField(scopeCopy); err != nil {
		return nil, err
	}
	overlayCopy := overlay.clone()
	dropOverlayScopeOnlyTreeFields(overlayCopy)
	dropRetiredTreeKeys(scopeCopy)
	dropRetiredTreeKeys(overlayCopy)
	if err := reviewStagesSpec.normalizeTreeField(overlayCopy); err != nil {
		return nil, err
	}
	if err := reviewersSpec.normalizeTreeField(overlayCopy); err != nil {
		return nil, err
	}
	foldLegacyReviewRoleTreeKeys(scopeCopy)
	foldLegacyReviewRoleTreeKeys(overlayCopy)
	foldLegacyExecutionTierTreeKeys(scopeCopy)
	foldLegacyExecutionTierTreeKeys(overlayCopy)
	merged := scopeCopy.merge(overlayCopy)
	mergeReviewModelOwnersTree(scopeCopy, overlayCopy, merged)
	mergeCombinedReviewOwnersTree(scopeCopy, overlayCopy, merged)
	return merged, nil
}

func mergeOverlayRaw(scope map[string]any, overlay map[string]any) (map[string]any, error) {
	scopeTree, err := treeFromObject(scope)
	if err != nil {
		return nil, err
	}
	overlayTree, err := treeFromObject(overlay)
	if err != nil {
		return nil, err
	}
	merged, err := mergeOverlayTrees(scopeTree, overlayTree)
	if err != nil {
		return nil, err
	}
	return merged.objectMap(), nil
}

func encodeOverlayTree(tree *jsonTree) ([]byte, error) {
	if tree == nil {
		tree = newObjectTree()
	}
	return tree.formatCanonicalIndent()
}

func isEmptyObjectTree(t *jsonTree) bool {
	return t == nil || (t.kind == '{' && len(t.keys) == 0)
}

func overlayTreesEqual(a, b *jsonTree) bool {
	if isEmptyObjectTree(a) && isEmptyObjectTree(b) {
		return true
	}
	return a.equal(b)
}

func overlayMapsEqual(a, b map[string]any) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	left, err := treeFromObject(a)
	if err != nil {
		return false
	}
	right, err := treeFromObject(b)
	if err != nil {
		return false
	}
	return overlayTreesEqual(left, right)
}

func removeEmptyOverlay(path string) error {
	abs, err := lexicalAbsolute(path)
	if err != nil {
		return err
	}
	lockPath, err := overlayAdvisoryLock(abs)
	if err != nil {
		return err
	}
	return withConfigLockFile(abs, lockPath, func() error {
		data, readErr := readConfigBytesWrapped(abs)
		if readErr != nil || data == nil {
			return readErr
		}
		tree, decodeErr := decodeOverlayTree(abs, data)
		if decodeErr != nil {
			return decodeErr
		}
		if len(tree.keys) > 0 {
			return nil
		}
		return removeOverlayFile(abs)
	})
}

func removeOverlayFile(path string) error {
	abs, anchor, err := resolveFileAnchor(path)
	if err != nil {
		return err
	}
	if _, err := fs.RemoveRegularFileIfExists(anchor, abs); err != nil {
		return wrapSaveError(path, err)
	}
	return nil
}

func writeOverlayTreeAt(path string, overlay *jsonTree) error {
	if err := validateOverlayTreeKeys(path, overlay); err != nil {
		return err
	}
	payload, err := encodeOverlayTree(overlay)
	if err != nil {
		return wrapSaveError(path, err)
	}
	return writeTextAtomicAt(path, string(payload), true)
}

func ErrMissingOverlayPath() error {
	return configErrorf("config.failed_to_inspect_path", ".")
}

func SaveOverlayIfUnchanged(path string, overlay, baseline map[string]any) (string, error) {
	if path == "" {
		return "", configErrorf("config.failed_to_inspect_path", ".")
	}
	overlayTree, err := treeFromObject(overlay)
	if err != nil {
		return "", wrapSaveError(path, err)
	}
	foldLegacyReviewRoleTreeKeys(overlayTree)
	foldLegacyExecutionTierTreeKeys(overlayTree)
	dropRetiredTreeKeys(overlayTree)
	if err := validateOverlayTreeKeys(path, overlayTree); err != nil {
		return "", err
	}
	baselineTree, err := treeFromObject(baseline)
	if err != nil {
		return "", wrapSaveError(path, err)
	}
	scopePath, err := ConfigPath()
	if err != nil {
		return "", err
	}
	_, scopeTree, err := loadScopeTreeAt(scopePath, true)
	if err != nil {
		return "", err
	}
	if _, _, err := validateLayerTreesWith(scopeTree, overlayTree, LauncherNames); err != nil {
		return "", err
	}
	abs, err := lexicalAbsolute(path)
	if err != nil {
		return "", err
	}
	lockPath, err := overlayAdvisoryLock(abs)
	if err != nil {
		return "", err
	}
	err = withConfigLockFile(abs, lockPath, func() error {
		current, _, readErr := readOverlayTreeAt(abs)
		if readErr != nil {
			return readErr
		}
		if !overlayTreesEqual(current, baselineTree) {
			return configErrorf("config.configuration_changed_while_editing")
		}
		if shouldAutoMigrateOverlay(abs, current) && !overlayAlreadyHasOrchestrator(overlayTree) && overlayHasHardOverrides(overlayTree) {
			migrated, changed, planErr := planOverlayOrchestratorMigrationTree(scopeTree, current)
			if planErr != nil {
				return planErr
			}
			if changed {
				next := overlayTree.clone()
				if agentNode, ok := migrated.get("orchestrator_agent"); ok {
					next.setKey("orchestrator_agent", agentNode.clone())
				}
				if orchModels, ok := migrated.get("models", "orchestrator"); ok {
					ensureObjectPath(next, "models").setKey("orchestrator", orchModels.clone())
				}
				if _, _, valErr := validateLayerTreesWith(scopeTree, next, LauncherNames); valErr != nil {
					return valErr
				}
				overlayTree = next
			}
		}
		if len(overlayTree.keys) == 0 {
			return removeOverlayFile(abs)
		}
		return writeOverlayTreeAt(abs, overlayTree)
	})
	if err != nil {
		return "", err
	}
	if err := markOverlayOrchestratorMigrated(abs); err != nil {
		return "", err
	}
	if overlay != nil {
		clear(overlay)
		maps.Copy(overlay, overlayTree.objectMap())
	}
	return abs, nil
}

func overlayAdvisoryLock(overlay string) (string, error) {
	cfgPath, err := ConfigPath()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(overlay))
	return filepath.Join(filepath.Dir(cfgPath), "overlay-"+hex.EncodeToString(sum[:8])+".lock"), nil
}
