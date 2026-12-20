//go:build unix

package review

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestRemoteHistoricalResolutionVerifiesGitAndBindsOriginals(t *testing.T) {
	w := newResolveWorld(t, stayOnHead, onStrayTarget)
	requestPath := w.request(t, w.fixed(w.cover))
	var extension board.ReviewPlanExtension
	testassert.NoErr(t, readArchiveJSON(requestPath, &extension))
	snapshot, err := boardtest.ReadSnapshot(w.root, w.id)
	testassert.NoErr(t, err)
	text := strings.Replace(snapshot.Text, "- TASK_BRANCH: task\n", "- TASK_BRANCH: task\n- OWNER: codex\n- SESSION: codex legacy\n- WINDOW: foreground\n- STARTED_AT:\n", 1)
	text += "\n## EXPECTED_OUTCOME\n\nResolve historical review evidence.\n\n## ACCEPTANCE_CRITERIA\n\n- [ ] Historical originals remain intact.\n\n## OUT_OF_SCOPE\n\nNo unrelated changes.\n"
	originalReportStr, err := boardtest.ReadDocument(w.root, w.id, "reviews/"+resolveRun+"/report.md")
	testassert.NoErr(t, err)
	originalReport := []byte(originalReportStr)
	testassert.NoErr(t, boardtest.PutDocumentRaw(w.root, w.id, "spec.md", []byte(text)))
	v1Dir := filepath.Join(t.TempDir(), "v1")
	testassert.NoErr(t, boardtest.ExportV1Dir(t.Context(), w.root, v1Dir))
	originalPath := filepath.Join(v1Dir, snapshot.Entry.Path, "reviews", resolveRun, "report.md")
	dataDir := filepath.Join(t.TempDir(), "server")
	options := server.Options{DataDir: dataDir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	srv, err := server.Open(options)
	testassert.NoErr(t, err)
	imported, err := srv.Import("historical-review", "", v1Dir)
	testassert.NoErr(t, err)
	info := imported.Project
	testassert.NoErr(t, srv.Close())
	srv, err = server.Open(options)
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	connection, _ := client.New(httpServer.URL, "fixture-host")
	project := connection.Project(info.ID)
	copied, err := project.Document(t.Context(), w.id, "reviews/"+resolveRun+"/report.md")
	testassert.False(t, err != nil || copied.Text != string(originalReport), "migration changed original report: %v", err)
	sourceReport, err := os.ReadFile(originalPath)
	testassert.False(t, err != nil || string(sourceReport) != string(originalReport), "migration changed local backup: %v", err)
	grant, err := project.Takeover(t.Context(), "historical-takeover", w.id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "fixture-host", ExecutionID: "historical-executor", Owner: "codex", Decision: "explicit recovery of historical storage"})
	testassert.NoErr(t, err)
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(project.Execution(t.Context(), "confirm", w.id, api.ExecutionUpdate{Action: api.ExecutionConfirm}, proof)))
	home := filepath.Join(t.TempDir(), "client")
	t.Setenv(remote.EnvClientHome, home)
	identity, err := remote.ClientID(home)
	testassert.NoErr(t, err)
	testassert.NoErr(

		t, os.WriteFile(filepath.Join(home, "client-id"), []byte("fixture-host"), 0o600))
	_ = identity
	session := &remote.Session{Client: connection, Project: project, Info: info, ServerURL: httpServer.URL, Home: home}
	testassert.NoErr(t, session.SaveCredential(remote.Credential{ServerURL: session.ServerURL, ClientID: "fixture-host", ProjectID: info.ID, TaskID: w.id, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}))
	testassert.NoErr(

		t, testassert.ErrOf(config.Update(func(cfg *config.Config) error {
			cfg.Server.URL, cfg.Project.Name = httpServer.URL, info.Name
			return nil
		})))
	forbidden := filepath.Join(t.TempDir(), "forbidden-board")
	useServer(t)
	t.Setenv(board.EnvBoardDir, forbidden)
	t.Chdir(w.h.repo)
	raw, err := project.ReviewAction(t.Context(), "resolution-facts", "resolution-facts", extension, nil)
	testassert.NoErr(t, err)
	facts := testkit.UnmarshalJSON[board.ReviewResolutionFacts](t, raw)
	tampered := api.ReviewResolution{Extension: extension, Facts: facts, Git: board.ReviewResolutionGit{CWD: facts.CWD, Edges: facts.Edges}}
	tampered.Facts.BatchRevision++
	if _, err := project.ReviewAction(t.Context(), "tampered-facts", "resolve-batch", tampered, &proof); !api.IsCode(err, api.CodeEvidenceIncomplete) {
		t.Fatalf("changed originals were accepted: %v", err)
	}
	commandOK(t, "extend-plan", w.h.repo, requestPath)
	raw, err = project.ReviewResource(t.Context(), "plans", extension.PlanID)
	testassert.NoErr(t, err)
	plan := testkit.UnmarshalJSON[board.ReviewPlan](t, raw)
	testassert.False(t, len(plan.ResolvedBatches) != 1 || plan.ResolvedBatches[0].Git.CWD != w.h.repoReal || plan.ResolvedBatches[0].Runs[0].RunID != resolveRun, "resolution lost history: %+v", plan)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(forbidden))), "resolution used a local board")
}

func TestRemoteArchiveCLIUsesServiceWithoutLocalBoard(t *testing.T) {
	t.Run("normal", func(t *testing.T) { remoteArchiveCLI(t, false) })
	t.Run("pending upload after outage", func(t *testing.T) { remoteArchiveCLI(t, true) })
}
func remoteArchiveCLI(t *testing.T, interrupted bool) {
	var failFinalize atomic.Bool
	failFinalize.Store(interrupted)
	h, session, task, requirements := remoteReviewHarness(t, func(w http.ResponseWriter, r *http.Request) bool {
		if failFinalize.Load() && strings.HasSuffix(r.URL.Path, "/finalize") {
			w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":"not_ready","message":"injected upload outage"}`))
			return true
		}
		return false
	})
	report := "Remote report\n" + emptyStructuredReview
	t.Setenv("FAKE_CODEX_REPORT", report)
	args := []string{"codex", "--task", task.TaskID, "--run-id", "remote-run", "--batch-id", "remote-batch", "--requirements-file", requirements, h.repo, h.base, h.head, "PMQA", "Frozen remote task"}
	code, out, stderr := captureRun(t, args)
	if interrupted {
		testassert.False(t, code != 2 || out != report+"\n", "outage did not preserve the completed output: %d %q %s", code, out, stderr)
		testassert.NoErr(t, os.Remove(h.fake))
		failFinalize.Store(false)
		var recovered string
		code, recovered, stderr = captureRun(t, args)
		testassert.Eq(t, recovered, out, "recovery changed saved output")
	}
	testassert.False(t, code != 0 || out != report+"\n", "remote execution: %d %q %s", code, out, stderr)
	raw, err := session.Project.ReviewResource(t.Context(), "runs", "remote-run")
	testassert.NoErr(t, err)
	run := testkit.UnmarshalJSON[board.ReviewRun](t, raw)
	testassert.False(t, run.Phase != "finalized" || run.ExecutionStatus != "ok" || !run.Published[task.TaskID] || run.CWD != "project:"+session.Info.ID, "invalid service evidence: %+v", run)
	original, err := session.Project.ReviewEvidence(t.Context(), run.RunID, "original", "report.md")
	testassert.NoErr(t, err)
	var reportBytes []byte
	if err := json.Unmarshal(original, &reportBytes); err != nil || string(reportBytes) != out {
		t.Fatalf("original: %q %v", reportBytes, err)
	}
	published, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	if err := os.Remove(h.fake); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}

	code, replayed, stderr := captureRun(t, args)
	testassert.False(t, code != 0 || replayed != out, "remote replay: %d %q %s", code, replayed, stderr)
	after, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || after.Revision != published.Revision, "retry republished the card")
	for _, path := range []string{os.Getenv(board.EnvBoardDir), filepath.Join(h.repo, "kanban")} {
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(path))), "created a local board: %s", path)
	}
}

func remoteReviewHarness(t *testing.T, intercept func(http.ResponseWriter, *http.Request) bool, local ...bool) (*reviewHarness, *remote.Session, api.Task, string) {
	t.Helper()
	h := newCodexHarness(t)
	t.Chdir(h.repo)
	useServer(t)
	t.Setenv(board.EnvBoardDir, filepath.Join(h.root, "forbidden-board"))
	t.Setenv(remote.EnvClientHome, filepath.Join(h.root, "client"))
	srv, err := server.Open(server.Options{DataDir: filepath.Join(h.root, "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })
	handler := srv.Handler()
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if intercept == nil || !intercept(w, r) {
			handler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(httpServer.Close)
	var cfg map[string]any
	configPath := os.Getenv(config.EnvConfig)
	testassert.NoErr(t, json.Unmarshal([]byte(readFile(t, configPath)), &cfg))
	cfg["server"] = map[string]string{"url": httpServer.URL}
	cfg["project"] = map[string]string{"name": "review-demo"}
	data := testkit.MarshalJSON(t, cfg)
	testassert.NoErr(t, os.WriteFile(configPath, data, 0600))
	effective, err := config.Load(false)
	testassert.NoErr(t, err)

	registrationDir := h.root
	if len(local) > 0 && local[0] {
		registrationDir = h.repo
	}
	session, err := remote.Open(t.Context(), effective, registrationDir)
	testassert.NoErr(t, err)
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "remote-review", Title: "Remote review", Language: "en"})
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
	return h, session, task, requirements
}
