package server_test

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestDeliveryIsBoundToContentAndExecution(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	card := todoTask(t, a, "delivery-fence")
	grant, err := claim(t, a, card.TaskID, "host-a")
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	commit := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	value := stageDelivery(t, a, grant, commit)
	_, err = a.PutDocument(t.Context(), "", card.TaskID, api.Document{Path: "progress.md", Text: "Later content", ExpectedRevision: value.CardRevision}, &proof)
	testassert.NoErr(t, err)

	_, err = a.Move(t.Context(), "stale-delivery", card.TaskID, api.Move{State: "review", DeliveryCommit: commit}, &proof)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	f.clock.advance(91 * time.Second)
	successor, err := b.Takeover(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "successor", Owner: "codex", Decision: "explicit takeover", ExpectedGeneration: 1})
	testassert.NoErr(t, err)

	_, err = a.PublishDelivery(t.Context(), "late-delivery", value, proof)
	expectCode(t, err, api.CodeTakenOver)

	_, err = b.Move(t.Context(), "old-generation-delivery", card.TaskID, api.Move{State: "review", DeliveryCommit: commit}, &client.Claim{Token: successor.Token, Generation: successor.Claim.Generation})
	expectCode(t, err, api.CodeEvidenceIncomplete)
}

func TestMissingTaskReadsAreNotFound(t *testing.T) {
	t.Parallel()
	f, logs := startLogged(t, &clock{})
	p := f.project("host-a")
	const missing = "20261128-missing-task"
	_, showErr := p.Show(t.Context(), missing)
	_, documentErr := p.Document(t.Context(), missing, "report.md")
	_, decisionsErr := p.Decisions(t.Context(), missing)
	for name, err := range map[string]error{"show": showErr, "document": documentErr, "decisions": decisionsErr} {
		var e *api.Error
		testassert.False(t, !errors.As(err, &e) || e.Code != api.CodeNotFound || e.Status != http.StatusNotFound || e.BoardCode != "board.task_does_not_exist", "%s: %#v", name, err)
	}
	if text := logs.String(); strings.Contains(text, "level=ERROR") || strings.Contains(text, "request failed") {
		t.Fatalf("missing task reads logged an internal failure:\n%s", text)
	}
}

func stageDelivery(t *testing.T, project *client.Project, grant api.ClaimGrant, commit string) api.DeliveryEvidence {
	t.Helper()
	card, err := project.Show(t.Context(), grant.Task.TaskID)
	testassert.NoErr(t, err)

	value := api.DeliveryEvidence{TaskID: card.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, CardRevision: card.Revision, Commit: commit, Ref: api.DeliveryRef(project.ID(), card.TaskID, grant.Claim.Generation, commit), Remote: "git@example.invalid:demo.git", ObservedAt: time.Now().UTC()}
	value, err = project.PublishDelivery(t.Context(), "", value, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation})
	testassert.NoErr(t, err)

	return value
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func startLogged(t *testing.T, c *clock) (*fixture, *lockedBuffer) {
	t.Helper()
	logs := &lockedBuffer{}
	dir := server.FastTempDir(t)
	s, err := server.Open(server.Options{DataDir: dir, TTL: 90 * time.Second, RenewInterval: 15 * time.Second, Now: c.now, Logger: slog.New(slog.NewTextHandler(logs, nil)), Version: "test"})
	testassert.NoErr(t, err)

	f := &fixture{t: t, dir: dir, clock: c, srv: s, http: httptest.NewServer(s.IndexDifferentialHandler(t))}
	t.Cleanup(f.stop)
	return f, logs
}

func notApplicable() map[string]string {
	return map[string]string{"PMQA": "N/A: coordinator fixture", "Security": "N/A: repository policy"}
}
