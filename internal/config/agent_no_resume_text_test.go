package config

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/i18n"
)

// The text for an agent without a restorable session points at kander resume and
// no longer promises that notify starts a process through a recovery channel.
func TestAgentNoResumeTextPointsAtResumeAndNoRecoveryChannel(t *testing.T) {
	for _, tc := range []struct {
		lang, absent string
	}{
		{"en", "recovery"},
		{"cn", "恢复通道"},
		{"ja", "復旧"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			text := i18n.Text(tc.lang, "config.agent_no_resume", "opencode")
			for _, want := range []string{"opencode", "kander resume", "kander resume --agent"} {
				if !strings.Contains(text, want) {
					t.Errorf("the text lacks %q: %s", want, text)
				}
			}
			if strings.Contains(text, tc.absent) {
				t.Errorf("the text must not contain %q: %s", tc.absent, text)
			}
		})
	}
}
