package tui

import (
	"strings"
	"testing"
)

func TestAssessmentLabelsAndRefresh(t *testing.T) {
	app := labelTestApp()
	app.Context.SizeLabels = map[string]string{"large": "大型", "small": "小型"}
	task := Task{TaskID: "20261212-example-task", State: "backlog", Kind: "large", Difficulty: "hard", Risk: "high", Scale: "M"}
	check := func(want, absent string) {
		t.Helper()
		for _, line := range []string{app.boardCardLines(task, 90)[2], detailMetaLine(t, app, task)} {
			if !strings.Contains(line, want) || strings.Contains(line, absent) {
				t.Fatalf("want %q without %q in %q", want, absent, line)
			}
		}
	}
	check("Hard / High / M", "大型")
	app.Model.SetBoard(BoardPayload{Tasks: []Task{task}})
	task.Risk = "critical"
	if !app.Model.SetBoard(BoardPayload{Tasks: []Task{task}}) || !app.applyDetailTask(task, nil) {
		t.Fatal("risk-only change ignored")
	}
	check("Hard / Critical / M", "大型")
	task.Risk = ""
	check("大型", "Hard")
	task.Risk = "high\x1b[31m"
	check("大型", "high")
	task.Difficulty, task.Risk, task.Scale = "", "", ""
	check("大型", "Hard")
	task.Kind = ""
	app.applyDetailTask(task, nil)
	if app.Detail.Kind != "large" {
		t.Fatal("lost legacy list size on detail refresh")
	}
	task.Kind = "small"
	check("小型", "Standard")
}

func TestAssessmentNarrowGroup(t *testing.T) {
	app := labelTestApp()
	task := Task{TaskID: strings.Repeat("id", 30), Title: "标题", State: "working", TaskGroup: "20261212-group-very-long-name", Owner: "codex", Time: "2026-12-12 09:00", Difficulty: "hard", Risk: "high", Scale: "M"}
	const label = "Hard / High / M"
	for width := 1; width <= 100; width++ {
		lines := app.boardCardLines(task, width)
		for _, line := range lines {
			if displayWidth(line) > width {
				t.Fatalf("width %d: %q", width, line)
			}
		}
		if width >= len(label) && !strings.Contains(lines[2], label) {
			t.Fatalf("width %d: %q", width, lines[2])
		}
		if width == 44 && (!strings.Contains(lines[2], "group") || !strings.Contains(lines[2], "codex")) {
			t.Fatal(lines[2])
		}
	}
	app.Width = 30
	if line := detailMetaLine(t, app, task); !strings.Contains(line, label) {
		t.Fatal(line)
	}
}

func TestAssessmentSingleMemberShortGroup(t *testing.T) {
	app := labelTestApp()
	task := Task{TaskID: "example", State: "working", TaskGroup: "20260930-g1", Owner: "codex", Difficulty: "hard", Risk: "high", Scale: "M"}
	app.Model.SetBoard(BoardPayload{Tasks: []Task{task}})
	for _, width := range []int{20, 21, 22, 25} {
		line := app.boardCardLines(app.Model.Tasks[0], width)[2]
		if !strings.Contains(line, "Hard / High / M") || !strings.Contains(line, "g1") || displayWidth(line) > width {
			t.Errorf("width %d: %q", width, line)
		}
	}
}
