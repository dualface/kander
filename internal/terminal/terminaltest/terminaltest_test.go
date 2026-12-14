package terminaltest

import (
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestMain(m *testing.M) {
	Main()
	ClearEnv()
	os.Exit(m.Run())
}

func TestReplyEnvSetMatchesOnlyWhileVariableIsSet(t *testing.T) {
	fake := New(t,
		Reply{Args: []string{"send"}, EnvSet: "KANDER_FAKE_SENDER", Code: 7},
		Reply{Args: []string{"send"}},
	)
	for _, tc := range []struct {
		name string
		env  string
		want int
	}{
		{"variable set", "KANDER_FAKE_SENDER=t2b", 7},
		{"variable empty", "KANDER_FAKE_SENDER=", 0},
		{"variable unset", "KANDER_FAKE_OTHER=x", 0},
	} {
		cmd := exec.Command(fake.Program, "send")
		cmd.Env = append(os.Environ(), ActivationEnv+"="+fake.dir, tc.env)
		err := cmd.Run()
		got := 0
		if exit, ok := err.(*exec.ExitError); ok {
			got = exit.ExitCode()
		} else if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		testassert.Eq(t, got, tc.want, "%s: exit=%d want %d", tc.name, got, tc.want)
	}
}

// A fake started by a test still sees a terminal variable the test gave it.
func TestClearEnvKeepsExplicitValuesOfFakes(t *testing.T) {
	for _, name := range terminalEnv {
		if value, ok := os.LookupEnv(name); ok {
			t.Fatalf("%s=%q reached the tests", name, value)
		}
	}
	fake := New(t, Reply{Args: []string{"send"}, EnvSet: "HC_TERMINAL_ID", Code: 7})
	cmd := exec.Command(fake.Program, "send")
	cmd.Env = append(os.Environ(), "HC_TERMINAL_ID=t2b")
	var exit *exec.ExitError
	if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("the fake lost its variable: %v", err)
	}
}
