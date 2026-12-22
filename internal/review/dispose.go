package review

import (
	"cmp"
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
		var items []*disposeItem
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

func executeReviewDispose(ctx context.Context, session *remote.Session, runID string, items []*disposeItem, problems []string, withFile bool) (disposeResult, error) {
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
	}
	for _, record := range records {
		if record == nil {
			result.Skipped = append(result.Skipped, result.Unwritten[0])
			result.Unwritten = result.Unwritten[1:]
			continue
		}
		written, err := submitDisposition(ctx, session, *record, result.CardRevision)
		if err != nil {
			return result, disposeStopped(result, err)
		}
		if written {
			result.CardRevision++
			result.Written = append(result.Written, record.FindingID)
		} else {
			result.Skipped = append(result.Skipped, record.FindingID)
		}
		result.Unwritten = result.Unwritten[1:]
	}
	current, err := session.Project.Show(ctx, taskID)
	if err != nil {
		return result, disposeStopped(result, err)
	}
	if current.Revision != result.CardRevision {
		return result, disposeStopped(result, command.Coded("board.transaction_conflict", errors.New(config.Text("board.transaction_conflict", taskID))))
	}
	return result, nil
}

func submitDisposition(ctx context.Context, session *remote.Session, record board.ReviewDisposition, revision uint64) (written bool, err error) {
	send := func() error {
		_, err := sendEvidenceAction(ctx, session, "disposition", map[string]any{"disposition": record, "expected_revision": revision}, []string{record.TaskID})
		return err
	}
	refused := send()
	if refused == nil {
		return true, nil
	}
	last, found, err := remote.RefusedPredecessor(ctx, session.Project, record, refused)
	if err != nil {
		return false, err
	}
	if !found {
		return false, refused
	}
	if reflect.DeepEqual(judgmentOf(last), judgmentOf(record)) {
		return false, nil
	}
	record.PreviousRecordID = last.RecordID
	return true, send()
}

func draftDispositions(items []*disposeItem, problems []string, run board.ReviewRun, taskID, author string, revision uint64, assignment board.ReviewAssignment, ledger remote.ReviewRunLedger) ([]*board.ReviewDisposition, error) {
	findings := ledger.Findings.Items()
	seen := map[string]bool{}
	var records []*board.ReviewDisposition
	for i, item := range items {
		if item == nil {
			continue
		}
		var finding board.ReviewFinding
		if at := slices.IndexFunc(findings, func(f board.ReviewFinding) bool { return f.ID == item.FindingID }); at >= 0 {
			finding = findings[at]
		} else {
			problems = append(problems, config.Text("review.dispose_unknown_finding", i, item.FindingID, run.RunID))
		}
		if seen[item.FindingID] {
			problems = append(problems, config.Text("review.dispose_duplicate_finding", i, item.FindingID))
		}
		seen[item.FindingID] = true
		latest, count := ledger.Latest(item.FindingID, taskID)
		previous := latest.RecordID
		if ledger.TailUnknown {
			previous = ""
		} else if count > 0 && reflect.DeepEqual(*item, judgmentOf(latest)) {
			records = append(records, nil)
			continue
		}
		record := board.ReviewDisposition{
			SubmittedRevision: revision,
			RecordID:          remote.DispositionRecordID(run.RunID, item.FindingID, taskID, count+1),
			PreviousRecordID:  previous, RunID: run.RunID, FindingID: item.FindingID, BatchID: run.BatchID, TaskID: taskID,
			Author: author, ReportHash: run.Hashes["report.md"], Original: finding.Text,
			Status: item.Status, Ground: item.Ground, Basis: item.Basis, FixCommit: item.FixCommit,
			Mechanical: item.Mechanical, Verification: item.Verification, Waiver: item.Waiver,
		}
		invalid := board.DispositionDraftProblems(record, run, finding, assignment, previous)
		for _, err := range invalid {
			problems = append(problems, config.Text("review.dispose_invalid_item", i, item.FindingID, err.Error()))
		}
		if len(problems) > 0 {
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

func readDisposeItems(path string) (items []*disposeItem, problems []string, err error) {
	var raw []json.RawMessage
	if err := readArchiveJSON(path, &raw); err != nil {
		return nil, nil, err
	}
	if raw == nil {
		return nil, nil, newGate(2, "review.dispose_not_array")
	}
	for i, data := range raw {
		var id struct {
			FindingID any `json:"finding_id"`
		}
		_ = json.Unmarshal(data, &id)
		name, _ := id.FindingID.(string)
		item := new(disposeItem)
		object := decodeFields(data, reflect.ValueOf(item).Elem(), "", func(field, reason string) {
			problems = append(problems, config.Text("review.dispose_invalid_field", i, name, field, reason))
		})
		if !object {
			item = nil
		}
		items = append(items, item)
	}
	return items, problems, nil
}

func decodeFields(data json.RawMessage, target reflect.Value, prefix string, report func(field, reason string)) bool {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		report(cmp.Or(strings.TrimSuffix(prefix, "."), "-"), config.Text("review.dispose_not_object"))
		return false
	}
	for i := range target.NumField() {
		name, _, _ := strings.Cut(target.Type().Field(i).Tag.Get("json"), ",")
		value, present := fields[name]
		delete(fields, name)
		if !present || string(value) == "null" {
			continue
		}
		field := target.Field(i)
		if field.Kind() == reflect.Pointer {
			field.Set(reflect.New(field.Type().Elem()))
			decodeFields(value, field.Elem(), prefix+name+".", report)
			continue
		}
		if err := json.Unmarshal(value, field.Addr().Interface()); err != nil {
			report(prefix+name, config.Text("review.dispose_not_string"))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		report(prefix+name, config.Text("review.dispose_unknown_field"))
	}
	return true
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
