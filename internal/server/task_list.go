package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/i18n"
)

const taskListRoute = "GET /api/v1/projects/{project}/tasks"

func parseTaskList(raw string) (api.TaskListOptions, error) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return api.TaskListOptions{}, listQueryError("server.index_list_invalid_query")
	}
	if q.Has("group") || q.Has("group_id") || q.Has("task_group") {
		return api.TaskListOptions{}, retiredOperation()
	}
	for _, name := range []string{"state", "assignee", "submitter", "decision_mode", "q", "limit", "cursor"} {
		if len(q[name]) > 1 {
			return api.TaskListOptions{}, listQueryError("server.index_list_invalid_query")
		}
	}
	query := api.TaskListOptions{
		State: q.Get("state"), Assignee: q.Get("assignee"), Submitter: q.Get("submitter"),
		DecisionMode: api.DecisionMode(q.Get("decision_mode")), Search: q.Get("q"), Cursor: q.Get("cursor"),
	}
	if q.Has("decision_mode") && !query.DecisionMode.Valid() {
		return query, listQueryError("board.decision_invalid", "decision_mode")
	}
	if q.Has("limit") {
		query.Limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || query.Limit < 1 || query.Limit > api.MaxTaskListLimit {
			return query, listQueryError("server.index_list_limit", api.MaxTaskListLimit)
		}
	}
	for _, value := range []string{query.Search, query.Assignee, query.Submitter} {
		if len(value) > 1024 || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return query, listQueryError("server.index_list_invalid_query")
		}
	}
	if q.Has("cursor") && (query.Limit == 0 || query.Cursor == "") {
		return query, listQueryError("server.index_list_cursor")
	}
	return query, nil
}

type taskListCursor struct {
	Scope    string
	Position board.TaskPosition
}

func (p *project) pageScope(query api.TaskListOptions) string {
	values := []string{p.info.ID, query.State, query.Assignee, query.Submitter, query.Search}
	if query.DecisionMode != "" {
		values = append(values, string(query.DecisionMode))
	}
	raw, _ := json.Marshal(values)
	return digest(string(raw))
}

func (p *project) pagePosition(query api.TaskListOptions) (*board.TaskPosition, error) {
	if query.Cursor == "" {
		return nil, nil
	}
	if len(query.Cursor) > 2048 {
		return nil, listQueryError("server.index_list_cursor")
	}
	cursor, err := base64.RawURLEncoding.DecodeString(query.Cursor)
	var c taskListCursor
	if err != nil || json.Unmarshal(cursor, &c) != nil || c.Scope != p.pageScope(query) ||
		c.Position.StateRank < 0 || c.Position.StateRank >= len(board.States) {
		return nil, listQueryError("server.index_list_cursor")
	}
	if id, err := board.NormalizeTaskID(c.Position.TaskID); err != nil || id != c.Position.TaskID {
		return nil, listQueryError("server.index_list_cursor")
	}
	return &c.Position, nil
}

func listQueryError(key string, args ...any) *api.Error {
	return apiError(api.CodeInvalidRequest, i18n.Text("en", key, args...))
}

func (p *project) list(ctx context.Context, query api.TaskListOptions) (api.TaskList, error) {
	after, err := p.pagePosition(query)
	if err != nil {
		return api.TaskList{}, err
	}
	var cursor string
	var observedAt time.Time
	var rows []board.TaskRow
	var more bool
	var outgoing map[string]string
	var flows map[string]*api.TaskFlow
	err = p.readPinnedTx(ctx, func() error {
		var e error
		cursor, _, e = p.server.events.headCursor(ctx)
		if e != nil {
			return e
		}
		observedAt = p.server.now()
		return nil
	}, func(r *board.ReadTx) error {
		var e error
		rows, more, e = r.ListTasks(board.TaskListQuery{
			State:        query.State,
			Assignee:     query.Assignee,
			Submitter:    query.Submitter,
			DecisionMode: query.DecisionMode,
			Search:       query.Search,
			Limit:        query.Limit,
		}, after)
		if e != nil {
			return e
		}
		var incoming map[string][]string
		outgoing, incoming, e = r.AllHandoffEdges()
		if e == nil {
			flows, e = taskFlows(r, outgoing, incoming)
		}
		return e
	})
	if err != nil {
		return api.TaskList{}, err
	}
	out := makeTaskList(rows, outgoing, nil, cursor, observedAt)
	for i, t := range out.Tasks {
		if f := flows[t.TaskID]; f != nil {
			out.Tasks[i].Flow = f
			out.Tasks[i].HandoffOutcome = f.Outcome
		}
	}
	if more {
		last := rows[len(rows)-1].Position()
		raw, _ := json.Marshal(taskListCursor{Scope: p.pageScope(query), Position: last})
		out.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	return out, nil
}

func makeTaskList(rows []board.TaskRow, outgoing map[string]string, warnings []string, cursor string, now time.Time) api.TaskList {
	out := api.TaskList{ObservedAt: now, Cursor: cursor, Warnings: warnings, Tasks: make([]api.TaskSummary, 0, len(rows))}
	for _, row := range rows {
		t := row.Summary
		handoffTo := t.HandoffTo
		if handoffTo == "" && outgoing != nil {
			handoffTo = outgoing[t.TaskID]
		}
		task := api.TaskSummary{
			Difficulty:   t.Difficulty,
			Risk:         t.Risk,
			Scale:        t.Scale,
			TaskID:       t.TaskID,
			Revision:     row.Revision,
			Title:        t.Title,
			State:        t.State,
			Kind:         t.Kind,
			Type:         t.Type,
			Session:      t.Session,
			Window:       t.Window,
			TaskGroup:    t.TaskGroup,
			HandoffTo:    handoffTo,
			Owner:        t.Owner,
			Submitter:    t.Submitter,
			Request:      t.Request,
			Assignee:     t.Assignee,
			DecisionMode: t.DecisionMode,
			CreatedAt:    t.CreatedAt,
			StartedAt:    t.StartedAt,
			CompletedAt:  t.CompletedAt,
			Time:         t.Time,
			Result:       t.Result,
		}
		if row.ClaimJSON != "" && row.ClaimJSON != "null" {
			var claim api.ClaimView
			if json.Unmarshal([]byte(row.ClaimJSON), &claim) == nil && claim.Status != "" && claim.Status != claimPending {
				task.Claim = visibleClaim(claim, now)
			}
		}
		out.Tasks = append(out.Tasks, task)
	}
	return out
}
