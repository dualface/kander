package remote

import (
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

func SharedCard(task api.Task) bool {
	return task.SharedWorktreeID != "" || task.State == "handed_off" || board.HandoffToFrom(task.Text) != "" || task.Flow != nil && task.Flow.Role != board.HandoffRoleStandalone
}

func FlowText(f *api.TaskFlow) string {
	if f == nil {
		return ""
	}
	parts := []string{string(f.Role)}
	if f.Previous != "" {
		parts = append(parts, "← "+f.Previous)
	}
	if f.Next != "" {
		parts = append(parts, "→ "+f.Next)
	}
	if f.Authorization != "" {
		parts = append(parts, f.Status+" "+f.Authorization+" @ "+f.Host)
	} else {
		parts = append(parts, config.Text("handoff.not_authorized"))
	}
	if f.Start != nil {
		parts = append(parts, f.Start.State)
	}
	if f.Outcome != "" {
		parts = append(parts, f.Outcome)
	}
	if f.Finish != "" {
		parts = append(parts, config.Text("handoff.cleanup")+" "+f.Finish)
	}
	if f.Reason != "" {
		parts = append(parts, f.Reason)
	}
	if f.Summary != "" {
		parts = append(parts, f.Summary)
	}
	if f.ReportCommand != "" && f.ReportCommand != f.Action {
		parts = append(parts, f.ReportCommand)
	}
	parts = append(parts, f.Action)
	return strings.Join(parts, " · ")
}
