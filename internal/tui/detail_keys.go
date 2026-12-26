package tui

import "unicode"

func isPrintableKey(key string) bool {
	runes := []rune(key)
	return len(runes) == 1 && unicode.IsPrint(runes[0])
}

func (a *App) detailSelectionActive() bool {
	return a.DetailSelectMode != "" && a.DetailAnchor != nil
}

func (a *App) resetDetailPending() {
	a.DetailPendingG, a.DetailCount, a.DetailCountOn = false, 0, false
	a.DetailOp, a.DetailFindWait, a.DetailObjWait = "", "", ""
}

func (a *App) detailHasPending() bool {
	return a.DetailPendingG || a.DetailCountOn || a.DetailOp != "" || a.DetailFindWait != "" || a.DetailObjWait != ""
}

func (a *App) detailRepeat() int {
	if a.DetailCountOn && a.DetailCount > 0 {
		return a.DetailCount
	}
	return 1
}

func (a *App) setDetailCursor(coords [2]int) {
	lines := a.detailLines()
	a.DetailCursor = clampDetailPos(lines, posFrom(coords)).coords()
	a.ensureDetailCursorVisible(lines)
}

func (a *App) yankCharRange(start, end [2]int) {
	if text := extractCharSelection(a.detailLines(), start, end); text != "" {
		a.copyText(text)
	}
}

func (a *App) yankLineRange(startLine, endLine int) {
	lines := a.detailLines()
	if len(lines) == 0 {
		return
	}
	startLine = min(max(startLine, 0), len(lines)-1)
	endLine = min(max(endLine, 0), len(lines)-1)
	if startLine > endLine {
		startLine, endLine = endLine, startLine
	}
	if text := extractLineSelection(lines, [2]int{startLine, 0}, [2]int{endLine, 0}); text != "" {
		a.copyText(text)
	}
}

func (a *App) applyDetailMotion(dest detailPos, inclusive bool) {
	lines, origin := a.detailLines(), posFrom(a.DetailCursor)
	dest = clampDetailPos(lines, dest)
	from, to := origin, dest
	if compareDetailPos(dest, origin) < 0 {
		from, to = dest, origin
	}
	if inclusive {
		to = bumpExclusive(lines, to)
	}
	if a.DetailOp == "y" && !a.detailSelectionActive() {
		a.yankCharRange(from.coords(), to.coords())
		a.resetDetailPending()
		return
	}
	if a.detailSelectionActive() && inclusive {
		if compareDetailPos(dest, origin) < 0 {
			end := to.coords()
			a.DetailAnchor = &end
			a.setDetailCursor(dest.coords())
		} else {
			a.setDetailCursor(to.coords())
		}
	} else {
		a.setDetailCursor(dest.coords())
	}
	a.resetDetailPending()
}

func (a *App) applyDetailRange(start, end detailPos) {
	lines := a.detailLines()
	start, end = clampDetailPos(lines, start), clampDetailPos(lines, end)
	if a.DetailOp == "y" && !a.detailSelectionActive() {
		a.yankCharRange(start.coords(), end.coords())
		a.resetDetailPending()
		return
	}
	if !a.detailSelectionActive() {
		return
	}
	a.DetailSelectMode = "char"
	a.resetMouseSelection()
	anchor := start.coords()
	a.DetailAnchor = &anchor
	a.setDetailCursor(end.coords())
	a.resetDetailPending()
}

func (a *App) repeatDetailMotion(step func([]string, detailPos) detailPos, inclusive bool) {
	lines, p := a.detailLines(), posFrom(a.DetailCursor)
	for range a.detailRepeat() {
		next := step(lines, p)
		if compareDetailPos(next, p) == 0 {
			p = next
			break
		}
		p = next
	}
	a.applyDetailMotion(p, inclusive)
}

func (a *App) detailToggleSelect(mode string) {
	if a.DetailSelectMode == mode {
		a.resetDetailSelection()
		return
	}
	a.DetailSelectMode = mode
	a.resetMouseSelection()
	line, col := a.DetailCursor[0], a.DetailCursor[1]
	if mode == "line" {
		lines := a.detailLines()
		if len(lines) == 0 {
			a.DetailAnchor, a.DetailCursor = &[2]int{0, 0}, [2]int{0, 0}
			return
		}
		line = min(max(line, 0), len(lines)-1)
		a.DetailAnchor = &[2]int{line, 0}
		a.DetailCursor = [2]int{line, runeCount(lines[line])}
		return
	}
	a.DetailAnchor = &[2]int{line, col}
}

func (a *App) detailYank() {
	if !a.detailSelectionActive() {
		return
	}
	lines, text := a.detailLines(), ""
	if a.DetailSelectMode == "line" {
		text = extractLineSelection(lines, *a.DetailAnchor, a.DetailCursor)
	} else {
		text = extractCharSelection(lines, *a.DetailAnchor, a.DetailCursor)
	}
	if text != "" {
		a.copyText(text)
	}
	a.resetDetailSelection()
}

func (a *App) detailMoveCursor(deltaLine, deltaCol int) {
	lines := a.detailLines()
	if len(lines) == 0 {
		return
	}
	line := min(max(a.DetailCursor[0]+deltaLine, 0), len(lines)-1)
	col, n := a.DetailCursor[1], runeCount(lines[line])
	if deltaCol != 0 {
		col = min(max(col+deltaCol, 0), n)
	} else if deltaLine != 0 {
		col = min(col, n)
	}
	a.DetailCursor = [2]int{line, col}
	a.ensureDetailCursorVisible(lines)
}

func (a *App) handleDetailSearchKey(key string) {
	switch key {
	case "enter":
		a.applyDetailSearch()
	case "esc":
		a.DetailQuery, a.DetailMatchIndex, a.DetailSearching, a.ShowCursor = "", 0, false, false
	case "backspace":
		if runes := []rune(a.DetailQuery); len(runes) > 0 {
			a.DetailQuery = string(runes[:len(runes)-1])
		}
	default:
		if isPrintableKey(key) {
			a.DetailQuery += key
		}
	}
}

func (a *App) runDetailFind(cmd string, ch rune, count int, remember bool) {
	dest, ok := findChar(a.detailLines(), posFrom(a.DetailCursor), ch, cmd == "f" || cmd == "t", cmd == "t" || cmd == "T", count)
	if !ok {
		a.resetDetailPending()
		return
	}
	if remember {
		a.DetailLastFind, a.DetailLastChar = cmd, ch
	}
	a.applyDetailMotion(dest, inclusiveMotion(cmd))
}

func (a *App) handleDetailObject(key string) {
	around := a.DetailObjWait != "i"
	a.DetailObjWait = ""
	lines, p, count := a.detailLines(), posFrom(a.DetailCursor), a.detailRepeat()
	switch key {
	case "w", "W":
		if start, end, ok := wordRange(lines, p, key == "W", around, count); ok {
			a.applyDetailRange(start, end)
			return
		}
	case "`", `"`, "'":
		if p.line >= 0 && p.line < len(lines) {
			if sc, ec, ok := quoteRange(lines[p.line], p.col, []rune(key)[0], around, count); ok {
				a.applyDetailRange(detailPos{p.line, sc}, detailPos{p.line, ec})
				return
			}
		}
	}
	a.resetDetailPending()
}

func (a *App) handleDetailKey(key string) {
	if a.DetailSearching {
		a.handleDetailSearchKey(key)
		return
	}
	if a.DetailFindWait != "" {
		cmd := a.DetailFindWait
		a.DetailFindWait = ""
		if runes := []rune(key); key != "esc" && len(runes) == 1 {
			a.runDetailFind(cmd, runes[0], a.detailRepeat(), true)
			return
		}
		a.resetDetailPending()
		return
	}
	if a.DetailObjWait != "" {
		a.handleDetailObject(key)
		return
	}
	if key == "esc" || key == "backspace" {
		if a.detailHasPending() {
			a.resetDetailPending()
		} else if a.detailSelectionActive() {
			a.resetDetailSelection()
		} else {
			a.closeDetail()
		}
		return
	}
	if a.DetailPendingG {
		a.DetailPendingG = false
		if key == "g" {
			a.gotoDetailLine(a.detailRepeat(), false)
			a.resetDetailPending()
			return
		}
	}
	if a.appendDetailCount(key) {
		return
	}
	moveDelta := func(dl, dc int) {
		n := a.detailRepeat()
		a.resetDetailPending()
		for range n {
			a.detailMoveCursor(dl, dc)
		}
	}
	switch key {
	case "up", "k", "K":
		moveDelta(-1, 0)
		return
	case "down", "j", "J":
		moveDelta(1, 0)
		return
	case "left", "h", "H":
		moveDelta(0, -1)
		return
	case "right", "l", "L":
		moveDelta(0, 1)
		return
	case "w", "W":
		a.repeatDetailMotion(func(l []string, p detailPos) detailPos { return wordForward(l, p, key == "W") }, false)
		return
	case "b", "B":
		a.repeatDetailMotion(func(l []string, p detailPos) detailPos { return wordBack(l, p, key == "B") }, false)
		return
	case "e", "E":
		a.repeatDetailMotion(func(l []string, p detailPos) detailPos { return wordEnd(l, p, key == "E") }, true)
		return
	case "0":
		a.applyDetailMotion(lineBegin(posFrom(a.DetailCursor)), false)
		return
	case "^":
		a.applyDetailMotion(lineFirstNonBlank(a.detailLines(), posFrom(a.DetailCursor)), false)
		return
	case "$":
		lines := a.detailLines()
		p := posFrom(a.DetailCursor)
		p.line = min(p.line+max(0, a.detailRepeat()-1), max(0, len(lines)-1))
		a.applyDetailMotion(lineEnd(lines, p), true)
		return
	case "}":
		a.repeatDetailMotion(paraForward, false)
		return
	case "{":
		a.repeatDetailMotion(paraBack, false)
		return
	case "%":
		if dest, ok := matchBracket(a.detailLines(), posFrom(a.DetailCursor)); ok {
			a.applyDetailMotion(dest, true)
		} else {
			a.resetDetailPending()
		}
		return
	case "f", "F", "t", "T":
		a.DetailFindWait = key
		return
	case ";", ",":
		if a.DetailLastFind != "" && a.DetailLastChar != 0 {
			cmd := a.DetailLastFind
			if key == "," {
				cmd = flipFindCmd(cmd)
			}
			a.runDetailFind(cmd, a.DetailLastChar, a.detailRepeat(), false)
		} else {
			a.resetDetailPending()
		}
		return
	case "i", "a":
		if a.detailSelectionActive() || a.DetailOp == "y" {
			a.DetailObjWait = key
			return
		}
	case "o":
		if a.detailSelectionActive() {
			anchor, cursor := *a.DetailAnchor, a.DetailCursor
			a.DetailAnchor = &cursor
			a.setDetailCursor(anchor)
			a.resetDetailPending()
			return
		}
	case "Y":
		origin := posFrom(a.DetailCursor)
		a.yankCharRange(origin.coords(), lineEnd(a.detailLines(), origin).coords())
		a.resetDetailPending()
		return
	case "y":
		if a.detailSelectionActive() {
			a.detailYank()
			a.resetDetailPending()
		} else if a.DetailOp == "y" {
			a.yankLineRange(a.DetailCursor[0], a.DetailCursor[0]+a.detailRepeat()-1)
			a.resetDetailPending()
		} else {
			a.DetailOp = "y"
		}
		return
	case "v", "V":
		mode := "char"
		if key == "V" {
			mode = "line"
		}
		a.resetDetailPending()
		a.detailToggleSelect(mode)
		return
	case "q", "Q":
		if a.detailSelectionActive() {
			a.resetDetailSelection()
			a.resetDetailPending()
		} else {
			a.closeDetail()
		}
		return
	}
	pageHeight := a.detailBodyHeight()
	half := max(1, pageHeight/2)
	switch key {
	case "pgup", "ctrl-b":
		a.scrollDetailBy(-pageHeight)
	case "pgdn", "ctrl-f":
		a.scrollDetailBy(pageHeight)
	case "ctrl-u":
		a.scrollDetailBy(-half)
	case "ctrl-d":
		a.scrollDetailBy(half)
	case "g":
		a.DetailPendingG = true
		return
	case "G", "end":
		if a.DetailCountOn {
			a.gotoDetailLine(a.detailRepeat(), key == "G")
		} else {
			lines := a.detailLines()
			if len(lines) > 0 {
				a.DetailCursor = [2]int{len(lines) - 1, runeCount(lines[len(lines)-1])}
			}
			a.DetailScroll = 1 << 30
			a.ensureDetailCursorVisible(lines)
		}
	case "home":
		a.DetailCursor, a.DetailScroll = [2]int{0, 0}, 0
	case "/":
		a.DetailSearching, a.ShowCursor = true, true
	case "?":
		a.openHelp()
	case "n", "N":
		delta, n := 1, a.detailRepeat()
		if key == "N" {
			delta = -1
		}
		a.resetDetailPending()
		for range n {
			a.jumpDetailMatch(delta)
		}
		return
	}
	a.resetDetailPending()
}

func (a *App) appendDetailCount(key string) bool {
	if len(key) != 1 || key[0] < '0' || key[0] > '9' || (key == "0" && !a.DetailCountOn) {
		return false
	}
	a.DetailCountOn = true
	a.DetailCount = min(9999, a.DetailCount*10+int(key[0]-'0'))
	return true
}

func (a *App) gotoDetailLine(number int, firstNonBlank bool) {
	lines := a.detailLines()
	if len(lines) == 0 {
		a.DetailCursor, a.DetailScroll = [2]int{0, 0}, 0
		return
	}
	line, col := min(max(number-1, 0), len(lines)-1), 0
	if firstNonBlank {
		col = lineFirstNonBlank(lines, detailPos{line: line}).col
	}
	a.DetailCursor = [2]int{line, col}
	a.ensureDetailCursorVisible(lines)
}
