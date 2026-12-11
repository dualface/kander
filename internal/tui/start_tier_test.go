package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/launch"
)

func TestStartConfirmationShowsTierSeparately(test *testing.T) {
	useInterfaceLanguage(test, "en")
	app := newPanelApp(test)
	app.StartConfirmation = &startDialog{
		confirmDialog: confirmDialog{phase: confirmReady},
		startRequest: startRequest{
			StartPreview: launch.StartPreview{
				TaskID:   "20261208-example-task",
				State:    "todo",
				Size:     "large",
				Tier:     "frontier",
				Agent:    "agy",
				Launcher: "herdr-core",
			},
		},
	}
	_, rendered := app.renderStartConfirmation()
	plain := ansi.Strip(rendered)
	settings := confirmSettings("agy", "herdr-core")
	tierLine := t("tiers.tui_start_tier", "frontier")
	si := strings.Index(plain, "agy")
	li := strings.Index(plain, "herdr-core")
	ti := strings.Index(plain, tierLine)
	if si < 0 || li < 0 || ti < 0 || !(si < ti && li < ti) {
		test.Fatalf("start dialog did not show tier after agent/launcher:\n%s", plain)
	}
	if strings.Contains(settings, tierLine) {
		test.Fatalf("confirmSettings must not include tier so issue takeover dialog stays unchanged: %q", settings)
	}
}
