package board

import "strings"

const (
	TaskActionStart   = "start"
	TaskActionTalk    = "talk"
	TaskActionFocus   = "focus"
	TaskActionPick    = "pick"
	TaskActionBacklog = "backlog"
	TaskActionArchive = "archive"
	TaskActionTrash   = "trash"
)

func AvailableTaskActions(state, window string, startBlocked bool) []string {
	var actions []string
	switch state {
	case "backlog":
		first := TaskActionStart
		if startBlocked {
			first = TaskActionTalk
		}
		actions = []string{first, TaskActionPick, TaskActionArchive, TaskActionTrash}
	case "todo":
		actions = []string{TaskActionStart, TaskActionBacklog, TaskActionArchive, TaskActionTrash}
	case "done":
		actions = []string{TaskActionArchive}
	}
	if strings.TrimSpace(window) != "" {
		actions = append(actions, TaskActionFocus)
	}
	return actions
}
