package next_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/next"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/review"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/testtemp"
)

func TestMain(m *testing.M) {
	if runtime.GOOS == "windows" && len(os.Args) >= 3 && os.Args[1] == "review" && os.Args[2] == "job-bootstrap" {
		os.Exit(commandtest.Run(review.NewCommand(), os.Args[2:]...))
	}
	os.Exit(testtemp.Run(m))
}

func e2eGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "git %v: %s", args, out)
	return strings.TrimSpace(string(out))
}

func buildFakeCodex(t *testing.T) string {
	t.Helper()
	srcDir := t.TempDir()
	binDir := t.TempDir()
	src := `package main

import (
	"os"
)

func main() {
	out := ""
	for i := 1; i < len(os.Args)-1; i++ {
		if os.Args[i] == "--output-last-message" {
			out = os.Args[i+1]
		}
	}
	if out != "" {
		_ = os.WriteFile(out, []byte(os.Getenv("FAKE_REVIEW_OUTPUT")), 0o600)
	}
}
`
	mainPath := filepath.Join(srcDir, "main.go")
	testassert.NoErr(t, os.WriteFile(mainPath, []byte(src), 0o600))
	exeName := "codex"
	if runtime.GOOS == "windows" {
		exeName = "codex.exe"
	}
	binPath := filepath.Join(binDir, exeName)
	cmd := exec.Command("go", "build", "-o", binPath, mainPath)
	out, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "go build fake codex: %s", out)
	return binDir
}

func pinTestLanguage(t *testing.T, lang string) {
	t.Helper()
	prevBound := config.BoundConfigLanguage()
	t.Cleanup(func() {
		if prevBound == "" {
			config.BindConfigLanguage(nil)
			return
		}
		config.BindConfigLanguage(&config.Config{Language: prevBound})
	})
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.BindConfigLanguage(nil)
	config.ApplyLanguageArgument([]string{"--lang", lang})
}

func TestIncrementalRereviewCommandPassesRealReviewAdvanceValidation(t *testing.T) {
	pinTestLanguage(t, "en")
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")
	isolatedTmp := t.TempDir()
	t.Setenv("TMPDIR", isolatedTmp)
	t.Setenv("TMP", isolatedTmp)
	t.Setenv("TEMP", isolatedTmp)
	binDir := buildFakeCodex(t)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	codexHome := filepath.Join(t.TempDir(), "codex-home")
	testassert.NoErr(t, os.MkdirAll(codexHome, 0o700))
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client-home"))

	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)

	repo := testkit.InitGitRepo(t)
	testkit.WriteFile(t, filepath.Join(repo, "app.txt"), "v1\n")
	e2eGit(t, repo, "add", "app.txt")
	e2eGit(t, repo, "commit", "-m", "Initial commit")
	baseSHA := e2eGit(t, repo, "rev-parse", "HEAD")

	e2eGit(t, repo, "checkout", "-b", "task-branch")
	testkit.WriteFile(t, filepath.Join(repo, "app.txt"), "v2\n")
	e2eGit(t, repo, "add", "app.txt")
	e2eGit(t, repo, "commit", "-m", "Implement feature")
	commitC := e2eGit(t, repo, "rev-parse", "HEAD")

	cfg := config.DefaultConfig()
	cfg.Server.URL = httpSrv.URL
	cfg.Project.Name = "next-pmqa4-e2e"
	cfg.Git.BranchMode = "main-only"
	cfg.Reviewers = map[string]map[string]string{
		"large": {"PMQA": "codex", "Security": "codex"},
		"small": {"PMQA": "codex", "Security": "codex"},
	}
	_, err = config.Save(cfg)
	testassert.NoErr(t, err)

	session, err := remote.OpenWith(t.Context(), cfg, repo, remote.OpenOptions{SkipWorkerStart: true})
	testassert.NoErr(t, err)
	proj := session.Project

	created, err := proj.NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "pmqa4-advance", Title: "Advance check", Language: "en",
		Difficulty: "standard", Risk: "low", Scale: "S",
	})
	testassert.NoErr(t, err)
	fullText := strings.ReplaceAll(created.Text, board.Placeholder, "filled")
	fullText = strings.Replace(fullText, "## DISCUSSION\n", "## DISCUSSION\n\n- SELF_REVIEW: PASS\n", 1)
	updated, err := proj.PutDocument(t.Context(), client.NewKey(), created.TaskID, api.Document{
		Path: "spec.md", Text: fullText, ExpectedRevision: created.Revision,
	}, nil)
	testassert.NoErr(t, err)
	picked, err := proj.Move(t.Context(), client.NewKey(), updated.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	grant, err := proj.Claim(t.Context(), client.NewKey(), picked.TaskID, api.ClaimRequest{
		ClientID: session.Client.ClientID(), ExecutionID: "x-pmqa4-1", Owner: "codex", BranchMode: "main-only",
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, session.SaveCredential(remote.Credential{
		ServerURL:   session.ServerURL,
		ClientID:    session.Client.ClientID(),
		ProjectID:   session.Info.ID,
		TaskID:      grant.Task.TaskID,
		ExecutionID: grant.Claim.ExecutionID,
		Generation:  grant.Claim.Generation,
		Token:       grant.Token,
		Worktree:    repo,
		BaseCommit:  baseSHA,
	}))

	tmpFiles := filepath.Join(t.TempDir(), "tmp with spaces")
	testassert.NoErr(t, os.MkdirAll(tmpFiles, 0o700))
	planPath := filepath.Join(tmpFiles, "plan.json")
	reqPath := filepath.Join(tmpFiles, "req.json")
	reqs := map[string]string{"PMQA": "required", "Security": "N/A: repo exception"}
	reqBytes, err := json.Marshal(reqs)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(reqPath, reqBytes, 0o600))
	planObj := map[string]any{
		"schema":          1,
		"sealed":          false,
		"plan_id":         "plan-pmqa4",
		"author":          "codex",
		"basis":           "test plan",
		"cwd":             repo,
		"report_language": "en",
		"task_ids":        []string{grant.Task.TaskID},
		"batches": []map[string]any{{
			"batch_id":      "batch-pmqa4",
			"task_ids":      []string{grant.Task.TaskID},
			"base":          baseSHA,
			"target_commit": commitC,
			"requirements":  reqs,
		}},
	}
	planBytes, err := json.Marshal(planObj)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(planPath, planBytes, 0o600))

	t.Chdir(repo)
	code, _, stderr := commandtest.Capture(func() int {
		return commandtest.Run(review.NewCommand(), "plan", repo, planPath)
	})
	testassert.Eq(t, code, 0, "review plan failed: %s", stderr)

	findingText := "Concrete defect needing fix"
	round1Report := "Round 1 report\n\n```kander-findings\n" +
		`{"FINDINGS":[{"id":"PMQA-01","tier":"high","text":"` + findingText + `","evidence":"app.txt:1"}],"NON_BLOCKING":[]}` +
		"\n```\n"
	t.Setenv("FAKE_REVIEW_OUTPUT", round1Report)
	code, _, stderr = commandtest.Capture(func() int {
		return commandtest.Run(review.NewCommand(),
			"--task", grant.Task.TaskID,
			"--batch-id", "batch-pmqa4",
			"--run-id", "run-pmqa4-1",
			"--requirements-file", reqPath,
			repo, baseSHA, commitC, "PMQA", "Review app feature",
		)
	})
	testassert.Eq(t, code, 0, "round 1 review failed: %s", stderr)

	assignPath := filepath.Join(tmpFiles, "assign.json")
	assignBytes, err := json.Marshal(map[string]any{
		"run_id":   "run-pmqa4-1",
		"batch_id": "batch-pmqa4",
		"author":   "codex",
		"basis":    "single card owner",
		"items":    map[string][]string{"PMQA-01": {grant.Task.TaskID}},
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(assignPath, assignBytes, 0o600))
	code, _, stderr = commandtest.Capture(func() int {
		return commandtest.Run(review.NewCommand(), "assign", repo, assignPath)
	})
	testassert.Eq(t, code, 0, "review assign failed: %s", stderr)

	testkit.WriteFile(t, filepath.Join(repo, "app.txt"), "v2-fixed\n")
	e2eGit(t, repo, "add", "app.txt")
	e2eGit(t, repo, "commit", "-m", "Fix PMQA-01")
	fixSHA := e2eGit(t, repo, "rev-parse", "HEAD")

	reportDoc, err := proj.Document(t.Context(), grant.Task.TaskID, "reviews/run-pmqa4-1/report.md")
	testassert.NoErr(t, err)
	reportSum := sha256.Sum256([]byte(reportDoc.Text))
	shown, err := proj.Show(t.Context(), grant.Task.TaskID)
	testassert.NoErr(t, err)

	dispPath := filepath.Join(tmpFiles, "disp.json")
	dispBytes, err := json.Marshal(map[string]any{
		"record_id":    "pmqa4-fix-1",
		"run_id":       "run-pmqa4-1",
		"finding_id":   "PMQA-01",
		"batch_id":     "batch-pmqa4",
		"task_id":      grant.Task.TaskID,
		"author":       "codex",
		"report_hash":  hex.EncodeToString(reportSum[:]),
		"original":     findingText,
		"status":       "fixed",
		"basis":        "fixed defect in app.txt",
		"fix_commit":   fixSHA,
		"verification": "verified fix",
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(dispPath, dispBytes, 0o600))
	code, _, stderr = commandtest.Capture(func() int {
		return commandtest.Run(review.NewCommand(), "disposition", repo, dispPath, itoaTest(shown.Revision))
	})
	testassert.Eq(t, code, 0, "review disposition failed: %s", stderr)

	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(next.NewCommand(), "--json", grant.Task.TaskID)
	})
	testassert.Eq(t, code, 0, "kander next failed: %s", stderr)
	var nextRes next.Result
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &nextRes), "stdout=%q", stdout)
	testassert.Eq(t, nextRes.Phase, "fix-round", "phase")
	testassert.Contains(t, nextRes.Step, "previous_target: "+commitC, "step previous_target")
	testassert.Contains(t, nextRes.Step, "target: "+fixSHA, "step target full SHA")
	testassert.NotContains(t, nextRes.Step, "target: HEAD", "step must not use literal HEAD as target")

	rereviewCmd := ""
	for _, cmd := range nextRes.Commands {
		if strings.Contains(cmd, "--previous-run-id") {
			rereviewCmd = cmd
			break
		}
	}
	testassert.True(t, rereviewCmd != "", "expected incremental rereview command, got %v", nextRes.Commands)
	testassert.Contains(t, rereviewCmd, " "+fixSHA+" ", "emitted command must contain full HEAD SHA")
	testassert.NotContains(t, rereviewCmd, " HEAD ", "emitted command must not contain literal HEAD")

	frozenDoc, err := proj.Document(t.Context(), grant.Task.TaskID, "reviews/run-pmqa4-1/task-context.md")
	testassert.NoErr(t, err)
	frozenPath := filepath.Join(tmpFiles, "task-context.md")
	testassert.NoErr(t, os.WriteFile(frozenPath, []byte(frozenDoc.Text), 0o600))

	advancePath := filepath.Join(tmpFiles, "advance.json")
	advanceBytes, err := json.Marshal(map[string]any{
		"previous_target": commitC,
		"target":          fixSHA,
		"reason":          "fix PMQA-01",
		"deliveries":      map[string]string{fixSHA: grant.Task.TaskID},
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(advancePath, advanceBytes, 0o600))

	quotedArgs, err := parseEmittedCommandArgs(`kander review --task ` + grant.Task.TaskID + ` "/tmp/dir with spaces/repo" ` + baseSHA + ` ` + fixSHA + ` PMQA <frozen-task-context-path>`)
	testassert.NoErr(t, err)
	testassert.Eq(t, quotedArgs[4], "/tmp/dir with spaces/repo", "quoted CWD with spaces must stay one arg")

	placeholders := map[string]string{
		"<absolute-advance.json>":    advancePath,
		"<frozen-task-context-path>": frozenPath,
		"[review-context]":           "Fixed PMQA-01",
	}
	parsedCmd, err := parseEmittedCommandArgs(rereviewCmd)
	testassert.NoErr(t, err, "parse emitted command %q", rereviewCmd)
	testassert.True(t, len(parsedCmd) >= 3 && parsedCmd[0] == "kander" && parsedCmd[1] == "review", "unexpected command prefix: %v", parsedCmd)
	emittedFields := make([]string, 0, len(parsedCmd)-2)
	for _, arg := range parsedCmd[2:] {
		if val, ok := placeholders[arg]; ok {
			emittedFields = append(emittedFields, val)
		} else {
			emittedFields = append(emittedFields, arg)
		}
	}

	badFields := append([]string(nil), emittedFields...)
	for i, f := range badFields {
		if f == fixSHA {
			badFields[i] = "HEAD"
			break
		}
	}
	t.Setenv("FAKE_REVIEW_OUTPUT", "Round 2\n\n```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n")
	badCode, _, badStderr := commandtest.Capture(func() int {
		return commandtest.Run(review.NewCommand(), badFields...)
	})
	testassert.Eq(t, badCode, 2, "negative control: literal HEAD must be rejected by real review validation")
	testassert.Contains(t, badStderr, "full commit SHA", "negative control error")

	okCode, _, okStderr := commandtest.Capture(func() int {
		return commandtest.Run(review.NewCommand(), emittedFields...)
	})
	testassert.Eq(t, okCode, 0, "emitted incremental review command failed real advance validation: %s", okStderr)

	rawBatch, err := proj.ReviewResource(t.Context(), "batches", "batch-pmqa4")
	testassert.NoErr(t, err)
	var batch board.ReviewBatch
	testassert.NoErr(t, json.Unmarshal(rawBatch, &batch))
	testassert.Eq(t, batch.TargetCommit, fixSHA, "batch target must have advanced to fixSHA")
}

func TestDeliverStatusValuesMatchNextCompletionGuidance(t *testing.T) {
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client-home"))

	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)

	bare := filepath.Join(t.TempDir(), "origin.git")
	e2eGit(t, filepath.Dir(bare), "init", "--bare", "-b", "main", bare)
	mainDir := testkit.InitGitRepo(t)
	e2eGit(t, mainDir, "remote", "add", "origin", bare)
	testkit.WriteFile(t, filepath.Join(mainDir, "README.md"), "init\n")
	e2eGit(t, mainDir, "add", "README.md")
	e2eGit(t, mainDir, "commit", "-m", "Initial commit")
	e2eGit(t, mainDir, "push", "-u", "origin", "main")
	baseSHA := e2eGit(t, mainDir, "rev-parse", "HEAD")

	cfg := config.DefaultConfig()
	cfg.Server.URL = httpSrv.URL
	cfg.Project.Name = "next-pmqa5-e2e"
	cfg.Git.BranchMode = "main-only"
	_, err = config.Save(cfg)
	testassert.NoErr(t, err)

	session, err := remote.OpenWith(t.Context(), cfg, mainDir, remote.OpenOptions{SkipWorkerStart: true})
	testassert.NoErr(t, err)
	proj := session.Project

	created, err := proj.NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "pmqa5-deliver", Title: "Deliver sync check", Language: "en",
		Difficulty: "standard", Risk: "low", Scale: "S",
	})
	testassert.NoErr(t, err)
	taskBranch := api.ExecutionBranch(session.Info.ID, created.TaskID, 1)
	taskDir := filepath.Join(t.TempDir(), "wt")
	e2eGit(t, mainDir, "worktree", "add", "-b", taskBranch, taskDir, "main")

	fullText := strings.ReplaceAll(created.Text, board.Placeholder, "filled")
	if strings.Contains(fullText, "- TASK_BRANCH:") {
		fullText = strings.Replace(fullText, "- TASK_BRANCH:", "- TASK_BRANCH: "+taskBranch, 1)
	} else {
		fullText = strings.Replace(fullText, "- TASK_GROUP:\n", "- TASK_GROUP:\n- TASK_BRANCH: "+taskBranch+"\n", 1)
	}
	fullText = strings.Replace(fullText, "## DISCUSSION\n", "## DISCUSSION\n\n- SELF_REVIEW: PASS\n", 1)
	updated, err := proj.PutDocument(t.Context(), client.NewKey(), created.TaskID, api.Document{
		Path: "spec.md", Text: fullText, ExpectedRevision: created.Revision,
	}, nil)
	testassert.NoErr(t, err)
	picked, err := proj.Move(t.Context(), client.NewKey(), updated.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	grant, err := proj.Claim(t.Context(), client.NewKey(), picked.TaskID, api.ClaimRequest{
		ClientID: session.Client.ClientID(), ExecutionID: "x-pmqa5-1", Owner: "codex", BranchMode: "main-only",
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, session.SaveCredential(remote.Credential{
		ServerURL:   session.ServerURL,
		ClientID:    session.Client.ClientID(),
		ProjectID:   session.Info.ID,
		TaskID:      grant.Task.TaskID,
		ExecutionID: grant.Claim.ExecutionID,
		Generation:  grant.Claim.Generation,
		Token:       grant.Token,
		Worktree:    taskDir,
		BaseCommit:  baseSHA,
	}))

	testkit.WriteFile(t, filepath.Join(taskDir, "notes.md"), "docs change\n")
	e2eGit(t, taskDir, "add", "notes.md")
	e2eGit(t, taskDir, "commit", "-m", "Docs update")
	e2eGit(t, taskDir, "push", "origin", taskBranch)

	t.Chdir(taskDir)
	code, _, stderr := commandtest.Capture(func() int {
		return commandtest.Run(review.NewCommand(), "skip", taskDir, grant.Task.TaskID, "--reason", "docs only")
	})
	testassert.Eq(t, code, 0, "review skip failed: %s", stderr)

	type deliverJSON struct {
		Steps struct {
			CleanupRemote string `json:"cleanup_remote"`
		} `json:"steps"`
		LocalSync *struct {
			Status string `json:"status"`
		} `json:"local_sync"`
	}
	runDeliver := func() deliverJSON {
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(launch.NewDeliverCommand(), "--json", grant.Task.TaskID, "--decision", "user approved")
		})
		testassert.Eq(t, code, 0, "kander deliver failed: stdout=%s stderr=%s", stdout, stderr)
		var out deliverJSON
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &out), "deliver json=%q", stdout)
		return out
	}
	runNext := func() next.Result {
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(next.NewCommand(), "--json", grant.Task.TaskID)
		})
		testassert.Eq(t, code, 0, "kander next failed: %s", stderr)
		var out next.Result
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &out), "next json=%q", stdout)
		return out
	}

	dirtyFile := filepath.Join(mainDir, "untracked.txt")
	testassert.NoErr(t, os.WriteFile(dirtyFile, []byte("keep\n"), 0o600))

	d1 := runDeliver()
	testassert.True(t, d1.LocalSync != nil && d1.LocalSync.Status == "not-synced", "want not-synced, got %+v", d1.LocalSync)
	testassert.Eq(t, d1.Steps.CleanupRemote, "skipped", "want cleanup_remote skipped")
	n1 := runNext()
	testassert.Eq(t, n1.Phase, "deliver", "must remain in deliver while local_sync is not-synced")

	testassert.NoErr(t, os.Remove(dirtyFile))
	d2 := runDeliver()
	testassert.True(t, d2.LocalSync != nil && d2.LocalSync.Status == "synced", "want synced, got %+v", d2.LocalSync)
	testassert.Eq(t, d2.Steps.CleanupRemote, "performed", "want cleanup_remote performed")
	n2 := runNext()
	testassert.Eq(t, n2.Phase, "complete", "must advance to complete after deliver sync + cleanup")
	testassert.Contains(t, n2.Step, d2.LocalSync.Status, "completion guidance must accept real local_sync.status")
	testassert.Contains(t, n2.Step, d2.Steps.CleanupRemote, "completion guidance must accept real steps.cleanup_remote")
	testassert.NotContains(t, n2.Step, "cleanup_remote finished", "must not cite non-existent status")

	d3 := runDeliver()
	testassert.True(t, d3.LocalSync != nil && d3.LocalSync.Status == "already-synced", "want already-synced, got %+v", d3.LocalSync)
	testassert.Eq(t, d3.Steps.CleanupRemote, "already-done", "want cleanup_remote already-done")
	n3 := runNext()
	testassert.Eq(t, n3.Phase, "complete", "must stay complete after idempotent deliver rerun")
	testassert.Contains(t, n3.Step, d3.LocalSync.Status, "completion guidance must accept real already-synced status")
	testassert.Contains(t, n3.Step, d3.Steps.CleanupRemote, "completion guidance must accept real already-done status")
}

func parseEmittedCommandArgs(line string) ([]string, error) {
	var args []string
	i := 0
	for i < len(line) {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i >= len(line) {
			break
		}
		if line[i] == '"' {
			end := i + 1
			for end < len(line) {
				if line[end] == '\\' && end+1 < len(line) {
					end += 2
					continue
				}
				if line[end] == '"' {
					end++
					break
				}
				end++
			}
			unquoted, err := strconv.Unquote(line[i:end])
			if err != nil {
				return nil, err
			}
			args = append(args, unquoted)
			i = end
			continue
		}
		start := i
		for i < len(line) && line[i] != ' ' && line[i] != '\t' {
			i++
		}
		args = append(args, line[start:i])
	}
	return args, nil
}

func itoaTest(n uint64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
