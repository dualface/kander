package install

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

// legacyProjectEntrySuffix ends every reference a retired project install wrote: the project
// rules files pointed at .kander/rules/KANDER-AGENTS.md of the main worktree.
const legacyProjectEntrySuffix = ".kander/rules/KANDER-AGENTS.md"

// maxTreeLinks bounds the symlink hops followed inside a commit tree.
const maxTreeLinks = 8

// projectRulesSource abstracts workspace and Git-tree reads for shared fallback,
// AGENTS.override.md, and claude-import resolution.
type projectRulesSource struct {
	entry   string
	baseDir string
	exists  func(rel string) (bool, error)
	read    func(rel string) (resolvedRel, text string, found bool, err error)
}

func workspaceRulesSource(project ProjectRules) projectRulesSource {
	return projectRulesSource{
		entry:   RulesEntry(project.Paths),
		baseDir: project.Root,
		exists: func(rel string) (bool, error) {
			_, err := os.Lstat(filepath.Join(project.Root, filepath.FromSlash(rel)))
			if err == nil {
				return true, nil
			}
			if os.IsNotExist(err) {
				return false, nil
			}
			return false, err
		},
		read: func(rel string) (string, string, bool, error) {
			target := filepath.Join(project.Root, filepath.FromSlash(rel))
			resolved, text, err := readProjectRulesFile(target, project)
			if err != nil {
				return "", "", false, err
			}
			relPath, err := filepath.Rel(project.Root, resolved)
			if err != nil {
				return "", "", false, err
			}
			return filepath.ToSlash(relPath), text, true, nil
		},
	}
}

func treeRulesSource(paths config.InstallPaths, baseDir string, read TreeReader) projectRulesSource {
	return projectRulesSource{
		entry:   RulesEntry(paths),
		baseDir: baseDir,
		exists: func(rel string) (bool, error) {
			file, err := read(rel)
			if err != nil {
				return false, err
			}
			return file.exists(), nil
		},
		read: func(rel string) (string, string, bool, error) {
			return readTreeFollowing(rel, read)
		},
	}
}

// resolveFallback checks whether agent reads its declared fallback file in s because its own
// project rules file does not exist there.
func (s projectRulesSource) resolveFallback(agent string, cfg *config.Config) (rel, fallback, native string, ok bool, err error) {
	rel = ProjectRulesRelative(agent)
	fallback, native, ok = agentFallback(agent, cfg)
	if rel == "" || !ok {
		return "", "", "", false, nil
	}
	exists, err := s.exists(rel)
	if err != nil || exists {
		return rel, "", "", false, err
	}
	return rel, fallback, native, true, nil
}

// importedRelativePaths returns every relative in-tree path imported by rel via whole-line
// `@<path>` imports.
func (s projectRulesSource) importedRelativePaths(rel string) ([]string, error) {
	resolved, text, found, err := s.read(rel)
	if err != nil || !found {
		return nil, err
	}
	dir := path.Dir(resolved)
	var out []string
	for _, imp := range importLines(text) {
		if inside, ok := treeRelative(dir, imp); ok {
			out = append(out, inside)
		}
	}
	return out, nil
}

// overrideRelative returns the AGENTS.override.md sibling path of an AGENTS.md path.
func overrideRelative(rel string) (string, bool) {
	if path.Base(rel) != "AGENTS.md" {
		return "", false
	}
	return path.Join(path.Dir(rel), "AGENTS.override.md"), true
}

// An agent's project rules fallback is the file the agent reads when its own project rules
// file does not exist: Claude Code reads AGENTS.md when the project has no CLAUDE.md, and it
// reads only CLAUDE.md when that file exists. The fallback file belongs to the agents that read
// it natively (the native readers), so their pipeline writes it and their reference style
// judges it.

// ProjectRulesFallbackRelative returns the project rules fallback of one agent relative to the
// main worktree, with forward slashes, or "" when the agent declares none.
func ProjectRulesFallbackRelative(agent string) string {
	spec, ok := config.RulesSpec(agent)
	if !ok {
		return ""
	}
	return strings.TrimSpace(spec.ProjectFallback)
}

// fallbackNativeAgent returns the first agent whose own project rules file is rel and
// that declares no fallback itself.
func fallbackNativeAgent(rel string, cfg *config.Config) (string, bool) {
	for _, agent := range ProjectReferenceAgents(cfg) {
		if ProjectRulesRelative(agent) == rel && ProjectRulesFallbackRelative(agent) == "" {
			return agent, true
		}
	}
	return "", false
}

// agentFallback returns the fallback file of agent relative to the root and its native reader;
// ok is false when the agent declares no fallback or no agent reads that file natively.
func agentFallback(agent string, cfg *config.Config) (rel, native string, ok bool) {
	rel = ProjectRulesFallbackRelative(agent)
	if rel == "" {
		return "", "", false
	}
	native, ok = fallbackNativeAgent(rel, cfg)
	return rel, native, ok
}

// projectFallback describes an agent that reads its fallback file in the main worktree because
// its own project rules file does not exist there.
type projectFallback struct {
	agent    string
	declared string
	target   string
	native   string
}

// projectRulesFallback reports whether the agent reads its fallback file in the main worktree:
// its own project rules file does not exist (os.Lstat reports it missing; a dangling symlink
// exists), and it declares a fallback that another agent reads natively. Any other Lstat
// error is returned and the agent does not fall back.
func projectRulesFallback(agent string, project ProjectRules, cfg *config.Config) (projectFallback, bool, error) {
	declared := ProjectRulesTarget(agent, project.Root)
	if declared == "" {
		return projectFallback{}, false, nil
	}
	_, rel, native, ok, err := workspaceRulesSource(project).resolveFallback(agent, cfg)
	if err != nil || !ok {
		return projectFallback{}, false, err
	}
	target := filepath.Join(project.Root, filepath.FromSlash(rel))
	return projectFallback{agent: agent, declared: declared, target: target, native: native}, true, nil
}

// ProjectReferenceState is the reference state of one project rules file, shared by the
// built-in agents that read it.
type ProjectReferenceState struct {
	Agents []string
	Target string
	// Present reports a reference to the global rules entry where the agents load it.
	Present bool
	// Detail is the localized reason when Present is false.
	Detail string
	// Legacy reports a load command that still names the retired project install entry.
	Legacy bool
	// Via names the imported project rules file through which the agents load the entry
	// (CLAUDE.md importing AGENTS.md); empty when the file references the entry itself.
	Via string
	// Duplicate reports a file that loads the entry through Via and references it itself too,
	// so the rules load twice.
	Duplicate bool
}

// InspectProjectReferences reports, without writing, the state of every project rules file
// kander init writes, once per file. A CLAUDE.md that imports AGENTS.md is judged with the
// condition kander init uses: while AGENTS.md references the entry where its agents load it,
// CLAUDE.md loads the rules through the import and any reference of its own is a duplicate;
// otherwise CLAUDE.md is judged by its own reference. An agent whose own file does not exist
// and that declares a fallback (Claude without a CLAUDE.md reads AGENTS.md) joins the state of
// its fallback file, judged as its native readers load it, so the file is reported once; only
// when an AGENTS.override.md makes that state fail although the file itself references the
// entry does the fallback agent get a state of its own, because it never reads the override.
func InspectProjectReferences(project ProjectRules, cfg *config.Config) []ProjectReferenceState {
	imports, importing := projectRulesImport(project, cfg)
	var out []ProjectReferenceState
	var fallbacks []projectFallback
	index := map[string]int{}
	for _, agent := range ProjectReferenceAgents(cfg) {
		if fallback, falls, err := projectRulesFallback(agent, project, cfg); err == nil && falls {
			fallbacks = append(fallbacks, fallback)
			continue
		}
		target := ProjectRulesTarget(agent, project.Root)
		key := rulesFileKey(target)
		if i, ok := index[key]; ok {
			out[i].Agents = append(out[i].Agents, agent)
			continue
		}
		index[key] = len(out)
		state := ProjectReferenceState{Agents: []string{agent}, Target: target}
		if importing && agent == imports.importer && imports.importedReferenceActive(project) {
			state.Present, state.Detail, state.Via = true, target, imports.importedFile
			if _, text, err := readProjectRulesFile(target, project); err == nil {
				state.Duplicate = directReferenceActive(text, RulesEntry(project.Paths), filepath.Dir(target))
			}
		} else {
			state.Present, state.Detail = ProjectReferenceStatus(agent, project)
		}
		state.Legacy = fileHasLegacyProjectReference(target, project.Root)
		out = append(out, state)
	}
	for _, fallback := range fallbacks {
		// The fallback agent reads the fallback file itself, never an AGENTS.override.md, so it
		// shares the state of the file only when that state judges the file alone the same way.
		present, detail := rulesFileIntegration(fallback.native, fallback.target, project)
		if i, ok := index[rulesFileKey(fallback.target)]; ok && out[i].Present == present {
			out[i].Agents = append(out[i].Agents, fallback.agent)
			continue
		}
		_, shared := index[rulesFileKey(fallback.target)]
		state := ProjectReferenceState{Agents: []string{fallback.agent}, Target: fallback.target, Present: present, Detail: detail}
		// A state of the same file already reports a retired reference there.
		state.Legacy = !shared && fileHasLegacyProjectReference(fallback.target, project.Root)
		if !shared {
			index[rulesFileKey(fallback.target)] = len(out)
		}
		out = append(out, state)
	}
	return out
}

// fileHasLegacyProjectReference reports whether the rules file, read inside the main worktree,
// carries a load command that names the retired project install entry.
func fileHasLegacyProjectReference(target, root string) bool {
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil || !withinDirectory(root, resolved) {
		return false
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return false
	}
	return HasLegacyProjectReference(string(data))
}

// HasLegacyProjectReference reports whether text carries a Kander load command, outside HTML
// comments and code fences, that names the retired .kander/rules/KANDER-AGENTS.md.
func HasLegacyProjectReference(text string) bool {
	for _, line := range liveLines(text) {
		for _, token := range rulesEntryTokenRE.FindAllString(line, -1) {
			if strings.HasSuffix(filepath.ToSlash(token), legacyProjectEntrySuffix) {
				return true
			}
		}
	}
	return false
}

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
	importedPaths, err := workspaceRulesSource(project).importedRelativePaths(ProjectRulesRelative(found.importer))
	if err != nil {
		return rulesImport{}, false
	}
	for _, inside := range importedPaths {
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

// TreeFile is one path of a commit tree as Git stores it: a regular file with its content, or
// a symlink whose content is the link target. Found is false for a missing path or one that is
// not a file. NotFile is set when the path holds an entry that is neither a file nor a symlink
// (a directory or a submodule): such a path exists, as os.Lstat sees it in the worktree, but
// carries no reference. A path exists when Found or NotFile is set.
type TreeFile struct {
	Data    []byte
	Symlink bool
	Found   bool
	NotFile bool
}

// exists reports whether the path holds an entry of any kind.
func (f TreeFile) exists() bool { return f.Found || f.NotFile }

// TreeReader reads one slash-separated path, relative to the root, from a commit tree.
type TreeReader func(rel string) (TreeFile, error)

// ProjectRulesApplicable reports whether kander init writes the agent's project rules file,
// returning that file relative to the main worktree root. Only embedded agents that declare
// a project rules file are applicable.
func ProjectRulesApplicable(agent string) (string, bool) {
	rel := ProjectRulesRelative(agent)
	if rel == "" {
		return "", false
	}
	return rel, true
}

// TreeReferenceGap is the result of MissingProjectReferenceInTree. File is the file, relative
// to the root, that lacks the reference to the global rules entry; "" means the agent loads
// the entry. Fallback is the fallback file checked because the agent's own project rules file
// does not exist in the tree; "" means no fallback applied. Absent is set, only together with
// Fallback, when neither the agent's own file nor its fallback exists.
type TreeReferenceGap struct {
	File     string
	Fallback string
	Absent   bool
}

// MissingProjectReferenceInTree checks, in a commit tree, the project rules files through which
// the agent loads the Kander rules, with the same rules as ProjectReferenceStatus, and reports
// the first one, relative to the root, that does not reference the global rules entry. A
// symlink resolves inside the tree, and for a file in the claude-import style a whole-line `@`
// import of another file of the tree (CLAUDE.md importing AGENTS.md) counts when that file
// carries the reference. An AGENTS.override.md next to an AGENTS.md shadows it for the agents
// that read it, so when the tree holds one, it must reference the entry too. When the agent's
// own file does not exist in the tree and the agent declares a fallback (Claude reads AGENTS.md
// without a CLAUDE.md), the fallback is judged in the style of its native reader instead; an
// AGENTS.override.md is not consulted then, as for a CLAUDE.md that imports AGENTS.md.
// Existence is the first read of a path and covers an entry of any kind, as in the worktree: a
// symlink that exists but resolves nowhere, a directory, and a submodule count as a file without
// the reference, so the agent does not fall back. baseDir is the main worktree the tree belongs to.
func MissingProjectReferenceInTree(agent string, paths config.InstallPaths, baseDir string, read TreeReader) (TreeReferenceGap, error) {
	rel := ProjectRulesRelative(agent)
	if rel == "" {
		return TreeReferenceGap{}, nil
	}
	src := treeRulesSource(paths, baseDir, read)
	if _, fallback, native, falls, err := src.resolveFallback(agent, nil); err != nil {
		return TreeReferenceGap{File: rel}, err
	} else if falls {
		return fallbackTreeReference(rel, fallback, native, src)
	}
	present, err := treeFileReferences(agent, rel, src)
	if err != nil || !present {
		return TreeReferenceGap{File: rel}, err
	}
	override, hasOverride := overrideRelative(rel)
	if !hasOverride {
		return TreeReferenceGap{}, nil
	}
	file, err := read(override)
	if err != nil {
		return TreeReferenceGap{File: override}, err
	}
	if !file.Found {
		return TreeReferenceGap{}, nil
	}
	_, text, found, err := src.read(override)
	if err != nil || !found || !referenceStyleFor(agent).Present(text, src.entry, src.baseDir) {
		return TreeReferenceGap{File: override}, err
	}
	return TreeReferenceGap{}, nil
}

// fallbackTreeReference judges the fallback file of an agent whose own project rules file rel
// does not exist in the tree, in the reference style of the fallback's native reader. Absent is
// set only when the fallback path holds no entry at all; a directory or submodule there is a
// fallback without the reference.
func fallbackTreeReference(rel, fallback, native string, src projectRulesSource) (TreeReferenceGap, error) {
	exists, err := src.exists(fallback)
	if err != nil {
		return TreeReferenceGap{File: fallback, Fallback: fallback}, err
	}
	if !exists {
		return TreeReferenceGap{File: rel, Fallback: fallback, Absent: true}, nil
	}
	_, text, found, err := src.read(fallback)
	if err != nil || !found || !referenceStyleFor(native).Present(text, src.entry, src.baseDir) {
		return TreeReferenceGap{File: fallback, Fallback: fallback}, err
	}
	return TreeReferenceGap{}, nil
}

// treeFileReferences reports whether rel, read from the tree, references the global rules
// entry, following an import of the claude-import style.
func treeFileReferences(agent, rel string, src projectRulesSource) (bool, error) {
	resolved, text, found, err := src.read(rel)
	if err != nil || !found {
		return false, err
	}
	style := referenceStyleFor(agent)
	if style.Present(text, src.entry, src.baseDir) {
		return true, nil
	}
	if style.Name() != (claudeImport{}).Name() {
		return false, nil
	}
	for _, target := range importLines(text) {
		imported, ok := treeRelative(path.Dir(resolved), target)
		if !ok {
			continue
		}
		_, importedText, found, err := src.read(imported)
		if err != nil {
			return false, err
		}
		if found && directReferenceActive(importedText, src.entry, src.baseDir) {
			return true, nil
		}
	}
	return false, nil
}

// readTreeFollowing reads rel, following symlinks that stay inside the tree, and returns the
// path of the regular file it reached with its text.
func readTreeFollowing(rel string, read TreeReader) (string, string, bool, error) {
	current := rel
	for range maxTreeLinks {
		file, err := read(current)
		if err != nil || !file.Found {
			return current, "", false, err
		}
		if !file.Symlink {
			return current, string(file.Data), true, nil
		}
		next, ok := treeRelative(path.Dir(current), string(file.Data))
		if !ok {
			return current, "", false, nil
		}
		current = next
	}
	return current, "", false, nil
}

// treeRelative resolves target against dir inside the tree. An absolute target, a ~ path, or
// one that climbs above the root leaves the tree.
func treeRelative(dir, target string) (string, bool) {
	target = strings.ReplaceAll(target, "\\", "/")
	if target == "" || strings.HasPrefix(target, "/") || strings.HasPrefix(target, "~") || strings.Contains(target, ":") {
		return "", false
	}
	joined := path.Clean(path.Join(dir, target))
	if joined == ".." || strings.HasPrefix(joined, "../") || joined == "." {
		return "", false
	}
	return joined, true
}
