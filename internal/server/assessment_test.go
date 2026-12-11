package server_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/issue"
)

func postWithProtocol(t *testing.T, f *fixture, path string, protocol int, key string, body any, wantStatus int) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(string(raw)))
	req.Header.Set(api.HeaderClientID, "host-a")
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(protocol))
	if key != "" {
		req.Header.Set(api.HeaderIdempotencyKey, key)
	}
	w := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(w, req)
	if w.Code != wantStatus {
		t.Fatalf("POST %s (proto %d) status = %d, want %d: %s", path, protocol, w.Code, wantStatus, w.Body.String())
	}
	return w
}

func TestServerAssessmentProtocolAndCreation(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	base := "/api/v1/projects/" + p.ID()

	// Protocol 10 without fields writes the three empty lines right after SIZE.
	w := postWithProtocol(t, f, base+"/tasks", api.ProtocolVersion, "k-new-empty", api.NewTask{
		Type: "chore", Slug: "p10-empty", Title: "P10 empty", Language: "en",
	}, http.StatusCreated)
	var created api.Task
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(created.Text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n") {
		t.Fatalf("protocol 10 missing empty assessment lines:\n%s", created.Text)
	}

	// Protocol 10 with fields derives SIZE.
	w = postWithProtocol(t, f, base+"/tasks", api.ProtocolVersion, "k-new-fields", api.NewTask{
		Type: "feature", Slug: "p10-fields", Title: "P10 fields", Language: "en",
		Difficulty: "hard", Risk: "high", Scale: "M",
	}, http.StatusCreated)
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if board.MetadataFrom(created.Text, board.FieldSize) != "large" ||
		board.MetadataFrom(created.Text, board.FieldDifficulty) != "hard" ||
		board.MetadataFrom(created.Text, board.FieldRisk) != "high" ||
		board.MetadataFrom(created.Text, board.FieldScale) != "M" {
		t.Fatalf("unexpected created card:\n%s", created.Text)
	}

	// Protocol 10 invalid value returns invalid_request.
	w = postWithProtocol(t, f, base+"/tasks", api.ProtocolVersion, "k-new-bad", api.NewTask{
		Type: "chore", Slug: "p10-bad", Title: "P10 bad", Language: "en",
		Difficulty: "impossible",
	}, http.StatusBadRequest)
	var apiErr api.Error
	if err := json.Unmarshal(w.Body.Bytes(), &apiErr); err != nil || apiErr.Code != api.CodeInvalidRequest {
		t.Fatalf("expected invalid_request, got %s", w.Body.String())
	}

	// Protocol 9 without fields receives legacy template without three lines.
	w = postWithProtocol(t, f, base+"/tasks", 9, "k-new-p9", api.NewTask{
		Type: "chore", Slug: "p9-legacy", Title: "P9 legacy", Language: "en",
	}, http.StatusCreated)
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(created.Text, "- DIFFICULTY:") || strings.Contains(created.Text, "- RISK:") || strings.Contains(created.Text, "- SCALE:") {
		t.Fatalf("protocol 9 peer should receive legacy template:\n%s", created.Text)
	}

	// Protocol 9 with fields is rejected with protocol_incompatible.
	w = postWithProtocol(t, f, base+"/tasks", 9, "k-new-p9-bad", api.NewTask{
		Type: "chore", Slug: "p9-fields", Title: "P9 fields", Language: "en",
		Difficulty: "standard",
	}, http.StatusPreconditionFailed)
	if err := json.Unmarshal(w.Body.Bytes(), &apiErr); err != nil || apiErr.Code != api.CodeProtocolIncompatible {
		t.Fatalf("expected protocol_incompatible, got %s", w.Body.String())
	}
}

func TestServerAssessmentImportProtocol(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	base := "/api/v1/projects/" + p.ID()

	makeSnap := func(num int) json.RawMessage {
		snap, err := issue.BuildImportSnapshot(issue.IssueSnapshot{
			Repository: issue.Repository{Host: "github.com", Owner: "acme", Name: "demo", URL: "https://github.com/acme/demo"},
			Number:     num,
			Title:      "Issue title",
			State:      "open",
			Author:     "alice",
			CreatedAt:  time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
			UpdatedAt:  time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC),
			Body:       "Body",
		})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := issue.MarshalImportSnapshot(snap)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	// Protocol 10 import with fields derives SIZE.
	w := postWithProtocol(t, f, base+"/issues/import", api.ProtocolVersion, "k-imp-10", api.IssueImport{
		Snapshot: makeSnap(101), Type: "bug", Language: "en",
		Difficulty: "hard", Risk: "high", Scale: "M",
	}, http.StatusOK)
	var imp issue.ImportResult
	if err := json.Unmarshal(w.Body.Bytes(), &imp); err != nil {
		t.Fatal(err)
	}
	task, err := p.Show(t.Context(), imp.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if board.MetadataFrom(task.Text, board.FieldSize) != "large" || board.MetadataFrom(task.Text, board.FieldScale) != "M" {
		t.Fatalf("protocol 10 imported card:\n%s", task.Text)
	}

	// Protocol 9 import without fields writes legacy template without three lines.
	w = postWithProtocol(t, f, base+"/issues/import", 9, "k-imp-9", api.IssueImport{
		Snapshot: makeSnap(102), Type: "bug", Language: "en",
	}, http.StatusOK)
	if err := json.Unmarshal(w.Body.Bytes(), &imp); err != nil {
		t.Fatal(err)
	}
	task9, err := p.Show(t.Context(), imp.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(task9.Text, "- DIFFICULTY:") {
		t.Fatalf("protocol 9 imported card should not carry assessment lines:\n%s", task9.Text)
	}
}

func TestServerPutDocumentDerivedSizeAndReplay(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()

	created, err := p.NewTask(ctx, "", api.NewTask{
		Type: "feature", Slug: "put-derive", Title: "Put derive", Language: "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	updatedText := strings.Replace(created.Text, "- DIFFICULTY:", "- DIFFICULTY: hard", 1)
	updatedText = strings.Replace(updatedText, "- RISK:", "- RISK: high", 1)
	updatedText = strings.Replace(updatedText, "- SCALE:", "- SCALE: M", 1)

	sum := sha256.Sum256([]byte(updatedText))
	doc := api.Document{
		Path:             "spec.md",
		Text:             updatedText,
		SHA256:           hex.EncodeToString(sum[:]),
		ExpectedRevision: created.Revision,
	}
	const key = "put-derive-key"
	put := func() api.Task {
		raw, _ := json.Marshal(doc)
		req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/api/v1/projects/"+p.ID()+"/tasks/"+created.TaskID+"/documents/spec.md", strings.NewReader(string(raw)))
		req.Header.Set(api.HeaderClientID, "host-a")
		req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		req.Header.Set(api.HeaderIdempotencyKey, key)
		w := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT status = %d: %s", w.Code, w.Body.String())
		}
		var out api.Task
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	first := put()
	if board.MetadataFrom(first.Text, board.FieldSize) != "large" {
		t.Fatalf("first PUT did not derive SIZE=large:\n%s", first.Text)
	}
	second := put()
	if second.Revision != first.Revision || second.Text != first.Text {
		t.Fatalf("replay mismatch: first rev=%d second rev=%d", first.Revision, second.Revision)
	}
}
