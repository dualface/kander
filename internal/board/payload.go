package board

import (
	"context"
	"os"
	"sort"
	"time"
)

// TaskSummary is the task digest used by tui; its fields match the onevoke payload.
type TaskSummary struct {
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
	// Session and Window are the raw execution metadata, consumed by the TUI
	// agent status observation.
	Session  string `json:"session,omitempty"`
	Window   string `json:"window,omitempty"`
	Document string `json:"document,omitempty"`
}

// BoardView is the read-only board JSON consumed by tui.
type BoardView struct {
	Stale       bool          `json:"stale,omitzero"`
	Cursor      string        `json:"cursor,omitempty"`
	Warnings    []string      `json:"warnings,omitempty"`
	GeneratedAt string        `json:"generated_at"`
	Root        string        `json:"root"`
	Tasks       []TaskSummary `json:"tasks"`
}

// TaskDisplayTime matches onevoke task_display_time.
func TaskDisplayTime(entry Entry, text string) string {
	switch entry.State {
	case "working", "review":
		if value := MetadataFrom(text, FieldStartedAt); value != "" {
			return value
		}
		return "-"
	case "done":
		if value := MetadataFrom(text, FieldFinishedAt); value != "" {
			return value
		}
		info, err := os.Stat(entry.Document)
		if err == nil {
			return time.Unix(info.ModTime().Unix(), 0).Format("2006-01-02 15:04")
		}
		return "-"
	}
	if value := MetadataFrom(text, FieldCreatedAt); value != "" {
		return value
	}
	return "-"
}

// TaskSummaryOf builds a digest from an entry and its document.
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
		TaskID: entry.TaskID,
		Title:  TitleFrom(text),
		State:  entry.State,
		Kind:   kind,
		// Only explicit values belong in a summary. AssessmentOf maps legacy SIZE for routing.
		Difficulty:   MetadataFrom(text, FieldDifficulty),
		Risk:         MetadataFrom(text, FieldRisk),
		Scale:        MetadataFrom(text, FieldScale),
		Type:         taskType,
		TaskGroup:    taskGroupFrom(text),
		Owner:        MetadataFrom(text, FieldOwner),
		Submitter:    MetadataFrom(text, FieldSubmitter),
		Request:      IsRequestCard(text),
		Assignee:     MetadataFrom(text, FieldAssignee),
		DecisionMode: DecisionModeOf(text),
		CreatedAt:    MetadataFrom(text, FieldCreatedAt),
		StartedAt:    MetadataFrom(text, FieldStartedAt),
		CompletedAt:  MetadataFrom(text, FieldFinishedAt),
		Time:         TaskDisplayTime(entry, text),
		Result:       resultFrom(text),
		Session:      MetadataFrom(text, FieldSession),
		Window:       MetadataFrom(text, FieldWindow),
	}
}

func sortTaskSummaries(tasks []TaskSummary) {
	sort.SliceStable(tasks, func(i, j int) bool {
		if tasks[i].Time != tasks[j].Time {
			return tasks[i].Time > tasks[j].Time
		}
		return tasks[i].TaskID > tasks[j].TaskID
	})
	sort.SliceStable(tasks, func(i, j int) bool {
		return stateIndex(tasks[i].State) < stateIndex(tasks[j].State)
	})
}

// BoardPayload returns journal advisories in the display payload; ordinary
// invalid-entry check warnings stay suppressed, and nothing prints to the terminal.
func BoardPayload(root string) (BoardView, error) {
	return BoardPayloadContext(context.Background(), root)
}

// BoardPayloadContext is BoardPayload with a bound on lock waits.
func BoardPayloadContext(ctx context.Context, root string) (BoardView, error) {
	var warnings WarningLog
	scanned, err := scanContext(ctx, root, nil, false, &warnings)
	if err != nil {
		return BoardView{}, err
	}
	tasks := make([]TaskSummary, 0, len(scanned.Entries))
	for _, entry := range scanned.Entries {
		text, err := scanned.Document(entry.TaskID)
		if err != nil {
			return BoardView{}, err
		}
		tasks = append(tasks, TaskSummaryOf(entry, text))
	}
	sortTaskSummaries(tasks)
	return BoardView{
		Warnings:    warnings.Messages(),
		GeneratedAt: time.Now().Format("2006-01-02 15:04:05"),
		Root:        root,
		Tasks:       tasks,
	}, nil
}

// TaskPayload returns one card digest plus its body through a coordinated
// targeted read. Unrelated card bodies are not opened.
func TaskPayload(root, taskID string) (TaskSummary, error) {
	return TaskPayloadContext(context.Background(), root, taskID)
}

// TaskPayloadContext is TaskPayload with a bound on lock waits.
func TaskPayloadContext(ctx context.Context, root, taskID string) (TaskSummary, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return TaskSummary{}, err
	}
	var warnings WarningLog
	scanned, err := scanContext(ctx, root, []string{id}, false, &warnings)
	if err != nil {
		return TaskSummary{}, err
	}
	entry, err := Locate(scanned, id)
	if err != nil {
		return TaskSummary{}, err
	}
	text, err := scanned.Document(entry.TaskID)
	if err != nil {
		return TaskSummary{}, err
	}
	summary := TaskSummaryOf(entry, text)
	summary.Document = text
	summary.Warnings = warnings.Messages()
	return summary, nil
}
