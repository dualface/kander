package tui

import (
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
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

func (a *App) executionLabel(task Task) string {
	owner := orUnassigned(task.Owner, a.Context.Unassigned)
	if task.ClaimClientID == "" {
		return owner
	}
	switch task.ClaimStatus {
	case api.ClaimActive, api.ClaimLapsed, api.ClaimLost:
	default:
		return owner
	}
	host := remote.ClientHost(task.ClaimClientID)
	if host == "" {
		host = task.ClaimClientID
	}
	return owner + "@" + host
}

func (a *App) showJournalWarnings(warnings []string) {
	if len(warnings) > 0 {
		a.showFocusNotice(strings.Join(warnings, " "))
	}
}

type statusAction int

const (
	statusActionChat statusAction = iota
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
