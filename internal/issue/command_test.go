package issue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

var errPlain = errors.New("plain failure")

type stubResolver struct {
	repository Repository
	err        error
	calls      int
	directory  string
	explicit   string

	page         IssuePage
	listErr      error
	listCalls    int
	listQuery    IssueQuery
	snapshot     IssueSnapshot
	issueErr     error
	issueCalls   int
	issueNumber  int
	withComments bool
}

func (s *stubResolver) ResolveRepository(_ context.Context, directory string, explicit string) (Repository, error) {
	s.calls++
	s.directory = directory
	s.explicit = explicit
	return s.repository, s.err
}

func (s *stubResolver) ListIssues(_ context.Context, repository Repository, query IssueQuery) (IssuePage, error) {
	s.listCalls++
	s.listQuery = query
	if s.page.Repository == (Repository{}) {
		s.page.Repository = repository
	}
	return s.page, s.listErr
}

func (s *stubResolver) GetIssue(_ context.Context, repository Repository, number int, withComments bool) (IssueSnapshot, error) {
	s.issueCalls++
	s.issueNumber = number
	s.withComments = withComments
	if s.snapshot.Repository == (Repository{}) {
		s.snapshot.Repository = repository
	}
	return s.snapshot, s.issueErr
}

// useChinese pins the interface language so message assertions stay stable.
func useChinese(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvLang, "cn")
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "")
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
}

func runIssue(t *testing.T, resolver IssueProvider, args ...string) (int, string, string) {
	t.Helper()
	useChinese(t)
	var stdout, stderr bytes.Buffer
	factory := func() IssueProvider {
		if resolver == nil {
			return nil
		}
		return resolver
	}
	code, helpText, argumentErrors := commandtest.Capture(func() int {
		return commandtest.Run(newCommand(factory, &stdout, &stderr), args...)
	})
	return code, stdout.String() + helpText, stderr.String() + argumentErrors
}

func TestIssueRepoTextOutput(t *testing.T) {
	stub := &stubResolver{repository: Repository{
		Host: "github.com", Owner: "dualface", Name: "kander",
		URL: "https://github.com/dualface/kander", Private: true, Remote: "origin",
	}}
	code, stdout, stderr := runIssue(t, stub, "repo")
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	for _, want := range []string{"github.com", "dualface", "kander", "https://github.com/dualface/kander", "私有", "origin"} {
		testassert.Contains(t, stdout, want, "stdout missing")
	}
	testassert.Eq(t, stub.explicit, "", "explicit")
	testassert.NotEq(t, stub.directory, "", "working directory was not passed")
}

func TestIssueRepoJSONOutput(t *testing.T) {
	stub := &stubResolver{repository: Repository{
		Host: "ghe.example.com", Owner: "acme", Name: "tool",
		URL: "https://ghe.example.com/acme/tool", Private: false, Remote: "upstream",
	}}
	code, stdout, stderr := runIssue(t, stub, "repo", "--repo", "ghe.example.com/acme/tool", "--json")
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	testassert.Eq(t, stub.explicit, "ghe.example.com/acme/tool", "explicit")
	decoded := testkit.UnmarshalJSON[struct {
		Host    string `json:"host"`
		Owner   string `json:"owner"`
		Name    string `json:"name"`
		URL     string `json:"url"`
		Private bool   `json:"private"`
		Remote  string `json:"remote"`
	}](t, []byte(stdout))
	testassert.False(t, decoded.Host != "ghe.example.com" || decoded.Owner != "acme" || decoded.Name != "tool" || decoded.Remote != "upstream" || decoded.Private, "decoded=%+v", decoded)
	testassert.Eq(t, strings.Count(strings.TrimSpace(stdout), "\n"), 0, "JSON output must be one line")
}

func TestIssueRepoJSONFlagWithEquals(t *testing.T) {
	stub := &stubResolver{repository: Repository{Host: "github.com", Owner: "a", Name: "b", URL: "https://github.com/a/b"}}
	code, _, stderr := runIssue(t, stub, "repo", "--repo=a/b", "--json")
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	testassert.Eq(t, stub.explicit, "a/b", "explicit")
}

func TestIssueRepoErrorOutput(t *testing.T) {
	stub := &stubResolver{err: &Error{Kind: ErrorAmbiguousRemotes, Op: "remote", Candidates: []string{"github.com/a/b (origin)", "gitlab.com/c/d (mirror)"}}}
	code, stdout, stderr := runIssue(t, stub, "repo")
	testassert.False(t, code != 1 || stdout != "", "code=%d stdout=%q", code, stdout)
	for _, want := range []string{"github.com/a/b (origin)", "gitlab.com/c/d (mirror)", "--repo HOST/OWNER/REPO", "gh repo set-default"} {
		testassert.Contains(t, stderr, want, "stderr missing")
	}
}

func TestIssueUsageErrors(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		code  int
		match string
	}{
		{name: "no arguments", args: nil, code: 2, match: "kander issue"},
		{name: "unknown subcommand", args: []string{"close"}, code: 2, match: "close"},
		{name: "unknown option", args: []string{"repo", "--state", "open"}, code: 2, match: "--state"},
		{name: "missing value", args: []string{"repo", "--repo"}, code: 2, match: "需要一个值"},
		{name: "empty value", args: []string{"repo", "--repo="}, code: 2, match: "需要一个值"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stub := &stubResolver{}
			code, _, stderr := runIssue(t, stub, test.args...)
			testassert.Eq(t, code, test.code, "code=%d want %d (stderr=%q)", code, test.code, stderr)
			testassert.Contains(t, stderr, test.match, "stderr missing")
			testassert.Eq(t, stub.calls, 0, "resolver called")
		})
	}
}

func TestFormatErrorMessagesAndHints(t *testing.T) {
	useChinese(t)
	tests := []struct {
		name   string
		err    error
		want   []string
		absent []string
	}{
		{
			name:   "not a worktree",
			err:    &Error{Kind: ErrorNotRepository, Op: "git", Detail: "/tmp/dir"},
			want:   []string{"不是 Git 工作树", "/tmp/dir", "--repo"},
			absent: []string{"gh repo set-default"},
		},
		{
			name: "no remote",
			err:  &Error{Kind: ErrorNoRemote},
			want: []string{"未找到 GitHub remote", "--repo", "gh repo set-default"},
		},
		{
			name: "ambiguous remotes",
			err:  &Error{Kind: ErrorAmbiguousRemotes, Candidates: []string{"github.com/a/b (origin)", "github.com/c/d (mirror)"}},
			want: []string{"github.com/a/b (origin)", "github.com/c/d (mirror)", "gh repo set-default"},
		},
		{
			name: "unauthenticated",
			err:  &Error{Kind: ErrorUnauthenticated, Host: "ghe.example.com"},
			want: []string{"gh auth login --hostname ghe.example.com"},
		},
		{
			name: "invalid reference",
			err:  &Error{Kind: ErrorInvalidReference, Detail: "not a reference"},
			want: []string{"无效的仓库引用", "not a reference"},
		},
		{
			name:   "host with port",
			err:    &Error{Kind: ErrorUnsupportedHost, Op: "host", Detail: "ghe.example.com:8443"},
			want:   []string{"不支持带端口的 host", "ghe.example.com:8443"},
			absent: []string{"无效的仓库引用"},
		},
		{
			name: "not found",
			err:  &Error{Kind: ErrorNotFound, Detail: "github.com/acme/tool"},
			want: []string{"github.com/acme/tool"},
		},
		{name: "timeout", err: &Error{Kind: ErrorTimeout}, want: []string{"超时"}},
		{name: "plain error", err: errPlain, want: []string{"plain failure"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			message := formatError(test.err)
			testassert.True(t, strings.HasPrefix(message, "kander issue: "), "message=%q", message)
			for _, want := range test.want {
				testassert.Contains(t, message, want, "message")
			}
			for _, absent := range test.absent {
				testassert.NotContains(t, message, absent, "message")
			}
		})
	}
}

func TestIssueHelpDoesNotResolve(t *testing.T) {
	stub := &stubResolver{}
	// A stale or missing installed contract adds the hint to run kander doctor on stderr.
	onlyHint := func(stderr string) bool { return stderr == "" || strings.Contains(stderr, "kander doctor") }
	code, stdout, stderr := runIssue(t, stub, "--help")
	testassert.False(t, code != 0 || !onlyHint(stderr) || !strings.Contains(stdout, "kander issue"), "code=%d stdout=%q stderr=%q", code, stdout, stderr)
	code, stdout, stderr = runIssue(t, stub, "repo", "--help")
	testassert.False(t, code != 0 || !onlyHint(stderr) || !strings.Contains(stdout, "issue repo"), "code=%d stdout=%q stderr=%q", code, stdout, stderr)
	testassert.Eq(t, stub.calls, 0, "resolver called on help")
}

type resultCommandProvider struct {
	*stubResolver
	*resultFake
}

func TestResultCommandRoundTripAndLaunchIsolation(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	provider := &resultCommandProvider{stubResolver: &stubResolver{repository: repo}, resultFake: fake}
	factory := func() IssueProvider { return provider }
	base := []string{"result", "42", "--card", id, "--repo", "github.com/dualface/kander"}
	run := func(args ...string) (int, string) {
		t.Helper()
		var out, stderr bytes.Buffer
		code := commandtest.Run(newCommand(factory, &out, &stderr), append(append([]string{}, base...), args...)...)
		if code != 0 {
			return code, stderr.String()
		}
		return code, out.String()
	}
	code, text := run("--action", "inspect")
	testassert.Eq(t, code, 0, text)
	inspection := testkit.UnmarshalJSON[ResultInspection](t, []byte(text))
	proposal := fixtureProposal(inspection)
	data, _ := json.Marshal(proposal)
	path := filepath.Join(t.TempDir(), "proposal.json")
	testassert.NoErr(t, os.WriteFile(path, data, 0600))
	if code, text := run("--action=apply", "--file", path); code != 0 {
		t.Fatal(text)
	}
	testassert.Eq(t, fake.posts, 1, "controlled apply did not publish")
	old := triageStarter
	t.Cleanup(func() { triageStarter = old })
	paths := []string{}
	triageStarter = func(request TriageLaunch) (TriageOutcome, error) {
		testassert.False(t, !request.ResultSync || request.CardID != id || request.Root != root, "wrong result launch")
		paths = append(paths, request.JSONPath)
		testassert.NoErr(t, testassert.ErrOf(os.Stat(request.JSONPath)))
		return TriageOutcome{}, errors.New("simulated terminal failure")
	}
	before, _ := os.ReadFile(filepath.Join(root, "done", id, "spec.md"))
	for i := 0; i < 2; i++ {
		code, _ := run()
		testassert.False(t, code != 1, "failed launcher reported success")
	}
	testassert.False(t, len(paths) != 2 || paths[0] == paths[1], "sessions overwrite evidence")
	after, _ := os.ReadFile(filepath.Join(root, "done", id, "spec.md"))
	testassert.True(t, bytes.Equal(before, after), "result session changed card")
	testassert.Err(t, testassert.ErrOf(StartResult(context.Background(), fake, root, repo, 42, TriageOptions{CardID: "wrong"})), "unbound result session accepted")
}

func TestIssueTriageUsageErrors(t *testing.T) {
	useChinese(t)
	importTestBoard(t)
	stub := &stubResolver{snapshot: importTestSnapshot(importTestRepository(), 42)}
	for _, tc := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"help", []string{"triage", "--help"}, 0, "kander issue triage NUMBER"},
		{"missing number", []string{"triage"}, 2, config.Text("cli.error_argument_count", "1", 0)},
		{"invalid number", []string{"triage", "abc"}, 2, config.Text("issue.error_invalid_value", "NUMBER", "abc")},
		{"zero number", []string{"triage", "0"}, 2, config.Text("issue.error_invalid_value", "NUMBER", "0")},
		{"unknown option", []string{"triage", "42", "--nope"}, 2, config.Text("board.unknown_option", "--nope")},
		{"missing value", []string{"triage", "42", "--card"}, 2, config.Text("board.option_requires_a_value", "--card")},
		{"extra positional", []string{"triage", "42", "43"}, 2, config.Text("cli.error_argument_count", "1", 2)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runIssue(t, stub, tc.args...)
			testassert.Eq(t, code, tc.code, "code=%d want=%d stderr=%q", code, tc.code, stderr)
			testassert.False(t, !strings.Contains(stderr, tc.want) && !strings.Contains(stdout, tc.want), "output missing %q\nstdout=%s\nstderr=%s", tc.want, stdout, stderr)
			testassert.False(t, tc.code != 0 && stdout != "", "usage error wrote stdout: %q", stdout)
		})
	}
}

func TestIssueTriageStartsThroughTheSharedPath(t *testing.T) {
	useChinese(t)
	root := importTestBoard(t)
	repository := importTestRepository()
	stub := &stubResolver{repository: repository, snapshot: importTestSnapshot(repository, 42)}
	var captured TriageLaunch
	SetTriageStarter(func(request TriageLaunch) (TriageOutcome, error) {
		captured = request
		return TriageOutcome{Agent: "claude", Launcher: "tmux", Address: "session:win:pane"}, nil
	})
	t.Cleanup(func() { SetTriageStarter(nil) })

	code, stdout, stderr := runIssue(t, stub, "triage", "42", "--agent", "claude", "--launcher=tmux")
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	testassert.Contains(t, stdout, config.Text("issue.triage_started", "claude", "tmux", "dualface/kander#42", "session:win:pane"), "stdout")
	testassert.False(t, captured.Number != 42 || captured.CardID != "" || captured.Agent != "claude" || captured.Launcher != "tmux", "captured=%+v", captured)
	testassert.Eq(t, captured.JSONPath, filepath.Join(root, ".kander", "caches", "triage", "dualface-kander-42", TriageJSONName), "json path")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(captured.MarkdownPath)), "evidence missing")

	imported, err := Import(context.Background(), stub, root, repository, 42, ImportOptions{Language: "zh-CN"})
	testassert.NoErr(t, err)
	code, stdout, stderr = runIssue(t, stub, "triage", "42", "--card", imported.TaskID)
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	testassert.Eq(t, captured.CardID, imported.TaskID, "captured")
	testassert.Contains(t, stdout, config.Text("issue.triage_started", "claude", "tmux", "dualface/kander#42", "session:win:pane"), "stdout")
}

func TestIssueTriageReportsFailures(t *testing.T) {
	useChinese(t)
	importTestBoard(t)
	repository := importTestRepository()
	stub := &stubResolver{repository: repository, snapshot: importTestSnapshot(repository, 42)}

	SetTriageStarter(nil)
	code, stdout, stderr := runIssue(t, stub, "triage", "42")
	testassert.False(t, code != 1 || stdout != "", "code=%d stdout=%q", code, stdout)
	testassert.Contains(t, stderr, config.Text("issue.error_cli_unavailable", "no takeover launcher is registered"), "stderr")

	SetTriageStarter(func(TriageLaunch) (TriageOutcome, error) {
		return TriageOutcome{}, errors.New("launch fake failure")
	})
	t.Cleanup(func() { SetTriageStarter(nil) })
	code, stdout, stderr = runIssue(t, stub, "triage", "42")
	testassert.False(t, code != 1 || stdout != "", "code=%d stdout=%q", code, stdout)
	testassert.Contains(t, stderr, "kander issue: launch fake failure", "stderr")
	testassert.NotContains(t, stderr, "GitHub CLI", "launch error was reworded")

	stub.issueErr = NewError(ErrorNotFound, "get", "42")
	code, stdout, stderr = runIssue(t, stub, "triage", "42")
	testassert.False(t, code != 1 || stdout != "", "code=%d stdout=%q", code, stdout)
	testassert.Contains(t, stderr, config.Text("issue.error_not_found", "42"), "stderr")

	stub.issueErr = nil
	code, stdout, stderr = runIssue(t, stub, "triage", "42", "--card", "20260101-not-bound-task")
	testassert.False(t, code != 1 || stdout != "", "code=%d stdout=%q", code, stdout)
	testassert.Contains(t, stderr, "20260101-not-bound-task", "stderr")
}

// jsonObject parses text as one JSON object and a newline.
func jsonObject(t *testing.T, text string) map[string]any {
	t.Helper()
	var object map[string]any
	testassert.False(t, strings.Count(text, "\n") != 1 || !strings.HasSuffix(text, "\n") || json.Unmarshal([]byte(text), &object) != nil, "not one JSON object and a newline: %q", text)
	return object
}

// A failure with --json is the error object on stderr, with the code of the issue error kind
// and the localized text, and nothing on stdout.
func TestIssueFailureWithJSONIsAnErrorObject(t *testing.T) {
	stub := &stubResolver{err: &Error{Kind: ErrorAmbiguousRemotes, Op: "remote", Candidates: []string{"github.com/a/b (origin)", "gitlab.com/c/d (mirror)"}}}
	code, stdout, stderr := runIssue(t, stub, "repo", "--json")
	testassert.False(t, code != 1 || stdout != "", "code=%d stdout=%q", code, stdout)
	detail := jsonObject(t, stderr)["error"].(map[string]any)
	testassert.False(t, detail["code"] != "issue_ambiguous_remotes" || !strings.Contains(detail["message"].(string), "github.com/a/b (origin)"), "stderr=%s", stderr)
	// The failure of a query before any provider call keeps its exit status.
	code, stdout, stderr = runIssue(t, &stubResolver{}, "list", "--state", "bogus", "--json")
	testassert.False(t, code != 2 || stdout != "", "code=%d stdout=%q", code, stdout)
	detail = jsonObject(t, stderr)["error"].(map[string]any)
	testassert.Eq[any](t, detail["code"], "issue_invalid_query", "stderr=%s", stderr)
	// A failure that is not an issue error is a plain failure.
	code, _, stderr = runIssue(t, &stubResolver{issueErr: errPlain}, "show", "42", "--json")
	detail = jsonObject(t, stderr)["error"].(map[string]any)
	testassert.False(t, code != 1 || detail["code"] != "failed", "code=%d stderr=%s", code, stderr)
}

func TestIssueResultObjectsOfTheQueryCommands(t *testing.T) {
	repository := importTestRepository()
	stub := &stubResolver{repository: repository, snapshot: importTestSnapshot(repository, 42), page: IssuePage{Repository: repository, Limit: 30}}
	for name, tc := range map[string]struct {
		args   []string
		fields []string
	}{
		"repo": {[]string{"repo", "--json"}, []string{"host", "owner", "name", "url", "private", "remote"}},
		"list": {[]string{"list", "--json"}, []string{"repository", "issues", "limit", "more"}},
		"show": {[]string{"show", "42", "--json"}, []string{"repository", "issue"}},
	} {
		code, stdout, stderr := runIssue(t, stub, tc.args...)
		testassert.False(t, code != 0 || stderr != "", "%s: code=%d stderr=%q", name, code, stderr)
		object := jsonObject(t, stdout)
		for _, field := range tc.fields {
			testassert.HasKey(t, object, field, "%s: no %q in %s", name, field, stdout)
		}
	}
}

func TestIssueImportAndTriageResultObjects(t *testing.T) {
	importTestBoard(t)
	repository := importTestRepository()
	stub := &stubResolver{repository: repository, snapshot: importTestSnapshot(repository, 42)}
	code, stdout, stderr := runIssue(t, stub, "import", "42", "--json")
	testassert.False(t, code != 0 || stderr != "", "import: code=%d stderr=%q", code, stderr)
	imported := jsonObject(t, stdout)
	for _, field := range []string{"task_id", "state", "path", "existing", "source_key", "source_url", "comments_loaded"} {
		testassert.HasKey(t, imported, field, "import: no %q in %s", field, stdout)
	}

	old := triageStarter
	t.Cleanup(func() { triageStarter = old })
	triageStarter = func(TriageLaunch) (TriageOutcome, error) {
		return TriageOutcome{Agent: "claude", Launcher: "tmux", Address: "session:win:pane", Warnings: []string{"first warning"}}, nil
	}
	code, stdout, stderr = runIssue(t, stub, "triage", "42", "--json")
	testassert.False(t, code != 0 || stderr != "", "triage: code=%d stderr=%q", code, stderr)
	triage := jsonObject(t, stdout)
	testassert.False(t, triage["agent"] != "claude" || triage["launcher"] != "tmux" || triage["issue"] != "dualface/kander#42" || triage["address"] != "session:win:pane", "triage: %s", stdout)
	notices, _ := triage["notices"].([]any)
	testassert.False(t, len(notices) != 1 || notices[0].(map[string]any)["code"] != "launch_warning" || notices[0].(map[string]any)["message"] != "first warning", "triage notices: %s", stdout)

	triageStarter = func(TriageLaunch) (TriageOutcome, error) {
		return TriageOutcome{}, errors.New("simulated terminal failure")
	}
	code, stdout, stderr = runIssue(t, stub, "triage", "42", "--json")
	testassert.False(t, code != 1 || stdout != "", "failed triage: code=%d stdout=%q", code, stdout)
	detail := jsonObject(t, stderr)["error"].(map[string]any)
	testassert.False(t, detail["code"] != "failed" || !strings.Contains(detail["message"].(string), "simulated terminal failure"), "failed triage stderr=%s", stderr)
}

func TestResultCommandWithJSON(t *testing.T) {
	_, repo, id, fake := resultFixture(t)
	provider := &resultCommandProvider{stubResolver: &stubResolver{repository: repo}, resultFake: fake}
	factory := func() IssueProvider { return provider }
	run := func(args ...string) (int, string, string) {
		t.Helper()
		var out, diagnostics bytes.Buffer
		base := []string{"result", "42", "--card", id, "--repo", "github.com/dualface/kander", "--json"}
		return commandtest.Capture(func() int {
			return commandtest.Run(newCommand(factory, &out, &diagnostics), append(base, args...)...)
		})
	}
	code, stdout, stderr := run("--action", "inspect")
	testassert.False(t, code != 0 || stderr != "", "inspect: code=%d stderr=%q", code, stderr)
	var inspection ResultInspection
	err := json.Unmarshal([]byte(stdout), &inspection)
	testassert.False(t, err != nil || jsonObject(t, stdout) == nil, "inspect: %q %v", stdout, err)

	old := triageStarter
	t.Cleanup(func() { triageStarter = old })
	triageStarter = func(TriageLaunch) (TriageOutcome, error) {
		return TriageOutcome{}, errors.New("simulated terminal failure")
	}
	code, stdout, stderr = run()
	testassert.False(t, code != 1 || stdout != "", "start: code=%d stdout=%q", code, stdout)
	detail := jsonObject(t, stderr)["error"].(map[string]any)
	testassert.False(t, detail["code"] != "failed" || !strings.Contains(detail["message"].(string), "simulated terminal failure"), "start stderr=%s", stderr)
}

// A launcher that takes the terminal is refused with --json before the evidence, the result
// snapshot, or a receipt is written, with the code and exit status of an interactive form, so the
// same request can be repeated without --json. The error keeps its status through the issue
// command's own error wrapper.
func TestTerminalLauncherIsRefusedBeforeAnythingIsWrittenWithJSON(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	oldStarter, oldGate := triageStarter, launcherGate
	t.Cleanup(func() { triageStarter, launcherGate = oldStarter, oldGate })
	started := false
	triageStarter = func(TriageLaunch) (TriageOutcome, error) {
		started = true
		return TriageOutcome{}, nil
	}
	launcherGate = func(launcher string) error {
		if launcher != "foreground" {
			return nil
		}
		return command.Interactive("the foreground launcher needs a terminal")
	}
	provider := &resultCommandProvider{stubResolver: &stubResolver{repository: repo}, resultFake: fake}
	factory := func() IssueProvider { return provider }
	for name, args := range map[string][]string{
		"result": {"result", "42", "--card", id, "--repo", "github.com/dualface/kander", "--json", "--launcher", "foreground"},
		"triage": {"triage", "42", "--card", id, "--repo", "github.com/dualface/kander", "--json", "--launcher", "foreground"},
	} {
		var out, diagnostics bytes.Buffer
		code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(newCommand(factory, &out, &diagnostics), args...) })
		testassert.False(t, code != 2 || stdout != "", "%s: code=%d stdout=%q stderr=%q", name, code, stdout, stderr)
		detail := jsonObject(t, stderr)["error"].(map[string]any)
		testassert.False(t, detail["code"] != command.CodeInteractive, "%s: stderr=%s", name, stderr)
	}
	testassert.False(t, started, "a session was started")
	if _, err := os.Stat(board.CacheRoot(root)); err == nil {
		entries, _ := os.ReadDir(board.CacheRoot(root))
		testassert.Eq(t, len(entries), 0, "the refusal left cache entries")
	}
}
