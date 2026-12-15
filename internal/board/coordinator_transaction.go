package board

import (
	"context"
	"slices"
)

func ValidTaskGroup(id string) bool { return taskGroupRe.MatchString(id) }

func (r *ReadTx) CollectCoordinatorGitFacts(req CoordinatorReconcile) (facts []CoordinatorGitFacts, err error) {
	ids := make([]string, 0, len(req.Members))
	for id := range req.Members {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	if len(ids) == 0 {
		return nil, coordinatorError("members required")
	}
	err = r.runBoardReadTxMutable(func(tx *Transaction) error {
		_, _, err := reconcileCheckpoint(r.ctx, tx, req, ids, &coordinatorPass{group: req.GroupID, verify: func(_ context.Context, value CoordinatorGitFacts) error { facts = append(facts, value); return nil }})
		return err
	})
	return
}
