package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

const DisposeAssignmentBasis = "single-card batch"

var reviewIDWord = regexp.MustCompile(`[a-z0-9][a-z0-9-]*`)

type ReviewRunLedger struct {
	Findings   board.ReviewFindings
	Pending    bool
	Assignment *board.ReviewAssignment
	Records    []board.ReviewDisposition
	Unverified bool
}

func (l ReviewRunLedger) Latest(findingID, taskID string) (record board.ReviewDisposition, count int) {
	for _, d := range l.Records {
		if d.FindingID == findingID && d.TaskID == taskID {
			record = d
			count++
		}
	}
	return record, count
}

func (l ReviewRunLedger) Undisposed(taskID string) []string {
	var ids []string
	for _, item := range l.Findings.Items() {
		if _, count := l.Latest(item.ID, taskID); count == 0 {
			ids = append(ids, item.ID)
		}
	}
	return ids
}

func DispositionRecordID(runID, findingID, taskID string, position int) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{runID, findingID, taskID, strconv.Itoa(position)}, "\n")))
	return "dispose-" + hex.EncodeToString(sum[:])[:32]
}

func ReadReviewRunLedger(ctx context.Context, project ProjectService, taskID string, run board.ReviewRun) (ReviewRunLedger, error) {
	var ledger ReviewRunLedger
	raw, err := project.ReviewBatchView(ctx, run.BatchID)
	if err == nil {
		var view board.ReviewBatchView
		if err := json.Unmarshal(raw, &view); err != nil {
			return ledger, err
		}
		at := slices.IndexFunc(view.Runs, func(rv board.ReviewRunView) bool { return rv.Run.RunID == run.RunID })
		if at >= 0 {
			rv := view.Runs[at]
			ledger.Pending, ledger.Assignment, ledger.Records = rv.FindingsStatus == "pending", rv.Assignment, rv.Records
			if rv.Findings != nil {
				ledger.Findings = *rv.Findings
			}
			return ledger, nil
		}
	} else if !api.IsCode(err, api.CodeBoardRejected) {
		return ledger, err
	}
	return readCardRunLedger(ctx, project, taskID, run)
}

func readCardRunLedger(ctx context.Context, project ProjectService, taskID string, run board.ReviewRun) (ReviewRunLedger, error) {
	var ledger ReviewRunLedger
	prefix := "reviews/" + run.RunID + "/"
	var interpretation board.ReviewInterpretation
	interpreted, err := readCardJSON(ctx, project, taskID, prefix+"interpretation.json", &interpretation)
	if err != nil {
		return ledger, err
	}
	if interpreted {
		ledger.Findings = interpretation.Findings
	} else {
		report, err := project.Document(ctx, taskID, prefix+"report.md")
		if err != nil {
			return ledger, err
		}
		if ledger.Findings, err = board.ParseReviewFindings([]byte(report.Text)); err != nil {
			ledger.Pending = true
			return ledger, nil
		}
	}
	var assignment board.ReviewAssignment
	assigned, err := readCardJSON(ctx, project, taskID, prefix+"assignment.json", &assignment)
	if err != nil || !assigned {
		return ledger, err
	}
	ledger.Assignment = &assignment
	for _, item := range ledger.Findings.Items() {
		for position := 1; ; position++ {
			var record board.ReviewDisposition
			found, err := readCardJSON(ctx, project, taskID, prefix+"dispositions/"+DispositionRecordID(run.RunID, item.ID, taskID, position)+".json", &record)
			if err != nil {
				return ledger, err
			}
			if !found {
				break
			}
			ledger.Records = append(ledger.Records, record)
		}
		if _, count := ledger.Latest(item.ID, taskID); count == 0 && assignment.Basis != DisposeAssignmentBasis {
			ledger.Unverified = true
		}
	}
	return ledger, nil
}

func RefusedPredecessor(ctx context.Context, project ProjectService, refused board.ReviewDisposition, cause error) (last board.ReviewDisposition, found bool, err error) {
	_, detail, matched := strings.Cut(cause.Error(), "disposition predecessor CAS conflict")
	if !matched {
		return last, false, nil
	}
	tried := map[string]bool{refused.PreviousRecordID: true, refused.RecordID: true}
	for _, id := range reviewIDWord.FindAllString(detail, -1) {
		if tried[id] {
			continue
		}
		tried[id] = true
		var record board.ReviewDisposition
		found, err := readCardJSON(ctx, project, refused.TaskID, "reviews/"+refused.RunID+"/dispositions/"+id+".json", &record)
		if err != nil {
			return last, false, err
		}
		if found && record.FindingID == refused.FindingID && record.TaskID == refused.TaskID {
			return record, true, nil
		}
	}
	return last, false, nil
}

func CardBatchView(ctx context.Context, project ProjectService, task api.Task, batchID string) (view board.ReviewBatchView, undisposed bool, err error) {
	indexes, err := board.ParseReviewIndexes(task.Text)
	if err != nil {
		return view, false, err
	}
	raw, err := project.ReviewResource(ctx, "batches", batchID)
	if err != nil {
		return view, false, err
	}
	if err := json.Unmarshal(raw, &view.Batch); err != nil {
		return view, false, err
	}
	continued := map[string]bool{}
	for _, index := range indexes {
		continued[index.PreviousRunID] = true
	}
	for _, index := range indexes {
		if index.BatchID != batchID {
			continue
		}
		raw, err := project.ReviewResource(ctx, "runs", index.RunID)
		if err != nil {
			return view, false, err
		}
		var rv board.ReviewRunView
		if err := json.Unmarshal(raw, &rv.Run); err != nil {
			return view, false, err
		}
		if rv.Run.ExecutionStatus == "ok" && !continued[index.RunID] {
			ledger, err := readCardRunLedger(ctx, project, task.TaskID, rv.Run)
			if err != nil {
				return view, false, err
			}
			rv.Assignment, rv.Records = ledger.Assignment, ledger.Records
			if !ledger.Unverified {
				rv.Findings = &ledger.Findings
			}
			if ledger.Pending {
				rv.FindingsStatus = "pending"
			}
			undisposed = undisposed || !ledger.Unverified && (ledger.Pending || ledger.Assignment == nil || len(ledger.Undisposed(task.TaskID)) > 0)
		}
		view.Runs = append(view.Runs, rv)
	}
	return view, undisposed, nil
}

func readCardJSON(ctx context.Context, project ProjectService, taskID, path string, value any) (bool, error) {
	document, err := project.Document(ctx, taskID, path)
	if api.IsCode(err, api.CodeNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(document.Text), value)
}
