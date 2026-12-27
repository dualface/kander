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

type ScheduleGraph struct {
	r           *ReadTx
	loaded      bool
	loadErr     error
	view        Board
	outgoing    map[string]string
	incoming    map[string][]string
	resolveRaw  dependencyLookup
	resolveWait dependencyLookup
	waitEdges   map[string][]string
}

func (r *ReadTx) NewScheduleGraph() *ScheduleGraph {
	return &ScheduleGraph{r: r}
}

func (g *ScheduleGraph) ensureLoaded() error {
	if g.loaded {
		return g.loadErr
	}
	g.loaded = true
	view, err := g.r.BoardView()
	if err != nil {
		g.loadErr = err
		return err
	}
	outgoing, incoming, err := g.r.AllHandoffEdges()
	if err != nil {
		g.loadErr = err
		return err
	}
	resolveRaw := cachedRawDependencies(view, view.documents)
	resolveWait := func(id string) (TaskDependencies, error) {
		if _, err := view.Document(id); err != nil {
			return TaskDependencies{}, err
		}
		return resolveRaw(id)
	}
	g.view = view
	g.outgoing = outgoing
	g.incoming = incoming
	g.resolveRaw = resolveRaw
	g.resolveWait = resolveWait
	return nil
}

func (g *ScheduleGraph) combinedWaitEdges() map[string][]string {
	if g.waitEdges == nil {
		g.waitEdges = buildCombinedWaitEdges(g.view, g.outgoing, g.incoming, g.resolveWait)
	}
	return g.waitEdges
}

func (g *ScheduleGraph) ScheduleDependencies(task string) ([]string, error) {
	if err := g.ensureLoaded(); err != nil {
		return nil, err
	}
	deps, err := validateTaskDependencyGraphWith(g.view, task, g.resolveRaw)
	if err != nil {
		return nil, err
	}
	for _, id := range deps.ExpandedTaskIDs {
		if g.outgoing[id] != "" {
			return nil, kanbanError("board.handoff_prerequisite_not_tail", task, id)
		}
	}
	return deps.ExpandedTaskIDs, checkCombinedWaitCyclesWithEdges(g.combinedWaitEdges(), []string{task})
}

func (r *ReadTx) ScheduleDependencies(task string) ([]string, error) {
	return r.NewScheduleGraph().ScheduleDependencies(task)
}
