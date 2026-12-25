package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/internal/config"
	"github.com/dualface/kander/internal/install"
)

func setTestLang(t *testing.T, lang string) {
	t.Helper()
	config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
	t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
}

func updateTestApp() *App {
	app := newApp(true, 30, tuiPageContext(), func() (BoardPayload, error) {
		return BoardPayload{}, nil
	}, func(string) (Task, error) {
		return Task{}, nil
	}, "auto", 5, nil, nil)
	app.welcomeDismissed = true
	return app
}

func sampleDirectUpdateInfo(t *testing.T, execPath string) install.UpdateInfo {
	t.Helper()
	cmd, notes, ok := install.UpgradeInstructions("darwin", "amd64", install.InstallMethodDirect, execPath, "2.0.0")
	if !ok {
		t.Fatal("UpgradeInstructions failed")
	}
	return install.UpdateInfo{
		Current:       "1.6.7",
		Version:       "2.0.0",
		InstallMethod: install.InstallMethodDirect,
		ExecPath:      execPath,
		Command:       cmd,
		NoteKeys:      notes,
	}
}

func TestUpdateCheckSetsReminderWithoutPopupAndSilencesErrors(t *testing.T) {
	setTestLang(t, "en")
	app := updateTestApp()
	called := false
	info := sampleDirectUpdateInfo(t, "/Users/alice/.local/bin/kander")
	app.updateCheck = func(ctx context.Context) (*install.UpdateInfo, error) {
		called = true
		return &info, nil
	}
	cmd := app.startUpdateCheck()
	if cmd == nil {
		t.Fatal("missing update check command")
	}
	msg := cmd().(updateCheckMsg)
	if !called || msg.err != nil || msg.info == nil {
		t.Fatalf("called=%v msg=%+v", called, msg)
	}
	app.receiveUpdateCheck(msg.info, nil)
	if app.UpdateOverlay != nil {
		t.Fatal("update check must not auto-open overlay")
	}
	if app.AvailableUpdate == nil || app.AvailableUpdate.Version != "2.0.0" {
		t.Fatalf("AvailableUpdate=%+v", app.AvailableUpdate)
	}

	errApp := updateTestApp()
	errApp.receiveUpdateCheck(nil, errors.New("offline"))
	if errApp.UpdateOverlay != nil || errApp.AvailableUpdate != nil || errApp.CopyNotice != "" {
		t.Fatalf("error check leaked state: overlay=%v avail=%v notice=%q", errApp.UpdateOverlay, errApp.AvailableUpdate, errApp.CopyNotice)
	}
}

func TestUpdateKeyNoopWithoutTargetAndOpensWithTarget(t *testing.T) {
	setTestLang(t, "en")
	app := updateTestApp()
	app.HandleKey("u")
	if app.UpdateOverlay != nil {
		t.Fatal("u opened overlay without available update")
	}

	info := sampleDirectUpdateInfo(t, "/Users/alice/.local/bin/kander")
	app.receiveUpdateCheck(&info, nil)
	app.HandleKey("u")
	if app.UpdateOverlay == nil {
		t.Fatal("u did not open update overlay")
	}

	app.Width, app.Height = 100, 32
	view := ansi.Strip(app.View())
	flat := strings.Join(strings.Fields(strings.ReplaceAll(view, "│", " ")), " ")
	for _, want := range []string{
		"1.6.7",
		"2.0.0",
		"Direct download",
		"brew update && brew trust dualface/tap",
		"kander uninstall --yes",
		"brew install dualface/tap/kander",
		"https://brew.sh",
		"https://github.com/dualface/kander/blob/v2/docs/upgrade-v1-to-v2.md",
	} {
		if !strings.Contains(flat, want) {
			t.Fatalf("overlay missing %q:\n%s", want, view)
		}
	}

	app.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if app.UpdateOverlay != nil {
		t.Fatal("Esc did not close update overlay")
	}
}

func TestUpdateOverlayCopySuccessFailureAndLongLinePreservation(t *testing.T) {
	setTestLang(t, "en")
	app := updateTestApp()
	longPath := "/Users/alice/very/deep/directory/with spaces and 'quotes'/subfolder/another-segment/kander"
	info := sampleDirectUpdateInfo(t, longPath)
	app.receiveUpdateCheck(&info, nil)
	app.Width, app.Height = 52, 24

	var copied string
	copyOK := true
	copyErr := ""
	app.CopyFn = func(text string) (bool, string) {
		copied = text
		return copyOK, copyErr
	}

	app.HandleKey("u")
	_ = app.View()
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if copied != info.Command {
		t.Fatalf("copied=%q want exact %q", copied, info.Command)
	}
	if strings.Contains(copied, "brew.sh") || strings.Contains(copied, "existing boards") {
		t.Fatalf("copied command must not include notes: %q", copied)
	}
	view := ansi.Strip(app.View())
	if !strings.Contains(view, config.Text("update.copied")) {
		t.Fatalf("missing copy success notice in overlay:\n%s", view)
	}

	copyOK = false
	copyErr = "clipboard unavailable"
	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	view = ansi.Strip(app.View())
	if !strings.Contains(view, "clipboard unavailable") {
		t.Fatalf("missing copy failure notice in overlay:\n%s", view)
	}
}

func TestUpdateOverlayScrollsWhenOverflowing(t *testing.T) {
	setTestLang(t, "en")
	app := updateTestApp()
	cmd, notes, ok := install.UpgradeInstructions("windows", "amd64", install.InstallMethodDirect, `C:\kander.exe`, "2.0.0")
	if !ok {
		t.Fatal("windows instructions failed")
	}
	info := install.UpdateInfo{
		Current:       "1.6.7",
		Version:       "2.0.0",
		InstallMethod: install.InstallMethodDirect,
		Command:       cmd,
		NoteKeys:      notes,
	}
	app.receiveUpdateCheck(&info, nil)
	app.Width, app.Height = 64, 12
	app.HandleKey("u")
	_ = app.View()
	if app.UpdateOverlay.bodyView.YOffset != 0 {
		t.Fatalf("initial YOffset=%d", app.UpdateOverlay.bodyView.YOffset)
	}
	app.Update(tea.KeyMsg{Type: tea.KeyDown})
	if app.UpdateOverlay.bodyView.YOffset <= 0 {
		t.Fatal("down key did not scroll overflowing overlay")
	}
	app.Update(tea.KeyMsg{Type: tea.KeyHome})
	if app.UpdateOverlay.bodyView.YOffset != 0 {
		t.Fatalf("home did not scroll to top: %d", app.UpdateOverlay.bodyView.YOffset)
	}
}

func TestStatusBarShowsReminderAndKeepsExistingActionsClickable(t *testing.T) {
	for _, tc := range []struct {
		lang  string
		width int
		wantU bool
	}{
		{"en", 100, true},
		{"en", 45, true},
		{"cn", 100, true},
		{"cn", 45, true},
		{"ja", 100, true},
		{"ja", 52, true},
		{"ja", 42, false},
	} {
		setTestLang(t, tc.lang)
		app := updateTestApp()
		app.Width, app.Height = tc.width, 24
		info := sampleDirectUpdateInfo(t, "/usr/local/bin/kander")
		app.receiveUpdateCheck(&info, nil)
		view := ansi.Strip(app.View())
		lines := strings.Split(view, "\n")
		statusLine := lines[len(lines)-1]

		for _, action := range []statusAction{statusActionChat, statusActionOptions, statusActionHelp} {
			if !slices.ContainsFunc(app.statusHits, func(hit statusActionHit) bool { return hit.action == action }) {
				t.Fatalf("lang=%s width=%d missing base status action %d in %q", tc.lang, tc.width, action, statusLine)
			}
		}
		updateIdx := slices.IndexFunc(app.statusHits, func(hit statusActionHit) bool { return hit.action == statusActionUpdate })
		if tc.wantU {
			if updateIdx < 0 {
				t.Fatalf("lang=%s width=%d missing update status hit in %q", tc.lang, tc.width, statusLine)
			}
			if !strings.Contains(statusLine, "2.0.0") || !strings.Contains(statusLine, "u ") {
				t.Fatalf("lang=%s width=%d status missing version/key: %q", tc.lang, tc.width, statusLine)
			}
			hit := app.statusHits[updateIdx]
			y := app.Height - 1
			app.Update(tea.MouseMsg{X: hit.x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
			app.Update(tea.MouseMsg{X: hit.x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
			if app.UpdateOverlay == nil {
				t.Fatalf("lang=%s width=%d clicking status reminder did not open overlay", tc.lang, tc.width)
			}
		} else if updateIdx >= 0 {
			t.Fatalf("lang=%s width=%d unexpectedly rendered update hit when too narrow: %q", tc.lang, tc.width, statusLine)
		}
	}
}

func TestHelpListsUpgradeKeyAndLocalesStayClean(t *testing.T) {
	docSuffixes := map[string]string{
		"en": "docs/upgrade-v1-to-v2.md",
		"cn": "docs/upgrade-v1-to-v2-cn.md",
		"ja": "docs/upgrade-v1-to-v2-ja.md",
	}
	for lang, suffix := range docSuffixes {
		setTestLang(t, lang)
		app := updateTestApp()
		entries := app.boardHelpGroups()[0].Entries
		if !slices.ContainsFunc(entries, func(e helpEntry) bool { return e.Keys == "u" && e.Desc != "" }) {
			t.Fatalf("lang=%s help missing u entry", lang)
		}
		if got := updateNoteText(install.UpdateNoteManualDoc); !strings.Contains(got, suffix) {
			t.Fatalf("lang=%s manual doc note=%q missing %q", lang, got, suffix)
		}
		info := sampleDirectUpdateInfo(t, "/usr/local/bin/kander")
		app.receiveUpdateCheck(&info, nil)
		app.HandleKey("u")
		app.Width, app.Height = 120, 32
		view := ansi.Strip(app.View())
		compact := strings.ReplaceAll(strings.ReplaceAll(view, "│", ""), "\n", "")
		compact = strings.ReplaceAll(compact, " ", "")
		if !strings.Contains(compact, suffix) {
			t.Fatalf("lang=%s overlay missing localized doc URL %q:\n%s", lang, suffix, view)
		}
		lower := strings.ToLower(view)
		for _, forbidden := range []string{"winget", "microsoft store", "msstore"} {
			if strings.Contains(lower, forbidden) {
				t.Fatalf("lang=%s overlay mentions forbidden %q:\n%s", lang, forbidden, view)
			}
		}
	}
}
