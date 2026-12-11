package install

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

// rulesImport is a project whose claude-import rules file (CLAUDE.md) loads, through a
// whole-line `@` import, the project rules file the other built-in agents read (AGENTS.md).
// Such a project carries the Kander reference in the imported file only: a reference in the
// importing file would load the rules twice.
type rulesImport struct {
	// importer is the agent that reads the importing file, and importerFile that file.
	importer     string
	importerFile string
	// imported is an agent that reads the imported file, and importedFile that file.
	imported     string
	importedFile string
}

// importLines returns the path of every whole-line `@<path>` import in text, outside HTML
// comments and code fences. Claude Code expands such a line whatever prose surrounds it, so
// no negation check applies.
func importLines(text string) []string {
	var out []string
	for _, line := range liveLines(text) {
		if match := claudeImportRE.FindStringSubmatch(strings.TrimSpace(line)); match != nil {
			out = append(out, match[1])
		}
	}
	return out
}

// projectRulesImport reports whether the claude-import rules file of the project imports the
// project rules file of the other built-in agents. The importing file is read inside the main
// worktree, following a symlink that stays there; an import counts when its path is relative,
// stays inside the main worktree, and names the imported file, through symlinks when that file
// exists. A claude-import file that is the same file as the other one (a CLAUDE.md symlink to
// AGENTS.md) imports nothing: the shared file is written once, as before.
func projectRulesImport(project ProjectRules, cfg *config.Config) (rulesImport, bool) {
	var found rulesImport
	for _, agent := range ProjectReferenceAgents(cfg) {
		target := ProjectRulesTarget(agent, project.Root)
		if target == "" {
			continue
		}
		if referenceStyleFor(agent).Name() == (claudeImport{}).Name() {
			if found.importer == "" {
				found.importer, found.importerFile = agent, target
			}
		} else if found.imported == "" {
			found.imported, found.importedFile = agent, target
		}
	}
	if found.importer == "" || found.imported == "" || rulesFileKey(found.importerFile) == rulesFileKey(found.importedFile) {
		return rulesImport{}, false
	}
	resolved, text, err := readProjectRulesFile(found.importerFile, project)
	if err != nil {
		return rulesImport{}, false
	}
	rel, err := filepath.Rel(project.Root, filepath.Dir(resolved))
	if err != nil {
		return rulesImport{}, false
	}
	dir := filepath.ToSlash(rel)
	for _, imported := range importLines(text) {
		inside, ok := treeRelative(dir, imported)
		if !ok {
			continue
		}
		if sameProjectFile(filepath.Join(project.Root, filepath.FromSlash(inside)), found.importedFile) {
			return found, true
		}
	}
	return rulesImport{}, false
}

// sameProjectFile reports whether candidate names target: through symlinks when target exists,
// by its cleaned path when target is still to be created.
func sameProjectFile(candidate, target string) bool {
	if _, err := os.Lstat(target); err != nil {
		return os.IsNotExist(err) && filepath.Clean(candidate) == filepath.Clean(target)
	}
	return sameResolved(candidate, target)
}

// readProjectRulesFile reads an existing project rules file, following a symlink only when its
// target stays inside the main worktree, and returns the path of the file it read.
func readProjectRulesFile(target string, project ProjectRules) (string, string, error) {
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", "", err
	}
	if !withinDirectory(project.Root, resolved) {
		return "", "", errors.New(config.Text("install.rules_target_symlink_escapes_project", target))
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return "", "", err
	}
	return resolved, string(data), nil
}

// importedReferenceActive reports whether the imported file references the Kander entry where
// its agents load it. It is the one condition under which init removes the importing file's
// own reference and doctor reports that file as loading the rules through the import. An
// AGENTS.override.md is not consulted: the importing agent reads the imported file itself.
func (ri rulesImport) importedReferenceActive(project ProjectRules) bool {
	active, _ := rulesFileIntegration(ri.imported, ri.importedFile, project)
	return active
}

// directReferenceActive reports whether text references the Kander entry itself where an agent
// loads it: an `@` import of the entry, a mention of its path, or its embedded content, each
// outside HTML comments, code fences, and negated sentences. In a file that loads the rules
// through an import, such a reference loads them a second time.
func directReferenceActive(text, entry, baseDir string) bool {
	return claudeImport{}.Present(text, entry, baseDir) || markdownReference{}.Present(text, entry, baseDir)
}
