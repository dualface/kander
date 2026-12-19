package launch

import (
	"context"
	"encoding/json"
	"errors"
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
	setup, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	o, err := s.Project.StartOrder(setup, order)
	if err != nil {
		return err
	}
	if s.Client.Protocol() < api.ScheduleProtocolVersion || !o.Shared || o.ScheduleAttempt <= 0 || o.TaskID != task || o.ProjectID != s.Info.ID || o.TargetClientID != s.Client.ClientID() || o.ID != order || o.State != api.StartOrderAccepted || o.Agent != agent || o.Launcher != "" && o.Launcher != "foreground" {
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
	previous, err := shared.ScheduledSession(setup, o)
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
	body, err := startAgentPrompt(task, paths, "", card.Text)
	if err != nil {
		return err
	}
	next := board.HandoffToFrom(card.Text)
	body += "\nThis is a supervised shared worktree. Stay in this checkout and on its current branch."
	if next != "" {
		body += "\nStop after committing and validating your stage. Leave a clean worktree. Write your handoff for " + next + " as a JSON object with nonempty string fields acceptance, known_issues and interfaces to the absolute path in KANDER_HANDOFF_STAGE. Exit successfully. The host submits the handoff after all writers exit. Do not integrate or move the card to review or done."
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
	run, err := shared.ScheduledExecution(setup, dir, o, remote.SharedStart{Owner: choice.Agent, Launcher: "foreground", OrderID: o.ID, AuthorizationID: o.AuthorizationID, Start: api.StartInput{Session: session.Render(), Window: "foreground:managed", ExecResolved: choice.record}})
	if err != nil {
		return err
	}
	settings, inv, err := buildAgentLaunchInvocation(&plan, *program, choice.Agent, choice.Model, choice.Effort, launchKindCard, session, false, cfg, sessionSettingsSpec{LaunchDir: run.Path, Prefix: task, ClientHome: s.Home, TaskID: task, Prompt: prompt})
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
		env["KANDER_HANDOFF_STAGE"] = stagePath
	}
	inv = withInvocationEnvironment(plan, inv, env)
	if _, err = shared.RunSharedWriter(ctx, run, "", inv); err != nil || next == "" {
		return err
	}
	data, err := fs.ReadRegularFile(s.Home, stagePath)
	if err != nil {
		return err
	}
	var stage api.HandoffStage
	if err := json.Unmarshal(data, &stage); err != nil || !stage.Valid() {
		return errors.Join(err, launchError("remote.shared_conflict"))
	}
	submit, stop := context.WithTimeout(ctx, 3*time.Minute)
	defer stop()
	_, err = shared.SubmitHandoff(submit, run, stage)
	return err
}
