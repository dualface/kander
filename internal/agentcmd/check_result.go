package agentcmd

import (
	"os"

	"github.com/dualface/kander/v2/internal/config"
)

type CheckResult = checkResult

type CheckStep = checkStep

type CheckPreview = checkPreview

const (
	CheckRefusalOverrideInvalid = "override_invalid"
	CheckRefusalUnknownAgent    = "unknown_agent"
)

type CheckRefusal struct {
	Code      string
	Path      string
	messageID string
	args      []any
}

func (r *CheckRefusal) Error() string { return config.Text(r.messageID, r.args...) }

func Check(name string, probeDiscovery bool) (CheckResult, error) {
	result, refusal := evaluateCheck(name, probeDiscovery)
	if refusal != nil {
		return CheckResult{}, refusal
	}
	return result, nil
}

func evaluateCheck(name string, probeDiscovery bool) (checkResult, *CheckRefusal) {
	if bad, found := invalidGlobalForName(name); found {
		return checkResult{}, &CheckRefusal{Code: CheckRefusalOverrideInvalid, Path: bad.Path, messageID: "agent.override_invalid", args: []any{name, bad.Path, bad.Err.Error()}}
	}
	def, source, defPath, ok := config.LookupAgentEntry(name)
	if !ok {
		return checkResult{}, &CheckRefusal{Code: CheckRefusalUnknownAgent, messageID: "agent.unknown", args: []any{name}}
	}
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	steps := make([]checkStep, 0, 4)
	var firstErr string
	record := func(step checkStep) {
		steps = append(steps, step)
		if step.Status == "fail" && firstErr == "" {
			firstErr = step.Detail
		}
	}
	record(checkDefinitionStep(def, source, defPath))
	execStep, agentProg := checkExecutablesStep(def)
	record(execStep)
	tmplStep, preview := checkTemplatesStep(def, cwd, agentProg)
	record(tmplStep)
	if probeDiscovery {
		record(checkDiscoveryProbeStep(def, cwd, agentProg))
	}
	return checkResult{Agent: name, Passed: firstErr == "", Error: firstErr, Steps: steps, Preview: preview}, nil
}
