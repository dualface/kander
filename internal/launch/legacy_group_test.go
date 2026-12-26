package launch

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func setupLegacyGroupCLIEnv(t *testing.T) (*server.Server, *httptest.Server, *client.Project, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	dataDir := filepath.Join(t.TempDir(), "data")
	s, err := server.Open(server.Options{DataDir: dataDir})
	testassert.NoErr(t, err)
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); testassert.NoErr(t, s.Close()) })

	c, err := client.New(h.URL, "cli-test-host")
	testassert.NoErr(t, err)
	info, err := c.Register(t.Context(), "demo", "")
	testassert.NoErr(t, err)

	repo := t.TempDir()
	cfgPath := filepath.Join(home, ".config", "kander", "config.json")
	testassert.NoErr(t, testassert.ErrOf(config.UpdateAt(cfgPath, func(cfg *config.Config) error {
		cfg.WelcomeComplete = true
		cfg.Server.URL = h.URL
		return nil
	})))
	t.Setenv(config.EnvConfig, cfgPath)
	overlay := filepath.Join(repo, ".kander-config.json")
	testassert.NoErr(t, os.WriteFile(overlay, []byte(`{"server":{"url":"`+h.URL+`"},"project":{"id":"`+info.ID+`","name":"demo"}}`+"\n"), 0o600))
	t.Chdir(repo)
	return s, h, c.Project(info.ID), dataDir
}

func seedV1Board(t *testing.T, s *server.Server, files map[string]string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "kanban")
	for _, state := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(src, state), 0o700))
	}
	for rel, body := range files {
		p := filepath.Join(src, filepath.FromSlash(rel))
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(p), 0o700))
		testassert.NoErr(t, os.WriteFile(p, []byte(body), 0o600))
	}
	_, err := s.Import("demo", "", src)
	testassert.NoErr(t, err)
}

func legacyCLISpec(title, group, state, result, prereq string) string {
	var b strings.Builder
	b.WriteString("# " + title + "\n\n- TYPE: Feature\n- SIZE: small\n")
	if group != "" {
		b.WriteString("- TASK_GROUP: " + group + "\n")
	} else {
		b.WriteString("- TASK_GROUP:\n")
	}
	b.WriteString("- LANGUAGE: en\n- CREATED_AT: 2026-12-19 10:00\n- OWNER: codex\n- SESSION:\n- WINDOW:\n- STARTED_AT:\n- FINISHED_AT:\n- TASK_BRANCH:\n- RESULT: " + result + "\n\n")
	b.WriteString("## GOAL\n\nGoal.\n\n## USER_DECISIONS\n\nN/A\n\n## EXPECTED_OUTCOME\n\nDone.\n\n## ACCEPTANCE_CRITERIA\n\n")
	if state == "done" {
		b.WriteString("- [x] Done\n\n")
	} else {
		b.WriteString("- [ ] Done\n\n")
	}
	b.WriteString("## THREAT_MODEL\n\nN/A\n\n## OUT_OF_SCOPE\n\nNone.\n\n## DISCUSSION\n\n")
	if prereq != "" {
		b.WriteString("```text\nPREREQUISITES: " + prereq + "\n```\n\n")
	}
	b.WriteString("SELF_REVIEW: passed\n")
	if group != "" {
		b.WriteString("CARD_REVIEW: passed\n")
	}
	b.WriteString("\n## IMPLEMENTATION\n\nRecorded.\n\n## SUMMARY\n\nDone.\n")
	return b.String()
}

func TestStartAndPickLegacyGroupCardSharePromptWithoutMutating(t *testing.T) {
	s, _, proj, _ := setupLegacyGroupCLIEnv(t)
	group := "20261219-cli-legacy-group"
	backlogID := "20261219-cli-backlog-task"
	todoID := "20261219-cli-todo-task"
	seedV1Board(t, s, map[string]string{
		"backlog/" + backlogID + "/spec.md": legacyCLISpec("Backlog member", group, "backlog", "", ""),
		"todo/" + todoID + "/spec.md":       legacyCLISpec("Todo member", group, "todo", "", ""),
	})

	wantPrompt := config.LegacyGroupConversionPrompt("", "demo", []string{group})

	beforeBacklog, err := proj.Show(t.Context(), backlogID)
	testassert.NoErr(t, err)
	code, _, stderr := commandtest.Capture(func() int {
		return commandtest.Run(remote.NewPickCommand(), backlogID)
	})
	testassert.NotEq(t, code, 0)
	testassert.Contains(t, stderr, wantPrompt)
	afterBacklog, err := proj.Show(t.Context(), backlogID)
	testassert.NoErr(t, err)
	testassert.Eq(t, afterBacklog.State, beforeBacklog.State)
	testassert.Eq(t, afterBacklog.Revision, beforeBacklog.Revision)

	beforeTodo, err := proj.Show(t.Context(), todoID)
	testassert.NoErr(t, err)
	code, _, stderr = commandtest.Capture(func() int {
		return commandtest.Run(NewStartCommand(), todoID)
	})
	testassert.NotEq(t, code, 0)
	testassert.Contains(t, stderr, wantPrompt)
	afterTodo, err := proj.Show(t.Context(), todoID)
	testassert.NoErr(t, err)
	testassert.Eq(t, afterTodo.State, beforeTodo.State)
	testassert.Eq(t, afterTodo.Revision, beforeTodo.Revision)
}

func TestStartOrdinaryCardWithCompletedAndUnfinishedGroupPrerequisite(t *testing.T) {
	s, _, proj, _ := setupLegacyGroupCLIEnv(t)
	doneGroup := "20261219-cli-done-group"
	openGroup := "20261219-cli-open-group"
	openMember := "20261219-open-m1-task"
	ordDoneRef := "20261219-ord-done-ref-task"
	ordOpenRef := "20261219-ord-open-ref-task"

	seedV1Board(t, s, map[string]string{
		"done/20261219-done-m1-task/spec.md": legacyCLISpec("Done m1", doneGroup, "done", "completed", ""),
		"todo/" + openMember + "/spec.md":    legacyCLISpec("Open m1", openGroup, "todo", "", ""),
		"todo/" + ordDoneRef + "/spec.md":    legacyCLISpec("Ord done ref", "", "todo", "", doneGroup),
		"todo/" + ordOpenRef + "/spec.md":    legacyCLISpec("Ord open ref", "", "todo", "", openGroup),
	})

	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	session, err := remote.OpenWith(t.Context(), cfg, cwd, remote.OpenOptions{SkipWorkerStart: true})
	testassert.NoErr(t, err)

	doneTask, err := proj.Show(t.Context(), ordDoneRef)
	testassert.NoErr(t, err)
	_, err = session.VerifyStandalonePrerequisites(t.Context(), cwd, cfg, doneTask)
	testassert.NoErr(t, err, "completed group prerequisite should pass verification")

	openTask, err := proj.Show(t.Context(), ordOpenRef)
	testassert.NoErr(t, err)
	_, err = session.VerifyStandalonePrerequisites(t.Context(), cwd, cfg, openTask)
	testassert.Err(t, err)
	wantPrompt := config.LegacyGroupConversionPrompt("", "demo", []string{openGroup})
	testassert.Contains(t, err.Error(), openMember)
	testassert.Contains(t, err.Error(), wantPrompt)
	testassert.True(t, board.IsLegacyGroupCard(legacyCLISpec("Open m1", openGroup, "todo", "", "")))
}

func TestLegacyGroupResumeGuideCommandsForWorkingReviewAndBoundRepo(t *testing.T) {
	skipOnWindows(t)
	group := "20261219-conv-resume-group"
	workingID := "20261219-conv-working-task"
	reviewID := "20261219-conv-review-task"

	t.Run("unregistered_working_and_review_to_done", func(t *testing.T) {
		setupBoard(t)
		cwd := t.TempDir()
		t.Chdir(cwd)
		t.Setenv("KANBAN_LAUNCH_CWD", cwd)
		t.Setenv(board.EnvBoardDir, filepath.Join(cwd, "forbidden-board"))
		t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))

		srv, err := server.Open(server.Options{Now: remoteFixtureNow, DataDir: filepath.Join(t.TempDir(), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		testassert.NoErr(t, err)
		httpServer := httptest.NewServer(srv.Handler())
		t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })

		cfg := envConfig("codex", "tmux", nil)
		cfg.Server.URL, cfg.Project.Name = httpServer.URL, "conv-resume-demo"
		loadEffective = func() (*config.Config, error) { return cfg, nil }
		testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
		previousWorker := ensureRemoteWorker
		ensureRemoteWorker = func(string) (string, error) { return "", nil }
		t.Cleanup(func() { ensureRemoteWorker = previousWorker })

		src := filepath.Join(t.TempDir(), "kanban")
		for _, state := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
			testassert.NoErr(t, os.MkdirAll(filepath.Join(src, state), 0o700))
		}
		for rel, body := range map[string]string{
			"working/" + workingID + "/spec.md":                   legacyCLISpec("Conv working", group, "working", "", ""),
			"working/" + workingID + "/dispatches/d-1/state.json": `{"schema":1}`,
			"review/" + reviewID + "/spec.md":                     legacyCLISpec("Conv review", group, "review", "", ""),
			"review/" + reviewID + "/dispatches/d-2/state.json":   `{"schema":1}`,
		} {
			p := filepath.Join(src, filepath.FromSlash(rel))
			testassert.NoErr(t, os.MkdirAll(filepath.Dir(p), 0o700))
			testassert.NoErr(t, os.WriteFile(p, []byte(body), 0o600))
		}
		_, err = srv.Import("conv-resume-demo", "", src)
		testassert.NoErr(t, err)

		session, err := remote.OpenWith(t.Context(), cfg, cwd, remote.OpenOptions{SkipWorkerStart: true})
		testassert.NoErr(t, err)
		initTestPolicy(t, session)

		decisionFile := filepath.Join(t.TempDir(), "decision.txt")
		testassert.NoErr(t, os.WriteFile(decisionFile, []byte("user approved conversion to standalone"), 0o600))
		reportFile := filepath.Join(t.TempDir(), "report.md")
		testassert.NoErr(t, os.WriteFile(reportFile, []byte("# Report\n\nDone.\n"), 0o600))

		for _, tc := range []struct {
			id    string
			state string
		}{
			{workingID, "working"},
			{reviewID, "review"},
		} {
			before, err := session.Project.Show(t.Context(), tc.id)
			testassert.NoErr(t, err)
			converted := strings.Replace(before.Text, "- TASK_GROUP: "+group+"\n", "- TASK_GROUP:\n", 1)
			converted = strings.Replace(converted, "- [ ] Done", "- [x] Done", 1)
			specFile := filepath.Join(t.TempDir(), tc.id+"-spec.md")
			testassert.NoErr(t, os.WriteFile(specFile, []byte(converted), 0o600))

			code, _, stderr := commandtest.Capture(func() int {
				return commandtest.Run(remote.NewUpdateCommand(), tc.id, "--document", "spec.md", "--file", specFile, "--expect-revision", strconv.FormatUint(before.Revision, 10), "--contract-decision-file", decisionFile)
			})
			testassert.Eq(t, code, 0, "convert %s failed: %s", tc.id, stderr)

			code, _, stderr = commandtest.Capture(func() int {
				return RunResumeRemote([]string{"--agent", "claude", "--decision", "user approved takeover", "--message", "Continue standalone", tc.id})
			})
			testassert.Eq(t, code, 0, "resume %s failed: %s", tc.id, stderr)

			afterResume, err := session.Project.Show(t.Context(), tc.id)
			testassert.NoErr(t, err)
			testassert.NotNil(t, afterResume.Claim)
			testassert.Eq(t, afterResume.Claim.Status, api.ClaimActive)

			cred, found, err := session.Credential(tc.id)
			testassert.NoErr(t, err)
			testassert.True(t, found, "resume must write local credential for %s", tc.id)

			planID := "plan-" + tc.state
			batchID := "batch-" + tc.state
			plan := board.ReviewPlan{
				Schema: 1, PlanID: planID, TaskIDs: []string{tc.id}, CWD: cwd,
				ReportLanguage: "en", Author: afterResume.Claim.Owner, Basis: "test conversion completion", Sealed: true,
				PolicyRevision: session.PolicyRevision(),
				Batches: []board.ReviewPlanBatch{{
					BatchID: batchID, TaskIDs: []string{tc.id}, Base: "N/A", TargetCommit: "N/A",
					Requirements: map[string]string{
						"PMQA":     "N/A: test conversion completion",
						"Security": "N/A: test conversion completion",
					},
				}},
			}
			_, err = session.Project.ReviewPlan(t.Context(), "plan-"+tc.id, plan, cred.Claim())
			testassert.NoErr(t, err)
			_, err = session.Project.ReviewAggregate(t.Context(), "agg-"+tc.id, batchID, cred.Claim())
			testassert.NoErr(t, err)
			rawView, err := session.Project.ReviewBatchView(t.Context(), batchID)
			testassert.NoErr(t, err)
			var view board.ReviewBatchView
			testassert.NoErr(t, json.Unmarshal(rawView, &view))
			closeReq := board.ReviewCloseRequest{
				BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision,
				ViewHash: board.ReviewViewDigest(view), Author: afterResume.Claim.Owner,
				Roles: map[string]board.ReviewRoleConclusion{},
			}
			edges, _, err := board.ReviewClosureEdges(view, closeReq)
			testassert.NoErr(t, err)
			evidence := board.ReviewGitEvidence{
				CWD: cwd, Head: "N/A", NotApplicable: "no git worktree", VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges,
			}
			_, err = session.Project.ReviewClose(t.Context(), "close-"+tc.id, map[string]any{"request": closeReq, "evidence": evidence}, cred.Claim())
			testassert.NoErr(t, err)
			code, _, stderr = commandtest.Capture(func() int {
				return commandtest.Run(remote.NewResidualCommand(), "record", tc.id, "--none")
			})
			testassert.Eq(t, code, 0, "residual %s failed: %s", tc.id, stderr)

			afterPlan, err := session.Project.Show(t.Context(), tc.id)
			testassert.NoErr(t, err)
			code, _, stderr = commandtest.Capture(func() int {
				return commandtest.Run(remote.NewUpdateCommand(), tc.id, "--document", "report.md", "--file", reportFile, "--expect-revision", strconv.FormatUint(afterPlan.Revision, 10))
			})
			testassert.Eq(t, code, 0, "report %s failed: %s", tc.id, stderr)

			code, _, stderr = commandtest.Capture(func() int {
				return commandtest.Run(remote.NewMoveCommand(), tc.id, "done", "--result", "completed")
			})
			testassert.Eq(t, code, 0, "done %s failed: %s", tc.id, stderr)

			finalTask, err := session.Project.Show(t.Context(), tc.id)
			testassert.NoErr(t, err)
			testassert.Eq(t, finalTask.State, "done")
		}
	})

	t.Run("bound_repo_without_delivery_requires_and_accepts_base", func(t *testing.T) {
		setupBoard(t)
		sourceRepo, head := integrationGit(t)
		lifecycleGit(t, sourceRepo, "branch", "v2", head)
		bare := filepath.Join(t.TempDir(), "common.git")
		lifecycleGit(t, sourceRepo, "clone", "--bare", sourceRepo, bare)

		cwd := t.TempDir()
		lifecycleGit(t, cwd, "clone", "--branch", "v2", bare, cwd)
		t.Chdir(cwd)
		t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, workingID, "g1"))
		t.Setenv(board.EnvBoardDir, filepath.Join(cwd, "forbidden-board"))
		t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))

		srv, err := server.Open(server.Options{Now: remoteFixtureNow, DataDir: filepath.Join(t.TempDir(), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		testassert.NoErr(t, err)
		httpServer := httptest.NewServer(srv.Handler())
		t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })

		cfg := envConfig("codex", "tmux", nil)
		cfg.Server.URL, cfg.Project.Name = httpServer.URL, "conv-bound-demo"
		loadEffective = func() (*config.Config, error) { return cfg, nil }
		testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
		previousWorker := ensureRemoteWorker
		ensureRemoteWorker = func(string) (string, error) { return "", nil }
		t.Cleanup(func() { ensureRemoteWorker = previousWorker })

		src := filepath.Join(t.TempDir(), "kanban")
		for _, state := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
			testassert.NoErr(t, os.MkdirAll(filepath.Join(src, state), 0o700))
		}
		testassert.NoErr(t, os.MkdirAll(filepath.Join(src, "working", workingID), 0o700))
		testassert.NoErr(t, os.WriteFile(filepath.Join(src, "working", workingID, "spec.md"), []byte(legacyCLISpec("Conv bound working", group, "working", "", "")), 0o600))
		_, err = srv.Import("conv-bound-demo", bare, src)
		testassert.NoErr(t, err)

		session, err := remote.OpenWith(t.Context(), cfg, cwd, remote.OpenOptions{SkipWorkerStart: true})
		testassert.NoErr(t, err)
		initTestPolicy(t, session)

		before, err := session.Project.Show(t.Context(), workingID)
		testassert.NoErr(t, err)
		converted := strings.Replace(before.Text, "- TASK_GROUP: "+group+"\n", "- TASK_GROUP:\n", 1)
		specFile := filepath.Join(t.TempDir(), workingID+"-spec.md")
		testassert.NoErr(t, os.WriteFile(specFile, []byte(converted), 0o600))
		decisionFile := filepath.Join(t.TempDir(), "decision.txt")
		testassert.NoErr(t, os.WriteFile(decisionFile, []byte("user approved conversion"), 0o600))

		code, _, stderr := commandtest.Capture(func() int {
			return commandtest.Run(remote.NewUpdateCommand(), workingID, "--document", "spec.md", "--file", specFile, "--expect-revision", strconv.FormatUint(before.Revision, 10), "--contract-decision-file", decisionFile)
		})
		testassert.Eq(t, code, 0, "convert bound working failed: %s", stderr)

		code, _, stderr = commandtest.Capture(func() int {
			return RunResumeRemote([]string{"--agent", "claude", "--decision", "user approved takeover", "--base", head, "--message", "Continue standalone", workingID})
		})
		testassert.Eq(t, code, 0, "bound repo resume with --base failed: %s", stderr)

		afterResume, err := session.Project.Show(t.Context(), workingID)
		testassert.NoErr(t, err)
		testassert.NotNil(t, afterResume.Claim)
		testassert.Eq(t, afterResume.Claim.Status, api.ClaimActive)
	})
}
