package next

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/rules"
)

var markdownHeadingPattern = regexp.MustCompile(`^(?:#{2,6}\s+(.+?)\s*|\*\*(.+?)\*\*\s*|- ([A-Z][^:\n]{2,60}):.*)$`)

func extractMarkdownHeadings(data []byte) map[string]bool {
	headings := map[string]bool{}
	fenced := false
	for line := range strings.SplitSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		match := markdownHeadingPattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		title := match[1]
		if title == "" {
			title = match[2]
		}
		if title == "" {
			title = match[3]
		}
		headings[strings.TrimSpace(title)] = true
	}
	return headings
}

func TestNextReadTargetsExistInEmbeddedRules(t *testing.T) {
	targets := AllReadTargets()
	if len(targets) == 0 {
		t.Fatal("AllReadTargets returned no entries")
	}

	headingCache := map[string]map[string]bool{}
	for _, target := range targets {
		if target.File == "" {
			t.Fatalf("read target has empty file: %+v", target)
		}
		if target.Section == "" {
			t.Fatalf("read target %s has empty section", target.File)
		}
		headings, ok := headingCache[target.File]
		if !ok {
			data, err := rules.File(target.File)
			if err != nil {
				t.Fatalf("embedded rule file %q missing: %v", target.File, err)
			}
			headings = extractMarkdownHeadings(data)
			headingCache[target.File] = headings
		}
		if !headings[target.Section] {
			t.Errorf("embedded rule file %q has no heading %q", target.File, target.Section)
		}
	}

	localePattern := regexp.MustCompile(`(?:KANDER-[A-Z-]+\.md|(?:snippets|templates|leader)/[A-Za-z0-9_./-]+\.md)`)
	for _, lang := range []string{"en", "ja", "zh-CN"} {
		path := filepath.Join("..", "i18n", "locales", "next", lang+".json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read locale %s: %v", path, err)
		}
		for _, ref := range localePattern.FindAllString(string(data), -1) {
			if _, err := rules.File(ref); err != nil {
				t.Errorf("locale %s references missing embedded rule %q: %v", path, ref, err)
			}
		}
	}
}

func TestAllReadTargetsAreProducedByDerive(t *testing.T) {
	produced := map[ReadTarget]bool{}
	for _, tc := range deriveCases() {
		res := Derive(tc.snap)
		if res.Read != nil {
			produced[*res.Read] = true
		}
	}
	for _, target := range AllReadTargets() {
		if !produced[target] {
			t.Errorf("AllReadTargets entry %+v is never produced by any Derive test case", target)
		}
	}
}

func TestRemovedStandaloneBudgetFilesAreNamedByNext(t *testing.T) {
	stripSection := func(name string) string {
		file, _, _ := strings.Cut(name, "#")
		return file
	}

	baselineReviewed := []string{
		"KANDER-AGENTS.md", "KANDER-BASE-RULES.md", "KANDER-LOADING-RULES.md",
		"snippets/commands/README.md", "KANDER-CODE-RULES.md", "KANDER-GIT-RULES.md",
		"KANDER-COLLABORATION-RULES.md", "KANDER-KANBAN-RULES.md", "KANDER-REVIEW-RULES.md",
		"KANDER-REPORTING-RULES.md", "snippets/review-evidence-gate.md", "snippets/git-sync.md",
		"snippets/git-integrate.md",
		"snippets/commands/show.md", "snippets/commands/update.md", "snippets/commands/move.md",
		"snippets/commands/check.md", "snippets/commands/residual.md", "snippets/commands/deliver.md",
		"snippets/commands/review.md",
		"KANDER-TASK-INTAKE-RULES.md", "KANDER-TASK-GROUP-RULES.md", "snippets/card-content.md",
		"snippets/execute-single.md", "snippets/review-run.md", "snippets/review-batches.md",
		"snippets/fix-round.md",
	}
	baselineWithoutReview := []string{
		"KANDER-AGENTS.md", "KANDER-BASE-RULES.md", "KANDER-LOADING-RULES.md",
		"snippets/commands/README.md", "KANDER-CODE-RULES.md", "KANDER-GIT-RULES.md",
		"KANDER-COLLABORATION-RULES.md", "KANDER-KANBAN-RULES.md", "KANDER-REVIEW-RULES.md",
		"KANDER-REPORTING-RULES.md", "snippets/git-sync.md", "snippets/git-integrate.md",
		"snippets/commands/show.md", "snippets/commands/update.md", "snippets/commands/move.md",
		"snippets/commands/check.md", "snippets/commands/residual.md", "snippets/commands/deliver.md",
		"snippets/card-content.md", "snippets/execute-single.md",
		"snippets/review-not-applicable.md#Standalone Cards",
	}

	currentBase := []string{
		"KANDER-AGENTS.md", "KANDER-BASE-RULES.md", "KANDER-LOADING-RULES.md",
		"snippets/commands/README.md", "snippets/commands/next.md",
		"snippets/commands/show.md", "snippets/commands/update.md", "snippets/commands/check.md",
		"KANDER-CODE-RULES.md", "KANDER-GIT-RULES.md", "KANDER-COLLABORATION-RULES.md",
		"KANDER-KANBAN-RULES.md", "snippets/git-sync.md",
		"snippets/card-content.md", "snippets/execute-single.md",
	}
	currentReviewed := append(slices.Clone(currentBase), "KANDER-REVIEW-RULES.md", "snippets/review-run.md")
	currentWithoutReview := append(slices.Clone(currentBase), "snippets/review-not-applicable.md#Standalone Cards")

	budgetSrc, err := os.ReadFile(filepath.Join("..", "..", "rules", "reading_budget_test.go"))
	if err != nil {
		t.Fatalf("read reading_budget_test.go: %v", err)
	}
	srcText := string(budgetSrc)
	for _, mustContain := range []string{
		`standaloneBase := join(every, contracts("next", "show", "update", "check")`,
		`{"reviewed card", 150_000, join(standaloneBase, []string{`,
		`{"card without review", 100_000, join(standaloneBase, []string{`,
	} {
		if !strings.Contains(srcText, mustContain) {
			t.Fatalf("reading_budget_test.go drifted from reachability check; missing %q", mustContain)
		}
	}

	namedFiles := map[string]bool{}
	for _, target := range AllReadTargets() {
		namedFiles[target.File] = true
	}

	checkRemoved := func(roleName string, baseline, current []string) {
		t.Helper()
		currentSet := map[string]bool{}
		for _, f := range current {
			currentSet[stripSection(f)] = true
		}
		removedCount := 0
		for _, f := range baseline {
			file := stripSection(f)
			if currentSet[file] {
				continue
			}
			removedCount++
			if !namedFiles[file] {
				t.Errorf("%s removed %q from required reading, but no kander next read target names it", roleName, file)
			}
		}
		if removedCount == 0 {
			t.Fatalf("%s recorded zero removed files relative to baseline", roleName)
		}
	}

	checkRemoved("reviewed card", baselineReviewed, currentReviewed)
	checkRemoved("card without review", baselineWithoutReview, currentWithoutReview)
}
