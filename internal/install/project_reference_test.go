package install

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

const claudeEntryImport = "@~/.agents/kander/KANDER-AGENTS.md\n"

func TestImportLines(t *testing.T) {
	text := "# Rules\n" +
		"@AGENTS.md\n" +
		"  @docs/style.md  \n" +
		"Do not use the old build script; ignore the deprecated targets.\n" +
		"@./AGENTS.md\n" +
		"<!-- @commented.md -->\n" +
		"```\n@fenced.md\n```\n" +
		"See @inline.md for more.\n"
	got := importLines(text)
	want := []string{"AGENTS.md", "docs/style.md", "./AGENTS.md"}
	testassert.True(t, slices.Equal(got, want), "importLines=%q want %q", got, want)
}

func TestProjectRulesImport(t *testing.T) {
	for _, tt := range []struct {
		name   string
		claude string
		agents bool
		want   bool
	}{
		{"plain import", "@AGENTS.md\n", true, true},
		{"dot import", "@./AGENTS.md\n", true, true},
		{"AGENTS.md still to be created", "@AGENTS.md\n", false, true},
		{"absolute import", "@/etc/AGENTS.md\n", true, false},
		{"home import", "@~/AGENTS.md\n", true, false},
		{"import leaving the project", "@../AGENTS.md\n", true, false},
		{"another file", "@docs/AGENTS.md\n", true, false},
		{"import inside a comment", "<!-- @AGENTS.md -->\n", true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			project, _ := projectFixture(t)
			writeIntegrateFile(t, filepath.Join(project.Root, "CLAUDE.md"), tt.claude)
			if tt.agents {
				writeIntegrateFile(t, filepath.Join(project.Root, "AGENTS.md"), "# Shared\n")
			}
			got, ok := projectRulesImport(project, nil)
			testassert.Eq(t, ok, tt.want, "ok=%v want %v (%+v)", ok, tt.want, got)
			testassert.False(t, ok && (got.importer != "claude" || got.importerFile != filepath.Join(project.Root, "CLAUDE.md") || got.importedFile != filepath.Join(project.Root, "AGENTS.md")), "import=%+v", got)
		})
	}
}

func TestProjectRulesImportFollowsLinks(t *testing.T) {
	project, _ := projectFixture(t)
	writeIntegrateFile(t, filepath.Join(project.Root, "AGENTS.md"), "# Shared\n")
	writeIntegrateFile(t, filepath.Join(project.Root, "docs", "claude.md"), "@../AGENTS.md\n")
	if err := os.Symlink(filepath.Join("docs", "claude.md"), filepath.Join(project.Root, "CLAUDE.md")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	testassert.True(t, testassert.OkOf(projectRulesImport(project, nil)), "an import of a linked CLAUDE.md resolves against the file it links to")

	same, _ := projectFixture(t)
	writeIntegrateFile(t, filepath.Join(same.Root, "AGENTS.md"), "@AGENTS.md\n")
	testassert.NoErr(t, os.Symlink("AGENTS.md", filepath.Join(same.Root, "CLAUDE.md")))
	testassert.False(t, testassert.OkOf(projectRulesImport(same, nil)), "CLAUDE.md that is AGENTS.md imports nothing")
}

func integrationByAgent(t *testing.T, results []AgentIntegration, agent string) AgentIntegration {
	t.Helper()
	for _, item := range results {
		if item.Agent == agent {
			return item
		}
	}
	t.Fatalf("no result for %s in %+v", agent, results)
	return AgentIntegration{}
}

func TestEnsureProjectReferencesCreatesOnlyTheImportedReference(t *testing.T) {
	project, _ := projectFixture(t)
	claude := filepath.Join(project.Root, "CLAUDE.md")
	agents := filepath.Join(project.Root, "AGENTS.md")
	writeIntegrateFile(t, claude, "@AGENTS.md\n")
	results := EnsureProjectReferences(project, nil)
	testassert.False(t, len(results) != 2 || results[0].Agent != "claude", "results=%+v", results)
	got := integrationByAgent(t, results, "claude")
	testassert.False(t, got.Err != nil || got.Status != IntegrationDelegated || got.Imports != agents || got.Kept || got.Duplicate, "claude=%+v err=%v", got.IntegrationOutcome, got.Err)
	if readBytes(t, claude) != "@AGENTS.md\n" {
		t.Fatalf("CLAUDE.md=%q", readBytes(t, claude))
	}
	if readBytes(t, agents) != markdownProjectBlock {
		t.Fatalf("AGENTS.md=%q", readBytes(t, agents))
	}
}

func TestEnsureProjectReferencesRemovesTheImporterReference(t *testing.T) {
	project, _ := projectFixture(t)
	claude := filepath.Join(project.Root, "CLAUDE.md")
	agents := filepath.Join(project.Root, "AGENTS.md")
	writeIntegrateFile(t, claude, "# Mine\n@AGENTS.md\n"+claudeEntryImport)
	results := EnsureProjectReferences(project, nil)
	got := integrationByAgent(t, results, "claude")
	testassert.False(t, got.Err != nil || got.Status != IntegrationCleaned || got.Removed != 1 || got.Imports != agents || got.Duplicate, "claude=%+v err=%v", got.IntegrationOutcome, got.Err)
	if readBytes(t, claude) != "# Mine\n@AGENTS.md\n" {
		t.Fatalf("CLAUDE.md=%q", readBytes(t, claude))
	}
	if readBytes(t, agents) != markdownProjectBlock {
		t.Fatalf("AGENTS.md=%q", readBytes(t, agents))
	}
}

func TestEnsureProjectReferencesRemovesEveryImporterLoadCommand(t *testing.T) {
	project, _ := projectFixture(t)
	claude := filepath.Join(project.Root, "CLAUDE.md")
	agents := filepath.Join(project.Root, "AGENTS.md")
	writeIntegrateFile(t, agents, "# Shared\n\n"+markdownProjectBlock)
	writeIntegrateFile(t, claude, "# Mine\n@AGENTS.md\n"+
		"@.kander/rules/KANDER-AGENTS.md\n"+
		"~/.agents/kander/KANDER-AGENTS.md\n"+
		"\n"+markdownProjectBlock)
	got := integrationByAgent(t, EnsureProjectReferences(project, nil), "claude")
	testassert.False(t, got.Err != nil || got.Status != IntegrationCleaned || got.Removed != 3, "claude=%+v err=%v", got.IntegrationOutcome, got.Err)
	if readBytes(t, claude) != "# Mine\n@AGENTS.md\n" {
		t.Fatalf("CLAUDE.md=%q", readBytes(t, claude))
	}

	before := readBytes(t, agents)
	results := EnsureProjectReferences(project, nil)
	if claude := integrationByAgent(t, results, "claude"); claude.Err != nil || claude.Status != IntegrationDelegated {
		t.Fatalf("rerun claude=%+v err=%v", claude.IntegrationOutcome, claude.Err)
	}
	if codex := integrationByAgent(t, results, "codex"); codex.Err != nil || codex.Status != IntegrationPresent {
		t.Fatalf("rerun AGENTS.md=%+v err=%v", codex.IntegrationOutcome, codex.Err)
	}
	if readBytes(t, claude) != "# Mine\n@AGENTS.md\n" || readBytes(t, agents) != before {
		t.Fatalf("rerun wrote: CLAUDE.md=%q AGENTS.md=%q", readBytes(t, claude), readBytes(t, agents))
	}
}

func TestEnsureProjectReferencesKeepsTheImporterReferenceWhenTheImportedOneIsInactive(t *testing.T) {
	project, _ := projectFixture(t)
	claude := filepath.Join(project.Root, "CLAUDE.md")
	writeIntegrateFile(t, filepath.Join(project.Root, "AGENTS.md"), "<!-- ~/.agents/kander/KANDER-AGENTS.md -->\n")
	writeIntegrateFile(t, claude, "@AGENTS.md\n")
	got := integrationByAgent(t, EnsureProjectReferences(project, nil), "claude")
	testassert.False(t, got.Err != nil || !got.Kept || got.Status != IntegrationUpdated || got.Imports == "", "claude=%+v err=%v", got.IntegrationOutcome, got.Err)
	if readBytes(t, claude) != "@AGENTS.md\n\n"+claudeEntryImport {
		t.Fatalf("CLAUDE.md=%q", readBytes(t, claude))
	}
}

func TestEnsureProjectReferencesKeepsTheImporterReferenceWhenTheImportedWriteFails(t *testing.T) {
	project, _ := projectFixture(t)
	claude := filepath.Join(project.Root, "CLAUDE.md")
	outside := filepath.Join(t.TempDir(), "AGENTS.md")
	writeIntegrateFile(t, outside, "# Elsewhere\n")
	if err := os.Symlink(outside, filepath.Join(project.Root, "AGENTS.md")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	writeIntegrateFile(t, claude, "@AGENTS.md\n"+claudeEntryImport)
	results := EnsureProjectReferences(project, nil)
	if codex := integrationByAgent(t, results, "codex"); codex.Err == nil {
		t.Fatalf("AGENTS.md escaping the project must fail: %+v", codex.IntegrationOutcome)
	}
	got := integrationByAgent(t, results, "claude")
	testassert.False(t, got.Err != nil || !got.Kept || got.Status != IntegrationPresent, "claude=%+v err=%v", got.IntegrationOutcome, got.Err)
	if readBytes(t, claude) != "@AGENTS.md\n"+claudeEntryImport {
		t.Fatalf("CLAUDE.md=%q", readBytes(t, claude))
	}
}

func TestEnsureProjectReferencesKeepsTheImporterReferenceWhenAnActiveImportedFileFailsToWrite(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory the test user cannot write")
	}
	project, _ := projectFixture(t)
	claude := filepath.Join(project.Root, "CLAUDE.md")
	agents := filepath.Join(project.Root, "AGENTS.md")
	// AGENTS.md references the entry and holds a retired load command, so init rewrites it.
	writeIntegrateFile(t, agents, markdownProjectBlock+"@.kander/rules/KANDER-AGENTS.md\n")
	writeIntegrateFile(t, claude, "@AGENTS.md\n"+claudeEntryImport)
	testassert.NoErr(t, os.Chmod(project.Root, 0o555))
	t.Cleanup(func() { _ = os.Chmod(project.Root, 0o755) })
	results := EnsureProjectReferences(project, nil)
	if codex := integrationByAgent(t, results, "codex"); codex.Err == nil {
		t.Fatalf("AGENTS.md in a read-only directory must fail: %+v", codex.IntegrationOutcome)
	}
	got := integrationByAgent(t, results, "claude")
	testassert.False(t, got.Err != nil || !got.Kept || got.Status != IntegrationPresent, "claude=%+v err=%v", got.IntegrationOutcome, got.Err)
	if readBytes(t, claude) != "@AGENTS.md\n"+claudeEntryImport {
		t.Fatalf("CLAUDE.md=%q", readBytes(t, claude))
	}
}

func TestEnsureProjectReferencesIgnoresAnOverrideFailureForTheImporter(t *testing.T) {
	project, _ := projectFixture(t)
	claude := filepath.Join(project.Root, "CLAUDE.md")
	writeIntegrateFile(t, filepath.Join(project.Root, "AGENTS.md"), markdownProjectBlock)
	outside := filepath.Join(t.TempDir(), "override.md")
	writeIntegrateFile(t, outside, "# Elsewhere\n")
	if err := os.Symlink(outside, filepath.Join(project.Root, "AGENTS.override.md")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	writeIntegrateFile(t, claude, "@AGENTS.md\n"+claudeEntryImport)
	results := EnsureProjectReferences(project, nil)
	if codex := integrationByAgent(t, results, "codex"); codex.Err == nil {
		t.Fatalf("override escaping the project must fail: %+v", codex.IntegrationOutcome)
	}
	got := integrationByAgent(t, results, "claude")
	testassert.False(t, got.Err != nil || got.Kept || got.Status != IntegrationCleaned, "claude=%+v err=%v", got.IntegrationOutcome, got.Err)
	if readBytes(t, claude) != "@AGENTS.md\n" {
		t.Fatalf("CLAUDE.md=%q", readBytes(t, claude))
	}
}

func TestEnsureProjectReferencesWithoutImportWritesBothFiles(t *testing.T) {
	project, _ := projectFixture(t)
	claude := filepath.Join(project.Root, "CLAUDE.md")
	agents := filepath.Join(project.Root, "AGENTS.md")
	writeIntegrateFile(t, claude, "# Mine\n@docs/style.md\n")
	writeIntegrateFile(t, agents, "# Shared\n")
	for _, item := range EnsureProjectReferences(project, nil) {
		testassert.False(t, item.Err != nil || item.Status != IntegrationUpdated || item.Imports != "" || item.Kept, "%s=%+v err=%v", item.Agent, item.IntegrationOutcome, item.Err)
	}
	if readBytes(t, claude) != "# Mine\n@docs/style.md\n\n"+claudeEntryImport {
		t.Fatalf("CLAUDE.md=%q", readBytes(t, claude))
	}
	if readBytes(t, agents) != "# Shared\n\n"+markdownProjectBlock {
		t.Fatalf("AGENTS.md=%q", readBytes(t, agents))
	}
}

func TestEnsureProjectReferencesReportsAProseDuplicate(t *testing.T) {
	for _, tt := range []struct {
		name      string
		mention   string
		duplicate bool
	}{
		{"active sentence", "Read ~/.agents/kander/KANDER-AGENTS.md first.\n", true},
		{"commented sentence", "<!-- Read ~/.agents/kander/KANDER-AGENTS.md first. -->\n", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			project, _ := projectFixture(t)
			writeIntegrateFile(t, filepath.Join(project.Root, "AGENTS.md"), markdownProjectBlock)
			writeIntegrateFile(t, filepath.Join(project.Root, "CLAUDE.md"), "@AGENTS.md\n"+tt.mention)
			got := integrationByAgent(t, EnsureProjectReferences(project, nil), "claude")
			testassert.False(t, got.Err != nil || got.Status != IntegrationDelegated || got.Duplicate != tt.duplicate, "claude=%+v err=%v", got.IntegrationOutcome, got.Err)
		})
	}
}

func TestInspectProjectReferencesThroughTheImport(t *testing.T) {
	for _, tt := range []struct {
		name      string
		claude    string
		agents    string
		present   bool
		via       bool
		duplicate bool
	}{
		{"loads through AGENTS.md", "@AGENTS.md\n", markdownProjectBlock, true, true, false},
		{"import line duplicate", "@AGENTS.md\n" + claudeEntryImport, markdownProjectBlock, true, true, true},
		{"prose duplicate", "@AGENTS.md\nRead ~/.agents/kander/KANDER-AGENTS.md first.\n", markdownProjectBlock, true, true, true},
		{"dead load command is no duplicate", "@AGENTS.md\n@~/elsewhere/KANDER-AGENTS.md\n", markdownProjectBlock, true, true, false},
		{"AGENTS.md without reference", "@AGENTS.md\n", "# Shared\n", false, false, false},
		{"AGENTS.md without reference, CLAUDE.md with its own", "@AGENTS.md\n" + claudeEntryImport, "# Shared\n", true, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			project, _ := projectFixture(t)
			writeIntegrateFile(t, filepath.Join(project.Root, "CLAUDE.md"), tt.claude)
			writeIntegrateFile(t, filepath.Join(project.Root, "AGENTS.md"), tt.agents)
			states := InspectProjectReferences(project, nil)
			claude := states[0]
			testassert.Eq(t, claude.Agents[0], "claude", "states=%+v", states)
			testassert.False(t, claude.Present != tt.present || (claude.Via != "") != tt.via || claude.Duplicate != tt.duplicate, "CLAUDE.md=%+v", claude)
			testassert.False(t, tt.via && claude.Via != filepath.Join(project.Root, "AGENTS.md"), "via=%q", claude.Via)
		})
	}
}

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
			testassert.False(t, err != nil || (missing == "") != tt.want, "missing=%q err=%v want present=%v", missing, err, tt.want)
			testassert.False(t, !tt.want && strings.Contains(tt.name, "override") && missing != "AGENTS.override.md", "missing=%q, want the override", missing)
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
			testassert.False(t, err != nil || gap != tt.want, "gap=%+v err=%v, want %+v", gap, err, tt.want)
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
			testassert.False(t, err != nil || gap != tt.want, "gap=%+v err=%v, want %+v", gap, err, tt.want)
		})
	}
}

// A CLAUDE.md directory exists for os.Lstat, so Claude does not fall back to AGENTS.md; the
// commit tree check of kander start judges the same layout the same way.
func TestProjectRulesFallbackKeepsAClaudeMdDirectory(t *testing.T) {
	project, _ := projectFixture(t)
	testassert.NoErr(t, os.Mkdir(filepath.Join(project.Root, "CLAUDE.md"), 0o755))
	if _, falls, err := projectRulesFallback("claude", project, nil); err != nil || falls {
		t.Fatalf("falls=%v err=%v, want no fallback", falls, err)
	}
	testassert.NoErr(t, os.Remove(filepath.Join(project.Root, "CLAUDE.md")))
	if _, falls, err := projectRulesFallback("claude", project, nil); err != nil || !falls {
		t.Fatalf("falls=%v err=%v, want the fallback without CLAUDE.md", falls, err)
	}
}

func TestCleanRulesReferencesRemovesDanglingImport(t *testing.T) {
	project, _ := projectFixture(t)
	target := filepath.Join(project.Root, "CLAUDE.md")
	writeIntegrateFile(t, target,
		"# Notes\n\n@/nonexistent/older/KANDER-AGENTS.md\n\n@docs/other.md\n")
	outcome, err := EnsureProjectReference("claude", project)
	testassert.NoErr(t, err)
	got, err := os.ReadFile(target)
	testassert.NoErr(t, err)
	text := string(got)
	testassert.NotContains(t, text, "/nonexistent/", "dangling reference kept: %q", text)
	testassert.Contains(t, text, "@docs/other.md", "foreign import removed: %q", text)
	testassert.False(t, outcome.Status != IntegrationUpdated || outcome.Removed != 1, "outcome=%+v", outcome)
	if ok, detail := ProjectReferenceStatus("claude", project); !ok {
		t.Fatalf("not integrated after cleanup: %s", detail)
	}
	testassert.Eq(t, strings.Count(text, "KANDER-AGENTS.md"), 1, "expected exactly one load command: %q", text)
}

func TestCleanRulesReferencesDeduplicatesSpellings(t *testing.T) {
	project, home := projectFixture(t)
	paths := project.Paths
	entry := RulesEntry(paths)
	target := filepath.Join(project.Root, "CLAUDE.md")
	tilde := "~/" + filepath.ToSlash(mustRel(t, home, entry))
	writeIntegrateFile(t, target, "lead\n@"+tilde+"\nmid\n@"+entry+"\ntail\n")
	outcome, err := EnsureProjectReference("claude", project)
	testassert.NoErr(t, err)
	testassert.False(t, outcome.Status != IntegrationCleaned || outcome.Removed != 1, "outcome=%+v", outcome)
	got, _ := os.ReadFile(target)
	text := string(got)
	testassert.Eq(t, strings.Count(text, "KANDER-AGENTS.md"), 1, "dedupe failed: %q", text)
	testassert.Contains(t, text, "@"+tilde, "first reference not kept: %q", text)
}

func TestCleanRulesReferencesDeduplicatesMixedForms(t *testing.T) {
	project, _ := projectFixture(t)
	paths := project.Paths
	entry := RulesEntry(paths)
	target := filepath.Join(project.Root, "CLAUDE.md")
	writeIntegrateFile(t, target, "@"+entry+"\n\n"+entry+"\n")
	testassert.NoErr(t, testassert.ErrOf(EnsureProjectReference("claude", project)))
	got, _ := os.ReadFile(target)
	text := string(got)
	testassert.Eq(t, strings.Count(text, "KANDER-AGENTS.md"), 1, "mixed dedupe failed: %q", text)
	testassert.Contains(t, text, "@"+entry, "first form not kept: %q", text)
}

func TestCleanRulesReferencesDeduplicatesMarkdownBlock(t *testing.T) {
	project, _ := projectFixture(t)
	paths := project.Paths
	entry := RulesEntry(paths)
	target := filepath.Join(project.Root, "AGENTS.md")
	block := "## Kander Rules Entry\n\nAt the start of every session, read `" + entry +
		"` and follow it as the Kander workflow rules entry.\n"
	writeIntegrateFile(t, target, "# Own rules\n\n"+block+"\n"+block+"\n# Other\n")
	outcome, err := EnsureProjectReference("codex", project)
	testassert.NoErr(t, err)
	testassert.NotEq(t, outcome.Removed, 0, "duplicate block kept: %+v", outcome)
	got, _ := os.ReadFile(target)
	text := string(got)
	testassert.False(t, strings.Count(text, "Kander Rules Entry") != 1 || strings.Count(text, "KANDER-AGENTS.md") != 1, "block dedupe failed: %q", text)
	testassert.Contains(t, text, "# Other", "following section damaged: %q", text)
}

func TestCleanRulesReferencesRemovesInvalidMarkdownBlock(t *testing.T) {
	project, _ := projectFixture(t)
	target := filepath.Join(project.Root, "AGENTS.md")
	block := "## Kander Rules Entry\n\nAt the start of every session, read `/third/party/KANDER-AGENTS.md`" +
		" and follow it as the Kander workflow rules entry.\n"
	writeIntegrateFile(t, target, block+"\n# Keep me\n\nbody\n")
	testassert.NoErr(t, testassert.ErrOf(EnsureProjectReference("codex", project)))
	got, _ := os.ReadFile(target)
	text := string(got)
	testassert.False(t, strings.Contains(text, "/third/party/") || strings.Count(text, "Kander Rules Entry") != 1, "invalid block survived: %q", text)
	testassert.Contains(t, text, "# Keep me\n\nbody", "user section damaged: %q", text)
}

func TestCleanRulesReferencesKeepsProseCommentsAndFences(t *testing.T) {
	project, _ := projectFixture(t)
	paths := project.Paths
	entry := RulesEntry(paths)
	target := filepath.Join(project.Root, "AGENTS.md")
	writeIntegrateFile(t, target,
		"# Doc\n\nSee `"+entry+"` for details.\n\n<!-- @/dead/KANDER-AGENTS.md -->\n\n```text\n/dead/KANDER-AGENTS.md\n```\n")
	testassert.NoErr(t, testassert.ErrOf(EnsureProjectReference("codex", project)))
	got, _ := os.ReadFile(target)
	text := string(got)
	for _, want := range []string{"See `" + entry + "`", "<!-- @/dead/KANDER-AGENTS.md -->", "```text\n/dead/KANDER-AGENTS.md\n```"} {
		testassert.Contains(t, text, want, "protected text removed: %q missing %q", text, want)
	}
}

func TestCleanRulesReferencesKeepsBareFilenameMention(t *testing.T) {
	project, _ := projectFixture(t)
	target := filepath.Join(project.Root, "AGENTS.md")
	writeIntegrateFile(t, target, "# Doc\n\nKANDER-AGENTS.md\n")
	outcome, err := EnsureProjectReference("codex", project)
	testassert.NoErr(t, err)
	got, _ := os.ReadFile(target)
	testassert.Contains(t, string(got), "\nKANDER-AGENTS.md\n", "bare filename mention removed: %q", got)
	testassert.Eq(t, outcome.Removed, 0, "removed=%d", outcome.Removed)
}

func TestCleanRulesReferencesNegatedReferenceKeepsFirstSlot(t *testing.T) {
	project, _ := projectFixture(t)
	paths := project.Paths
	entry := RulesEntry(paths)
	target := filepath.Join(project.Root, "CLAUDE.md")
	// A negated but resolving reference is still a load command: it keeps the first slot,
	// so a later plain reference is the duplicate that gets dropped. The strict append
	// gate then leaves the file as-is, matching the pre-cleanup semantics.
	writeIntegrateFile(t, target, "## Disabled\n\n@"+entry+"\n\n@"+entry+"\n")
	outcome, err := EnsureProjectReference("claude", project)
	testassert.NoErr(t, err)
	testassert.False(t, outcome.Status != IntegrationCleaned || outcome.Removed != 1, "outcome=%+v", outcome)
	got, _ := os.ReadFile(target)
	text := string(got)
	testassert.False(t, strings.Count(text, "KANDER-AGENTS.md") != 1 || !strings.Contains(text, "## Disabled\n\n@"+entry), "first reference not kept under its section: %q", text)
}

func TestCleanRulesReferencesIdempotent(t *testing.T) {
	project, _ := projectFixture(t)
	paths := project.Paths
	entry := RulesEntry(paths)
	target := filepath.Join(project.Root, "CLAUDE.md")
	writeIntegrateFile(t, target, "@/dead/KANDER-AGENTS.md\n@"+entry+"\n@"+entry+"\n")
	first, err := EnsureProjectReference("claude", project)
	testassert.False(t, err != nil || first.Removed == 0, "first: %+v %v", first, err)
	before, _ := os.ReadFile(target)
	second, err := EnsureProjectReference("claude", project)
	testassert.False(t, err != nil || second.Status != IntegrationPresent || second.Removed != 0, "second: %+v %v", second, err)
	after, _ := os.ReadFile(target)
	testassert.Eq(t, string(before), string(after), "second run rewrote: %q -> %q", before, after)
}

func TestCleanRulesReferencesCountsInvalidAndDuplicates(t *testing.T) {
	project, _ := projectFixture(t)
	entry := RulesEntry(project.Paths)
	text := "@/dead/KANDER-AGENTS.md\n@" + entry + "\n@" + entry + "\n@.kander/rules/KANDER-AGENTS.md\n"
	cleaned, removed := CleanRulesReferences(text, entry, project.Root)
	testassert.False(t, removed != 3 || cleaned != "@"+entry+"\n", "removed=%d cleaned=%q", removed, cleaned)
}

func mustRel(t *testing.T, base, path string) string {
	t.Helper()
	rel, err := filepath.Rel(base, path)
	testassert.NoErr(t, err)
	return rel
}
