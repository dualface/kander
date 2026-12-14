//go:build unix

package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

func TestConfirmDoesNotReplayReceiptBeforeBoardCommit(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("directory write restriction cannot inject a rename failure as root")
	}
	dir := t.TempDir()
	s, h := openTest(t, dir, nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, card := prepareRequestCard(t, h.URL)
	proj, err := s.project(p.ID())
	if err != nil {
		t.Fatal(err)
	}
	cursor := mustHeadCursor(t, s.events)
	const key = "interrupted-confirmation"
	post := func(s *Server) *httptest.ResponseRecorder {
		return postRecoveryConfirmation(t, s, p.ID(), key, card)
	}
	// Only the rename into todo needs write access to this directory. Validation,
	// preparation and the earlier service receipt write can all finish.
	todo := filepath.Join(proj.board, "todo")
	if err = os.Chmod(todo, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(todo, 0o700) })
	first := post(s)
	var saved receipt
	found, err := readJSON(proj.root, scopedReceiptPath(confirmOperation+card.TaskID, key, ""), &saved)
	if err != nil || !found || saved.Status != receiptDone || saved.HTTP != http.StatusOK {
		t.Fatalf("failure did not reach the staged-success boundary: status=%q, HTTP=%d, found=%t, err=%v", saved.Status, saved.HTTP, found, err)
	}
	if _, err = os.Stat(filepath.Join(proj.board, "backlog", card.TaskID)); err != nil {
		t.Fatalf("card already left backlog: %v", err)
	}
	retry := post(s)
	for label, response := range map[string]*httptest.ResponseRecorder{"initial": first, "retry": retry} {
		var failure api.Error
		if response.Code != http.StatusServiceUnavailable || json.Unmarshal(response.Body.Bytes(), &failure) != nil || failure.Code != api.CodeNotReady {
			t.Errorf("%s returned HTTP %d: %.200s, want 503 not_ready", label, response.Code, response.Body.String())
		}
	}
	if got := mustReadEvents(t, s.events, proj.info.ID, cursor, 0); got.Reset || len(got.Events) != 0 {
		t.Fatalf("uncommitted confirmation emitted an event: %+v", got)
	}
	if err = os.Chmod(todo, 0o700); err != nil {
		t.Fatal(err)
	}
	h.Close()
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, h = openTest(t, dir, nil)
	replay := post(s)
	if replay.Code != http.StatusOK || replay.Body.String() != string(saved.Body)+"\n" {
		t.Fatalf("recovered reply changed: HTTP %d, %.200s", replay.Code, replay.Body.String())
	}
	c, err := client.New(h.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	p = c.Project(p.ID())
	page, err := p.Events(t.Context(), cursor, 0)
	if err != nil || page.Reset || len(page.Events) != 1 || page.Events[0].Type != api.EventTypeTaskConfirmed || page.Events[0].TaskID != card.TaskID {
		t.Fatalf("restart did not deliver recovered confirmation event seamlessly: %+v, %v", page, err)
	}
	list, err := p.List(t.Context(), "todo")
	if err != nil || len(list.Tasks) != 1 || list.Tasks[0].TaskID != card.TaskID || list.Tasks[0].Revision != card.Revision+1 {
		t.Fatalf("recovered list: %+v, %v", list, err)
	}
	shown, err := p.Show(t.Context(), card.TaskID)
	body, _ := board.SectionBody(shown.Text, board.SectionConfirmations)
	if actor, ok := board.LastConfirmer(shown.Text); err != nil || !ok || actor != "Alice" || strings.Contains(body, "\n") {
		t.Fatalf("recovered card confirmation: %q, %v", body, err)
	}
}

// End-to-end Unix regression for PMQA-002 (staged-commit unpublished-gate branch):
// starts from a pre-seeded pending confirm receipt (crash after pending before
// board tx), exercises real Lookup(pending) -> PendingTxCheck -> InspectApplied ->
// GateCheckPending -> real board.ConfirmRequest staging 200 OK + prepared journal
// tx -> rename failure returning transient 503 not_ready -> publication-gate
// refusal on retry -> real server restart & board.RecoverTransactions -> 200 OK
// replay of the exact staged response with a single confirmation record.
func TestConfirmPendingCrashRetryDoesNotReplayBeforeBoardCommit(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("directory write restriction cannot inject a rename failure as root")
	}
	dir := t.TempDir()
	s, h := openTest(t, dir, nil)
	t.Cleanup(func() { h.Close(); _ = s.Close() })
	p, card := prepareRequestCard(t, h.URL)
	proj, err := s.project(p.ID())
	if err != nil {
		t.Fatal(err)
	}

	const key = "pending-crash-interrupted-confirmation"
	op := confirmOperation + card.TaskID
	req := struct {
		Input api.Confirm
		Actor string
	}{api.Confirm{ExpectedRevision: card.Revision, ConfirmedBy: "Alice"}, "Alice"}
	rel := scopedReceiptPath(op, key, "")
	if err := writeJSON(proj.root, rel, receipt{
		Schema:    receiptSchema,
		Key:       key,
		Operation: op,
		Digest:    requestDigest(op, req),
		Status:    receiptPending,
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}

	cursor := mustHeadCursor(t, s.events)
	post := func(srv *Server) *httptest.ResponseRecorder {
		return postRecoveryConfirmation(t, srv, p.ID(), key, card)
	}
	todo := filepath.Join(proj.board, "todo")
	if err = os.Chmod(todo, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(todo, 0o700) })

	// Retry from persisted pending stages the 200 OK receipt inside the board tx,
	// fails the rename into todo with a real transient error, and Finish enforces
	// the unpublished-confirm gate (503 not_ready) without overwriting done.
	first := post(s)
	var saved receipt
	found, err := readJSON(proj.root, rel, &saved)
	if err != nil || !found || saved.Status != receiptDone || saved.HTTP != http.StatusOK {
		t.Fatalf("pending retry did not reach staged-success boundary: status=%q, HTTP=%d, found=%t, err=%v", saved.Status, saved.HTTP, found, err)
	}
	if _, err = os.Stat(filepath.Join(proj.board, "backlog", card.TaskID)); err != nil {
		t.Fatalf("card already left backlog: %v", err)
	}
	retry := post(s)
	for label, response := range map[string]*httptest.ResponseRecorder{"pending-retry": first, "second-retry": retry} {
		var failure api.Error
		if response.Code != http.StatusServiceUnavailable || json.Unmarshal(response.Body.Bytes(), &failure) != nil || failure.Code != api.CodeNotReady {
			t.Errorf("%s returned HTTP %d: %.200s, want 503 not_ready", label, response.Code, response.Body.String())
		}
	}
	if got := mustReadEvents(t, s.events, proj.info.ID, cursor, 0); got.Reset || len(got.Events) != 0 {
		t.Fatalf("uncommitted pending-retry confirmation emitted an event: %+v", got)
	}

	// Restore write permissions and restart server so real board recovery publishes
	// the staged confirmation transaction, then verify exact 200 OK replay.
	if err = os.Chmod(todo, 0o700); err != nil {
		t.Fatal(err)
	}
	h.Close()
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, h = openTest(t, dir, nil)
	replay := post(s)
	if replay.Code != http.StatusOK || replay.Body.String() != string(saved.Body)+"\n" {
		t.Fatalf("recovered pending-retry reply changed: HTTP %d, %.200s", replay.Code, replay.Body.String())
	}
	c, err := client.New(h.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	p = c.Project(p.ID())
	shown, err := p.Show(t.Context(), card.TaskID)
	if err != nil || shown.State != "todo" || shown.Revision != card.Revision+1 {
		t.Fatalf("recovered card = (state=%q, rev=%d, err=%v), want todo rev=%d", shown.State, shown.Revision, err, card.Revision+1)
	}
	body, _ := board.SectionBody(shown.Text, board.SectionConfirmations)
	if actor, ok := board.LastConfirmer(shown.Text); err != nil || !ok || actor != "Alice" || strings.Contains(body, "\n") {
		t.Fatalf("recovered card confirmation: %q, %v", body, err)
	}
}
