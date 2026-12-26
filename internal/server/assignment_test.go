package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestCardCreationSelectsSubmitter(t *testing.T) {
	t.Parallel()
	now := time.Now()
	snapshot, err := issue.BuildImportSnapshot(issue.IssueSnapshot{Repository: issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}, Number: 42, Title: "Import demo", State: "open", CreatedAt: now, UpdatedAt: now, FetchedAt: now})
	testassert.NoErr(t, err)

	encoded, err := issue.MarshalImportSnapshot(snapshot)
	testassert.NoErr(t, err)

	for _, tc := range []struct {
		name, reported, want, code string
		hook                       func(context.Context) (string, bool)
	}{
		{name: "no hook", reported: "  Reported User ", want: "Reported User"},
		{name: "blank without hook"},
		{
			name: "host overrides invalid client value", reported: "client\nforgery", want: "Host User",
			hook: func(context.Context) (string, bool) { return "Host User", true },
		},
		{
			name: "host did not identify caller", reported: "Forged User", code: api.CodeAttributionRequired,
			hook: func(context.Context) (string, bool) { return "ignored", false },
		},
		{name: "invalid reported value", reported: "client\nforgery", code: api.CodeInvalidRequest},
		{
			name: "invalid attributed value", reported: "Reported User", code: api.CodeInvalidRequest,
			hook: func(context.Context) (string, bool) { return "bad\x7fvalue", true },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newFixtureWithHooks(t, server.Hooks{Attribution: tc.hook}).project("host-a")
			ctx := t.Context()
			created, createErr := p.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: "attributed-new", Title: "New card", Language: "en", Submitter: tc.reported})

			raw, importErr := p.ImportIssue(ctx, "", api.IssueImport{Snapshot: encoded, Language: "en", Submitter: tc.reported})
			list, err := p.List(ctx, "")
			testassert.NoErr(t, err)

			if tc.code != "" {
				expectCode(t, createErr, tc.code)
				expectCode(t, importErr, tc.code)
				testassert.Eq(t, len(list.Tasks), 0, "rejected request created a card: %+v", list.Tasks)

				return
			}
			testassert.False(t, createErr != nil || importErr != nil, "new error = %v, import error = %v", createErr, importErr)

			var imported issue.ImportResult
			testassert.NoErr(t, json.Unmarshal(raw, &imported))

			card, err := p.Show(ctx, imported.TaskID)
			testassert.NoErr(t, err)

			line := "\n" + board.RenderField(board.FieldSubmitter, tc.want) + "\n- ASSIGNEE:\n- DECISION_MODE: leader\n- OWNER:"
			for _, task := range []api.Task{created, card} {
				testassert.CheckContains(t, board.CardHeader(task.Text), line, "%s does not have initial person fields:\n%s", task.TaskID, board.CardHeader(task.Text))
			}
			testassert.Eq(t, len(list.Tasks), 2, "got %d cards, want 2", len(list.Tasks))

			for _, item := range list.Tasks {
				testassert.CheckFalse(t, item.Submitter != tc.want || item.Assignee != "" || item.Owner != "", "incorrect summary for %s: %+v", item.TaskID, item)
			}
		})
	}
}

func TestAssignmentCASAndReplayOnClaimedCard(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	executor, manager := f.project("host-a"), f.project("host-b")
	card := todoTask(t, executor, "assign-claimed")
	ctx := t.Context()
	grant, err := claim(t, executor, card.TaskID, "host-a")
	testassert.NoErr(t, err)

	list, err := manager.List(ctx, "")
	testassert.NoErr(t, err)

	id, revision := card.TaskID, grant.Task.Revision
	req := api.Assign{Assignee: "  Alice  ", ExpectedRevision: &revision}
	assigned, err := manager.Assign(ctx, "assign-once", id, req)
	wantText := strings.Replace(grant.Task.Text, "\n- ASSIGNEE:\n", "\n- ASSIGNEE: Alice\n", 1)
	testassert.False(t, err != nil || assigned.Revision != revision+1 || assigned.Text != wantText || !reflect.DeepEqual(assigned.Claim, grant.Task.Claim), "assignment did not change only its field and revision: %+v, %v", assigned, err)

	page, err := manager.Events(ctx, list.Cursor, 0)
	testassert.False(t, err != nil || page.Reset || len(page.Events) != 1, "want one assignment event: %+v, %v", page, err)

	event := page.Events[0]
	testassert.False(t, event.Kind != api.EventTaskChanged || event.TaskID != id || event.Revision != assigned.Revision || event.State != "working" || event.Generation != grant.Claim.Generation, "incorrect assignment event: %+v", event)

	list, err = manager.List(ctx, "")
	testassert.False(t, err != nil || len(list.Tasks) != 1 || list.Tasks[0].Owner != "claude" || list.Tasks[0].Assignee != "Alice", "executing agent and person were not distinct: %+v, %v", list, err)

	_, err = manager.Assign(ctx, "", id, api.Assign{ExpectedRevision: &revision})
	expectCode(t, err, api.CodeRevisionConflict)
	_, err = manager.Assign(ctx, "assign-once", id, api.Assign{Assignee: "Bob", ExpectedRevision: &revision})
	expectCode(t, err, api.CodeIdempotencyMismatch)
	_, err = manager.Assign(ctx, "", id, api.Assign{Assignee: strings.Repeat("界", 86)})
	expectCode(t, err, api.CodeInvalidRequest)
	cleared, err := manager.Assign(ctx, "", id, api.Assign{})
	testassert.False(t, err != nil || cleared.Revision != assigned.Revision+1 || cleared.Text != grant.Task.Text, "assignment not cleared: %+v, %v", cleared, err)

	list, err = manager.List(ctx, "")
	testassert.NoErr(t, err)

	replay, err := manager.Assign(ctx, "assign-once", id, req)
	testassert.False(t, err != nil || !reflect.DeepEqual(assigned, replay), "replay did not return original revision and text: %+v, %v", replay, err)

	shown, err := manager.Show(ctx, id)
	testassert.False(t, err != nil || shown.Revision != cleared.Revision || shown.Text != cleared.Text, "replay changed the card: %+v, %v", shown, err)

	page, err = manager.Events(ctx, list.Cursor, 0)
	testassert.False(t, err != nil || page.Reset || len(page.Events) != 0, "replay emitted an event: %+v, %v", page, err)
}

func TestAssignmentAuthorization(t *testing.T) {
	t.Parallel()
	requests := make(chan server.Request, 1)
	f := newFixtureWithHooks(t, server.Hooks{Authorize: func(_ context.Context, req server.Request) error {
		if strings.HasSuffix(req.Pattern, "/{task}/assignee") && !strings.HasSuffix(req.Task, ".md") {
			requests <- req
			return errors.New("private policy")
		}
		return nil
	}})
	p := f.project("host-a")
	card := todoTask(t, p, "assign-denied")
	_, err := p.Assign(t.Context(), "", card.TaskID, api.Assign{Assignee: "Alice"})
	expectCode(t, err, api.CodeForbidden)
	select {
	case req := <-requests:
		testassert.False(t, req.Method != http.MethodPost || req.ProjectID != p.ID() || req.Project != "demo" || req.Task != card.TaskID, "wrong authorization scope: %+v", req)

	default:
		t.Fatal("assignment did not call authorization hook")
	}
	_, err = p.Assign(t.Context(), "", card.TaskID+".md", api.Assign{Assignee: "Alice"})
	expectCode(t, err, api.CodeInvalidRequest)
	shown, err := p.Show(t.Context(), card.TaskID)
	testassert.False(t, err != nil || shown.Revision != card.Revision || shown.Text != card.Text, "denied assignment changed the card: %+v, %v", shown, err)
}

func TestAssignmentRejectsFinalStates(t *testing.T) {
	t.Parallel()
	p := newFixture(t).project("host-a")
	for _, tc := range []struct{ state, result string }{{"archived", "cancelled"}, {"trash", "trashed"}} {
		t.Run(tc.state, func(t *testing.T) {
			card := todoTask(t, p, "assign-"+tc.state)
			moved, err := p.Move(t.Context(), "", card.TaskID, api.Move{State: tc.state, Result: tc.result, Reason: "test decision", Decision: "test"}, nil)
			testassert.NoErr(t, err)

			_, err = p.Assign(t.Context(), "", card.TaskID, api.Assign{Assignee: "Alice"})
			expectCode(t, err, api.CodeBoardRejected)
			shown, err := p.Show(t.Context(), card.TaskID)
			testassert.False(t, err != nil || shown.Revision != moved.Revision || shown.Text != moved.Text, "rejected assignment changed the card: %+v, %v", shown, err)
		})
	}
}

func TestOrdinaryDocumentWriteCannotChangePeople(t *testing.T) {
	t.Parallel()
	p := newFixture(t).project("host-a")
	ctx := t.Context()
	card := todoTask(t, p, "protected-people")
	grant, err := claim(t, p, card.TaskID, "host-a")
	testassert.NoErr(t, err)

	card = grant.Task
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	for _, field := range []string{board.FieldSubmitter, board.FieldAssignee} {
		t.Run(field, func(t *testing.T) {
			text := strings.Replace(card.Text, "\n- "+field+":\n", "\n- "+field+": Alice\n", 1)
			_, err := p.PutDocument(ctx, "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision, ContractDecision: "does not allow managed fields"}, &proof)

			var failure *api.Error
			testassert.False(t, !errors.As(err, &failure) || failure.Code != api.CodeBoardRejected || failure.BoardCode != "board.transaction_managed", "managed field write error = %v", err)
		})
	}
	shown, err := p.Show(ctx, card.TaskID)
	testassert.False(t, err != nil || shown.Revision != card.Revision || shown.Text != card.Text, "rejected update changed the card: %+v, %v", shown, err)
}

func TestOldCardWithoutPeopleFieldsStillWorks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.project("host-a")
	f.stop()
	dbPath := filepath.Join(f.dir, "projects", api.ProjectDirName("demo"), board.ProjectStoreFilename)
	store, err := board.OpenStore(dbPath)
	testassert.NoErr(t, err)

	var id string
	if err := store.Write(t.Context(), func(tx *board.Tx) error {
		snap, err := tx.NewTask(board.NewTaskInput{Kind: "chore", Slug: "old-people", Title: "Historical card", Language: "en"})
		if err != nil {
			return err
		}
		id = snap.Entry.TaskID
		legacy := strings.Replace(snap.Text, "- SUBMITTER:\n- ASSIGNEE:\n", "", 1)
		return tx.PutTaskRaw(id, snap.Entry.State, snap.Revision, snap.OperationID, false, legacy, "null")
	}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	testassert.NoErr(t, store.Close())

	f = start(t, f.dir, f.clock)
	p := f.project("host-a")
	ctx := t.Context()
	shown, err := p.Show(ctx, id)
	testassert.False(t, err != nil || strings.Contains(shown.Text, "SUBMITTER:") || strings.Contains(shown.Text, "ASSIGNEE:"), "show rewrote the historical header: %+v, %v", shown, err)

	list, err := p.List(ctx, "")
	testassert.False(t, err != nil || len(list.Tasks) != 1 || list.Tasks[0].Submitter != "" || list.Tasks[0].Assignee != "", "historical row did not read as empty: %+v, %v", list, err)

	text := strings.ReplaceAll(shown.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	_, err = p.PutDocument(ctx, "", id, api.Document{Path: "spec.md", Text: text, ExpectedRevision: shown.Revision}, nil)
	testassert.NoErr(t, err)

	moved, err := p.Move(ctx, "", id, api.Move{State: "todo"}, nil)
	testassert.False(t, err != nil || moved.State != "todo" || moved.Text != text, "historical card could not move unchanged: %+v, %v", moved, err)
}
