package remote

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
)

// Notice codes of the project reference step of kander init. noticeRulesNotWritten is only a
// failed write; each warning about a file left in an unintended state has its own code, so a
// --json consumer tells them apart without reading the localized text.
const (
	noticeRulesCommit            = "project_rules_commit"
	noticeRulesNotGit            = "project_rules_not_git"
	noticeRulesNotWritten        = "project_rules_not_written"
	noticeRulesFallbackUnloaded  = "project_rules_fallback_unloaded"
	noticeRulesReferenceInactive = "project_rules_reference_inactive"
	noticeRulesImportInactive    = "project_rules_import_inactive"
	noticeRulesDuplicateLeft     = "project_rules_duplicate_left"
)

// initRules is what the project reference step of kander init did.
type initRules struct {
	// Written lists the project rules files the step created or changed.
	Written []string
	// Present lists the project rules files that already referenced the entry, directly or
	// through the file they import.
	Present []string
	// Via lists the project rules files that load the entry through the file they import.
	Via []initRulesVia
	// Fallback lists the agents whose own project rules file does not exist, so they read
	// their fallback file (Claude without a CLAUDE.md reads AGENTS.md), when that file carries
	// an active reference. Like Via, it stays out of the --json result.
	Fallback []initRulesFallback
}

// initRulesFallback is an agent's project rules file (Declared) that does not exist, so the
// agent reads Target instead.
type initRulesFallback struct {
	Declared string
	Target   string
}

// initRulesVia is a project rules file that loads the entry through the file it imports.
type initRulesVia struct {
	Target  string
	Imports string
}

// writeProjectReferences writes the reference to the global rules entry into the project
// rules files of the main worktree of dir, for every built-in agent with a project rules file.
// It runs no Git command: the user commits the files and publishes them as the binding needs. Everything it cannot do
// is a remark; the binding stands.
func writeProjectReferences(dir string, cfg *config.Config) initRules {
	var out initRules
	main, err := config.MainWorktree(dir)
	if err != nil {
		remark(noticeRulesNotWritten, config.Text("projectrules.init_failed", dir, err.Error()))
		return out
	}
	if main == "" {
		remark(noticeRulesNotGit, config.Text("projectrules.init_not_git", dir))
		return out
	}
	paths, err := config.GlobalInstallPaths()
	if err == nil {
		var project install.ProjectRules
		if project, err = install.NewProjectRules(main, paths); err == nil {
			out.collect(install.EnsureProjectReferences(project, cfg))
			return out
		}
	}
	remark(noticeRulesNotWritten, config.Text("projectrules.init_failed", main, err.Error()))
	return out
}

func (r *initRules) collect(results []install.AgentIntegration) {
	for _, item := range results {
		label := install.AgentLabelList([]string{item.Agent})
		if item.Err != nil {
			remark(noticeRulesNotWritten, config.Text("projectrules.init_failed", item.Target, item.Err.Error()))
			continue
		}
		r.add(label, item.IntegrationOutcome)
		if item.Override != nil {
			r.add(label, *item.Override)
		}
	}
}

func (r *initRules) add(label string, outcome install.IntegrationOutcome) {
	switch outcome.Status {
	case install.IntegrationPresent:
		r.Present = append(r.Present, outcome.Target)
	case install.IntegrationFallback:
		// The fallback file is reported by the agents that read it natively; listing it in
		// Present again would print it twice.
		// A fallback file without an active reference only gets the warning: saying that
		// Claude loads the rules through it would contradict that warning.
		if outcome.Inactive {
			remark(noticeRulesFallbackUnloaded, config.Text("projectrules.init_fallback_unloaded", filepath.Clean(outcome.Declared), filepath.Clean(outcome.Target)))
			return
		}
		r.Fallback = append(r.Fallback, initRulesFallback{Declared: outcome.Declared, Target: outcome.Target})
		return
	case install.IntegrationDelegated:
		r.Present = append(r.Present, outcome.Target)
		r.Via = append(r.Via, initRulesVia{Target: outcome.Target, Imports: outcome.Imports})
	default:
		r.Written = append(r.Written, outcome.Target)
	}
	if outcome.Inactive {
		remark(noticeRulesReferenceInactive, config.Text("menu.rules_reference_inactive", label, outcome.Target))
	}
	// Both remarks name a rules file Kander could not put into its intended state.
	if outcome.Kept {
		remark(noticeRulesImportInactive, config.Text("projectrules.init_import_inactive", filepath.Clean(outcome.Target), filepath.Clean(outcome.Imports)))
	}
	if outcome.Duplicate {
		remark(noticeRulesDuplicateLeft, config.Text("projectrules.init_duplicate_left", filepath.Clean(outcome.Target), filepath.Clean(outcome.Imports)))
	}
}

// report prints the files the step wrote and the commit hint; with --json the hint is a
// notice and the files are in the result object.
func (r initRules) report(local bool) {
	if !command.JSON() {
		if len(r.Written) == 0 {
			for _, path := range r.Present {
				if !slices.ContainsFunc(r.Via, func(item initRulesVia) bool { return item.Target == path }) {
					fmt.Fprintln(stdout, config.Text("projectrules.init_present", filepath.Clean(path)))
				}
			}
		} else {
			for _, path := range r.Written {
				fmt.Fprintln(stdout, config.Text("projectrules.init_written", filepath.Clean(path)))
			}
		}
		for _, item := range r.Via {
			fmt.Fprintln(stdout, config.Text("projectrules.init_via", filepath.Clean(item.Target), filepath.Clean(item.Imports)))
		}
		for _, item := range r.Fallback {
			fmt.Fprintln(stdout, config.Text("projectrules.init_fallback", filepath.Clean(item.Declared), filepath.Clean(item.Target)))
		}
	}
	if len(r.Written) > 0 {
		id := "projectrules.init_commit_hint"
		if local {
			id += "_local"
		}
		remark(noticeRulesCommit, config.Text(id))
	}
}
