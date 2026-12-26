package remote_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestIntegrationFixtureIgnoresHostileUserGitConfig(t *testing.T) {
	for name, hostile := range map[string]func(t *testing.T, dir string) string{
		"commit signing": func(*testing.T, string) string {
			return "[commit]\n\tgpgsign = true\n[gpg]\n\tprogram = /nonexistent/bogus-gpg\n"
		},
		"global hook and default branch": func(t *testing.T, dir string) string {
			hooks := filepath.Join(dir, "hooks")
			testassert.NoErr(t, os.Mkdir(hooks, 0o700))
			testassert.NoErr(t, os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\nexit 1\n"), 0o700))
			return "[core]\n\thooksPath = " + filepath.ToSlash(hooks) + "\n[init]\n\tdefaultBranch = trunk\n"
		},

		"default ignore file": func(t *testing.T, dir string) string {
			home := filepath.Join(dir, "xdg")
			testassert.NoErr(t, os.MkdirAll(filepath.Join(home, "git"), 0o700))
			testassert.NoErr(t, os.WriteFile(filepath.Join(home, "git", "ignore"), []byte("work.txt\n"), 0o600))
			t.Setenv("XDG_CONFIG_HOME", home)
			return ""
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "hostile.gitconfig")
			testassert.NoErr(t, os.WriteFile(path, []byte(hostile(t, dir)), 0o600))
			t.Setenv("GIT_CONFIG_GLOBAL", path)
			f := newIntegrationFixture(t)
			testassert.False(t, f.base == "" || f.commit == f.base, "the fixture did not commit: base %q, delivery %q", f.base, f.commit)
		})
	}
}

func newLocalIntegrationFixture(t *testing.T, origin bool) *integrationFixture {
	t.Helper()
	t.Setenv(remote.EnvExecutionID, "")
	f := &integrationFixture{t: t, root: t.TempDir()}
	f.isolateGit()
	f.first, f.second = filepath.Join(f.root, "task"), filepath.Join(f.root, "main")
	deliveryGit(t, f.root, "init", "-b", "v2", f.second)
	f.base = commitFile(t, f.second, "work.txt", "base\n", "base")
	commitFile(t, f.second, "untouched.txt", "base\n", "untouched")
	f.base = deliveryGit(t, f.second, "rev-parse", "HEAD")
	if origin {
		f.bare = filepath.Join(f.root, "decoy.git")
		deliveryGit(t, f.root, "clone", "--bare", f.second, f.bare)
		deliveryGit(t, f.second, "remote", "add", "origin", f.bare)
	}
	deliveryGit(t, f.second, "worktree", "add", "-b", "task/local", f.first, f.base)
	f.commit = commitFile(t, f.first, "work.txt", "delivery\n", "delivery")
	home := filepath.Join(shortTempDir(t), "client")
	testassert.NoErr(t, os.MkdirAll(home, 0700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(home, "client-id"), []byte("host-a\n"), 0600))
	binding, err := remote.ResolveRepositoryBinding(t.Context(), home, f.second, true)
	testassert.NoErr(t, err)
	c, err := client.New(localInitService(t), "host-a")
	testassert.NoErr(t, err)
	info, err := c.RegisterBinding(t.Context(), api.RegisterProject{Name: "local-integration", Local: binding.Local, Mode: "local"})
	testassert.NoErr(t, err)
	f.a = &remote.Session{Client: c, Project: c.Project(info.ID), Info: info, ServerURL: c.ServerURL(), Home: home, WorkerStarter: func(string) error { return nil }}
	f.b = f.a
	return f
}

func TestLocalStandaloneIntegrationAndCleanup(t *testing.T) {
	for _, origin := range []bool{false, true} {
		t.Run(map[bool]string{false: "no-origin", true: "decoy-origin"}[origin], func(t *testing.T) {
			f := newLocalIntegrationFixture(t, origin)
			before := ""
			if origin {
				before = deliveryGit(t, f.bare, "for-each-ref", "--format=%(objectname) %(refname)")
			}
			card := f.claimedTask()
			f.credential.Worktree = f.first
			testassert.NoErr(t, f.a.SaveCredential(f.credential))
			testassert.NoErr(t, testassert.ErrOf(f.a.PublishBaseline(t.Context(), f.first, card.TaskID, f.base, f.credential)))
			f.closeReviewPlan(card)
			f.moveIntoReview()
			for _, sha := range []string{f.base, f.commit} {
				ref := "refs/kander/evidence/" + f.a.Info.ID + "/" + card.TaskID + "/g1/" + sha
				testassert.Eq(t, deliveryGit(t, f.second, "rev-parse", ref), sha)
			}
			testassert.NoErr(t, os.WriteFile(filepath.Join(f.second, "untouched.txt"), []byte("user changes\n"), 0600))
			status := deliveryGit(t, f.second, "status", "--porcelain")
			result, err := f.a.Integrate(t.Context(), f.first, f.options("local-deliver"))
			testassert.NoErr(t, err)
			testassert.Eq(t, deliveryGit(t, f.second, "rev-parse", "HEAD"), f.commit)
			testassert.Eq(t, deliveryGit(t, f.second, "status", "--porcelain"), status, "status")
			data, err := os.ReadFile(filepath.Join(f.second, "untouched.txt"))
			testassert.False(t, err != nil || string(data) != "user changes\n", "content %q %v", data, err)
			f.complete(result)
			report := f.a.CleanTaskEvidence(t.Context(), card.TaskID, f.first)
			testassert.False(t, report.Err != nil || len(report.Kept) > 0, "cleanup: %+v", report)
			testassert.Eq(t, deliveryGit(t, f.second, "for-each-ref", "--format=%(refname)", "refs/kander/evidence/"), "")
			testassert.Eq(t, deliveryGit(t, f.second, "for-each-ref", "--format=%(refname)", "refs/heads/kander/"), "")
			testassert.False(t, origin && before != deliveryGit(t, f.bare, "for-each-ref", "--format=%(objectname) %(refname)"), "local lifecycle changed origin refs")
		})
	}
}

func TestLocalIntegrationRetriesTheSameOperationAfterCheckoutObstruction(t *testing.T) {
	f := newLocalIntegrationFixture(t, false)
	f.closeReviewPlan(f.claimedTask())
	f.credential.Worktree = f.first
	testassert.NoErr(t, f.a.SaveCredential(f.credential))
	f.moveIntoReview()
	file := filepath.Join(f.second, "work.txt")
	testassert.NoErr(t, os.WriteFile(file, []byte("user changes\n"), 0600))
	index := deliveryGit(t, f.second, "ls-files", "--stage")
	opts := f.options("retry-local-obstruction")
	_, err := f.a.Integrate(t.Context(), f.first, opts)
	code, message := command.Describe(err)
	testassert.False(t, code != "integration_target_checkout_blocked" || !strings.Contains(message, remote.ProjectDir(f.second)), "refusal: %s %s (%v)", code, message, err)
	testassert.Eq(t, deliveryGit(t, f.second, "rev-parse", "HEAD"), f.base)
	testassert.Eq(t, deliveryGit(t, f.second, "ls-files", "--stage"), index, "index changed")
	data, err := os.ReadFile(file)
	testassert.False(t, err != nil || string(data) != "user changes\n", "content %q %v", data, err)
	testassert.
		NoErr(t, os.WriteFile(file, []byte("base\n"), 0600))
	result, err := f.a.Integrate(t.Context(), f.first, opts)
	testassert.False(t, err != nil || result.Phase != "integrated", "retry %+v %v", result, err)
}

type integrationChildInput struct {
	Server, Home, Client, Dir, Result string
	Info                              api.Project
	Options                           remote.IntegrationOptions
}

func TestIntegrationChildHelper(t *testing.T) {
	path := os.Getenv("KANDER_TEST_INTEGRATION_CHILD")
	if path == "" {
		return
	}
	data := []byte(testkit.ReadFile(t, path))
	input := testkit.UnmarshalJSON[integrationChildInput](t, data)
	cl, err := client.New(input.Server, input.Client)
	testassert.NoErr(t, err)
	cl.Retries = 0
	session := &remote.Session{Client: cl, Project: cl.Project(input.Info.ID), Info: input.Info, ServerURL: input.Server, Home: input.Home, WorkerStarter: func(string) error { return nil }}
	value, err := session.Integrate(t.Context(), input.Dir, input.Options)
	testassert.NoErr(t, err)
	data, err = json.Marshal(value)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(input.Result, data, 0600))
}
func TestIntegrationNewProcessRotatesOwnedTargetBeforeResuming(t *testing.T) {
	f := newIntegrationFixture(t)
	var hidden atomic.Bool
	hidden.Store(true)
	f.intercept = integrationDropAction(t, "pushing", &hidden)
	input := integrationChildInput{Server: f.a.ServerURL, Home: f.a.Home, Client: f.a.Client.ClientID(), Info: f.a.Info, Dir: f.first, Options: f.options("new-process-recovery"), Result: filepath.Join(f.root, "child-result.json")}
	data, err := json.Marshal(input)
	testassert.NoErr(t, err)
	file := filepath.Join(f.root, "child-input.json")
	testassert.NoErr(t, os.WriteFile(file, data, 0600))
	run := func() ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestIntegrationChildHelper$", "-test.count=1")
		cmd.Env = append(os.Environ(), "KANDER_TEST_INTEGRATION_CHILD="+file)
		return cmd.CombinedOutput()
	}
	output, err := run()
	testassert.False(t, err == nil, "first process should see hidden response: %s", output)
	before, err := f.b.Project.Integration(t.Context(), api.IntegrationID(input.Options.TargetRef))
	testassert.False(t, err != nil || before.Phase != "pushing", "durable first intent: %+v %v", before, err)
	got := deliveryGit(t, f.second, "ls-remote", "--refs", "origin", "refs/heads/v2")
	testassert.True(t, strings.HasPrefix(got, f.base+"\t"), "uncertain intent already changed target")
	hidden.Store(false)
	if output, err := run(); err != nil {
		t.Fatalf("successor process: %s %v", output, err)
	}
	data, err = os.ReadFile(input.Result)
	testassert.NoErr(t, err)
	result := testkit.UnmarshalJSON[api.Integration](t, data)
	testassert.False(t, result.Phase != "integrated" || result.Generation != before.Generation+1 || result.Request.ActorExecutionID != before.Request.ActorExecutionID, "new process borrowed a target execution: %+v", result)
	old, err := f.b.Project.IntegrationExecution(t.Context(), before.ID, before.Request.ExecutionID)
	testassert.False(t, err != nil || old.Phase != "uncertain" || old.Status != api.ClaimReleased, "old push authority was not audited and released: %+v %v", old, err)
}
