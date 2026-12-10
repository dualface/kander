package board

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
}

func validateDeliveryStats(stats ReviewDeliveryStats, rangeBase string, b ReviewPlanBatch) error {
	prefix := "delivery_stats of batch " + b.BatchID + ": "
	if !ReviewNeedsGit(b) {
		return reviewError(prefix + "non-Git batch cannot carry delivery_stats")
	}
	if stats.Schema != 1 {
		return reviewError(prefix + "schema must be 1")
	}
	if !validCommit(stats.Base) || !validCommit(stats.Target) {
		return reviewError(prefix + "base and target must be full commit SHAs")
	}
	if stats.Base != rangeBase {
		return reviewError(prefix + "base must match the first batch base of the plan")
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
