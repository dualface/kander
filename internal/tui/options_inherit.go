package tui

import (
	"strconv"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
)

// optionTitle appends ":" after a field name. Existing trailing colons or spaces are trimmed first.
func optionTitle(name string) string {
	name = strings.TrimRightFunc(name, func(r rune) bool {
		return unicode.IsSpace(r) || r == ':' || r == '：'
	})
	return name + ":"
}

func (p *optionsPanel) inheritTitle(title, display string, path ...string) string {
	title = optionTitle(title)
	// A value of the project policy shows where it comes from on both tabs.
	if label := p.session.PolicyLabel(path...); label != "" {
		return title + "  " + label
	}
	if p.session == nil || !p.session.EditingOverlay() || p.session.FieldOverridden(path...) {
		return title
	}
	return title + "  " + p.session.FormatInherited(display)
}

func (p *optionsPanel) overridePresence(path ...string) bool {
	return p.session != nil && p.session.FieldOverridden(path...)
}

func (p *optionsPanel) rebuildIfOverrideChanged(before bool, key string, path ...string) {
	if p.session == nil || !p.session.EditingOverlay() {
		return
	}
	if p.session.FieldOverridden(path...) != before {
		p.rebuildAt(key)
	}
}

const (
	restoreChoiceYes = "yes"
	restoreChoiceNo  = "no"

	optionsConfirmRestore = 1
	optionsConfirmHerdr   = 2
)

// addPageRestore appends one page-level restore control when the Project tab has
// overrides for the current section. Selecting it opens a confirmation dialog.
func (b *formBinding) addPageRestore(p *optionsPanel) {
	if p == nil || p.session == nil || !p.session.EditingOverlay() || !p.session.SectionHasOverrides(p.current) {
		return
	}
	flag := false
	b.restoreFlag = &flag
	b.addSpacer()
	b.addField(inlineConfirm().
		Title(optionTitle(t("tui.restore_field_inherit"))).
		Value(&flag))
}

// applyRestores opens the restore confirmation when the page-level control is selected.
func (b *formBinding) applyRestores(p *optionsPanel) bool {
	if p == nil || b.restoreFlag == nil || !*b.restoreFlag {
		return false
	}
	*b.restoreFlag = false
	p.wantRestoreConfirm = true
	return true
}

func (p *optionsPanel) openRestoreConfirm() tea.Cmd {
	if p.current == "" {
		return nil
	}
	p.restoreConfirming = true
	p.confirmKind = optionsConfirmRestore
	p.confirm = &confirmDialog{phase: confirmReady}
	return nil
}

func (p *optionsPanel) updateConfirm(msg tea.Msg) tea.Cmd {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	switch p.confirm.handleKey(mapKey(key)) {
	case confirmAccept:
		return p.finishOptionsConfirm(true)
	case confirmCancel, confirmClose:
		return p.finishOptionsConfirm(false)
	}
	return nil
}

func (p *optionsPanel) finishOptionsConfirm(accepted bool) tea.Cmd {
	kind := p.confirmKind
	p.confirm = nil
	p.confirmKind = 0
	p.restoreConfirming = false
	switch kind {
	case optionsConfirmRestore:
		p.restoreChoice = restoreChoiceNo
		if accepted {
			p.restoreChoice = restoreChoiceYes
		}
		return p.finishRestoreConfirm()
	case optionsConfirmHerdr:
		p.installHerdr = accepted
		return p.finishHerdrInstall()
	}
	return nil
}

func (p *optionsPanel) renderConfirm() (popupBox, string) {
	title := t("tui.restore_field_inherit")
	paragraphs := []string{t("tui.restore_page_confirm")}
	if p.confirmKind == optionsConfirmHerdr {
		title = menu.HerdrInstallPrompt()
		paragraphs = []string{menu.HerdrInstallCommand()}
	}
	yes, no := "["+t("tui.mouse_yes")+"]", "["+t("tui.mouse_no")+"]"
	box, out := p.app.renderConfirm(paragraphs, yes+"  "+no+"\n"+confirmHint(confirmReady), title, &p.confirm.bodyView)
	p.confirmHits = nil
	for row, line := range strings.Split(ansi.Strip(out), "\n") {
		for _, button := range []struct {
			label  string
			accept bool
		}{{yes, true}, {no, false}} {
			if index := strings.Index(line, button.label); index >= 0 {
				p.confirmHits = append(p.confirmHits, optionsConfirmHit{box.X + displayWidth(line[:index]), box.Y + row, displayWidth(button.label), button.accept})
			}
		}
	}
	return box, out
}

func (p *optionsPanel) finishRestoreConfirm() tea.Cmd {
	section := p.current
	p.restoreConfirming = false
	if p.restoreChoice == restoreChoiceYes && p.session != nil {
		if err := p.session.RestoreSection(section); err != nil {
			p.showReport(t("tui.load_failed"), nil, err.Error())
			return nil
		}
		p.syncAppFromSession()
		p.dirty = p.session.HasUnsaved()
	}
	if section == "" {
		return p.openRoot()
	}
	return p.openSection(section)
}

func (p *optionsPanel) syncAppFromSession() {
	if p == nil || p.app == nil || p.session == nil || p.session.Config == nil {
		return
	}
	tui := p.session.Config.TUI
	p.loadedTUI = tui
	p.appliedTUI = nil
	p.app.Theme = tui.Theme
	p.app.AutoThemes = autoThemes{Light: tui.ThemeLight, Dark: tui.ThemeDark}
	p.app.Columns = tui.Columns
	p.app.MinColumnWidth = tui.MinColumnWidth
	p.app.RefreshSecs = tui.Refresh
	p.app.syncSummaryStrongInterval()
	p.app.Model.Single = tui.Single
	p.app.Compact = tui.Compact
}

func formatBool(flag bool) string {
	if flag {
		return t("config.switch_on")
	}
	return t("config.switch_off")
}

func formatInt(value int) string {
	return strconv.Itoa(value)
}

func overlayDisplayLocation(p *optionsPanel) config.OverlayLocation {
	if p.session != nil && p.session.OverlayLocation.Path != "" {
		return p.session.OverlayLocation
	}
	loc, err := config.ResolveOverlayLocation("")
	if err != nil {
		return config.OverlayLocation{}
	}
	return loc
}

func overlayBasePath(p *optionsPanel) string {
	if p.session != nil && p.session.BasePath != "" {
		return p.session.BasePath
	}
	path, err := config.ConfigPath()
	if err != nil {
		return ""
	}
	return path
}

func (p *optionsPanel) setOverlayTUIField(field string, value any) {
	if err := p.session.SetTUIField(field, value); err != nil {
		p.showReport(t("tui.save_failed"), nil, err.Error())
	}
}

type optionsConfirmHit struct {
	x, y, width int
	accept      bool
}

func (p *optionsPanel) clickConfirmation(x, y int) tea.Cmd {
	if p.confirm.phase != confirmReady {
		return nil
	}
	for _, hit := range p.confirmHits {
		if y == hit.y && x >= hit.x && x < hit.x+hit.width {
			return p.finishOptionsConfirm(hit.accept)
		}
	}
	return nil
}
