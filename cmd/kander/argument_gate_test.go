package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

func unboundCheckout(t *testing.T) { checkout(t, "") }

func boundCheckout(t *testing.T) { checkout(t, "demo") }

func checkout(t *testing.T, project string) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(board.EnvBoardDir, filepath.Join(t.TempDir(), "forbidden-board"))
	cfg := config.DefaultConfig()
	cfg.Server.URL = "http://127.0.0.1:1"
	cfg.Project.Name = project
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
}

func TestContractEnumerationsAndRequirementsAreArgumentErrors(t *testing.T) {
	unboundCheckout(t)
	for _, args := range [][]string{
		{"list", "wokring"},
		{"decision"},
		{"decision", "record", sampleTask, "--kind", "human"},
		{"decision", "record", sampleTask, "--kind", "unknown", "--file", "input.json"},
		{"decision", "mode", sampleTask, "unknown"},
		{"list", "--json", "wokring"},
		{"new", "nonsense", "slug", "title"},
		{"request", sampleTask, "nonsense", "text"},
		{"request", "answer", sampleTask, "request-1", "nonsense"},
		{"notify", sampleTask},
		{"notify", sampleTask, "--message", "a", "--message-file", "/abs/b.md"},
		{"notify", sampleTask, "--message-file", "-", "--evidence-file", "-"},
		{"resume", sampleTask},
		{"resume", sampleTask, "--message", "a", "--message-file", "/abs/b.md"},
		{"resume", sampleTask, "--message-file", "-", "--evidence-file", "-"},
		{"update", sampleTask, "--document", "spec.md", "--file", "-", "--contract-decision-file", "-", "--expect-revision", "1"},
		{"orchestrate", sampleTask},
		{"orchestrate", sampleTask, "--message", "a", "--message-file", "/abs/b.md"},
		{"review", "/abs", "base", "head", "Nobody", "goal"},
		{"review", "codex", "/abs", "base", "head", "Nobody", "goal"},
		{"review", "--task", sampleTask, "--batch-id", "b1", "--requirements-file", "-", "--advance-file", "-", "/abs", "base", "head", "PMQA", "goal"},
	} {
		result := runKander(t, args...)
		if result.code != 2 {
			t.Errorf("%v: exit=%d stderr=%s", args, result.code, result.stderr)
		}
		if strings.Contains(result.stderr, config.Text("remote.not_configured")) {
			t.Errorf("%v: the binding was checked before the arguments: %s", args, result.stderr)
		}
	}
	for _, args := range [][]string{
		{"--json", "list", "wokring"},
		{"--json", "new", "nonsense", "slug", "title"},
		{"--json", "notify", sampleTask},
		{"--json", "review", "/abs", "base", "head", "Nobody", "goal"},
		{"--json", "update", sampleTask, "--document", "spec.md", "--file", "-", "--contract-decision-file", "-", "--expect-revision", "1"},
	} {
		result := runKander(t, args...)
		var body struct {
			Error struct{ Code string }
		}
		if result.code != 2 || json.Unmarshal([]byte(result.stderr), &body) != nil || body.Error.Code != "usage" {
			t.Errorf("%v: exit=%d stderr=%s", args, result.code, result.stderr)
		}
	}
}

func TestEmptyMessageOptionsAreArgumentErrors(t *testing.T) {
	for name, setup := range map[string]func(*testing.T){"unbound": unboundCheckout, "bound": boundCheckout} {
		t.Run(name, func(t *testing.T) {
			setup(t)
			for _, cmdName := range []string{"notify", "resume", "orchestrate"} {
				for _, option := range [][]string{
					{"--message-file="},
					{"--message-file", ""},
					{"--message="},
					{"--message", "   "},
				} {
					args := append([]string{"--json", cmdName, sampleTask}, option...)
					result := runKander(t, args...)
					var body struct {
						Error struct{ Code string }
					}
					if result.code != 2 || json.Unmarshal([]byte(result.stderr), &body) != nil || body.Error.Code != "usage" {
						t.Errorf("%v: exit=%d stderr=%s", args, result.code, result.stderr)
					}
				}
			}
		})
	}
}

func TestProjectGateStandsBehindArgumentsAndBeforeTheWork(t *testing.T) {
	unboundCheckout(t)
	missing := runKander(t, "issue", "result", "42")
	if missing.code != 2 || !strings.Contains(missing.stderr, "--card") {
		t.Fatalf("issue result without --card: exit=%d stderr=%s", missing.code, missing.stderr)
	}
	for _, args := range [][]string{
		{"update", sampleTask, "--document", "spec.md", "--file", "/nonexistent/input.md", "--expect-revision", "1"},
		{"pick", sampleTask},
		{"start", sampleTask},
	} {
		result := runKander(t, args...)
		if result.code != 1 || !strings.Contains(result.stderr, config.Text("remote.not_configured")) {
			t.Errorf("%v: exit=%d stderr=%s", args, result.code, result.stderr)
		}
	}
	if result := runKander(t, "guard-write", "somewhere"); result.code != 0 {
		t.Errorf("unbound guard-write: exit=%d stderr=%s", result.code, result.stderr)
	}
	if result := runKander(t, "guard-write"); result.code != 2 {
		t.Errorf("guard-write without a path: exit=%d stderr=%s", result.code, result.stderr)
	}
	var allSchemaLeaves []leafCommand
	for _, leaf := range commandLeaves(cli.NewRoot()) {
		if leaf.Flags().Lookup("schema") != nil {
			allSchemaLeaves = append(allSchemaLeaves, leaf)
		}
	}
	if len(allSchemaLeaves) != 25 {
		paths := make([]string, 0, len(allSchemaLeaves))
		for _, leaf := range allSchemaLeaves {
			paths = append(paths, leaf.path)
		}
		t.Fatalf("expected 25 commands with --schema, got %d: %v", len(allSchemaLeaves), paths)
	}
	for _, leaf := range allSchemaLeaves {
		cmdArgs := append(strings.Fields(leaf.path), "--schema", "--json")
		result := runKander(t, cmdArgs...)
		var body map[string]any
		if result.code != 0 || result.stderr != "" || json.Unmarshal([]byte(result.stdout), &body) != nil {
			t.Errorf("%s --schema --json: exit=%d stderr=%q stdout=%q", leaf.path, result.code, result.stderr, result.stdout)
			continue
		}
		if body["schema_version"] != float64(command.SchemaVersion) {
			t.Errorf("%s --schema --json: schema_version=%v", leaf.path, body["schema_version"])
		}
		if strings.HasPrefix(leaf.path, "review ") {
			name := strings.TrimPrefix(leaf.path, "review ")
			if body["command"] != name || body["schema"] == nil {
				t.Errorf("review %s --schema --json: command=%v schema=%v", name, body["command"], body["schema"])
			}
			args := append([]string{"review", name, "--schema=false"}, slices.Repeat([]string{"/abs"}, strings.Count(leaf.Use, "<"))...)
			if res := runKander(t, args...); res.code != 1 || !strings.Contains(res.stderr, config.Text("remote.not_configured")) {
				t.Errorf("review %s --schema=false: exit=%d stderr=%s", name, res.code, res.stderr)
			}
		} else if leaf.Annotations[command.NeedsProject] == "true" {
			args := append(strings.Fields(leaf.path), "--schema=false")
			if leaf.path == "coordinator release" {
				args = append(args, "--end-execution")
			}
			args = append(append(args, requiredArguments(leaf, "")...), sampleArguments(t, leaf)...)
			if res := runKander(t, args...); res.code != 1 || !strings.Contains(res.stderr, config.Text("remote.not_configured")) {
				t.Errorf("%s --schema=false: exit=%d stderr=%s", leaf.path, res.code, res.stderr)
			}
		}
		conflict := append(strings.Fields(leaf.path), "--schema", "unexpected-arg")
		if res := runKander(t, conflict...); res.code != 2 {
			t.Errorf("%s --schema unexpected-arg: exit=%d stderr=%s", leaf.path, res.code, res.stderr)
		}
	}
	for _, args := range [][]string{{"--json", "pick"}, {"--json", "start"}} {
		if result := runKander(t, args...); result.code != 2 {
			t.Errorf("%v: exit=%d stderr=%s", args, result.code, result.stderr)
		}
	}
}

func TestIssueResultRefusesOptionsTheActionIgnores(t *testing.T) {
	unboundCheckout(t)
	input := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(input, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := []string{"issue", "result", "42", "--card", sampleTask}
	for _, refused := range []struct {
		args          []string
		option, needs string
	}{
		{[]string{"--file", input}, "--file", "--action apply|decide"},
		{[]string{"--action", "start", "--file", input}, "--file", "--action apply|decide"},
		{[]string{"--action", "inspect", "--file", input}, "--file", "--action apply|decide"},
		{[]string{"--action", "apply"}, "--action apply", "--file"},
		{[]string{"--action", "decide"}, "--action decide", "--file"},
		{[]string{"--action", "inspect", "--agent", "claude"}, "--agent", "--action start"},
		{[]string{"--action", "apply", "--file", input, "--agent", "claude"}, "--agent", "--action start"},
		{[]string{"--action", "decide", "--file", input, "--agent", "claude"}, "--agent", "--action start"},
		{[]string{"--action", "inspect", "--launcher", "tmux"}, "--launcher", "--action start"},
		{[]string{"--action", "apply", "--file", input, "--launcher", "tmux"}, "--launcher", "--action start"},
		{[]string{"--action", "decide", "--file", input, "--launcher", "tmux"}, "--launcher", "--action start"},
	} {
		args := append(slices.Clone(base), refused.args...)
		result := runKander(t, args...)
		refusal := "kander: " + config.Text("cli.error_flag_needs", refused.option, refused.needs)
		if result.code != 2 || !strings.Contains(result.stderr, refusal) {
			t.Errorf("%v: exit=%d, want 2 with %q; stderr=%s", args, result.code, refusal, result.stderr)
		}
		if strings.Contains(result.stderr, config.Text("remote.not_configured")) {
			t.Errorf("%v: the binding was checked before the arguments: %s", args, result.stderr)
		}
	}
	for _, accepted := range [][]string{
		{"--action", "apply", "--file", input},
		{"--action", "decide", "--file", input},
		{"--action", "apply", "--file", "-"},
		{"--action", "inspect"},
		{"--action", "start", "--agent", "claude", "--launcher", "tmux"},
		{"--action", "start", "--operation-id", "op-1"},
	} {
		args := append(slices.Clone(base), accepted...)
		if result := runKander(t, args...); result.code != 1 || !strings.Contains(result.stderr, config.Text("remote.not_configured")) {
			t.Errorf("%v: exit=%d stderr=%s", args, result.code, result.stderr)
		}
	}
}

func TestMoveRefusesClaimOptionsBeforeTheProjectBinding(t *testing.T) {
	unboundCheckout(t)
	for _, extra := range [][]string{
		{"todo", "--owner", "codex"},
		{"working", "--owner", "codex", "--expect-revision", "3"},
		{"working", "--owner", "codex", "--result", "completed"},
		{"working", "--owner", "codex", "--reason", "r"},
		{"working", "--owner", "codex", "--duplicate-of", sampleTask},
		{"working", "--owner", "codex", "--delivery-commit", strings.Repeat("a", 40)},
		{"working", "--owner", "codex", "--disposition", "reviews/a.json"},
	} {
		result := runKander(t, append([]string{"move", sampleTask}, extra...)...)
		if result.code != 2 || !strings.Contains(result.stderr, "--owner") || !strings.Contains(result.stderr, "kander move <task-id>") || strings.Contains(result.stderr, config.Text("remote.not_configured")) {
			t.Errorf("%v: exit=%d stderr=%s", extra, result.code, result.stderr)
		}
	}
	for _, accepted := range [][]string{
		{"working", "--owner", "codex", "--decision", "d"},
		{"archived", "--result", "cancelled", "--reason", "r", "--decision", "d"},
	} {
		if result := runKander(t, append([]string{"move", sampleTask}, accepted...)...); result.code != 1 || !strings.Contains(result.stderr, config.Text("remote.not_configured")) {
			t.Errorf("%v: exit=%d stderr=%s", accepted, result.code, result.stderr)
		}
	}
}
