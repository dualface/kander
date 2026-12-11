package server_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func parseASTFile(t *testing.T, relPath string) (*token.FileSet, *ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, relPath, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", relPath, err)
	}
	return fset, file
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

func resolveActionValue(t *testing.T, fset *token.FileSet, context string, expr ast.Expr, apiConsts map[string]string) string {
	t.Helper()
	if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
		s, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Fatalf("%s (%s): unquote %s: %v", context, fset.Position(expr.Pos()), lit.Value, err)
		}
		return s
	}
	if apiConsts != nil {
		if se, ok := expr.(*ast.SelectorExpr); ok && exprMatchesIdent(se.X, "api") {
			val, found := apiConsts[se.Sel.Name]
			if !found {
				t.Fatalf("%s (%s): unknown api constant api.%s", context, fset.Position(expr.Pos()), se.Sel.Name)
			}
			return val
		}
	}
	t.Fatalf("%s (%s): non-literal or unresolved action expression %T (must use string literal or registered api constant)",
		context, fset.Position(expr.Pos()), expr)
	return ""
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

// extractActionDispatchKeys uniformly inspects BOTH `switch <target>` case lists
// AND every `==`/`!=` comparison involving `<target>` across an entire AST file.
// Any non-literal / unresolved case or comparison tag immediately fails the gate
// (never silently skipped).
func extractActionDispatchKeys(t *testing.T, fset *token.FileSet, file *ast.File, label string, matchTag func(ast.Expr) bool, apiConsts map[string]string) []string {
	t.Helper()
	found := make(map[string]bool)
	matchedAny := false
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.SwitchStmt:
			if node.Tag == nil || !matchTag(node.Tag) {
				return true
			}
			matchedAny = true
			for _, stmt := range node.Body.List {
				cc, ok := stmt.(*ast.CaseClause)
				if !ok {
					continue
				}
				for _, expr := range cc.List {
					val := resolveActionValue(t, fset, label+" switch case", expr, apiConsts)
					found[val] = true
				}
			}
		case *ast.BinaryExpr:
			if node.Op != token.EQL && node.Op != token.NEQ {
				return true
			}
			if matchTag(node.X) {
				matchedAny = true
				val := resolveActionValue(t, fset, label+" comparison", node.Y, apiConsts)
				found[val] = true
			} else if matchTag(node.Y) {
				matchedAny = true
				val := resolveActionValue(t, fset, label+" comparison", node.X, apiConsts)
				found[val] = true
			}
		}
		return true
	})
	if !matchedAny {
		t.Fatalf("%s: failed to locate target action dispatch in AST", label)
	}
	return slices.Sorted(maps.Keys(found))
}

func loadAPIStringConstants(t *testing.T, relPath string) map[string]string {
	t.Helper()
	_, file := parseASTFile(t, relPath)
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
					if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						s, err := strconv.Unquote(lit.Value)
						if err != nil {
							t.Fatalf("unquote api const %s: %v", name.Name, err)
						}
						consts[name.Name] = s
					}
				}
			}
		}
	}
	return consts
}

func hasFuncDecl(file *ast.File, name string) bool {
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == name {
			return true
		}
	}
	return false
}

func isErrorOnlyOutcomeReturn(body *ast.BlockStmt) bool {
	if len(body.List) != 1 {
		return false
	}
	ret, ok := body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	cl, ok := ret.Results[0].(*ast.CompositeLit)
	if !ok || !exprMatchesIdent(cl.Type, "outcome") {
		return false
	}
	if len(cl.Elts) != 1 {
		return false
	}
	kv, ok := cl.Elts[0].(*ast.KeyValueExpr)
	return ok && exprMatchesIdent(kv.Key, "err")
}

// TestWorkflowCoverageASTGate statically parses every multiplexed sub-action
// dispatch site (8 sites) and verifies 1-to-1 correspondence with the sub-tables
// in docs/workflow-entry-coverage.md, plus AST-verifies every recover branch,
// every background loop entrypoint in Execution outside HTTP, and every
// background goroutine launch file in internal/server.
func TestWorkflowCoverageASTGate(t *testing.T) {
	docBytes, err := os.ReadFile(filepath.Join("..", "..", "docs", "workflow-entry-coverage.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(docBytes)

	t.Run("review_actions_dispatch", func(t *testing.T) {
		fset, f := parseASTFile(t, "review_actions.go")
		codeKeys := extractActionDispatchKeys(t, fset, f, "review_actions.go", func(e ast.Expr) bool { return exprMatchesIdent(e, "action") }, nil)
		docKeys := extractDocSubTableKeys(t, doc, "\n| Review action |")
		assertKeySetsEqual(t, "review_actions.go action dispatch", codeKeys, docKeys)
	})

	t.Run("dispatches_dispatch", func(t *testing.T) {
		fset, f := parseASTFile(t, "dispatches.go")
		codeKeys := extractActionDispatchKeys(t, fset, f, "dispatches.go", func(e ast.Expr) bool { return exprMatchesIdent(e, "action") }, nil)
		docKeys := extractDocSubTableKeys(t, doc, "\n| Dispatch action |")
		assertKeySetsEqual(t, "dispatches.go action dispatch", codeKeys, docKeys)
	})

	t.Run("review_runtime_dispatch", func(t *testing.T) {
		fset, f := parseASTFile(t, "review_runtime.go")
		codeKeys := extractActionDispatchKeys(t, fset, f, "review_runtime.go", func(e ast.Expr) bool { return exprMatchesIdent(e, "action") }, nil)
		docKeys := extractDocSubTableKeys(t, doc, "\n| Review runtime action |")
		assertKeySetsEqual(t, "review_runtime.go action dispatch", codeKeys, docKeys)
	})

	t.Run("execution_actions_dispatch", func(t *testing.T) {
		apiConsts := loadAPIStringConstants(t, filepath.Join("..", "..", "api", "api.go"))
		fset, f := parseASTFile(t, "execution.go")
		codeKeys := extractActionDispatchKeys(t, fset, f, "execution.go", func(e ast.Expr) bool { return exprMatchesSelector(e, "u", "Action") }, apiConsts)
		docKeys := extractDocSubTableKeys(t, doc, "\n| Execution action |")
		assertKeySetsEqual(t, "execution.go u.Action dispatch", codeKeys, docKeys)
	})

	t.Run("integration_actions_dispatch", func(t *testing.T) {
		fset, f := parseASTFile(t, "integration.go")
		codeKeys := extractActionDispatchKeys(t, fset, f, "integration.go", func(e ast.Expr) bool { return exprMatchesSelector(e, "input", "Action") }, nil)
		docKeys := extractDocSubTableKeys(t, doc, "\n| Integration action |")
		assertKeySetsEqual(t, "integration.go input.Action dispatch", codeKeys, docKeys)
	})

	t.Run("review_plan_extension_fields", func(t *testing.T) {
		_, f := parseASTFile(t, filepath.Join("..", "board", "review_plan_extend.go"))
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

	t.Run("review_evidence_kind_dispatch", func(t *testing.T) {
		fset, f := parseASTFile(t, "review_evidence.go")
		codeKeys := extractActionDispatchKeys(t, fset, f, "review_evidence.go", func(e ast.Expr) bool {
			call, ok := e.(*ast.CallExpr)
			if !ok || !exprMatchesSelector(call.Fun, "r", "PathValue") || len(call.Args) != 1 {
				return false
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			return ok && lit.Kind == token.STRING && lit.Value == `"kind"`
		}, nil)
		docKeys := extractDocSubTableKeys(t, doc, "\n| Review evidence kind |")
		assertKeySetsEqual(t, "review_evidence.go kind dispatch", codeKeys, docKeys)
	})

	t.Run("group_recover_all_branches", func(t *testing.T) {
		fset, f := parseASTFile(t, "groups.go")
		var handlerBody *ast.BlockStmt
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !exprMatchesIdent(call.Fun, "route") || len(call.Args) != 2 {
				return true
			}
			bin, ok := call.Args[0].(*ast.BinaryExpr)
			if !ok || bin.Op != token.ADD {
				return true
			}
			lit, ok := bin.Y.(*ast.BasicLit)
			if !ok || lit.Value != `"/recover"` {
				return true
			}
			fnLit, ok := call.Args[1].(*ast.FuncLit)
			if !ok {
				t.Fatalf("groups.go /recover handler is not a FuncLit: %T", call.Args[1])
			}
			handlerBody = fnLit.Body
			return false
		})
		if handlerBody == nil {
			t.Fatal("failed to locate POST /recover handler in groups.go")
		}

		// Exhaustively classify EVERY top-level branch inside the /recover handler.
		// Any new `if` mode branch or `switch` statement immediately fails the gate.
		var codeKeys []string
		for _, stmt := range handlerBody.List {
			switch st := stmt.(type) {
			case *ast.SwitchStmt, *ast.TypeSwitchStmt:
				t.Fatalf("groups.go /recover (%s): unexpected switch statement; register new mode in AST gate and docs", fset.Position(st.Pos()))
			case *ast.IfStmt:
				if st.Else != nil {
					t.Fatalf("groups.go /recover (%s): unexpected else branch; classify explicitly", fset.Position(st.Pos()))
				}
				if isErrorOnlyOutcomeReturn(st.Body) {
					continue
				}
				// Non-error-guard branch must be a registered recovery mode!
				bin, ok := st.Cond.(*ast.BinaryExpr)
				if ok && bin.Op == token.NEQ && exprMatchesSelector(bin.X, "input", "Lost") && exprMatchesIdent(bin.Y, "nil") {
					hasLostCall := false
					ast.Inspect(st.Body, func(inner ast.Node) bool {
						if call, ok := inner.(*ast.CallExpr); ok && exprMatchesSelector(call.Fun, "p", "recoverLostMember") {
							hasLostCall = true
						}
						return true
					})
					if !hasLostCall {
						t.Fatalf("groups.go /recover (%s): input.Lost != nil branch does not call p.recoverLostMember", fset.Position(st.Pos()))
					}
					codeKeys = append(codeKeys, "lost")
				} else {
					t.Fatalf("groups.go /recover (%s): unregistered recovery mode branch in /recover handler", fset.Position(st.Pos()))
				}
			case *ast.ReturnStmt:
				hasOwned := false
				ast.Inspect(st, func(inner ast.Node) bool {
					if call, ok := inner.(*ast.CallExpr); ok && exprMatchesSelector(call.Fun, "p", "ownedRecoveryReady") {
						hasOwned = true
					}
					return true
				})
				if hasOwned {
					codeKeys = append(codeKeys, "owned")
				} else {
					t.Fatalf("groups.go /recover (%s): fall-through return does not invoke p.ownedRecoveryReady", fset.Position(st.Pos()))
				}
			}
		}
		docKeys := extractDocSubTableKeys(t, doc, "\n| Group recover mode |")
		assertKeySetsEqual(t, "groups.go /recover modes", codeKeys, docKeys)
	})

	t.Run("execution_outside_http_ast_verified_loops", func(t *testing.T) {
		// 1. AST-verify every documented background loop entrypoint in source code.
		type loopSpec struct {
			docLink  string
			srcPath  string
			funcName string
		}
		astLoops := []loopSpec{
			{"../internal/server/board_recovery.go", "board_recovery.go", "recoverBoardTransactions"},
			{"../internal/worker/worker.go", filepath.Join("..", "worker", "worker.go"), "Serve"},
			{"../internal/remote/integrate.go", filepath.Join("..", "remote", "integrate.go"), "Integrate"},
			{"../internal/board/prune.go", filepath.Join("..", "board", "prune.go"), "PruneArchived"},
			{"../internal/server/start_orders.go", "start_orders.go", "runStartOrderSweeps"},
			{"../internal/worker/host.go", filepath.Join("..", "worker", "host.go"), "supervise"},
			{"../internal/issue/result_sync.go", filepath.Join("..", "issue", "result_sync.go"), "InspectResult"},
			{"../internal/server/main.go", "main.go", "importBoard"},
			{"../internal/server/task_index.go", "task_index.go", "tryIndexRebuild"},
			{"../internal/server/project_reopen.go", "project_reopen.go", "reopenProject"},
		}
		codeLoopLinks := make(map[string]bool, len(astLoops))
		for _, ls := range astLoops {
			_, f := parseASTFile(t, ls.srcPath)
			if !hasFuncDecl(f, ls.funcName) {
				t.Fatalf("background loop entrypoint %s missing from AST of %s", ls.funcName, ls.srcPath)
			}
			codeLoopLinks[ls.docLink] = true
		}

		// 2. Parse the `## Execution outside HTTP` table row-by-row and column-by-column
		//    (extracting file links strictly from column 0, NEVER cross-row strings.Contains!).
		_, section, ok := strings.Cut(doc, "## Execution outside HTTP")
		if !ok {
			t.Fatal("missing `## Execution outside HTTP` section in docs/workflow-entry-coverage.md")
		}
		_, table, ok := strings.Cut(section, "\n| Starting point |")
		if !ok {
			t.Fatal("missing `| Starting point |` table under `## Execution outside HTTP`")
		}
		table, _, _ = strings.Cut(table, "\n\n")
		linkRE := regexp.MustCompile(`\[[^\]]+\]\(([^)#]+)`)
		docLoopLinks := make(map[string]bool)
		rowCount := 0
		for line := range strings.SplitSeq(table, "\n") {
			if !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "| ---") {
				continue
			}
			cols := strings.Split(strings.Trim(line, "|"), "|")
			if len(cols) != 3 {
				t.Fatalf("Execution outside HTTP malformed row (want 3 cols, got %d): %s", len(cols), line)
			}
			if strings.TrimSpace(cols[1]) == "" || strings.TrimSpace(cols[2]) == "" {
				t.Fatalf("Execution outside HTTP row has empty evidence/boundary column: %s", line)
			}
			rowCount++
			rowMatched := false
			for _, m := range linkRE.FindAllStringSubmatch(cols[0], -1) {
				target := m[1]
				resolved := filepath.Join("..", "..", "docs", filepath.FromSlash(target))
				if _, err := os.Stat(resolved); err != nil {
					t.Errorf("Execution outside HTTP row %d broken link %q: %v", rowCount, target, err)
				}
				if codeLoopLinks[target] {
					docLoopLinks[target] = true
					rowMatched = true
				}
			}
			if !rowMatched {
				t.Errorf("Execution outside HTTP row %d starting point links do not match any AST-verified loop: %s", rowCount, cols[0])
			}
		}
		if rowCount != len(astLoops) {
			t.Errorf("Execution outside HTTP row count = %d, want %d", rowCount, len(astLoops))
		}
		assertKeySetsEqual(t, "Execution outside HTTP AST loops vs doc table",
			slices.Sorted(maps.Keys(codeLoopLinks)),
			slices.Sorted(maps.Keys(docLoopLinks)))

		// 3. Scan EVERY non-test .go file in internal/server for background `go ...`
		//    launches so adding an undocumented background goroutine file fails the gate!
		allowedGoStmtFiles := map[string]bool{
			"server.go":               true, // runStartOrderSweeps
			"main.go":                 true, // foreground signal/shutdown & import interrupt
			"gc.go":                   true, // bounded GC worker coordination
			"gc_command.go":           true, // CLI GC progress/signal helper
			"import_emit.go":          true, // progress heartbeat ticker
			"import_stream.go":        true, // streaming upload pipe
			"import_upload_client.go": true, // streaming upload client pipe
		}
		entries, err := os.ReadDir(".")
		if err != nil {
			t.Fatal(err)
		}
		for _, ent := range entries {
			name := ent.Name()
			if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			fset, f := parseASTFile(t, name)
			ast.Inspect(f, func(n ast.Node) bool {
				if gs, ok := n.(*ast.GoStmt); ok {
					if !allowedGoStmtFiles[name] {
						t.Errorf("undocumented background goroutine in internal/server/%s (%s): add to Execution outside HTTP and AST gate",
							name, fset.Position(gs.Pos()))
					}
				}
				return true
			})
		}
	})
}
