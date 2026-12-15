package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	// TargetScope is the Global tab: the install-scope or KANDER_CONFIG file.
	TargetScope = "scope"
	// TargetOverlay is the Project tab: always .kander-config.json.
	TargetOverlay = "overlay"
)

var overlayForbiddenKeys = map[string]struct{}{
	"schema_version":   {},
	"welcome_complete": {},
}

// overlayBindingKeys are the top-level overlay keys `kander init` writes to bind
// a service project. They are not user choices about agents, models, or rules.
var overlayBindingKeys = []string{"server", "project"}

// OverlayLocation is the project overlay read/write target, including when the file does not exist yet.
type OverlayLocation struct {
	ProjectRoot string
	Path        string
	Exists      bool
}

// OptionsTargets returns the Options tabs: the Global scope file and the Project overlay.
func OptionsTargets() []string {
	return []string{TargetScope, TargetOverlay}
}

// CloneOverlay deep-copies a raw overlay object. A nil source becomes an empty map.
func CloneOverlay(src map[string]any) map[string]any {
	if src == nil {
		return map[string]any{}
	}
	return cloneRawObjectDeep(src)
}

// OverlayHasCustomization reports whether a project overlay holds a project
// customization: at least one top-level key left after the binding keys and the
// retired keys are set aside. The input is never modified.
func OverlayHasCustomization(overlay map[string]any) bool {
	// DropRetiredKeys also removes an agents object it leaves or finds empty, which
	// withoutRetiredKeys skips when no retired field is present.
	cleaned := CloneOverlay(overlay)
	DropRetiredKeys(cleaned)
	for key := range cleaned {
		if !slices.Contains(overlayBindingKeys, key) {
			return true
		}
	}
	return false
}

// OverlayHas reports whether every path segment exists. A present false, empty
// array, or empty string counts as an explicit override, not as inherit.
func OverlayHas(overlay map[string]any, path ...string) bool {
	_, ok := OverlayGet(overlay, path...)
	return ok
}

// OverlayGet walks path and returns the value when the leaf key is present.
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

// OverlaySet writes value at path, creating intermediate objects as needed.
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

// OverlayDelete removes the leaf key and prunes empty parent objects so a
// leftover {"tui":{}} cannot fail merged TUI validation.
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

func validateOverlayKeys(path string, obj map[string]any) error {
	var forbidden []string
	for key := range obj {
		if containsKey(overlayForbiddenKeys, key) {
			forbidden = append(forbidden, key)
		}
	}
	if len(forbidden) > 0 {
		slices.Sort(forbidden)
		return configErrorf("config.overlay_has_forbidden_keys", path, strings.Join(forbidden, ", "))
	}
	// Other keys the overlay does not allow are not rejected: a newer version may
	// have written them. They flow into the merged document, which reports them as
	// ignored, and an overlay write keeps them.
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

// resolveOverlayStart resolves cwd (defaulting to os.Getwd) and its Git main
// worktree root (empty when cwd is outside Git).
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

// OverlayPath returns the absolute project overlay path for cwd, or "" when none exists.
// A Git directory uses the main worktree root; otherwise the search walks up from cwd.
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

// ResolveOverlayLocation returns the overlay path that Options will read and write.
// Git uses the main worktree; a missing file still names that path. Non-Git reuses
// walk-up when a file exists, otherwise the start directory is the create target.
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

// ReadOverlay returns the absolute project overlay path and decoded object for cwd.
// The path is empty when no overlay file exists.
func ReadOverlay(cwd string) (string, map[string]any, error) {
	return readOverlay(cwd)
}

// ReadOverlayFile loads a known overlay path. A missing file yields an empty map.
func ReadOverlayFile(path string) (map[string]any, error) {
	if path == "" {
		return map[string]any{}, nil
	}
	if err := overlayPathSafe(path); err != nil {
		return nil, err
	}
	obj, _, err := readOverlayMapAt(path)
	return obj, err
}

// readOverlayMapAt reads, decodes, and validates forbidden keys of one overlay file.
func readOverlayMapAt(path string) (map[string]any, bool, error) {
	data, err := readConfigBytesWrapped(path)
	if err != nil {
		return nil, false, err
	}
	if data == nil {
		return map[string]any{}, false, nil
	}
	obj, err := decodeOverlayObject(path, data)
	if err != nil {
		return nil, true, err
	}
	if err := validateOverlayKeys(path, obj); err != nil {
		return nil, true, err
	}
	return cloneRawObjectDeep(obj), true, nil
}

// emptyOverlayKept turns the removal of an empty overlay off for the rest of the process.
var emptyOverlayKept atomic.Bool

// KeepEmptyOverlay makes every later read leave an empty overlay in place instead of removing
// it, for the rest of the process: a run that promised to write nothing (another binary beside a
// Homebrew kander, or host forget planning) reads the configuration only. restore ends a bounded
// read-only operation or restores a test's earlier state.
func KeepEmptyOverlay() (restore func()) {
	previous := emptyOverlayKept.Swap(true)
	return func() { emptyOverlayKept.Store(previous) }
}

func readOverlay(cwd string) (string, map[string]any, error) {
	path, err := OverlayPath(cwd)
	if err != nil || path == "" {
		return path, nil, err
	}
	obj, exists, err := readOverlayMapAt(path)
	if err != nil || !exists {
		return "", nil, err
	}
	if len(obj) == 0 {
		// An overlay without overrides is removed so an emptied project config
		// does not leave a dead .kander-config.json behind.
		if !emptyOverlayKept.Load() {
			if err := removeEmptyOverlay(path); err != nil {
				return "", nil, err
			}
		}
		return "", nil, nil
	}
	return path, obj, nil
}

// decodeOverlayObject decodes one overlay document. Whitespace-only content and
// an empty object both decode to an empty map; a non-object document fails.
func decodeOverlayObject(path string, data []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, nil
	}
	raw, err := decodeJSON(data)
	if err != nil {
		return nil, configErrorfWrap(err, "config.overlay_invalid_json", path, err.Error())
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, configErrorf("config.overlay_root_must_be_a_json_object", path)
	}
	return obj, nil
}

// ValidateOverlayMerge validates overlay against the unmerged scope object using
// the same raw merge as Load. It must not serialize a default-filled Config.
func ValidateOverlayMerge(scopeRaw map[string]any, overlay map[string]any) error {
	if overlay == nil {
		return nil
	}
	if scopeRaw == nil {
		return configErrorf("config.config_root_must_be_a_json_object")
	}
	merged, err := mergeOverlayRaw(cloneRawObjectDeep(scopeRaw), overlay)
	if err != nil {
		return err
	}
	_, err = Validate(merged)
	return err
}

// ApplyOverlay returns the validated config of scope with overlay merged on top.
// A nil overlay leaves the scope values unchanged.
func ApplyOverlay(scope *Config, overlay map[string]any) (*Config, error) {
	if scope == nil {
		return nil, configErrorf("config.config_root_must_be_a_json_object")
	}
	if overlay == nil {
		return Clone(scope), nil
	}
	return MergeScopeAndOverlay(scope, overlay)
}

// OverlayIgnored lists the keys of overlay that this version ignores, judged
// against the scope document it is merged over, so an agent the scope file defines
// counts as known. Options keeps these when it clears an override.
func OverlayIgnored(scopeRaw, overlay map[string]any) []Ignored {
	merged := deepMerge(scopeRaw, overlay)
	var out []Ignored
	for _, item := range ignoredOfDocument(merged) {
		// The value is the overlay's own: the merged one may hold scope values the
		// overlay only inherits.
		if value, ok := OverlayGet(overlay, item.Path...); ok {
			item.Value = value
			out = append(out, item)
		}
	}
	return out
}

// OverlayKeep writes the given ignored items back into overlay where they are
// missing, for an edit that cleared a whole section.
func OverlayKeep(overlay map[string]any, items []Ignored) {
	for _, item := range items {
		if !OverlayHas(overlay, item.Path...) {
			OverlaySet(overlay, item.Value, item.Path...)
		}
	}
}

// LoadScopeDocument returns the raw scope JSON object used by overlay merge.
// Cross-field {session_settings} checks are deferred until the caller merges and
// validates the effective configuration, so project-level flows such as kander
// init and SaveOverlayIfUnchanged accept overlays that supply session_settings
// for a global template.
func LoadScopeDocument(missingOK bool) (map[string]any, error) {
	_, raw, err := LoadScopeRaw(missingOK)
	return raw, err
}

// MergeOverlayOnRaw validates overlay keys against a raw scope JSON document,
// matching Load. Do not pass a filled Config: missing optional sections would
// be filled and then accept overlays that Load rejects.
func MergeOverlayOnRaw(scopeRaw, overlay map[string]any) (*Config, error) {
	cfg, _, err := validateLayers(scopeRaw, overlay)
	return cfg, err
}

// MergeScopeAndOverlay validates a filled Config plus sparse overlay keys.
// Overlay save and Project-tab preview use MergeOverlayOnRaw instead.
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

func mergeOverlayRaw(scope map[string]any, overlay map[string]any) (map[string]any, error) {
	if err := reviewStagesSpec.normalizeField(scope); err != nil {
		return nil, err
	}
	if err := reviewersSpec.normalizeField(scope); err != nil {
		return nil, err
	}
	overlayCopy := cloneRawObjectDeep(overlay)
	dropOverlayScopeOnlyFields(overlayCopy)
	DropRetiredKeys(scope)
	DropRetiredKeys(overlayCopy)
	if err := reviewStagesSpec.normalizeField(overlayCopy); err != nil {
		return nil, err
	}
	if err := reviewersSpec.normalizeField(overlayCopy); err != nil {
		return nil, err
	}
	FoldLegacyReviewRoleKeys(scope)
	FoldLegacyReviewRoleKeys(overlayCopy)
	FoldLegacyExecutionTierKeys(scope)
	FoldLegacyExecutionTierKeys(overlayCopy)
	merged := deepMerge(scope, overlayCopy)
	mergeReviewModelOwners(scope, overlayCopy, merged)
	mergeCombinedReviewOwners(scope, overlayCopy, merged)
	return merged, nil
}

func encodeOverlay(obj map[string]any) ([]byte, error) {
	if obj == nil {
		obj = map[string]any{}
	}
	payload, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(payload, '\n'), nil
}

func overlayMapsEqual(a, b map[string]any) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	left, err := encodeOverlay(a)
	if err != nil {
		return false
	}
	right, err := encodeOverlay(b)
	if err != nil {
		return false
	}
	return bytes.Equal(left, right)
}

// removeEmptyOverlay deletes an overlay that carries no overrides. The advisory
// lock and second read keep a concurrent save from losing freshly written keys.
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
		obj, decodeErr := decodeOverlayObject(abs, data)
		if decodeErr != nil {
			return decodeErr
		}
		if len(obj) > 0 {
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

func writeOverlayAt(path string, overlay map[string]any) error {
	if err := validateOverlayKeys(path, overlay); err != nil {
		return err
	}
	payload, err := encodeOverlay(overlay)
	if err != nil {
		return wrapSaveError(path, err)
	}
	return writeTextAtomicAt(path, string(payload), true)
}

// ErrMissingOverlayPath is returned when Options has no resolved write target.
func ErrMissingOverlayPath() error {
	return configErrorf("config.failed_to_inspect_path", ".")
}

// SaveOverlayIfUnchanged writes only explicit overlay keys after validating the
// merged effective config. An empty overlay deletes the file and never creates one.
func SaveOverlayIfUnchanged(path string, overlay, baseline map[string]any) (string, error) {
	if path == "" {
		return "", configErrorf("config.failed_to_inspect_path", ".")
	}
	if overlay == nil {
		overlay = map[string]any{}
	}
	FoldLegacyReviewRoleKeys(overlay)
	FoldLegacyExecutionTierKeys(overlay)
	DropRetiredKeys(overlay)
	if err := validateOverlayKeys(path, overlay); err != nil {
		return "", err
	}
	raw, err := LoadScopeDocument(true)
	if err != nil {
		return "", err
	}
	if _, err := MergeOverlayOnRaw(raw, overlay); err != nil {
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
		current, _, readErr := readOverlayMapAt(abs)
		if readErr != nil {
			return readErr
		}
		if !overlayMapsEqual(current, baseline) {
			return configErrorf("config.configuration_changed_while_editing")
		}
		if len(overlay) == 0 {
			return removeOverlayFile(abs)
		}
		return writeOverlayAt(abs, overlay)
	})
	if err != nil {
		return "", err
	}
	return abs, nil
}

// overlayAdvisoryLock keeps the exclusive lock out of the project tree so a
// save cannot leave .kander-config.json.lock next to user sources.
func overlayAdvisoryLock(overlay string) (string, error) {
	cfgPath, err := ConfigPath()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(overlay))
	return filepath.Join(filepath.Dir(cfgPath), "overlay-"+hex.EncodeToString(sum[:8])+".lock"), nil
}
