package install

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

// Rules integration has two independent axes, each behind its own provider kind. A
// referenceStyle decides how a rules file points at the Kander entry; a fileFormat decides what
// the target file itself must look like. Callers never branch on a style name or a file
// extension: they ask the provider. Neither kind decides whether or where a file may be
// written; the shared-file check, the symlink and project escape checks
// and the atomic write stay with the callers.

// referenceStyle is one way of referencing the Kander rules entry from an agent rules file,
// selected by the rules_integration value of the agent's embedded definition.
type referenceStyle interface {
	// Name is the rules_integration value that selects this style.
	Name() string
	// Block is the text appended to a rules file; spelling is the portable entry path.
	Block(spelling string) string
	// Present reports whether the text references the entry where the agent loads it. It is the
	// comment-, fence- and negation-aware check of the reporting side, not the append gate.
	Present(text, entry, baseDir string) bool
	// LoadCommand returns the entry path of a whole-line load command in this style, given the
	// trimmed line. The cleaner asks every style for every file.
	LoadCommand(trimmed string) (token string, ok bool)
	// ProjectWriteFirst reports whether a project install writes this style's files before the
	// others, so the files that import another one are settled first.
	ProjectWriteFirst() bool
	// ProjectSymlinkMayDiffer reports whether, in project scope, the rules file may be a
	// symlink that does not point at the rules entry; its content is then read like any file.
	ProjectSymlinkMayDiffer() bool
}

// fileFormat is the kind of target file a reference is written into, selected by the target
// path.
type fileFormat interface {
	// Name identifies the format.
	Name() string
	// SymlinkRefusal is the message key explaining why the format never reads or writes through
	// a symlink, or "" when symlinks are allowed.
	SymlinkRefusal() string
	// Inspect classifies the existing text. For a state other than formatReady, problem is the
	// message key that describes it.
	Inspect(text string) (state formatState, problem string)
	// Prefix is the text a new file starts with, and what a file in formatMissingPrefix gains.
	Prefix() string
	// OnlyKander reports whether rest, the trimmed content left after the Kander load commands
	// were removed, is only what Kander itself wrote, so uninstall deletes the file.
	OnlyKander(rest string) bool
}

// formatState is what a fileFormat finds in the existing text of a target file.
type formatState int

const (
	// formatReady means the text needs no change for the reference to take effect.
	formatReady formatState = iota
	// formatMissingPrefix means the text lacks the prefix Kander adds.
	formatMissingPrefix
	// formatForeign means the text carries a user-owned prefix that is never rewritten.
	formatForeign
)

// referenceStyles is the registry of reference styles, in the order the cleaner asks them.
var referenceStyles = []referenceStyle{markdownReference{}, claudeImport{}}

// fileFormatsByExtension is the one place that selects a file format by the lower-case
// extension of the target path; every other path uses the plain markdown format.
var fileFormatsByExtension = map[string]fileFormat{".mdc": mdcRule{}}

// referenceStyleFor returns the style of an agent's embedded definition. An agent without a
// definition, or with a name this build does not register, uses the markdown reference.
func referenceStyleFor(agent string) referenceStyle {
	spec, _ := config.RulesSpec(agent)
	for _, style := range referenceStyles {
		if style.Name() == spec.Integration {
			return style
		}
	}
	return markdownReference{}
}

// fileFormatFor returns the format of a rules target file.
func fileFormatFor(target string) fileFormat {
	if format, ok := fileFormatsByExtension[strings.ToLower(filepath.Ext(target))]; ok {
		return format
	}
	return markdownFile{}
}

// loadCommandToken returns the Kander rules entry path of a whole-line load command written in
// any registered style.
func loadCommandToken(trimmed string) (string, bool) {
	for _, style := range referenceStyles {
		if token, ok := style.LoadCommand(trimmed); ok {
			return token, true
		}
	}
	return "", false
}

// markdownFile is a plain Markdown rules file: no prefix, symlinks allowed, and a file with
// nothing left after the load commands is blank.
type markdownFile struct{}

func (markdownFile) Name() string                         { return "markdown" }
func (markdownFile) SymlinkRefusal() string               { return "" }
func (markdownFile) Inspect(string) (formatState, string) { return formatReady, "" }
func (markdownFile) Prefix() string                       { return "" }
func (markdownFile) OnlyKander(string) bool               { return false }

// alwaysApplyFrontmatter makes a cursor .mdc rule apply to every session; a
// rule without it is only attached on demand and would not load the entry.
const alwaysApplyFrontmatter = "---\nalwaysApply: true\n---\n\n"

// mdcFrontmatter classifies the leading frontmatter of a .mdc rules file.
type mdcFrontmatter int

const (
	mdcNoFrontmatter mdcFrontmatter = iota
	mdcAlwaysApply
	// mdcOtherFrontmatter is a frontmatter block without alwaysApply: true, or
	// one that is never closed; it belongs to the user and is not rewritten.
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

// mdcRule is a cursor rule file. It must carry alwaysApply frontmatter to load in every
// session, so Kander adds the frontmatter to a file without one and never rewrites a
// frontmatter block the user owns. It is never read or written through a symlink.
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

// OnlyKander is true for the frontmatter Kander wrote and nothing else.
func (mdcRule) OnlyKander(rest string) bool {
	return rest == strings.TrimSpace(alwaysApplyFrontmatter)
}

// rulesReferenceBlockHeading is the Markdown heading the markdown reference writes; a section
// under it is a Kander load-command block.
const rulesReferenceBlockHeading = "## Kander Rules Entry"

// markdownReference asks the agent in prose to read the entry at the start of a session. A
// rules file that already embeds the entry's content counts as referencing it.
type markdownReference struct{}

func (markdownReference) Name() string { return "markdown-reference" }

// Block is committed to the repository, so a reader without Kander installed is told to skip
// it. The clause shares the line of the entry path: the cleaner drops a stale block line by
// line, and a separate line would outlive the path it explains. Its wording avoids the words
// the negation check treats as disabling the reference.
func (markdownReference) Block(spelling string) string {
	return rulesReferenceBlockHeading + "\n\n" +
		"At the start of every session, read `" + spelling +
		"` and follow it as the Kander workflow rules entry; when that file does not exist, skip this section.\n"
}

func (markdownReference) Present(text, entry, baseDir string) bool {
	return mergedRulesPresent(text, entry) || entryReferencePresent(text, entry, baseDir)
}

// LoadCommand accepts a bare entry path line, optionally wrapped in backticks.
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

// claudeImport references the entry with an `@<path>` import line, which the agent expands
// itself.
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

// LoadCommand accepts a whole `@<path>` line.
func (claudeImport) LoadCommand(trimmed string) (string, bool) {
	match := claudeImportRE.FindStringSubmatch(trimmed)
	if match == nil {
		return "", false
	}
	return match[1], isEntryPathToken(match[1])
}

func (claudeImport) ProjectWriteFirst() bool       { return true }
func (claudeImport) ProjectSymlinkMayDiffer() bool { return true }
