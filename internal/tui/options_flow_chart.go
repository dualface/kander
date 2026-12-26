package tui

import (
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/flow"
)

type flowText struct {
	plan, execute, integrate, done                  string
	cliDefault, required, auto, self, selfReviewer  string
	fix, securityFix, needsFix, decideFix, rereview string
}

func newFlowText() flowText {
	return flowText{
		plan:         t("flow.stage_plan"),
		execute:      t("flow.stage_execute"),
		integrate:    t("flow.stage_integrate"),
		done:         t("flow.stage_done"),
		cliDefault:   t("flow.cli_default"),
		required:     t("flow.mode_required"),
		auto:         t("flow.mode_auto"),
		self:         t("flow.mode_self"),
		selfReviewer: t("flow.self_reviewer"),
		fix:          t("flow.stage_fix"),
		securityFix:  t("flow.stage_security_fix"),
		needsFix:     t("flow.needs_fix"),
		decideFix:    t("flow.decide_fix"),
		rereview:     t("flow.stage_rereview"),
	}
}

type flowStep struct {
	box                  []string
	role, fix, condition string
}

func renderFlowChart(chart flow.Chart, width int, text flowText) []string {
	width = max(width, 24)
	lines, ok := layoutFlowChart(chart, width, text, false)
	if !ok {
		lines, _ = layoutFlowChart(chart, width, text, true)
	}
	return lines
}

func layoutFlowChart(chart flow.Chart, width int, text flowText, compact bool) ([]string, bool) {
	steps := []flowStep{
		{box: labelBox(text.plan, width)},
		{box: executionBox(text.execute, chart.Executions, width, text.cliDefault, compact)},
	}
	for _, stage := range chart.Stages {
		for _, node := range stage.Nodes {
			mode, reviewer := text.auto, nodeLabel(node, text.cliDefault)
			switch node.Mode {
			case "required":
				mode = text.required
			case config.ReviewStageSelf:
				mode, reviewer = text.self, text.selfReviewer
			}
			step := flowStep{
				box:       titledBox(node.Role+" · "+mode, reviewer, width),
				role:      node.Role,
				fix:       text.fix,
				condition: text.needsFix,
			}
			if stage.Name == flow.StageSecurity {
				step.fix, step.condition = text.securityFix, text.decideFix
			}
			steps = append(steps, step)
		}
	}
	steps = append(steps, flowStep{box: labelBox(text.integrate, width)})
	steps = append(steps, flowStep{box: labelBox(text.done, width)})
	spine := 0
	for _, step := range steps {
		spine = max(spine, linesWidth(step.box)/2)
	}
	canvas := &flowCanvas{}
	y := 0
	for i, step := range steps {
		if i > 0 {
			y = canvas.arrow(spine, y)
		}
		top := y
		y = canvas.center(spine, y, step.box)
		if step.role == "" {
			continue
		}
		loop := flowLoop{
			spine:      spine,
			entryY:     top + len(step.box)/2,
			entryRight: spine - linesWidth(step.box)/2 + linesWidth(step.box),
			condition:  step.condition,
			fix:        step.fix,
			rereview:   text.rereview,
			role:       step.role,
		}
		if compact {
			y = loop.drawCompact(canvas, y, width)
		} else {
			y = loop.drawRail(canvas, y, width)
		}
	}
	return canvas.finish(width)
}

type flowLoop struct {
	spine, entryY, entryRight      int
	condition, fix, rereview, role string
}

func (l flowLoop) drawRail(c *flowCanvas, y, width int) int {
	box := labelBox(l.fix, width)
	boxWidth := linesWidth(box)
	exit := "├─ " + l.condition + " ─"
	branch := max(l.spine+displayWidth(exit)+1, l.spine+3+boxWidth/2)
	back := "◀ " + l.rereview + " "
	rail := max(branch-boxWidth/2+boxWidth+2, l.entryRight+displayWidth(back)+1)
	c.put(l.spine, y, exit+strings.Repeat("─", branch-l.spine-displayWidth(exit))+"┐")
	start := y
	c.put(branch, y+1, "▼")
	y = c.center(branch, y+2, box)
	c.put(branch, y, "└"+strings.Repeat("─", rail-branch-1)+"┘")
	for row := l.entryY + 1; row < y; row++ {
		c.put(rail, row, "│")
	}
	c.put(l.entryRight, l.entryY, back+strings.Repeat("─", rail-l.entryRight-displayWidth(back))+"┐")
	for row := start + 1; row <= y; row++ {
		c.put(l.spine, row, "│")
	}
	return y + 1
}

func (l flowLoop) drawCompact(c *flowCanvas, y, width int) int {
	first := true
	for _, label := range []string{l.condition, l.fix, l.rereview, "↺ " + l.role} {
		for _, line := range wrapText(label, width-l.spine-3) {
			if first {
				c.put(l.spine, y, "├─")
				first = false
			} else {
				c.put(l.spine, y, "│")
			}
			c.put(l.spine+3, y, line)
			y++
		}
	}
	return y
}

func executionBox(title string, nodes []flow.Node, width int, cliDefault string, compact bool) []string {
	maxLine := max(width-4, 1)
	var lines []string
	for _, node := range nodes {
		label := nodeLabel(node, cliDefault)
		if node.Tier != "" {
			label = node.Tier + ": " + label
		}
		if compact || displayWidth(label) > maxLine {
			lines = append(lines, wrapText(label, maxLine)...)
		} else {
			lines = append(lines, label)
		}
	}
	if len(lines) == 0 {
		lines = []string{cliDefault}
	}
	return flowFrame(clipText(title, max(width-7, 1)), lines)
}

func titledBox(title, body string, width int) []string {
	return flowFrame(clipText(title, width-7), []string{clipText(body, width-4)})
}

func labelBox(label string, width int) []string {
	return flowFrame("", []string{clipText(label, width-4)})
}

func flowFrame(title string, lines []string) []string {
	inner := linesWidth(lines)
	if title != "" {
		inner = max(inner, displayWidth(title)+2)
	}
	inner = max(inner, 1)
	top := "┌" + strings.Repeat("─", inner+2) + "┐"
	if title != "" {
		top = "┌─ " + title + " " + strings.Repeat("─", inner-1-displayWidth(title)) + "┐"
	}
	out := []string{top}
	for _, line := range lines {
		pad := inner - displayWidth(line)
		out = append(out, "│ "+strings.Repeat(" ", pad/2)+line+strings.Repeat(" ", pad-pad/2)+" │")
	}
	return append(out, "└"+strings.Repeat("─", inner+2)+"┘")
}

func linesWidth(lines []string) int {
	width := 0
	for _, line := range lines {
		width = max(width, displayWidth(line))
	}
	return width
}

func nodeLabel(node flow.Node, cliDefault string) string {
	model := node.Model
	if model == "" {
		model = cliDefault
	}
	if node.Effort == "" {
		return model
	}
	return model + " (" + node.Effort + ")"
}

type flowCanvas struct {
	rows [][]string
}

func (c *flowCanvas) put(x, y int, text string) {
	for len(c.rows) <= y {
		c.rows = append(c.rows, nil)
	}
	row := c.rows[y]
	for _, r := range text {
		w := runeDisplayWidth(r)
		if w == 0 {
			continue
		}
		for len(row) < x+w {
			row = append(row, " ")
		}
		if row[x] == "" && x > 0 {
			row[x-1] = " "
		}
		row[x] = string(r)
		for i := 1; i < w; i++ {
			row[x+i] = ""
		}
		if next := x + w; next < len(row) && row[next] == "" {
			row[next] = " "
		}
		x += w
	}
	c.rows[y] = row
}

func (c *flowCanvas) center(x, y int, block []string) int {
	left := x - linesWidth(block)/2
	for i, line := range block {
		c.put(left, y+i, line)
	}
	return y + len(block)
}

func (c *flowCanvas) arrow(x, y int) int {
	c.put(x, y, "│")
	c.put(x, y+1, "▼")
	return y + 2
}

func (c *flowCanvas) finish(width int) ([]string, bool) {
	used := 0
	for _, row := range c.rows {
		used = max(used, len(row))
	}
	pad := strings.Repeat(" ", max(0, (width-used)/2))
	lines := make([]string, len(c.rows))
	for i, row := range c.rows {
		lines[i] = strings.TrimRight(pad+strings.Join(row, ""), " ")
	}
	return lines, used <= width
}
