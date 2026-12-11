package launch

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
)

func TestExecutionTierRoutingAndFallbacks(t *testing.T) {
	cases := []struct {
		name string
		size string
		text string
		want string
	}{
		{
			name: "routine",
			size: "small",
			text: "# Card\n\n- TYPE: Chore\n- SIZE: small\n- DIFFICULTY: routine\n- RISK: low\n- SCALE: S\n",
			want: "routine",
		},
		{
			name: "standard",
			size: "small",
			text: "# Card\n\n- TYPE: Feature\n- SIZE: small\n- DIFFICULTY: standard\n- RISK: medium\n- SCALE: M\n",
			want: "standard",
		},
		{
			name: "hard",
			size: "large",
			text: "# Card\n\n- TYPE: Feature\n- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n",
			want: "hard",
		},
		{
			name: "frontier",
			size: "large",
			text: "# Card\n\n- TYPE: Feature\n- SIZE: large\n- DIFFICULTY: frontier\n- RISK: critical\n- SCALE: L\n",
			want: "frontier",
		},
		{
			name: "legacy_large",
			size: "large",
			text: "# Legacy Large\n\n- TYPE: Feature\n- SIZE: large\n",
			want: "hard",
		},
		{
			name: "legacy_small",
			size: "small",
			text: "# Legacy Small\n\n- TYPE: Chore\n- SIZE: small\n",
			want: "standard",
		},
		{
			name: "empty_difficulty_falls_back_to_size_large",
			size: "large",
			text: "# Empty Diff\n\n- TYPE: Feature\n- SIZE: large\n- DIFFICULTY:\n- RISK: high\n- SCALE: M\n",
			want: "hard",
		},
		{
			name: "empty_difficulty_falls_back_to_size_small",
			size: "small",
			text: "# Empty Diff Small\n\n- TYPE: Chore\n- SIZE: small\n- DIFFICULTY:\n- RISK: low\n- SCALE: S\n",
			want: "standard",
		},
		{
			name: "invalid_difficulty_falls_back_to_size",
			size: "small",
			text: "# Invalid Diff\n\n- TYPE: Chore\n- SIZE: small\n- DIFFICULTY: bogus\n- RISK: low\n- SCALE: S\n",
			want: "standard",
		},
	}

	cfg := envConfig("codex", "tmux", map[string]string{
		"routine":  "cursor",
		"standard": "claude",
		"hard":     "codex",
		"frontier": "agy",
	})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := executionTier(tc.size, tc.text)
			if got != tc.want {
				t.Fatalf("executionTier=%q want %q", got, tc.want)
			}
			choice, err := resolveExecution(cfg, tc.text, got, "", execStart)
			if err != nil {
				t.Fatalf("resolveExecution(%s): %v", got, err)
			}
			wantAgent := cfg.KanbanAgents[tc.want]
			if choice.Agent != wantAgent {
				t.Fatalf("agent=%q want %q", choice.Agent, wantAgent)
			}
		})
	}
}

func TestLegacyReceiptReplayMapsTierFromSize(t *testing.T) {
	for _, tc := range []struct {
		size, wantTier string
	}{
		{"large", "hard"},
		{"small", "standard"},
	} {
		raw, err := json.Marshal(map[string]any{
			"TaskID":   "20261208-legacy-task",
			"Size":     tc.size,
			"Agent":    "codex",
			"Launcher": "tmux",
			"Target":   terminal.Target{},
		})
		if err != nil {
			t.Fatal(err)
		}
		journal := &remote.ActionJournal{
			Path: "/tmp/j.json",
			Value: remote.LocalAction{
				TaskID:      "20261208-legacy-task",
				ExecutionID: "exec-1",
				Result:      raw,
			},
		}
		res, err := completedRemoteLaunch(journal)
		if err != nil {
			t.Fatalf("%s: %v", tc.size, err)
		}
		if res.Tier != tc.wantTier {
			t.Fatalf("%s: tier=%q want %q", tc.size, res.Tier, tc.wantTier)
		}
	}
}

func TestScaleAgentLabelAcrossLocales(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	cases := []struct {
		lang      string
		wantLabel string
	}{
		{"en", "size="},
		{"cn", "SIZE="},
		{"ja", "SIZE="},
	}
	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			config.ApplyLanguageArgument([]string{"--lang", tc.lang})
			out := tLaunchScaleAgent("20261208-example-task", "large", "frontier", "agy")
			if !strings.Contains(out, tc.wantLabel) {
				t.Fatalf("lang=%s output %q missing %q", tc.lang, out, tc.wantLabel)
			}
			if !strings.Contains(out, "tier=frontier") {
				t.Fatalf("lang=%s output %q missing tier=frontier", tc.lang, out)
			}
		})
	}
}

func tLaunchScaleAgent(taskID, size, tier, agent string) string {
	scale := size
	if id, ok := map[string]string{"large": "launch.large_task", "small": "launch.small_task"}[size]; ok {
		scale = t(id)
	}
	return t("launch.scale_agent", t("launch.started"), taskID, scale, tier, agent)
}

func TestLaunchResultJSONIncludesTier(t *testing.T) {
	res := launchResult{
		Action: "start",
		TaskID: "20261208-example-task",
		Size:   "large",
		Tier:   "frontier",
		Agent:  "agy",
	}
	data, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["tier"] != "frontier" || decoded["size"] != "large" {
		t.Fatalf("decoded=%v", decoded)
	}
	// Ensure PinSourceConfig uses the tier for executors.
	if got := board.PinSourceConfig("frontier"); got != "config:frontier" {
		t.Fatalf("PinSourceConfig=%q", got)
	}
}

type stubReceiptReader struct {
	action remote.LocalAction
	found  bool
}

func (s stubReceiptReader) PeekAction(kind string, _ any) (remote.LocalAction, bool, error) {
	if kind == "task-launch" && s.found {
		return s.action, true, nil
	}
	return remote.LocalAction{}, false, nil
}

func TestReportNativeReceiptReplaysTierAndSizeText(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"--lang", "en"})

	rawChild, err := json.Marshal(taskLaunchReceipt{
		TaskID:   "20261208-frontier-task",
		Size:     "large",
		Tier:     "frontier",
		Agent:    "codex",
		Launcher: "herdr-core",
	})
	if err != nil {
		t.Fatal(err)
	}
	reader := stubReceiptReader{
		found: true,
		action: remote.LocalAction{
			TaskID: "20261208-frontier-task",
			Phase:  "complete",
			Result: rawChild,
		},
	}
	card := api.Task{TaskID: "20261208-frontier-task"}
	saved := nativeResumeIntent{Input: remoteLaunchInput{Agent: "codex"}}

	code, stdout, stderr := commandtest.Capture(func() int {
		return reportNativeReceipt(reader, card, saved)
	})
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	if !strings.Contains(stdout, "already confirmed") {
		t.Fatalf("expected historical receipt notice, got %q", stdout)
	}
	if !strings.Contains(stdout, "tier=frontier") || !strings.Contains(stdout, "codex") {
		t.Fatalf("expected tier and agent line in replayed text, got %q", stdout)
	}
}
