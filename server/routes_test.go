package server_test

import (
	"os"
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

// The documentation is an independently maintained ledger of production
// decisions. A new registration must acquire a row, and a retired one lose it.
func TestWorkflowEntryCoverageMatchesRoutes(t *testing.T) {
	body, err := os.ReadFile("../docs/workflow-entry-coverage.md")
	if err != nil {
		t.Fatal(err)
	}
	_, table, ok := strings.Cut(string(body), "\n| HTTP route |")
	if !ok {
		t.Fatal("missing HTTP route table")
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
