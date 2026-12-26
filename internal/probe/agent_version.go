package probe

import (
	"context"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/internal/process"
)

// AgentVersion runs `<program> --version` within ctx and returns the first line
// of its output (stdout, then stderr). A start failure, a nonzero exit, and
// empty output are errors that name the program.
func AgentVersion(ctx context.Context, program process.AgentProgram) (string, error) {
	inv, err := process.NewProcessInvocation(program, []string{"--version"}, nil)
	if err != nil {
		return "", err
	}
	var env []string
	for k, v := range inv.Env {
		env = append(env, k+"="+v)
	}
	result, err := CaptureWithEnv(ctx, inv.Argv[0], inv.Argv[1:], env)
	if err != nil {
		return "", probeError("probe.agent_version_failed", program.Path, FailureDetail(err))
	}
	if result.Code != 0 {
		return "", probeError("probe.agent_version_failed", program.Path, "exit status "+strconv.Itoa(result.Code))
	}
	first, _, _ := strings.Cut(strings.TrimSpace(result.Stdout+result.Stderr), "\n")
	if first == "" {
		return "", probeError("probe.agent_version_empty", program.Path)
	}
	return first, nil
}
