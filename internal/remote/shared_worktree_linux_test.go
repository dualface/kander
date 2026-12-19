package remote_test

import (
	"crypto/ed25519"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/handoffproof"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

type sharedFixture struct {
	*integrationFixture
	a, b *remote.SharedHost
	key  ed25519.PrivateKey
}

func newSharedFixture(t *testing.T, local bool) *sharedFixture {
	t.Helper()
	f := newIntegrationGitFixture(t)
	if local {
		testassert.NoErr(t, os.WriteFile(filepath.Join(f.a.Home, "client-id"), []byte(f.a.Client.ClientID()+"\n"), 0600))
		binding, err := remote.ResolveRepositoryBinding(t.Context(), f.a.Home, f.second, true)
		testassert.NoErr(t, err)
		info, err := f.a.Client.RegisterBinding(t.Context(), api.RegisterProject{Name: "shared-local", Local: binding.Local, Mode: "local"})
		testassert.NoErr(t, err)
		for _, s := range []*remote.Session{f.a, f.b} {
			s.Info, s.Project = info, s.Client.Project(info.ID)
		}
	}
	provision := func(s *remote.Session) (*remote.SharedHost, ed25519.PrivateKey) {
		t.Helper()
		public, private, err := ed25519.GenerateKey(nil)
		testassert.NoErr(t, err)
		path := handoffproof.PublicKeyPath(filepath.Join(f.root, "server"), s.Info.ID, s.Client.ClientID())
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0700))
		testassert.NoErr(t, os.WriteFile(path, public, 0600))
		return remote.NewSharedHost(s, private), private
	}
	a, key := provision(f.a)
	b, _ := provision(f.b)
	return &sharedFixture{integrationFixture: f, a: a, b: b, key: key}
}

func sharedCards(t *testing.T, s *remote.SharedHost) (cards [3]api.Task, auth string) {
	t.Helper()
	ctx := t.Context()
	var bindings []board.AuthorizedCardBinding
	for i := 2; i >= 0; i-- {
		slug := []string{"head", "middle", "tail"}[i]
		task, err := s.Project.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: slug, Title: "Shared " + slug, Language: "en", Difficulty: "routine", Risk: "low", Scale: "S"})
		testassert.NoErr(t, err)
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		extra := "- INTEGRATION_TARGET: v2\n"
		if i < 2 {
			extra += "- HANDOFF_TO: " + cards[i+1].TaskID + "\n"
		}
		text = strings.Replace(text, "- TASK_BRANCH:", extra+"- TASK_BRANCH:", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: pass\n", 1)
		task, err = s.Project.PutDocument(ctx, "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
		testassert.NoErr(t, err)
		cards[i], err = s.Project.Move(ctx, "", task.TaskID, api.Move{State: "todo"}, nil)
		testassert.NoErr(t, err)
	}
	for _, c := range cards {
		bindings = append(bindings, board.AuthorizedCardBinding{TaskID: c.TaskID, ContractDigest: board.ContractDigest(c.Text), IntegrationTarget: "v2"})
	}
	a, err := s.Client.Project(s.Info.ID).CreateStartAuthorization(ctx, "", api.NewStartAuthorization{Scope: board.AuthorizationScopeChain, Source: board.AuthorizationSourceUser, DecisionRef: "test-authorization", Cards: bindings})
	testassert.NoErr(t, err)
	return cards, a.ID
}

func sharedStage() board.HandoffStage {
	return board.HandoffStage{Acceptance: "Tests passed", KnownIssues: "None", Interfaces: "Use the shared module"}
}

func writerInvocation(t *testing.T, mode string) process.ProcessInvocation {
	t.Helper()
	path, err := os.Executable()
	testassert.NoErr(t, err)
	return process.ProcessInvocation{Argv: []string{path, "-test.run=^TestSharedWorktreeChild$"}, Env: map[string]string{"KANDER_TEST_SHARED_WRITER": mode}}
}

func TestSharedWorktreeChild(t *testing.T) {
	mode := os.Getenv("KANDER_TEST_SHARED_WRITER")
	switch mode {
	case "":
		return
	case "crash":
		testassert.NoErr(t, os.WriteFile("head.txt", []byte("edited by writer"), 0600))
		testassert.NoErr(t, os.WriteFile("user.txt", []byte("untracked by writer"), 0600))
		os.Exit(12)
	case "middle":
		for path, want := range map[string]string{"head.txt": "edited by writer", "user.txt": "untracked by writer"} {
			data, err := os.ReadFile(path)
			testassert.NoErr(t, err)
			testassert.Eq(t, string(data), want)
		}
		deliveryGit(t, ".", "add", "head.txt", "user.txt")
	case "host-death":
		inv := writerInvocation(t, "host-descendant")
		cmd := exec.Command(inv.Argv[0], inv.Argv[1:]...)
		cmd.Env = append(os.Environ(), "KANDER_TEST_SHARED_WRITER=host-descendant")
		testassert.NoErr(t, cmd.Run())
		return
	case "host-descendant":
		testassert.NoErr(t, os.WriteFile("host-death.txt", []byte("orphan"), 0600))
		deadline := time.Now().Add(90 * time.Second)
		for {
			if _, err := os.Stat(os.Getenv("KANDER_TEST_HOST_RELEASE")); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("descendant wait timed out")
			}
			time.Sleep(50 * time.Millisecond)
		}
		testassert.NoErr(t, os.WriteFile("host-death.txt", []byte("late write"), 0600))
		return
	case "parent":
		inv := writerInvocation(t, "descendant")
		cmd := exec.Command(inv.Argv[0], inv.Argv[1:]...)
		cmd.Env = append(os.Environ(), "KANDER_TEST_SHARED_WRITER=descendant")
		testassert.NoErr(t, cmd.Start())
		testassert.NoErr(t, cmd.Process.Release())
		return
	case "descendant":
		dir := os.Getenv("KANDER_TEST_SHARED_SIGNAL")
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "ready"), nil, 0600))
		deadline := time.Now().Add(30 * time.Second)
		for {
			if _, err := os.Stat(filepath.Join(dir, "go")); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("writer wait timed out")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	commitFile(t, ".", mode+".txt", mode+"\n", "Write "+mode)
}

func startShared(t *testing.T, s *remote.SharedHost, main, task string, opts remote.SharedStart) remote.SharedExecution {
	t.Helper()
	run, err := s.ClaimSharedWorktree(t.Context(), main, task, opts)
	testassert.NoErr(t, err)
	return run
}

func TestSharedWorktreeChain(t *testing.T) {
	for _, local := range []bool{true, false} {
		t.Run(map[bool]string{true: "local", false: "origin"}[local], func(t *testing.T) {
			ctx := t.Context()
			f := newSharedFixture(t, local)
			s := f.a
			main := f.second
			cards, auth := sharedCards(t, s)
			opts := remote.SharedStart{Owner: "codex"}
			_, err := s.ClaimSharedWorktree(ctx, main, cards[2].TaskID, opts)
			testassert.Err(t, err)
			start := startShared(t, s, main, cards[0].TaskID, opts)
			base := start.Base
			seen := map[string]bool{}
			var old []remote.Credential
			var first os.FileInfo
			for i, card := range cards {
				if i > 0 {
					opts = remote.SharedStart{Owner: "codex", Launcher: "foreground", Start: api.StartInput{Session: "codex session-" + card.TaskID, Window: "foreground:task"}, AuthorizationID: auth}
					start = startShared(t, s, main, card.TaskID, opts)
				}
				testassert.False(t, seen[start.ExecutionID])
				seen[start.ExecutionID] = true
				testassert.Eq(t, start.Base, base)
				testassert.Eq(t, deliveryGit(t, start.Path, "rev-parse", "HEAD"), base)
				testassert.Eq(t, start.Branch, api.ExecutionBranch(s.Info.ID, cards[0].TaskID, 1))
				testassert.Eq(t, start.Path, filepath.Join(main, "worktrees", cards[0].TaskID, "g1"))
				info, err := os.Stat(start.Path)
				testassert.NoErr(t, err)
				if i == 0 {
					first = info
				} else {
					testassert.True(t, os.SameFile(first, info))
				}
				c, ok, err := s.Credential(card.TaskID)
				testassert.NoErr(t, err)
				testassert.True(t, ok && c.Generation == start.Generation && c.ExecutionID == start.ExecutionID)
				for _, prev := range old {
					testassert.True(t, prev.Token != c.Token)
					_, err = s.Project.Renew(ctx, prev.TaskID, *prev.Claim())
					testassert.Err(t, err)
					_, err = s.Project.PutDocument(ctx, "", prev.TaskID, api.Document{Path: "late.md", Text: "stale", ExpectedRevision: 1}, prev.Claim())
					testassert.Err(t, err)
					report := s.ReclaimTaskWorktrees(ctx, prev.TaskID, remote.TaskWorktreeOptions{Checkout: main})
					testassert.Eq(t, len(report.Removed), 0)
				}
				old = append(old, c)
				if i == 2 {
					break
				}
				_, err = s.SubmitHandoff(ctx, start, sharedStage())
				testassert.True(t, api.IsCode(err, api.CodeStopWriteRequired), "%v", err)
				_, err = s.RunSharedWriter(ctx, start, "", writerInvocation(t, card.TaskID))
				testassert.NoErr(t, err)
				base = deliveryGit(t, start.Path, "rev-parse", "HEAD")
				result, err := s.SubmitHandoff(ctx, start, sharedStage())
				testassert.NoErr(t, err)
				testassert.True(t, result.Intent != nil && result.Intent.Status == board.IntentPending)
				testassert.Eq(t, result.Record.Stage, sharedStage())
				testassert.Eq(t, result.Record.HandoffCommit, base)
				testassert.Eq(t, result.Record.HeadBaseCommit, old[0].BaseCommit)
				testassert.NoErr(t, remote.RemoveCredential(s.Home, c))
				if !local {
					f.restartServer(0)
				}
				again, err := s.SubmitHandoff(ctx, start, sharedStage())
				testassert.NoErr(t, err)
				testassert.True(t, again.Replayed && again.Intent != nil && again.Intent.DedupeKey == result.Intent.DedupeKey)
				_, err = s.RunSharedWriter(ctx, start, "", writerInvocation(t, "stale"))
				testassert.Err(t, err)
				_, err = s.ClaimSharedWorktree(ctx, main, cards[i+1].TaskID, opts)
				testassert.Err(t, err)
				stop, err := s.ConfirmSharedStop(ctx, main, cards[i+1].TaskID)
				testassert.NoErr(t, err)
				testassert.Eq(t, stop.Confirmation.HandoffCommit, base)
			}
			testassert.Eq(t, len(seen), 3)
			testassert.False(t, strings.Contains(deliveryGit(t, main, "worktree", "list", "--porcelain"), cards[2].TaskID))
			_, err = s.RunSharedWriter(ctx, start, "", writerInvocation(t, "tail"))
			testassert.NoErr(t, err)
		})
	}
}

func TestSharedWorktreeLateDescendant(t *testing.T) {
	f := newSharedFixture(t, false)
	cards, _ := sharedCards(t, f.a)
	run := startShared(t, f.a, f.first, cards[0].TaskID, remote.SharedStart{Owner: "codex"})
	dir := t.TempDir()
	t.Setenv("KANDER_TEST_SHARED_SIGNAL", dir)
	ctx := t.Context()
	var writerErr error
	var wg sync.WaitGroup
	inv := writerInvocation(t, "parent")
	wg.Go(func() { _, writerErr = f.a.RunSharedWriter(ctx, run, "", inv) })
	release := sync.OnceFunc(func() { testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "go"), nil, 0600)); wg.Wait() })
	defer release()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("grandchild never reached barrier")
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, err := f.a.SubmitHandoff(ctx, run, sharedStage())
	testassert.True(t, api.IsCode(err, api.CodeStopWriteRequired), "%v", err)
	_, err = f.a.ClaimSharedWorktree(ctx, f.first, cards[1].TaskID, remote.SharedStart{Owner: "codex"})
	testassert.Err(t, err)
	release()
	testassert.NoErr(t, writerErr)
	result, err := f.a.SubmitHandoff(ctx, run, sharedStage())
	testassert.NoErr(t, err)
	testassert.Eq(t, result.Record.HandoffCommit, deliveryGit(t, run.Path, "rev-parse", "HEAD"))
	_, err = os.Stat(filepath.Join(run.Path, "descendant.txt"))
	testassert.NoErr(t, err)
}
