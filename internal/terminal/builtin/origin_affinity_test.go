package builtin

import (
	"errors"
	"testing"

	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestBuiltinOriginEnvKeysAndSameFamilyFallback(t *testing.T) {
	testassert.DeepEq(t, terminal.OriginEnvKeys(HerdrCore), []string{"HC_SESSION", "HC_SOCKET", "HC_TERMINAL_ID"})
	testassert.DeepEq(t, terminal.OriginEnvKeys(Herdr), []string{"HERDR_ENV", "HERDR_SOCKET_PATH", "HERDR_WORKSPACE_ID"})
	testassert.DeepEq(t, terminal.OriginEnvKeys(Luvus), []string{"LUVUS_ENV", "LUVUS_PANE_ID"})
	testassert.DeepEq(t, terminal.OriginEnvKeys(Tmux), []string{"TMUX", "TMUX_PANE"})

	getenv := func(string) string { return "" }
	lookAll := func(name string) (string, error) { return "/usr/bin/" + name, nil }
	lookNone := func(string) (string, error) { return "", errors.New("not found") }

	got, ok := terminal.ResolveSameFamilyBackground(Tmux, false, getenv, lookAll)
	testassert.True(t, ok)
	testassert.Eq(t, got.Name(), TmuxSession)

	_, ok = terminal.ResolveSameFamilyBackground(Tmux, true, getenv, lookAll)
	testassert.False(t, ok)

	_, ok = terminal.ResolveSameFamilyBackground(Tmux, false, getenv, lookNone)
	testassert.False(t, ok)

	for _, name := range []string{HerdrCore, Herdr, Luvus} {
		_, ok = terminal.ResolveSameFamilyBackground(name, false, getenv, lookAll)
		testassert.False(t, ok, "expected no separate same-family background launcher for %s", name)
	}
}
