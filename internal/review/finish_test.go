package review

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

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

type compositeReviewEnv struct {
	t            *testing.T
	root         string
	repo         string
	configPath   string
	srv          *server.Server
	httpServer   *httptest.Server
	session      *remote.Session
	base         string
	c1           string
	c2           string
	mu           sync.Mutex
	writes       []recordedHTTPWrite
	beforeHandle func(r *http.Request) bool
}

type recordedHTTPWrite struct {
	method string
	path   string
	body   []byte
}

func newCompositeReviewEnv(t *testing.T, projectName string, bindOrigin bool, bindLocal bool) *compositeReviewEnv {
	t.Helper()
	root := t.TempDir()
	repo := initIsolatedGitRepo(t)
	configPath := filepath.Join(root, "config.json")
	setupLang(t, configPath)
	t.Setenv(board.EnvBoardDir, filepath.Join(root, "forbidden-board"))
	t.Setenv(remote.EnvClientHome, filepath.Join(root, "client"))
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")
	useServer(t)

	writeRepoFile(t, repo, "main.go", []byte("package main\n"))
	base := commitAll(t, repo, "base")
	writeRepoFile(t, repo, "main.go", []byte("package main\nvar v = 1\n"))
	c1 := commitAll(t, repo, "c1")
	writeRepoFile(t, repo, "main.go", []byte("package main\nvar v = 2\n"))
	c2 := commitAll(t, repo, "c2")

	if bindOrigin {
		bare := filepath.Join(root, "origin.git")
		gitRepo(t, root, "init", "--bare", "-q", bare)
		gitRepo(t, repo, "remote", "add", "origin", bare)
		gitRepo(t, repo, "push", "-q", "-u", "origin", "HEAD")
	}

	srv, err := server.Open(server.Options{
		DataDir: filepath.Join(root, "server"),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })

	env := &compositeReviewEnv{
		t:          t,
		root:       root,
		repo:       repo,
		configPath: configPath,
		srv:        srv,
		base:       base,
		c1:         c1,
		c2:         c2,
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			body, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				http.Error(w, readErr.Error(), http.StatusInternalServerError)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			env.mu.Lock()
			env.writes = append(env.writes, recordedHTTPWrite{method: r.Method, path: r.URL.Path, body: body})
			hook := env.beforeHandle
			env.mu.Unlock()
			if hook != nil && hook(r) {
				http.Error(w, `{"code":"internal","message":"injected failure"}`, http.StatusInternalServerError)
				return
			}
		}
		srv.Handler().ServeHTTP(w, r)
	})
	env.httpServer = httptest.NewServer(handler)
	t.Cleanup(env.httpServer.Close)

	var cfg map[string]any
	testassert.NoErr(t, json.Unmarshal([]byte(testkit.ReadFile(t, configPath)), &cfg))
	cfg["server"] = map[string]string{"url": env.httpServer.URL}
	cfg["project"] = map[string]string{"name": projectName}
	testassert.NoErr(t, os.WriteFile(configPath, testkit.MarshalJSON(t, cfg), 0o600))

	t.Chdir(repo)
	effective, err := config.Load(false)
	testassert.NoErr(t, err)
	openDir := root
	openOpts := remote.OpenOptions{}
	if bindOrigin {
		openDir = repo
	} else if bindLocal {
		openDir = repo
		openOpts.LocalBinding = true
	}
	session, err := remote.OpenWith(t.Context(), effective, openDir, openOpts)
	testassert.NoErr(t, err)
	env.session = session
	env.resetWrites()
	return env
}

func (e *compositeReviewEnv) resetWrites() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.writes = nil
}

func (e *compositeReviewEnv) nonProjectWrites() []recordedHTTPWrite {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []recordedHTTPWrite
	for _, w := range e.writes {
		if w.method == http.MethodPost && w.path == "/api/v1/projects" {
			continue
		}
		out = append(out, w)
	}
	return out
}

func (e *compositeReviewEnv) lastCloseRequest() board.ReviewCloseRequest {
	e.t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := len(e.writes) - 1; i >= 0; i-- {
		if strings.HasSuffix(e.writes[i].path, "/reviews/close") {
			var payload struct {
				Request board.ReviewCloseRequest `json:"request"`
			}
			testassert.NoErr(e.t, json.Unmarshal(e.writes[i].body, &payload))
			return payload.Request
		}
	}
	e.t.Fatal("no /reviews/close write recorded")
	return board.ReviewCloseRequest{}
}

func (e *compositeReviewEnv) createWorkingCard(slug, language, owner string, setExecEnv bool) (api.Task, remote.Credential) {
	e.t.Helper()
	task, err := e.session.Project.NewTask(e.t.Context(), "", api.NewTask{
		Type:     "feature",
		Slug:     slug,
		Title:    "Test " + slug,
		Language: language,
	})
	testassert.NoErr(e.t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	task, err = e.session.Project.PutDocument(e.t.Context(), "", task.TaskID, api.Document{
		Path:             "spec.md",
		Text:             text,
		ExpectedRevision: task.Revision,
	}, nil)
	testassert.NoErr(e.t, err)
	task, err = e.session.Project.Move(e.t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(e.t, err)
	grant, err := e.session.Project.Claim(e.t.Context(), "", task.TaskID, api.ClaimRequest{
		BranchMode:     "main-only",
		PolicyRevision: e.session.PolicyRevision(),
		ClientID:       e.session.Client.ClientID(),
		ExecutionID:    "exec-" + slug,
		Owner:          owner,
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
	}
	testassert.NoErr(e.t, e.session.SaveCredential(cred))
	if setExecEnv {
		e.t.Setenv(remote.EnvExecutionID, grant.Claim.ExecutionID)
	}
	shown, err := e.session.Project.Show(e.t.Context(), task.TaskID)
	testassert.NoErr(e.t, err)
	return shown, cred
}

func (e *compositeReviewEnv) createPlan(plan board.ReviewPlan) {
	e.t.Helper()
	_, err := sendReviewPlan(e.t.Context(), e.session, plan)
	testassert.NoErr(e.t, err)
}

func (e *compositeReviewEnv) publishRun(input board.ReviewInput, advance *board.ReviewAdvance, report []byte, execStatus string) board.ReviewRun {
	e.t.Helper()
	store, err := newRemoteReviewStore(e.session)
	testassert.NoErr(e.t, err)
	unlock, err := store.Lock(input.RunID)
	testassert.NoErr(e.t, err)
	defer func() { _ = unlock() }()
	reviewContext := []byte("")
	if input.PreviousRunID != "" {
		reviewContext, err = store.Incremental(input.PreviousRunID)
		testassert.NoErr(e.t, err)
	}
	originals := map[string][]byte{
		"task-context.md":   []byte("task context"),
		"review-context.md": reviewContext,
	}
	run, _, err := store.Prepare(input, nil, advance, originals, "test")
	testassert.NoErr(e.t, err)
	for _, name := range []string{"prompt.txt", config.ReviewContractFilename, "evidence.txt"} {
		testassert.NoErr(e.t, store.Artifact(run.RunID, name, []byte("artifact "+name)))
	}
	run.LaunchStatus = "started"
	run.ExecutionStatus = execStatus
	if execStatus == "ok" {
		run.ExitCode = 0
	} else {
		run.ExitCode = 1
		run.FailureReason = "simulated failure"
	}
	run, err = store.Finalize(run, report)
	testassert.NoErr(e.t, err)
	run, failures, err := store.Publish(run.RunID)
	testassert.NoErr(e.t, err)
	testassert.Eq(e.t, len(failures), 0)
	testassert.NoErr(e.t, store.Complete(run.RunID))
	return run
}

func (e *compositeReviewEnv) assignRun(run board.ReviewRun, author string, items map[string][]string) {
	e.t.Helper()
	req := board.ReviewAssignment{
		RunID:   run.RunID,
		BatchID: run.BatchID,
		Author:  author,
		Basis:   "assign findings",
		Items:   items,
	}
	proof, err := e.session.ReviewAuthority(e.t.Context(), "review-assign", req, run.TaskIDs)
	testassert.NoErr(e.t, err)
	_, err = e.session.Project.ReviewAction(e.t.Context(), client.NewKey(), "assign", req, proof)
	testassert.NoErr(e.t, err)
}

func (e *compositeReviewEnv) disposeFinding(d board.ReviewDisposition) {
	e.t.Helper()
	task, err := e.session.Project.Show(e.t.Context(), d.TaskID)
	testassert.NoErr(e.t, err)
	payload := map[string]any{"disposition": d, "expected_revision": task.Revision}
	proof, err := e.session.ReviewAuthority(e.t.Context(), "review-disposition", payload, []string{d.TaskID})
	testassert.NoErr(e.t, err)
	_, err = e.session.Project.ReviewAction(e.t.Context(), client.NewKey(), "disposition", payload, proof)
	testassert.NoErr(e.t, err)
}

func structuredReport(findings []board.ReviewFinding, nonBlocking []board.ReviewFinding) []byte {
	if findings == nil {
		findings = []board.ReviewFinding{}
	}
	if nonBlocking == nil {
		nonBlocking = []board.ReviewFinding{}
	}
	body, _ := json.Marshal(map[string]any{
		"FINDINGS":     findings,
		"NON_BLOCKING": nonBlocking,
	})
	return []byte("Review summary.\n\n```kander-findings\n" + string(body) + "\n```\n")
}

func runReviewCmd(args ...string) (int, string, string) {
	return commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), args...)
	})
}

func TestFinishCommandFlagsAndBasisValidation(t *testing.T) {
	cmd := NewCommand()
	finishCmd, _, err := cmd.Find([]string{"finish"})
	testassert.NoErr(t, err)
	testassert.Eq(t, finishCmd.Annotations[command.NeedsProject], "true")
	testassert.True(t, finishCmd.LocalNonPersistentFlags().Lookup("schema") == nil, "finish must not declare --schema")
	testassert.True(t, finishCmd.LocalNonPersistentFlags().Lookup("json") == nil, "finish must not declare --json")
	testassert.True(t, finishCmd.LocalNonPersistentFlags().Lookup("basis") != nil, "finish must declare --basis")

	requests := 0
	spy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	defer spy.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	setupLang(t, cfgPath)
	var cfg map[string]any
	testassert.NoErr(t, json.Unmarshal([]byte(testkit.ReadFile(t, cfgPath)), &cfg))
	cfg["server"] = map[string]string{"url": spy.URL}
	cfg["project"] = map[string]string{"name": "spy"}
	testassert.NoErr(t, os.WriteFile(cfgPath, testkit.MarshalJSON(t, cfg), 0o600))

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"missing equals", []string{"finish", "/abs/repo", "batch-1", "--basis", "PMQA"}},
		{"empty text", []string{"finish", "/abs/repo", "batch-1", "--basis", "PMQA="}},
		{"blank text", []string{"finish", "/abs/repo", "batch-1", "--basis", "PMQA=   "}},
		{"unknown role", []string{"finish", "/abs/repo", "batch-1", "--basis", "QA=verified"}},
		{"lowercase role", []string{"finish", "/abs/repo", "batch-1", "--basis", "pmqa=verified"}},
		{"duplicate role", []string{"finish", "/abs/repo", "batch-1", "--basis", "PMQA=one", "--basis", "PMQA=two"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := runReviewCmd(append([]string{"--json"}, tc.args...)...)
			testassert.Eq(t, code, 2, "stderr=%s", stderr)
			var errObj struct {
				Error command.Notice `json:"error"`
			}
			testassert.NoErr(t, json.Unmarshal([]byte(stderr), &errObj))
			testassert.Eq(t, errObj.Error.Code, command.CodeUsage)
		})
	}
	testassert.Eq(t, requests, 0, "usage errors must not send HTTP requests")
}

func TestBuildFinishCloseRequestUnitCases(t *testing.T) {
	baseSHA := strings.Repeat("a", 40)
	c1 := strings.Repeat("b", 40)
	c2 := strings.Repeat("c", 40)

	makeOKRun := func(id, role, prev, commit string, findings []board.ReviewFinding, records []board.ReviewDisposition) board.ReviewRunView {
		f := &board.ReviewFindings{Findings: findings, NonBlocking: []board.ReviewFinding{}}
		items := map[string][]string{}
		for _, item := range findings {
			items[item.ID] = []string{"20261218-demo-task"}
		}
		return board.ReviewRunView{
			Run: board.ReviewRun{
				Schema: 1,
				ReviewInput: board.ReviewInput{
					RunID:         id,
					BatchID:       "b1",
					PreviousRunID: prev,
					TaskIDs:       []string{"20261218-demo-task"},
					Role:          role,
					Commit:        commit,
					Base:          baseSHA,
				},
				ExecutionStatus: "ok",
			},
			Findings:   f,
			Assignment: &board.ReviewAssignment{RunID: id, BatchID: "b1", Author: "codex", Basis: "assign", Items: items},
			Records:    records,
		}
	}

	baseView := func(reqs map[string]string, runs ...board.ReviewRunView) board.ReviewBatchView {
		return board.ReviewBatchView{
			Schema: 1,
			Batch: board.ReviewBatch{
				Schema:       1,
				BatchID:      "b1",
				TaskIDs:      []string{"20261218-demo-task"},
				Base:         baseSHA,
				TargetCommit: c2,
				Requirements: reqs,
				Revision:     3,
			},
			Runs: runs,
		}
	}

	req, err := buildFinishCloseRequest(
		baseView(
			map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
			makeOKRun("r1", "PMQA", "", c1, nil, nil),
			makeOKRun("r2", "PMQA", "r1", c2, nil, nil),
		),
		"codex",
		map[string]string{"PMQA": "incremental re-review passed"},
	)
	testassert.NoErr(t, err)
	testassert.Eq(t, req.BatchID, "b1")
	testassert.Eq(t, req.ExpectedRevision, uint64(3))
	testassert.Eq(t, req.Author, "codex")
	testassert.Eq(t, req.Roles["PMQA"].RunID, "r2")
	testassert.Eq(t, req.Roles["PMQA"].PassedAt, c2)
	testassert.Eq(t, req.Roles["PMQA"].Basis, "incremental re-review passed")
	testassert.True(t, req.ResolvedFailures != nil && len(req.ResolvedFailures) == 0, "resolved_failures must be empty map")
	testassert.True(t, req.Opinions != nil && len(req.Opinions) == 0, "opinions must be empty slice")

	_, err = buildFinishCloseRequest(
		baseView(map[string]string{"PMQA": "required", "Security": "N/A: repo exception"}, makeOKRun("r1", "PMQA", "", c2, nil, nil)),
		"codex",
		map[string]string{},
	)
	var usage *command.UsageError
	testassert.True(t, errors.As(err, &usage), "missing basis must be usage error: %v", err)
	testassert.Contains(t, err.Error(), "PMQA")

	_, err = buildFinishCloseRequest(
		baseView(map[string]string{"PMQA": "required", "Security": "N/A: repo exception"}, makeOKRun("r1", "PMQA", "", c2, nil, nil)),
		"codex",
		map[string]string{"PMQA": "ok", "Security": "extra"},
	)
	testassert.True(t, errors.As(err, &usage), "unexpected basis must be usage error: %v", err)
	testassert.Contains(t, err.Error(), "Security")

	offChainView := baseView(
		map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
		makeOKRun("r1", "PMQA", "", c1, nil, nil),
		makeOKRun("r2", "PMQA", "r1", c2, nil, nil),
		makeOKRun("r3", "PMQA", "r4", c1, nil, nil),
		makeOKRun("r4", "PMQA", "r3", c1, nil, nil),
	)
	_, err = buildFinishCloseRequest(offChainView, "codex", map[string]string{"PMQA": "ok"})
	testassert.Err(t, err)
	testassert.Contains(t, err.Error(), "superseded_runs")
	testassert.Contains(t, err.Error(), "kander review close")
}

func TestReviewFinishIntegrationSuccessRerunAndRace(t *testing.T) {
	env := newCompositeReviewEnv(t, "finish-success", false, false)
	task, _ := env.createWorkingCard("finish-ok", "en", "codex", true)
	batchID := "finish-ok-b1"
	plan := board.ReviewPlan{
		Schema:         1,
		Sealed:         false,
		PlanID:         "finish-ok-plan",
		Author:         "codex",
		Basis:          "test finish",
		CWD:            env.repo,
		ReportLanguage: "en",
		TaskIDs:        []string{task.TaskID},
		Batches: []board.ReviewPlanBatch{{
			BatchID:      batchID,
			TaskIDs:      []string{task.TaskID},
			Base:         env.base,
			TargetCommit: env.c1,
			Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
		}},
	}
	env.createPlan(plan)

	finding := board.ReviewFinding{ID: "PMQA-01", Tier: "medium", Text: "fix issue", Evidence: "main.go:1"}
	r1Report := structuredReport([]board.ReviewFinding{finding}, nil)
	r1 := env.publishRun(board.ReviewInput{
		FindingsSchema: 1,
		RunID:          "finish-ok-r1",
		BatchID:        batchID,
		TaskIDs:        []string{task.TaskID},
		Role:           "PMQA",
		Reviewer:       "codex",
		Model:          "gpt",
		CWD:            env.repo,
		Base:           env.base,
		Commit:         env.c1,
		ReportLanguage: "en",
	}, nil, r1Report, "ok")
	env.assignRun(r1, "codex", map[string][]string{"PMQA-01": {task.TaskID}})
	env.disposeFinding(board.ReviewDisposition{
		RecordID:     "rec-1",
		RunID:        r1.RunID,
		FindingID:    "PMQA-01",
		BatchID:      batchID,
		TaskID:       task.TaskID,
		Author:       "codex",
		ReportHash:   board.ReviewDigest(r1Report),
		Original:     finding.Text,
		Status:       "fixed",
		Basis:        "fixed in c2",
		FixCommit:    env.c2,
		Verification: "go test ./...",
	})

	adv := &board.ReviewAdvance{
		PreviousTarget: env.c1,
		Target:         env.c2,
		Reason:         "apply fix",
		Deliveries:     map[string]string{env.c2: task.TaskID},
	}
	r2Report := structuredReport(nil, []board.ReviewFinding{{ID: "PMQA-02", Tier: "low", Text: "minor note", Evidence: "main.go:2"}})
	r2 := env.publishRun(board.ReviewInput{
		FindingsSchema: 1,
		RunID:          "finish-ok-r2",
		BatchID:        batchID,
		PreviousRunID:  r1.RunID,
		TaskIDs:        []string{task.TaskID},
		Role:           "PMQA",
		Reviewer:       "codex",
		Model:          "gpt",
		CWD:            env.repo,
		Base:           env.base,
		Commit:         env.c2,
		ReviewedCommit: env.c1,
		ReportLanguage: "en",
	}, adv, r2Report, "ok")
	env.assignRun(r2, "codex", map[string][]string{"PMQA-02": {task.TaskID}})
	env.disposeFinding(board.ReviewDisposition{
		RecordID:   "rec-nb-1",
		RunID:      r2.RunID,
		FindingID:  "PMQA-02",
		BatchID:    batchID,
		TaskID:     task.TaskID,
		Author:     "codex",
		ReportHash: board.ReviewDigest(r2Report),
		Original:   "minor note",
		Status:     "deferred",
		Basis:      "deferred for follow-up",
	})

	mutated := false
	env.mu.Lock()
	env.beforeHandle = func(r *http.Request) bool {
		if !mutated && strings.HasSuffix(r.URL.Path, "/reviews/close") {
			mutated = true
			env.disposeFinding(board.ReviewDisposition{
				RecordID:         "rec-nb-2",
				PreviousRecordID: "rec-nb-1",
				RunID:            r2.RunID,
				FindingID:        "PMQA-02",
				BatchID:          batchID,
				TaskID:           task.TaskID,
				Author:           "codex",
				ReportHash:       board.ReviewDigest(r2Report),
				Original:         "minor note",
				Status:           "deferred",
				Basis:            "updated deferral note",
			})
		}
		return false
	}
	env.mu.Unlock()

	code, stdout, stderr := runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=re-review passed")
	testassert.NotEq(t, code, 0, "race must fail: stdout=%s", stdout)
	testassert.Contains(t, stderr, "rerun")
	_, docErr := env.session.Project.Document(t.Context(), task.TaskID, "reviews/batches/"+batchID+"/closed.json")
	testassert.True(t, api.IsCode(docErr, api.CodeNotFound), "race must leave no closure: %v", docErr)

	env.resetWrites()
	code, stdout, stderr = runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=re-review passed")
	testassert.Eq(t, code, 0, "rerun stderr=%s", stderr)
	var firstClosure board.ReviewClosure
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &firstClosure))

	sentReq := env.lastCloseRequest()
	testassert.Eq(t, sentReq.BatchID, batchID)
	testassert.Eq(t, sentReq.ExpectedRevision, firstClosure.View.Batch.Revision)
	testassert.Eq(t, sentReq.ViewHash, board.ReviewViewDigest(firstClosure.View))
	testassert.Eq(t, sentReq.Author, "codex")
	testassert.Eq(t, len(sentReq.Roles), 1)
	testassert.Eq(t, sentReq.Roles["PMQA"].RunID, r2.RunID)
	testassert.Eq(t, sentReq.Roles["PMQA"].PassedAt, env.c2)
	testassert.Eq(t, sentReq.Roles["PMQA"].Basis, "re-review passed")
	testassert.True(t, sentReq.ResolvedFailures != nil && len(sentReq.ResolvedFailures) == 0, "resolved_failures")
	testassert.True(t, sentReq.Opinions != nil && len(sentReq.Opinions) == 0, "opinions")

	code, stdout2, stderr2 := runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=re-review passed")
	testassert.Eq(t, code, 0, "second run stderr=%s", stderr2)
	var secondClosure board.ReviewClosure
	testassert.NoErr(t, json.Unmarshal([]byte(stdout2), &secondClosure))
	testassert.Eq(t, secondClosure.ClosedAt, firstClosure.ClosedAt)
	testassert.True(t, reflect.DeepEqual(secondClosure, firstClosure), "rerun must return existing closure")
}

func TestReviewFinishRevisionRaceAndRerun(t *testing.T) {
	env := newCompositeReviewEnv(t, "finish-rev-race", false, false)
	gitRepo(t, env.repo, "checkout", "-q", env.c1)
	task, _ := env.createWorkingCard("rev-race", "en", "codex", true)
	batchID := "rev-race-b1"
	env.createPlan(board.ReviewPlan{
		Schema:         1,
		Sealed:         true,
		PlanID:         "rev-race-plan",
		Author:         "codex",
		Basis:          "race test",
		CWD:            env.repo,
		ReportLanguage: "en",
		TaskIDs:        []string{task.TaskID},
		Batches: []board.ReviewPlanBatch{{
			BatchID:      batchID,
			TaskIDs:      []string{task.TaskID},
			Base:         env.base,
			TargetCommit: env.c1,
			Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
		}},
	})
	r1 := env.publishRun(board.ReviewInput{
		FindingsSchema: 1,
		RunID:          "rev-race-r1",
		BatchID:        batchID,
		TaskIDs:        []string{task.TaskID},
		Role:           "PMQA",
		Reviewer:       "codex",
		Model:          "gpt",
		CWD:            env.repo,
		Base:           env.base,
		Commit:         env.c1,
		ReportLanguage: "en",
	}, nil, structuredReport(nil, nil), "ok")
	env.assignRun(r1, "codex", map[string][]string{})

	advanced := false
	env.mu.Lock()
	env.beforeHandle = func(r *http.Request) bool {
		if !advanced && strings.HasSuffix(r.URL.Path, "/reviews/close") {
			advanced = true
			advReq := board.ReviewBatchAdvance{
				BatchID:          batchID,
				ExpectedRevision: 1,
				Advance: board.ReviewAdvance{
					PreviousTarget: env.c1,
					Target:         env.c2,
					Reason:         "concurrent advance",
					Deliveries:     map[string]string{env.c2: task.TaskID},
				},
			}
			proof, err := env.session.ReviewAuthority(t.Context(), "review-advance", advReq, []string{task.TaskID})
			testassert.NoErr(t, err)
			_, err = env.session.Project.ReviewAction(t.Context(), client.NewKey(), "advance", advReq, proof)
			testassert.NoErr(t, err)
		}
		return false
	}
	env.mu.Unlock()

	code, _, stderr := runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=passed")
	testassert.NotEq(t, code, 0)
	testassert.Contains(t, stderr, "rerun")
	_, docErr := env.session.Project.Document(t.Context(), task.TaskID, "reviews/batches/"+batchID+"/closed.json")
	testassert.True(t, api.IsCode(docErr, api.CodeNotFound), "revision race must leave no closure: %v", docErr)

	gitRepo(t, env.repo, "checkout", "-q", env.c2)
	code, stdout, stderr := runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=passed")
	testassert.Eq(t, code, 0, "rerun stderr=%s", stderr)
	var closure board.ReviewClosure
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &closure))
	testassert.Eq(t, closure.Request.ExpectedRevision, uint64(2))
	testassert.Eq(t, closure.TargetCommit, env.c2)
}

func TestReviewFinishRefusalsWithoutWrites(t *testing.T) {
	t.Run("retired extension rejected before publication", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "retired-extension", false, false)
		path := filepath.Join(t.TempDir(), "extend.json")
		for _, tc := range []struct{ command, input, want string }{
			{"extend-plan", `{"plan_id":"plan","expected_revision":1,"author":"owner","basis":"legacy","add_members":["20261219-other-task"]}`, "add_members"},
			{"extend-plan", `{"plan_id":"plan","expected_revision":1,"batch":{"task_ids":["a","b"]}}`, "review requires one task"},
			{"extend-plan", `{"plan_id":"plan","expected_revision":1,"release_obligation":{"task_ids":["a","b"]}}`, "review requires one task"},
			{"disposition", `{"task_id":"20261219-other-task","authorization":{"dispatch_id":"legacy","epoch":1}}`, "authorization"},
		} {
			testassert.NoErr(t, os.WriteFile(path, []byte(tc.input), 0600))
			env.resetWrites()
			args := []string{"--json", tc.command, env.repo, path}
			if tc.command == "disposition" {
				args = append(args, "1")
			}
			code, _, stderr := runReviewCmd(args...)
			testassert.Eq(t, code, 2, stderr)
			testassert.Contains(t, stderr, tc.want)
			testassert.Eq(t, len(env.nonProjectWrites()), 0)
		}

	})

	t.Run("missing and unexpected basis", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "finish-basis-err", false, false)
		task, _ := env.createWorkingCard("basis-err", "en", "codex", true)
		batchID := "basis-err-b1"
		env.createPlan(board.ReviewPlan{
			Schema: 1, Sealed: true, PlanID: "basis-err-plan", Author: "codex", Basis: "test", CWD: env.repo, ReportLanguage: "en",
			TaskIDs: []string{task.TaskID},
			Batches: []board.ReviewPlanBatch{{BatchID: batchID, TaskIDs: []string{task.TaskID}, Base: env.base, TargetCommit: env.c2, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"}}},
		})
		r1 := env.publishRun(board.ReviewInput{FindingsSchema: 1, RunID: "basis-r1", BatchID: batchID, TaskIDs: []string{task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "gpt", CWD: env.repo, Base: env.base, Commit: env.c2, ReportLanguage: "en"}, nil, structuredReport(nil, nil), "ok")
		env.assignRun(r1, "codex", map[string][]string{})

		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "finish", env.repo, batchID)
		testassert.Eq(t, code, 2)
		testassert.Contains(t, stderr, "PMQA")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)

		env.resetWrites()
		code, _, stderr = runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=ok", "--basis", "Security=extra")
		testassert.Eq(t, code, 2)
		testassert.Contains(t, stderr, "Security")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})

	t.Run("failed run", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "finish-failed-run", false, false)
		task, _ := env.createWorkingCard("failed-run", "en", "codex", true)
		batchID := "failed-run-b1"
		env.createPlan(board.ReviewPlan{
			Schema: 1, Sealed: true, PlanID: "failed-run-plan", Author: "codex", Basis: "test", CWD: env.repo, ReportLanguage: "en",
			TaskIDs: []string{task.TaskID},
			Batches: []board.ReviewPlanBatch{{BatchID: batchID, TaskIDs: []string{task.TaskID}, Base: env.base, TargetCommit: env.c2, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"}}},
		})
		env.publishRun(board.ReviewInput{FindingsSchema: 1, RunID: "run-fail", BatchID: batchID, TaskIDs: []string{task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "gpt", CWD: env.repo, Base: env.base, Commit: env.c2, ReportLanguage: "en"}, nil, nil, "failed")
		rOK := env.publishRun(board.ReviewInput{FindingsSchema: 1, RunID: "run-ok", BatchID: batchID, TaskIDs: []string{task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "gpt", CWD: env.repo, Base: env.base, Commit: env.c2, ReportLanguage: "en"}, nil, structuredReport(nil, nil), "ok")
		env.assignRun(rOK, "codex", map[string][]string{})

		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=ok")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "kander review close")
		testassert.Contains(t, stderr, "run-fail")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})

	t.Run("multiple chain heads", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "finish-multi-head", false, false)
		task, _ := env.createWorkingCard("multi-head", "en", "codex", true)
		batchID := "multi-head-b1"
		env.createPlan(board.ReviewPlan{
			Schema: 1, Sealed: true, PlanID: "multi-head-plan", Author: "codex", Basis: "test", CWD: env.repo, ReportLanguage: "en",
			TaskIDs: []string{task.TaskID},
			Batches: []board.ReviewPlanBatch{{BatchID: batchID, TaskIDs: []string{task.TaskID}, Base: env.base, TargetCommit: env.c2, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"}}},
		})
		rA := env.publishRun(board.ReviewInput{FindingsSchema: 1, RunID: "head-a", BatchID: batchID, TaskIDs: []string{task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "gpt", CWD: env.repo, Base: env.base, Commit: env.c2, ReportLanguage: "en"}, nil, structuredReport(nil, nil), "ok")
		env.assignRun(rA, "codex", map[string][]string{})
		rB := env.publishRun(board.ReviewInput{FindingsSchema: 1, RunID: "head-b", BatchID: batchID, TaskIDs: []string{task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "gpt", CWD: env.repo, Base: env.base, Commit: env.c2, ReportLanguage: "en"}, nil, structuredReport(nil, nil), "ok")
		env.assignRun(rB, "codex", map[string][]string{})

		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=ok")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "kander review close")
		testassert.Contains(t, stderr, "head-a")
		testassert.Contains(t, stderr, "head-b")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})

	t.Run("pending review interpret", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "finish-interpret", false, false)
		task, _ := env.createWorkingCard("pending-interp", "en", "codex", true)
		batchID := "pending-interp-b1"
		env.createPlan(board.ReviewPlan{
			Schema: 1, Sealed: true, PlanID: "pending-interp-plan", Author: "codex", Basis: "test", CWD: env.repo, ReportLanguage: "en",
			TaskIDs: []string{task.TaskID},
			Batches: []board.ReviewPlanBatch{{BatchID: batchID, TaskIDs: []string{task.TaskID}, Base: env.base, TargetCommit: env.c2, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"}}},
		})
		env.publishRun(board.ReviewInput{FindingsSchema: board.FindingsSchemaReceiver, RunID: "run-unstructured", BatchID: batchID, TaskIDs: []string{task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "gpt", CWD: env.repo, Base: env.base, Commit: env.c2, ReportLanguage: "en"}, nil, []byte("Plain prose report without fenced JSON.\n"), "ok")

		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=ok")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "review interpret")
		testassert.Contains(t, stderr, "kander review close")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})

	t.Run("mechanical entries required", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "finish-mechanical", false, false)
		task, _ := env.createWorkingCard("mech-req", "en", "codex", true)
		batchID := "mech-req-b1"
		env.createPlan(board.ReviewPlan{
			Schema: 1, Sealed: true, PlanID: "mech-req-plan", Author: "codex", Basis: "test", CWD: env.repo, ReportLanguage: "en",
			TaskIDs: []string{task.TaskID},
			Batches: []board.ReviewPlanBatch{{BatchID: batchID, TaskIDs: []string{task.TaskID}, Base: env.base, TargetCommit: env.c1, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"}}},
		})
		finding := board.ReviewFinding{ID: "PMQA-01", Tier: "medium", Text: "fix doc typo", Evidence: "README", Mechanical: "documentation"}
		rep := structuredReport([]board.ReviewFinding{finding}, nil)
		r1 := env.publishRun(board.ReviewInput{FindingsSchema: 1, RunID: "mech-r1", BatchID: batchID, TaskIDs: []string{task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "gpt", CWD: env.repo, Base: env.base, Commit: env.c1, ReportLanguage: "en"}, nil, rep, "ok")
		env.assignRun(r1, "codex", map[string][]string{"PMQA-01": {task.TaskID}})
		env.disposeFinding(board.ReviewDisposition{
			RecordID:     "mech-rec-1",
			RunID:        r1.RunID,
			FindingID:    "PMQA-01",
			BatchID:      batchID,
			TaskID:       task.TaskID,
			Author:       "codex",
			ReportHash:   board.ReviewDigest(rep),
			Original:     finding.Text,
			Status:       "fixed",
			Basis:        "fixed typo",
			FixCommit:    env.c2,
			Verification: "checked",
			Mechanical:   "documentation",
		})
		advReq := board.ReviewBatchAdvance{
			BatchID:          batchID,
			ExpectedRevision: 1,
			Advance:          board.ReviewAdvance{PreviousTarget: env.c1, Target: env.c2, Reason: "doc fix", Deliveries: map[string]string{env.c2: task.TaskID}},
		}
		proof, err := env.session.ReviewAuthority(t.Context(), "review-advance", advReq, []string{task.TaskID})
		testassert.NoErr(t, err)
		_, err = env.session.Project.ReviewAction(t.Context(), client.NewKey(), "advance", advReq, proof)
		testassert.NoErr(t, err)

		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=mechanical fix")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "mechanical")
		testassert.Contains(t, stderr, "kander review close")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})

	t.Run("off-chain successful run requires superseded_runs", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "finish-superseded", false, false)
		task, _ := env.createWorkingCard("superseded-run", "en", "codex", true)
		batchID := "superseded-b1"
		env.createPlan(board.ReviewPlan{
			Schema: 1, Sealed: true, PlanID: "superseded-plan", Author: "codex", Basis: "test", CWD: env.repo, ReportLanguage: "en",
			TaskIDs: []string{task.TaskID},
			Batches: []board.ReviewPlanBatch{{BatchID: batchID, TaskIDs: []string{task.TaskID}, Base: env.base, TargetCommit: env.c1, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"}}},
		})
		rA := env.publishRun(board.ReviewInput{FindingsSchema: 1, RunID: "chain-root", BatchID: batchID, TaskIDs: []string{task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "gpt", CWD: env.repo, Base: env.base, Commit: env.c1, ReportLanguage: "en"}, nil, structuredReport(nil, nil), "ok")
		env.assignRun(rA, "codex", map[string][]string{})
		rTwin := env.publishRun(board.ReviewInput{FindingsSchema: 1, RunID: "twin-offchain", BatchID: batchID, TaskIDs: []string{task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "gpt", CWD: env.repo, Base: env.base, Commit: env.c1, ReportLanguage: "en"}, nil, structuredReport(nil, nil), "ok")
		env.assignRun(rTwin, "codex", map[string][]string{})
		rNext := env.publishRun(board.ReviewInput{FindingsSchema: 1, RunID: "chain-head", BatchID: batchID, PreviousRunID: rA.RunID, TaskIDs: []string{task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "gpt", CWD: env.repo, Base: env.base, Commit: env.c2, ReviewedCommit: env.c1, ReportLanguage: "en"}, &board.ReviewAdvance{PreviousTarget: env.c1, Target: env.c2, Reason: "advance", Deliveries: map[string]string{env.c2: task.TaskID}}, structuredReport(nil, nil), "ok")
		env.assignRun(rNext, "codex", map[string][]string{})

		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=ok")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "superseded_runs")
		testassert.Contains(t, stderr, "kander review close")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})

	t.Run("missing successful run points to kander review", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "finish-no-run", false, false)
		task, _ := env.createWorkingCard("no-run", "en", "codex", true)
		batchID := "no-run-b1"
		env.createPlan(board.ReviewPlan{
			Schema: 1, Sealed: true, PlanID: "no-run-plan", Author: "codex", Basis: "test", CWD: env.repo, ReportLanguage: "en",
			TaskIDs: []string{task.TaskID},
			Batches: []board.ReviewPlanBatch{{BatchID: batchID, TaskIDs: []string{task.TaskID}, Base: env.base, TargetCommit: env.c2, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"}}},
		})

		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=ok")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "PMQA")
		testassert.Contains(t, stderr, "kander review")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})

	t.Run("multi-card plan refused before publication", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "finish-multi", false, false)
		t1, _ := env.createWorkingCard("one", "en", "codex", true)
		t2, _ := env.createWorkingCard("two", "en", "codex", false)
		ids := []string{t1.TaskID, t2.TaskID}
		p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "multi-plan", Author: "codex", Basis: "test", CWD: env.repo, ReportLanguage: "en", TaskIDs: ids, Batches: []board.ReviewPlanBatch{{BatchID: "multi-b1", TaskIDs: ids, Base: env.base, TargetCommit: env.c2, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: docs"}}}}
		for _, want := range []string{"review requires one task", "review batch must use the planned task"} {
			env.resetWrites()
			path := filepath.Join(t.TempDir(), "plan.json")
			testassert.NoErr(t, os.WriteFile(path, testkit.MarshalJSON(t, p), 0600))
			code, _, stderr := runReviewCmd("--json", "plan", env.repo, path)
			testassert.Eq(t, code, 2, stderr)
			testassert.Contains(t, stderr, want)
			testassert.Eq(t, len(env.nonProjectWrites()), 0)
			p.TaskIDs = ids[:1]
		}
	})

	t.Run("delivery batch dirty worktree and head mismatch refused before write", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "finish-git-check", false, false)
		task, _ := env.createWorkingCard("git-check", "en", "codex", true)
		batchID := "git-check-b1"
		env.createPlan(board.ReviewPlan{
			Schema: 1, Sealed: true, PlanID: "git-check-plan", Author: "codex", Basis: "test", CWD: env.repo, ReportLanguage: "en",
			TaskIDs: []string{task.TaskID},
			Batches: []board.ReviewPlanBatch{{BatchID: batchID, TaskIDs: []string{task.TaskID}, Base: env.base, TargetCommit: env.c2, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"}}},
		})
		r1 := env.publishRun(board.ReviewInput{FindingsSchema: 1, RunID: "git-r1", BatchID: batchID, TaskIDs: []string{task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "gpt", CWD: env.repo, Base: env.base, Commit: env.c2, ReportLanguage: "en"}, nil, structuredReport(nil, nil), "ok")
		env.assignRun(r1, "codex", map[string][]string{})

		writeRepoFile(t, env.repo, "dirty.txt", []byte("untracked\n"))
		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=ok")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "clean worktree")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)

		testassert.NoErr(t, os.Remove(filepath.Join(env.repo, "dirty.txt")))
		gitRepo(t, env.repo, "checkout", "-q", env.c1)
		env.resetWrites()
		code, _, stderr = runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=ok")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "clean worktree")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})
}

func TestReviewFinishNoDeliveryNonGitAndServerOnlyRejection(t *testing.T) {
	t.Run("no-delivery same-SHA batch closes on dirty worktree ahead of target", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "finish-nodelivery", false, false)
		task, _ := env.createWorkingCard("nodelivery", "en", "codex", true)
		batchID := "nodelivery-b1"
		env.createPlan(board.ReviewPlan{
			Schema: 1, Sealed: true, PlanID: "nodelivery-plan", Author: "codex", Basis: "no delivery", CWD: env.repo, ReportLanguage: "en",
			TaskIDs: []string{task.TaskID},
			Batches: []board.ReviewPlanBatch{{BatchID: batchID, TaskIDs: []string{task.TaskID}, Base: env.c1, TargetCommit: env.c1, Requirements: map[string]string{"PMQA": "N/A: research", "Security": "N/A: research"}}},
		})
		writeRepoFile(t, env.repo, "scratch.txt", []byte("dirty\n"))

		code, stdout, stderr := runReviewCmd("--json", "finish", env.repo, batchID)
		testassert.Eq(t, code, 0, "stderr=%s", stderr)
		var closure board.ReviewClosure
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &closure))
		testassert.True(t, closure.Git.NoDelivery, "expected no_delivery git evidence")
		testassert.Eq(t, closure.Git.ObservedHead, env.c2)
	})

	t.Run("non-Git N/A batch closes without Git", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "finish-nongit", false, false)
		nonGitDir := t.TempDir()
		t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(nonGitDir))
		task, _ := env.createWorkingCard("nongit", "en", "codex", true)
		batchID := "nongit-b1"
		env.createPlan(board.ReviewPlan{
			Schema: 1, Sealed: true, PlanID: "nongit-plan", Author: "codex", Basis: "non-git", CWD: nonGitDir, ReportLanguage: "en",
			TaskIDs: []string{task.TaskID},
			Batches: []board.ReviewPlanBatch{{BatchID: batchID, TaskIDs: []string{task.TaskID}, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: non-git", "Security": "N/A: non-git"}}},
		})

		code, stdout, stderr := runReviewCmd("--json", "finish", nonGitDir, batchID)
		testassert.Eq(t, code, 0, "stderr=%s", stderr)
		var closure board.ReviewClosure
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &closure))
		testassert.NotEq(t, closure.Git.NotApplicable, "")
		testassert.Eq(t, closure.Git.Head, "N/A")
	})

	t.Run("server-only closure rejection reported with server reason", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "finish-srv-reject", false, false)
		task, _ := env.createWorkingCard("srv-reject", "en", "codex", true)
		env.createPlan(board.ReviewPlan{
			Schema: 1, Sealed: true, PlanID: "srv-reject-plan", Author: "codex", Basis: "two batches", CWD: env.repo, ReportLanguage: "en",
			TaskIDs: []string{task.TaskID},
			Batches: []board.ReviewPlanBatch{
				{BatchID: "srv-b1", TaskIDs: []string{task.TaskID}, Base: env.base, TargetCommit: env.c1, Requirements: map[string]string{"PMQA": "N/A: docs", "Security": "N/A: docs"}},
				{BatchID: "srv-b2", PreviousBatchID: "srv-b1", TaskIDs: []string{task.TaskID}, Base: env.c1, TargetCommit: env.c2, Requirements: map[string]string{"PMQA": "N/A: docs", "Security": "N/A: docs"}},
			},
		})

		code, _, stderr := runReviewCmd("--json", "finish", env.repo, "srv-b2")
		testassert.NotEq(t, code, 0)
		var errObj struct {
			Error command.Notice `json:"error"`
		}
		testassert.NoErr(t, json.Unmarshal([]byte(stderr), &errObj))
		testassert.Contains(t, strings.ToLower(errObj.Error.Message), "server rejected")
		testassert.Contains(t, errObj.Error.Message, "previous closed batch required: srv-b1")
	})
}
