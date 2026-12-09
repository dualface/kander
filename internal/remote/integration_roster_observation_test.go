package remote

import (
	"context"
	"testing"

	"github.com/dualface/kander/v2/api"
)

// Embed only the list operation. Unexpected per-member service calls fail.
type rosterVersionPages struct {
	ProjectService
	t     *testing.T
	calls int
	last  api.TaskList
}

func (p *rosterVersionPages) ListWithOptions(_ context.Context, q api.TaskListOptions) (api.TaskList, error) {
	p.t.Helper()
	p.calls++
	if q.Group != "group" || q.Limit != api.RosterPartLimit {
		p.t.Fatalf("unbounded or unscoped read: %+v", q)
	}
	switch {
	case p.calls == 1 && q.Cursor == "":
		return api.TaskList{Tasks: []api.TaskSummary{{TaskID: "a", TaskGroup: "group", Revision: 3}}, NextCursor: "second"}, nil
	case p.calls == 2 && q.Cursor == "second":
		return p.last, nil
	default:
		p.t.Fatalf("unexpected cursor %q after %d calls", q.Cursor, p.calls)
		return api.TaskList{}, nil
	}
}

func TestRosterRefreshChecksAllVersionPages(t *testing.T) {
	req := api.IntegrationRequest{GroupID: "group", Purpose: "deliver", Members: []api.IntegrationMember{
		{TaskID: "a", Revision: 3}, {TaskID: "b", Revision: 4, Generation: 2},
	}}
	valid := api.TaskSummary{TaskID: "b", TaskGroup: req.GroupID, Revision: 4, Claim: &api.ClaimView{Generation: 2}}
	for _, test := range []struct {
		name            string
		change          func(*api.TaskSummary)
		absent, current bool
	}{
		{name: "complete", current: true},
		{name: "missing final member", absent: true},
		{name: "changed generation", change: func(m *api.TaskSummary) { m.Claim = nil }},
		{name: "changed revision", change: func(m *api.TaskSummary) { m.Revision++ }},
		{name: "replaced member", change: func(m *api.TaskSummary) { m.TaskID = "c" }},
		{name: "duplicate member", change: func(m *api.TaskSummary) { m.TaskID = "a" }},
		{name: "another group", change: func(m *api.TaskSummary) { m.TaskGroup = "other" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := &rosterVersionPages{t: t}
			last := valid
			if test.change != nil {
				test.change(&last)
			}
			if !test.absent {
				p.last.Tasks = []api.TaskSummary{last}
			}
			s := Session{Project: p}
			current, err := s.rosterVersionsCurrent(t.Context(), req, true)
			if err != nil || current != test.current || p.calls != 2 {
				t.Fatalf("compared %d pages: current %v, err %v", p.calls, current, err)
			}
		})
	}
}
