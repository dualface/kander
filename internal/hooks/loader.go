package hooks

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/dualface/kander/v2/internal/fs"
)

// LoadReport records the validation and activation outcome of one hook file
// (or a directory-level listing error).
type LoadReport struct {
	Name        string
	DisplayName string
	Path        string
	Mode        string
	Enabled     bool
	Active      bool
	Def         *Definition
	Err         error
}

type hookFileFingerprint struct {
	name    string
	kind    fs.Kind
	size    int64
	modTime int64
}

type hookDirFingerprint struct {
	root    string
	dir     string
	exists  bool
	listErr string
	files   []hookFileFingerprint
}

// Registry loads and caches declarative hook definitions from one directory
// with fault isolation and fingerprint-based hot reload.
type Registry struct {
	mu           sync.Mutex
	root         string
	dir          string
	opts         LoadOptions
	loaded       bool
	version      uint64
	fingerprint  hookDirFingerprint
	active       []Definition
	activeBy     map[string]Definition
	activeHashes map[string][32]byte
	hookVersions map[string]uint64
	reports      []LoadReport
}

// NewRegistry creates a hook definition registry for dir. When root is empty,
// dir is used as the internal/fs trust root.
func NewRegistry(root, dir string, opts LoadOptions) *Registry {
	cleanedDir := filepath.Clean(dir)
	cleanedRoot := cleanedDir
	if strings.TrimSpace(root) != "" {
		cleanedRoot = filepath.Clean(root)
	}
	return &Registry{
		root:         cleanedRoot,
		dir:          cleanedDir,
		opts:         opts,
		activeBy:     make(map[string]Definition),
		activeHashes: make(map[string][32]byte),
		hookVersions: make(map[string]uint64),
	}
}

// Dir returns the hooks directory monitored by this registry.
func (r *Registry) Dir() string {
	return r.dir
}

// Load unconditionally rescans and re-validates all *.json files in the hooks
// directory, returning a snapshot of load outcomes.
func (r *Registry) Load() []LoadReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	fp, listed := scanHookDirFingerprint(r.root, r.dir)
	r.applyScanLocked(fp, listed)
	return cloneReports(r.reports)
}

// ReloadIfChanged checks the directory fingerprint and reloads definitions
// only when the directory state or any *.json file changed (or when the
// previous scan encountered a directory-level listing error).
func (r *Registry) ReloadIfChanged() (bool, []LoadReport) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fp, listed := scanHookDirFingerprint(r.root, r.dir)
	if r.loaded && hookFingerprintMatches(r.fingerprint, fp) {
		return false, cloneReports(r.reports)
	}
	r.applyScanLocked(fp, listed)
	return true, cloneReports(r.reports)
}

// Reports returns the current load outcomes, performing an initial load if
// needed.
func (r *Registry) Reports() []LoadReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loaded {
		fp, listed := scanHookDirFingerprint(r.root, r.dir)
		r.applyScanLocked(fp, listed)
	}
	return cloneReports(r.reports)
}

// Active returns detached copies of all active valid hook definitions in
// sorted name order, performing an initial load if needed.
func (r *Registry) Active() []Definition {
	defs, _ := r.ActiveSnapshot()
	return defs
}

// ActiveSnapshot returns detached copies of all active valid hook definitions
// along with the monotonic registry version that produced them.
func (r *Registry) ActiveSnapshot() ([]Definition, uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loaded {
		fp, listed := scanHookDirFingerprint(r.root, r.dir)
		r.applyScanLocked(fp, listed)
	}
	out := make([]Definition, len(r.active))
	for i, def := range r.active {
		out[i] = def.Clone()
	}
	return out, r.version
}

// Version returns the monotonic version counter incremented on every registry
// load or reload.
func (r *Registry) Version() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.version
}

func (r *Registry) ActiveEnabledVersions() map[string]uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loaded {
		fp, listed := scanHookDirFingerprint(r.root, r.dir)
		r.applyScanLocked(fp, listed)
	}
	out := make(map[string]uint64, len(r.active))
	for _, def := range r.active {
		if !def.IsEnabled() {
			continue
		}
		out[def.Name] = r.hookVersions[def.Name]
	}
	return out
}

// Lookup returns a detached copy of the active hook definition for name.
func (r *Registry) Lookup(name string) (Definition, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loaded {
		fp, listed := scanHookDirFingerprint(r.root, r.dir)
		r.applyScanLocked(fp, listed)
	}
	def, ok := r.activeBy[name]
	if !ok {
		return Definition{}, false
	}
	return def.Clone(), true
}

type listedHookDir struct {
	entries []fs.DirEntry
	err     error
	missing bool
}

func scanHookDirFingerprint(root, dir string) (hookDirFingerprint, listedHookDir) {
	fp := hookDirFingerprint{
		root: root,
		dir:  dir,
	}
	var listed listedHookDir
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		listed.missing = true
		return fp, listed
	}
	fp.exists = true
	// Use ListDirectoryWithLinks so a single symlink inside hooks/ fails only
	// that entry instead of breaking all valid hooks in the directory.
	entries, err := fs.ListDirectoryWithLinks(root, dir)
	if err != nil {
		fp.listErr = err.Error()
		listed.err = err
		return fp, listed
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int {
		return cmp.Compare(a.Name, b.Name)
	})
	listed.entries = entries
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name, ".json") {
			continue
		}
		entryPath := filepath.Join(dir, entry.Name)
		var size, modTime int64
		if info, statErr := os.Lstat(entryPath); statErr == nil {
			size = info.Size()
			modTime = info.ModTime().UnixNano()
		}
		fp.files = append(fp.files, hookFileFingerprint{
			name:    entry.Name,
			kind:    entry.Kind,
			size:    size,
			modTime: modTime,
		})
	}
	return fp, listed
}

func hookFingerprintMatches(a, b hookDirFingerprint) bool {
	// Never reuse a directory listing error so recovery is immediate.
	if a.listErr != "" || b.listErr != "" {
		return false
	}
	if a.root != b.root || a.dir != b.dir || a.exists != b.exists {
		return false
	}
	return slices.Equal(a.files, b.files)
}

func (r *Registry) applyScanLocked(fp hookDirFingerprint, listed listedHookDir) {
	active, byName, hashes, reports := loadHookDefinitions(r.root, r.dir, listed, r.opts)
	r.version++
	nextHookVersions := make(map[string]uint64, len(byName))
	for name, digest := range hashes {
		if prevDigest, existed := r.activeHashes[name]; existed && prevDigest == digest {
			nextHookVersions[name] = r.hookVersions[name]
		} else {
			nextHookVersions[name] = r.version
		}
	}
	r.active = active
	r.activeBy = byName
	r.activeHashes = hashes
	r.hookVersions = nextHookVersions
	r.reports = reports
	r.fingerprint = fp
	r.loaded = true
}

func loadHookDefinitions(root, dir string, listed listedHookDir, opts LoadOptions) ([]Definition, map[string]Definition, map[string][32]byte, []LoadReport) {
	byName := make(map[string]Definition)
	hashes := make(map[string][32]byte)
	if listed.missing {
		return nil, byName, hashes, nil
	}
	if listed.err != nil {
		return nil, byName, hashes, []LoadReport{{
			Path: dir,
			Err:  listed.err,
		}}
	}

	absDir, absErr := filepath.Abs(dir)
	defDir := filepath.Clean(dir)
	if absErr == nil {
		defDir = filepath.Clean(absDir)
	}

	var active []Definition
	var reports []LoadReport
	for _, entry := range listed.entries {
		if !strings.HasSuffix(entry.Name, ".json") {
			continue
		}
		filePath := filepath.Join(dir, entry.Name)
		expectedName := strings.TrimSuffix(entry.Name, ".json")
		report := LoadReport{
			Name: expectedName,
			Path: filePath,
		}
		switch entry.Kind {
		case fs.KindLink:
			report.Err = fmt.Errorf("%s: symlink or reparse point is not allowed", filePath)
			reports = append(reports, report)
			continue
		case fs.KindFile:
		default:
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
		def, err := ParseDefinition(filePath, expectedName, defDir, data, opts)
		if err != nil {
			report.Err = err
			reports = append(reports, report)
			continue
		}
		cloned := def.Clone()
		report.Name = def.Name
		report.DisplayName = def.EffectiveDisplayName()
		report.Mode = def.Mode
		report.Enabled = def.IsEnabled()
		report.Active = true
		report.Def = &cloned
		reports = append(reports, report)
		active = append(active, def)
		byName[def.Name] = def
		hashes[def.Name] = sha256.Sum256(data)
	}
	return active, byName, hashes, reports
}

func cloneReports(src []LoadReport) []LoadReport {
	out := make([]LoadReport, len(src))
	for i, rep := range src {
		out[i] = rep
		if rep.Def != nil {
			cloned := rep.Def.Clone()
			out[i].Def = &cloned
		}
	}
	return out
}
