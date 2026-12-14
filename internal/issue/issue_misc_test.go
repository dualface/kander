package issue

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

// TestEmbeddedFilesUseLF keeps carriage returns out of the binary. A Windows
// checkout that converted line endings embedded CRLF files, and an imported
// card then mixed CRLF template lines with the LF lines of its card skeleton.
func TestEmbeddedFilesUseLF(t *testing.T) {
	count := 0
	testassert.NoErr(t, fs.WalkDir(importTemplateFS, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(importTemplateFS, name)
		if err != nil {
			return err
		}
		count++
		testassert.CheckFalse(t, bytes.IndexByte(data, '\r') >= 0, "%s contains a carriage return", name)
		return nil
	}))
	testassert.NotEq(t, count, 0, "no embedded file found")
}

func TestSanitizeStripsTerminalControlSequences(t *testing.T) {
	input := "\x1b[31mremote\x1b[0m failed\r\nsecond line\ttabbed"
	got := Sanitize(input)
	testassert.False(t, strings.ContainsAny(got, "\x1b\r\n\t"), "control characters survived sanitizing: %q", got)
	testassert.Eq(t, got, "remote failed second line tabbed")
}

func TestSanitizeRedactsTokens(t *testing.T) {
	tests := []string{
		"authentication failed for gho_abcdefghijklmnopqrstuvwxyz012345",
		"github_pat_11ABCDEFG0abcdefghijklmnopqrstuvwxyz012345",
		"Authorization: Bearer abcdefghijklmnopqrstuvwxyz",
		"Token: gho_abcdefghijklmnopqrstuvwxyz012345",
	}
	for _, input := range tests {
		got := Sanitize(input)
		testassert.Contains(t, got, "[REDACTED]", "token not redacted: %q -> %q", input, got)
		testassert.False(t, strings.Contains(got, "gho_abcdefghijklmnopqrstuvwxyz012345") || strings.Contains(got, "abcdefghijklmnopqrstuvwxyz"), "token survived: %q -> %q", input, got)
	}
}

func TestSanitizeBoundsLength(t *testing.T) {
	got := Sanitize(strings.Repeat("x", 1000))
	testassert.Eq(t, len(got), sanitizeMaxLength+len("..."), "length=%d want %d", len(got), sanitizeMaxLength+len("..."))
	testassert.True(t, strings.HasSuffix(got, "..."), "missing truncation marker: %q", got)
}

func TestSanitizeTruncatesOnRuneBoundary(t *testing.T) {
	got := Sanitize("a" + strings.Repeat("界", 200))
	body, marked := strings.CutSuffix(got, "...")
	testassert.False(t, !utf8.ValidString(got) || !marked || len(body) > sanitizeMaxLength, "truncated: %d bytes %q", len(got), got)
}

func TestSanitizeWithinKeepsMarkerInsideLimit(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"\x1b[31mshort\x1b[0m\nline", "short line"},
		{"abcdefghij", "abcdefghij"},
		{"abcdefghijk", "abcdefg..."},
		{"ab界界界界", "ab界..."},
	} {
		testassert.Eq(t, SanitizeWithin(tc.text, 10), tc.want, "SanitizeWithin(")
	}
}

func TestSanitizeWithinMarkerSurvivesAnotherPass(t *testing.T) {
	// "bearer example123..." would be long enough to redact, marker and all.
	got := SanitizeWithin("bearer example123 and more", 20)
	if got != "bearer example12 ..." || SanitizeWithin(got, 20) != got {
		t.Fatalf("got %q, second pass %q", got, SanitizeWithin(got, 20))
	}
}

func TestParseRepositoryRef(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		host    string
		owner   string
		repo    string
		wantErr bool
		errKind ErrorKind
	}{
		{name: "owner and repository", input: "dualface/kander", owner: "dualface", repo: "kander"},
		{name: "host owner repository", input: "github.com/dualface/kander", host: "github.com", owner: "dualface", repo: "kander"},
		{name: "host lowercased", input: "GitHub.Example.COM/acme/tool", host: "github.example.com", owner: "acme", repo: "tool"},
		{name: "trailing git suffix stripped", input: "dualface/kander.git", owner: "dualface", repo: "kander"},
		{name: "enterprise host", input: "ghe.example.com/acme/tool", host: "ghe.example.com", owner: "acme", repo: "tool"},
		{name: "enterprise host with port", input: "ghe.example.com:8443/acme/tool", wantErr: true, errKind: ErrorUnsupportedHost},
		{name: "surrounding spaces trimmed", input: "  dualface/kander  ", owner: "dualface", repo: "kander"},
		{name: "underscore and dot segments", input: "acme_labs/tool.fork", owner: "acme_labs", repo: "tool.fork"},
		{name: "empty", input: "", wantErr: true},
		{name: "only spaces", input: "   ", wantErr: true},
		{name: "one segment", input: "kander", wantErr: true},
		{name: "four segments", input: "github.com/org/team/repo", wantErr: true},
		{name: "traversal", input: "../../etc/passwd", wantErr: true},
		{name: "control character", input: "dualface/ka\x1bnder", wantErr: true},
		{name: "invalid host label", input: "-bad.example.com/acme/tool", wantErr: true},
		{name: "host with scheme", input: "https://github.com/acme/tool", wantErr: true},
		{name: "credential host", input: "user:pass@github.com/acme/tool", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ref, err := ParseRepositoryRef(test.input)
			if test.wantErr {
				testassert.Err(t, err, "expected error for %q", test.input)
				want := test.errKind
				if want == "" {
					want = ErrorInvalidReference
				}
				testassert.Eq(t, KindOf(err), want, "kind=%q want %q", KindOf(err), want)
				return
			}
			testassert.NoErr(t, err)
			testassert.False(t, ref.Host != test.host || ref.Owner != test.owner || ref.Name != test.repo, "ref=%+v want host=%q owner=%q repo=%q", ref, test.host, test.owner, test.repo)
		})
	}
}

func TestParseRemoteURL(t *testing.T) {
	tests := []struct {
		name  string
		input string
		host  string
		owner string
		repo  string
		ok    bool
	}{
		{name: "https github", input: "https://github.com/dualface/kander.git", host: "github.com", owner: "dualface", repo: "kander", ok: true},
		{name: "https without suffix", input: "https://github.com/dualface/kander", host: "github.com", owner: "dualface", repo: "kander", ok: true},
		{name: "scp like", input: "git@github.com:dualface/kander.git", host: "github.com", owner: "dualface", repo: "kander", ok: true},
		{name: "ssh enterprise", input: "ssh://git@ghe.example.com/acme/tool.git", host: "ghe.example.com", owner: "acme", repo: "tool", ok: true},
		{name: "https user info without password", input: "https://git@github.com/acme/tool.git", host: "github.com", owner: "acme", repo: "tool", ok: true},
		{name: "local path", input: "/srv/git/repo.git", ok: false},
		{name: "file url", input: "file:///srv/git/repo.git", ok: false},
		{name: "single segment", input: "https://heroku.com/app.git", ok: false},
		{name: "three path segments", input: "https://gitlab.com/group/subgroup/repo.git", ok: false},
		{name: "tree url", input: "https://github.com/dualface/kander/tree/main", ok: false},
		{name: "scp like without repository", input: "git@github.com:dualface", ok: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ref, ok, err := ParseRemoteURL(test.input)
			testassert.NoErr(t, err)
			testassert.Eq(t, ok, test.ok, "ok=%v want %v (ref=%+v)", ok, test.ok, ref)
			if !ok {
				return
			}
			testassert.False(t, ref.Host != test.host || ref.Owner != test.owner || ref.Name != test.repo, "ref=%+v want host=%q owner=%q repo=%q", ref, test.host, test.owner, test.repo)
		})
	}
}

func TestParseRemoteURLRejectsExplicitPort(t *testing.T) {
	const secret = "sup3rsecret"
	for _, input := range []string{"https://ghe.example.com:8443/acme/tool.git", "ssh://git@ghe.example.com:8443/acme/tool.git"} {
		ref, ok, err := ParseRemoteURL(input)
		testassert.False(t, ok || ref.Host != "", "ported remote accepted: %q", input)
		testassert.Eq(t, KindOf(err), ErrorUnsupportedHost, "kind=%q want %q for %q", KindOf(err), ErrorUnsupportedHost, input)
		testassert.Contains(t, err.Error(), ":8443", "error does not name the port")
	}
	// Credentials are refused before the port, so an unsafe URL never turns
	// into a port diagnostic and never echoes the secret.
	_, _, err := ParseRemoteURL("https://user:" + secret + "@ghe.example.com:8443/acme/tool.git")
	testassert.Eq(t, KindOf(err), ErrorInsecureRemote, "kind=%q want %q", KindOf(err), ErrorInsecureRemote)
	testassert.NotContains(t, err.Error(), secret, "error leaks the credential")
}

func TestParseRemoteURLRejectsEmbeddedCredentials(t *testing.T) {
	const secret = "sup3rsecret"
	for _, input := range []string{
		"https://user:" + secret + "@github.com/dualface/kander.git",
		"user:" + secret + "@github.com:dualface/kander.git",
	} {
		_, ok, err := ParseRemoteURL(input)
		testassert.False(t, ok, "credential-bearing URL accepted: %q", input)
		testassert.Err(t, err, "expected insecure remote error for %q", input)
		testassert.Eq(t, KindOf(err), ErrorInsecureRemote, "kind=%q want %q", KindOf(err), ErrorInsecureRemote)
		testassert.NotContains(t, err.Error(), secret, "error leaks the credential")
	}
}

func TestRepositoryRefString(t *testing.T) {
	got, want := (RepositoryRef{Host: "github.com", Owner: "dualface", Name: "kander"}).String(), "github.com/dualface/kander"
	testassert.False(t, got != want, "String=%q want %q", got, want)
	if got, want := (RepositoryRef{Owner: "dualface", Name: "kander"}).String(), "dualface/kander"; got != want {
		t.Fatalf("hostless String=%q want %q", got, want)
	}
}

func TestIssueImportAssessmentFlagsAndHelp(t *testing.T) {
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())

	cfg := config.DefaultConfig()
	cfg.Language = "en"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	run := func(args ...string) (int, string, string) {
		return commandtest.Capture(func() int {
			return commandtest.Run(NewCommand(nil), append([]string{"import"}, args...)...)
		})
	}

	// Invalid assessment values and --large conflict exit 2.
	for _, bad := range [][]string{
		{"42", "--difficulty", "easy"},
		{"42", "--risk", "urgent"},
		{"42", "--scale", "XXL"},
		{"42", "--large", "--difficulty", "routine", "--scale", "S"},
	} {
		code, _, _ := run(bad...)
		testassert.False(t, code != 2, "issue import %v: exit=%d, want 2", bad, code)
	}

	// --help includes the three new flags.
	code, out, _ := run("--help")
	testassert.False(t, code != 0 || !strings.Contains(out, "--difficulty") || !strings.Contains(out, "--risk") || !strings.Contains(out, "--scale"), "issue import --help missing assessment flags: exit=%d out=%q", code, out)
}

func TestImportRemoteProtocolGate(t *testing.T) {
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())

	const name = "iss-proto"
	id := api.ProjectID(name)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: 9, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
		case "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: name})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hs.Close)

	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.Server.URL, cfg.Project.Name = hs.URL, name
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	session, err := remote.Open(context.Background(), cfg, "")
	testassert.NoErr(t, err)
	repo := Repository{Host: "github.com", Owner: "acme", Name: "demo", URL: "https://github.com/acme/demo"}
	_, err = ImportRemote(context.Background(), session, nil, repo, 42, ImportOptions{Difficulty: "hard", Language: "en"})
	testassert.True(t, api.IsCode(err, api.CodeProtocolIncompatible), "expected protocol_incompatible against protocol 9 server, got %v", err)
}

func TestResultCardUsesBoardUsesReport(t *testing.T) {
	// SCALE: S with hard difficulty (derived SIZE: large) does not require report.md.
	textS := "# Done\n\n- TYPE: Chore\n- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: S\n- RESULT: completed\n\n## SUMMARY\n\nDone.\n"
	snapS := board.Snapshot{
		Entry: board.Entry{TaskID: "20261208-s-task", State: "done", Kind: "large"},
		Text:  textS,
	}
	readNone := func(string) ([]byte, bool, error) { return nil, false, nil }
	repo := Repository{Host: "github.com", Owner: "acme", Name: "demo", URL: "https://github.com/acme/demo"}
	testassert.NoErr(t, testassert.ErrOf(resultEvidence(snapS, "github://github.com/acme/demo/issues/1", repo, 1, snapS.Entry.TaskID, false, readNone)), "SCALE S card without report.md should succeed")

	// SCALE: M with standard difficulty (derived SIZE: small) requires report.md.
	textM := "# Done\n\n- TYPE: Chore\n- SIZE: small\n- DIFFICULTY: standard\n- RISK: medium\n- SCALE: M\n- RESULT: completed\n\n## SUMMARY\n\nDone.\n"
	snapM := board.Snapshot{
		Entry: board.Entry{TaskID: "20261208-m-task", State: "done", Kind: "small"},
		Text:  textM,
	}
	testassert.Err(t, testassert.ErrOf(resultEvidence(snapM, "github://github.com/acme/demo/issues/1", repo, 1, snapM.Entry.TaskID, false, readNone)), "SCALE M card without report.md should fail")
}

func TestIssueQueryNormalizeDefaults(t *testing.T) {
	query, err := IssueQuery{}.Normalize()
	testassert.NoErr(t, err, "normalize")
	testassert.False(t, query.State != IssueStateOpen || query.Limit != DefaultIssueLimit || len(query.Labels) != 0 || query.Search != "", "query=%+v", query)
}

func TestIssueQueryNormalizeFilters(t *testing.T) {
	query, err := (IssueQuery{
		State:  " ALL ",
		Labels: []string{" bug ", "bug", "help wanted"},
		Search: " crash on start ",
		Limit:  60,
	}).Normalize()
	testassert.NoErr(t, err, "normalize")
	testassert.Eq(t, query.State, IssueStateAll, "state")
	testassert.False(t, len(query.Labels) != 2 || query.Labels[0] != "bug" || query.Labels[1] != "help wanted", "labels=%v", query.Labels)
	testassert.Eq(t, query.Search, "crash on start", "search")
}

func TestIssueQueryNormalizeRejects(t *testing.T) {
	tests := []struct {
		name  string
		query IssueQuery
	}{
		{"unknown state", IssueQuery{State: "merged"}},
		{"empty label", IssueQuery{Labels: []string{" "}}},
		{"quoted label", IssueQuery{Labels: []string{`a"b`}}},
		{"label control", IssueQuery{Labels: []string{"a\nb"}}},
		{"many labels", IssueQuery{Labels: []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q", "r", "s", "t", "u"}}},
		{"search control", IssueQuery{Search: "a\nb"}},
		{"search long", IssueQuery{Search: strings.Repeat("x", maxIssueSearchRune+1)}},
		{"limit zero-ish", IssueQuery{Limit: -1}},
		{"limit too big", IssueQuery{Limit: MaxIssueLimit + 1}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := test.query.Normalize(); KindOf(err) != ErrorInvalidQuery {
				t.Fatalf("kind=%q err=%v", KindOf(err), err)
			}
		})
	}
}

// One list call keeps one page size for every page; a size that shrinks with
// the collected count would move GitHub's (page-1)*per_page offset and return
// duplicated and unreachable items.
func TestIssueQueryPageSize(t *testing.T) {
	query := IssueQuery{Limit: MaxIssueLimit}
	testassert.Eq(t, query.PageSize(), MaxIssuePageSize, "page size")
	small := IssueQuery{Limit: 30}
	testassert.Eq(t, small.PageSize(), 31, "page size")
	empty := IssueQuery{}
	testassert.Eq(t, empty.PageSize(), 1, "page size")
}

func TestSanitizeRemoteTextRemovesTerminalControl(t *testing.T) {
	input := "a\x1b[31mb\x1b]0;title\x07c\x1b]8;;https://evil.example\x1b\\d\x07e\u202eg\u202ch\tok\n第二行"
	got := SanitizeRemoteText(input)
	testassert.False(t, strings.ContainsAny(got, "\x1b\x07"), "escape survived: %q", got)
	for _, absent := range []string{"\u202e", "\u202c", "31m", "evil.example"} {
		testassert.NotContains(t, got, absent)
	}
	testassert.False(t, !strings.Contains(got, "abcde") || !strings.Contains(got, "第二行") || !strings.Contains(got, "\tok"), "got=%q", got)
}

func TestSanitizeRemoteTextNormalizesNewlines(t *testing.T) {
	testassert.Eq(t, SanitizeRemoteText("a\r\nb\rc"), "a\nb\nc")
}

func TestNormalizeSummaryTruncatesTitle(t *testing.T) {
	summary, err := NormalizeSummary(IssueSummary{
		Number:    1,
		Title:     strings.Repeat("x", MaxIssueTitleRunes+10),
		State:     "open",
		URL:       "https://github.com/o/r/issues/1",
		UpdatedAt: time.Now(),
	})
	testassert.NoErr(t, err, "normalize")
	if !strings.HasSuffix(summary.Title, "...") || len([]rune(summary.Title)) != MaxIssueTitleRunes {
		t.Fatalf("title=%q len=%d", summary.Title, len([]rune(summary.Title)))
	}
}

func TestNormalizeSnapshotBounds(t *testing.T) {
	now := time.Now()
	valid := IssueSnapshot{Number: 1, CreatedAt: now, UpdatedAt: now, Body: "hello"}
	testassert.NoErr(t, testassert.ErrOf(NormalizeSnapshot(valid)), "normalize")
	tooBig := valid
	tooBig.Body = strings.Repeat("x", MaxIssueBodyBytes+1)
	_, err := NormalizeSnapshot(tooBig)
	testassert.False(t, KindOf(err) != ErrorLimitExceeded, "oversized body must exceed the limit")
	tooManyComments := valid
	for i := 0; i <= MaxIssueComments; i++ {
		tooManyComments.Comments = append(tooManyComments.Comments, IssueComment{Body: "x", CreatedAt: now})
	}
	if _, err := NormalizeSnapshot(tooManyComments); KindOf(err) != ErrorLimitExceeded {
		t.Fatal("comment count must exceed the limit")
	}
	comment := IssueComment{Body: strings.Repeat("x", MaxCommentBytes+1), CreatedAt: now}
	if _, err := NormalizeComment(comment); KindOf(err) != ErrorLimitExceeded {
		t.Fatal("oversized comment must exceed the limit")
	}
	invalid := valid
	invalid.Number = 0
	if _, err := NormalizeSnapshot(invalid); KindOf(err) != ErrorInvalidResponse {
		t.Fatal("missing number must be an invalid response")
	}
	labels := valid
	for i := 0; i <= MaxIssueLabels; i++ {
		labels.Labels = append(labels.Labels, "label")
	}
	if _, err := NormalizeSnapshot(labels); KindOf(err) != ErrorLimitExceeded {
		t.Fatal("label count must exceed the limit")
	}
}

func TestRepositoryValidateAndIssueURL(t *testing.T) {
	repository := Repository{Host: "github.com", Owner: "o", Name: "r", URL: "https://github.com/o/r"}
	testassert.NoErr(t, repository.Validate(), "validate")
	target, err := repository.IssueURL(42)
	testassert.NoErr(t, err, "url")
	testassert.Eq(t, target, "https://github.com/o/r/issues/42", "url")
	if _, err := repository.IssueURL(0); KindOf(err) != ErrorInvalidQuery {
		t.Fatalf("kind=%q", KindOf(err))
	}
	badHost := repository
	badHost.URL = "https://evil.example/o/r"
	if err := badHost.Validate(); KindOf(err) != ErrorInvalidResponse {
		t.Fatalf("kind=%q", KindOf(err))
	}
	insecure := repository
	insecure.URL = "http://github.com/o/r"
	if err := insecure.Validate(); KindOf(err) != ErrorInvalidResponse {
		t.Fatalf("kind=%q", KindOf(err))
	}
	credentials := repository
	credentials.URL = "https://user@github.com/o/r"
	if err := credentials.Validate(); KindOf(err) != ErrorInvalidResponse {
		t.Fatalf("kind=%q", KindOf(err))
	}
	wrongPath := repository
	wrongPath.URL = "https://github.com/o/r/../../etc"
	if err := wrongPath.Validate(); KindOf(err) != ErrorInvalidResponse {
		t.Fatalf("kind=%q", KindOf(err))
	}
}

// The validators of a result store were hand-written functions before the issue
// result kernels decided them. The functions below are those originals, kept
// as the oracle of the differential tests: for single violations the kernels
// return exactly their errors, and for several the same verdict.

func legacyValidateResultStore(store ResultStore, sourceKey, cardID string) error {
	if store.Schema != 1 || store.SourceKey != sourceKey || store.TaskID != cardID || store.Records == nil || store.IssueID < 0 {
		return resultError("inconsistent result recovery record")
	}
	if len(store.Records) > 0 && store.IssueID <= 0 {
		return resultError("result records need the confirmed numeric issue identity")
	}
	for version, record := range store.Records {
		if record == nil || record.Version != version || !recordTaskKeyValid(record, cardID) || resultVersion(record.taskKey(cardID), record.Commits, record.Outcomes, record.FullyResolved) != version {
			return resultError("invalid result record")
		}
		if record.ActorID <= 0 || (record.Status == "published" || record.Status == "equivalent") && record.CommentID <= 0 {
			return resultError("result records need confirmed numeric remote identities")
		}
		for _, outcome := range record.Outcomes {
			if outcome != "met" && outcome != "unmet" && outcome != "unknown" || record.FullyResolved && outcome != "met" {
				return resultError("invalid stored criterion outcome")
			}
		}
		switch record.Status {
		case "uncertain", "published", "equivalent", "rejected":
		default:
			return resultError("invalid result status")
		}
		for _, decision := range record.Decisions {
			if decision.StateVersion == "" || decision.UserReference == "" || decision.Decision != "yes" && decision.Decision != "no" {
				return resultError("invalid close decision")
			}
			switch decision.Status {
			case "declined", "uncertain", "closed", "observed-closed", "superseded", "rejected":
			default:
				return resultError("invalid close decision status")
			}
			if decision.Decision == "yes" && decision.Status == "declined" {
				return resultError("a close consent cannot become a refusal")
			}
			if decision.Decision == "no" && decision.Status != "declined" {
				return resultError("close refusal cannot authorize a mutation")
			}
		}
	}
	return nil
}

func legacyValidateResultStoreUpdate(previous, next ResultStore) error {
	if err := legacyValidateResultStore(next, previous.SourceKey, previous.TaskID); err != nil {
		return err
	}
	if previous.IssueID > 0 && next.IssueID != previous.IssueID {
		return resultError("result issue identity changed")
	}
	for version, old := range previous.Records {
		current := next.Records[version]
		if current == nil {
			return resultError("result history cannot be removed")
		}
		if old.Status != "rejected" {
			if old.Status != "uncertain" && current.Status != old.Status {
				return resultError("published result status cannot regress")
			}
			if current.Body != old.Body || current.ActorID != old.ActorID || old.CommentID > 0 && current.CommentID != old.CommentID {
				return resultError("published result identity changed")
			}
		}
		if len(current.Failures) < len(old.Failures) || !slices.Equal(current.Failures[:len(old.Failures)], old.Failures) {
			return resultError("result failures cannot be removed")
		}
		if len(current.Decisions) < len(old.Decisions) {
			return resultError("close history cannot be removed")
		}
		for i, decision := range old.Decisions {
			updated := current.Decisions[i]
			if updated.StateVersion != decision.StateVersion || updated.Decision != decision.Decision || updated.UserReference != decision.UserReference {
				return resultError("close decision identity changed")
			}
			if decision.Status != "uncertain" && updated.Status != decision.Status {
				return resultError("settled close decision cannot regress")
			}
		}
	}
	return nil
}

func legacyValidateResultStoreWork(previous, next ResultStore, work ResultWork) error {
	for version, current := range next.Records {
		old := previous.Records[version]
		if old != nil && old.Status == "rejected" && reflect.DeepEqual(old, current) {
			continue
		}
		fresh := old == nil || old.Status == "rejected"
		if !fresh {
			if !reflect.DeepEqual(current.Checks, old.Checks) {
				return resultError("published verification evidence changed")
			}
			continue
		}
		if current.Status != "uncertain" && current.Status != "equivalent" {
			return resultError("publication needs its preceding uncertain intent")
		}
		for oldVersion, record := range previous.Records {
			if oldVersion != version && record.Status == "uncertain" {
				return resultError("another publication outcome is still uncertain")
			}
		}
		if current.CardDigest != work.Digest || current.EvidenceVersion != work.EvidenceVersion || !slices.Equal(current.TaskIDs, work.taskIDs()) || !slices.Equal(current.Commits, work.Commits) {
			return resultError("result assessment differs from the current work set")
		}
		calculated, err := proposalVersion(work, ResultProposal{Outcomes: current.Outcomes, Checks: current.Checks, FullyResolved: current.FullyResolved, ResolutionEvidence: current.ResolutionEvidence})
		if err != nil {
			return err
		}
		if calculated != version {
			return resultError("result version differs from the current assessment")
		}
	}
	return nil
}

func cloneStore(t *testing.T, store ResultStore) ResultStore {
	t.Helper()
	raw := testkit.MarshalJSON(t, store)
	out := testkit.UnmarshalJSON[ResultStore](t, raw)
	return out
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// oracleStore is a published record with a refusal, a closed consent, and a
// failure: every field the validators compare exists.
func oracleStore(t *testing.T) (root string, repo Repository, id string, previous ResultStore, version string, work ResultWork) {
	t.Helper()
	root, repo, id, fake, version, decide := decisionFixture(t)
	fake.closeErr = &ResultWriteRejection{Err: context.Canceled}
	_, _, _ = decide("yes", false)
	fake.closeErr = nil
	testassert.NoErr(t, testassert.ErrOf3(decide("no", true)))
	testassert.NoErr(t, testassert.ErrOf3(decide("yes", true)))
	previous = readStore(t, root, repo, id)
	work, err := ReadResultWork(root, repo, 42, id)
	testassert.NoErr(t, err)
	return
}

type storeMutation struct {
	name   string
	mutate func(*ResultStore, *ResultRecord)
}

// onDecision mutates the decision at an index when the record still has it.
func onDecision(i int, f func(*ResultCloseRecord)) func(*ResultStore, *ResultRecord) {
	return func(_ *ResultStore, r *ResultRecord) {
		if i < len(r.Decisions) {
			f(&r.Decisions[i])
		}
	}
}

var storeMutations = []storeMutation{
	{"none", func(*ResultStore, *ResultRecord) {}},
	{"issue identity cleared", func(s *ResultStore, _ *ResultRecord) { s.IssueID = 0 }},
	{"issue identity changed", func(s *ResultStore, _ *ResultRecord) { s.IssueID = 43 }},
	{"record removed", func(s *ResultStore, r *ResultRecord) { delete(s.Records, r.Version) }},
	{"actor not positive", func(_ *ResultStore, r *ResultRecord) { r.ActorID = 0 }},
	{"actor changed", func(_ *ResultStore, r *ResultRecord) { r.ActorID = 99 }},
	{"comment not positive", func(_ *ResultStore, r *ResultRecord) { r.CommentID = 0 }},
	{"comment changed", func(_ *ResultStore, r *ResultRecord) { r.CommentID++ }},
	{"body changed", func(_ *ResultStore, r *ResultRecord) { r.Body += " changed" }},
	{"outcome invalid", func(_ *ResultStore, r *ResultRecord) { r.Outcomes = append([]string{"bad"}, r.Outcomes[1:]...) }},
	{"resolved with an unmet outcome", func(_ *ResultStore, r *ResultRecord) { r.Outcomes[0] = "unmet" }},
	{"status unknown", func(_ *ResultStore, r *ResultRecord) { r.Status = "weird" }},
	{"status regressed", func(_ *ResultStore, r *ResultRecord) { r.Status = "uncertain" }},
	{"status equivalent", func(_ *ResultStore, r *ResultRecord) { r.Status = "equivalent" }},
	{"status rejected", func(_ *ResultStore, r *ResultRecord) { r.Status = "rejected" }},
	{"failures removed", func(_ *ResultStore, r *ResultRecord) { r.Failures = nil }},
	{"failures rewritten", func(_ *ResultStore, r *ResultRecord) {
		if len(r.Failures) > 0 {
			r.Failures[0].Detail += "x"
		}
	}},
	{"failures extended", func(_ *ResultStore, r *ResultRecord) {
		r.Failures = append(r.Failures, ResultFailure{Action: "close", Detail: "x"})
	}},
	{"decisions removed", func(_ *ResultStore, r *ResultRecord) { r.Decisions = r.Decisions[:min(1, len(r.Decisions))] }},
	{"decisions extended", func(_ *ResultStore, r *ResultRecord) {
		r.Decisions = append(r.Decisions, ResultCloseRecord{StateVersion: "s", Decision: "no", UserReference: "u", Status: "declined"})
	}},
	{"decision identity changed", onDecision(0, func(d *ResultCloseRecord) { d.UserReference += "x" })},
	{"decision state version changed", onDecision(1, func(d *ResultCloseRecord) { d.StateVersion = "other" })},
	{"settled decision regressed", onDecision(2, func(d *ResultCloseRecord) { d.Status = "uncertain" })},
	{"decision status unknown", onDecision(0, func(d *ResultCloseRecord) { d.Status = "weird" })},
	{"consent declined", onDecision(0, func(d *ResultCloseRecord) { d.Status = "declined" })},
	{"refusal closed", onDecision(1, func(d *ResultCloseRecord) { d.Status = "closed" })},
	{"decision kind unknown", onDecision(0, func(d *ResultCloseRecord) { d.Decision = "maybe" })},
	{"decision reference empty", onDecision(0, func(d *ResultCloseRecord) { d.UserReference = "" })},
	{"checks changed", func(_ *ResultStore, r *ResultRecord) { r.Checks = nil }},
}

// TestResultStoreValidatorsAgreeWithTheOriginals compares the kernel-backed
// validators with the original functions on every single mutation and every
// pair of mutations of a store: the verdict is the same, and for one violation
// the error is the same.
func TestResultStoreValidatorsAgreeWithTheOriginals(t *testing.T) {
	_, _, id, previous, version, work := oracleStore(t)
	testassert.NoErr(t, legacyValidateResultStore(previous, previous.SourceKey, id))
	apply := func(ms ...storeMutation) ResultStore {
		next := cloneStore(t, previous)
		record := next.Records[version]
		for _, m := range ms {
			m.mutate(&next, record)
		}
		return next
	}
	check := func(label string, ms ...storeMutation) {
		next := apply(ms...)
		single := len(ms) == 1
		// The comparison facts read off the kernel projections are the comparisons of the records, in
		// both directions; the failure log is a prefix by one append in the projections, so it is
		// compared only when the new log is at most one entry longer.
		if next.Records[version] != nil {
			ids := newIdentities()
			got := projectedFacts(projectRecord(previous, version, ids, work), projectRecord(next, version, ids, work))
			old, current := previous.Records[version], next.Records[version]
			want := compareRecords(old, current, work)
			if grown := len(current.Failures) - len(old.Failures); grown < 0 || grown > 1 {
				testassert.CheckFalse(t, got.prefix && !want.prefix, "%s: the projections say the failures extend the old ones", label)
				got.prefix = want.prefix
			}
			testassert.CheckEq(t, got, want, "%s: facts of the projections %+v, comparisons of the records %+v", label, got, want)
		}
		for name, pair := range map[string][2]error{
			"store":  {ValidateResultStore(next, previous.SourceKey, id), legacyValidateResultStore(next, previous.SourceKey, id)},
			"update": {ValidateResultStoreUpdate(previous, next), legacyValidateResultStoreUpdate(previous, next)},
			"work":   {ValidateResultStoreWork(previous, next, work), legacyValidateResultStoreWork(previous, next, work)},
		} {
			got, want := pair[0], pair[1]
			if (got == nil) != (want == nil) || single && errText(got) != errText(want) {
				t.Errorf("%s (%s): kernel %q, original %q", label, name, errText(got), errText(want))
			}
		}
	}
	for _, m := range storeMutations {
		check(m.name, m)
	}
	for _, a := range storeMutations {
		for _, b := range storeMutations {
			check(a.name+" + "+b.name, a, b)
		}
	}
}

// TestResultStoreWorkAgreesWithTheOriginal covers the work relation of a new
// record: it is written beside the existing one with every status, work digest,
// evidence, member, commit, and version fact, and while the existing record is
// published or uncertain.
func TestResultStoreWorkAgreesWithTheOriginal(t *testing.T) {
	_, _, _, published, version, work := oracleStore(t)
	for _, oldStatus := range []string{"published", "uncertain", "rejected"} {
		previous := cloneStore(t, published)
		previous.Records[version].Status = oldStatus
		previous.Records[version].Decisions = nil
		for _, status := range []string{"uncertain", "published", "equivalent", "rejected", "weird"} {
			for variant := 0; variant < 8; variant++ {
				next := cloneStore(t, previous)
				outcomes := []string{"met", "met", "met", "unmet"}
				record := *next.Records[version]
				record.Outcomes, record.FullyResolved, record.Status = outcomes, false, status
				record.Decisions, record.Failures = nil, nil
				record.Version = resultVersion(work.TaskKey, work.Commits, outcomes, false)
				if variant&1 != 0 {
					record.CardDigest = "other"
				}
				if variant&2 != 0 {
					record.EvidenceVersion = "other"
				}
				if variant&4 != 0 {
					record.Commits = []string{"c"}
				}
				next.Records[record.Version] = &record
				label := oldStatus + "/" + status + "/" + strconv.Itoa(variant)
				got, want := ValidateResultStoreWork(previous, next, work), legacyValidateResultStoreWork(previous, next, work)
				testassert.CheckEq(t, errText(got), errText(want), "%s: kernel %q, original %q", label, errText(got), errText(want))
				got, want = ValidateResultStoreUpdate(previous, next), legacyValidateResultStoreUpdate(previous, next)
				testassert.CheckEq(t, errText(got), errText(want), "%s (update): kernel %q, original %q", label, errText(got), errText(want))
			}
		}
	}
}

// TestResultIdentitiesAreInjective covers the collision of a 32-bit digest the
// review of the first version found: the two verification records below had the
// same truncated SHA-256, so the projection said they were equal. Identities are
// positions in a table, so different values never share one.
func TestResultIdentitiesAreInjective(t *testing.T) {
	a := []ResultCheck{{Command: "go test ./pkg/check17299", Status: "pass"}}
	b := []ResultCheck{{Command: "go test ./pkg/check135313", Status: "pass"}}
	ids := newIdentities()
	testassert.NotEq(t, ids.checks(a), ids.checks(b), "different verification records share an identity")
	testassert.False(t, ids.checks(a) != ids.checks(append([]ResultCheck{}, a...)) || ids.checks(nil) == ids.checks([]ResultCheck{}), "equal values must share an identity, and nil and empty slices are different values")
	// A store whose verification evidence was rewritten to such a value is seen as changed by the facts.
	_, _, _, previous, version, work := oracleStore(t)
	next := cloneStore(t, previous)
	previous.Records[version].Checks, next.Records[version].Checks = a, b
	got := projectedFacts(projectRecord(previous, version, ids, work), projectRecord(next, version, ids, work))
	testassert.False(t, got.checksSame || compareRecords(previous.Records[version], next.Records[version], work).checksSame, "rewritten verification evidence looks unchanged: %+v", got)
	// Distinct bodies, comments, failure logs, work sets, and decisions get distinct identities too.
	for _, pair := range [][2]uint64{
		{ids.body("a", 1), ids.body("a", 2)}, {ids.body("a", 1), ids.body("b", 1)}, {ids.comment(1), ids.comment(2)},
		{ids.failures([]ResultFailure{{Action: "x"}}), ids.failures([]ResultFailure{{Action: "y"}})},
		{ids.work(ResultWork{Digest: "a"}), ids.work(ResultWork{Digest: "b"})},
		{ids.decision(ResultCloseRecord{UserReference: "a"}), ids.decision(ResultCloseRecord{UserReference: "b"})},
	} {
		testassert.False(t, pair[0] == pair[1] || pair[0] == 0 || pair[1] == 0, "identities %v", pair)
	}
}
