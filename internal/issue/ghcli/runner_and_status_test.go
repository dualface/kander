package ghcli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/issue/ghcli/ghclitest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestExecRunnerInvokesDirectArgvInValidatedDirectory(t *testing.T) {
	ghclitest.Install(t)
	record := filepath.Join(t.TempDir(), "invocations.jsonl")
	t.Setenv(ghclitest.RecordEnv, record)
	ghclitest.Set(t, "gh", ghclitest.Options{Stdout: `{"ok":true}`})

	workdir := t.TempDir()
	resolvedWorkdir, err := filepath.EvalSymlinks(workdir)
	testassert.NoErr(t, err)
	runner := &ExecRunner{Program: "gh"}
	argv := []string{"repo", "view", "dualface/kander", "--json", "nameWithOwner,url,isPrivate"}
	stdout, stderr, err := runner.Run(context.Background(), workdir, argv, DefaultStdoutLimit)
	testassert.NoErr(t, err, "run")
	testassert.Eq(t, string(stdout), `{"ok":true}`, "stdout")
	testassert.Eq(t, len(stderr), 0, "stderr")
	invocations := ghclitest.Record(t, record)
	testassert.Eq(t, len(invocations), 1, "invocations")
	testassert.Eq(t, invocations[0].Directory, resolvedWorkdir, "directory")
	testassert.Eq(t, strings.Join(invocations[0].Argv, " "), strings.Join(argv, " "), "argv")
}

func TestExecRunnerReportsMissingProgram(t *testing.T) {
	runner := &ExecRunner{Program: "kander-provider-does-not-exist", MissingKind: issue.ErrorCLIUnavailable}
	_, _, err := runner.Run(context.Background(), t.TempDir(), []string{"--version"}, DefaultStdoutLimit)
	testassert.Err(t, err, "expected an error")
	testassert.Eq(t, issue.KindOf(err), issue.ErrorCLIUnavailable, "kind=%q want %q", issue.KindOf(err), issue.ErrorCLIUnavailable)
}

func TestExecRunnerRejectsUnsafeDirectory(t *testing.T) {
	ghclitest.Install(t)
	file := filepath.Join(t.TempDir(), "not-a-directory")
	testassert.NoErr(t, os.WriteFile(file, []byte("x"), 0o600))
	runner := &ExecRunner{Program: "gh"}
	if _, _, err := runner.Run(context.Background(), file, []string{"--version"}, DefaultStdoutLimit); issue.KindOf(err) != issue.ErrorInvalidDirectory {
		t.Fatalf("file directory: kind=%q err=%v", issue.KindOf(err), err)
	}
	if _, _, err := runner.Run(context.Background(), filepath.Join(t.TempDir(), "missing"), []string{"--version"}, DefaultStdoutLimit); issue.KindOf(err) != issue.ErrorInvalidDirectory {
		t.Fatalf("missing directory: kind=%q err=%v", issue.KindOf(err), err)
	}
	if _, _, err := runner.Run(context.Background(), "", []string{"--version"}, DefaultStdoutLimit); issue.KindOf(err) != issue.ErrorInvalidDirectory {
		t.Fatalf("empty directory: kind=%q err=%v", issue.KindOf(err), err)
	}
}

func TestExecRunnerBoundsStdout(t *testing.T) {
	ghclitest.Install(t)
	ghclitest.Set(t, "gh", ghclitest.Options{Stdout: strings.Repeat("x", 4096), Repeat: 64})
	runner := &ExecRunner{Program: "gh"}
	stdout, _, err := runner.Run(context.Background(), t.TempDir(), []string{"--version"}, 1024)
	testassert.Eq(t, issue.KindOf(err), issue.ErrorOutputLimit, "kind=%q err=%v", issue.KindOf(err), err)
	testassert.False(t, len(stdout) > 1024, "kept %d bytes, want at most 1024", len(stdout))
}

func TestExecRunnerBoundsStderr(t *testing.T) {
	ghclitest.Install(t)
	ghclitest.Set(t, "gh", ghclitest.Options{Stderr: strings.Repeat("e", 4096), Repeat: 64, Exit: 1})
	runner := &ExecRunner{Program: "gh", StderrLimit: 512}
	_, _, err := runner.Run(context.Background(), t.TempDir(), []string{"--version"}, DefaultStdoutLimit)
	testassert.Eq(t, issue.KindOf(err), issue.ErrorOutputLimit, "kind=%q err=%v", issue.KindOf(err), err)
}

func TestExecRunnerTimesOut(t *testing.T) {
	ghclitest.Install(t)
	ghclitest.Set(t, "gh", ghclitest.Options{Sleep: 30 * time.Second, Stdout: "late"})
	runner := &ExecRunner{Program: "gh", Timeout: 200 * time.Millisecond}
	started := time.Now()
	_, _, err := runner.Run(context.Background(), t.TempDir(), []string{"--version"}, DefaultStdoutLimit)
	testassert.Eq(t, issue.KindOf(err), issue.ErrorTimeout, "kind=%q err=%v", issue.KindOf(err), err)
	elapsed := time.Since(started)
	testassert.False(t, elapsed > 10*time.Second, "timeout took %s", elapsed)
}

func TestExecRunnerRedactsTokensInDiagnostics(t *testing.T) {
	const token = "gho_abcdefghijklmnopqrstuvwxyz012345"
	ghclitest.Install(t)
	ghclitest.Set(t, "gh", ghclitest.Options{Stderr: "authentication failed for " + token, Exit: 1})
	runner := &ExecRunner{Program: "gh"}
	_, _, err := runner.Run(context.Background(), t.TempDir(), []string{"--version"}, DefaultStdoutLimit)
	testassert.Err(t, err, "expected an error")
	testassert.Eq(t, issue.KindOf(err), issue.ErrorCommandFailed, "kind=%q", issue.KindOf(err))
	message := err.Error()
	testassert.NotContains(t, message, token, "error leaks the token")
	testassert.Contains(t, message, "[REDACTED]", "error has no redaction marker")
}

func TestExecRunnerReturnsInvalidUTF8Unchanged(t *testing.T) {
	ghclitest.Install(t)
	ghclitest.Set(t, "gh", ghclitest.Options{InvalidUTF8: true})
	runner := &ExecRunner{Program: "gh"}
	stdout, _, err := runner.Run(context.Background(), t.TempDir(), []string{"--version"}, DefaultStdoutLimit)
	testassert.NoErr(t, err, "run")
	testassert.False(t, utf8.Valid(stdout), "expected invalid UTF-8, got %q", stdout)
}

func TestParseAuthStatus(t *testing.T) {
	output := "github.com\n" +
		"  \u2713 Logged in to github.com account dualface (/home/u/.config/gh/hosts.yml)\n" +
		"  - Active account: true\n" +
		"  - Token: gho_****\n" +
		"ghe.example.com\n" +
		"  X Failed to log in to ghe.example.com account svc\n"
	hosts := parseAuthStatus(output)
	testassert.Eq(t, len(hosts), 2, "hosts")
	if !hosts[0].Authenticated || hosts[0].Host != "github.com" || hosts[0].Account != "dualface" || hosts[0].Source != "/home/u/.config/gh/hosts.yml" {
		t.Fatalf("first host=%+v", hosts[0])
	}
	if hosts[1].Authenticated || hosts[1].Host != "ghe.example.com" || hosts[1].Account != "svc" {
		t.Fatalf("second host=%+v", hosts[1])
	}
}

func TestParseAuthStatusWithoutAccounts(t *testing.T) {
	hosts := parseAuthStatus("You are not logged into any GitHub hosts. To log in, run: gh auth login\n")
	testassert.Eq(t, len(hosts), 0, "hosts")
}

func TestParseVersion(t *testing.T) {
	testassert.Eq(t, parseVersion([]byte("gh version 2.46.0 (2025-12-13 Ubuntu 2.46.0-4)\nhttps://github.com/cli/cli/releases/tag/v2.46.0\n")), "2.46.0", "version")
	testassert.Eq(t, parseVersion([]byte("unexpected output")), "unexpected output", "version")
}

func TestStatusWithoutCLI(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	status := NewProvider(Options{}).Status(context.Background())
	testassert.False(t, status.Available, "status=%+v", status)
	testassert.NotEq(t, status.Error, "", "expected a diagnostic for a missing CLI")
}

func TestStatusSanitizesHostileProbeOutput(t *testing.T) {
	ghclitest.Install(t)
	ghclitest.SetRoutes(t, "gh", map[string]ghclitest.Options{
		"--version":   {Stdout: "gh version \x1b]0;pwn\x07 1.0\n"},
		"auth status": {Stdout: "Logged in to \x1b[2Jevil.example.com account \x1b[31mroot\x07 (key\x1b[2Jring)\n"},
	})
	status := NewProvider(Options{}).Status(context.Background())
	testassert.True(t, status.Available, "status=%+v", status)
	joined := status.Path + status.Version + status.Error
	for _, host := range status.Hosts {
		joined += host.Host + host.Account + host.Source
	}
	testassert.False(t, strings.ContainsAny(joined, "\x1b\x07"), "probe output reached doctor unsanitized: %q", joined)
	testassert.False(t, !strings.Contains(joined, "evil.example.com") || !strings.Contains(joined, "root"), "sanitizing the probe dropped the real values: %q", joined)
}

func TestStatusSanitizesExecutablePath(t *testing.T) {
	testkit.SkipOnWindows(t, "Windows file names cannot contain control characters")
	directory := filepath.Join(t.TempDir(), "bin\x1b[2J")
	testassert.NoErr(t, os.MkdirAll(directory, 0o755))
	executable, err := os.Executable()
	testassert.NoErr(t, err)
	data := []byte(testkit.ReadFile(t, executable))
	name := "gh"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	testassert.NoErr(t, os.WriteFile(filepath.Join(directory, name), data, 0o755))
	t.Setenv(ghclitest.ActivationEnv, "1")
	t.Setenv("PATH", directory+string(os.PathListSeparator)+os.Getenv("PATH"))
	ghclitest.SetRoutes(t, "gh", map[string]ghclitest.Options{"--version": {Stdout: "gh version 2.46.0 (2025-12-13 Ubuntu 2.46.0-4)\n"}})
	status := NewProvider(Options{}).Status(context.Background())
	testassert.True(t, status.Available, "status=%+v", status)
	testassert.False(t, strings.ContainsRune(status.Path, 0x1b), "path=%q keeps a terminal escape", status.Path)
}

func TestStatusWithFakeCLI(t *testing.T) {
	ghclitest.Install(t)
	ghclitest.SetRoutes(t, "gh", map[string]ghclitest.Options{
		"--version":   {Stdout: "gh version 2.46.0 (2025-12-13 Ubuntu 2.46.0-4)\n"},
		"auth status": {Stdout: "github.com\n  \u2713 Logged in to github.com account dualface (keyring)\n"},
	})
	t.Setenv("GH_TOKEN", "ghp_abcdefghijklmnopqrstuvwxyz012345")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_ENTERPRISE_TOKEN", "")
	t.Setenv("GITHUB_ENTERPRISE_TOKEN", "")

	status := NewProvider(Options{}).Status(context.Background())
	testassert.True(t, status.Available, "status=%+v", status)
	testassert.Eq(t, status.Version, "2.46.0", "version")
	testassert.NotEq(t, status.Path, "", "path is empty")
	testassert.Eq(t, status.Error, "")
	testassert.False(t, len(status.Hosts) != 1 || !status.Authenticated() || status.Hosts[0].Account != "dualface" || status.Hosts[0].Source != "keyring", "hosts=%+v", status.Hosts)
	testassert.False(t, len(status.EnvTokens) != 1 || status.EnvTokens[0] != "GH_TOKEN", "env tokens=%v", status.EnvTokens)
	testassert.NotContains(t, status.Error+status.Version+status.Path, "ghp_", "status leaks a token")
}

func TestStatusReportsNotAuthenticatedState(t *testing.T) {
	ghclitest.Install(t)
	ghclitest.SetRoutes(t, "gh", map[string]ghclitest.Options{
		"--version":   {Stdout: "gh version 2.46.0 (2025-12-13 Ubuntu 2.46.0-4)\n"},
		"auth status": {Stdout: "You are not logged into any GitHub hosts. To log in, run: gh auth login\n", Exit: 1},
	})
	status := NewProvider(Options{}).Status(context.Background())
	testassert.False(t, len(status.Hosts) != 0 || status.Authenticated(), "hosts=%+v", status.Hosts)
	testassert.Eq(t, status.Error, "", "unauthenticated state must not be a probe failure")
}

func resultIssueJSON(count int) string {
	return strings.TrimSuffix(issueJSON(42, "result", false), "}") + fmt.Sprintf(`,"id":42,"comments":%d}`, count)
}
func resultRoute(endpoint string, params [][2]string) string {
	return strings.Join(apiArgs("github.com", endpoint, params), " ")
}
func resultReadRoutes(count int, comments string) map[string]ghclitest.Options {
	base := "repos/dualface/kander/issues/42"
	page := [][2]string{{"per_page", "100"}, {"page", "1"}}
	return map[string]ghclitest.Options{
		resultRoute(base, nil):              {Stdout: resultIssueJSON(count)},
		resultRoute("user", nil):            {Stdout: `{"id":7}`},
		resultRoute(base+"/events", page):   {Stdout: `[{"id":10,"event":"reopened"}]`},
		resultRoute(base+"/comments", page): {Stdout: comments},
	}
}

func TestResultProviderCompleteReadAndWriteArgv(t *testing.T) {
	ghclitest.Install(t)
	// Route the issue metadata by a trailing boundary to avoid matching its
	// comments/events endpoints in the fake's substring routing.
	routes := resultReadRoutes(1, `[{"id":55,"body":"human result","user":{"id":8}}]`)
	base := "repos/dualface/kander/issues/42"
	// Metadata request has no -f page fields; unlike a suffix-only route this
	// exact argv prefix is disjoint from paginated paths.
	ghclitest.SetRoutes(t, "gh", routes)
	provider := NewProvider(Options{})
	out, err := provider.ReadResult(context.Background(), testRepository(), 42)
	testassert.NoErr(t, err)
	testassert.False(t, out.StateVersion != "42:10" || out.ActorID != 7 || len(out.Comments) != 1 || out.Comments[0].AuthorID != 8, "out=%+v", out)
	body := "Verified `go test ./...`; $(never execute).\nNo remaining work."
	comment := fmt.Sprintf(`{"id":56,"body":%q,"user":{"id":7}}`, body)
	log := t.TempDir() + "/calls.jsonl"
	t.Setenv(ghclitest.RecordEnv, log)
	ghclitest.SetRoutes(t, "gh", nil)
	ghclitest.Set(t, "gh", ghclitest.Options{Stdout: comment})
	posted, err := provider.PostResult(context.Background(), testRepository(), 42, body)
	testassert.False(t, err != nil || posted.Body != body, "post=%+v err=%v", posted, err)
	data, _ := os.ReadFile(log)
	call := testkit.UnmarshalJSON[struct {
		Argv []string `json:"argv"`
	}](t, data)
	testassert.Contains(t, strings.Join(call.Argv, "|"), "--method|POST|-f|body="+body+"|"+base+"/comments", "argv")
	ghclitest.Set(t, "gh", ghclitest.Options{Stdout: strings.Replace(resultIssueJSON(1), `"state":"open"`, `"state":"closed"`, 1)})
	testassert.NoErr(t, provider.CloseResult(context.Background(), testRepository(), 42))
}

func TestResultProviderRejectsIncompleteUnreadableAndForeignReplies(t *testing.T) {
	ghclitest.Install(t)
	base := "repos/dualface/kander/issues/42"
	for _, mode := range []string{"count-mismatch", "bad-author", "auth", "foreign", "bad-events", "too-many-pages"} {
		t.Run(mode, func(t *testing.T) {
			routes := resultReadRoutes(1, `[{"id":55,"body":"result","user":{"id":8}}]`)
			switch mode {
			case "count-mismatch":
				routes[resultRoute(base, nil)] = ghclitest.Options{Stdout: resultIssueJSON(2)}
			case "bad-author":
				routes[resultRoute(base+"/comments", [][2]string{{"per_page", "100"}, {"page", "1"}})] = ghclitest.Options{Stdout: `[{"id":55,"body":"result"}]`}
			case "auth":
				routes[resultRoute("user", nil)] = ghclitest.Options{Stderr: "HTTP 401: Bad credentials", Exit: 1}
			case "foreign":
				routes[resultRoute(base, nil)] = ghclitest.Options{Stdout: strings.Replace(resultIssueJSON(1), "dualface/kander/issues/42", "other/repo/issues/42", 1)}
			case "bad-events":
				routes[resultRoute(base+"/events", [][2]string{{"per_page", "100"}, {"page", "1"}})] = ghclitest.Options{Stdout: `[{"event":"reopened"}]`}
			case "too-many-pages":
				full := []string{}
				for i := 0; i < 100; i++ {
					full = append(full, fmt.Sprintf(`{"id":%d,"event":"labeled"}`, i+1))
				}
				for page := 1; page <= 10; page++ {
					routes[resultRoute(base+"/events", [][2]string{{"per_page", "100"}, {"page", fmt.Sprint(page)}})] = ghclitest.Options{Stdout: "[" + strings.Join(full, ",") + "]"}
				}
			}
			ghclitest.SetRoutes(t, "gh", routes)
			testassert.Err(t, testassert.ErrOf(NewProvider(Options{}).ReadResult(context.Background(), testRepository(), 42)), "unsafe result observation accepted")
		})
	}
}

func TestResultWriteDistinguishesDefiniteRejectionFromUncertainty(t *testing.T) {
	ghclitest.Install(t)
	cases := []struct {
		name   string
		stderr string
		want   bool
	}{}
	for _, code := range []int{400, 401, 403, 404, 410, 413, 422, 429, 408, 500, 503} {
		cases = append(cases, struct {
			name   string
			stderr string
			want   bool
		}{fmt.Sprint(code), fmt.Sprintf("gh: request failed (HTTP %d)\n", code), code < 500 && code != 408})
	}
	cases = append(cases, []struct {
		name   string
		stderr string
		want   bool
	}{
		{"scope", "gh: Not Found (HTTP 404)\ngh: This API operation needs the \"repo\" scope. To request it, run:  gh auth refresh -h github.com -s repo\n", true},
		{"SSO", "gh: Resource protected by organization SAML enforcement (HTTP 403)\nAuthorize in your web browser: https://github.com/orgs/example/sso\n", true},
		{"plain status", "gh: HTTP 403\n", true},
		{"unknown trailing failure", "gh: request failed (HTTP 403)\nunexpected transport failure\n", false},
		{"server error with embedded status", "gh: upstream reported (HTTP 403) (HTTP 503)\n", false},
		{"server error with later status", "gh: failed (HTTP 503)\ngh: request failed (HTTP 403)\n", false},
	}...)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ghclitest.Set(t, "gh", ghclitest.Options{Stderr: tc.stderr, Exit: 1})
			_, err := NewProvider(Options{}).PostResult(context.Background(), testRepository(), 42, "result")
			testassert.Err(t, err, "failure reported success")
			var rejected *issue.ResultWriteRejection
			testassert.Eq(t, errors.As(err, &rejected), tc.want, "classification for")
		})
	}
}
