package remote_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/handoffproof"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

var errLostReply = errors.New("connection dropped")

type interruptedShared struct {
	remote.ProjectService
	drop string
}

func (i *interruptedShared) Claim(ctx context.Context, key, task string, req api.ClaimRequest) (api.ClaimGrant, error) {
	grant, err := i.ProjectService.Claim(ctx, key, task, req)
	if i.drop == "claim" && err == nil {
		return api.ClaimGrant{}, errLostReply
	}
	return grant, err
}

func (i *interruptedShared) Execution(ctx context.Context, key, task string, req api.ExecutionUpdate, claim client.Claim) (api.Task, error) {
	card, err := i.ProjectService.Execution(ctx, key, task, req, claim)
	if i.drop == "host-exit" && req.Action == api.ExecutionConfirm && err == nil {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, e := os.Stat(os.Getenv("KANDER_TEST_HOST_FILE")); e == nil {
				os.Exit(21)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if i.drop == req.Action && err == nil {
		return api.Task{}, errLostReply
	}
	return card, err
}

func (i *interruptedShared) CommitHandoff(ctx context.Context, key, task string, req api.HandoffCommitRequest, claim client.Claim) (api.HandoffCommitResult, error) {
	if i.drop == "before" {
		return api.HandoffCommitResult{}, errLostReply
	}
	rec, err := i.ProjectService.CommitHandoff(ctx, key, task, req, claim)
	if i.drop == "after" && err == nil {
		return api.HandoffCommitResult{}, errLostReply
	}
	return rec, err
}

func (i *interruptedShared) ConfirmHandoffStopWriteWithToken(ctx context.Context, key, task string, req api.HandoffStopWriteRequest, token string) (api.HandoffStopWriteResult, error) {
	out, err := i.ProjectService.ConfirmHandoffStopWriteWithToken(ctx, key, task, req, token)
	if i.drop == "stop" && err == nil {
		return api.HandoffStopWriteResult{}, errLostReply
	}
	return out, err
}

func TestSharedWorktreeRestart(t *testing.T) {
	ctx := t.Context()
	f := newSharedFixture(t, false)
	s := f.a
	cards, auth := sharedCards(t, s)
	opts := remote.SharedStart{Owner: "codex", Launcher: "foreground", Start: api.StartInput{Session: "codex retained", Window: "foreground:head"}}
	run := startShared(t, s, f.first, cards[0].TaskID, opts)
	hook := &interruptedShared{ProjectService: s.Project}
	s.Project = hook
	_, err := s.RunSharedWriter(ctx, run, "", writerInvocation(t, "head"))
	testassert.NoErr(t, err)
	for _, point := range []string{"before", "after"} {
		hook.drop = point
		if point == "before" {
			_, err = s.SubmitHandoff(ctx, run, sharedStage())
		} else {
			_, err = s.RecoverHandoff(ctx, run.TaskID)
		}
		testassert.True(t, errors.Is(err, errLostReply), "%v", err)
		f.restartServer(0)
	}
	c, ok, err := s.Credential(run.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, ok)
	testassert.NoErr(t, remote.RemoveCredential(s.Home, c))
	result, err := s.RecoverHandoff(ctx, run.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, result.Replayed && result.Intent != nil && result.Intent.Status == board.IntentPending)
	testassert.Eq(t, result.StopWriteToken, "")
	retained, err := s.Retained(result.Task)
	testassert.NoErr(t, err)
	testassert.Eq(t, retained.Window, opts.Start.Window)
	testassert.Eq(t, retained.Session, opts.Start.Session)
	testassert.Eq(t, retained.Worktree, run.Path)
	_, err = s.RetainedForDismiss(result.Task)
	testassert.Err(t, err)
	next := cards[1].TaskID
	hook.drop = "stop"
	_, err = s.ConfirmSharedStop(ctx, f.first, next)
	testassert.True(t, errors.Is(err, errLostReply), "%v", err)
	f.restartServer(0)
	hook.drop = ""
	stop, err := s.ConfirmSharedStop(ctx, f.first, next)
	testassert.NoErr(t, err)
	testassert.Eq(t, stop.Record.HandoffCommit, result.Record.HandoffCommit)
	testassert.True(t, stop.Record.SameCore(result.Record))
	hook.drop = "claim"
	_, err = s.ClaimSharedWorktree(ctx, f.first, next, remote.SharedStart{Owner: "codex", AuthorizationID: auth})
	testassert.True(t, errors.Is(err, errLostReply), "%v", err)
	f.restartServer(0)
	status, err := s.InspectSharedWorktree(ctx, next)
	testassert.NoErr(t, err)
	_, err = s.RecoverSharedWorktree(ctx, next, run.ExecutionID)
	testassert.Err(t, err)
	hook.drop = api.ExecutionWorkspace
	_, err = s.RecoverSharedWorktree(ctx, next, status.ExecutionID)
	testassert.True(t, errors.Is(err, errLostReply), "%v", err)
	f.restartServer(0)
	hook.drop = ""
	middle, err := s.RecoverSharedWorktree(ctx, next, status.ExecutionID)
	testassert.NoErr(t, err)
	testassert.Eq(t, middle.Path, run.Path)
	testassert.Eq(t, middle.Base, result.Record.HandoffCommit)
	testassert.Eq(t, middle.ExecutionID, status.ExecutionID)
	failed, err := s.RunSharedWriter(ctx, middle, "", process.ProcessInvocation{Argv: []string{filepath.Join(t.TempDir(), "missing")}})
	testassert.Err(t, err)
	testassert.Eq(t, failed, "")
	hook.drop = api.ExecutionConfirm
	first, err := s.RunSharedWriter(ctx, middle, "", writerInvocation(t, "crash"))
	testassert.True(t, errors.Is(err, errLostReply) && first != "", "%v", err)
	f.restartServer(0)
	hook.drop = ""
	recovered, err := s.RecoverSharedWorktree(ctx, next, middle.ExecutionID)
	testassert.NoErr(t, err)
	testassert.Eq(t, recovered, middle)
	_, err = s.SubmitHandoff(ctx, middle, sharedStage())
	testassert.Err(t, err)
	gitDir := deliveryGit(t, middle.Path, "rev-parse", "--absolute-git-dir")
	marker := filepath.Join(gitDir, "MERGE_HEAD")
	testassert.NoErr(t, os.WriteFile(marker, []byte(middle.Base+"\n"), 0600))
	_, err = s.RunSharedWriter(ctx, middle, first, writerInvocation(t, "middle"))
	testassert.Err(t, err)
	testassert.NoErr(t, os.Remove(marker))
	_, err = s.RunSharedWriter(ctx, middle, "", writerInvocation(t, "duplicate"))
	testassert.Err(t, err)
	second, err := s.RunSharedWriter(ctx, middle, first, writerInvocation(t, "middle"))
	testassert.NoErr(t, err)
	testassert.True(t, first != second)
	_, err = s.RunSharedWriter(ctx, middle, first, writerInvocation(t, "duplicate"))
	testassert.Err(t, err)
	result2, err := s.SubmitHandoff(ctx, middle, sharedStage())
	testassert.NoErr(t, err)
	testassert.Eq(t, result2.Record.FromGeneration, middle.Generation)
	testassert.Eq(t, result2.Record.FromExecutionID, middle.ExecutionID)
}

func preparedShared(t *testing.T, f *sharedFixture) (remote.SharedExecution, string) {
	t.Helper()
	cards, _ := sharedCards(t, f.a)
	run := startShared(t, f.a, f.second, cards[0].TaskID, remote.SharedStart{Owner: "codex"})
	_, err := f.a.RunSharedWriter(t.Context(), run, "", writerInvocation(t, "first"))
	testassert.NoErr(t, err)
	return run, cards[1].TaskID
}

func TestSharedWorktreeGuards(t *testing.T) {
	ctx := t.Context()
	f := newSharedFixture(t, false)
	run, next := preparedShared(t, f)
	s, main := f.a, f.second
	_, err := s.SubmitHandoff(ctx, run, board.HandoffStage{Acceptance: "test"})
	testassert.Err(t, err)
	untracked := filepath.Join(run.Path, "untracked")
	testassert.NoErr(t, os.WriteFile(untracked, []byte("do not discard"), 0600))
	_, err = s.SubmitHandoff(ctx, run, sharedStage())
	testassert.Err(t, err)
	testassert.NoErr(t, os.Remove(untracked))
	gitDir := deliveryGit(t, run.Path, "rev-parse", "--absolute-git-dir")
	marker := filepath.Join(gitDir, "MERGE_HEAD")
	testassert.NoErr(t, os.WriteFile(marker, []byte(run.Base+"\n"), 0600))
	_, err = s.SubmitHandoff(ctx, run, sharedStage())
	testassert.Err(t, err)
	testassert.NoErr(t, os.Remove(marker))
	result, err := s.SubmitHandoff(ctx, run, sharedStage())
	testassert.NoErr(t, err)
	_, err = s.ConfirmSharedStop(ctx, f.first, next)
	testassert.Err(t, err)
	root, err := s.LocalDataRoot()
	testassert.NoErr(t, err)
	record := filepath.Join(root, "shared-worktrees", run.TaskID, run.TaskID+".json")
	testassert.NoErr(t, os.Rename(record, record+".save"))
	_, err = s.ConfirmSharedStop(ctx, main, next)
	testassert.Err(t, err)
	testassert.NoErr(t, os.Rename(record+".save", record))
	_, err = s.ConfirmSharedStop(ctx, main, next)
	testassert.NoErr(t, err)
	refuse := func() {
		t.Helper()
		_, err := s.ClaimSharedWorktree(ctx, main, next, remote.SharedStart{Owner: "codex"})
		testassert.Err(t, err)
		card, err := s.Project.Show(ctx, next)
		testassert.NoErr(t, err)
		testassert.Eq(t, card.State, "todo")
	}
	proof, ok, err := remote.ReadHandoffStopWriteProof(s.Home, s.ServerURL, s.Info.ID, run.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, ok)
	testassert.NoErr(t, remote.RemoveHandoffStopWriteProof(s.Home, s.ServerURL, s.Info.ID, run.TaskID))
	refuse()
	testassert.NoErr(t, remote.WriteHandoffStopWriteProof(s.Home, proof))
	deliveryGit(t, main, "worktree", "lock", run.Path)
	refuse()
	deliveryGit(t, main, "worktree", "unlock", run.Path)
	deliveryGit(t, run.Path, "switch", "--detach")
	refuse()
	deliveryGit(t, run.Path, "switch", run.Branch)
	deliveryGit(t, run.Path, "update-index", "--assume-unchanged", "first.txt")
	refuse()
	deliveryGit(t, run.Path, "update-index", "--no-assume-unchanged", "first.txt")
	testassert.NoErr(t, os.WriteFile(untracked, []byte("preserve"), 0600))
	refuse()
	report := s.CollectGarbage(ctx, remote.GCOptions{Checkout: main, Now: time.Now().Add(1000 * time.Hour)})
	testassert.Eq(t, len(report.Errors), 0, "%v", report.Errors)
	testassert.Eq(t, len(s.ReclaimTaskWorktrees(ctx, run.TaskID, remote.TaskWorktreeOptions{Checkout: main}).Removed), 0)
	data, err := os.ReadFile(untracked)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), "preserve")
	testassert.Eq(t, deliveryGit(t, main, "rev-parse", run.Branch), result.Record.HandoffCommit)
	testassert.NoErr(t, os.Remove(untracked))
	commitFile(t, run.Path, "post.txt", "user change", "Unexpected user commit")
	refuse()
	testassert.Eq(t, deliveryGit(t, run.Path, "show", "HEAD:post.txt"), "user change")
}

func TestSharedWorktreeConcurrentClaim(t *testing.T) {
	ctx := t.Context()
	f := newSharedFixture(t, false)
	run, next := preparedShared(t, f)
	s, main := f.a, f.second
	_, err := s.SubmitHandoff(ctx, run, sharedStage())
	testassert.NoErr(t, err)
	_, err = s.ConfirmSharedStop(ctx, main, next)
	testassert.NoErr(t, err)
	f.advanceClock(31 * time.Minute)
	_, err = s.ClaimSharedWorktree(ctx, main, next, remote.SharedStart{Owner: "codex"})
	testassert.True(t, api.IsCode(err, api.CodeStopWriteExpired), "%v", err)
	_, err = s.ConfirmSharedStop(ctx, main, next)
	testassert.NoErr(t, err)
	var wins []remote.SharedExecution
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			exe, err := s.ClaimSharedWorktree(ctx, main, next, remote.SharedStart{Owner: "codex"})
			if err == nil {
				mu.Lock()
				defer mu.Unlock()
				wins = append(wins, exe)
			}
		})
	}
	wg.Wait()
	testassert.Eq(t, len(wins), 1)
	card, err := s.Project.Show(ctx, next)
	testassert.NoErr(t, err)
	testassert.Eq(t, card.Claim.ExecutionID, wins[0].ExecutionID)
	c, ok, err := s.Credential(next)
	testassert.NoErr(t, err)
	testassert.True(t, ok)
	_, err = s.Project.Execution(ctx, "", next, api.ExecutionUpdate{Action: api.ExecutionWorkspace, ExpectedRevision: card.Revision, Branch: api.ExecutionBranch(s.Info.ID, next, c.Generation)}, *c.Claim())
	testassert.Err(t, err)
	_, err = s.Project.Execution(ctx, "", next, api.ExecutionUpdate{Action: api.ExecutionRollback}, *c.Claim())
	testassert.Err(t, err)
	_, err = s.Project.Takeover(ctx, "", next, api.ClaimRequest{ClientID: s.Client.ClientID(), ExecutionID: remote.NewExecutionID(), Owner: "codex", Decision: "retry", ExpectedRevision: card.Revision, ExpectedGeneration: c.Generation})
	testassert.Err(t, err)
	_, err = s.PrepareWorktree(ctx, main, wins[0].Base, c)
	testassert.Err(t, err)
	stale := wins[0]
	stale.Generation++
	_, err = s.RunSharedWriter(ctx, stale, "", writerInvocation(t, "stale"))
	testassert.Err(t, err)
}

func TestSharedWorktreeRebuild(t *testing.T) {
	for _, local := range []bool{true, false} {
		t.Run(map[bool]string{true: "local", false: "origin"}[local], func(t *testing.T) {
			ctx := t.Context()
			f := newSharedFixture(t, local)
			run, next := preparedShared(t, f)
			result, err := f.a.SubmitHandoff(ctx, run, sharedStage())
			testassert.NoErr(t, err)
			opts := remote.SharedStart{Owner: "codex"}
			_, err = f.b.ClaimSharedWorktree(ctx, f.first, next, opts)
			testassert.Err(t, err)
			opts.Rebuild = &api.WorktreeRebuild{PreviousClientID: f.a.Client.ClientID(), Decision: "operator decision"}
			_, err = f.b.ClaimSharedWorktree(ctx, f.first, next, opts)
			testassert.Err(t, err)
			opts.Rebuild.Isolation = "old client isolated"
			_, err = f.a.ClaimSharedWorktree(ctx, f.second, next, opts)
			testassert.Err(t, err)
			if local {
				return
			}
			rebuilt := startShared(t, f.b, f.first, next, opts)
			testassert.Eq(t, rebuilt.Branch, run.Branch)
			testassert.Eq(t, rebuilt.Base, result.Record.HandoffCommit)
			testassert.True(t, rebuilt.Path != run.Path)
			_, err = f.a.ConfirmSharedStop(ctx, f.second, next)
			testassert.Err(t, err)
			_, err = f.b.RunSharedWriter(ctx, rebuilt, "", writerInvocation(t, "rebuilt"))
			testassert.NoErr(t, err)
			_, err = f.b.SubmitHandoff(ctx, rebuilt, sharedStage())
			testassert.NoErr(t, err)
			testassert.Eq(t, deliveryGit(t, run.Path, "rev-parse", "HEAD"), result.Record.HandoffCommit)
		})
	}
}

type sharedHostInput struct {
	Server, Client, Home string
	Info                 api.Project
	Run                  remote.SharedExecution
}

func TestSharedWorktreeHostExit(t *testing.T) {
	ctx := t.Context()
	if data := os.Getenv("KANDER_TEST_SHARED_HOST"); data != "" {
		var in sharedHostInput
		testassert.NoErr(t, json.Unmarshal([]byte(data), &in))
		cl, err := client.New(in.Server, in.Client)
		testassert.NoErr(t, err)
		s := &remote.Session{Client: cl, Project: &interruptedShared{ProjectService: cl.Project(in.Info.ID), drop: "host-exit"}, Info: in.Info, Home: in.Home, ServerURL: in.Server}
		key := make(ed25519.PrivateKey, ed25519.PrivateKeySize)
		_, err = io.ReadFull(os.Stdin, key)
		testassert.NoErr(t, err)
		_, err = remote.NewSharedHost(s, key).RunSharedWriter(ctx, in.Run, "", writerInvocation(t, "host-death"))
		t.Fatalf("host did not exit: %v", err)
	}
	f := newSharedFixture(t, false)
	s := f.a
	cards, _ := sharedCards(t, s)
	run := startShared(t, s, f.first, cards[0].TaskID, remote.SharedStart{Owner: "codex"})
	in, err := json.Marshal(sharedHostInput{s.ServerURL, s.Client.ClientID(), s.Home, s.Info, run})
	testassert.NoErr(t, err)
	path, err := os.Executable()
	testassert.NoErr(t, err)
	cmd := exec.CommandContext(ctx, path, "-test.run=^TestSharedWorktreeHostExit$")
	file := filepath.Join(run.Path, "host-death.txt")
	release := filepath.Join(t.TempDir(), "release")
	defer func() { _ = os.WriteFile(release, nil, 0600) }()
	cmd.Stdin = bytes.NewReader(f.key)
	cmd.Env = append(os.Environ(), "KANDER_TEST_SHARED_HOST="+string(in), "KANDER_TEST_HOST_FILE="+file, "KANDER_TEST_HOST_RELEASE="+release)
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	var exit *exec.ExitError
	testassert.True(t, errors.As(err, &exit) && exit.ExitCode() == 21, "%v", err)
	time.Sleep(31 * time.Second)
	_, err = s.RecoverSharedWorktree(ctx, run.TaskID, run.ExecutionID)
	testassert.True(t, api.IsCode(err, api.CodeStopWriteRequired), "%v", err)
	_, err = s.SubmitHandoff(ctx, run, sharedStage())
	testassert.True(t, api.IsCode(err, api.CodeStopWriteRequired), "%v", err)
	testassert.NoErr(t, os.WriteFile(release, nil, 0600))
	var status remote.SharedWorktreeStatus
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		status, err = s.InspectSharedWorktree(ctx, run.TaskID)
		if err == nil {
			break
		}
		if !api.IsCode(err, api.CodeStopWriteRequired) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	testassert.NoErr(t, err)
	testassert.Eq(t, status.Phase, "drained")
	testassert.Eq(t, status.SharedExecution, run)
	testassert.True(t, status.Attempt != "")
	root, err := s.LocalDataRoot()
	testassert.NoErr(t, err)
	receipt := filepath.Join(root, "shared-worktrees", run.TaskID, run.TaskID+".drain.json")
	testassert.NoErr(t, os.Rename(receipt, receipt+".hold"))
	_, err = s.RecoverSharedWorktree(ctx, run.TaskID, run.ExecutionID)
	testassert.True(t, api.IsCode(err, api.CodeStopWriteRequired), "%v", err)
	testassert.NoErr(t, os.Rename(receipt+".hold", receipt))
	recovered, err := s.RecoverSharedWorktree(ctx, run.TaskID, run.ExecutionID)
	testassert.NoErr(t, err)
	testassert.Eq(t, recovered, run)
	data, err := os.ReadFile(file)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), "late write")
	_, err = s.RunSharedWriter(ctx, recovered, status.Attempt, writerInvocation(t, "resumed"))
	testassert.NoErr(t, err)
}

func TestSharedWorktreeClaimAuthority(t *testing.T) {
	ctx := t.Context()
	f := newSharedFixture(t, false)
	s := f.a
	grants := make(chan []byte, 2)
	f.intercept = func(w http.ResponseWriter, r *http.Request, handler http.Handler) bool {
		if !strings.HasSuffix(r.URL.Path, "/claim") {
			return false
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, r)
		for k, values := range out.Header() {
			w.Header()[k] = values
		}
		if out.Code == http.StatusOK {
			grants <- bytes.Clone(out.Body.Bytes())
		}
		w.WriteHeader(out.Code)
		_, _ = w.Write(out.Body.Bytes())
		return true
	}
	cards, _ := sharedCards(t, s)
	task := cards[0].TaskID
	start := remote.SharedStart{Owner: "codex"}
	pin := handoffproof.PublicKeyPath(filepath.Join(f.root, "server"), s.Info.ID, s.Client.ClientID())
	testassert.NoErr(t, os.Rename(pin, pin+".disabled"))
	_, err := s.ClaimSharedWorktree(ctx, f.first, task, start)
	testassert.True(t, api.IsCode(err, api.CodeStopWriteRequired), "%v", err)
	testassert.NoErr(t, os.Rename(pin+".disabled", pin))
	_, other, err := ed25519.GenerateKey(nil)
	testassert.NoErr(t, err)
	_, err = remote.NewSharedHost(s.Session, other).ClaimSharedWorktree(ctx, f.first, task, start)
	testassert.True(t, api.IsCode(err, api.CodeStopWriteRequired), "%v", err)
	card, err := s.Project.Show(ctx, task)
	testassert.NoErr(t, err)
	testassert.Eq(t, card.State, "todo")
	hook := &interruptedShared{ProjectService: s.Project, drop: "claim"}
	s.Project = hook
	run, err := s.ClaimSharedWorktree(ctx, f.first, task, start)
	testassert.True(t, errors.Is(err, errLostReply), "%v", err)
	hook.drop = ""
	testassert.NoErr(t, os.Rename(pin, pin+".disabled"))
	_, err = s.RecoverSharedWorktree(ctx, task, run.ExecutionID)
	testassert.True(t, api.IsCode(err, api.CodeStopWriteRequired), "%v", err)
	testassert.NoErr(t, os.Rename(pin+".disabled", pin))
	recovered, err := s.RecoverSharedWorktree(ctx, task, run.ExecutionID)
	testassert.NoErr(t, err)
	testassert.Eq(t, recovered.ExecutionID, run.ExecutionID)
	testassert.Eq(t, recovered.Generation, uint64(1))
	testassert.Eq(t, len(grants), 2)
	for range 2 {
		var fields map[string]json.RawMessage
		testassert.NoErr(t, json.Unmarshal(<-grants, &fields))
		for _, name := range []string{"claim", "task", "token", "ttl", "renew_interval"} {
			testassert.True(t, len(fields[name]) > 0, "%s", name)
			delete(fields, name)
		}
		testassert.Eq(t, len(fields), 0)
	}
}

func TestSharedWorktreeServiceProof(t *testing.T) {
	ctx := t.Context()
	f := newSharedFixture(t, false)
	s := f.a
	run, next := preparedShared(t, f)
	c, found, err := s.Credential(run.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, found)
	tip := deliveryGit(t, run.Path, "rev-parse", "HEAD")
	ev, err := s.PublishCommit(ctx, run.Path, run.TaskID, tip, c)
	testassert.NoErr(t, err)
	_, ok, err := remote.ReadHandoffStopWriteProof(s.Home, s.ServerURL, s.Info.ID, run.TaskID)
	testassert.NoErr(t, err)
	testassert.False(t, ok)
	subject := handoffproof.Subject{Project: s.Info.ID, Host: c.ClientID, Task: run.TaskID, Execution: c.ExecutionID, Generation: c.Generation}
	req := api.HandoffCommitRequest{Stage: sharedStage(), ToTaskID: next, HeadBaseCommit: run.Base, HandoffCommit: tip, WorktreeID: run.WorktreeID, HostClientID: c.ClientID, ExpectedRevision: ev.CardRevision}
	_, wrong, err := ed25519.GenerateKey(nil)
	testassert.NoErr(t, err)
	key := client.NewKey()
	stale := req
	stale.HandoffCommit = run.Base
	for _, invalid := range []string{"", c.Token, subject.Sign(wrong, "commit", key, req), subject.Sign(f.key, "confirm", key, req), subject.Sign(f.key, "commit", key, stale), subject.Sign(f.key, "commit", client.NewKey(), req)} {
		req.StopWriteProof = invalid
		_, err = s.Project.CommitHandoff(ctx, key, run.TaskID, req, *c.Claim())
		testassert.True(t, api.IsCode(err, api.CodeStopWriteRequired), "%v", err)
	}
	result, err := s.SubmitHandoff(ctx, run, sharedStage())
	testassert.NoErr(t, err)
	proof, ok, err := remote.ReadHandoffStopWriteProof(s.Home, s.ServerURL, s.Info.ID, run.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, ok)
	stop := api.HandoffStopWriteRequest{FromGeneration: run.Generation, ToTaskID: next, WorktreeID: run.WorktreeID, HandoffCommit: tip, ConfirmationID: "attempt"}
	_, err = s.Client.Project(s.Info.ID).ConfirmHandoffStopWrite(ctx, "", run.TaskID, stop, *c.Claim())
	testassert.True(t, api.IsCode(err, api.CodeStopWriteRequired), "%v", err)
	key = client.NewKey()
	for _, invalid := range []string{c.Token, proof.Token, subject.Sign(wrong, "confirm", key, stop), subject.Sign(f.key, "commit", key, stop)} {
		_, err = s.Project.ConfirmHandoffStopWriteWithToken(ctx, key, run.TaskID, stop, invalid)
		testassert.True(t, api.IsCode(err, api.CodeStopWriteRequired), "%v", err)
	}
	view, err := s.Project.TaskHandoff(ctx, next)
	testassert.NoErr(t, err)
	testassert.True(t, view.IncomingRecord.SameCore(result.Record) && view.IncomingRecord.StopWrite == nil)
	_, err = s.ConfirmSharedStop(ctx, f.second, next)
	testassert.NoErr(t, err)
}
