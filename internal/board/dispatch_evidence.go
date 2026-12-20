package board

type DispatchAuthorReference struct {
	Finding  FindingRef        `json:"finding"`
	RecordID string            `json:"record_id"`
	Author   string            `json:"author"`
	Artifact ArtifactReference `json:"artifact"`
}

type DispatchFindingReference struct {
	FindingRef
	PreviousRunID string `json:"previous_run_id,omitempty"`

	Section string `json:"section,omitempty"`
}

type DispatchFixBinding struct {
	BatchID  string                     `json:"batch_id"`
	Findings []DispatchFindingReference `json:"findings"`
	Authors  []DispatchAuthorReference  `json:"authors,omitempty"`
}

type DispatchEvidence struct {
	Fix    *DispatchFixBinding    `json:"fix,omitempty"`
	WrapUp *DispatchWrapUpBinding `json:"wrap_up,omitempty"`
}

func dispatchEvidenceError(detail string) error {
	return kanbanError("board.dispatch_evidence_invalid", detail)
}
