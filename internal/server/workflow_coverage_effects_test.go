package server_test

import (
	"fmt"
	"go/ast"
	"slices"
	"strings"
)

// Include the receiving assignment or return, not just the callee. A closure
// is inspected with its own path, so don't duplicate its body in the parent.
func effectText(n ast.Node) string {
	if n == nil {
		return ""
	}
	var callbacks []*ast.FuncLit
	ast.Inspect(n, func(child ast.Node) bool {
		if lit, ok := child.(*ast.FuncLit); ok {
			callbacks = append(callbacks, lit)
			return false
		}
		return true
	})
	text := workflowExpr(n)
	for _, lit := range callbacks {
		text = strings.Replace(text, workflowExpr(lit), "<callback>", 1)
	}
	return strings.Join(strings.Fields(text), " ")
}

func workflowPath(stack []ast.Node) string {
	var parts []string
	var result ast.Node
	for i, n := range stack {
		var child ast.Node
		if i+1 < len(stack) {
			child = stack[i+1]
		}
		switch x := n.(type) {
		case *ast.FuncLit:
			if i > 0 {
				if c, ok := stack[i-1].(*ast.CallExpr); ok {
					parts = append(parts, "callback "+effectText(c.Fun))
				}
			}
			result = nil
		case *ast.BlockStmt:
			// Preserve position relative to early exits and preceding decisions.
			guards := 0
			for _, st := range x.List {
				if st == child {
					break
				}
				switch st.(type) {
				case *ast.IfStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt, *ast.ReturnStmt:
					guards++
				}
			}
			if guards > 0 {
				parts = append(parts, fmt.Sprintf("after %d", guards))
			}
		case *ast.IfStmt:
			branch := "if "
			if child == x.Else {
				branch = "else "
			} else if child == x.Init {
				branch = "init "
			} else if child == x.Cond {
				branch = "guard "
			}
			parts = append(parts, branch+effectText(x.Cond))
		case *ast.SwitchStmt:
			parts = append(parts, "switch "+effectText(x.Tag))
		case *ast.TypeSwitchStmt:
			parts = append(parts, "type "+effectText(x.Assign))
		case *ast.CaseClause:
			labels := []string{}
			for _, e := range x.List {
				labels = append(labels, effectText(e))
			}
			if len(labels) == 0 {
				parts = append(parts, "default")
			} else {
				parts = append(parts, "case "+strings.Join(labels, ", "))
			}
		case *ast.CommClause:
			parts = append(parts, "select "+effectText(x.Comm))
		case *ast.RangeStmt:
			parts = append(parts, "range "+effectText(x.X))
		case *ast.ForStmt:
			parts = append(parts, "for "+effectText(x.Cond))
		case *ast.AssignStmt, *ast.ReturnStmt, *ast.ExprStmt, *ast.GoStmt, *ast.DeferStmt, *ast.ValueSpec:
			result = n
		}
	}
	if result == nil {
		result = stack[len(stack)-1]
	}
	return strings.Join(append(parts, effectText(result)), " / ")
}

func workflowEffects(root ast.Node, required map[string]struct{}) []string {
	var stack []ast.Node
	var effects []string
	ast.Inspect(root, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		match := func(key string) {
			if _, ok := required[key]; ok {
				effects = append(effects, key+" @ "+workflowPath(stack))
			}
		}
		switch x := n.(type) {
		case *ast.CallExpr:
			match("call " + callTargetLabel(x.Fun))
		case *ast.SelectorExpr, *ast.Ident, *ast.AssignStmt, *ast.KeyValueExpr:
		default:
			return true
		}
		match("require " + workflowExpr(n))
		return true
	})
	return effects
}

func checkWorkflowEffects(root ast.Node, required map[string]struct{}, want []string) error {
	got := workflowEffects(root, required)
	if !slices.Equal(got, want) {
		return fmt.Errorf("workflow effects changed by path or result\n got %q\nwant %q", got, want)
	}
	return nil
}
