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
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// B11: the delivery attestation is a write that carries the holder's claim
// token and resends its derived key from a later call. When the server
// committed the first attempt but the client saw a failure, the retry with
// the same key and the same credential finds the receipt of the first attempt
// in its scope: it gets the same delivery, and the server applies it once.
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
	// A second application of the same attestation would keep the first one
	// in the delivery history.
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

// With no wrap-up outstanding, the final move done settles this group. Both
// automatic cleanup entries must leave its terminated member's delivery.
func TestCompletionCleanupLastMoveKeepsTrashMember(t *testing.T) {
	g := newRedeliverGroup(t, "20261201-terminated-last-move-group")
	f := g.f
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, g.options)))
	terminated := g.ids[1]
	testassert.NoErr(t, testassert.ErrOf3(f.b.MoveTaskCleaningEvidence(t.Context(), terminated, api.Move{State: "trash", Result: "trashed", Reason: "fixture termination", Decision: "fixture decision"})))
	g.completeMemberCleaning(t, 0)
	report := g.completeMemberCleaning(t, 2)
	ref := api.DeliveryRef(f.a.Info.ID, terminated, g.owners[1].Generation, f.commit)
	testassert.False(t, report.Err != nil || !slices.Contains(f.evidenceRefs(), ref), "completion %+v", report)
	scope, err := f.a.Project.GroupEvidenceCleanup(t.Context(), g.group)
	testassert.False(t, err != nil || !scope.Ready || !slices.Equal(scope.Terminated, []string{terminated}) || len(scope.Tasks) != 2, "group scope %+v %v", scope, err)
	if report := f.a.CleanGroupEvidence(t.Context(), g.group, f.first); report.Err != nil || !slices.Contains(f.evidenceRefs(), ref) {
		t.Fatalf("group cleanup %+v", report)
	}
	// GC can finish the task evidence once no intent in this client home retains a worktree.
	got := f.a.CollectGarbage(t.Context(), remote.GCOptions{Checkout: f.first, Now: time.Now(), OlderThan: 7 * 24 * time.Hour})
	testassert.False(t, got.Incomplete() || slices.Contains(f.evidenceRefs(), ref), "gc %+v", got)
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
	info, err := a.Register(t.Context(), "clone-delivery", bare)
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
	// legacyBranch makes the card record the task branch name of earlier releases.
	legacyBranch  bool
	restartServer func(time.Duration)
	advanceClock  func(time.Duration)
	intercept     func(http.ResponseWriter, *http.Request, http.Handler) bool
}

// isolateGit keeps the tests away from the developer's own Git configuration
// and identity: the work tree of the first clone is then the only place that
// can give an identity.
func (f *integrationFixture) isolateGit() {
	f.t.Helper()
	isolateGlobalGit(f.t)
	for _, name := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "EMAIL"} {
		f.t.Setenv(name, "")
		_ = os.Unsetenv(name)
	}
}

// shortTempDir returns a temporary directory whose path does not depend on the
// test name. t.TempDir embeds the name (up to 64 bytes), and the execution
// worktree below Session.Home already has a 64-character project namespace and
// a task ID in its path. Git for Windows refuses to check out into a worktree
// when GIT_DIR, the worktree path plus "/.git", is longer than PATH_MAX - 40
// (220), so the worktrees of the longest test names failed on Windows.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "kh")
	testassert.NoErr(t, err)
	t.Cleanup(func() {
		// Windows can hold a directory briefly after the last handle closes.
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
	// The tests must not read the developer's user-level or system-level Git
	// configuration (commit signing, global hooks, default branch name), so
	// this runs before the first Git command of the fixture.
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
	info, err := ca.Register(t.Context(), "integration-clones", f.bare)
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

// claimedTask leaves a standalone card in working with its task branch filled
// and the execution credential of host-a saved.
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

// closeReviewPlan seals a one-batch plan targeting the fixture commit and
// closes it, whichever state the card is in.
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

// recordNoResiduals writes the empty completion record a card started after the
// residual ledger's activation needs before it can enter done.
func recordNoResiduals(t *testing.T, s *remote.Session, id string, c remote.Credential) {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(s.Client.Project(s.Info.ID).RecordResiduals(t.Context(), "", id, api.ResidualRecord{None: true}, c.Claim())))
}

// linearReviewedGroup reviews a group of two members whose deliveries stack:
// the second builds on the first, so the joint review range stays linear.
func linearReviewedGroup(t *testing.T) (f *integrationFixture, ids []string, owners []remote.Credential, options remote.IntegrationOptions, tip string) {
	t.Helper()
	f = newIntegrationGitFixture(t)
	group := "20261117-contain-group"
	ids, owners = integrationGroupCards(t, f, group)
	testassert.NoErr(t, testassert.ErrOf(f.a.AcquireCoordinator(t.Context(), board.CoordinatorClaim{GroupID: group, Owner: "coordinator", Token: "contain-session", Basis: "explicitly coordinate the complete group", Members: ids}, "explicit group coordination")))
	options = remote.IntegrationOptions{OperationID: "initialize-contain-group", Purpose: "initialize", TargetRef: "refs/heads/group/" + group, Commit: f.base, GroupID: group, Decision: "initialize the confirmed common anchor"}
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, options)))
	testassert.NoErr(t, testassert.ErrOf(f.a.PublishCommit(t.Context(), f.first, ids[0], f.commit, owners[0])))
	testassert.NoErr(t, testassert.ErrOf(f.b.FetchDelivery(t.Context(), f.second, ids[0], f.commit)))
	deliveryGit(t, f.second, "checkout", "-q", "-B", "stacked", f.commit)
	tip = commitFile(t, f.second, "second.txt", "second member work\n", "Second member work")
	testassert.NoErr(t, testassert.ErrOf(f.b.PublishCommit(t.Context(), f.second, ids[1], tip, owners[1])))
	for i, commit := range []string{f.commit, tip} {
		session := []*remote.Session{f.a, f.b}[i]
		testassert.NoErr(t, testassert.ErrOf(session.Project.Move(t.Context(), "", ids[i], api.Move{State: "review", DeliveryCommit: commit}, owners[i].Claim())))
	}
	testassert.NoErr(t, testassert.ErrOf(f.a.FetchDelivery(t.Context(), f.first, ids[1], tip)))
	options.OperationID, options.Purpose, options.Commit, options.Contributors = "assemble-stacked-group", "assemble", tip, ids
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, options)))
	integrationJointClose(t, f, ids, tip)
	options.OperationID, options.Purpose, options.TargetRef, options.Contributors = "deliver-stacked-group", "deliver", "refs/heads/v2", nil
	return f, ids, owners, options, tip
}

func (f *integrationFixture) verifyGroupReceipts(ids []string, result api.Integration) {
	f.t.Helper()
	testassert.NoErr(f.t, f.b.VerifyIntegration(f.t.Context(), f.second, result), "group receipt verification")
	for _, id := range ids {
		value, err := f.b.Project.TaskIntegration(f.t.Context(), id)
		testassert.False(f.t, err != nil || value.Request.ExecutionID != result.Request.ExecutionID, "member receipt of %s: %+v %v", id, value, err)
		g := board.DispatchIntegration{IntegrationID: result.ID, IntegrationExecution: result.Request.ExecutionID, IntegrationGeneration: result.Generation, DispatchID: "group-wrap-" + id, TaskID: id, CWD: "project:" + f.a.Info.ID, SourceCommit: result.Request.Commit, ReviewTarget: result.Request.Commit, ReviewBase: f.base, TargetCommit: result.ObservedTarget, TargetRef: result.Request.TargetRef, Author: "coordinator", Basis: "published integration receipt", VerifiedAt: time.Now().UTC()}
		testassert.NoErr(f.t, f.b.VerifyWrapUpIntegration(f.t.Context(), f.second, g), "wrap-up evidence of %s", id)
	}
}

func TestIntegrationGroupViaCarrierAfterTheTargetAdvanced(t *testing.T) {
	f, ids, owners, options, tip := linearReviewedGroup(t)
	foreign := f.advanceTarget("other.txt")
	deliveryGit(t, f.first, "fetch", "-q", "origin")
	deliveryGit(t, f.first, "checkout", "-q", "--detach", tip)
	deliveryGit(t, f.first, "merge", "--no-edit", "origin/v2")
	carrier := deliveryGit(t, f.first, "rev-parse", "HEAD")
	deliveryGit(t, f.first, "push", "origin", carrier+":refs/heads/group-carrier")
	testassert.Eq(t, f.targetHead(), foreign, "preparing a carrier moved the target")
	options.OperationID, options.ViaCommit = "deliver-stacked-group-via", carrier
	result, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.NoErr(t, err)
	testassert.False(t, result.Request.Containment != api.IntegrationVia || result.Request.Commit != tip || result.ObservedTarget != carrier || f.targetHead() != carrier, "receipt: %+v", result)
	f.verifyGroupReceipts(ids, result)
	f.completeGroupMembers(ids, owners)
}

func TestIntegrationGroupReplayedRangeAlreadyInTheTarget(t *testing.T) {
	f, ids, owners, options, tip := linearReviewedGroup(t)
	deliveryGit(t, f.second, "fetch", "-q", "origin")
	_, target := f.pickOnTarget(f.commit, tip)
	result, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.NoErr(t, err)
	replay := result.Request.Replay
	testassert.False(t, result.Request.Containment != api.IntegrationReplayed || replay == nil || replay.ReviewBase != f.base || replay.ReviewTarget != tip || replay.ReplayTarget != target, "receipt: %+v", result.Request)
	if result.ObservedTarget != target || f.targetHead() != target {
		t.Fatalf("a replayed group delivery moved the target: %s", f.targetHead())
	}
	f.verifyGroupReceipts(ids, result)
	f.completeGroupMembers(ids, owners)
	testassert.Eq(t, filepath.Base(result.Request.TargetRef), "v2", result.Request.TargetRef)
}

// completeGroupMembers moves every member to done on the final receipt, the
// way an executing agent does once the group is integrated.
func (f *integrationFixture) completeGroupMembers(ids []string, owners []remote.Credential) {
	f.t.Helper()
	for i, id := range ids {
		session, dir := []*remote.Session{f.a, f.b}[i], []string{f.first, f.second}[i]
		owners[i].Worktree = dir
		testassert.NoErr(f.t, session.SaveCredential(owners[i]))
		current, err := session.Project.Show(f.t.Context(), id)
		testassert.NoErr(f.t, err)
		testassert.NoErr(f.t, testassert.ErrOf(session.Project.PutDocument(f.t.Context(), "", id, api.Document{Path: "report.md", Text: "Completed through a group integration.", ExpectedRevision: current.Revision}, owners[i].Claim())))
		done, err := session.MoveTask(f.t.Context(), id, api.Move{State: "done", Result: "completed"})
		testassert.False(f.t, err != nil || done.State != "done", "completion of %s: %+v %v", id, done, err)
	}
}

func TestGroupDeliveryLeaseHandoff(t *testing.T) {
	for _, cut := range []integrationCut{
		{name: "intent-before-push", action: "pushing", phase: "pushing", committed: true},
		{name: "push-before-confirm", action: "confirm", phase: "pushing", pushed: true},
		{name: "committed-response-lost", action: "confirm", phase: "integrated", committed: true, pushed: true},
	} {
		t.Run(cut.name, func(t *testing.T) { testDeliveryHandoff(t, cut) })
	}
}

func testDeliveryHandoff(t *testing.T, cut integrationCut) {
	t.Helper()
	ctx := t.Context()
	g := newClaimedDeliveryGroup(t, "20261209-handoff-group")
	f := g.f
	type savedCall struct {
		key   string
		input api.IntegrationCommand
	}
	calls := make(chan savedCall, 1)
	archived, first, wantLog := interruptReviewedGroup(t, g, cut, func(key string, input api.IntegrationCommand) {
		select {
		case calls <- savedCall{key, input}:
		default:
			t.Error("more than one action at interruption")
		}
	})
	var oldCall savedCall
	select {
	case oldCall = <-calls:
	default:
		t.Fatal("missing interrupted action")
	}
	testassert.False(t, oldCall.key == "" || oldCall.input.Action != cut.action, "incorrect interrupted action")
	cred, found, err := f.a.Credential(first.ID)
	testassert.False(t, err != nil || !found || cred.ResourceKind != "integration" || cred.ExecutionID != first.Request.ExecutionID || cred.Generation != first.Generation, "original integration lease: %v", err)

	ref := g.options.TargetRef
	beforeHandoffLog := f.targetLog(ref)
	grant := handoffCoordinator(t, g)
	prior := currentIntegration(t, g)
	// Retry while the service still has the original target generation. This
	// isolates loss of the coordinator from subsequent target replacement.
	if cut.phase != "integrated" {
		_, err := f.a.Integrate(ctx, f.first, g.options)
		testassert.True(t, api.IsCode(err, api.CodeLeaseInvalid), "former coordinator retry before replacement: %v", err)
	}
	got := currentIntegration(t, g)
	testassert.False(t, !reflect.DeepEqual(got, prior) || !slices.Equal(f.targetLog(ref), beforeHandoffLog), "former coordinator changed the original delivery: %+v", got)
	checkRestartReceipts(t, g, first, cut.phase == "integrated")
	oldOwner := g.owners[0]
	successor := g.takeOver(t, 0)
	testassert.False(t, successor.Generation != oldOwner.Generation+1 || successor.ExecutionID == oldOwner.ExecutionID, "member did not change generation")
	if _, err := f.b.Project.TaskIntegration(ctx, g.ids[0]); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("prior receipt carried to successor: %v", err)
	}
	g.redeliver(t, g.ids[0], successor)
	nextOptions := g.options
	nextOptions.OperationID = "deliver-after-handoff"
	final, err := f.b.Integrate(ctx, f.second, nextOptions)
	testassert.False(t, err != nil || final.Phase != "integrated" || final.ObservedTarget != f.commit, "successor delivery: %+v %v", final, err)
	testassert.False(t, final.Generation != first.Generation+1 || final.Request.ExecutionID == first.Request.ExecutionID || final.AuthorityGeneration != grant.Claim.Generation || final.Request.ActorExecutionID != grant.Claim.ExecutionID || final.Request.AlreadyContained != cut.pushed, "successor delivery: %+v %v", final, err)
	testassert.False(t, cut.pushed && !slices.Equal(beforeHandoffLog, wantLog), "target was not advanced at handoff: %v", beforeHandoffLog)
	testassert.True(t, slices.Equal(f.targetLog(ref), wantLog), "unexpected target history after successor delivery")
	checkRestartReceipts(t, g, final, true)
	named := map[string]uint64{}
	for _, m := range final.Request.Members {
		if m.DeliveryCommit != "" {
			named[m.TaskID] = m.Generation
		}
	}
	testassert.False(t, len(final.Request.Members) != 3 || !reflect.DeepEqual(named, map[string]uint64{g.ids[0]: successor.Generation, g.ids[1]: g.owners[1].Generation}), "successor roster: %+v", final.Request.Members)

	// The disconnected predecessor first recovers its committed result after
	// replacement and a restart. Record the history GET to rule out a local hit.
	if cut.phase == "integrated" {
		f.restartServer(0)
	}
	var historyReads atomic.Int32
	historyPath := "/integrations/" + first.ID + "/executions/" + first.Request.ExecutionID
	f.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, historyPath) {
			historyReads.Add(1)
		}
		return false
	}
	late, err := f.a.Integrate(ctx, f.first, g.options)
	f.intercept = nil
	if cut.phase == "integrated" {
		if err != nil || historyReads.Load() == 0 || !reflect.DeepEqual(late, first) {
			t.Fatalf("historical restart recovery: reads=%d result=%+v error=%v", historyReads.Load(), late, err)
		}
	} else if err == nil || err.Error() != config.Text("remote.integration_members_changed") {
		t.Fatalf("replaced operation: %+v %v", late, err)
	}
	// Replay exactly the request that was interrupted, including its original
	// idempotency key. A committed push intent or confirmation has an immutable
	// response. An uncommitted command belongs to the predecessor generation.
	reply, err := f.a.Project.IntegrationAction(ctx, oldCall.key, first.ID, oldCall.input, *cred.Claim())
	if cut.committed {
		testassert.False(t, err != nil || !reflect.DeepEqual(reply, first), "saved action result: %+v %v", reply, err)
	} else if !api.IsCode(err, api.CodeTakenOver) {
		t.Fatalf("superseded confirmation: %v", err)
	}
	testassert.True(t, reflect.DeepEqual(currentIntegration(t, g), final), "late operation changed the target record")
	before, err := f.b.Project.Show(ctx, g.ids[0])
	testassert.False(t, err != nil || before.State != "review", "successor card before late move: %+v %v", before, err)
	_, err = f.a.Project.Move(ctx, "", g.ids[0], api.Move{State: "done", Result: "completed"}, oldOwner.Claim())
	testassert.True(t, api.IsCode(err, api.CodeTakenOver), "old member completion: %v", err)
	after, err := f.b.Project.Show(ctx, g.ids[0])
	testassert.False(t, err != nil || after.Revision != before.Revision || after.State != before.State || after.Text != before.Text, "late completion changed successor card", err)
	done := []api.Task{g.finishRedelivery(t, g.ids[0], successor, final), g.moveDone(t, 1)}
	for _, card := range done {
		testassert.False(t, card.State != "done" || !strings.Contains(card.Text, "- RESULT: completed"), "member not completed: %+v", card)
	}
	replay, err := f.b.Integrate(ctx, f.second, nextOptions)
	testassert.False(t, err != nil || !reflect.DeepEqual(replay, final), "successor replay: %+v %v", replay, err)
	for _, card := range done {
		stored, err := f.b.Project.Show(ctx, card.TaskID)
		testassert.False(t, err != nil || stored.Revision != card.Revision || stored.State != card.State || stored.Text != card.Text, "replay changed completed card %s: %v", card.TaskID, err)
	}
	checkRestartReceipts(t, g, final, true)
	excluded, err := f.b.Project.Show(ctx, g.ids[2])
	testassert.False(t, err != nil || excluded.State != "archived" || excluded.Revision != archived.Revision || excluded.Text != archived.Text || f.targetHead() != f.commit || !slices.Equal(f.targetLog(ref), wantLog), "handoff changed archived card or repeated target advancement", err)
}

func handoffCoordinator(t *testing.T, g *redeliverGroup) api.GroupGrant {
	t.Helper()
	f, ctx := g.f, t.Context()
	// The running server's clock passes the old leases' deadlines. No service
	// restart extends those leases and neither disconnected holder renews.
	view, err := f.b.Project.Group(ctx, g.group)
	testassert.False(t, err != nil || view.Claim == nil || view.Checkpoint == nil, "original coordinator: %+v %v", view, err)
	request := board.CoordinatorClaim{GroupID: g.group, Members: g.ids, Owner: "successor", Token: "successor-session", Basis: "continue the authorized group delivery", ExpectedRevision: view.Checkpoint.Revision, ExpectedEpoch: view.Checkpoint.Authority.Epoch}
	if _, err := f.b.AcquireCoordinator(ctx, request, "authorized handoff"); !api.IsCode(err, api.CodeLeaseActive) {
		t.Fatalf("live coordinator preemption: %v", err)
	}
	f.advanceClock(2 * api.DefaultTTL)
	grant, err := f.b.AcquireCoordinator(ctx, request, "authorized handoff")
	testassert.False(t, err != nil || grant.Claim.Generation != view.Claim.Generation+1 || grant.Claim.ExecutionID == view.Claim.ExecutionID, "successor coordinator: %+v %v", grant.Claim, err)
	return grant
}
