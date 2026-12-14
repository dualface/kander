package install

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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
			testkit.WriteFile(t, filepath.Join(project.Root, "CLAUDE.md"), tt.claude)
			if tt.agents {
				testkit.WriteFile(t, filepath.Join(project.Root, "AGENTS.md"), "# Shared\n")
			}
			got, ok := projectRulesImport(project, nil)
			testassert.Eq(t, ok, tt.want, "ok=%v want %v (%+v)", ok, tt.want, got)
			testassert.False(t, ok && (got.importer != "claude" || got.importerFile != filepath.Join(project.Root, "CLAUDE.md") || got.importedFile != filepath.Join(project.Root, "AGENTS.md")), "import=%+v", got)
		})
	}
}

func TestProjectRulesImportFollowsLinks(t *testing.T) {
	project, _ := projectFixture(t)
	testkit.WriteFile(t, filepath.Join(project.Root, "AGENTS.md"), "# Shared\n")
	testkit.WriteFile(t, filepath.Join(project.Root, "docs", "claude.md"), "@../AGENTS.md\n")
	symlinkOrSkip(t, filepath.Join("docs", "claude.md"), filepath.Join(project.Root, "CLAUDE.md"))
	testassert.True(t, testassert.OkOf(projectRulesImport(project, nil)), "an import of a linked CLAUDE.md resolves against the file it links to")

	same, _ := projectFixture(t)
	testkit.WriteFile(t, filepath.Join(same.Root, "AGENTS.md"), "@AGENTS.md\n")
	mustSymlink(t, "AGENTS.md", filepath.Join(same.Root, "CLAUDE.md"))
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

func TestEnsureProjectReferencesWithClaudeImport(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		claudeIn, agentsIn     string
		setup                  func(t *testing.T, project ProjectRules, agents string)
		status                 IntegrationStatus
		removed                int
		kept, imports, codexEr bool
		checkAllUpdated, rerun bool
		wantClaude, wantAgents string
	}{
		{
			name: "creates only imported reference", claudeIn: "@AGENTS.md\n",
			status: IntegrationDelegated, imports: true,
			wantClaude: "@AGENTS.md\n", wantAgents: markdownProjectBlock,
		},
		{
			name: "removes importer reference", claudeIn: "# Mine\n@AGENTS.md\n" + claudeEntryImport,
			status: IntegrationCleaned, removed: 1, imports: true,
			wantClaude: "# Mine\n@AGENTS.md\n", wantAgents: markdownProjectBlock,
		},
		{
			name:     "removes every importer load command and is idempotent",
			agentsIn: "# Shared\n\n" + markdownProjectBlock,
			claudeIn: "# Mine\n@AGENTS.md\n@.kander/rules/KANDER-AGENTS.md\n~/.agents/kander/KANDER-AGENTS.md\n\n" + markdownProjectBlock,
			status:   IntegrationCleaned, removed: 3, imports: true, rerun: true,
			wantClaude: "# Mine\n@AGENTS.md\n",
		},
		{
			name:     "keeps importer when imported is inactive",
			agentsIn: "<!-- ~/.agents/kander/KANDER-AGENTS.md -->\n", claudeIn: "@AGENTS.md\n",
			status: IntegrationUpdated, kept: true, imports: true,
			wantClaude: "@AGENTS.md\n\n" + claudeEntryImport,
		},
		{
			name: "keeps importer when imported write fails", claudeIn: "@AGENTS.md\n" + claudeEntryImport,
			setup: func(t *testing.T, _ ProjectRules, agents string) {
				outside := filepath.Join(t.TempDir(), "AGENTS.md")
				testkit.WriteFile(t, outside, "# Elsewhere\n")
				symlinkOrSkip(t, outside, agents)
			},
			status: IntegrationPresent, kept: true, imports: true, codexEr: true,
			wantClaude: "@AGENTS.md\n" + claudeEntryImport,
		},
		{
			name: "keeps importer when active imported file fails to write",
			// AGENTS.md references the entry and holds a retired load command, so init rewrites it.
			agentsIn: markdownProjectBlock + "@.kander/rules/KANDER-AGENTS.md\n",
			claudeIn: "@AGENTS.md\n" + claudeEntryImport,
			setup: func(t *testing.T, project ProjectRules, _ string) {
				if runtime.GOOS == "windows" || os.Geteuid() == 0 {
					t.Skip("needs a directory the test user cannot write")
				}
				testassert.NoErr(t, os.Chmod(project.Root, 0o555))
				t.Cleanup(func() { _ = os.Chmod(project.Root, 0o755) })
			},
			status: IntegrationPresent, kept: true, imports: true, codexEr: true,
			wantClaude: "@AGENTS.md\n" + claudeEntryImport,
		},
		{
			name: "ignores override failure for importer", agentsIn: markdownProjectBlock, claudeIn: "@AGENTS.md\n" + claudeEntryImport,
			setup: func(t *testing.T, project ProjectRules, _ string) {
				outside := filepath.Join(t.TempDir(), "override.md")
				testkit.WriteFile(t, outside, "# Elsewhere\n")
				symlinkOrSkip(t, outside, filepath.Join(project.Root, "AGENTS.override.md"))
			},
			status: IntegrationCleaned, removed: 1, imports: true, codexEr: true,
			wantClaude: "@AGENTS.md\n",
		},
		{
			name: "without import writes both files", claudeIn: "# Mine\n@docs/style.md\n", agentsIn: "# Shared\n",
			status: IntegrationUpdated, checkAllUpdated: true,
			wantClaude: "# Mine\n@docs/style.md\n\n" + claudeEntryImport, wantAgents: "# Shared\n\n" + markdownProjectBlock,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project, _ := projectFixture(t)
			claude, agents := filepath.Join(project.Root, "CLAUDE.md"), filepath.Join(project.Root, "AGENTS.md")
			if tc.agentsIn != "" {
				testkit.WriteFile(t, agents, tc.agentsIn)
			}
			if tc.claudeIn != "" {
				testkit.WriteFile(t, claude, tc.claudeIn)
			}
			if tc.setup != nil {
				tc.setup(t, project, agents)
			}
			results := EnsureProjectReferences(project, nil)
			testassert.False(t, len(results) != 2 || results[0].Agent != "claude", "results=%+v", results)
			if tc.codexEr {
				testassert.Err(t, integrationByAgent(t, results, "codex").Err, "expected codex error")
			}
			if tc.checkAllUpdated {
				for _, item := range results {
					testassert.False(t, item.Err != nil || item.Status != IntegrationUpdated || item.Imports != "" || item.Kept, "%s=%+v err=%v", item.Agent, item.IntegrationOutcome, item.Err)
				}
			}
			got := integrationByAgent(t, results, "claude")
			wantImports := ""
			if tc.imports {
				wantImports = agents
			}
			testassert.False(t, got.Err != nil || got.Status != tc.status || got.Removed != tc.removed || got.Kept != tc.kept || got.Imports != wantImports || got.Duplicate, "claude=%+v err=%v", got.IntegrationOutcome, got.Err)
			testassert.Eq(t, testkit.ReadFile(t, claude), tc.wantClaude, "CLAUDE.md")
			if tc.wantAgents != "" {
				testassert.Eq(t, testkit.ReadFile(t, agents), tc.wantAgents, "AGENTS.md")
			}
			if tc.rerun {
				before := testkit.ReadFile(t, agents)
				rerun := EnsureProjectReferences(project, nil)
				c, x := integrationByAgent(t, rerun, "claude"), integrationByAgent(t, rerun, "codex")
				testassert.False(t, c.Err != nil || c.Status != IntegrationDelegated, "rerun claude=%+v err=%v", c.IntegrationOutcome, c.Err)
				testassert.False(t, x.Err != nil || x.Status != IntegrationPresent, "rerun AGENTS.md=%+v err=%v", x.IntegrationOutcome, x.Err)
				testassert.Eq(t, testkit.ReadFile(t, claude), tc.wantClaude, "rerun rewrote CLAUDE.md")
				testassert.Eq(t, testkit.ReadFile(t, agents), before, "rerun rewrote AGENTS.md")
			}
		})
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
			testkit.WriteFile(t, filepath.Join(project.Root, "AGENTS.md"), markdownProjectBlock)
			testkit.WriteFile(t, filepath.Join(project.Root, "CLAUDE.md"), "@AGENTS.md\n"+tt.mention)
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
			testkit.WriteFile(t, filepath.Join(project.Root, "CLAUDE.md"), tt.claude)
			testkit.WriteFile(t, filepath.Join(project.Root, "AGENTS.md"), tt.agents)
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
	for _, tc := range []struct {
		agent, want string
		ok          bool
	}{
		{"claude", "CLAUDE.md", true},
		{"codex", "AGENTS.md", true},
		{"wrapper", "", false},
	} {
		rel, ok := ProjectRulesApplicable(tc.agent)
		testassert.False(t, ok != tc.ok || rel != tc.want, "%s rel=%q ok=%v", tc.agent, rel, ok)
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
	claudeDir := filepath.Join(project.Root, "CLAUDE.md")
	testassert.NoErr(t, os.Mkdir(claudeDir, 0o755))
	_, falls, err := projectRulesFallback("claude", project, nil)
	testassert.False(t, err != nil || falls, "falls=%v err=%v, want no fallback", falls, err)
	testassert.NoErr(t, os.Remove(claudeDir))
	_, falls, err = projectRulesFallback("claude", project, nil)
	testassert.False(t, err != nil || !falls, "falls=%v err=%v, want the fallback without CLAUDE.md", falls, err)
}

func TestCleanRulesReferences(t *testing.T) {
	mdBlock := func(path string) string {
		return "## Kander Rules Entry\n\nAt the start of every session, read `" + path + "` and follow it as the Kander workflow rules entry.\n"
	}
	for _, tc := range []struct {
		name, agent, file string
		in                string // {entry} and {tilde} are replaced with the fixture paths
		status            IntegrationStatus
		removed           int // -1 means assert > 0; -2 means skip removed check
		contains          []string
		notContains       []string
		entryCount        int // > 0 asserts strings.Count(text, "KANDER-AGENTS.md")
		blockCount        int // > 0 asserts strings.Count(text, "Kander Rules Entry")
		checkStatus       bool
		checkIdempotent   bool
	}{
		{
			name: "removes dangling import", agent: "claude", file: "CLAUDE.md",
			in:     "# Notes\n\n@/nonexistent/older/KANDER-AGENTS.md\n\n@docs/other.md\n",
			status: IntegrationUpdated, removed: 1, contains: []string{"@docs/other.md"},
			notContains: []string{"/nonexistent/"}, entryCount: 1, checkStatus: true,
		},
		{
			name: "deduplicates spellings", agent: "claude", file: "CLAUDE.md",
			in:     "lead\n@{tilde}\nmid\n@{entry}\ntail\n",
			status: IntegrationCleaned, removed: 1, contains: []string{"@{tilde}"}, entryCount: 1,
		},
		{
			name: "deduplicates mixed forms", agent: "claude", file: "CLAUDE.md",
			in: "@{entry}\n\n{entry}\n", removed: -2, contains: []string{"@{entry}"}, entryCount: 1,
		},
		{
			name: "deduplicates markdown block", agent: "codex", file: "AGENTS.md",
			in:      "# Own rules\n\n" + mdBlock("{entry}") + "\n" + mdBlock("{entry}") + "\n# Other\n",
			removed: -1, contains: []string{"# Other"}, entryCount: 1, blockCount: 1,
		},
		{
			name: "removes invalid markdown block", agent: "codex", file: "AGENTS.md",
			in:      mdBlock("/third/party/KANDER-AGENTS.md") + "\n# Keep me\n\nbody\n",
			removed: -2, contains: []string{"# Keep me\n\nbody"}, notContains: []string{"/third/party/"}, blockCount: 1,
		},
		{
			name: "keeps prose comments and fences", agent: "codex", file: "AGENTS.md",
			in:      "# Doc\n\nSee `{entry}` for details.\n\n<!-- @/dead/KANDER-AGENTS.md -->\n\n```text\n/dead/KANDER-AGENTS.md\n```\n",
			removed: -2, contains: []string{"See `{entry}`", "<!-- @/dead/KANDER-AGENTS.md -->", "```text\n/dead/KANDER-AGENTS.md\n```"},
		},
		{
			name: "keeps bare filename mention", agent: "codex", file: "AGENTS.md",
			in: "# Doc\n\nKANDER-AGENTS.md\n", removed: 0, contains: []string{"\nKANDER-AGENTS.md\n"},
		},
		{
			// A negated but resolving reference is still a load command: it keeps the first slot,
			// so a later plain reference is the duplicate that gets dropped.
			name: "negated reference keeps first slot", agent: "claude", file: "CLAUDE.md",
			in:     "## Disabled\n\n@{entry}\n\n@{entry}\n",
			status: IntegrationCleaned, removed: 1, contains: []string{"## Disabled\n\n@{entry}"}, entryCount: 1,
		},
		{
			name: "idempotent", agent: "claude", file: "CLAUDE.md",
			in:      "@/dead/KANDER-AGENTS.md\n@{entry}\n@{entry}\n",
			removed: -1, checkIdempotent: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project, home := projectFixture(t)
			entry := RulesEntry(project.Paths)
			rel, err := filepath.Rel(home, entry)
			testassert.NoErr(t, err)
			expand := strings.NewReplacer("{entry}", entry, "{tilde}", "~/"+filepath.ToSlash(rel)).Replace
			target := filepath.Join(project.Root, tc.file)
			testkit.WriteFile(t, target, expand(tc.in))
			outcome := mustEnsureRef(t, tc.agent, project)
			if tc.status != 0 {
				testassert.Eq(t, outcome.Status, tc.status, "outcome=%+v", outcome)
			}
			switch tc.removed {
			case -2:
			case -1:
				testassert.NotEq(t, outcome.Removed, 0, "outcome=%+v", outcome)
			default:
				testassert.Eq(t, outcome.Removed, tc.removed, "outcome=%+v", outcome)
			}
			text := testkit.ReadFile(t, target)
			for _, want := range tc.contains {
				testassert.Contains(t, text, expand(want))
			}
			for _, bad := range tc.notContains {
				testassert.NotContains(t, text, expand(bad))
			}
			if tc.entryCount > 0 {
				testassert.Eq(t, strings.Count(text, "KANDER-AGENTS.md"), tc.entryCount, "text=%q", text)
			}
			if tc.blockCount > 0 {
				testassert.Eq(t, strings.Count(text, "Kander Rules Entry"), tc.blockCount, "text=%q", text)
			}
			if tc.checkStatus {
				ok, detail := ProjectReferenceStatus(tc.agent, project)
				testassert.True(t, ok, "not integrated after cleanup: %s", detail)
			}
			if tc.checkIdempotent {
				second := mustEnsureRef(t, tc.agent, project)
				testassert.False(t, second.Status != IntegrationPresent || second.Removed != 0, "second: %+v", second)
				testassert.Eq(t, testkit.ReadFile(t, target), text, "second run rewrote")
			}
		})
	}
}

func TestCleanRulesReferencesCountsInvalidAndDuplicates(t *testing.T) {
	project, _ := projectFixture(t)
	entry := RulesEntry(project.Paths)
	text := "@/dead/KANDER-AGENTS.md\n@" + entry + "\n@" + entry + "\n@.kander/rules/KANDER-AGENTS.md\n"
	cleaned, removed := CleanRulesReferences(text, entry, project.Root)
	testassert.False(t, removed != 3 || cleaned != "@"+entry+"\n", "removed=%d cleaned=%q", removed, cleaned)
}
