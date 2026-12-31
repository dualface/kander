package menu

import (
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestSessionSavePreservesRulesAutoUpdate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv(config.EnvConfig, "")

	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.RulesAutoUpdate = false
	_, err := config.Save(cfg)
	testassert.NoErr(t, err)

	loaded, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	session, err := NewSession(loaded, true)
	testassert.NoErr(t, err)
	testassert.False(t, session.Config.RulesAutoUpdate, "session must load rules_auto_update=false")

	_, err = session.Save()
	testassert.NoErr(t, err)

	reloaded, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	testassert.False(t, reloaded.RulesAutoUpdate, "session.Save must preserve rules_auto_update=false")
}
