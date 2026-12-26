package i18n

import (
	"strings"
	"testing"
)

func TestPendingTransactionTextPointsToServerRecovery(t *testing.T) {
	for _, language := range []string{"en", "cn", "tw", "ja", "ko"} {
		t.Run(language, func(t *testing.T) {
			msg := Text(language, "board.transaction_pending", "op-x")
			if !strings.Contains(msg, "op-x") || !strings.Contains(msg, "server.log") ||
				strings.Contains(msg, "kander server maintain") {
				t.Errorf("unexpected pending transaction text: %q", msg)
			}
		})
	}
}
