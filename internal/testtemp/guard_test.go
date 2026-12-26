package testtemp

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	modulePath = "github.com/dualface/kander/v2"
	launchPath = modulePath + "/internal/launch"
	helperPath = modulePath + "/internal/testtemp"
)

func TestLaunchTestBinariesUseTestTemp(t *testing.T) {
	const deps = `{{.ImportPath}}{{"\t"}}{{join .Deps " "}}`
	var packages []string
	for line := range strings.Lines(goList(t, "-test", "-f", deps, "./...")) {
		path, imports, ok := strings.Cut(line, "\t")
		pkg, testBinary := strings.CutSuffix(path, ".test")
		if !ok || !testBinary {
			continue
		}
		// A dependency may be printed as "import/path [package.test]".
		for dep := range strings.FieldsSeq(imports) {
			if dep == launchPath {
				packages = append(packages, pkg)
				break
			}
		}
	}
	if !slices.Contains(packages, launchPath) {
		t.Fatalf("go list -test did not report a test binary linking %s for that package", launchPath)
	}

	const files = `{{.ImportPath}}{{"\t"}}{{.Dir}}{{range .TestGoFiles}}{{"\t"}}{{.}}{{end}}{{range .XTestGoFiles}}{{"\t"}}{{.}}{{end}}`
	var missing []string
	for line := range strings.Lines(goList(t, append([]string{"-f", files}, packages...)...)) {
		fields := strings.Split(strings.TrimRight(line, "\r\n"), "\t")
		if len(fields) < 2 {
			t.Fatalf("go list returned invalid package metadata: %q", line)
		}
		pkg, dir := fields[0], fields[1]
		if reason := missingTestTempCall(t, dir, fields[2:]); reason != "" {
			missing = append(missing, pkg+": "+reason)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("test binaries linking internal/launch must call testtemp.Run in TestMain:\n%s", strings.Join(missing, "\n"))
	}
}

func goList(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", append([]string{"list"}, args...)...)
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			t.Fatalf("go list %q: %v\n%s", args, err, exit.Stderr)
		}
		t.Fatalf("go list %q: %v", args, err)
	}
	return string(out)
}

func missingTestTempCall(t *testing.T, dir string, names []string) string {
	t.Helper()
	fset := token.NewFileSet()
	for _, name := range names {
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			main, ok := decl.(*ast.FuncDecl)
			if !ok || main.Recv != nil || main.Name.Name != "TestMain" {
				continue
			}
			if callsHelper(main.Body, helperName(file)) {
				return ""
			}
			return "TestMain does not call testtemp.Run"
		}
	}
	return "no TestMain"
}

func helperName(file *ast.File) string {
	for _, spec := range file.Imports {
		if path, err := strconv.Unquote(spec.Path.Value); err == nil && path == helperPath {
			if spec.Name != nil {
				return spec.Name.Name
			}
			return "testtemp"
		}
	}
	return ""
}

func callsHelper(body *ast.BlockStmt, name string) bool {
	if body == nil || name == "" || name == "_" || name == "." {
		return false
	}
	for node := range ast.Preorder(body) {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			continue
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if ok && sel.Sel.Name == "Run" {
			if ident, ok := sel.X.(*ast.Ident); ok && ident.Name == name {
				return true
			}
		}
	}
	return false
}
