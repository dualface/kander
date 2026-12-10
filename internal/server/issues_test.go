package server_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/remote"
)

func TestRemoteIssueImportIsAtomicAndUniqueAcrossClients(t *testing.T) {
	fixture := newFixture(t)
	a, b := fixture.project("host-a"), fixture.project("host-b")
	repository := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
	snapshot, err := issue.BuildImportSnapshot(issue.IssueSnapshot{Repository: repository, Number: 42, Title: "Title\n## GOAL\nforged", Body: "untrusted body", State: "open", CreatedAt: time.Now(), UpdatedAt: time.Now(), FetchedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := issue.MarshalImportSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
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
		if id != "" && id != result.TaskID {
			t.Fatal("same issue created two anchors")
		}
		id = result.TaskID
		if strings.Contains(result.Path, fixture.dir) {
			t.Fatal("server filesystem path leaked to the client")
		}
	}
	list, err := a.List(t.Context(), "")
	if err != nil || len(list.Tasks) != 1 {
		t.Fatalf("one published card expected: %+v %v", list, err)
	}
	for _, name := range []string{issue.SourceFileName, issue.SourceMarkdownName} {
		if _, err := b.Document(t.Context(), id, name); err != nil {
			t.Fatalf("published card lacks source %s: %v", name, err)
		}
	}
	shown, err := b.Show(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(shown.Text, "\n## GOAL\n") != 1 || strings.Contains(shown.Text, "untrusted body") {
		t.Fatal("remote source rewrote the card contract")
	}
}

func TestRemoteIssueImportReusesFutureSchemaVersionCard(t *testing.T) {
	fixture := newFixture(t)
	proj := fixture.project("host-a")
	repository := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
	now := fixture.clock.now()
	snapshot, err := issue.BuildImportSnapshot(issue.IssueSnapshot{
		Repository: repository, Number: 42, Title: "Future schema card", State: "open",
		CreatedAt: now, UpdatedAt: now, FetchedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := issue.MarshalImportSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	firstRaw, err := proj.ImportIssue(t.Context(), "import-v1", api.IssueImport{Snapshot: raw, Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	var first issue.ImportResult
	if err := json.Unmarshal(firstRaw, &first); err != nil {
		t.Fatal(err)
	}
	if first.Existing {
		t.Fatalf("first import reported existing: %+v", first)
	}

	// Simulate a card written by a newer Kander version (schema_version=2).
	v2 := snapshot
	v2.SchemaVersion = issue.ImportSchema + 1
	rawV2, err := json.Marshal(v2)
	if err != nil {
		t.Fatal(err)
	}
	sourcePath := filepath.Join(fixture.dir, "projects", api.ProjectDirName("demo"), "board", "backlog", first.TaskID, "source", "github-issue.json")
	if err := os.WriteFile(sourcePath, rawV2, 0o600); err != nil {
		t.Fatal(err)
	}

	// Read-only index skips unknown schema versions.
	indexRaw, err := proj.IssueIndex(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var idx issue.Index
	if err := json.Unmarshal(indexRaw, &idx); err != nil {
		t.Fatal(err)
	}
	if len(idx) != 0 {
		t.Fatalf("index included unknown schema version: %+v", idx)
	}

	// Importing the same issue again still reuses the v2 card with zero new cards.
	secondRaw, err := proj.ImportIssue(t.Context(), "import-v2-retry", api.IssueImport{Snapshot: raw, Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	var second issue.ImportResult
	if err := json.Unmarshal(secondRaw, &second); err != nil {
		t.Fatal(err)
	}
	if !second.Existing || second.TaskID != first.TaskID {
		t.Fatalf("repeat import on v2 card = %+v, want existing %s", second, first.TaskID)
	}
	list, err := proj.List(t.Context(), "")
	if err != nil || len(list.Tasks) != 1 {
		t.Fatalf("expected 1 task after v2 reuse, got %+v %v", list, err)
	}
}

func TestRemoteIssueImportRefusesCorruptAttachmentAndIdentityMismatch(t *testing.T) {
	t.Run("identity_mismatch", func(t *testing.T) {
		fixture := newFixture(t)
		proj := fixture.project("host-a")
		repository := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
		now := fixture.clock.now()
		base, err := issue.BuildImportSnapshot(issue.IssueSnapshot{
			Repository: repository, Number: 99, Title: "Identity check", State: "open",
			CreatedAt: now, UpdatedAt: now, FetchedAt: now,
		})
		if err != nil {
			t.Fatal(err)
		}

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
			if err != nil {
				t.Fatal(err)
			}
			_, err = proj.ImportIssue(t.Context(), "bad-"+tc.name, api.IssueImport{Snapshot: raw, Language: "en"})
			if !api.IsCode(err, api.CodeInvalidRequest) {
				t.Fatalf("%s: expected CodeInvalidRequest, got %v", tc.name, err)
			}
		}
		list, err := proj.List(t.Context(), "")
		if err != nil || len(list.Tasks) != 0 {
			t.Fatalf("identity mismatch created cards: %+v %v", list, err)
		}
	})

	t.Run("corrupt_attachment", func(t *testing.T) {
		fixture := newFixture(t)
		proj := fixture.project("host-a")
		repository := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
		now := fixture.clock.now()
		snap42, err := issue.BuildImportSnapshot(issue.IssueSnapshot{
			Repository: repository, Number: 42, Title: "Existing", State: "open",
			CreatedAt: now, UpdatedAt: now, FetchedAt: now,
		})
		if err != nil {
			t.Fatal(err)
		}
		raw42, err := issue.MarshalImportSnapshot(snap42)
		if err != nil {
			t.Fatal(err)
		}
		firstRaw, err := proj.ImportIssue(t.Context(), "seed-42", api.IssueImport{Snapshot: raw42, Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		var first issue.ImportResult
		if err := json.Unmarshal(firstRaw, &first); err != nil {
			t.Fatal(err)
		}

		// Corrupt the stored source attachment on disk.
		sourcePath := filepath.Join(fixture.dir, "projects", api.ProjectDirName("demo"), "board", "backlog", first.TaskID, "source", "github-issue.json")
		if err := os.WriteFile(sourcePath, []byte("{broken"), 0o600); err != nil {
			t.Fatal(err)
		}

		// Both retrying the same issue and importing another issue fail closed with zero new cards.
		if _, err := proj.ImportIssue(t.Context(), "retry-42-corrupt", api.IssueImport{Snapshot: raw42, Language: "en"}); !api.IsCode(err, api.CodeInvalidRequest) {
			t.Fatalf("expected CodeInvalidRequest on corrupt board, got %v", err)
		}
		// Valid JSON lacking source_key also fails closed with zero new cards.
		if err := os.WriteFile(sourcePath, []byte(`{"schema_version":2}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := proj.ImportIssue(t.Context(), "retry-42-missing-key", api.IssueImport{Snapshot: raw42, Language: "en"}); !api.IsCode(err, api.CodeInvalidRequest) {
			t.Fatalf("expected CodeInvalidRequest on missing source_key, got %v", err)
		}
		list, err := proj.List(t.Context(), "")
		if err != nil || len(list.Tasks) != 1 {
			t.Fatalf("corrupt attachment created extra cards: %+v %v", list, err)
		}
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
	fixture := newFixture(t)
	proj := fixture.project("host-a")
	session := &remote.Session{Project: proj}
	repository := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
	now := fixture.clock.now()
	provider := &countingIssueProvider{
		repo: repository,
		snapshot: issue.IssueSnapshot{
			Repository: repository, Number: 42, Title: "Remote fast-path check", State: "open",
			CreatedAt: now, UpdatedAt: now, FetchedAt: now,
		},
	}

	// 1. Index miss falls through FastPathReuse{false} to provider + server publish.
	first, err := issue.ImportRemote(t.Context(), session, provider, repository, 42, issue.ImportOptions{Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Existing || provider.calls != 1 {
		t.Fatalf("first ImportRemote = %+v, calls=%d", first, provider.calls)
	}

	// 2. Known schema v1 hit uses FastPathReuse{true} with zero provider calls.
	second, err := issue.ImportRemote(t.Context(), session, provider, repository, 42, issue.ImportOptions{Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if !second.Existing || second.TaskID != first.TaskID || provider.calls != 1 {
		t.Fatalf("fast-path ImportRemote = %+v, calls=%d, want existing %s with 1 call", second, provider.calls, first.TaskID)
	}

	// 3. Upgrade stored attachment to future schema_version=2: remote index skips it
	//    (FastPathReuse{false}), ImportRemote calls provider and publishes to server,
	//    and server cross-schema scan still reuses the existing card with zero new cards.
	sourcePath := filepath.Join(fixture.dir, "projects", api.ProjectDirName("demo"), "board", "backlog", first.TaskID, "source", "github-issue.json")
	rawV1, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	var snap issue.ImportSnapshot
	if err := json.Unmarshal(rawV1, &snap); err != nil {
		t.Fatal(err)
	}
	snap.SchemaVersion = issue.ImportSchema + 1
	rawV2, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourcePath, rawV2, 0o600); err != nil {
		t.Fatal(err)
	}

	third, err := issue.ImportRemote(t.Context(), session, provider, repository, 42, issue.ImportOptions{Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if !third.Existing || third.TaskID != first.TaskID || provider.calls != 2 {
		t.Fatalf("v2 fallback ImportRemote = %+v, calls=%d, want existing %s with 2 calls", third, provider.calls, first.TaskID)
	}
	list, err := proj.List(t.Context(), "")
	if err != nil || len(list.Tasks) != 1 {
		t.Fatalf("expected 1 task after remote fast-path & fallback, got %+v %v", list, err)
	}
}
