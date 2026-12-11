package install

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

// legacyProjectEntrySuffix ends every reference a retired project install wrote: the project
// rules files pointed at .kander/rules/KANDER-AGENTS.md of the main worktree.
const legacyProjectEntrySuffix = ".kander/rules/KANDER-AGENTS.md"

// ProjectReferenceState is the reference state of one project rules file, shared by the
// built-in agents that read it.
type ProjectReferenceState struct {
	Agents []string
	Target string
	// Present reports a reference to the global rules entry where the agents load it.
	Present bool
	// Detail is the localized reason when Present is false.
	Detail string
	// Legacy reports a load command that still names the retired project install entry.
	Legacy bool
	// Via names the imported project rules file through which the agents load the entry
	// (CLAUDE.md importing AGENTS.md); empty when the file references the entry itself.
	Via string
	// Duplicate reports a file that loads the entry through Via and references it itself too,
	// so the rules load twice.
	Duplicate bool
}

// InspectProjectReferences reports, without writing, the state of every project rules file
// kander init writes, once per file. A CLAUDE.md that imports AGENTS.md is judged with the
// condition kander init uses: while AGENTS.md references the entry where its agents load it,
// CLAUDE.md loads the rules through the import and any reference of its own is a duplicate;
// otherwise CLAUDE.md is judged by its own reference. An agent whose own file does not exist
// and that declares a fallback (Claude without a CLAUDE.md reads AGENTS.md) joins the state of
// its fallback file, judged as its native readers load it, so the file is reported once; only
// when an AGENTS.override.md makes that state fail although the file itself references the
// entry does the fallback agent get a state of its own, because it never reads the override.
func InspectProjectReferences(project ProjectRules, cfg *config.Config) []ProjectReferenceState {
	imports, importing := projectRulesImport(project, cfg)
	var out []ProjectReferenceState
	var fallbacks []projectFallback
	index := map[string]int{}
	for _, agent := range ProjectReferenceAgents(cfg) {
		if fallback, falls, err := projectRulesFallback(agent, project, cfg); err == nil && falls {
			fallbacks = append(fallbacks, fallback)
			continue
		}
		target := ProjectRulesTarget(agent, project.Root)
		key := rulesFileKey(target)
		if i, ok := index[key]; ok {
			out[i].Agents = append(out[i].Agents, agent)
			continue
		}
		index[key] = len(out)
		state := ProjectReferenceState{Agents: []string{agent}, Target: target}
		if importing && agent == imports.importer && imports.importedReferenceActive(project) {
			state.Present, state.Detail, state.Via = true, target, imports.importedFile
			if _, text, err := readProjectRulesFile(target, project); err == nil {
				state.Duplicate = directReferenceActive(text, RulesEntry(project.Paths), filepath.Dir(target))
			}
		} else {
			state.Present, state.Detail = ProjectReferenceStatus(agent, project)
		}
		state.Legacy = fileHasLegacyProjectReference(target, project.Root)
		out = append(out, state)
	}
	for _, fallback := range fallbacks {
		// The fallback agent reads the fallback file itself, never an AGENTS.override.md, so it
		// shares the state of the file only when that state judges the file alone the same way.
		present, detail := rulesFileIntegration(fallback.native, fallback.target, project)
		if i, ok := index[rulesFileKey(fallback.target)]; ok && out[i].Present == present {
			out[i].Agents = append(out[i].Agents, fallback.agent)
			continue
		}
		_, shared := index[rulesFileKey(fallback.target)]
		state := ProjectReferenceState{Agents: []string{fallback.agent}, Target: fallback.target, Present: present, Detail: detail}
		// A state of the same file already reports a retired reference there.
		state.Legacy = !shared && fileHasLegacyProjectReference(fallback.target, project.Root)
		if !shared {
			index[rulesFileKey(fallback.target)] = len(out)
		}
		out = append(out, state)
	}
	return out
}

// fileHasLegacyProjectReference reports whether the rules file, read inside the main worktree,
// carries a load command that names the retired project install entry.
func fileHasLegacyProjectReference(target, root string) bool {
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil || !withinDirectory(root, resolved) {
		return false
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return false
	}
	return HasLegacyProjectReference(string(data))
}

// HasLegacyProjectReference reports whether text carries a Kander load command, outside HTML
// comments and code fences, that names the retired .kander/rules/KANDER-AGENTS.md.
func HasLegacyProjectReference(text string) bool {
	for _, line := range liveLines(text) {
		for _, token := range rulesEntryTokenRE.FindAllString(line, -1) {
			if strings.HasSuffix(filepath.ToSlash(token), legacyProjectEntrySuffix) {
				return true
			}
		}
	}
	return false
}
