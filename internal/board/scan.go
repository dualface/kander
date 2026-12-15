package board

import (
	"strconv"
	"strings"
)

func itoa(n int) string {
	return strconv.Itoa(n)
}

func NormalizeTaskID(value string) (string, error) {
	if strings.ContainsAny(value, `/\`) {
		return "", kanbanError("board.task_argument_must_be_a_task_id_or_entry")
	}
	taskID := value
	if strings.HasSuffix(value, ".md") {
		taskID = value[:len(value)-3]
	}
	if !taskIDRe.MatchString(taskID) {
		return "", kanbanError("board.invalid_task_id", value)
	}
	return taskID, nil
}

func Locate(board Board, value string) (Entry, error) {
	taskID, err := NormalizeTaskID(value)
	if err != nil {
		return Entry{}, err
	}
	if msg, ok := board.Blocked[taskID]; ok {
		return Entry{}, &Error{Message: msg}
	}
	entry, ok := board.Entries[taskID]
	if !ok {
		return Entry{}, kanbanError("board.task_does_not_exist", taskID)
	}
	return entry, nil
}
