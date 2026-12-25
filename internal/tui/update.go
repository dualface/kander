package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/internal/install"
)

type updateOverlay struct {
	info       install.UpdateInfo
	bodyView   viewport.Model
	box        popupBox
	copyStatus string
	copyFailed bool
}

func (u *updateOverlay) scroll(delta int) {
	if u == nil || delta == 0 {
		return
	}
	if delta > 0 {
		u.bodyView.ScrollDown(delta)
	} else {
		u.bodyView.ScrollUp(-delta)
	}
}

func (a *App) receiveUpdateCheck(info *install.UpdateInfo, err error) {
	if err != nil || info == nil {
		return
	}
	copied := *info
	a.AvailableUpdate = &copied
}

func (a *App) openUpdateOverlay() {
	if a.AvailableUpdate == nil {
		return
	}
	a.UpdateOverlay = &updateOverlay{
		info:     *a.AvailableUpdate,
		bodyView: viewport.New(1, 1),
	}
	a.resetMouseSelection()
}

func (a *App) handleUpdateKey(key string) {
	overlay := a.UpdateOverlay
	if overlay == nil {
		return
	}
	switch key {
	case "esc":
		a.UpdateOverlay = nil
	case "y", "Y":
		ok, errMsg := a.CopyFn(overlay.info.Command)
		if ok {
			overlay.copyStatus = t("update.copied")
			overlay.copyFailed = false
		} else {
			if errMsg == "" {
				errMsg = a.Context.ClipboardNA
			}
			overlay.copyStatus = t("update.copy_failed", errMsg)
			overlay.copyFailed = true
		}
	case "up", "k":
		overlay.scroll(-1)
	case "down", "j":
		overlay.scroll(1)
	case "pgup", "ctrl-u":
		overlay.scroll(-max(1, overlay.bodyView.Height/2))
	case "pgdn", "ctrl-d":
		overlay.scroll(max(1, overlay.bodyView.Height/2))
	case "home":
		overlay.bodyView.GotoTop()
	case "end":
		overlay.bodyView.GotoBottom()
	}
}

func (a *App) handleUpdateMouse(x, y, bstate int) {
	overlay := a.UpdateOverlay
	if overlay == nil {
		return
	}
	if delta := mouseWheelDelta(bstate); delta != 0 {
		overlay.scroll(delta * mouseScrollStep)
		return
	}
	if a.popupClick(x, y, bstate) && !overlay.box.contains(x, y) {
		a.UpdateOverlay = nil
	}
}

func installMethodLabel(method install.InstallMethod) string {
	switch method {
	case install.InstallMethodHomebrew:
		return t("update.method_homebrew")
	default:
		return t("update.method_direct")
	}
}

func updateNoteText(key string) string {
	switch key {
	case install.UpdateNoteExitFirst:
		return t("update.note_exit_first")
	case install.UpdateNoteDataKept:
		return t("update.note_data_kept")
	case install.UpdateNoteImportV2:
		return t("update.note_import_v2")
	case install.UpdateNotePreferBrew:
		return t("update.note_prefer_brew")
	case install.UpdateNoteManualDoc:
		return t("update.note_manual_doc", t("update.upgrade_doc_url"))
	default:
		return ""
	}
}

func renderWrappedStyled(text string, inner int, p palette, tag string) string {
	wrapped := ansi.Wrap(text, inner, "")
	lines := strings.Split(wrapped, "\n")
	style := styleFor(tag, p)
	for i, line := range lines {
		lines[i] = style.Render(line)
	}
	return strings.Join(lines, "\n")
}

func (a *App) renderUpdate() (popupBox, string) {
	overlay := a.UpdateOverlay
	h, w := a.size()
	p := themePalette(a.themeName())
	clean := func(s string) string { return printableText(ansi.Strip(s)) }

	maxWidth := min(max(popupMaxWidth, w-6), 96)
	frame := popup{MaxWidth: maxWidth, TightFit: true}
	inner := frame.inner(w, h, max(40, maxWidth-4))
	frame.Title = ansi.Wrap(clean(t("update.title")), inner, "")

	sections := make([]string, 0, 3)
	meta := []string{
		clean(t("update.current_version", overlay.info.Current)),
		clean(t("update.target_version", overlay.info.Version)),
		clean(t("update.install_method", installMethodLabel(overlay.info.InstallMethod))),
	}
	sections = append(sections, ansi.Wrap(strings.Join(meta, "\n"), inner, ""))

	cmdHeading := renderWrappedStyled(clean(t("update.command_heading")), inner, p, "popup-group")
	rawLines := strings.Split(clean(overlay.info.Command), "\n")
	cmdLines := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		cmdLines = append(cmdLines, renderWrappedStyled(line, inner, p, "popup-title"))
	}
	sections = append(sections, cmdHeading+"\n"+strings.Join(cmdLines, "\n"))

	if len(overlay.info.NoteKeys) > 0 {
		notesHeading := renderWrappedStyled(clean(t("update.notes_heading")), inner, p, "popup-group")
		noteLines := make([]string, 0, len(overlay.info.NoteKeys))
		for _, key := range overlay.info.NoteKeys {
			if text := updateNoteText(key); text != "" {
				noteLines = append(noteLines, ansi.Wrap("- "+clean(text), inner, ""))
			}
		}
		if len(noteLines) > 0 {
			sections = append(sections, notesHeading+"\n"+strings.Join(noteLines, "\n"))
		}
	}

	content := strings.Join(sections, "\n\n")

	footerParts := make([]string, 0, 2)
	if overlay.copyStatus != "" {
		tag := "popup-ok"
		if overlay.copyFailed {
			tag = "popup-warn"
		}
		footerParts = append(footerParts, renderWrappedStyled(clean(overlay.copyStatus), inner, p, tag))
	}
	footerParts = append(footerParts, renderWrappedStyled(clean(t("update.overlay_keys")), inner, p, "popup-dim"))
	footer := strings.Join(footerParts, "\n")

	available := max(1, h-frame.chrome())
	footerHeight := blockHeight(footer)
	contentHeight := blockHeight(content)
	gap := "\n\n"
	blankRows := 1
	if contentHeight+blankRows+footerHeight > available {
		gap = "\n"
		blankRows = 0
	}
	viewHeight := max(0, min(contentHeight, available-footerHeight-blankRows))
	overlay.bodyView.Width = inner
	overlay.bodyView.Height = viewHeight
	overlay.bodyView.SetContent(content)
	overlay.bodyView.SetYOffset(overlay.bodyView.YOffset)

	body := footer
	if viewHeight > 0 {
		body = overlay.bodyView.View() + gap + footer
	}
	box, _, out := frame.render(p, w, h, inner, body)
	overlay.box = box
	return box, out
}
