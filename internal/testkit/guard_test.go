package testkit_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

const (
	modulePath     = "github.com/dualface/kander/v2"
	testassertPath = modulePath + "/internal/testassert"
	testkitPath    = modulePath + "/internal/testkit"
)

// TestProductionCodeNeverImportsTestHelpers guarantees that no non-test Go file
// outside internal/testassert and internal/testkit imports either test helper
// package, and that the helper packages keep their pure-stdlib dependency
// boundary.
func TestProductionCodeNeverImportsTestHelpers(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	fset := token.NewFileSet()

	var violations []string
	var scanned int

	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		if d.IsDir() {
			switch d.Name() {
			case ".git", "worktrees", "vendor", "third_party", "node_modules", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(slashRel, ".go") || strings.HasSuffix(slashRel, "_test.go") {
			return nil
		}
		scanned++

		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		v, err := checkFileImports(slashRel, file)
		if err != nil {
			return err
		}
		violations = append(violations, v...)
		return nil
	})
	testassert.NoErr(t, err)
	testassert.True(t, scanned > 100, "expected to scan repository production Go files, got %d", scanned)
	if len(violations) > 0 {
		slices.Sort(violations)
		t.Fatalf("forbidden test helper imports:\n%s", strings.Join(violations, "\n"))
	}
}

func TestImportGuardCatchesViolations(t *testing.T) {
	cases := []struct {
		name string
		rel  string
		src  string
		want string
	}{
		{
			name: "prod_imports_testassert",
			rel:  "internal/board/bad.go",
			src:  "package board\nimport _ \"" + testassertPath + "\"\n",
			want: "production file imports",
		},
		{
			name: "prod_imports_testkit",
			rel:  "internal/config/bad.go",
			src:  "package config\nimport _ \"" + testkitPath + "\"\n",
			want: "production file imports",
		},
		{
			name: "testassert_imports_non_stdlib",
			rel:  "internal/testassert/bad.go",
			src:  "package testassert\nimport _ \"" + modulePath + "/internal/fs\"\n",
			want: "must depend only on stdlib",
		},
		{
			name: "testkit_imports_config",
			rel:  "internal/testkit/bad.go",
			src:  "package testkit\nimport _ \"" + modulePath + "/internal/config\"\n",
			want: "may only import stdlib and internal/testassert",
		},
	}
	fset := token.NewFileSet()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file, err := parser.ParseFile(fset, tc.rel, tc.src, parser.ImportsOnly)
			testassert.NoErr(t, err)
			got, err := checkFileImports(tc.rel, file)
			testassert.NoErr(t, err)
			testassert.Len(t, got, 1)
			testassert.Contains(t, got[0], tc.want)
		})
	}
}

func checkFileImports(slashRel string, file *ast.File) ([]string, error) {
	inTestAssert := strings.HasPrefix(slashRel, "internal/testassert/")
	inTestKit := strings.HasPrefix(slashRel, "internal/testkit/")
	var violations []string
	for _, spec := range file.Imports {
		imp, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, err
		}
		switch {
		case inTestAssert:
			if strings.Contains(imp, ".") {
				violations = append(violations, slashRel+": internal/testassert must depend only on stdlib, found "+imp)
			}
		case inTestKit:
			if strings.Contains(imp, ".") && imp != testassertPath {
				violations = append(violations, slashRel+": internal/testkit may only import stdlib and internal/testassert, found "+imp)
			}
		default:
			if imp == testassertPath || imp == testkitPath {
				violations = append(violations, slashRel+": production file imports "+imp)
			}
		}
	}
	return violations, nil
}
