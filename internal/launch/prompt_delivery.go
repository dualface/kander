package launch

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal"
)

const (
	screenBorder = `[│┃║╎╏┆┇┊┋]`
	screenBreak  = `[^\S\n]*` + screenBorder + `?[^\S\n]*\n[^\S\n]*` + screenBorder + `?[^\S\n]*`
)

var screenBreakPattern = regexp.MustCompile(screenBreak)

func wrapTolerantPattern(literal string) string {
	var pattern strings.Builder
	var blank strings.Builder
	previous := false
	flushBlank := func() {
		pattern.WriteString(`(?:` + regexp.QuoteMeta(blank.String()) + `|` + screenBreak + `)`)
		blank.Reset()
	}
	for _, r := range literal {
		if unicode.IsSpace(r) {
			blank.WriteRune(r)
			continue
		}
		switch {
		case blank.Len() > 0:
			flushBlank()
		case previous:
			pattern.WriteString(`(?:` + screenBreak + `)?`)
		}
		pattern.WriteString(regexp.QuoteMeta(string(r)))
		previous = true
	}
	if blank.Len() > 0 {
		flushBlank()
	}
	return pattern.String()
}

func screenText(matched string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, screenBreakPattern.ReplaceAllString(matched, ""))
}

func pollLaunchLoop(plan LaunchPlan, deadline time.Time, outerCtx context.Context, useCommandCtx bool, step func(context.Context) (done bool, err error), beforeSleep func(time.Duration)) error {
	for nowFn().Before(deadline) && (outerCtx == nil || outerCtx.Err() == nil) {
		if err := plan.interruption(); err != nil {
			return err
		}
		stepCtx := outerCtx
		var cancel context.CancelFunc
		if useCommandCtx {
			stepCtx, cancel = commandContext(deadline)
			if stepCtx.Err() != nil {
				cancel()
				break
			}
		}
		done, err := step(stepCtx)
		if cancel != nil {
			cancel()
		}
		if done || err != nil {
			return err
		}
		remaining := deadline.Sub(nowFn())
		if remaining <= 0 || (outerCtx != nil && outerCtx.Err() != nil) {
			break
		}
		slice := min(notifyPollInterval, remaining)
		if beforeSleep != nil {
			beforeSleep(slice)
		}
		sleepFn(slice)
	}
	return nil
}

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

func waitAgentRecognized(plan LaunchPlan, outcome LaunchOutcome, deadline time.Time) error {
	if caps := plan.capabilities(); !caps.AgentIdentity || caps.ProgramStatus {
		return nil
	}
	return pollLaunchLoop(plan, deadline, nil, true, func(ctx context.Context) (bool, error) {
		facts, err := plan.backend().PaneFacts(ctx, boundedSpawnConn(plan), outcome.Pane)
		plan.diagnostics.observe(nil)
		plan.diagnostics.facts(facts, err)
		return err == nil && (facts.Gone || facts.Agent != ""), nil
	}, nil)
}

func waitProgramStatus(plan LaunchPlan, outcome LaunchOutcome) error {
	timeout := terminal.DefaultReadyTimeout
	if ready := plan.PromptDelivery.Ready; ready != nil {
		timeout = time.Duration(ready.TimeoutMS) * time.Millisecond
	}
	deadline := nowFn().Add(plan.launchTimeout(timeout))
	ready := false
	err := pollLaunchLoop(plan, deadline, nil, true, func(ctx context.Context) (bool, error) {
		facts, err := plan.backend().PaneFacts(ctx, boundedSpawnConn(plan), outcome.Pane)
		plan.diagnostics.observe(nil)
		plan.diagnostics.facts(facts, err)
		switch {
		case err != nil:
			return false, nil
		case facts.Gone:
			return true, launchError("program_status.terminal_ended", outcome.Pane, facts.GoneDetail)
		case facts.AgentApp == plan.programStatusApp:
			ready = true
			return true, nil
		case facts.AgentApp != "":
			return true, launchError("program_status.app_mismatch", outcome.Pane, facts.AgentApp, plan.agent, plan.programStatusApp)
		}
		return false, nil
	}, nil)
	if err != nil {
		return err
	}
	if ready {
		return nil
	}
	return launchError("program_status.ready_timeout", outcome.Pane, plan.agent)
}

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
	ready := false
	var beforeSleep func(time.Duration)
	if plan.capabilities().WaitOutput {
		beforeSleep = func(slice time.Duration) {
			ms := max(int(slice/time.Millisecond), 1)
			_ = plan.backend().WaitOutput(context.Background(), spawnConn(plan), outcome.Pane, delivery.Ready.Match, ms)
		}
	}
	err = pollLaunchLoop(plan, deadline, nil, true, func(ctx context.Context) (bool, error) {
		output, readErr := readPaneOutput(ctx, plan, outcome)
		plan.diagnostics.observe(readErr)
		if readErr != nil {
			return false, nil
		}
		lastOutput = output
		for _, rule := range blocked {
			if rule.match(output) {
				plan.diagnostics.blocked(rule.reason)
				return true, rule.err(output)
			}
		}
		if readyFn(output) {
			ready = true
			return true, nil
		}
		return false, nil
	}, beforeSleep)
	if err != nil {
		return time.Time{}, err
	}
	if ready {
		return deadline, nil
	}
	return time.Time{}, launchPaneError("launch.pane_ready_timeout", lastOutput)
}

type blockedRule struct {
	match          func(string) bool
	reason, remedy string
}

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
	conn := boundedSpawnConn(plan)
	if plan.capabilities().WaitOutput {
		conn = spawnConn(plan)
	}
	return plan.backend().DeliverText(context.Background(), conn, outcome.Pane, plan.Prompt)
}
