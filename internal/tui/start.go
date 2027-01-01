package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
)

type startRequest struct {
	service *remote.Session
	launch.StartPreview
}

type startNotice struct{ full, compact string }

func runTaskStart(request startRequest) (result launch.StartResult, err error) {
	if request.Schedule != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return launch.ConfirmChain(ctx, request.service, request.StartPreview, request.Schedule.Digest)
	}
	if !backgroundStartLauncher(request.Launcher) {
		return launch.StartResult{}, fmt.Errorf("%s", t("tui.start_use_cli", request.Launcher))
	}
	if request.service == nil {
		return launch.StartResult{}, errors.New("board service is not bound")
	}
	if request.State == "backlog" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		task, err := request.service.Project.Show(ctx, request.TaskID)
		if err != nil {
			return result, err
		}
		revision := task.Revision
		if _, err := request.service.MoveTask(ctx, task.TaskID, api.Move{State: "todo", ExpectedRevision: &revision}); err != nil {
			return result, err
		}
	}
	return launch.StartRemote(request.Agent, request.Launcher, request.TaskID)
}

func backgroundStartLauncher(launcher string) bool {
	return terminal.HasCapability(launcher, func(c terminal.Capabilities) bool { return c.Container })
}

func (a *App) confirmSelectedStart() {
	selected := a.Model.SelectedTask()
	if selected == nil {
		a.showFocusNotice(t("tui.start_no_selection"))
		return
	}
	if selected.State != "backlog" && selected.State != "todo" {
		a.showFocusNotice(t("tui.start_invalid_state", selected.State))
		return
	}
	a.startSequence++
	sequence, id, prepare := a.startSequence, selected.TaskID, a.PrepareStart
	a.StartConfirmation = &startDialog{
		confirmDialog: confirmDialog{sequence: sequence, phase: confirmLoading},
		startRequest:  startRequest{StartPreview: launch.StartPreview{TaskID: id, State: selected.State}},
	}
	a.pendingWork = func() any {
		if prepare == nil {
			return confirmWork{kind: workStartPreview, sequence: sequence, id: id, err: errors.New("board service is not bound")}
		}
		request, err := prepare(id)
		return confirmWork{kind: workStartPreview, sequence: sequence, id: id, payload: request, err: err}
	}
	a.resetMouseSelection()
}

func (a *App) applyStartPreview(work confirmWork) {
	dialog := a.StartConfirmation
	if dialog == nil || !dialog.matches(work.sequence, confirmLoading) || dialog.TaskID != work.id {
		return
	}
	selected := a.Model.SelectedTask()
	if selected == nil || selected.TaskID != work.id {
		a.StartConfirmation = nil
		return
	}
	request, _ := work.payload.(startRequest)
	message := ""
	switch {
	case work.err != nil:
		dialog.finish(t("tui.start_failed", work.err.Error()), true)
		if len(request.Warnings) > 0 {
			dialog.message = strings.Join(append([]string{dialog.message}, request.Warnings...), " ")
		}
		return
	case request.State != "backlog" && request.State != "todo":
		message = t("tui.start_invalid_state", request.State)
	case request.Schedule == nil && !backgroundStartLauncher(request.Launcher):
		message = t("tui.start_use_cli", request.Launcher)
	}
	if message != "" {
		a.StartConfirmation = nil
		a.showFocusNotice(strings.Join(append([]string{message}, request.Warnings...), " "))
		return
	}
	dialog.startRequest, dialog.phase = request, confirmReady
}

func (a *App) handleStartConfirmation(key string) {
	dialog := a.StartConfirmation
	switch dialog.handleKey(key) {
	case confirmWait:
		a.showFocusNotice(t("dialog.loading_keys"))
	case confirmCancel, confirmClose:
		a.StartConfirmation = nil
	case confirmAccept:
		run, request, sequence := a.StartTask, dialog.startRequest, dialog.sequence
		dialog.run()
		a.pendingWork = func() any {
			result, err := run(request)
			return confirmWork{kind: workStartResult, sequence: sequence, payload: result, err: err}
		}
	}
}

func (a *App) applyStartResult(work confirmWork) {
	result, _ := work.payload.(launch.StartResult)
	a.requestBoardRefresh(true)
	message := ""
	compact := ""
	var unresolved *launch.UnresolvedError
	switch {
	case errors.As(work.err, &unresolved):
		message = t("tui.start_unresolved", unresolved.Error(), strings.Join(unresolved.NextSteps(), " | "))
	case work.err != nil:
		message = t("tui.start_failed", work.err.Error())
	case result.Authorization != "":
		message = t("handoff.authorized", result.Authorization)
		compact = message
	case result.Superseded:
		message = t("tui.start_superseded", result.TaskID)
	default:
		address := launch.OpaqueAddress(result.Plan, result.Outcome)
		message = t("tui.start_success", result.TaskID, result.Agent, result.Plan.Launcher, address)
		compact = t("tui.start_success_compact", result.Agent, result.Plan.Launcher, address)
	}
	for _, warning := range result.Warnings {
		message += " " + warning
		compact += " " + warning
	}
	if dialog := a.StartConfirmation; dialog != nil && dialog.matches(work.sequence, confirmRunning) {
		dialog.finish(message, work.err != nil)
	}
	a.showFocusNotice(message)
	if work.err == nil && !result.Superseded {
		a.startNotice = &startNotice{a.CopyNotice, strings.ReplaceAll(printableText(ansi.Strip(compact)), "\n", " ")}
	}
}

func (a *App) renderStartPopup(lines []string) (popupBox, string) {
	h, w := a.size()
	p := themePalette(a.themeName())
	for i, line := range lines {
		lines[i] = printableText(ansi.Strip(line))
	}
	frame := popup{MaxWidth: max(1, w-4)}
	inner := frame.inner(w, h, max(1, min(w-8, max(40, blockWidth(strings.Join(lines, "\n"))))))
	box, _, out := frame.render(p, w, h, inner, ansi.Wrap(strings.Join(lines, "\n"), inner, ""))
	return box, out
}

func (a *App) requestQuit() {
	if a.Options != nil {
		a.Options.cancelAgentProbe()
	}
	a.cancelBoardEvents()
	a.cancelPolicy()
	a.cancelOwnedReads()
	a.cancelOverviewSwitch()
	a.cancelOverviewReads()
	a.cancelAgentStatus()
	a.cancelImportInspect()
	a.cancelImportRun()
	a.cancelUpgradeCheck()
	a.cancelRulesStatus()
	a.cancelAutoRestart()
	a.Running = false
}

func (a *App) confirmCapturesKeys() bool {
	return a.ImportPrompt != nil || a.StartConfirmation != nil || a.Takeover != nil || (a.Options != nil && a.Options.confirm != nil)
}

func (a *App) activeStartNotice() bool {
	return a.startNotice != nil && a.CopyNotice == a.startNotice.full && a.Now().Before(a.CopyNoticeUntil)
}

func (a *App) displayNotice() string {
	if a.activeStartNotice() {
		_, w := a.size()
		if displayWidth(a.CopyNotice) > w-1 {
			return a.startNotice.compact
		}
	}
	return a.CopyNotice
}

func (a *App) startNoticeOverflows(width int) bool {
	return a.activeStartNotice() && displayWidth(a.startNotice.compact) > width-1
}

func (a *App) startTargetValid() bool {
	dialog := a.StartConfirmation
	if dialog == nil {
		return false
	}
	selected := a.Model.SelectedTask()
	return selected != nil && selected.TaskID == dialog.TaskID
}

type startDialog struct {
	confirmDialog
	startRequest
}

func startDialogTitle(dialog *startDialog) string {
	if title := confirmSharedTitle(dialog.phase, dialog.failed); title != "" {
		return title
	}
	if dialog.Schedule != nil {
		return t("handoff.authorize_chain")
	}
	return t("tui.start_confirm")
}

func (a *App) renderStartConfirmation() (popupBox, string) {
	dialog := a.StartConfirmation
	paragraphs := []string{dialog.TaskID + "\n" + t("tui.start_state", dialog.State)}
	hint := confirmHint(dialog.phase)
	switch dialog.phase {
	case confirmLoading:
		paragraphs = append(paragraphs, confirmSettings("", ""))
	case confirmFinished:
		paragraphs = []string{dialog.message}
	default:
		paragraphs = append(paragraphs, confirmSettings(dialog.Agent, dialog.Launcher))
		if dialog.Tier != "" {
			paragraphs = append(paragraphs, t("tiers.tui_start_tier", dialog.Tier))
		}
		if dialog.Schedule != nil {
			paragraphs = append(paragraphs, dialog.Schedule.Text())
		} else if dialog.State == "backlog" {
			paragraphs = append(paragraphs, t("tui.start_backlog"))
		}
		paragraphs = append(paragraphs, dialog.Warnings...)
	}
	return a.renderConfirm(paragraphs, hint, startDialogTitle(dialog), &dialog.bodyView)
}

func (a *App) handleStartMouse(x, y, buttons int) {
	if a.StartConfirmation.handleWheel(x, y, buttons, a.handleBoardMouse, a.startTargetValid) {
		a.StartConfirmation = nil
	}
}
