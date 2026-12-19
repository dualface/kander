package board

import "time"

type TaskFlow struct {
	Summary       string          `json:"summary,omitempty"`
	ReportCommand string          `json:"report_command,omitempty"`
	Members       []string        `json:"members,omitempty"`
	Role          HandoffRole     `json:"role"`
	Previous      string          `json:"previous,omitempty"`
	Next          string          `json:"next,omitempty"`
	Tail          string          `json:"tail,omitempty"`
	Outcome       string          `json:"outcome,omitempty"`
	Authorization string          `json:"authorization,omitempty"`
	Status        string          `json:"status,omitempty"`
	Host          string          `json:"host,omitempty"`
	Start         *ScheduledStart `json:"start,omitempty"`
	Finish        string          `json:"finish,omitempty"`
	Reason        string          `json:"reason,omitempty"`
	Action        string          `json:"action"`
}

type HandoffDismissal struct {
	TaskID      string `json:"task_id"`
	ExecutionID string `json:"execution_id"`
	Generation  uint64 `json:"generation"`
	Result      string `json:"result"`
}

func (d HandoffDismissal) Safe() bool {
	switch d.Result {
	case "exited", "no_session", "dismissed":
		return true
	}
	return false
}

type HandoffReport struct {
	Labels    map[string]string `json:"labels,omitempty"`
	Delivery  string            `json:"delivery,omitempty"`
	Body      string            `json:"body"`
	Language  string            `json:"language"`
	StartedAt time.Time         `json:"started_at"`
}

func (tx *Tx) PutHandoffReport(tail string, v HandoffReport) error {
	return tx.putGroupJSON(HandoffControlGroup, "reports/"+tail+".json", v)
}
func (r *ReadTx) HandoffReport(tail string) (HandoffReport, bool, error) {
	var v HandoffReport
	ok, err := r.readGroupJSON(HandoffControlGroup, "reports/"+tail+".json", &v)
	return v, ok, err
}

type HandoffFinish struct {
	Summary    string             `json:"summary,omitempty"`
	Revision   uint64             `json:"revision"`
	State      string             `json:"state"`
	Reason     string             `json:"reason,omitempty"`
	Dismissals []HandoffDismissal `json:"dismissals,omitempty"`
	Worktree   string             `json:"worktree,omitempty"`
	Branch     string             `json:"branch,omitempty"`
	Evidence   string             `json:"evidence,omitempty"`
	Report     string             `json:"report,omitempty"`
	UpdatedAt  time.Time          `json:"updated_at"`
}

func (r *ReadTx) HandoffFinish(tail string) (*HandoffFinish, error) {
	var v HandoffFinish
	ok, err := r.readGroupJSON(HandoffControlGroup, "finish/"+tail+".json", &v)
	if err != nil || !ok {
		return nil, err
	}
	return &v, nil
}

func (tx *Tx) PutHandoffFinish(tail string, v HandoffFinish) error {
	return tx.putGroupJSON(HandoffControlGroup, "finish/"+tail+".json", v)
}
