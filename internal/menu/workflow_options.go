package menu

import (
	"fmt"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

// SetIssueResultOnDone shares the completion handoff choice between both
// configuration UIs, with one validation and copy boundary.
func (s *Session) SetIssueResultOnDone(mode string) error {
	if !slices.Contains(config.IssueResultModes, mode) {
		return fmt.Errorf("%s", config.Text("config.must_be_one_of", "issue.result_on_done", strings.Join(config.IssueResultModes, ", ")))
	}
	if s.Config.Issue.ResultOnDone == mode || s.policyEdit(func(cfg *config.Config) { cfg.Issue.ResultOnDone = mode }) {
		return nil
	}
	if s.EditingOverlay() {
		return s.applyOverlayEdit(func(candidate map[string]any) {
			config.OverlaySet(candidate, mode, "issue", "result_on_done")
		})
	}
	s.Config.Issue.ResultOnDone = mode
	s.ScopeDirty = true
	s.syncScopeRaw([]string{"issue", "result_on_done"}, mode)
	return nil
}

// SetGitBranchMode shares the branch mode choice between both configuration
// UIs, with one validation and copy boundary.
func (s *Session) SetGitBranchMode(mode string) error {
	if !slices.Contains(config.GitBranchModes, mode) {
		return fmt.Errorf("%s", config.Text("config.must_be_one_of", "git.branch_mode", strings.Join(config.GitBranchModes, ", ")))
	}
	if s.Config.Git.BranchMode == mode || s.policyEdit(func(cfg *config.Config) { cfg.Git.BranchMode = mode }) {
		return nil
	}
	if s.EditingOverlay() {
		return s.applyOverlayEdit(func(candidate map[string]any) {
			config.OverlaySet(candidate, mode, "git", "branch_mode")
		})
	}
	s.Config.Git.BranchMode = mode
	s.ScopeDirty = true
	s.syncScopeRaw([]string{"git", "branch_mode"}, mode)
	return nil
}
