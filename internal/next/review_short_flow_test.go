package next_test

import (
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

	before := flow.revision(t)
	result := flow.run(t, dispose, "<absolute-dispositions.json>", file)
	testassert.Eq(t, result["written"].([]any)[0], any("PMQA-02"))
	testassert.Eq(t, result["skipped"].([]any)[0], any("PMQA-01"))
	testassert.Eq(t, result["assigned"], any(false))
	testassert.Eq(t, flow.revision(t), before+1)
}

func TestDisposeStopsOnAnotherWriterBeforeASkippedLastItem(t *testing.T) {
	flow := newShortFlow(t, "short-skip-last")
	flow.firstReview(t, findingsReport(twoFindings))
	dispose := pickCommand(t, flow.next(t, "fix-round"), "kander review dispose")
	first, both := filepath.Join(t.TempDir(), "first.json"), filepath.Join(t.TempDir(), "both.json")
	testkit.WriteFile(t, first, `[{"finding_id":"PMQA-02","status":"deferred","basis":"wording"}]`)
	testkit.WriteFile(t, both, `[{"finding_id":"PMQA-01","status":"rejected","ground":"factual","basis":"the line is correct"},{"finding_id":"PMQA-02","status":"deferred","basis":"wording"}]`)
	flow.run(t, dispose, "<absolute-dispositions.json>", first)

	written := false
	*flow.before = func(r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/disposition") {
			written = true
			return
		}
		if !written {
			return
		}
		*flow.before = nil
		task, err := flow.project.Show(t.Context(), flow.taskID)
		testassert.CheckNoErr(t, err)
		_, err = flow.project.PutDocument(t.Context(), client.NewKey(), flow.taskID, api.Document{Path: "plan.md", Text: "Another writer.\n", ExpectedRevision: task.Revision}, flow.claim)
		testassert.CheckNoErr(t, err)
	}
	code, _, stderr := runEmitted(t, dispose, "<absolute-dispositions.json>", both)
	testassert.Eq(t, code, 2, stderr)
	testassert.Contains(t, stderr, "board.transaction_conflict")
	testassert.Contains(t, stderr, "written: PMQA-01")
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
	testkit.WriteFile(t, file, `[{"finding_id":"PMQA-02","status":"deferred","basis":"wording"},{"finding_id":"PMQA-02","status":"deferred","basis":"again"},{"finding_id":"PMQA-09","status":"deferred","basis":"x","author":"codex"},{"finding_id":"PMQA-01","status":"fixed","basis":"no commit"}]`)
	code, _, stderr := runEmitted(t, pickCommand(t, flow.next(t, "fix-round"), "kander review dispose"), "<absolute-dispositions.json>", file)
	testassert.Eq(t, code, 2, stderr)
	for _, want := range []string{"nothing was written; 5 problem", "item 2 (PMQA-09): author: unknown field", "item 1: finding PMQA-02", "no finding PMQA-09", "item 3 (PMQA-01)"} {
		testassert.Contains(t, stderr, want)
	}
	testassert.Eq(t, flow.revision(t), before)
}

func TestDisposeOfAnEmptyRunStopsOnAnotherWriter(t *testing.T) {
	flow := newShortFlow(t, "short-empty")
	flow.firstReview(t, findingsReport(`{"FINDINGS":[],"NON_BLOCKING":[]}`))
	dispose := pickCommand(t, flow.next(t, "fix-round"), "kander review dispose")
	before := flow.revision(t)
	file := filepath.Join(t.TempDir(), "null.json")
	testkit.WriteFile(t, file, "null")
	code, _, stderr := runEmitted(t, dispose+" --file "+file)
	testassert.Eq(t, code, 2, stderr)
	testassert.Contains(t, stderr, "must be a JSON array")
	testassert.Eq(t, flow.revision(t), before)

	*flow.before = func(r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/assign") {
			return
		}
		*flow.before = nil
		_, err := flow.project.PutDocument(t.Context(), client.NewKey(), flow.taskID, api.Document{Path: "plan.md", Text: "Another writer.\n", ExpectedRevision: before}, flow.claim)
		testassert.CheckNoErr(t, err)
	}
	code, _, stderr = runEmitted(t, dispose)
	testassert.Eq(t, code, 2, stderr)
	testassert.Contains(t, stderr, "board.transaction_conflict")
	testassert.Contains(t, stderr, "written: -")
	flow.run(t, dispose)

	before = flow.revision(t)
	*flow.before = func(r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/view") {
			return
		}
		*flow.before = nil
		_, err := flow.project.PutDocument(t.Context(), client.NewKey(), flow.taskID, api.Document{Path: "plan.md", Text: "A later writer.\n", ExpectedRevision: before}, flow.claim)
		testassert.CheckNoErr(t, err)
	}
	code, _, stderr = runEmitted(t, dispose)
	testassert.Eq(t, code, 2, stderr)
	testassert.Contains(t, stderr, "board.transaction_conflict")
	testassert.Contains(t, stderr, "written: -")
}

func TestDisposeListsEveryProblemOfOneItem(t *testing.T) {
	flow := newShortFlow(t, "short-item")
	flow.firstReview(t, findingsReport(twoFindings))
	before := flow.revision(t)
	dispose := pickCommand(t, flow.next(t, "fix-round"), "kander review dispose")
	for content, wants := range map[string][]string{
		`[{"finding_id":"PMQA-01","status":12,"basis":"checked","verification":34}]`:                                                                   {"(PMQA-01): status: must be a string", "(PMQA-01): verification: must be a string"},
		`[{"finding_id":"PMQA-01","status":"fixed"},7]`:                                                                                                {"basis is required", "requires fix_commit", "requires verification", "item 1 (): -: must be a JSON object"},
		`[{"finding_id":"PMQA-09","status":"rejected","basis":"checked"},{"finding_id":"PMQA-09","status":"fixed","basis":"checked"}]`:                 {"nothing was written; 5 problem", "item 0: run", "item 1: run", "PMQA-09 is given more than once", "item 1 (PMQA-09): Invalid review evidence: fixed requires fix_commit", "item 1 (PMQA-09): Invalid review evidence: fixed requires verification"},
		`[{"finding_id":"PMQA-09","status":"waived","basis":"accepted","waiver":{"policy":"accepted-risk","decision":"retain risk"}}]`:                 {"nothing was written; 2 problem", "has no finding PMQA-09", "waiver only for applicable security role decisions"},
		`[{"finding_id":"PMQA-01","status":"done","basis":"checked","fix_commit":"abc","waiver":{"policy":"accepted-risk","decision":"retain risk"}}]`: {"nothing was written; 3 problem", "disposition status", "fix evidence without fixed status", "waiver only for applicable security role decisions"},
		`[{"status":"deferred","basis":"checked"}]`:                                                                                                    {"nothing was written; 1 problem", "has no finding"},
		`[{"finding_id":"PMQA-01","status":"done","basis":"checked","ground":"other","mechanical":"other"}]`:                                           {"nothing was written; 6 problem", "disposition status", "requires fix_commit", "requires verification", "ground", "mechanical category"},
		`[{"finding_id":"PMQA-01","status":"rejected","basis":"checked"},{"finding_id":"PMQA-01","status":"fixed","basis":"checked"}]`:                 {"PMQA-01 is given more than once", "requires fix_commit", "requires verification"},
		`[{"finding_id":"PMQA-02","status":"waived","basis":"x","waiver":{"policy":1,"decision":false,"extra":""}}]`:                                   {"waiver.policy: must be a string", "waiver.decision: must be a string", "waiver.extra: unknown field"},
	} {
		file := filepath.Join(t.TempDir(), "dispositions.json")
		testkit.WriteFile(t, file, content)
		code, _, stderr := runEmitted(t, dispose, "<absolute-dispositions.json>", file)
		testassert.Eq(t, code, 2, stderr)
		for _, want := range wants {
			testassert.Contains(t, stderr, want)
		}
	}
	testassert.Eq(t, flow.revision(t), before)
}

func TestAdvanceReasonRefusesCommitsOfTheLocalTarget(t *testing.T) {
	flow := newShortFlow(t, "short-local")
	flow.firstReview(t, findingsReport(`{"FINDINGS":[],"NON_BLOCKING":[{"id":"PMQA-02","tier":"low","text":"Wording","evidence":"app.txt:1"}]}`))
	file := filepath.Join(t.TempDir(), "dispositions.json")
	testkit.WriteFile(t, file, `[{"finding_id":"PMQA-02","status":"deferred","basis":"wording only"}]`)
	flow.run(t, pickCommand(t, flow.next(t, "fix-round"), "kander review dispose"), "<absolute-dispositions.json>", file)
	target := e2eGit(t, flow.repo, "rev-parse", "HEAD")
	independent := e2eGit(t, flow.repo, "commit-tree", flow.base+"^{tree}", "-p", flow.base, "-m", "Independent work")
	e2eGit(t, flow.repo, "update-ref", "refs/heads/main", independent)
	e2eGit(t, flow.repo, "merge", "--no-ff", "-m", "Merge main", "main")
	head := e2eGit(t, flow.repo, "rev-parse", "HEAD")
	raw, err := flow.project.ReviewProgress(t.Context(), flow.taskID)
	testassert.NoErr(t, err)
	var progress board.ReviewProgress
	testassert.NoErr(t, json.Unmarshal(raw, &progress))
	batch := progress.PlanID + "-b1"
	task, err := flow.project.Show(t.Context(), flow.taskID)
	testassert.NoErr(t, err)
	runs, err := board.ParseReviewIndexes(task.Text)
	testassert.NoErr(t, err)
	code, _, stderr := runEmitted(t, "kander review --task "+flow.taskID+" --batch-id "+batch+" --previous-run-id "+runs[0].RunID+" --advance-reason <reason> --card-context "+flow.repo+" "+flow.base+" "+head+" PMQA", "<reason>", "merge")
	testassert.Eq(t, code, 2, stderr)
	testassert.Contains(t, stderr, independent)
	testassert.NotContains(t, stderr, head)
	rawBatch, err := flow.project.ReviewResource(t.Context(), "batches", batch)
	testassert.NoErr(t, err)
	var stored board.ReviewBatch
	testassert.NoErr(t, json.Unmarshal(rawBatch, &stored))
	testassert.Eq(t, stored.TargetCommit, target)
}

func TestRecordsOfTheJSONCommandsAreNotReportedAsMissing(t *testing.T) {
	flow := newShortFlow(t, "short-mixed")
	flow.run(t, pickCommand(t, flow.next(t, "implement"), "kander review open"), "<PMQA-requirement>", "required", "<Security-requirement>", "required")
	commands := flow.next(t, "review-run")
	reviewRole := func(role, report string) string {
		t.Setenv("FAKE_REVIEW_OUTPUT", report)
		at := slices.IndexFunc(commands, func(cmd string) bool { return strings.HasSuffix(cmd, " "+role) })
		testassert.True(t, at >= 0, "%v", commands)
		code, result, stderr := runEmitted(t, commands[at])
		testassert.Eq(t, code, 0, stderr)
		return result["run_id"].(string)
	}
	pmqa := reviewRole("PMQA", findingsReport(`{"FINDINGS":[{"id":"PMQA-01","tier":"high","text":"Defect","evidence":"app.txt:1"}],"NON_BLOCKING":[]}`))
	rawRun, err := flow.project.ReviewResource(t.Context(), "runs", pmqa)
	testassert.NoErr(t, err)
	var run board.ReviewRun
	testassert.NoErr(t, json.Unmarshal(rawRun, &run))
	directory := t.TempDir()
	write := func(name string, value any) string {
		data, err := json.Marshal(value)
		testassert.NoErr(t, err)
		path := filepath.Join(directory, name)
		testkit.WriteFile(t, path, string(data))
		return path
	}
	flow.run(t, "kander review assign "+flow.repo+" "+write("assign.json", board.ReviewAssignment{RunID: pmqa, BatchID: run.BatchID, Author: "codex", Basis: "by hand", Items: map[string][]string{"PMQA-01": {flow.taskID}}}))
	record := func(id, previous, basis string) {
		flow.run(t, "kander review disposition "+flow.repo+" "+write("record.json", board.ReviewDisposition{
			RecordID: id, PreviousRecordID: previous, RunID: pmqa, FindingID: "PMQA-01", BatchID: run.BatchID, TaskID: flow.taskID, Author: "codex",
			ReportHash: run.Hashes["report.md"], Original: "Defect", Status: "rejected", Ground: "factual", Basis: basis,
		})+" "+strconv.FormatUint(flow.revision(t), 10))
	}
	last := func() board.ReviewDisposition {
		ledger, err := remote.ReadReviewRunLedger(t.Context(), flow.project, flow.taskID, run)
		testassert.NoErr(t, err)
		latest, _ := ledger.Latest("PMQA-01", flow.taskID)
		return latest
	}
	record("record", "", "an earlier judgment")
	record("pmqa-01-author", "record", "the line is correct")
	security := reviewRole("Security", findingsReport(`{"FINDINGS":[],"NON_BLOCKING":[{"id":"SEC-01","tier":"low","text":"Note","evidence":"app.txt:1"}]}`))

	again := write("pmqa.json", []map[string]string{{"finding_id": "PMQA-01", "status": "rejected", "ground": "factual", "basis": "the line is correct"}})
	disposePMQA := "kander review dispose " + flow.repo + " " + pmqa + " --file " + again
	emitted := strings.Join(flow.next(t, "fix-round"), "\n")
	testassert.Contains(t, emitted, security)
	testassert.NotContains(t, emitted, pmqa)
	before := flow.revision(t)
	result := flow.run(t, disposePMQA)
	testassert.Eq(t, len(result["written"].([]any)), 0)
	testassert.Eq(t, result["skipped"].([]any)[0], any("PMQA-01"))
	testassert.Eq(t, flow.revision(t), before)

	changed := "kander review dispose " + flow.repo + " " + pmqa + " --file " + write("changed.json", []map[string]string{{"finding_id": "PMQA-01", "status": "rejected", "ground": "scope", "basis": "outside this card"}})
	testassert.Eq(t, flow.run(t, changed)["written"].([]any)[0], any("PMQA-01"))
	testassert.Eq(t, last().PreviousRecordID, "pmqa-01-author")

	record("pmqa-01-correction", last().RecordID, "a correction")
	testassert.Eq(t, flow.run(t, changed)["written"].([]any)[0], any("PMQA-01"))
	testassert.Eq(t, last().PreviousRecordID, "pmqa-01-correction")

	earlier := "kander review dispose " + flow.repo + " " + pmqa + " --file " + write("earlier.json", []map[string]string{{"finding_id": "PMQA-01", "status": "rejected", "ground": "factual", "basis": "an earlier judgment"}})
	tail := last().RecordID
	testassert.Eq(t, flow.run(t, earlier)["written"].([]any)[0], any("PMQA-01"))
	testassert.Eq(t, last().PreviousRecordID, tail)
	testassert.Eq(t, flow.run(t, changed)["written"].([]any)[0], any("PMQA-01"))
	before = flow.revision(t)
	code, _, stderr := runEmitted(t, "kander review dispose "+flow.repo+" "+security+" --file "+write("waive.json", []map[string]any{{"finding_id": "SEC-01", "status": "waive", "basis": "accepted", "waiver": map[string]string{"policy": "accepted-risk", "decision": "retain risk"}}}))
	testassert.Eq(t, code, 2, stderr)
	testassert.Contains(t, stderr, "nothing was written; 2 problem")
	testassert.Contains(t, stderr, "disposition status")
	testassert.Contains(t, stderr, "non-blocking status")
	testassert.Eq(t, flow.revision(t), before)
	flow.run(t, "kander review dispose "+flow.repo+" "+security+" --file "+write("security.json", []map[string]string{{"finding_id": "SEC-01", "status": "deferred", "basis": "note"}}))
	testassert.Eq(t, flow.run(t, changed)["skipped"].([]any)[0], any("PMQA-01"))
	flow.next(t, "review-finish")
}
