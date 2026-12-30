package remote

import (
	"os"
	"os/exec"
	"testing"

	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testtemp"
)

func TestMain(m *testing.M) {
	maybeRunGitEnvCapture()
	maybeRunSpyGit()
	clearExecutionEnv()
	langtest.Clear()
	install.HideBrewKanderForTests()
	install.HideWingetKanderForTests()
	os.Exit(testtemp.Run(m))
}

func clearExecutionEnv() {
	for _, name := range []string{process.EnvExecutionID, process.EnvCoordinatorExecutionID} {
		if err := os.Unsetenv(name); err != nil {
			panic(err)
		}
	}
}

func TestMainClearsInheritedExecutionEnv(t *testing.T) {
	const childMarker = "KANDER_REMOTE_TEST_EXECUTION_ENV_CHILD"
	names := []string{process.EnvExecutionID, process.EnvCoordinatorExecutionID}
	if os.Getenv(childMarker) == "1" {
		for _, name := range names {
			value, ok := os.LookupEnv(name)
			testassert.False(t, ok, "%s survived TestMain: %q", name, value)
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMainClearsInheritedExecutionEnv$", "-test.count=1")
	cmd.Env = append(os.Environ(), childMarker+"=1")
	for _, name := range names {
		cmd.Env = append(cmd.Env, name+"=inherited-"+name)
	}
	out, err := cmd.CombinedOutput()
	testassert.False(t, err != nil, "child test failed: %v\n%s", err, out)
}
