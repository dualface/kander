package board

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/reviewfindings"
)

const FindingsSchemaReceiver = 2

var errInterpretationPending = errors.New("review interpretation pending")

type ReviewReportQuote struct {
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Quote     string `json:"quote"`
}

type ReviewInterpretation struct {
	RunID      string                  `json:"run_id"`
	ReportHash string                  `json:"report_hash"`
	Author     string                  `json:"author"`
	Basis      string                  `json:"basis"`
	Complete   bool                    `json:"complete"`
	Findings   ReviewFindings          `json:"findings"`
	Locations  []LegacyFindingLocation `json:"locations"`
	NoFindings *ReviewReportQuote      `json:"no_findings,omitempty"`
	RecordedAt string                  `json:"recorded_at,omitempty"`
}

func interpretationName(runID string) string { return "runs/" + runID + "/interpretation.json" }
func interpretationPath(runID string) string { return "reviews/" + runID + "/interpretation.json" }

func validateInterpretation(m ReviewInterpretation, run ReviewRun, report []byte) error {
	if run.FindingsSchema != FindingsSchemaReceiver || m.RunID != run.RunID || m.ReportHash != ReviewDigest(report) || !m.Complete || strings.TrimSpace(m.Author) == "" || strings.TrimSpace(m.Basis) == "" {
		return reviewError("interpretation provenance/completeness")
	}
	if strings.TrimSpace(string(report)) == "" {
		return reviewError("interpretation requires a nonempty original report")
	}
	if err := validateFindings(m.Findings); err != nil {
		return err
	}
	lines := strings.Split(strings.ReplaceAll(string(report), "\r\n", "\n"), "\n")
	validQuote := func(start, end int, quote string) bool {
		return start >= 1 && end >= start && end <= len(lines) && strings.TrimSpace(quote) != "" && quote == strings.Join(lines[start-1:end], "\n")
	}
	items := m.Findings.all()
	if len(items) == 0 {
		if len(m.Locations) != 0 || m.NoFindings == nil || !validQuote(m.NoFindings.StartLine, m.NoFindings.EndLine, m.NoFindings.Quote) {
			return reviewError("zero findings require an explicit original no-findings statement and basis")
		}
		return nil
	}
	if m.NoFindings != nil || len(m.Locations) != len(items) {
		return reviewError("interpretation must cite every finding and cannot assert zero findings")
	}
	seen := map[string]bool{}
	for _, location := range m.Locations {
		if seen[location.FindingID] || !validQuote(location.StartLine, location.EndLine, location.Quote) {
			return reviewError("interpretation original location")
		}
		seen[location.FindingID] = true
	}
	for _, item := range items {
		if !seen[item.ID] {
			return reviewError("interpretation missing finding location: " + item.ID)
		}
	}
	return nil
}

func readInterpretation(tx *Transaction, run ReviewRun, report []byte) (ReviewInterpretation, bool, error) {
	var m ReviewInterpretation
	exists, err := readReviewJSON(tx, interpretationName(run.RunID), &m)
	if err != nil {
		return m, exists, err
	}
	if exists {
		if err = validateInterpretation(m, run, report); err != nil {
			return m, true, err
		}
		if _, err = time.Parse(time.RFC3339Nano, m.RecordedAt); err != nil {
			return m, true, reviewError("interpretation timestamp")
		}
	}
	targets, err := reviewCopyTargets(tx, run.TaskIDs)
	if err != nil {
		return m, exists, err
	}
	for _, id := range targets {
		text, err := tx.Read(id, interpretationPath(run.RunID))
		if !exists && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return m, exists, err
		}
		if !exists || text != reviewJSON(m) {
			return m, exists, reviewError("interpretation copy mismatch")
		}
	}
	return m, exists, nil
}

func InterpretReviewWithTransaction(root string, m ReviewInterpretation, extensions ...TransactionExtension) error {
	return interpretReviewWithRunner(fileTxRunner(root), m, extensions...)
}

func interpretReviewWithRunner(runFn txRunner, m ReviewInterpretation, extensions ...TransactionExtension) error {
	run, err := runFn.ReadReviewRun(m.RunID)
	if err != nil {
		return err
	}
	return runFn(nil, reviewScope(run.TaskIDs, false), func(tx *Transaction) error {
		run, err := reviewRunForConsumption(tx, m.RunID)
		if err != nil {
			return err
		}
		report, ok, err := tx.ReadGroup(reviewControlGroup, "runs/"+run.RunID+"/originals/report.md")
		if err != nil {
			return err
		}
		if !ok || ReviewDigest(report) != run.Hashes["report.md"] {
			return reviewError("missing report original")
		}
		if err = validateInterpretation(m, run, report); err != nil {
			return err
		}
		old, exists, err := readInterpretation(tx, run, report)
		if err != nil {
			return err
		}
		facts, _, _ := reportFindingsFacts(report)
		facts.interp = exists
		if exists {

			m.RecordedAt = old.RecordedAt
			st := projectReviewFindings(run, facts)
			if _, ok := stepFindings(st, reviewfindings.Interpret{Valid: true, Same: reflect.DeepEqual(old, m), Lineage: true}); !ok {
				return reviewError("immutable interpretation conflict")
			}
			lineage := validateFindingLineage(tx, run, m.Findings)
			if _, ok := stepFindings(st, reviewfindings.Interpret{Valid: true, Same: true, Lineage: lineage == nil}); !ok {
				return firstError(lineage, reviewError("interpretation replay refused"))
			}
			return nil
		}
		if _, err = reviewRunForMutation(tx, m.RunID); err != nil {
			return err
		}
		st := projectReviewFindings(run, facts)
		if !reviewfindings.InterpWritable(st, findingsParams) {
			return reviewError("structured findings already available; interpretation cannot replace them")
		}
		lineage := validateFindingLineage(tx, run, m.Findings)
		if _, ok := stepFindings(st, reviewfindings.Interpret{Valid: true, Same: true, Lineage: lineage == nil}); !ok {
			return firstError(lineage, reviewError("interpretation refused"))
		}
		m.RecordedAt = time.Now().UTC().Format(time.RFC3339Nano)
		targets, err := reviewCopyTargets(tx, run.TaskIDs)
		if err != nil {
			return err
		}
		for _, id := range targets {
			if err = tx.Put(id, interpretationPath(run.RunID), reviewJSON(m)); err != nil {
				return err
			}
		}
		return tx.PutGroup(reviewControlGroup, interpretationName(run.RunID), reviewJSON(m))
	}, extensions...)
}

func ReviewNeedsInterpretation(root, runID string) (pending bool, err error) {
	return reviewNeedsInterpretationWithRunner(fileTxRunner(root), runID)
}

func reviewNeedsInterpretationWithRunner(runFn txRunner, runID string) (pending bool, err error) {
	run, err := runFn.ReadReviewRun(runID)
	if err != nil || run.FindingsSchema != FindingsSchemaReceiver || run.ExecutionStatus != "ok" {
		return false, err
	}
	err = runFn(nil, reviewScope(run.TaskIDs, true), func(tx *Transaction) error {
		if err := verifyPublishedReview(tx, run); err != nil {
			return err
		}
		v, err := loadReviewFindings(tx, run)
		if err != nil {
			return fmt.Errorf("%s: %w", run.RunID, err)
		}
		pending = reviewfindings.Pending(v.state, findingsParams)
		return nil
	})
	return
}
