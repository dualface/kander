package review

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientreviewruntime"
	"github.com/dualface/kander/v2/internal/version"
)

type archiveOptions struct {
	cumulative                                                bool
	tasks                                                     []string
	runID, batchID, previousID, requirementsFile, advanceFile string
	decisions                                                 map[string]string
	authorizeOnly                                             bool
	cardContext                                               bool
	advanceReason                                             string
}

type reviewAuthorizer interface {
	Authorize(input board.ReviewInput, requirements map[string]string, advance *board.ReviewAdvance, originals map[string][]byte, version string) error
}

type archiveExecution struct {
	store           reviewStore
	root            string
	run             board.ReviewRun
	staging         string
	report          []byte
	taskSnapshot    []byte
	reason          string
	processEvidence bool
	partner         *archiveExecution
}

func archiveError(detail string) error { return newGate(2, "review.archive_invalid", detail) }

type archiveFlags struct {
	task                                                      string
	runID, batchID, previousID, requirementsFile, advanceFile string
	decisions                                                 []string
	cardContext                                               bool
	advanceReason                                             string
}

func (f *archiveFlags) register(c *cobra.Command) {
	command.OnceNonEmpty(c.Flags(), &f.task, "task", "")
	command.OnceNonEmpty(c.Flags(), &f.runID, "run-id", "")
	command.OnceNonEmpty(c.Flags(), &f.batchID, "batch-id", "")
	command.OnceNonEmpty(c.Flags(), &f.previousID, "previous-run-id", "")
	command.OnceNonEmpty(c.Flags(), &f.requirementsFile, "requirements-file", "")
	command.OnceNonEmpty(c.Flags(), &f.advanceFile, "advance-file", "")
	command.OnceNonEmpty(c.Flags(), &f.advanceReason, "advance-reason", "")
	c.Flags().BoolVar(&f.cardContext, "card-context", false, "")
	c.Flags().StringArrayVar(&f.decisions, "requirement-decision", nil, "")
}

func requirementDecisions(values []string) (map[string]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	decisions := map[string]string{}
	for _, value := range values {
		role, id, ok := strings.Cut(value, "=")
		switch {
		case !ok || id == "" || strings.TrimSpace(id) != id:
			return nil, command.Usage("review.requirement_decision_format", command.Escape(value))
		case role != "PMQA" && role != "Security":
			return nil, command.Usage("review.requirement_decision_role", command.Escape(role))
		case decisions[role] != "":
			return nil, command.Usage("review.requirement_decision_repeated", role)
		}
		decisions[role] = id
	}
	return decisions, nil
}

func (f archiveFlags) options(c *cobra.Command) (archiveOptions, error) {
	options := archiveOptions{runID: f.runID, batchID: f.batchID, previousID: f.previousID, requirementsFile: f.requirementsFile, advanceFile: f.advanceFile, cardContext: f.cardContext, advanceReason: strings.TrimSpace(f.advanceReason)}
	if err := command.Exclusive(c, "advance-file", "advance-reason"); err != nil {
		return options, err
	}
	decisions, err := requirementDecisions(f.decisions)
	if err != nil {
		return options, err
	}
	options.decisions = decisions
	if decisions != nil && f.requirementsFile == "" {
		return options, command.Usage("review.requirement_decision_needs_requirements")
	}
	if f.task == "" {
		for _, name := range []string{"run-id", "batch-id", "previous-run-id", "requirements-file", "advance-file", "advance-reason", "card-context", "requirement-decision"} {
			if c.Flags().Changed(name) {
				return options, command.UsageText(archiveError("--task required").Error())
			}
		}
		return options, nil
	}
	id, err := board.NormalizeTaskID(f.task)
	if err != nil {
		return options, command.UsageText(err.Error())
	}
	options.tasks = []string{id}
	if options.batchID == "" {
		return options, command.UsageText(archiveError("--batch-id required").Error())
	}
	if options.runID == "" {
		var err error
		if options.runID, err = board.NewReviewID(); err != nil {
			return options, err
		}
	}
	for _, id := range []string{options.runID, options.batchID} {
		if !board.ValidReviewID(id) {
			return options, command.UsageText(archiveError("run/batch ID").Error())
		}
	}
	if options.previousID != "" && !board.ValidReviewID(options.previousID) {
		return options, command.UsageText(archiveError("previous run ID").Error())
	}
	return options, nil
}

func archiveInvocation(ctx *reviewContext, options archiveOptions, arguments []string, root string, findingsSchema int, stores ...reviewStore) (bool, error) {
	store := selectedReviewStore(root, stores)
	if options.decisions != nil {
		decider, ok := store.(interface{ setRequirementDecisions(map[string]string) })
		if !ok {
			return false, archiveError("--requirement-decision needs a project on a server")
		}
		decider.setRequirementDecisions(options.decisions)
	}
	requirements := map[string]string{}
	if options.requirementsFile != "" {
		if err := readArchiveJSON(options.requirementsFile, &requirements); err != nil {
			return false, err
		}
	}
	var advance *board.ReviewAdvance
	if options.advanceReason != "" {
		var err error
		if advance, err = deriveReviewAdvance(*ctx, store, options); err != nil {
			return false, err
		}
		if err := validateReviewAdvance(*ctx, *advance, options.tasks); err != nil {
			return false, err
		}
	}
	if options.advanceFile != "" {
		advance = &board.ReviewAdvance{}
		if err := readArchiveJSON(options.advanceFile, advance); err != nil {
			return false, err
		}
		members := options.tasks
		if b, err := store.Batch(options.batchID); err == nil {
			members = b.TaskIDs
		}
		if err := validateReviewAdvance(*ctx, *advance, members); err != nil {
			return false, err
		}
	}
	task := []byte(arguments[4])
	if ctx.taskSpec != "" && !options.cumulative {
		var err error
		task, err = os.ReadFile(ctx.taskSpec)
		if err != nil {
			return false, err
		}
		var frozen string
		if b, err := store.Batch(options.batchID); err == nil {
			frozen = b.TaskContextHash
		}
		task = taskContextBytes(string(task), frozen)
	}
	reviewContext := []byte{}
	if len(arguments) >= 6 {
		reviewContext = []byte(arguments[5])
	}
	input := board.ReviewInput{FindingsSchema: findingsSchema, RunID: options.runID, BatchID: options.batchID, PreviousRunID: options.previousID, TaskIDs: options.tasks, Role: ctx.role, Reviewer: ctx.agent, Model: ctx.settings.model, Effort: ctx.settings.effort, CWD: ctx.root, Base: ctx.base, Commit: ctx.commit, ReviewedCommit: ctx.reviewed, ReportLanguage: ctx.reportLanguage, Resolved: ctx.resolved}
	originals := map[string][]byte{"task-context.md": task, "review-context.md": reviewContext}
	if options.authorizeOnly {
		if authorizer, ok := store.(reviewAuthorizer); ok {
			return false, authorizer.Authorize(input, requirements, advance, originals, version.String())
		}
		return false, nil
	}
	run, fresh, err := store.Prepare(input, requirements, advance, originals, version.String())
	if err != nil {
		return false, err
	}
	if fresh && !archiveAllows(clientreviewruntime.PhasePrepared, clientreviewruntime.Launch{Fresh: fresh, Prepared: run.Phase == "prepared" && run.RunID == input.RunID}) {
		return false, archiveError("review runtime transition refused")
	}
	staging, err := store.Staging(run.RunID)
	if err != nil {
		return false, err
	}
	ctx.reportLanguage = run.ReportLanguage
	ctx.archive = &archiveExecution{store: store, root: root, run: run, staging: staging, taskSnapshot: task}
	recordRun(run)
	command.Notify("review_archive_identity", config.Text("review.archive_identity", run.RunID, run.BatchID))
	return fresh, nil
}

func readArchiveJSON(path string, value any) error {
	if !command.IsStdinPath(path) && !filepath.IsAbs(path) {
		return archiveError("absolute JSON file path required")
	}
	data, err := command.ReadInput(path, command.MaxJSONInputBytes)
	if err != nil {
		return err
	}
	return board.DecodeReviewJSON(data, value)
}

func validateReviewAdvance(ctx reviewContext, advance board.ReviewAdvance, tasks []string) error {
	if advance.Target != ctx.commit || advance.PreviousTarget == "" || strings.TrimSpace(advance.Reason) == "" {
		return archiveError("advance target/reason")
	}
	_, _, code, err := gitCommand([]string{"merge-base", "--is-ancestor", advance.PreviousTarget, ctx.commit}, ctx.root, "")
	if err != nil {
		return err
	}
	if code != 0 {
		return archiveError("advance ancestry")
	}
	output, _, code, err := gitCommand([]string{"rev-list", advance.PreviousTarget + ".." + ctx.commit}, ctx.root, "")
	if err != nil {
		return err
	}
	if code != 0 {
		return archiveError("advance range")
	}
	commits := strings.Fields(output)
	rangeCommits := make(map[string]bool, len(commits))
	for _, commit := range commits {
		rangeCommits[commit] = true
	}
	members := map[string]bool{}
	for _, id := range tasks {
		members[id] = true
	}
	for commit, taskID := range advance.Deliveries {
		if !rangeCommits[commit] {
			return archiveError("advance attribution outside range: " + commit)
		}
		if !members[taskID] {
			return archiveError("unattributed or foreign delivery: " + commit)
		}
	}
	for commit, reason := range advance.ForeignCommits {
		if !rangeCommits[commit] {
			return archiveError("advance attribution outside range: " + commit)
		}
		if strings.TrimSpace(reason) == "" {
			return archiveError("foreign commit reason required: " + commit)
		}
		if _, exists := advance.Deliveries[commit]; exists {
			return archiveError("duplicate advance attribution: " + commit)
		}
	}
	if len(commits) == 0 || len(commits) != len(advance.Deliveries)+len(advance.ForeignCommits) {
		return archiveError("advance must attribute every commit")
	}
	return nil
}

func (a *archiveExecution) executions() []*archiveExecution {
	if a.partner != nil {
		return []*archiveExecution{a, a.partner}
	}
	return []*archiveExecution{a}
}

func (a *archiveExecution) phase(phase, launch string) error {
	for _, execution := range a.executions() {
		execution.run.Phase = phase
		execution.run.LaunchStatus = launch
		if err := execution.backend().Update(execution.run); err != nil {
			return err
		}
	}
	return nil
}

func (a *archiveExecution) finish(code int) int {
	if a.partner != nil {
		return a.finishCombined(code)
	}
	return a.finishRun(code)
}

func (a *archiveExecution) finishRun(code int) int {
	a.run.ExitCode = code
	switch {
	case code == 0:
		a.run.ExecutionStatus = "ok"
	case a.run.LaunchStatus == "not_started":
		a.run.ExecutionStatus = "not_started"
	default:
		a.run.ExecutionStatus = "failed"
	}
	a.run.FailureReason = a.reason
	if code != 0 && a.run.FailureReason == "" {
		a.run.FailureReason = config.Text("review.archive_execution_failed", code)
	}
	if code != 0 && a.processEvidence {
		note := processEvidenceNote(a.run.RunID)
		a.run.FailureReason += "; " + note
		userError(note)
	}
	run, err := a.backend().Finalize(a.run, a.report)
	if err != nil {
		userError(config.Text("review.archive_publish_failed", a.run.RunID, err.Error()))
		return 2
	}
	if code == 0 && run.ExitCode != 0 {
		userError(run.FailureReason)
	}
	a.run = run
	return a.publish()
}

func (a *archiveExecution) recover() int {
	if archiveAllows(clientreviewruntime.PhasePrepared, clientreviewruntime.Recover{Finalized: a.run.Phase == "finalized"}) {
		a.run.ExecutionStatus = "interrupted"
		a.run.ExitCode = 2
		a.run.FailureReason = config.Text("review.archive_interrupted")
		if _, err := os.Lstat(filepath.Join(a.staging, board.ReviewProcessEvidence)); err == nil {
			note := processEvidenceNote(a.run.RunID)
			a.run.FailureReason += "; " + note
			userError(note)
		}
		var err error
		a.run, err = a.backend().Finalize(a.run, nil)
		if err != nil {
			userError(err.Error())
			return 2
		}
	}
	if data, err := a.backend().Original(a.run.RunID, "report.md"); err == nil {
		_, _ = reportStream().Write(data)
	} else if data, err := a.backend().Original(a.run.RunID, "output.raw"); err == nil {
		_, _ = reportStream().Write(data)
	}
	return a.publish()
}

func (a *archiveExecution) publish() int {
	run, failures, err := a.backend().Publish(a.run.RunID)
	if err == nil {
		recordRun(run)
	}
	if err != nil {
		userError(config.Text("review.archive_publish_failed", a.run.RunID, err.Error()))
		return 2
	}
	ids := append([]string(nil), run.TaskIDs...)
	sort.Strings(ids)
	for _, id := range ids {
		if err := failures[id]; err != nil {
			userError(config.Text("review.archive_card_failed", id, err.Error()))
		} else {
			command.Notify("review_card_published", config.Text("review.archive_card_published", id, run.RunID, run.ExecutionStatus))
		}
	}
	if !archiveAllows(clientreviewruntime.PhaseFinalized, clientreviewruntime.Settle{Finalized: run.Phase == "finalized", AllMembers: allReviewMembersPublished(run), NoFailures: len(failures) == 0}) {
		if len(failures) == 0 {
			userError(archiveError("incomplete publication").Error())
		}
		return 2
	}
	markPublished(run.RunID)
	if err = a.backend().Complete(run.RunID); err != nil {
		userError(err.Error())
		return 2
	}
	pending, err := a.backend().NeedsInterpretation(run.RunID)
	if err != nil {
		userError(err.Error())
		return 2
	}
	if pending {
		command.Notify("review_interpretation_pending", config.Text("review.interpretation_pending", run.RunID))
	}
	return run.ExitCode
}

func (a *archiveExecution) snapshotRuntime(runtime, largestEvidenceSection string) error {
	for _, name := range []string{"prompt.txt", config.ReviewContractFilename, "evidence.txt"} {
		data, err := fs.ReadRegularFile(runtime, filepath.Join(runtime, name))
		if err != nil {
			return err
		}
		for _, execution := range a.executions() {
			if err = execution.backend().Artifact(execution.run.RunID, name, data); err != nil {
				break
			}
		}
		if err != nil {
			var size *artifactTooLargeError
			if errors.As(err, &size) {
				source := ""
				if name == "evidence.txt" {
					source = largestEvidenceSection
				}
				return newGate(2, "review.artifact_request_too_large", size.name, size.rawBytes, size.requestBytes, size.limit, source)
			}
			return err
		}
	}
	return nil
}

func sameReplayTarget(run board.ReviewRun, options archiveOptions) bool {
	return run.BatchID == options.batchID && reflect.DeepEqual(run.TaskIDs, options.tasks)
}

func (a *archiveExecution) backend() reviewStore {
	if a.store != nil {
		return a.store
	}
	return defaultReviewStore(a.root)
}

func taskContextBytes(text, frozenHash string) []byte {
	original := []byte(board.WithoutResolvedRecords(text))
	if frozenHash != "" && board.ReviewDigest(original) == frozenHash {
		return original
	}
	return []byte(board.WithoutResolvedRecords(board.NormalizeLegacyCard(text)))
}
