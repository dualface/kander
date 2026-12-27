package scripts

import (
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
	testassert.MapLen(t, jobs, 5)
	for _, name := range []string{"homebrew", "msix", "winget", "notify-commercial"} {
		testassert.Contains(t, jobs[name], "    needs: resolve\n", "%s", name)
	}
	testassert.Eq(t, strings.Count(text, "contents: write"), 1)
	testassert.Contains(t, jobs["msix"], "    permissions:\n      contents: write\n    uses: ./.github/workflows/msix.yml\n")
	testassert.Contains(t, jobs["msix"], "if: ${{ !contains(needs.resolve.outputs.tag, '-') }}")
	testassert.Contains(t, jobs["homebrew"], `./scripts/release.sh --skip-tag --no-test "${TAG}"`)
	testassert.Contains(t, jobs["winget"], `./scripts/sync-winget.sh --skip-wait "${TAG}"`)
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
