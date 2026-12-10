package config

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/dualface/kander/v2/internal/fs"
)

// Agent definition sources in ascending precedence.
const (
	AgentSourceEmbedded     = "embedded"
	AgentSourceGlobal       = "global"
	AgentDefinitionsDirName = "agents"
)

// AgentDefinitionDir is one user agent definition directory.
type AgentDefinitionDir struct {
	Source string
	// Root is the trusted share directory; Path is its agents directory.
	Root string
	Path string
}

// AgentDefinitionReport is the load outcome of one agent definition source:
// an embedded definition, a user definition file, or a user definitions
// directory that could not be listed.
type AgentDefinitionReport struct {
	Source      string
	Path        string
	Name        string
	DisplayName string
	// Active is false when a higher-precedence file of the same name replaced
	// this one or when loading failed.
	Active bool
	Err    error
}

type loadedAgentDefinition struct {
	source string
	path   string
	def    AgentDefinition
}

type agentFileFingerprint struct {
	name    string
	kind    fs.Kind
	size    int64
	modTime int64
}

type agentDirFingerprint struct {
	source  string
	root    string
	path    string
	exists  bool
	listErr string
	files   []agentFileFingerprint
}

var agentRegistry struct {
	sync.Mutex
	embedded     []*loadedAgentDefinition
	userLoaded   bool
	fingerprint  []agentDirFingerprint
	active       []*loadedAgentDefinition
	activeByName map[string]*loadedAgentDefinition
	reports      []AgentDefinitionReport
}

// AgentDefinitionDirs lists the user agent definition directories in ascending
// precedence. Tests replace it to isolate from the host's share directory.
var AgentDefinitionDirs = defaultAgentDefinitionDirs

func defaultAgentDefinitionDirs() []AgentDefinitionDir {
	global, err := GlobalInstallPaths()
	if err != nil {
		return nil
	}
	return []AgentDefinitionDir{{
		Source: AgentSourceGlobal,
		Root:   global.ShareDir,
		Path:   filepath.Join(global.ShareDir, AgentDefinitionsDirName),
	}}
}

// ReloadAgentDefinitions discards the cached user agent definitions; the next
// lookup reads the definition directories again.
func ReloadAgentDefinitions() {
	agentRegistry.Lock()
	defer agentRegistry.Unlock()
	agentRegistry.userLoaded = false
	agentRegistry.fingerprint = nil
	agentRegistry.active = nil
	agentRegistry.activeByName = nil
	agentRegistry.reports = nil
}

// AgentDefinitionReports returns the load outcome of every user agent
// definition file (and any directory listing error).
func AgentDefinitionReports() []AgentDefinitionReport {
	agentRegistry.Lock()
	defer agentRegistry.Unlock()
	ensureAgentDefinitionsLocked()
	return slices.Clone(agentRegistry.reports)
}

// AgentDefinitionInventory includes embedded and user load outcomes in
// precedence order. Invalid overrides remain visible alongside the active
// fallback.
func AgentDefinitionInventory() []AgentDefinitionReport {
	agentRegistry.Lock()
	defer agentRegistry.Unlock()
	ensureAgentDefinitionsLocked()
	reports := make([]AgentDefinitionReport, 0, len(agentRegistry.embedded)+len(agentRegistry.reports))
	for _, emb := range agentRegistry.embedded {
		active := agentRegistry.activeByName[emb.def.Name] == emb
		reports = append(reports, AgentDefinitionReport{
			Source:      emb.source,
			Path:        emb.path,
			Name:        emb.def.Name,
			DisplayName: effectiveDisplayName(emb.def),
			Active:      active,
		})
	}
	return append(reports, agentRegistry.reports...)
}

// LookupAgent returns a detached deep copy of the active definition for name.
func LookupAgent(name string) (AgentDefinition, bool) {
	def, _, _, ok := LookupAgentEntry(name)
	return def, ok
}

// LookupAgentEntry returns a detached deep copy of the active definition for
// name along with its source ("embedded" or "global") and definition path.
func LookupAgentEntry(name string) (AgentDefinition, string, string, bool) {
	agentRegistry.Lock()
	defer agentRegistry.Unlock()
	ensureAgentDefinitionsLocked()
	loaded, ok := agentRegistry.activeByName[name]
	if !ok {
		return AgentDefinition{}, "", "", false
	}
	return cloneAgent(loaded.def), loaded.source, loaded.path, true
}

// LookupBuiltinAgent returns a detached deep copy of the embedded built-in
// definition for name and its embedded path, unaffected by global overrides.
func LookupBuiltinAgent(name string) (AgentDefinition, string, bool) {
	agentRegistry.Lock()
	defer agentRegistry.Unlock()
	for _, emb := range agentRegistry.embedded {
		if emb.def.Name == name {
			return cloneAgent(emb.def), emb.path, true
		}
	}
	return AgentDefinition{}, "", false
}

// IsBuiltinAgent reports whether name is an embedded built-in agent.
func IsBuiltinAgent(name string) bool {
	return isBuiltinAgent(name)
}

// AgentNames returns all active agent names: built-in agents in
// agents/index.json order followed by valid external agents in sorted order.
func AgentNames() []string {
	agentRegistry.Lock()
	defer agentRegistry.Unlock()
	ensureAgentDefinitionsLocked()
	names := make([]string, 0, len(agentRegistry.active))
	var custom []string
	for _, loaded := range agentRegistry.active {
		if isBuiltinAgent(loaded.def.Name) {
			names = append(names, loaded.def.Name)
		} else {
			custom = append(custom, loaded.def.Name)
		}
	}
	slices.Sort(custom)
	return append(names, custom...)
}

// HasAgent reports whether name is an active agent in the registry.
func HasAgent(name string) bool {
	_, ok := LookupAgent(name)
	return ok
}

func effectiveDisplayName(def AgentDefinition) string {
	if def.DisplayName != "" {
		return def.DisplayName
	}
	return def.Name
}

func ensureAgentDefinitionsLocked() {
	dirs := AgentDefinitionDirs()
	fp, listed := scanAgentDirFingerprints(dirs)
	if agentRegistry.userLoaded && fingerprintsMatch(agentRegistry.fingerprint, fp) {
		return
	}
	active, byName, reports := loadAgentDefinitions(agentRegistry.embedded, dirs, listed)
	agentRegistry.active = active
	agentRegistry.activeByName = byName
	agentRegistry.reports = reports
	agentRegistry.fingerprint = fp
	agentRegistry.userLoaded = true
}

type listedAgentDir struct {
	entries []fs.DirEntry
	err     error
	missing bool
}

func scanAgentDirFingerprints(dirs []AgentDefinitionDir) ([]agentDirFingerprint, []listedAgentDir) {
	fps := make([]agentDirFingerprint, len(dirs))
	listed := make([]listedAgentDir, len(dirs))
	for i, dir := range dirs {
		root := dir.Root
		if root == "" {
			root = dir.Path
		}
		fp := agentDirFingerprint{
			source: dir.Source,
			root:   root,
			path:   dir.Path,
		}
		if _, err := os.Lstat(dir.Path); os.IsNotExist(err) {
			listed[i].missing = true
			fps[i] = fp
			continue
		}
		fp.exists = true
		entries, err := fs.ListDirectory(root, dir.Path)
		if err != nil {
			fp.listErr = err.Error()
			listed[i].err = err
			fps[i] = fp
			continue
		}
		slices.SortFunc(entries, func(a, b fs.DirEntry) int {
			return cmp.Compare(a.Name, b.Name)
		})
		listed[i].entries = entries
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name, ".json") {
				continue
			}
			entryPath := filepath.Join(dir.Path, entry.Name)
			var size, modTime int64
			if info, statErr := os.Lstat(entryPath); statErr == nil {
				size = info.Size()
				modTime = info.ModTime().UnixNano()
			}
			fp.files = append(fp.files, agentFileFingerprint{
				name:    entry.Name,
				kind:    entry.Kind,
				size:    size,
				modTime: modTime,
			})
		}
		fps[i] = fp
	}
	return fps, listed
}

func fingerprintsMatch(a, b []agentDirFingerprint) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		// Never reuse a cached directory listing error so recovery is immediate.
		if a[i].listErr != "" || b[i].listErr != "" {
			return false
		}
		if a[i].source != b[i].source || a[i].root != b[i].root || a[i].path != b[i].path || a[i].exists != b[i].exists {
			return false
		}
		if !slices.Equal(a[i].files, b[i].files) {
			return false
		}
	}
	return true
}

func loadAgentDefinitions(embedded []*loadedAgentDefinition, dirs []AgentDefinitionDir, listed []listedAgentDir) ([]*loadedAgentDefinition, map[string]*loadedAgentDefinition, []AgentDefinitionReport) {
	active := slices.Clone(embedded)
	byName := make(map[string]*loadedAgentDefinition, len(active))
	for _, loaded := range active {
		byName[loaded.def.Name] = loaded
	}
	var reports []AgentDefinitionReport
	for i, dir := range dirs {
		if listed[i].missing {
			continue
		}
		if listed[i].err != nil {
			reports = append(reports, AgentDefinitionReport{
				Source: dir.Source,
				Path:   dir.Path,
				Err:    listed[i].err,
			})
			continue
		}
		root := dir.Root
		if root == "" {
			root = dir.Path
		}
		for _, entry := range listed[i].entries {
			if !strings.HasSuffix(entry.Name, ".json") {
				continue
			}
			filePath := filepath.Join(dir.Path, entry.Name)
			expectedName := strings.TrimSuffix(entry.Name, ".json")
			report := AgentDefinitionReport{
				Source: dir.Source,
				Path:   filePath,
				Name:   expectedName,
			}
			if entry.Kind != fs.KindFile {
				report.Err = fmt.Errorf("%s: not a regular file", filePath)
				reports = append(reports, report)
				continue
			}
			data, err := fs.ReadRegularFile(root, filePath)
			if err != nil {
				report.Err = err
				reports = append(reports, report)
				continue
			}
			absPath, absErr := filepath.Abs(filePath)
			var defDir string
			if absErr == nil {
				defDir = filepath.Clean(filepath.Dir(absPath))
			} else {
				defDir = filepath.Clean(filepath.Dir(filePath))
			}
			def, err := parseAgentDefinitionFileWithDir(filePath, expectedName, defDir, data)
			if err != nil {
				report.Err = err
				reports = append(reports, report)
				continue
			}
			report.Name = def.Name
			report.DisplayName = effectiveDisplayName(def)
			for idx := range reports {
				if reports[idx].Active && reports[idx].Name == def.Name {
					reports[idx].Active = false
				}
			}
			report.Active = true
			reports = append(reports, report)
			loaded := &loadedAgentDefinition{source: dir.Source, path: filePath, def: def}
			active = replaceLoadedAgent(active, loaded)
			byName[def.Name] = loaded
		}
	}
	return active, byName, reports
}

func replaceLoadedAgent(active []*loadedAgentDefinition, loaded *loadedAgentDefinition) []*loadedAgentDefinition {
	for i, existing := range active {
		if existing.def.Name == loaded.def.Name {
			out := slices.Clone(active)
			out[i] = loaded
			return out
		}
	}
	return append(active, loaded)
}
