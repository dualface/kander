package tui

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
)

// The Global tab shows the Code Mode switch below the launch switches and saves
// it to the scope config file; the Project tab does not show it.
func TestCodeModeSwitchOnTheGlobalTabOnly(t *testing.T) {
	app, panel := openPanel(t)
	app.Height = 80
	attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.openSection(sectionExecution))
	_, view := panel.view()
	plain := ansi.Strip(view)
	timeouts := strings.Index(plain, optionTitle(uiText("tui.extended_launch_timeouts")))
	codeMode := strings.Index(plain, optionTitle(uiText("tui.executor_code_mode")))
	if timeouts < 0 || codeMode < timeouts {
		t.Fatalf("timeouts=%d code mode=%d\n%s", timeouts, codeMode, plain)
	}
	panel.bind.codeMode = true
	panel.bind.apply(panel)
	if !config.ExecutorCodeMode(panel.session.Config) {
		t.Fatal("switch edit did not reach the session")
	}
	if _, err := panel.session.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(os.Getenv(config.EnvConfig))
	if err != nil {
		t.Fatal(err)
	}
	saved, err := config.ValidateJSON(data)
	if err != nil || !config.ExecutorCodeMode(saved) {
		t.Fatalf("saved code mode=%v err=%v", saved != nil && config.ExecutorCodeMode(saved), err)
	}

	pumpPanel(panel, panel.switchTab(config.TargetOverlay))
	pumpPanel(panel, panel.openSection(sectionExecution))
	_, view = panel.view()
	if plain := ansi.Strip(view); strings.Contains(plain, optionTitle(uiText("tui.executor_code_mode"))) {
		t.Fatalf("the Project tab shows the host switch:\n%s", plain)
	}
}

func TestCodeModeSwitchTitles(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	for lang, want := range map[string]string{"en": "Claude executor Code Mode", "cn": "Claude 执行 Agent 的 Code Mode", "ja": "Claude 実行 Agent の Code Mode"} {
		config.ApplyLanguageArgument([]string{"--lang", lang})
		if got := uiText("tui.executor_code_mode"); got != want {
			t.Errorf("%s title=%q", lang, got)
		}
	}
}
