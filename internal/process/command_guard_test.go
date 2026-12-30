package process

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type execCommandAllowKey struct {
	file  string
	owner string
}

var allowedWindowsDirectExecCommands = map[execCommandAllowKey]bool{
	{file: "internal/process/command_windows.go", owner: "Command"}:          true,
	{file: "internal/process/command_windows.go", owner: "CommandContext"}:   true,
	{file: "internal/process/command_windows.go", owner: "CommandNoConsole"}: true,
	{file: "internal/launch/exec.go", owner: "startProcess"}:                 true,
	{file: "internal/install/handoff_windows.go", owner: "defaultHandoff"}:   true,
	{file: "internal/install/update.go", owner: "runBrewUpdate"}:             true,
	{file: "internal/menu/options_helpers.go", owner: "installTmux"}:         true,
	{file: "internal/menu/path_kanders.go", owner: "execBrewUpgrade"}:        true,
	{file: "internal/menu/terminal_tools.go", owner: "runHerdrInstaller"}:    true,
	{file: "internal/remote/shared_writer.go", owner: "RunSharedWriter"}:     true,
	{file: "internal/tui/issues.go", owner: "openExternalURL"}:               true,
	{file: "internal/web/cmd.go", owner: "defaultBrowserCommand"}:            true,
}

func TestWindowsProductionPackagesUseProcessCommand(t *testing.T) {
	const modulePath = "github.com/dualface/kander/v2"
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	const format = `{{.ImportPath}}{{"\t"}}{{.Dir}}{{range .GoFiles}}{{"\t"}}{{.}}{{end}}`
	cmd := exec.CommandContext(t.Context(), "go", "list", "-f", format, "./...")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "GOOS=windows")
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("go list GOOS=windows: %v\n%s", err, exit.Stderr)
		}
		t.Fatalf("go list GOOS=windows: %v", err)
	}

	fset := token.NewFileSet()
	matched := make(map[execCommandAllowKey]bool, len(allowedWindowsDirectExecCommands))
	var violations []string
	var scannedPackages int
	sawProcessPackage := false

	for line := range strings.Lines(string(out)) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			t.Fatalf("invalid go list line: %q", line)
		}
		importPath, dir, files := fields[0], fields[1], fields[2:]
		if importPath == modulePath+"/internal/testkit" ||
			strings.HasPrefix(importPath, modulePath+"/internal/testkit/") ||
			importPath == modulePath+"/scripts" ||
			strings.HasPrefix(importPath, modulePath+"/scripts/") {
			continue
		}
		scannedPackages++
		if importPath == modulePath+"/internal/process" {
			sawProcessPackage = true
		}
		for _, name := range files {
			absPath := filepath.Join(dir, name)
			relPath, err := filepath.Rel(repoRoot, absPath)
			if err != nil {
				t.Fatal(err)
			}
			relPath = filepath.ToSlash(relPath)
			file, err := parser.ParseFile(fset, absPath, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatalf("parse %s: %v", relPath, err)
			}
			execAlias, dotImport := findOSExecImport(file)
			if execAlias == "" && !dotImport {
				continue
			}
			inspectDirectExecCalls(fset, file, relPath, execAlias, dotImport, matched, &violations)
		}
	}

	if scannedPackages == 0 || !sawProcessPackage {
		t.Fatalf("unexpected go list scan: scannedPackages=%d sawProcessPackage=%v", scannedPackages, sawProcessPackage)
	}

	var stale []string
	for key := range allowedWindowsDirectExecCommands {
		if !matched[key] {
			stale = append(stale, fmt.Sprintf("%s (%s)", key.file, key.owner))
		}
	}
	slices.Sort(violations)
	slices.Sort(stale)

	if len(violations) > 0 {
		t.Fatalf("unauthorized direct os/exec.Command calls in Windows production packages (use process.Command, process.CommandContext, or process.CommandNoConsole):\n%s", strings.Join(violations, "\n"))
	}
	if len(stale) > 0 {
		t.Fatalf("stale entries in allowedWindowsDirectExecCommands:\n%s", strings.Join(stale, "\n"))
	}
}

func findOSExecImport(file *ast.File) (alias string, dot bool) {
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || path != "os/exec" {
			continue
		}
		if spec.Name == nil {
			return "exec", false
		}
		switch spec.Name.Name {
		case ".":
			return "", true
		case "_":
			return "", false
		default:
			return spec.Name.Name, false
		}
	}
	return "", false
}

func inspectDirectExecCalls(
	fset *token.FileSet,
	file *ast.File,
	relPath string,
	execAlias string,
	dotImport bool,
	matched map[execCommandAllowKey]bool,
	violations *[]string,
) {
	checkNode := func(owner string, root ast.Node) {
		if root == nil {
			return
		}
		for node := range ast.Preorder(root) {
			var (
				fnName string
				pos    token.Pos
			)
			switch n := node.(type) {
			case *ast.SelectorExpr:
				if execAlias != "" && (n.Sel.Name == "Command" || n.Sel.Name == "CommandContext") {
					if ident, ok := n.X.(*ast.Ident); ok && ident.Name == execAlias {
						fnName = n.Sel.Name
						pos = n.Pos()
					}
				}
			case *ast.CallExpr:
				if dotImport {
					if ident, ok := n.Fun.(*ast.Ident); ok && (ident.Name == "Command" || ident.Name == "CommandContext") {
						fnName = ident.Name
						pos = n.Pos()
					}
				}
			}
			if fnName == "" {
				continue
			}
			key := execCommandAllowKey{file: relPath, owner: owner}
			if allowedWindowsDirectExecCommands[key] {
				matched[key] = true
				continue
			}
			loc := fset.Position(pos)
			*violations = append(*violations, fmt.Sprintf("%s:%d (%s): direct os/exec.%s", relPath, loc.Line, owner, fnName))
		}
	}

	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			checkNode(d.Name.Name, d.Body)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, value := range vs.Values {
					owner := "<init>"
					if i < len(vs.Names) {
						owner = vs.Names[i].Name
					} else if len(vs.Names) > 0 {
						owner = vs.Names[0].Name
					}
					checkNode(owner, value)
				}
			}
		}
	}
}
