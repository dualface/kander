package server

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestDocumentNamesNeedingEscapesRoundTrip(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	srv, httpServer, project := openCreationServer(t, FastTempDir(t), func() time.Time { return now })
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	card, err := project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "document-names", Title: "Document names", Language: "en", Large: true})
	testassert.NoErr(t, err)

	for _, name := range []string{"notes/a b.md", "说明/计划.md", "a#b%c.md"} {
		text := "# " + name + "\n"
		sum := sha256.Sum256([]byte(text))
		card, err = project.PutDocument(t.Context(), "", card.TaskID, api.Document{Path: name, Text: text, SHA256: hex.EncodeToString(sum[:]), ExpectedRevision: card.Revision}, nil)
		testassert.NoErr(t, err, "publish %q: %v", name, err)

		got, err := project.Document(t.Context(), card.TaskID, name)
		testassert.False(t, err != nil || got.Text != text || got.Path != name, "read %q: %+v %v", name, got, err)
	}
}
