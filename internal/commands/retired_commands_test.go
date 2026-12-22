package commands

import (
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRetiredCommandsAndEffectiveConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	t.Setenv(config.EnvConfig, cfgPath)
	t.Chdir(dir)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	run := func(args ...string) (int, string, string) {
		t.Helper()
		return commandtest.Capture(func() int {
			return cli.Run(append([]string{"kander"}, args...))
		})
	}

	for _, name := range []string{"orchestrate", "coordinator", "dispatch"} {
		code, _, _ := run(name)
		testassert.Eq(t, code, 2)
	}
	for _, args := range [][]string{
		{"policy", "show"}, {"events", "list", "--all-projects"}, {"server", "projects"}, {"init", "--rebind"}, {"init", "--yes"},
	} {
		code, out, _ := run(args...)
		testassert.False(t, code != 2 || out != "", "%v: %d %s", args, code, out)
	}
	code, out, _ := run("config", "--json")
	testassert.Eq(t, code, 0)
	testassert.NotContains(t, out, "orchestrator")
	testassert.Contains(t, out, "chat_agent")
	code, out, _ = run("help", "--json")
	testassert.Eq(t, code, 0)
	for _, name := range []string{"orchestrate", "orchestrator", "coordinator", "dispatch"} {
		testassert.NotContains(t, out, `"`+name+`"`)
	}
}
