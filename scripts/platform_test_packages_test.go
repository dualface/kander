package scripts

import (
	"bytes"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var platformPackagesOtherSteps = []string{"internal/board", "internal/remote"}

var platformPackagesImportsRefused = []string{"os/exec", "syscall", "net", "net/http/httptest"}

func platformPackagesSkip(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("platform-test-packages.sh runs in its own release-gate.yml step on Windows, which fails on a script error; not run here")
	}
	for _, tool := range []string{"bash", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("platform-test-packages.sh needs %s, which is not on PATH", tool)
		}
	}
}

func platformPackagesRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve the repository root: %v", err)
	}
	return root
}

func platformPackagesRun(t *testing.T, env []string, args ...string) ([]string, int, string) {
	t.Helper()
	root := platformPackagesRoot(t)
	cmd := exec.Command("bash", append([]string{filepath.Join(root, "scripts", "platform-test-packages.sh")}, args...)...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("run platform-test-packages.sh: %v", err)
		}
		code = exitErr.ExitCode()
	}
	return strings.Fields(stdout.String()), code, stderr.String()
}

var platformPackagesGOOS = []string{"linux", "darwin", "windows"}

func platformPackagesMust(t *testing.T, goos string, args ...string) []string {
	t.Helper()
	out, code, stderr := platformPackagesRun(t, []string{"GOOS=" + goos}, args...)
	if code != 0 {
		t.Fatalf("GOOS=%s platform-test-packages.sh %v exited %d: %s", goos, args, code, stderr)
	}
	return out
}

func platformPackagesGo(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go %s: %v: %s", strings.Join(args, " "), err, stderr.String())
	}
	return string(out)
}

func platformPackagesRel(module, importPath string) string {
	return strings.TrimPrefix(importPath, module+"/")
}

func platformPackagesNameSuffix(t *testing.T, root string) *regexp.Regexp {
	t.Helper()
	seen := map[string]bool{"unix": true}
	for line := range strings.Lines(platformPackagesGo(t, root, nil, "tool", "dist", "list")) {
		goos, goarch, ok := strings.Cut(strings.TrimSpace(line), "/")
		if !ok {
			t.Fatalf("unexpected go tool dist list line %q", line)
		}
		seen[goos] = true
		seen[goarch] = true
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, regexp.QuoteMeta(name))
	}
	slices.Sort(names)
	alt := strings.Join(names, "|")
	return regexp.MustCompile(`_(` + alt + `)(_(` + alt + `))?(_test)?\.go$`)
}

func TestPlatformPackagesLinuxOnlyMeetTheRule(t *testing.T) {
	platformPackagesSkip(t)
	root := platformPackagesRoot(t)
	module := strings.TrimSpace(platformPackagesGo(t, root, nil, "list", "-m"))
	suffix := platformPackagesNameSuffix(t, root)

	listed := map[string]bool{}
	var linuxOnly []string
	for _, goos := range platformPackagesGOOS {
		for _, importPath := range platformPackagesMust(t, goos, "--linux-only") {
			rel := platformPackagesRel(module, importPath)
			if !listed[rel] {
				listed[rel] = true
				linuxOnly = append(linuxOnly, importPath)
			}
		}
	}
	for _, importPath := range linuxOnly {
		rel := platformPackagesRel(module, importPath)
		t.Run(rel, func(t *testing.T) {
			dir := filepath.Join(root, filepath.FromSlash(rel))
			files, err := filepath.Glob(filepath.Join(dir, "*.go"))
			if err != nil || len(files) == 0 {
				t.Fatalf("no .go files in %s: %v", rel, err)
			}
			for _, file := range files {
				name := filepath.Base(file)
				if suffix.MatchString(name) {
					t.Errorf("%s/%s: the file name carries a GOOS or GOARCH suffix", rel, name)
				}
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				for n, line := range strings.Split(string(data), "\n") {
					if strings.HasPrefix(line, "//go:build") || strings.HasPrefix(line, "// +build") {
						t.Errorf("%s/%s:%d: a build constraint: %s", rel, name, n+1, line)
					}
					if strings.Contains(line, "runtime.GOOS") {
						t.Errorf("%s/%s:%d: runtime.GOOS: %s", rel, name, n+1, strings.TrimSpace(line))
					}
				}
				parsed, err := parser.ParseFile(token.NewFileSet(), file, data, parser.ImportsOnly)
				if err != nil {
					t.Fatal(err)
				}
				for _, spec := range parsed.Imports {
					path, err := strconv.Unquote(spec.Path.Value)
					if err != nil {
						t.Fatal(err)
					}
					if slices.Contains(platformPackagesImportsRefused, path) || strings.HasPrefix(path, "golang.org/x/sys") {
						t.Errorf("%s/%s: imports %s", rel, name, path)
					}
				}
			}

			for _, goos := range platformPackagesGOOS {
				deps := platformPackagesGo(t, root, []string{"GOOS=" + goos},
					"list", "-test", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "./"+rel)
				for dep := range strings.FieldsSeq(deps) {
					if dep != module && !strings.HasPrefix(dep, module+"/") {
						continue
					}
					depRel := platformPackagesRel(module, dep)
					depRel, _, _ = strings.Cut(depRel, " [")
					depRel = strings.TrimSuffix(strings.TrimSuffix(depRel, ".test"), "_test")
					if !listed[depRel] {
						t.Errorf("%s: its GOOS=%s test build depends on %s, which is not platform-neutral", rel, goos, depRel)
					}
				}
			}
		})
	}
}

func TestPlatformPackagesPartition(t *testing.T) {
	platformPackagesSkip(t)
	root := platformPackagesRoot(t)
	module := strings.TrimSpace(platformPackagesGo(t, root, nil, "list", "-m"))
	var others []string
	for _, rel := range platformPackagesOtherSteps {
		others = append(others, module+"/"+rel)
	}
	for _, goos := range platformPackagesGOOS {
		t.Run(goos, func(t *testing.T) {
			all := strings.Fields(platformPackagesGo(t, root, []string{"GOOS=" + goos}, "list", "./..."))
			linuxOnly := platformPackagesMust(t, goos, "--linux-only")
			services := platformPackagesMust(t, goos)
			owner := map[string]string{}
			for group, packages := range map[string][]string{"linux-only": linuxOnly, "services": services, "other steps": others} {
				for _, importPath := range packages {
					if previous, ok := owner[importPath]; ok {
						t.Errorf("%s is in both %s and %s", importPath, previous, group)
					}
					owner[importPath] = group
				}
			}
			for _, importPath := range all {
				if _, ok := owner[importPath]; !ok {
					t.Errorf("%s is in no list", importPath)
				}
			}
			if len(owner) != len(all) {
				t.Errorf("the lists name %d packages, go list ./... has %d", len(owner), len(all))
			}

			for _, want := range []struct {
				importPath string
				group      string
			}{
				{module + "/internal/statemachine/executionledger", "linux-only"},
				{module + "/internal/version", "linux-only"},
				{module + "/internal/i18n", "linux-only"},
				{module + "/internal/remote", "other steps"},
				{module + "/internal/board/boardtest", "services"},
				{module + "/internal/board", "other steps"},
			} {
				if owner[want.importPath] != want.group {
					t.Errorf("%s is in %q, want %q", want.importPath, owner[want.importPath], want.group)
				}
			}
		})
	}
}

func TestPlatformPackagesFailLoudly(t *testing.T) {
	platformPackagesSkip(t)
	fakeBin := t.TempDir()
	fake := "#!/bin/sh\necho 'fake go: refusing' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(fakeBin, "go"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	path := "PATH=" + fakeBin + string(os.PathListSeparator) + os.Getenv("PATH")
	for _, args := range [][]string{nil, {"--linux-only"}} {
		out, code, _ := platformPackagesRun(t, []string{path}, args...)
		if code == 0 || len(out) != 0 {
			t.Errorf("args %v with a failing go: exit %d, stdout %v, want a non-zero exit and no output", args, code, out)
		}
	}
	if _, code, _ := platformPackagesRun(t, nil, "--bogus"); code != 2 {
		t.Errorf("an unknown argument exited %d, want 2", code)
	}
	if _, code, _ := platformPackagesRun(t, nil, "--linux-only", "extra"); code != 2 {
		t.Errorf("an extra argument exited %d, want 2", code)
	}
}
