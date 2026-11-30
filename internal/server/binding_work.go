package server

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
)

// BindingBlockers identifies the work that must end before a local binding can
// change. Call bindingBlockers with the project lock held.
type BindingBlockers struct {
	Cards, Integrations, GroupLeases, StartOrders, Groups []string
}

func (b BindingBlockers) Empty() bool {
	return len(b.Cards)+len(b.Integrations)+len(b.GroupLeases)+len(b.StartOrders)+len(b.Groups) == 0
}

// Message includes deterministic IDs and an action for each blocking category.
func (b BindingBlockers) Message() string {
	var parts []string
	for _, item := range []struct {
		label, action string
		ids           []string
	}{
		{"cards", "complete, archive, or move to todo/backlog", b.Cards},
		{"integrations", "complete or release the integration", b.Integrations},
		{"group leases", "end the orchestration session or run kander coordinator release", b.GroupLeases},
		{"start orders", "wait for completion or run kander order cancel", b.StartOrders},
		{"groups", "complete or archive remaining members", b.Groups},
	} {
		if len(item.ids) == 0 {
			continue
		}
		ids := slices.Clone(item.ids)
		slices.Sort(ids)
		parts = append(parts, item.label+" ["+strings.Join(ids, ", ")+"]: "+item.action)
	}
	return "repository binding has in-flight work; " + strings.Join(parts, "; ")
}

func (p *project) bindingBlockers() (b BindingBlockers, err error) {
	snapshot, err := board.Scan(p.board)
	if err != nil {
		return b, err
	}
	membership := snapshot.GroupMembership()
	if len(membership.Problems) > 0 {
		return b, fmt.Errorf("cannot inspect binding work: %s", membership.Problems[0].Message)
	}
	for id, entry := range snapshot.Entries {
		if entry.State == "working" || entry.State == "review" {
			b.Cards = append(b.Cards, id)
		}
	}
	ids, err := p.serviceNames("integrations", "", fs.KindDirectory)
	if err != nil {
		return b, err
	}
	for _, id := range ids {
		r, found, err := p.readIntegration(id)
		if err != nil {
			return b, err
		}
		if found && r.Value.Phase != "integrated" && r.Value.Phase != "released" && r.Value.Phase != "uncertain" {
			b.Integrations = append(b.Integrations, id)
		}
	}
	ids, err = p.serviceNames("group-claims", ".json", fs.KindFile)
	if err != nil {
		return b, err
	}
	for _, id := range ids {
		r, found, err := p.readGroupClaim(id)
		if err != nil {
			return b, err
		}
		if p.groupStanding(r, found, r.Generation) {
			b.GroupLeases = append(b.GroupLeases, id)
		}
	}
	orders, err := p.openOrdersLocked()
	if err != nil {
		return b, err
	}
	for id, order := range orders {
		if order.State == api.StartOrderPending || order.State == api.StartOrderAccepted {
			b.StartOrders = append(b.StartOrders, id)
		}
	}
	checkpoints, err := board.ListCoordinatorCheckpoints(context.Background(), p.board)
	if err != nil {
		return b, err
	}
	for _, checkpoint := range checkpoints {
		active, err := bindingGroupActive(snapshot, checkpoint)
		if err != nil {
			return b, err
		}
		if active {
			b.Groups = append(b.Groups, checkpoint.GroupID)
		}
	}
	return b, nil
}

func bindingGroupActive(snapshot board.Board, checkpoint board.CoordinatorCheckpoint) (bool, error) {
	active := false
	for id := range checkpoint.Members {
		entry, found := snapshot.Entries[id]
		if !found {
			return false, fmt.Errorf("group %s member %s cannot be read", checkpoint.GroupID, id)
		}
		if entry.State != "done" && entry.State != "archived" && entry.State != "trash" {
			active = true
		}
	}
	return active, nil
}
