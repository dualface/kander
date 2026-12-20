package launch

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

func remoteOrchestrateBoard(ctx context.Context, cfg *config.Config) (board.Board, *remote.Session, string, error) {
	ctx, service, cwd, finishOperation, err := openRemoteOperation(ctx, cfg)
	if err != nil {
		return board.Board{}, nil, "", err
	}
	defer finishOperation()
	if service.Client.GroupsRetired() {
		return board.Board{}, nil, "", &api.Error{Code: api.CodeProtocolIncompatible, Message: config.Text("retirement.closed")}
	}
	snapshot, err := service.Project.Snapshot(ctx, api.SnapshotQuery{})
	if err != nil {
		return board.Board{}, nil, "", err
	}
	loaded, err := board.RestoreView(snapshot.View)
	return loaded, service, filepath.Join(remote.ProjectDir(cwd), "task-context"), err
}

func bindRemoteOrchestrator(plan *LaunchPlan, inv process.ProcessInvocation, session *AgentSession, service *remote.Session, program *process.AgentProgram, taskIDs []string, project, prompt string, journal *remote.ActionJournal) (process.ProcessInvocation, func(LaunchOutcome) error, func() (AgentSession, error), error) {
	execution := journal.Value.ExecutionID
	inv = withInvocationEnvironment(*plan, inv, map[string]string{remote.EnvExecutionID: execution, remote.EnvCoordinatorExecutionID: execution})
	value := remote.ExecutionContext{ServerURL: service.ServerURL, ClientID: service.Client.ClientID(), ProjectID: service.Info.ID, ExecutionID: execution, ProjectDir: project, Tasks: slices.Clone(taskIDs)}
	if session.Reference != "" {
		value.Session = session.Render()
	}
	if !plan.capabilities().Container {
		value.Window = plan.Launcher
	}
	save := func() error {
		if err := remote.SaveExecutionContext(service.Home, value); err != nil {
			return err
		}
		journal.Value.Session, journal.Value.Window = value.Session, value.Window
		return journal.Save()
	}
	if err := save(); err != nil {
		return inv, nil, nil, err
	}
	cfg, err := loadEffective()
	if err != nil {
		return inv, nil, nil, err
	}
	agentDef := config.AgentFor(session.Agent)
	sessionDef := agentDef.Session
	definition := &sessionDef
	provider, err := sessionProviderFor(cfg, session.Agent, definition)
	if err != nil {
		return inv, nil, nil, err
	}
	launchFacts := sessionLaunch{
		AgentName: session.Agent, AgentDef: agentDef, TaskID: taskIDs[0], Kind: sessionKindOrchestrate,
		Prompt: prompt, CWD: project, ClientHome: service.Home, Program: program,
		Definition: definition, Budget: plan.launchTimeout,
	}
	previous, err := snapshotSessions(provider, launchFacts, session.Reference == "" && sessionDiscovers(provider))
	if err != nil {
		return inv, nil, nil, err
	}
	started := nowFn()
	plan.sessionFinalize = func(effective AgentSession) error {
		if effective.Reference != "" {
			value.Session = effective.Render()
		}
		return save()
	}
	bindDirectProcessRecorder(plan, nil, func(facts process.ProcessFacts, bootID string) error {
		value.AgentPID, value.AgentStart, value.BootID = facts.PID, facts.Start, bootID
		return save()
	}, plan.warning)
	location := func(outcome LaunchOutcome) error { value.Window = locationOf(*plan, outcome); return save() }
	paneSession := func() (AgentSession, error) {
		if session.Reference != "" || !sessionDiscovers(provider) {
			return *session, nil
		}
		launchFacts.Start = started
		reference, err := discoverLaunchSession(provider, launchFacts, previous)
		return AgentSession{Agent: session.Agent, Reference: reference}, err
	}
	return inv, location, paneSession, nil
}
