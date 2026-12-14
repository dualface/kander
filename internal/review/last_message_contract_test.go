package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/spf13/cobra"
)

const (
	baselineBase     = "1111111111111111111111111111111111111111"
	baselineReviewed = "2222222222222222222222222222222222222222"
	baselineCommit   = "3333333333333333333333333333333333333333"
)

// contractVariants builds the contract inputs the baseline files cover: a full
// PMQA review, and an incremental Security review with a report language.
func contractVariants(t *testing.T, agent string) map[string]reviewContext {
	t.Helper()
	settings, err := agentSettingsFor(agent, "PMQA", "large")
	testassert.NoErr(t, err)
	return map[string]reviewContext{
		"full-PMQA": {agent: agent, settings: settings, role: "PMQA", base: baselineBase, commit: baselineCommit},
		"incremental-Security-zh": {
			agent: agent, settings: settings, role: "Security", base: baselineBase, commit: baselineCommit,
			reviewed: baselineReviewed, reportLanguage: "zh-CN",
		},
	}
}

func isolateBuiltinConfig(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "missing.json"))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
}

// writeUserConfig writes a scope configuration whose agents section is agents.
func writeUserConfig(t *testing.T, agents map[string]any) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	data, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	doc := testkit.UnmarshalJSON[map[string]any](t, data)
	doc["agents"] = agents
	data, err = json.Marshal(doc)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, data, 0o600))
}

// jsonObjectOf converts a definition part to the generic form a configuration file holds.
func jsonObjectOf(t *testing.T, value any) map[string]any {
	t.Helper()
	data := testkit.MarshalJSON(t, value)
	out := testkit.UnmarshalJSON[map[string]any](t, data)
	return out
}

func installGlobalAgentDefs(t *testing.T, defs map[string]map[string]any) {
	t.Helper()
	dir := t.TempDir()
	for name, doc := range defs {
		doc["schema_version"] = 2
		doc["name"] = name
		data := testkit.MarshalJSON(t, doc)
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, name+".json"), data, 0o600))
	}
	prev := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Path: dir}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prev
		config.ReloadAgentDefinitions()
	})
}

// clonedAgentDef clones a built-in agent definition as a JSON object for global override tests.
func clonedAgentDef(t *testing.T, agent string, mutate func(doc map[string]any)) map[string]any {
	t.Helper()
	doc := jsonObjectOf(t, config.AgentFor(agent))
	if mutate != nil {
		mutate(doc)
	}
	return doc
}

func TestBuiltinReviewContractsMatchBaseline(t *testing.T) {
	isolateBuiltinConfig(t)
	dir := filepath.Join("testdata", "review-contract")
	agents := config.ReviewAgentNames()
	files, err := filepath.Glob(filepath.Join(dir, "*.md"))
	testassert.NoErr(t, err)
	testassert.Eq(t, len(files), 2*len(agents))
	for _, agent := range agents {
		for variant, ctx := range contractVariants(t, agent) {
			want := []byte(testkit.ReadFile(t, filepath.Join(dir, agent+"-"+variant+".md")))
			testassert.CheckEq(t, mustBuildContract(t, ctx), string(want), "%s %s: the review contract differs from the baseline", agent, variant)
		}
	}
}

func TestGlobalReviewOverrideHonorsLastMessageReport(t *testing.T) {
	isolateBuiltinConfig(t)
	claudeOverride := clonedAgentDef(t, "claude", func(doc map[string]any) {
		rev := doc["review"].(map[string]any)
		rev["inspection"] = "Inspect read-only, as the user wrote."
	})
	codexOverride := clonedAgentDef(t, "codex", func(doc map[string]any) {
		rev := doc["review"].(map[string]any)
		rev["last_message_report"] = true
	})
	customNoContract := clonedAgentDef(t, "claude", func(doc map[string]any) {
		doc["path"] = "sh"
		rev := doc["review"].(map[string]any)
		rev["last_message_report"] = false
	})
	installGlobalAgentDefs(t, map[string]map[string]any{
		"claude":     claudeOverride,
		"codex":      codexOverride,
		"myreviewer": customNoContract,
	})
	marker := mustLastMessageContract(t)
	claudeCtx := contractVariants(t, "claude")["full-PMQA"]
	testassert.Contains(t, claudeCtx.settings.inspectionRules, "as the user wrote", "the global review definition was not applied")
	testassert.Contains(t, mustBuildContract(t, claudeCtx), marker, "overriding claude review dropped the output contract")
	testassert.Contains(t, mustBuildContract(t, contractVariants(t, "codex")["full-PMQA"]), marker, "global last_message_report=true did not add the output contract to codex")
	testassert.False(t, config.ReviewLastMessageReport("myreviewer"), "myreviewer with last_message_report=false reported true")
	testassert.NotContains(t, mustBuildContract(t, contractVariants(t, "myreviewer")["full-PMQA"]), marker, "myreviewer with last_message_report=false got the output contract")
}

const legacySpec = "# 旧卡\n\n- 类型: Bug\n- SIZE: small\n- 创建时间: 2026-09-01 03:00\n- 结果:\n\n## 任务目标\n\n目标\n"

// A spec written before the schema rename is shown to a reviewer, and read for
// its size, with English schema names; the card on disk is not touched.
func TestSpecReadersConvertLegacyCard(t *testing.T) {
	dir := t.TempDir()
	spec := filepath.Join(dir, "spec.md")
	testkit.WriteFile(t, spec, legacySpec)
	testassert.Eq(t, reviewScaleFromTask(spec), "small", "scale")
	runtime := filepath.Join(dir, "runtime")
	testassert.NoErr(t, os.Mkdir(runtime, 0o700))
	copied := filepath.Join(runtime, "task-spec.md")
	testassert.NoErr(t, copySpecSnapshot(spec, runtime, copied))
	data := []byte(testkit.ReadFile(t, copied))
	testassert.False(t, !strings.Contains(string(data), "## GOAL") || !strings.Contains(string(data), "- CREATED_AT: 2026-09-01 03:00") || strings.Contains(string(data), "任务目标"), "snapshot not converted:\n%s", data)
	disk, err := os.ReadFile(spec)
	testassert.False(t, err != nil || string(disk) != legacySpec, "spec on disk changed: %v", err)
}

// A batch frozen before the schema rename holds the Chinese bytes of a legacy
// card; the run that passes that original again must hash to the same identity.
func TestTaskContextBytesKeepsTheSpellingOfAFrozenBatch(t *testing.T) {
	frozen := board.ReviewDigest([]byte(board.WithoutResolvedRecords(legacySpec)))
	english := board.WithoutResolvedRecords(board.NormalizeLegacyCard(legacySpec))
	for name, tc := range map[string]struct {
		frozen string
		want   string
	}{
		"frozen with the Chinese bytes": {frozen, board.WithoutResolvedRecords(legacySpec)},
		"new batch":                     {"", english},
		"frozen with English names":     {board.ReviewDigest([]byte(english)), english},
	} {
		got := string(taskContextBytes(legacySpec, tc.frozen))
		testassert.False(t, got != tc.want, "%s: got\n%s\nwant\n%s", name, got, tc.want)
	}
	testassert.Eq(t, string(taskContextBytes(english, board.ReviewDigest([]byte(english)))), english, "an English card changed")
}

// The review tests run against a board directory: evidence commands go through
// the board library and review runs use the store of that directory. A test
// that runs a server calls useServer.
func init() {
	runDisposition = runLocalDisposition
	openReviewStore = func(_ *config.Config, cwd string, _ ...string) (reviewStore, error) {
		root, err := board.BoardRootAt(cwd)
		return localReviewStore{root: root}, err
	}
}

// useServer binds the review commands to the server project for a test that runs a server.
func useServer(t *testing.T) {
	t.Helper()
	oldDisposition, oldStore := runDisposition, openReviewStore
	t.Cleanup(func() { runDisposition, openReviewStore = oldDisposition, oldStore })
	runDisposition, openReviewStore = runRemoteDisposition, openServerReviewStore
}

// runLocalDisposition runs one evidence command against the board directory.
func runLocalDisposition(_ *config.Config, args []string) int {
	action, cwd, input := args[0], args[1], args[2]
	if action == "confirm" || action == "abandon" || action == "publication" {
		return dispositionFailure(remote.ErrNotConfigured)
	}
	if !filepath.IsAbs(cwd) {
		return dispositionFailure(archiveError("absolute CWD required"))
	}
	cwd = canonicalEvidenceCWD(cwd)
	root, err := board.BoardRootAt(cwd)
	if err != nil {
		return dispositionFailure(err)
	}
	if action != "disposition" && len(args) != 3 || action == "disposition" && len(args) != 4 {
		return dispositionFailure(archiveError("command arguments"))
	}
	var result any
	switch action {
	case "plan":
		var p board.ReviewPlan
		if err = readPlanArchiveJSON(input, &p); err == nil {
			if !filepath.IsAbs(p.CWD) || !board.SameReviewCWD(canonicalEvidenceCWD(p.CWD), cwd) {
				err = archiveError("plan CWD mismatch")
			} else {
				p.CWD = cwd
				err = validatePlanGit(p)
			}
			if err == nil {
				attachPlanDeliveryStats(context.Background(), cwd, &p, true)
				err = board.CreateReviewPlan(root, p)
			}
		}
		result = map[string]string{"plan_id": p.PlanID}
	case "advance":
		var x board.ReviewBatchAdvance
		if err = readArchiveJSON(input, &x); err == nil {
			var b board.ReviewBatch
			b, err = board.ReadReviewBatch(root, x.BatchID)
			if err == nil {
				if b.PlanID == "" {
					err = archiveError("batch has no review plan; create its plan before advancing")
				} else {
					err = verifyPlanCWD(root, b.PlanID, cwd)
				}
			}
			if err == nil {
				err = verifyClosureHead(cwd, x.Advance.Target)
			}
			if err == nil {
				err = validateReviewAdvance(reviewContext{root: cwd, commit: x.Advance.Target}, x.Advance, b.TaskIDs)
			}
			if err == nil {
				err = board.AdvanceReviewBatch(root, x)
			}
		}
		result = map[string]string{"batch_id": x.BatchID}
	case "extend-plan":
		var x board.ReviewPlanExtension
		if err = readExtensionArchiveJSON(input, &x); err == nil {
			err = verifyPlanCWD(root, x.PlanID, cwd)
			if err == nil && x.ResolveBatch != nil {
				err = resolveBatchWithGit(root, cwd, x)
			} else if err == nil {
				if x.Batch != nil && board.ReviewNeedsGit(*x.Batch) {
					err = verifyPlannedBatchGit(cwd, *x.Batch)
				}
				if err == nil && len(x.RetargetBatches) > 0 {
					var p board.ReviewPlan
					if p, err = board.ReadReviewPlan(root, x.PlanID); err == nil {
						err = verifyRetargetGit(cwd, p, x)
					}
				}
				if err == nil && x.Batch != nil {
					var p board.ReviewPlan
					if p, err = board.ReadReviewPlan(root, x.PlanID); err == nil {
						attachExtensionDeliveryStats(context.Background(), cwd, p, &x, true)
					}
				}
				if err == nil {
					err = board.ExtendReviewPlan(root, x)
				}
			}
		}
		result = map[string]string{"plan_id": x.PlanID}
	case "assign":
		var a board.ReviewAssignment
		if err = readArchiveJSON(input, &a); err == nil {
			err = board.AssignReviewFindings(root, a)
		}
		result = map[string]string{"run_id": a.RunID}
	case "disposition":
		var d board.ReviewDisposition
		revision, e := strconv.ParseUint(args[3], 10, 64)
		err = e
		if err == nil {
			err = readArchiveJSON(input, &d)
		}
		if err == nil {
			err = board.SubmitReviewDisposition(root, d, revision)
		}
		result = map[string]string{"record_id": d.RecordID}
	case "interpret":
		var m board.ReviewInterpretation
		if err = readArchiveJSON(input, &m); err == nil {
			err = board.InterpretReview(root, m)
		}
		result = map[string]string{"run_id": m.RunID}
	case "map-legacy":
		var m board.LegacyFindingMap
		if err = readArchiveJSON(input, &m); err == nil {
			err = board.MapLegacyReview(root, m)
		}
		result = map[string]string{"run_id": m.RunID}
	case "aggregate":
		result, err = board.PublishReviewDisposition(root, input)
	case "progress":
		var progress board.ReviewProgress
		progress, err = board.ReviewTaskProgress(root, input)
		result = progress
		if err != nil && (progress.PlanTarget != "" || progress.BatchTarget != "") {
			data, marshalErr := json.MarshalIndent(progress, "", "  ")
			if marshalErr == nil {
				fmt.Println(string(data))
			}
			return dispositionFailure(err)
		}
	case "close":
		var r board.ReviewCloseRequest
		if err = readArchiveJSON(input, &r); err == nil {
			result, err = closeWithGit(root, cwd, r)
		}
	}
	if err != nil {
		return dispositionFailure(err)
	}
	return printDisposition(result)
}

// closeWithGit closes the batch on a board directory. The Git half is closureEvidence, the one
// the client of a server runs, so these tests cover that path.
func closeWithGit(root, cwd string, r board.ReviewCloseRequest) (board.ReviewClosure, error) {
	v, err := board.ReadReviewBatchView(root, r.BatchID)
	if err != nil {
		return board.ReviewClosure{}, err
	}
	evidence, err := closureEvidence(cwd, v, r)
	if err != nil {
		return board.ReviewClosure{}, err
	}
	return board.CloseReviewBatch(root, r, evidence)
}

// resolveBatchWithGit verifies the claims of a resolution the way closeWithGit does:
// board names the edges, this layer runs Git, and board compares the evidence.
func resolveBatchWithGit(root, cwd string, x board.ReviewPlanExtension) error {
	edges, err := board.ReviewBatchResolutionEdges(root, x)
	if err != nil {
		return err
	}
	for _, edge := range edges {
		if err = verifyGitEdge(cwd, edge); err != nil {
			return err
		}
	}
	return board.ResolveReviewBatch(root, x, board.ReviewResolutionGit{CWD: cwd, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges})
}

func verifyPlanCWD(root, planID, cwd string) error {
	p, err := board.ReadReviewPlan(root, planID)
	if err != nil {
		return err
	}
	if !board.SameReviewCWD(p.CWD, cwd) {
		return archiveError("plan CWD mismatch")
	}
	return nil
}

// moveCard moves one card of the current test board and reports a failure on
// stderr; it returns 0 on success and 1 otherwise.
func moveCard(id, state string, options board.MoveOptions) int {
	root, err := board.BoardRoot()
	if err == nil {
		var loaded board.Board
		if loaded, err = board.LoadBoard(root); err == nil {
			var entry board.Entry
			if entry, err = board.Locate(loaded, id); err == nil {
				_, err = board.MoveWithOptions(entry, root, state, options)
			}
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "kander: %s\n", err)
		return 1
	}
	return 0
}

// parseArchiveOptions runs the argument handling of the review command on args and returns the
// archive options and the positional arguments it would hand to the review.
func parseArchiveOptions(args []string) (archiveOptions, []string, error) {
	var options archiveOptions
	var positional []string
	run := func(parsed archiveOptions, rest []string) int {
		options, positional = parsed, rest
		return 0
	}
	code, _, reported := commandtest.Capture(func() int { return commandtest.Run(newCommand(run), args...) })
	if code != 0 {
		return options, nil, errors.New(reported)
	}
	return options, positional, nil
}

func mustBuildPrompt(t *testing.T, ctx reviewContext, evidence, task string) string {
	t.Helper()
	text, err := buildPrompt(ctx, evidence, task)
	testassert.NoErr(t, err)
	return text
}

func mustBuildContract(t *testing.T, ctx reviewContext) string {
	t.Helper()
	text, err := buildReviewContract(ctx)
	testassert.NoErr(t, err)
	return text
}

func mustRoleRules(t *testing.T, role string) string {
	t.Helper()
	text, err := roleRules(role)
	testassert.NoErr(t, err)
	return text
}

func mustLastMessageContract(t *testing.T) string {
	t.Helper()
	text, err := lastMessageOutputContract()
	testassert.NoErr(t, err)
	return text
}

func mustReportLanguageRule(t *testing.T, language string) string {
	t.Helper()
	text, err := reportLanguageRule(language)
	testassert.NoErr(t, err)
	return text
}

func mustInstruction(t *testing.T, head, path string) string {
	t.Helper()
	text, err := process.TaskFileInstruction("", head, path)
	testassert.NoErr(t, err)
	return text
}

func compactionView(t *testing.T, publication api.Publication) map[string]any {
	t.Helper()
	view, err := newPublicationView(publication, func(api.PublicationMember) (bool, error) { return false, nil })
	testassert.NoErr(t, err)
	data := testkit.MarshalJSON(t, view)
	object := testkit.UnmarshalJSON[map[string]any](t, data)
	return object
}

// The view marks the runs the server reports compacted, and prints nothing new
// for a material whose runs are not compacted.
func TestPublicationViewMarksCompactedRuns(t *testing.T) {
	publication := api.Publication{PublicationPrepare: api.PublicationPrepare{ID: "publication-1", Operation: "review-publish:run-1", Payload: json.RawMessage(`"run-1"`), Members: []api.PublicationMember{{TaskID: "20261127-view-task", Revision: 1, Generation: 1}}}, Status: "prepared", Digest: "digest"}
	plain := compactionView(t, publication)
	testassert.NoKey(t, plain, "compacted_runs", "an uncompacted material prints compacted_runs: %v", plain)
	publication.CompactionErrors = map[string]string{"run-2": "invalid compaction receipt"}
	errs, _ := compactionView(t, publication)["compaction_errors"].(map[string]any)
	testassert.False(t, errs["run-2"] != "invalid compaction receipt", "compaction_errors = %v", errs)
	publication.CompactionErrors = nil
	publication.CompactedRuns = []string{"run-1"}
	marked := compactionView(t, publication)
	runs, _ := marked["compacted_runs"].([]any)
	if !slices.Equal(runs, []any{"run-1"}) {
		t.Fatalf("compacted_runs = %v", marked["compacted_runs"])
	}
	delete(marked, "compacted_runs")
	left, _ := json.Marshal(plain)
	right, _ := json.Marshal(marked)
	testassert.Eq(t, string(left), string(right), "the mark changed other fields")
}

func TestReportLanguageFromConfigNeedsReadableConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	testassert.Err(t, testassert.ErrOf(reportLanguageFromConfig()), "missing config must fail")
	testassert.NoErr(t, os.WriteFile(path, []byte("{broken"), 0o600))
	testassert.Err(t, testassert.ErrOf(reportLanguageFromConfig()), "invalid JSON must fail")
	testassert.NoErr(t, os.WriteFile(path, []byte(`{"language":"xx"}`), 0o600))
	testassert.Err(t, testassert.ErrOf(reportLanguageFromConfig()), "schema-invalid config must fail")
	testassert.
		// An uninitialized config still carries the user's explicit choice.
		NoErr(t, os.WriteFile(path, []byte(`{"schema_version":1,"welcome_complete":false,"kanban_agent":"codex","launcher":"tmux","language":"en","agent_language":"ja","reviewers":{"PM":"codex","CSA":"codex","Hacker":"codex","QA":"codex"}}`), 0o600))
	got, err := reportLanguageFromConfig()
	testassert.NoErr(t, err)
	testassert.Eq(t, got, "ja", "explicit agent_language lost,")
}

func TestReviewerFromConfigRequiresCompleteConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	testassert.Err(t, testassert.ErrOf(reviewerFromConfig("PMQA", "large")), "missing config must fail")
	testassert.NoErr(t, os.WriteFile(path, []byte("{broken"), 0o600))
	testassert.Err(t, testassert.ErrOf(reviewerFromConfig("PMQA", "large")), "invalid JSON must fail")
	testassert.NoErr(t, os.WriteFile(path, []byte(`{"schema_version":1,"welcome_complete":true,"kanban_agent":"codex","launcher":"tmux","language":"en","reviewers":{"PM":"grok","CSA":"codex","Hacker":"codex","QA":"codex"}}`), 0o600))
	got, err := reviewerFromConfig("PMQA", "large")
	testassert.NoErr(t, err)
	testassert.Eq(t, got, "grok")
}

func TestReportLanguageRuleOnlyWhenKnown(t *testing.T) {
	testassert.Eq(t, mustReportLanguageRule(t, ""), "", "no language must add no instruction")
	rule := mustReportLanguageRule(t, "ja")
	testassert.False(t, !strings.Contains(rule, `"ja"`) || !strings.Contains(rule, "exactly as they are"), "unexpected rule: %q", rule)
}

// --requirement-decision takes ROLE=ID once per role, for PMQA or Security,
// and only with --requirements-file, which creates the batch it justifies.
func TestRequirementDecisionFlag(t *testing.T) {
	parse := func(args ...string) (archiveOptions, error) {
		var flags archiveFlags
		c := &cobra.Command{Use: "review"}
		flags.register(c)
		testassert.NoErr(t, c.ParseFlags(args))
		return flags.options(c)
	}
	options, err := parse("--task", "20261127-demo-task", "--batch-id", "batch", "--requirements-file", "r.json",
		"--requirement-decision", "PMQA=decision-1", "--requirement-decision", "Security=decision-2")
	testassert.False(t, err != nil || !reflect.DeepEqual(options.decisions, map[string]string{"PMQA": "decision-1", "Security": "decision-2"}), "valid decisions: %+v %v", options.decisions, err)
	for name, args := range map[string][]string{
		"no requirements file": {"--task", "20261127-demo-task", "--batch-id", "batch", "--requirement-decision", "PMQA=d"},
		"unknown role":         {"--task", "20261127-demo-task", "--batch-id", "batch", "--requirements-file", "r.json", "--requirement-decision", "QA=d"},
		"repeated role":        {"--task", "20261127-demo-task", "--batch-id", "batch", "--requirements-file", "r.json", "--requirement-decision", "PMQA=a", "--requirement-decision", "PMQA=b"},
		"no ID":                {"--task", "20261127-demo-task", "--batch-id", "batch", "--requirements-file", "r.json", "--requirement-decision", "PMQA="},
		"no separator":         {"--task", "20261127-demo-task", "--batch-id", "batch", "--requirements-file", "r.json", "--requirement-decision", "PMQA"},
		"no task":              {"--requirement-decision", "PMQA=d"},
	} {
		var usage *command.UsageError
		_, err := parse(args...)
		testassert.True(t, errors.As(err, &usage), "%s: want a usage error, got %v", name, err)
	}
}

func TestExistingDirKeepsOnlyExistingDirectories(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	testassert.NoErr(t, os.WriteFile(file, nil, 0o600))
	for _, tc := range []struct{ name, in, want string }{
		{"directory", dir, dir},
		{"missing", filepath.Join(dir, "missing"), ""},
		{"file", file, ""},
		{"empty", "", ""},
	} {
		testassert.CheckEq(t, existingDir(tc.in), tc.want)
	}
}
