package launch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

const startProblemCard = "# Start problem\n\n- TYPE: Feature\n- SIZE: small\n- TASK_GROUP: GROUP\n- LANGUAGE: en\n\n" +
	"## GOAL\n\nGoal\n\n## EXPECTED_OUTCOME\n\nOutcome\n\n## ACCEPTANCE_CRITERIA\n\n- [ ] Test\n\n" +
	"## OUT_OF_SCOPE\n\nOther work\n\n## DISCUSSION\n\nSELF_REVIEW: passed\nCARD_REVIEW: passed\n"

// useRetiredGroupSwitches writes a configuration whose retired rules key turns
// task groups and Git off, and counts the configuration reads of the launch
// package.
func useRetiredGroupSwitches(t *testing.T) *int {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc["rules"] = map[string]any{"task_groups": false, "git": false}
	if data, err = json.Marshal(doc); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.EnvConfig, path)
	reads := new(int)
	oldLoad := loadEffective
	loadEffective = func() (*config.Config, error) {
		*reads++
		return oldLoad()
	}
	t.Cleanup(func() { loadEffective = oldLoad })
	return reads
}

func TestStartProblemChecksInOrderWithoutTheConfiguration(t *testing.T) {
	directory := board.Entry{TaskID: "20261024-start-problem-task", Path: "/board/backlog/20261024-start-problem-task", State: "backlog", Kind: "small"}
	legacy := directory
	legacy.Path += ".md"
	for _, tc := range []struct {
		name    string
		entry   board.Entry
		text    string
		problem string
	}{
		{"todo gate first", directory, strings.Replace(startProblemCard, "Goal", "<FILL_IN>", 1), "GOAL"},
		{"card form next", legacy, startProblemCard, "kander server maintain --project NAME"},
		{"group card startable whatever the retired switches say", directory, startProblemCard, ""},
		{"startable without group", directory, strings.Replace(startProblemCard, "GROUP", "", 1), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := useRetiredGroupSwitches(t)
			problem := StartProblem(tc.entry, tc.text)
			if tc.problem == "" && problem != nil || tc.problem != "" && (problem == nil || !strings.Contains(problem.Error(), tc.problem)) {
				t.Fatalf("problem %v want %q", problem, tc.problem)
			}
			if *reads != 0 {
				t.Fatalf("StartProblem read the configuration %d times", *reads)
			}
		})
	}
}
