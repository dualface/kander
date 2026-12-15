package board

import (
	"slices"
	"strings"
	"time"
)

type CompactionCondition int

const (
	CompactionRunFinal     CompactionCondition = 1
	CompactionPublished    CompactionCondition = 2
	CompactionBatchClosed  CompactionCondition = 3
	CompactionMembersFinal CompactionCondition = 4
	CompactionGroupSettled CompactionCondition = 5
	CompactionRetention    CompactionCondition = 6
	CompactionRunLock      CompactionCondition = 7
	CompactionSuccessor    CompactionCondition = 8
	CompactionRemoval      CompactionCondition = 9
)

var compactedNames = []string{"evidence.txt", "error.log", "prompt.txt", "output.raw", "stdout.log", "review-context.md", "task-context.md", "review-contract.md"}

const (
	compactedInputs    = "inputs"
	compactedStaging   = "staging"
	compactedOriginals = "originals"
	compactedCardPre   = "card:"
	compactedTree      = "*"
)

type CompactionOptions struct {
	OlderThan     time.Duration
	Now           time.Time
	DryRun        bool
	KanderVersion string
	NoWait        bool
}

type CompactedRun struct {
	RunID string
	Files int
	Bytes int64
}

type SkippedRun struct {
	RunID      string
	Conditions []CompactionCondition
	Reason     string
}

type CompactionReport struct {
	Runs     []CompactedRun
	Skipped  []SkippedRun
	Files    int
	Bytes    int64
	Warnings []string
	Err      error
}

type compactionReceipt struct {
	Schema        int             `json:"schema"`
	RunID         string          `json:"run_id"`
	TaskIDs       []string        `json:"task_ids"`
	Files         []compactedFile `json:"files"`
	CompactedAt   string          `json:"compacted_at"`
	KanderVersion string          `json:"kander_version"`
}

type compactedFile struct {
	Location string `json:"location"`
	Name     string `json:"name"`
	Bytes    int64  `json:"bytes"`
}

func compactionReceiptName(runID string) string { return "compactions/" + runID + ".json" }

func (r compactionReceipt) covers(location, name string) bool {
	return slices.ContainsFunc(r.Files, func(f compactedFile) bool {
		return f.Location == location && (f.Name == name || f.Name == compactedTree)
	})
}

func invalidCompactionReceipt(runID string) error {
	return reviewError(runID + ": invalid compaction receipt")
}

func validCompactedFile(f compactedFile) bool {
	if f.Bytes < 0 {
		return false
	}
	switch f.Location {
	case compactedInputs, compactedStaging:
		return f.Name == compactedTree
	case compactedOriginals:
		return slices.Contains(compactedNames, f.Name)
	}
	task, ok := strings.CutPrefix(f.Location, compactedCardPre)
	return ok && taskIDRe.MatchString(task) && slices.Contains(compactedNames, f.Name)
}

func compactedError(runID, name string) error {
	return kanbanError("board.review_compacted", runID, name)
}

func compactedRunError(runID string) error {
	return kanbanError("board.review_run_compacted", runID)
}

func addCompactedRun(report *CompactionReport, r CompactedRun) {
	report.Runs = append(report.Runs, r)
	report.Files += r.Files
	report.Bytes += r.Bytes
}
