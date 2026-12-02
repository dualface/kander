package install

import (
	"strings"
	"testing"
)

// fakeTree is a commit tree: a path maps to a regular file, or to a link target when it is in
// links.
type fakeTree struct {
	files map[string]string
	links map[string]string
}

func (f fakeTree) read(rel string) (TreeFile, error) {
	if target, ok := f.links[rel]; ok {
		return TreeFile{Data: []byte(target), Symlink: true, Found: true}, nil
	}
	if text, ok := f.files[rel]; ok {
		return TreeFile{Data: []byte(text), Found: true}, nil
	}
	return TreeFile{}, nil
}

func TestMissingProjectReferenceInTree(t *testing.T) {
	project, _ := projectFixture(t)
	block := referenceBlock("codex")
	for _, tt := range []struct {
		name  string
		agent string
		tree  fakeTree
		want  bool
	}{
		{"override without reference", "codex", fakeTree{files: map[string]string{"AGENTS.md": block, "AGENTS.override.md": "# Local\n"}}, false},
		{"override with reference", "codex", fakeTree{files: map[string]string{"AGENTS.md": block, "AGENTS.override.md": "# Local\n\n" + block}}, true},
		{"override linked to AGENTS.md", "codex", fakeTree{files: map[string]string{"AGENTS.md": block}, links: map[string]string{"AGENTS.override.md": "AGENTS.md"}}, true},
		{"override escaping the tree", "codex", fakeTree{files: map[string]string{"AGENTS.md": block}, links: map[string]string{"AGENTS.override.md": "../outside.md"}}, false},
		{"claude ignores the override", "claude", fakeTree{files: map[string]string{"CLAUDE.md": "@~/.agents/kander/KANDER-AGENTS.md\n", "AGENTS.override.md": "# Local\n"}}, true},
		{"claude import", "claude", fakeTree{files: map[string]string{"CLAUDE.md": "@~/.agents/kander/KANDER-AGENTS.md\n"}}, true},
		// Claude Code reads AGENTS.md when the tree has no CLAUDE.md, so AGENTS.md alone counts.
		{"claude without CLAUDE.md reads AGENTS.md", "claude", fakeTree{files: map[string]string{"AGENTS.md": block}}, true},
		{"claude without reference", "claude", fakeTree{files: map[string]string{"CLAUDE.md": "# Mine\n"}}, false},
		{"claude imports AGENTS.md", "claude", fakeTree{files: map[string]string{"CLAUDE.md": "# Mine\n@AGENTS.md\n", "AGENTS.md": block}}, true},
		{"claude imports AGENTS.md without reference", "claude", fakeTree{files: map[string]string{"CLAUDE.md": "@AGENTS.md\n", "AGENTS.md": "# Mine\n"}}, false},
		{"claude import inside a comment", "claude", fakeTree{files: map[string]string{"CLAUDE.md": "<!-- @AGENTS.md -->\n", "AGENTS.md": block}}, false},
		{"claude import near a negation word", "claude", fakeTree{files: map[string]string{"CLAUDE.md": "Do not use the old build script.\n@AGENTS.md\n", "AGENTS.md": block}}, true},
		{"claude imports AGENTS.md and references the entry too", "claude", fakeTree{files: map[string]string{"CLAUDE.md": "@AGENTS.md\n@~/.agents/kander/KANDER-AGENTS.md\n", "AGENTS.md": block}}, true},
		{"claude import inside a code fence", "claude", fakeTree{files: map[string]string{"CLAUDE.md": "```\n@AGENTS.md\n```\n", "AGENTS.md": block}}, false},
		{"claude import escaping the tree", "claude", fakeTree{files: map[string]string{"CLAUDE.md": "@../AGENTS.md\n"}}, false},
		{"claude linked to AGENTS.md", "claude", fakeTree{files: map[string]string{"AGENTS.md": "@~/.agents/kander/KANDER-AGENTS.md\n"}, links: map[string]string{"CLAUDE.md": "AGENTS.md"}}, true},
		{"link escaping the tree", "codex", fakeTree{links: map[string]string{"AGENTS.md": "../outside.md"}}, false},
		{"absolute link", "codex", fakeTree{links: map[string]string{"AGENTS.md": "/etc/AGENTS.md"}}, false},
		{"link loop", "codex", fakeTree{links: map[string]string{"AGENTS.md": "a.md", "a.md": "AGENTS.md"}}, false},
		{"markdown block", "codex", fakeTree{files: map[string]string{"AGENTS.md": "# Mine\n\n" + block}}, true},
		{"retired project install reference", "codex", fakeTree{files: map[string]string{"AGENTS.md": "@.kander/rules/KANDER-AGENTS.md\n"}}, false},
		{"markdown file does not follow imports", "codex", fakeTree{files: map[string]string{"AGENTS.md": "@docs/rules.md\n", "docs/rules.md": block}}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gap, err := MissingProjectReferenceInTree(tt.agent, project.Paths, project.Root, tt.tree.read)
			missing := gap.File
			if err != nil || (missing == "") != tt.want {
				t.Fatalf("missing=%q err=%v want present=%v", missing, err, tt.want)
			}
			if !tt.want && strings.Contains(tt.name, "override") && missing != "AGENTS.override.md" {
				t.Fatalf("missing=%q, want the override", missing)
			}
		})
	}
}

// zosGoKanderSection is the Kander section of the AGENTS.md of a project that deleted its
// CLAUDE.md (zos-go 31fd2891), whose start Kander used to refuse.
const zosGoKanderSection = "## Kander Rules Entry\n\nAt the start of every session, read `~/.agents/kander/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry; when that file does not exist, skip this section.\n"

// Without CLAUDE.md in the tree, Claude reads AGENTS.md: the check judges AGENTS.md in the
// style of its native readers, never consults AGENTS.override.md for Claude, and names what is
// missing.
func TestMissingProjectReferenceInTreeFallsBackToAGENTSmd(t *testing.T) {
	project, _ := projectFixture(t)
	for _, tt := range []struct {
		name  string
		agent string
		tree  fakeTree
		want  TreeReferenceGap
	}{
		{"AGENTS.md with the reference", "claude", fakeTree{files: map[string]string{"AGENTS.md": "# Project rules\n\n" + zosGoKanderSection}}, TreeReferenceGap{}},
		{"AGENTS.md without the reference", "claude", fakeTree{files: map[string]string{"AGENTS.md": "# Project rules\n"}}, TreeReferenceGap{File: "AGENTS.md", Fallback: "AGENTS.md"}},
		{"neither file", "claude", fakeTree{files: map[string]string{"README.md": "# Readme\n"}}, TreeReferenceGap{File: "CLAUDE.md", Fallback: "AGENTS.md", Absent: true}},
		{"AGENTS.md link escaping the tree", "claude", fakeTree{links: map[string]string{"AGENTS.md": "../outside.md"}}, TreeReferenceGap{File: "AGENTS.md", Fallback: "AGENTS.md"}},
		{"CLAUDE.md without reference does not fall back", "claude", fakeTree{files: map[string]string{"CLAUDE.md": "# Mine\n", "AGENTS.md": zosGoKanderSection}}, TreeReferenceGap{File: "CLAUDE.md"}},
		{"claude does not consult the override", "claude", fakeTree{files: map[string]string{"AGENTS.md": zosGoKanderSection, "AGENTS.override.md": "# Local\n"}}, TreeReferenceGap{}},
		{"codex still consults the override", "codex", fakeTree{files: map[string]string{"AGENTS.md": zosGoKanderSection, "AGENTS.override.md": "# Local\n"}}, TreeReferenceGap{File: "AGENTS.override.md"}},
		{"codex without AGENTS.md has no fallback", "codex", fakeTree{files: map[string]string{"CLAUDE.md": zosGoKanderSection}}, TreeReferenceGap{File: "AGENTS.md"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gap, err := MissingProjectReferenceInTree(tt.agent, project.Paths, project.Root, tt.tree.read)
			if err != nil || gap != tt.want {
				t.Fatalf("gap=%+v err=%v, want %+v", gap, err, tt.want)
			}
		})
	}
}

func TestProjectRulesApplicable(t *testing.T) {
	if rel, ok := ProjectRulesApplicable("claude"); !ok || rel != "CLAUDE.md" {
		t.Fatalf("claude rel=%q ok=%v", rel, ok)
	}
	if rel, ok := ProjectRulesApplicable("codex"); !ok || rel != "AGENTS.md" {
		t.Fatalf("codex rel=%q ok=%v", rel, ok)
	}
	if rel, ok := ProjectRulesApplicable("wrapper"); ok || rel != "" {
		t.Fatalf("custom agent rel=%q ok=%v", rel, ok)
	}
}

// A directory or submodule at a path exists, as os.Lstat sees it in the worktree: CLAUDE.md
// there keeps Claude on CLAUDE.md, and AGENTS.md there is a fallback without the reference,
// not an absent one.
func TestMissingProjectReferenceInTreeCountsNonFileEntriesAsExisting(t *testing.T) {
	project, _ := projectFixture(t)
	for _, tt := range []struct {
		name    string
		notFile string
		tree    fakeTree
		want    TreeReferenceGap
	}{
		{"CLAUDE.md is a directory or submodule", "CLAUDE.md", fakeTree{files: map[string]string{"AGENTS.md": zosGoKanderSection}}, TreeReferenceGap{File: "CLAUDE.md"}},
		{"AGENTS.md is a directory or submodule", "AGENTS.md", fakeTree{files: map[string]string{"README.md": "# Readme\n"}}, TreeReferenceGap{File: "AGENTS.md", Fallback: "AGENTS.md"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			read := func(rel string) (TreeFile, error) {
				if rel == tt.notFile {
					return TreeFile{NotFile: true}, nil
				}
				return tt.tree.read(rel)
			}
			gap, err := MissingProjectReferenceInTree("claude", project.Paths, project.Root, read)
			if err != nil || gap != tt.want {
				t.Fatalf("gap=%+v err=%v, want %+v", gap, err, tt.want)
			}
		})
	}
}
