package launch

import (
	"crypto/ed25519"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/handoffproof"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestSharedWorktreeManagedAgent(t *testing.T) {
	f := newStartBaseFixture(t)
	ctx := t.Context()
	t.Setenv(remote.EnvExecutionID, "")
	root := t.TempDir()
	service, err := server.Open(server.Options{DataDir: root, Logger: slog.New(slog.DiscardHandler)})
	testassert.NoErr(t, err)
	defer service.Close()
	httpServer := httptest.NewServer(service.Handler())
	defer httpServer.Close()
	f.cfg.Server.URL = httpServer.URL
	f.session, err = remote.Open(ctx, f.cfg, f.cwd)
	testassert.NoErr(t, err)
	initTestPolicy(t, f.session)
	public, private, err := ed25519.GenerateKey(nil)
	testassert.NoErr(t, err)
	pin := handoffproof.PublicKeyPath(root, f.session.Info.ID, f.session.Client.ClientID())
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(pin), 0700))
	testassert.NoErr(t, os.WriteFile(pin, public, 0600))
	s := remote.NewSharedHost(f.session, private)
	s.WorkerStarter = func(string) error { return nil }
	tail := f.todo(t, "managed-tail", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:")
	head := f.todo(t, "managed-head", "- INTEGRATION_TARGET: v2", "- HANDOFF_TO: "+tail.TaskID, "- TASK_BRANCH:")
	dir := t.TempDir()
	path := filepath.Join(dir, "claude")
	testassert.NoErr(t, os.WriteFile(path, []byte(`#!/bin/sh
set -eu
test "$KANDER_AGENT" = claude
test "$KANDER_LAUNCH_CWD" = "$PWD"
while [ "$#" -gt 1 ] && [ "$1" != "--session-id" ]; do shift; done
test "$1" = "--session-id"
test "$2" = "$KANDER_SESSION_ID"
printf '%s %s %s\n' "$KANDER_TASK_ID" "$KANDER_SESSION_ID" "$KANDER_EXECUTION_ID" > session.txt
git add session.txt
git -c user.name=Agent -c user.email=agent@example.invalid commit -m "Record managed session"
`), 0700))
	program := process.ResolveAgentProgramIn("claude", dir)
	testassert.True(t, program != nil && program.Path == path)
	agent, err := newAgentSessionWithContext(sessionLaunch{AgentName: "claude", TaskID: head.TaskID, ClientHome: s.Home, CWD: f.cwd, Program: program}, f.cfg)
	testassert.NoErr(t, err)
	testassert.True(t, agent.Reference != "")
	run, err := s.ClaimSharedWorktree(ctx, f.cwd, head.TaskID, remote.SharedStart{Owner: agent.Agent, Launcher: "foreground", Start: api.StartInput{Session: agent.Render(), Window: "foreground:managed"}})
	testassert.NoErr(t, err)
	plan := LaunchPlan{Launcher: "foreground"}
	args, inv, err := buildAgentLaunchInvocation(&plan, *program, agent.Agent, "sonnet", "high", launchKindCard, agent, false, f.cfg, sessionSettingsSpec{TaskID: head.TaskID, ClientHome: s.Home, LaunchDir: run.Path, Prompt: "record identity"})
	testassert.NoErr(t, err)
	defer args.removeFiles()
	_, err = s.RunSharedWriter(ctx, run, "", inv)
	testassert.NoErr(t, err)
	data, err := os.ReadFile(filepath.Join(run.Path, "session.txt"))
	testassert.NoErr(t, err)
	testassert.Eq(t, strings.TrimSpace(string(data)), head.TaskID+" "+agent.Reference+" "+run.ExecutionID)
	c, ok, err := s.Credential(head.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, ok)
	result, err := s.SubmitHandoff(ctx, run, api.HandoffStage{Acceptance: "checked session", KnownIssues: "none", Interfaces: "session.txt"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, remote.RemoveCredential(s.Home, c))
	retained, err := s.Retained(result.Task)
	testassert.NoErr(t, err)
	testassert.Eq(t, retained.Session, agent.Render())
	testassert.Eq(t, retained.ExecutionID, run.ExecutionID)
	testassert.Eq(t, retained.Worktree, run.Path)
}
