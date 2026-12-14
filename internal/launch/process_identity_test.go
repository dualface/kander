package launch

import (
	"os"
	"path/filepath"
	"testing"
)

// foregroundClaude installs a fake claude: it needs no session discovery.
func foregroundClaude(t *testing.T, bin, script string) {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	foregroundAgent(t, bin)
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestRefuseNativeResume(t *testing.T) {
	pane, direct := LaunchPlan{Launcher: "tmux-session"}, LaunchPlan{Launcher: "foreground"}
	for _, c := range []struct {
		name    string
		window  string
		plan    LaunchPlan
		refused bool
	}{
		{"foreground card, pane relaunch", "foreground", pane, true},
		{"console card, relaunch without a pane", "console", direct, true},
		{"pane card, relaunch without a pane", "tmux-session:$1:@1:%1", direct, true},
		{"pane card, pane relaunch", "tmux-session:$1:@1:%1", pane, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := refuseNativeResume("task", "- WINDOW: "+c.window+"\n", c.plan)
			if c.refused != (err != nil) {
				t.Fatalf("err=%v", err)
			}
		})
	}
}
