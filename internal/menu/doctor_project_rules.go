package menu

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
)

// reportProjectReferences reports, in a checkout bound to a project (its overlay sets
// project.name), whether every project rules file kander init writes references the Kander
// rules entry. Doctor never writes a project rules file, in check or repair: a missing or
// retired reference is reported, the result suggests kander init, and the user commits the result.
func reportProjectReferences(paths config.InstallPaths, cfg *config.Config) bool {
	root, ok := boundMainWorktree()
	if !ok {
		return true
	}
	project, err := install.NewProjectRules(root, paths)
	if err != nil {
		warning(err.Error())
		return false
	}
	healthy := true
	for _, state := range install.InspectProjectReferences(project, cfg) {
		label := install.AgentLabelList(state.Agents)
		rel := displayProjectPath(project.Root, state.Target)
		switch {
		case state.Legacy:
			healthy = false
			warning(config.Text("projectrules.doctor_legacy_reference", label, rel))
		case state.Duplicate:
			healthy = false
			warning(config.Text("projectrules.doctor_duplicate_reference", label, rel, displayProjectPath(project.Root, state.Via)))
		case state.Present && state.Via != "":
			success(config.Text("projectrules.doctor_reference_via", label, rel, displayProjectPath(project.Root, state.Via)))
		case state.Present:
			success(config.Text("projectrules.doctor_reference_present", label, rel))
		default:
			healthy = false
			warning(config.Text("projectrules.doctor_reference_missing", label, state.Detail))
		}
	}
	return healthy
}

// projectsMissingReferences lists the registered projects of host.json whose project rules files
// lack the reference to the Kander rules entry, or load it twice: the doctor result suggests
// kander init there.
func projectsMissingReferences(paths config.InstallPaths) []string {
	home, err := remote.Home()
	if err != nil {
		return nil
	}
	record, err := remote.ReadHostRecord(home)
	if err != nil {
		return nil
	}
	var out []string
	for _, registration := range record.Projects {
		if slices.Contains(out, registration.Root) {
			continue
		}
		project, err := install.NewProjectRules(registration.Root, paths)
		if err != nil {
			continue
		}
		projectCfg, _ := config.LoadFor(registration.Root)
		for _, state := range install.InspectProjectReferences(project, projectCfg) {
			if state.Legacy || state.Duplicate || !state.Present {
				out = append(out, registration.Root)
				break
			}
		}
	}
	return out
}

// boundMainWorktree returns the Git main worktree of the current directory when its project
// overlay sets project.name.
func boundMainWorktree() (string, bool) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", false
	}
	main, err := config.MainWorktree(cwd)
	if err != nil || main == "" {
		return "", false
	}
	loc, err := config.ResolveOverlayLocation(cwd)
	if err != nil || !loc.Exists {
		return "", false
	}
	overlay, err := config.ReadOverlayFile(loc.Path)
	if err != nil {
		return "", false
	}
	name, ok := config.OverlayGet(overlay, "project", "name")
	if text, isText := name.(string); !ok || !isText || text == "" {
		return "", false
	}
	return main, true
}

// displayProjectPath shows a path below the main worktree relative to it, with forward slashes.
func displayProjectPath(root, path string) string {
	if rel, err := filepath.Rel(root, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	return path
}
