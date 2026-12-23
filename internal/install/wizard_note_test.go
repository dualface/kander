package install

import (
	"strings"
	"testing"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestNoteRendersKeysAndSpecialPathsLiterally(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})

	var captured huh.Field
	oldRun := runWizardForm
	runWizardForm = func(field huh.Field) error {
		captured = field
		return nil
	}
	t.Cleanup(func() { runWizardForm = oldRun })

	body := strings.Join([]string{
		config.Text("migrate.config_policy_note"),
		"Keys: review_stages, kanban_agents, agents.<name>.config_dir, agent_language",
		"Paths: /tmp/my_work/star*dir/`quoted`/file_name.json",
		`Windows: C:\Users\my_user\kander_v1\config.json`,
		`Edge: \\_*\` + "`" + `end\`,
	}, "\n")

	err := (TerminalWizardUI{}).Note("Step 1/3 · Configuration Migration", body)
	testassert.NoErr(t, err)
	testassert.NotNil(t, captured)

	rendered := captured.WithWidth(120).View()
	plain := ansi.Strip(rendered)

	for _, want := range []string{
		"review_stages",
		"review_mode",
		"combined_review",
		"kanban_agents",
		"agents.<name>.config_dir",
		"agent_language",
		"/tmp/my_work/star*dir/`quoted`/file_name.json",
		`C:\Users\my_user\kander_v1\config.json`,
		`\\_*\` + "`" + `end\`,
	} {
		testassert.Contains(t, plain, want, "rendered note stripped or altered %q:\n%s", want, plain)
	}

	testassert.NotContains(t, rendered, "\x1b[3m", "note description must not render underscores as italic ANSI")
	testassert.NotContains(t, rendered, "\x1b[0;37;40m", "note description must not render backticks as codeblock ANSI")

	narrowRendered := captured.WithWidth(40).View()
	narrowPlain := ansi.Strip(narrowRendered)
	testassert.NotContains(t, narrowPlain, `review\_stages`, "narrow render must not leak escape backslashes")
	testassert.NotContains(t, narrowPlain, `star\*dir`, "narrow render must not leak escape backslashes")
	baselineMaxWidth := 0
	for line := range strings.SplitSeq(ansi.Strip(huh.NewNote().Title("Step 1/3").Description("plain text for narrow baseline").Next(true).WithWidth(40).View()), "\n") {
		baselineMaxWidth = max(baselineMaxWidth, ansi.StringWidth(line))
	}
	for line := range strings.SplitSeq(narrowPlain, "\n") {
		testassert.True(t, ansi.StringWidth(line) <= baselineMaxWidth, "narrow line exceeds baseline width %d (%d): %q", baselineMaxWidth, ansi.StringWidth(line), line)
	}
}
