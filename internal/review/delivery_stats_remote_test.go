package review

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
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
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	env := &deliveryStatsRemoteEnv{
		repo:   repo,
		bodies: map[string][]byte{},
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" && reportedProtocol > 0 {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.VersionInfo{
				Protocol:      reportedProtocol,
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
	rawCfg, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rawCfg, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["server"] = map[string]string{"url": httpServer.URL}
	cfg["project"] = map[string]string{"name": "dstats-e2e"}
	updatedCfg, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, updatedCfg, 0o600); err != nil {
		t.Fatal(err)
	}
	effective, err := config.Load(false)
	if err != nil {
		t.Fatal(err)
	}
	session, err := remote.Open(t.Context(), effective, root)
	if err != nil {
		t.Fatal(err)
	}
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{
		Type: "feature", Slug: "dstats-e2e", Title: "Delivery stats e2e", Language: "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	if _, err := session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{
		Path: "spec.md", Text: text, ExpectedRevision: task.Revision,
	}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil); err != nil {
		t.Fatal(err)
	}
	grant, err := session.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{
		BranchMode: "main-only", ClientID: session.Client.ClientID(), ExecutionID: "dstats-exec", Owner: "codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	cred := remote.Credential{
		ServerURL: session.ServerURL, ClientID: session.Client.ClientID(), ProjectID: session.Info.ID,
		TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation,
		Token: grant.Token, RenewedAt: grant.Claim.RenewedAt, TTL: grant.TTL, RenewInterval: grant.RenewInterval,
	}
	if err := session.SaveCredential(cred); err != nil {
		t.Fatal(err)
	}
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
	return env
}

func (e *deliveryStatsRemoteEnv) readBatch(t *testing.T, batchID string) board.ReviewBatch {
	t.Helper()
	raw, err := e.session.Project.ReviewResource(t.Context(), "batches", batchID)
	if err != nil {
		t.Fatalf("GET batch %s: %v", batchID, err)
	}
	var b board.ReviewBatch
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatalf("unmarshal batch %s: %v", batchID, err)
	}
	return b
}

func (e *deliveryStatsRemoteEnv) writeJSON(t *testing.T, name string, v any) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// S1: Plan and extend-plan against protocol 9 server record measured
// delivery_stats on batch records while aggregate output omits delivery_stats.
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
	if code != 0 {
		t.Fatalf("plan failed (%d): stdout=%s stderr=%s", code, out, errText)
	}
	b1 := env.readBatch(t, "s1-b1")
	if b1.DeliveryStats == nil {
		t.Fatalf("s1-b1 missing delivery_stats")
	}
	if b1.DeliveryStats.Schema != 1 || b1.DeliveryStats.Base != env.base || b1.DeliveryStats.Target != env.c1 ||
		b1.DeliveryStats.ChangedFiles != 2 || b1.DeliveryStats.MarkdownFiles != 1 || b1.DeliveryStats.CountedFiles != 1 {
		t.Fatalf("s1-b1 delivery_stats = %+v", b1.DeliveryStats)
	}

	// Aggregate output must not contain delivery_stats.
	code, aggOut, errText := captureRun(t, []string{"--json", "aggregate", env.repo, "s1-b1"})
	if code != 0 {
		t.Fatalf("aggregate failed (%d): stdout=%s stderr=%s", code, aggOut, errText)
	}
	if strings.Contains(aggOut, "delivery_stats") {
		t.Fatalf("aggregate output contains delivery_stats: %s", aggOut)
	}

	// Close s1-b1, then extend-plan with s1-b2 on c2.
	gitRepo(t, env.repo, "checkout", "-q", env.c1)
	var aggResp struct {
		ViewHash string `json:"view_hash"`
	}
	if err := json.Unmarshal([]byte(aggOut), &aggResp); err != nil {
		t.Fatal(err)
	}
	closeFile := env.writeJSON(t, "close.json", board.ReviewCloseRequest{
		BatchID: "s1-b1", ExpectedRevision: b1.Revision, ViewHash: aggResp.ViewHash, Author: "codex",
		Roles: map[string]board.ReviewRoleConclusion{}, ResolvedFailures: map[string]string{}, Opinions: []board.ReviewOpinion{},
	})
	code, out, errText = captureRun(t, []string{"--json", "close", env.repo, closeFile})
	if code != 0 {
		t.Fatalf("close failed (%d): stdout=%s stderr=%s", code, out, errText)
	}

	extFile := env.writeJSON(t, "extend.json", board.ReviewPlanExtension{
		PlanID: "plan-s1", ExpectedRevision: 1, Author: "codex", Basis: "s1 extend",
		Batch: &board.ReviewPlanBatch{
			BatchID: "s1-b2", PreviousBatchID: "s1-b1", TaskIDs: []string{env.task},
			Base: env.c1, TargetCommit: env.c2, Requirements: reqs,
		},
	})
	code, out, errText = captureRun(t, []string{"--json", "extend-plan", env.repo, extFile})
	if code != 0 {
		t.Fatalf("extend-plan failed (%d): stdout=%s stderr=%s", code, out, errText)
	}
	b2 := env.readBatch(t, "s1-b2")
	if b2.DeliveryStats == nil {
		t.Fatalf("s1-b2 missing delivery_stats")
	}
	if b2.DeliveryStats.Base != env.base || b2.DeliveryStats.Target != env.c2 ||
		b2.DeliveryStats.ChangedFiles != 3 || b2.DeliveryStats.MarkdownFiles != 1 || b2.DeliveryStats.CountedFiles != 2 {
		t.Fatalf("s1-b2 delivery_stats = %+v", b2.DeliveryStats)
	}
}

// S2: Against a server reporting protocol 8 (< 9), Git batches skip
// measurement, omit delivery_stats from the wire body, emit one notice, and
// succeed; batchless extend-plan (seal) emits no notice.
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
	if code != 0 {
		t.Fatalf("plan against protocol 8 failed (%d): stdout=%s stderr=%s", code, out, errText)
	}
	if gitCalls != 0 {
		t.Fatalf("expected 0 git measurement calls against protocol 8 server, got %d", gitCalls)
	}
	var resp struct {
		PlanID  string `json:"plan_id"`
		Notices []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"notices"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("unmarshal stdout %q: %v", out, err)
	}
	var dsNotices []string
	for _, n := range resp.Notices {
		if n.Code == deliveryStatsNoticeCode {
			dsNotices = append(dsNotices, n.Message)
		}
	}
	if len(dsNotices) != 1 {
		t.Fatalf("expected 1 %s notice, got %+v", deliveryStatsNoticeCode, resp.Notices)
	}
	env.mu.Lock()
	planBody := env.bodies["/api/v1/projects/"+env.session.Info.ID+"/reviews/plan"]
	env.mu.Unlock()
	if bytes.Contains(planBody, []byte("delivery_stats")) {
		t.Fatalf("wire body to protocol 8 server must omit delivery_stats: %s", planBody)
	}

	// Close s2-b1 and verify extend-plan WITH a Git batch against protocol 8
	// also skips measurement, omits delivery_stats on the wire, and emits one notice.
	gitRepo(t, env.repo, "checkout", "-q", env.c1)
	b1 := env.readBatch(t, "s2-b1")
	code, aggOut, errText := captureRun(t, []string{"--json", "aggregate", env.repo, "s2-b1"})
	if code != 0 {
		t.Fatalf("aggregate failed (%d): %s %s", code, aggOut, errText)
	}
	var aggResp struct {
		ViewHash string `json:"view_hash"`
	}
	if err := json.Unmarshal([]byte(aggOut), &aggResp); err != nil {
		t.Fatal(err)
	}
	closeFile := env.writeJSON(t, "close-s2.json", board.ReviewCloseRequest{
		BatchID: "s2-b1", ExpectedRevision: b1.Revision, ViewHash: aggResp.ViewHash, Author: "codex",
		Roles: map[string]board.ReviewRoleConclusion{}, ResolvedFailures: map[string]string{}, Opinions: []board.ReviewOpinion{},
	})
	code, out, errText = captureRun(t, []string{"--json", "close", env.repo, closeFile})
	if code != 0 {
		t.Fatalf("close s2-b1 failed (%d): %s %s", code, out, errText)
	}
	extFile := env.writeJSON(t, "extend-old.json", board.ReviewPlanExtension{
		PlanID: "plan-s2", ExpectedRevision: 1, Author: "codex", Basis: "s2 extend",
		Batch: &board.ReviewPlanBatch{
			BatchID: "s2-b2", PreviousBatchID: "s2-b1", TaskIDs: []string{env.task},
			Base: env.c1, TargetCommit: env.c2, Requirements: reqs,
		},
	})
	code, out, errText = captureRun(t, []string{"--json", "extend-plan", env.repo, extFile})
	if code != 0 {
		t.Fatalf("extend-plan against protocol 8 failed (%d): stdout=%s stderr=%s", code, out, errText)
	}
	if gitCalls != 0 {
		t.Fatalf("expected 0 git calls after extend-plan against protocol 8, got %d", gitCalls)
	}
	resp.Notices = nil
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("unmarshal extend stdout %q: %v", out, err)
	}
	dsNotices = nil
	for _, n := range resp.Notices {
		if n.Code == deliveryStatsNoticeCode {
			dsNotices = append(dsNotices, n.Message)
		}
	}
	if len(dsNotices) != 1 {
		t.Fatalf("expected 1 %s notice on extend-plan against protocol 8, got %+v", deliveryStatsNoticeCode, resp.Notices)
	}
	env.mu.Lock()
	extBody := env.bodies["/api/v1/projects/"+env.session.Info.ID+"/reviews/actions/extend-plan"]
	env.mu.Unlock()
	if bytes.Contains(extBody, []byte("delivery_stats")) {
		t.Fatalf("extend-plan wire body to protocol 8 server must omit delivery_stats: %s", extBody)
	}
	if b2 := env.readBatch(t, "s2-b2"); b2.DeliveryStats != nil {
		t.Fatalf("s2-b2 delivery_stats = %+v, want nil", b2.DeliveryStats)
	}

	// Seal without batch must emit no review_delivery_stats notice.
	sealFile := env.writeJSON(t, "seal-old.json", board.ReviewPlanExtension{
		PlanID: "plan-s2", ExpectedRevision: 2, Author: "codex", Basis: "seal", Seal: true,
	})
	code, out, errText = captureRun(t, []string{"--json", "extend-plan", env.repo, sealFile})
	if code != 0 {
		t.Fatalf("seal against protocol 8 failed (%d): stdout=%s stderr=%s", code, out, errText)
	}
	if strings.Contains(out, deliveryStatsNoticeCode) || strings.Contains(errText, deliveryStatsNoticeCode) {
		t.Fatalf("batchless extend-plan against protocol 8 should emit no notice: out=%s err=%s", out, errText)
	}
}

// S3 & S4: Protocol 9 server accepts requests without delivery_stats (older
// client) and rejects malformed delivery_stats without writing plan or batch.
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
		if err != nil {
			t.Fatal(err)
		}
		if _, err := env.session.Project.ReviewPlan(t.Context(), client.NewKey(), plan, proof); err != nil {
			t.Fatalf("plan without delivery_stats failed: %v", err)
		}
		b := env.readBatch(t, "s3-b1")
		if b.DeliveryStats != nil {
			t.Fatalf("expected nil delivery_stats, got %+v", b.DeliveryStats)
		}

		// Close s3-b1 and send extend-plan without delivery_stats (older client).
		gitRepo(t, env.repo, "checkout", "-q", env.c1)
		code, aggOut, errText := captureRun(t, []string{"--json", "aggregate", env.repo, "s3-b1"})
		if code != 0 {
			t.Fatalf("aggregate s3-b1 failed (%d): %s %s", code, aggOut, errText)
		}
		var aggResp struct {
			ViewHash string `json:"view_hash"`
		}
		if err := json.Unmarshal([]byte(aggOut), &aggResp); err != nil {
			t.Fatal(err)
		}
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
		if err != nil {
			t.Fatal(err)
		}
		if _, err := env.session.Project.ReviewAction(t.Context(), client.NewKey(), "extend-plan", ext, extProof); err != nil {
			t.Fatalf("extend-plan without delivery_stats failed: %v", err)
		}
		if b2 := env.readBatch(t, "s3-b2"); b2.DeliveryStats != nil {
			t.Fatalf("s3-b2 delivery_stats = %+v, want nil", b2.DeliveryStats)
		}
	})

	t.Run("malformed delivery_stats rejected cleanly", func(t *testing.T) {
		env := newDeliveryStatsRemoteEnv(t, 0)
		reqs := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}
		bad := board.ReviewDeliveryStats{
			Schema: 2, Base: env.base, Target: env.c1, ChangedFiles: 1, CountedFiles: 1,
		}
		plan := board.ReviewPlan{
			Schema: 1, PlanID: "plan-s4", Author: "codex", Basis: "s4", CWD: env.repo, ReportLanguage: "en",
			TaskIDs: []string{env.task},
			Batches: []board.ReviewPlanBatch{
				{BatchID: "s4-bad", TaskIDs: []string{env.task}, Base: env.base, TargetCommit: env.c1, Requirements: reqs, DeliveryStats: &bad},
			},
		}
		proof, err := env.session.ReviewAuthority(t.Context(), "review-plan", plan, plan.TaskIDs)
		if err != nil {
			t.Fatal(err)
		}
		_, err = env.session.Project.ReviewPlan(t.Context(), client.NewKey(), plan, proof)
		if err == nil {
			t.Fatalf("expected server to reject malformed delivery_stats")
		}
		if !strings.Contains(err.Error(), "delivery_stats") || !strings.Contains(err.Error(), "s4-bad") {
			t.Fatalf("error %q must contain delivery_stats and s4-bad", err.Error())
		}
		if _, err := env.session.Project.ReviewResource(t.Context(), "plans", "plan-s4"); err == nil {
			t.Fatalf("plan-s4 was written on rejection")
		}
		if _, err := env.session.Project.ReviewResource(t.Context(), "batches", "s4-bad"); err == nil {
			t.Fatalf("s4-bad was written on rejection")
		}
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
		if err != nil {
			t.Fatal(err)
		}
		_, err = env.session.Project.ReviewPlan(t.Context(), client.NewKey(), rawPlan, proof)
		if err == nil {
			t.Fatalf("expected server to reject incomplete delivery_stats")
		}
		if !strings.Contains(err.Error(), "delivery_stats") || !strings.Contains(err.Error(), "s4-inc") {
			t.Fatalf("error %q must contain delivery_stats and s4-inc", err.Error())
		}
		if _, err := env.session.Project.ReviewResource(t.Context(), "plans", "plan-s4-inc"); err == nil {
			t.Fatalf("plan-s4-inc was written on rejection")
		}
		if _, err := env.session.Project.ReviewResource(t.Context(), "batches", "s4-inc"); err == nil {
			t.Fatalf("s4-inc was written on rejection")
		}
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
		if err != nil {
			t.Fatal(err)
		}
		// Reverse order first: incomplete fails before receipting, then valid succeeds under the same key.
		keyReverse := client.NewKey()
		_, err = env.session.Project.ReviewPlan(t.Context(), keyReverse, incomplete, proof)
		if err == nil || !strings.Contains(err.Error(), "delivery_stats") || !strings.Contains(err.Error(), "s4-idem") {
			t.Fatalf("incomplete first attempt: err=%v, want delivery_stats + s4-idem", err)
		}
		if _, err := env.session.Project.ReviewPlan(t.Context(), keyReverse, validZero, proof); err != nil {
			t.Fatalf("valid retry after incomplete under same key failed: %v", err)
		}
		// Forward order: retrying the succeeded key with incomplete JSON is still rejected (never replays 200).
		_, err = env.session.Project.ReviewPlan(t.Context(), keyReverse, incomplete, proof)
		if err == nil || !strings.Contains(err.Error(), "delivery_stats") || !strings.Contains(err.Error(), "s4-idem") {
			t.Fatalf("incomplete retry of succeeded key: err=%v, want delivery_stats + s4-idem", err)
		}
	})
}

// S5: End-to-end injected Git failure and timeout on plan and extend-plan
// succeed, leave delivery_stats absent, and emit one notice per failed batch.
func TestRemoteDeliveryStatsInjectedFailureAndTimeout(t *testing.T) {
	env := newDeliveryStatsRemoteEnv(t, 0)
	reqs := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}

	// Plan with injected Git failure.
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
	if code != 0 {
		t.Fatalf("plan failed (%d): stdout=%s stderr=%s", code, out, errText)
	}
	var resp struct {
		PlanID  string `json:"plan_id"`
		Notices []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"notices"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatal(err)
	}
	var dsNotices []string
	for _, n := range resp.Notices {
		if n.Code == deliveryStatsNoticeCode {
			dsNotices = append(dsNotices, n.Message)
		}
	}
	if len(dsNotices) != 1 || !strings.Contains(dsNotices[0], "s5-b1") || !strings.Contains(dsNotices[0], "remote injected failure") {
		t.Fatalf("unexpected plan notices: %+v", resp.Notices)
	}
	b1 := env.readBatch(t, "s5-b1")
	if b1.DeliveryStats != nil {
		t.Fatalf("s5-b1 delivery_stats = %+v, want nil", b1.DeliveryStats)
	}

	// Close s5-b1, then extend-plan with injected timeout.
	gitRepo(t, env.repo, "checkout", "-q", env.c1)
	code, aggOut, errText := captureRun(t, []string{"--json", "aggregate", env.repo, "s5-b1"})
	if code != 0 {
		t.Fatalf("aggregate failed (%d): %s %s", code, aggOut, errText)
	}
	var aggResp struct {
		ViewHash string `json:"view_hash"`
	}
	if err := json.Unmarshal([]byte(aggOut), &aggResp); err != nil {
		t.Fatal(err)
	}
	closeFile := env.writeJSON(t, "close-s5.json", board.ReviewCloseRequest{
		BatchID: "s5-b1", ExpectedRevision: b1.Revision, ViewHash: aggResp.ViewHash, Author: "codex",
		Roles: map[string]board.ReviewRoleConclusion{}, ResolvedFailures: map[string]string{}, Opinions: []board.ReviewOpinion{},
	})
	code, out, errText = captureRun(t, []string{"--json", "close", env.repo, closeFile})
	if code != 0 {
		t.Fatalf("close failed (%d): %s %s", code, out, errText)
	}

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
	if code != 0 {
		t.Fatalf("extend-plan timeout failed (%d): stdout=%s stderr=%s", code, out, errText)
	}
	resp = struct {
		PlanID  string `json:"plan_id"`
		Notices []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"notices"`
	}{}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatal(err)
	}
	dsNotices = nil
	for _, n := range resp.Notices {
		if n.Code == deliveryStatsNoticeCode {
			dsNotices = append(dsNotices, n.Message)
		}
	}
	if len(dsNotices) != 1 || !strings.Contains(dsNotices[0], "s5-b2") || !strings.Contains(dsNotices[0], "deadline") {
		t.Fatalf("unexpected extend-plan timeout notices: %+v", resp.Notices)
	}
	b2 := env.readBatch(t, "s5-b2")
	if b2.DeliveryStats != nil {
		t.Fatalf("s5-b2 delivery_stats = %+v, want nil", b2.DeliveryStats)
	}
}

// S6: End-to-end joint publication pending-confirmation retry persists the
// first frozen payload (both when first measurement succeeded and when first
// measurement failed and omitted delivery_stats), and subsequent retries after
// publication reuse the published result without re-confirmation.
func TestRemoteDeliveryStatsJointPublicationPendingFreezePersistsFirstPayload(t *testing.T) {
	base := strings.Repeat("a", 40)
	target := strings.Repeat("b", 40)
	reqs := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}
	stats1 := board.ReviewDeliveryStats{
		Schema: 1, Base: base, Target: target,
		ChangedFiles: 5, MarkdownFiles: 1, GeneratedFiles: 0, CountedFiles: 4, AddedLines: 10, DeletedLines: 2,
	}
	stats2 := board.ReviewDeliveryStats{
		Schema: 1, Base: base, Target: target,
		ChangedFiles: 12, MarkdownFiles: 2, GeneratedFiles: 1, CountedFiles: 9, AddedLines: 80, DeletedLines: 20,
	}

	runCase := func(t *testing.T, planID, batchID string, firstStats, retryStats *board.ReviewDeliveryStats) {
		t.Helper()
		t.Setenv(remote.EnvExecutionID, "")
		t.Setenv(remote.EnvCoordinatorExecutionID, "")
		t.Setenv(config.EnvLang, "en")
		t.Setenv(config.EnvLangCLI, "1")

		srv, err := server.Open(server.Options{
			DataDir: filepath.Join(t.TempDir(), "server"),
			Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
		if err != nil {
			t.Fatal(err)
		}
		httpServer := httptest.NewServer(srv.Handler())
		t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })

		holderClient, err := client.New(httpServer.URL, "host-holder")
		if err != nil {
			t.Fatal(err)
		}
		coordClient, err := client.New(httpServer.URL, "host-coord")
		if err != nil {
			t.Fatal(err)
		}
		info, err := holderClient.Register(t.Context(), "joint-dstats", "")
		if err != nil {
			t.Fatal(err)
		}
		holder := &remote.Session{Client: holderClient, Project: holderClient.Project(info.ID), Info: info, ServerURL: httpServer.URL, Home: t.TempDir()}
		coord := &remote.Session{Client: coordClient, Project: coordClient.Project(info.ID), Info: info, ServerURL: httpServer.URL, Home: t.TempDir()}

		const groupID = "20261208-joint-dstats-group"
		task, err := holder.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "joint-member", Title: "Joint member", Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+groupID, 1)
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
		if task, err = holder.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err = holder.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil); err != nil {
			t.Fatal(err)
		}
		grant, err := holder.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{
			BranchMode: "main-only", ClientID: holderClient.ClientID(), ExecutionID: "holder-exec", Owner: "codex",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := holder.SaveCredential(remote.Credential{
			ServerURL: holder.ServerURL, ClientID: holderClient.ClientID(), ProjectID: info.ID,
			TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation,
			Token: grant.Token, RenewedAt: grant.Claim.RenewedAt, TTL: grant.TTL, RenewInterval: grant.RenewInterval,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := coord.AcquireCoordinator(t.Context(), board.CoordinatorClaim{
			GroupID: groupID, Owner: "coordinator", Token: "label", Basis: "joint test", Members: []string{task.TaskID},
		}, ""); err != nil {
			t.Fatal(err)
		}

		makePlan := func(ds *board.ReviewDeliveryStats) board.ReviewPlan {
			return board.ReviewPlan{
				Schema: 1, PlanID: planID, Author: "coordinator", Basis: "joint", CWD: "/repo", ReportLanguage: "en",
				TaskIDs: []string{task.TaskID},
				Batches: []board.ReviewPlanBatch{{
					BatchID: batchID, TaskIDs: []string{task.TaskID}, Base: base, TargetCommit: target,
					Requirements: reqs, DeliveryStats: ds,
				}},
			}
		}

		pubIDPattern := regexp.MustCompile(`review-[0-9a-f]+`)
		// 1. Coordinator prepares pending publication with firstStats.
		_, err = sendReviewPlan(t.Context(), coord, makePlan(firstStats))
		var confirmErr *remote.ConfirmationPending
		if !errors.As(err, &confirmErr) {
			t.Fatalf("first sendReviewPlan err = %v, want ConfirmationPending", err)
		}
		pubID := pubIDPattern.FindString(confirmErr.Error())
		if pubID == "" {
			t.Fatalf("missing publication ID in %q", confirmErr.Error())
		}

		// 2. Coordinator retries while pending with retryStats -> reuses same publication ID.
		_, err = sendReviewPlan(t.Context(), coord, makePlan(retryStats))
		var confirmErr2 *remote.ConfirmationPending
		if !errors.As(err, &confirmErr2) || pubIDPattern.FindString(confirmErr2.Error()) != pubID {
			t.Fatalf("pending retry err = %v, want same publication %s", err, pubID)
		}

		// 3. Holder confirms the prepared publication.
		t.Setenv(remote.EnvExecutionID, grant.Claim.ExecutionID)
		if _, err := confirmPublication(t.Context(), holder, pubID, task.TaskID); err != nil {
			t.Fatalf("holder confirm: %v", err)
		}
		t.Setenv(remote.EnvExecutionID, "")

		// 4. Coordinator retries with retryStats -> publishes the first frozen payload.
		if _, err := sendReviewPlan(t.Context(), coord, makePlan(retryStats)); err != nil {
			t.Fatalf("publish after confirm: %v", err)
		}

		// 5. Verify the persisted batch record on the server holds firstStats (not retryStats).
		raw, err := holder.Project.ReviewResource(t.Context(), "batches", batchID)
		if err != nil {
			t.Fatal(err)
		}
		var stored board.ReviewBatch
		if err := json.Unmarshal(raw, &stored); err != nil {
			t.Fatal(err)
		}
		if firstStats == nil {
			if stored.DeliveryStats != nil {
				t.Fatalf("stored delivery_stats = %+v, want nil (first unmeasured payload)", stored.DeliveryStats)
			}
		} else if stored.DeliveryStats == nil || *stored.DeliveryStats != *firstStats {
			t.Fatalf("stored delivery_stats = %+v, want first frozen %+v", stored.DeliveryStats, *firstStats)
		}

		// 6. Rerun again after publication with different stats -> succeeds without re-confirmation.
		if _, err := sendReviewPlan(t.Context(), coord, makePlan(retryStats)); err != nil {
			t.Fatalf("post-publish rerun failed: %v", err)
		}
	}

	t.Run("first measured payload persisted", func(t *testing.T) {
		runCase(t, "plan-s6-measured", "s6-b1", &stats1, &stats2)
	})
	t.Run("first unmeasured payload persisted", func(t *testing.T) {
		runCase(t, "plan-s6-unmeasured", "s6-b2", nil, &stats2)
	})
}
