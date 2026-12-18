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
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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
	hasOrigin  bool
	originErr  error
	isAnc      bool
	isAncErr   error
	mergeBase  string
	seenRef    string
	seenCommit string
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

	session, err := remote.Open(t.Context(), cfg, workDir)
	testassert.NoErr(t, err)

	mu.Lock()
	recordWrites = true
	writes = nil
	mu.Unlock()

	snapBacklog, err := collectState(t.Context(), session, cfg, execGitReader{}, workDir, updated.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, Derive(snapBacklog).Phase, "pick", "backlog complete phase")

	mu.Lock()
	recordWrites = false
	gotWrites := append([]string(nil), writes...)
	mu.Unlock()
	testassert.Eq(t, len(gotWrites), 0, "unexpected server writes on backlog: %v", gotWrites)

	picked, err := proj.Move(t.Context(), client.NewKey(), updated.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	grant, err := proj.Claim(t.Context(), client.NewKey(), picked.TaskID, api.ClaimRequest{
		ClientID: "setup-client", ExecutionID: "x-setup-1", Owner: "codex", BranchMode: "main-only",
	})
	testassert.NoErr(t, err)

	mu.Lock()
	recordWrites = true
	writes = nil
	mu.Unlock()

	snapWorking, err := collectState(t.Context(), session, cfg, execGitReader{}, workDir, grant.Task.TaskID)
	testassert.NoErr(t, err)
	resWorking := Derive(snapWorking)
	testassert.Eq(t, resWorking.Phase, "implement", "working phase without plan")
	testassert.Contains(t, strings.Join(resWorking.Commands, "\n"), "kander review skip", "recommends review skip")

	mu.Lock()
	recordWrites = false
	gotWrites = append([]string(nil), writes...)
	mu.Unlock()
	testassert.Eq(t, len(gotWrites), 0, "unexpected server writes on working: %v", gotWrites)

	afterShow, err := proj.Show(t.Context(), grant.Task.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, afterShow.Revision, grant.Task.Revision, "card revision unchanged")
	testassert.Eq(t, afterShow.State, "working", "card state unchanged")
}
