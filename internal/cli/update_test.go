package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
)

func TestUpdateDispatch(t *testing.T) {
	resetLang(t)
	t.Chdir(t.TempDir())
	if _, err := config.Save(config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	install.RestoreHostInstallPolicyForTest(t)
	install.SetHostInstallPolicy(install.HostInstallPolicy{NoServer: true})
	calls := stubRefresh(t, menu.VersionRefresh{Status: menu.VersionRefreshCurrent})
	for _, tc := range []struct {
		args []string
		exit int
		code string
	}{
		{nil, 1, "update_failed"},
		{[]string{"--document", "spec.md"}, 2, "usage"},
		{[]string{"--file", "-"}, 2, "usage"},
		{[]string{"--expect-revision", "0"}, 2, "usage"},
		{[]string{"--contract-decision-file", "-"}, 2, "usage"},
		{[]string{"--document", "spec.md", "--file", "-", "--expect-revision", "1"}, 2, "usage"},
		{[]string{"test-task"}, 2, "usage"},
		{[]string{"test-task", "--document", "spec.md", "--file", "-", "--expect-revision", "1"}, 1, "not_configured"},
	} {
		args := append([]string{"kander", "--json", "update"}, tc.args...)
		code, out, diag := captureRun(t, args)
		var result struct{ Error struct{ Code string } }
		if code != tc.exit || out != "" || json.Unmarshal([]byte(diag), &result) != nil || result.Error.Code != tc.code {
			t.Fatalf("%v: %d %q %q", args, code, out, diag)
		}
	}
	if *calls != 1 {
		t.Fatalf("expected only document update to run maintenance, got %d calls", *calls)
	}
	code, out, _ := captureRun(t, []string{"kander", "update", "--help"})
	if code != 0 || !strings.Contains(out, "kander update\n") || !strings.Contains(out, "kander update <task-id>") {
		t.Fatalf("help: %d %s", code, out)
	}
}
