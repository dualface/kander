package remote

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestGitVersionWarning(t *testing.T) {
	unknown := config.Text("remote.git_version_unknown")
	for _, tc := range []struct{ line, want string }{
		{"git version 1.99.0", config.Text("remote.git_legacy_paths", "1.99.0", "2.38")},
		{"git version 2.30.2.windows.1", config.Text("remote.git_legacy_paths", "2.30.2", "2.38")},
		{"git version 2.31.0", config.Text("remote.git_legacy_merge", "2.31.0", "2.38")},
		{"git version 2.37.3 (Apple Git-135)", config.Text("remote.git_legacy_merge", "2.37.3", "2.38")},
		{"git version 2.38", ""},
		{"git version 2.38.0.windows.1", ""},
		{"git version 2.39.5 (Apple Git-154)", ""},
		{"git version 2.100.0", ""},
		{"git version 3.0.0", ""},
		{"", unknown},
		{"git version 2.3x", unknown},
		{"git version 2.30.0\nsecret", unknown},
		{"git version 2.30.0\x1b[31m", unknown},
		{"git version 2.9999999999999999999999.0", unknown},
	} {
		testassert.Eq(t, gitVersionWarning(tc.line), tc.want, "input %q", tc.line)
	}
}

func TestGitVersionMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	testassert.Eq(t, GitVersionWarning(), config.Text("remote.git_missing", "2.38"))
}

func TestGitVersionProbeFailure(t *testing.T) {
	for _, tc := range []struct{ name, script string }{
		{"nonzero", "echo 'git version 2.38.0'; exit 1"},
		{"overflow", "printf 'git version 2.38.0%4096s' ' '"},
		{"timeout", "exec sleep 10"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrapGit(t, tc.script)
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			testassert.Eq(t, checkGitVersion(ctx), config.Text("remote.git_version_unknown"))
		})
	}
}

func TestInitGitVersionWarning(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	newPolicyClient(t, fake.serve(t), nil)
	t.Chdir(initRulesRepository(t))
	wrapGit(t, `if [ "$1" = --version ]; then echo 'git version 2.30.2.windows.1'; exit 0; fi
exec "$real" "$@"`)
	want := config.Text("remote.git_legacy_paths", "2.30.2", "2.38")
	requireNotice(t, runInitJSON(t), "git_version_warning", want)
	code, out, diagnostics := runCommand(NewInitCommand)
	testassert.Eq(t, code, 0, "init: %s", diagnostics)
	testassert.NotContains(t, out, want)
	testassert.Eq(t, strings.Count(diagnostics, want), 1)
}
