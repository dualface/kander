package server_test

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server"
)

// The first PUT names a future revision. By the time it is retried that
// revision exists, so re-running the domain operation would accept the edit.
func TestPutDocumentReplaysConflictAfterRevisionCatchesUp(t *testing.T) {
	ctx := t.Context()
	p := newFixture(t).project("host-a")
	card, err := p.NewTask(ctx, "", api.NewTask{
		Type: "feature", Slug: "doc-retry", Title: "Document retry", Language: "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	now := api.Document{Path: "spec.md", Text: card.Text, ExpectedRevision: card.Revision}
	future := now
	future.ExpectedRevision++
	put := func(key string, doc api.Document) (api.Task, error) {
		return p.PutDocument(ctx, key, card.TaskID, doc, nil)
	}

	_, err = put("future", future)
	refusal(t, err, api.CodeRevisionConflict, http.StatusConflict, "board.transaction_conflict")
	first := err.Error()
	_, err = put("future", now)
	refusal(t, err, api.CodeIdempotencyMismatch, http.StatusUnprocessableEntity, "")
	advanced, err := put("advance", now)
	if err != nil || advanced.Revision != future.ExpectedRevision {
		t.Fatalf("advance = (rev=%d, err=%v)", advanced.Revision, err)
	}
	_, err = put("future", future)
	refusal(t, err, api.CodeRevisionConflict, http.StatusConflict, "board.transaction_conflict")
	if replay := err.Error(); replay != first {
		t.Fatalf("replayed refusal = %+v, want %+v", replay, first)
	}
	updated, err := put("fresh", future)
	if err != nil || updated.Revision != advanced.Revision+1 {
		t.Fatalf("new key = (rev=%d, err=%v)", updated.Revision, err)
	}
}

// Keep the HTTP listener available while the service closes. Neither
// kind of durable result may bypass the readiness check.
func TestDocumentReceiptsWaitForServerReadiness(t *testing.T) {
	ctx := t.Context()
	// Authorize runs after HTTP readiness, before the board lock.
	var closeAtAuth atomic.Pointer[server.Server]
	f := newFixtureWithHooks(t, server.Hooks{Authorize: func(_ context.Context, r server.Request) error {
		if r.Method == http.MethodPut {
			if srv := closeAtAuth.Swap(nil); srv != nil {
				return srv.Close()
			}
		}
		return nil
	}})
	p := f.project("host-a")
	task := backlogTask(t, p, "document-ready")
	doc := api.Document{Path: "spec.md", Text: task.Text, ExpectedRevision: task.Revision}
	put := func(key string) (api.Task, error) {
		return p.PutDocument(ctx, key, task.TaskID, doc, nil)
	}
	accepted, err := put("success")
	if err != nil {
		t.Fatal(err)
	}
	_, conflict := put("conflict")
	refusal(t, conflict, api.CodeRevisionConflict, http.StatusConflict, "board.transaction_conflict")
	next, err := p.PutDocument(ctx, "advance", task.TaskID, api.Document{
		Path: doc.Path, Text: accepted.Text, ExpectedRevision: accepted.Revision,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	// A transport retry would hide the first refusal behind the HTTP gate.
	c, err := client.New(f.http.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	c.Retries = 0
	p = c.Project(p.ID())
	closeAtAuth.Store(f.srv)
	_, err = put("success")
	refusal(t, err, api.CodeNotReady, http.StatusServiceUnavailable, "", "server is shutting down")
	f.srv = nil
	for _, key := range []string{"success", "conflict"} {
		_, err := put(key)
		refusal(t, err, api.CodeNotReady, http.StatusServiceUnavailable, "")
	}
	f.stop()

	p = start(t, f.dir, f.clock).project("host-a")
	replayed, err := put("success")
	if err != nil || replayed.Revision != accepted.Revision || replayed.Text != accepted.Text {
		t.Fatalf("success replay = (rev=%d, err=%v), want original revision %d", replayed.Revision, err, accepted.Revision)
	}
	_, err = put("conflict")
	refusal(t, err, api.CodeRevisionConflict, http.StatusConflict, "board.transaction_conflict")
	if err.Error() != conflict.Error() {
		t.Fatalf("replayed conflict = %v, want %v", err, conflict)
	}
	current, err := p.Show(ctx, task.TaskID)
	if err != nil || current.Revision != next.Revision {
		t.Fatalf("current revision = %d, err=%v, want %d", current.Revision, err, next.Revision)
	}
}
