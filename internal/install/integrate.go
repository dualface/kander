package install

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

const (
	lintBareRule = `[A-Za-z0-9_]+`
	lintRuleID   = `(?:@[A-Za-z0-9_./-]+|[A-Za-z0-9_./]*[-/_][A-Za-z0-9_./-]+)`
	lintRuleItem = `(?:` + lintRuleID + `|` + lintBareRule + `)`
	lintRuleList = `(?:` + lintRuleItem + `[ \t]*,[ \t]*)*` + lintRuleID
	lintRuleArgs = `(?:[ \t]*=[ \t]*(?:` + lintRuleList + `|` + lintRuleItem + `(?:,[A-Za-z0-9_@./-]+)*)|\[[^\]\n]*\]|[ \t]+` + lintRuleList + `)?`
)

var (
	negationRE      = regexp.MustCompile(`(?i)(禁用|废弃|停用|不要遵守|勿遵守|不遵守|不要使用|不使用|请勿使用|未导入|尚未导入|不再生效|已失效|请忽略|\bdo not follow\b|\bdo not use\b|\bdisabled\b|\bdeprecated\b|\bignore\b)`)
	lintTokenRE     = regexp.MustCompile(`(?i)(?:@ts|\b(?:prettier|eslint|stylelint|biome|oxlint|markdownlint|shellcheck|flake8|ruff|mypy|pylint|pyright|pyre|lint))-(?:file-)?(?:ignore|disable|disabled)\b[A-Za-z0-9_.-]*` + lintRuleArgs)
	lintDirectiveRE = regexp.MustCompile(`(?i)(?:#\s*|//\s*)?\b(?:type|lint|pylint|mypy|ruff|flake8|pyright|pyre|eslint|stylelint|prettier|biome|oxlint|markdownlint|shellcheck)\s*:\s*(?:file-)?(?:ignore|disable|disabled)\b[A-Za-z0-9_.-]*` + lintRuleArgs)
)

const ProjectEntrySpelling = "~/.agents/kander/KANDER-AGENTS.md"

type ProjectRules struct {
	Root  string
	Paths config.InstallPaths
}

func NewProjectRules(root string, paths config.InstallPaths) (ProjectRules, error) {
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return ProjectRules{}, err
	}
	return ProjectRules{Root: resolved, Paths: paths}, nil
}

type IntegrationStatus int

const (
	IntegrationPresent IntegrationStatus = iota
	IntegrationCreated
	IntegrationUpdated
	IntegrationCleaned
	IntegrationFrontmatterAdded
	IntegrationDelegated
	IntegrationFallback
)

type IntegrationOutcome struct {
	Agent     string
	Target    string
	Status    IntegrationStatus
	Removed   int
	Override  *IntegrationOutcome
	Inactive  bool
	Imports   string
	Kept      bool
	Duplicate bool
	Declared  string
}

type AgentIntegration struct {
	IntegrationOutcome
	Err error
}

func EnsureProjectReferences(project ProjectRules, cfg *config.Config) []AgentIntegration {
	imports, importing := projectRulesImport(project, cfg)
	var out []AgentIntegration
	importer := -1
	importedFailed := false
	fallbacks := map[int]projectFallback{}
	seen := map[string]struct{}{}
	for _, agent := range ProjectReferenceAgents(cfg) {
		fallback, falls, err := projectRulesFallback(agent, project, cfg)
		if err != nil {
			out = append(out, AgentIntegration{IntegrationOutcome: IntegrationOutcome{Agent: agent, Target: ProjectRulesTarget(agent, project.Root)}, Err: err})
			continue
		}
		if falls {
			fallbacks[len(out)] = fallback
			out = append(out, AgentIntegration{})
			continue
		}
		target := ProjectRulesTarget(agent, project.Root)
		key := rulesFileKey(target)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if importing && agent == imports.importer {
			importer = len(out)
			out = append(out, AgentIntegration{})
			continue
		}
		outcome, err := EnsureProjectReference(agent, project)
		if importing && target == imports.importedFile && err != nil && outcome.Override == nil {
			importedFailed = true
		}
		out = append(out, AgentIntegration{IntegrationOutcome: outcome, Err: err})
	}
	if importer >= 0 {
		outcome, err := ensureImportingFile(imports, importedFailed, project)
		out[importer] = AgentIntegration{IntegrationOutcome: outcome, Err: err}
	}
	for i, fallback := range fallbacks {
		out[i] = AgentIntegration{IntegrationOutcome: settleFallback(fallback, project)}
	}
	return out
}

func settleFallback(fallback projectFallback, project ProjectRules) IntegrationOutcome {
	active, _ := rulesFileIntegration(fallback.native, fallback.target, project)
	return IntegrationOutcome{Agent: fallback.agent, Target: fallback.target, Declared: fallback.declared, Status: IntegrationFallback, Inactive: !active}
}

func ensureImportingFile(imports rulesImport, importedFailed bool, project ProjectRules) (IntegrationOutcome, error) {
	if importedFailed || !imports.importedReferenceActive(project) {
		outcome, err := EnsureProjectReference(imports.importer, project)
		outcome.Imports = imports.importedFile
		outcome.Kept = true
		return outcome, err
	}
	outcome := IntegrationOutcome{Agent: imports.importer, Target: imports.importerFile, Imports: imports.importedFile, Status: IntegrationDelegated}
	resolved, text, err := readProjectRulesFile(imports.importerFile, project)
	if err != nil {
		return outcome, err
	}
	cleaned, removed := RemoveRulesReferences(text)
	if removed > 0 {
		if err := fs.WriteBytesAtomicInherited(project.Root, resolved, []byte(cleaned), true); err != nil {
			return outcome, err
		}
		outcome.Status = IntegrationCleaned
		outcome.Removed = removed
	}
	outcome.Duplicate = directReferenceActive(cleaned, RulesEntry(project.Paths), filepath.Dir(imports.importerFile))
	return outcome, nil
}

func AgentLabelList(agents []string) string {
	labels := make([]string, len(agents))
	for i, agent := range agents {
		labels[i] = config.AgentDisplayName(agent)
	}
	return strings.Join(labels, ", ")
}

func rulesFileKey(target string) string {
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		return resolved
	}
	return target
}

func ProjectReferenceAgents(cfg *config.Config) []string {
	candidates := config.EmbeddedAgentNames()
	seen := make(map[string]struct{}, len(candidates))
	for _, agent := range candidates {
		seen[agent] = struct{}{}
	}
	if cfg != nil {
		addSelected := func(agent string) {
			if agent == "" || !config.HasAgent(agent) {
				return
			}
			if _, ok := seen[agent]; !ok {
				seen[agent] = struct{}{}
				candidates = append(candidates, agent)
			}
		}
		for _, scale := range config.TaskScales {
			addSelected(cfg.KanbanAgents[scale])
			for _, role := range config.ReviewRoles {
				addSelected(config.ReviewerFor(cfg, scale, role))
			}
		}
		addSelected(config.ChatAgentFor(cfg))
		addSelected(config.OrchestratorAgentFor(cfg))
	}
	var importFirst, rest []string
	for _, agent := range candidates {
		spec, ok := config.RulesSpec(agent)
		if !ok || strings.TrimSpace(spec.Project) == "" {
			continue
		}
		if referenceStyleFor(agent).ProjectWriteFirst() {
			importFirst = append(importFirst, agent)
		} else {
			rest = append(rest, agent)
		}
	}
	return append(importFirst, rest...)
}

func RulesEntry(paths config.InstallPaths) string {
	return filepath.Join(paths.RulesDir, "KANDER-AGENTS.md")
}

func ProjectRulesTarget(agent, root string) string {
	spec, ok := config.RulesSpec(agent)
	if !ok || strings.TrimSpace(spec.Project) == "" || root == "" {
		return ""
	}
	return filepath.Join(root, filepath.FromSlash(spec.Project))
}

func ProjectRulesRelative(agent string) string {
	spec, ok := config.RulesSpec(agent)
	if !ok {
		return ""
	}
	return strings.TrimSpace(spec.Project)
}

func GlobalRulesTarget(agent string, paths config.InstallPaths) (string, error) {
	spec, ok := config.RulesSpec(agent)
	if !ok || strings.TrimSpace(spec.Global) == "" {
		return "", nil
	}
	return globalAgentTarget(agent, spec.Global, paths)
}

func ProjectReferenceStatus(agent string, project ProjectRules) (bool, string) {
	target := ProjectRulesTarget(agent, project.Root)
	if target == "" {
		return false, config.Text("menu.not_found", agent)
	}
	integrated, detail := rulesFileIntegration(agent, target, project)
	if !integrated {
		return false, detail
	}
	if override := rulesOverrideTarget(target); override != "" {
		return rulesFileIntegration(agent, override, project)
	}
	return true, target
}

func rulesFileIntegration(agent, target string, project ProjectRules) (bool, string) {
	entry := RulesEntry(project.Paths)
	info, err := os.Lstat(target)
	if err != nil {
		return false, config.Text("menu.not_found", target)
	}
	format := fileFormatFor(target)
	if key := format.SymlinkRefusal(); key != "" && info.Mode()&os.ModeSymlink != 0 {
		return false, config.Text(key, target)
	}
	style := referenceStyleFor(agent)
	resolved := target
	if info.Mode()&os.ModeSymlink != 0 {
		linked, err := filepath.EvalSymlinks(target)
		if err != nil {
			return false, config.Text("menu.cannot_read", target)
		}
		if !withinDirectory(project.Root, linked) {
			return false, config.Text("install.rules_target_symlink_escapes_project", target)
		}
		if !style.ProjectSymlinkMayDiffer() {
			return false, config.Text("menu.does_not_point_to_the_project_rules_entry", target, entry)
		}
		resolved = linked
	}
	text, err := os.ReadFile(resolved)
	if err != nil {
		return false, config.Text("menu.cannot_read", target)
	}
	if state, problem := format.Inspect(string(text)); state != formatReady {
		return false, config.Text(problem, target)
	}
	if style.Present(string(text), entry, filepath.Dir(target)) {
		return true, target
	}
	return false, config.Text("menu.does_not_import_or_include_kander_agents_md", target)
}

func EnsureProjectReference(agent string, project ProjectRules) (IntegrationOutcome, error) {
	outcome := IntegrationOutcome{Agent: agent}
	target := ProjectRulesTarget(agent, project.Root)
	if target == "" {
		return outcome, fmt.Errorf("%s", config.Text("menu.not_found", agent))
	}
	outcome.Target = target
	main, err := ensureTargetIntegration(agent, target, true, project)
	outcome.Status = main.Status
	outcome.Removed = main.Removed
	outcome.Inactive = main.Inactive
	if err != nil {
		return outcome, err
	}
	if override := rulesOverrideTarget(target); override != "" {
		secondary, err := ensureTargetIntegration(agent, override, false, project)
		outcome.Override = &secondary
		if err != nil {
			return outcome, err
		}
	}
	return outcome, nil
}

func rulesOverrideTarget(target string) string {
	override, ok := overrideRelative(filepath.Base(target))
	if !ok {
		return ""
	}
	candidate := filepath.Join(filepath.Dir(target), filepath.FromSlash(override))
	if _, err := os.Lstat(candidate); err != nil {
		return ""
	}
	return candidate
}

func ensureTargetIntegration(agent, target string, create bool, project ProjectRules) (IntegrationOutcome, error) {
	edit, err := planTargetIntegration(agent, target, create, project)
	if err != nil || edit.path == "" {
		return edit.outcome, err
	}
	if err := fs.WriteBytesAtomicInherited(project.Root, edit.path, edit.content, !edit.created); err != nil {
		return edit.outcome, err
	}
	if !edit.appended && edit.outcome.Status != IntegrationCreated {
		edit.outcome.Inactive = !referenceActive(agent, target, project)
	}
	return edit.outcome, nil
}

type targetEdit struct {
	outcome  IntegrationOutcome
	path     string
	content  []byte
	created  bool
	appended bool
}

func planTargetIntegration(agent, target string, create bool, project ProjectRules) (targetEdit, error) {
	edit := targetEdit{outcome: IntegrationOutcome{Agent: agent, Target: target}}
	block := referenceStyleFor(agent).Block(ProjectEntrySpelling)
	format := fileFormatFor(target)
	info, err := os.Lstat(target)
	if os.IsNotExist(err) {
		if !create {
			return edit, err
		}
		edit.path = target
		edit.content = []byte(format.Prefix() + block)
		edit.created = true
		edit.appended = true
		edit.outcome.Status = IntegrationCreated
		return edit, nil
	}
	if err != nil {
		return edit, err
	}
	if key := format.SymlinkRefusal(); key != "" && info.Mode()&os.ModeSymlink != 0 {
		return edit, fmt.Errorf("%s", config.Text(key, target))
	}
	resolved := target
	if info.Mode()&os.ModeSymlink != 0 {
		if resolved, err = filepath.EvalSymlinks(target); err != nil {
			return edit, err
		}
	}
	if !withinDirectory(project.Root, resolved) {
		return edit, fmt.Errorf("%s", config.Text("install.rules_target_symlink_escapes_project", target))
	}
	if info, err := os.Stat(resolved); err != nil {
		return edit, err
	} else if !info.Mode().IsRegular() {
		return edit, fmt.Errorf("%s", config.Text("menu.cannot_read", target))
	}
	existing, err := os.ReadFile(resolved)
	if err != nil {
		return edit, err
	}
	text := string(existing)
	needFrontmatter := false
	switch state, problem := format.Inspect(text); state {
	case formatForeign:
		return edit, fmt.Errorf("%s", config.Text(problem, target))
	case formatMissingPrefix:
		needFrontmatter = true
	}
	entry := RulesEntry(project.Paths)
	cleaned, removed := CleanRulesReferences(text, entry, filepath.Dir(target))
	if !needFrontmatter && removed == 0 && strictReferencePresent(text, entry, filepath.Dir(target)) {
		edit.outcome.Status = IntegrationPresent
		edit.outcome.Inactive = !referenceActive(agent, target, project)
		return edit, nil
	}
	final := cleaned
	if !strictReferencePresent(cleaned, entry, filepath.Dir(target)) {
		final = block
		if base := strings.TrimRight(cleaned, "\n"); base != "" {
			final = base + "\n\n" + block
		}
		edit.appended = true
	}
	if needFrontmatter {
		final = format.Prefix() + final
	}
	edit.path = resolved
	edit.content = []byte(final)
	edit.outcome.Removed = removed
	switch {
	case edit.appended:
		edit.outcome.Status = IntegrationUpdated
	case needFrontmatter:
		edit.outcome.Status = IntegrationFrontmatterAdded
	default:
		edit.outcome.Status = IntegrationCleaned
	}
	return edit, nil
}

func referenceActive(agent, target string, project ProjectRules) bool {
	active, _ := rulesFileIntegration(agent, target, project)
	return active
}

func referenceBlock(agent string) string { return referenceStyleFor(agent).Block(ProjectEntrySpelling) }

type textLine struct {
	start int
	end   int
}

func isMarkdownHeadingLine(line string) bool {
	trimmed := strings.TrimRight(line, "\r")
	spaces := 0
	for spaces < len(trimmed) && spaces < 3 && trimmed[spaces] == ' ' {
		spaces++
	}
	rest := trimmed[spaces:]
	hashes := 0
	for hashes < len(rest) && hashes < 6 && rest[hashes] == '#' {
		hashes++
	}
	if hashes == 0 {
		return false
	}
	return hashes == len(rest) || rest[hashes] == ' ' || rest[hashes] == '\t'
}

func splitTextLines(text string) []textLine {
	var lines []textLine
	pos := 0
	for {
		rel := strings.IndexByte(text[pos:], '\n')
		if rel < 0 {
			lines = append(lines, textLine{start: pos, end: len(text)})
			return lines
		}
		lines = append(lines, textLine{start: pos, end: pos + rel})
		pos += rel + 1
	}
}

func lineIndexForOffset(lines []textLine, offset int) int {
	for i, line := range lines {
		if offset <= line.end {
			return i
		}
	}
	return len(lines) - 1
}

func isHeadingAt(text string, lines []textLine, index int) bool {
	line := text[lines[index].start:lines[index].end]
	if index == 0 {
		line = strings.TrimPrefix(line, "\uFEFF")
	}
	return isMarkdownHeadingLine(line)
}

func candidateContext(text string, start, end int, includeMatch bool) string {
	if text == "" {
		return ""
	}
	lines := splitTextLines(text)
	matchStartLine := lineIndexForOffset(lines, start)
	endOffset := start
	if end > start {
		endOffset = end - 1
	}
	matchEndLine := lineIndexForOffset(lines, endOffset)

	sectionStart := 0
	for i := matchStartLine; i >= 0; i-- {
		if isHeadingAt(text, lines, i) {
			hasEarlierHeading := false
			for j := i - 1; j >= 0; j-- {
				if isHeadingAt(text, lines, j) {
					hasEarlierHeading = true
					break
				}
			}
			if hasEarlierHeading {
				sectionStart = lines[i].start
			}
			break
		}
	}

	sectionEnd := len(text)
	for i := matchEndLine + 1; i < len(lines); i++ {
		if isHeadingAt(text, lines, i) {
			sectionEnd = lines[i].start
			break
		}
	}

	if includeMatch {
		return text[sectionStart:sectionEnd]
	}
	return text[sectionStart:start] + text[end:sectionEnd]
}

func isEscapedAt(text string, pos int) bool {
	slashes := 0
	for i := pos - 1; i >= 0 && text[i] == '\\'; i-- {
		slashes++
	}
	return slashes%2 == 1
}

func stripInlineCode(text string) string {
	if !strings.ContainsRune(text, '`') {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); {
		if text[i] != '`' || isEscapedAt(text, i) {
			b.WriteByte(text[i])
			i++
			continue
		}
		ticks := 0
		for i+ticks < len(text) && text[i+ticks] == '`' {
			ticks++
		}
		closeIdx := findClosingBackticks(text, i+ticks, ticks)
		if closeIdx < 0 {
			b.WriteString(text[i : i+ticks])
			i += ticks
			continue
		}
		b.WriteByte(' ')
		i = closeIdx + ticks
	}
	return b.String()
}

func findClosingBackticks(text string, from, ticks int) int {
	for j := from; j < len(text); {
		if text[j] == '\n' {
			if j+1 < len(text) && text[j+1] == '\n' {
				return -1
			}
			if j+2 < len(text) && text[j+1] == '\r' && text[j+2] == '\n' {
				return -1
			}
			j++
			continue
		}
		if text[j] != '`' {
			j++
			continue
		}
		run := 0
		for j+run < len(text) && text[j+run] == '`' {
			run++
		}
		if run == ticks {
			return j
		}
		j += run
	}
	return -1
}

func hasNegation(context string) bool {
	cleaned := stripInlineCode(context)
	cleaned = lintDirectiveRE.ReplaceAllString(cleaned, " ")
	cleaned = lintTokenRE.ReplaceAllString(cleaned, " ")
	return negationRE.MatchString(cleaned)
}

func ruleEntryCandidates(entry string) map[string]struct{} {
	candidates := map[string]struct{}{entry: {}}
	home, homeErr := os.UserHomeDir()
	expanded := entry
	if strings.HasPrefix(entry, "~") && homeErr == nil {
		expanded = home + entry[1:]
	}
	resolved, err := filepath.EvalSymlinks(expanded)
	if err != nil {
		resolved = expanded
	}
	candidates[expanded], candidates[resolved] = struct{}{}, struct{}{}
	if homeErr == nil {
		homes := []string{home}
		if rh, err := filepath.EvalSymlinks(home); err == nil && rh != home {
			homes = append(homes, rh)
		}
		for _, path := range []string{expanded, resolved} {
			for _, h := range homes {
				if path == h || strings.HasPrefix(path, h+string(os.PathSeparator)) {
					candidates["~"+path[len(h):]] = struct{}{}
				}
			}
		}
	}
	for _, candidate := range slices.Collect(maps.Keys(candidates)) {
		candidates[filepath.ToSlash(candidate)] = struct{}{}
	}
	return candidates
}

func mergedRulesPresent(text, entry string) bool {
	expectedBytes, err := os.ReadFile(entry)
	if err != nil {
		return false
	}
	expected := strings.TrimSpace(string(expectedBytes))
	if expected == "" {
		return false
	}
	body := stripCommentsAndFences(text)
	index := strings.Index(body, expected)
	if index < 0 {
		return false
	}
	context := candidateContext(body, index, index+len(expected), false)
	return !hasNegation(context)
}

func entrySpellings(entry, baseDir string) map[string]struct{} {
	spellings := ruleEntryCandidates(entry)
	if rel, err := filepath.Rel(baseDir, entry); err == nil && !strings.HasPrefix(rel, "..") {
		spellings[rel] = struct{}{}
		spellings[filepath.ToSlash(rel)] = struct{}{}
	}
	return spellings
}

func strictReferencePresent(text, entry, baseDir string) bool {
	for spelling := range entrySpellings(entry, baseDir) {
		if spelling != "" && strings.Contains(text, spelling) {
			return true
		}
	}
	if expected, err := os.ReadFile(entry); err == nil {
		trimmed := strings.TrimSpace(string(expected))
		if trimmed != "" && strings.Contains(text, trimmed) {
			return true
		}
	}
	return false
}

func withinDirectory(root, path string) bool {
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	return within(path, root)
}

func entryReferencePresent(text, entry, baseDir string) bool {
	spellings := entrySpellings(entry, baseDir)
	body := stripCommentsAndFences(text)
	for spelling := range spellings {
		if spelling == "" {
			continue
		}
		offset := 0
		for {
			index := strings.Index(body[offset:], spelling)
			if index < 0 {
				break
			}
			start := offset + index
			end := start + len(spelling)
			context := candidateContext(body, start, end, true)
			if !hasNegation(context) {
				return true
			}
			offset = end
		}
	}
	return false
}
