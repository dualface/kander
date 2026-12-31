package scripts

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func workflow(t *testing.T, name string) string {
	t.Helper()
	return strings.ReplaceAll(readTestFile(t, filepath.Join("..", ".github", "workflows", name)), "\r\n", "\n")
}

func workflowJobs(t *testing.T, text string) map[string]string {
	t.Helper()
	_, body, ok := strings.Cut(text, "\njobs:\n")
	testassert.True(t, ok, "no jobs")
	jobs := map[string]string{}
	starts := regexp.MustCompile(`(?m)^  ([a-z-]+):\n`).FindAllStringSubmatchIndex(body, -1)
	for i, start := range starts {
		end := len(body)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		jobs[body[start[2]:start[3]]] = body[start[1]:end]
	}
	return jobs
}

func TestReleaseWorkflowOnlyBuilds(t *testing.T) {
	text := workflow(t, "release.yml")
	testassert.Contains(t, text, "\non:\n  push:\n    tags: ['v*']\n\npermissions:\n  contents: read\n")
	for _, unwanted := range []string{"contents: write", "action-gh-release", "gh release", "secrets.", "GH_TOKEN"} {
		testassert.NotContains(t, text, unwanted)
	}
	testassert.MapLen(t, workflowJobs(t, text), 1)
	for _, want := range []string{"name: kander-release\n", "dist/*.zip\n", "dist/*.tar.gz\n", "dist/checksums.txt\n", "overwrite: true"} {
		testassert.Contains(t, text, want)
	}
}

func TestPublishedReleaseWorkflow(t *testing.T) {
	text := workflow(t, "release-published.yml")
	testassert.Contains(t, text, "\non:\n  release:\n    types: [published]\n\npermissions:\n  contents: read\n")
	testassert.NotContains(t, text, "target_commitish")
	jobs := workflowJobs(t, text)
	testassert.MapLen(t, jobs, 4)
	for _, name := range []string{"homebrew", "msix", "notify-commercial"} {
		testassert.Contains(t, jobs[name], "    needs: resolve\n", "%s", name)
	}
	testassert.Eq(t, strings.Count(text, "contents: write"), 1)
	testassert.Contains(t, jobs["msix"], "    permissions:\n      contents: write\n    uses: ./.github/workflows/msix.yml\n")
	testassert.Contains(t, jobs["msix"], "if: ${{ !contains(needs.resolve.outputs.tag, '-') }}")
	testassert.Contains(t, jobs["homebrew"], `./scripts/release.sh --skip-tag --no-test "${TAG}"`)
	testassert.NotContains(t, text, "sync-winget.sh")
	testassert.NotContains(t, text, "WINGET_TOKEN")
	testassert.Contains(t, jobs["resolve"], `commit="$(git rev-parse HEAD)"`)
	testassert.Contains(t, jobs["resolve"], `git rev-parse "${GITHUB_SHA}^{commit}"`)
	testassert.Contains(t, jobs["notify-commercial"], "    permissions: {}\n")
	testassert.Contains(t, jobs["notify-commercial"], "RELEASE_SHA: ${{ needs.resolve.outputs.sha }}")
	testassert.NotContains(t, jobs["notify-commercial"], "checkout")
}

func TestCIWorkflowsDropRetiredV2Branch(t *testing.T) {
	distributed := workflow(t, "distributed-checks.yml")
	testassert.Contains(t, distributed, "branches: [main, v2-distributed-execution]\n")
	testassert.Contains(t, distributed, "pull_request:\n    branches: [main]\n")
	testassert.Contains(t, distributed, "cancel-in-progress: ${{ github.ref != 'refs/heads/main' }}\n")
	testassert.NotContains(t, distributed, "refs/heads/v2")
	testassert.NotContains(t, distributed, "[main, v2,")
	testassert.NotContains(t, distributed, "[main, v2]")

	formal := workflow(t, "formal-checks.yml")
	testassert.Contains(t, formal, "push:\n    branches: [main]\n")
	testassert.Contains(t, formal, "pull_request:\n    branches: [main]\n")
	testassert.NotContains(t, formal, "[main, v2]")

	web := workflow(t, "web-checks.yml")
	testassert.Contains(t, web, "push:\n    branches: [main]\n")
	testassert.Contains(t, web, "pull_request:\n    branches: [main]\n")
	testassert.Contains(t, web, "cancel-in-progress: ${{ github.ref != 'refs/heads/main' }}\n")
	testassert.NotContains(t, web, "refs/heads/v2")
	testassert.NotContains(t, web, "[main, v2]")

	platform := workflow(t, "platform-checks.yml")
	testassert.Contains(t, platform, "branches: [main, develop]\n")
	testassert.Contains(t, platform, "FULL_REFS: refs/heads/main refs/heads/develop\n")
	testassert.NotContains(t, platform, "refs/heads/v2")
}

type parsedPushTrigger struct {
	hasPush        bool
	branches       []string
	branchesIgnore []string
	tags           []string
	tagsIgnore     []string
	paths          []string
}

func parseWorkflowPushTrigger(t *testing.T, text string) parsedPushTrigger {
	t.Helper()
	var res parsedPushTrigger
	lines := strings.Split(text, "\n")
	inOn := false
	inPush := false
	activeKey := ""

	unquote := func(s string) string {
		s = strings.TrimSpace(s)
		if len(s) >= 2 && ((s[0] == '\'' && s[len(s)-1] == '\'') || (s[0] == '"' && s[len(s)-1] == '"')) {
			return s[1 : len(s)-1]
		}
		return s
	}
	parseFlowList := func(raw string) []string {
		raw = strings.TrimSpace(raw)
		raw = strings.TrimPrefix(raw, "[")
		raw = strings.TrimSuffix(raw, "]")
		var items []string
		for part := range strings.SplitSeq(raw, ",") {
			v := unquote(part)
			if v != "" {
				items = append(items, v)
			}
		}
		return items
	}
	appendKey := func(key string, vals ...string) {
		switch key {
		case "branches":
			res.branches = append(res.branches, vals...)
		case "branches-ignore":
			res.branchesIgnore = append(res.branchesIgnore, vals...)
		case "tags":
			res.tags = append(res.tags, vals...)
		case "tags-ignore":
			res.tagsIgnore = append(res.tagsIgnore, vals...)
		case "paths":
			res.paths = append(res.paths, vals...)
		}
	}

	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, " \t")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 0 {
			inPush = false
			activeKey = ""
			if strings.HasPrefix(trimmed, "on:") {
				rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "on:"))
				if rest == "push" {
					res.hasPush = true
					return res
				}
				if strings.HasPrefix(rest, "[") {
					for _, ev := range parseFlowList(rest) {
						if ev == "push" {
							res.hasPush = true
						}
					}
					return res
				}
				inOn = true
			} else {
				inOn = false
			}
			continue
		}
		if !inOn {
			continue
		}
		if indent == 2 {
			activeKey = ""
			if strings.HasPrefix(trimmed, "push:") {
				res.hasPush = true
				inPush = true
			} else {
				inPush = false
			}
			continue
		}
		if !inPush {
			continue
		}
		if indent == 4 {
			key, val, ok := strings.Cut(trimmed, ":")
			if !ok {
				continue
			}
			key = strings.TrimSpace(key)
			val = strings.TrimSpace(val)
			activeKey = key
			if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
				appendKey(key, parseFlowList(val)...)
				activeKey = ""
			} else if val != "" {
				appendKey(key, unquote(val))
				activeKey = ""
			}
			continue
		}
		if indent >= 6 && activeKey != "" && strings.HasPrefix(trimmed, "- ") {
			appendKey(activeKey, unquote(strings.TrimPrefix(trimmed, "- ")))
		}
	}
	return res
}

func matchGHGlob(pattern, value string) bool {
	var re strings.Builder
	re.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		if i+1 < len(pattern) && pattern[i] == '*' && pattern[i+1] == '*' {
			re.WriteString(".*")
			i++
			continue
		}
		switch pattern[i] {
		case '*':
			re.WriteString("[^/]*")
		case '?':
			re.WriteString("[^/]")
		default:
			re.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
		}
	}
	re.WriteString("$")
	return regexp.MustCompile(re.String()).MatchString(value)
}

func matchGHPatternList(patterns []string, value string) bool {
	matched := false
	for _, p := range patterns {
		if neg, ok := strings.CutPrefix(p, "!"); ok {
			if matchGHGlob(neg, value) {
				matched = false
			}
			continue
		}
		if matchGHGlob(p, value) {
			matched = true
		}
	}
	return matched
}

func (p parsedPushTrigger) triggersOnTag(tag string) bool {
	if !p.hasPush {
		return false
	}
	hasBranchFilter := len(p.branches) > 0 || len(p.branchesIgnore) > 0
	hasTagFilter := len(p.tags) > 0 || len(p.tagsIgnore) > 0
	if !hasBranchFilter && !hasTagFilter {
		return true
	}
	if !hasTagFilter {
		return false
	}
	if len(p.tags) > 0 {
		return matchGHPatternList(p.tags, tag)
	}
	return !matchGHPatternList(p.tagsIgnore, tag)
}

func (p parsedPushTrigger) triggersOnBranch(branch string) bool {
	if !p.hasPush {
		return false
	}
	hasBranchFilter := len(p.branches) > 0 || len(p.branchesIgnore) > 0
	hasTagFilter := len(p.tags) > 0 || len(p.tagsIgnore) > 0
	if !hasBranchFilter && !hasTagFilter {
		return true
	}
	if !hasBranchFilter {
		return false
	}
	if len(p.branches) > 0 {
		return matchGHPatternList(p.branches, branch)
	}
	return !matchGHPatternList(p.branchesIgnore, branch)
}

func TestRulesTagsTriggerNoWorkflow(t *testing.T) {
	wfDir := filepath.Join("..", ".github", "workflows")
	entries, err := os.ReadDir(wfDir)
	testassert.NoErr(t, err)
	checked := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml") {
			continue
		}
		checked++
		text := workflow(t, name)
		push := parseWorkflowPushTrigger(t, text)
		for _, rulesTag := range []string{"rules-v2.0.8-r1", "rules-v2.1.0-beta.1-r2"} {
			testassert.False(t, push.triggersOnTag(rulesTag), "workflow %s must not trigger on tag %s", name, rulesTag)
		}
	}
	testassert.True(t, checked > 0, "expected at least one workflow")

	msixText := workflow(t, "msix.yml")
	msixPush := parseWorkflowPushTrigger(t, msixText)
	testassert.True(t, msixPush.triggersOnBranch("main"), "msix.yml must trigger on main")
	testassert.True(t, msixPush.triggersOnBranch("kander-task/p-cffbb4e915abc157/demo/g1"), "msix.yml must trigger on task branches")
	testassert.True(t, msixPush.triggersOnTag("v2.0.8"), "msix.yml must trigger on v* tags")
	testassert.True(t, msixPush.triggersOnTag("v2.1.0-beta.1"), "msix.yml must trigger on prerelease v* tags")
	testassert.False(t, msixPush.triggersOnTag("rules-v2.0.8-r1"), "msix.yml must not trigger on rules-* tags")
	testassert.DeepEq(t, msixPush.paths, []string{"packaging/msix/**", ".github/workflows/msix.yml"})
	testassert.Contains(t, msixText, "\n  workflow_dispatch:\n")
	testassert.Contains(t, msixText, "\n  workflow_call:\n")
}
