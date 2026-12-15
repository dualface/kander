package config

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
)

func resolveFileAnchor(path string) (abs, anchor string, err error) {
	abs, err = lexicalAbsolute(path)
	if err != nil {
		return "", "", err
	}
	anchor, err = volumeAnchor(abs)
	if err != nil {
		return "", "", err
	}
	return abs, anchor, nil
}

func writeTextAtomicAt(path, content string, replace bool) error {
	abs, anchor, err := resolveFileAnchor(path)
	if err != nil {
		return err
	}
	if err := fs.EnsureInheritedDirectoryPath(filepath.Dir(abs)); err != nil {
		return wrapSaveError(path, err)
	}
	if err := fs.WriteTextAtomicInherited(anchor, abs, content, replace); err != nil {
		return wrapSaveError(path, err)
	}
	return nil
}

func writeBackupAt(anchor, abs string, data []byte) (string, error) {
	backup := abs + ".bak." + time.Now().UTC().Format("20060102T150405.000000000")
	if err := fs.WriteTextAtomicInherited(anchor, backup, string(data), false); err != nil {
		return "", err
	}
	return backup, nil
}

func readConfigBytes(path string) ([]byte, error) {
	if runtime.GOOS == "windows" {
		abs, anchor, err := resolveFileAnchor(path)
		if err != nil {
			return nil, err
		}
		file, err := fs.OpenRegularFileIfExists(anchor, abs)
		if err != nil {
			return nil, err
		}
		if file == nil {
			return nil, nil
		}
		defer file.Close()
		return io.ReadAll(file)
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, configErrorf("config.config_is_not_a_regular_file", path)
	}
	return os.ReadFile(path)
}

func loadValidated(path string, missingOK bool) (*Config, error) {
	cfg, _, err := loadScopeRawAt(path, missingOK)
	return cfg, err
}

func loadScopeRawAt(path string, missingOK bool) (*Config, map[string]any, error) {
	raw, err := readScopeRawObjectAt(path, missingOK)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := Validate(cloneRawObjectDeep(raw))
	if err != nil {
		return nil, nil, err
	}
	return cfg, raw, nil
}

func readConfigBytesWrapped(path string) ([]byte, error) {
	data, err := readConfigBytes(path)
	if err != nil {
		return nil, configErrorfWrap(err, "config.failed_to_read_config", path, err.Error())
	}
	return data, nil
}

func readScopeRawObjectAt(path string, missingOK bool) (map[string]any, error) {
	data, err := readConfigBytesWrapped(path)
	if err != nil {
		return nil, err
	}
	if data == nil {
		if !missingOK {
			return nil, configErrorf("config.config_does_not_exist", path)
		}
		obj, err := DocumentFromConfig(DefaultConfig())
		if err != nil {
			return nil, err
		}
		return cloneRawObjectDeep(obj), nil
	}
	raw, err := decodeJSON(data)
	if err != nil {
		return nil, configErrorfWrap(err, "config.failed_to_read_config", path, err.Error())
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, configErrorf("config.config_root_must_be_a_json_object")
	}
	return cloneRawObjectDeep(obj), nil
}

func loadEffective(cwd string, missingOK bool) (*Config, error) {
	layers, err := readLayers(cwd, missingOK)
	if err != nil {
		return nil, err
	}
	cfg, _, err := layers.effective()
	if err != nil {
		return nil, err
	}
	return layers.withPolicy(cfg), nil
}

func (l layerDocuments) withPolicy(cfg *Config) *Config {
	out := Clone(cfg)
	scope := policyLayer{doc: l.scope}
	if exists, err := Exists(); err != nil || !exists {

		scope.doc = nil
	}
	scope.path, _ = ConfigPath()
	applyPolicyCache(out, []policyLayer{scope, {path: l.overlayPath, doc: l.overlay}})
	out.layered = out.layered || l.overlay != nil
	return out
}

type layerDocuments struct {
	scopeConfig *Config
	scope       map[string]any
	overlayPath string
	overlay     map[string]any
}

func readLayers(cwd string, missingOK bool) (layerDocuments, error) {
	path, err := ConfigPath()
	if err != nil {
		return layerDocuments{}, err
	}
	cfg, raw, err := loadScopeRawAt(path, missingOK)
	if err != nil {
		return layerDocuments{}, err
	}
	overlayPath, overlayRaw, err := readOverlay(cwd)
	if err != nil {
		return layerDocuments{}, err
	}
	return layerDocuments{scopeConfig: cfg, scope: raw, overlayPath: overlayPath, overlay: overlayRaw}, nil
}

func (l layerDocuments) effective() (*Config, map[string]any, error) {
	if l.overlay == nil {
		return l.scopeConfig, l.scope, nil
	}
	effective, merged, err := validateLayersWith(l.scope, l.overlay, LauncherNames)
	if err != nil {
		return nil, nil, err
	}
	markOverlayIgnored(effective, l.scopeConfig, l.overlayPath, l.overlay)
	return effective, merged, nil
}

func validateLayers(scope, overlay map[string]any) (*Config, map[string]any, error) {
	return validateLayersWith(scope, overlay, LauncherNames)
}

func validateLayersWith(scope, overlay map[string]any, launchers func() []string) (*Config, map[string]any, error) {
	if scope == nil {
		scope = map[string]any{}
	}
	base := cloneRawObjectDeep(scope)
	if len(overlay) == 0 {
		cfg, err := validateWithLaunchers(base, launchers)
		return cfg, base, err
	}
	merged, err := mergeOverlayRaw(base, overlay)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := validateWithLaunchers(merged, launchers)
	return cfg, merged, err
}

func markOverlayIgnored(effective, scope *Config, overlayPath string, overlay map[string]any) {
	inScope := make(map[string]struct{}, len(scope.Ignored))
	for _, item := range scope.Ignored {
		inScope[item.PathString()] = struct{}{}
	}
	for i := range effective.Ignored {
		item := &effective.Ignored[i]
		if _, ok := inScope[item.PathString()]; !ok || OverlayHas(overlay, item.Path...) {
			item.Source = overlayPath
		}
	}
}

func carryIgnored(dst, src *Config) {
	if src == nil || dst == nil {
		return
	}
	known := make(map[string]struct{}, len(dst.Ignored))
	for _, item := range dst.Ignored {
		known[item.PathString()] = struct{}{}
	}
	for _, item := range src.Ignored {
		if _, ok := known[item.PathString()]; !ok {
			dst.Ignored = append(dst.Ignored, item)
		}
	}
}

func Load(missingOK bool) (*Config, error) {
	return loadEffective("", missingOK)
}

func LoadFor(cwd string) (*Config, error) {
	return loadEffective(cwd, false)
}

func LoadScope(missingOK bool) (*Config, error) {
	cfg, _, err := LoadScopeRaw(missingOK)
	return cfg, err
}

func LoadScopeRaw(missingOK bool) (*Config, map[string]any, error) {
	path, err := ConfigPath()
	if err != nil {
		return nil, nil, err
	}
	return loadScopeRawAt(path, missingOK)
}

func LoadOptionsLayers() (scope *Config, scopeRaw map[string]any, overlayPath string, overlayRaw map[string]any, err error) {
	layers, err := readLayers("", false)
	if err != nil {
		return nil, nil, "", nil, err
	}
	if _, _, err := layers.effective(); err != nil {
		return nil, nil, "", nil, err
	}
	return layers.scopeConfig, layers.scope, layers.overlayPath, layers.overlay, nil
}

func Exists() (bool, error) {
	path, err := ConfigPath()
	if err != nil {
		return false, err
	}
	data, err := readConfigBytesWrapped(path)
	if err != nil {
		return false, err
	}
	return data != nil, nil
}

func Effective(cfg *Config) (*Config, error) {
	if cfg == nil {
		loaded, err := Load(true)
		if err != nil {
			return nil, err
		}
		cfg = loaded
	} else {
		raw, err := DocumentFromConfig(cfg)
		if err != nil {
			return nil, err
		}
		validated, err := Validate(raw)
		if err != nil {
			return nil, err
		}
		carryIgnored(validated, cfg)
		validated.Policy, validated.policyLocal, validated.layered = cfg.Policy, cfg.policyLocal, cfg.layered
		cfg = validated
	}
	if cfg.WelcomeComplete {
		return cfg, nil
	}
	defaults := DefaultConfig()
	if cfg.Policy.Applied() {

		PolicyValuesOf(cfg).ApplyTo(defaults)
		defaults.Policy, defaults.policyLocal, defaults.layered = cfg.Policy, cfg.policyLocal, cfg.layered
	}

	defaults.Server, defaults.Project, defaults.Host = cfg.Server, cfg.Project, cfg.Host
	return defaults, nil
}

func encodeConfig(cfg *Config) ([]byte, error) {
	payload, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(payload, '\n'), nil
}

func wrapSaveError(path string, err error) *Error {
	if path == "" {
		return configErrorfWrap(err, "config.failed_to_write_config", err.Error())
	}
	return configErrorfWrap(err, "config.failed_to_write_config_2", path, err.Error())
}

func withConfigLock(path string, fn func() error) error {
	abs, err := lexicalAbsolute(path)
	if err != nil {
		return err
	}
	return withConfigLockFile(abs, abs+".lock", fn)
}

func withConfigLockFile(dataPath, lockPath string, fn func() error) error {
	absData, err := lexicalAbsolute(dataPath)
	if err != nil {
		return err
	}
	absLock, anchor, err := resolveFileAnchor(lockPath)
	if err != nil {
		return err
	}
	for _, dir := range []string{filepath.Dir(absData), filepath.Dir(absLock)} {
		if err := fs.EnsureInheritedDirectoryPath(dir); err != nil {
			return wrapSaveError(dataPath, err)
		}
	}
	lockFile, err := fs.OpenAppendFile(anchor, absLock)
	if err != nil {
		return wrapSaveError(dataPath, err)
	}
	lock, err := fs.LockExclusive(lockFile.File)
	if err != nil {
		_ = lockFile.Close()
		return wrapSaveError(dataPath, err)
	}
	operationErr := fn()
	unlockErr := lock.Unlock()
	closeErr := lockFile.Close()
	if operationErr != nil {
		return operationErr
	}
	if unlockErr != nil {
		return wrapSaveError(dataPath, unlockErr)
	}
	if closeErr != nil {
		return wrapSaveError(dataPath, closeErr)
	}
	return nil
}

func saveConfigAt(path string, cfg *Config) (string, error) {
	if cfg.layered {

		return "", configErrorf("config.save_layered_config")
	}
	raw, err := DocumentFromConfig(cfg)
	if err != nil {
		return "", err
	}
	validated, err := Validate(raw)
	if err != nil {
		return "", err
	}
	carryIgnored(validated, cfg)
	payload, err := encodeConfigKeeping(validated, ignoredOfFile(path))
	if err != nil {
		return "", wrapSaveError(path, err)
	}
	if err := writeTextAtomicAt(path, string(payload), true); err != nil {
		return "", err
	}
	return path, nil
}

func Save(cfg *Config) (string, error) {
	path, err := ConfigPath()
	if err != nil {
		return "", err
	}
	var saved string
	err = withConfigLock(path, func() error {
		var saveErr error
		saved, saveErr = saveConfigAt(path, cfg)
		return saveErr
	})
	return saved, err
}

func Update(mutate func(*Config) error) (string, error) {
	path, err := ConfigPath()
	if err != nil {
		return "", err
	}
	return UpdateAt(path, mutate)
}

func UpdateAt(path string, mutate func(*Config) error) (string, error) {
	var saved string
	err := withConfigLock(path, func() error {
		cfg, loadErr := loadValidated(path, true)
		if loadErr != nil {
			return loadErr
		}
		if mutate != nil {
			if mutateErr := mutate(cfg); mutateErr != nil {
				return mutateErr
			}
		}
		var saveErr error
		saved, saveErr = saveConfigAt(path, cfg)
		return saveErr
	})
	return saved, err
}

func SetLanguageIfPresent(path, lang string) error {
	if !contains(Languages, lang) {
		return choiceError("language", strings.Join(Languages, ", "))
	}
	if path == "" {
		return nil
	}
	data, err := readConfigBytesWrapped(path)
	if err != nil || data == nil {
		return err
	}
	return withConfigLock(path, func() error {
		cfg, loadErr := loadValidated(path, false)
		if loadErr != nil {
			return loadErr
		}
		if cfg.Language == lang {
			return nil
		}
		cfg.Language = lang
		_, saveErr := saveConfigAt(path, cfg)
		return saveErr
	})
}

func nonZeroAgents(m map[string]AgentHostSettings) map[string]AgentHostSettings {
	out := map[string]AgentHostSettings{}
	for name, def := range m {
		if !def.isZero() {
			out[name] = def
		}
	}
	return out
}

func configEditConflicts(current, baseline, target *Config) bool {
	if current == nil || baseline == nil || target == nil {
		return true
	}
	currentValue := reflect.ValueOf(*current)
	baselineValue := reflect.ValueOf(*baseline)
	targetValue := reflect.ValueOf(*target)
	for i := range currentValue.NumField() {

		field := currentValue.Type().Field(i)
		if field.Name == "Ignored" || field.Name == "Policy" || !field.IsExported() {
			continue
		}
		currentField := currentValue.Field(i).Interface()
		baselineField := baselineValue.Field(i).Interface()
		targetField := targetValue.Field(i).Interface()
		if field.Name == "Agents" {
			currentField, baselineField, targetField = nonZeroAgents(current.Agents), nonZeroAgents(baseline.Agents), nonZeroAgents(target.Agents)
		}
		if !reflect.DeepEqual(currentField, baselineField) && !reflect.DeepEqual(currentField, targetField) {
			return true
		}
	}
	return false
}

func SaveIfUnchanged(cfg, baseline *Config) (string, error) {
	path, err := ConfigPath()
	if err != nil {
		return "", err
	}
	var saved string
	err = withConfigLock(path, func() error {
		data, readErr := readConfigBytesWrapped(path)
		if readErr != nil {
			return readErr
		}
		if data != nil {
			current, loadErr := loadValidated(path, false)
			if loadErr != nil {
				return loadErr
			}
			if configEditConflicts(current, baseline, cfg) {
				return configErrorf("config.configuration_changed_while_editing")
			}
		}
		var saveErr error
		saved, saveErr = saveConfigAt(path, cfg)
		return saveErr
	})
	return saved, err
}
