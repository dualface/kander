package server

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
)

func blockedSource(t *testing.T) (string, string) {
	t.Helper()
	source := v1Board(t)
	ids, _ := filepath.Glob(filepath.Join(source, "backlog", "*"))
	id := filepath.Base(ids[0])
	editSpec(t, source, "backlog", id, badPrerequisites)
	return source, id
}

func wantRejection(t *testing.T, err error, id string) {
	t.Helper()
	var apiErr *api.Error
	if !errors.As(err, &apiErr) || apiErr.Code != api.CodeBoardRejected || apiErr.Status != http.StatusUnprocessableEntity {
		t.Fatalf("a blocked import must be a board rejection: %v", err)
	}
	if !strings.Contains(apiErr.Message, "staged board fails check; nothing was published") || !strings.Contains(apiErr.Message, id) || !strings.Contains(apiErr.Message, importCheckHint) {
		t.Fatalf("the rejection must name the blocking card and the next step: %q", apiErr.Message)
	}
}

func TestImportRejectsABlockedBoardWithItsReason(t *testing.T) {
	source, id := blockedSource(t)
	s, h := openTest(t, t.TempDir(), nil)
	defer h.Close()
	defer s.Close()
	_, err := s.Import("demo", "", source)
	wantRejection(t, err, id)
}

func TestImportRouteStreamsTheReasonOfABlockedBoard(t *testing.T) {
	source, id := blockedSource(t)
	s, h := openTest(t, t.TempDir(), nil)
	defer h.Close()
	defer s.Close()
	status, _, lines, raw := streamImport(t, h.URL, s.adminToken, fmt.Sprintf(`{"project":"demo","from":%q}`, source))
	last := lines[len(lines)-1]
	if status != http.StatusOK || last.Error == nil || last.Status != http.StatusUnprocessableEntity || last.Error.Code != api.CodeBoardRejected || !strings.Contains(last.Error.Message, id) {
		t.Fatalf("status=%d body=%s", status, raw)
	}
	c, _ := client.New(h.URL, "host-b")
	_, err := c.ImportWithProgress(t.Context(), s.adminToken, api.ImportRequest{Project: "demo", From: source}, func(api.ImportProgress) {})
	wantRejection(t, err, id)
}

func TestImportRouteAnswersTheReasonOfABlockedBoardInOneJSON(t *testing.T) {
	source, id := blockedSource(t)
	s, h := openTest(t, t.TempDir(), nil)
	defer h.Close()
	defer s.Close()
	c, _ := client.New(h.URL, "host-b")
	_, err := c.Import(t.Context(), s.adminToken, api.ImportRequest{Project: "demo", From: source})
	wantRejection(t, err, id)
}

func TestImportNamesTheSourceBoardInsteadOfTheStagingCopy(t *testing.T) {
	source := v1Board(t)

	broken := filepath.Join(source, "backlog", "20261125-broken-task")
	if err := os.MkdirAll(broken, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "notes.md"), []byte("notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, h := openTest(t, t.TempDir(), nil)
	defer h.Close()
	defer s.Close()
	_, err := s.Import("demo", "", source)
	if !api.IsCode(err, api.CodeBoardRejected) || !strings.Contains(err.Error(), broken) || strings.Contains(err.Error(), s.data) {
		t.Fatalf("the refusal must name the source entry and never the data directory: %v", err)
	}
}
