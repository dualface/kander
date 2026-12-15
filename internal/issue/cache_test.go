package issue

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/issueimport"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func cacheTestSnapshot(number int, fetchedAt time.Time) IssueSnapshot {
	return IssueSnapshot{
		Repository: Repository{
			Host: "github.com", Owner: "dualface", Name: "kander",
			URL: "https://github.com/dualface/kander", Remote: "origin",
		},
		Number:         number,
		Title:          "issue " + strconv.Itoa(number),
		Body:           "body " + strconv.Itoa(number),
		State:          "open",
		Author:         "alice",
		Labels:         []string{"bug"},
		CreatedAt:      time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		UpdatedAt:      time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC),
		CommentsLoaded: true,
		Comments:       []IssueComment{{Author: "bob", Body: "confirmed", CreatedAt: time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)}},
		FetchedAt:      fetchedAt,
	}
}

func TestCachedSnapshotRoundTrip(t *testing.T) {
	root := t.TempDir()
	snapshot := cacheTestSnapshot(42, time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC))
	snapshot.Body = "\x1b[31mred\x1b[0m body"
	testassert.NoErr(t, WriteCachedSnapshot(root, snapshot, DefaultCacheBounds()), "write")

	path, err := CacheFilePath(root, snapshot.Repository, 42)
	testassert.NoErr(t, err, "path")
	directory := filepath.Join(root, ".kander", "caches", "issues", "v1")
	testassert.Eq(t, filepath.Dir(path), directory, "path")
	key, err := snapshot.Repository.IssueSourceKey(42)
	testassert.NoErr(t, err)
	sum := sha256.Sum256([]byte(key))
	if want := hex.EncodeToString(sum[:]) + ".json"; filepath.Base(path) != want {
		t.Fatalf("file name=%s want %s", filepath.Base(path), want)
	}
	if runtime.GOOS != "windows" {
		file, err := os.Stat(path)
		testassert.NoErr(t, err)
		testassert.Eq(t, file.Mode().Perm(), 0o600, "cache file mode")
		dir, err := os.Stat(directory)
		testassert.NoErr(t, err)
		testassert.Eq(t, dir.Mode().Perm(), 0o700, "cache directory mode")
	}

	got, ok := ReadCachedSnapshot(root, snapshot.Repository, 42)
	testassert.True(t, ok, "a written snapshot must read back")
	testassert.False(t, got.Number != 42 || got.Title != snapshot.Title || got.State != snapshot.State, "snapshot=%+v", got)
	testassert.NotContains(t, got.Body, "\x1b", "cached body kept a control sequence")
	testassert.False(t, len(got.Comments) != 1 || got.Comments[0].Author != "bob" || got.Comments[0].Body != "confirmed", "comments=%+v", got.Comments)
	testassert.True(t, got.FetchedAt.Equal(snapshot.FetchedAt), "fetched at=%s want %s", got.FetchedAt, snapshot.FetchedAt)
	testassert.NotEq(t, SnapshotDigest(got), "", "digest must be derived from the content")
}

func TestCacheFilePathRejectsInvalidIdentity(t *testing.T) {
	root := t.TempDir()
	repository := cacheTestSnapshot(1, time.Now()).Repository
	repository.URL = "https://evil.example/dualface/kander"
	testassert.Err(t, testassert.ErrOf(CacheFilePath(root, repository, 1)), "a repository whose URL contradicts its identity must be refused")
	testassert.Err(t, testassert.ErrOf(CacheFilePath(root, repository, 0)), "a non-positive issue number must be refused")
}

func TestReadCachedSnapshotMissesAreSilent(t *testing.T) {
	root := t.TempDir()
	snapshot := cacheTestSnapshot(42, time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC))
	testassert.NoErr(t, WriteCachedSnapshot(root, snapshot, DefaultCacheBounds()), "write")
	path, err := CacheFilePath(root, snapshot.Repository, 42)
	testassert.NoErr(t, err)
	original, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	testassert.True(t, testassert.OkOf(ReadCachedSnapshot(root, snapshot.Repository, 42)), "the stored snapshot must hit")
	testassert.False(t, testassert.OkOf(ReadCachedSnapshot(root, snapshot.Repository, 41)), "an unknown issue must miss")
	other := snapshot.Repository
	other.Owner = "someone-else"
	testassert.False(t, testassert.OkOf(ReadCachedSnapshot(root, other, 42)), "another repository identity must miss")

	mutate := func(t *testing.T, change func(*CachedSnapshot)) []byte {
		t.Helper()
		record := testkit.UnmarshalJSON[CachedSnapshot](t, original)
		change(&record)
		data, err := marshalCachedSnapshot(record)
		testassert.NoErr(t, err)
		return data
	}
	cases := []struct {
		name   string
		mutate func(*CachedSnapshot)
		data   []byte
	}{
		{name: "unknown cache version", mutate: func(record *CachedSnapshot) { record.SchemaVersion = CacheSchema + 1 }},
		{name: "unknown snapshot version", mutate: func(record *CachedSnapshot) { record.Snapshot.SchemaVersion = ImportSchema + 1 }},
		{name: "wrong source key", mutate: func(record *CachedSnapshot) {
			record.SourceKey = "github://github.com/dualface/kander/issues/41"
		}},
		{name: "missing digest", mutate: func(record *CachedSnapshot) { record.Digest = "" }},
		{name: "digest mismatch", mutate: func(record *CachedSnapshot) { record.Digest = "0000" }},
		{name: "number mismatch", mutate: func(record *CachedSnapshot) { record.Snapshot.Issue.Number = 41 }},
		{name: "broken timestamp", mutate: func(record *CachedSnapshot) { record.Snapshot.Issue.CreatedAt = "yesterday" }},
		{name: "over-limit body", mutate: func(record *CachedSnapshot) {
			record.Snapshot.Issue.Body = strings.Repeat("x", MaxIssueBodyBytes+1)
		}},
		{name: "damaged record", data: []byte("{\"schema_version\": ")},
		{name: "oversized file", data: []byte(strings.Repeat("x", MaxCacheFileBytes+1))},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			data := test.data
			if data == nil {
				data = mutate(t, test.mutate)
			}
			testassert.NoErr(t, os.WriteFile(path, data, 0o600))
			testassert.False(t, testassert.OkOf(ReadCachedSnapshot(root, snapshot.Repository, 42)), "a damaged cache entry must miss")
		})
	}
	testassert.NoErr(t, os.WriteFile(path, original, 0o600))
	testassert.True(t, testassert.OkOf(ReadCachedSnapshot(root, snapshot.Repository, 42)), "the restored snapshot must hit")
}

func TestSnapshotFromImportRerunsTheSanitizer(t *testing.T) {
	record, err := BuildImportSnapshot(cacheTestSnapshot(42, time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC)))
	testassert.NoErr(t, err, "build")
	record.Issue.Body = "\x1b[31mred\x1b[0m \x1b]8;;https://evil.example\x07link\x1b]8;;\x07"
	record.Comments[0].Body = "lines\x1b[2J"
	got, err := SnapshotFromImport(record)
	testassert.NoErr(t, err, "read back")
	for _, text := range []string{got.Body, got.Comments[0].Body} {
		testassert.False(t, strings.Contains(text, "\x1b") || strings.Contains(text, "evil.example"), "sanitizer did not rerun: %q", text)
	}
	record, err = BuildImportSnapshot(cacheTestSnapshot(42, time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC)))
	testassert.NoErr(t, err)
	record.Issue.Body = strings.Repeat("x", MaxIssueBodyBytes+1)
	testassert.Err(t, testassert.ErrOf(SnapshotFromImport(record)), "an over-limit stored body must be rejected instead of truncated")
}

func TestUnmarshalImportSnapshotValidatesTheHeader(t *testing.T) {
	record, err := BuildImportSnapshot(cacheTestSnapshot(42, time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC)))
	testassert.NoErr(t, err)
	data, err := MarshalImportSnapshot(record)
	testassert.NoErr(t, err)
	decoded, err := UnmarshalImportSnapshot(data)
	testassert.False(t, err != nil || decoded.SourceKey != record.SourceKey || decoded.Issue.Number != 42, "decoded=%+v err=%v", decoded, err)
	testassert.Err(t, testassert.ErrOf(UnmarshalImportSnapshot([]byte("{"))), "damaged JSON must be rejected")
	record.SchemaVersion = ImportSchema + 1
	data, err = MarshalImportSnapshot(record)
	testassert.NoErr(t, err)
	testassert.Err(t, testassert.ErrOf(UnmarshalImportSnapshot(data)), "an unknown schema version must be rejected")
	record.SchemaVersion = ImportSchema
	record.SourceKey = ""
	data, err = MarshalImportSnapshot(record)
	testassert.NoErr(t, err)
	testassert.Err(t, testassert.ErrOf(UnmarshalImportSnapshot(data)), "a missing source key must be rejected")
}

func TestCacheWriteReplacesOneIssue(t *testing.T) {
	root := t.TempDir()
	for _, body := range []string{"first", "second"} {
		snapshot := cacheTestSnapshot(42, time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC))
		snapshot.Body = body
		testassert.NoErr(t, WriteCachedSnapshot(root, snapshot, DefaultCacheBounds()), "write %s", body)
	}
	directory := filepath.Join(root, ".kander", "caches", "issues", "v1")
	entries, err := os.ReadDir(directory)
	testassert.NoErr(t, err)
	testassert.Eq(t, len(entries), 1, "one issue must map to one file")
	got, ok := ReadCachedSnapshot(root, cacheTestSnapshot(42, time.Now()).Repository, 42)
	testassert.False(t, !ok || got.Body != "second", "snapshot=%+v ok=%v", got, ok)
}

func TestPruneEvictsTheOldestByEntryCount(t *testing.T) {
	root := t.TempDir()
	repository := cacheTestSnapshot(1, time.Now()).Repository
	bounds := CacheBounds{MaxEntries: 2, MaxBytes: MaxCacheBytes}
	for index, number := range []int{1, 2, 3} {
		snapshot := cacheTestSnapshot(number, time.Date(2026, 9, 11, 0, index, 0, 0, time.UTC))
		testassert.NoErr(t, WriteCachedSnapshot(root, snapshot, bounds), "write %d", number)
	}
	testassert.False(t, testassert.OkOf(ReadCachedSnapshot(root, repository, 1)), "the oldest entry survived the count bound")
	for _, number := range []int{2, 3} {
		testassert.True(t, testassert.OkOf(ReadCachedSnapshot(root, repository, number)), "issue %d must survive the count bound", number)
	}
}

func TestPruneEvictsTheOldestByTotalBytes(t *testing.T) {
	root := t.TempDir()
	repository := cacheTestSnapshot(1, time.Now()).Repository
	directory := filepath.Join(root, ".kander", "caches", "issues", "v1")
	write := func(number, minute int, bounds CacheBounds) {
		t.Helper()
		snapshot := cacheTestSnapshot(number, time.Date(2026, 9, 11, 0, minute, 0, 0, time.UTC))
		snapshot.Body = strings.Repeat("x", 4000)
		testassert.NoErr(t, WriteCachedSnapshot(root, snapshot, bounds), "write %d", number)
	}
	write(1, 0, CacheBounds{})
	entries, err := os.ReadDir(directory)
	testassert.False(t, err != nil || len(entries) != 1, "entries=%v err=%v", entries, err)
	info, err := entries[0].Info()
	testassert.NoErr(t, err)
	// Two records fit into the bound, three do not, so the oldest one has to go.
	bounds := CacheBounds{MaxEntries: MaxCachedIssues, MaxBytes: 2*info.Size() + 1}
	write(2, 1, bounds)
	write(3, 2, bounds)
	testassert.False(t, testassert.OkOf(ReadCachedSnapshot(root, repository, 1)), "the oldest entry survived the byte bound")
	for _, number := range []int{2, 3} {
		testassert.True(t, testassert.OkOf(ReadCachedSnapshot(root, repository, number)), "issue %d must survive the byte bound", number)
	}
	var total int64
	entries, err = os.ReadDir(directory)
	testassert.NoErr(t, err)
	for _, entry := range entries {
		info, err := entry.Info()
		testassert.NoErr(t, err)
		total += info.Size()
	}
	testassert.False(t, total > bounds.MaxBytes, "cache total=%d exceeds the bound %d", total, bounds.MaxBytes)
}

func listStub() *stubResolver {
	repository := Repository{
		Host: "github.com", Owner: "dualface", Name: "kander",
		URL: "https://github.com/dualface/kander", Private: false, Remote: "origin",
	}
	return &stubResolver{
		repository: repository,
		page: IssuePage{
			Repository: repository,
			Limit:      30,
			Issues: []IssueSummary{
				{Number: 42, Title: "Fix the widget crash", State: "open", URL: "https://github.com/dualface/kander/issues/42",
					Labels: []string{"bug", "help wanted"}, UpdatedAt: time.Date(2026, 9, 11, 2, 3, 0, 0, time.UTC)},
				{Number: 41, Title: "Docs", State: "closed", UpdatedAt: time.Date(2026, 9, 10, 1, 0, 0, 0, time.UTC)},
			},
		},
	}
}

func showStub() *stubResolver {
	repository := Repository{
		Host: "github.com", Owner: "dualface", Name: "kander",
		URL: "https://github.com/dualface/kander", Remote: "origin",
	}
	return &stubResolver{
		repository: repository,
		snapshot: IssueSnapshot{
			Repository: repository,
			Number:     42, Title: "Fix the widget crash", State: "open",
			Author: "alice", URL: "https://github.com/dualface/kander/issues/42",
			Labels: []string{"bug"}, Assignees: []string{"bob"},
			Body:           "Steps to reproduce:\n\n1. open the board\n",
			CreatedAt:      time.Date(2026, 9, 10, 1, 0, 0, 0, time.UTC),
			UpdatedAt:      time.Date(2026, 9, 11, 2, 3, 0, 0, time.UTC),
			FetchedAt:      time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC),
			CommentsLoaded: true,
			Comments: []IssueComment{
				{Author: "carol", Body: "Confirmed on Linux.", CreatedAt: time.Date(2026, 9, 11, 2, 10, 0, 0, time.UTC)},
			},
		},
	}
}

func TestIssueListTextOutput(t *testing.T) {
	stub := listStub()
	code, stdout, stderr := runIssue(t, stub, "list")
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	for _, want := range []string{"#42", "open", "Fix the widget crash", "bug, help wanted", "更新于", "2 个 Issue"} {
		testassert.Contains(t, stdout, want, "stdout missing")
	}
	testassert.False(t, stub.listCalls != 1 || stub.listQuery.Limit != DefaultIssueLimit || stub.listQuery.State != IssueStateOpen, "query=%+v calls=%d", stub.listQuery, stub.listCalls)
	testassert.Eq(t, stub.explicit, "", "explicit")
}

func TestIssueListPassesFilters(t *testing.T) {
	stub := listStub()
	code, _, stderr := runIssue(t, stub, "list", "--repo", "acme/tool", "--state", "closed", "--label", "bug", "--label", "docs", "--search", "crash", "--limit", "5")
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	testassert.Eq(t, stub.explicit, "acme/tool", "explicit")
	query := stub.listQuery
	testassert.False(t, query.State != IssueStateClosed || query.Search != "crash" || query.Limit != 5 || len(query.Labels) != 2, "query=%+v", query)
}

func TestIssueListAcceptsInlineOptionValues(t *testing.T) {
	stub := listStub()
	code, _, stderr := runIssue(t, stub, "list", "--repo=acme/tool", "--state=closed", "--label=bug", "--search=crash", "--limit=5")
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	testassert.Eq(t, stub.explicit, "acme/tool", "explicit")
	query := stub.listQuery
	testassert.False(t, query.State != IssueStateClosed || query.Search != "crash" || query.Limit != 5 || len(query.Labels) != 1 || query.Labels[0] != "bug", "query=%+v", query)
}

func TestIssueListMoreSummary(t *testing.T) {
	stub := listStub()
	stub.page.More = true
	stub.page.Limit = 1
	code, stdout, stderr := runIssue(t, stub, "list", "--limit", "1")
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	testassert.Contains(t, stdout, "上限 1", "stdout")
}

func TestIssueListJSONOutput(t *testing.T) {
	stub := listStub()
	code, stdout, stderr := runIssue(t, stub, "list", "--json")
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	decoded := testkit.UnmarshalJSON[struct {
		Repository struct {
			Owner string `json:"owner"`
			URL   string `json:"url"`
		} `json:"repository"`
		Issues []struct {
			Number    int      `json:"number"`
			Title     string   `json:"title"`
			State     string   `json:"state"`
			Labels    []string `json:"labels"`
			UpdatedAt string   `json:"updated_at"`
		} `json:"issues"`
		Limit int  `json:"limit"`
		More  bool `json:"more"`
	}](t, []byte(stdout))
	testassert.False(t, decoded.Repository.Owner != "dualface" || decoded.Repository.URL != "https://github.com/dualface/kander", "repository=%+v", decoded.Repository)
	testassert.False(t, len(decoded.Issues) != 2 || decoded.Issues[0].Number != 42 || decoded.Issues[0].UpdatedAt != "2026-09-11T02:03:00Z", "issues=%+v", decoded.Issues)
	testassert.False(t, decoded.Limit != 30 || decoded.More, "limit=%d more=%v", decoded.Limit, decoded.More)
}

func TestIssueListUsageErrors(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		match string
	}{
		{"bad state", []string{"list", "--state", "merged"}, "无效的 Issue 查询"},
		{"bad limit", []string{"list", "--limit", "many"}, "--limit"},
		{"limit too big", []string{"list", "--limit", "500"}, "limit"},
		{"unknown flag", []string{"list", "--nope"}, "--nope"},
		{"missing label value", []string{"list", "--label"}, "--label"},
		{"empty repo", []string{"list", "--repo="}, "--repo"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stub := listStub()
			code, _, stderr := runIssue(t, stub, test.args...)
			testassert.Eq(t, code, 2, "code=%d stderr=%q", code, stderr)
			testassert.Contains(t, stderr, test.match, "stderr missing")
			testassert.False(t, stub.listCalls != 0 || stub.calls != 0, "provider reached on a usage error: %d/%d", stub.listCalls, stub.calls)
		})
	}
}

func TestIssueShowTextOutput(t *testing.T) {
	stub := showStub()
	code, stdout, stderr := runIssue(t, stub, "show", "42", "--comments")
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	for _, want := range []string{"#42", "Fix the widget crash", "alice", "bug", "bob", "Steps to reproduce", "评论: 1", "@carol", "Confirmed on Linux."} {
		testassert.Contains(t, stdout, want, "stdout missing")
	}
	testassert.False(t, stub.issueCalls != 1 || stub.issueNumber != 42 || !stub.withComments, "calls=%d number=%d comments=%v", stub.issueCalls, stub.issueNumber, stub.withComments)
}

func TestIssueShowWithoutComments(t *testing.T) {
	stub := showStub()
	stub.snapshot.Comments = nil
	stub.snapshot.CommentsLoaded = false
	code, stdout, stderr := runIssue(t, stub, "show", "42")
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	testassert.NotContains(t, stdout, "评论", "stdout mentions comments without a request")
	testassert.False(t, stub.withComments, "comments requested without the flag")
}

func TestIssueShowJSONOutput(t *testing.T) {
	stub := showStub()
	code, stdout, stderr := runIssue(t, stub, "show", "42", "--comments", "--json")
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	decoded := testkit.UnmarshalJSON[struct {
		Issue struct {
			Number         int      `json:"number"`
			Title          string   `json:"title"`
			Body           string   `json:"body"`
			Labels         []string `json:"labels"`
			Assignees      []string `json:"assignees"`
			CommentsLoaded bool     `json:"comments_loaded"`
			Comments       []struct {
				Author string `json:"author"`
				Body   string `json:"body"`
			} `json:"comments"`
		} `json:"issue"`
	}](t, []byte(stdout))
	testassert.False(t, decoded.Issue.Number != 42 || decoded.Issue.Title != "Fix the widget crash" || !decoded.Issue.CommentsLoaded, "issue=%+v", decoded.Issue)
	testassert.False(t, len(decoded.Issue.Comments) != 1 || decoded.Issue.Comments[0].Author != "carol", "comments=%+v", decoded.Issue.Comments)
	testassert.Eq(t, strings.Count(strings.TrimSpace(stdout), "\n"), 0, "JSON output must be one line")
}

func TestIssueShowUsageErrors(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		match string
	}{
		{"missing number", []string{"show"}, "NUMBER"},
		{"bad number", []string{"show", "abc"}, "NUMBER"},
		{"zero number", []string{"show", "0"}, "NUMBER"},
		{"two numbers", []string{"show", "1", "2"}, "2"},
		{"unknown flag", []string{"show", "1", "--nope"}, "--nope"},
		{"empty repo", []string{"show", "1", "--repo="}, "--repo"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stub := showStub()
			code, _, stderr := runIssue(t, stub, test.args...)
			testassert.Eq(t, code, 2, "code=%d stderr=%q", code, stderr)
			testassert.Contains(t, stderr, test.match, "stderr missing")
			testassert.Eq(t, stub.issueCalls, 0, "provider reached on a usage")
		})
	}
}

func TestIssueProviderErrorsAreActionable(t *testing.T) {
	stub := showStub()
	stub.issueErr = &Error{Kind: ErrorNotAnIssue, Op: "show", Detail: "42"}
	code, stdout, stderr := runIssue(t, stub, "show", "42")
	testassert.False(t, code != 1 || stdout != "", "code=%d stdout=%q", code, stdout)
	for _, want := range []string{"Pull Request", "列表"} {
		testassert.Contains(t, stderr, want, "stderr missing")
	}

	stub = listStub()
	stub.listErr = &Error{Kind: ErrorLimitExceeded, Op: "pagination", Detail: "10"}
	code, _, stderr = runIssue(t, stub, "list")
	testassert.False(t, code != 1 || !strings.Contains(stderr, "上限"), "code=%d stderr=%q", code, stderr)
}

func TestIssueImportRefinesKernelEndToEnd(t *testing.T) {
	t.Run("create_reuse_and_future_schema_version", func(t *testing.T) {
		root := importTestBoard(t)
		repo := importTestRepository()
		snap, err := BuildImportSnapshot(importTestSnapshot(repo, 42))
		testassert.NoErr(t, err)
		opts := ImportOptions{Language: "en"}

		// 1. Clean board scans to Searching; Decide selects CreateCanonical.
		view, err := board.Scan(root)
		testassert.NoErr(t, err)
		_, st, err := scanImportedCard(view, snap.SourceKey)
		testassert.False(t, err != nil || st.ScanState != issueimport.ScanStateSearching, "clean scan = (%+v, %v)", st, err)
		decided, ok := issueimport.Step(st, issueimport.Decide{IdentityValid: true, CanonicalFree: true, AlternativeFree: true}, issueImportParams)
		testassert.False(t, !ok || decided.Decision != issueimport.DecisionCreateCanonical || !issueimport.ShouldCreate(decided, issueImportParams), "kernel clean decide = (%+v, %v)", decided, ok)

		first, err := PublishImport(root, snap, opts)
		testassert.NoErr(t, err)
		testassert.False(t, first.Existing, "first import reported existing: %+v", first)

		// 2. Existing schema_version=1 card is reused by both fast-path Import and PublishImport.
		index, err := LoadIndex(root)
		testassert.NoErr(t, err)
		_, inIndex := index[snap.SourceKey]
		testassert.True(t, testassert.OkOf(issueimport.Step(issueimport.Initial(issueImportParams), issueimport.FastPathReuse{InKnownSchemaIndex: inIndex}, issueImportParams)), "known schema v1 card did not qualify for fast-path reuse")
		stub := &stubResolver{repository: repo, snapshot: importTestSnapshot(repo, 42)}
		fastRes, err := Import(t.Context(), stub, root, repo, 42, opts)
		testassert.False(t, err != nil || !fastRes.Existing || fastRes.TaskID != first.TaskID || stub.issueCalls != 0, "fast-path import = %+v, calls=%d, err=%v", fastRes, stub.issueCalls, err)

		// 3. Upgrade the attachment to future schema_version=2: LoadIndex skips it,
		//    yet scanImportedCard, Import, and PublishImport still reuse the card with zero new cards.
		sourcePath := filepath.Join(root, "backlog", first.TaskID, "source", "github-issue.json")
		v2 := snap
		v2.SchemaVersion = ImportSchema + 1
		rawV2 := testkit.MarshalJSON(t, v2)
		testassert.NoErr(t, os.WriteFile(sourcePath, rawV2, 0o600))

		indexV2, err := LoadIndex(root)
		testassert.NoErr(t, err)
		testassert.NoKey(t, indexV2, snap.SourceKey, "LoadIndex should skip unknown schema version 2: %+v", indexV2)

		viewV2, err := board.Scan(root)
		testassert.NoErr(t, err)
		matched, stV2, err := scanImportedCard(viewV2, snap.SourceKey)
		testassert.False(t, err != nil || matched.TaskID != first.TaskID || stV2.ScanState != issueimport.ScanStateMatchedExisting, "v2 scan = (%+v, %+v, %v)", matched, stV2, err)
		decidedV2, ok := issueimport.Step(stV2, issueimport.Decide{IdentityValid: true, CanonicalFree: true, AlternativeFree: true}, issueImportParams)
		testassert.False(t, !ok || !issueimport.ShouldReuse(decidedV2, issueImportParams) || issueimport.ShouldCreate(decidedV2, issueImportParams), "kernel v2 decide = (%+v, %v)", decidedV2, ok)

		reusedPublish, err := PublishImport(root, snap, opts)
		testassert.False(t, err != nil || !reusedPublish.Existing || reusedPublish.TaskID != first.TaskID, "PublishImport on v2 card = (%+v, %v)", reusedPublish, err)
		reusedImport, err := Import(t.Context(), stub, root, repo, 42, opts)
		testassert.False(t, err != nil || !reusedImport.Existing || reusedImport.TaskID != first.TaskID, "Import on v2 card = (%+v, %v)", reusedImport, err)
		entries, err := os.ReadDir(filepath.Join(root, "backlog"))
		testassert.False(t, err != nil || len(entries) != 1, "expected 1 card after v2 reuse, got %d (%v)", len(entries), err)
	})

	t.Run("corrupt_attachment_refuses_fail_closed", func(t *testing.T) {
		root := importTestBoard(t)
		repo := importTestRepository()
		snap42, err := BuildImportSnapshot(importTestSnapshot(repo, 42))
		testassert.NoErr(t, err)
		snap43, err := BuildImportSnapshot(importTestSnapshot(repo, 43))
		testassert.NoErr(t, err)
		first, err := PublishImport(root, snap42, ImportOptions{Language: "en"})
		testassert.NoErr(t, err)

		sourcePath := filepath.Join(root, "backlog", first.TaskID, "source", "github-issue.json")
		testassert.NoErr(t, os.WriteFile(sourcePath, []byte("{corrupt"), 0o600))

		view, err := board.Scan(root)
		testassert.NoErr(t, err)
		_, st, err := scanImportedCard(view, snap43.SourceKey)
		testassert.False(t, err == nil || st.ScanState != issueimport.ScanStateScanError, "corrupt scan = (%+v, %v), want ScanStateScanError and error", st, err)
		testassert.Err(t, testassert.ErrOf(PublishImport(root, snap43, ImportOptions{Language: "en"})), "PublishImport accepted import with corrupt attachment on board")
		entries, err := os.ReadDir(filepath.Join(root, "backlog"))
		testassert.False(t, err != nil || len(entries) != 1, "corrupt refusal created extra cards: %d (%v)", len(entries), err)
	})

	t.Run("missing_source_key_attachment_refuses_fail_closed", func(t *testing.T) {
		root := importTestBoard(t)
		repo := importTestRepository()
		snap42, err := BuildImportSnapshot(importTestSnapshot(repo, 42))
		testassert.NoErr(t, err)
		first, err := PublishImport(root, snap42, ImportOptions{Language: "en"})
		testassert.NoErr(t, err)
		// Valid JSON lacking source_key must fail closed instead of being skipped as ValidOtherKey.
		sourcePath := filepath.Join(root, "backlog", first.TaskID, "source", "github-issue.json")
		testassert.NoErr(t, os.WriteFile(sourcePath, []byte(`{"schema_version":2}`+"\n"), 0o600))
		view, err := board.Scan(root)
		testassert.NoErr(t, err)
		_, st, err := scanImportedCard(view, snap42.SourceKey)
		var issueErr *Error
		testassert.False(t, !errors.As(err, &issueErr) || issueErr.Kind != ErrorImportConflict || st.ScanState != issueimport.ScanStateScanError, "missing source_key scan = (%+v, %v), want ErrorImportConflict + ScanStateScanError", st, err)
		testassert.Err(t, testassert.ErrOf(PublishImport(root, snap42, ImportOptions{Language: "en"})), "PublishImport created a duplicate despite missing source_key attachment")
		entries, err := os.ReadDir(filepath.Join(root, "backlog"))
		testassert.False(t, err != nil || len(entries) != 1, "missing source_key refusal created extra cards: %d (%v)", len(entries), err)
	})

	t.Run("mixed_corrupt_and_anchor_both_orders", func(t *testing.T) {
		repo := importTestRepository()
		snap42, err := BuildImportSnapshot(importTestSnapshot(repo, 42))
		testassert.NoErr(t, err)
		v2 := snap42
		v2.SchemaVersion = ImportSchema + 1
		rawV2, err := json.Marshal(v2)
		testassert.NoErr(t, err)

		// Create the exact same two cards (one valid schema-2 anchor for issue #42,
		// one unrelated card with a corrupt attachment) in both lexicographical orders.
		seedTwoCards := func(t *testing.T, root, anchorID, corruptID string) {
			t.Helper()
			for _, card := range []struct {
				id   string
				data []byte
			}{
				{anchorID, rawV2},
				{corruptID, []byte("{corrupt")},
			} {
				dir := filepath.Join(root, "backlog", card.id)
				testassert.NoErr(t, os.MkdirAll(filepath.Join(dir, "source"), 0o755))
				testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "spec.md"), []byte("# Seed "+card.id+"\n\n- TYPE: Feature\n- SIZE: small\n- LANGUAGE: en\n"), 0o600))
				testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "source", "github-issue.json"), card.data, 0o600))
			}
		}

		t.Run("corrupt_before_anchor_refuses", func(t *testing.T) {
			root := importTestBoard(t)
			seedTwoCards(t, root, "20260101-zzz-anchor-task", "20260101-aaa-corrupt-task")
			view, err := board.Scan(root)
			testassert.NoErr(t, err)
			_, st, err := scanImportedCard(view, snap42.SourceKey)
			testassert.False(t, err == nil || st.ScanState != issueimport.ScanStateScanError, "corrupt-first scan = (%+v, %v), want ScanStateScanError", st, err)
			testassert.Err(t, testassert.ErrOf(PublishImport(root, snap42, ImportOptions{Language: "en"})), "PublishImport did not refuse when corrupt card preceded anchor")
			entries, err := os.ReadDir(filepath.Join(root, "backlog"))
			testassert.False(t, err != nil || len(entries) != 2, "expected 2 cards after refusal, got %d (%v)", len(entries), err)
		})

		t.Run("anchor_before_corrupt_reuses", func(t *testing.T) {
			root := importTestBoard(t)
			const anchorID = "20260101-aaa-anchor-task"
			seedTwoCards(t, root, anchorID, "20260101-zzz-corrupt-task")
			view, err := board.Scan(root)
			testassert.NoErr(t, err)
			matched, st, err := scanImportedCard(view, snap42.SourceKey)
			testassert.False(t, err != nil || matched.TaskID != anchorID || st.ScanState != issueimport.ScanStateMatchedExisting, "anchor-first scan = (%+v, %+v, %v), want %s", matched, st, err, anchorID)
			res, err := PublishImport(root, snap42, ImportOptions{Language: "en"})
			testassert.False(t, err != nil || !res.Existing || res.TaskID != anchorID, "PublishImport anchor-first = (%+v, %v), want existing %s", res, err, anchorID)
			entries, err := os.ReadDir(filepath.Join(root, "backlog"))
			testassert.False(t, err != nil || len(entries) != 2, "expected 2 cards after reuse, got %d (%v)", len(entries), err)
		})
	})

	t.Run("canonical_alternative_fallback_and_both_occupied_refusal", func(t *testing.T) {
		root := importTestBoard(t)
		repoA := importTestRepository()
		repoB := Repository{Host: "ghe.example.com", Owner: "dualface", Name: "kander", URL: "https://ghe.example.com/dualface/kander"}
		// Same owner/name/number yields the same canonical slug, distinct source keys.
		snapA, err := BuildImportSnapshot(importTestSnapshot(repoA, 77))
		testassert.NoErr(t, err)
		snapB, err := BuildImportSnapshot(importTestSnapshot(repoB, 77))
		testassert.NoErr(t, err)

		resA, err := PublishImport(root, snapA, ImportOptions{Language: "en"})
		testassert.NoErr(t, err)
		// Canonical ID is occupied by repoA; repoB deterministically falls back to alternative ID.
		resB, err := PublishImport(root, snapB, ImportOptions{Language: "en"})
		testassert.NoErr(t, err)
		testassert.False(t, resB.Existing || resB.TaskID == resA.TaskID, "expected distinct fallback task ID: A=%+v B=%+v", resA, resB)

		// Now remove repoB's source attachment and create a third repo whose canonical
		// and alternative IDs are both occupied by manually placing directories.
		repoC := Repository{Host: "git.internal.example", Owner: "dualface", Name: "kander", URL: "https://git.internal.example/dualface/kander"}
		snapC, err := BuildImportSnapshot(importTestSnapshot(repoC, 77))
		testassert.NoErr(t, err)
		// Import once to learn repoC's deterministic alternative ID, then turn it into an unrelated card.
		resC, err := PublishImport(root, snapC, ImportOptions{Language: "en"})
		testassert.NoErr(t, err)
		testassert.NoErr(t, os.Remove(filepath.Join(root, "backlog", resC.TaskID, "source", "github-issue.json")))

		// Both canonical (taken by resA) and alternative (taken by resC) are occupied:
		// kernel refuses with DecisionRefuse and board returns board.task_already_exists.
		_, err = PublishImport(root, snapC, ImportOptions{Language: "en"})
		var boardErr *board.Error
		testassert.False(t, !errors.As(err, &boardErr) || boardErr.Code != "board.task_already_exists", "both-occupied err = %v, want board.task_already_exists", err)
		entries, err := os.ReadDir(filepath.Join(root, "backlog"))
		testassert.False(t, err != nil || len(entries) != 3, "refused import changed card count: %d (%v)", len(entries), err)
	})

	t.Run("identity_mismatch_refused_with_zero_writes", func(t *testing.T) {
		root := importTestBoard(t)
		repo := importTestRepository()
		base, err := BuildImportSnapshot(importTestSnapshot(repo, 99))
		testassert.NoErr(t, err)

		for _, tc := range []struct {
			name   string
			mutate func(*ImportSnapshot)
		}{
			{"tampered_source_key", func(s *ImportSnapshot) { s.SourceKey = "github://github.com/dualface/kander/issues/100" }},
			{"tampered_source_url", func(s *ImportSnapshot) { s.SourceURL = "https://evil.example.com/dualface/kander/issues/99" }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				bad := base
				tc.mutate(&bad)
				_, err := PublishImport(root, bad, ImportOptions{Language: "en"})
				var issueErr *Error
				testassert.False(t, !errors.As(err, &issueErr) || issueErr.Kind != ErrorImportConflict, "expected ErrorImportConflict, got %v", err)
				entries, readErr := os.ReadDir(filepath.Join(root, "backlog"))
				testassert.False(t, readErr != nil || len(entries) != 0, "mismatched import published cards: %d (%v)", len(entries), readErr)
			})
		}

		// Provider reply mismatch check via validateImportIdentity.
		otherRepo := base
		otherRepo.Repository.Owner = "attacker"
		testassert.Err(t, validateImportIdentity(otherRepo, repo, 99), "validateImportIdentity accepted wrong repository")
		testassert.Err(t, validateImportIdentity(base, repo, 100), "validateImportIdentity accepted wrong issue number")
	})
}

func TestIssueImportKernelNegativeControls(t *testing.T) {
	initSt := issueimport.Initial(issueImportParams)

	// Every flag of ValidateIdentity is required.
	for _, ev := range []issueimport.ValidateIdentity{
		{RepoValid: false, NumberPositive: true, KeyMatches: true, UrlMatches: true, ReplyMatches: true},
		{RepoValid: true, NumberPositive: false, KeyMatches: true, UrlMatches: true, ReplyMatches: true},
		{RepoValid: true, NumberPositive: true, KeyMatches: false, UrlMatches: true, ReplyMatches: true},
		{RepoValid: true, NumberPositive: true, KeyMatches: true, UrlMatches: false, ReplyMatches: true},
		{RepoValid: true, NumberPositive: true, KeyMatches: true, UrlMatches: true, ReplyMatches: false},
	} {
		testassert.False(t, testassert.OkOf(issueimport.Step(initSt, ev, issueImportParams)), "invalid identity %+v was accepted", ev)
	}
	testassert.

		// FastPathReuse refuses when absent from the known-schema index.
		False(t, testassert.OkOf(issueimport.Step(initSt, issueimport.FastPathReuse{InKnownSchemaIndex: false}, issueImportParams)), "fastPathReuse accepted missing index entry")

	// Corrupt attachment latches ScanError even if a matching card appears later, and Decide refuses.
	stErr, ok := issueimport.Step(initSt, issueimport.InspectCard{Kind: issueimport.CardKindCorruptOrReadError}, issueImportParams)
	testassert.False(t, !ok || stErr.ScanState != issueimport.ScanStateScanError, "corrupt inspect = (%+v, %v)", stErr, ok)
	stErr2, ok := issueimport.Step(stErr, issueimport.InspectCard{Kind: issueimport.CardKindValidSameKeyKnownSchema}, issueImportParams)
	testassert.False(t, !ok || stErr2.ScanState != issueimport.ScanStateScanError, "scanError did not latch: %+v %v", stErr2, ok)
	decErr, ok := issueimport.Step(stErr2, issueimport.Decide{IdentityValid: true, CanonicalFree: true, AlternativeFree: true}, issueImportParams)
	testassert.False(t, !ok || !issueimport.ShouldRefuse(decErr, issueImportParams) || decErr.AnchorCount != 0, "corrupt decide = (%+v, %v)", decErr, ok)

	// Unknown-schema match latches MatchedExisting and always reuses without creating.
	stUnk, ok := issueimport.Step(initSt, issueimport.InspectCard{Kind: issueimport.CardKindValidSameKeyUnknownSchema}, issueImportParams)
	testassert.False(t, !ok || stUnk.ScanState != issueimport.ScanStateMatchedExisting || stUnk.AnchorCount != 1, "unknown schema inspect = (%+v, %v)", stUnk, ok)
	decUnk, ok := issueimport.Step(stUnk, issueimport.Decide{IdentityValid: true, CanonicalFree: true, AlternativeFree: true}, issueImportParams)
	testassert.False(t, !ok || !issueimport.ShouldReuse(decUnk, issueImportParams) || issueimport.ShouldCreate(decUnk, issueImportParams) || decUnk.AnchorCount != 1, "unknown schema decide = (%+v, %v)", decUnk, ok)

	// After one anchor is created, a second attempt never creates a second anchor.
	created, ok := issueimport.Step(initSt, issueimport.Decide{IdentityValid: true, CanonicalFree: true, AlternativeFree: true}, issueImportParams)
	testassert.False(t, !ok || created.AnchorCount != 1 || !issueimport.ShouldCreate(created, issueImportParams), "first create = (%+v, %v)", created, ok)
	nextAttempt, ok := issueimport.Step(created, issueimport.BeginAttempt{}, issueImportParams)
	testassert.False(t, !ok || nextAttempt.AnchorCount != 1 || nextAttempt.ScanState != issueimport.ScanStateSearching, "second beginAttempt = (%+v, %v)", nextAttempt, ok)
	secondDec, ok := issueimport.Step(nextAttempt, issueimport.Decide{IdentityValid: true, CanonicalFree: true, AlternativeFree: true}, issueImportParams)
	testassert.False(t, !ok || !issueimport.ShouldRefuse(secondDec, issueImportParams) || secondDec.AnchorCount != 1, "second create not blocked: (%+v, %v)", secondDec, ok)

	// Invalid identity always refuses regardless of scan state.
	for _, base := range []issueimport.State{initSt, stUnk, stErr} {
		dec, ok := issueimport.Step(base, issueimport.Decide{IdentityValid: false, CanonicalFree: true, AlternativeFree: true}, issueImportParams)
		testassert.False(t, !ok || !issueimport.ShouldRefuse(dec, issueImportParams) || dec.AnchorCount != base.AnchorCount, "invalid identity decide on %+v = (%+v, %v)", base, dec, ok)
	}
}
