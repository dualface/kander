package install

import (
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
)

// Every continuation line of the confirmation summary starts at the value column of the line it
// continues, in every interface language, and the every-interface warning shows only for a
// listen address that other hosts can reach.
func TestConfirmSummaryAlignsContinuationLines(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument(nil)
	in := WizardInput{Manager: "systemd", Upgrades: []ProcessUpgrade{
		{Name: "server", Version: "2.0.0-beta.4", PID: 400923},
		{Name: "worker", Version: "2.0.0-beta.4", PID: 398255},
	}}
	for _, lang := range []string{"en", "zh-CN", "ja"} {
		config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
		for _, listen := range []string{"127.0.0.1:7878", "[::]:7878"} {
			summary := confirmSummary(in, WizardChoice{Language: lang, Local: true, Listen: listen})
			valueColumn := -1
			continued := 0
			for _, line := range strings.Split(summary, "\n") {
				trimmed := strings.TrimLeft(line, " ")
				indent := len(line) - len(trimmed)
				if indent == 0 {
					label := strings.SplitN(line, "  ", 2)[0]
					valueColumn = runewidth.StringWidth(PadLabel(label, summaryLabelWidth))
					continue
				}
				continued++
				if indent != valueColumn {
					t.Fatalf("%s %s: continuation at column %d, value column %d:\n%s", lang, listen, indent, valueColumn, summary)
				}
			}
			if continued == 0 {
				t.Fatalf("%s: no continuation line:\n%s", lang, summary)
			}
			warned := strings.Contains(summary, config.Text("setup.wizard_listen_lan_warning"))
			if warned != ListensOnEveryInterface(listen) {
				t.Fatalf("%s %s: warning shown=%v:\n%s", lang, listen, warned, summary)
			}
		}
	}
}
