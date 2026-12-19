package web

import (
	"context"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
)

type ClaimInfo struct {
	Status     string `json:"status"`
	ClientID   string `json:"client_id"`
	Host       string `json:"host"`
	Owner      string `json:"owner"`
	Generation uint64 `json:"generation"`
	ExpiresAt  string `json:"expires_at,omitempty"`
}

type AgentStatus struct {
	Class        string `json:"class"`
	Status       string `json:"status"`
	RuntimeState string `json:"runtime_state"`
	Reason       string `json:"reason"`
	ObservedAt   string `json:"observed_at,omitempty"`
	Valid        bool   `json:"valid"`
}

type Card struct {
	Flow           *api.TaskFlow `json:"flow,omitempty"`
	HandoffReport  string        `json:"handoff_report,omitempty"`
	TaskID         string        `json:"task_id"`
	Title          string        `json:"title"`
	State          string        `json:"state"`
	Revision       uint64        `json:"revision"`
	Kind           string        `json:"kind"`
	Type           string        `json:"type"`
	Difficulty     string        `json:"difficulty,omitempty"`
	Risk           string        `json:"risk,omitempty"`
	Scale          string        `json:"scale,omitempty"`
	TaskGroup      string        `json:"task_group"`
	Owner          string        `json:"owner"`
	Submitter      string        `json:"submitter"`
	Assignee       string        `json:"assignee"`
	Request        bool          `json:"request"`
	DecisionMode   string        `json:"decision_mode"`
	CreatedAt      string        `json:"created_at"`
	StartedAt      string        `json:"started_at"`
	CompletedAt    string        `json:"completed_at"`
	Time           string        `json:"time"`
	Result         string        `json:"result"`
	ExecutionLabel string        `json:"execution_label"`
	Claim          *ClaimInfo    `json:"claim,omitempty"`
	AgentStatus    *AgentStatus  `json:"agent_status,omitempty"`
	Local          bool          `json:"local"`
}

type BoardResponse struct {
	Project         string   `json:"project"`
	Cursor          string   `json:"cursor"`
	ObservedAt      string   `json:"observed_at"`
	Warnings        []string `json:"warnings,omitempty"`
	Query           string   `json:"query,omitempty"`
	IncludeArchived bool     `json:"include_archived"`
	Tasks           []Card   `json:"tasks"`
	TrashCount      int      `json:"trash_count"`
	ArchivedCount   int      `json:"archived_count"`
}

func archivedState(state string) bool { return state == "archived" || state == "trash" }

func classOfReport(status, runtimeState string) string {
	switch status {
	case liveness.Stopped:
		return "lost"
	case liveness.Alive:
		switch runtimeState {
		case "working":
			return "working"
		case "blocked":
			return "blocked"
		case "idle", "done":
			return "waiting"
		case liveness.RuntimeUnreported:
			return "unreported"
		}
	}
	return "unknown"
}

func plainLine(text string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, text)
	return strings.Join(strings.Fields(cleaned), " ")
}

func agentObservable(item api.TaskSummary) bool {
	if item.State != "working" && item.State != "review" {
		return false
	}
	backend, _, ok := terminal.ParseWindow(item.Window)
	return ok && backend.Capabilities().AgentIdentity
}

func cardOf(item api.TaskSummary, local bool, observedAt time.Time, now time.Time) Card {
	card := Card{Flow: item.Flow,
		TaskID: item.TaskID, Title: item.Title, State: item.State, Revision: item.Revision, Kind: item.Kind, Type: item.Type,
		Difficulty: item.Difficulty, Risk: item.Risk, Scale: item.Scale, TaskGroup: item.TaskGroup, Owner: item.Owner,
		Submitter: item.Submitter, Assignee: item.Assignee, Request: item.Request, DecisionMode: string(item.DecisionMode),
		CreatedAt: item.CreatedAt, StartedAt: item.StartedAt, CompletedAt: item.CompletedAt, Time: item.Time, Result: item.Result,
		Local: local,
	}
	owner := item.Owner
	if item.Claim != nil {
		if owner == "" {
			owner = item.Claim.Owner
		}
		card.Claim = &ClaimInfo{
			Status: item.Claim.Status, ClientID: item.Claim.ClientID, Host: remote.ClientHost(item.Claim.ClientID),
			Owner: item.Claim.Owner, Generation: item.Claim.Generation,
		}
		if !item.Claim.ExpiresAt.IsZero() {
			card.Claim.ExpiresAt = item.Claim.ExpiresAt.Format(time.RFC3339)
		}
		if owner != "" {
			card.ExecutionLabel = remote.ExecutionLabel(owner, item.Claim.ClientID, item.Claim.Status)
		}
		if item.State == "working" || item.State == "review" {
			card.AgentStatus = claimStatus(item.Claim, observedAt, now)
		}
	}
	if card.ExecutionLabel == "" {
		card.ExecutionLabel = owner
	}
	return card
}

func claimStatus(claim *api.ClaimView, observedAt, now time.Time) *AgentStatus {
	if claim.Observation == nil && claim.Status != api.ClaimLost && claim.Status != api.ClaimLapsed {
		return nil
	}
	agent := remote.ClaimAgent(claim, observedAt, now)
	class := classOfReport(agent.Status, agent.RuntimeState)
	if claim.Status == api.ClaimLost {
		class = "lost"
	}
	return &AgentStatus{Class: class, Status: agent.Status, RuntimeState: agent.RuntimeState, Reason: plainLine(agent.Reason), ObservedAt: agent.ObservedAt, Valid: agent.Valid}
}

func (s *server) buildBoard(ctx context.Context, reader ReadOnlyProject, isLocal, includeArchived bool, query string) (BoardResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	list, err := reader.List(ctx, query)
	if err != nil {
		return BoardResponse{}, err
	}
	now := s.now()
	response := BoardResponse{
		Project: reader.Info().Name, Cursor: list.Cursor, ObservedAt: list.ObservedAt.Format(time.RFC3339),
		Warnings: list.Warnings, Query: query, IncludeArchived: includeArchived, Tasks: []Card{},
	}
	var inputs []liveness.AgentStatusInput
	var indexes []int
	for _, item := range list.Tasks {
		if archivedState(item.State) {
			if item.State == "archived" {
				response.ArchivedCount++
			} else {
				response.TrashCount++
			}
			if !includeArchived {
				continue
			}
		}
		local := isLocal && item.Claim != nil && s.backend.SceneIsLocal(item.TaskID, item.Claim, item.Window, item.Session)
		card := cardOf(item, local, list.ObservedAt, now)
		if isLocal && local && agentObservable(item) && (card.Claim == nil || card.Claim.Status != api.ClaimLost) {
			inputs = append(inputs, liveness.AgentStatusInput{TaskID: item.TaskID, Session: item.Session, Window: item.Window})
			indexes = append(indexes, len(response.Tasks))
		}
		response.Tasks = append(response.Tasks, card)
	}
	if isLocal && len(inputs) > 0 {
		observeCtx, observeCancel := context.WithTimeout(ctx, observeTimeout)
		reports := s.backend.ObserveAgents(observeCtx, inputs)
		observeCancel()
		for position, index := range indexes {
			if position >= len(reports) {
				break
			}
			report := reports[position]
			response.Tasks[index].AgentStatus = &AgentStatus{
				Class: classOfReport(report.Status, report.RuntimeState), Status: report.Status, RuntimeState: report.RuntimeState,
				Reason: plainLine(report.Detail), ObservedAt: report.ObservedAt.Format(time.RFC3339), Valid: report.ObservationValid,
			}
		}
	}
	return response, nil
}

func boardActions(task api.Task, local bool, window string, problem error) []string {
	if !local {
		window = ""
	}
	return board.AvailableTaskActions(task.State, window, problem != nil)
}
