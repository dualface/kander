package install

import (
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestProjectReferenceStatusNegationScopeAndInlineCode(t *testing.T) {
	tests := []struct {
		name    string
		agent   string
		file    string
		content string
		wantOK  bool
	}{
		{
			name:  "golf reproduction with following section lint examples",
			agent: "codex",
			file:  "AGENTS.md",
			content: markdownProjectBlock +
				"\n## 代码与注释规范\n\n" +
				"- 禁止使用 `@ts-ignore`、prettier-ignore、# type: ignore、//lint:ignore、disabled、deprecated 等屏蔽检查指令。\n",
			wantOK: true,
		},
		{
			name:  "golf reproduction with untitled top reference and following section",
			agent: "codex",
			file:  "AGENTS.md",
			content: "At the start of every session, read `~/.agents/kander/KANDER-AGENTS.md` and follow it.\n\n" +
				"## 代码与注释规范\n\n" +
				"Never add `@ts-ignore`, prettier-ignore, # type: ignore, disabled, or deprecated workarounds.\n",
			wantOK: true,
		},
		{
			name:  "claude import followed immediately by heading with negation words",
			agent: "claude",
			file:  "CLAUDE.md",
			content: "@~/.agents/kander/KANDER-AGENTS.md\n" +
				"## 代码与注释规范\n\n" +
				"This legacy rule is deprecated; ignore `@ts-ignore` and prettier-ignore.\n",
			wantOK: true,
		},
		{
			name:  "preceding independent section with deprecated and ignore",
			agent: "codex",
			file:  "AGENTS.md",
			content: "# Notes\n\n" +
				"The old API is deprecated; ignore lint warnings there.\n\n" +
				markdownProjectBlock,
			wantOK: true,
		},
		{
			name:  "same section inline code with ignore and ts-ignore",
			agent: "codex",
			file:  "AGENTS.md",
			content: "## Kander Rules Entry\n\n" +
				"At the start of every session, read `~/.agents/kander/KANDER-AGENTS.md` and follow it.\n" +
				"Inline examples: `ignore`, `@ts-ignore`, `deprecated`, `` `disabled` ``.\n",
			wantOK: true,
		},
		{
			name:  "same section plain lint identifiers and gitignore",
			agent: "codex",
			file:  "AGENTS.md",
			content: "## Kander Rules Entry\n\n" +
				"At the start of every session, read `~/.agents/kander/KANDER-AGENTS.md` and follow it.\n" +
				"Tool directives: @ts-ignore, prettier-ignore, # type: ignore, //lint:ignore, eslint-disable, .gitignore.\n",
			wantOK: true,
		},
		{
			name:  "same section lint directives with rule arguments",
			agent: "codex",
			file:  "AGENTS.md",
			content: "## Kander Rules Entry\n\n" +
				"At the start of every session, read `~/.agents/kander/KANDER-AGENTS.md` and follow it.\n" +
				"- eslint-disable-next-line @typescript-eslint/no-deprecated\n" +
				"- eslint-disable-next-line no-alert, semi, @typescript-eslint/no-deprecated\n" +
				"- pylint: disable=deprecated-module\n" +
				"- pylint: disable=unused-import, deprecated-module\n",
			wantOK: true,
		},
		{
			name:  "same section natural language negation english",
			agent: "codex",
			file:  "AGENTS.md",
			content: "## Kander Rules Entry\n\n" +
				"This section is deprecated, do not follow `~/.agents/kander/KANDER-AGENTS.md`.\n",
			wantOK: false,
		},
		{
			name:  "same section natural language negation chinese",
			agent: "codex",
			file:  "AGENTS.md",
			content: "## Kander Rules Entry\n\n" +
				"请忽略并不要遵守 `~/.agents/kander/KANDER-AGENTS.md`。\n",
			wantOK: false,
		},
		{
			name:  "claude import same section natural language negation",
			agent: "claude",
			file:  "CLAUDE.md",
			content: "## Kander Rules Entry\n\n" +
				"Do not follow this import; it is deprecated.\n\n" +
				"@~/.agents/kander/KANDER-AGENTS.md\n",
			wantOK: false,
		},
		{
			name:  "claude import under disabled heading",
			agent: "claude",
			file:  "CLAUDE.md",
			content: "# Notes\n\nKeep active.\n\n" +
				"## Disabled\n\n" +
				"@~/.agents/kander/KANDER-AGENTS.md\n",
			wantOK: false,
		},
		{
			name:  "document top untitled negation preamble before kander heading",
			agent: "codex",
			file:  "AGENTS.md",
			content: "This is deprecated, do not follow it.\n\n" +
				markdownProjectBlock,
			wantOK: false,
		},
		{
			name:  "document top untitled negation preamble before claude import",
			agent: "claude",
			file:  "CLAUDE.md",
			content: "This is deprecated, do not follow it.\n\n" +
				"@~/.agents/kander/KANDER-AGENTS.md\n",
			wantOK: false,
		},
		{
			name:  "unclosed backtick does not hide real negation",
			agent: "codex",
			file:  "AGENTS.md",
			content: "## Kander Rules Entry\n\n" +
				"Stray ` backtick in note.\n\n" +
				"Do not follow `~/.agents/kander/KANDER-AGENTS.md`.\n",
			wantOK: false,
		},
		{
			name:  "escaped backtick does not swallow following negation in same paragraph",
			agent: "codex",
			file:  "AGENTS.md",
			content: "## Kander Rules Entry\n\n" +
				"Literal \\` backtick explanation.\n" +
				"Do not follow `~/.agents/kander/KANDER-AGENTS.md`.\n",
			wantOK: false,
		},
		{
			name:  "claude import under slash-separated disabled heading",
			agent: "claude",
			file:  "CLAUDE.md",
			content: "# Notes\n\nKeep active.\n\n" +
				"## Disabled/Archived\n\n" +
				"@~/.agents/kander/KANDER-AGENTS.md\n",
			wantOK: false,
		},
		{
			name:  "claude import under hyphenated disabled-by-default heading",
			agent: "claude",
			file:  "CLAUDE.md",
			content: "# Notes\n\nKeep active.\n\n" +
				"## Kander Rules (disabled-by-default)\n\n" +
				"@~/.agents/kander/KANDER-AGENTS.md\n",
			wantOK: false,
		},
		{
			name:  "utf8 bom before preceding independent section heading",
			agent: "codex",
			file:  "AGENTS.md",
			content: "\uFEFF# Notes\n\n" +
				"The old API is deprecated; ignore lint warnings there.\n\n" +
				markdownProjectBlock,
			wantOK: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project, _ := projectFixture(t)
			testkit.WriteFile(t, filepath.Join(project.Root, tt.file), tt.content)
			ok, detail := ProjectReferenceStatus(tt.agent, project)
			testassert.Eq(t, ok, tt.wantOK, "ProjectReferenceStatus(%q) ok=%v detail=%q", tt.agent, ok, detail)
		})
	}
}
