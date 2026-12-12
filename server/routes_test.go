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

type coverageRouteRow struct {
	pattern string
	cols    []string
}

func extractCoverageRouteRows(t *testing.T, body, header string) map[string]coverageRouteRow {
	t.Helper()
	_, table, ok := strings.Cut(body, header)
	if !ok {
		t.Fatalf("missing table header %q", header)
	}
	table, _, _ = strings.Cut(table, "\n\n")
	entries := make(map[string]coverageRouteRow)
	for line := range strings.SplitSeq(table, "\n") {
		row, ok := strings.CutPrefix(line, "| `")
		if !ok {
			continue
		}
		pattern, _, ok := strings.Cut(row, "` |")
		if !ok || entries[pattern].pattern != "" {
			t.Fatalf("invalid or repeated route row: %s", line)
		}
		cols := strings.Split(strings.Trim(line, "|"), "|")
		if len(cols) < 3 {
			t.Fatalf("malformed coverage table row (want >= 3 columns, got %d): %s", len(cols), line)
		}
		entries[pattern] = coverageRouteRow{pattern: pattern, cols: cols}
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
	entries := extractCoverageRouteRows(t, string(body), "\n| HTTP route |")
	for _, route := range server.Routes() {
		if strings.HasPrefix(route.Pattern, "GET ") {
			continue
		}
		if _, ok := entries[route.Pattern]; !ok {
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
	entries := extractCoverageRouteRows(t, string(body), "\n| GET route |")
	for _, route := range server.Routes() {
		if !strings.HasPrefix(route.Pattern, "GET ") {
			continue
		}
		if _, ok := entries[route.Pattern]; !ok {
			t.Errorf("missing GET workflow entry: %s", route.Pattern)
		}
		delete(entries, route.Pattern)
	}
	for pattern := range entries {
		t.Errorf("unregistered GET workflow entry: %s", pattern)
	}
}

// Verify structural integrity of docs/workflow-entry-coverage.md and
// docs/formal-verification-unified-refinement.md:
//   - every non-GET and GET route row has non-empty proof/evidence columns and
//     zero open-gap/TODO placeholders;
//   - exact AC7 exempt/metadata route set (POST shutdown, 3 probes, GET server)
//     matches the documented exclusions;
//   - all 6 explicit external TCB classes remain documented in the companion doc;
//   - every relative Markdown link resolves to an existing repository file.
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

	// Structural per-row check across both non-GET and GET route tables:
	// every column must be non-empty, contain no TBD/TODO/FIXME placeholders,
	// and exact AC7 exempt routes must be explicitly verified.
	exemptRoutes := map[string]bool{
		"POST /api/v1/server/shutdown": true,
		"GET /api/v1/health":           true,
		"GET /api/v1/ready":            true,
		"GET /api/v1/version":          true,
		"GET /api/v1/server":           true,
	}
	foundExempt := make(map[string]bool)
	placeholderRE := regexp.MustCompile(`\b(TODO|FIXME|TBD)\b`)
	for _, header := range []string{"\n| HTTP route |", "\n| GET route |"} {
		rows := extractCoverageRouteRows(t, text, header)
		for pattern, row := range rows {
			if len(row.cols) != 4 {
				t.Errorf("route %s has %d columns, want 4", pattern, len(row.cols))
				continue
			}
			for idx, col := range row.cols {
				trimmed := strings.TrimSpace(col)
				if trimmed == "" || trimmed == "-" || trimmed == "N/A" {
					t.Errorf("route %s column %d is blank/placeholder: %q", pattern, idx, col)
				}
				if bad := placeholderRE.FindString(trimmed); bad != "" {
					t.Errorf("route %s column %d contains placeholder %q: %q", pattern, idx, bad, trimmed)
				}
			}
			// Column 1 (Production entry) MUST link to a production .go source file.
			if !strings.Contains(row.cols[1], ".go)") {
				t.Errorf("route %s production-entry column lacks .go link: %q", pattern, strings.TrimSpace(row.cols[1]))
			}
			// Column 2 (Service evidence) MUST independently link to a _test.go file
			// (checked separately from cols[1], NEVER concatenated with production source links!).
			if !strings.Contains(row.cols[2], "_test.go)") {
				t.Errorf("route %s service-evidence column lacks _test.go link: %q", pattern, strings.TrimSpace(row.cols[2]))
			}
			// Column 3 (Proof / refinement boundary):
			// - exact 5 AC7 exempt/probe/metadata routes MUST NOT claim ProdReadEntry/ProdWriteEntry;
			// - EVERY non-exempt business route MUST independently reference a .lean proof/machine
			//   or a ProdReadEntry/ProdWriteEntry symbol in column 3.
			col3 := row.cols[3]
			hasProofRef := strings.Contains(col3, ".lean)") ||
				strings.Contains(col3, "ProdReadEntry.") ||
				strings.Contains(col3, "ProdWriteEntry.")
			if exemptRoutes[pattern] {
				foundExempt[pattern] = true
				if strings.Contains(col3, "ProdReadEntry.") || strings.Contains(col3, "ProdWriteEntry.") {
					t.Errorf("exempt route %s unexpectedly references Prod*Entry in column 3: %q", pattern, strings.TrimSpace(col3))
				}
			} else if !hasProofRef {
				t.Errorf("non-exempt route %s proof/refinement column lacks .lean or Prod*Entry reference: %q",
					pattern, strings.TrimSpace(col3))
			}
		}
	}
	if len(foundExempt) != len(exemptRoutes) {
		t.Errorf("exempt route count = %d, want %d", len(foundExempt), len(exemptRoutes))
	}
	for ex := range exemptRoutes {
		if !foundExempt[ex] {
			t.Errorf("expected AC7 exempt/metadata route %q missing from coverage tables", ex)
		}
	}

	// Verify all 6 explicit external TCB classes remain present in the companion doc.
	companionPath := filepath.Join("..", "docs", "formal-verification-unified-refinement.md")
	compRaw, err := os.ReadFile(companionPath)
	if err != nil {
		t.Fatalf("read companion doc: %v", err)
	}
	compText := string(compRaw)
	for _, wantTCB := range []string{
		"1. **Lean 4 kernel and three standard axioms**",
		"2. **Unverified code/test/vector generators",
		"3. **OS / filesystem locks, atomic replacement, and hash primitives**",
		"4. **Physical network, clock, and scheduler liveness**",
		"5. **External Git CAS and GitHub issue-provider semantics**",
		"6. **Human and external reviewer decision supply**",
	} {
		if !strings.Contains(compText, wantTCB) {
			t.Errorf("docs/formal-verification-unified-refinement.md missing explicit TCB class %q", wantTCB)
		}
	}

	// Verify every relative Markdown link resolves in both docs.
	linkRE := regexp.MustCompile(`\[[^\]]+\]\(([^)]+)\)`)
	for _, checkPath := range []string{docPath, companionPath} {
		rawBytes, err := os.ReadFile(checkPath)
		if err != nil {
			t.Fatal(err)
		}
		docDir := filepath.Dir(checkPath)
		for _, match := range linkRE.FindAllStringSubmatch(string(rawBytes), -1) {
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
				t.Errorf("broken relative link %q in %s (resolved %s): %v", target, checkPath, resolved, err)
			}
		}
	}
}
