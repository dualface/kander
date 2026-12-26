package install

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/rules"
)

const (
	rulesGoldenFile        = "testdata/rules_providers_golden.txt"
	rulesGoldenSymlinkFile = "testdata/rules_providers_symlink_golden.txt"
)

type goldenCombo struct {
	name    string
	agent   string
	project bool
}

var goldenCombos = []goldenCombo{
	{"claude-global", "claude", false},
	{"claude-project", "claude", true},
	{"cursor-global", "cursor", false},
	{"cursor-project", "cursor", true},
	{"codex-global", "codex", false},
}

func globalBlock(agent string) string {
	if referenceStyleFor(agent).Name() == "claude-import" {
		return "@~/.agents/kander/KANDER-AGENTS.md\n"
	}
	return "## Kander Rules Entry\n\nAt the start of every session, read `~/.agents/kander/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry.\n"
}

func comboBlock(c goldenCombo) string {
	if c.project {
		return referenceBlock(c.agent)
	}
	return globalBlock(c.agent)
}

type goldenScenario struct {
	name    string
	content func(c goldenCombo, block string) (string, bool)
}

func goldenScenarios() []goldenScenario {
	fixed := func(text string) func(goldenCombo, string) (string, bool) {
		return func(goldenCombo, string) (string, bool) { return text, true }
	}
	withBlock := func(build func(block string) string) func(goldenCombo, string) (string, bool) {
		return func(_ goldenCombo, block string) (string, bool) { return build(block), true }
	}
	return []goldenScenario{
		{"create", func(goldenCombo, string) (string, bool) { return "", false }},
		{"append", fixed("# My own rules\n\nAlways be kind.\n")},
		{"append-no-trailing-newline", fixed("# My own rules")},
		{"append-after-blank-line", fixed("# My own rules\n\n")},
		{"detect-reference", withBlock(func(b string) string { return b })},
		{"detect-reference-after-notes", withBlock(func(b string) string { return "# Notes\n\n" + b })},
		{"detect-frontmatter-reference", withBlock(func(b string) string { return alwaysApplyFrontmatter + b })},
		{"detect-foreign-frontmatter", withBlock(func(b string) string { return "---\nglobs: '*.go'\n---\n\n" + b })},
		{"detect-unclosed-frontmatter", withBlock(func(b string) string { return "---\nalwaysApply: true\n" + b })},
		{"detect-comment-reference", withBlock(func(b string) string { return "<!--\n" + b + "-->\n" })},
		{"detect-fenced-reference", withBlock(func(b string) string { return "```\n" + b + "```\n" })},
		{"detect-negated-reference", withBlock(func(b string) string { return "This is deprecated, do not follow it.\n\n" + b })},
		{"detect-merged-entry", fixed("# Kander entry\n")},
		{"detect-unrelated", fixed("# Something else\n")},
		{"repair-legacy-import", fixed("# Personal\n\n@~/.agents/KANDER-AGENTS.md\n")},
		{"repair-legacy-bare-path", fixed("# Personal\n\nRead ~/.agents/KANDER-AGENTS.md first.\n\n~/.agents/KANDER-AGENTS.md\n")},
		{"repair-legacy-block", fixed("## Kander Rules Entry\n\nAt the start of every session, read `~/.agents/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry.\n")},
		{"repair-invalid-import", fixed("@/nowhere/KANDER-AGENTS.md\n# Personal\n")},
		{"repair-invalid-block", fixed("## Kander Rules Entry\n\nAt the start of every session, read `/nowhere/KANDER-AGENTS.md` and follow it as the Kander workflow rules entry.\n")},
		{"repair-duplicate-import", withBlock(func(b string) string { return b + "\n" + b })},
		{"repair-duplicate-mixed", withBlock(func(b string) string {
			return "@~/.agents/kander/KANDER-AGENTS.md\n\n~/.agents/kander/KANDER-AGENTS.md\n\n" + b
		})},
		{"repair-stale-next-to-current", withBlock(func(b string) string { return "@~/.agents/KANDER-AGENTS.md\n" + b })},
		{"repair-import-inside-comment", fixed("<!-- @/nowhere/KANDER-AGENTS.md --> keep this\n")},
		{"repair-crlf", fixed("# Personal\r\n\r\n@/nowhere/KANDER-AGENTS.md\r\n")},
		{"uninstall-after-notes", withBlock(func(b string) string { return "# Personal\n\nKeep me.\n\n" + b })},
		{"uninstall-only-reference", withBlock(func(b string) string { return b })},
		{"uninstall-frontmatter-and-reference", withBlock(func(b string) string { return alwaysApplyFrontmatter + b })},
		{"uninstall-frontmatter-and-notes", withBlock(func(b string) string { return alwaysApplyFrontmatter + "Keep me.\n\n" + b })},
		{"uninstall-nothing-to-remove", fixed("# Personal\n")},
	}
}

func goldenEnvironment(t *testing.T, c goldenCombo) (ProjectRules, string, string) {
	t.Helper()
	home := setupInstallHome(t)
	real, err := filepath.EvalSymlinks(home)
	testassert.NoErr(t, err)
	if real != home {
		home = real
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
	}
	paths := config.InstallPaths{RulesDir: filepath.Join(home, ".agents", "kander"), ConfigPath: filepath.Join(home, ".config", "kander", "config.json")}
	testkit.WriteFile(t, RulesEntry(paths), "# Kander entry\n")
	root := filepath.Join(home, "project")
	testassert.NoErr(t, os.MkdirAll(root, 0o755))
	project := ProjectRules{Root: root, Paths: paths}
	target := ProjectRulesTarget(c.agent, root)
	if !c.project {
		target = mustRulesTarget(t, c.agent, paths)
	}
	testassert.NotEq(t, target, "", "no target for %s", c.name)
	return project, target, home
}

type goldenTranscript struct {
	strings.Builder
	home string
}

func (g *goldenTranscript) path(path string) string {
	return filepath.ToSlash(strings.ReplaceAll(path, g.home, "<HOME>"))
}

func (g *goldenTranscript) msg(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, g.home, "<HOME>"), "\\", "/")
}

func (g *goldenTranscript) bytes(data []byte) string {
	return fmt.Sprintf("%q", strings.ReplaceAll(string(data), g.home, "<HOME>"))
}

func (g *goldenTranscript) line(format string, args ...any) {
	g.WriteString(fmt.Sprintf(format, args...))
	g.WriteByte('\n')
}

func (g *goldenTranscript) file(label, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		g.line("%s: unreadable (%t)", label, err != nil)
		return
	}
	g.line("%s: %s", label, g.bytes(data))
}

func (g *goldenTranscript) outcome(o IntegrationOutcome, err error) string {
	text := fmt.Sprintf("status=%d removed=%d inactive=%t", o.Status, o.Removed, o.Inactive)
	if o.Override != nil {
		text += fmt.Sprintf(" override={status=%d removed=%d inactive=%t}", o.Override.Status, o.Override.Removed, o.Override.Inactive)
	}
	if err != nil {
		text += " err=" + g.msg(err.Error())
	}
	return text
}

func goldenUninstall(g *goldenTranscript, paths config.InstallPaths, files ...string) {
	plan := PlanUninstall(context.Background(), paths)
	for _, item := range plan.Items {
		for _, file := range files {
			if item.Path != file {
				continue
			}
			g.line("uninstall: action=%d path=%s reason=%q content=%s", item.Action, g.path(item.Path), g.msg(item.Reason), g.bytes(item.content))
		}
	}
}

func (g *goldenTranscript) text(raw string) string {
	return fmt.Sprintf("%q", g.msg(raw))
}

func goldenApplyUninstall(g *goldenTranscript, paths config.InstallPaths, files ...string) {
	plan := PlanUninstall(context.Background(), paths)
	g.line("apply uninstall plan prompt: %s", g.text(planText(plan)))
	before, beforeErr := os.ReadFile(paths.ConfigPath)
	var out bytes.Buffer
	err := ApplyUninstall(context.Background(), plan, &out)
	g.line("apply uninstall: err=%t", err != nil)
	if err != nil {
		g.line("apply uninstall error: %s", g.text(err.Error()))
	}
	g.line("apply uninstall output: %s", g.text(out.String()))
	after, afterErr := os.ReadFile(paths.ConfigPath)
	g.line("apply uninstall config: unchanged %t", bytes.Equal(before, after) && (beforeErr == nil) == (afterErr == nil))
	for _, file := range files {
		info, err := os.Lstat(file)
		switch {
		case err != nil:
			g.line("apply uninstall file %s: absent", g.path(file))
		case info.Mode()&os.ModeSymlink != 0:
			link, _ := os.Readlink(file)
			g.line("apply uninstall file %s: symlink to %s", g.path(file), g.path(link))
		default:
			data, _ := os.ReadFile(file)
			g.line("apply uninstall file %s: %s", g.path(file), g.bytes(data))
		}
	}
}

func runGoldenScenario(t *testing.T, g *goldenTranscript, c goldenCombo, s goldenScenario) {
	project, target, home := goldenEnvironment(t, c)
	g.home = home
	block := comboBlock(c)
	g.line("== %s / %s", c.name, s.name)
	g.line("block: %q", block)
	text, exists := s.content(c, block)
	if exists {
		testkit.WriteFile(t, target, text)
	}
	if !c.project {
		if exists {
			goldenUninstall(g, project.Paths, target)
		}
		return
	}
	ok, detail := ProjectReferenceStatus(c.agent, project)
	g.line("detect: ok=%t detail=%s", ok, g.msg(detail))
	for pass := 1; pass <= 2; pass++ {
		outcome, err := EnsureProjectReference(c.agent, project)
		g.line("ensure %d: %s target=%s", pass, g.outcome(outcome, err), g.path(outcome.Target))
		g.file(fmt.Sprintf("file after ensure %d", pass), target)
	}
	ok, detail = ProjectReferenceStatus(c.agent, project)
	g.line("detect after ensure: ok=%t detail=%s", ok, g.msg(detail))
}

func runGoldenApply(t *testing.T, g *goldenTranscript, c goldenCombo, s goldenScenario) {
	project, target, home := goldenEnvironment(t, c)
	g.home = home
	g.line("== %s / %s / apply uninstall", c.name, s.name)
	if text, exists := s.content(c, comboBlock(c)); exists {
		testkit.WriteFile(t, target, text)
	}
	goldenApplyUninstall(g, project.Paths, target)
}

func TestRulesProvidersGolden(t *testing.T) {
	g := &goldenTranscript{}
	for _, c := range goldenCombos {
		for _, s := range goldenScenarios() {
			t.Run(c.name+"/"+s.name, func(t *testing.T) {
				runGoldenScenario(t, g, c, s)
			})
			if c.project {
				continue
			}
			t.Run(c.name+"/"+s.name+"/apply-uninstall", func(t *testing.T) {
				runGoldenApply(t, g, c, s)
			})
		}
	}
	t.Run("cursor-project/override", func(t *testing.T) {
		c := goldenCombos[3]
		project, target, home := goldenEnvironment(t, c)
		g.home = home
		g.line("== %s / override", c.name)
		override := filepath.Join(filepath.Dir(target), "AGENTS.override.md")
		testkit.WriteFile(t, target, "# Main\n")
		testkit.WriteFile(t, override, "# Override\n\n@/nowhere/KANDER-AGENTS.md\n")
		ok, detail := ProjectReferenceStatus(c.agent, project)
		g.line("detect: ok=%t detail=%s", ok, g.msg(detail))
		outcome, err := EnsureProjectReference(c.agent, project)
		g.line("ensure: %s", g.outcome(outcome, err))
		g.file("main", target)
		g.file("override", override)
	})
	t.Run("codex-global/override/apply-uninstall", func(t *testing.T) {
		c := goldenCombos[4]
		project, target, home := goldenEnvironment(t, c)
		g.home = home
		g.line("== %s / override / apply uninstall", c.name)
		override := filepath.Join(filepath.Dir(target), "AGENTS.override.md")
		testkit.WriteFile(t, target, "# Main\n\n"+globalBlock(c.agent))
		testkit.WriteFile(t, override, "# Override\n\n@/nowhere/KANDER-AGENTS.md\n")
		goldenUninstall(g, project.Paths, target, override)
		goldenApplyUninstall(g, project.Paths, target, override)
	})
	t.Run("project-coverage-order", func(t *testing.T) {
		g.line("== project-coverage-order: %v", ProjectReferenceAgents(nil))
	})
	compareGolden(t, rulesGoldenFile, g.String())
}

type goldenLink struct {
	name  string
	build func(t *testing.T, paths config.InstallPaths, target, home string) []string
}

var goldenLinks = []goldenLink{
	{"symlink to other file", func(t *testing.T, _ config.InstallPaths, target, _ string) []string {
		other := filepath.Join(filepath.Dir(target), "other-rules.txt")
		testkit.WriteFile(t, other, "# Other\n")
		mustSymlink(t, other, target)
		return []string{target, other}
	}},
	{"symlink escaping the scope", func(t *testing.T, _ config.InstallPaths, target, home string) []string {
		outside := filepath.Join(home, "outside", "rules.md")
		testkit.WriteFile(t, outside, "# Outside\n")
		mustSymlink(t, outside, target)
		return []string{target, outside}
	}},
	{"symlink to the rules entry", func(t *testing.T, paths config.InstallPaths, target, _ string) []string {
		mustSymlink(t, RulesEntry(paths), target)
		return []string{target}
	}},
}

func TestRulesProvidersGoldenSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink scenarios need privileges on Windows")
	}
	g := &goldenTranscript{}
	for _, c := range goldenCombos {
		for _, link := range goldenLinks {
			t.Run(c.name+"/"+link.name, func(t *testing.T) {
				project, target, home := goldenEnvironment(t, c)
				g.home = home
				g.line("== %s / %s", c.name, link.name)
				files := link.build(t, project.Paths, target, home)
				if !c.project {
					goldenUninstall(g, project.Paths, files...)
					return
				}
				ok, detail := ProjectReferenceStatus(c.agent, project)
				g.line("detect: ok=%t detail=%s", ok, g.msg(detail))
				outcome, err := EnsureProjectReference(c.agent, project)
				g.line("ensure: %s", g.outcome(outcome, err))
				for _, file := range files[1:] {
					g.file("followed", file)
				}
			})
			if c.project {
				continue
			}
			t.Run(c.name+"/"+link.name+"/apply-uninstall", func(t *testing.T) {
				project, target, home := goldenEnvironment(t, c)
				g.home = home
				g.line("== %s / %s / apply uninstall", c.name, link.name)
				files := link.build(t, project.Paths, target, home)
				goldenApplyUninstall(g, project.Paths, files...)
			})
		}
	}
	compareGolden(t, rulesGoldenSymlinkFile, g.String())
}

func TestRulesProvidersGoldenIgnoresHostHomebrew(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Homebrew links are POSIX")
	}
	prefix, link := brewFixture(t, BrewFormulaBeta, "2.0.0-beta.4")
	oldBuiltin := builtinBrewPrefixes
	t.Cleanup(func() { builtinBrewPrefixes = oldBuiltin })
	builtinBrewPrefixes = []string{prefix}
	t.Setenv("HOMEBREW_PREFIX", "")
	found, ok := searchBrewKander()
	testassert.False(t, !ok || found.Link != link, "built-in prefix not recognized: got %+v, want %q", found, link)
	t.Setenv("PATH", filepath.Dir(link)+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOMEBREW_PREFIX", prefix)
	testassert.Eq(t, brewEntry(), link, "the fake prefix is not a Homebrew kander to the real lookup")

	idx := slices.IndexFunc(goldenCombos, func(c goldenCombo) bool { return !c.project })
	global := goldenCombos[idx]
	project, target, home := goldenEnvironment(t, global)
	g := &goldenTranscript{home: home}
	testkit.WriteFile(t, target, globalBlock(global.agent))
	goldenApplyUninstall(g, project.Paths, target)
	got := g.String()
	for _, leak := range []string{filepath.ToSlash(prefix), config.Text("install.uninstall_binary_brew", BrewFormulaBeta)} {
		testassert.NotContains(t, got, leak, "apply uninstall transcript leaks the host Homebrew kander %q", leak)
	}
}

func compareGolden(t *testing.T, name, got string) {
	t.Helper()
	if os.Getenv("KANDER_UPDATE_GOLDEN") != "" {
		testkit.WriteFile(t, name, got)
		return
	}
	wantText := strings.ReplaceAll(testkit.ReadFile(t, name), "\r\n", "\n")
	if got == wantText {
		return
	}
	gotLines, wantLines := strings.Split(got, "\n"), strings.Split(wantText, "\n")
	for i := range max(len(gotLines), len(wantLines)) {
		var a, b string
		if i < len(gotLines) {
			a = gotLines[i]
		}
		if i < len(wantLines) {
			b = wantLines[i]
		}
		testassert.Eq(t, a, b, "%s differs at line %d:\n got: %s\nwant: %s", name, i+1, a, b)
	}
}

func TestReferenceStylesMatchTheConfigNames(t *testing.T) {
	var names []string
	for _, style := range referenceStyles {
		names = append(names, style.Name())
	}
	want := slices.Clone(config.RulesIntegrations())
	slices.Sort(names)
	slices.Sort(want)
	testassert.DeepEq(t, names, want, "styles vs config")
	testassert.Len(t, slices.Compact(slices.Clone(names)), len(names), "duplicate style names")
}

func TestEveryEmbeddedAgentGetsItsDeclaredStyle(t *testing.T) {
	for _, agent := range config.ExecutionAgents {
		spec, _ := config.RulesSpec(agent)
		testassert.CheckEq(t, referenceStyleFor(agent).Name(), spec.Integration, "%s style", agent)
	}
}

func TestProvidersOfTheBuiltInCombinations(t *testing.T) {
	for _, tt := range []struct {
		agent, target, style, format string
	}{
		{"claude", "CLAUDE.md", "claude-import", "markdown"},
		{"cursor", "kander.mdc", "markdown-reference", "mdc-rule"},
		{"cursor", "AGENTS.md", "markdown-reference", "markdown"},
		{"codex", "AGENTS.md", "markdown-reference", "markdown"},
	} {
		testassert.CheckEq(t, referenceStyleFor(tt.agent).Name(), tt.style, "%s style", tt.agent)
		testassert.CheckEq(t, fileFormatFor(filepath.Join("dir", tt.target)).Name(), tt.format, "%s format", tt.target)
	}
	testassert.CheckEq(t, referenceStyleFor("no-such-agent").Name(), "markdown-reference", "unknown agent style")
}

func TestFileFormatIsSelectedByExtensionOnly(t *testing.T) {
	for target, want := range map[string]string{
		"kander.mdc":      "mdc-rule",
		"KANDER.MDC":      "mdc-rule",
		"AGENTS.md":       "markdown",
		"rules.mdc.bak":   "markdown",
		"mdc":             "markdown",
		"AGENTS.override": "markdown",
	} {
		testassert.CheckEq(t, fileFormatFor(target).Name(), want, "fileFormatFor(%q)", target)
	}
}

func TestReferenceStyleBehaviors(t *testing.T) {
	claude, markdown := referenceStyleFor("claude"), referenceStyleFor("codex")
	testassert.CheckEq(t, claude.Block("~/e/KANDER-AGENTS.md"), "@~/e/KANDER-AGENTS.md\n", "claude block")
	testassert.CheckFalse(t, !claude.ProjectWriteFirst() || markdown.ProjectWriteFirst(), "only claude-import writes first in project scope")
	testassert.CheckFalse(t, !claude.ProjectSymlinkMayDiffer() || markdown.ProjectSymlinkMayDiffer(), "only claude-import may read a project symlink that does not point at the entry")
	for _, tt := range []struct {
		line         string
		claude, bare bool
	}{
		{"@~/.agents/kander/KANDER-AGENTS.md", true, false},
		{"~/.agents/kander/KANDER-AGENTS.md", false, true},
		{"`~/.agents/kander/KANDER-AGENTS.md`", false, true},
		{"@KANDER-AGENTS.md", false, false},
		{"read ~/.agents/kander/KANDER-AGENTS.md", false, false},
	} {
		testassert.CheckEq(t, testassert.OkOf(claude.LoadCommand(tt.line)), tt.claude, "claude LoadCommand(%q)", tt.line)
		testassert.CheckEq(t, testassert.OkOf(markdown.LoadCommand(tt.line)), tt.bare, "markdown LoadCommand(%q)", tt.line)
		testassert.CheckEq(t, testassert.OkOf(loadCommandToken(tt.line)), tt.claude || tt.bare, "loadCommandToken(%q)", tt.line)
	}
}

func TestFileFormatBehaviors(t *testing.T) {
	plain, mdc := fileFormatFor("AGENTS.md"), fileFormatFor("kander.mdc")
	state, _ := plain.Inspect("---\nglobs: x\n---\n")
	testassert.CheckFalse(t, state != formatReady || plain.Prefix() != "" || plain.SymlinkRefusal() != "" || plain.OnlyKander("x"), "markdown accepts any text, adds nothing, allows symlinks and owns no content")
	for _, tt := range []struct {
		text  string
		state formatState
		key   string
	}{
		{"# rules\n", formatMissingPrefix, "menu.mdc_rule_missing_frontmatter"},
		{"---\nalwaysApply: true\n---\n", formatReady, ""},
		{"---\nglobs: x\n---\n", formatForeign, "menu.mdc_rule_not_always_applied"},
	} {
		state, key := mdc.Inspect(tt.text)
		testassert.CheckFalse(t, state != tt.state || key != tt.key, "Inspect(%q)=%v,%q", tt.text, state, key)
	}
	testassert.CheckFalse(t, mdc.Prefix() != alwaysApplyFrontmatter || mdc.SymlinkRefusal() == "", "mdc adds alwaysApply frontmatter and refuses symlinks")
	testassert.CheckFalse(t, !mdc.OnlyKander("---\nalwaysApply: true\n---") || mdc.OnlyKander("---\nalwaysApply: true\n---\n\nKeep me."), "mdc owns only the frontmatter Kander wrote")
}

func subdirRuleNames() []string {
	var names []string
	for _, name := range rules.Names() {
		if strings.Contains(name, "/") {
			names = append(names, name)
		}
	}
	return names
}

func readStateFiles(t *testing.T, rulesDir string) map[string]string {
	t.Helper()
	return testkit.ReadJSON[rulesState](t, filepath.Join(rulesDir, stateFileName)).Files
}

func TestPerformInstallsTemplatesAndSnippets(t *testing.T) {
	home := setupInstallHome(t)
	mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
	rulesDir := filepath.Join(home, ".agents", "kander")
	files := readStateFiles(t, rulesDir)
	for _, name := range []string{"templates/prompt/head.md", "snippets/README.md"} {
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(rulesDir, filepath.FromSlash(name)))), "%s not installed", name)
		want, err := rules.Hash(name)
		testassert.Eq(t, files[name], testassert.Must(t, want, err), "state key %s", name)
	}
}

func TestInspectRulesReportsSubdirFilesMissingOnOldInstall(t *testing.T) {
	paths := config.InstallPaths{RulesDir: t.TempDir()}
	state := rulesState{Files: map[string]string{}}
	for _, name := range rules.Names() {
		if strings.Contains(name, "/") {
			continue
		}
		data := []byte(mustRuleFile(t, name))
		testassert.NoErr(t, os.WriteFile(filepath.Join(paths.RulesDir, name), data, 0o600))
		state.Files[name] = fileHash(data)
	}
	testassert.NoErr(t, saveRulesState(paths, state))
	report := mustInspectRules(t, paths)
	testassert.DeepEq(t, report.Missing, subdirRuleNames(), "missing")
	testassert.False(t, len(report.Outdated) != 0 || len(report.Modified) != 0, "old files reclassified: %+v", report)
	testassert.DeepEq(t, mustRepairRules(t, paths).Rewritten, subdirRuleNames(), "rewritten")
	after := mustInspectRules(t, paths)
	testassert.Eq(t, len(after.Missing)+len(after.Outdated)+len(after.Modified), 0, "after repair: %+v", after)
	files := readStateFiles(t, paths.RulesDir)
	for _, name := range subdirRuleNames() {
		want, err := rules.Hash(name)
		testassert.Eq(t, files[name], testassert.Must(t, want, err), "state not stamped for %s", name)
	}
}

func TestReplaceModifiedTemplateBacksUpAndConverges(t *testing.T) {
	_, paths := installRules(t)
	edited := modifiedRule(t, paths, "templates/prompt/head.md", "local template\n")
	testassert.Len(t, mustRepairRules(t, paths).Rewritten, 0, "repair touched the modified template")
	result := mustReplaceModified(t, paths, "templates/prompt/head.md")
	testassert.Len(t, result.Failed, 0)
	testassert.Len(t, result.Replaced, 1)
	testassert.Eq(t, testkit.ReadFile(t, result.Replaced[0].Backup), "local template\n", "backup")
	testassert.Eq(t, filepath.Dir(result.Replaced[0].Backup), filepath.Dir(edited), "backup must sit next to the file")
	testassert.Eq(t, testkit.ReadFile(t, edited), mustRuleFile(t, "templates/prompt/head.md"), "template not restored")
	testassert.Len(t, mustInspectRules(t, paths).Modified, 0, "after replace")
}

func installRules(t *testing.T) (string, config.InstallPaths) {
	t.Helper()
	home := setupInstallHome(t)
	mustPerform(t, Request{CopyBinary: true, Source: stubBinary(t)})
	return home, mustGlobalPaths(t)
}

func modifiedRule(t *testing.T, paths config.InstallPaths, name, content string) string {
	t.Helper()
	path := filepath.Join(paths.RulesDir, filepath.FromSlash(name))
	testkit.WriteFile(t, path, content)
	report := mustInspectRules(t, paths)
	testassert.True(t, slices.Contains(report.Modified, name), "%s not reported modified: %+v", name, report)
	return path
}

func TestReplaceModifiedRulesBacksUpAndConverges(t *testing.T) {
	_, paths := installRules(t)
	edited := modifiedRule(t, paths, "KANDER-CODE-RULES.md", "edited locally\n")

	result := mustReplaceModified(t, paths, "KANDER-CODE-RULES.md")
	testassert.Len(t, result.Failed, 0)
	testassert.False(t, len(result.Replaced) != 1 || result.Replaced[0].Name != "KANDER-CODE-RULES.md", "replaced=%+v", result.Replaced)
	backup := result.Replaced[0].Backup
	testassert.True(t, strings.HasPrefix(filepath.Base(backup), "KANDER-CODE-RULES.md.backup-"), "unexpected backup name %q", backup)
	testassert.Eq(t, testkit.ReadFile(t, backup), "edited locally\n", "backup content mismatch")
	testassert.Eq(t, testkit.ReadFile(t, edited), mustRuleFile(t, "KANDER-CODE-RULES.md"), "modified file was not replaced with the embedded copy")
	report := mustInspectRules(t, paths)
	testassert.Eq(t, len(report.Missing)+len(report.Outdated)+len(report.Modified), 0, "rules not converged after replace: %+v", report)
}

func TestReplaceModifiedRulesBacksUpWithoutOverwriting(t *testing.T) {
	_, paths := installRules(t)
	modifiedRule(t, paths, "KANDER-CODE-RULES.md", "first edit\n")
	first := mustReplaceModified(t, paths, "KANDER-CODE-RULES.md")
	modifiedRule(t, paths, "KANDER-CODE-RULES.md", "second edit\n")
	second := mustReplaceModified(t, paths, "KANDER-CODE-RULES.md")
	testassert.False(t, len(first.Replaced) != 1 || len(second.Replaced) != 1, "replaced=%+v %+v", first.Replaced, second.Replaced)
	older, newer := first.Replaced[0].Backup, second.Replaced[0].Backup
	testassert.NotEq(t, older, newer, "second backup reused %q", older)
	testassert.Eq(t, testkit.ReadFile(t, older), "first edit\n", "earlier backup was overwritten")
	testassert.Eq(t, testkit.ReadFile(t, newer), "second edit\n", "new backup content mismatch")
}

func TestReplaceModifiedRulesKeepsFailingFileUnconverged(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink requires privileges on Windows")
	}
	_, paths := installRules(t)
	modifiedRule(t, paths, "KANDER-CODE-RULES.md", "edited locally\n")
	linkTarget := filepath.Join(t.TempDir(), "managed-rules.md")
	testkit.WriteFile(t, linkTarget, "user managed\n")
	link := filepath.Join(paths.RulesDir, "KANDER-BASE-RULES.md")
	testassert.NoErr(t, os.Remove(link))
	symlinkOrSkip(t, linkTarget, link)
	testassert.True(t, slices.Contains(mustInspectRules(t, paths).Modified, "KANDER-BASE-RULES.md"), "linked file not reported modified")

	result := mustReplaceModified(t, paths, "KANDER-CODE-RULES.md", "KANDER-BASE-RULES.md")
	testassert.False(t, len(result.Replaced) != 1 || result.Replaced[0].Name != "KANDER-CODE-RULES.md", "replaced=%+v", result.Replaced)
	testassert.False(t, len(result.Failed) != 1 || result.Failed[0].Name != "KANDER-BASE-RULES.md", "failed=%+v", result.Failed)
	testassert.Err(t, result.Failed[0].Err, "failure carries no reason")
	testassert.Eq(t, testkit.ReadFile(t, link), "user managed\n", "link target changed")
	report := mustInspectRules(t, paths)
	testassert.True(t, slices.Contains(report.Modified, "KANDER-BASE-RULES.md"), "failed file wrongly converged: %+v", report)
	testassert.False(t, slices.Contains(report.Modified, "KANDER-CODE-RULES.md"), "replaced file still modified: %+v", report)
}

func TestReplaceModifiedRulesReportsMissingFile(t *testing.T) {
	_, paths := installRules(t)
	modifiedRule(t, paths, "KANDER-CODE-RULES.md", "edited locally\n")
	testassert.NoErr(t, os.Remove(filepath.Join(paths.RulesDir, "KANDER-CODE-RULES.md")))
	result := mustReplaceModified(t, paths, "KANDER-CODE-RULES.md")
	testassert.Len(t, result.Replaced, 0)
	testassert.False(t, len(result.Failed) != 1 || result.Failed[0].Name != "KANDER-CODE-RULES.md", "failed=%+v", result.Failed)
}

func TestUpgradeRemovesOnlyUnchangedRetiredRules(t *testing.T) {
	paths := config.InstallPaths{RulesDir: t.TempDir()}
	state := rulesState{Files: map[string]string{}}
	old := []string{"KANDER-TASK-GROUP-RULES.md", "snippets/commands/README.md", "snippets/commands/coordinator.md", "snippets/orchestrate-sessions.md", "templates/prompt/orchestrate.md"}
	for _, name := range old {
		testkit.WriteFile(t, filepath.Join(paths.RulesDir, name), "previous")
		state.Files[name] = fileHash([]byte("previous"))
	}
	edited := "snippets/commands/dispatch.md"
	state.Files[edited] = fileHash([]byte("previous"))
	testkit.WriteFile(t, filepath.Join(paths.RulesDir, edited), "user edit")
	custom := "templates/prompt/local.md"
	testkit.WriteFile(t, filepath.Join(paths.RulesDir, custom), "custom")
	state.Files[custom] = fileHash([]byte("custom"))
	testassert.NoErr(t, saveRulesState(paths, state))
	repair, err := RepairRules(paths)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, repair.Removed, old)
	files := readStateFiles(t, paths.RulesDir)
	for _, name := range old {
		_, err := os.Stat(filepath.Join(paths.RulesDir, name))
		testassert.True(t, os.IsNotExist(err), name)
		testassert.NoKey(t, files, name)
	}
	testassert.NoKey(t, files, edited)
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(paths.RulesDir, edited)), "user edit")
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(paths.RulesDir, custom)), "custom")
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(paths.RulesDir, "snippets/commands/INDEX.md")), mustRuleFile(t, "snippets/commands/INDEX.md"))
	repair, err = RepairRules(paths)
	testassert.NoErr(t, err)
	testassert.False(t, repair.StateChanged)
}

func TestUpgradeKeepsUnmanagedAndReplacedRetiredPaths(t *testing.T) {
	for _, kind := range []string{"unmanaged", "directory", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			paths := config.InstallPaths{RulesDir: t.TempDir()}
			name := "snippets/commands/coordinator.md"
			path := filepath.Join(paths.RulesDir, name)
			other := filepath.Join(t.TempDir(), "original")
			testkit.WriteFile(t, other, "official")
			if kind != "unmanaged" {
				testassert.NoErr(t, saveRulesState(paths, rulesState{Files: map[string]string{name: fileHash([]byte("official"))}}))
			}
			switch kind {
			case "directory":
				testassert.NoErr(t, os.MkdirAll(path, 0o755))
			case "symlink":
				symlinkOrSkip(t, other, path)
			case "unmanaged":
				testkit.WriteFile(t, path, "official")
			}
			result, err := RepairRules(paths)
			testassert.NoErr(t, err)
			testassert.Eq(t, len(result.Removed), 0)
			info, err := os.Lstat(path)
			testassert.NoErr(t, err)
			switch kind {
			case "directory":
				testassert.True(t, info.IsDir())
			case "symlink":
				assertSymlink(t, path)
			case "unmanaged":
				testassert.Eq(t, testkit.ReadFile(t, path), "official")
			}
			testassert.Eq(t, testkit.ReadFile(t, other), "official")
			testassert.NoKey(t, readStateFiles(t, paths.RulesDir), name)
		})
	}
}

func TestUpgradeRemovesUnstampedOfficialRetiredRuleAndKeepsUserFile(t *testing.T) {
	for _, name := range retiredRuleNames {
		testassert.True(t, len(retiredOfficialHashes[name]) > 0, "retiredOfficialHashes missing %s", name)
	}
	testassert.True(t, isPreviousOfficial("KANDER-TASK-GROUP-RULES.md", "1365846d0bcc29f0802d35ba3314804e249dfe9db5269e4941c4b8c699374943"))
	testassert.True(t, isPreviousOfficial("snippets/commands/orchestrate.md", "6a054139a19665b79f1b03dfd3d86bd8e7519fba86fb03c65abed5678f132dc3"))

	for _, name := range []string{"snippets/commands/policy.md", "snippets/commands/events.md"} {
		testassert.True(t, slices.Contains(retiredRuleNames, name))
	}

	paths := config.InstallPaths{RulesDir: t.TempDir()}
	name := "templates/prompt/dispatch-bound.md"
	officialContent := "This card uses durable dispatch receipts. Follow the dispatch-specific move/update instructions in this message."
	retiredPath := filepath.Join(paths.RulesDir, name)
	editedPath := filepath.Join(paths.RulesDir, "snippets/commands/orchestrate.md")
	testkit.WriteFile(t, retiredPath, officialContent)
	testkit.WriteFile(t, editedPath, "user edited orchestrate guide")

	repair, err := RepairRules(paths)
	testassert.NoErr(t, err)
	testassert.True(t, slices.Contains(repair.Removed, name), "removed=%v", repair.Removed)
	_, err = os.Stat(retiredPath)
	testassert.True(t, os.IsNotExist(err), "unstamped official retired rule must be removed")
	testassert.Eq(t, testkit.ReadFile(t, editedPath), "user edited orchestrate guide")
}

func TestLegacyProjectAndUninstallHandleRetiredOfficialRules(t *testing.T) {
	dir := t.TempDir()
	name := "templates/prompt/dispatch-bound.md"
	officialContent := "This card uses durable dispatch receipts. Follow the dispatch-specific move/update instructions in this message."

	officialPath := filepath.Join(dir, name)
	editedPath := filepath.Join(dir, "snippets/commands/coordinator.md")
	testkit.WriteFile(t, officialPath, officialContent)
	testkit.WriteFile(t, editedPath, "edited by user")
	testassert.NoErr(t, saveRulesState(config.InstallPaths{RulesDir: dir}, rulesState{Files: map[string]string{
		"snippets/commands/coordinator.md": fileHash([]byte("other-stamped-digest")),
	}}))

	_, okOfficial := releasedRule(name, officialPath)
	testassert.True(t, okOfficial)
	_, okEdited := releasedRule("snippets/commands/coordinator.md", editedPath)
	testassert.False(t, okEdited)

	items, _ := planRulesDirRemoval(dir)
	actions := map[string]UninstallAction{}
	for _, item := range items {
		actions[item.Path] = item.Action
	}
	testassert.Eq(t, actions[officialPath], UninstallRemove)
	testassert.Eq(t, actions[editedPath], UninstallKeep)
}

func TestLegacyProjectCleanupKeepsRuleModifiedAfterPlan(t *testing.T) {
	projectRoot := t.TempDir()
	rulesDir := filepath.Join(projectRoot, ".kander", "rules")
	name := "templates/prompt/dispatch-bound.md"
	officialContent := "This card uses durable dispatch receipts. Follow the dispatch-specific move/update instructions in this message."
	retiredPath := filepath.Join(rulesDir, name)
	testkit.WriteFile(t, retiredPath, officialContent)

	plan := InspectLegacyProjectInstall(projectRoot)
	var found bool
	for _, item := range plan.Items {
		if item.Path == retiredPath {
			testassert.Eq(t, item.Action, UninstallRemove)
			testassert.True(t, item.verifiedDigest != "")
			found = true
		}
	}
	testassert.True(t, found)

	testkit.WriteFile(t, retiredPath, "user saved edit during binary probe")

	repair, err := RepairLegacyProjectInstall(plan)
	testassert.NoErr(t, err)
	testassert.False(t, slices.Contains(repair.Removed, retiredPath))
	testassert.Eq(t, testkit.ReadFile(t, retiredPath), "user saved edit during binary probe")
	var kept bool
	for _, item := range repair.Kept {
		if item.Path == retiredPath && item.Action == UninstallKeep {
			kept = true
		}
	}
	testassert.True(t, kept)
}

func TestUninstallKeepsRetiredRuleModifiedAfterPlan(t *testing.T) {
	dir := t.TempDir()
	name := "templates/prompt/dispatch-bound.md"
	officialContent := "This card uses durable dispatch receipts. Follow the dispatch-specific move/update instructions in this message."
	retiredPath := filepath.Join(dir, name)
	testkit.WriteFile(t, retiredPath, officialContent)

	items, _ := planRulesDirRemoval(dir)
	var planned []UninstallItem
	for _, item := range items {
		if item.Path == retiredPath {
			testassert.Eq(t, item.Action, UninstallRemove)
			testassert.True(t, item.verifiedDigest != "")
			planned = append(planned, item)
		}
	}
	testassert.Len(t, planned, 1)

	testkit.WriteFile(t, retiredPath, "user saved edit before confirming uninstall")

	var out strings.Builder
	applied, err := applyUninstallItems(planned, &out)
	testassert.NoErr(t, err)
	testassert.Eq(t, applied.removedRules, 0)
	testassert.Len(t, applied.changed, 0)
	testassert.Len(t, applied.kept, 1)
	testassert.Eq(t, applied.kept[0].Path, retiredPath)
	testassert.Eq(t, applied.kept[0].Action, UninstallKeep)
	testassert.Eq(t, applied.kept[0].Reason, config.Text("install.uninstall_not_kander_file"))
	testassert.Eq(t, testkit.ReadFile(t, retiredPath), "user saved edit before confirming uninstall")
}
