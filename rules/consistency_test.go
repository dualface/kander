package rules

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var (
	sectionReference  = regexp.MustCompile("`(KANDER-[A-Z-]+\\.md)`((?:,? ?(?:and |or )?\"[^\"]+\")+)")
	bareRuleReference = regexp.MustCompile(`KANDER-[A-Z-]+\.md`)
	hashReference     = regexp.MustCompile("`((?:KANDER-[A-Z-]+\\.md|(?:snippets|templates|leader)/[A-Za-z0-9_./-]+\\.md))#([^`\n]+)`")
	markdownLink      = regexp.MustCompile(`\[[^\]]+\]\(([^)\s]+)\)`)
	quotedName        = regexp.MustCompile(`"([^"]+)"`)
	pathReference     = regexp.MustCompile(`(?:snippets|templates|leader)/[A-Za-z0-9_./-]+\.md`)
	pathSection       = regexp.MustCompile("`?((?:snippets|templates|leader)/[A-Za-z0-9_./-]+\\.md)`?((?:,? ?(?:and |or )?\"[^\"]+\")+)")
	headingLine       = regexp.MustCompile(`(?m)^(?:#{1,6}\s+(.+?)\s*|\*\*(.+?)\*\*\s*|- ([A-Z][^:\n]{2,60}):.*)$`)
	slugStrip         = regexp.MustCompile(`[^a-z0-9 -]+`)
)

func headingSlug(title string) string {
	s := strings.ToLower(strings.TrimSpace(title))
	s = strings.ReplaceAll(s, "`", "")
	s = slugStrip.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), "-")
	return s
}

func headings(t *testing.T, name string) map[string]bool {
	t.Helper()
	data, err := File(name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	out := map[string]bool{}
	for _, match := range headingLine.FindAllStringSubmatch(string(data), -1) {
		title := match[1]
		if title == "" {
			title = match[2]
		}
		if title == "" {
			title = match[3]
		}
		trimmed := strings.TrimSpace(title)
		out[trimmed] = true
		if slug := headingSlug(trimmed); slug != "" {
			out["#"+slug] = true
		}
	}
	return out
}

func brokenReferences(t *testing.T, files map[string]string) []string {
	t.Helper()
	exists := map[string]bool{}
	for _, name := range Names() {
		exists[name] = true
	}
	headingCache := map[string]map[string]bool{}
	loadHeadings := func(target string) map[string]bool {
		if headingCache[target] == nil {
			headingCache[target] = headings(t, target)
		}
		return headingCache[target]
	}
	var broken []string
	for name, text := range files {
		for _, target := range bareRuleReference.FindAllString(text, -1) {
			if !exists[target] {
				broken = append(broken, fmt.Sprintf("%s: references missing rule file %s", name, target))
			}
		}
		for _, match := range sectionReference.FindAllStringSubmatch(text, -1) {
			target := match[1]
			if !exists[target] {
				broken = append(broken, fmt.Sprintf("%s: references missing file %s", name, target))
				continue
			}
			h := loadHeadings(target)
			for _, quoted := range quotedName.FindAllStringSubmatch(match[2], -1) {
				if !h[quoted[1]] {
					broken = append(broken, fmt.Sprintf("%s: references %s %q, no such section", name, target, quoted[1]))
				}
			}
		}
		for _, match := range hashReference.FindAllStringSubmatch(text, -1) {
			target, fragment := match[1], strings.TrimSpace(match[2])
			if !exists[target] {
				broken = append(broken, fmt.Sprintf("%s: references missing file %s#%s", name, target, fragment))
				continue
			}
			h := loadHeadings(target)
			if !h[fragment] && !h["#"+headingSlug(fragment)] {
				broken = append(broken, fmt.Sprintf("%s: references %s#%s, no such section", name, target, fragment))
			}
		}
		for _, match := range markdownLink.FindAllStringSubmatch(text, -1) {
			raw := match[1]
			if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "kander-server:") || strings.HasPrefix(raw, "file://") {
				continue
			}
			relPath, fragment, hasFrag := strings.Cut(raw, "#")
			target := name
			if relPath != "" {
				if !strings.HasSuffix(relPath, ".md") {
					continue
				}
				target = path.Clean(path.Join(path.Dir(name), relPath))
				if !exists[target] {
					broken = append(broken, fmt.Sprintf("%s: link targets missing file %s", name, raw))
					continue
				}
			}
			if hasFrag && fragment != "" {
				h := loadHeadings(target)
				if !h["#"+strings.ToLower(fragment)] && !h[fragment] {
					broken = append(broken, fmt.Sprintf("%s: link %s references missing heading #%s", name, raw, fragment))
				}
			}
		}
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, "(pending)") {
				continue
			}
			for _, ref := range pathReference.FindAllString(line, -1) {
				if !exists[ref] {
					broken = append(broken, fmt.Sprintf("%s: references missing path %s", name, ref))
				}
			}
		}
		for _, match := range pathSection.FindAllStringSubmatch(text, -1) {
			target := match[1]
			if !exists[target] {
				continue
			}
			h := loadHeadings(target)
			for _, quoted := range quotedName.FindAllStringSubmatch(match[2], -1) {
				if !h[quoted[1]] {
					broken = append(broken, fmt.Sprintf("%s: references %s %q, no such section", name, target, quoted[1]))
				}
			}
		}
	}
	sort.Strings(broken)
	return broken
}

func embeddedFiles(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, name := range Names() {
		data, err := File(name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(data)
	}
	return files
}

func TestCrossReferencesResolve(t *testing.T) {
	if broken := brokenReferences(t, embeddedFiles(t)); len(broken) != 0 {
		t.Fatalf("broken references:\n%s", strings.Join(broken, "\n"))
	}
}

func TestCrossReferenceCheckDetectsBreakage(t *testing.T) {
	files := embeddedFiles(t)
	files["probe.md"] = "See `KANDER-BASE-RULES.md` \"No Such Section\", `KANDER-BASE-RULES.md#Missing Anchor`, [bad](KANDER-BASE-RULES.md#missing-slug), `KANDER-MISSING-RULES.md`, and snippets/none.md."
	broken := brokenReferences(t, files)
	if len(broken) != 5 {
		t.Fatalf("expected five broken references, got %v", broken)
	}
}
