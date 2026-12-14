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
			if strings.HasPrefix(line, "|") && !strings.HasPrefix(line, "| ---") {
				t.Fatalf("unkeyed row under %q: %s", headerPrefix, line)
			}
			continue
		}
		key, rest, ok := strings.Cut(row, "` |")
		if !ok || strings.Trim(strings.TrimSpace(rest), " |") == "" {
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
		if fn, ok := decl.(*ast.FuncDecl); ok {
			receiver, method, qualified := strings.Cut(name, ".")
			if !qualified && fn.Name.Name == name {
				return true
			}
			if qualified && fn.Name.Name == method && fn.Recv != nil && strings.TrimPrefix(workflowExpr(fn.Recv.List[0].Type), "*") == receiver {
				return true
			}
		}
	}
	return false
}

func exprHasCall(expr ast.Expr) bool {
	has := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if _, ok := n.(*ast.CallExpr); ok {
			has = true
			return false
		}
		return true
	})
	return has
}

func condOnlyPureChecks(expr ast.Expr) bool {
	allowed := true
	ast.Inspect(expr, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		// Only `r.PathValue("...")` is allowed inside an error-guard condition.
		if !exprMatchesSelector(call.Fun, "r", "PathValue") || len(call.Args) != 1 {
			allowed = false
			return false
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			allowed = false
			return false
		}
		return false
	})
	return allowed
}

func isDecodeErrInit(stmt ast.Stmt) bool {
	as, ok := stmt.(*ast.AssignStmt)
	if !ok || as.Tok != token.DEFINE || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
		return false
	}
	if !exprMatchesIdent(as.Lhs[0], "err") {
		return false
	}
	call, ok := as.Rhs[0].(*ast.CallExpr)
	return ok && exprMatchesIdent(call.Fun, "decode")
}

// isPureErrorGuardIf accepts ONLY side-effect-free validation guards of the form:
//   - `if err := decode(r, &input); err != nil { return outcome{err: err} }`
//   - `if <pure cond> { return outcome{err: apiError(...)} }`
//   - `if <pure cond> { return outcome{err: errOwnedRecoveryNotStopped()} }`
//
// Any arbitrary call (e.g. `p.forceRecoverGroup(input)` in `err`, `Init`, or `Cond`),
// extra statements in the body, or unknown error constructor fails the gate.
func isPureErrorGuardIf(st *ast.IfStmt) bool {
	if st.Else != nil || len(st.Body.List) != 1 {
		return false
	}
	hasDecodeInit := false
	if st.Init != nil {
		if !isDecodeErrInit(st.Init) {
			return false
		}
		hasDecodeInit = true
	}
	if !condOnlyPureChecks(st.Cond) {
		return false
	}
	ret, ok := st.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	cl, ok := ret.Results[0].(*ast.CompositeLit)
	if !ok || !exprMatchesIdent(cl.Type, "outcome") || len(cl.Elts) != 1 {
		return false
	}
	kv, ok := cl.Elts[0].(*ast.KeyValueExpr)
	if !ok || !exprMatchesIdent(kv.Key, "err") {
		return false
	}
	// Case 1: `err` bound directly by `err := decode(...)` in the same if-init.
	if exprMatchesIdent(kv.Value, "err") {
		return hasDecodeInit
	}
	// Case 2: whitelisted pure error constructor with zero side-effecting call args.
	call, ok := kv.Value.(*ast.CallExpr)
	if !ok {
		return false
	}
	fnIdent, ok := call.Fun.(*ast.Ident)
	if !ok {
		return false
	}
	pureErrConstructors := map[string]bool{
		"apiError":                   true,
		"errOwnedRecoveryNotStopped": true,
	}
	if !pureErrConstructors[fnIdent.Name] {
		return false
	}
	for _, arg := range call.Args {
		if exprHasCall(arg) {
			return false
		}
	}
	return true
}

func callTargetLabel(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		if id, ok := e.X.(*ast.Ident); ok {
			return id.Name + "." + e.Sel.Name
		}
		if sub, ok := e.X.(*ast.SelectorExpr); ok {
			return callTargetLabel(sub) + "." + e.Sel.Name
		}
		return "?." + e.Sel.Name
	case *ast.FuncLit:
		return "func()"
	default:
		return "unknown"
	}
}

func waitGroupGoBodyLabel(arg ast.Expr) string {
	fl, ok := arg.(*ast.FuncLit)
	if !ok {
		return callTargetLabel(arg)
	}
	if len(fl.Body.List) == 1 {
		if es, ok := fl.Body.List[0].(*ast.ExprStmt); ok {
			if call, ok := es.X.(*ast.CallExpr); ok {
				return callTargetLabel(call.Fun)
			}
		}
	}
	return "func()"
}

// TestWorkflowCoverageASTGate checks the action and business mode inventories
// against docs/workflow-entry-coverage.md. It also checks the recovery
// branches, the non-HTTP entrypoints and every server and worker launch.
func TestWorkflowCoverageASTGate(t *testing.T) {
	docBytes, err := os.ReadFile(filepath.Join("..", "..", "docs", "workflow-entry-coverage.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(docBytes)
	t.Run("http_business_modes", func(t *testing.T) { checkHTTPModes(t, doc) })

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
				if isPureErrorGuardIf(st) {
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
			{"../internal/worker/reclaim.go", filepath.Join("..", "worker", "reclaim.go"), "startReclaim"},
			{"../internal/remote/integrate.go", filepath.Join("..", "remote", "integrate.go"), "Integrate"},
			{"../internal/remote/gc.go", filepath.Join("..", "remote", "gc.go"), "Session.CollectGarbage"},
			{"../internal/board/prune.go", filepath.Join("..", "board", "prune.go"), "PruneArchived"},
			{"../internal/server/start_orders.go", "start_orders.go", "runStartOrderSweeps"},
			{"../internal/worker/host.go", filepath.Join("..", "worker", "host.go"), "supervise"},
			{"../internal/issue/result_sync.go", filepath.Join("..", "issue", "result_sync.go"), "InspectResult"},
			{"../internal/server/main.go", "main.go", "importBoard"},
			{"../internal/server/gc.go", "gc.go", "OfflineGC.Run"},
			{"../internal/server/gc.go", "gc.go", "Server.gcRoute"},
			{"../internal/servicectl/logcap.go", filepath.Join("..", "servicectl", "logcap.go"), "LogCapper.Run"},
			{"../internal/server/events.go", "events.go", "Server.runEventRetention"},
			{"../internal/server/task_index.go", "task_index.go", "tryIndexRebuild"},
			{"../internal/server/project_reopen.go", "project_reopen.go", "reopenProject"},
		}
		codeLoopLinks := make(map[string]bool, len(astLoops))
		for _, ls := range astLoops {
			_, f := parseASTFile(t, ls.srcPath)
			if !hasFuncDecl(f, ls.funcName) {
				t.Fatalf("background loop entrypoint %s missing from AST of %s", ls.funcName, ls.srcPath)
			}
			key := ls.docLink
			if strings.Contains(ls.funcName, ".") {
				key += "#" + ls.funcName
			}
			if codeLoopLinks[key] {
				t.Fatalf("duplicate loop key %s", key)
			}
			codeLoopLinks[key] = true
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
		linkRE := regexp.MustCompile(`\[([^\]]+)\]\(([^)#]+)`)
		docLoopLinks := make(map[string]bool)
		rowCount := 0
		for line := range strings.SplitSeq(table, "\n") {
			if !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "| ---") {
				continue
			}
			cols := strings.Split(strings.Trim(line, "|"), "|")
			if len(cols) != 4 {
				t.Fatalf("Execution outside HTTP malformed row (want 4 cols, got %d): %s", len(cols), line)
			}
			if strings.TrimSpace(cols[1]) == "" || strings.TrimSpace(cols[2]) == "" || strings.TrimSpace(cols[3]) == "" {
				t.Fatalf("Execution outside HTTP row has empty evidence/boundary column: %s", line)
			}
			rowCount++
			rowMatched := false
			for _, m := range linkRE.FindAllStringSubmatch(cols[0], -1) {
				target := m[2]
				resolved := filepath.Join("..", "..", "docs", filepath.FromSlash(target))
				if _, err := os.Stat(resolved); err != nil {
					t.Errorf("Execution outside HTTP row %d broken link %q: %v", rowCount, target, err)
				}
				if key := target + "#" + strings.TrimPrefix(m[1], "servicectl."); codeLoopLinks[key] {
					target = key
				}
				if codeLoopLinks[target] {
					if strings.Contains(target, "#") && docLoopLinks[target] {
						t.Errorf("duplicate entrypoint %s", target)
					}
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

		// 3. Package-wide scan of EVERY non-test .go file in internal/server for
		//    BOTH `go ...` (*ast.GoStmt) AND `*.Go(...)` (sync.WaitGroup.Go)
		//    launches keyed by exact `(file, enclosingFunc, callee)` signature
		//    and exact multiplicity, plus bidirectional coupling from every
		//    long-lived server background loop to `## Execution outside HTTP`.
		expectedLaunches := map[string]launchSpec{
			"server.go:Open:go:s.runStartOrderSweeps":                                                         {count: 1, docLink: "../internal/server/start_orders.go"},
			"server.go:Open:wg.Go:s.eventWorkers.Go(s.runEventRetention)":                                     {count: 1, docLink: "../internal/server/events.go#Server.runEventRetention"},
			"server.go:Open:wg.Go:s.openWorkers.Go(s.reopenProject)":                                          {count: 1, docLink: "../internal/server/project_reopen.go"},
			"startup_leases.go:enforceStartupLeasePublicationBarrier:wg.Go:s.openWorkers.Go(s.reopenProject)": {count: 1, docLink: "../internal/server/project_reopen.go"},
			"task_index.go:startIndexRebuild:wg.Go:p.server.indexWorkers.Go(p.rebuildIndex)":                  {count: 1, docLink: "../internal/server/task_index.go"},
			"gc.go:gcRoute:go:func()":                                                                         {count: 1, docLink: "../internal/server/gc.go#Server.gcRoute"},
			"gc_command.go:askGC:go:func()":                                                                   {count: 1},
			"import_emit.go:newImportEmitter:go:e.repeat":                                                     {count: 1},
			"import_stage.go:copyImportFiles:wg.Go:workers.Go(func())":                                        {count: 1},
			"import_stream.go:streamImport:go:func()":                                                         {count: 1},
			"import_upload_client.go:uploadImport:go:func()":                                                  {count: 1},
			"main.go:RunForeground:go:func()":                                                                 {count: 1},
			"main.go:RunForeground:go:LogCapper.Run":                                                          {count: 1, docLink: "../internal/servicectl/logcap.go#LogCapper.Run"},
			"main.go:watchImportInterrupt:go:func()":                                                          {count: 1},
		}
		checkGCEntrypoints(t)
		checkLaunches(t, ".", expectedLaunches, docLoopLinks)
		checkLaunches(t, filepath.Join("..", "worker"), workerLaunches(t, doc), docLoopLinks)
	})
}

type launchSpec struct {
	count   int
	docLink string // non-empty for long-lived background loops documented in Execution outside HTTP
}

// The inventory is an independent, count-sensitive contract. It includes
// platform-specific files even when the current build excludes them.
func workerLaunches(t *testing.T, doc string) map[string]launchSpec {
	t.Helper()
	const header = "### Worker goroutine launches\n\n| Launch site | Count | Lifetime |\n| --- | --- | --- |\n"
	_, table, ok := strings.Cut(doc, header)
	if !ok {
		t.Fatal("missing worker goroutine inventory")
	}
	table, _, _ = strings.Cut(table, "\n\n")
	launches := map[string]launchSpec{}
	for row := range strings.SplitSeq(table, "\n") {
		cols := strings.Split(strings.Trim(row, "|"), "|")
		if len(cols) != 3 || strings.TrimSpace(cols[2]) == "" {
			t.Fatalf("invalid worker launch row %q", row)
		}
		key := strings.Trim(strings.TrimSpace(cols[0]), "`")
		count, err := strconv.Atoi(strings.TrimSpace(cols[1]))
		if err != nil || count < 1 || launches[key].count != 0 {
			t.Fatalf("invalid count or duplicate worker launch %q", row)
		}
		launches[key] = launchSpec{count: count}
	}
	return launches
}

func checkLaunches(t *testing.T, dir string, expectedLaunches map[string]launchSpec, docLoopLinks map[string]bool) {
	t.Helper()
	actualLaunches := make(map[string]int)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		fset, f := parseASTFile(t, filepath.Join(dir, name))
		for _, decl := range f.Decls {
			enclosing := "<package>"
			if fn, ok := decl.(*ast.FuncDecl); ok {
				enclosing = fn.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.GoStmt:
					callee := callTargetLabel(node.Call.Fun)
					if name == "main.go" && enclosing == "RunForeground" && isLogCapperLaunch(node) {
						callee = "LogCapper.Run"
					}
					key := name + ":" + enclosing + ":go:" + callee
					actualLaunches[key]++
					if _, ok := expectedLaunches[key]; !ok {
						t.Errorf("undocumented goroutine launch %q (%s): register in Execution outside HTTP and AST gate",
							key, fset.Position(node.Pos()))
					}
				case *ast.CallExpr:
					se, ok := ast.Unparen(node.Fun).(*ast.SelectorExpr)
					if ok && se.Sel.Name == "Go" && len(node.Args) == 1 {
						key := name + ":" + enclosing + ":wg.Go:" + callTargetLabel(se) + "(" + waitGroupGoBodyLabel(node.Args[0]) + ")"
						actualLaunches[key]++
						if _, ok := expectedLaunches[key]; !ok {
							t.Errorf("undocumented WaitGroup.Go launch %q (%s): register in Execution outside HTTP and AST gate",
								key, fset.Position(node.Pos()))
						}
					}
				}
				return true
			})
		}
	}
	// Bidirectional check: every registered goroutine launch must exist with exact count,
	// and every long-lived background loop must be present in Execution outside HTTP.
	for key, spec := range expectedLaunches {
		if got := actualLaunches[key]; got != spec.count {
			t.Errorf("goroutine launch %q count = %d, want %d (update AST gate and Execution outside HTTP if changed)",
				key, got, spec.count)
		}
		if spec.docLink != "" && !docLoopLinks[spec.docLink] {
			t.Errorf("AST-discovered background loop %q expects %q in Execution outside HTTP doc table",
				key, spec.docLink)
		}
	}
}
