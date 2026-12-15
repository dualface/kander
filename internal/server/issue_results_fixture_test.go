package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/remote"
)

type issueResultProvider struct {
	repository                issue.Repository
	mu                        sync.Mutex
	value                     issue.ResultRemote
	posts, closes             int
	postUnknown, closeUnknown bool
	postRejected              bool
	closeRejected             bool
}

func (p *issueResultProvider) ReadResult(context.Context, issue.Repository, int) (issue.ResultRemote, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	value := p.value
	value.Comments = slices.Clone(value.Comments)
	return value, nil
}
func (p *issueResultProvider) PostResult(_ context.Context, _ issue.Repository, _ int, body string) (issue.ResultComment, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.posts++
	if p.postRejected {
		return issue.ResultComment{}, &issue.ResultWriteRejection{Err: errors.New("definite provider refusal without an effect")}
	}
	comment := issue.ResultComment{ID: int64(100 + p.posts), AuthorID: p.value.ActorID, Body: body}
	p.value.Comments = append(p.value.Comments, comment)
	if p.postUnknown {
		return comment, errors.New("simulated lost provider response")
	}
	return comment, nil
}
func (p *issueResultProvider) CloseResult(context.Context, issue.Repository, int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closes++
	if p.closeRejected {
		return &issue.ResultWriteRejection{Err: errors.New("definite provider refusal to close")}
	}
	p.value.State, p.value.StateVersion = "closed", "42:closed"
	if p.closeUnknown {
		return errors.New("simulated lost close response")
	}
	return nil
}

type issueResultFixture struct {
	t                         *testing.T
	srv                       *Server
	http                      *httptest.Server
	infoID, cardID, sourceKey string
	repo                      issue.Repository
	provider                  *issueResultProvider
	a, b                      *remote.Session
	rootA, rootB              string
	ctxA, ctxB                context.Context
	intercept                 func(http.ResponseWriter, *http.Request, http.Handler) bool
}

func newIssueResultFixture(t *testing.T, legacy ...bool) *issueResultFixture {
	t.Helper()
	f := &issueResultFixture{t: t}
	f.repo = issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
	source := filepath.Join(t.TempDir(), "old-board")
	if err := boardInitIssueResultSource(t, source, f); err != nil {
		t.Fatal(err)
	}
	f.provider = &issueResultProvider{repository: f.repo, value: issue.ResultRemote{SourceKey: f.sourceKey, IssueID: 42, ActorID: 7, State: "open", StateVersion: "42:initial", Revision: "first", Comments: []issue.ResultComment{}}}
	if len(legacy) > 0 && legacy[0] {
		seedLegacyIssueResult(t, source, f)
	}
	srv, err := Open(Options{DataDir: filepath.Join(t.TempDir(), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	f.srv = srv
	imported, err := srv.Import("issue-results", "", source)
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	f.infoID = imported.Project.ID
	handler := srv.IndexDifferentialHandler(t)
	f.http = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.intercept != nil && f.intercept(w, r, handler) {
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { f.http.Close(); _ = f.srv.Close() })
	ca, _ := client.New(f.http.URL, "result-a")
	cb, _ := client.New(f.http.URL, "result-b")
	ca.Retries, cb.Retries = 0, 0
	f.a = &remote.Session{Client: ca, Project: ca.Project(f.infoID), Info: imported.Project, ServerURL: f.http.URL, Home: filepath.Join(t.TempDir(), "client-a")}
	f.b = &remote.Session{Client: cb, Project: cb.Project(f.infoID), Info: imported.Project, ServerURL: f.http.URL, Home: filepath.Join(t.TempDir(), "client-b")}
	for _, s := range []*remote.Session{f.a, f.b} {
		if err := os.MkdirAll(s.Home, 0700); err != nil {
			t.Fatal(err)
		}
	}
	f.rootA, err = f.a.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	f.rootB, err = f.b.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	f.ctxA = issue.WithRemoteResult(t.Context(), f.a, t.TempDir())
	f.ctxB = issue.WithRemoteResult(t.Context(), f.b, t.TempDir())
	return f
}
func boardInitIssueResultSource(t *testing.T, root string, f *issueResultFixture) error {
	store, err := board.OpenMemory()
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	snapshot, err := issue.BuildImportSnapshot(issue.IssueSnapshot{Repository: f.repo, Number: 42, Title: "Verify distributed result publication", State: "open", CreatedAt: time.Now(), UpdatedAt: time.Now(), FetchedAt: time.Now()})
	if err != nil {
		return err
	}
	imported, err := issue.PublishImportStore(t.Context(), store, snapshot, issue.ImportOptions{Language: "en"})
	if err != nil {
		return err
	}
	f.cardID, f.sourceKey = imported.TaskID, imported.SourceKey
	if err := store.Write(t.Context(), func(tx *board.Tx) error {
		s, err := tx.Snapshot(f.cardID)
		if err != nil {
			return err
		}
		text := strings.ReplaceAll(s.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "## SUMMARY", "## SUMMARY\n\nThe entire issue is resolved. Verified: go test ./...\nDelivery: "+strings.Repeat("a", 40)+"\n", 1)
		text = strings.Replace(text, "- RESULT:", "- RESULT: completed", 1)
		return tx.PutTaskRaw(f.cardID, "done", s.Revision, "fixture", true, text, "null")
	}); err != nil {
		return err
	}
	v1WriteFromStore(t, store, root)
	return nil
}
func (f *issueResultFixture) inspect(ctx context.Context, root string) issue.ResultInspection {
	f.t.Helper()
	value, err := issue.InspectResult(ctx, f.provider, root, f.repo, 42, f.cardID)
	if err != nil {
		f.t.Fatal(err)
	}
	return value
}
func resultFixtureProposal(inspection issue.ResultInspection) issue.ResultProposal {
	count := 0
	for _, card := range inspection.Cards {
		section, _ := board.SectionBody(card.Spec, "ACCEPTANCE_CRITERIA")
		for line := range strings.SplitSeq(section, "\n") {
			if strings.HasPrefix(line, "- [ ] ") || strings.HasPrefix(line, "- [x] ") {
				count++
			}
		}
	}
	outcomes := make([]string, count)
	for i := range outcomes {
		outcomes[i] = "met"
	}
	return issue.ResultProposal{Token: inspection.Token, Outcomes: outcomes, Checks: []issue.ResultCheck{{Command: "go test ./...", Status: "pass"}}, Body: "The issue is resolved. The recorded verification passed.", FullyResolved: true, ResolutionEvidence: "The entire issue is resolved."}
}

func (p *issueResultProvider) ResolveRepository(context.Context, string, string) (issue.Repository, error) {
	return p.repository, nil
}
func (p *issueResultProvider) ListIssues(context.Context, issue.Repository, issue.IssueQuery) (issue.IssuePage, error) {
	return issue.IssuePage{}, errors.New("unexpected list")
}
func (p *issueResultProvider) GetIssue(context.Context, issue.Repository, int, bool) (issue.IssueSnapshot, error) {
	return issue.IssueSnapshot{}, errors.New("unexpected issue read")
}

func seedLegacyIssueResult(t *testing.T, source string, f *issueResultFixture) {
	t.Helper()
	seedSrv, err := Open(Options{DataDir: filepath.Join(t.TempDir(), "legacy-seed"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = seedSrv.Close() }()
	imported, err := seedSrv.Import("legacy-seed", "", source)
	if err != nil {
		t.Fatal(err)
	}
	seedHTTP := httptest.NewServer(seedSrv.Handler())
	defer seedHTTP.Close()
	c, err := client.New(seedHTTP.URL, "legacy-seed")
	if err != nil {
		t.Fatal(err)
	}
	c.Retries = 0
	sess := &remote.Session{Client: c, Project: c.Project(imported.Project.ID), Info: imported.Project, ServerURL: seedHTTP.URL, Home: filepath.Join(t.TempDir(), "legacy-home")}
	if err := os.MkdirAll(sess.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := sess.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	ctx := issue.WithRemoteResult(t.Context(), sess, t.TempDir())
	inspection, err := issue.InspectResult(ctx, f.provider, root, f.repo, 42, f.cardID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := issue.ApplyResult(ctx, f.provider, root, f.repo, 42, f.cardID, resultFixtureProposal(inspection)); err != nil {
		t.Fatal(err)
	}
	state, err := sess.Project.IssueResult(t.Context(), api.IssueResultQuery{SourceKey: f.sourceKey, TaskID: f.cardID})
	if err != nil {
		t.Fatal(err)
	}
	keyJSON, err := json.Marshal(f.sourceKey)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(keyJSON)
	dst := filepath.Join(source, ".kander", "issue-results", "v1", hex.EncodeToString(sum[:]), "state.json")
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, append([]byte(state.Store), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}
