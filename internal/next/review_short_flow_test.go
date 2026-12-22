package next_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/check"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/next"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/review"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type shortFlow struct {
	repo    string
	base    string
	taskID  string
	project remote.ProjectService
	claim   *client.Claim
	before  *func(*http.Request)
}

func newShortFlow(t *testing.T, name string) shortFlow {
	t.Helper()
	pinTestLanguage(t, "en")
	temporary := t.TempDir()
	for _, variable := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(variable, temporary)
	}
	t.Setenv("PATH", buildFakeCodex(t)+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client-home"))

	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })
	flow := shortFlow{repo: testkit.InitGitRepo(t), before: new(func(*http.Request))}
	handler := srv.Handler()
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hook := *flow.before; hook != nil {
			hook(r)
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(httpServer.Close)

	flow.commit(t, "v1", "Initial commit")
	flow.base = e2eGit(t, flow.repo, "rev-parse", "HEAD")
	origin := filepath.Join(t.TempDir(), "origin.git")
	e2eGit(t, flow.repo, "init", "--bare", "-b", "main", origin)
	e2eGit(t, flow.repo, "remote", "add", "origin", origin)
	e2eGit(t, flow.repo, "push", "-u", "origin", "main")

	cfg := config.DefaultConfig()
	cfg.Server.URL, cfg.Project.Name, cfg.Git.BranchMode = httpServer.URL, name, "main-only"
	cfg.Reviewers = map[string]map[string]string{"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}}
	_, err = config.Save(cfg)
	testassert.NoErr(t, err)
	session, err := remote.OpenWith(t.Context(), cfg, flow.repo, remote.OpenOptions{SkipWorkerStart: true})
	testassert.NoErr(t, err)
	flow.project = session.Project

	task, err := flow.project.NewTask(t.Context(), client.NewKey(), api.NewTask{Type: "feature", Slug: name, Title: "Short review flow", Language: "en", Difficulty: "standard", Risk: "low", Scale: "S"})
	testassert.NoErr(t, err)
	branch := api.ExecutionBranch(session.Info.ID, task.TaskID, 1)
	worktree := filepath.Join(t.TempDir(), "worktree")
	e2eGit(t, flow.repo, "worktree", "add", "-b", branch, worktree, "main")
	flow.repo = worktree
	flow.commit(t, "v2", "Implement feature")
	text := strings.ReplaceAll(task.Text, board.Placeholder, "filled")
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: "+branch, 1)
	text = strings.ReplaceAll(text, "- [ ]", "- [x]")
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\n- SELF_REVIEW: PASS\n", 1)
	task, err = flow.project.PutDocument(t.Context(), client.NewKey(), task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	task, err = flow.project.Move(t.Context(), client.NewKey(), task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	grant, err := flow.project.Claim(t.Context(), client.NewKey(), task.TaskID, api.ClaimRequest{ClientID: session.Client.ClientID(), ExecutionID: "x-short-1", Owner: "codex", BranchMode: "main-only"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, session.SaveCredential(remote.Credential{
		ServerURL: session.ServerURL, ClientID: session.Client.ClientID(), ProjectID: session.Info.ID, TaskID: task.TaskID,
		ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token, Worktree: flow.repo, BaseCommit: flow.base,
	}))
	flow.taskID = task.TaskID
	flow.claim = &client.Claim{Generation: grant.Claim.Generation, Token: grant.Token}
	t.Chdir(flow.repo)
	return flow
}

func (f shortFlow) commit(t *testing.T, content, message string) string {
	t.Helper()
	testkit.WriteFile(t, filepath.Join(f.repo, "app.txt"), content+"\n")
	e2eGit(t, f.repo, "add", "app.txt")
	e2eGit(t, f.repo, "commit", "-m", message)
	return e2eGit(t, f.repo, "rev-parse", "HEAD")
}

func (f shortFlow) next(t *testing.T, phase string) []string {
	t.Helper()
	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(next.NewCommand(), "--json", f.taskID) })
	testassert.Eq(t, code, 0, "kander next: %s", stderr)
	var result next.Result
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &result), stdout)
	testassert.Eq(t, result.Phase, phase, "step=%s", result.Step)
	return result.Commands
}

func (f shortFlow) revision(t *testing.T) uint64 {
	t.Helper()
	task, err := f.project.Show(t.Context(), f.taskID)
	testassert.NoErr(t, err)
	return task.Revision
}

func pickCommand(t *testing.T, commands []string, prefix string) string {
	t.Helper()
	for _, cmd := range commands {
		if strings.HasPrefix(cmd, prefix) {
			return cmd
		}
	}
	t.Fatalf("no command %q in %v", prefix, commands)
	return ""
}

func runEmitted(t *testing.T, cmd string, placeholders ...string) (code int, result map[string]any, stderr string) {
	t.Helper()
	args, err := parseEmittedCommandArgs(cmd)
	testassert.NoErr(t, err, cmd)
	replacer := strings.NewReplacer(placeholders...)
	fields := []string{"--json"}
	for _, arg := range args[2:] {
		fields = append(fields, replacer.Replace(arg))
	}
	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(review.NewCommand(), fields...) })
	if code == 0 {
		testassert.NoErr(t, json.Unmarshal([]byte(stdout), &result), stdout)
	}
	return code, result, stderr
}

func (f shortFlow) run(t *testing.T, cmd string, placeholders ...string) map[string]any {
	t.Helper()
	code, result, stderr := runEmitted(t, cmd, placeholders...)
	testassert.Eq(t, code, 0, "%s: %s", cmd, stderr)
	if value, ok := result["card_revision"]; ok {
		testassert.Eq(t, uint64(value.(float64)), f.revision(t), "card_revision of %s", cmd)
	}
	return result
}

func findingsReport(findings string) string {
	return "Report\n\n```kander-findings\n" + findings + "\n```\n"
}

const twoFindings = `{"FINDINGS":[{"id":"PMQA-01","tier":"high","text":"Defect","evidence":"app.txt:1"}],"NON_BLOCKING":[{"id":"PMQA-02","tier":"low","text":"Wording","evidence":"app.txt:1"}]}`

func (f shortFlow) firstReview(t *testing.T, report string) {
	t.Helper()
	opened := f.run(t, pickCommand(t, f.next(t, "implement"), "kander review open"), "<PMQA-requirement>", "required", "<Security-requirement>", "N/A: repository exception")
	testassert.True(t, opened["created"] == true && opened["card_revision"] != nil, "%v", opened)
	t.Setenv("FAKE_REVIEW_OUTPUT", report)
	t.Setenv("FAKE_REVIEW_STDERR", "reviewer noise\n")
	code, result, stderr := runEmitted(t, pickCommand(t, f.next(t, "review-run"), "kander review --task"))
	testassert.Eq(t, code, 0, stderr)
	encoded, err := json.Marshal(result)
	testassert.NoErr(t, err)
	testassert.NotContains(t, string(encoded)+stderr, "reviewer noise")
	_, tail, found := strings.Cut(string(encoded)+stderr, "kander show --document ")
	testassert.True(t, found, "no error log command: %s %s", encoded, stderr)
	log, err := f.project.Document(t.Context(), f.taskID, strings.Fields(tail)[0])
	testassert.NoErr(t, err)
	testassert.Eq(t, log.Text, "reviewer noise\n")
}

func TestReviewFlowNeedsOnlyTheDisposeFile(t *testing.T) {
	flow := newShortFlow(t, "short-flow")
	flow.firstReview(t, findingsReport(twoFindings))

	fix := flow.commit(t, "v3", "Fix PMQA-01")
	file := filepath.Join(t.TempDir(), "dispositions.json")
	testkit.WriteFile(t, file, `[{"finding_id":"PMQA-01","status":"fixed","basis":"defect removed","fix_commit":"`+fix+`","verification":"read app.txt"},{"finding_id":"PMQA-02","status":"deferred","basis":"wording only"}]`)
	dispose := pickCommand(t, flow.next(t, "fix-round"), "kander review dispose")
	result := flow.run(t, dispose, "<absolute-dispositions.json>", file)
	testassert.Eq(t, len(result["written"].([]any)), 2)
	testassert.True(t, result["assigned"] == true && result["card_revision"] != nil, "%v", result)
	again := flow.run(t, dispose, "<absolute-dispositions.json>", file)
	testassert.Eq(t, len(again["written"].([]any)), 0)
	testassert.Eq(t, len(again["skipped"].([]any)), 2)
	testassert.Eq(t, again["card_revision"], result["card_revision"])

	card, err := flow.project.Show(t.Context(), flow.taskID)
	testassert.NoErr(t, err)
	changed := strings.Replace(card.Text, "## IMPLEMENTATION\n", "## IMPLEMENTATION\n\nFixed after the first review.\n", 1)
	testassert.NotEq(t, changed, card.Text)
	_, err = flow.project.PutDocument(t.Context(), client.NewKey(), flow.taskID, api.Document{Path: "spec.md", Text: changed, ExpectedRevision: card.Revision}, flow.claim)
	testassert.NoErr(t, err)

	t.Setenv("FAKE_REVIEW_OUTPUT", findingsReport(`{"FINDINGS":[],"NON_BLOCKING":[]}`))
	flow.run(t, pickCommand(t, flow.next(t, "fix-round"), "kander review --task"), "<reason>", "fix PMQA-01")
	flow.run(t, pickCommand(t, flow.next(t, "fix-round"), "kander review dispose"))
	closed := flow.run(t, pickCommand(t, flow.next(t, "review-finish"), "kander review finish"), "<judgment>", "the fix removes the defect")
	testassert.True(t, closed["card_revision"] != nil, "%v", closed)
	sealed := flow.run(t, pickCommand(t, flow.next(t, "seal"), "kander review extend-plan --seal"))
	testassert.True(t, sealed["card_revision"] != nil, "%v", sealed)

	raw, err := flow.project.ReviewProgress(t.Context(), flow.taskID)
	testassert.NoErr(t, err)
	var progress board.ReviewProgress
	testassert.NoErr(t, json.Unmarshal(raw, &progress))
	testassert.Eq(t, progress.Status, "closed")

	flow.next(t, "deliver")
	for _, step := range []struct {
		command *cobra.Command
		args    []string
	}{
		{launch.NewDeliverCommand(), []string{flow.taskID, "--decision", "test authorization"}},
		{remote.NewResidualCommand(), []string{"record", flow.taskID, "--none"}},
		{remote.NewMoveCommand(), []string{flow.taskID, "done", "--result", "completed"}},
		{check.NewCommand(), []string{flow.taskID}},
	} {
		code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(step.command, step.args...) })
		testassert.Eq(t, code, 0, "%v: %s%s", step.args, stdout, stderr)
	}
}

func TestDisposeStopsOnAnotherWriterAndResumes(t *testing.T) {
	flow := newShortFlow(t, "short-resume")
	flow.firstReview(t, findingsReport(twoFindings))
	file := filepath.Join(t.TempDir(), "dispositions.json")
	testkit.WriteFile(t, file, `[{"finding_id":"PMQA-01","status":"rejected","ground":"factual","basis":"the line is correct"},{"finding_id":"PMQA-02","status":"deferred","basis":"wording"}]`)
	dispose := pickCommand(t, flow.next(t, "fix-round"), "kander review dispose")

	writes := 0
	*flow.before = func(r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/disposition") {
			return
		}
		if writes++; writes != 2 {
			return
		}
		task, err := flow.project.Show(t.Context(), flow.taskID)
		testassert.CheckNoErr(t, err)
		_, err = flow.project.PutDocument(t.Context(), client.NewKey(), flow.taskID, api.Document{Path: "plan.md", Text: "Another writer.\n", ExpectedRevision: task.Revision}, flow.claim)
		testassert.CheckNoErr(t, err)
	}
	code, _, stderr := runEmitted(t, dispose, "<absolute-dispositions.json>", file)
	testassert.Eq(t, code, 2, stderr)
	testassert.Contains(t, stderr, "board.transaction_conflict")
	testassert.Contains(t, stderr, "written: PMQA-01")
	testassert.Contains(t, stderr, "not written: PMQA-02")

	result := flow.run(t, dispose, "<absolute-dispositions.json>", file)
	testassert.Eq(t, result["written"].([]any)[0], any("PMQA-02"))
	testassert.Eq(t, result["skipped"].([]any)[0], any("PMQA-01"))
	testassert.Eq(t, result["assigned"], any(false))
	testassert.Eq(t, writes, 3)
}

func TestAdvanceReasonRefusesCommitsOfOtherAuthors(t *testing.T) {
	flow := newShortFlow(t, "short-foreign")
	flow.firstReview(t, findingsReport(twoFindings))
	fix := flow.commit(t, "v3", "Fix PMQA-01")
	e2eGit(t, flow.repo, "commit", "--allow-empty", "--author", "Other <other@example.test>", "-m", "Other work")
	foreign := e2eGit(t, flow.repo, "rev-parse", "HEAD")
	file := filepath.Join(t.TempDir(), "dispositions.json")
	testkit.WriteFile(t, file, `[{"finding_id":"PMQA-01","status":"fixed","basis":"defect removed","fix_commit":"`+fix+`","verification":"read app.txt"},{"finding_id":"PMQA-02","status":"deferred","basis":"wording only"}]`)
	flow.run(t, pickCommand(t, flow.next(t, "fix-round"), "kander review dispose"), "<absolute-dispositions.json>", file)
	code, _, stderr := runEmitted(t, pickCommand(t, flow.next(t, "fix-round"), "kander review --task"), "<reason>", "fix PMQA-01")
	testassert.Eq(t, code, 2, stderr)
	testassert.Contains(t, stderr, "foreign_commits")
	testassert.Contains(t, stderr, foreign)
	testassert.NotContains(t, stderr, fix)
}

func TestDisposeRefusesTheWholeFileAndListsEveryProblem(t *testing.T) {
	flow := newShortFlow(t, "short-refuse")
	flow.firstReview(t, findingsReport(twoFindings))
	before := flow.revision(t)
	file := filepath.Join(t.TempDir(), "dispositions.json")
	testkit.WriteFile(t, file, `[{"finding_id":"PMQA-02","status":"deferred","basis":"wording"},{"finding_id":"PMQA-02","status":"deferred","basis":"again"},{"finding_id":"PMQA-09","status":"deferred","basis":"x"},{"finding_id":"PMQA-01","status":"fixed","basis":"no commit"}]`)
	code, _, stderr := runEmitted(t, pickCommand(t, flow.next(t, "fix-round"), "kander review dispose"), "<absolute-dispositions.json>", file)
	testassert.Eq(t, code, 2, stderr)
	for _, want := range []string{"nothing was written; 3 item", "item 1: finding PMQA-02", "no finding PMQA-09", "item 3 (PMQA-01)"} {
		testassert.Contains(t, stderr, want)
	}
	testassert.Eq(t, flow.revision(t), before)
}
