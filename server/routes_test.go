package server_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/server"
)

func TestRoutesAreIndependentAndMarkOnlyProbesExempt(t *testing.T) {
	routes := server.Routes()
	var exempt []string
	for _, r := range routes {
		if !r.Authorized {
			exempt = append(exempt, r.Pattern)
		}
	}
	slices.Sort(exempt)
	want := []string{"GET /api/v1/health", "GET /api/v1/ready", "GET /api/v1/version"}
	if !slices.Equal(exempt, want) {
		t.Fatalf("authorization-exempt routes = %v, want %v", exempt, want)
	}
	t.Logf("public route count: %d", len(routes))
	routes[0] = server.Route{}
	if again := server.Routes(); len(again) != len(routes) || again[0] == routes[0] || !slices.Equal(again[1:], routes[1:]) {
		t.Fatalf("caller mutation affected later inventories: %v", again)
	}
}

func extractCoverageRouteTable(t *testing.T, body, header string) map[string]bool {
	t.Helper()
	_, table, ok := strings.Cut(body, header)
	if !ok {
		t.Fatalf("missing table header %q", header)
	}
	table, _, _ = strings.Cut(table, "\n\n")
	entries := make(map[string]bool)
	for line := range strings.SplitSeq(table, "\n") {
		row, ok := strings.CutPrefix(line, "| `")
		if !ok {
			continue
		}
		pattern, _, ok := strings.Cut(row, "` |")
		if !ok || entries[pattern] {
			t.Fatalf("invalid or repeated route row: %s", line)
		}
		entries[pattern] = true
	}
	return entries
}

// The documentation is an independently maintained ledger of production
// decisions. A new registration must acquire a row, and a retired one lose it.
func TestWorkflowEntryCoverageMatchesRoutes(t *testing.T) {
	body, err := os.ReadFile("../docs/workflow-entry-coverage.md")
	if err != nil {
		t.Fatal(err)
	}
	entries := extractCoverageRouteTable(t, string(body), "\n| HTTP route |")
	for _, route := range server.Routes() {
		if strings.HasPrefix(route.Pattern, "GET ") {
			continue
		}
		if !entries[route.Pattern] {
			t.Errorf("missing workflow entry: %s", route.Pattern)
		}
		delete(entries, route.Pattern)
	}
	for pattern := range entries {
		t.Errorf("unregistered workflow entry: %s", pattern)
	}
}

// Every GET route registered by server.Routes() must appear 1-to-1 in the GET
// coverage table of docs/workflow-entry-coverage.md without hardcoded counts.
func TestWorkflowEntryCoverageMatchesGETRoutes(t *testing.T) {
	body, err := os.ReadFile("../docs/workflow-entry-coverage.md")
	if err != nil {
		t.Fatal(err)
	}
	entries := extractCoverageRouteTable(t, string(body), "\n| GET route |")
	for _, route := range server.Routes() {
		if !strings.HasPrefix(route.Pattern, "GET ") {
			continue
		}
		if !entries[route.Pattern] {
			t.Errorf("missing GET workflow entry: %s", route.Pattern)
		}
		delete(entries, route.Pattern)
	}
	for pattern := range entries {
		t.Errorf("unregistered GET workflow entry: %s", pattern)
	}
}

// Verify every relative Markdown link in docs/workflow-entry-coverage.md points
// to an existing file, zero conflict markers exist, and closed open-gap
// placeholders have been retired.
func TestWorkflowEntryCoverageLinksAndNoOpenGaps(t *testing.T) {
	docPath := filepath.Join("..", "docs", "workflow-entry-coverage.md")
	raw, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)

	for _, marker := range []string{"<<<<<<<", "=======", ">>>>>>>"} {
		if strings.Contains(text, marker) {
			t.Errorf("docs/workflow-entry-coverage.md still contains merge conflict marker %q", marker)
		}
	}

	retiredGaps := []string{
		"Repeated authority changes lack a joint progress proof",
		"Repeated handoffs lack general composed progress",
		"Durable cross-record replay remains M13",
		"Repeated authority handoffs outside an integration operation remain separate",
		"Repeated multi-takeover authority churn outside a single request remains separate",
		"Repeatable cross-invocation coordinator authority handoffs remain separate",
		"The route comparison also excludes read-only GET handlers",
	}
	for _, gap := range retiredGaps {
		if strings.Contains(text, gap) {
			t.Errorf("docs/workflow-entry-coverage.md still contains retired open-gap placeholder %q", gap)
		}
	}

	linkRE := regexp.MustCompile(`\[[^\]]+\]\(([^)]+)\)`)
	docDir := filepath.Dir(docPath)
	for _, match := range linkRE.FindAllStringSubmatch(text, -1) {
		target := match[1]
		if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "#") {
			continue
		}
		filePart, _, _ := strings.Cut(target, "#")
		if filePart == "" {
			continue
		}
		resolved := filepath.Join(docDir, filepath.FromSlash(filePart))
		if _, err := os.Stat(resolved); err != nil {
			t.Errorf("broken relative link %q in docs/workflow-entry-coverage.md (resolved %s): %v", target, resolved, err)
		}
	}
}
