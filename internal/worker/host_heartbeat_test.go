package worker

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func installGitSpy(t *testing.T) (reset func(), calls func() []string) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	testassert.NoErr(t, err)
	spyDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "git-calls.log")
	if runtime.GOOS == "windows" {
		script := "@echo off\r\n>>\"%KANDER_TEST_GIT_LOG%\" echo(%*\r\n\"%KANDER_TEST_REAL_GIT%\" %*\r\nexit /b %ERRORLEVEL%\r\n"
		testkit.WriteExecutable(t, spyDir, "git", script)
	} else {
		script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$KANDER_TEST_GIT_LOG\"\nexec \"$KANDER_TEST_REAL_GIT\" \"$@\"\n"
		testkit.WriteExecutable(t, spyDir, "git", script)
	}
	t.Setenv("KANDER_TEST_GIT_LOG", logPath)
	t.Setenv("KANDER_TEST_REAL_GIT", realGit)
	t.Setenv("PATH", spyDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	process.SetBaseEnvironment(os.Environ())
	t.Cleanup(func() { process.SetBaseEnvironment(nil) })
	reset = func() {
		_ = os.Remove(logPath)
	}
	calls = func() []string {
		data, err := os.ReadFile(logPath)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		testassert.NoErr(t, err)
		var lines []string
		for line := range strings.SplitSeq(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				lines = append(lines, trimmed)
			}
		}
		return lines
	}
	return reset, calls
}

func isProjectDetailRequest(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/projects/")
	return ok && rest != "" && !strings.Contains(rest, "/")
}

func newTestHostAgent(home string, logger *slog.Logger) *hostAgent {
	return &hostAgent{
		o: Options{
			Home:          home,
			Logger:        logger,
			Version:       func() string { return "test" },
			HeartbeatWait: 0,
		},
		env:      &environment{state: environmentState{source: envSourceInherited}},
		workerID: "w-test",
		log:      logger,
		queue:    make(chan queuedOrder, 16),
		known:    map[string]string{},
		outcomes: map[string]*orderOutcome{},
	}
}

func writeFakeStartExe(t *testing.T, markerPath string) string {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		script := "@echo off\r\n>\"" + markerPath + "\" echo(%CD%^|%KANDER_START_ORDER%^|%*\r\nexit /b 0\r\n"
		return testkit.WriteExecutable(t, dir, "fake-kander", script)
	}
	script := "#!/bin/sh\nprintf '%s|%s|%s\\n' \"$PWD\" \"$KANDER_START_ORDER\" \"$*\" > '" + strings.ReplaceAll(markerPath, "'", "'\"'\"'") + "'\nexit 0\n"
	return testkit.WriteExecutable(t, dir, "fake-kander", script)
}

func assertSameDir(t *testing.T, got, want string) {
	t.Helper()
	gotInfo, err := os.Stat(strings.TrimSpace(got))
	testassert.NoErr(t, err, "stat got dir %q", got)
	wantInfo, err := os.Stat(want)
	testassert.NoErr(t, err, "stat want dir %q", want)
	testassert.True(t, os.SameFile(gotInfo, wantInfo), "got dir %q != want dir %q", got, want)
}

func TestHostHeartbeatSkipsGitAndProjectInfoAndReportsHostRecord(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: logger})
	testassert.NoErr(t, err)
	defer srv.Close()

	var detailCalls atomic.Int32
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isProjectDetailRequest(r) {
			detailCalls.Add(1)
		}
		srv.Handler().ServeHTTP(w, r)
	}))
	defer hs.Close()

	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
	home := filepath.Join(t.TempDir(), "client")
	id, err := remote.ClientID(home)
	testassert.NoErr(t, err)
	c, err := client.New(hs.URL, id)
	testassert.NoErr(t, err)

	const appOrigin = "https://example.invalid/app.git"
	const legacyOrigin = "https://example.invalid/legacy.git"
	appInfo, err := c.Register(t.Context(), "app", appOrigin)
	testassert.NoErr(t, err)
	_, err = c.Register(t.Context(), "legacy", legacyOrigin)
	testassert.NoErr(t, err)

	appRepo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "app")))
	testkit.RunGit(t, appRepo, "remote", "add", "origin", appOrigin)
	testkit.WriteFile(t, filepath.Join(appRepo, config.OverlayFilename), `{"server":{"url":"`+hs.URL+`"},"project":{"name":"app","id":"`+appInfo.ID+`"}}`)

	legacyRepo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "legacy")))
	testkit.RunGit(t, legacyRepo, "remote", "add", "origin", legacyOrigin)
	testkit.WriteFile(t, filepath.Join(legacyRepo, config.OverlayFilename), `{"server":{"url":"`+hs.URL+`"},"project":{"name":"legacy"}}`)

	otherServerURL := "http://127.0.0.1:1"
	now := time.Now().UTC()
	testkit.WriteJSON(t, filepath.Join(home, remote.HostRecordName), remote.HostRecord{
		Schema: 1,
		Projects: []remote.ProjectRegistration{
			{ServerURL: hs.URL, ProjectID: appInfo.ID, Project: "app", Root: appRepo, RegisteredAt: now},
			{ServerURL: hs.URL, Project: "legacy", Root: legacyRepo, RegisteredAt: now},
			{ServerURL: otherServerURL, ProjectID: api.ProjectID("remote-only"), Project: "remote-only", Root: t.TempDir(), RegisteredAt: now},
		},
		Scan: &remote.HostScan{
			ScannedAt: now,
			Path:      os.Getenv("PATH"),
			Projects: []remote.ProjectScan{
				{
					ServerURL: hs.URL,
					ProjectID: appInfo.ID,
					Project:   "app",
					Agents:    []remote.AgentScan{{Name: "codex"}, {Name: "claude"}},
				},
				{
					ServerURL: hs.URL,
					Project:   "legacy",
					Agents:    []remote.AgentScan{{Name: "agyc"}},
				},
			},
		},
	})

	resetGit, gitCalls := installGitSpy(t)
	agent := newTestHostAgent(home, logger)
	wantLaunchers := agent.liveBackgroundLaunchers(remote.HostRecord{Scan: &remote.HostScan{Path: os.Getenv("PATH")}})

	resetGit()
	detailCalls.Store(0)
	for range 3 {
		res, _, err := agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		testassert.Len(t, res.Host.Projects, 2)
		testassert.Eq(t, res.Host.Projects[0].Project, "app")
		testassert.Eq(t, res.Host.Projects[0].ProjectID, appInfo.ID)
		testassert.DeepEq(t, res.Host.Projects[0].Agents, []string{"claude", "codex"})
		testassert.DeepEq(t, res.Host.Projects[0].Launchers, wantLaunchers)
		testassert.Eq(t, res.Host.Projects[1].Project, "legacy")
		testassert.Eq(t, res.Host.Projects[1].ProjectID, api.ProjectID("legacy"))
		testassert.DeepEq(t, res.Host.Projects[1].Agents, []string{"agyc"})
		testassert.DeepEq(t, res.Host.Projects[1].Launchers, wantLaunchers)
	}
	testassert.Len(t, gitCalls(), 0, "heartbeat invoked git: %v", gitCalls())
	testassert.Eq(t, detailCalls.Load(), 0, "heartbeat queried project detail endpoint")

	record, err := remote.ReadHostRecord(home)
	testassert.NoErr(t, err)
	reg, ok := registrationFor(record, c, appInfo.ID)
	testassert.True(t, ok, "app registration missing")
	testassert.NoErr(t, remote.CheckRegistration(t.Context(), c, reg, home))
	testassert.True(t, len(gitCalls()) > 0, "git spy did not observe CheckRegistration")
	testassert.True(t, detailCalls.Load() > 0, "project detail counter did not observe CheckRegistration")
}

func TestHostHeartbeatDeduplicatesCollidingProjectNamesAndIDs(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: logger})
	testassert.NoErr(t, err)
	defer srv.Close()
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()

	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
	home := filepath.Join(t.TempDir(), "client")
	id, err := remote.ClientID(home)
	testassert.NoErr(t, err)
	c, err := client.New(hs.URL, id)
	testassert.NoErr(t, err)

	origGolf, err := c.Register(t.Context(), "golf", "https://example.invalid/golf-old.git")
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(c.Project(origGolf.ID).Rename(t.Context(), client.NewKey(), api.ProjectRename{ExpectedName: "golf", NewName: "tennis"})))
	newGolf, err := c.Register(t.Context(), "golf", "https://example.invalid/golf-new.git")
	testassert.NoErr(t, err)
	other, err := c.Register(t.Context(), "other", "https://example.invalid/other.git")
	testassert.NoErr(t, err)

	t1 := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	testkit.WriteJSON(t, filepath.Join(home, remote.HostRecordName), remote.HostRecord{
		Schema: 1,
		Projects: []remote.ProjectRegistration{
			{ServerURL: hs.URL, ProjectID: origGolf.ID, Project: "golf", Root: filepath.Join(t.TempDir(), "old-golf"), RegisteredAt: t1},
			{ServerURL: hs.URL, ProjectID: newGolf.ID, Project: "golf", Root: filepath.Join(t.TempDir(), "new-golf"), RegisteredAt: t2},
			{ServerURL: hs.URL, ProjectID: other.ID, Project: "other", Root: filepath.Join(t.TempDir(), "other-old"), RegisteredAt: t1},
			{ServerURL: hs.URL, ProjectID: other.ID, Project: "other", Root: filepath.Join(t.TempDir(), "other-new"), RegisteredAt: t2},
			{ServerURL: hs.URL, ProjectID: "p-00000000000000ff", Project: "bad name!", Root: t.TempDir(), RegisteredAt: t2},
		},
	})

	agent := newTestHostAgent(home, logger)
	res, _, err := agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.Len(t, res.Host.Projects, 2)
	testassert.Eq(t, res.Host.Projects[0].Project, "golf")
	testassert.Eq(t, res.Host.Projects[0].ProjectID, newGolf.ID)
	testassert.Eq(t, res.Host.Projects[1].Project, "other")
	testassert.Eq(t, res.Host.Projects[1].ProjectID, other.ID)
}

func TestHostHeartbeatPrefersRenamedProjectOverStaleNameCollision(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: logger})
	testassert.NoErr(t, err)
	defer srv.Close()
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()

	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
	home := filepath.Join(t.TempDir(), "client")
	id, err := remote.ClientID(home)
	testassert.NoErr(t, err)
	c, err := client.New(hs.URL, id)
	testassert.NoErr(t, err)

	projB, err := c.Register(t.Context(), "foo", "https://example.invalid/foo.git")
	testassert.NoErr(t, err)
	projA, err := c.Register(t.Context(), "golf", "https://example.invalid/golf.git")
	testassert.NoErr(t, err)

	t0 := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Minute)
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(home, hs.URL, projB.ID, "foo", filepath.Join(t.TempDir(), "foo"), t0)))
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(home, hs.URL, projA.ID, "golf", filepath.Join(t.TempDir(), "golf"), t1)))

	testassert.NoErr(t, testassert.ErrOf(c.Project(projA.ID).Rename(t.Context(), client.NewKey(), api.ProjectRename{ExpectedName: "golf", NewName: "tennis"})))
	testassert.NoErr(t, testassert.ErrOf(c.Project(projB.ID).Rename(t.Context(), client.NewKey(), api.ProjectRename{ExpectedName: "foo", NewName: "golf"})))
	updated, err := remote.UpdateProjectName(home, hs.URL, projB.ID, "golf")
	testassert.NoErr(t, err)
	testassert.True(t, updated, "UpdateProjectName did not update B")

	agent := newTestHostAgent(home, logger)
	res, _, err := agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.Len(t, res.Host.Projects, 1)
	testassert.Eq(t, res.Host.Projects[0].ProjectID, projB.ID)
	testassert.Eq(t, res.Host.Projects[0].Project, "golf")
}

func TestHostOrderExecutionValidAndInvalidRegistrations(t *testing.T) {
	setup := func(t *testing.T, localMode bool) (
		hs *httptest.Server,
		home string,
		hostName string,
		c *client.Client,
		projectInfo api.Project,
		repo string,
		taskID string,
		agent *hostAgent,
		resetGit func(),
		gitCalls func() []string,
	) {
		t.Helper()
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: logger})
		testassert.NoErr(t, err)
		t.Cleanup(func() { _ = srv.Close() })
		hs = httptest.NewServer(srv.Handler())
		t.Cleanup(hs.Close)

		t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
		testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
		home = filepath.Join(t.TempDir(), "client")
		clientID, err := remote.ClientID(home)
		testassert.NoErr(t, err)
		hostName, err = remote.HostName(home)
		testassert.NoErr(t, err)
		c, err = client.New(hs.URL, clientID)
		testassert.NoErr(t, err)

		repo = testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "repo")))
		if localMode {
			binding, err := remote.ResolveRepositoryBinding(t.Context(), home, repo, true)
			testassert.NoErr(t, err)
			projectInfo, err = c.RegisterBinding(t.Context(), api.RegisterProject{Name: "app", Local: binding.Local, Mode: "local"})
			testassert.NoErr(t, err)
		} else {
			const origin = "https://example.invalid/app.git"
			testkit.RunGit(t, repo, "remote", "add", "origin", origin)
			projectInfo, err = c.Register(t.Context(), "app", origin)
			testassert.NoErr(t, err)
		}

		testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"`+hs.URL+`"},"project":{"name":"app","id":"`+projectInfo.ID+`"}}`)
		testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(home, hs.URL, projectInfo.ID, "app", repo, time.Now())))
		created, err := c.Project(projectInfo.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
			Type:     "bug",
			Slug:     "sample",
			Title:    "Sample task",
			Language: "en",
		})
		testassert.NoErr(t, err)
		text := strings.ReplaceAll(created.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\nSELF_REVIEW: PASS\n", 1)
		created, err = c.Project(projectInfo.ID).PutDocument(t.Context(), client.NewKey(), created.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: created.Revision}, nil)
		testassert.NoErr(t, err)
		_, err = c.Project(projectInfo.ID).Move(t.Context(), client.NewKey(), created.TaskID, api.Move{State: "todo"}, nil)
		testassert.NoErr(t, err)
		taskID = created.TaskID

		resetGit, gitCalls = installGitSpy(t)
		agent = newTestHostAgent(home, logger)
		return hs, home, hostName, c, projectInfo, repo, taskID, agent, resetGit, gitCalls
	}

	dispatchOrder := func(t *testing.T, hs *httptest.Server, hostName string, c *client.Client, projectID, taskID string, agent *hostAgent, mutateAfterBeat func()) api.StartOrder {
		t.Helper()
		_, _, err := agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		order, err := c.Project(projectID).CreateStartOrder(t.Context(), client.NewKey(), api.NewStartOrder{
			TaskID: taskID,
			Host:   hostName,
		})
		testassert.NoErr(t, err)
		res, hbClient, err := agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		testassert.Len(t, res.Orders, 1)
		testassert.Eq(t, res.Orders[0].ID, order.ID)
		testassert.False(t, agent.takeOrders(t.Context(), agent.log, hbClient, res.Orders), "takeOrders failed")
		testassert.Eq(t, len(agent.queue), 1)
		queued := <-agent.queue
		if mutateAfterBeat != nil {
			mutateAfterBeat()
		}
		agent.run(t.Context(), queued.client, queued.order)
		updated, err := c.Project(projectID).StartOrder(t.Context(), order.ID)
		testassert.NoErr(t, err)
		return updated
	}

	t.Run("valid origin registration executes start order", func(t *testing.T) {
		hs, _, hostName, c, info, repo, taskID, agent, resetGit, gitCalls := setup(t, false)
		marker := filepath.Join(t.TempDir(), "started.txt")
		fakeExe := writeFakeStartExe(t, marker)
		var execCalls atomic.Int32
		agent.o.StartExecutable = func() (string, error) {
			execCalls.Add(1)
			return fakeExe, nil
		}

		resetGit()
		_, _, err := agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		testassert.Len(t, gitCalls(), 0, "heartbeat ran git: %v", gitCalls())

		order := dispatchOrder(t, hs, hostName, c, info.ID, taskID, agent, nil)
		testassert.Eq(t, execCalls.Load(), 1)
		testassert.Eq(t, order.State, api.StartOrderFailed)
		testassert.NotNil(t, order.Reason)
		testassert.Eq(t, order.Reason.Code, "start_without_claim")
		started := testkit.ReadFile(t, marker)
		dir, _, _ := strings.Cut(started, "|")
		assertSameDir(t, dir, repo)
		testassert.Contains(t, started, order.ID)
		testassert.Contains(t, started, taskID)
	})

	invalidCases := []struct {
		name   string
		mutate func(t *testing.T, hs *httptest.Server, c *client.Client, info api.Project, repo string)
	}{
		{
			name: "missing directory",
			mutate: func(t *testing.T, _ *httptest.Server, _ *client.Client, _ api.Project, repo string) {
				testassert.NoErr(t, os.RemoveAll(repo))
			},
		},
		{
			name: "broken project binding",
			mutate: func(t *testing.T, hs *httptest.Server, _ *client.Client, _ api.Project, repo string) {
				testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"`+hs.URL+`"},"project":{"name":"other"}}`)
			},
		},
		{
			name: "renamed project",
			mutate: func(t *testing.T, _ *httptest.Server, c *client.Client, info api.Project, _ string) {
				testassert.NoErr(t, testassert.ErrOf(c.Project(info.ID).Rename(t.Context(), client.NewKey(), api.ProjectRename{ExpectedName: "app", NewName: "renamed-app"})))
			},
		},
		{
			name: "changed origin",
			mutate: func(t *testing.T, _ *httptest.Server, _ *client.Client, _ api.Project, repo string) {
				testkit.RunGit(t, repo, "remote", "set-url", "origin", "https://example.invalid/fork.git")
			},
		},
	}

	for _, tc := range invalidCases {
		t.Run("origin "+tc.name+" fails with registration_invalid before child", func(t *testing.T) {
			hs, _, hostName, c, info, repo, taskID, agent, resetGit, gitCalls := setup(t, false)
			var execCalls atomic.Int32
			agent.o.StartExecutable = func() (string, error) {
				execCalls.Add(1)
				return "/nonexistent-kander", nil
			}

			tc.mutate(t, hs, c, info, repo)
			resetGit()
			res, _, err := agent.beat(t.Context(), hs.URL)
			testassert.NoErr(t, err)
			testassert.Len(t, res.Host.Projects, 1)
			testassert.Len(t, gitCalls(), 0, "heartbeat ran git for invalid registration: %v", gitCalls())

			order := dispatchOrder(t, hs, hostName, c, info.ID, taskID, agent, nil)
			testassert.Eq(t, execCalls.Load(), 0)
			testassert.Eq(t, order.State, api.StartOrderFailed)
			testassert.NotNil(t, order.Reason)
			testassert.Eq(t, order.Reason.Code, "registration_invalid")
		})
	}

	t.Run("changed origin after order accepted still fails before child", func(t *testing.T) {
		hs, _, hostName, c, info, repo, taskID, agent, _, _ := setup(t, false)
		var execCalls atomic.Int32
		agent.o.StartExecutable = func() (string, error) {
			execCalls.Add(1)
			return "/nonexistent-kander", nil
		}

		order := dispatchOrder(t, hs, hostName, c, info.ID, taskID, agent, func() {
			testkit.RunGit(t, repo, "remote", "set-url", "origin", "https://example.invalid/changed-late.git")
		})
		testassert.Eq(t, execCalls.Load(), 0)
		testassert.Eq(t, order.State, api.StartOrderFailed)
		testassert.NotNil(t, order.Reason)
		testassert.Eq(t, order.Reason.Code, "registration_invalid")
	})

	t.Run("local binding executes matching repo and refuses mismatched repo", func(t *testing.T) {
		hs, home, hostName, c, info, repo, taskID, agent, resetGit, gitCalls := setup(t, true)
		marker := filepath.Join(t.TempDir(), "local-started.txt")
		fakeExe := writeFakeStartExe(t, marker)
		var execCalls atomic.Int32
		agent.o.StartExecutable = func() (string, error) {
			execCalls.Add(1)
			return fakeExe, nil
		}

		resetGit()
		_, _, err := agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		testassert.Len(t, gitCalls(), 0, "local heartbeat ran git: %v", gitCalls())

		order := dispatchOrder(t, hs, hostName, c, info.ID, taskID, agent, nil)
		testassert.Eq(t, execCalls.Load(), 1)
		testassert.Eq(t, order.Reason.Code, "start_without_claim")
		started := testkit.ReadFile(t, marker)
		dir, _, _ := strings.Cut(started, "|")
		assertSameDir(t, dir, repo)
		testassert.Contains(t, started, order.ID)
		testassert.Contains(t, started, taskID)

		otherRepo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "other-local")))
		testkit.WriteFile(t, filepath.Join(otherRepo, config.OverlayFilename), `{"server":{"url":"`+hs.URL+`"},"project":{"name":"app","id":"`+info.ID+`"}}`)
		testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(home, hs.URL, info.ID, "app", otherRepo, time.Now().Add(time.Second))))

		execCalls.Store(0)
		resetGit()
		_, _, err = agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		testassert.Len(t, gitCalls(), 0, "mismatched local heartbeat ran git: %v", gitCalls())

		secondOrder := dispatchOrder(t, hs, hostName, c, info.ID, taskID, agent, nil)
		testassert.Eq(t, execCalls.Load(), 0)
		testassert.Eq(t, secondOrder.State, api.StartOrderFailed)
		testassert.NotNil(t, secondOrder.Reason)
		testassert.Eq(t, secondOrder.Reason.Code, "registration_invalid")
	})
}

func TestScheduledStartCheckAndHandoffRecoveryStillValidateRegistration(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: logger})
	testassert.NoErr(t, err)
	defer srv.Close()

	var createOrderCalls, checkFailureCalls, handoffPostCalls atomic.Int32
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/start-orders"):
			createOrderCalls.Add(1)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/check-failure"):
			checkFailureCalls.Add(1)
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/handoff"):
			handoffPostCalls.Add(1)
		}
		srv.Handler().ServeHTTP(w, r)
	}))
	defer hs.Close()

	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
	home := filepath.Join(t.TempDir(), "client")
	id, err := remote.ClientID(home)
	testassert.NoErr(t, err)
	c, err := client.New(hs.URL, id)
	testassert.NoErr(t, err)

	const origin = "https://example.invalid/sched.git"
	info, err := c.Register(t.Context(), "sched", origin)
	testassert.NoErr(t, err)
	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "sched")))
	testkit.RunGit(t, repo, "remote", "add", "origin", origin)
	testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"`+hs.URL+`"},"project":{"name":"sched","id":"`+info.ID+`"}}`)
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(home, hs.URL, info.ID, "sched", repo, time.Now())))

	testkit.RunGit(t, repo, "remote", "set-url", "origin", "https://example.invalid/fork.git")

	var execCalls atomic.Int32
	agent := newTestHostAgent(home, logger)
	agent.o.StartExecutable = func() (string, error) {
		execCalls.Add(1)
		return "/nonexistent-kander", nil
	}

	check := api.StartCheck{
		ProjectID:       info.ID,
		TaskID:          "20261230-sched-task",
		AuthorizationID: "sa-0123456789abcdef",
		Attempt:         1,
	}
	_, err = agent.prepareOrder(t.Context(), c, check)
	var regErr remote.RegistrationError
	testassert.True(t, errors.As(err, &regErr), "expected RegistrationError from prepareOrder, got %v", err)

	agent.takeChecks(t.Context(), c, []api.StartCheck{check})
	agent.wg.Wait()
	testassert.Eq(t, createOrderCalls.Load(), 0)
	testassert.Eq(t, checkFailureCalls.Load(), 1)

	record, err := remote.ReadHostRecord(home)
	testassert.NoErr(t, err)
	reg, ok := registrationFor(record, c, info.ID)
	testassert.True(t, ok, "registration missing")

	for _, finish := range []bool{false, true} {
		err = agent.retryHandoff(t.Context(), handoffJob{
			registration: reg,
			execution:    "x-0123456789abcdef",
			finish:       finish,
		}, record)
		testassert.True(t, errors.As(err, &regErr), "expected RegistrationError from retryHandoff(finish=%v), got %v", finish, err)
	}
	testassert.Eq(t, handoffPostCalls.Load(), 0)
	testassert.Eq(t, execCalls.Load(), 0)
}
