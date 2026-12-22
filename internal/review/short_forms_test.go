package review

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func pinEnglish(t *testing.T) {
	t.Helper()
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"--lang", "en"})
}

func pinDefaultConfig(t *testing.T) {
	t.Helper()
	home := testkit.IsolatedHome(t)
	testkit.WriteConfig(t, filepath.Join(home, "config.json"), config.DefaultConfig(), testkit.SetConfigEnv())
	pinEnglish(t)
}

func TestOpenRequiresBothRoles(t *testing.T) {
	pinEnglish(t)
	for _, tc := range []struct {
		name  string
		roles []string
		want  string
	}{
		{"missing role", []string{"PMQA=required"}, "missing for Security"},
		{"both not applicable", []string{"PMQA=N/A: docs", "Security=N/A: docs"}, "kander review skip"},
		{"no reason", []string{"PMQA=required", "Security=N/A:"}, "ROLE=required"},
		{"unknown role", []string{"QA=required"}, "unknown role"},
		{"repeated role", []string{"PMQA=required", "PMQA=required"}, "more than once"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"open", t.TempDir(), "20261222-open-roles-task"}
			for _, role := range tc.roles {
				args = append(args, "--role", role)
			}
			code, _, stderr := commandtest.Capture(func() int { return commandtest.Run(NewCommand(), args...) })
			testassert.Eq(t, code, 2, stderr)
			testassert.Contains(t, stderr, tc.want)
		})
	}
}

func TestAdvanceFileAndReasonAreExclusive(t *testing.T) {
	pinDefaultConfig(t)
	code, _, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "--task", "20261222-open-roles-task", "--batch-id", "batch", "--advance-file", "/tmp/advance.json",
			"--advance-reason", "fix", "--card-context", t.TempDir(), strings.Repeat("a", 40), strings.Repeat("b", 40), "PMQA")
	})
	testassert.Eq(t, code, 2, stderr)
	testassert.Contains(t, stderr, "--advance-file")
	testassert.Contains(t, stderr, "--advance-reason")
}

func TestShortFormsNeedATask(t *testing.T) {
	pinDefaultConfig(t)
	code, _, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "--card-context", t.TempDir(), strings.Repeat("a", 40), strings.Repeat("b", 40), "PMQA")
	})
	testassert.Eq(t, code, 2, stderr)
	testassert.Contains(t, stderr, "--task required")
}

func TestUnboundReviewPrintsOnlyTheLastTenStderrLines(t *testing.T) {
	runtime := t.TempDir()
	path := filepath.Join(runtime, "error.log")
	var noise strings.Builder
	for i := range 12 {
		fmt.Fprintf(&noise, "line %02d\n", i)
	}
	testassert.NoErr(t, os.WriteFile(path, []byte(noise.String()), 0o600))
	_, _, stderr := commandtest.Capture(func() int {
		testassert.NoErr(t, reportReviewerRemarks(reviewContext{}, runtime, path))
		return 0
	})
	testassert.Eq(t, strings.Count(stderr, "line "), 10)
	testassert.True(t, strings.HasPrefix(stderr, "line 02\n") && strings.HasSuffix(stderr, "line 11\n"), stderr)
}
