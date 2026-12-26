package api

type EvidenceCleanup struct {
	HandoffGenerations map[string]uint64 `json:"handoff_generations,omitempty"`
	AwaitingDismissal  bool              `json:"awaiting_dismissal,omitzero"`
	Ready              bool              `json:"ready"`
	Tasks              []string          `json:"tasks,omitempty"`
	Terminated         []string          `json:"terminated,omitempty"`
	Sources            []EvidenceSource  `json:"sources,omitempty"`
}

type EvidenceSource struct {
	ExecutionID string `json:"execution_id"`
	Commit      string `json:"commit"`
}
