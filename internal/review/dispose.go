package review

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

type disposeItem struct {
	FindingID    string              `json:"finding_id"`
	Status       string              `json:"status"`
	Ground       string              `json:"ground,omitempty"`
	Basis        string              `json:"basis"`
	FixCommit    string              `json:"fix_commit,omitempty"`
	Verification string              `json:"verification,omitempty"`
	Mechanical   string              `json:"mechanical,omitempty"`
	Waiver       *board.ReviewWaiver `json:"waiver,omitempty"`
}

type disposeResult struct {
	RunID        string   `json:"run_id"`
	BatchID      string   `json:"batch_id"`
	Assigned     bool     `json:"assigned"`
	Written      []string `json:"written"`
	Skipped      []string `json:"skipped"`
	Unwritten    []string `json:"unwritten"`
	CardRevision uint64   `json:"card_revision"`
}

func newDisposeCommand() *cobra.Command {
	var file string
	var schema bool
	c := command.RequireProject(&cobra.Command{Use: "dispose <absolute-CWD> <run-id>"}, "schema")
	c.Args = func(c *cobra.Command, args []string) error {
		if schema {
			return command.SchemaUsage(c, args)
		}
		return command.Args(2, 2)(c, args)
	}
	c.RunE = func(_ *cobra.Command, args []string) error {
		if schema {
			return command.Exit(printEvidenceSchema("dispose"))
		}
		var items []disposeItem
		var problems []string
		if file != "" {
			var err error
			if items, problems, err = readDisposeItems(file); err != nil {
				return command.Exit(dispositionFailure(err))
			}
		}
		return runEvidenceSession(args[0], func(ctx context.Context, s evidenceSession) (any, error) {
			return executeReviewDispose(ctx, s.Session, args[1], items, problems, file != "")
		})
	}
	command.OnceNonEmpty(c.Flags(), &file, "file", "")
	c.Flags().BoolVar(&schema, "schema", false, "")
	return c
}

func executeReviewDispose(ctx context.Context, session *remote.Session, runID string, items []disposeItem, problems []string, withFile bool) (disposeResult, error) {
	result := disposeResult{RunID: runID, Written: []string{}, Skipped: []string{}, Unwritten: []string{}}
	var run board.ReviewRun
	if err := readRemoteResource(ctx, session, "runs", runID, &run); err != nil {
		return result, err
	}
	var batch board.ReviewBatch
	if err := readRemoteResource(ctx, session, "batches", run.BatchID, &batch); err != nil {
		return result, err
	}
	if len(batch.TaskIDs) != 1 {
		return result, newGate(2, "review.dispose_multi_card", run.BatchID)
	}
	if run.ExecutionStatus != "ok" {
		return result, newGate(2, "review.dispose_failed_run", runID, run.ExecutionStatus)
	}
	taskID := batch.TaskIDs[0]
	task, err := session.Project.Show(ctx, taskID)
	if err != nil {
		return result, err
	}
	ledger, err := remote.ReadReviewRunLedger(ctx, session.Project, taskID, run)
	if err != nil {
		return result, err
	}
	if ledger.Pending {
		return result, newGate(2, "review.dispose_pending_interpret", runID)
	}
	if !withFile && len(ledger.Findings.Items()) > 0 {
		return result, command.Usage("review.dispose_file_required", runID, strings.Join(ledger.Undisposed(taskID), ", "))
	}
	if ledger.Unverified {
		view, _, err := remote.CardBatchView(ctx, session.Project, task, run.BatchID)
		if err != nil {
			return result, err
		}
		for _, other := range view.Runs {
			if other.Findings != nil && other.Assignment == nil {
				return result, newGate(2, "review.dispose_history_unreadable", runID, other.Run.RunID)
			}
		}
	}
	author := strings.TrimSpace(board.MetadataFrom(task.Text, board.FieldOwner))
	assignment := board.ReviewAssignment{RunID: runID, BatchID: run.BatchID, Author: author, Basis: remote.DisposeAssignmentBasis, Items: map[string][]string{}, Owners: map[string]string{taskID: author}}
	for _, finding := range ledger.Findings.Items() {
		assignment.Items[finding.ID] = []string{taskID}
	}
	if ledger.Assignment != nil {
		assignment = *ledger.Assignment
	}
	records, err := draftDispositions(items, problems, run, taskID, author, task.Revision, assignment, ledger)
	if err != nil {
		return result, err
	}
	result.BatchID, result.CardRevision = run.BatchID, task.Revision
	for _, item := range items {
		result.Unwritten = append(result.Unwritten, item.FindingID)
	}
	if ledger.Assignment == nil {
		assignment.Owners = nil
		if _, err := sendEvidenceAction(ctx, session, "assign", assignment, []string{taskID}); err != nil {
			return result, disposeStopped(result, err)
		}
		result.Assigned = true
		result.CardRevision++
		if len(records) == 0 {
			current, err := session.Project.Show(ctx, taskID)
			if err != nil {
				return result, disposeStopped(result, err)
			}
			if current.Revision != result.CardRevision {
				return result, disposeStopped(result, command.Coded("board.transaction_conflict", errors.New(config.Text("board.transaction_conflict", taskID))))
			}
		}
	}
	for _, record := range records {
		if record == nil {
			result.Skipped = append(result.Skipped, result.Unwritten[0])
			result.Unwritten = result.Unwritten[1:]
			continue
		}
		payload := map[string]any{"disposition": *record, "expected_revision": result.CardRevision}
		if _, err := sendEvidenceAction(ctx, session, "disposition", payload, []string{taskID}); err != nil {
			return result, disposeStopped(result, err)
		}
		result.CardRevision++
		result.Written = append(result.Written, record.FindingID)
		result.Unwritten = result.Unwritten[1:]
	}
	return result, nil
}

func draftDispositions(items []disposeItem, problems []string, run board.ReviewRun, taskID, author string, revision uint64, assignment board.ReviewAssignment, ledger remote.ReviewRunLedger) ([]*board.ReviewDisposition, error) {
	findings := ledger.Findings.Items()
	seen := map[string]bool{}
	var records []*board.ReviewDisposition
	for i, item := range items {
		at := slices.IndexFunc(findings, func(f board.ReviewFinding) bool { return f.ID == item.FindingID })
		switch {
		case at < 0:
			problems = append(problems, config.Text("review.dispose_unknown_finding", i, item.FindingID, run.RunID))
			continue
		case seen[item.FindingID]:
			problems = append(problems, config.Text("review.dispose_duplicate_finding", i, item.FindingID))
			continue
		}
		seen[item.FindingID] = true
		latest, count := ledger.Latest(item.FindingID, taskID)
		if count > 0 && reflect.DeepEqual(item, judgmentOf(latest)) {
			records = append(records, nil)
			continue
		}
		record := board.ReviewDisposition{
			SubmittedRevision: revision,
			RecordID:          remote.DispositionRecordID(run.RunID, item.FindingID, taskID, count+1),
			PreviousRecordID:  latest.RecordID, RunID: run.RunID, FindingID: item.FindingID, BatchID: run.BatchID, TaskID: taskID,
			Author: author, ReportHash: run.Hashes["report.md"], Original: findings[at].Text,
			Status: item.Status, Ground: item.Ground, Basis: item.Basis, FixCommit: item.FixCommit,
			Mechanical: item.Mechanical, Verification: item.Verification, Waiver: item.Waiver,
		}
		if err := board.ValidateDispositionDraft(record, run, findings[at], assignment, latest.RecordID); err != nil {
			problems = append(problems, config.Text("review.dispose_invalid_item", i, item.FindingID, err.Error()))
			continue
		}
		record.SubmittedRevision = 0
		records = append(records, &record)
	}
	if len(problems) > 0 {
		return nil, newGate(2, "review.dispose_refused", len(problems), strings.Join(problems, "\n"))
	}
	return records, nil
}

func readDisposeItems(path string) (items []disposeItem, problems []string, err error) {
	var raw []json.RawMessage
	if err := readArchiveJSON(path, &raw); err != nil {
		return nil, nil, err
	}
	if raw == nil {
		return nil, nil, newGate(2, "review.dispose_not_array")
	}
	known := map[string]bool{}
	shape := reflect.TypeFor[disposeItem]()
	for i := range shape.NumField() {
		name, _, _ := strings.Cut(shape.Field(i).Tag.Get("json"), ",")
		known[name] = true
	}
	for i, data := range raw {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
			problems = append(problems, config.Text("review.dispose_item_not_object", i))
			items = append(items, disposeItem{})
			continue
		}
		var id string
		_ = json.Unmarshal(fields["finding_id"], &id)
		for _, name := range slices.Sorted(maps.Keys(fields)) {
			if !known[name] {
				problems = append(problems, config.Text("review.dispose_unknown_field", i, id, name))
				delete(fields, name)
			}
		}
		clean, err := json.Marshal(fields)
		if err != nil {
			return nil, nil, err
		}
		var item disposeItem
		if err := board.DecodeReviewJSON(clean, &item); err != nil {
			problems = append(problems, config.Text("review.dispose_invalid_item", i, id, err.Error()))
			item = disposeItem{FindingID: id}
		}
		items = append(items, item)
	}
	return items, problems, nil
}

func judgmentOf(d board.ReviewDisposition) disposeItem {
	return disposeItem{FindingID: d.FindingID, Status: d.Status, Ground: d.Ground, Basis: d.Basis, FixCommit: d.FixCommit, Verification: d.Verification, Mechanical: d.Mechanical, Waiver: d.Waiver}
}

func disposeStopped(result disposeResult, err error) error {
	code, reason := command.Describe(err)
	list := func(ids []string) string {
		if len(ids) == 0 {
			return "-"
		}
		return strings.Join(ids, ", ")
	}
	failure := &command.Failure{
		Code:    code,
		Status:  2,
		Message: config.Text("review.dispose_stopped", reason, list(result.Written), list(result.Skipped), list(result.Unwritten)),
		Err:     err,
	}
	if inner := (*command.Failure)(nil); errors.As(err, &inner) {
		failure.Code = inner.Code
	}
	return failure
}
