package launch

import (
	"context"
	"errors"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal/direct"
)

func attachPrompt(plan *LaunchPlan, args []string, prompt string) []string {
	return attachPromptWithTemplate(plan, nil, args, prompt)
}

func newAgentSession(agent string, program *process.AgentProgram, configs ...*config.Config) (AgentSession, error) {
	var cfg *config.Config
	if len(configs) > 0 {
		cfg = configs[0]
	}
	return newAgentSessionWithContext(sessionLaunch{AgentName: agent, Program: program}, cfg)
}

func agentArguments(agent string, model map[string]string, tier string, session AgentSession, resume bool, configs ...*config.Config) ([]string, error) {
	var cfg *config.Config
	if len(configs) > 0 {
		cfg = configs[0]
	}
	modelID := config.KanbanModelFor(model, tier)
	return expandAgentInvocation(agent, modelID, config.KanbanEffortFor(model, tier), session, resume, cfg)
}

func enumerateAgentSessions(ctx context.Context, disc *config.SessionDiscovery, program *process.AgentProgram, cwd, taskID string) ([]string, error) {
	return enumerateAgentSessionsWithLaunch(ctx, sessionLaunch{
		Program:    program,
		CWD:        cwd,
		TaskID:     taskID,
		Definition: &config.AgentSessionDefinition{Mode: "discovered", Discovery: disc},
	}, "snapshot", "", "")
}

func TestBindDirectProcessRecorderMarksObservedBeforeBootIDError(t *testing.T) {
	origObserve := observeStartedFn
	origBoot := bootIdentityFn
	t.Cleanup(func() {
		observeStartedFn = origObserve
		bootIdentityFn = origBoot
	})

	observeStartedFn = func(context.Context, int, func() bool) (process.ProcessFacts, error) {
		return process.ProcessFacts{PID: 4242, Start: "start-token"}, nil
	}
	bootIdentityFn = func() (string, error) {
		return "", errors.New("boot id unavailable")
	}

	plan := LaunchPlan{Launcher: direct.Foreground}
	observed := false
	recorded := false
	var observedFacts process.ProcessFacts
	var warnings []string

	bindDirectProcessRecorder(&plan, func(facts process.ProcessFacts) {
		observed = true
		observedFacts = facts
	}, func(process.ProcessFacts, string) error {
		recorded = true
		return nil
	}, func(msg string) {
		warnings = append(warnings, msg)
	})

	<-plan.processRecord(4242, func() bool { return true })
	if !observed {
		t.Fatal("expected onObserved to run when ObserveStarted succeeds despite BootIdentity failure")
	}
	if observedFacts.PID != 4242 || observedFacts.Start != "start-token" {
		t.Fatalf("unexpected observed facts: %+v", observedFacts)
	}
	if recorded {
		t.Fatal("expected record not to persist incomplete identity when BootIdentity fails")
	}
	if len(warnings) != 1 {
		t.Fatalf("expected 1 warning, got %v", warnings)
	}
	if got := judgeLaunchPlan(false, true, false, observed); got != verdictKeep {
		t.Fatalf("expected verdictKeep once promptAttempted is set, got %v", got)
	}

	bootIdentityFn = func() (string, error) { return "boot-1", nil }
	var savedBoot string
	bindDirectProcessRecorder(&plan, func(facts process.ProcessFacts) {
		observedFacts = facts
	}, func(_ process.ProcessFacts, bootID string) error {
		recorded = true
		savedBoot = bootID
		return nil
	}, func(msg string) {
		warnings = append(warnings, msg)
	})
	<-plan.processRecord(4242, func() bool { return true })
	if !recorded || savedBoot != "boot-1" {
		t.Fatalf("expected record to persist boot-1 on success, recorded=%v savedBoot=%q", recorded, savedBoot)
	}
}
