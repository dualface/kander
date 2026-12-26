package install

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

const legacyProjectEntrySuffix = ".kander/rules/KANDER-AGENTS.md"

const maxTreeLinks = 8

type projectRulesSource struct {
	entry   string
	baseDir string
	exists  func(rel string) (bool, error)
	read    func(rel string) (resolvedRel, text string, found bool, err error)
}

func workspaceRulesSource(project ProjectRules) projectRulesSource {
	return projectRulesSource{
		entry:   RulesEntry(project.Paths),
		baseDir: project.Root,
		exists: func(rel string) (bool, error) {
			_, err := os.Lstat(filepath.Join(project.Root, filepath.FromSlash(rel)))
			if err == nil {
				return true, nil
			}
			if os.IsNotExist(err) {
				return false, nil
			}
			return false, err
		},
		read: func(rel string) (string, string, bool, error) {
			target := filepath.Join(project.Root, filepath.FromSlash(rel))
			resolved, text, err := readProjectRulesFile(target, project)
			if err != nil {
				return "", "", false, err
			}
			relPath, err := filepath.Rel(project.Root, resolved)
			if err != nil {
				return "", "", false, err
			}
			return filepath.ToSlash(relPath), text, true, nil
		},
	}
}

func treeRulesSource(paths config.InstallPaths, baseDir string, read TreeReader) projectRulesSource {
	return projectRulesSource{
		entry:   RulesEntry(paths),
		baseDir: baseDir,
		exists: func(rel string) (bool, error) {
			file, err := read(rel)
			if err != nil {
				return false, err
			}
			return file.exists(), nil
		},
		read: func(rel string) (string, string, bool, error) {
			return readTreeFollowing(rel, read)
		},
	}
}

func (s projectRulesSource) resolveFallback(agent string, cfg *config.Config) (rel, fallback, native string, ok bool, err error) {
	rel = ProjectRulesRelative(agent)
	fallback, native, ok = agentFallback(agent, cfg)
	if rel == "" || !ok {
		return "", "", "", false, nil
	}
	exists, err := s.exists(rel)
	if err != nil || exists {
		return rel, "", "", false, err
	}
	return rel, fallback, native, true, nil
}

func (s projectRulesSource) importedRelativePaths(rel string) ([]string, error) {
	resolved, text, found, err := s.read(rel)
	if err != nil || !found {
		return nil, err
	}
	dir := path.Dir(resolved)
	var out []string
	for _, imp := range importLines(text) {
		if inside, ok := treeRelative(dir, imp); ok {
			out = append(out, inside)
		}
	}
	return out, nil
}

func overrideRelative(rel string) (string, bool) {
	if path.Base(rel) != "AGENTS.md" {
		return "", false
	}
	return path.Join(path.Dir(rel), "AGENTS.override.md"), true
}

func ProjectRulesFallbackRelative(agent string) string {
	spec, ok := config.RulesSpec(agent)
	if !ok {
		return ""
	}
	return strings.TrimSpace(spec.ProjectFallback)
}

func fallbackNativeAgent(rel string, cfg *config.Config) (string, bool) {
	for _, agent := range ProjectReferenceAgents(cfg) {
		if ProjectRulesRelative(agent) == rel && ProjectRulesFallbackRelative(agent) == "" {
			return agent, true
		}
	}
	return "", false
}

func agentFallback(agent string, cfg *config.Config) (rel, native string, ok bool) {
	rel = ProjectRulesFallbackRelative(agent)
	if rel == "" {
		return "", "", false
	}
	native, ok = fallbackNativeAgent(rel, cfg)
	return rel, native, ok
}

type projectFallback struct {
	agent    string
	declared string
	target   string
	native   string
}

func projectRulesFallback(agent string, project ProjectRules, cfg *config.Config) (projectFallback, bool, error) {
	declared := ProjectRulesTarget(agent, project.Root)
	if declared == "" {
		return projectFallback{}, false, nil
	}
	_, rel, native, ok, err := workspaceRulesSource(project).resolveFallback(agent, cfg)
	if err != nil || !ok {
		return projectFallback{}, false, err
	}
	target := filepath.Join(project.Root, filepath.FromSlash(rel))
	return projectFallback{agent: agent, declared: declared, target: target, native: native}, true, nil
}

type ProjectReferenceState struct {
	Agents    []string
	Target    string
	Present   bool
	Detail    string
	Legacy    bool
	Via       string
	Duplicate bool
}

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
		present, detail := rulesFileIntegration(fallback.native, fallback.target, project)
		if i, ok := index[rulesFileKey(fallback.target)]; ok && out[i].Present == present {
			out[i].Agents = append(out[i].Agents, fallback.agent)
			continue
		}
		_, shared := index[rulesFileKey(fallback.target)]
		state := ProjectReferenceState{Agents: []string{fallback.agent}, Target: fallback.target, Present: present, Detail: detail}
		state.Legacy = !shared && fileHasLegacyProjectReference(fallback.target, project.Root)
		if !shared {
			index[rulesFileKey(fallback.target)] = len(out)
		}
		out = append(out, state)
	}
	return out
}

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

type rulesImport struct {
	importer     string
	importerFile string
	imported     string
	importedFile string
}

func importLines(text string) []string {
	var out []string
	for _, line := range liveLines(text) {
		if match := claudeImportRE.FindStringSubmatch(strings.TrimSpace(line)); match != nil {
			out = append(out, match[1])
		}
	}
	return out
}

func projectRulesImport(project ProjectRules, cfg *config.Config) (rulesImport, bool) {
	var found rulesImport
	for _, agent := range ProjectReferenceAgents(cfg) {
		target := ProjectRulesTarget(agent, project.Root)
		if target == "" {
			continue
		}
		if referenceStyleFor(agent).Name() == (claudeImport{}).Name() {
			if found.importer == "" {
				found.importer, found.importerFile = agent, target
			}
		} else if found.imported == "" {
			found.imported, found.importedFile = agent, target
		}
	}
	if found.importer == "" || found.imported == "" || rulesFileKey(found.importerFile) == rulesFileKey(found.importedFile) {
		return rulesImport{}, false
	}
	importedPaths, err := workspaceRulesSource(project).importedRelativePaths(ProjectRulesRelative(found.importer))
	if err != nil {
		return rulesImport{}, false
	}
	for _, inside := range importedPaths {
		if sameProjectFile(filepath.Join(project.Root, filepath.FromSlash(inside)), found.importedFile) {
			return found, true
		}
	}
	return rulesImport{}, false
}

func sameProjectFile(candidate, target string) bool {
	if _, err := os.Lstat(target); err != nil {
		return os.IsNotExist(err) && filepath.Clean(candidate) == filepath.Clean(target)
	}
	return sameResolvedFile(candidate, target)
}

func readProjectRulesFile(target string, project ProjectRules) (string, string, error) {
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", "", err
	}
	if !withinDirectory(project.Root, resolved) {
		return "", "", errors.New(config.Text("install.rules_target_symlink_escapes_project", target))
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return "", "", err
	}
	return resolved, string(data), nil
}

func (ri rulesImport) importedReferenceActive(project ProjectRules) bool {
	active, _ := rulesFileIntegration(ri.imported, ri.importedFile, project)
	return active
}

func directReferenceActive(text, entry, baseDir string) bool {
	return claudeImport{}.Present(text, entry, baseDir) || markdownReference{}.Present(text, entry, baseDir)
}

type TreeFile struct {
	Data    []byte
	Symlink bool
	Found   bool
	NotFile bool
}

func (f TreeFile) exists() bool { return f.Found || f.NotFile }

type TreeReader func(rel string) (TreeFile, error)

func ProjectRulesApplicable(agent string) (string, bool) {
	rel := ProjectRulesRelative(agent)
	return rel, rel != ""
}

type TreeReferenceGap struct {
	File     string
	Fallback string
	Absent   bool
}

func MissingProjectReferenceInTree(agent string, paths config.InstallPaths, baseDir string, read TreeReader) (TreeReferenceGap, error) {
	rel := ProjectRulesRelative(agent)
	if rel == "" {
		return TreeReferenceGap{}, nil
	}
	src := treeRulesSource(paths, baseDir, read)
	if _, fallback, native, falls, err := src.resolveFallback(agent, nil); err != nil {
		return TreeReferenceGap{File: rel}, err
	} else if falls {
		return fallbackTreeReference(rel, fallback, native, src)
	}
	present, err := treeFileReferences(agent, rel, src)
	if err != nil || !present {
		return TreeReferenceGap{File: rel}, err
	}
	override, hasOverride := overrideRelative(rel)
	if !hasOverride {
		return TreeReferenceGap{}, nil
	}
	if file, err := read(override); err != nil {
		return TreeReferenceGap{File: override}, err
	} else if !file.Found {
		return TreeReferenceGap{}, nil
	}
	if _, text, found, err := src.read(override); err != nil || !found || !referenceStyleFor(agent).Present(text, src.entry, src.baseDir) {
		return TreeReferenceGap{File: override}, err
	}
	return TreeReferenceGap{}, nil
}

func fallbackTreeReference(rel, fallback, native string, src projectRulesSource) (TreeReferenceGap, error) {
	if exists, err := src.exists(fallback); err != nil {
		return TreeReferenceGap{File: fallback, Fallback: fallback}, err
	} else if !exists {
		return TreeReferenceGap{File: rel, Fallback: fallback, Absent: true}, nil
	}
	if _, text, found, err := src.read(fallback); err != nil || !found || !referenceStyleFor(native).Present(text, src.entry, src.baseDir) {
		return TreeReferenceGap{File: fallback, Fallback: fallback}, err
	}
	return TreeReferenceGap{}, nil
}

func treeFileReferences(agent, rel string, src projectRulesSource) (bool, error) {
	resolved, text, found, err := src.read(rel)
	if err != nil || !found {
		return false, err
	}
	style := referenceStyleFor(agent)
	if style.Present(text, src.entry, src.baseDir) {
		return true, nil
	}
	if style.Name() != (claudeImport{}).Name() {
		return false, nil
	}
	for _, target := range importLines(text) {
		imported, ok := treeRelative(path.Dir(resolved), target)
		if !ok {
			continue
		}
		_, importedText, found, err := src.read(imported)
		if err != nil {
			return false, err
		}
		if found && directReferenceActive(importedText, src.entry, src.baseDir) {
			return true, nil
		}
	}
	return false, nil
}

func readTreeFollowing(rel string, read TreeReader) (string, string, bool, error) {
	current := rel
	for range maxTreeLinks {
		file, err := read(current)
		if err != nil || !file.Found {
			return current, "", false, err
		}
		if !file.Symlink {
			return current, string(file.Data), true, nil
		}
		next, ok := treeRelative(path.Dir(current), string(file.Data))
		if !ok {
			return current, "", false, nil
		}
		current = next
	}
	return current, "", false, nil
}

func treeRelative(dir, target string) (string, bool) {
	target = strings.ReplaceAll(target, "\\", "/")
	if target == "" || strings.HasPrefix(target, "/") || strings.HasPrefix(target, "~") || strings.Contains(target, ":") {
		return "", false
	}
	joined := path.Clean(path.Join(dir, target))
	if joined == ".." || strings.HasPrefix(joined, "../") || joined == "." {
		return "", false
	}
	return joined, true
}
