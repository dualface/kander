package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCommittedPlanIsValid(t *testing.T) {
	plan, err := LoadPlan(filepath.Join("..", "..", filepath.FromSlash(defaultPlan)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, platform := range plan.Platforms {
		names = append(names, platform.Name)
	}
	if !slices.Equal(names, []string{"ubuntu", "macos", "windows"}) {
		t.Errorf("platforms %v, want ubuntu, macos, windows", names)
	}
}

func TestCommittedPlanUsesExistingPackagesAndTests(t *testing.T) {
	root := filepath.Join("..", "..")
	plan, err := LoadPlan(filepath.Join(root, filepath.FromSlash(defaultPlan)))
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]map[string]bool{}
	for _, platform := range plan.Platforms {
		for _, shard := range platform.Shards {
			for _, entry := range shard.Entries {
				dir := filepath.Join(root, filepath.FromSlash(entry.Package))
				if info, err := os.Stat(dir); err != nil || !info.IsDir() {
					t.Errorf("%s shard %s references missing package %s", platform.Name, shard.Name, entry.Package)
					continue
				}
				if len(entry.Tests) == 0 {
					continue
				}
				if _, ok := tests[dir]; !ok {
					tests[dir] = map[string]bool{}
					files, err := os.ReadDir(dir)
					if err != nil {
						t.Fatal(err)
					}
					for _, file := range files {
						if !strings.HasSuffix(file.Name(), "_test.go") {
							continue
						}
						source, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, file.Name()), nil, parser.SkipObjectResolution)
						if err != nil {
							t.Fatal(err)
						}
						for _, decl := range source.Decls {
							if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
								tests[dir][fn.Name.Name] = true
							}
						}
					}
				}
				for _, name := range entry.Tests {
					if !tests[dir][name] {
						t.Errorf("%s shard %s references missing test %s.%s", platform.Name, shard.Name, entry.Package, name)
					}
				}
			}
		}
	}
}

func validPlan() *Plan {
	return &Plan{Schema: 1, Platforms: []Platform{{
		Name: "ubuntu", OS: "ubuntu-latest", Parallel: 4, Timeout: "30m",
		Shards: []Shard{
			{Name: "1", Common: true, Rest: true, Entries: []Entry{{Package: "a"}, {Package: "b", Skip: []string{"TestX", "TestY"}}}},
			{Name: "2", Entries: []Entry{{Package: "b", Tests: []string{"TestY"}}}},
			{Name: "3", Entries: []Entry{{Package: "b", Tests: []string{"TestX"}}}},
		},
	}}}
}

func validPlanWithWhole() *Plan {
	plan := validPlan()
	plan.Platforms = append(plan.Platforms, Platform{Name: "macos", OS: "macos-latest", Parallel: 1, Timeout: "30m",
		Shards: []Shard{{Name: "1", Common: true, Rest: true, Entries: []Entry{{Package: "b"}}}}})
	return plan
}

func TestPlanValidateRefusesPlansThatDropTests(t *testing.T) {
	if err := validPlanWithWhole().Validate(); err != nil {
		t.Fatalf("the valid plan: %v", err)
	}
	for _, tc := range []struct {
		name   string
		change func(*Platform)
		want   string
	}{
		{"owner skips a test no entry runs", func(p *Platform) { p.Shards[0].Entries[1].Skip = []string{"TestX", "TestY", "TestZ"} }, "the owner skips"},
		{"a tests entry outside the owner's skip", func(p *Platform) { p.Shards[2].Entries[0].Tests = []string{"TestZ"} }, "the owner skips"},
		{"no owner", func(p *Platform) { p.Shards[0].Entries = p.Shards[0].Entries[:1] }, "0 owner entries"},
		{"two owners", func(p *Platform) {
			p.Shards[1].Entries = append(p.Shards[1].Entries, Entry{Package: "b", Skip: []string{"TestQ"}})
		}, "2 owner entries"},
		{"a test in two entries", func(p *Platform) { p.Shards[1].Entries[0].Tests = []string{"TestX", "TestY"} }, "in two tests entries"},
		{"whole and split", func(p *Platform) { p.Shards[1].Entries = append(p.Shards[1].Entries, Entry{Package: "b"}) }, "whole and split"},
		{"whole twice", func(p *Platform) { p.Shards[1].Entries = append(p.Shards[1].Entries, Entry{Package: "a"}) }, "listed whole 2 times"},
		{"tests and skip together", func(p *Platform) { p.Shards[1].Entries[0].Skip = []string{"TestX"} }, "both tests and skip"},
		{"no rest shard", func(p *Platform) { p.Shards[0].Rest = false }, "0 rest shards"},
		{"two common shards", func(p *Platform) { p.Shards[1].Common = true }, "2 common"},
		{"split package with a run filter", func(p *Platform) { p.Filters = map[string]Filter{"b": {Run: "^TestW"}} }, "cannot be split"},
		{"a pattern instead of a test name", func(p *Platform) { p.Shards[1].Entries[0].Tests = []string{"TestY.*"} }, "not a top-level test name"},
		{"an absolute package", func(p *Platform) { p.Shards[0].Entries[0].Package = "./a" }, "repository-relative"},
		{"a bad shard name", func(p *Platform) { p.Shards[1].Name = "Shard 2" }, "shard name"},
		{"an alone split entry", func(p *Platform) { p.Shards[1].Entries[0].Alone = true }, "alone is for a whole package"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := validPlanWithWhole()
			tc.change(&plan.Platforms[0])
			err := plan.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Validate() = %v, want an error with %q", err, tc.want)
			}
		})
	}
}

func TestPlanValidateKeepsASplitPackageWholeOnAnotherPlatform(t *testing.T) {
	plan := validPlan()
	err := plan.Validate()
	if err == nil || !strings.Contains(err.Error(), "package b is split on ubuntu and whole on no platform") {
		t.Fatalf("Validate() = %v, want the split package refused", err)
	}
	if err := validPlanWithWhole().Validate(); err != nil {
		t.Errorf("Validate() with b whole on macos = %v, want nil", err)
	}
}

func TestLoadPlanRefusesUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan.json")
	data := `{"schema":1,"platforms":[{"name":"u","os":"ubuntu-latest","parallel":1,"timeout":"1m","shards":[{"name":"1","common":true,"rest":true,"entries":[],"skips":["TestX"]}]}]}`
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPlan(path); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Errorf("LoadPlan() = %v, want an unknown field error", err)
	}
}
