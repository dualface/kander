package install

import (
	"path"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

// maxTreeLinks bounds the symlink hops followed inside a commit tree.
const maxTreeLinks = 8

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
	if fallback, native, ok := agentFallback(agent, nil); ok {
		own, err := read(rel)
		if err != nil {
			return TreeReferenceGap{File: rel}, err
		}
		if !own.exists() {
			return fallbackTreeReference(rel, fallback, native, paths, baseDir, read)
		}
	}
	present, err := treeFileReferences(agent, rel, paths, baseDir, read)
	if err != nil || !present {
		return TreeReferenceGap{File: rel}, err
	}
	if path.Base(rel) != "AGENTS.md" {
		return TreeReferenceGap{}, nil
	}
	override := path.Join(path.Dir(rel), "AGENTS.override.md")
	file, err := read(override)
	if err != nil {
		return TreeReferenceGap{File: override}, err
	}
	if !file.Found {
		return TreeReferenceGap{}, nil
	}
	_, text, found, err := readTreeFollowing(override, read)
	if err != nil || !found || !referenceStyleFor(agent).Present(text, RulesEntry(paths), baseDir) {
		return TreeReferenceGap{File: override}, err
	}
	return TreeReferenceGap{}, nil
}

// fallbackTreeReference judges the fallback file of an agent whose own project rules file rel
// does not exist in the tree, in the reference style of the fallback's native reader. Absent is
// set only when the fallback path holds no entry at all; a directory or submodule there is a
// fallback without the reference.
func fallbackTreeReference(rel, fallback, native string, paths config.InstallPaths, baseDir string, read TreeReader) (TreeReferenceGap, error) {
	file, err := read(fallback)
	if err != nil {
		return TreeReferenceGap{File: fallback, Fallback: fallback}, err
	}
	if !file.exists() {
		return TreeReferenceGap{File: rel, Fallback: fallback, Absent: true}, nil
	}
	_, text, found, err := readTreeFollowing(fallback, read)
	if err != nil || !found || !referenceStyleFor(native).Present(text, RulesEntry(paths), baseDir) {
		return TreeReferenceGap{File: fallback, Fallback: fallback}, err
	}
	return TreeReferenceGap{}, nil
}

// treeFileReferences reports whether rel, read from the tree, references the global rules
// entry, following an import of the claude-import style.
func treeFileReferences(agent, rel string, paths config.InstallPaths, baseDir string, read TreeReader) (bool, error) {
	resolved, text, found, err := readTreeFollowing(rel, read)
	if err != nil || !found {
		return false, err
	}
	entry := RulesEntry(paths)
	style := referenceStyleFor(agent)
	if style.Present(text, entry, baseDir) {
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
		_, importedText, found, err := readTreeFollowing(imported, read)
		if err != nil {
			return false, err
		}
		if found && (markdownReference{}.Present(importedText, entry, baseDir) || claudeImport{}.Present(importedText, entry, baseDir)) {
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
