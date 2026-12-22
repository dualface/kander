package review

import (
	"context"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

type closureResult struct {
	board.ReviewClosure
	CardRevision uint64 `json:"card_revision,omitzero"`
}

func cardRevision(ctx context.Context, session *remote.Session, tasks []string) uint64 {
	if len(tasks) != 1 {
		return 0
	}
	task, err := session.Project.Show(ctx, tasks[0])
	if err != nil {
		_, reason := command.Describe(err)
		command.Notify("card_revision_unavailable", config.Text("review.card_revision_unavailable", tasks[0], reason))
		return 0
	}
	return task.Revision
}
