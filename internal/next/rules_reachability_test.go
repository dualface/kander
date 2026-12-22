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

func producedReadTargets() map[ReadTarget]bool {
	produced := map[ReadTarget]bool{}
	for _, tc := range append(deriveCases(), scheduledDeriveCases()...) {
		res := Derive(tc.snap)
		if res.Read != nil {
			produced[*res.Read] = true
		}
	}
	return produced
}

func TestAllReadTargetsAreProducedByDerive(t *testing.T) {
	produced := producedReadTargets()
	for _, target := range AllReadTargets() {
		if !produced[target] {
			t.Errorf("AllReadTargets entry %+v is never produced by any Derive test case", target)
		}
	}
}

func stripBudgetSection(name string) string {
	file, _, _ := strings.Cut(name, "#")
	return file
}

func unreachableRemovedBudgetFiles(baseline, current []string, reachableFiles map[string]bool) (removedCount int, missing []string) {
	for _, entry := range baseline {
		if slices.Contains(current, entry) {
			continue
		}
		removedCount++
		file := stripBudgetSection(entry)
		if !reachableFiles[file] {
			missing = append(missing, file)
		}
	}
	return removedCount, missing
}

func TestRemovedStandaloneBudgetFilesAreNamedByNext(t *testing.T) {
	baselineShared := []string{
		"KANDER-AGENTS.md", "KANDER-BASE-RULES.md", "KANDER-LOADING-RULES.md",
		"snippets/commands/next.md", "snippets/commands/show.md", "snippets/commands/update.md",
		"snippets/commands/check.md", "snippets/card-content.md#Large Task Documents",
		"snippets/card-content.md#Contract and Records", "snippets/card-content.md#Adverse Conditions",
		"snippets/commands/INDEX.md", "KANDER-CODE-RULES.md", "KANDER-GIT-RULES.md",
		"KANDER-COLLABORATION-RULES.md", "KANDER-KANBAN-RULES.md", "snippets/git-sync.md",
		"snippets/execute-single.md",
	}
	baselineReviewed := slices.Concat(baselineShared, []string{
		"snippets/card-content.md#Scope Content", "snippets/review-run.md#Before the First Run",
		"snippets/review-run.md#Incremental Re-Review",
		"snippets/review-run.md#task context and review context Templates",
		"KANDER-REVIEW-RULES.md", "snippets/review-batches.md#plan",
	})
	baselineWithoutReview := slices.Concat(baselineShared, []string{
		"KANDER-REVIEW-RULES.md#Review Stages", "snippets/review-not-applicable.md#Standalone Cards",
	})

	budgetsByName := map[string]rules.RoleReadingBudget{}
	for _, b := range rules.RoleReadingBudgets() {
		budgetsByName[b.Name] = b
	}
	reviewedBudget, ok := budgetsByName["reviewed card"]
	if !ok {
		t.Fatal("rules.RoleReadingBudgets missing reviewed card")
	}
	withoutReviewBudget, ok := budgetsByName["card without review"]
	if !ok {
		t.Fatal("rules.RoleReadingBudgets missing card without review")
	}

	reachableFiles := triggerFiles(t)
	for target := range producedReadTargets() {
		reachableFiles[target.File] = true
	}

	for _, check := range []struct {
		name     string
		baseline []string
		current  []string
	}{
		{"reviewed card", baselineReviewed, reviewedBudget.Files},
		{"card without review", baselineWithoutReview, withoutReviewBudget.Files},
	} {
		removedCount, missing := unreachableRemovedBudgetFiles(check.baseline, check.current, reachableFiles)
		if removedCount == 0 {
			t.Fatalf("%s recorded zero removed or narrowed files relative to baseline", check.name)
		}
		for _, file := range missing {
			t.Errorf("%s removed or narrowed %q from required reading, but neither a Derive read target nor a trigger of execute-core.md names it", check.name, file)
		}
	}

	_, missingUnnamed := unreachableRemovedBudgetFiles([]string{"snippets/git-sync.md"}, nil, reachableFiles)
	if !slices.Contains(missingUnnamed, "snippets/git-sync.md") {
		t.Fatalf("negative self-test failed: removing snippets/git-sync.md, which only Required Reading names, was not detected (missing=%v)", missingUnnamed)
	}
}

func triggerFiles(t *testing.T) map[string]bool {
	t.Helper()
	section, _, err := rules.Section("", "snippets/execute-core.md", "Triggers")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]bool{}
	for _, match := range regexp.MustCompile("`([^`#]+\\.md)(?:#([^`]+))?`").FindAllStringSubmatch(section, -1) {
		if match[2] != "" {
			if _, _, err := rules.Section("", match[1], match[2]); err != nil {
				t.Errorf("execute-core.md trigger: %v", err)
			}
		}
		files[match[1]] = true
	}
	return files
}
