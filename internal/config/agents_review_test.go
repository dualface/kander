package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewTemplateValidation(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	validOutput := map[string]any{"source": "file", "parse": "raw"}
	validReview := map[string]any{
		"cwd": "runtime", "output_name": "out.txt", "output": validOutput, "stdin": "instruction",
	}
	for _, test := range []struct {
		name string
		def  map[string]any
		bad  bool
		want string
	}{
		{"pair-args-only", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--x"}}, "session": map[string]any{"mode": "none"}}, true, "together"},
		{"pair-review-only", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}}, "session": map[string]any{"mode": "none"}, "review": validReview}, true, "together"},
		{"cwd", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--x"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "home", "output_name": "out.txt", "output": validOutput}}, true, "review.cwd"},
		{"home-policy", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--x"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "home_policy": "maybe", "output_name": "out.txt", "output": validOutput}}, true, "review.home_policy"},
		{"stderr", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--x"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": map[string]any{"source": "stderr", "parse": "raw"}}}, true, "stderr"},
		{"empty-arg", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{""}}, "session": map[string]any{"mode": "none"}, "review": validReview}, true, "args.review"},
		{"unknown-placeholder", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"{shell}"}}, "session": map[string]any{"mode": "none"}, "review": validReview}, true, "placeholder"},
		{"stdin-none-missing", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--x"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": validOutput, "stdin": "none"}}, true, "instruction"},
		{"stdin-dup", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"{instruction}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": validOutput, "stdin": "instruction"}}, true, "instruction"},
		{"output-reserved", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--x"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "REVIEW-CONTRACT.MD", "output": validOutput}}, true, ReviewContractFilename},
		{"prompt-traverse", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--file", "{prompt_file:guide}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": validOutput, "prompt_files": []any{map[string]any{"name": "guide", "path": "../x", "template": "{prompt}"}}}}, true, "path"},
		{"prompt-reserved", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--file", "{prompt_file:guide}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": validOutput, "prompt_files": []any{map[string]any{"name": "guide", "path": "review-contract.md", "template": "{prompt}"}}}}, true, ReviewContractFilename},
		{"prompt-reserved-child", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--file", "{prompt_file:guide}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": validOutput, "prompt_files": []any{map[string]any{"name": "guide", "path": "Review-Contract.md/guide.txt", "template": "{prompt}"}}}}, true, ReviewContractFilename},
		{"prompt-unknown-ref", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"{prompt_file:missing}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "output": validOutput}}, true, "prompt"},
		{"review-path-missing", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"{instruction}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"path": filepath.Join(t.TempDir(), "missing-review"), "cwd": "runtime", "output_name": "out.txt", "output": validOutput, "stdin": "none"}}, false, ""},
		{"review-path-relative", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"{instruction}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"path": "bin/review", "cwd": "runtime", "output_name": "out.txt", "output": validOutput, "stdin": "none"}}, true, Text("config.agent_path", "bin/review")},
		{"rules-dir-argv", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--add-dir", "{rules_dir}", "{instruction}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "stdin": "none", "output": validOutput}}, false, ""},
		{"rules-dir-env", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"{instruction}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "output_name": "out.txt", "stdin": "none", "env": map[string]any{"RULES": "{rules_dir}"}, "output": validOutput}}, true, "placeholder"},
		{"ok", map[string]any{"args": map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--file", "{prompt_file:guide}", "{instruction}"}}, "session": map[string]any{"mode": "none"}, "review": map[string]any{"cwd": "runtime", "home_policy": "optional", "output_name": "out.txt", "stdin": "none", "snapshot_spec": true, "spawns_helpers": false, "output": validOutput, "prompt_files": []any{map[string]any{"name": "guide", "path": "guide.md", "template": "{inspection}\n{prompt}"}}}}, false, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			doc := map[string]any{
				"schema_version": 2,
				"name":           "helper",
				"path":           executable,
			}
			for k, v := range test.def {
				doc[k] = v
			}
			data, _ := json.Marshal(doc)
			_, err := parseAgentDefinitionFile("helper.json", "helper", data)
			if (err != nil) != test.bad {
				t.Fatalf("err=%v", err)
			}
			if test.bad && err != nil {
				msg := err.Error()
				if !strings.Contains(msg, "helper") || !strings.Contains(msg, test.want) {
					t.Fatalf("error %q missing helper or %q", msg, test.want)
				}
			}
		})
	}
}

func TestStartOnlyReviewerRejectedAndDoctorLeavesIt(t *testing.T) {
	_, dir := withTempAgentDir(t)
	writeAgentJSON(t, dir, "plain", minimalExternalAgentDoc("plain"))
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	cfg := DefaultConfig()
	cfg.WelcomeComplete = true
	for _, scale := range TaskScales {
		cfg.Reviewers[scale]["PMQA"] = "plain"
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateJSON(data); err == nil || !strings.Contains(err.Error(), "args.review") {
		t.Fatalf("validate: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	_, _, err = Repair(nil)
	if err == nil || !strings.Contains(err.Error(), "args.review") {
		t.Fatalf("repair: %v", err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("doctor rewrote start-only reviewer")
	}
}

func TestReviewAgentNamesFollowsDefinitions(t *testing.T) {
	if !HasReviewTemplate("codex") || !contains(ReviewAgentNames(), "cursor") {
		t.Fatal(ReviewAgentNames())
	}
	_, dir := withTempAgentDir(t)
	writeAgentJSON(t, dir, "plain", minimalExternalAgentDoc("plain"))
	reviewer := minimalExternalAgentDoc("reviewer")
	reviewer["args"].(map[string]any)["review"] = []string{"--x", "{instruction}"}
	reviewer["review"] = map[string]any{
		"cwd": "root", "output_name": "out.txt", "stdin": "none",
		"output": map[string]any{"source": "stdout", "parse": "raw"},
	}
	writeAgentJSON(t, dir, "reviewer", reviewer)

	if HasReviewTemplate("plain") || contains(ReviewAgentNames(), "plain") {
		t.Fatal("start-only should not be a reviewer")
	}
	if !HasReviewTemplate("reviewer") || !contains(ReviewAgentNames(), "reviewer") {
		t.Fatal("declared reviewer missing")
	}
	if !HasReviewTemplate("claude") {
		t.Fatal("builtin claude should be a reviewer")
	}
}
