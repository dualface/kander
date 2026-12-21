package liveness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestCheckSummaryAndTargetedSnapshot(t *testing.T) {
	var snapshots, lists atomic.Int32
	var refuse, denyList, denySnapshot atomic.Bool
	hooks := server.Hooks{Authorize: func(_ context.Context, request server.Request) error {
		if denyList.Load() && request.Pattern == "GET /api/v1/projects/{project}/tasks" || denySnapshot.Load() && strings.HasSuffix(request.Pattern, "/snapshot") {
			return errors.New("denied")
		}
		return nil
	}}
	service, p := remoteSubscriptionServiceWithHooks(t, hooks, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/snapshot"):
				snapshots.Add(1)
			case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/tasks"):
				lists.Add(1)
				if refuse.Load() {
					http.Error(w, "read failed", http.StatusForbidden)
					return
				}
			}
			h.ServeHTTP(w, r)
		})
	})
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv(remote.EnvClientHome, service.Home)
	t.Setenv(config.EnvConfig, filepath.Join(root, "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Server.URL = service.ServerURL
	cfg.Project.Name = service.Info.Name
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	ctx := t.Context()
	for i := range 40 {
		task, err := p.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: fmt.Sprintf("check-long-%d", i), Title: "Fixture", Language: "en"})
		testassert.NoErr(t, err)
		_, err = p.PutDocument(ctx, "", task.TaskID, api.Document{Path: "spec.md", Text: task.Text + strings.Repeat("history ", 1024) + "\n", ExpectedRevision: task.Revision}, nil)
		testassert.NoErr(t, err)
	}
	full, err := p.Snapshot(ctx, api.SnapshotQuery{})
	testassert.NoErr(t, err)
	summary, err := p.List(ctx, "")
	testassert.NoErr(t, err)
	fullBytes, err := json.Marshal(full)
	testassert.NoErr(t, err)
	summaryBytes, err := json.Marshal(summary)
	testassert.NoErr(t, err)
	testassert.True(t, len(summaryBytes) < len(fullBytes)/10)
	t.Logf("40 history rows: snapshot %d bytes, summary %d bytes", len(fullBytes), len(summaryBytes))
	snapshots.Store(0)
	lists.Store(0)
	var ids []string
	for _, slug := range []string{"alpha", "zulu"} {
		task := subscriptionRemoteCard(t, p, slug)
		ids = append(ids, task.TaskID)
		testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "", task.TaskID, api.Move{State: "todo"}, nil)))
		grant, err := p.Claim(ctx, "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "executor-host", ExecutionID: "execution-" + slug, Owner: "codex", Start: &api.StartInput{Session: "codex remote-session", Window: "tmux:$999:@999:%999"}})
		testassert.NoErr(t, err)
		proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
		testassert.NoErr(t, testassert.ErrOf(p.ObserveAgent(ctx, "", task.TaskID, api.AgentObservation{Status: "alive", Reason: slug}, proof)))
	}
	run := func(all bool, tasks ...string) (int, string, string) {
		return commandtest.Capture(func() int {
			return commandtest.Run(&cobra.Command{Use: "check", RunE: func(*cobra.Command, []string) error { return command.Exit(RunCheckRemote(tasks, all)) }}, "--json")
		})
	}
	verify := func(all bool) {
		t.Helper()
		code, out, stderr := run(all)
		var report checkReport
		testassert.Eq(t, code, 0, "%s %s", out, stderr)
		testassert.NoErr(t, json.Unmarshal([]byte(out), &report))
		testassert.Eq(t, len(report.Liveness), 2)
		for i, item := range report.Liveness {
			if item.TaskID != ids[i] || item.Status != "alive" || !item.ObservationValid || item.Agent != "codex" || item.Channel != "server" || item.ObservedAt.IsZero() {
				t.Fatalf("unexpected observation: %+v", item)
			}
		}
	}
	verify(false)
	verify(true)
	testassert.Eq(t, snapshots.Load(), int32(0))
	testassert.Eq(t, lists.Load(), int32(2))
	code, out, stderr := run(false, ids[1])
	testassert.Eq(t, code, 0, "%s %s", out, stderr)
	testassert.True(t, strings.Contains(out, ids[1]) && !strings.Contains(out, ids[0]), "%s", out)
	testassert.Eq(t, snapshots.Load(), int32(1))
	testassert.Eq(t, lists.Load(), int32(2))
	denyList.Store(true)
	verify(false)
	verify(true)
	testassert.Eq(t, snapshots.Load(), int32(3))
	denySnapshot.Store(true)
	code, out, stderr = run(false)
	testassert.True(t, code != 0 && !strings.Contains(out, "liveness"), "%d %s %s", code, out, stderr)
	testassert.Eq(t, snapshots.Load(), int32(4))
	denyList.Store(false)
	denySnapshot.Store(false)
	refuse.Store(true)
	code, out, stderr = run(false)
	testassert.True(t, code != 0 && !strings.Contains(out, "liveness"), "%d %s %s", code, out, stderr)
	testassert.Eq(t, snapshots.Load(), int32(4))
}

func TestCheckFlowsAndLiveness(t *testing.T) {
	list := api.TaskList{Tasks: []api.TaskSummary{
		{TaskID: "head", State: "working", Flow: &api.TaskFlow{Role: board.HandoffRoleHead, Next: "tail"}},
		{TaskID: "solo", State: "working", Owner: "codex", Flow: &api.TaskFlow{Role: board.HandoffRoleStandalone}},
		{TaskID: "tail", State: "done", Flow: &api.TaskFlow{Role: board.HandoffRoleTail, Previous: "head"}},
	}}
	result := api.CheckResult{Code: 1, Output: "invalid\n"}
	code, out, _ := commandtest.Capture(func() int { return printCheckReport(result, list) })
	testassert.Eq(t, code, 1)
	testassert.True(t, strings.HasPrefix(out, "head\t") && strings.Contains(out, "tail\t") && strings.HasSuffix(out, result.Output) && strings.Count(out, "Agent=") == 1, "%s", out)
	code, out, _ = commandtest.Capture(func() int {
		return commandtest.Run(&cobra.Command{Use: "check", RunE: func(*cobra.Command, []string) error { return command.Exit(printCheckReport(result, list)) }}, "--json")
	})
	var report checkReport
	testassert.Eq(t, code, 1)
	testassert.NoErr(t, json.Unmarshal([]byte(out), &report))
	testassert.True(t, report.ExitCode == 1 && report.Output == result.Output && len(report.Flows) == 3 && len(report.Liveness) == 1 && report.Liveness[0].TaskID == "solo", "%s", out)
}
