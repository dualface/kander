package tui

import "strings"

func orderedPoints(anchor, cursor [2]int) (start, end [2]int) {
	if anchor[0] < cursor[0] || (anchor[0] == cursor[0] && anchor[1] <= cursor[1]) {
		return anchor, cursor
	}
	return cursor, anchor
}

func extractMouseCharSelection(lines []string, anchor, cursor [2]int) string {
	start, end := orderedPoints(anchor, cursor)
	if start == end {
		return ""
	}
	end[1]++
	return extractCharSelection(lines, start, end)
}

func extractCharSelection(lines []string, anchor, cursor [2]int) string {
	if len(lines) == 0 {
		return ""
	}
	start, end := orderedPoints(anchor, cursor)
	startLine := min(max(start[0], 0), len(lines)-1)
	endLine := min(max(end[0], 0), len(lines)-1)
	if startLine == endLine {
		return sliceRunes(lines[startLine], start[1], end[1])
	}
	chunks := make([]string, 0, endLine-startLine+1)
	chunks = append(chunks, sliceRunes(lines[startLine], start[1], runeCount(lines[startLine])))
	chunks = append(chunks, lines[startLine+1:endLine]...)
	chunks = append(chunks, sliceRunes(lines[endLine], 0, end[1]))
	return strings.Join(chunks, "\n")
}

func extractLineSelection(lines []string, anchor, cursor [2]int) string {
	if len(lines) == 0 {
		return ""
	}
	start, end := orderedPoints(anchor, cursor)
	startLine := min(max(start[0], 0), len(lines)-1)
	endLine := min(max(end[0], 0), len(lines)-1)
	return strings.Join(lines[startLine:endLine+1], "\n")
}

func selectionSpansForLine(lineIndex int, line string, anchor, cursor [2]int, lineMode, inclusiveEnd bool) [][2]int {
	start, end := orderedPoints(anchor, cursor)
	startLine, startCol, endLine, endCol := start[0], start[1], end[0], end[1]
	if (!inclusiveEnd && startLine == endLine && startCol >= endCol) ||
		(inclusiveEnd && !lineMode && start == end) ||
		lineIndex < startLine || lineIndex > endLine {
		return nil
	}
	n := runeCount(line)
	if lineMode {
		return [][2]int{{0, n}}
	}
	right := endCol
	if inclusiveEnd {
		right++
	}
	right = min(right, n)
	if startLine == endLine {
		return [][2]int{{startCol, right}}
	}
	if lineIndex == startLine {
		return [][2]int{{startCol, n}}
	}
	if lineIndex == endLine {
		return [][2]int{{0, right}}
	}
	return [][2]int{{0, n}}
}

const (
	mouseBtn1Pressed = 1 << iota
	mouseBtn1Released
	mouseBtn1Clicked
	mouseBtn1Double
	mouseBtn4Pressed
	mouseBtn5Pressed
	mouseReportPos
)

func mouseWheelDelta(bstate int) int {
	if bstate&mouseBtn4Pressed != 0 {
		return -1
	}
	if bstate&mouseBtn5Pressed != 0 {
		return 1
	}
	return 0
}

func mouseLeftClicked(bstate int) bool {
	return bstate&(mouseBtn1Double|mouseBtn1Clicked) != 0
}

func mouseLeftPressed(bstate int) bool {
	return bstate&mouseBtn1Pressed != 0 && bstate&(mouseBtn1Released|mouseBtn1Clicked|mouseBtn1Double) == 0
}

func mouseLeftDoubleClicked(bstate int) bool { return bstate&mouseBtn1Double != 0 }
func mouseButton1Released(bstate int) bool   { return bstate&mouseBtn1Released != 0 }
func mouseButton1Dragging(bstate int) bool {
	return bstate&mouseReportPos != 0 || mouseLeftPressed(bstate)
}
