//go:build unix

package review

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

func TestPrepareAfterUpgradeKeepsOriginalVersionAndWriter(t *testing.T) {
	h, holder, task, _ := remoteReviewHarness(t, nil)
	ids := []string{task.TaskID}
	store, err := newRemoteReviewStore(holder)
	testassert.NoErr(t, err)
	unlock, err := store.Lock("upgrade-run")
	testassert.NoErr(t, err)
	defer unlock()
	input := board.ReviewInput{RunID: "upgrade-run", BatchID: "upgrade-batch", TaskIDs: ids, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", Base: h.base, Commit: h.head, ReportLanguage: "en"}
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}
	originals := map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")}
	writer := store.writers[input.RunID]
	testassert.NotEq(t, writer, "")
	for i, version := range []string{"v-a", "v-b", "v-c"} {
		run, fresh, err := store.Prepare(input, requirements, nil, originals, version)
		testassert.NoErr(t, err)
		testassert.Eq(t, fresh, i == 0)
		testassert.Eq(t, run.KanderVersion, "v-a")
		testassert.Eq(t, store.writers[input.RunID], writer)
		testassert.Eq(t, run.TaskIDs[0], task.TaskID)
	}
	requests, err := holder.Project.Requests(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, len(requests), 0)
}

func TestRemoteReviewRetriesAfterClientUpgrade(t *testing.T) {
	t.Setenv(remote.EnvExecutionID, "")
	useServer(t)
	h := newCodexHarness(t)
	t.Chdir(h.repo)
	t.Setenv(board.EnvBoardDir, filepath.Join(h.root, "forbidden-board"))
	t.Setenv(remote.EnvClientHome, filepath.Join(h.root, "client"))
	srv, err := server.Open(server.Options{DataDir: filepath.Join(h.root, "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	defer srv.Close()
	handler := srv.Handler()
	var failPublish atomic.Bool
	var mu sync.Mutex
	var prepares [][]byte
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/prepare") {
			body, err := io.ReadAll(r.Body)
			testassert.CheckNoErr(t, err)
			r.Body = io.NopCloser(bytes.NewReader(body))
			mu.Lock()
			prepares = append(prepares, body)
			mu.Unlock()
		}
		if failPublish.Load() && strings.HasSuffix(r.URL.Path, "/publish") {
			w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":"not_ready","message":"injected publication outage"}`))
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer httpServer.Close()
	var cfg map[string]any
	configPath := os.Getenv(config.EnvConfig)
	testassert.NoErr(t, json.Unmarshal([]byte(readFile(t, configPath)), &cfg))
	cfg["server"] = map[string]string{"url": httpServer.URL}
	cfg["project"] = map[string]string{"name": "review-upgrade"}
	data := testkit.MarshalJSON(t, cfg)
	testassert.NoErr(t, os.WriteFile(configPath, data, 0600))
	effective, err := config.Load(false)
	testassert.NoErr(t, err)

	session, err := remote.Open(t.Context(), effective, h.root)
	testassert.NoErr(t, err)
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "upgrade-review", Title: "Review across an upgrade", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	testassert.NoErr(t, testassert.ErrOf(session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)))
	testassert.NoErr(t, testassert.ErrOf(session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
	grant, err := session.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: session.Client.ClientID(), ExecutionID: "review-execution", Owner: "codex"})
	testassert.NoErr(t, err)
	credential := remote.Credential{ServerURL: session.ServerURL, ClientID: session.Client.ClientID(), ProjectID: session.Info.ID, TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token, RenewedAt: grant.Claim.RenewedAt, TTL: grant.TTL, RenewInterval: grant.RenewInterval}
	testassert.NoErr(t, session.SaveCredential(credential))
	requirements := filepath.Join(h.root, "requirements.json")
	testassert.NoErr(t, os.WriteFile(requirements, []byte(`{"PMQA":"required","Security":"N/A: project"}`), 0600))
	report := "Upgrade report\n" + emptyStructuredReview
	t.Setenv("FAKE_CODEX_REPORT", report)
	args := []string{"codex", "--task", task.TaskID, "--run-id", "upgrade-run", "--batch-id", "upgrade-batch", "--requirements-file", requirements, h.repo, h.base, h.head, "PMQA", "Frozen upgrade task"}

	t.Cleanup(func(old string) func() { return func() { version.Version = old } }(version.Version))
	version.Version = "v-a"
	failPublish.Store(true)
	code, out, stderr := captureRun(t, args)
	testassert.NotEq(t, code, 0, "an interrupted publication succeeded: %q %s", out, stderr)
	run := serviceRun(t, session, "upgrade-run")
	testassert.False(t, run.Phase != "finalized" || run.ExecutionStatus != "ok" || run.Published[task.TaskID], "the interruption must leave a finished, unpublished run: %+v", run)
	store, err := newRemoteReviewStore(session)
	testassert.NoErr(t, err)
	pending := store.pendingPath(run.RunID)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(pending)), "pending evidence removed before publication")
	launched := readFile(t, h.argvLog)

	version.Version = "v-b"
	failPublish.Store(false)
	testassert.NoErr(t, os.Remove(h.fake))
	code, out, stderr = captureRun(t, args)
	testassert.False(t, code != 0 || out != report+"\n", "retry after the upgrade: %d %q %s", code, out, stderr)
	testassert.Eq(t, readFile(t, h.argvLog), launched, "the retry launched the reviewer again")
	run = serviceRun(t, session, "upgrade-run")
	testassert.False(t, !run.Published[task.TaskID] || run.KanderVersion != "v-a", "retry did not publish the run it found: %+v", run)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(pending))), "pending evidence remained after publication")
	published, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	indexes, err := board.ParseReviewIndexes(published.Text)
	testassert.False(t, err != nil || len(indexes) != 1 || indexes[0].RunID != "upgrade-run", "card index: %+v %v", indexes, err)

	mu.Lock()
	defer mu.Unlock()
	var first api.ReviewPrepare
	testassert.False(t, len(prepares) == 0 || json.Unmarshal(prepares[0], &first) != nil || first.Version != "v-a", "the first prepare did not carry the client version: %s", prepares)
}

func serviceRun(t *testing.T, session *remote.Session, id string) board.ReviewRun {
	t.Helper()
	raw, err := session.Project.ReviewResource(t.Context(), "runs", id)
	testassert.NoErr(t, err)
	run := testkit.UnmarshalJSON[board.ReviewRun](t, raw)
	return run
}

func TestReviewLaunchesShellReviewers(t *testing.T) {
	h, _, task, requirements := remoteReviewHarness(t, nil)

	homeEnv := map[string]string{"grok": "GROK_HOME", "kimi": "KIMI_CODE_HOME"}
	for _, agent := range []string{"agy", "grok", "kimi", "opencode"} {
		t.Run(agent, func(t *testing.T) {
			t.Setenv(strings.ToUpper(agent)+"_REVIEW_BIN", h.fake)
			if name, ok := homeEnv[agent]; ok {
				t.Setenv(name, t.TempDir())
			}
			positional := []string{h.repo, h.base, h.head, "PMQA", "Inspect only the review range"}
			for _, bound := range []bool{false, true} {
				err := os.Remove(h.argvLog)
				testassert.False(t, err != nil && !os.IsNotExist(err), err)
				args := []string{agent}
				if bound {
					args = append(args, "--task", task.TaskID, "--run-id", "shell-"+agent,
						"--batch-id", "shell", "--requirements-file", requirements)
				}
				_, _, stderr := captureRun(t, append(args, positional...))
				testassert.NotContains(t, stderr, "cannot run read-only Git", "bound=%t: reviewer refused: %s", bound, stderr)
				if _, err := os.Stat(h.argvLog); err != nil {
					t.Fatalf("bound=%t: reviewer not launched: %v; stderr=%s", bound, err, stderr)
				}
			}
		})
	}
}

func reviewArgvFor(t *testing.T, h *reviewHarness) []string {
	t.Helper()
	t.Setenv("FAKE_CUSTOM_MODE", "file")
	writeCustomReviewerConfig(t, h, map[string]any{
		"path": h.fake,
		"args": map[string]any{
			"start": []string{}, "resume": []string{},
			"review": []string{"--out", "{output}", "--add-dir", "{rules_dir}", "{instruction}"},
		},
		"session": map[string]any{"mode": "none"},
		"review": map[string]any{
			"cwd": "runtime", "output_name": "result.txt", "home_policy": "optional", "stdin": "none",
			"output": map[string]any{"source": "file", "parse": "raw"},
		},
	})
	code, out, errText := h.review("helper", "PMQA", "确认改动正确")
	testassert.Eq(t, code, 0, "code=%d err=%s out=%s", code, errText, out)
	return strings.Split(strings.TrimRight(readFile(t, h.argvLog), "\n"), "\n")
}

func TestRulesDirReachesTheReviewerArgv(t *testing.T) {
	h := newCustomHarness(t)
	rulesDir := filepath.Join(h.home, ".agents", "kander")
	testassert.NoErr(t, os.MkdirAll(rulesDir, 0o755))
	argv := reviewArgvFor(t, h)
	i := slices.Index(argv, "--add-dir")
	testassert.False(t, i < 0 || i+1 >= len(argv) || argv[i+1] != rulesDir, "argv=%v, want --add-dir %s", argv, rulesDir)
}

func TestMissingRulesDirDropsTheElementAndItsFlag(t *testing.T) {
	h := newCustomHarness(t)
	argv := reviewArgvFor(t, h)
	testassert.False(t, slices.Contains(argv, "--add-dir"), "argv=%v keeps the flag before the missing rules directory", argv)
	for _, arg := range argv {
		testassert.NotContains(t, arg, ".agents", "argv=%v names the missing rules directory", argv)
	}
	testassert.True(t, slices.Contains(argv, "--out"), "argv=%v lost the unrelated arguments", argv)
}

func staleCycleRun(t *testing.T, h *reviewHarness, root string, args []string) string {
	t.Helper()
	id := "20260907-stale-cycle-task"
	text := "# Stale cycle\n\n- TYPE: Chore\n- SIZE: small\n- LANGUAGE: zh-CN\n- TASK_BRANCH: task\n- OWNER: codex\n- STARTED_AT: 2026-01-01 00:00\n\n## LIFECYCLE_DECISION\n\n{\"kind\":\"claim\",\"claim_id\":\"00000000000000000000000000000001\"}\n\n## GOAL\n\nReview recovery\n\n## SUMMARY\n\nFixture delivery verified.\n"
	testassert.NoErr(t, boardtest.PutTaskRaw(root, id, "working", text))
	commandOK(t, staleCycleArgs(args, id, "old-run")...)
	beforeTamper, err := boardtest.ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	updatedSpec := strings.Replace(beforeTamper.Text, "00000000000000000000000000000001", "00000000000000000000000000000002", 1)
	testassert.NoErr(t, boardtest.Write(root, func(tx *board.Tx) error {
		return tx.PutTaskRaw(id, beforeTamper.Entry.State, beforeTamper.Revision+1, "test-tamper", true, updatedSpec, "null")
	}))
	return id
}

func staleCycleArgs(args []string, id, run string) []string {
	out := append([]string(nil), args...)
	out[2], out[4] = id, run
	return out
}

func TestOldRunCannotReachDoneThroughTheReviewCommand(t *testing.T) {
	h, root, args := archiveHarness(t)
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
	id := staleCycleRun(t, h, root, args)
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: project"}
	p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "stale-plan", Author: "owner", Basis: "fixture", CWD: h.repo, ReportLanguage: "zh-CN", TaskIDs: []string{id}, Batches: []board.ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: h.base, TargetCommit: h.head, Requirements: requirements}}}
	commandOK(t, "plan", h.repo, dispositionJSON(t, h, "plan", p))
	commandOK(t, "assign", h.repo, dispositionJSON(t, h, "assign", board.ReviewAssignment{RunID: "old-run", BatchID: "batch", Author: "owner", Basis: "no findings", Items: map[string][]string{}}))
	v, err := boardtest.ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	r := board.ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "owner", Roles: map[string]board.ReviewRoleConclusion{"PMQA": {RunID: "old-run", PassedAt: h.head, Basis: "old evidence"}}}
	code, _, stderr := captureRun(t, []string{"close", h.repo, dispositionJSON(t, h, "close", r)})
	testassert.False(t, code == 0 || !strings.Contains(stderr, id) || !strings.Contains(stderr, "PMQA"), "the run of the old cycle closed the batch: %d %s", code, stderr)
	testassert.NotEq(t, moveCard(id, "done", board.MoveOptions{Result: "completed"}), 0, "the run of the old cycle reached done")
	progress := testkit.UnmarshalJSON[board.ReviewProgress](t, []byte(commandOK(t, "progress", h.repo, id)))
	want := "stale-run:batch/PMQA/" + id
	testassert.Contains(t, strings.Join(progress.Pending, " "), want)

	commandOK(t, staleCycleArgs(args, id, "new-run")...)
	commandOK(t, "assign", h.repo, dispositionJSON(t, h, "assign-new", board.ReviewAssignment{RunID: "new-run", BatchID: "batch", Author: "owner", Basis: "no findings", Items: map[string][]string{}}))
	v, err = boardtest.ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	r.ExpectedRevision, r.ViewHash = v.Batch.Revision, board.ReviewViewDigest(v)
	r.Roles["PMQA"] = board.ReviewRoleConclusion{RunID: "new-run", PassedAt: h.head, Basis: "the new cycle reviewed the delivery"}
	r.SupersededRuns = map[string]board.ReviewSupersededRun{"old-run": {Replacement: "new-run", Basis: "parallel run of the old cycle"}}
	commandOK(t, "close", h.repo, dispositionJSON(t, h, "close", r))
	testassert.Eq(t, moveCard(id, "done", board.MoveOptions{Result: "completed"}), 0, "the real way out failed")
}
