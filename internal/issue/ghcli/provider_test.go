package ghcli

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/issue/ghcli/ghclitest"
	"github.com/dualface/kander/v2/internal/testassert"
)

type fakeResponse struct {
	stdout string
	stderr string
	err    error
}

type fakeRunner struct {
	responses   map[string]fakeResponse
	calls       []string
	directories []string
}

func (f *fakeRunner) Run(_ context.Context, directory string, argv []string, _ int64) ([]byte, []byte, error) {
	key := strings.Join(argv, " ")
	f.calls = append(f.calls, key)
	f.directories = append(f.directories, directory)
	response, ok := f.responses[key]
	if !ok {
		return nil, nil, errors.New("unexpected command: " + key)
	}
	return []byte(response.stdout), []byte(response.stderr), response.err
}

const (
	gitConfigKey     = "config --local --list"
	repoViewKey      = "repo view github.com/dualface/kander --json nameWithOwner,url,isPrivate"
	defaultRepoJSON  = `{"isPrivate":true,"nameWithOwner":"dualface/kander","url":"https://github.com/dualface/kander"}`
	remoteOriginOnly = "core.bare=false\nremote.origin.url=https://github.com/dualface/kander.git\nremote.origin.fetch=+refs/heads/*:refs/remotes/origin/*\n"
)

func newTestProvider(t *testing.T, gh, git map[string]fakeResponse, env map[string]string) (*Provider, *fakeRunner, *fakeRunner) {
	t.Helper()
	ghRunner := &fakeRunner{responses: gh}
	gitRunner := &fakeRunner{responses: git}
	provider := NewProvider(Options{Gh: ghRunner, Git: gitRunner, Env: func(key string) string { return env[key] }})
	return provider, ghRunner, gitRunner
}

func TestResolveRepositoryFromSingleRemote(t *testing.T) {
	provider, ghRunner, _ := newTestProvider(t,
		map[string]fakeResponse{repoViewKey: {stdout: defaultRepoJSON}},
		map[string]fakeResponse{gitConfigKey: {stdout: remoteOriginOnly}},
		nil,
	)
	repository, err := provider.ResolveRepository(context.Background(), t.TempDir(), "")
	testassert.NoErr(t, err, "resolve")
	want := issue.Repository{
		Host: "github.com", Owner: "dualface", Name: "kander",
		URL: "https://github.com/dualface/kander", Private: true, Remote: "origin",
	}
	testassert.Eq(t, repository, want, "repository")
	testassert.Eq(t, len(ghRunner.calls), 1, "gh calls")
}

func TestResolveRepositoryNeverGuessesBetweenRemotes(t *testing.T) {
	git := map[string]fakeResponse{gitConfigKey: {stdout: "remote.origin.url=https://github.com/dualface/kander.git\nremote.upstream.url=https://github.com/cli/cli.git\n"}}
	provider, ghRunner, _ := newTestProvider(t, map[string]fakeResponse{}, git, nil)
	_, err := provider.ResolveRepository(context.Background(), t.TempDir(), "")
	testassert.Eq(t, issue.KindOf(err), issue.ErrorAmbiguousRemotes, "kind=%q err=%v", issue.KindOf(err), err)
	testassert.Eq(t, len(ghRunner.calls), 0, "an ambiguous repository must not reach the provider")
	structured := err.(*issue.Error)
	joined := strings.Join(structured.Candidates, " ")
	for _, want := range []string{"dualface/kander (origin)", "cli/cli (upstream)"} {
		testassert.Contains(t, joined, want, "candidates")
	}
}

func TestResolveRepositoryHonorsSetDefaultRemote(t *testing.T) {
	git := map[string]fakeResponse{gitConfigKey: {stdout: "remote.origin.url=https://github.com/dualface/kander.git\nremote.upstream.url=https://github.com/cli/cli.git\nremote.upstream.gh-resolved=base\n"}}
	gh := map[string]fakeResponse{"repo view github.com/cli/cli --json nameWithOwner,url,isPrivate": {stdout: `{"isPrivate":false,"nameWithOwner":"cli/cli","url":"https://github.com/cli/cli"}`}}
	provider, _, _ := newTestProvider(t, gh, git, nil)
	repository, err := provider.ResolveRepository(context.Background(), t.TempDir(), "")
	testassert.NoErr(t, err, "resolve")
	testassert.False(t, repository.Owner != "cli" || repository.Name != "cli" || repository.Remote != "upstream", "repository=%+v", repository)
}

func TestResolveRepositoryDeduplicatesEquivalentRemotes(t *testing.T) {
	git := map[string]fakeResponse{gitConfigKey: {stdout: "remote.origin.url=https://github.com/dualface/kander.git\nremote.mirror.url=git@github.com:dualface/kander.git\n"}}
	provider, _, _ := newTestProvider(t,
		map[string]fakeResponse{repoViewKey: {stdout: defaultRepoJSON}},
		git,
		nil,
	)
	repository, err := provider.ResolveRepository(context.Background(), t.TempDir(), "")
	testassert.NoErr(t, err, "resolve")
	testassert.False(t, repository.Owner != "dualface" || repository.Name != "kander", "repository=%+v", repository)
}

func TestResolveRepositoryHonorsEnvironmentOverride(t *testing.T) {
	provider, _, gitRunner := newTestProvider(t,
		map[string]fakeResponse{"repo view acme/tool --json nameWithOwner,url,isPrivate": {stdout: `{"isPrivate":false,"nameWithOwner":"acme/tool","url":"https://github.com/acme/tool"}`}},
		map[string]fakeResponse{},
		map[string]string{EnvRepo: "acme/tool"},
	)
	repository, err := provider.ResolveRepository(context.Background(), t.TempDir(), "")
	testassert.NoErr(t, err, "resolve")
	testassert.False(t, repository.Owner != "acme" || repository.Name != "tool" || repository.Remote != "", "repository=%+v", repository)
	testassert.Eq(t, len(gitRunner.calls), 0, "explicit environment override must not probe remotes")
}

func TestResolveRepositoryHonorsEnvironmentHost(t *testing.T) {
	provider, _, _ := newTestProvider(t,
		map[string]fakeResponse{"repo view ghe.example.com/acme/tool --json nameWithOwner,url,isPrivate": {stdout: `{"isPrivate":true,"nameWithOwner":"acme/tool","url":"https://ghe.example.com/acme/tool"}`}},
		map[string]fakeResponse{},
		map[string]string{EnvRepo: "acme/tool", EnvHost: "ghe.example.com"},
	)
	repository, err := provider.ResolveRepository(context.Background(), t.TempDir(), "")
	testassert.NoErr(t, err, "resolve")
	testassert.Eq(t, repository.Host, "ghe.example.com", "host")
}

func TestResolveRepositoryRejections(t *testing.T) {
	const secret = "sup3rsecret"
	cases := []struct {
		name      string
		gh        map[string]fakeResponse
		git       map[string]fakeResponse
		env       map[string]string
		ref       string
		wantKind  issue.ErrorKind
		contains  string
		notHidden string
		noGH      bool
		noGit     bool
	}{
		{
			name:     "host_mismatch",
			gh:       map[string]fakeResponse{"repo view ghe.example.com/acme/tool --json nameWithOwner,url,isPrivate": {stdout: `{"isPrivate":true,"nameWithOwner":"acme/tool","url":"https://github.com/acme/tool"}`}},
			ref:      "ghe.example.com/acme/tool",
			wantKind: issue.ErrorInvalidResponse,
		},
		{
			name: "ported_reference", ref: "ghe.example.com:8443/acme/tool",
			wantKind: issue.ErrorUnsupportedHost, contains: "ghe.example.com:8443", noGH: true, noGit: true,
		},
		{
			name: "ported_env_host", env: map[string]string{EnvRepo: "acme/tool", EnvHost: "ghe.example.com:8443"},
			wantKind: issue.ErrorUnsupportedHost, noGH: true,
		},
		{
			name: "ported_remote", git: map[string]fakeResponse{gitConfigKey: {stdout: "remote.origin.url=https://ghe.example.com:8443/acme/tool.git\n"}},
			wantKind: issue.ErrorUnsupportedHost, contains: ":8443", noGH: true,
		},
		{
			name:     "ported_response_url",
			gh:       map[string]fakeResponse{repoViewKey: {stdout: `{"isPrivate":false,"nameWithOwner":"dualface/kander","url":"https://github.com:8443/dualface/kander"}`}},
			git:      map[string]fakeResponse{gitConfigKey: {stdout: remoteOriginOnly}},
			wantKind: issue.ErrorInvalidResponse,
		},
		{
			name: "credential_bearing_remote", git: map[string]fakeResponse{gitConfigKey: {stdout: "remote.origin.url=https://user:" + secret + "@github.com/dualface/kander.git\n"}},
			wantKind: issue.ErrorInsecureRemote, notHidden: secret, noGH: true,
		},
		{
			name:     "not_a_git_repository",
			git:      map[string]fakeResponse{gitConfigKey: {stderr: "fatal: --local can only be used inside a git repository", err: issue.NewError(issue.ErrorCommandFailed, "git", "fatal: --local can only be used inside a git repository")}},
			wantKind: issue.ErrorNotRepository,
		},
		{
			name: "without_remote", git: map[string]fakeResponse{gitConfigKey: {stdout: "core.bare=false\nremote.origin.fetch=+refs/heads/*:refs/remotes/origin/*\n"}},
			wantKind: issue.ErrorNoRemote,
		},
		{
			name: "invalid_reference", ref: "../etc/passwd",
			wantKind: issue.ErrorInvalidReference, noGH: true, noGit: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider, ghRunner, gitRunner := newTestProvider(t, tc.gh, tc.git, tc.env)
			_, err := provider.ResolveRepository(context.Background(), t.TempDir(), tc.ref)
			testassert.Eq(t, issue.KindOf(err), tc.wantKind, "kind=%q err=%v", issue.KindOf(err), err)
			if tc.contains != "" {
				testassert.Contains(t, err.Error(), tc.contains)
			}
			if tc.notHidden != "" {
				testassert.NotContains(t, err.Error(), tc.notHidden, "error leaks the credential")
			}
			if tc.noGH {
				testassert.Eq(t, len(ghRunner.calls), 0, "unexpected gh calls: %v", ghRunner.calls)
			}
			if tc.noGit {
				testassert.Eq(t, len(gitRunner.calls), 0, "unexpected git calls: %v", gitRunner.calls)
			}
		})
	}
}

func TestResolveRepositorySanitizesRemoteName(t *testing.T) {
	const hostile = "evil\x1b[2Jname"
	git := map[string]fakeResponse{gitConfigKey: {stdout: "remote." + hostile + ".url=https://github.com/dualface/kander.git\n"}}
	provider, _, _ := newTestProvider(t, map[string]fakeResponse{repoViewKey: {stdout: defaultRepoJSON}}, git, nil)
	repository, err := provider.ResolveRepository(context.Background(), t.TempDir(), "")
	testassert.NoErr(t, err, "resolve")
	testassert.False(t, strings.ContainsRune(repository.Remote, 0x1b), "remote=%q keeps a terminal escape", repository.Remote)
}

func TestResolveRepositorySanitizesCandidateLabels(t *testing.T) {
	const hostile = "evil\x1b[2Jname"
	git := map[string]fakeResponse{gitConfigKey: {stdout: "remote." + hostile + ".url=https://github.com/dualface/kander.git\nremote.upstream.url=https://github.com/cli/cli.git\n"}}
	provider, _, _ := newTestProvider(t, map[string]fakeResponse{}, git, nil)
	_, err := provider.ResolveRepository(context.Background(), t.TempDir(), "")
	testassert.Eq(t, issue.KindOf(err), issue.ErrorAmbiguousRemotes, "kind=%q err=%v", issue.KindOf(err), err)
	structured := err.(*issue.Error)
	testassert.Eq(t, len(structured.Candidates), 2, "candidates")
	for _, label := range structured.Candidates {
		testassert.False(t, strings.ContainsRune(label, 0x1b), "label=%q keeps a terminal escape", label)
	}
}

func TestResolveRepositoryValidatesProviderResponse(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "not json", body: "not json"},
		{name: "missing nameWithOwner", body: `{"url":"https://github.com/dualface/kander","isPrivate":false}`},
		{name: "missing isPrivate", body: `{"nameWithOwner":"dualface/kander","url":"https://github.com/dualface/kander"}`},
		{name: "url mismatch", body: `{"nameWithOwner":"dualface/kander","url":"https://github.com/other/repo","isPrivate":false}`},
		{name: "not https", body: `{"nameWithOwner":"dualface/kander","url":"http://github.com/dualface/kander","isPrivate":false}`},
		{name: "credential url", body: `{"nameWithOwner":"dualface/kander","url":"https://user:secret@github.com/dualface/kander","isPrivate":false}`},
		{name: "other repository", body: `{"nameWithOwner":"other/repo","url":"https://github.com/other/repo","isPrivate":false}`},
		{name: "non utf8", body: string([]byte{0xff, 0xfe})},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			provider, _, _ := newTestProvider(t,
				map[string]fakeResponse{repoViewKey: {stdout: test.body}},
				map[string]fakeResponse{gitConfigKey: {stdout: remoteOriginOnly}},
				nil,
			)
			_, err := provider.ResolveRepository(context.Background(), t.TempDir(), "")
			testassert.Eq(t, issue.KindOf(err), issue.ErrorInvalidResponse, "kind=%q err=%v", issue.KindOf(err), err)
		})
	}
}

func TestClassifyRepositoryFailure(t *testing.T) {
	ref := issue.RepositoryRef{Host: "github.com", Owner: "dualface", Name: "kander"}
	tests := []struct {
		name   string
		stderr string
		kind   issue.ErrorKind
	}{
		{name: "unauthenticated", stderr: "To get started with GitHub CLI, please run: gh auth login", kind: issue.ErrorUnauthenticated},
		{name: "not logged in", stderr: "not logged in to github.com. use 'gh auth login'", kind: issue.ErrorUnauthenticated},
		{name: "sso", stderr: "Resource protected by organization SAML enforcement", kind: issue.ErrorSSORequired},
		{name: "rate limited", stderr: "API rate limit exceeded for user ID 1", kind: issue.ErrorRateLimited},
		{name: "forbidden", stderr: "HTTP 403: Resource not accessible by integration", kind: issue.ErrorUnauthorized},
		{name: "not found", stderr: "HTTP 404: Not Found", kind: issue.ErrorNotFound},
		{name: "ambiguous", stderr: "no default repository has been set; use `gh repo set-default` to select one", kind: issue.ErrorAmbiguousRemotes},
		{name: "generic", stderr: "something went wrong", kind: issue.ErrorCommandFailed},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := classifyRepositoryFailure([]byte(test.stderr), errors.New("exit status 1"), ref)
			testassert.Eq(t, err.Kind, test.kind, "kind")
			testassert.False(t, test.kind == issue.ErrorNotFound && !strings.Contains(err.Detail, "dualface/kander"), "not-found detail=%q", err.Detail)
			testassert.False(t, test.kind != issue.ErrorNotFound && strings.Contains(err.Detail, "auth login") && strings.Contains(err.Detail, "gho_"), "detail leaks credentials: %q", err.Detail)
		})
	}
}

func TestProviderEndToEndThroughFakeCLI(t *testing.T) {
	ghclitest.Install(t)
	ghclitest.Set(t, "git", ghclitest.Options{Stdout: remoteOriginOnly})
	ghclitest.Set(t, "gh", ghclitest.Options{Stdout: defaultRepoJSON})
	record := t.TempDir() + "/calls.jsonl"
	t.Setenv(ghclitest.RecordEnv, record)

	workdir := t.TempDir()
	provider := NewProvider(Options{})
	repository, err := provider.ResolveRepository(context.Background(), workdir, "")
	testassert.NoErr(t, err, "resolve")
	testassert.False(t, repository.Host != "github.com" || repository.Owner != "dualface" || repository.Name != "kander" || !repository.Private || repository.Remote != "origin", "repository=%+v", repository)
	invocations := ghclitest.Record(t, record)
	testassert.Eq(t, len(invocations), 2, "invocations")
}

func TestProviderEndToEndEnvironmentOverrideOutsideWorktree(t *testing.T) {
	ghclitest.Install(t)
	ghclitest.Set(t, "git", ghclitest.Options{Stderr: "fatal: not a git repository", Exit: 128})
	ghclitest.Set(t, "gh", ghclitest.Options{Stdout: `{"isPrivate":false,"nameWithOwner":"acme/tool","url":"https://ghe.example.com/acme/tool"}`})
	t.Setenv(EnvRepo, "ghe.example.com/acme/tool")

	workdir := t.TempDir()
	repository, err := NewProvider(Options{}).ResolveRepository(context.Background(), workdir, "")
	testassert.NoErr(t, err, "resolve")
	testassert.False(t, repository.Host != "ghe.example.com" || repository.Owner != "acme" || repository.Name != "tool", "repository=%+v", repository)
}

func TestProviderEndToEndRejectsOversizedResponse(t *testing.T) {
	ghclitest.Install(t)
	ghclitest.Set(t, "git", ghclitest.Options{Stdout: remoteOriginOnly})
	ghclitest.Set(t, "gh", ghclitest.Options{Stdout: strings.Repeat("x", 4096), Repeat: 512})
	provider := NewProvider(Options{StdoutLimit: 2048, Gh: &ExecRunner{Program: "gh", StdoutLimit: 2048}})
	_, err := provider.ResolveRepository(context.Background(), t.TempDir(), "")
	testassert.Eq(t, issue.KindOf(err), issue.ErrorOutputLimit, "kind=%q err=%v", issue.KindOf(err), err)
}
