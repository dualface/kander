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

// Keep the route identities independent of both the model and the coverage tables.
var productionEntries = map[string]string{
	"POST /api/v1/server/import":                                                        "ProdWriteEntry.postServerImport",
	"POST /api/v1/server/gc":                                                            "ProdWriteEntry.postServerGC",
	"POST /api/v1/projects/{name}/import":                                               "ProdWriteEntry.postProjectImport",
	"POST /api/v1/projects":                                                             "ProdWriteEntry.postProjects",
	"PUT /api/v1/projects/{project}/policy":                                             "ProdWriteEntry.putProjectPolicy",
	"POST /api/v1/projects/{project}/binding":                                           "ProdWriteEntry.postProjectBinding",
	"POST /api/v1/projects/{project}/tasks":                                             "ProdWriteEntry.postTasks",
	"PUT /api/v1/projects/{project}/tasks/{task}/documents/{path...}":                   "ProdWriteEntry.putTaskDocument",
	"POST /api/v1/projects/{project}/tasks/{task}/move":                                 "ProdWriteEntry.postTaskMove",
	"POST /api/v1/projects/{project}/tasks/{task}/confirm":                              "ProdWriteEntry.postTaskConfirm",
	"POST /api/v1/projects/{project}/tasks/{task}/assignee":                             "ProdWriteEntry.postTaskAssignee",
	"POST /api/v1/projects/{project}/tasks/{task}/decisions/human":                      "ProdWriteEntry.postTaskDecisionHuman",
	"POST /api/v1/projects/{project}/tasks/{task}/decisions/leader":                     "ProdWriteEntry.postTaskDecisionLeader",
	"POST /api/v1/projects/{project}/tasks/{task}/decision-mode":                        "ProdWriteEntry.postTaskDecisionMode",
	"PUT /api/v1/projects/{project}/tasks/{task}/residuals":                             "ProdWriteEntry.putTaskResiduals",
	"POST /api/v1/projects/{project}/residuals/triage/agent":                            "ProdWriteEntry.postResidualsTriageAgent",
	"POST /api/v1/projects/{project}/residuals/triage/human":                            "ProdWriteEntry.postResidualsTriageHuman",
	"POST /api/v1/projects/{project}/residuals/triage/leader":                           "ProdWriteEntry.postResidualsTriageLeader",
	"POST /api/v1/projects/{project}/residuals/accept/human":                            "ProdWriteEntry.postResidualsAcceptHuman",
	"POST /api/v1/projects/{project}/residuals/accept/leader":                           "ProdWriteEntry.postResidualsAcceptLeader",
	"POST /api/v1/projects/{project}/tasks/{task}/claim":                                "ProdWriteEntry.postTaskClaim",
	"POST /api/v1/projects/{project}/tasks/{task}/takeover":                             "ProdWriteEntry.postTaskTakeover",
	"POST /api/v1/projects/{project}/tasks/{task}/reclaim":                              "ProdWriteEntry.postTaskReclaim",
	"POST /api/v1/projects/{project}/tasks/{task}/execution":                            "ProdWriteEntry.postTaskExecution",
	"POST /api/v1/projects/{project}/tasks/{task}/renew":                                "ProdWriteEntry.postTaskRenew",
	"POST /api/v1/projects/{project}/tasks/{task}/requests":                             "ProdWriteEntry.postTaskRequests",
	"POST /api/v1/projects/{project}/tasks/{task}/requests/{request}/answer":            "ProdWriteEntry.postTaskRequestAnswer",
	"POST /api/v1/projects/{project}/reviews/plan":                                      "ProdWriteEntry.postReviewsPlan",
	"POST /api/v1/projects/{project}/reviews/batches/{batch}/aggregate":                 "ProdWriteEntry.postReviewsBatchAggregate",
	"POST /api/v1/projects/{project}/reviews/close":                                     "ProdWriteEntry.postReviewsClose",
	"POST /api/v1/projects/{project}/reviews/actions/{action}":                          "ProdWriteEntry.postReviewsAction",
	"POST /api/v1/projects/{project}/reviews/runtime/prepare":                           "ProdWriteEntry.postReviewsRuntimePrepare",
	"POST /api/v1/projects/{project}/reviews/runtime/{run}/{action}":                    "ProdWriteEntry.postReviewsRuntimeAction",
	"POST /api/v1/projects/{project}/reviews/members":                                   "ProdReadEntry.queryReviewsMembers",
	"POST /api/v1/projects/{project}/tasks/{task}/observation":                          "ProdWriteEntry.postTaskObservation",
	"POST /api/v1/projects/{project}/check":                                             "ProdReadEntry.queryCheck",
	"POST /api/v1/projects/{project}/snapshot":                                          "ProdReadEntry.querySnapshot",
	"POST /api/v1/projects/{project}/groups/{group}/claim":                              "ProdWriteEntry.postGroupClaim",
	"POST /api/v1/projects/{project}/groups/{group}/renew":                              "ProdWriteEntry.postGroupRenew",
	"POST /api/v1/projects/{project}/groups/{group}/observation":                        "ProdWriteEntry.postGroupObservation",
	"POST /api/v1/projects/{project}/groups/{group}/release":                            "ProdWriteEntry.postGroupRelease",
	"POST /api/v1/projects/{project}/groups/{group}/facts":                              "ProdReadEntry.queryGroupFacts",
	"POST /api/v1/projects/{project}/groups/{group}/reconcile":                          "ProdWriteEntry.postGroupReconcile",
	"POST /api/v1/projects/{project}/groups/{group}/remove-member":                      "ProdWriteEntry.postGroupRemoveMember",
	"POST /api/v1/projects/{project}/groups/{group}/recover":                            "ProdWriteEntry.postGroupRecover",
	"POST /api/v1/projects/{project}/tasks/{task}/dispatches/actions/{action}":          "ProdWriteEntry.postDispatchAction",
	"POST /api/v1/projects/{project}/tasks/{task}/deliveries":                           "ProdWriteEntry.postTaskDeliveries",
	"POST /api/v1/projects/{project}/integrations/{integration}/claim":                  "ProdWriteEntry.postIntegrationClaim",
	"POST /api/v1/projects/{project}/integrations/{integration}/rosters/{roster}/parts": "ProdWriteEntry.postIntegrationRosterParts",
	"POST /api/v1/projects/{project}/integrations/{integration}/rosters/{roster}/claim": "ProdWriteEntry.postIntegrationRosterClaim",
	"POST /api/v1/projects/{project}/integrations/{integration}/renew":                  "ProdWriteEntry.postIntegrationRenew",
	"POST /api/v1/projects/{project}/integrations/{integration}":                        "ProdWriteEntry.postIntegrationAction",
	"POST /api/v1/projects/{project}/issues/import":                                     "ProdWriteEntry.postIssuesImport",
	"POST /api/v1/projects/{project}/issues/results/view":                               "ProdReadEntry.queryIssuesResultsView",
	"POST /api/v1/projects/{project}/issues/results/save":                               "ProdWriteEntry.postIssuesResultsSave",
	"POST /api/v1/projects/{project}/publications":                                      "ProdWriteEntry.postPublications",
	"POST /api/v1/projects/{project}/publications/{publication}/roster-parts":           "ProdWriteEntry.postPublicationRosterParts",
	"POST /api/v1/projects/{project}/publications/{publication}/confirm":                "ProdWriteEntry.postPublicationConfirm",
	"POST /api/v1/hosts/heartbeat":                                                      "ProdWriteEntry.postHostHeartbeat",
	"POST /api/v1/projects/{project}/start-orders":                                      "ProdWriteEntry.postStartOrders",
	"POST /api/v1/projects/{project}/start-orders/{order}/accept":                       "ProdWriteEntry.postStartOrderAccept",
	"POST /api/v1/projects/{project}/start-orders/{order}/fail":                         "ProdWriteEntry.postStartOrderFail",
	"POST /api/v1/projects/{project}/start-orders/{order}/cancel":                       "ProdWriteEntry.postStartOrderCancel",
	"GET /api/v1/projects":                                                              "ProdReadEntry.getProjects",
	"GET /api/v1/projects/{project}":                                                    "ProdReadEntry.getProject",
	"GET /api/v1/projects/{project}/policy":                                             "ProdReadEntry.getProjectPolicy",
	"GET /api/v1/projects/{project}/tasks":                                              "ProdReadEntry.getTasks",
	"GET /api/v1/projects/{project}/tasks/{task}":                                       "ProdReadEntry.getTask",
	"GET /api/v1/projects/{project}/tasks/{task}/documents/{path...}":                   "ProdReadEntry.getTaskDocument",
	"GET /api/v1/projects/{project}/tasks/{task}/decisions":                             "ProdReadEntry.getTaskDecisions",
	"GET /api/v1/projects/{project}/tasks/{task}/execution/record":                      "ProdReadEntry.getTaskExecutionRecord",
	"GET /api/v1/projects/{project}/tasks/{task}/execution":                             "ProdReadEntry.getTaskExecution",
	"GET /api/v1/projects/{project}/tasks/{task}/requests":                              "ProdReadEntry.getTaskRequests",
	"GET /api/v1/projects/{project}/tasks/{task}/deliveries/{commit}":                   "ProdReadEntry.getTaskDelivery",
	"GET /api/v1/projects/{project}/tasks/{task}/dispatches/{dispatch}":                 "ProdReadEntry.getTaskDispatch",
	"GET /api/v1/projects/{project}/tasks/{task}/dispatches/review-range":               "ProdReadEntry.getTaskDispatchReviewRange",
	"GET /api/v1/projects/{project}/tasks/{task}/dispatches/{dispatch}/validate":        "ProdReadEntry.getTaskDispatchValidate",
	"GET /api/v1/projects/{project}/tasks/{task}/integration":                           "ProdReadEntry.getTaskIntegration",
	"GET /api/v1/projects/{project}/tasks/{task}/evidence-cleanup":                      "ProdReadEntry.getTaskEvidenceCleanup",
	"GET /api/v1/projects/{project}/groups/{group}":                                     "ProdReadEntry.getGroup",
	"GET /api/v1/projects/{project}/groups/{group}/evidence-cleanup":                    "ProdReadEntry.getGroupEvidenceCleanup",
	"GET /api/v1/projects/{project}/integrations/{integration}":                         "ProdReadEntry.getIntegration",
	"GET /api/v1/projects/{project}/integrations/{integration}/executions/{execution}":  "ProdReadEntry.getIntegrationExecution",
	"GET /api/v1/projects/{project}/integrations/{integration}/observation":             "ProdReadEntry.getIntegrationObservation",
	"GET /api/v1/projects/{project}/residuals":                                          "ProdReadEntry.getResiduals",
	"GET /api/v1/projects/{project}/residuals/{item}":                                   "ProdReadEntry.getResidualItem",
	"GET /api/v1/projects/{project}/reviews/plans/{plan}":                               "ProdReadEntry.getReviewPlan",
	"GET /api/v1/projects/{project}/reviews/batches/{batch}":                            "ProdReadEntry.getReviewBatch",
	"GET /api/v1/projects/{project}/reviews/batches/{batch}/view":                       "ProdReadEntry.getReviewBatchView",
	"GET /api/v1/projects/{project}/reviews/runs/{run}":                                 "ProdReadEntry.getReviewRun",
	"GET /api/v1/projects/{project}/reviews/evidence/{run}/{kind}/{name}":               "ProdReadEntry.getReviewEvidence",
	"GET /api/v1/projects/{project}/reviews/evidence/{run}/incremental":                 "ProdReadEntry.getReviewEvidenceIncremental",
	"GET /api/v1/projects/{project}/reviews/evidence/{run}/status":                      "ProdReadEntry.getReviewEvidenceStatus",
	"GET /api/v1/projects/{project}/reviews/progress/{task}":                            "ProdReadEntry.getReviewProgress",
	"GET /api/v1/projects/{project}/publications/{publication}":                         "ProdReadEntry.getPublication",
	"GET /api/v1/projects/{project}/issues/index":                                       "ProdReadEntry.getIssuesIndex",
	"GET /api/v1/projects/{project}/events":                                             "ProdReadEntry.getEvents",
	"GET /api/v1/events":                                                                "ProdReadEntry.getAllEvents",
	"GET /api/v1/projects/{project}/events/history":                                     "ProdReadEntry.getProjectEventsHistory",
	"GET /api/v1/events/history":                                                        "ProdReadEntry.getAllEventsHistory",
	"GET /api/v1/hosts":                                                                 "ProdReadEntry.getHosts",
	"GET /api/v1/projects/{project}/start-orders/{order}":                               "ProdReadEntry.getStartOrder",
}

// Parse the declaration, not the auxiliary .all lists. Fail closed if a
// constructor acquires fields or the enum syntax changes.
func leanEntrySet(t *testing.T, src string, kind string) map[string]bool {
	t.Helper()
	_, body, ok := strings.Cut(src, "\ninductive "+kind+" where")
	if !ok {
		t.Fatalf("missing %s", kind)
	}
	body, _, ok = strings.Cut(body, "\n  deriving")
	if !ok {
		t.Fatalf("unterminated %s", kind)
	}
	var clean strings.Builder
	for line := range strings.SplitSeq(body, "\n") {
		code, _, _ := strings.Cut(line, "--")
		clean.WriteString(code + " ")
	}
	valid := regexp.MustCompile("^[a-z][a-zA-Z0-9]*$")
	set := map[string]bool{}
	for i, item := range strings.Split(clean.String(), "|") {
		name := strings.TrimSpace(item)
		if i == 0 && name == "" {
			continue
		}
		key := kind + "." + name
		if !valid.MatchString(name) || set[key] {
			t.Fatalf("invalid or duplicate %s", key)
		}
		set[key] = true
	}
	return set
}

func TestWorkflowEntryCoverageMatchesLean(t *testing.T) {
	doc, err := os.ReadFile("../docs/workflow-entry-coverage.md")
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("../formal/KanderFormal/Proofs/UnifiedWorkflowProdRoutes.lean")
	if err != nil {
		t.Fatal(err)
	}
	missing := leanEntrySet(t, string(src), "ProdReadEntry")
	for k := range leanEntrySet(t, string(src), "ProdWriteEntry") {
		missing[k] = true
	}
	symbol := regexp.MustCompile(`\bProd(?:Write|Read)Entry\.[[:alnum:]_']+`)
	consume := func(where, cell, want string) {
		names := symbol.FindAllString(cell, -1)
		if want == "" && len(names) == 0 {
			return
		}
		if len(names) != 1 || names[0] != want || !missing[want] || strings.Count(cell, "ProdReadEntry.")+strings.Count(cell, "ProdWriteEntry.") != 1 {
			t.Errorf("%s: expected one unused Lean constructor %q, got %v", where, want, names)
			return
		}
		delete(missing, want)
	}
	for _, header := range []string{"\n| HTTP route |", "\n| GET route |"} {
		for pattern, row := range extractCoverageRouteRows(t, string(doc), header) {
			if len(row.cols) != 4 {
				t.Fatalf("bad route row %s", pattern)
			}
			consume(pattern, row.cols[3], productionEntries[pattern])
		}
	}
	_, table, _ := strings.Cut(string(doc), "\n| Starting point |")
	table, _, _ = strings.Cut(table, "\n\n")
	loops := map[string]string{
		"[Board recovery]": "BoardRecovery", "[Worker worktree reclamation]": "WorkerReclaim",
		"[Session.CollectGarbage]": "ClientGC", "[Worker Serve]": "WorkerServe",
		"[Session.Integrate]": "SessionIntegrate", "[Archive cleanup]": "ArchiveCleanupCompaction",
		"[start-order sweeper]": "StartOrderSweeper", "[Worker host agent]": "WorkerHostAgent",
		"[Issue result submission, launch, and decision]": "IssueResultClient",
		"[OfflineGC.Run]": "OfflineGC", "[Server.gcRoute]": "", "[servicectl.LogCapper.Run]": "",
		"[Server.runEventRetention]": "",
		"[offline command]":          "OfflineImport", "[The rebuild worker]": "RebuildWorkerRecovery", "[project.open]": "StartupOpenReopen",
	}
	for line := range strings.SplitSeq(table, "\n") {
		if !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "| ---") {
			continue
		}
		cols := strings.Split(strings.Trim(line, "|"), "|")
		if len(cols) != 4 {
			t.Fatalf("bad background row %s", line)
		}
		matched := false
		for key, loop := range loops {
			if !strings.Contains(cols[0], key+"(") {
				continue
			}
			if loop != "" {
				loop = "ProdWriteEntry.loop" + loop
			}
			consume(key, cols[3], loop)
			delete(loops, key)
			matched = true
			break
		}
		if !matched {
			t.Errorf("unexpected background entry %s", cols[0])
		}
	}
	if len(loops) > 0 {
		t.Errorf("missing background entries %v", loops)
	}
	_, line, _ := strings.Cut(string(doc), "Embedded Go read APIs in ")
	line, _, _ = strings.Cut(line, "\n")
	for _, name := range []string{"TaskAccess", "Subscribe", "SubscribeAll"} {
		_, part, _ := strings.Cut(line, "server."+name+"`")
		part, _, _ = strings.Cut(part, ", `server.")
		part, _, _ = strings.Cut(part, ", and `server.")
		part, _, _ = strings.Cut(part, " and `server.")
		consume(name, part, "ProdReadEntry.embedded"+name)
	}
	for key := range missing {
		t.Errorf("undocumented Lean constructor %s", key)
	}
}
