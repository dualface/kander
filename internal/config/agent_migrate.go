package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

// Status values for legacy inline agent migration items.
const (
	AgentMigrationStatusMigrate   = "migrate"
	AgentMigrationStatusCleanOnly = "clean_only"
	AgentMigrationStatusConflict  = "conflict"
	AgentMigrationStatusError     = "error"
)

// LegacyAgentMigrationPlan is the read-only migration plan computed from the
// global config.json and the global agents directory.
type LegacyAgentMigrationPlan struct {
	ConfigPath string                     `json:"config_path"`
	TargetDir  string                     `json:"target_dir"`
	TargetRoot string                     `json:"-"`
	Items      []LegacyAgentMigrationItem `json:"items"`
}

// LegacyAgentMigrationItem describes one legacy agents.<name> entry in
// config.json and its migration outcome.
type LegacyAgentMigrationItem struct {
	Name               string   `json:"name"`
	Status             string   `json:"status"`
	BaseBuiltin        string   `json:"base_builtin,omitempty"`
	TargetPath         string   `json:"target_path,omitempty"`
	Valid              bool     `json:"valid"`
	LegacyKeys         []string `json:"legacy_keys"`
	CleanKeys          []string `json:"clean_keys,omitempty"`
	OverridesBuiltin   bool     `json:"overrides_builtin,omitzero"`
	Written            bool     `json:"written,omitzero"`
	Cleaned            bool     `json:"cleaned,omitzero"`
	CleanSkippedReason string   `json:"clean_skipped_reason,omitempty"`
	Reason             string   `json:"reason,omitempty"`
	Warning            string   `json:"warning,omitempty"`

	renderedJSON    string
	checkTargetPath string
	legacySnapshot  map[string]any
}

// LegacyAgentMigrationResult records the outcome of applying a migration plan.
type LegacyAgentMigrationResult struct {
	ConfigPath         string                     `json:"config_path"`
	TargetDir          string                     `json:"target_dir"`
	BackupPath         string                     `json:"backup_path,omitempty"`
	ConfigCleaned      bool                       `json:"config_cleaned,omitzero"`
	Items              []LegacyAgentMigrationItem `json:"items"`
	SkippedCleanAgents []string                   `json:"skipped_clean_agents,omitempty"`
}

// HasFailures reports whether any item failed validation, conflicted with an
// existing file, or could not be cleaned due to concurrent modification.
func (r LegacyAgentMigrationResult) HasFailures() bool {
	return slices.ContainsFunc(r.Items, func(item LegacyAgentMigrationItem) bool {
		return item.Status == AgentMigrationStatusConflict || item.Status == AgentMigrationStatusError || item.CleanSkippedReason != ""
	})
}

// HasFailures reports whether any planned item is in conflict or error state.
func (p LegacyAgentMigrationPlan) HasFailures() bool {
	return slices.ContainsFunc(p.Items, func(item LegacyAgentMigrationItem) bool {
		return item.Status == AgentMigrationStatusConflict || item.Status == AgentMigrationStatusError
	})
}

// HasActionable reports whether applying the plan with cleanConfig would write
// at least one external agent file or clean at least one config.json entry.
func (p LegacyAgentMigrationPlan) HasActionable(cleanConfig bool) bool {
	return slices.ContainsFunc(p.Items, func(item LegacyAgentMigrationItem) bool {
		return item.Status == AgentMigrationStatusMigrate || (cleanConfig && item.Status == AgentMigrationStatusCleanOnly)
	})
}

func globalAgentDefinitionDir() (AgentDefinitionDir, error) {
	for _, dir := range AgentDefinitionDirs() {
		if dir.Source == AgentSourceGlobal {
			if dir.Root == "" {
				dir.Root = dir.Path
			}
			return dir, nil
		}
	}
	return AgentDefinitionDir{}, configErrorf("agent.migrate_no_target_dir")
}

// PlanLegacyAgentMigration inspects the global scope config.json (never a
// project overlay) for retired Schema v1 inline agent definition fields under
// agents.<name>, converts and strictly validates each matching entry as Schema
// v2, and checks target directory/file safety and conflicts without writing to
// disk. When filterByName is true, only onlyName is planned (an empty onlyName
// is rejected immediately).
func PlanLegacyAgentMigration(onlyName string, filterByName, cleanConfig bool) (LegacyAgentMigrationPlan, error) {
	if filterByName && onlyName == "" {
		return LegacyAgentMigrationPlan{}, agentDefinitionError("", Text("config.agent_name"))
	}
	cfgPath, err := ConfigPath()
	if err != nil {
		return LegacyAgentMigrationPlan{}, err
	}
	targetDirInfo, err := globalAgentDefinitionDir()
	if err != nil {
		return LegacyAgentMigrationPlan{}, err
	}
	plan := LegacyAgentMigrationPlan{
		ConfigPath: cfgPath,
		TargetDir:  targetDirInfo.Path,
		TargetRoot: targetDirInfo.Root,
		Items:      []LegacyAgentMigrationItem{},
	}

	abs, anchor, err := resolveFileAnchor(cfgPath)
	if err != nil {
		return plan, err
	}
	data, exists, err := fs.ReadRegularFileIfExists(anchor, abs)
	if err != nil {
		return plan, configErrorfWrap(err, "config.failed_to_read_config", cfgPath, err.Error())
	}
	if !exists {
		return plan, nil
	}
	raw, err := decodeJSON(data)
	if err != nil {
		return plan, configErrorfWrap(err, "config.failed_to_read_config", cfgPath, err.Error())
	}
	root, ok := asObject(raw)
	if !ok {
		return plan, configErrorf("config.config_root_must_be_a_json_object")
	}
	agentsRaw, hasAgents := root["agents"]
	if !hasAgents || agentsRaw == nil {
		return plan, nil
	}
	agentsObj, ok := asObject(agentsRaw)
	if !ok {
		return plan, agentDefinitionError("agents", Text("config.agent_object"))
	}

	targetDirAbs := targetDirInfo.Path
	if cleanedAbs, absErr := filepath.Abs(targetDirInfo.Path); absErr == nil {
		targetDirAbs = filepath.Clean(cleanedAbs)
	}

	for _, name := range slices.Sorted(maps.Keys(agentsObj)) {
		if filterByName && name != onlyName {
			continue
		}
		entryObj, ok := asObject(agentsObj[name])
		if !ok {
			if filterByName && onlyName == name {
				plan.Items = append(plan.Items, LegacyAgentMigrationItem{
					Name:       name,
					Status:     AgentMigrationStatusError,
					LegacyKeys: []string{},
					Reason:     agentDefinitionError(name, Text("config.agent_object")).Error(),
				})
			}
			continue
		}
		legacyMap := extractLegacyAgentFields(entryObj)
		if len(legacyMap) == 0 {
			continue
		}
		plan.Items = append(plan.Items, planLegacyAgentEntry(name, legacyMap, targetDirInfo.Root, targetDirInfo.Path, targetDirAbs, cleanConfig))
	}
	return plan, nil
}

func extractLegacyAgentFields(entry map[string]any) map[string]any {
	out := map[string]any{}
	for key, val := range entry {
		if IsLegacyAgentInlineField(key) {
			out[key] = val
		}
	}
	return out
}

func planLegacyAgentEntry(name string, legacyMap map[string]any, targetRoot, targetDir, targetDirAbs string, cleanConfig bool) LegacyAgentMigrationItem {
	keys := slices.Sorted(maps.Keys(legacyMap))
	item := LegacyAgentMigrationItem{
		Name:           name,
		LegacyKeys:     keys,
		legacySnapshot: cloneRawObjectDeep(legacyMap),
	}
	fail := func(reason string) LegacyAgentMigrationItem {
		item.Status = AgentMigrationStatusError
		item.Reason = reason
		return item
	}

	if !ValidAgentName(name) {
		return fail(agentDefinitionError(name, Text("config.agent_name")).Error())
	}

	targetPath := filepath.Join(targetDir, name+".json")
	item.TargetPath = targetPath

	def, baseBuiltin, dialect, err := convertLegacyAgentEntry(name, legacyMap)
	item.BaseBuiltin = baseBuiltin
	if err != nil {
		return fail(err.Error())
	}

	rendered, err := encodeAgentDefinition(def)
	if err != nil {
		return fail(err.Error())
	}

	parsedDef, err := parseAgentDefinitionFileWithDir(targetPath, name, targetDirAbs, []byte(rendered))
	if err != nil {
		if baseBuiltin == "" && (def.Path == "" || def.Args.Start == nil || def.Session.Mode == "") {
			return fail(Text("agent.migrate_missing_required", err.Error()))
		}
		return fail(err.Error())
	}
	item.Valid = true

	// Check target directory enumerability (matching agent_registry.go) and
	// existing target files before classifying as clean_only so unsafe paths or
	// user-managed global overrides are never bypassed into cleanup.
	dirExists, err := checkMigrationTargetDir(targetRoot, targetDir)
	if err != nil {
		return fail(err.Error())
	}
	if dirExists {
		fileExists, err := fs.RegularFileExists(targetRoot, targetPath)
		if err != nil {
			return fail(err.Error())
		}
		if fileExists {
			item.Status = AgentMigrationStatusConflict
			item.Reason = Text("agent.migrate_reason_conflict", targetPath)
			return item
		}
	}

	// Classify built-in entries whose migrated Schema v2 definition is
	// semantically identical to the embedded built-in as clean_only so we do not
	// shadow future built-in upgrades with a redundant global file.
	if (dialect == "" || dialect == name) && IsBuiltinAgent(name) {
		if builtinDef, _, ok := LookupBuiltinAgent(name); ok && agentDefinitionsEquivalent(parsedDef, builtinDef) {
			item.Status = AgentMigrationStatusCleanOnly
			item.TargetPath = ""
			item.checkTargetPath = targetPath
			item.Reason = Text("agent.migrate_reason_clean_only", name)
			if cleanConfig {
				item.CleanKeys = slices.Clone(keys)
			}
			return item
		}
	}

	if IsBuiltinAgent(name) {
		item.OverridesBuiltin = true
		item.Warning = Text("agent.migrate_warning_override_builtin", name, targetPath)
	}

	item.Status = AgentMigrationStatusMigrate
	item.renderedJSON = rendered
	if cleanConfig {
		item.CleanKeys = slices.Clone(keys)
	}
	return item
}

func checkMigrationTargetDir(targetRoot, targetDir string) (bool, error) {
	dirExists, err := fs.DirectoryExists(targetRoot, targetDir)
	if err != nil || !dirExists {
		return dirExists, err
	}
	if _, err := fs.ListDirectory(targetRoot, targetDir); err != nil {
		return true, err
	}
	return true, nil
}

func decodeLegacyField[T any](legacy map[string]any, name, field string, dst **T) error {
	raw, exists := legacy[field]
	if !exists {
		return nil
	}
	v, err := decodeLegacyObject[T](name, field, raw)
	if err != nil {
		return err
	}
	*dst = v
	return nil
}

func decodeLegacyObject[T any](name, field string, raw any) (*T, error) {
	if _, ok := asObject(raw); !ok {
		return nil, fmt.Errorf("%s: %s must be an object", name, field)
	}
	var out T
	if err := strictDecodeValue(raw, &out); err != nil {
		return nil, fmt.Errorf("%s: %s: %w", name, field, err)
	}
	return &out, nil
}

func convertLegacyAgentEntry(name string, legacy map[string]any) (AgentDefinition, string, string, error) {
	if rawVer, exists := legacy["schema_version"]; exists {
		ver, err := decodeStrictInt(rawVer)
		if err != nil || (ver != 0 && ver != 1) {
			return AgentDefinition{}, "", "", fmt.Errorf("%s: schema_version", name)
		}
	}

	var dialect string
	if rawDialect, exists := legacy["dialect"]; exists {
		s, ok := rawDialect.(string)
		if !ok || !validAgentText(s) {
			return AgentDefinition{}, "", "", fmt.Errorf("%s: dialect must be a non-empty string", name)
		}
		dialect = s
	}

	var (
		def         AgentDefinition
		baseBuiltin string
	)
	switch {
	case dialect != "":
		baseDef, _, ok := LookupBuiltinAgent(dialect)
		if !ok {
			return AgentDefinition{}, "", dialect, configErrorf("agent.migrate_unknown_dialect", name, dialect)
		}
		def = baseDef
		baseBuiltin = dialect
		if dialect != name {
			def.DisplayName = ""
			// Legacy AgentFor resolved an omitted path via AgentExecutableName(name):
			// a built-in name keeps its own built-in executable (e.g. agents.agy with
			// dialect "claude" still runs "agy"), and a non-built-in alias uses its
			// own name on PATH, while process_name stays inherited from the dialect.
			if ownBuiltin, _, ok := LookupBuiltinAgent(name); ok {
				def.Path = ownBuiltin.Path
			} else {
				def.Path = name
			}
		}
	case IsBuiltinAgent(name):
		baseDef, _, _ := LookupBuiltinAgent(name)
		def = baseDef
		baseBuiltin = name
	}

	def.SchemaVersion = AgentSchemaVersion
	def.Name = name

	for _, field := range []struct {
		key      string
		nonEmpty bool
		dst      *string
	}{
		{"path", true, &def.Path},
		{"process_name", true, &def.ProcessName},
		{"exit_command", false, &def.ExitCommand},
		{"rename_command", false, &def.RenameCommand},
	} {
		rawVal, exists := legacy[field.key]
		if !exists {
			continue
		}
		s, ok := rawVal.(string)
		if !ok || (field.nonEmpty && !validAgentText(s)) {
			if field.nonEmpty {
				return AgentDefinition{}, baseBuiltin, dialect, fmt.Errorf("%s: %s must be a non-empty string", name, field.key)
			}
			return AgentDefinition{}, baseBuiltin, dialect, fmt.Errorf("%s: %s must be a string", name, field.key)
		}
		*field.dst = s
	}

	if rawArgs, exists := legacy["args"]; exists {
		if err := applyLegacyArgs(name, rawArgs, &def.Args); err != nil {
			return AgentDefinition{}, baseBuiltin, dialect, err
		}
	}
	if rawSession, exists := legacy["session"]; exists {
		if err := applyLegacySession(name, rawSession, &def.Session); err != nil {
			return AgentDefinition{}, baseBuiltin, dialect, err
		}
	}
	if err := decodeLegacyField(legacy, name, "prompt_delivery", &def.PromptDelivery); err != nil {
		return AgentDefinition{}, baseBuiltin, dialect, err
	}
	if err := decodeLegacyField(legacy, name, "review", &def.Review); err != nil {
		return AgentDefinition{}, baseBuiltin, dialect, err
	}
	if err := decodeLegacyField(legacy, name, "rename_delivery", &def.RenameDelivery); err != nil {
		return AgentDefinition{}, baseBuiltin, dialect, err
	}
	if err := decodeLegacyField(legacy, name, "program_status", &def.ProgramStatus); err != nil {
		return AgentDefinition{}, baseBuiltin, dialect, err
	}
	if rawSS, exists := legacy["session_settings"]; exists {
		obj, ok := asObject(rawSS)
		if !ok {
			return AgentDefinition{}, baseBuiltin, dialect, fmt.Errorf("%s: session_settings must be an object", name)
		}
		def.SessionSettings = cloneSessionSettings(obj)
	}
	return def, baseBuiltin, dialect, nil
}

func applyLegacyArgs(name string, raw any, target *AgentArgs) error {
	obj, ok := asObject(raw)
	if !ok {
		return fmt.Errorf("%s: args must be an object", name)
	}
	slots := map[string]*[]string{
		"start":  &target.Start,
		"resume": &target.Resume,
		"review": &target.Review,
	}
	for _, key := range slices.Sorted(maps.Keys(obj)) {
		dst, ok := slots[key]
		if !ok {
			return fmt.Errorf("%s: unknown field args.%s", name, key)
		}
		list, err := decodeStrictStringSlice(obj[key])
		if err != nil {
			return fmt.Errorf("%s: args.%s: %w", name, key, err)
		}
		*dst = list
	}
	return nil
}

func escapeDottedKey(key string) string {
	return strings.NewReplacer(`\`, `\\`, `.`, `\.`).Replace(key)
}

func jsonFieldOutputSpec(field string) *process.OutputSpec {
	return &process.OutputSpec{Source: "stdout", Parse: "json_field:" + escapeDottedKey(field)}
}

var legacySessionKeys = map[string]struct{}{
	"mode": {}, "allocate": {}, "json_field": {}, "discovery": {}, "file": {},
}

func applyLegacySession(name string, raw any, target *AgentSessionDefinition) error {
	obj, ok := asObject(raw)
	if !ok {
		return fmt.Errorf("%s: session must be an object", name)
	}
	for _, key := range slices.Sorted(maps.Keys(obj)) {
		if !containsKey(legacySessionKeys, key) {
			return fmt.Errorf("%s: unknown field session.%s", name, key)
		}
	}

	if rawMode, exists := obj["mode"]; exists {
		mode, ok := rawMode.(string)
		if !ok || mode == "" {
			return fmt.Errorf("%s: session.mode must be a non-empty string", name)
		}
		if mode != target.Mode {
			if mode != "allocated" {
				target.Allocate = nil
			}
			if mode != "discovered" {
				target.Discovery = nil
			}
			target.File = nil
		}
		target.Mode = mode
	}

	var jsonField string
	hasJSONField := false
	if rawJF, exists := obj["json_field"]; exists && rawJF != nil {
		s, ok := rawJF.(string)
		if !ok {
			return fmt.Errorf("%s: session.json_field must be a string", name)
		}
		jsonField = s
		hasJSONField = true
	}

	if rawAlloc, exists := obj["allocate"]; exists {
		switch typed := rawAlloc.(type) {
		case nil:
			if jsonField != "" {
				return fmt.Errorf("%s: session.json_field requires session.allocate", name)
			}
			target.Allocate = nil
		case []any:
			cmd, err := decodeStrictStringSlice(typed)
			if err != nil {
				return fmt.Errorf("%s: session.allocate: %w", name, err)
			}
			alloc := &SessionAllocate{Command: cmd}
			if jsonField != "" {
				alloc.Output = jsonFieldOutputSpec(jsonField)
			}
			target.Allocate = alloc
		case map[string]any:
			if jsonField != "" {
				return fmt.Errorf("%s: session.json_field cannot be combined with object session.allocate", name)
			}
			alloc, err := decodeLegacyObject[SessionAllocate](name, "session.allocate", typed)
			if err != nil {
				return err
			}
			target.Allocate = alloc
		default:
			return fmt.Errorf("%s: session.allocate must be an array or object", name)
		}
	} else if hasJSONField && jsonField != "" {
		if target.Allocate == nil {
			return fmt.Errorf("%s: session.json_field requires session.allocate", name)
		}
		alloc := cloneSessionAllocate(target.Allocate)
		alloc.Output = jsonFieldOutputSpec(jsonField)
		target.Allocate = alloc
	}

	if rawDisc, exists := obj["discovery"]; exists {
		if rawDisc == nil {
			target.Discovery = nil
		} else {
			disc, err := decodeLegacySessionDiscovery(name, rawDisc)
			if err != nil {
				return err
			}
			target.Discovery = disc
		}
	}

	if rawFile, exists := obj["file"]; exists && rawFile != nil {
		sf, err := decodeLegacyObject[SessionFile](name, "session.file", rawFile)
		if err != nil {
			return err
		}
		target.File = sf
	}
	return nil
}

func decodeLegacySessionDiscovery(name string, raw any) (*SessionDiscovery, error) {
	obj, ok := asObject(raw)
	if !ok {
		return nil, fmt.Errorf("%s: session.discovery must be an object", name)
	}
	rawArgs, hasArgs := obj["args"]
	rawCmd, hasCmd := obj["command"]
	if hasArgs && hasCmd {
		return nil, fmt.Errorf("%s: session.discovery cannot set both args and command", name)
	}
	rest := make(map[string]any, len(obj))
	for k, v := range obj {
		if k != "args" && k != "command" {
			rest[k] = v
		}
	}
	var disc SessionDiscovery
	if err := strictDecodeValue(rest, &disc); err != nil {
		return nil, fmt.Errorf("%s: session.discovery: %w", name, err)
	}
	switch {
	case hasArgs:
		args, err := decodeStrictStringSlice(rawArgs)
		if err != nil {
			return nil, fmt.Errorf("%s: session.discovery.args: %w", name, err)
		}
		disc.Command = append([]string{"{path}"}, args...)
	case hasCmd:
		cmd, err := decodeStrictStringSlice(rawCmd)
		if err != nil {
			return nil, fmt.Errorf("%s: session.discovery.command: %w", name, err)
		}
		disc.Command = cmd
	}
	return &disc, nil
}

func decodeStrictInt(raw any) (int, error) {
	switch v := raw.(type) {
	case json.Number:
		return strconv.Atoi(v.String())
	case float64:
		if float64(int(v)) != v {
			return 0, errors.New("not an integer")
		}
		return int(v), nil
	case int:
		return v, nil
	default:
		return 0, errors.New("not an integer")
	}
}

func decodeStrictStringSlice(raw any) ([]string, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, errors.New("must be an array of strings")
	}
	out := make([]string, len(items))
	for i, elem := range items {
		s, ok := elem.(string)
		if !ok {
			return nil, fmt.Errorf("element %d must be a string", i)
		}
		out[i] = s
	}
	return out, nil
}

func strictDecodeValue(raw any, dst any) error {
	data, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}

func encodeAgentDefinition(def AgentDefinition) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(def); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func agentDefinitionsEquivalent(a, b AgentDefinition) bool {
	na := normalizeAgentDefaults(cloneAgent(a))
	nb := normalizeAgentDefaults(cloneAgent(b))
	na.DefinitionDir = ""
	nb.DefinitionDir = ""
	ea, errA := encodeAgentDefinition(na)
	eb, errB := encodeAgentDefinition(nb)
	return errA == nil && errB == nil && ea == eb
}

// ApplyLegacyAgentMigration executes a previously computed migration plan.
// External agent JSON files are written atomically with replace=false to
// prevent TOCTOU overwrites. When cleanConfig is true, retired keys of written
// and clean_only entries are removed from config.json under withConfigLock
// after verifying the keys did not drift since planning, writing a backup first.
func ApplyLegacyAgentMigration(plan LegacyAgentMigrationPlan, cleanConfig bool) (LegacyAgentMigrationResult, error) {
	result := LegacyAgentMigrationResult{
		ConfigPath: plan.ConfigPath,
		TargetDir:  plan.TargetDir,
		Items:      slices.Clone(plan.Items),
	}

	hasMigrate := slices.ContainsFunc(result.Items, func(item LegacyAgentMigrationItem) bool {
		return item.Status == AgentMigrationStatusMigrate
	})

	failItem := func(idx int, status, reason string) {
		result.Items[idx].Status = status
		result.Items[idx].Reason = reason
		result.Items[idx].CleanKeys = nil
	}

	wroteAny := false
	if hasMigrate {
		dirErr := ensureMigrationTargetDir(plan.TargetRoot, plan.TargetDir)
		for i := range result.Items {
			if result.Items[i].Status != AgentMigrationStatusMigrate {
				continue
			}
			if dirErr != nil {
				failItem(i, AgentMigrationStatusError, dirErr.Error())
				continue
			}
			err := fs.WriteTextAtomicInherited(plan.TargetRoot, result.Items[i].TargetPath, result.Items[i].renderedJSON, false)
			if err != nil {
				if errors.Is(err, os.ErrExist) {
					failItem(i, AgentMigrationStatusConflict, Text("agent.migrate_reason_conflict", result.Items[i].TargetPath))
				} else {
					failItem(i, AgentMigrationStatusError, err.Error())
				}
				continue
			}
			result.Items[i].Written = true
			wroteAny = true
		}
	}
	if wroteAny {
		ReloadAgentDefinitions()
		// Confirm each written definition actually loads from the global layer
		// before marking it eligible for config.json cleanup (e.g. a sibling
		// symlink added concurrently would make the registry reject the whole dir).
		for i := range result.Items {
			if !result.Items[i].Written {
				continue
			}
			if _, src, _, ok := LookupAgentEntry(result.Items[i].Name); !ok || src != AgentSourceGlobal {
				result.Items[i].Written = false
				failItem(i, AgentMigrationStatusError, verifyGlobalLoadFailureReason(result.Items[i].Name))
			}
		}
	}

	if !cleanConfig {
		return result, nil
	}

	// Re-verify clean_only entries right before cleanup in case a target file
	// or unsafe directory entry appeared between planning and apply.
	hasCleanOnly := slices.ContainsFunc(result.Items, func(item LegacyAgentMigrationItem) bool {
		return item.Status == AgentMigrationStatusCleanOnly
	})
	if hasCleanOnly {
		dirExists, dirErr := checkMigrationTargetDir(plan.TargetRoot, plan.TargetDir)
		for i := range result.Items {
			if result.Items[i].Status != AgentMigrationStatusCleanOnly {
				continue
			}
			if dirErr != nil {
				failItem(i, AgentMigrationStatusError, dirErr.Error())
				continue
			}
			if dirExists && result.Items[i].checkTargetPath != "" {
				fileExists, fileErr := fs.RegularFileExists(plan.TargetRoot, result.Items[i].checkTargetPath)
				if fileErr != nil {
					failItem(i, AgentMigrationStatusError, fileErr.Error())
					continue
				}
				if fileExists {
					result.Items[i].TargetPath = result.Items[i].checkTargetPath
					failItem(i, AgentMigrationStatusConflict, Text("agent.migrate_reason_conflict", result.Items[i].checkTargetPath))
				}
			}
		}
	}

	var eligible []int
	for i, item := range result.Items {
		if (item.Status == AgentMigrationStatusMigrate && item.Written) || item.Status == AgentMigrationStatusCleanOnly {
			eligible = append(eligible, i)
		}
	}
	if len(eligible) == 0 {
		return result, nil
	}

	err := withConfigLock(plan.ConfigPath, func() error {
		return cleanLegacyAgentConfigAt(plan.ConfigPath, &result, eligible)
	})
	return result, err
}

func verifyGlobalLoadFailureReason(name string) string {
	for _, rep := range AgentDefinitionReports() {
		if rep.Source == AgentSourceGlobal && rep.Err != nil && (rep.Name == "" || rep.Name == name) {
			return Text("agent.migrate_verify_load_failed", name, rep.Err.Error())
		}
	}
	return Text("agent.migrate_verify_load_failed", name, "not active in global registry")
}

func ensureMigrationTargetDir(targetRoot, targetDir string) error {
	if err := fs.EnsureInheritedDirectoryPath(targetDir); err != nil {
		return err
	}
	exists, err := checkMigrationTargetDir(targetRoot, targetDir)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%s: directory missing after creation", targetDir)
	}
	return nil
}

func cleanLegacyAgentConfigAt(cfgPath string, result *LegacyAgentMigrationResult, eligible []int) error {
	abs, anchor, err := resolveFileAnchor(cfgPath)
	if err != nil {
		return err
	}
	data, exists, err := fs.ReadRegularFileIfExists(anchor, abs)
	if err != nil {
		return configErrorfWrap(err, "config.failed_to_read_config", cfgPath, err.Error())
	}
	skipItem := func(idx int) {
		name := result.Items[idx].Name
		result.Items[idx].CleanSkippedReason = Text("agent.migrate_clean_skipped_changed", name)
		result.SkippedCleanAgents = append(result.SkippedCleanAgents, name)
	}
	if !exists {
		for _, idx := range eligible {
			skipItem(idx)
		}
		return nil
	}
	tree, err := parseJSONTree(data)
	if err != nil {
		return configErrorfWrap(err, "config.failed_to_read_config", cfgPath, err.Error())
	}
	root, ok := asObject(tree.toAny())
	if !ok {
		return configErrorf("config.config_root_must_be_a_json_object")
	}
	agentsObj, _ := asObject(root["agents"])
	agentsNode, _ := tree.get("agents")

	var toClean []int
	for _, idx := range eligible {
		item := &result.Items[idx]
		entryObj, hasEntry := asObject(agentsObj[item.Name])
		if !hasEntry || agentsNode == nil || agentsNode.attrs[item.Name] == nil || !reflect.DeepEqual(extractLegacyAgentFields(entryObj), item.legacySnapshot) {
			skipItem(idx)
			continue
		}
		toClean = append(toClean, idx)
	}
	if len(toClean) == 0 {
		return nil
	}

	backup, err := writeBackupAt(anchor, abs, data)
	if err != nil {
		return err
	}

	for _, idx := range toClean {
		item := &result.Items[idx]
		for _, key := range item.LegacyKeys {
			tree.deletePath(true, "agents", item.Name, key)
		}
	}

	formatted, err := tree.formatIndent()
	if err != nil {
		return err
	}
	if err := fs.WriteTextAtomicInherited(anchor, abs, string(formatted), true); err != nil {
		return wrapSaveError(cfgPath, err)
	}

	result.BackupPath = backup
	result.ConfigCleaned = true
	for _, idx := range toClean {
		result.Items[idx].Cleaned = true
	}
	return nil
}
