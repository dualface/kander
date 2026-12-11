package launch

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal"
)

func applyAgentDelivery(plan *LaunchPlan, cfg *config.Config, agent string) error {
	definition := config.AgentFor(agent)
	plan.sessionFileDeclared = definition.Session.File != nil
	plan.processName = definition.ProcessName
	plan.agent = agent
	plan.extendedTimeouts = cfg.ExtendedLaunchTimeouts
	if definition.PromptDelivery != nil {
		plan.PromptDelivery = *clonePlanDelivery(definition.PromptDelivery)
	} else {
		plan.PromptDelivery = config.PromptDelivery{Mode: "argv"}
	}
	plan.rename = resolveSessionRename(definition, plan.PromptDelivery.Blocked)
	bindProgramStatusApp(plan, definition)
	return rejectPaneDirectLauncher(*plan)
}

// bindProgramStatusApp records, on a program status terminal, the OSC 7501
// app the agent declares. An agent that does not report (or declares
// nothing) leaves it empty: the terminal can never name such an agent, so
// readiness falls back to the screen, the session is not renamed, and the
// pane's identity is proved by its session marker instead.
func bindProgramStatusApp(plan *LaunchPlan, definition config.AgentDefinition) {
	if !plan.capabilities().ProgramStatus {
		return
	}
	if app, ok := config.ProgramStatusApp(definition); ok {
		plan.programStatusApp = app
	}
}

func clonePlanDelivery(src *config.PromptDelivery) *config.PromptDelivery {
	if src == nil {
		return nil
	}
	out := *src
	if src.Ready != nil {
		ready := *src.Ready
		out.Ready = &ready
	}
	if src.Blocked != nil {
		out.Blocked = append([]config.PromptBlocked{}, src.Blocked...)
	}
	return &out
}

func rejectPaneDirectLauncher(plan LaunchPlan) error {
	if plan.PromptDelivery.Mode != "pane" {
		return nil
	}
	if !plan.capabilities().Container {
		return launchError("launch.pane_delivery_requires_tmux_or_herdr")
	}
	return nil
}

func attachPrompt(plan *LaunchPlan, args []string, prompt string) []string {
	return attachPromptWithTemplate(plan, nil, args, prompt)
}

func attachPromptWithTemplate(plan *LaunchPlan, template, args []string, prompt string) []string {
	plan.Prompt = prompt
	if plan.usesPanePrompt() || config.TemplateUsesPrompt(template) || config.TemplateUsesPromptFile(template) {
		return args
	}
	return append(args, prompt)
}

func completePaneDelivery(plan LaunchPlan, outcome LaunchOutcome, label string) error {
	if !plan.renameMovesPrompt() {
		if err := waitBaselinePaneDelivery(plan, outcome); err != nil {
			return err
		}
	}
	if plan.rename.command != "" {
		if err := renameAgentSession(plan, outcome, label); err != nil {
			return err
		}
	}
	plan.diagnostics.at(phaseBeforePrompt)
	if plan.beforePrompt != nil {
		if err := plan.beforePrompt(); err != nil {
			return err
		}
	}
	if err := deliverPromptToPane(plan, outcome); err != nil {
		output := resumedAgentFailureOutput(plan, outcome)
		return launchPaneError("launch.pane_prompt_rejected", err.Error(), output)
	}
	return nil
}

// Keep the original readiness and failure behavior for agents whose
// definitions already use pane delivery. A program status terminal waits for
// the report of a reporting agent; an agent that does not report is ready by
// its screen, as on any other terminal.
func waitBaselinePaneDelivery(plan LaunchPlan, outcome LaunchOutcome) error {
	plan.diagnostics.at(phaseBaselineReady)
	if plan.capabilities().ProgramStatus && plan.programStatusApp != "" {
		return waitProgramStatus(plan, outcome)
	}
	deadline, err := waitAgentTUI(plan, outcome)
	if err != nil {
		return err
	}
	return waitAgentRecognized(plan, outcome, deadline)
}

// waitAgentRecognized waits, within the ready deadline, until a backend that
// reports agent identity names an agent in the pane. herdr routes `agent
// prompt` only to panes it has recognized, which can lag behind the TUI ready
// mark. A pane that stays unrecognized is delivered to anyway, so the delivery
// primitive reports its own error. A program status terminal names no agent
// for an agent that does not report, so there is nothing to wait for. Only
// the interrupted hook of the plan fails the wait.
func waitAgentRecognized(plan LaunchPlan, outcome LaunchOutcome, deadline time.Time) error {
	if caps := plan.capabilities(); !caps.AgentIdentity || caps.ProgramStatus {
		return nil
	}
	for nowFn().Before(deadline) {
		if err := plan.interruption(); err != nil {
			return err
		}
		ctx, cancel := commandContext(deadline)
		if ctx.Err() != nil {
			cancel()
			break
		}
		facts, err := plan.backend().PaneFacts(ctx, boundedSpawnConn(plan), outcome.Pane)
		cancel()
		plan.diagnostics.observe(nil)
		plan.diagnostics.facts(facts, err)
		if err == nil && (facts.Gone || facts.Agent != "") {
			return nil
		}
		remaining := deadline.Sub(nowFn())
		if remaining <= 0 {
			return nil
		}
		slice := notifyPollInterval
		if remaining < slice {
			slice = remaining
		}
		sleepFn(slice)
	}
	return nil
}

// waitProgramStatus is the delivery readiness of a program status terminal:
// the pane has reported once (OSC 7501) and the reported app is the one the
// agent declares. The screen is never read for readiness. A pane that stays
// unreported within the ready budget, or reports another app, fails the
// delivery before the prompt is sent.
func waitProgramStatus(plan LaunchPlan, outcome LaunchOutcome) error {
	timeout := terminal.DefaultReadyTimeout
	if ready := plan.PromptDelivery.Ready; ready != nil {
		timeout = time.Duration(ready.TimeoutMS) * time.Millisecond
	}
	deadline := nowFn().Add(plan.launchTimeout(timeout))
	for nowFn().Before(deadline) {
		if err := plan.interruption(); err != nil {
			return err
		}
		ctx, cancel := commandContext(deadline)
		if ctx.Err() != nil {
			cancel()
			break
		}
		facts, err := plan.backend().PaneFacts(ctx, boundedSpawnConn(plan), outcome.Pane)
		cancel()
		plan.diagnostics.observe(nil)
		plan.diagnostics.facts(facts, err)
		switch {
		case err != nil:
		case facts.Gone:
			return launchError("program_status.terminal_ended", outcome.Pane, facts.GoneDetail)
		case facts.AgentApp == plan.programStatusApp:
			return nil
		case facts.AgentApp != "":
			return launchError("program_status.app_mismatch", outcome.Pane, facts.AgentApp, plan.agent, plan.programStatusApp)
		}
		remaining := deadline.Sub(nowFn())
		if remaining <= 0 {
			return launchError("program_status.ready_timeout", outcome.Pane, plan.agent)
		}
		sleepFn(min(notifyPollInterval, remaining))
	}
	return launchError("program_status.ready_timeout", outcome.Pane, plan.agent)
}

// waitAgentTUI waits for the agent TUI ready mark and returns the ready
// deadline, which the rest of the delivery shares.
func waitAgentTUI(plan LaunchPlan, outcome LaunchOutcome) (time.Time, error) {
	delivery := plan.PromptDelivery
	if delivery.Ready == nil {
		return time.Time{}, launchError("launch.pane_ready_timeout", "")
	}
	timeout := plan.launchTimeout(time.Duration(delivery.Ready.TimeoutMS) * time.Millisecond)
	deadline := nowFn().Add(timeout)
	readyFn, err := compileDeliveryMatch(delivery.Ready.Match)
	if err != nil {
		return time.Time{}, launchError("launch.pane_ready_timeout", err.Error())
	}
	blocked, err := compileBlockedRules(delivery.Blocked)
	if err != nil {
		return time.Time{}, launchError("launch.pane_ready_timeout", err.Error())
	}
	var lastOutput string
	for nowFn().Before(deadline) {
		if err := plan.interruption(); err != nil {
			return time.Time{}, err
		}
		ctx, cancel := commandContext(deadline)
		if ctx.Err() != nil {
			cancel()
			break
		}
		output, readErr := readPaneOutput(ctx, plan, outcome)
		cancel()
		plan.diagnostics.observe(readErr)
		if readErr == nil {
			lastOutput = output
			for _, rule := range blocked {
				if rule.match(output) {
					plan.diagnostics.blocked(rule.reason)
					return time.Time{}, rule.err(output)
				}
			}
			if readyFn(output) {
				return deadline, nil
			}
		}
		if !nowFn().Before(deadline) {
			return time.Time{}, launchPaneError("launch.pane_ready_timeout", lastOutput)
		}
		remaining := deadline.Sub(nowFn())
		slice := notifyPollInterval
		if remaining < slice {
			slice = remaining
		}
		if plan.capabilities().WaitOutput {
			ms := int(slice / time.Millisecond)
			if ms < 1 {
				ms = 1
			}
			_ = plan.backend().WaitOutput(context.Background(), spawnConn(plan), outcome.Pane, delivery.Ready.Match, ms)
		}
		sleepFn(slice)
	}
	return time.Time{}, launchPaneError("launch.pane_ready_timeout", lastOutput)
}

type blockedRule struct {
	match          func(string) bool
	reason, remedy string
}

// err reports a launch stopped on the dialog of the rule. A rule with its own
// remedy gives that remedy; any other gives the general advice to answer the
// dialog in a manual run of the CLI.
func (r blockedRule) err(output string) error {
	if r.remedy != "" {
		return launchPaneError("launch.pane_ready_blocked_remedy", r.reason, r.remedy, output)
	}
	return launchPaneError("launch.pane_ready_blocked", r.reason, output)
}

func compileBlockedRules(items []config.PromptBlocked) ([]blockedRule, error) {
	rules := make([]blockedRule, 0, len(items))
	for _, item := range items {
		fn, err := compileDeliveryMatch(item.Match)
		if err != nil {
			return nil, err
		}
		rules = append(rules, blockedRule{fn, item.Reason, item.Remedy})
	}
	return rules, nil
}

// compileDeliveryMatch compiles a screen matcher. A literal also matches
// when a narrow pane wraps it (see wrapTolerantPattern); a regex: matcher is
// applied as written.
func compileDeliveryMatch(match string) (func(string) bool, error) {
	pattern, ok := strings.CutPrefix(match, "regex:")
	if !ok {
		pattern = wrapTolerantPattern(match)
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	return re.MatchString, nil
}

func readPaneOutput(ctx context.Context, plan LaunchPlan, outcome LaunchOutcome) (string, error) {
	if !plan.capabilities().Container || outcome.Pane == "" {
		return "", launchError("launch.pane_delivery_requires_tmux_or_herdr")
	}
	output, err := plan.backend().ReadOutput(ctx, boundedSpawnConn(plan), outcome.Pane)
	if err != nil {
		return "", err
	}
	return trimNL(output), nil
}

func deliverPromptToPane(plan LaunchPlan, outcome LaunchOutcome) error {
	plan.diagnostics.at(phasePrompt)
	// A backend that waits on the agent TUI itself runs unbounded; typed keys
	// are bounded per command.
	conn := boundedSpawnConn(plan)
	if plan.capabilities().WaitOutput {
		conn = spawnConn(plan)
	}
	return plan.backend().DeliverText(context.Background(), conn, outcome.Pane, plan.Prompt)
}
