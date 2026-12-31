package tui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/version"
)

const (
	rulesStatusInterval     = 60 * time.Second
	rulesStatusFetchTimeout = 10 * time.Second
	rulesStatusSeenFileName = "rules-status-seen.json"
)

type rulesStatusHostKind string

const (
	rulesHostInstalled          rulesStatusHostKind = "installed"
	rulesHostCurrent            rulesStatusHostKind = "current"
	rulesHostKanderTooOld       rulesStatusHostKind = "kander_too_old"
	rulesHostUnsupportedInstall rulesStatusHostKind = "unsupported_install"
	rulesHostFailed             rulesStatusHostKind = "failed"
	rulesHostDev                rulesStatusHostKind = "dev"
	rulesHostUnreported         rulesStatusHostKind = "unreported"
)

type rulesStatusHostRow struct {
	ClientID          string
	Name              string
	KanderVersion     string
	Kind              rulesStatusHostKind
	Code              string
	Message           string
	ChangedFiles      int
	ReportPackage     string
	InstalledVersion  string
	InstalledRevision int
}

type rulesStatusSummary struct {
	Package        api.RulesPackageSummary
	DisplayVersion string
	Succeeded      int
	NotUpdated     int
	Hosts          []rulesStatusHostRow
	Digest         string
}

type rulesStatusDialog struct {
	summary rulesStatusSummary
	view    viewport.Model
	box     popupBox
}

type rulesStatusResult struct {
	seq    uint64
	status api.RulesStatus
	err    error
}

type rulesStatusSeenRecord struct {
	Digest string `json:"digest"`
}

func defaultReadRulesStatusSeen() string {
	home, err := config.ClientHome()
	if err != nil {
		return ""
	}
	data, exists, err := fs.ReadRegularFileIfExists(home, filepath.Join(home, rulesStatusSeenFileName))
	if err != nil || !exists {
		return ""
	}
	var rec rulesStatusSeenRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return ""
	}
	return strings.TrimSpace(rec.Digest)
}

func defaultWriteRulesStatusSeen(digest string) error {
	home, err := config.ClientHome()
	if err != nil {
		return err
	}
	if err := fs.EnsureInheritedDirectoryPath(home); err != nil {
		return err
	}
	payload, err := json.Marshal(rulesStatusSeenRecord{Digest: digest})
	if err != nil {
		return err
	}
	return fs.WriteBytesAtomicInherited(home, filepath.Join(home, rulesStatusSeenFileName), append(payload, '\n'), true)
}

func (a *App) readRulesStatusSeen() string {
	if a.ReadRulesStatusSeen != nil {
		return strings.TrimSpace(a.ReadRulesStatusSeen())
	}
	return defaultReadRulesStatusSeen()
}

func (a *App) writeRulesStatusSeen(digest string) error {
	if a.WriteRulesStatusSeen != nil {
		return a.WriteRulesStatusSeen(digest)
	}
	return defaultWriteRulesStatusSeen(digest)
}

func (a *App) startRulesStatusCheck() {
	if a.CheckRulesStatus == nil {
		return
	}
	a.cancelRulesStatus()
	a.rulesStatusQueued = true
}

func (a *App) cancelRulesStatus() {
	if a.rulesStatusCancel != nil {
		a.rulesStatusCancel()
		a.rulesStatusCancel = nil
	}
	a.rulesStatusQueued = false
	a.rulesStatusSeq++
}

func (a *App) rulesStatusTick() {
	if !a.Running || a.CheckRulesStatus == nil || a.rulesStatusQueued || a.rulesStatusCancel != nil {
		return
	}
	if a.rulesStatusLastCheck.IsZero() || a.Now().Sub(a.rulesStatusLastCheck) >= rulesStatusInterval {
		a.rulesStatusQueued = true
	}
}

func (a *App) takeRulesStatus() tea.Cmd {
	if !a.rulesStatusQueued || !a.Running || a.CheckRulesStatus == nil {
		return nil
	}
	a.rulesStatusQueued = false
	a.rulesStatusSeq++
	seq := a.rulesStatusSeq
	a.rulesStatusLastCheck = a.Now()
	ctx, cancel := context.WithCancel(context.Background())
	a.rulesStatusCancel = cancel
	check := a.CheckRulesStatus
	return func() tea.Msg {
		defer cancel()
		status, err := check(ctx)
		return workMsg{payload: rulesStatusResult{seq: seq, status: status, err: err}}
	}
}

func (a *App) applyRulesStatus(res rulesStatusResult) {
	if res.seq != a.rulesStatusSeq || !a.Running {
		return
	}
	a.rulesStatusCancel = nil
	a.rulesStatusLastCheck = a.Now()
	if res.err != nil {
		var apiErr *api.Error
		if errors.As(res.err, &apiErr) && apiErr.Code == api.CodeRouteNotFound {
			a.RulesStatus = nil
		}
		return
	}
	if !a.rulesStatusSeenLoaded {
		a.rulesStatusSeenDigest = a.readRulesStatusSeen()
		a.rulesStatusSeenLoaded = true
	}
	a.RulesStatus = summarizeRulesStatus(res.status)
}

func (a *App) rulesStatusBanner() *rulesStatusSummary {
	if a == nil || a.RulesStatus == nil {
		return nil
	}
	if a.RulesStatus.Digest != "" && a.RulesStatus.Digest == a.rulesStatusSeenDigest {
		return nil
	}
	return a.RulesStatus
}

func (a *App) openRulesStatusDialog() {
	if a.RulesStatus == nil {
		return
	}
	a.RulesStatusDialog = &rulesStatusDialog{
		summary: *a.RulesStatus,
		view:    viewport.New(1, 1),
	}
	a.resetMouseSelection()
}

func (a *App) closeRulesStatusDialog() {
	d := a.RulesStatusDialog
	if d == nil {
		return
	}
	digest := d.summary.Digest
	a.RulesStatusDialog = nil
	if digest != "" {
		a.rulesStatusSeenDigest = digest
		a.rulesStatusSeenLoaded = true
		_ = a.writeRulesStatusSeen(digest)
	}
}

func (a *App) handleRulesStatusKey(key string) {
	d := a.RulesStatusDialog
	if d == nil {
		return
	}
	switch key {
	case "esc":
		a.closeRulesStatusDialog()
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

func (a *App) handleRulesStatusMouse(x, y, bstate int) {
	d := a.RulesStatusDialog
	if d == nil {
		return
	}
	if delta := mouseWheelDelta(bstate); delta != 0 {
		d.view.SetYOffset(d.view.YOffset + delta*mouseScrollStep)
		return
	}
	if a.popupClick(x, y, bstate) && !d.box.contains(x, y) {
		a.closeRulesStatusDialog()
	}
}

func isPrereleaseRulesVer(v string) bool {
	base, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(v), "v"), "+")
	return strings.Contains(base, "-")
}

func sanitizeSingleLine(s string) string {
	cleaned := printableText(ansi.Strip(s))
	cleaned = strings.ReplaceAll(cleaned, "\r", " ")
	cleaned = strings.ReplaceAll(cleaned, "\n", " ")
	return strings.TrimSpace(cleaned)
}

func sanitizeMultiline(s string) string {
	normalized := strings.ReplaceAll(s, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	return printableText(ansi.Strip(normalized))
}

func summarizeRulesStatus(status api.RulesStatus) *rulesStatusSummary {
	var validPkgs []api.RulesPackageSummary
	for _, pkg := range status.Packages {
		if pkg.Revision < 1 || rulespack.ValidateReleaseVersion(pkg.RulesVersion) != nil || rulespack.ValidateReleaseVersion(pkg.MinKanderVersion) != nil {
			continue
		}
		validPkgs = append(validPkgs, pkg)
	}
	if len(validPkgs) == 0 {
		return nil
	}
	slices.SortFunc(validPkgs, func(a, b api.RulesPackageSummary) int {
		if c := rulespack.CompareVersions(b.RulesVersion, b.Revision, a.RulesVersion, a.Revision); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})

	hosts := slices.Clone(status.Hosts)
	slices.SortFunc(hosts, func(a, b api.RulesStatusHost) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ClientID, b.ClientID))
	})

	for _, pkg := range validPkgs {
		if summary := summarizeRulesStatusForPackage(pkg, hosts); summary != nil {
			return summary
		}
	}
	return nil
}

func summarizeRulesStatusForPackage(pkg api.RulesPackageSummary, hosts []api.RulesStatusHost) *rulesStatusSummary {
	pkgPrerelease := isPrereleaseRulesVer(pkg.RulesVersion) || isPrereleaseRulesVer(pkg.MinKanderVersion)
	rows := make([]rulesStatusHostRow, 0, len(hosts))
	succeeded := 0
	notUpdated := 0
	triggered := false

	for _, h := range hosts {
		hostVer := strings.TrimSpace(h.KanderVersion)
		if hostVer == "" && h.Report != nil {
			hostVer = strings.TrimSpace(h.Report.KanderVersion)
		}
		row := rulesStatusHostRow{
			ClientID:      strings.TrimSpace(h.ClientID),
			Name:          cmp.Or(sanitizeSingleLine(h.Name), sanitizeSingleLine(h.ClientID)),
			KanderVersion: sanitizeSingleLine(hostVer),
		}

		if hostVer != "" && rulespack.IsDevVersion(hostVer) {
			row.Kind = rulesHostDev
			rows = append(rows, row)
			continue
		}

		reportMatches := h.Report != nil && (h.Report.Package == pkg.Name || (h.Report.Package == "" && h.Report.Result == api.RulesResultUnsupportedInstall))
		if reportMatches {
			row.ReportPackage = h.Report.Package
			row.Code = sanitizeSingleLine(h.Report.Code)
			row.Message = sanitizeSingleLine(h.Report.Message)
			row.ChangedFiles = len(h.Report.ChangedFiles)
			if h.Report.Installed != nil {
				row.InstalledVersion = sanitizeSingleLine(h.Report.Installed.RulesVersion)
				row.InstalledRevision = h.Report.Installed.Revision
			}
			switch h.Report.Result {
			case api.RulesResultInstalled:
				row.Kind = rulesHostInstalled
				succeeded++
				triggered = true
			case api.RulesResultCurrent:
				row.Kind = rulesHostCurrent
				succeeded++
			case api.RulesResultKanderTooOld:
				row.Kind = rulesHostKanderTooOld
				notUpdated++
				triggered = true
			case api.RulesResultUnsupportedInstall:
				row.Kind = rulesHostUnsupportedInstall
				notUpdated++
				triggered = true
			case api.RulesResultFailed:
				row.Kind = rulesHostFailed
				notUpdated++
				triggered = true
			default:
				row.Kind = rulesHostUnreported
			}
			rows = append(rows, row)
			continue
		}

		if hostVer != "" && version.Valid(hostVer) {
			hostStable := !isPrereleaseRulesVer(hostVer)
			if !(hostStable && pkgPrerelease) && version.Compare(hostVer, pkg.MinKanderVersion) < 0 {
				row.Kind = rulesHostKanderTooOld
				notUpdated++
				triggered = true
				rows = append(rows, row)
				continue
			}
		}

		row.Kind = rulesHostUnreported
		rows = append(rows, row)
	}

	if !triggered {
		return nil
	}

	summary := &rulesStatusSummary{
		Package:        pkg,
		DisplayVersion: rulespack.DisplayVersion(pkg.RulesVersion, pkg.Revision),
		Succeeded:      succeeded,
		NotUpdated:     notUpdated,
		Hosts:          rows,
	}
	summary.Digest = computeRulesStatusDigest(summary)
	return summary
}

func computeRulesStatusDigest(s *rulesStatusSummary) string {
	type hostDigest struct {
		ClientID          string              `json:"client_id"`
		Name              string              `json:"name"`
		KanderVersion     string              `json:"kander_version"`
		Kind              rulesStatusHostKind `json:"kind"`
		Code              string              `json:"code"`
		Message           string              `json:"message"`
		ReportPackage     string              `json:"report_package"`
		InstalledVersion  string              `json:"installed_version"`
		InstalledRevision int                 `json:"installed_revision"`
	}
	type payload struct {
		PackageName      string       `json:"package_name"`
		RulesVersion     string       `json:"rules_version"`
		Revision         int          `json:"revision"`
		MinKanderVersion string       `json:"min_kander_version"`
		SHA256           string       `json:"sha256"`
		Hosts            []hostDigest `json:"hosts"`
	}
	p := payload{
		PackageName:      s.Package.Name,
		RulesVersion:     s.Package.RulesVersion,
		Revision:         s.Package.Revision,
		MinKanderVersion: s.Package.MinKanderVersion,
		SHA256:           s.Package.SHA256,
		Hosts:            make([]hostDigest, 0, len(s.Hosts)),
	}
	for _, h := range s.Hosts {
		p.Hosts = append(p.Hosts, hostDigest{
			ClientID:          h.ClientID,
			Name:              h.Name,
			KanderVersion:     h.KanderVersion,
			Kind:              h.Kind,
			Code:              h.Code,
			Message:           h.Message,
			ReportPackage:     h.ReportPackage,
			InstalledVersion:  h.InstalledVersion,
			InstalledRevision: h.InstalledRevision,
		})
	}
	raw, _ := json.Marshal(p)
	return rulespack.SHA256Hex(raw)
}

func formatDisplayKanderVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "?"
	}
	if strings.HasPrefix(v, "v") {
		return v
	}
	return "v" + v
}

func (a *App) formatRulesHostResult(row rulesStatusHostRow, minKanderVersion string) (string, string) {
	switch row.Kind {
	case rulesHostInstalled:
		if row.ChangedFiles > 0 {
			return t("rules_status.result_installed_files", row.ChangedFiles), "popup-ok"
		}
		return t("rules_status.result_installed"), "popup-ok"
	case rulesHostCurrent:
		return t("rules_status.result_current"), "popup-ok"
	case rulesHostKanderTooOld:
		return t("rules_status.result_kander_too_old", formatDisplayKanderVersion(row.KanderVersion), formatDisplayKanderVersion(minKanderVersion)), "popup-warn"
	case rulesHostFailed:
		if row.Code != "" && row.Message != "" {
			return t("rules_status.result_failed_detail", row.Code, row.Message), "popup-warn"
		}
		if detail := cmp.Or(row.Message, row.Code); detail != "" {
			return t("rules_status.result_failed_msg", detail), "popup-warn"
		}
		return t("rules_status.result_failed"), "popup-warn"
	case rulesHostUnsupportedInstall:
		if row.Message != "" {
			return t("rules_status.result_unsupported_msg", row.Message), "popup-warn"
		}
		return t("rules_status.result_unsupported"), "popup-warn"
	case rulesHostDev:
		return t("rules_status.result_dev"), "popup-dim"
	default:
		return t("rules_status.result_unreported"), "popup-dim"
	}
}

func (a *App) renderRulesStatusDialog() (popupBox, string) {
	d := a.RulesStatusDialog
	h, w := a.size()
	p := themePalette(a.themeName())
	clean := func(s string) string { return sanitizeSingleLine(s) }

	maxWidth := min(max(popupMinWidth, w-4), 88)
	frame := popup{
		Title:    clean(t("rules_status.title", d.summary.DisplayVersion)),
		Hint:     clean(t("rules_status.keys_hint")),
		MaxWidth: maxWidth,
		TightFit: true,
	}

	hostsTitle := clean(t("rules_status.section_hosts"))
	changelogTitle := clean(t("rules_status.section_changelog"))
	changelogText := strings.TrimSpace(sanitizeMultiline(d.summary.Package.Changelog))
	if changelogText == "" {
		changelogText = clean(t("rules_status.no_changelog"))
	}

	type renderedHost struct {
		name      string
		detail    string
		styleName string
	}
	renderedHosts := make([]renderedHost, 0, len(d.summary.Hosts))
	nameWidth := 0
	for _, row := range d.summary.Hosts {
		detail, styleName := a.formatRulesHostResult(row, d.summary.Package.MinKanderVersion)
		name := clean(row.Name)
		detail = clean(detail)
		nameWidth = max(nameWidth, displayWidth(name))
		renderedHosts = append(renderedHosts, renderedHost{name: name, detail: detail, styleName: styleName})
	}

	wantInner := max(displayWidth(frame.Title), displayWidth(frame.Hint), displayWidth(hostsTitle), displayWidth(changelogTitle))
	for _, rh := range renderedHosts {
		wantInner = max(wantInner, nameWidth+3+displayWidth(rh.detail))
	}
	for line := range strings.SplitSeq(changelogText, "\n") {
		wantInner = max(wantInner, displayWidth(line))
	}

	inner := frame.inner(w, h, max(44, wantInner))
	frame.Title = ansi.Wrap(frame.Title, inner, "")
	frame.Hint = ansi.Wrap(frame.Hint, inner, "")

	groupStyle := styleFor("popup-group", p)
	boldStyle := styleFor("bold", p)
	bodyStyle := styleFor("popup", p)

	var lines []string
	for wrapped := range strings.SplitSeq(ansi.Wrap(hostsTitle, inner, ""), "\n") {
		lines = append(lines, groupStyle.Render(wrapped))
	}
	for _, rh := range renderedHosts {
		detailStyle := styleFor(rh.styleName, p)
		prefix := rh.name + ":"
		if inner >= nameWidth+3+16 {
			pad := strings.Repeat(" ", nameWidth-displayWidth(rh.name)+2)
			indent := strings.Repeat(" ", nameWidth+3)
			descWidth := inner - nameWidth - 3
			first := true
			for wrapped := range strings.SplitSeq(ansi.Wrap(rh.detail, descWidth, ""), "\n") {
				if first {
					lines = append(lines, boldStyle.Render(prefix)+bodyStyle.Render(pad)+detailStyle.Render(wrapped))
					first = false
				} else {
					lines = append(lines, bodyStyle.Render(indent)+detailStyle.Render(wrapped))
				}
			}
		} else {
			for wrapped := range strings.SplitSeq(ansi.Wrap(prefix, inner, ""), "\n") {
				lines = append(lines, boldStyle.Render(wrapped))
			}
			descWidth := max(1, inner-2)
			for wrapped := range strings.SplitSeq(ansi.Wrap(rh.detail, descWidth, ""), "\n") {
				lines = append(lines, bodyStyle.Render("  ")+detailStyle.Render(wrapped))
			}
		}
	}

	lines = append(lines, "")
	for wrapped := range strings.SplitSeq(ansi.Wrap(changelogTitle, inner, ""), "\n") {
		lines = append(lines, groupStyle.Render(wrapped))
	}
	for raw := range strings.SplitSeq(changelogText, "\n") {
		if strings.TrimSpace(raw) == "" {
			lines = append(lines, "")
			continue
		}
		for wrapped := range strings.SplitSeq(ansi.Wrap(raw, inner, ""), "\n") {
			lines = append(lines, bodyStyle.Render(wrapped))
		}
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
