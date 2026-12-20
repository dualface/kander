package review

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type deliveryStatsRemoteEnv struct {
	repo    string
	session *remote.Session
	task    string
	base    string
	c1      string
	c2      string
	mu      sync.Mutex
	bodies  map[string][]byte
}

func newDeliveryStatsRemoteEnv(t *testing.T, reportedProtocol int) *deliveryStatsRemoteEnv {
	t.Helper()
	repo := initIsolatedGitRepo(t)
	root := t.TempDir()
	configPath := filepath.Join(root, "config.json")
	setupLang(t, configPath)
	t.Chdir(repo)
	useServer(t)
	t.Setenv(board.EnvBoardDir, filepath.Join(root, "forbidden-board"))
	t.Setenv(remote.EnvClientHome, filepath.Join(root, "client"))

	srv, err := server.Open(server.Options{
		DataDir: filepath.Join(root, "server"),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })

	env := &deliveryStatsRemoteEnv{repo: repo, bodies: map[string][]byte{}}

	var protocol atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" && protocol.Load() > 0 {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.VersionInfo{
				Protocol:      int(protocol.Load()),
				MinProtocol:   api.MinProtocolVersion,
				ServerVersion: "test-proto",
			})
			return
		}
		if r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			env.mu.Lock()
			env.bodies[r.URL.Path] = body
			env.mu.Unlock()
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		srv.Handler().ServeHTTP(w, r)
	})
	httpServer := httptest.NewServer(handler)
	t.Cleanup(httpServer.Close)

	var cfg map[string]any
	rawCfg := []byte(testkit.ReadFile(t, configPath))
	testassert.NoErr(t, json.Unmarshal(rawCfg, &cfg))
	cfg["server"] = map[string]string{"url": httpServer.URL}
	cfg["project"] = map[string]string{"name": "dstats-e2e"}
	updatedCfg := testkit.MarshalJSON(t, cfg)
	testassert.NoErr(t, os.WriteFile(configPath, updatedCfg, 0o600))
	effective, err := config.Load(false)
	testassert.NoErr(t, err)
	session, err := remote.Open(t.Context(), effective, root)
	testassert.NoErr(t, err)
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "dstats-e2e", Title: "Delivery stats e2e", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	testassert.NoErr(t, testassert.ErrOf(session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)))
	testassert.NoErr(t, testassert.ErrOf(session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
	grant, err := session.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{
		BranchMode: "main-only", ClientID: session.Client.ClientID(), ExecutionID: "dstats-exec", Owner: "codex",
	})
	testassert.NoErr(t, err)
	cred := remote.Credential{
		ServerURL: session.ServerURL, ClientID: session.Client.ClientID(), ProjectID: session.Info.ID,
		TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation,
		Token: grant.Token, RenewedAt: grant.Claim.RenewedAt, TTL: grant.TTL, RenewInterval: grant.RenewInterval,
	}
	testassert.NoErr(t, session.SaveCredential(cred))
	t.Setenv(remote.EnvExecutionID, grant.Claim.ExecutionID)

	writeRepoFile(t, repo, "main.go", []byte("package main\n"))
	env.base = commitAll(t, repo, "base")
	writeRepoFile(t, repo, "main.go", []byte("package main\nvar x = 1\n"))
	writeRepoFile(t, repo, "README.md", []byte("# doc\n"))
	env.c1 = commitAll(t, repo, "c1")
	writeRepoFile(t, repo, "extra.go", []byte("package main\nvar y = 2\n"))
	env.c2 = commitAll(t, repo, "c2")

	env.session = session
	env.task = task.TaskID
	protocol.Store(int32(reportedProtocol))
	return env
}

func (e *deliveryStatsRemoteEnv) readBatch(t *testing.T, batchID string) board.ReviewBatch {
	t.Helper()
	raw, err := e.session.Project.ReviewResource(t.Context(), "batches", batchID)
	testassert.NoErr(t, err, "GET batch %s: %v", batchID, err)
	b := testkit.UnmarshalJSON[board.ReviewBatch](t, raw)
	return b
}

func (e *deliveryStatsRemoteEnv) writeJSON(t *testing.T, name string, v any) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	data := testkit.MarshalJSON(t, v)
	testassert.NoErr(t, os.WriteFile(p, data, 0o644))
	return p
}

func TestRemoteDeliveryStatsPlanExtendAndAggregate(t *testing.T) {
	env := newDeliveryStatsRemoteEnv(t, 0)
	reqs := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}

	planFile := env.writeJSON(t, "plan.json", board.ReviewPlan{
		Schema: 1, PlanID: "plan-s1", Author: "codex", Basis: "s1", CWD: env.repo, ReportLanguage: "en",
		TaskIDs: []string{env.task},
		Batches: []board.ReviewPlanBatch{
			{BatchID: "s1-b1", TaskIDs: []string{env.task}, Base: env.base, TargetCommit: env.c1, Requirements: reqs},
		},
	})
	code, out, errText := captureRun(t, []string{"--json", "plan", env.repo, planFile})
	testassert.Eq(t, code, 0, "plan failed (%d): stdout=%s stderr=%s", code, out, errText)
	b1 := env.readBatch(t, "s1-b1")
	testassert.NotNil(t, b1.DeliveryStats, "s1-b1 missing delivery_stats")
	testassert.False(t, b1.DeliveryStats.Schema != 1 || b1.DeliveryStats.Base != env.base || b1.DeliveryStats.Target != env.c1 || b1.DeliveryStats.ChangedFiles != 2 || b1.DeliveryStats.MarkdownFiles != 1 || b1.DeliveryStats.CountedFiles != 1, "s1-b1 delivery_stats = %+v", b1.DeliveryStats)

	code, aggOut, errText := captureRun(t, []string{"--json", "aggregate", env.repo, "s1-b1"})
	testassert.Eq(t, code, 0, "aggregate failed (%d): stdout=%s stderr=%s", code, aggOut, errText)
	testassert.NotContains(t, aggOut, "delivery_stats", "aggregate output contains delivery_stats")

	gitRepo(t, env.repo, "checkout", "-q", env.c1)
	aggResp := testkit.UnmarshalJSON[struct {
		ViewHash string `json:"view_hash"`
	}](t, []byte(aggOut))
	closeFile := env.writeJSON(t, "close.json", board.ReviewCloseRequest{
		BatchID: "s1-b1", ExpectedRevision: b1.Revision, ViewHash: aggResp.ViewHash, Author: "codex",
		Roles: map[string]board.ReviewRoleConclusion{}, ResolvedFailures: map[string]string{}, Opinions: []board.ReviewOpinion{},
	})
	code, out, errText = captureRun(t, []string{"--json", "close", env.repo, closeFile})
	testassert.Eq(t, code, 0, "close failed (%d): stdout=%s stderr=%s", code, out, errText)

	extFile := env.writeJSON(t, "extend.json", board.ReviewPlanExtension{
		PlanID: "plan-s1", ExpectedRevision: 1, Author: "codex", Basis: "s1 extend",
		Batch: &board.ReviewPlanBatch{
			BatchID: "s1-b2", PreviousBatchID: "s1-b1", TaskIDs: []string{env.task},
			Base: env.c1, TargetCommit: env.c2, Requirements: reqs,
		},
	})
	code, out, errText = captureRun(t, []string{"--json", "extend-plan", env.repo, extFile})
	testassert.Eq(t, code, 0, "extend-plan failed (%d): stdout=%s stderr=%s", code, out, errText)
	b2 := env.readBatch(t, "s1-b2")
	testassert.NotNil(t, b2.DeliveryStats, "s1-b2 missing delivery_stats")
	testassert.False(t, b2.DeliveryStats.Base != env.base || b2.DeliveryStats.Target != env.c2 || b2.DeliveryStats.ChangedFiles != 3 || b2.DeliveryStats.MarkdownFiles != 1 || b2.DeliveryStats.CountedFiles != 2, "s1-b2 delivery_stats = %+v", b2.DeliveryStats)
}

func TestRemoteDeliveryStatsOlderServerProtocolGate(t *testing.T) {
	env := newDeliveryStatsRemoteEnv(t, 8)
	reqs := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}

	gitCalls := 0
	oldExec := runDeliveryStatsGit
	t.Cleanup(func() { runDeliveryStatsGit = oldExec })
	runDeliveryStatsGit = func(ctx context.Context, cwd string, e []string, stdin []byte, args ...string) ([]byte, []byte, int, error) {
		gitCalls++
		return oldExec(ctx, cwd, e, stdin, args...)
	}

	planFile := env.writeJSON(t, "plan-old.json", board.ReviewPlan{
		Schema: 1, PlanID: "plan-s2", Author: "codex", Basis: "s2", CWD: env.repo, ReportLanguage: "en",
		TaskIDs: []string{env.task},
		Batches: []board.ReviewPlanBatch{
			{BatchID: "s2-b1", TaskIDs: []string{env.task}, Base: env.base, TargetCommit: env.c1, Requirements: reqs},
		},
	})
	code, out, errText := captureRun(t, []string{"--json", "plan", env.repo, planFile})
	testassert.NotEq(t, code, 0, "unexpected plan response: %s", out)
	testassert.Contains(t, errText, "incompatible")
	testassert.Eq(t, gitCalls, 0)
	env.mu.Lock()
	defer env.mu.Unlock()
	for path := range env.bodies {
		if strings.Contains(path, "/review") {
			t.Fatalf("unexpected review request %s", path)
		}
	}
}

func TestRemoteDeliveryStatsOlderClientAndMalformedRejection(t *testing.T) {
	t.Run("older client without delivery_stats", func(t *testing.T) {
		env := newDeliveryStatsRemoteEnv(t, 0)
		reqs := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}
		plan := board.ReviewPlan{
			Schema: 1, PlanID: "plan-s3", Author: "codex", Basis: "s3", CWD: env.repo, ReportLanguage: "en",
			TaskIDs: []string{env.task},
			Batches: []board.ReviewPlanBatch{
				{BatchID: "s3-b1", TaskIDs: []string{env.task}, Base: env.base, TargetCommit: env.c1, Requirements: reqs},
			},
		}
		proof, err := env.session.ReviewAuthority(t.Context(), "review-plan", plan, plan.TaskIDs)
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(env.session.Project.ReviewPlan(t.Context(), client.NewKey(), plan, proof)), "plan without delivery_stats failed")
		b := env.readBatch(t, "s3-b1")
		testassert.Nil(t, b.DeliveryStats, "expected nil delivery_stats,")

		gitRepo(t, env.repo, "checkout", "-q", env.c1)
		code, aggOut, errText := captureRun(t, []string{"--json", "aggregate", env.repo, "s3-b1"})
		testassert.Eq(t, code, 0, "aggregate s3-b1 failed (%d): %s %s", code, aggOut, errText)
		aggResp := testkit.UnmarshalJSON[struct {
			ViewHash string `json:"view_hash"`
		}](t, []byte(aggOut))
		closeFile := env.writeJSON(t, "close-s3.json", board.ReviewCloseRequest{
			BatchID: "s3-b1", ExpectedRevision: b.Revision, ViewHash: aggResp.ViewHash, Author: "codex",
			Roles: map[string]board.ReviewRoleConclusion{}, ResolvedFailures: map[string]string{}, Opinions: []board.ReviewOpinion{},
		})
		if code, out, errText := captureRun(t, []string{"--json", "close", env.repo, closeFile}); code != 0 {
			t.Fatalf("close s3-b1 failed (%d): %s %s", code, out, errText)
		}
		ext := board.ReviewPlanExtension{
			PlanID: "plan-s3", ExpectedRevision: 1, Author: "codex", Basis: "s3 extend",
			Batch: &board.ReviewPlanBatch{
				BatchID: "s3-b2", PreviousBatchID: "s3-b1", TaskIDs: []string{env.task},
				Base: env.c1, TargetCommit: env.c2, Requirements: reqs,
			},
		}
		extProof, err := env.session.ReviewAuthority(t.Context(), "review-extend-plan", ext, plan.TaskIDs)
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(env.session.Project.ReviewAction(t.Context(), client.NewKey(), "extend-plan", ext, extProof)), "extend-plan without delivery_stats failed")
		b2 := env.readBatch(t, "s3-b2")
		testassert.False(t, b2.DeliveryStats != nil, "s3-b2 delivery_stats = %+v, want nil", b2.DeliveryStats)
	})

	t.Run("malformed delivery_stats rejected cleanly", func(t *testing.T) {
		env := newDeliveryStatsRemoteEnv(t, 0)
		reqs := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}
		bad := board.ReviewDeliveryStats{Schema: 2, Base: env.base, Target: env.c1, ChangedFiles: 1, CountedFiles: 1}
		plan := board.ReviewPlan{
			Schema: 1, PlanID: "plan-s4", Author: "codex", Basis: "s4", CWD: env.repo, ReportLanguage: "en",
			TaskIDs: []string{env.task},
			Batches: []board.ReviewPlanBatch{
				{BatchID: "s4-bad", TaskIDs: []string{env.task}, Base: env.base, TargetCommit: env.c1, Requirements: reqs, DeliveryStats: &bad},
			},
		}
		proof, err := env.session.ReviewAuthority(t.Context(), "review-plan", plan, plan.TaskIDs)
		testassert.NoErr(t, err)
		_, err = env.session.Project.ReviewPlan(t.Context(), client.NewKey(), plan, proof)
		testassert.Err(t, err, "expected server to reject malformed delivery_stats")
		if !strings.Contains(err.Error(), "delivery_stats") || !strings.Contains(err.Error(), "s4-bad") {
			t.Fatalf("error %q must contain delivery_stats and s4-bad", err.Error())
		}
		testassert.Err(t, testassert.ErrOf(env.session.Project.ReviewResource(t.Context(), "plans", "plan-s4")), "plan-s4 was written on rejection")
		testassert.Err(t, testassert.ErrOf(env.session.Project.ReviewResource(t.Context(), "batches", "s4-bad")), "s4-bad was written on rejection")
	})

	t.Run("incomplete delivery_stats JSON rejected cleanly", func(t *testing.T) {
		env := newDeliveryStatsRemoteEnv(t, 0)
		reqs := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}
		rawPlan := map[string]any{
			"schema": 1, "plan_id": "plan-s4-inc", "author": "codex", "basis": "s4-inc", "cwd": env.repo, "report_language": "en",
			"task_ids": []string{env.task},
			"batches": []map[string]any{{
				"batch_id": "s4-inc", "task_ids": []string{env.task}, "base": env.base, "target_commit": env.c1, "requirements": reqs,
				"delivery_stats": map[string]any{"schema": 1, "base": env.base, "target": env.c1},
			}},
		}
		proof, err := env.session.ReviewAuthority(t.Context(), "review-plan", rawPlan, []string{env.task})
		testassert.NoErr(t, err)
		_, err = env.session.Project.ReviewPlan(t.Context(), client.NewKey(), rawPlan, proof)
		testassert.Err(t, err, "expected server to reject incomplete delivery_stats")
		if !strings.Contains(err.Error(), "delivery_stats") || !strings.Contains(err.Error(), "s4-inc") {
			t.Fatalf("error %q must contain delivery_stats and s4-inc", err.Error())
		}
		testassert.Err(t, testassert.ErrOf(env.session.Project.ReviewResource(t.Context(), "plans", "plan-s4-inc")), "plan-s4-inc was written on rejection")
		testassert.Err(t, testassert.ErrOf(env.session.Project.ReviewResource(t.Context(), "batches", "s4-inc")), "s4-inc was written on rejection")
	})

	t.Run("incomplete delivery_stats rejected even with same idempotency key as valid zero-change plan", func(t *testing.T) {
		env := newDeliveryStatsRemoteEnv(t, 0)
		reqs := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}
		validZero := map[string]any{
			"schema": 1, "plan_id": "plan-s4-idem", "author": "codex", "basis": "s4-idem", "cwd": env.repo, "report_language": "en",
			"task_ids": []string{env.task},
			"batches": []map[string]any{{
				"batch_id": "s4-idem", "task_ids": []string{env.task}, "base": env.base, "target_commit": env.c1, "requirements": reqs,
				"delivery_stats": map[string]any{
					"schema": 1, "base": env.base, "target": env.c1,
					"changed_files": 0, "markdown_files": 0, "generated_files": 0, "counted_files": 0, "added_lines": 0, "deleted_lines": 0,
				},
			}},
		}
		incomplete := map[string]any{
			"schema": 1, "plan_id": "plan-s4-idem", "author": "codex", "basis": "s4-idem", "cwd": env.repo, "report_language": "en",
			"task_ids": []string{env.task},
			"batches": []map[string]any{{
				"batch_id": "s4-idem", "task_ids": []string{env.task}, "base": env.base, "target_commit": env.c1, "requirements": reqs,
				"delivery_stats": map[string]any{"schema": 1, "base": env.base, "target": env.c1},
			}},
		}
		proof, err := env.session.ReviewAuthority(t.Context(), "review-plan", validZero, []string{env.task})
		testassert.NoErr(t, err)
		keyReverse := client.NewKey()
		_, err = env.session.Project.ReviewPlan(t.Context(), keyReverse, incomplete, proof)
		testassert.False(t, err == nil || !strings.Contains(err.Error(), "delivery_stats") || !strings.Contains(err.Error(), "s4-idem"), "incomplete first attempt: err=%v, want delivery_stats + s4-idem", err)
		testassert.NoErr(t, testassert.ErrOf(env.session.Project.ReviewPlan(t.Context(), keyReverse, validZero, proof)), "valid retry after incomplete under same key failed")
		_, err = env.session.Project.ReviewPlan(t.Context(), keyReverse, incomplete, proof)
		testassert.False(t, err == nil || !strings.Contains(err.Error(), "delivery_stats") || !strings.Contains(err.Error(), "s4-idem"), "incomplete retry of succeeded key: err=%v, want delivery_stats + s4-idem", err)
	})
}

func TestRemoteDeliveryStatsInjectedFailureAndTimeout(t *testing.T) {
	env := newDeliveryStatsRemoteEnv(t, 0)
	reqs := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}

	oldExec := runDeliveryStatsGit
	t.Cleanup(func() { runDeliveryStatsGit = oldExec })
	runDeliveryStatsGit = func(context.Context, string, []string, []byte, ...string) ([]byte, []byte, int, error) {
		return nil, []byte("fatal: remote injected failure\n"), 128, nil
	}
	planFile := env.writeJSON(t, "plan-s5.json", board.ReviewPlan{
		Schema: 1, PlanID: "plan-s5", Author: "codex", Basis: "s5", CWD: env.repo, ReportLanguage: "en",
		TaskIDs: []string{env.task},
		Batches: []board.ReviewPlanBatch{
			{BatchID: "s5-b1", TaskIDs: []string{env.task}, Base: env.base, TargetCommit: env.c1, Requirements: reqs},
		},
	})
	code, out, errText := captureRun(t, []string{"--json", "plan", env.repo, planFile})
	testassert.Eq(t, code, 0, "plan failed (%d): stdout=%s stderr=%s", code, out, errText)
	resp := testkit.UnmarshalJSON[struct {
		PlanID  string `json:"plan_id"`
		Notices []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"notices"`
	}](t, []byte(out))
	var dsNotices []string
	for _, n := range resp.Notices {
		if n.Code == deliveryStatsNoticeCode {
			dsNotices = append(dsNotices, n.Message)
		}
	}
	testassert.False(t, len(dsNotices) != 1 || !strings.Contains(dsNotices[0], "s5-b1") || !strings.Contains(dsNotices[0], "remote injected failure"), "unexpected plan notices: %+v", resp.Notices)
	b1 := env.readBatch(t, "s5-b1")
	testassert.Nil(t, b1.DeliveryStats, "s5-b1 delivery_stats")

	gitRepo(t, env.repo, "checkout", "-q", env.c1)
	code, aggOut, errText := captureRun(t, []string{"--json", "aggregate", env.repo, "s5-b1"})
	testassert.Eq(t, code, 0, "aggregate failed (%d): %s %s", code, aggOut, errText)
	aggResp := testkit.UnmarshalJSON[struct {
		ViewHash string `json:"view_hash"`
	}](t, []byte(aggOut))
	closeFile := env.writeJSON(t, "close-s5.json", board.ReviewCloseRequest{
		BatchID: "s5-b1", ExpectedRevision: b1.Revision, ViewHash: aggResp.ViewHash, Author: "codex",
		Roles: map[string]board.ReviewRoleConclusion{}, ResolvedFailures: map[string]string{}, Opinions: []board.ReviewOpinion{},
	})
	code, out, errText = captureRun(t, []string{"--json", "close", env.repo, closeFile})
	testassert.Eq(t, code, 0, "close failed (%d): %s %s", code, out, errText)

	oldBudget := deliveryStatsBudget
	t.Cleanup(func() { deliveryStatsBudget = oldBudget })
	deliveryStatsBudget = 20 * time.Millisecond
	runDeliveryStatsGit = func(ctx context.Context, _ string, _ []string, _ []byte, _ ...string) ([]byte, []byte, int, error) {
		<-ctx.Done()
		return nil, nil, 0, errDeliveryStatsTimeout
	}

	extFile := env.writeJSON(t, "extend-s5.json", board.ReviewPlanExtension{
		PlanID: "plan-s5", ExpectedRevision: 1, Author: "codex", Basis: "s5 timeout",
		Batch: &board.ReviewPlanBatch{
			BatchID: "s5-b2", PreviousBatchID: "s5-b1", TaskIDs: []string{env.task},
			Base: env.c1, TargetCommit: env.c2, Requirements: reqs,
		},
	})
	code, out, errText = captureRun(t, []string{"--json", "extend-plan", env.repo, extFile})
	testassert.Eq(t, code, 0, "extend-plan timeout failed (%d): stdout=%s stderr=%s", code, out, errText)
	resp = struct {
		PlanID  string `json:"plan_id"`
		Notices []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"notices"`
	}{}
	testassert.NoErr(t, json.Unmarshal([]byte(out), &resp))
	dsNotices = nil
	for _, n := range resp.Notices {
		if n.Code == deliveryStatsNoticeCode {
			dsNotices = append(dsNotices, n.Message)
		}
	}
	testassert.False(t, len(dsNotices) != 1 || !strings.Contains(dsNotices[0], "s5-b2") || !strings.Contains(dsNotices[0], "deadline"), "unexpected extend-plan timeout notices: %+v", resp.Notices)
	b2 := env.readBatch(t, "s5-b2")
	testassert.Nil(t, b2.DeliveryStats, "s5-b2 delivery_stats")
}
