package rules

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func requiredReading(t *testing.T, name string) int {
	t.Helper()
	name, section, partial := strings.Cut(name, "#")
	data, err := File(name)
	if err != nil {
		t.Fatal(err)
	}
	if partial {
		text, err := SectionText(string(data), section)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return len(text)
	}
	if strings.HasPrefix(name, "snippets/commands/") && name != "snippets/commands/INDEX.md" {
		before, _, found := strings.Cut(string(data), "\n## Output\n")
		if !found {
			t.Fatalf("%s has no Output section", name)
		}
		return len(before)
	}
	return len(data)
}

func TestContractsEndWithOutputAndRejections(t *testing.T) {
	for _, cmd := range contractCommands(t) {
		data, err := File("snippets/commands/" + cmd + ".md")
		if err != nil {
			t.Fatal(err)
		}
		var titles []string
		fenced := false
		for line := range strings.SplitSeq(string(data), "\n") {
			if strings.HasPrefix(line, "```") {
				fenced = !fenced
			}
			if !fenced && strings.HasPrefix(line, "## ") {
				titles = append(titles, line)
			}
		}
		if n := len(titles); n < 2 || titles[n-2] != "## Output" || titles[n-1] != "## Rejections" {
			t.Errorf("%s.md must end with Output and Rejections, the sections read on demand: %v", cmd, titles)
		}
	}
}

func TestRequiredReadingPerRoleStaysInBudget(t *testing.T) {
	for _, role := range RoleReadingBudgets() {
		total := 0
		for _, name := range role.Files {
			total += requiredReading(t, name)
		}
		t.Logf("%s: %d bytes in %d files, limit %d", role.Name, total, len(role.Files), role.Limit)
		if total > role.Limit {
			t.Errorf("%s must read %d bytes, limit %d: move text that only some cases need into a file with its own trigger", role.Name, total, role.Limit)
		}
	}
}

func TestExecuteCoreListsTheRequiredReadingOfTheBudgets(t *testing.T) {
	data, err := File("snippets/execute-core.md")
	if err != nil {
		t.Fatal(err)
	}
	section, err := SectionText(string(data), "Required Reading")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string][]string{}
	for _, row := range regexp.MustCompile("(?m)^\\| `([^`]+)` \\| [^|]+ \\| ([a-z ]+) \\|$").FindAllStringSubmatch(section, -1) {
		listed[row[2]] = append(listed[row[2]], row[1])
	}
	for budget, kind := range map[string]string{"reviewed card": "reviewed", "card without review": "no review"} {
		got := slices.Concat(listed["both"], listed[kind])
		slices.Sort(got)
		index := slices.IndexFunc(RoleReadingBudgets(), func(role RoleReadingBudget) bool { return role.Name == budget })
		want := slices.Sorted(slices.Values(RoleReadingBudgets()[index].Files))
		if !slices.Equal(got, want) {
			t.Errorf("%s: execute-core.md lists\n%v\nthe budget lists\n%v", budget, got, want)
		}
	}
	if rows := strings.Count(section, "\n| `"); rows != len(listed["both"])+len(listed["reviewed"])+len(listed["no review"]) {
		t.Errorf("a Required Reading row names no known card kind: %d rows, parsed %v", rows, listed)
	}
}

func TestStandaloneAndBaselineRoleListsStayConsistent(t *testing.T) {
	byName := map[string]RoleReadingBudget{}
	for _, role := range RoleReadingBudgets() {
		byName[role.Name] = role
	}

	for _, name := range []string{"reviewed card", "card without review"} {
		if !slices.Contains(byName[name].Files, "snippets/execute-core.md") {
			t.Errorf("%s must include snippets/execute-core.md, which replaces the contract of kander next", name)
		}
	}
	if slices.Contains(byName["reviewed card"].Files, "snippets/review-batches.md#plan") {
		t.Errorf("reviewed card must not include snippets/review-batches.md#plan, which kander review open replaces")
	}
	if !slices.Contains(byName["card without review"].Files, "KANDER-REVIEW-RULES.md#Review Stages") {
		t.Errorf("card without review must include KANDER-REVIEW-RULES.md#Review Stages")
	}
	reviewData, err := File("KANDER-REVIEW-RULES.md")
	if err != nil {
		t.Fatal(err)
	}
	_, stagesRest, ok := strings.Cut(string(reviewData), "\n## Review Stages\n")
	if !ok {
		t.Fatal("KANDER-REVIEW-RULES.md missing Review Stages section")
	}
	stagesBody, _, _ := strings.Cut(stagesRest, "\n## ")
	if !strings.Contains(stagesBody, "snippets/review-not-applicable.md#Standalone Cards") || !strings.Contains(stagesBody, "snippets/review-not-applicable.md#Manual Path") {
		t.Errorf("KANDER-REVIEW-RULES.md#Review Stages must direct standalone cards to #Standalone Cards and refusals to #Manual Path")
	}

	baselineCreator := []string{
		"KANDER-AGENTS.md", "KANDER-BASE-RULES.md", "KANDER-LOADING-RULES.md",
		"snippets/commands/new.md", "snippets/commands/update.md", "snippets/commands/show.md",
		"snippets/commands/list.md", "snippets/commands/pick.md", "snippets/commands/start.md",
		"snippets/commands/INDEX.md", "KANDER-COLLABORATION-RULES.md", "KANDER-TASK-INTAKE-RULES.md",
		"snippets/scheduled-execution.md",
		"KANDER-KANBAN-RULES.md", "snippets/card-content.md", "snippets/card-assessment.md",
	}
	for _, f := range baselineCreator {
		if !slices.Contains(byName["standalone card creator and starter"].Files, f) {
			t.Errorf("standalone card creator and starter lost baseline file %s", f)
		}
	}

}
