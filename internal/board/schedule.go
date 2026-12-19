package board

import "time"

const (
	ScheduleWaiting   = "waiting"
	ScheduleReady     = "ready"
	ScheduleStarting  = "starting"
	ScheduleConfirmed = "confirmed"
	ScheduleRetry     = "retry"
	ScheduleBlocked   = "blocked"
)

type ScheduledStart struct {
	State       string    `json:"state"`
	Reason      string    `json:"reason,omitempty"`
	Revision    uint64    `json:"revision"`
	Attempt     int       `json:"attempt"`
	OrderID     string    `json:"order_id,omitempty"`
	ExecutionID string    `json:"execution_id,omitempty"`
	Generation  uint64    `json:"generation,omitzero"`
	RetryAt     time.Time `json:"retry_at,omitzero"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (r *ReadTx) ScheduleDependencies(task string) ([]string, error) {
	view, err := r.BoardView()
	if err != nil {
		return nil, err
	}
	deps, err := ValidateTaskDependencyGraph(view, task, view.documents)
	if err != nil {
		return nil, err
	}
	outgoing, incoming, err := r.AllHandoffEdges()
	if err != nil {
		return nil, err
	}
	for _, id := range deps.ExpandedTaskIDs {
		if outgoing[id] != "" {
			return nil, kanbanError("board.handoff_prerequisite_not_tail", task, id)
		}
	}
	return deps.ExpandedTaskIDs, checkCombinedWaitCycles(view, outgoing, incoming, []string{task})
}
