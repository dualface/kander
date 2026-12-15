package board

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/dualface/kander/v2/internal/statemachine/coordinatorevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

func evidenceProblem(err error) (string, bool) {
	var e *Error
	if errors.As(err, &e) && (e.Code == "board.review_evidence_invalid" || e.Code == "board.dispatch_evidence_invalid") {
		return err.Error(), true
	}
	return "", false
}

func plain(s string) string {
	if strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }) {
		return strconv.Quote(s)
	}
	return s
}

func dispatchProblemsError(problems []string, next string) error {
	var b strings.Builder
	b.WriteString(t("board.dispatch_problem_header", len(problems)))
	for _, line := range problems {
		b.WriteString("\n- " + line)
	}
	if next != "" {
		b.WriteString("\n" + next)
	}
	return dispatchEvidenceError(b.String())
}

func CheckDispatchFixProposal(tx *Transaction, in DispatchInput) error {
	next := t("board.dispatch_problem_next_step")
	if in.Evidence.Fix == nil || in.Evidence.WrapUp != nil {
		return dispatchProblemsError([]string{t("board.dispatch_problem_fix_binding")}, next)
	}
	_, problems, err := collectDispatchFix(tx, in, true, false)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		return dispatchProblemsError(problems, next)
	}
	return nil
}

func readFixBatchOutside(root, batchID string) (batch ReviewBatch, readable bool, problem string, err error) {
	return readFixBatchOutsideWithRunner(fileTxRunner(root), batchID)
}

func readFixBatchOutsideWithRunner(run txRunner, batchID string) (batch ReviewBatch, readable bool, problem string, err error) {
	err = run(nil, reviewScope(nil, true), func(tx *Transaction) (e error) {
		batch, readable, problem, e = readFixBatch(tx, batchID)
		return e
	})
	return batch, readable, problem, err
}

func FixProposalScope(root string, fix *DispatchFixBinding) LockScope {
	scope := LockScope{Groups: []string{reviewControlGroup}}
	if batch, readable, problem, err := readFixBatchOutside(root, fix.BatchID); readable && problem == "" && err == nil {
		scope.Tasks = slices.Clone(batch.TaskIDs)
	}
	return scope
}

func collectDispatchFix(tx *Transaction, in DispatchInput, initial, completed bool) (stamped []DispatchFindingReference, problems []string, err error) {
	binding := in.Evidence.Fix
	batch, _, problem, err := readFixBatch(tx, binding.BatchID)
	if err != nil || problem != "" {
		if problem != "" {
			problems = []string{problem}
		}
		return nil, problems, err
	}
	if !workflow.CoordinatorAllows(coordinatorevidence.CurrentFixTarget{Completed: completed, Matches: batch.TargetCommit == in.Base}) {
		problems = append(problems, t("board.dispatch_problem_base_not_target", in.Base, batch.TargetCommit, batch.BatchID))
	}
	if !workflow.CoordinatorAllows(coordinatorevidence.FixBatchMember{Member: containsID(batch.TaskIDs, in.TaskID)}) {
		problems = append(problems, t("board.dispatch_problem_not_member", in.TaskID, batch.BatchID, strings.Join(batch.TaskIDs, ", ")))
	}
	if !workflow.CoordinatorAllows(coordinatorevidence.FixReferences{Nonempty: len(binding.Findings) != 0}) {
		problems = append(problems, t("board.dispatch_problem_findings_empty"))
	}
	targets, err := reviewBatchTargets(batch)
	if err != nil {
		line, ok := evidenceProblem(err)
		if !ok {
			return nil, nil, err
		}
		problems = append(problems, line)
	}
	runs, err := batchRuns(tx, batch)
	if err != nil {
		line, ok := evidenceProblem(err)
		if !ok {
			return nil, nil, err
		}
		problems = append(problems, line)
	}
	readRun := reviewRunForMutation
	if completed {
		readRun = reviewRunForConsumption
	}
	check := fixRunCheck{in: in, targets: targets, runs: runs, completed: completed}
	expectedAuthors := map[string]DispatchAuthorReference{}
	seen := map[string]bool{}
	stamped = slices.Clone(binding.Findings)
	failed := 0
	for i, ref := range stamped {
		before := len(problems)
		label := ref.key()
		if seen[label] {
			problems = append(problems, t("board.dispatch_problem_finding_duplicate", plain(label)))
			failed++
			continue
		}
		seen[label] = true

		if line, err := check.earlyProblem(tx, ref); err != nil || line != "" {
			if err != nil {
				return nil, nil, err
			}
			problems = append(problems, line)
			failed++
			continue
		}
		run, err := readRun(tx, ref.RunID)
		if err != nil {
			line, ok := evidenceProblem(err)
			if !ok {
				return nil, nil, err
			}
			problems = append(problems, plain(label)+": "+line)
			failed++
			continue
		}
		problems = append(problems, check.problems(run, ref)...)
		section, problem, err := collectDispatchAuthors(tx, run, ref.FindingID, in.TaskID, label, expectedAuthors, map[string]bool{})
		switch {
		case err != nil:
			return nil, nil, err
		case problem != "":
			problems = append(problems, problem)
		case !workflow.CoordinatorAllows(coordinatorevidence.SectionBinding{Given: ref.Section != "", Matches: ref.Section == section}):
			problems = append(problems, t("board.dispatch_problem_section_mismatch", plain(label), ref.Section, section))
		default:
			stamped[i].Section = section
		}
		if len(problems) > before {
			failed++
		}
	}
	return stamped, append(problems, authorProblems(binding.Authors, expectedAuthors, failed, initial)...), nil
}

func readFixBatch(tx *Transaction, batchID string) (batch ReviewBatch, readable bool, problem string, err error) {
	if ValidReviewID(batchID) {
		if readable, err = readReviewJSON(tx, reviewBatchName(batchID), &batch); err != nil {
			if line, ok := evidenceProblem(err); ok {
				return batch, false, line, nil
			}
			return batch, false, "", err
		}
	}
	switch {
	case !readable:
		return batch, false, t("board.dispatch_problem_batch_missing", batchID), nil
	case batch.BatchID != batchID:
		return batch, true, t("board.dispatch_problem_batch_id_mismatch", batchID, batch.BatchID), nil
	}
	return batch, true, "", nil
}

type fixRunCheck struct {
	in        DispatchInput
	targets   []string
	runs      []ReviewRun
	completed bool
}

func (c fixRunCheck) earlyProblem(tx *Transaction, ref DispatchFindingReference) (string, error) {
	if !ValidReviewID(ref.RunID) {
		return plain(ref.key()) + ": " + reviewError("run_id").Error(), nil
	}
	var run ReviewRun
	found, err := readReviewJSON(tx, reviewRunName(ref.RunID), &run)
	if err != nil {
		if _, ok := evidenceProblem(err); ok {
			return "", nil
		}
		return "", err
	}
	batchID := c.in.Evidence.Fix.BatchID
	if !workflow.CoordinatorAllows(coordinatorevidence.LookupFixRun{Found: found, SameBatch: run.BatchID == batchID}) {
		return t("board.dispatch_problem_run_other_batch", plain(ref.key()), run.BatchID, batchID), nil
	}
	return "", nil
}

func (c fixRunCheck) problems(run ReviewRun, ref DispatchFindingReference) (problems []string) {
	label := plain(ref.key())

	firstRun := uint64(slices.Index(c.targets, run.Commit) + 1)
	var lastBase uint64
	for i, target := range c.targets {
		if target == c.in.Base {
			lastBase = uint64(i + 1)
		}
	}
	binding, _ := coordinatorevidence.Step(coordinatorevidence.State{}, coordinatorevidence.FixRunBinding{
		ChainKnown: len(c.targets) != 0,
		RunHigh:    firstRun >> 32, RunLow: firstRun & kernelMax,
		BaseHigh: lastBase >> 32, BaseLow: lastBase & kernelMax,
		Predecessor: run.PreviousRunID == ref.PreviousRunID, Member: containsID(run.TaskIDs, c.in.TaskID),
	}, coordinatorevidence.Params{MaxWord: kernelMax})
	switch binding.Chain {
	case coordinatorevidence.ChainOffChain:
		problems = append(problems, t("board.dispatch_problem_run_off_chain", label, run.Commit, strings.Join(c.targets, ", ")))
	case coordinatorevidence.ChainAfterBase:
		problems = append(problems, t("board.dispatch_problem_base_before_run", label, plain(c.in.Base), run.Commit))
	}
	if !binding.Predecessor {
		problems = append(problems, t("board.dispatch_problem_previous_run_mismatch", label, ref.PreviousRunID, run.PreviousRunID))
	}
	if !binding.Member {
		problems = append(problems, t("board.dispatch_problem_task_not_in_run", label, c.in.TaskID, strings.Join(run.TaskIDs, ", ")))
	}
	var successors []string
	for _, other := range c.runs {
		if workflow.CoordinatorAllows(coordinatorevidence.SupersededFix{
			Completed: c.completed,
			Successor: other.PreviousRunID == run.RunID,
			Abandoned: reviewRunAbandoned(other),
		}) {
			successors = append(successors, other.RunID)
		}
	}
	if len(successors) > 0 {
		problems = append(problems, t("board.dispatch_problem_superseded", label, strings.Join(successors, ", ")))
	}
	return problems
}

func authorProblems(authors []DispatchAuthorReference, expected map[string]DispatchAuthorReference, failed int, initial bool) (problems []string) {
	mentioned := map[string]bool{}
	for _, ref := range authors {
		key := ref.Finding.key() + "/" + ref.RecordID
		shown := plain(key)
		if mentioned[key] {
			problems = append(problems, t("board.dispatch_problem_author_duplicate", shown))
		}
		mentioned[key] = true
		if !validReference(ref.Artifact) {
			problems = append(problems, t("board.dispatch_problem_author_artifact_invalid", shown, ref.Artifact.TaskID, ref.Artifact.Path))
		}
		if failed > 0 {
			continue
		}
		want, ok := expected[key]
		if !ok {
			problems = append(problems, t("board.dispatch_problem_author_not_in_lineage", shown))
			continue
		}
		for _, field := range []struct{ name, got, want string }{
			{"author", ref.Author, want.Author},
			{"artifact.task_id", ref.Artifact.TaskID, want.Artifact.TaskID},
			{"artifact.path", ref.Artifact.Path, want.Artifact.Path},
		} {
			if field.got != field.want {
				problems = append(problems, t("board.dispatch_problem_author_field", shown, field.name, field.got, field.want))
			}
		}
	}
	if failed > 0 {
		return append(problems, t("board.dispatch_problem_authors_not_compared", failed))
	}
	if !initial {
		return problems
	}
	var missing []DispatchAuthorReference
	for key, want := range expected {
		if !mentioned[key] {
			missing = append(missing, want)
		}
	}

	slices.SortFunc(missing, func(a, b DispatchAuthorReference) int {
		return cmp.Or(
			strings.Compare(a.Finding.RunID, b.Finding.RunID),
			strings.Compare(a.Finding.FindingID, b.Finding.FindingID),
			strings.Compare(a.RecordID, b.RecordID),
		)
	})
	for _, want := range missing {
		problems = append(problems, t("board.dispatch_problem_author_missing", want.Finding.RunID, want.Finding.FindingID, want.RecordID, want.Author, want.Artifact.Path))
	}
	return problems
}
