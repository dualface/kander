package board

import (
	"os"
	"time"
)

type TaskSummary struct {
	HandoffReport    string       `json:"handoff_report,omitempty"`
	Flow             *TaskFlow    `json:"flow,omitempty"`
	AgentObservation *ListAgent   `json:"agent_observation,omitempty"`
	ClaimStatus      string       `json:"claim_status,omitempty"`
	ClaimClientID    string       `json:"claim_client_id,omitempty"`
	Warnings         []string     `json:"warnings,omitempty"`
	TaskID           string       `json:"task_id"`
	Title            string       `json:"title"`
	State            string       `json:"state"`
	Kind             string       `json:"kind"`
	Difficulty       string       `json:"difficulty,omitempty"`
	Risk             string       `json:"risk,omitempty"`
	Scale            string       `json:"scale,omitempty"`
	Type             string       `json:"type"`
	TaskGroup        string       `json:"task_group"`
	HandoffTo        string       `json:"handoff_to,omitempty"`
	Owner            string       `json:"owner"`
	Submitter        string       `json:"submitter"`
	Request          bool         `json:"request"`
	Assignee         string       `json:"assignee"`
	DecisionMode     DecisionMode `json:"decision_mode"`
	CreatedAt        string       `json:"created_at"`
	StartedAt        string       `json:"started_at"`
	CompletedAt      string       `json:"completed_at"`
	Time             string       `json:"time"`
	Result           string       `json:"result"`
	Session          string       `json:"session,omitempty"`
	Window           string       `json:"window,omitempty"`
	Document         string       `json:"document,omitempty"`
}

type BoardView struct {
	Stale       bool          `json:"stale,omitzero"`
	Cursor      string        `json:"cursor,omitempty"`
	Warnings    []string      `json:"warnings,omitempty"`
	GeneratedAt string        `json:"generated_at"`
	Root        string        `json:"root"`
	Tasks       []TaskSummary `json:"tasks"`
}

func TaskDisplayTime(entry Entry, text string) string {
	switch entry.State {
	case "working", "handed_off", "review":
		if value := MetadataFrom(text, FieldStartedAt); value != "" {
			return value
		}
		return "-"
	case "done":
		if value := MetadataFrom(text, FieldFinishedAt); value != "" {
			return value
		}
		if info, err := os.Stat(entry.Document); err == nil {
			return time.Unix(info.ModTime().Unix(), 0).Format("2006-01-02 15:04")
		}
		return "-"
	}
	if value := MetadataFrom(text, FieldCreatedAt); value != "" {
		return value
	}
	return "-"
}

func TaskSummaryOf(entry Entry, text string) TaskSummary {
	kind := entry.Kind
	if len(fieldLines(text, FieldSize)) > 0 {
		kind = attachSize(entry, text).Kind
	}
	if kind == "" {
		kind = "small"
	}
	taskType := MetadataFrom(text, FieldType)
	if taskType == "" {
		taskType = "-"
	}
	return TaskSummary{
		TaskID: entry.TaskID, Title: TitleFrom(text), State: entry.State, Kind: kind,
		Difficulty: MetadataFrom(text, FieldDifficulty), Risk: MetadataFrom(text, FieldRisk), Scale: MetadataFrom(text, FieldScale),
		Type: taskType, TaskGroup: taskGroupFrom(text), HandoffTo: HandoffToFrom(text), Owner: MetadataFrom(text, FieldOwner), Submitter: MetadataFrom(text, FieldSubmitter),
		Request: IsRequestCard(text), Assignee: MetadataFrom(text, FieldAssignee), DecisionMode: DecisionModeOf(text),
		CreatedAt: MetadataFrom(text, FieldCreatedAt), StartedAt: MetadataFrom(text, FieldStartedAt), CompletedAt: MetadataFrom(text, FieldFinishedAt),
		Time: TaskDisplayTime(entry, text), Result: resultFrom(text), Session: MetadataFrom(text, FieldSession), Window: MetadataFrom(text, FieldWindow),
	}
}
