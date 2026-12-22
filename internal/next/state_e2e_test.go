package next

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/rules"
)

type stubProjectService struct {
	remote.ProjectService
	showFn            func(context.Context, string) (api.Task, error)
	reviewProgressFn  func(context.Context, string) (json.RawMessage, error)
	reviewResourceFn  func(context.Context, string, string) (json.RawMessage, error)
	reviewBatchViewFn func(context.Context, string) (json.RawMessage, error)
	taskIntegrationFn func(context.Context, string) (api.Integration, error)
	documentFn        func(context.Context, string, string) (api.Document, error)
	residualsFn       func(context.Context, client.ResidualFilter) (api.ResidualList, error)
	taskIntCalls      int
}

func (s *stubProjectService) Show(ctx context.Context, id string) (api.Task, error) {
	return s.showFn(ctx, id)
}

func (s *stubProjectService) ReviewProgress(ctx context.Context, task string) (json.RawMessage, error) {
	return s.reviewProgressFn(ctx, task)
}

func (s *stubProjectService) ReviewResource(ctx context.Context, kind, id string) (json.RawMessage, error) {
	return s.reviewResourceFn(ctx, kind, id)
}

func (s *stubProjectService) ReviewBatchView(ctx context.Context, batch string) (json.RawMessage, error) {
	return s.reviewBatchViewFn(ctx, batch)
}

func (s *stubProjectService) TaskIntegration(ctx context.Context, task string) (api.Integration, error) {
	s.taskIntCalls++
	return s.taskIntegrationFn(ctx, task)
}

func (s *stubProjectService) Document(ctx context.Context, id, path string) (api.Document, error) {
	return s.documentFn(ctx, id, path)
}

func (s *stubProjectService) Residuals(ctx context.Context, f client.ResidualFilter) (api.ResidualList, error) {
	return s.residualsFn(ctx, f)
}

type stubGitReader struct {
	isWorktree bool
	isWTErr    error
	head       string
	headErr    error
	hasOrigin  bool
	originErr  error
	isAnc      bool
	isAncErr   error
	mergeBase  string
	seenRef    string
	seenCommit string
}

func (g *stubGitReader) IsWorktree(_ context.Context, _ string) (bool, error) {
	return g.isWorktree, g.isWTErr
}

func (g *stubGitReader) Head(_ context.Context, _ string) (string, error) {
	return g.head, g.headErr
}

func (g *stubGitReader) HasOrigin(_ context.Context, _ string) (bool, error) {
	return g.hasOrigin, g.originErr
}

func (g *stubGitReader) IsAncestor(_ context.Context, _, commit, ref string) (bool, error) {
	g.seenCommit = commit
	g.seenRef = ref
	return g.isAnc, g.isAncErr
}

func (g *stubGitReader) MergeBase(_ context.Context, _, _, _ string) (string, error) {
	return g.mergeBase, nil
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	testassert.NoErr(t, err)
	return b
}

func TestCollectStateTaskIntegrationHandling(t *testing.T) {
	sealedProg, sealedPlan := sealedDeliveryPlan()
	cfg := config.DefaultConfig()
	cfg.Git.BranchMode = "main-only"

	makeStub := func(task api.Task, intErr error) *stubProjectService {
		return &stubProjectService{
			showFn:           func(context.Context, string) (api.Task, error) { return task, nil },
			reviewProgressFn: func(context.Context, string) (json.RawMessage, error) { return mustJSON(t, sealedProg), nil },
			reviewResourceFn: func(context.Context, string, string) (json.RawMessage, error) { return mustJSON(t, sealedPlan), nil },
			taskIntegrationFn: func(context.Context, string) (api.Integration, error) {
				return api.Integration{}, intErr
			},
		}
	}

	t.Run("unregistered_repo_not_found_treated_as_no_integration_record", func(t *testing.T) {
		task := api.Task{TaskID: testTaskID, State: "working", Revision: 10, Text: validBacklogCard(), Claim: standingClaim()}
		stub := makeStub(task, &api.Error{Code: api.CodeNotFound, Message: "no integration"})
		git := &stubGitReader{hasOrigin: false, isAnc: false, mergeBase: testBase}
		session := &remote.Session{Project: stub, Info: api.Project{ID: "p-1", Name: "demo", Remote: ""}}

		snap, err := collectState(t.Context(), session, cfg, git, testCWD, testTaskID)
		testassert.NoErr(t, err)
		res := Derive(snap)
		testassert.Eq(t, res.Phase, "integrate-manual", "phase")
		testassert.Eq(t, git.seenRef, "main", "local target ref without origin")
		testassert.Eq(t, stub.taskIntCalls, 1, "TaskIntegration called")
	})

	t.Run("transport_error_refuses", func(t *testing.T) {
		task := api.Task{TaskID: testTaskID, State: "working", Revision: 10, Text: validBacklogCard(), Claim: standingClaim()}
		stub := makeStub(task, errors.New("connection refused"))
		git := &stubGitReader{hasOrigin: false}
		session := &remote.Session{Project: stub, Info: api.Project{ID: "p-1", Name: "demo", Remote: ""}}

		_, err := collectState(t.Context(), session, cfg, git, testCWD, testTaskID)
		testassert.Err(t, err, "transport error must fail")
	})

	t.Run("not_ready_refuses", func(t *testing.T) {
		task := api.Task{TaskID: testTaskID, State: "working", Revision: 10, Text: validBacklogCard(), Claim: standingClaim()}
		stub := makeStub(task, &api.Error{Code: api.CodeNotReady, Message: "server starting"})
		git := &stubGitReader{hasOrigin: false}
		session := &remote.Session{Project: stub, Info: api.Project{ID: "p-1", Name: "demo", Remote: ""}}

		_, err := collectState(t.Context(), session, cfg, git, testCWD, testTaskID)
		testassert.True(t, api.IsCode(err, api.CodeNotReady), "want not_ready error, got %v", err)
	})

	t.Run("auth_error_refuses", func(t *testing.T) {
		task := api.Task{TaskID: testTaskID, State: "working", Revision: 10, Text: validBacklogCard(), Claim: standingClaim()}
		stub := makeStub(task, &api.Error{Code: api.CodeForbidden, Message: "forbidden"})
		git := &stubGitReader{hasOrigin: false}
		session := &remote.Session{Project: stub, Info: api.Project{ID: "p-1", Name: "demo", Remote: ""}}

		_, err := collectState(t.Context(), session, cfg, git, testCWD, testTaskID)
		testassert.True(t, api.IsCode(err, api.CodeForbidden), "want forbidden error, got %v", err)
	})

	t.Run("missing_claim_does_not_infer_from_task_integration", func(t *testing.T) {
		task := api.Task{TaskID: testTaskID, State: "working", Revision: 10, Text: validBacklogCard(), Claim: nil}
		stub := makeStub(task, &api.Error{Code: api.CodeNotFound, Message: "task has no execution integration"})
		git := &stubGitReader{hasOrigin: false}
		session := &remote.Session{Project: stub, Info: api.Project{ID: "p-1", Name: "demo", Remote: ""}}

		snap, err := collectState(t.Context(), session, cfg, git, testCWD, testTaskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, stub.taskIntCalls, 0, "TaskIntegration must not be called when claim is missing")
		res := Derive(snap)
		testassert.Eq(t, res.Phase, "claim-missing", "phase")
		testassert.Eq(t, res.Read.File, readClaimMissing.File, "read.file")
		testassert.Eq(t, res.Read.Section, readClaimMissing.Section, "read.section")
	})

	t.Run("registered_repo_review_not_found_stays_deliver", func(t *testing.T) {
		task := api.Task{TaskID: testTaskID, State: "review", Revision: 11, Text: validBacklogCard(), Claim: standingClaim()}
		stub := makeStub(task, &api.Error{Code: api.CodeNotFound, Message: "task generation has no published final integration"})
		git := &stubGitReader{hasOrigin: true, isAnc: true}
		session := &remote.Session{Project: stub, Info: api.Project{ID: "p-1", Name: "demo", Remote: "https://example.com/repo.git"}}

		snap, err := collectState(t.Context(), session, cfg, git, testCWD, testTaskID)
		testassert.NoErr(t, err)
		res := Derive(snap)
		testassert.Eq(t, res.Phase, "deliver", "must not fall back to manual git on registered repo")
		testassert.Contains(t, strings.Join(res.Commands, "\n"), "kander deliver "+testTaskID, "deliver command")
	})
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "git %v: %s", args, out)
	return strings.TrimSpace(string(out))
}

func gitSnapshot(t *testing.T, dir string) string {
	t.Helper()
	refs := runGit(t, dir, "show-ref")
	status := runGit(t, dir, "status", "--porcelain=v1")
	return refs + "\n---\n" + status
}

func initCommittedMainRepo(t *testing.T) string {
	t.Helper()
	repo := testkit.InitGitRepo(t)
	testkit.WriteFile(t, filepath.Join(repo, "README.txt"), "init\n")
	runGit(t, repo, "add", "README.txt")
	runGit(t, repo, "commit", "-m", "Initial commit")
	return repo
}

func TestUnregisteredRepoGitContainmentReadOnly(t *testing.T) {
	t.Run("with_origin_local_contains_C_but_origin_does_not_is_not_contained", func(t *testing.T) {
		repo := initCommittedMainRepo(t)
		bare := filepath.Join(t.TempDir(), "origin.git")
		runGit(t, repo, "clone", "--bare", repo, bare)
		runGit(t, repo, "remote", "add", "origin", bare)
		runGit(t, repo, "fetch", "origin")

		baseSHA := runGit(t, repo, "rev-parse", "HEAD")
		testkit.WriteFile(t, filepath.Join(repo, "feature.txt"), "change\n")
		runGit(t, repo, "add", "feature.txt")
		runGit(t, repo, "commit", "-m", "Add feature locally only")
		commitC := runGit(t, repo, "rev-parse", "HEAD")

		before := gitSnapshot(t, repo)

		cfg := config.DefaultConfig()
		cfg.Git.BranchMode = "main-only"
		prog := &board.ReviewProgress{TaskID: testTaskID, PlanID: "plan-1", Status: "closed", PlanTarget: commitC}
		plan := &board.ReviewPlan{
			PlanID:  "plan-1",
			CWD:     repo,
			TaskIDs: []string{testTaskID},
			Sealed:  true,
			Batches: []board.ReviewPlanBatch{{
				BatchID:      "batch-1",
				Base:         baseSHA,
				TargetCommit: commitC,
				Requirements: map[string]string{"PMQA": "N/A", "Security": "N/A"},
			}},
		}
		for _, state := range []string{"working", "review"} {
			task := api.Task{TaskID: testTaskID, State: state, Revision: 10, Text: validBacklogCard(), Claim: standingClaim()}
			stub := &stubProjectService{
				showFn:           func(context.Context, string) (api.Task, error) { return task, nil },
				reviewProgressFn: func(context.Context, string) (json.RawMessage, error) { return mustJSON(t, prog), nil },
				reviewResourceFn: func(context.Context, string, string) (json.RawMessage, error) { return mustJSON(t, plan), nil },
				taskIntegrationFn: func(context.Context, string) (api.Integration, error) {
					return api.Integration{}, &api.Error{Code: api.CodeNotFound}
				},
			}
			session := &remote.Session{Project: stub, Info: api.Project{ID: "p-1", Name: "demo", Remote: ""}}

			snap, err := collectState(t.Context(), session, cfg, execGitReader{}, repo, testTaskID)
			testassert.NoErr(t, err)
			res := Derive(snap)
			testassert.Eq(t, res.Phase, "integrate-manual", "state=%s must treat local-only commit as not contained in origin/main", state)
			testassert.Eq(t, snap.GitCheckRef, "origin/main", "must inspect origin/main when origin exists")
			testassert.Contains(t, strings.Join(res.Commands, "\n"), "kander check delivery --base "+baseSHA+" --commit "+commitC+" --json", "pre-integration check")
			testassert.NotContains(t, strings.Join(res.Commands, "\n"), "kander deliver", "must not recommend deliver")
		}
		testassert.Eq(t, gitSnapshot(t, repo), before, "git state must remain untouched")

		runGit(t, repo, "push", "origin", "main")
		beforePushed := gitSnapshot(t, repo)
		for _, state := range []string{"working", "review"} {
			task := api.Task{TaskID: testTaskID, State: state, Revision: 10, Text: validBacklogCard(), Claim: standingClaim()}
			stub := &stubProjectService{
				showFn:           func(context.Context, string) (api.Task, error) { return task, nil },
				reviewProgressFn: func(context.Context, string) (json.RawMessage, error) { return mustJSON(t, prog), nil },
				reviewResourceFn: func(context.Context, string, string) (json.RawMessage, error) { return mustJSON(t, plan), nil },
				taskIntegrationFn: func(context.Context, string) (api.Integration, error) {
					return api.Integration{}, &api.Error{Code: api.CodeNotFound}
				},
			}
			session := &remote.Session{Project: stub, Info: api.Project{ID: "p-1", Name: "demo", Remote: ""}}

			snap, err := collectState(t.Context(), session, cfg, execGitReader{}, repo, testTaskID)
			testassert.NoErr(t, err)
			res := Derive(snap)
			testassert.Eq(t, res.Phase, "complete", "state=%s must advance to complete once origin/main contains C", state)
			testassert.Eq(t, res.Read.File, readGitCleanup.File, "read.file")
			testassert.Eq(t, res.Read.Section, readGitCleanup.Section, "read.section")
		}
		testassert.Eq(t, gitSnapshot(t, repo), beforePushed, "git state must remain untouched after containment check")
	})

	t.Run("without_origin_uses_local_target_ref", func(t *testing.T) {
		repo := initCommittedMainRepo(t)
		baseSHA := runGit(t, repo, "rev-parse", "HEAD")
		runGit(t, repo, "checkout", "-b", "task-branch")
		testkit.WriteFile(t, filepath.Join(repo, "work.txt"), "work\n")
		runGit(t, repo, "add", "work.txt")
		runGit(t, repo, "commit", "-m", "Task commit")
		commitC := runGit(t, repo, "rev-parse", "HEAD")

		before := gitSnapshot(t, repo)

		cfg := config.DefaultConfig()
		cfg.Git.BranchMode = "main-only"
		prog := &board.ReviewProgress{TaskID: testTaskID, PlanID: "plan-1", Status: "closed", PlanTarget: commitC}
		plan := &board.ReviewPlan{
			PlanID:  "plan-1",
			CWD:     repo,
			TaskIDs: []string{testTaskID},
			Sealed:  true,
			Batches: []board.ReviewPlanBatch{{
				BatchID:      "batch-1",
				Base:         baseSHA,
				TargetCommit: commitC,
				Requirements: map[string]string{"PMQA": "N/A", "Security": "N/A"},
			}},
		}
		task := api.Task{TaskID: testTaskID, State: "working", Revision: 10, Text: validBacklogCard(), Claim: standingClaim()}
		stub := &stubProjectService{
			showFn:           func(context.Context, string) (api.Task, error) { return task, nil },
			reviewProgressFn: func(context.Context, string) (json.RawMessage, error) { return mustJSON(t, prog), nil },
			reviewResourceFn: func(context.Context, string, string) (json.RawMessage, error) { return mustJSON(t, plan), nil },
			taskIntegrationFn: func(context.Context, string) (api.Integration, error) {
				return api.Integration{}, &api.Error{Code: api.CodeNotFound}
			},
		}
		session := &remote.Session{Project: stub, Info: api.Project{ID: "p-1", Name: "demo", Remote: ""}}

		snap, err := collectState(t.Context(), session, cfg, execGitReader{}, repo, testTaskID)
		testassert.NoErr(t, err)
		res := Derive(snap)
		testassert.Eq(t, res.Phase, "integrate-manual", "not yet merged into local main")
		testassert.Eq(t, snap.GitCheckRef, "main", "must inspect local main without origin")
		testassert.Eq(t, gitSnapshot(t, repo), before, "git state unchanged")

		runGit(t, repo, "checkout", "main")
		runGit(t, repo, "merge", "--ff-only", commitC)
		beforeMerged := gitSnapshot(t, repo)

		snap2, err := collectState(t.Context(), session, cfg, execGitReader{}, repo, testTaskID)
		testassert.NoErr(t, err)
		res2 := Derive(snap2)
		testassert.Eq(t, res2.Phase, "complete", "contained in local main")
		testassert.Eq(t, gitSnapshot(t, repo), beforeMerged, "git state unchanged")
	})
}

func TestNextSendsZeroServerWritesEndToEnd(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client-home"))
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })

	var mu sync.Mutex
	var recordWrites bool
	var writes []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		rec := recordWrites
		if rec && r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !(r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects") {
				writes = append(writes, r.Method+" "+r.URL.Path)
			}
		}
		mu.Unlock()
		srv.Handler().ServeHTTP(w, r)
	})
	httpSrv := httptest.NewServer(handler)
	t.Cleanup(httpSrv.Close)

	cfg := config.DefaultConfig()
	cfg.Server.URL = httpSrv.URL
	cfg.Project.Name = "next-readonly-demo"
	_, err = config.Save(cfg)
	testassert.NoErr(t, err)

	workDir := t.TempDir()
	testkit.WriteFile(t, filepath.Join(workDir, config.OverlayFilename), `{"server":{"url":"`+httpSrv.URL+`"},"project":{"name":"next-readonly-demo"}}`+"\n")

	setupClient, err := client.New(httpSrv.URL, "setup-client")
	testassert.NoErr(t, err)
	projInfo, err := setupClient.Register(t.Context(), "next-readonly-demo", "")
	testassert.NoErr(t, err)
	proj := setupClient.Project(projInfo.ID)

	created, err := proj.NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "readonly-check", Title: "Readonly check", Language: "en",
		Difficulty: "standard", Risk: "low", Scale: "S",
	})
	testassert.NoErr(t, err)

	fullText := strings.ReplaceAll(created.Text, board.Placeholder, "filled")
	fullText = strings.Replace(fullText, "## DISCUSSION\n", "## DISCUSSION\n\n- SELF_REVIEW: PASS\n", 1)
	updated, err := proj.PutDocument(t.Context(), client.NewKey(), created.TaskID, api.Document{
		Path: "spec.md", Text: fullText, ExpectedRevision: created.Revision,
	}, nil)
	testassert.NoErr(t, err)

	session, err := remote.OpenWith(t.Context(), cfg, workDir, remote.OpenOptions{SkipWorkerStart: true})
	testassert.NoErr(t, err)

	picked, err := proj.Move(t.Context(), client.NewKey(), updated.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	grant, err := proj.Claim(t.Context(), client.NewKey(), picked.TaskID, api.ClaimRequest{
		ClientID: session.Client.ClientID(), ExecutionID: "x-setup-1", Owner: "codex", BranchMode: "main-only",
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, session.SaveCredential(remote.Credential{
		ServerURL:   session.ServerURL,
		ClientID:    session.Client.ClientID(),
		ProjectID:   projInfo.ID,
		TaskID:      grant.Task.TaskID,
		ExecutionID: grant.Claim.ExecutionID,
		Generation:  grant.Claim.Generation,
		Token:       grant.Token,
		Worktree:    workDir,
	}))

	var workerMu sync.Mutex
	workerStarts := 0
	restoreWorker := remote.UseWorkerStarterForTest(func(home, executable string) (*remote.WorkerProcess, error) {
		workerMu.Lock()
		workerStarts++
		workerMu.Unlock()
		return nil, nil
	})
	t.Cleanup(restoreWorker)

	_, err = remote.Open(t.Context(), cfg, workDir)
	testassert.NoErr(t, err)
	workerMu.Lock()
	openStarts := workerStarts
	workerStarts = 0
	workerMu.Unlock()
	testassert.Eq(t, openStarts, 1, "sanity check: default remote.Open with a renewable credential must attempt to start worker")

	t.Chdir(workDir)
	mu.Lock()
	recordWrites = true
	writes = nil
	mu.Unlock()

	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "--json", grant.Task.TaskID)
	})
	readCode, readJSON, readStderr := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "--json", "--read", grant.Task.TaskID)
	})
	plainCode, plainText, _ := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), grant.Task.TaskID)
	})
	readTextCode, readText, _ := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "--read", grant.Task.TaskID)
	})

	mu.Lock()
	recordWrites = false
	gotWrites := append([]string(nil), writes...)
	mu.Unlock()
	workerMu.Lock()
	nextStarts := workerStarts
	workerMu.Unlock()

	testassert.Eq(t, code, 0, "kander next exit code; stderr=%s", stderr)
	testassert.Eq(t, nextStarts, 0, "kander next must never start the credential worker")
	testassert.Eq(t, len(gotWrites), 0, "unexpected server writes from Cobra kander next: %v", gotWrites)

	var got Result
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &got), "stdout=%q", stdout)
	testassert.Eq(t, got.TaskID, grant.Task.TaskID, "task_id")
	testassert.Eq(t, got.Phase, "implement", "working phase without plan")
	testassert.Contains(t, strings.Join(got.Commands, "\n"), "kander review plan", "recommends review plan")
	testassert.Contains(t, strings.Join(got.Commands, "\n"), "kander review skip", "recommends review skip")

	testassert.Eq(t, readCode+plainCode+readTextCode, 0, "kander next --read exit codes; stderr=%s", readStderr)
	section, _, err := rules.Section("", got.Read.File, got.Read.Section)
	testassert.NoErr(t, err)
	testassert.NotContains(t, stdout, "read_text", "without --read")
	var withRead Result
	testassert.NoErr(t, json.Unmarshal([]byte(readJSON), &withRead), "stdout=%q", readJSON)
	testassert.Eq(t, withRead.ReadText, section, "read_text")
	testassert.Eq(t, readText, plainText+"\n"+section, "text output with --read")

	afterShow, err := proj.Show(t.Context(), grant.Task.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, afterShow.Revision, grant.Task.Revision, "card revision unchanged")
	testassert.Eq(t, afterShow.State, "working", "card state unchanged")
}

func TestWorkingUnrecordedBaselineIncludesBaseInSkip(t *testing.T) {
	repo := initCommittedMainRepo(t)
	skip := "kander review skip " + shellArg(process.AgentPath(repo)) + " " + testTaskID + " --reason <reason>"
	baseSHA := runGit(t, repo, "rev-parse", "HEAD")
	runGit(t, repo, "checkout", "-b", "task-branch")
	testkit.WriteFile(t, filepath.Join(repo, "doc.md"), "change\n")
	runGit(t, repo, "add", "doc.md")
	runGit(t, repo, "commit", "-m", "Docs commit")

	cfg := config.DefaultConfig()
	cfg.Git.BranchMode = "main-only"
	prog := &board.ReviewProgress{TaskID: testTaskID, Status: "requirements-needed"}

	t.Run("unrecorded_baseline_adds_measured_base_flag", func(t *testing.T) {
		task := api.Task{TaskID: testTaskID, State: "working", Revision: 6, Text: validBacklogCard(), Claim: standingClaim()}
		stub := &stubProjectService{
			showFn:           func(context.Context, string) (api.Task, error) { return task, nil },
			reviewProgressFn: func(context.Context, string) (json.RawMessage, error) { return mustJSON(t, prog), nil },
		}
		session := &remote.Session{Project: stub, Info: api.Project{ID: "p-1", Name: "demo", Remote: ""}}
		snap, err := collectState(t.Context(), session, cfg, execGitReader{}, repo, testTaskID)
		testassert.NoErr(t, err)
		testassert.True(t, snap.IsGitWorktree, "git worktree detected")
		testassert.True(t, !snap.HasRecordedBaseline, "no recorded baseline")
		testassert.Eq(t, snap.GitMergeBase, baseSHA, "measured merge-base")
		res := Derive(snap)
		testassert.Contains(t, strings.Join(res.Commands, "\n"), skip+" --base "+baseSHA, "skip command must include --base")
	})

	t.Run("recorded_baseline_omits_base_flag", func(t *testing.T) {
		task := api.Task{
			TaskID:   testTaskID,
			State:    "working",
			Revision: 6,
			Text:     validBacklogCard(),
			Claim:    standingClaim(),
			Delivery: &api.DeliveryEvidence{Purpose: "baseline", Generation: 1, Commit: baseSHA},
		}
		stub := &stubProjectService{
			showFn:           func(context.Context, string) (api.Task, error) { return task, nil },
			reviewProgressFn: func(context.Context, string) (json.RawMessage, error) { return mustJSON(t, prog), nil },
		}
		session := &remote.Session{Project: stub, Info: api.Project{ID: "p-1", Name: "demo", Remote: "https://example.com/repo.git"}}
		snap, err := collectState(t.Context(), session, cfg, execGitReader{}, repo, testTaskID)
		testassert.NoErr(t, err)
		testassert.True(t, snap.HasRecordedBaseline, "recorded baseline detected")
		res := Derive(snap)
		joined := strings.Join(res.Commands, "\n")
		testassert.Contains(t, joined, skip, "skip command")
		testassert.NotContains(t, joined, skip+" --base", "skip command omits redundant --base when baseline recorded")
	})
}

func TestReviewIntegratedWithUnsyncedLocalTargetStaysDeliver(t *testing.T) {
	repo := initCommittedMainRepo(t)
	bare := filepath.Join(t.TempDir(), "origin.git")
	runGit(t, repo, "clone", "--bare", repo, bare)
	runGit(t, repo, "remote", "add", "origin", bare)
	runGit(t, repo, "fetch", "origin")

	baseSHA := runGit(t, repo, "rev-parse", "HEAD")
	runGit(t, repo, "checkout", "-b", "task-branch")
	testkit.WriteFile(t, filepath.Join(repo, "feat.txt"), "feature\n")
	runGit(t, repo, "add", "feat.txt")
	runGit(t, repo, "commit", "-m", "Feature commit")
	commitC := runGit(t, repo, "rev-parse", "HEAD")
	runGit(t, repo, "push", "origin", commitC+":refs/heads/main")
	runGit(t, repo, "fetch", "origin")

	before := gitSnapshot(t, repo)

	cfg := config.DefaultConfig()
	cfg.Git.BranchMode = "main-only"
	prog := &board.ReviewProgress{TaskID: testTaskID, PlanID: "plan-1", Status: "closed", PlanTarget: commitC}
	plan := &board.ReviewPlan{
		PlanID:  "plan-1",
		CWD:     repo,
		TaskIDs: []string{testTaskID},
		Sealed:  true,
		Batches: []board.ReviewPlanBatch{{
			BatchID:      "batch-1",
			Base:         baseSHA,
			TargetCommit: commitC,
			Requirements: map[string]string{"PMQA": "N/A", "Security": "N/A"},
		}},
	}
	task := api.Task{TaskID: testTaskID, State: "review", Revision: 12, Text: baseCardText("", "- SELF_REVIEW: PASS\n", "All done."), Claim: standingClaim()}
	integ := api.Integration{
		ID:             "int-1",
		Phase:          "integrated",
		Status:         api.ClaimReleased,
		ObservedTarget: commitC,
		Request: api.IntegrationRequest{
			Purpose:   "deliver",
			TargetRef: "refs/heads/main",
			Commit:    commitC,
			Members:   []api.IntegrationMember{{TaskID: testTaskID, Generation: 1, DeliveryCommit: commitC}},
		},
	}
	stub := &stubProjectService{
		showFn:            func(context.Context, string) (api.Task, error) { return task, nil },
		reviewProgressFn:  func(context.Context, string) (json.RawMessage, error) { return mustJSON(t, prog), nil },
		reviewResourceFn:  func(context.Context, string, string) (json.RawMessage, error) { return mustJSON(t, plan), nil },
		taskIntegrationFn: func(context.Context, string) (api.Integration, error) { return integ, nil },
		residualsFn: func(context.Context, client.ResidualFilter) (api.ResidualList, error) {
			return api.ResidualList{Items: []api.ResidualView{{}}}, nil
		},
	}
	session := &remote.Session{Project: stub, Info: api.Project{ID: "p-1", Name: "demo", Remote: "https://example.com/repo.git"}}

	snapUnsynced, err := collectState(t.Context(), session, cfg, execGitReader{}, repo, testTaskID)
	testassert.NoErr(t, err)
	testassert.True(t, snapUnsynced.IntegrationDone, "server integration receipt done")
	testassert.True(t, snapUnsynced.LocalSyncIncomplete, "local main still at base must be detected as unsynced")
	resUnsynced := Derive(snapUnsynced)
	testassert.Eq(t, resUnsynced.Phase, "deliver", "must stay in deliver while local main lacks integrated commit")
	testassert.Contains(t, strings.Join(resUnsynced.Commands, "\n"), "kander deliver "+testTaskID, "must instruct rerun deliver")
	testassert.Eq(t, gitSnapshot(t, repo), before, "git state untouched")

	runGit(t, repo, "update-ref", "refs/heads/main", commitC)
	beforeSynced := gitSnapshot(t, repo)

	snapSynced, err := collectState(t.Context(), session, cfg, execGitReader{}, repo, testTaskID)
	testassert.NoErr(t, err)
	testassert.True(t, !snapSynced.LocalSyncIncomplete, "local main now contains integrated commit")
	resSynced := Derive(snapSynced)
	testassert.Eq(t, resSynced.Phase, "done", "advances to done after local main synced")
	testassert.Contains(t, resSynced.Step, "local_sync.status synced or already-synced", "matches deliver local_sync contract")
	testassert.Contains(t, resSynced.Step, "steps.cleanup_remote performed or already-done", "matches deliver cleanup_remote contract")
	testassert.NotContains(t, resSynced.Step, "cleanup_remote finished", "must not cite non-existent deliver status")
	testassert.Eq(t, gitSnapshot(t, repo), beforeSynced, "git state untouched")
}

func TestUnregisteredRepoDivergedMergeVsRebase(t *testing.T) {
	setupDiverged := func(t *testing.T) (repo, baseSHA, commitC string) {
		t.Helper()
		repo = initCommittedMainRepo(t)
		bare := filepath.Join(t.TempDir(), "origin.git")
		runGit(t, repo, "clone", "--bare", repo, bare)
		runGit(t, repo, "remote", "add", "origin", bare)
		runGit(t, repo, "fetch", "origin")

		baseSHA = runGit(t, repo, "rev-parse", "HEAD")
		runGit(t, repo, "checkout", "-b", "task-branch")
		testkit.WriteFile(t, filepath.Join(repo, "task.txt"), "task change\n")
		runGit(t, repo, "add", "task.txt")
		runGit(t, repo, "commit", "-m", "Task change")
		commitC = runGit(t, repo, "rev-parse", "HEAD")

		runGit(t, repo, "checkout", "main")
		testkit.WriteFile(t, filepath.Join(repo, "other.txt"), "upstream change\n")
		runGit(t, repo, "add", "other.txt")
		runGit(t, repo, "commit", "-m", "Upstream change")
		runGit(t, repo, "push", "origin", "main")
		return repo, baseSHA, commitC
	}

	makeSession := func(t *testing.T, repo, baseSHA, commitC string) (*remote.Session, *config.Config) {
		t.Helper()
		cfg := config.DefaultConfig()
		cfg.Git.BranchMode = "main-only"
		prog := &board.ReviewProgress{TaskID: testTaskID, PlanID: "plan-1", Status: "closed", PlanTarget: commitC}
		plan := &board.ReviewPlan{
			PlanID:  "plan-1",
			CWD:     repo,
			TaskIDs: []string{testTaskID},
			Sealed:  true,
			Batches: []board.ReviewPlanBatch{{
				BatchID:      "batch-1",
				Base:         baseSHA,
				TargetCommit: commitC,
				Requirements: map[string]string{"PMQA": "N/A", "Security": "N/A"},
			}},
		}
		task := api.Task{TaskID: testTaskID, State: "working", Revision: 10, Text: validBacklogCard(), Claim: standingClaim()}
		stub := &stubProjectService{
			showFn:           func(context.Context, string) (api.Task, error) { return task, nil },
			reviewProgressFn: func(context.Context, string) (json.RawMessage, error) { return mustJSON(t, prog), nil },
			reviewResourceFn: func(context.Context, string, string) (json.RawMessage, error) { return mustJSON(t, plan), nil },
			taskIntegrationFn: func(context.Context, string) (api.Integration, error) {
				return api.Integration{}, &api.Error{Code: api.CodeNotFound}
			},
		}
		return &remote.Session{Project: stub, Info: api.Project{ID: "p-1", Name: "demo", Remote: ""}}, cfg
	}

	t.Run("merge_preserving_C_advances_to_complete", func(t *testing.T) {
		repo, baseSHA, commitC := setupDiverged(t)
		session, cfg := makeSession(t, repo, baseSHA, commitC)

		runGit(t, repo, "merge", "--no-ff", "-m", "Merge task", commitC)
		runGit(t, repo, "push", "origin", "main")

		snap, err := collectState(t.Context(), session, cfg, execGitReader{}, repo, testTaskID)
		testassert.NoErr(t, err)
		res := Derive(snap)
		testassert.Eq(t, res.Phase, "complete", "merge preserving C must advance to complete")
	})

	t.Run("patch_equal_rebase_directs_history_rewrite_completion", func(t *testing.T) {
		repo, baseSHA, commitC := setupDiverged(t)
		session, cfg := makeSession(t, repo, baseSHA, commitC)

		runGit(t, repo, "checkout", "task-branch")
		runGit(t, repo, "rebase", "main")
		runGit(t, repo, "checkout", "main")
		runGit(t, repo, "merge", "--ff-only", "task-branch")
		runGit(t, repo, "push", "origin", "main")

		snap, err := collectState(t.Context(), session, cfg, execGitReader{}, repo, testTaskID)
		testassert.NoErr(t, err)
		res := Derive(snap)
		testassert.Eq(t, res.Phase, "integrate-manual", "rewritten SHA is not descendant of C")
		testassert.Contains(t, res.Step, "fast-forward or merge", "directs guided direct path to preserve C")
		testassert.Contains(t, res.Step, "patch-equal rebase", "explicitly handles history-rewrite path")
		testassert.Contains(t, res.Step, "Cleanup Preconditions", "points to cleanup verification for rewritten SHA")
	})
}
