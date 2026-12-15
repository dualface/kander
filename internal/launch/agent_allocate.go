package launch

import (
	"context"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal/direct"
)

const allocateOutputLimit = 1 << 20

func resolveHelperProgram(l sessionLaunch, rawCmd0 string) (*process.AgentProgram, error) {
	if rawCmd0 == "{path}" {
		if l.Program != nil {
			return l.Program, nil
		}
		def := l.agentDef()
		if def.Path == "" {
			return nil, nil
		}
		if strings.Contains(def.Path, "{def_dir}") {
			return config.ResolveAgentProgram(def)
		}
		return resolveAgent(def.Path), nil
	}
	if strings.Contains(rawCmd0, "{def_dir}") {
		return config.ResolveHelperProgram(l.agentDef(), rawCmd0, l.Program)
	}
	return resolveAgent(rawCmd0), nil
}

func invokeHelperCommand(ctx context.Context, l sessionLaunch, execProgram *process.AgentProgram, rawArgs []string, values, extraEnv map[string]string, outputLimit int64) (probe.Result, error) {
	expandedArgs := config.ExpandHelperArgs(rawArgs, values)
	inv, err := launchInvocation(LaunchPlan{Launcher: direct.Foreground}, *execProgram, expandedArgs)
	if err != nil {
		return probe.Result{}, err
	}
	agentBin := execProgram.Path
	if l.Program != nil && l.Program.Path != "" {
		agentBin = l.Program.Path
	}
	inv.Env = mergeEnvLayer(inv.Env, helperContextEnv(l.agentName(), agentBin, l.CWD, l.TaskID, l.kindValue()))
	if len(extraEnv) > 0 {
		inv.Env = mergeEnvLayer(inv.Env, extraEnv)
	}
	return probe.CaptureWithEnvDirLimit(ctx, inv.Argv[0], inv.Argv[1:], envSlice(inv.Env), l.CWD, outputLimit)
}

func allocateAgentSession(l sessionLaunch) (string, error) {
	alloc := l.Definition.Allocate
	program, err := resolveHelperProgram(l, alloc.Command[0])
	if err != nil {
		return "", err
	}
	if program == nil {
		return "", agentNotInPathError(alloc.Command[0])
	}
	def := l.agentDef()
	ctx, cancel := context.WithTimeout(context.Background(), l.budget(alloc.Timeout()))
	defer cancel()
	result, err := invokeHelperCommand(ctx, l, program, alloc.Command[1:], map[string]string{
		"cwd":     l.CWD,
		"task_id": l.TaskID,
		"model":   l.Model,
		"effort":  l.Effort,
		"agent":   l.agentName(),
		"def_dir": def.DefinitionDir,
	}, nil, allocateOutputLimit)
	if err != nil {
		return "", err
	}
	if result.Code != 0 {
		return "", launchError("launch.agent_allocate_failed", result.Code)
	}
	var id string
	if alloc.Output != nil {
		parsed, err := process.ParseAllocateOutput(*alloc.Output, result.Stdout)
		if err != nil {
			return "", launchError("launch.agent_allocate_invalid")
		}
		id = strings.TrimSpace(parsed)
	} else {
		id = strings.TrimSpace(result.Stdout)
	}
	if !config.ValidSessionReference(id) {
		return "", launchError("launch.agent_allocate_invalid")
	}
	return id, nil
}
