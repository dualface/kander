package launch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
)

func runSharedOrder(order, task, agent string) error {
	cfg, err := loadEffective()
	if err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), remoteCall)
	defer cancel()
	s, err := remote.Open(ctx, cfg, dir)
	if err != nil {
		return err
	}
	for retry := 0; ; retry++ {
		err = launchSharedOrder(context.Background(), s, cfg, dir, order, task, agent)
		if err == nil || retry >= 2 {
			return err
		}
		check, stop := context.WithTimeout(context.Background(), remoteCall)
		o, readErr := s.Project.StartOrder(check, order)
		stop()
		if readErr != nil || o.ID != order || o.TaskID != task || o.State != api.StartOrderAccepted || !o.Shared || o.Generation == 0 {
			return err
		}
		shared, hostErr := s.ScheduledSharedHost(dir)
		if hostErr != nil {
			return err
		}
		check, stop = context.WithTimeout(context.Background(), remoteCall)
		session, readErr := shared.ScheduledSession(check, o)
		stop()
		if readErr != nil || session == "" {
			return err
		}
		time.Sleep((5 * time.Second) << retry)
	}
}

func supervisedArgs(def config.AgentDefinition, argv []string) []string {
	if def.DefinitionDir != "" || len(argv) == 0 {
		return argv
	}
	switch def.Name {
	case "codex":
		return slices.Insert(argv, 1, "exec")
	case "claude":
		return slices.Insert(argv, 1, "--print")
	}
	return argv
}

func launchSharedOrder(ctx context.Context, s *remote.Session, cfg *config.Config, dir, order, task, agent string) error {
	return runScheduledWriter(ctx, s, cfg, dir, order, task, agent, "")
}

func runScheduledWriter(ctx context.Context, s *remote.Session, cfg *config.Config, dir, order, task, agent, retry string) error {
	setup, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	o, err := s.Project.StartOrder(setup, order)
	if err != nil {
		return err
	}
	if s.Client.Protocol() < api.FinishProtocolVersion || !o.Shared || o.ScheduleAttempt <= 0 || o.TaskID != task || o.ProjectID != s.Info.ID || o.TargetClientID != s.Client.ClientID() || o.ID != order || retry == "" && o.State != api.StartOrderAccepted || retry != "" && o.State != api.StartOrderStarted || o.Agent != agent || o.Launcher != "" && o.Launcher != "foreground" {
		return launchError("launch.handoff_start_not_enabled", task)
	}
	shared, err := s.ScheduledSharedHost(dir)
	if err != nil {
		return err
	}
	card, err := s.Project.Show(setup, task)
	if err != nil {
		return err
	}
	kind, err := board.CardTextSize(card.Text)
	if err != nil {
		return err
	}
	choice, err := resolveExecution(cfg, card.Text, executionTier(kind, card.Text), agent, execStart)
	if err != nil {
		return err
	}
	program, err := requireAgentProgram(choice.Agent, cfg)
	if err != nil {
		return err
	}
	plan := LaunchPlan{Launcher: "foreground"}
	if err := applyAgentDelivery(&plan, cfg, choice.Agent); err != nil {
		return err
	}
	var previous string
	var run remote.SharedExecution
	if retry == "" {
		previous, err = shared.ScheduledSession(setup, o)
	} else {
		run, previous, err = shared.RetryScheduledWriter(setup, o, retry, choice.Agent, choice.record)
	}
	if err != nil {
		return err
	}
	var session AgentSession
	if previous != "" {
		parsed := parseSessionValue(previous)
		if parsed == nil || parsed.Agent != choice.Agent {
			return launchError("remote.shared_conflict")
		}
		session = *parsed
	} else {
		session, err = newAgentSessionWithContext(sessionLaunch{AgentName: choice.Agent, TaskID: task, Kind: launchKindCard, Model: choice.Model, Effort: choice.Effort, ClientHome: s.Home, CWD: dir, Program: program}, cfg)
		if err != nil {
			return err
		}
	}
	paths, err := currentInstallPaths()
	if err != nil {
		return err
	}
	body, err := sharedStartAgentPrompt(task, paths, card.Text)
	if err != nil {
		return err
	}
	next := board.HandoffToFrom(card.Text)
	scheduledRule := rulesPath(paths, "snippets/scheduled-execution.md")
	body += "\nThis is a supervised shared worktree. Read " + scheduledRule + " first; its stage and tail instructions override standalone deliver, move done, and completion-report instructions above. Stay in this checkout and on its current branch."
	if next != "" {
		body += "\nStop after committing and validating your stage. Leave a clean worktree. Write your handoff for " + next + " as a JSON object with nonempty string fields acceptance, known_issues and interfaces to the absolute path in KANDER_HANDOFF_STAGE. Exit successfully. The host submits the handoff after all writers exit. Do not integrate or move the card to review or done."
	} else {
		body += "\nYou are the final executor. Use kander start status " + task + " --json to read review.cards and the frozen base. Assess all criteria and submit handoff/<HEAD>.json before cumulative review. Complete verification, close and seal review for the actual baseline and HEAD (also when equal), record residuals and write the final summary in this card’s LANGUAGE. Follow " + scheduledRule + " for translated report_labels before review. Exit successfully only when ready to deliver. Do not run deliver or move done. The host verifies, integrates and reports after all writers exit."
	}
	file, err := createTaskFile(body+localRepositoryPrompt(s.Info.Remote), "kander-"+task+"-start-", taskFileTrailer(paths))
	if err != nil {
		return err
	}
	defer removeTaskFile(file)
	prompt, err := headedTaskFileInstruction(paths, "start", task, "", 0, file)
	if err != nil {
		return err
	}
	if retry == "" {
		run, err = shared.ScheduledExecution(setup, dir, o, remote.SharedStart{Owner: choice.Agent, Launcher: "foreground", OrderID: o.ID, AuthorizationID: o.AuthorizationID, Start: api.StartInput{Session: session.Render(), Window: "foreground:managed", ExecResolved: choice.record}})
		if err != nil {
			return err
		}
	}
	settings, inv, err := buildAgentLaunchInvocation(&plan, *program, choice.Agent, choice.Model, choice.Effort, launchKindCard, session, retry != "" && session.Reference != "", cfg, sessionSettingsSpec{LaunchDir: run.Path, Prefix: task, ClientHome: s.Home, TaskID: task, Prompt: prompt})
	if err != nil {
		return err
	}
	defer settings.removeFiles()
	inv.Argv = supervisedArgs(config.AgentFor(choice.Agent), inv.Argv)
	mode := decideCodeMode(false, nil, choice.Agent, program, cfg, func(w string) { command.Notify("launch_warning", w) })
	env := agentStartEnvironment(run.ExecutionID, o.ID, choice.Agent, mode)
	env["KANDER_HANDOFF_STAGE"] = ""
	var stagePath string
	if next != "" {
		root, err := s.LocalDataRoot()
		if err != nil {
			return err
		}
		stagePath = filepath.Join(root, "handoff-"+run.ExecutionID+".json")
		if retry != "" {
			stagePath += "." + retry
		}
		env["KANDER_HANDOFF_STAGE"] = stagePath
	} else {
		env["KANDER_HANDOFF_TAIL"] = task
	}
	inv = withInvocationEnvironment(plan, inv, env)
	reason := "writer_failed"
	defer func() {
		if err == nil || reason == "" {
			return
		}
		if api.IsCode(err, api.CodeStopWriteRequired) {
			reason = api.CodeStopWriteRequired
		}
		report, end := context.WithTimeout(context.Background(), remoteCall)
		defer end()
		_ = shared.RecordSharedBlock(report, run, reason)
	}()
	if _, err = shared.RunSharedWriter(ctx, run, retry, inv); err != nil {
		return err
	}
	submit, stop := context.WithTimeout(ctx, 3*time.Minute)
	defer stop()
	if next != "" {
		reason = "handoff_pending"
		err = shared.SubmitScheduledHandoff(submit, run.ExecutionID)
		return err
	}
	reason = ""
	result, err := finishScheduledTail(submit, shared, cfg, task, scheduleOptions{})
	if result.Report != "" && !command.JSON() {
		fmt.Fprintln(os.Stdout, result.Report)
	}
	return err
}

func finishScheduledTail(ctx context.Context, host *remote.SharedHost, cfg *config.Config, id string, o scheduleOptions) (out api.HandoffFinish, err error) {
	if !api.ValidIdentity(id) {
		return out, launchError("remote.shared_conflict")
	}
	root, err := host.LocalDataRoot()
	if err != nil {
		return out, err
	}
	file, err := fs.OpenLockFile(host.Home, filepath.Join(root, "tail-"+id+".lock"))
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	lock, err := fs.LockExclusiveContext(ctx, file)
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	v, err := host.Project.TaskHandoff(ctx, id)
	if err != nil {
		return out, err
	}
	if v.Role != board.HandoffRoleTail || v.Freeze == nil {
		return out, launchError("remote.shared_conflict")
	}
	if v.Completion == nil {
		run, tip, decision, err := host.ScheduledTail(ctx, id)
		if err != nil {
			return out, err
		}
		reason := "delivery_pending"
		defer func() {
			if err != nil && reason != "" {
				report, end := context.WithTimeout(context.Background(), remoteCall)
				defer end()
				err = errors.Join(err, host.RecordSharedBlock(report, run, reason))
			}
		}()
		verify := func(_ context.Context, _, _, candidate string) (string, error) {
			if o.candidate != candidate || o.verification == "" {
				reason = "candidate_verification_required:" + candidate
				return "", launchError("handoff.candidate", candidate)
			}
			return o.verification, nil
		}
		if tip != v.Freeze.HeadBaseCommit {
			if _, err := DeliverShared(ctx, host, cfg, run, decision, o.via, verify); err != nil {
				return out, err
			}
		}
		if _, err := host.CompleteTail(ctx, run, verify); err != nil {
			return out, err
		}
		reason = ""
	}
	return host.FinishHandoff(ctx, id)
}
