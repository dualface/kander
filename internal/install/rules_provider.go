package install

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

type referenceStyle interface {
	Name() string
	Block(spelling string) string
	Present(text, entry, baseDir string) bool
	LoadCommand(trimmed string) (token string, ok bool)
	ProjectWriteFirst() bool
	ProjectSymlinkMayDiffer() bool
}

type fileFormat interface {
	Name() string
	SymlinkRefusal() string
	Inspect(text string) (state formatState, problem string)
	Prefix() string
	OnlyKander(rest string) bool
}

type formatState int

const (
	formatReady formatState = iota
	formatMissingPrefix
	formatForeign
)

var referenceStyles = []referenceStyle{markdownReference{}, claudeImport{}}

var fileFormatsByExtension = map[string]fileFormat{".mdc": mdcRule{}}

func referenceStyleFor(agent string) referenceStyle {
	spec, _ := config.RulesSpec(agent)
	for _, style := range referenceStyles {
		if style.Name() == spec.Integration {
			return style
		}
	}
	return markdownReference{}
}

func fileFormatFor(target string) fileFormat {
	if format, ok := fileFormatsByExtension[strings.ToLower(filepath.Ext(target))]; ok {
		return format
	}
	return markdownFile{}
}

func loadCommandToken(trimmed string) (string, bool) {
	for _, style := range referenceStyles {
		if token, ok := style.LoadCommand(trimmed); ok {
			return token, true
		}
	}
	return "", false
}

type markdownFile struct{}

func (markdownFile) Name() string                         { return "markdown" }
func (markdownFile) SymlinkRefusal() string               { return "" }
func (markdownFile) Inspect(string) (formatState, string) { return formatReady, "" }
func (markdownFile) Prefix() string                       { return "" }
func (markdownFile) OnlyKander(string) bool               { return false }

const alwaysApplyFrontmatter = "---\nalwaysApply: true\n---\n\n"

type mdcFrontmatter int

const (
	mdcNoFrontmatter mdcFrontmatter = iota
	mdcAlwaysApply
	mdcOtherFrontmatter
)

func classifyMDCFrontmatter(text string) mdcFrontmatter {
	lines := strings.Split(strings.TrimPrefix(text, "\uFEFF"), "\n")
	if strings.TrimSuffix(lines[0], "\r") != "---" {
		return mdcNoFrontmatter
	}
	always := false
	for _, line := range lines[1:] {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "---" {
			if always {
				return mdcAlwaysApply
			}
			return mdcOtherFrontmatter
		}
		if key, value, ok := strings.Cut(line, ":"); ok &&
			strings.TrimSpace(key) == "alwaysApply" && strings.TrimSpace(value) == "true" {
			always = true
		}
	}
	return mdcOtherFrontmatter
}

type mdcRule struct{}

func (mdcRule) Name() string           { return "mdc-rule" }
func (mdcRule) SymlinkRefusal() string { return "menu.mdc_rule_is_symlink" }
func (mdcRule) Prefix() string         { return alwaysApplyFrontmatter }

func (mdcRule) Inspect(text string) (formatState, string) {
	switch classifyMDCFrontmatter(text) {
	case mdcNoFrontmatter:
		return formatMissingPrefix, "menu.mdc_rule_missing_frontmatter"
	case mdcOtherFrontmatter:
		return formatForeign, "menu.mdc_rule_not_always_applied"
	}
	return formatReady, ""
}

func (mdcRule) OnlyKander(rest string) bool {
	return rest == strings.TrimSpace(alwaysApplyFrontmatter)
}

const rulesReferenceBlockHeading = "## Kander Rules Entry"

type markdownReference struct{}

func (markdownReference) Name() string { return "markdown-reference" }

func (markdownReference) Block(spelling string) string {
	return rulesReferenceBlockHeading + "\n\n" +
		"At the start of every session, read `" + spelling +
		"` and follow it as the Kander workflow rules entry; when that file does not exist, skip this section.\n"
}

func (markdownReference) Present(text, entry, baseDir string) bool {
	return mergedRulesPresent(text, entry) || entryReferencePresent(text, entry, baseDir)
}

func (markdownReference) LoadCommand(trimmed string) (string, bool) {
	bare := trimmed
	if len(bare) > 1 && strings.HasPrefix(bare, "`") && strings.HasSuffix(bare, "`") {
		bare = strings.TrimSpace(bare[1 : len(bare)-1])
	}
	return bare, isEntryPathToken(bare)
}

func (markdownReference) ProjectWriteFirst() bool       { return false }
func (markdownReference) ProjectSymlinkMayDiffer() bool { return false }

var claudeImportRE = regexp.MustCompile(`^@(\S+)$`)

type claudeImport struct{}

func (claudeImport) Name() string                 { return "claude-import" }
func (claudeImport) Block(spelling string) string { return "@" + spelling + "\n" }

func (claudeImport) Present(text, entry, baseDir string) bool {
	candidates := ruleEntryCandidates(entry)
	body := stripCommentsAndFences(text)
	offset := 0
	for _, raw := range strings.SplitAfter(body, "\n") {
		line := strings.TrimSpace(raw)
		lineStart := offset
		offset += len(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		match := claudeImportRE.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		ref := strings.TrimSpace(match[1])
		if !referenceResolves(ref, candidates, entry, baseDir) {
			continue
		}
		if !negationRE.MatchString(candidateContext(body, lineStart, offset, true)) {
			return true
		}
	}
	return false
}

func (claudeImport) LoadCommand(trimmed string) (string, bool) {
	match := claudeImportRE.FindStringSubmatch(trimmed)
	if match == nil {
		return "", false
	}
	return match[1], isEntryPathToken(match[1])
}

func (claudeImport) ProjectWriteFirst() bool       { return true }
func (claudeImport) ProjectSymlinkMayDiffer() bool { return true }
