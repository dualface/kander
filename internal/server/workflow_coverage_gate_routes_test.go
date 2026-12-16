package server_test

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type workflowSite struct {
	file, target      string
	errors, successes int
	modes             map[string][]string
}

func workflowExpr(n ast.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	if err := format.Node(&b, token.NewFileSet(), n); err != nil {
		panic(err)
	}
	return b.String()
}

func workflowBody(f *ast.File, target string) (ast.Node, error) {
	var matches []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncDecl:
			if x.Name.Name == target {
				matches = append(matches, x.Body)
			}
		case *ast.ValueSpec:
			if len(x.Names) == 1 && x.Names[0].Name == target && len(x.Values) == 1 {
				matches = append(matches, x.Values[0])
			}
		case *ast.CallExpr:
			var index int
			switch callTargetLabel(x.Fun) {
			case "s.projectRoute":
				index = 1
			case "route", "mux.HandleFunc":
			default:
				return true
			}
			if len(x.Args) == index+2 && workflowExpr(x.Args[index]) == target {
				matches = append(matches, x.Args[index+1])
			}
		}
		return true
	})
	if len(matches) != 1 {
		return nil, fmt.Errorf("found %d declarations or callbacks for %s", len(matches), target)
	}
	return matches[0], nil
}

func workflowBranches(root ast.Node) []string {
	var out []string
	add := func(key string) { out = append(out, key) }
	if list, ok := root.(*ast.CompositeLit); ok {
		for _, elem := range list.Elts {
			add(workflowExpr(elem))
		}
		return out
	}
	ast.Inspect(root, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.IfStmt:
			add(workflowExpr(x.Cond))
			if x.Else != nil {
				add("else")
			}
		case *ast.SwitchStmt:
			add(strings.TrimSpace("switch " + workflowExpr(x.Tag)))
		case *ast.TypeSwitchStmt:
			add("type " + workflowExpr(x.Assign))
		case *ast.CaseClause:
			if len(x.List) == 0 {
				add("default")
			}
			for _, e := range x.List {
				add("case " + workflowExpr(e))
			}
		case *ast.CommClause:
			if x.Comm == nil {
				add("default")
			} else {
				add("case " + workflowExpr(x.Comm))
			}
		case *ast.RangeStmt:
			add("range " + workflowExpr(x.X))
		case *ast.ForStmt:
			add("for " + workflowExpr(x.Cond))
		case *ast.CallExpr:
			switch callTargetLabel(x.Fun) {
			case "s.projectRoute":
				add("route " + workflowExpr(x.Args[1]))
			case "route", "mux.HandleFunc":
				add("route " + workflowExpr(x.Args[0]))
			}
		}
		return true
	})
	return out
}

func checkWorkflowSite(site workflowSite, root ast.Node, expected []string) error {
	want := []string{}
	for range site.errors {
		want = append(want, "err != nil")
	}
	for range site.successes {
		want = append(want, "err == nil")
	}
	required := map[string]struct{}{}
	for key, conditions := range site.modes {
		if len(conditions) == 0 {
			return fmt.Errorf("empty mode %s", key)
		}
		for _, cond := range conditions {
			if strings.HasPrefix(cond, "call ") || strings.HasPrefix(cond, "require ") {
				required[cond] = struct{}{}
			} else {
				want = append(want, cond)
			}
		}
	}
	if err := checkWorkflowEffects(root, required, expected); err != nil {
		return err
	}
	got := workflowBranches(root)
	ast.Inspect(root, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			delete(required, "call "+callTargetLabel(x.Fun))
		case *ast.SelectorExpr, *ast.Ident, *ast.AssignStmt, *ast.KeyValueExpr:
		default:
			return true
		}
		delete(required, "require "+workflowExpr(n))
		return true
	})
	if len(required) > 0 {
		return fmt.Errorf("missing %q", slices.Sorted(maps.Keys(required)))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		return fmt.Errorf("branches changed\n AST: %q\n inventory: %q", got, want)
	}
	return nil
}

func checkHTTPModes(t *testing.T, doc string) {
	t.Helper()
	files := map[string]*ast.File{}
	httpKeys, collab := map[string]bool{}, map[string]bool{}
	for _, site := range workflowSites {
		if files[site.file] == nil {
			_, files[site.file] = parseASTFile(t, site.file)
		}
		file := files[site.file]
		root, err := workflowBody(file, site.target)
		if err != nil {
			t.Errorf("%s: %v", site.file, err)
			continue
		}
		if site.target == "reviewWriteChecked" && hasFuncDecl(file, "reviewWriteCheckedLocked") {
			delegated := false
			ast.Inspect(root, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok && exprMatchesSelector(c.Fun, "p", "reviewWriteCheckedLocked") {
					delegated = true
				}
				return true
			})
			if !delegated {
				t.Error("reviewWriteChecked does not reach its locked continuation")
			}
			locked, err := workflowBody(file, "reviewWriteCheckedLocked")
			if err != nil {
				t.Fatal(err)
			}
			root = &ast.BlockStmt{List: []ast.Stmt{root.(*ast.BlockStmt), locked.(*ast.BlockStmt)}}
		}
		if err := checkWorkflowSite(site, root, workflowEffectPaths[site.file+" "+site.target]); err != nil {
			t.Errorf("%s %s: %v", site.file, site.target, err)
			continue
		}
		for key := range site.modes {
			if k, ok := strings.CutPrefix(key, "collab/"); ok {
				collab[k] = true
			} else {
				httpKeys[key] = true
			}
		}
	}
	assertKeySetsEqual(t, "HTTP business modes", slices.Sorted(maps.Keys(httpKeys)), extractDocSubTableKeys(t, doc, "\n| HTTP mode |"))
	actions, err := collaborationActions(files["requests.go"])
	if err != nil {
		t.Fatal(err)
	}
	assertKeySetsEqual(t, "Collaboration handlers", actions, slices.Sorted(maps.Keys(collab)))
	assertKeySetsEqual(t, "Collaboration actions", actions, extractDocSubTableKeys(t, doc, "\n| Collaboration action |"))
}

func TestWorkflowModeDrift(t *testing.T) {
	site := workflowSite{file: "fixture.go", target: "routeHandler", modes: map[string][]string{"accept": {"req.Accept", "call p.accept", "else", "call p.deferRequest"}}}
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"exact", "if req.Accept { p.accept() } else { p.deferRequest() }", true},
		{"swapped effects", "if req.Accept { p.deferRequest() } else { p.accept() }", false},
		{"changed parameter", "if req.Accept { p.accept(false) } else { p.deferRequest() }", false},
		{"discarded result", "if req.Accept { _ = p.accept() } else { p.deferRequest() }", false},
		{"new nested mode", "if req.Accept { if req.Fast { return }; p.accept() } else { p.deferRequest() }", false},
		{"removed branch", "if req.Accept { p.accept() }; p.deferRequest()", false},
		{"retargeted effect", "if req.Accept { p.reject() } else { p.deferRequest() }", false},
		{"duplicate guard", "if req.Accept { p.accept() } else { p.deferRequest() }; if req.Accept { return }", false},
		{"new switch", "if req.Accept { p.accept() } else { p.deferRequest() }; switch req.Mode { case 2: return }", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := parser.ParseFile(token.NewFileSet(), site.file, "package fixture; func routeHandler(){"+tc.body+"}", 0)
			if err != nil {
				t.Fatal(err)
			}
			root, err := workflowBody(f, site.target)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"call p.accept @ if req.Accept / p.accept()", "call p.deferRequest @ else req.Accept / p.deferRequest()"}
			if err := checkWorkflowSite(site, root, want); (err == nil) != tc.valid {
				t.Fatalf("want valid=%t, got %v", tc.valid, err)
			}
		})
	}
}

func isLogCapperLaunch(goStmt *ast.GoStmt) bool {
	fn, ok := goStmt.Call.Fun.(*ast.FuncLit)
	if !ok {
		return false
	}
	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if _, nested := n.(*ast.FuncLit); nested {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 || !exprMatchesSelector(call.Args[0], "s", "shutdown") {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Run" {
			return true
		}
		receiver, ok := sel.X.(*ast.CompositeLit)
		if ok && exprMatchesSelector(receiver.Type, "servicectl", "LogCapper") {
			found = true
		}
		return true
	})
	return found
}

func checkGCEntrypoints(t *testing.T) {
	t.Helper()
	for _, check := range []struct{ file, fn, call string }{
		{"gc_command.go", "gcExecutorFor", "OpenOfflineGC(dir, version.String())"},
		{"gc_command.go", "gcExecutorFor", "offline.Run(ctx, r)"},
		{"gc.go", "Run", "run.run(ctx, o)"},
		{"gc.go", "gcRoute", "run.run(s.shutdown, o)"},
		{"gc.go", "dryRunReadTx", "g.compactStore(ctx, dbPath, r, nil, compOpts)"},
		{"gc.go", "runStore", "g.compactStore(ctx, store.Path(), nil, tx, compOpts)"},
	} {
		_, f := parseASTFile(t, check.file)
		root, err := workflowBody(f, check.fn)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		countCalls := func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && workflowExpr(call) == check.call {
				count++
			}
			return true
		}
		if check.fn == "gcRoute" {
			ast.Inspect(root, func(n ast.Node) bool {
				if launch, ok := n.(*ast.GoStmt); ok {
					ast.Inspect(launch.Call, countCalls)
					return false
				}
				return true
			})
		} else {
			ast.Inspect(root, countCalls)
		}
		if count != 1 {
			t.Errorf("%s %s: found %d calls to %s", check.file, check.fn, count, check.call)
		}
	}
	checkGCCompactionDispatch(t)
}

func checkGCCompactionDispatch(t *testing.T) {
	t.Helper()
	_, gcFile := parseASTFile(t, "gc.go")
	bodyNode, err := workflowBody(gcFile, "compactStore")
	if err != nil {
		t.Fatal(err)
	}
	body, ok := bodyNode.(*ast.BlockStmt)
	if !ok {
		t.Fatalf("gc.go compactStore: expected block body, got %T", bodyNode)
	}
	var writeBranchCalls, writeBranchDryCalls, dryBranchCalls, dryBranchWriteCalls int
	var foundTxIf, writeBranchReturns bool
	countIn := func(n ast.Node, target string) int {
		hits := 0
		ast.Inspect(n, func(cur ast.Node) bool {
			if call, ok := cur.(*ast.CallExpr); ok && workflowExpr(call) == target {
				hits++
			}
			return true
		})
		return hits
	}
	for _, stmt := range body.List {
		if ifStmt, ok := stmt.(*ast.IfStmt); ok && workflowExpr(ifStmt.Cond) == "tx != nil" {
			foundTxIf = true
			writeBranchCalls += countIn(ifStmt.Body, "tx.CompactReviewRuns(compOpts)")
			writeBranchDryCalls += countIn(ifStmt.Body, "r.DryRunCompactReviewRuns(compOpts)")
			if n := len(ifStmt.Body.List); n > 0 {
				_, writeBranchReturns = ifStmt.Body.List[n-1].(*ast.ReturnStmt)
			}
			if ifStmt.Else != nil {
				writeBranchReturns = true
				dryBranchCalls += countIn(ifStmt.Else, "r.DryRunCompactReviewRuns(compOpts)")
				dryBranchWriteCalls += countIn(ifStmt.Else, "tx.CompactReviewRuns(compOpts)")
			}
			continue
		}
		dryBranchCalls += countIn(stmt, "r.DryRunCompactReviewRuns(compOpts)")
		dryBranchWriteCalls += countIn(stmt, "tx.CompactReviewRuns(compOpts)")
	}
	if !foundTxIf || !writeBranchReturns || writeBranchCalls != 1 || writeBranchDryCalls != 0 || dryBranchCalls != 1 || dryBranchWriteCalls != 0 {
		t.Errorf("gc.go compactStore branch dispatch drift: txIf=%v returns=%v write=(%d,%d) dry=(%d,%d)",
			foundTxIf, writeBranchReturns, writeBranchCalls, writeBranchDryCalls, dryBranchCalls, dryBranchWriteCalls)
	}
	_, compFile := parseASTFile(t, filepath.Join("..", "board", "sqlite_compaction.go"))
	for _, decl := range []string{"Tx.CompactReviewRuns", "ReadTx.DryRunCompactReviewRuns"} {
		if !hasFuncDecl(compFile, decl) {
			t.Errorf("board/sqlite_compaction.go missing expected compaction method %s", decl)
		}
	}
}

func collaborationActions(file *ast.File) ([]string, error) {
	actions := map[string]string{
		"newRequestKernel(frame, nil).step(create)": "create",
		"newRequestKernel(frame, nil).accepts(frame.bindEvent(input.Dispatch.TaskID == normalized, input.CardRevision))": "bind",
		"slot.step(serverproposal.Admit{})":     "slot",
		"slot.accepts(serverproposal.Repeat{})": "slot",
		"newRequestKernel(oldFrame, &old).accepts(oldFrame.recreateEvent(facts, input.TargetGeneration, same))": "slot",
		"checkFixProposal(tx, *input.Dispatch)": "fix",
		"k.step(same)":                          "answer",
		"k.step(change)":                        "answer",
		"newRequestKernel(frame, &request).step(frame.supersedeEvent())": "supersede",
	}
	keys := map[string]bool{}
	var unknown []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, method := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !exprMatchesIdent(ast.Unparen(call.Fun), "checkFixProposal") && (!method || sel.Sel.Name != "step" && sel.Sel.Name != "accepts") {
			return true
		}
		signature := workflowExpr(call)
		if key, ok := actions[signature]; ok {
			keys[key] = true
			delete(actions, signature)
		} else {
			unknown = append(unknown, signature)
		}
		return true
	})
	if len(actions) > 0 || len(unknown) > 0 {
		return nil, fmt.Errorf("collaboration calls missing %q, unclassified or repeated %q", slices.Sorted(maps.Keys(actions)), unknown)
	}
	return slices.Sorted(maps.Keys(keys)), nil
}

func TestWorkflowCollaborationDrift(t *testing.T) {
	_, f := parseASTFile(t, "requests.go")
	if _, err := collaborationActions(f); err != nil {
		t.Fatal(err)
	}
	added, err := parser.ParseFile(token.NewFileSet(), "new.go", "package server;func extra(){ k.step(newAction) }", 0)
	if err != nil {
		t.Fatal(err)
	}
	f.Decls = append(f.Decls, added.Decls...)
	if _, err := collaborationActions(f); err == nil {
		t.Fatal("unregistered kernel action was accepted")
	}
	f.Decls = slices.DeleteFunc(f.Decls, func(d ast.Decl) bool {
		fn, ok := d.(*ast.FuncDecl)
		return ok && (fn.Name.Name == "extra" || fn.Name.Name == "answerRequest")
	})
	if _, err := collaborationActions(f); err == nil {
		t.Fatal("deleted answer dispatch was accepted")
	}
}

func TestWorkflowSwitchEffectDrift(t *testing.T) {
	site := workflowSite{file: "fixture.go", target: "handler", modes: map[string][]string{
		"accept": {"switch mode", "case 1", "call p.accept"},
		"defer":  {"case 2", "call p.deferRequest"},
	}}
	want := []string{"call p.accept @ switch mode / case 1 / return p.accept(req)", "call p.deferRequest @ switch mode / case 2 / return p.deferRequest(req)"}
	for _, tc := range []struct {
		name, first, second string
		valid               bool
	}{
		{"aligned", "return p.accept(req)", "return p.deferRequest(req)", true},
		{"swapped", "return p.deferRequest(req)", "return p.accept(req)", false},
		{"wrong input", "return p.accept(other)", "return p.deferRequest(req)", false},
		{"ignored result", "p.accept(req); return nil", "return p.deferRequest(req)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := parser.ParseFile(token.NewFileSet(), site.file, "package fixture;func handler()error{switch mode{case 1:"+tc.first+";case 2:"+tc.second+"};return nil}", 0)
			if err != nil {
				t.Fatal(err)
			}
			root, err := workflowBody(f, site.target)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkWorkflowSite(site, root, want); (err == nil) != tc.valid {
				t.Fatalf("want valid=%t, got %v", tc.valid, err)
			}
		})
	}
}
