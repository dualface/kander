package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/remote"
)

const whatsNewVersion = "2.0"

type whatsNewDialog struct {
	view viewport.Model
	box  popupBox
}

func defaultReadHostRecord() (remote.HostRecord, error) {
	home, err := remote.Home()
	if err != nil {
		return remote.HostRecord{}, err
	}
	return remote.ReadHostRecord(home)
}

func defaultDismissWhatsNew(version string) error {
	home, err := remote.Home()
	if err != nil {
		return err
	}
	return remote.RecordWhatsNewDismissed(home, version)
}

func (a *App) openWhatsNew() {
	a.whatsNewAutoDone = true
	a.WhatsNew = &whatsNewDialog{
		view: viewport.New(1, 1),
	}
	a.resetMouseSelection()
}

func (a *App) suppressWhatsNew() {
	a.whatsNewSuppressed = true
	a.whatsNewAutoDone = true
}

func (a *App) importInspectPending() bool {
	return a.importInspectQueued || a.importInspectCancel != nil
}

func (a *App) hasWhatsNewBlocker() bool {
	return a.ImportPrompt != nil || a.WhatsNew != nil ||
		a.TaskActions != nil || a.Chat != nil || a.Options != nil ||
		a.StartConfirmation != nil || a.Takeover != nil || a.Issues != nil ||
		a.Overview != nil || a.UpgradeDialog != nil || a.RulesStatusDialog != nil || a.Detail != nil ||
		a.Help || a.Searching
}

func (a *App) maybeOpenWhatsNew() {
	if a == nil || !a.Running || !a.whatsNewAutoArmed || a.whatsNewAutoDone || a.whatsNewSuppressed {
		return
	}
	if a.importInspectPending() || a.hasWhatsNewBlocker() {
		return
	}
	readRecord := a.ReadHostRecord
	if readRecord == nil {
		readRecord = defaultReadHostRecord
	}
	rec, err := readRecord()
	a.whatsNewAutoDone = true
	if err != nil || !rec.IsPre2UpgradeUser() || rec.WhatsNewDismissed == whatsNewVersion {
		return
	}
	a.openWhatsNew()
}

func (a *App) dismissWhatsNew() error {
	dismiss := a.DismissWhatsNew
	if dismiss == nil {
		dismiss = defaultDismissWhatsNew
	}
	return dismiss(whatsNewVersion)
}

func (a *App) handleWhatsNewKey(key string) {
	d := a.WhatsNew
	if d == nil {
		return
	}
	switch key {
	case "enter", "esc":
		a.WhatsNew = nil
	case "x", "X":
		a.WhatsNew = nil
		if err := a.dismissWhatsNew(); err != nil {
			a.showFocusNotice(t("whatsnew.dismiss_failed", err.Error()))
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

func (a *App) handleWhatsNewMouse(x, y, bstate int) {
	d := a.WhatsNew
	if d == nil {
		return
	}
	if delta := mouseWheelDelta(bstate); delta != 0 {
		d.view.SetYOffset(d.view.YOffset + delta*mouseScrollStep)
		return
	}
	if a.popupClick(x, y, bstate) && !d.box.contains(x, y) {
		a.WhatsNew = nil
	}
}

func (a *App) renderWhatsNew() (popupBox, string) {
	d := a.WhatsNew
	h, w := a.size()
	p := themePalette(a.themeName())
	clean := func(s string) string { return printableText(ansi.Strip(s)) }

	maxWidth := min(max(popupMinWidth, w-4), 96)
	frame := popup{
		Title:    clean(t("whatsnew.title")),
		Hint:     clean(t("whatsnew.keys_hint")),
		MaxWidth: maxWidth,
		TightFit: true,
	}

	intro := clean(t("whatsnew.intro"))
	docsLink := clean(t("whatsnew.docs_link"))
	items := []struct {
		label string
		desc  string
	}{
		{clean(t("whatsnew.item_handoff_label")), clean(t("whatsnew.item_handoff_desc"))},
		{clean(t("whatsnew.item_overview_label")), clean(t("whatsnew.item_overview_desc"))},
		{clean(t("whatsnew.item_web_label")), clean(t("whatsnew.item_web_desc"))},
		{clean(t("whatsnew.item_multi_host_label")), clean(t("whatsnew.item_multi_host_desc"))},
		{clean(t("whatsnew.item_token_label")), clean(t("whatsnew.item_token_desc"))},
	}
	diffs := []string{
		"- " + clean(t("whatsnew.diff_server")),
		"- " + clean(t("whatsnew.diff_rules")),
		"- " + clean(t("whatsnew.diff_groups")),
	}
	diffTitle := clean(t("whatsnew.diff_title"))

	labelWidth := 0
	for _, item := range items {
		labelWidth = max(labelWidth, displayWidth(item.label))
	}

	wantInner := max(displayWidth(frame.Title), displayWidth(frame.Hint), displayWidth(intro), displayWidth(docsLink), displayWidth(diffTitle))
	for _, item := range items {
		wantInner = max(wantInner, labelWidth+2+displayWidth(item.desc))
	}
	for _, diff := range diffs {
		wantInner = max(wantInner, displayWidth(diff))
	}

	inner := frame.inner(w, h, max(44, wantInner))
	frame.Title = ansi.Wrap(frame.Title, inner, "")
	frame.Hint = ansi.Wrap(frame.Hint, inner, "")

	bodyStyle := styleFor("popup", p)
	labelStyle := styleFor("bold", p)
	groupStyle := styleFor("popup-group", p)
	dimStyle := styleFor("popup-dim", p)

	var lines []string
	for wrapped := range strings.SplitSeq(ansi.Wrap(intro, inner, ""), "\n") {
		lines = append(lines, labelStyle.Render(wrapped))
	}
	lines = append(lines, "")

	sideBySide := inner >= labelWidth+2+24
	for _, item := range items {
		if sideBySide {
			descWidth := inner - labelWidth - 2
			pad := strings.Repeat(" ", labelWidth-displayWidth(item.label)+2)
			indent := strings.Repeat(" ", labelWidth+2)
			first := true
			for wrapped := range strings.SplitSeq(ansi.Wrap(item.desc, descWidth, ""), "\n") {
				if first {
					lines = append(lines, labelStyle.Render(item.label)+bodyStyle.Render(pad+wrapped))
					first = false
				} else {
					lines = append(lines, bodyStyle.Render(indent+wrapped))
				}
			}
		} else {
			for wrapped := range strings.SplitSeq(ansi.Wrap(item.label, inner, ""), "\n") {
				lines = append(lines, labelStyle.Render(wrapped))
			}
			descWidth := max(1, inner-2)
			for wrapped := range strings.SplitSeq(ansi.Wrap(item.desc, descWidth, ""), "\n") {
				lines = append(lines, bodyStyle.Render("  "+wrapped))
			}
		}
	}

	lines = append(lines, "")
	for wrapped := range strings.SplitSeq(ansi.Wrap(diffTitle, inner, ""), "\n") {
		lines = append(lines, groupStyle.Render(wrapped))
	}
	for _, diff := range diffs {
		for wrapped := range strings.SplitSeq(ansi.Wrap(diff, inner, ""), "\n") {
			lines = append(lines, bodyStyle.Render(wrapped))
		}
	}

	lines = append(lines, "")
	for wrapped := range strings.SplitSeq(ansi.Wrap(docsLink, inner, ""), "\n") {
		lines = append(lines, dimStyle.Render(wrapped))
	}

	content := strings.Join(lines, "\n")
	available := max(1, h-2-frame.chrome())
	d.view.Width = inner
	d.view.Height = max(1, min(blockHeight(content), available))
	d.view.SetContent(content)
	d.view.SetYOffset(d.view.YOffset)

	box, _, out := frame.render(p, w, h, inner, d.view.View())
	d.box = box
	return box, out
}
