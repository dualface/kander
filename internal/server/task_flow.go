package server

import (
	"context"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func taskFlows(r *board.ReadTx, outgoing map[string]string, incoming map[string][]string) (map[string]*api.TaskFlow, error) {
	flows := map[string]*api.TaskFlow{}
	flow := func(id string) *api.TaskFlow {
		if flows[id] == nil {
			f := &api.TaskFlow{Role: board.DeriveHandoffRole(len(incoming[id]) != 0, outgoing[id] != ""), Next: outgoing[id], Action: "kander start plan " + id}
			if len(incoming[id]) == 1 {
				f.Previous = incoming[id][0]
			} else if len(incoming[id]) > 1 {
				f.Reason = api.CodeHandoffInvalid
				f.Action = "kander check " + id
			}
			flows[id] = f
		}
		return flows[id]
	}
	for id, next := range outgoing {
		flow(id)
		flow(next)
	}
	for id, f := range flows {
		if f.Role != board.HandoffRoleHead {
			continue
		}
		var members []string
		for current := id; current != ""; current = outgoing[current] {
			if current != id && len(incoming[current]) != 1 {
				break
			}
			members = append(members, current)
		}
		for _, member := range members {
			current := flow(member)
			current.Members = members
			current.Tail = members[len(members)-1]
			current.Action = "kander start plan " + strings.Join(members, " ")
		}
	}
	auths, err := r.ListStartAuthorizations()
	if err != nil {
		return nil, err
	}
	selected := map[string]*board.StartAuthorization{}
	for i, a := range auths {
		for _, binding := range a.Cards {
			id := binding.TaskID
			if old := selected[id]; old != nil {
				if old.Status == board.AuthorizationStatusActive && a.Status != old.Status || old.Status == a.Status && old.CreatedAt.After(a.CreatedAt) {
					continue
				}
			}
			selected[id] = &auths[i]
		}
	}
	for id, a := range selected {
		f := flow(id)
		f.Authorization, f.Status, f.Host = a.ID, a.Status, a.TargetHost
		if scheduled, ok := a.Schedule[id]; ok {
			f.Start = &scheduled
			f.Reason = scheduled.Reason
			if a.Status == board.AuthorizationStatusActive {
				f.Action = "kander start status " + id
			}
		}
		if a.Status == board.AuthorizationStatusRevoked {
			f.Reason = api.CodeAuthorizationRevoked
		}
		if f.Role == board.HandoffRoleStandalone {
			snap, err := r.Snapshot(id)
			if err != nil {
				return nil, err
			}
			if snap.Entry.State != "todo" && snap.Entry.State != "backlog" {
				f.Action = "kander next " + id
			}
		}
	}
	if len(outgoing) == 0 {
		return flows, nil
	}
	freezes, err := r.ListHandoffFreezes()
	if err != nil {
		return nil, err
	}
	for _, f := range freezes {
		if f.Role != board.HandoffRoleTail || f.WorktreeGeneration == 0 {
			continue
		}
		outcome, receipt, err := r.HandoffOutcome(f)
		if err != nil {
			return nil, err
		}
		finish, err := r.HandoffFinish(f.TailTaskID)
		if err != nil {
			return nil, err
		}
		var unstarted []string
		if receipt == nil && outcome != "terminated" {
			for _, member := range f.ChainMembers {
				snap, err := r.Snapshot(member)
				if err != nil {
					return nil, err
				}
				if snap.Entry.State == "todo" || snap.Entry.State == "backlog" {
					unstarted = append(unstarted, member)
				}
			}
		}
		for _, id := range f.ChainMembers {
			v := flow(id)
			if v.Status != board.AuthorizationStatusActive && len(unstarted) != 0 {
				v.Action = "kander start plan " + strings.Join(unstarted, " ")
			}
			v.Tail, v.Outcome = f.TailTaskID, outcome
			if receipt != nil {
				v.Finish, v.Reason = "pending", ""
				if finish != nil {
					v.Finish, v.Reason = finish.State, finish.Reason
					v.Summary = finish.Summary
					v.ReportCommand = "kander start report " + f.TailTaskID
				}
				v.Action = "kander start recover " + f.TailTaskID
				if v.Finish == "complete" {
					v.Action = "kander start report " + f.TailTaskID
				}
			} else if outcome == "terminated" {
				v.Action = "kander check " + id
			} else if snap, err := r.Snapshot(id); err != nil {
				return nil, err
			} else if snap.Entry.State == "working" || snap.Entry.State == "review" {
				v.Action = "kander next " + id
				if v.Start != nil && v.Start.State == board.ScheduleConfirmed && v.Start.Reason != "" {
					v.Action = "kander start recover " + id
					if v.Start.Reason == "writer_failed" || v.Start.Reason == api.CodeStopWriteRequired {
						v.Action = "kander start status " + id
					}
				}
			} else if snap.Entry.State == "handed_off" {
				v.Action = "kander start status " + v.Next
				if v.Reason == "handoff_pending" || v.Reason == "writer_failed" {
					v.Reason = ""
				}
			}
		}
	}
	return flows, nil
}

func readFlows(r *board.ReadTx) (map[string]*api.TaskFlow, error) {
	outgoing, incoming, err := r.AllHandoffEdges()
	if err != nil {
		return nil, err
	}
	return taskFlows(r, outgoing, incoming)
}

func (p *project) show(id string) (api.Task, error) {
	var t api.Task
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		var e error
		t, e = p.taskFromTx(r, id, nil)
		if e != nil {
			return e
		}
		flows, e := readFlows(r)
		if e != nil {
			return e
		}
		t.Flow = flows[t.TaskID]
		if t.Flow != nil && t.Flow.Finish != "" && t.Flow.Tail == t.TaskID {
			if finish, err := r.HandoffFinish(t.TaskID); err != nil {
				return err
			} else if finish != nil {
				t.HandoffReport = finish.Report
			}
		}
		return nil
	})
	return t, err
}
