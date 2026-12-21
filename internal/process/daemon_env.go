package process

import (
	"os"
	"runtime"
	"strings"
)

const (
	EnvExecutionID            = "KANDER_EXECUTION_ID"
	EnvCoordinatorExecutionID = "KANDER_COORDINATOR_EXECUTION_ID"
)

const EnvStartOrder = "KANDER_START_ORDER"

const EnvStartAuth = "KANDER_START_AUTH"

const EnvManaged = "KANDER_MANAGED"

func Managed() bool { return os.Getenv(EnvManaged) == "1" }

func DaemonEnvironment(extra ...string) []string {
	return daemonEnvironment(os.Environ(), runtime.GOOS == "windows", extra)
}

func DaemonEnvironmentOf(env []string, extra ...string) []string {
	return daemonEnvironment(env, runtime.GOOS == "windows", extra)
}

func daemonEnvironment(env []string, foldCase bool, extra []string) []string {
	out := make([]string, 0, len(env)+len(extra))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if sameEnvName(name, EnvExecutionID, foldCase) || sameEnvName(name, EnvCoordinatorExecutionID, foldCase) || sameEnvName(name, EnvStartOrder, foldCase) || sameEnvName(name, EnvStartAuth, foldCase) || sameEnvName(name, EnvManaged, foldCase) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, extra...)
}

func sameEnvName(name, want string, foldCase bool) bool {
	if foldCase {
		return strings.EqualFold(name, want)
	}
	return name == want
}
