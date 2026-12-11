package server_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func parseASTFile(t *testing.T, relPath string) *ast.File {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, relPath, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", relPath, err)
	}
	return file
}

func extractDocSubTableKeys(t *testing.T, doc, headerPrefix string) []string {
	t.Helper()
	_, after, ok := strings.Cut(doc, headerPrefix)
	if !ok {
		t.Fatalf("missing table %q in docs/workflow-entry-coverage.md", headerPrefix)
	}
	table, _, _ := strings.Cut(after, "\n\n")
	seen := make(map[string]bool)
	var keys []string
	for line := range strings.SplitSeq(table, "\n") {
		row, ok := strings.CutPrefix(line, "| `")
		if !ok {
			continue
		}
		key, _, ok := strings.Cut(row, "` |")
		if !ok {
			t.Fatalf("malformed row under %q: %s", headerPrefix, line)
		}
		if seen[key] {
			t.Fatalf("duplicate key %q under %q", key, headerPrefix)
		}
		seen[key] = true
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func assertKeySetsEqual(t *testing.T, label string, codeKeys, docKeys []string) {
	t.Helper()
	slices.Sort(codeKeys)
	slices.Sort(docKeys)
	if !slices.Equal(codeKeys, docKeys) {
		t.Errorf("%s mismatch:\n  AST code keys: %v\n  doc table keys: %v", label, codeKeys, docKeys)
	}
}

func unquoteBasicLit(t *testing.T, expr ast.Expr) (string, bool) {
	t.Helper()
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		t.Fatalf("unquote %s: %v", lit.Value, err)
	}
	return s, true
}

func exprMatchesSelector(expr ast.Expr, obj, sel string) bool {
	se, ok := expr.(*ast.SelectorExpr)
	if !ok || se.Sel.Name != sel {
		return false
	}
	id, ok := se.X.(*ast.Ident)
	return ok && id.Name == obj
}

func exprMatchesIdent(expr ast.Expr, name string) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == name
}

func extractStringSwitchCases(t *testing.T, file *ast.File, matchTag func(ast.Expr) bool) []string {
	t.Helper()
	found := make(map[string]bool)
	matchedSwitch := false
	ast.Inspect(file, func(n ast.Node) bool {
		sw, ok := n.(*ast.SwitchStmt)
		if !ok || sw.Tag == nil || !matchTag(sw.Tag) {
			return true
		}
		matchedSwitch = true
		for _, stmt := range sw.Body.List {
			cc, ok := stmt.(*ast.CaseClause)
			if !ok {
				continue
			}
			for _, expr := range cc.List {
				if val, ok := unquoteBasicLit(t, expr); ok {
					found[val] = true
				}
			}
		}
		return true
	})
	if !matchedSwitch {
		t.Fatal("failed to locate target switch statement in AST")
	}
	return slices.Sorted(maps.Keys(found))
}

func loadAPIStringConstants(t *testing.T, relPath string) map[string]string {
	t.Helper()
	file := parseASTFile(t, relPath)
	consts := make(map[string]string)
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if i < len(vs.Values) {
					if val, ok := unquoteBasicLit(t, vs.Values[i]); ok {
						consts[name.Name] = val
					}
				}
			}
		}
	}
	return consts
}

// TestWorkflowCoverageASTGate statically parses every multiplexed sub-action
// dispatch site (8 sites) and verifies 1-to-1 correspondence with the sub-tables
// in docs/workflow-entry-coverage.md, plus verifies all 10 background loops in
// Execution outside HTTP.
func TestWorkflowCoverageASTGate(t *testing.T) {
	docBytes, err := os.ReadFile(filepath.Join("..", "..", "docs", "workflow-entry-coverage.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(docBytes)

	t.Run("review_actions_switch", func(t *testing.T) {
		f := parseASTFile(t, "review_actions.go")
		codeKeys := extractStringSwitchCases(t, f, func(e ast.Expr) bool { return exprMatchesIdent(e, "action") })
		docKeys := extractDocSubTableKeys(t, doc, "\n| Review action |")
		assertKeySetsEqual(t, "review_actions.go switch action", codeKeys, docKeys)
	})

	t.Run("dispatches_switch", func(t *testing.T) {
		f := parseASTFile(t, "dispatches.go")
		codeKeys := extractStringSwitchCases(t, f, func(e ast.Expr) bool { return exprMatchesIdent(e, "action") })
		docKeys := extractDocSubTableKeys(t, doc, "\n| Dispatch action |")
		assertKeySetsEqual(t, "dispatches.go switch action", codeKeys, docKeys)
	})

	t.Run("review_runtime_publish_and_switch", func(t *testing.T) {
		f := parseASTFile(t, "review_runtime.go")
		found := make(map[string]bool)
		// Capture standalone `if action == "publish"` AND `switch action`.
		ast.Inspect(f, func(n ast.Node) bool {
			if ifs, ok := n.(*ast.IfStmt); ok {
				if bin, ok := ifs.Cond.(*ast.BinaryExpr); ok && bin.Op == token.EQL && exprMatchesIdent(bin.X, "action") {
					if val, ok := unquoteBasicLit(t, bin.Y); ok {
						found[val] = true
					}
				}
			}
			return true
		})
		for _, k := range extractStringSwitchCases(t, f, func(e ast.Expr) bool { return exprMatchesIdent(e, "action") }) {
			found[k] = true
		}
		codeKeys := slices.Sorted(maps.Keys(found))
		docKeys := extractDocSubTableKeys(t, doc, "\n| Review runtime action |")
		assertKeySetsEqual(t, "review_runtime.go publish + switch action", codeKeys, docKeys)
	})

	t.Run("execution_actions_switch", func(t *testing.T) {
		apiConsts := loadAPIStringConstants(t, filepath.Join("..", "..", "api", "api.go"))
		f := parseASTFile(t, "execution.go")
		found := make(map[string]bool)
		matched := false
		ast.Inspect(f, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok || sw.Tag == nil || !exprMatchesSelector(sw.Tag, "u", "Action") {
				return true
			}
			matched = true
			for _, stmt := range sw.Body.List {
				cc, ok := stmt.(*ast.CaseClause)
				if !ok {
					continue
				}
				for _, expr := range cc.List {
					se, ok := expr.(*ast.SelectorExpr)
					if !ok || !exprMatchesIdent(se.X, "api") {
						t.Fatalf("unexpected non-api selector in execution.go switch u.Action: %T", expr)
					}
					val, ok := apiConsts[se.Sel.Name]
					if !ok {
						t.Fatalf("api constant %s not found in api/api.go", se.Sel.Name)
					}
					found[val] = true
				}
			}
			return true
		})
		if !matched {
			t.Fatal("failed to locate switch u.Action in execution.go")
		}
		codeKeys := slices.Sorted(maps.Keys(found))
		docKeys := extractDocSubTableKeys(t, doc, "\n| Execution action |")
		assertKeySetsEqual(t, "execution.go switch u.Action", codeKeys, docKeys)
	})

	t.Run("integration_actions_switch", func(t *testing.T) {
		f := parseASTFile(t, "integration.go")
		codeKeys := extractStringSwitchCases(t, f, func(e ast.Expr) bool { return exprMatchesSelector(e, "input", "Action") })
		docKeys := extractDocSubTableKeys(t, doc, "\n| Integration action |")
		assertKeySetsEqual(t, "integration.go switch input.Action", codeKeys, docKeys)
	})

	t.Run("review_plan_extension_fields", func(t *testing.T) {
		f := parseASTFile(t, filepath.Join("..", "board", "review_plan_extend.go"))
		nonOpWhitelist := map[string]bool{
			"plan_id":           true,
			"expected_revision": true,
			"author":            true,
			"basis":             true,
			"decision":          true,
			"policy_revision":   true,
			"resolve_batch":     true,
		}
		var opFields []string
		seenWhitelist := make(map[string]bool)
		foundStruct := false
		ast.Inspect(f, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok || ts.Name.Name != "ReviewPlanExtension" {
				return true
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				return true
			}
			foundStruct = true
			for _, field := range st.Fields.List {
				if field.Tag == nil {
					t.Fatalf("ReviewPlanExtension field %v missing json tag", field.Names)
				}
				tagStr, err := strconv.Unquote(field.Tag.Value)
				if err != nil {
					t.Fatal(err)
				}
				jsonTag := reflect.StructTag(tagStr).Get("json")
				jsonName, _, _ := strings.Cut(jsonTag, ",")
				if jsonName == "" || jsonName == "-" {
					continue
				}
				if nonOpWhitelist[jsonName] {
					seenWhitelist[jsonName] = true
					continue
				}
				opFields = append(opFields, jsonName)
			}
			return false
		})
		if !foundStruct {
			t.Fatal("ReviewPlanExtension struct not found in internal/board/review_plan_extend.go")
		}
		for k := range nonOpWhitelist {
			if !seenWhitelist[k] {
				t.Errorf("whitelisted non-op field %q no longer exists in ReviewPlanExtension", k)
			}
		}
		docKeys := extractDocSubTableKeys(t, doc, "\n| Extension field |")
		assertKeySetsEqual(t, "ReviewPlanExtension operation fields", opFields, docKeys)
	})

	t.Run("review_evidence_kind_switch", func(t *testing.T) {
		f := parseASTFile(t, "review_evidence.go")
		codeKeys := extractStringSwitchCases(t, f, func(e ast.Expr) bool {
			call, ok := e.(*ast.CallExpr)
			if !ok || !exprMatchesSelector(call.Fun, "r", "PathValue") || len(call.Args) != 1 {
				return false
			}
			arg, ok := unquoteBasicLit(t, call.Args[0])
			return ok && arg == "kind"
		})
		docKeys := extractDocSubTableKeys(t, doc, "\n| Review evidence kind |")
		assertKeySetsEqual(t, "review_evidence.go switch r.PathValue(\"kind\")", codeKeys, docKeys)
	})

	t.Run("group_recover_modes", func(t *testing.T) {
		f := parseASTFile(t, "groups.go")
		hasLostBranch := false
		hasOwnedReady := false
		ast.Inspect(f, func(n ast.Node) bool {
			if ifs, ok := n.(*ast.IfStmt); ok {
				if bin, ok := ifs.Cond.(*ast.BinaryExpr); ok && bin.Op == token.NEQ &&
					exprMatchesSelector(bin.X, "input", "Lost") && exprMatchesIdent(bin.Y, "nil") {
					ast.Inspect(ifs.Body, func(inner ast.Node) bool {
						if call, ok := inner.(*ast.CallExpr); ok && exprMatchesSelector(call.Fun, "p", "recoverLostMember") {
							hasLostBranch = true
						}
						return true
					})
				}
			}
			if call, ok := n.(*ast.CallExpr); ok && exprMatchesSelector(call.Fun, "p", "ownedRecoveryReady") {
				hasOwnedReady = true
			}
			return true
		})
		var codeKeys []string
		if hasLostBranch {
			codeKeys = append(codeKeys, "lost")
		}
		if hasOwnedReady {
			codeKeys = append(codeKeys, "owned")
		}
		docKeys := extractDocSubTableKeys(t, doc, "\n| Group recover mode |")
		assertKeySetsEqual(t, "groups.go recover modes", codeKeys, docKeys)
	})

	t.Run("execution_outside_http_background_loops", func(t *testing.T) {
		_, section, ok := strings.Cut(doc, "## Execution outside HTTP")
		if !ok {
			t.Fatal("missing `## Execution outside HTTP` section in docs/workflow-entry-coverage.md")
		}
		_, table, ok := strings.Cut(section, "\n| Starting point |")
		if !ok {
			t.Fatal("missing `| Starting point |` table under `## Execution outside HTTP`")
		}
		table, _, _ = strings.Cut(table, "\n\n")
		var rows []string
		for line := range strings.SplitSeq(table, "\n") {
			if strings.HasPrefix(line, "| ") && !strings.HasPrefix(line, "| ---") {
				rows = append(rows, line)
			}
		}
		expectedLoops := []string{
			"../internal/server/board_recovery.go",
			"../internal/worker/worker.go",
			"../internal/remote/integrate.go",
			"../internal/board/prune.go",
			"../internal/server/start_orders.go",
			"../internal/worker/host.go",
			"../internal/issue/result_sync.go",
			"../internal/server/main.go",
			"../internal/server/task_index.go",
			"../internal/server/project_reopen.go",
		}
		if len(rows) != len(expectedLoops) {
			t.Errorf("Execution outside HTTP row count = %d, want %d", len(rows), len(expectedLoops))
		}
		for _, wantLink := range expectedLoops {
			found := false
			for _, row := range rows {
				if strings.Contains(row, "("+wantLink+")") {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("Execution outside HTTP missing background loop link %q", wantLink)
			}
			resolved := filepath.Join("..", "..", "docs", filepath.FromSlash(wantLink))
			if _, err := os.Stat(resolved); err != nil {
				t.Errorf("background loop file %s does not exist: %v", resolved, err)
			}
		}
	})
}
