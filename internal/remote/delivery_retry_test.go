package remote_test

import (
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestDeliveryRetryAfterALostResponseReplaysTheReceipt(t *testing.T) {
	f := newIntegrationGitFixture(t)
	task := f.claimedTask()
	type sent struct{ key, token string }
	var (
		mu    sync.Mutex
		posts []sent
	)
	f.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/tasks/"+task.TaskID+"/deliveries") {
			return false
		}
		mu.Lock()
		posts = append(posts, sent{key: r.Header.Get(api.HeaderIdempotencyKey), token: r.Header.Get(api.HeaderClaimToken)})
		first := len(posts) == 1
		mu.Unlock()
		if !first {
			return false
		}
		response := httptest.NewRecorder()
		next.ServeHTTP(response, r)
		testassert.CheckEq(t, response.Code, http.StatusOK, "first attestation")
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	}
	testassert.Err(t, testassert.ErrOf(f.a.PublishCommit(t.Context(), f.first, task.TaskID, f.commit, f.credential)), "the lost answer reached the client")
	stored, err := f.a.Project.Delivery(t.Context(), task.TaskID, f.commit)
	testassert.NoErr(t, err, "the first attempt did not commit")
	retried, err := f.a.PublishCommit(t.Context(), f.first, task.TaskID, f.commit, f.credential)
	testassert.False(t, err != nil || retried != stored, "retry = %+v %v, want the committed delivery %+v", retried, err, stored)
	testassert.False(t, len(posts) != 2 || posts[0] != posts[1] || posts[0].token != f.credential.Token, "attempts = %+v, want one key and the holder's token twice", posts)

	err = filepath.WalkDir(filepath.Join(f.root, "server"), func(path string, entry fs.DirEntry, err error) error {
		testassert.CheckFalse(t, err == nil && entry.IsDir() && entry.Name() == "delivery-history", "the attestation was applied twice: %s", path)
		return err
	})
	testassert.NoErr(t, err)
}

func TestEvidenceCleanupTerminatedStandaloneLifecycle(t *testing.T) {
	for _, lifecycle := range []string{"working-archived", "review-trash", "done-archived"} {
		t.Run(lifecycle, func(t *testing.T) {
			var f *integrationFixture
			if lifecycle == "working-archived" {
				f = newIntegrationGitFixture(t)
				f.task = f.claimedTask()
			} else {
				f, _ = movingFixture(t)
				f.moveOnce("", "observation", 2, "second.txt")
				testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, f.options("terminated-attempts"))))
			}
			task, p := f.task.TaskID, f.a.Info.ID
			baseline := api.DeliveryRef(p, task, f.credential.Generation, f.base)
			f.pushRef(f.base, baseline)
			unrelated := f.unrelatedRefs()
			if lifecycle == "done-archived" {
				report := f.completeCleaningWith(func() {
					deliveryGit(t, f.first, "remote", "set-url", "--push", "origin", f.second)
				})
				testassert.NotNil(t, report.Err, "fixture must leave refs after failed completion cleanup")
				deliveryGit(t, f.first, "remote", "set-url", "--push", "origin", f.bare)
				scope, err := f.a.Project.TaskEvidenceCleanup(t.Context(), task)
				testassert.False(t, err != nil || !scope.Ready || !slices.Equal(scope.Tasks, []string{task}) || len(scope.Terminated) != 0, "done scope %+v %v", scope, err)
			}
			before := f.evidenceRefs()
			state, result := "archived", "cancelled"
			if lifecycle == "review-trash" {
				state, result = "trash", "trashed"
			}
			if lifecycle == "done-archived" {
				result = "completed"
			}
			moved, report, err := f.a.MoveTaskCleaningEvidence(t.Context(), task, api.Move{State: state, Result: result, Reason: "fixture termination", Decision: "fixture decision"})
			testassert.False(t, err != nil || moved.State != state || len(report.Deleted) != 0 || report.Err != nil, "move %+v %+v %v", moved, report, err)
			testassert.True(t, slices.Equal(before, f.evidenceRefs()), "termination deleted evidence")
			scope, err := f.a.Project.TaskEvidenceCleanup(t.Context(), task)
			testassert.False(t, err != nil || !scope.Ready || len(scope.Tasks) != 0 || !slices.Equal(scope.Terminated, []string{task}), "terminated scope %+v %v", scope, err)
			testassert.False(t, lifecycle != "working-archived" && len(scope.Sources) != 2, "retired attempts missing %+v", scope)
			for _, source := range scope.Sources {
				testassert.True(t, slices.Contains(before, api.IntegrationSourceRef(p, source.ExecutionID, source.Commit)), "source missing %+v", source)
			}
			got := f.a.CollectGarbage(t.Context(), remote.GCOptions{Checkout: f.first, Now: time.Now(), OlderThan: 7 * 24 * time.Hour})
			if got.Incomplete() || !slices.Equal(f.evidenceRefs(), sortedRefs(unrelated)) {
				t.Fatalf("gc %+v; refs %v; want %v", got, f.evidenceRefs(), unrelated)
			}
		})
	}
}

func sortedRefs(refs []string) []string {
	out := slices.Clone(refs)
	slices.Sort(out)
	return out
}

func TestGCRolledBackBeforePane(t *testing.T) {
	remote.ExerciseRollbackBeforePane(t, liveness.ObserveExecutors)
	remote.ExerciseDeferredRollback(t, liveness.ObserveExecutors)
}

func deliveryGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid")
	data, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "Git %v: %s: %v", args, data, err)
	return strings.TrimSpace(string(data))
}

func TestDeliveryCrossesIndependentClonesAndMissingRemoteBlocks(t *testing.T) {
	isolateGlobalGit(t)
	root := t.TempDir()
	bare, first, second := filepath.Join(root, "common.git"), filepath.Join(root, "first"), filepath.Join(root, "second")
	deliveryGit(t, root, "init", "--bare", bare)
	deliveryGit(t, root, "clone", bare, first)
	testassert.NoErr(t, os.WriteFile(filepath.Join(first, "work.txt"), []byte("initial\n"), 0o600))
	deliveryGit(t, first, "add", "work.txt")
	deliveryGit(t, first, "commit", "-m", "Initial work")
	deliveryGit(t, first, "push", "origin", "HEAD:refs/heads/v2")
	deliveryGit(t, root, "clone", "--branch", "v2", bare, second)
	testassert.NoErr(t, os.WriteFile(filepath.Join(first, "work.txt"), []byte("delivered\n"), 0o600))
	deliveryGit(t, first, "commit", "-am", "Deliver work")
	commit := deliveryGit(t, first, "rev-parse", "HEAD")
	testassert.NotEq(t, deliveryGit(t, first, "rev-parse", "--path-format=absolute", "--git-common-dir"), deliveryGit(t, second, "rev-parse", "--path-format=absolute", "--git-common-dir"), "clones share Git object storage")
	testassert.Err(t, exec.CommandContext(t.Context(), "git", "-C", second, "cat-file", "-e", commit+"^{commit}").Run(), "second clone already contains the private commit")
	service, err := server.Open(server.Options{DataDir: filepath.Join(root, "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { service.Close() })
	httpServer := httptest.NewServer(service.Handler())
	t.Cleanup(httpServer.Close)
	a, _ := client.New(httpServer.URL, "host-a")
	b, _ := client.New(httpServer.URL, "host-b")
	info, err := a.Register(t.Context(), "clone-delivery", deliveryGit(t, first, "remote", "get-url", "origin"))
	testassert.NoErr(t, err)
	sa := &remote.Session{Client: a, Project: a.Project(info.ID), Info: info, ServerURL: httpServer.URL, Home: filepath.Join(root, "client first")}
	sb := &remote.Session{Client: b, Project: b.Project(info.ID), Info: info, ServerURL: httpServer.URL, Home: filepath.Join(root, "client second")}
	for _, session := range []*remote.Session{sa, sb} {
		testassert.NoErr(t, os.MkdirAll(session.Home, 0o700))
	}
	card, err := sa.Project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "clone-delivery", Title: "Verify independent clone delivery", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	card, err = sa.Project.PutDocument(t.Context(), "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil)
	testassert.NoErr(t, err)
	card, err = sa.Project.Move(t.Context(), "", card.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	grant, err := sa.Project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "clone-execution", Owner: "codex"})
	testassert.NoErr(t, err)
	credential := remote.Credential{ServerURL: httpServer.URL, ClientID: "host-a", ProjectID: info.ID, TaskID: card.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
	delivery, err := sa.PublishCommit(t.Context(), first, card.TaskID, commit, credential)
	testassert.NoErr(t, err)
	replay, err := sa.PublishCommit(t.Context(), first, card.TaskID, commit, credential)
	testassert.False(t, err != nil || !replay.ObservedAt.Equal(delivery.ObservedAt), "publication replay: %+v %v", replay, err)
	testassert.NoErr(t, testassert.ErrOf(sb.FetchDelivery(t.Context(), second, card.TaskID, commit)))
	testassert.Eq(t, deliveryGit(t, second, "show", commit+":work.txt"), "delivered")
	firstWorktree, err := sa.PrepareWorktree(t.Context(), first, commit, credential)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(firstWorktree.Path, "work.txt"), []byte("uncommitted predecessor work\n"), 0o600))
	repeated, err := sa.PrepareWorktree(t.Context(), first, commit, credential)
	testassert.False(t, err != nil || repeated.Path != firstWorktree.Path, "worktree retry: %+v %v", repeated, err)
	testassert.NoErr(t, testassert.ErrOf(a.Project(info.ID).ObserveAgent(t.Context(), "confirmed-exit", card.TaskID, api.AgentObservation{Status: "stopped", Reason: "explicit fixture exit"}, *credential.Claim())))
	state, err := sa.Project.ExecutionState(t.Context(), card.TaskID, *credential.Claim())
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(sa.Project.Execution(t.Context(), "release-source", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Decision: "source holder releases for explicit clone takeover", Presence: &api.AgentObservation{Status: "stopped"}}, *credential.Claim())))
	successor, err := sb.Project.Takeover(t.Context(), "takeover-new-clone", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "clone-successor", Owner: "codex", Decision: "explicit takeover in second independent clone", ExpectedGeneration: credential.Generation})
	testassert.NoErr(t, err)
	next := remote.Credential{ServerURL: httpServer.URL, ClientID: "host-b", ProjectID: info.ID, TaskID: card.TaskID, ExecutionID: successor.Claim.ExecutionID, Generation: successor.Claim.Generation, Token: successor.Token}
	nextWorktree, err := sb.PrepareWorktree(t.Context(), second, commit, next)
	testassert.NoErr(t, err)
	testassert.False(t, nextWorktree.Branch == firstWorktree.Branch || nextWorktree.Path == firstWorktree.Path, "takeover reused the predecessor's execution workspace")
	testassert.Eq(t, deliveryGit(t, nextWorktree.Path, "rev-parse", "HEAD"), commit, "successor did not start at the fetched delivery")
	oldWork, err := os.ReadFile(filepath.Join(firstWorktree.Path, "work.txt"))
	testassert.False(t, err != nil || string(oldWork) != "uncommitted predecessor work\n", "takeover lost predecessor work: %q %v", oldWork, err)
	testassert.Err(t, testassert.ErrOf(sa.PrepareWorktree(t.Context(), first, commit, credential)), "old execution provisioned after takeover")
	deliveryGit(t, second, "push", "origin", ":"+delivery.Ref)
	testassert.Err(t, testassert.ErrOf(sb.FetchDelivery(t.Context(), second, card.TaskID, commit)), "cached object concealed a missing remote delivery")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(first, "kanban")))), "client created local board")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(second, "kanban")))), "client created local board")
	testassert.False(t, delivery.ObservedAt.After(time.Now()), "invalid observation time")
}

type integrationFixture struct {
	t                                       *testing.T
	root, bare, first, second, base, commit string
	a, b                                    *remote.Session
	task                                    api.Task
	credential                              remote.Credential

	legacyBranch  bool
	restartServer func(time.Duration)
	advanceClock  func(time.Duration)
	intercept     func(http.ResponseWriter, *http.Request, http.Handler) bool
}

func (f *integrationFixture) isolateGit() {
	f.t.Helper()
	isolateGlobalGit(f.t)
	for _, name := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "EMAIL"} {
		f.t.Setenv(name, "")
		_ = os.Unsetenv(name)
	}
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "kh")
	testassert.NoErr(t, err)
	t.Cleanup(func() {

		var err error
		for range 20 {
			if err = os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Logf("remove %s: %v", dir, err)
	})
	return dir
}

func newIntegrationFixture(t *testing.T) *integrationFixture {
	f := newIntegrationGitFixture(t)
	f.reviewedTask()
	return f
}
func newIntegrationGitFixture(t *testing.T) *integrationFixture {
	t.Helper()
	return newIntegrationGitFixtureWithHooks(t, server.Hooks{})
}

type intFixtureTpl struct {
	barePath, base, commit string
	bare, first, second    testkit.DirSnapshot
}

var loadIntFixtureTpl = sync.OnceValues(buildIntFixtureTpl)

func buildIntFixtureTpl() (intFixtureTpl, error) {
	tmp, err := os.MkdirTemp("", "kander-int-tpl-*")
	if err != nil {
		return intFixtureTpl{}, err
	}
	defer os.RemoveAll(tmp)
	bare, first, second, emptyIgnore := filepath.Join(tmp, "common.git"), filepath.Join(tmp, "first"), filepath.Join(tmp, "second"), filepath.Join(tmp, "empty-ignore")
	if err := os.WriteFile(emptyIgnore, nil, 0o600); err != nil {
		return intFixtureTpl{}, err
	}
	env := testkit.GitEnv(os.Environ())
	run := func(dir string, args ...string) (string, error) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.excludesFile=" + emptyIgnore}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("git %v: %w: %s", args, err, out)
		}
		return strings.TrimSpace(string(out)), nil
	}
	for _, step := range [][]string{{tmp, "init", "-q", "--bare", bare}, {tmp, "clone", "-q", bare, first}} {
		if _, err := run(step[0], step[1:]...); err != nil {
			return intFixtureTpl{}, err
		}
	}
	if err := os.WriteFile(filepath.Join(first, "work.txt"), []byte("base\n"), 0o600); err != nil {
		return intFixtureTpl{}, err
	}
	for _, step := range [][]string{{first, "add", "work.txt"}, {first, "commit", "-q", "-m", "Initial work"}} {
		if _, err := run(step[0], step[1:]...); err != nil {
			return intFixtureTpl{}, err
		}
	}
	base, err := run(first, "rev-parse", "HEAD")
	if err != nil {
		return intFixtureTpl{}, err
	}
	for _, step := range [][]string{{first, "push", "-q", "origin", "HEAD:refs/heads/v2"}, {tmp, "clone", "-q", "--branch", "v2", bare, second}} {
		if _, err := run(step[0], step[1:]...); err != nil {
			return intFixtureTpl{}, err
		}
	}
	if err := os.WriteFile(filepath.Join(first, "work.txt"), []byte("reviewed delivery\n"), 0o600); err != nil {
		return intFixtureTpl{}, err
	}
	if _, err := run(first, "commit", "-q", "-am", "Deliver reviewed work"); err != nil {
		return intFixtureTpl{}, err
	}
	commit, err := run(first, "rev-parse", "HEAD")
	if err != nil {
		return intFixtureTpl{}, err
	}
	bareSnap, err := testkit.SnapshotDir(bare)
	if err != nil {
		return intFixtureTpl{}, err
	}
	firstSnap, err := testkit.SnapshotDir(first)
	if err != nil {
		return intFixtureTpl{}, err
	}
	secondSnap, err := testkit.SnapshotDir(second)
	return intFixtureTpl{barePath: bare, base: base, commit: commit, bare: bareSnap, first: firstSnap, second: secondSnap}, err
}

func TestIntFixtureTplIgnoresHostExcludes(t *testing.T) {
	xdg := t.TempDir()
	testkit.WriteFile(t, filepath.Join(xdg, "git", "ignore"), "*.txt\n")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	tpl, err := buildIntFixtureTpl()
	testassert.NoErr(t, err)
	testassert.False(t, tpl.base == "" || tpl.commit == "")
}

func newIntegrationGitFixtureWithHooks(t *testing.T, hooks server.Hooks) *integrationFixture {
	t.Helper()
	t.Setenv(remote.EnvExecutionID, "")
	f := &integrationFixture{t: t, root: t.TempDir()}

	f.isolateGit()
	tpl, err := loadIntFixtureTpl()
	testassert.NoErr(t, err)
	f.bare, f.first, f.second = filepath.Join(f.root, "common.git"), filepath.Join(f.root, "first"), filepath.Join(f.root, "second")
	f.base, f.commit = tpl.base, tpl.commit
	tpl.bare.Materialize(t, f.bare, "", "")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(f.bare, "hooks"), 0o755))
	tpl.first.Materialize(t, f.first, tpl.barePath, f.bare)
	tpl.second.Materialize(t, f.second, tpl.barePath, f.bare)
	var offset atomic.Int64
	f.advanceClock = func(delta time.Duration) { offset.Add(int64(delta)) }
	options := server.Options{Hooks: hooks, Now: func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }, DataDir: filepath.Join(f.root, "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	srv, err := server.Open(options)
	testassert.NoErr(t, err)
	handler := srv.Handler()
	var serving sync.RWMutex
	f.restartServer = func(downtime time.Duration) {
		t.Helper()
		serving.Lock()
		defer serving.Unlock()
		testassert.NoErr(t, srv.Close())
		f.advanceClock(downtime)
		reopened, err := server.Open(options)
		testassert.NoErr(t, err)
		srv, handler = reopened, reopened.Handler()
	}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serving.RLock()
		defer serving.RUnlock()
		if f.intercept != nil && f.intercept(w, r, handler) {
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { hs.Close(); _ = srv.Close() })
	ca, _ := client.New(hs.URL, "host-a")
	cb, _ := client.New(hs.URL, "host-b")
	ca.Retries, cb.Retries = 0, 0
	info, err := ca.Register(t.Context(), "integration-clones", deliveryGit(t, f.first, "remote", "get-url", "origin"))
	testassert.NoErr(t, err)
	homes := shortTempDir(t)
	f.a = &remote.Session{Client: ca, Project: ca.Project(info.ID), Info: info, ServerURL: hs.URL, Home: filepath.Join(homes, "a"), WorkerStarter: func(string) error { return nil }}
	f.b = &remote.Session{Client: cb, Project: cb.Project(info.ID), Info: info, ServerURL: hs.URL, Home: filepath.Join(homes, "b"), WorkerStarter: func(string) error { return nil }}
	for _, s := range []*remote.Session{f.a, f.b} {
		testassert.NoErr(t, os.MkdirAll(s.Home, 0700))
	}
	return f
}
func (f *integrationFixture) reviewedTask() {
	t, s := f.t, f.a
	task := f.claimedTask()
	testassert.NoErr(t, testassert.ErrOf(s.PublishCommit(t.Context(), f.first, task.TaskID, f.commit, f.credential)))
	own := f.credential.Claim()
	task, err := s.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "review", DeliveryCommit: f.commit}, own)
	testassert.NoErr(t, err)
	f.closeReviewPlan(task)
}

func (f *integrationFixture) claimedTask() api.Task {
	t, s := f.t, f.a
	task, err := s.Project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "integration-delivery", Title: "Integrate a reviewed delivery", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.ReplaceAll(text, "- [ ]", "- [x]")
	branch := "task/integration-delivery"
	if f.legacyBranch {
		branch = api.LegacyExecutionBranch(s.Info.ID, task.TaskID, 1)
	}
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: "+branch, 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	task, err = s.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	task, err = s.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	grant, err := s.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "task-integration-owner", Owner: "codex"})
	testassert.NoErr(t, err)
	f.credential = remote.Credential{ServerURL: s.ServerURL, ClientID: "host-a", ProjectID: s.Info.ID, TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
	testassert.NoErr(t, s.SaveCredential(f.credential))
	recordNoResiduals(t, s, task.TaskID, f.credential)
	return task
}

func (f *integrationFixture) closeReviewPlan(task api.Task) {
	t, s := f.t, f.a
	own := f.credential.Claim()
	plan := board.ReviewPlan{Schema: 1, PlanID: "integration-plan", Sealed: true, Author: "coordinator", Basis: "Git integration fixture", CWD: "project:" + s.Info.ID, ReportLanguage: "en", TaskIDs: []string{task.TaskID}, Batches: []board.ReviewPlanBatch{{BatchID: "integration-batch", TaskIDs: []string{task.TaskID}, Base: f.base, TargetCommit: f.commit, Requirements: map[string]string{"PMQA": "N/A: Git integration fixture", "Security": "N/A: repository policy"}}}}
	testassert.NoErr(t, testassert.ErrOf(s.Project.ReviewPlan(t.Context(), "", plan, own)))
	raw, err := s.Project.ReviewBatchView(t.Context(), "integration-batch")
	testassert.NoErr(t, err)
	view := testkit.UnmarshalJSON[board.ReviewBatchView](t, raw)
	request := board.ReviewCloseRequest{BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, request)
	testassert.NoErr(t, err)
	body := map[string]any{"request": request, "evidence": board.ReviewGitEvidence{CWD: plan.CWD, Head: f.commit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}}
	testassert.NoErr(t, testassert.ErrOf(s.Project.ReviewClose(t.Context(), "", body, own)))
	f.task, err = s.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
}
func (f *integrationFixture) options(id string) remote.IntegrationOptions {
	return remote.IntegrationOptions{OperationID: id, Purpose: "deliver", TargetRef: "refs/heads/v2", Commit: f.commit, TaskID: f.task.TaskID, Decision: "explicitly integrate the closed reviewed delivery into v2"}
}

func recordNoResiduals(t *testing.T, s *remote.Session, id string, c remote.Credential) {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(s.Client.Project(s.Info.ID).RecordResiduals(t.Context(), "", id, api.ResidualRecord{None: true}, c.Claim())))
}
