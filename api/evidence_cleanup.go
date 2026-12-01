package api

// EvidenceCleanup names the Git evidence a finished card or task group no
// longer needs. Ready is false while a reader may still need the evidence:
// the card is not terminal (done, archived or trash), or the task group is not
// settled (a member is not terminal, or a completed wrap-up has no Git record).
// A client reads the refs from it and deletes only those it also lists on the
// common remote.
type EvidenceCleanup struct {
	Ready bool `json:"ready"`
	// Tasks are the done cards whose task evidence refs (DeliveryRef, every
	// generation) go.
	Tasks []string `json:"tasks,omitempty"`
	// Terminated lists archived and trash cards. Only kander gc deletes their
	// task evidence refs; completion cleanup after move done and reconcile
	// leaves them.
	Terminated []string `json:"terminated,omitempty"`
	// Sources are the integration executions whose IntegrationSourceRef goes,
	// including retired and failed attempts.
	Sources []EvidenceSource `json:"sources,omitempty"`
}

// EvidenceSource is one integration execution and the commit its source ref
// names.
type EvidenceSource struct {
	ExecutionID string `json:"execution_id"`
	Commit      string `json:"commit"`
}
