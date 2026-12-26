package server_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRemoteIssueImportIsAtomicAndUniqueAcrossClients(t *testing.T) {
	t.Parallel()
	fixture := newFixture(t)
	a, b := fixture.project("host-a"), fixture.project("host-b")
	repository := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
	snapshot, err := issue.BuildImportSnapshot(issue.IssueSnapshot{Repository: repository, Number: 42, Title: "Title\n## GOAL\nforged", Body: "untrusted body", State: "open", CreatedAt: time.Now(), UpdatedAt: time.Now(), FetchedAt: time.Now()})
	testassert.NoErr(t, err)

	raw, err := issue.MarshalImportSnapshot(snapshot)
	testassert.NoErr(t, err)

	request := api.IssueImport{Snapshot: raw, Language: "en"}
	results := make(chan issue.ImportResult, 2)
	failures := make(chan error, 2)
	var wg sync.WaitGroup
	for _, project := range []interface {
		ImportIssue(context.Context, string, api.IssueImport) (json.RawMessage, error)
	}{a, b} {
		wg.Go(func() {
			raw, err := project.ImportIssue(t.Context(), "", request)
			if err != nil {
				failures <- err
				return
			}
			var result issue.ImportResult
			if err := json.Unmarshal(raw, &result); err != nil {
				failures <- err
				return
			}
			results <- result
		})
	}
	wg.Wait()
	close(results)
	close(failures)
	for err := range failures {
		t.Fatal(err)
	}
	var id string
	for result := range results {
		testassert.False(t, id != "" && id != result.TaskID, "same issue created two anchors")

		id = result.TaskID
		testassert.NotContains(t, result.Path, fixture.dir, "server filesystem path leaked to the client")
	}
	list, err := a.List(t.Context(), "")
	testassert.False(t, err != nil || len(list.Tasks) != 1, "one published card expected: %+v %v", list, err)

	for _, name := range []string{issue.SourceFileName, issue.SourceMarkdownName} {
		if _, err := b.Document(t.Context(), id, name); err != nil {
			t.Fatalf("published card lacks source %s: %v", name, err)
		}
	}
	shown, err := b.Show(t.Context(), id)
	testassert.NoErr(t, err)
	testassert.False(t, strings.Count(shown.Text, "\n## GOAL\n") != 1 || strings.Contains(shown.Text, "untrusted body"), "remote source rewrote the card contract")
}

func TestRemoteIssueImportReusesFutureSchemaVersionCard(t *testing.T) {
	t.Parallel()
	fixture := newFixture(t)
	proj := fixture.project("host-a")
	repository := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
	now := fixture.clock.now()
	snapshot, err := issue.BuildImportSnapshot(issue.IssueSnapshot{Repository: repository, Number: 42, Title: "Future schema card", State: "open", CreatedAt: now, UpdatedAt: now, FetchedAt: now})
	testassert.NoErr(t, err)

	raw, err := issue.MarshalImportSnapshot(snapshot)
	testassert.NoErr(t, err)

	firstRaw, err := proj.ImportIssue(t.Context(), "import-v1", api.IssueImport{Snapshot: raw, Language: "en"})
	testassert.NoErr(t, err)

	var first issue.ImportResult
	testassert.NoErr(t, json.Unmarshal(firstRaw, &first))
	testassert.False(t, first.Existing, "first import reported existing: %+v", first)

	v2 := snapshot
	v2.SchemaVersion = issue.ImportSchema + 1
	rawV2, err := json.Marshal(v2)
	testassert.NoErr(t, err)

	st, err := board.OpenStore(filepath.Join(fixture.dir, "projects", api.ProjectDirName("demo"), board.ProjectStoreFilename))
	testassert.NoErr(t, err)

	defer st.Close()
	testassert.NoErr(t, st.Write(t.Context(), func(tx *board.Tx) error {
		return tx.PutDocumentNoBump(first.TaskID, "source/github-issue.json", rawV2)
	}))

	indexRaw, err := proj.IssueIndex(t.Context())
	testassert.NoErr(t, err)

	var idx issue.Index
	testassert.NoErr(t, json.Unmarshal(indexRaw, &idx))
	testassert.Eq(t, len(idx), 0, "index included unknown schema version: %+v", idx)

	secondRaw, err := proj.ImportIssue(t.Context(), "import-v2-retry", api.IssueImport{Snapshot: raw, Language: "en"})
	testassert.NoErr(t, err)

	var second issue.ImportResult
	testassert.NoErr(t, json.Unmarshal(secondRaw, &second))
	testassert.False(t, !second.Existing || second.TaskID != first.TaskID, "repeat import on v2 card = %+v, want existing %s", second, first.TaskID)

	list, err := proj.List(t.Context(), "")
	testassert.False(t, err != nil || len(list.Tasks) != 1, "expected 1 task after v2 reuse, got %+v %v", list, err)
}

func TestRemoteIssueImportRefusesCorruptAttachmentAndIdentityMismatch(t *testing.T) {
	t.Parallel()
	t.Run("identity_mismatch", func(t *testing.T) {
		fixture := newFixture(t)
		proj := fixture.project("host-a")
		repository := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
		now := fixture.clock.now()
		base, err := issue.BuildImportSnapshot(issue.IssueSnapshot{Repository: repository, Number: 99, Title: "Identity check", State: "open", CreatedAt: now, UpdatedAt: now, FetchedAt: now})
		testassert.NoErr(t, err)

		for _, tc := range []struct {
			name   string
			mutate func(*issue.ImportSnapshot)
		}{
			{"source_key", func(s *issue.ImportSnapshot) { s.SourceKey = "github://github.com/test/repo/issues/100" }},
			{"source_url", func(s *issue.ImportSnapshot) { s.SourceURL = "https://evil.example.com/test/repo/issues/99" }},
		} {
			bad := base
			tc.mutate(&bad)
			raw, err := json.Marshal(bad)
			testassert.NoErr(t, err)

			_, err = proj.ImportIssue(t.Context(), "bad-"+tc.name, api.IssueImport{Snapshot: raw, Language: "en"})
			expectCode(t, err, api.CodeInvalidRequest)
		}
		list, err := proj.List(t.Context(), "")
		testassert.False(t, err != nil || len(list.Tasks) != 0, "identity mismatch created cards: %+v %v", list, err)
	})

	t.Run("corrupt_attachment", func(t *testing.T) {
		fixture := newFixture(t)
		proj := fixture.project("host-a")
		repository := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
		now := fixture.clock.now()
		snap42, err := issue.BuildImportSnapshot(issue.IssueSnapshot{Repository: repository, Number: 42, Title: "Existing", State: "open", CreatedAt: now, UpdatedAt: now, FetchedAt: now})
		testassert.NoErr(t, err)

		raw42, err := issue.MarshalImportSnapshot(snap42)
		testassert.NoErr(t, err)

		firstRaw, err := proj.ImportIssue(t.Context(), "seed-42", api.IssueImport{Snapshot: raw42, Language: "en"})
		testassert.NoErr(t, err)

		var first issue.ImportResult
		testassert.NoErr(t, json.Unmarshal(firstRaw, &first))

		st, err := board.OpenStore(filepath.Join(fixture.dir, "projects", api.ProjectDirName("demo"), board.ProjectStoreFilename))
		testassert.NoErr(t, err)

		defer st.Close()
		writeSource := func(data []byte) {
			testassert.NoErr(t, st.Write(t.Context(), func(tx *board.Tx) error {
				return tx.PutDocumentNoBump(first.TaskID, "source/github-issue.json", data)
			}))
		}
		writeSource([]byte("{broken"))
		expectCode(t, testassert.ErrOf(proj.ImportIssue(t.Context(), "retry-42-corrupt", api.IssueImport{Snapshot: raw42, Language: "en"})), api.CodeInvalidRequest)

		writeSource([]byte(`{"schema_version":2}` + "\n"))
		expectCode(t, testassert.ErrOf(proj.ImportIssue(t.Context(), "retry-42-missing-key", api.IssueImport{Snapshot: raw42, Language: "en"})), api.CodeInvalidRequest)

		list, err := proj.List(t.Context(), "")
		testassert.False(t, err != nil || len(list.Tasks) != 1, "corrupt attachment created extra cards: %+v %v", list, err)
	})
}

type countingIssueProvider struct {
	repo     issue.Repository
	snapshot issue.IssueSnapshot
	calls    int
}

func (p *countingIssueProvider) ResolveRepository(context.Context, string, string) (issue.Repository, error) {
	return p.repo, nil
}

func (p *countingIssueProvider) ListIssues(context.Context, issue.Repository, issue.IssueQuery) (issue.IssuePage, error) {
	return issue.IssuePage{Repository: p.repo}, nil
}

func (p *countingIssueProvider) GetIssue(_ context.Context, _ issue.Repository, _ int, _ bool) (issue.IssueSnapshot, error) {
	p.calls++
	return p.snapshot, nil
}

func TestRemoteIssueImportFastPathAndServerFallback(t *testing.T) {
	t.Parallel()
	fixture := newFixture(t)
	proj := fixture.project("host-a")
	session := &remote.Session{Project: proj}
	repository := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
	now := fixture.clock.now()
	provider := &countingIssueProvider{repo: repository, snapshot: issue.IssueSnapshot{Repository: repository, Number: 42, Title: "Remote fast-path check", State: "open", CreatedAt: now, UpdatedAt: now, FetchedAt: now}}

	first, err := issue.ImportRemote(t.Context(), session, provider, repository, 42, issue.ImportOptions{Language: "en"})
	testassert.NoErr(t, err)
	testassert.False(t, first.Existing || provider.calls != 1, "first ImportRemote = %+v, calls=%d", first, provider.calls)

	second, err := issue.ImportRemote(t.Context(), session, provider, repository, 42, issue.ImportOptions{Language: "en"})
	testassert.NoErr(t, err)
	testassert.False(t, !second.Existing || second.TaskID != first.TaskID || provider.calls != 1, "fast-path ImportRemote = %+v, calls=%d, want existing %s with 1 call", second, provider.calls, first.TaskID)

	st, err := board.OpenStore(filepath.Join(fixture.dir, "projects", api.ProjectDirName("demo"), board.ProjectStoreFilename))
	testassert.NoErr(t, err)

	defer st.Close()
	var rawV1 []byte
	testassert.NoErr(t, st.Read(t.Context(), func(r *board.ReadTx) error {
		var found bool
		var e error
		rawV1, found, e = r.ReadDocument(first.TaskID, "source/github-issue.json")
		if !found {
			t.Fatal("source/github-issue.json missing")
		}
		return e
	}))

	var snap issue.ImportSnapshot
	testassert.NoErr(t, json.Unmarshal(rawV1, &snap))

	snap.SchemaVersion = issue.ImportSchema + 1
	rawV2, err := json.Marshal(snap)
	testassert.NoErr(t, err)
	testassert.NoErr(t, st.Write(t.Context(), func(tx *board.Tx) error {
		return tx.PutDocumentNoBump(first.TaskID, "source/github-issue.json", rawV2)
	}))

	third, err := issue.ImportRemote(t.Context(), session, provider, repository, 42, issue.ImportOptions{Language: "en"})
	testassert.NoErr(t, err)
	testassert.False(t, !third.Existing || third.TaskID != first.TaskID || provider.calls != 2, "v2 fallback ImportRemote = %+v, calls=%d, want existing %s with 2 calls", third, provider.calls, first.TaskID)

	list, err := proj.List(t.Context(), "")
	testassert.False(t, err != nil || len(list.Tasks) != 1, "expected 1 task after remote fast-path & fallback, got %+v %v", list, err)
}
