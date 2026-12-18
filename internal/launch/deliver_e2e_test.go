package launch

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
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
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type deliverRepoMode int

const (
	deliverModeOrigin deliverRepoMode = iota
	deliverModeLocal
	deliverModeUnregistered
)

type recordedDeliverWrite struct {
	method string
	path   string
}

type deliverTestEnv struct {
	t          *testing.T
	root       string
	bareDir    string
	mainDir    string
	taskDir    string
	cfgPath    string
	cfg        *config.Config
	srv        *server.Server
	httpServer *httptest.Server
	session    *remote.Session
	base       string
	mu         sync.Mutex
	writes     []recordedDeliverWrite
}

func newDeliverTestEnv(t *testing.T, mode deliverRepoMode, branch string) *deliverTestEnv {
	t.Helper()
	useDeliverTestEnglish(t)
	prevWorker := ensureRemoteWorker
	ensureRemoteWorker = func(string) (string, error) { return "", nil }
	t.Cleanup(func() { ensureRemoteWorker = prevWorker })

	root := t.TempDir()
	cfgPath := filepath.Join(root, "config.json")
	clientHome := filepath.Join(root, "client")
	t.Setenv(config.EnvConfig, cfgPath)
	t.Setenv(remote.EnvClientHome, clientHome)
	t.Setenv(board.EnvBoardDir, filepath.Join(root, "forbidden-board"))
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")

	srv, err := server.Open(server.Options{
		DataDir: filepath.Join(root, "server"),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })

	env := &deliverTestEnv{
		t:       t,
		root:    root,
		cfgPath: cfgPath,
		srv:     srv,
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			env.mu.Lock()
			env.writes = append(env.writes, recordedDeliverWrite{method: r.Method, path: r.URL.Path})
			env.mu.Unlock()
		}
		srv.Handler().ServeHTTP(w, r)
	})
	env.httpServer = httptest.NewServer(handler)
	t.Cleanup(env.httpServer.Close)

	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.AgentLanguage = "en"
	cfg.Server.URL = env.httpServer.URL
	cfg.Project.Name = "demo"
	cfg.Git.BranchMode = config.GitBranchModeMainOnly
	_, err = config.Save(cfg)
	testassert.NoErr(t, err)
	env.cfg = cfg

	if mode == deliverModeUnregistered {
		workDir := filepath.Join(root, "plain")
		testassert.NoErr(t, os.MkdirAll(workDir, 0o700))
		env.mainDir = workDir
		env.taskDir = workDir
		session, err := remote.Open(t.Context(), cfg, workDir)
		testassert.NoErr(t, err)
		session.WorkerStarter = func(string) error { return nil }
		env.session = session
		return env
	}

	mainDir := filepath.Join(root, "main-repo")
	testkit.InitGitRepo(t, testkit.WithDir(mainDir), testkit.WithBranch(branch), testkit.WithInitialCommit("initial"))
	env.mainDir = mainDir
	env.base = deliverTestGit(t, mainDir, "rev-parse", "HEAD")

	if mode == deliverModeOrigin {
		bareDir := filepath.Join(root, "origin.git")
		testkit.InitGitRepo(t, testkit.WithDir(bareDir), testkit.WithBare())
		deliverTestGit(t, mainDir, "remote", "add", "origin", bareDir)
		deliverTestGit(t, mainDir, "push", "-u", "origin", branch)
		env.bareDir = bareDir
		session, err := remote.Open(t.Context(), cfg, mainDir)
		testassert.NoErr(t, err)
		session.WorkerStarter = func(string) error { return nil }
		env.session = session
	} else {
		session, err := remote.OpenWith(t.Context(), cfg, mainDir, remote.OpenOptions{LocalBinding: true})
		testassert.NoErr(t, err)
		session.WorkerStarter = func(string) error { return nil }
		env.session = session
	}
	return env
}

func deliverTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "LC_ALL=C", "LC_MESSAGES=C")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func deliverTestCommitFile(t *testing.T, dir, name, content, message string) string {
	t.Helper()
	full := filepath.Join(dir, name)
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(full), 0o700))
	testassert.NoErr(t, os.WriteFile(full, []byte(content), 0o600))
	deliverTestGit(t, dir, "add", name)
	deliverTestGit(t, dir, "commit", "-m", message)
	return deliverTestGit(t, dir, "rev-parse", "HEAD")
}

func (e *deliverTestEnv) resetWrites() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.writes = nil
}

func (e *deliverTestEnv) recordedWrites() []recordedDeliverWrite {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]recordedDeliverWrite, len(e.writes))
	copy(out, e.writes)
	return out
}

func (e *deliverTestEnv) createCard(slug, group, targetBranch string, state string, saveCred bool, recordWorktree bool) (api.Task, remote.Credential, string) {
	e.t.Helper()
	task, err := e.session.Project.NewTask(e.t.Context(), "", api.NewTask{
		Type:     "feature",
		Slug:     slug,
		Title:    "Deliver test " + slug,
		Language: "en",
	})
	testassert.NoErr(e.t, err)

	branchName := "kander-task/" + e.session.Info.ID + "/" + task.TaskID + "/g1"
	taskDir := e.mainDir
	if e.bareDir != "" || api.IsLocalRemote(e.session.Info.Remote) {
		taskDir = filepath.Join(e.root, "wt-"+slug)
		deliverTestGit(e.t, e.mainDir, "worktree", "add", "-b", branchName, taskDir, e.base)
		e.taskDir = taskDir
	}

	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	if group != "" {
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	} else {
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	}
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: "+branchName, 1)
	if targetBranch != "" {
		text = strings.Replace(text, "- TASK_BRANCH: "+branchName, "- TASK_BRANCH: "+branchName+"\n- INTEGRATION_TARGET: "+targetBranch, 1)
	}

	task, err = e.session.Project.PutDocument(e.t.Context(), "", task.TaskID, api.Document{
		Path:             "spec.md",
		Text:             text,
		ExpectedRevision: task.Revision,
	}, nil)
	testassert.NoErr(e.t, err)

	if state == "backlog" {
		return task, remote.Credential{}, taskDir
	}

	task, err = e.session.Project.Move(e.t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(e.t, err)
	if state == "todo" {
		return task, remote.Credential{}, taskDir
	}

	if state == "archived" {
		task, err = e.session.Project.Move(e.t.Context(), "", task.TaskID, api.Move{
			State:    "archived",
			Result:   "cancelled",
			Reason:   "test cancel",
			Decision: "user-decision",
		}, nil)
		testassert.NoErr(e.t, err)
		return task, remote.Credential{}, taskDir
	}

	if state == "trash" {
		task, err = e.session.Project.Move(e.t.Context(), "", task.TaskID, api.Move{
			State:    "trash",
			Result:   "trashed",
			Reason:   "test trash",
			Decision: "user-decision",
		}, nil)
		testassert.NoErr(e.t, err)
		return task, remote.Credential{}, taskDir
	}

	grant, err := e.session.Project.Claim(e.t.Context(), "", task.TaskID, api.ClaimRequest{
		BranchMode:     e.cfg.Git.BranchMode,
		PolicyRevision: e.session.PolicyRevision(),
		ClientID:       e.session.Client.ClientID(),
		ExecutionID:    "x-" + slug,
		Owner:          "codex",
	})
	testassert.NoErr(e.t, err)
	cred := remote.Credential{
		ServerURL:     e.session.ServerURL,
		ClientID:      e.session.Client.ClientID(),
		ProjectID:     e.session.Info.ID,
		TaskID:        task.TaskID,
		ExecutionID:   grant.Claim.ExecutionID,
		Generation:    grant.Claim.Generation,
		Token:         grant.Token,
		RenewedAt:     grant.Claim.RenewedAt,
		TTL:           grant.TTL,
		RenewInterval: grant.RenewInterval,
		Branch:        branchName,
		BaseCommit:    e.base,
	}
	if recordWorktree {
		cred.Worktree = taskDir
	}
	if saveCred {
		testassert.NoErr(e.t, e.session.SaveCredential(cred))
	}
	shown, err := e.session.Project.Show(e.t.Context(), task.TaskID)
	testassert.NoErr(e.t, err)
	return shown, cred, taskDir
}

func (e *deliverTestEnv) createPlan(taskID, base, commit string, sealed, closeBatch bool) (string, string) {
	e.t.Helper()
	planID := "plan-" + taskID
	batchID := "batch-" + taskID
	naReason := "N/A: docs only"
	plan := board.ReviewPlan{
		Schema:         1,
		Sealed:         sealed,
		PlanID:         planID,
		Author:         "codex",
		Basis:          "no review role applies: docs only",
		CWD:            e.taskDir,
		ReportLanguage: "en",
		TaskIDs:        []string{taskID},
		Batches: []board.ReviewPlanBatch{{
			BatchID:      batchID,
			TaskIDs:      []string{taskID},
			Base:         base,
			TargetCommit: commit,
			Requirements: map[string]string{"PMQA": naReason, "Security": naReason},
		}},
	}
	proof, err := e.session.ReviewAuthority(e.t.Context(), "review-plan", plan, plan.TaskIDs)
	testassert.NoErr(e.t, err)
	plan.PolicyRevision = e.session.PolicyRevision()
	sent, err := proof.WithPolicyRevision(plan.PolicyRevision)
	testassert.NoErr(e.t, err)
	_, err = e.session.Project.ReviewPlan(e.t.Context(), client.NewKey(), plan, sent)
	testassert.NoErr(e.t, err)

	if !closeBatch {
		return planID, batchID
	}

	rawAgg, err := e.session.AggregateReview(e.t.Context(), batchID)
	testassert.NoErr(e.t, err)
	var view board.ReviewBatchView
	testassert.NoErr(e.t, json.Unmarshal(rawAgg, &view))
	req := board.ReviewCloseRequest{
		BatchID:          batchID,
		ExpectedRevision: view.Batch.Revision,
		ViewHash:         board.ReviewViewDigest(view),
		Author:           "codex",
		Roles:            map[string]board.ReviewRoleConclusion{},
		ResolvedFailures: map[string]string{},
		Opinions:         []board.ReviewOpinion{},
	}
	edges, _, err := board.ReviewClosureEdges(view, req)
	testassert.NoErr(e.t, err)
	evidence := board.ReviewGitEvidence{
		CWD:        e.taskDir,
		Head:       commit,
		VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Edges:      edges,
	}
	if commit == "N/A" {
		evidence.NotApplicable = "no Git commits"
	} else if base == commit {
		evidence.NoDelivery = true
		evidence.ObservedHead = commit
	}
	payload := map[string]any{"request": req, "evidence": evidence}
	closeProof, err := e.session.ReviewAuthority(e.t.Context(), "review-close:"+batchID, payload, view.Batch.TaskIDs)
	testassert.NoErr(e.t, err)
	_, err = e.session.Project.ReviewClose(e.t.Context(), client.NewKey(), payload, closeProof)
	testassert.NoErr(e.t, err)
	return planID, batchID
}

func (e *deliverTestEnv) pushRemoteTaskBranch(dir, taskID, suffix, refSpec string) string {
	e.t.Helper()
	branch := "kander-task/" + e.session.Info.ID + "/" + taskID + "/" + suffix
	deliverTestGit(e.t, dir, "push", "origin", refSpec+":refs/heads/"+branch)
	return branch
}

func (e *deliverTestEnv) listRemoteTaskBranches(taskID string) []string {
	e.t.Helper()
	prefix := "refs/heads/kander-task/" + e.session.Info.ID + "/" + taskID + "/"
	out := deliverTestGit(e.t, e.mainDir, "ls-remote", "--heads", "origin", prefix+"*")
	var branches []string
	for line := range strings.Lines(out) {
		_, ref, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if ok && strings.HasPrefix(ref, prefix) {
			branches = append(branches, strings.TrimPrefix(ref, "refs/heads/"))
		}
	}
	return branches
}

func TestDeliverRejectionsAndAlreadyDone(t *testing.T) {
	t.Run("non-working non-review states rejected without writes", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		for _, state := range []string{"backlog", "todo", "archived", "trash"} {
			task, _, taskDir := env.createCard("state-"+state, "", "", state, false, true)
			env.resetWrites()
			_, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-1")
			testassert.Err(t, err)
			testassert.Eq(t, len(env.recordedWrites()), 0, "state %s must not write", state)
		}
	})

	t.Run("task group member rejected naming orchestrator without writes", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("grouped", "20261218-demo-group", "", "working", true, true)
		env.resetWrites()
		_, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-1")
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "orchestrator")
		testassert.Eq(t, len(env.recordedWrites()), 0, "grouped rejection must not write")
	})

	t.Run("missing holder credential rejected naming holder host without writes", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("no-cred", "", "", "working", false, true)
		env.resetWrites()
		_, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-1")
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "holder host")
		testassert.Eq(t, len(env.recordedWrites()), 0, "holder rejection must not write")
	})

	t.Run("done card exits 0 without writes", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, cred, taskDir := env.createCard("done-card", "", "", "working", true, true)
		env.createPlan(task.TaskID, "N/A", "N/A", true, true)
		task, err := env.session.Project.Show(t.Context(), task.TaskID)
		testassert.NoErr(t, err)
		text := strings.Replace(task.Text, "## SUMMARY\n", "## SUMMARY\n\nCompleted cleanly.\n", 1)
		task, err = env.session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, cred.Claim())
		testassert.NoErr(t, err)
		_, err = env.session.Client.Project(env.session.Info.ID).RecordResiduals(t.Context(), client.NewKey(), task.TaskID, api.ResidualRecord{None: true}, cred.Claim())
		testassert.NoErr(t, err)
		_, err = env.session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "done", Result: "completed"}, cred.Claim())
		testassert.NoErr(t, err)

		env.resetWrites()
		t.Chdir(taskDir)
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(NewDeliverCommand(), task.TaskID, "--decision", "ref-1")
		})
		testassert.Eq(t, code, 0, "done card must exit 0: stderr=%q", stderr)
		testassert.Contains(t, stdout, "no remaining steps")
		for _, w := range env.recordedWrites() {
			testassert.Eq(t, w.path, "/api/v1/projects", "done card must not send writes beyond RegisterBinding: %+v", w)
		}

		env.resetWrites()
		root := command.NewRoot()
		root.AddCommand(NewDeliverCommand())
		code, stdout, stderr = commandtest.Capture(func() int {
			return command.Execute(root, []string{"deliver", task.TaskID, "--decision", "ref-1", "--json"})
		})
		testassert.Eq(t, code, 0, "done card --json must exit 0: stderr=%q", stderr)
		var decoded deliverResult
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &decoded))
		testassert.True(t, decoded.AlreadyDone)
		testassert.Eq(t, len(decoded.Remaining), 0)
	})

	t.Run("unregistered repository rejects before writes beyond RegisterBinding", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeUnregistered, "main")
		task, _, _ := env.createCard("unbound-repo", "", "", "working", true, false)
		env.resetWrites()
		t.Chdir(env.mainDir)
		code, _, stderr := commandtest.Capture(func() int {
			return commandtest.Run(NewDeliverCommand(), task.TaskID, "--decision", "ref-1")
		})
		testassert.Eq(t, code, 1, "unregistered remote must fail")
		testassert.Contains(t, stderr, "rules/snippets/git-integrate.md")
		testassert.Contains(t, stderr, "Integration and Cleanup")
		testassert.Contains(t, stderr, "Cleanup Preconditions")
		testassert.Contains(t, stderr, "working")
		testassert.Contains(t, stderr, "IMPLEMENTATION")
		testassert.Contains(t, stderr, "kander move "+task.TaskID+" done --result completed")
		for _, w := range env.recordedWrites() {
			testassert.Eq(t, w.path, "/api/v1/projects", "unexpected server write: %+v", w)
		}
	})

	t.Run("unclosed batch and unsealed plan and no-delivery plan rejected without writes", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task1, _, taskDir1 := env.createCard("unclosed", "", "", "working", true, true)
		c1 := deliverTestCommitFile(t, taskDir1, "a.txt", "hello\n", "add a")
		env.createPlan(task1.TaskID, env.base, c1, false, false)
		env.resetWrites()
		_, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir1, task1.TaskID, "ref-1")
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "kander review finish")
		testassert.Eq(t, len(env.recordedWrites()), 0)

		task2, _, taskDir2 := env.createCard("unsealed", "", "", "working", true, true)
		c2 := deliverTestCommitFile(t, taskDir2, "b.txt", "hello\n", "add b")
		env.createPlan(task2.TaskID, env.base, c2, false, true)
		env.resetWrites()
		_, err = executeDeliver(t.Context(), env.session, env.cfg, taskDir2, task2.TaskID, "ref-1")
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "kander review extend-plan")
		testassert.Contains(t, err.Error(), "seal")
		testassert.Eq(t, len(env.recordedWrites()), 0)

		task3, _, taskDir3 := env.createCard("no-delivery", "", "", "working", true, true)
		env.createPlan(task3.TaskID, "N/A", "N/A", true, true)
		env.resetWrites()
		_, err = executeDeliver(t.Context(), env.session, env.cfg, taskDir3, task3.TaskID, "ref-1")
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "kander residual record "+task3.TaskID)
		testassert.Contains(t, err.Error(), "kander move "+task3.TaskID+" done --result completed")
		testassert.Eq(t, len(env.recordedWrites()), 0)
	})
}

func TestDeliverOriginEndToEndAndWorktreeSources(t *testing.T) {
	t.Run("recorded worktree from outside cwd", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "v2")
		task, _, taskDir := env.createCard("origin-e2e", "", "v2", "working", true, true)
		commit := deliverTestCommitFile(t, taskDir, "feature.txt", "ok\n", "implement feature")
		env.createPlan(task.TaskID, env.base, commit, true, true)
		ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)
		otherBranch := env.pushRemoteTaskBranch(taskDir, "20261218-other-task", "g1", env.base)

		outsideDir := t.TempDir()
		res, err := executeDeliver(t.Context(), env.session, env.cfg, outsideDir, task.TaskID, "user-approved")
		testassert.NoErr(t, err)

		testassert.Eq(t, res.Commit, commit)
		testassert.Eq(t, res.Target, "v2")
		testassert.Eq(t, res.TargetRef, "refs/heads/v2")
		testassert.Eq(t, res.Steps.ResolveTarget, deliverStepPerformed)
		testassert.Eq(t, res.Steps.CheckDelivery, deliverStepPerformed)
		testassert.Eq(t, res.Steps.PublishDelivery, deliverStepPerformed)
		testassert.Eq(t, res.Steps.Integrate, deliverStepPerformed)
		testassert.Eq(t, res.Steps.VerifyAndSync, deliverStepPerformed)
		testassert.Eq(t, res.Steps.CleanupRemote, deliverStepPerformed)
		testassert.True(t, res.Integration != nil && res.Integration.ID == api.IntegrationID("refs/heads/v2") && res.Integration.Containment == api.IntegrationFastForward)
		testassert.True(t, res.LocalSync != nil && res.LocalSync.Status == deliverSyncSynced)
		testassert.Eq(t, len(res.DeletedRemoteBranches), 1)
		testassert.Eq(t, res.DeletedRemoteBranches[0], ownBranch)
		testassert.Eq(t, len(res.KeptRemoteBranches), 0)
		testassert.Eq(t, len(res.Remaining), 4)

		remoteTarget := strings.Fields(deliverTestGit(t, env.mainDir, "ls-remote", "--heads", "origin", "refs/heads/v2"))[0]
		testassert.Eq(t, remoteTarget, commit, "origin/v2 must contain commit")
		localTarget := deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/v2")
		testassert.Eq(t, localTarget, commit, "local v2 must be fast-forwarded")
		testassert.Eq(t, len(env.listRemoteTaskBranches(task.TaskID)), 0, "own remote task branch must be deleted")
		otherPresent := deliverTestGit(t, env.mainDir, "ls-remote", "--heads", "origin", "refs/heads/"+otherBranch)
		testassert.True(t, otherPresent != "", "other card branch must remain untouched")

		text := formatDeliverText(res)
		testassert.Contains(t, text, task.TaskID)
		testassert.Contains(t, text, res.Integration.ID)
		testassert.Contains(t, text, "kander residual record "+task.TaskID)
		testassert.Contains(t, text, "kander move "+task.TaskID+" done --result completed")
	})

	t.Run("empty credential worktree falls back to cwd and emits JSON", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("cwd-fallback", "", "", "working", true, false)
		commit := deliverTestCommitFile(t, taskDir, "cwd.txt", "ok\n", "implement in cwd")
		env.createPlan(task.TaskID, env.base, commit, true, true)
		t.Chdir(taskDir)

		root := command.NewRoot()
		root.AddCommand(NewDeliverCommand())
		code, stdout, stderr := commandtest.Capture(func() int {
			return command.Execute(root, []string{"deliver", task.TaskID, "--decision", "user-approved", "--json"})
		})
		testassert.Eq(t, code, 0, "json deliver must exit 0: stderr=%q", stderr)
		testassert.Eq(t, stderr, "", "json deliver stderr must be empty")
		var res deliverResult
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &res))
		testassert.Eq(t, res.TaskID, task.TaskID)
		testassert.Eq(t, res.Commit, commit)
		testassert.Eq(t, res.Target, "main")
		testassert.Eq(t, res.Steps.PublishDelivery, deliverStepPerformed)
		testassert.Eq(t, res.Steps.Integrate, deliverStepPerformed)
		testassert.True(t, res.Integration != nil && res.Integration.ID != "" && res.Integration.Containment == api.IntegrationFastForward)
		testassert.True(t, res.LocalSync != nil && res.LocalSync.Status == deliverSyncSynced)
		testassert.Eq(t, len(res.Remaining), 4)
		testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), commit)
	})
}

func TestDeliverLocalBoundEndToEndNeverPushes(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeLocal, "main")
	sentinelBare := filepath.Join(env.root, "sentinel-origin.git")
	testkit.InitGitRepo(t, testkit.WithDir(sentinelBare), testkit.WithBare())
	deliverTestGit(t, env.mainDir, "remote", "add", "origin", sentinelBare)
	deliverTestGit(t, env.mainDir, "push", "origin", "main")

	task, _, taskDir := env.createCard("local-e2e", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "local.txt", "local change\n", "local feature")
	env.createPlan(task.TaskID, env.base, commit, true, true)
	keptRemoteBranch := "kander-task/" + env.session.Info.ID + "/" + task.TaskID + "/g1"
	deliverTestGit(t, taskDir, "push", "origin", commit+":refs/heads/"+keptRemoteBranch)
	beforeRefs := deliverTestGit(t, sentinelBare, "show-ref")

	res, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "local-ref")
	testassert.NoErr(t, err)
	testassert.Eq(t, res.Steps.Integrate, deliverStepPerformed)
	testassert.Eq(t, res.Steps.VerifyAndSync, deliverStepPerformed)
	testassert.Eq(t, res.Steps.CleanupRemote, deliverStepNotApplicable)
	testassert.True(t, res.LocalSync != nil && res.LocalSync.Status == deliverSyncNotApplicable)
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), commit)

	afterRefs := deliverTestGit(t, sentinelBare, "show-ref")
	testassert.Eq(t, afterRefs, beforeRefs, "local-bound deliver must never push or delete remote refs")
}

func TestDeliverStep2ReviewRequiredAndFail(t *testing.T) {
	t.Run("review-required stops before writes and rerun skips step 2 after manual move", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("over-limit", "", "", "working", true, true)
		var big bytes.Buffer
		for range 1005 {
			big.WriteString("line\n")
		}
		commit := deliverTestCommitFile(t, taskDir, "big.txt", big.String(), "add big file")
		env.createPlan(task.TaskID, env.base, commit, true, true)

		env.resetWrites()
		_, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-1")
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "review-required")
		testassert.Contains(t, err.Error(), "big.txt")
		testassert.Contains(t, err.Error(), "KANDER-CODE-RULES.md")
		testassert.Contains(t, err.Error(), "kander move "+task.TaskID+" review --delivery-commit "+commit)
		testassert.Eq(t, len(env.recordedWrites()), 0, "review-required must not write to server")

		_, err = env.session.MoveTask(t.Context(), task.TaskID, api.Move{State: "review", DeliveryCommit: commit})
		testassert.NoErr(t, err)

		res, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-1")
		testassert.NoErr(t, err)
		testassert.Eq(t, res.Steps.CheckDelivery, deliverStepAlreadyDone)
		testassert.Eq(t, res.Steps.PublishDelivery, deliverStepAlreadyDone)
		testassert.Eq(t, res.Steps.Integrate, deliverStepPerformed)
	})

	t.Run("diff check failure stops before writes", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("diff-fail", "", "", "working", true, true)
		commit := deliverTestCommitFile(t, taskDir, "bad.txt", "trailing space   \n", "trailing space")
		env.createPlan(task.TaskID, env.base, commit, true, true)

		env.resetWrites()
		_, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-1")
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "bad.txt")
		testassert.Eq(t, len(env.recordedWrites()), 0, "diff check failure must not write")
	})
}

func TestDeliverDecisionMismatchPrecheckBeforeWrites(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeOrigin, "main")
	task, _, taskDir := env.createCard("decision-mismatch", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "a.txt", "hello\n", "add a")
	env.createPlan(task.TaskID, env.base, commit, true, true)

	opID := deliverOperationID(task.TaskID, task.Claim.Generation, commit)
	journal, fresh, err := env.session.BeginAction("integration", opID)
	testassert.NoErr(t, err)
	testassert.True(t, fresh)
	saved, err := json.Marshal(savedIntegrationOperation{
		Schema: 1,
		Options: remote.IntegrationOptions{
			OperationID: opID,
			Purpose:     "deliver",
			TargetRef:   "refs/heads/main",
			Commit:      commit,
			TaskID:      task.TaskID,
			Decision:    "original-decision-ref",
		},
	})
	testassert.NoErr(t, err)
	journal.Value.Phase = "pending"
	journal.Value.Result = saved
	testassert.NoErr(t, journal.Save())
	testassert.NoErr(t, journal.Close())

	env.resetWrites()
	_, err = executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "different-decision-ref")
	testassert.Err(t, err)
	testassert.Contains(t, err.Error(), "original-decision-ref")
	testassert.NotContains(t, err.Error(), config.Text("remote.integration_operation_changed"))
	testassert.Eq(t, len(env.recordedWrites()), 0, "decision mismatch must refuse before any write")
}

func TestDeliverConflictAndManualViaCommitRerun(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeOrigin, "main")
	task, _, taskDir := env.createCard("conflict-via", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "shared.txt", "task version\n", "task change")
	env.createPlan(task.TaskID, env.base, commit, true, true)
	ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

	foreign := deliverTestCommitFile(t, env.mainDir, "shared.txt", "main version\n", "conflicting main change")
	deliverTestGit(t, env.mainDir, "push", "origin", "main")

	originRefsBefore := deliverTestGit(t, env.bareDir, "for-each-ref")
	gitLog := installFakeGit(t)
	env.resetWrites()

	_, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-conflict")
	testassert.Err(t, err)
	testassert.Contains(t, err.Error(), "rules/snippets/git-integrate.md")
	testassert.Contains(t, err.Error(), "via_commit")
	testassert.Contains(t, err.Error(), "kander move")
	testassert.Eq(t, len(fakeGitCalls(t, gitLog, "push")), 0, "conflict from working must execute zero git push calls")
	testassert.Eq(t, deliverTestGit(t, env.bareDir, "for-each-ref"), originRefsBefore, "conflict from working must not push any ref to origin")
	testassert.Eq(t, len(env.recordedWrites()), 0, "conflict preflight from working must make zero server writes")

	_, err = env.session.MoveTask(t.Context(), task.TaskID, api.Move{State: "review", DeliveryCommit: commit})
	testassert.NoErr(t, err)
	originRefsAfterReview := deliverTestGit(t, env.bareDir, "for-each-ref")
	testassert.NoErr(t, os.WriteFile(gitLog, nil, 0o600))
	_, err = executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-conflict")
	testassert.Err(t, err)
	testassert.Contains(t, err.Error(), "rules/snippets/git-integrate.md")
	testassert.Contains(t, err.Error(), "via_commit")
	testassert.Eq(t, len(fakeGitCalls(t, gitLog, "push")), 0, "conflict from review must execute zero git push calls")
	testassert.Eq(t, deliverTestGit(t, env.bareDir, "for-each-ref"), originRefsAfterReview, "conflict from review must not mutate any origin ref")

	remoteHeadAfterConflict := strings.Fields(deliverTestGit(t, env.mainDir, "ls-remote", "--heads", "origin", "refs/heads/main"))[0]
	testassert.Eq(t, remoteHeadAfterConflict, foreign, "conflict must not push to target")

	deliverTestGit(t, taskDir, "fetch", "origin", "main")
	cmd := exec.Command("git", "merge", "--no-edit", "origin/main")
	cmd.Dir = taskDir
	_ = cmd.Run()
	testassert.NoErr(t, os.WriteFile(filepath.Join(taskDir, "shared.txt"), []byte("resolved version\n"), 0o600))
	deliverTestGit(t, taskDir, "add", "shared.txt")
	deliverTestGit(t, taskDir, "commit", "-m", "resolve conflict")
	mergeCommit := deliverTestGit(t, taskDir, "rev-parse", "HEAD")
	deliverTestGit(t, taskDir, "push", "origin", "HEAD:refs/heads/"+ownBranch)

	_, err = env.session.Integrate(t.Context(), taskDir, remote.IntegrationOptions{
		OperationID: "manual-via-op-1",
		Purpose:     "deliver",
		TargetRef:   "refs/heads/main",
		Commit:      commit,
		TaskID:      task.TaskID,
		ViaCommit:   mergeCommit,
		Decision:    "manual-decision",
	})
	testassert.NoErr(t, err)

	res, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "completely-different-decision")
	testassert.NoErr(t, err)
	testassert.Eq(t, res.Steps.CheckDelivery, deliverStepAlreadyDone)
	testassert.Eq(t, res.Steps.PublishDelivery, deliverStepAlreadyDone)
	testassert.Eq(t, res.Steps.Integrate, deliverStepAlreadyDone)
	testassert.Eq(t, res.Steps.VerifyAndSync, deliverStepPerformed)
	testassert.Eq(t, res.Steps.CleanupRemote, deliverStepPerformed)
	testassert.True(t, res.Integration != nil && res.Integration.Containment == api.IntegrationVia && res.Integration.ViaCommit == mergeCommit)
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), mergeCommit)
	testassert.Eq(t, len(env.listRemoteTaskBranches(task.TaskID)), 0)
}

func TestDeliverReplayedTargetNotAncestorRefusesStep5(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeOrigin, "main")
	task, _, taskDir := env.createCard("replayed-step5", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "replayed.txt", "replayed payload\n", "reviewed commit")
	env.createPlan(task.TaskID, env.base, commit, true, true)
	env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

	replayDir := filepath.Join(t.TempDir(), "replay-clone")
	deliverTestGit(t, t.TempDir(), "clone", "-q", env.bareDir, replayDir)
	deliverTestGit(t, replayDir, "config", "user.name", "Deliver Tester")
	deliverTestGit(t, replayDir, "config", "user.email", "deliver@example.com")
	deliverTestGit(t, replayDir, "fetch", "-q", taskDir, commit)
	deliverTestCommitFile(t, replayDir, "unrelated.txt", "unrelated\n", "foreign commit")
	deliverTestGit(t, replayDir, "cherry-pick", commit)
	deliverTestGit(t, replayDir, "push", "-q", "origin", "HEAD:refs/heads/main")

	_, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-replay")
	testassert.Err(t, err)
	testassert.Contains(t, err.Error(), commit)
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), env.base, "local main must not sync when C is not an ancestor")
	testassert.Eq(t, len(env.listRemoteTaskBranches(task.TaskID)), 1, "remote task branch must not be deleted when C is not an ancestor")
}

func TestDeliverRerunCleansPostConfirmAutoMergeRef(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeOrigin, "main")
	task, _, taskDir := env.createCard("automerge-cleanup", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "task-side.txt", "task\n", "task change")
	env.createPlan(task.TaskID, env.base, commit, true, true)
	ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

	deliverTestCommitFile(t, env.mainDir, "main-side.txt", "main\n", "non-conflicting main change")
	deliverTestGit(t, env.mainDir, "push", "origin", "main")

	_ = installFakeGit(t)
	sentinel := filepath.Join(t.TempDir(), "fail-automerge-delete-once")
	t.Setenv(envFakeGitFailOnce, sentinel+"|update-ref -d refs/kander/auto-merge/")

	_, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-automerge")
	testassert.Err(t, err)

	integrated, err := env.session.Project.TaskIntegration(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, integrated.Phase, "integrated")
	testassert.NotEq(t, deliverTestGit(t, taskDir, "for-each-ref", "refs/kander/auto-merge"), "", "private auto-merge ref must remain after interrupted cleanup")

	env.resetWrites()
	rerun, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-automerge")
	testassert.NoErr(t, err)
	testassert.Eq(t, rerun.Steps.Integrate, deliverStepAlreadyDone)
	testassert.Eq(t, rerun.Steps.VerifyAndSync, deliverStepPerformed)
	testassert.Eq(t, rerun.Steps.CleanupRemote, deliverStepPerformed)
	testassert.Eq(t, len(rerun.DeletedRemoteBranches), 1)
	testassert.Eq(t, rerun.DeletedRemoteBranches[0], ownBranch)
	testassert.Eq(t, len(env.recordedWrites()), 0, "rerun cleanup must not send server writes")
	testassert.Eq(t, deliverTestGit(t, taskDir, "for-each-ref", "refs/kander/auto-merge"), "", "rerun must clean leftover private auto-merge ref")
	testassert.Eq(t, len(env.listRemoteTaskBranches(task.TaskID)), 0)
}

func TestDeliverLocalCheckoutBlocked(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeLocal, "main")
	task, _, taskDir := env.createCard("checkout-blocked", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "blocked.txt", "from task\n", "add blocked file")
	env.createPlan(task.TaskID, env.base, commit, true, true)

	blockedPath := filepath.Join(env.mainDir, "blocked.txt")
	testassert.NoErr(t, os.WriteFile(blockedPath, []byte("untracked user file\n"), 0o600))

	opID := deliverOperationID(task.TaskID, task.Claim.Generation, commit)
	_, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-local")
	testassert.Err(t, err)
	code, msg := command.Describe(err)
	testassert.Eq(t, code, "integration_target_checkout_blocked")
	testassert.Contains(t, msg, "KANDER-GIT-RULES.md")
	testassert.Contains(t, msg, "Local Change Protection")
	testassert.Contains(t, msg, opID)

	raw, readErr := os.ReadFile(blockedPath)
	testassert.NoErr(t, readErr)
	testassert.Eq(t, string(raw), "untracked user file\n", "user file must not be discarded or stashed")
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "stash", "list"), "", "must not stash user changes")

	testassert.NoErr(t, os.Remove(blockedPath))

	res, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-local")
	testassert.NoErr(t, err)
	testassert.Eq(t, res.OperationID, opID)
	testassert.Eq(t, res.Steps.PublishDelivery, deliverStepAlreadyDone)
	testassert.Eq(t, res.Steps.Integrate, deliverStepPerformed)
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), commit)
}
