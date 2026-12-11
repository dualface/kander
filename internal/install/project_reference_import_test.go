package install

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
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
	if !slices.Equal(got, want) {
		t.Fatalf("importLines=%q want %q", got, want)
	}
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
			if ok != tt.want {
				t.Fatalf("ok=%v want %v (%+v)", ok, tt.want, got)
			}
			if ok && (got.importer != "claude" || got.importerFile != filepath.Join(project.Root, "CLAUDE.md") || got.importedFile != filepath.Join(project.Root, "AGENTS.md")) {
				t.Fatalf("import=%+v", got)
			}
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
	if _, ok := projectRulesImport(project, nil); !ok {
		t.Fatal("an import of a linked CLAUDE.md resolves against the file it links to")
	}

	same, _ := projectFixture(t)
	writeIntegrateFile(t, filepath.Join(same.Root, "AGENTS.md"), "@AGENTS.md\n")
	if err := os.Symlink("AGENTS.md", filepath.Join(same.Root, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if _, ok := projectRulesImport(same, nil); ok {
		t.Fatal("CLAUDE.md that is AGENTS.md imports nothing")
	}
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
	if len(results) != 2 || results[0].Agent != "claude" {
		t.Fatalf("results=%+v", results)
	}
	got := integrationByAgent(t, results, "claude")
	if got.Err != nil || got.Status != IntegrationDelegated || got.Imports != agents || got.Kept || got.Duplicate {
		t.Fatalf("claude=%+v err=%v", got.IntegrationOutcome, got.Err)
	}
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
	if got.Err != nil || got.Status != IntegrationCleaned || got.Removed != 1 || got.Imports != agents || got.Duplicate {
		t.Fatalf("claude=%+v err=%v", got.IntegrationOutcome, got.Err)
	}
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
	if got.Err != nil || got.Status != IntegrationCleaned || got.Removed != 3 {
		t.Fatalf("claude=%+v err=%v", got.IntegrationOutcome, got.Err)
	}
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
	if got.Err != nil || !got.Kept || got.Status != IntegrationUpdated || got.Imports == "" {
		t.Fatalf("claude=%+v err=%v", got.IntegrationOutcome, got.Err)
	}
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
	if got.Err != nil || !got.Kept || got.Status != IntegrationPresent {
		t.Fatalf("claude=%+v err=%v", got.IntegrationOutcome, got.Err)
	}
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
	if err := os.Chmod(project.Root, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(project.Root, 0o755) })
	results := EnsureProjectReferences(project, nil)
	if codex := integrationByAgent(t, results, "codex"); codex.Err == nil {
		t.Fatalf("AGENTS.md in a read-only directory must fail: %+v", codex.IntegrationOutcome)
	}
	got := integrationByAgent(t, results, "claude")
	if got.Err != nil || !got.Kept || got.Status != IntegrationPresent {
		t.Fatalf("claude=%+v err=%v", got.IntegrationOutcome, got.Err)
	}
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
	if got.Err != nil || got.Kept || got.Status != IntegrationCleaned {
		t.Fatalf("claude=%+v err=%v", got.IntegrationOutcome, got.Err)
	}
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
		if item.Err != nil || item.Status != IntegrationUpdated || item.Imports != "" || item.Kept {
			t.Fatalf("%s=%+v err=%v", item.Agent, item.IntegrationOutcome, item.Err)
		}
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
			if got.Err != nil || got.Status != IntegrationDelegated || got.Duplicate != tt.duplicate {
				t.Fatalf("claude=%+v err=%v", got.IntegrationOutcome, got.Err)
			}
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
			if claude.Agents[0] != "claude" {
				t.Fatalf("states=%+v", states)
			}
			if claude.Present != tt.present || (claude.Via != "") != tt.via || claude.Duplicate != tt.duplicate {
				t.Fatalf("CLAUDE.md=%+v", claude)
			}
			if tt.via && claude.Via != filepath.Join(project.Root, "AGENTS.md") {
				t.Fatalf("via=%q", claude.Via)
			}
		})
	}
}
