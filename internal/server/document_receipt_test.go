package server_test

import (
	"net/http"
	"testing"

	"github.com/dualface/kander/v2/api"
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
