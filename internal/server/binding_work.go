package server

import (
	"context"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

type BindingBlockers struct {
	Cards, Integrations, StartOrders, Schedules []string
}

type bindingScanError struct{ problem board.Problem }

func (e *bindingScanError) Error() string {
	return "cannot inspect binding work: " + e.problem.Message
}

func (b BindingBlockers) Empty() bool {
	return len(b.Cards)+len(b.Integrations)+len(b.StartOrders)+len(b.Schedules) == 0
}

func (b BindingBlockers) Message() string {
	var parts []string
	for _, item := range []struct {
		label, action string
		ids           []string
	}{
		{"cards", "complete them, or archive or trash them on the user's decision", b.Cards},
		{"integrations", "complete or release the integration", b.Integrations},
		{"start orders", "wait for completion or run kander order cancel", b.StartOrders},
		{"start authorizations", "wait for scheduled starts to finish or run kander start revoke", b.Schedules},
	} {
		if len(item.ids) == 0 {
			continue
		}
		ids := slices.Clone(item.ids)
		slices.Sort(ids)
		parts = append(parts, item.label+" ["+strings.Join(ids, ", ")+"]: "+item.action)
	}
	return strings.Join(parts, "; ")
}

func (p *project) bindingBlockers() (b BindingBlockers, err error) {
	err = p.readTx(context.Background(), func(r *board.ReadTx) error {
		snapshot, err := r.BoardView()
		if err != nil {
			return err
		}
		membership, err := r.GroupMembership()
		if err != nil {
			return err
		}
		for id, entry := range snapshot.Entries {
			if entry.State == "working" || entry.State == "handed_off" || entry.State == "review" {
				b.Cards = append(b.Cards, id)
			}
		}
		freezes, err := r.ListHandoffFreezes()
		if err != nil {
			return err
		}
		for _, freeze := range freezes {
			tailEntry, found := snapshot.Entries[freeze.TailTaskID]
			if !found || (tailEntry.State != "done" && tailEntry.State != "archived" && tailEntry.State != "trash") {
				if !slices.Contains(b.Cards, freeze.HeadTaskID) {
					b.Cards = append(b.Cards, freeze.HeadTaskID)
				}
			}
		}
		docs, err := r.ListGroupDocuments(serviceGroup, "integrations/")
		if err != nil {
			return err
		}
		for _, doc := range docs {
			rest, ok := strings.CutPrefix(doc, "integrations/")
			if !ok {
				continue
			}
			id, ok := strings.CutSuffix(rest, "/current.json")
			if !ok || strings.Contains(id, "/") {
				continue
			}
			var rec integrationRecord
			found, err := p.readServiceJSON(r, doc, &rec)
			if err != nil {
				return err
			}
			if found && rec.Value.Phase != "integrated" && rec.Value.Phase != "released" && rec.Value.Phase != "uncertain" {
				b.Integrations = append(b.Integrations, id)
			}
		}
		orders, err := p.openOrdersTx(r)
		if err != nil {
			return err
		}
		for id, order := range orders {
			if order.State == api.StartOrderPending || order.State == api.StartOrderAccepted {
				b.StartOrders = append(b.StartOrders, id)
			}
		}
		auths, err := r.ListStartAuthorizations()
		if err != nil {
			return err
		}
		for _, auth := range auths {
			if auth.Status != board.AuthorizationStatusActive {
				continue
			}
			for _, start := range auth.Schedule {
				if start.State != board.ScheduleConfirmed && start.State != board.ScheduleBlocked {
					b.Schedules = append(b.Schedules, auth.ID)
					break
				}
			}
		}
		if len(membership.Problems) > 0 {
			return &bindingScanError{problem: membership.Problems[0]}
		}
		return nil
	})
	return b, err
}
