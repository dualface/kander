package tui

import (
	"context"
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/install"
)

type upgradeDialog struct {
	reminder   install.UpgradeReminder
	view       viewport.Model
	box        popupBox
	copyStatus string
	copyFailed bool
}

type upgradeCheckResult struct {
	seq      uint64
	reminder *install.UpgradeReminder
	err      error
}

func (a *App) startUpgradeCheck() {
	if a.CheckUpgrade == nil {
		return
	}
	a.cancelUpgradeCheck()
	a.upgradeCheckQueued = true
}

func (a *App) cancelUpgradeCheck() {
	if a.upgradeCheckCancel != nil {
		a.upgradeCheckCancel()
		a.upgradeCheckCancel = nil
	}
	a.upgradeCheckQueued = false
	a.upgradeCheckSeq++
}

func (a *App) takeUpgradeCheck() tea.Cmd {
	if !a.upgradeCheckQueued || !a.Running || a.CheckUpgrade == nil {
		return nil
	}
	a.upgradeCheckQueued = false
	a.upgradeCheckSeq++
	seq := a.upgradeCheckSeq
	ctx, cancel := context.WithCancel(context.Background())
	a.upgradeCheckCancel = cancel
	check := a.CheckUpgrade
	return func() tea.Msg {
		defer cancel()
		reminder, err := check(ctx)
		return workMsg{payload: upgradeCheckResult{seq: seq, reminder: reminder, err: err}}
	}
}

func (a *App) applyUpgradeCheck(res upgradeCheckResult) {
	if res.seq != a.upgradeCheckSeq || !a.Running {
		return
	}
	a.upgradeCheckCancel = nil
	if res.err != nil || res.reminder == nil {
		return
	}
	copied := *res.reminder
	a.UpgradeReminder = &copied
}

func (a *App) openUpgradeDialog() {
	if a.UpgradeReminder == nil {
		return
	}
	a.UpgradeDialog = &upgradeDialog{
		reminder: *a.UpgradeReminder,
		view:     viewport.New(1, 1),
	}
	a.resetMouseSelection()
}

func (a *App) handleUpgradeDialogKey(key string) {
	d := a.UpgradeDialog
	if d == nil {
		return
	}
	switch key {
	case "esc":
		a.UpgradeDialog = nil
	case "y", "Y":
		ok, errText := a.CopyFn(d.reminder.Command)
		if ok {
			d.copyStatus = t("upgrade.copy_ok")
			d.copyFailed = false
		} else {
			reason := errText
			if reason == "" {
				reason = a.Context.ClipboardNA
			}
			d.copyStatus = t("upgrade.copy_failed", reason)
			d.copyFailed = true
		}
	case "up", "k":
		d.view.ScrollUp(1)
	case "down", "j":
		d.view.ScrollDown(1)
	case "pgup", "ctrl-b":
		d.view.ViewUp()
	case "pgdn", "ctrl-f":
		d.view.ViewDown()
	case "ctrl-u":
		d.view.HalfPageUp()
	case "ctrl-d":
		d.view.HalfPageDown()
	case "home":
		d.view.GotoTop()
	case "end":
		d.view.GotoBottom()
	}
}

func (a *App) handleUpgradeDialogMouse(x, y, bstate int) {
	d := a.UpgradeDialog
	if d == nil {
		return
	}
	if delta := mouseWheelDelta(bstate); delta != 0 {
		d.view.SetYOffset(d.view.YOffset + delta*mouseScrollStep)
		return
	}
	if a.popupClick(x, y, bstate) && !d.box.contains(x, y) {
		a.UpgradeDialog = nil
	}
}

func upgradeMethodLabel(r install.UpgradeReminder) string {
	if r.Method == install.InstallMethodHomebrew {
		formula := r.Formula
		if formula == "" {
			formula = install.BrewFormulaStable
		}
		return t("upgrade.method_homebrew", formula)
	}
	return t("upgrade.method_direct")
}

func (a *App) renderUpgradeDialog() (popupBox, string) {
	d := a.UpgradeDialog
	h, w := a.size()
	p := themePalette(a.themeName())
	clean := func(s string) string { return printableText(ansi.Strip(s)) }

	maxWidth := min(max(popupMinWidth, w-4), 88)
	frame := popup{
		Title:    clean(t("upgrade.title")),
		Hint:     clean(t("upgrade.keys_hint")),
		MaxWidth: maxWidth,
		TightFit: true,
	}
	wantInner := max(displayWidth(frame.Title), displayWidth(frame.Hint))
	for line := range strings.SplitSeq(d.reminder.Command, "\n") {
		wantInner = max(wantInner, displayWidth(clean(line)))
	}
	inner := frame.inner(w, h, max(44, wantInner))
	frame.Title = ansi.Wrap(frame.Title, inner, "")
	frame.Hint = ansi.Wrap(frame.Hint, inner, "")

	var lines []string
	meta := []struct {
		label string
		value string
	}{
		{clean(t("upgrade.label_current")), "v" + clean(d.reminder.Current)},
		{clean(t("upgrade.label_target")), "v" + clean(d.reminder.Target)},
		{clean(t("upgrade.label_method")), clean(upgradeMethodLabel(d.reminder))},
	}
	labelWidth := 0
	for _, row := range meta {
		labelWidth = max(labelWidth, displayWidth(row.label))
	}
	for _, row := range meta {
		prefix := row.label + ":" + strings.Repeat(" ", labelWidth-displayWidth(row.label)+1)
		for wrapped := range strings.SplitSeq(ansi.Wrap(prefix+row.value, inner, ""), "\n") {
			lines = append(lines, styleFor("popup", p).Render(wrapped))
		}
	}

	lines = append(lines, "", styleFor("popup-group", p).Render(ansi.Wrap(clean(t("upgrade.section_command")), inner, "")))
	for raw := range strings.SplitSeq(d.reminder.Command, "\n") {
		cleaned := clean(raw)
		if cleaned == "" {
			lines = append(lines, "")
			continue
		}
		for wrapped := range strings.SplitSeq(ansi.Wrap(cleaned, inner, ""), "\n") {
			lines = append(lines, styleFor("bold", p).Render(wrapped))
		}
	}

	if len(d.reminder.Notes) > 0 {
		lines = append(lines, "", styleFor("popup-group", p).Render(ansi.Wrap(clean(t("upgrade.section_notes")), inner, "")))
		for _, note := range d.reminder.Notes {
			text := "- " + clean(t(note.Key, note.Args...))
			for wrapped := range strings.SplitSeq(ansi.Wrap(text, inner, ""), "\n") {
				lines = append(lines, styleFor("popup", p).Render(wrapped))
			}
		}
	}

	content := strings.Join(lines, "\n")
	statusBlock := ""
	statusRows := 0
	if d.copyStatus != "" {
		wrappedStatus := ansi.Wrap(clean(d.copyStatus), inner, "")
		styleName := "popup-ok"
		if d.copyFailed {
			styleName = "popup-warn"
		}
		statusBlock = styleFor(styleName, p).Render(wrappedStatus)
		statusRows = blockHeight(statusBlock) + 1
	}

	available := max(1, h-2-frame.chrome()-statusRows)
	d.view.Width = inner
	d.view.Height = max(1, min(blockHeight(content), available))
	d.view.SetContent(content)
	d.view.SetYOffset(d.view.YOffset)

	body := d.view.View()
	if statusBlock != "" {
		body = body + "\n\n" + statusBlock
	}
	box, _, out := frame.render(p, w, h, inner, body)
	d.box = box
	return box, out
}
