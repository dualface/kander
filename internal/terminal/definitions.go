package terminal

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

const (
	SourceEmbedded = "embedded"
	SourceGlobal   = "global"
)

const DefinitionsDirName = "terminals"

type DefinitionReport struct {
	Source    string
	Path      string
	Name      string
	Launchers []string
	Active    bool
	Err       error
}

type DefinitionDir struct {
	Source string
	Root   string
	Path   string
}

type loadedDefinition struct {
	source   string
	path     string
	def      *Definition
	backends []*DeclarativeBackend
}

var definitionRegistry struct {
	sync.Mutex
	embedded   []*loadedDefinition
	userLoaded bool
	active     []*loadedDefinition
	reports    []DefinitionReport
}

var DefinitionDirs = defaultDefinitionDirs

func init() {
	config.RegisterLauncherNameSource(definitionLauncherNames)
}

func defaultDefinitionDirs() []DefinitionDir {
	global, err := config.GlobalInstallPaths()
	if err != nil {
		return nil
	}
	return []DefinitionDir{{Source: SourceGlobal, Root: global.ShareDir, Path: filepath.Join(global.ShareDir, DefinitionsDirName)}}
}

func RegisterDefinition(source string, data []byte) {
	def, err := DecodeDefinition(source, data)
	if err != nil {
		panic(err)
	}
	loaded, err := newLoadedDefinition(SourceEmbedded, source, def)
	if err != nil {
		panic(err)
	}
	definitionRegistry.Lock()
	defer definitionRegistry.Unlock()
	if conflict := launcherConflict(loaded, definitionRegistry.embedded); conflict != "" {
		panic(fmt.Sprintf("terminal: embedded definition %s: %s", source, conflict))
	}
	definitionRegistry.embedded = append(definitionRegistry.embedded, loaded)
	definitionRegistry.userLoaded = false
	config.RegisterLauncherNames(def.LauncherNames()...)
}

func (d *Definition) LauncherNames() []string {
	return slices.Sorted(maps.Keys(d.Launchers))
}

func newLoadedDefinition(source, path string, def *Definition) (*loadedDefinition, error) {
	loaded := &loadedDefinition{source: source, path: path, def: def}
	for _, launcher := range def.LauncherNames() {
		backend, err := NewDeclarativeBackend(def, launcher, process.Getenv)
		if err != nil {
			return nil, err
		}
		loaded.backends = append(loaded.backends, backend)
	}
	return loaded, nil
}

func launcherConflict(candidate *loadedDefinition, others []*loadedDefinition) string {
	for _, launcher := range candidate.def.LauncherNames() {
		if launcher == Auto {
			return fmt.Sprintf("launcher %s is reserved", launcher)
		}
		if _, ok := lookupGoBackend(launcher); ok {
			return fmt.Sprintf("launcher %s is a built-in Go launcher", launcher)
		}
		for _, other := range others {
			if other.def.Name == candidate.def.Name {
				continue
			}
			if _, ok := other.def.Launchers[launcher]; ok {
				return fmt.Sprintf("launcher %s is already provided by definition %s", launcher, other.def.Name)
			}
		}
	}
	return ""
}

func ReloadDefinitions() {
	definitionRegistry.Lock()
	defer definitionRegistry.Unlock()
	definitionRegistry.userLoaded = false
	definitionRegistry.active = nil
	definitionRegistry.reports = nil
}

func DefinitionReports() []DefinitionReport {
	definitionRegistry.Lock()
	defer definitionRegistry.Unlock()
	ensureDefinitionsLocked()
	return append([]DefinitionReport{}, definitionRegistry.reports...)
}

func DefinitionInventory() []DefinitionReport {
	definitionRegistry.Lock()
	defer definitionRegistry.Unlock()
	ensureDefinitionsLocked()
	var reports []DefinitionReport
	for _, embedded := range definitionRegistry.embedded {
		reports = append(reports, DefinitionReport{
			Source: embedded.source, Path: embedded.path, Name: embedded.def.Name,
			Launchers: embedded.def.LauncherNames(), Active: slices.Contains(definitionRegistry.active, embedded),
		})
	}
	return append(reports, definitionRegistry.reports...)
}

func activeDefinitions() []*loadedDefinition {
	definitionRegistry.Lock()
	defer definitionRegistry.Unlock()
	ensureDefinitionsLocked()
	return definitionRegistry.active
}

func definitionLauncherNames() []string {
	var names []string
	for _, loaded := range activeDefinitions() {
		names = append(names, loaded.def.LauncherNames()...)
	}
	return names
}

func ensureDefinitionsLocked() {
	if definitionRegistry.userLoaded {
		return
	}
	definitionRegistry.active, definitionRegistry.reports = loadDefinitions(definitionRegistry.embedded, DefinitionDirs())
	definitionRegistry.userLoaded = true
}

func loadDefinitions(embedded []*loadedDefinition, dirs []DefinitionDir) ([]*loadedDefinition, []DefinitionReport) {
	active := append([]*loadedDefinition{}, embedded...)
	var reports []DefinitionReport
	for _, dir := range dirs {
		for _, file := range readDefinitionDir(dir, &reports) {
			report := DefinitionReport{Source: dir.Source, Path: file.path}
			def, err := DecodeDefinition(file.path, file.data)
			var loaded *loadedDefinition
			if err == nil {
				report.Name, report.Launchers = def.Name, def.LauncherNames()
				loaded, err = newLoadedDefinition(dir.Source, file.path, def)
			}
			if err == nil {
				if conflict := launcherConflict(loaded, active); conflict != "" {
					err = fmt.Errorf("%s: %s", file.path, conflict)
				}
			}
			if err != nil {
				report.Err = err
				reports = append(reports, report)
				continue
			}
			for index := range reports {
				if reports[index].Active && reports[index].Name == def.Name {
					reports[index].Active = false
				}
			}
			report.Active = true
			reports = append(reports, report)
			active = replaceDefinition(active, loaded)
		}
	}
	return active, reports
}

func replaceDefinition(active []*loadedDefinition, loaded *loadedDefinition) []*loadedDefinition {
	for index, existing := range active {
		if existing.def.Name == loaded.def.Name {
			out := append([]*loadedDefinition{}, active...)
			out[index] = loaded
			return out
		}
	}
	return append(active, loaded)
}

type definitionFile struct {
	path string
	data []byte
}

func readDefinitionDir(dir DefinitionDir, reports *[]DefinitionReport) []definitionFile {
	if _, err := os.Lstat(dir.Path); os.IsNotExist(err) {
		return nil
	}
	entries, err := fs.ListDirectory(dir.Root, dir.Path)
	if err != nil {
		*reports = append(*reports, DefinitionReport{Source: dir.Source, Path: dir.Path, Err: err})
		return nil
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return cmp.Compare(a.Name, b.Name) })
	var files []definitionFile
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name, ".json") {
			continue
		}
		path := filepath.Join(dir.Path, entry.Name)
		if entry.Kind != fs.KindFile {
			*reports = append(*reports, DefinitionReport{Source: dir.Source, Path: path, Err: fmt.Errorf("%s: not a regular file", path)})
			continue
		}
		data, err := fs.ReadRegularFile(dir.Root, path)
		if err != nil {
			*reports = append(*reports, DefinitionReport{Source: dir.Source, Path: path, Err: err})
			continue
		}
		files = append(files, definitionFile{path: path, data: data})
	}
	return files
}

func definitionBackends() []Backend {
	var out []Backend
	for _, loaded := range activeDefinitions() {
		for _, backend := range loaded.backends {
			out = append(out, backend)
		}
	}
	return out
}
