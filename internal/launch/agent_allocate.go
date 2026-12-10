package launch

import (
	"context"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal/direct"
)

func allocateAgentSession(l sessionLaunch) (string, error) {
	alloc := l.Definition.Allocate
	var program *process.AgentProgram
	if alloc.Command[0] == "{path}" {
		program = l.Program
	} else {
		program = resolveAgent(alloc.Command[0])
	}
	if program == nil {
		return "", agentNotInPathError(alloc.Command[0])
	}
	inv, err := launchInvocation(LaunchPlan{Launcher: direct.Foreground}, *program, alloc.Command[1:])
	if err != nil {
		return "", err
	}
	timeout := 10 * time.Second
	if alloc.TimeoutMS > 0 {
		timeout = time.Duration(alloc.TimeoutMS) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	result, err := probe.CaptureWithEnv(ctx, inv.Argv[0], inv.Argv[1:], envSlice(inv.Env))
	if err != nil {
		return "", err
	}
	if result.Code != 0 {
		return "", launchError("launch.agent_allocate_failed", result.Code)
	}
	var id string
	if alloc.Output != nil {
		parsed, err := process.ParseOutput(*alloc.Output, result.Stdout)
		if err != nil {
			return "", launchError("launch.agent_allocate_invalid")
		}
		id = strings.TrimSpace(parsed)
	} else {
		id = strings.TrimSpace(result.Stdout)
	}
	if !sessionReferenceRe.MatchString(id) {
		return "", launchError("launch.agent_allocate_invalid")
	}
	return id, nil
}
