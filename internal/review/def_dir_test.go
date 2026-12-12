package review

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
)

func TestReviewDefDirExpansionAndProgramResolution(t *testing.T) {
	defDir := t.TempDir()
	scriptName := "rev.sh"
	if runtime.GOOS == "windows" {
		// Use a direct executable on Windows. Batch-script argument
		// framing has its own tests in the process package.
		scriptName = "rev.exe"
	}
	scriptPath := filepath.Join(defDir, scriptName)
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	def := config.AgentDefinition{
		Name:          "customrev",
		Path:          "customrev",
		DefinitionDir: defDir,
		Args: config.AgentArgs{
			Review: []string{"--cfg", "{def_dir}/review.json", "{instruction}"},
		},
		Review: &config.AgentReview{
			Path: "{def_dir}/" + scriptName,
			Env:  map[string]string{"PLUGIN_ROOT": "{def_dir}"},
			CWD:  config.ReviewCWDRoot,
		},
	}

	prog, err := config.ResolveReviewProgram(def)
	if err != nil || prog == nil || prog.Path != scriptPath {
		t.Fatalf("ResolveReviewProgram = %v, %v; want %q", prog, err, scriptPath)
	}

	ctx := reviewContext{
		agent:       "customrev",
		root:        t.TempDir(),
		instruction: "review this",
		program:     *prog,
		settings: agentSettings{
			name:       "customrev",
			def:        def,
			reviewHome: t.TempDir(),
			cwd:        config.ReviewCWDRoot,
			reviewArgs: def.Args.Review,
			env:        def.Review.Env,
		},
	}
	inv, _, err := reviewerArguments(ctx, t.TempDir(), "out.txt", "prompt.md")
	if err != nil {
		t.Fatalf("reviewerArguments: %v", err)
	}
	wantCfg := filepath.Join(defDir, "review.json")
	if !slices.Contains(inv.Argv, defDir+"/review.json") && !slices.Contains(inv.Argv, wantCfg) {
		t.Fatalf("argv did not expand {def_dir}: %q", inv.Argv)
	}
	if inv.Env["PLUGIN_ROOT"] != defDir {
		t.Fatalf("PLUGIN_ROOT = %q, want %q", inv.Env["PLUGIN_ROOT"], defDir)
	}

	// Symlink review.path inside defDir must be rejected.
	outside := filepath.Join(t.TempDir(), scriptName)
	if err := os.WriteFile(outside, []byte("#!/bin/sh\necho bad\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(defDir, "link-"+scriptName)
	if err := os.Symlink(outside, linkPath); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	def.Review.Path = "{def_dir}/link-" + scriptName
	if _, err := config.ResolveReviewProgram(def); err == nil {
		t.Fatal("ResolveReviewProgram must reject symlink target")
	}
	_ = process.AgentProgram{}
}
