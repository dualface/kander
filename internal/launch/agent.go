package launch

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal"
)

func prepareAgentLaunch(launcher, projectDir, verb, agent string, cfg *config.Config, warn func(string), check func(LaunchPlan) error) (LaunchPlan, *process.AgentProgram, error) {
	return prepareAgentLaunchFor(launcher, projectDir, verb, agent, cfg, warn, check, false)
}

func prepareAgentLaunchFor(launcher, projectDir, verb, agent string, cfg *config.Config, warn func(string), check func(LaunchPlan) error, allowBackground bool) (LaunchPlan, *process.AgentProgram, error) {
	return prepareAgentLaunchWithOptions(launcher, projectDir, verb, agent, cfg, warn, check, launchPrepareOptions{AllowBackground: allowBackground})
}

func prepareAgentLaunchWithOptions(launcher, projectDir, verb, agent string, cfg *config.Config, warn func(string), check func(LaunchPlan) error, opts launchPrepareOptions) (LaunchPlan, *process.AgentProgram, error) {
	plan, err := prepareLaunchWithOptions(launcher, projectDir, verb, opts)
	if err != nil {
		return LaunchPlan{}, nil, err
	}
	if check != nil {
		if err := check(plan); err != nil {
			return LaunchPlan{}, nil, err
		}
	}
	if err := applyAgentDelivery(&plan, cfg, agent); err != nil {
		return LaunchPlan{}, nil, err
	}
	plan.warning = warn
	program, err := requireAgentProgram(agent, cfg)
	if err != nil {
		return LaunchPlan{}, nil, err
	}
	return plan, program, nil
}

var (
	observeStartedFn = process.ObserveStarted
	bootIdentityFn   = process.BootIdentity
)

func bindDirectProcessRecorder(plan *LaunchPlan, onObserved func(process.ProcessFacts), record func(process.ProcessFacts, string) error, warn func(string)) {
	if plan.capabilities().Container {
		return
	}
	plan.processRecord = func(pid int, running func() bool) <-chan struct{} {
		done := make(chan struct{})
		defer close(done)
		facts, err := observeStartedFn(context.Background(), pid, running)
		if err == nil {
			if onObserved != nil {
				onObserved(facts)
			}
			var bootID string
			bootID, err = bootIdentityFn()
			if err == nil {
				err = record(facts, bootID)
			}
		}
		if err != nil && warn != nil {
			warn(err.Error() + "\n")
		}
		return done
	}
}

func waitForegroundExit(outcome LaunchOutcome, exitErrKey string) error {
	code, err := outcome.Wait()
	if err != nil {
		return launchError("launch.failed_to_start_agent", err.Error())
	}
	if code != 0 {
		return launchError(exitErrKey, itoa(code))
	}
	return nil
}

func launchAgent(
	plan LaunchPlan,
	root string,
	name string,
	invocation process.ProcessInvocation,
	location func(LaunchOutcome) error,
	paneSession func() (AgentSession, error),
	agentSession *AgentSession,
	durable ...bool,
) (LaunchOutcome, error) {
	plan.diagnostics.at(phaseContainer)
	backend := plan.backend()
	caps := backend.Capabilities()
	var created terminal.Address
	var running LaunchOutcome
	stop := func() string { return "" }
	sendAttempted := false
	fail := func(err error) error {
		plan.diagnostics.capture(plan, running, err)
		if sendAttempted && len(durable) > 0 && durable[0] && !plan.usesPanePrompt() {
			if plan.judgeFailure() == verdictSuperseded {
				return &LaunchFailure{Err: err, Verdict: verdictSuperseded, Outcome: running}
			}
			return &LaunchFailure{Err: err, DeliveryUnknown: true, Outcome: running}
		}
		if verdict := plan.judgeFailure(); verdict != verdictCleanup {
			return &LaunchFailure{Err: err, Verdict: verdict, Outcome: running}
		}
		return &LaunchFailure{Err: err, CloseError: stop(), Outcome: running}
	}
	if !caps.Container {
		if err := plan.agentCommandSending(); err != nil {
			return LaunchOutcome{}, fail(err)
		}
		handle, err := startProcessFn(invocation.Argv, invocation.Env, filepath.Dir(root), caps.Detached)
		if err != nil {
			return LaunchOutcome{}, fail(launchError("launch.failed_to_start_agent", err.Error()))
		}
		running = LaunchOutcome{Process: handle.proc, Wait: handle.Wait, Poll: handle.Poll}
		if plan.processRecord != nil && handle.proc != nil {
			running.IdentityDone = plan.processRecord(handle.proc.Pid, func() bool { return handle.Poll() == nil })
		}
		stop = func() string {
			err := handle.proc.Kill()
			_, _ = handle.Wait()
			if err != nil && !errors.Is(err, os.ErrProcessDone) {
				return err.Error()
			}
			return ""
		}
		plan.diagnostics.at(phaseSession)
		if paneSession != nil {
			sess, err := paneSession()
			if err != nil {
				return LaunchOutcome{}, fail(err)
			}
			if agentSession != nil {
				*agentSession = sess
			}
			if plan.sessionFinalize != nil {
				if err := plan.sessionFinalize(sess); err != nil {
					return LaunchOutcome{}, fail(err)
				}
			}
		}
		if plan.rename.command != "" {
			plan.warn(t("launch.rename_no_pane"))
		}
		return running, nil
	}
	startupDir := filepath.Dir(root)
	if err := validateStartupDirectory(startupDir); err != nil {
		return LaunchOutcome{}, fail(err)
	}
	command, err := paneCommand(invocation)
	if err != nil {
		return LaunchOutcome{}, fail(err)
	}
	paneDelivery := plan.usesPanePrompt()
	locateNow := location
	if paneDelivery {
		locateNow = nil
	}
	conn := spawnConn(plan)
	address, err := backend.CreateContainer(conn, plan.Target, startupDir, name)
	if err != nil {
		return LaunchOutcome{}, fail(err)
	}
	created = address
	running = LaunchOutcome{Container: address.Container, Pane: address.Pane}
	stop = func() string {
		if err := backend.CloseContainer(context.Background(), boundedSpawnConn(plan), created); err != nil {
			return err.Error()
		}
		return ""
	}
	if err := plan.interruption(); err != nil {
		return LaunchOutcome{}, fail(err)
	}
	if placer, ok := backend.(terminal.ContainerPlacer); ok {
		if note := placer.PlaceContainer(conn, address, plan.Target, name); note != "" {
			plan.warn(t("launch.warning_container_placement", note))
		}
		if err := plan.interruption(); err != nil {
			return LaunchOutcome{}, fail(err)
		}
	}
	readyTimeout := plan.launchTimeout(terminal.DefaultReadyTimeout)
	if err := backend.WaitReady(conn, address.Pane, int(readyTimeout/time.Millisecond)); err != nil {
		return LaunchOutcome{}, fail(err)
	}
	if err := plan.interruption(); err != nil {
		return LaunchOutcome{}, fail(err)
	}
	outcome := LaunchOutcome{Container: address.Container, Pane: address.Pane}
	if locateNow != nil {
		plan.diagnostics.at(phaseLocation)
		if err := locateNow(outcome); err != nil {
			return LaunchOutcome{}, fail(err)
		}
		if err := plan.interruption(); err != nil {
			return LaunchOutcome{}, fail(err)
		}
	}
	plan.diagnostics.at(phaseContainer)
	if err := plan.agentCommandSending(); err != nil {
		return LaunchOutcome{}, fail(err)
	}
	sendAttempted = true
	if err := backend.RunCommand(conn, address.Pane, quotedPaneCwd(startupDir), command, !runtimeWindows()); err != nil {
		return LaunchOutcome{}, fail(err)
	}
	entry, err := watchPaneEntry(plan, address.Pane, startupDir)
	if err != nil {
		return LaunchOutcome{}, fail(err)
	}
	switch entry {
	case paneUnconfirmed:
		return LaunchOutcome{}, fail(launchError("launch.agent_start_unconfirmed", startupDir))
	case paneGone:
		stop = func() string { return "" }
		fallthrough
	case paneDead:
		sendAttempted = false
		return LaunchOutcome{}, fail(launchError("launch.pane_ended_before_agent_started", startupDir))
	}
	if paneDelivery {
		if err := completePaneDelivery(plan, outcome, name); err != nil {
			return LaunchOutcome{}, fail(err)
		}
		if location != nil {
			plan.diagnostics.at(phaseLocation)
			if err := location(outcome); err != nil {
				return LaunchOutcome{}, fail(err)
			}
		}
	} else if plan.rename.command != "" {
		if err := renameAgentSession(plan, outcome, name); err != nil {
			return LaunchOutcome{}, fail(err)
		}
	}
	plan.diagnostics.at(phaseSession)
	if paneSession != nil {
		sess, err := paneSession()
		if err != nil {
			return LaunchOutcome{}, fail(err)
		}
		if agentSession != nil {
			*agentSession = sess
		}
		if !plan.skipSessionMarker && caps.PaneMetadata {
			if err := backend.SetSessionMarker(conn, address.Pane, sess.Reference); err != nil {
				return LaunchOutcome{}, fail(err)
			}
			running.SessionMarked, outcome.SessionMarked = true, true
		}
		if plan.sessionFinalize != nil {
			if err := plan.sessionFinalize(sess); err != nil {
				return LaunchOutcome{}, fail(err)
			}
		}
	}
	if caps.SessionReport && agentSession != nil {
		reportAgentSession(plan, address.Pane, *agentSession, plan.warn)
	}
	return outcome, nil
}

func (plan LaunchPlan) agentCommandSending() error {
	if plan.beforeAgentCommand == nil {
		return nil
	}
	return plan.beforeAgentCommand()
}

func reportAgentSession(plan LaunchPlan, pane string, session AgentSession, warn func(string)) {
	if session.Reference == "" || plan.sessionFileDeclared {
		return
	}
	report := terminal.SessionReport{Conn: probeConn(plan), Pane: pane, Agent: session.Agent, Reference: session.Reference, Now: nowFn}
	report.Deadline = nowFn().Add(sessionReportBudget)
	var last error = launchError("launch.herdr_session_identity_report_budget_exhausted")
	for nowFn().Before(report.Deadline) {
		err := plan.backend().ReportSession(report)
		if errors.Is(err, terminal.ErrNoReportChannel) {
			warn(t(
				"launch.warning_failed_to_report_the_herdr_session_identity_herdr",
			))
			return
		}
		if err == nil {
			return
		}
		last = err
		remaining := report.Deadline.Sub(nowFn())
		if remaining > 0 {
			sleepFn(min(notifyPollInterval, remaining))
		}
	}
	warn(t(
		"launch.warning_failed_to_report_the_herdr_session_identity", last.Error(),
	))
}

func trimNL(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

func reportLaunch(verb string, entry board.Entry, tier, agentName string, plan LaunchPlan, outcome LaunchOutcome) error {
	scale := entry.Kind
	if id, ok := map[string]string{"large": "launch.large_task", "small": "launch.small_task"}[entry.Kind]; ok {
		scale = t(id)
	}
	if tier == "" && entry.Kind != "" {
		tier = config.LegacyExecutionTierForSize(entry.Kind)
	}
	if outcome.Replayed {
		fmt.Println(t("remote.launch_already_confirmed", entry.TaskID))
		if entry.Kind != "" || tier != "" || agentName != "" {
			fmt.Println(t("launch.scale_agent", verb, entry.TaskID, scale, tier, agentName))
		}
		return nil
	}
	head := t(
		"launch.scale_agent", verb, entry.TaskID, scale, tier, agentName,
	)
	caps := plan.capabilities()
	switch {
	case !caps.Container && !caps.Detached:
		fmt.Println(t("launch.launcher_foreground", head))
		return waitForegroundExit(outcome, "launch.agent_started_but_exited_with_status_task_remains_in")
	case caps.Detached:
		pid := 0
		if outcome.Process != nil {
			pid = outcome.Process.Pid
		}
		fmt.Println(t(
			"launch.launcher_console_pid", head, itoa(pid),
		))
		return nil
	default:
		for _, line := range plan.backend().StartedLines(head, plan.Target, plan.address(outcome), os.Getenv) {
			fmt.Println(line)
		}
		return nil
	}
}

func asLaunchFailure(err error) *LaunchFailure {
	if err == nil {
		return nil
	}
	if f, ok := err.(*LaunchFailure); ok {
		return f
	}
	return &LaunchFailure{Err: err}
}

func validateLivenessTimeout(timeout float64, command string) error {
	if math.IsNaN(timeout) || math.IsInf(timeout, 0) || timeout <= 60 {
		return launchError(
			"launch.timeout_must_be_a_finite_number_greater_than_60", command,
		)
	}
	return nil
}

func resumedAgentFailureOutput(plan LaunchPlan, outcome LaunchOutcome) string {
	if !plan.capabilities().Container || outcome.Pane == "" {
		return ""
	}
	output, err := plan.backend().ReadOutput(context.Background(), boundedSpawnConn(plan), outcome.Pane)
	if err != nil {
		return ""
	}
	output = trimNL(output)
	if len(output) > resumeOutputLimit {
		output = output[len(output)-resumeOutputLimit:]
	}
	return output
}
