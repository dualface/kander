package board

import (
	"context"
	"errors"
)

func (b Board) Revision(id string) (uint64, error) {
	entry, err := Locate(b, id)
	if err != nil {
		return 0, err
	}
	value, ok := b.revisions[entry.TaskID]
	if !ok {
		return 0, kanbanError("board.transaction_invalid", "missing version")
	}
	return value, nil
}

func SnapshotReadStatus(err error) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "maintenance"
	}
	var failure *Error
	if errors.As(err, &failure) && failure.Code == "board.transaction_pending" {
		return "recoverable"
	}
	return "invalid"
}
