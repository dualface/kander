package board

import (
	"bytes"
	"encoding/json"
)

// ReviewDeliveryStats is the size of the delivery a review batch covers. The
// client measures it with Git when a plan or a plan extension creates the
// batch; the server checks its shape and stores it on the batch record only.
type ReviewDeliveryStats struct {
	Schema         int    `json:"schema"`
	Base           string `json:"base"`
	Target         string `json:"target"`
	ChangedFiles   uint64 `json:"changed_files"`
	MarkdownFiles  uint64 `json:"markdown_files"`
	GeneratedFiles uint64 `json:"generated_files"`
	CountedFiles   uint64 `json:"counted_files"`
	AddedLines     uint64 `json:"added_lines"`
	DeletedLines   uint64 `json:"deleted_lines"`
	missingKeys    bool
}

var deliveryStatsRequiredKeys = []string{
	"schema",
	"base",
	"target",
	"changed_files",
	"markdown_files",
	"generated_files",
	"counted_files",
	"added_lines",
	"deleted_lines",
}

// UnmarshalJSON enforces strict field decoding and records whether any of the
// nine required keys was omitted or null so validateDeliveryStats can reject
// incomplete objects with the batch ID.
func (s *ReviewDeliveryStats) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == nil {
		return nil
	}
	type alias ReviewDeliveryStats
	var decoded alias
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&decoded); err != nil {
		return err
	}
	*s = ReviewDeliveryStats(decoded)
	for _, key := range deliveryStatsRequiredKeys {
		val, ok := raw[key]
		if !ok || bytes.Equal(bytes.TrimSpace(val), []byte("null")) {
			s.missingKeys = true
			break
		}
	}
	return nil
}

// ValidatePlanDeliveryStats checks the delivery_stats shape of every batch in p
// before receipt lookup or board writes.
func ValidatePlanDeliveryStats(p ReviewPlan) error {
	if len(p.Batches) == 0 {
		return nil
	}
	rangeBase := p.Batches[0].Base
	for _, b := range p.Batches {
		if b.DeliveryStats != nil {
			if err := validateDeliveryStats(*b.DeliveryStats, rangeBase, b); err != nil {
				return err
			}
		}
	}
	return nil
}

// ValidateBatchDeliveryStatsShape checks the batch-local delivery_stats shape
// (all rules except the plan's first-batch base, which appendPlanBatch checks
// once the plan is read) before receipt lookup or board writes.
func ValidateBatchDeliveryStatsShape(b ReviewPlanBatch) error {
	if b.DeliveryStats == nil {
		return nil
	}
	return validateDeliveryStatsShape(*b.DeliveryStats, b)
}

func validateDeliveryStatsShape(stats ReviewDeliveryStats, b ReviewPlanBatch) error {
	prefix := "delivery_stats of batch " + b.BatchID + ": "
	if !ReviewNeedsGit(b) {
		return reviewError(prefix + "non-Git batch cannot carry delivery_stats")
	}
	if stats.missingKeys {
		return reviewError(prefix + "must contain all nine fields")
	}
	if stats.Schema != 1 {
		return reviewError(prefix + "schema must be 1")
	}
	if !validCommit(stats.Base) || !validCommit(stats.Target) {
		return reviewError(prefix + "base and target must be full commit SHAs")
	}
	if stats.Target != b.TargetCommit {
		return reviewError(prefix + "target must match the batch target_commit")
	}
	if stats.MarkdownFiles > stats.ChangedFiles ||
		stats.GeneratedFiles > stats.ChangedFiles-stats.MarkdownFiles ||
		stats.CountedFiles != stats.ChangedFiles-stats.MarkdownFiles-stats.GeneratedFiles {
		return reviewError(prefix + "changed_files must equal markdown_files + generated_files + counted_files")
	}
	return nil
}

func validateDeliveryStats(stats ReviewDeliveryStats, rangeBase string, b ReviewPlanBatch) error {
	if err := validateDeliveryStatsShape(stats, b); err != nil {
		return err
	}
	if stats.Base != rangeBase {
		return reviewError("delivery_stats of batch " + b.BatchID + ": base must match the first batch base of the plan")
	}
	return nil
}
