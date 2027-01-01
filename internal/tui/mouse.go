package tui

import "slices"

func (a *App) boardCardHit(x, y int) *mouseSel {
	return a.boardPane().cardHit(x, y)
}

func (a *App) detailHit(x, y int) *mouseSel {
	_, w := a.size()
	if y < detailBodyTop || y >= detailBodyTop+a.detailBodyHeight() {
		return nil
	}
	lineIndex := a.DetailScroll + (y - detailBodyTop)
	lines := a.detailLines()
	if lineIndex < 0 || lineIndex >= len(lines) {
		return nil
	}
	return &mouseSel{
		Kind: "detail", Line: lineIndex,
		Col: displayColumnToCharIndex(lines[lineIndex], min(max(x-2, 0), w-1)),
	}
}

func (a *App) extractBoardMouseSelection() string {
	if a.MouseAnchor == nil || a.MouseCursor == nil || a.MouseAnchor.Kind != "board" || a.MouseCursor.Kind != "board" || a.MouseAnchor.TaskID != a.MouseCursor.TaskID {
		return ""
	}
	idx := slices.IndexFunc(a.Model.Tasks, func(t Task) bool { return t.TaskID == a.MouseAnchor.TaskID })
	if idx < 0 {
		return ""
	}
	lines := a.boardCardLines(a.Model.Tasks[idx], a.MouseAnchor.ContentWidth)
	return extractMouseCharSelection(lines, [2]int{a.MouseAnchor.Line, a.MouseAnchor.Col}, [2]int{a.MouseCursor.Line, a.MouseCursor.Col})
}

func (a *App) finishMouseSelection() {
	if !a.MouseSelecting {
		return
	}
	if a.MouseAnchor == nil || a.MouseCursor == nil {
		a.resetMouseSelection()
		return
	}
	text := ""
	if a.MouseAnchor.Kind == "board" {
		text = a.extractBoardMouseSelection()
	} else if a.MouseAnchor.Kind == "detail" && a.MouseCursor.Kind == "detail" {
		text = extractMouseCharSelection(a.detailLines(), [2]int{a.MouseAnchor.Line, a.MouseAnchor.Col}, [2]int{a.MouseCursor.Line, a.MouseCursor.Col})
	}
	a.resetMouseSelection()
	if text != "" {
		a.copyText(text)
	}
}

func mouseTriggeredOutside(bstate, y, keepRow int) bool {
	return ((mouseButton1Released(bstate) && bstate&mouseBtn1Clicked == 0) || mouseLeftClicked(bstate)) && y != keepRow
}

func (a *App) handleDetailMouse(x, y, bstate int) {
	if a.DetailSearching {
		if mouseTriggeredOutside(bstate, y, detailRuleRow) {
			a.applyDetailSearch()
		}
		return
	}
	if mouseButton1Released(bstate) {
		if a.MouseSelecting {
			if a.mouseSelectionMoved() {
				a.finishMouseSelection()
				if bstate&mouseBtn1Clicked == 0 {
					a.SuppressClick = true
				}
			} else {
				a.resetMouseSelection()
			}
		}
		return
	}
	if a.MouseSelecting && (mouseButton1Dragging(bstate) || mouseLeftPressed(bstate)) {
		if hit := a.detailHit(x, y); hit != nil {
			a.MouseCursor = hit
		}
		return
	}
	if mouseLeftPressed(bstate) {
		a.resetDetailSelection()
		if hit := a.detailHit(x, y); hit != nil {
			a.MouseSelecting, a.MouseAnchor, a.MouseCursor = true, hit, hit
		}
		return
	}
	if delta := mouseWheelDelta(bstate); delta != 0 {
		a.scrollDetailBy(delta * mouseScrollStep)
	}
}

func (a *App) handleBoardClick(x, y, bstate int) {
	h, w := a.size()
	if h < minBoardHeight || w < 1 {
		return
	}
	if y == headerRow {
		a.Searching, a.ShowCursor = true, true
		return
	}
	if state := a.hitColumnStrip(x, y); state != "" {
		a.Model.FocusState(state)
		return
	}
	if y >= h-1 {
		return
	}
	hit := a.hitBoard(x, y)
	if hit == nil {
		return
	}
	switch hit.Kind {
	case "nav":
		a.Model.MoveColumn(hit.Delta)
	case "column":
		a.Model.FocusState(hit.State)
	case "task":
		a.Model.SelectTaskIndex(hit.State, hit.Index)
		if mouseLeftDoubleClicked(bstate) {
			a.openDetail()
		}

	}
}

func (a *App) handleBoardMouse(x, y, bstate int) {
	if mouseButton1Released(bstate) {
		if a.MouseSelecting && a.mouseSelectionMoved() {
			a.finishMouseSelection()
			if bstate&mouseBtn1Clicked == 0 {
				a.SuppressClick = true
			}
		} else {
			a.resetMouseSelection()
			if bstate&mouseBtn1Clicked == 0 {
				a.handleBoardClick(x, y, bstate)
			}
		}
		return
	}
	if a.MouseSelecting && (mouseButton1Dragging(bstate) || mouseLeftPressed(bstate)) {
		if hit := a.boardCardHit(x, y); hit != nil && a.MouseAnchor != nil && hit.TaskID == a.MouseAnchor.TaskID {
			a.MouseCursor = hit
		}
		return
	}
	if mouseLeftPressed(bstate) {
		if a.hitColumnStrip(x, y) == "" {
			if hit := a.boardCardHit(x, y); hit != nil {
				a.MouseSelecting, a.MouseAnchor, a.MouseCursor = true, hit, hit
			}
		}
		return
	}
	if delta := mouseWheelDelta(bstate); delta != 0 {
		if target := a.hitColumnAt(x, y); target != "" {
			a.Model.FocusState(target)
		}
		a.Model.MoveTask(delta)
		return
	}
	if !mouseLeftClicked(bstate) {
		return
	}
	if a.SuppressClick {
		a.SuppressClick = false
		return
	}
	a.handleBoardClick(x, y, bstate)
}

func (a *App) hitColumnAt(x, y int) string {
	return a.boardPane().hitColumnAt(x, y)
}

func (a *App) hitColumnStrip(x, y int) string {
	h, _ := a.size()
	if h < minBoardHeight {
		return ""
	}
	return a.boardPane().hitColumnStrip(x, y)
}

func (a *App) hitBoard(x, y int) *boardHit {
	return a.boardPane().hitBoard(x, y)
}

func layoutPanelForState(layout []boardLayout, state string) *boardLayout {
	if idx := slices.IndexFunc(layout, func(p boardLayout) bool { return p.State == state }); idx >= 0 {
		return &layout[idx]
	}
	return nil
}

func (a *App) HandleMouse(x, y, bstate int) {
	switch {
	case a.ImportPrompt != nil:
		a.handleImportPromptMouse(x, y, bstate)
	case a.StartConfirmation != nil:
		a.handleStartMouse(x, y, bstate)
	case a.WhatsNew != nil:
		a.handleWhatsNewMouse(x, y, bstate)
	case a.UpgradeDialog != nil:
		a.handleUpgradeDialogMouse(x, y, bstate)
	case a.RulesStatusDialog != nil:
		a.handleRulesStatusMouse(x, y, bstate)
	case a.Help:
		if delta := mouseWheelDelta(bstate); delta != 0 {
			a.helpView.SetYOffset(a.helpView.YOffset + delta*mouseScrollStep)
		} else if a.popupClick(x, y, bstate) && !a.helpBox.contains(x, y) {
			a.Help = false
		}
	case a.Overview != nil:
		a.handleOverviewMouse(x, y, bstate)
	case a.shouldShowWelcome():
		if mouseLeftClicked(bstate) {
			a.dismissWelcome()
		}
	case a.Options != nil:
		a.Options.HandleMouse(x, y, bstate)
	case a.Takeover != nil:
		a.handleTakeoverMouse(x, y, bstate)
	case a.Issues != nil:
		a.handleIssuesMouse(x, y, bstate)
	case a.Detail != nil:
		a.handleDetailMouse(x, y, bstate)
	case a.Searching:
		if mouseTriggeredOutside(bstate, y, headerRow) {
			a.Searching, a.ShowCursor = false, false
		}
	case a.handleStatusMouse(x, y, bstate):
	default:
		a.handleBoardMouse(x, y, bstate)
	}
	a.maybeOpenWhatsNew()
}
