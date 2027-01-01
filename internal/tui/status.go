package tui

import (
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/internal/remote"
)

func (a *App) statusError() string {
	var parts []string
	if err := a.Model.Error(); err != "" {
		parts = append(parts, err)
	}
	if a.PrefsError != "" {
		parts = append(parts, a.PrefsError)
	}
	return strings.Join(parts, " | ")
}

func itoa(n int) string { return strconv.Itoa(n) }

func orUnassigned(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func executionLabel(task Task) string {
	label := remote.ExecutionLabel(task.Owner, task.ClaimClientID, task.ClaimStatus)
	if task.Owner == "" {
		return strings.TrimPrefix(label, "@")
	}
	return label
}

func (a *App) executionLabel(task Task) string {
	return executionLabel(task)
}

func (a *App) showJournalWarnings(warnings []string) {
	if len(warnings) > 0 {
		a.showFocusNotice(strings.Join(warnings, " "))
	}
}

type statusAction int

const (
	statusActionNone statusAction = iota
	statusActionUpgrade
	statusActionRulesStatus
	statusActionChat
	statusActionOptions
	statusActionHelp
)

type statusActionHit struct {
	x, width int
	action   statusAction
}

func (a *App) popupClick(x, y, bstate int) bool {
	if mouseLeftClicked(bstate) {
		return true
	}
	return mouseButton1Released(bstate) && x == a.mouse.downX && y == a.mouse.downY
}

func (a *App) handleStatusMouse(x, y, bstate int) bool {
	height, _ := a.size()
	if y != height-1 || a.transientNotice() != "" || mouseWheelDelta(bstate) != 0 {
		return false
	}
	if a.popupClick(x, y, bstate) {
		for _, hit := range a.statusHits {
			if x >= hit.x && x < hit.x+hit.width {
				switch hit.action {
				case statusActionUpgrade:
					a.openUpgradeDialog()
				case statusActionRulesStatus:
					a.openRulesStatusDialog()
				case statusActionChat:
					a.openChat()
				case statusActionOptions:
					a.openOptions()
				case statusActionHelp:
					a.openHelp()
				}
				break
			}
		}
	}
	return true
}
