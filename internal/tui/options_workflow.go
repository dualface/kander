package tui

import (
	"github.com/charmbracelet/huh"
	"github.com/dualface/kander/v2/internal/config"
)

// workflowGroup builds the workflow page: the Git branch mode and the issue
// completion handoff.
func (p *optionsPanel) workflowGroup(bind *formBinding) *huh.Group {
	bind.reset()
	bind.addGitBranchModeField(p)
	bind.addIssueResultField(p)
	bind.addPageRestore(p)
	return huh.NewGroup(bind.formFields...)
}

// addIssueResultField edits issue.result_on_done, the completion handoff the
// issue rules apply once every card of an issue's work set is complete.
func (bind *formBinding) addIssueResultField(p *optionsPanel) {
	mode := p.session.Config.Issue.ResultOnDone
	bind.issueResult = &mode
	options := make([]huh.Option[string], 0, len(config.IssueResultModes))
	for _, value := range config.IssueResultModes {
		options = append(options, huh.NewOption(config.IssueResultLabel(value), value))
	}
	bind.fieldIndex[issueResultFocusKey] = bind.focusable
	bind.addField(huh.NewSelect[string]().
		Title(p.inheritTitle(t("config.issue_result_on_done"), config.IssueResultLabel(mode), "issue", "result_on_done")).
		Options(options...).Inline(true).Value(bind.issueResult))
}

// workflowChoices holds the select fields of the workflow page; formBinding
// embeds it.
type workflowChoices struct {
	issueResult   *string
	gitBranchMode *string
}

const issueResultFocusKey = "issue:result_on_done"

// addGitBranchModeField edits git.branch_mode, the mainline branch the Git
// rules integrate cards and task group branches into.
func (bind *formBinding) addGitBranchModeField(p *optionsPanel) {
	mode := p.session.Config.Git.BranchMode
	bind.gitBranchMode = &mode
	options := make([]huh.Option[string], 0, len(config.GitBranchModes))
	for _, value := range config.GitBranchModes {
		options = append(options, huh.NewOption(config.GitBranchModeLabel(value), value))
	}
	bind.fieldIndex[gitBranchModeFocusKey] = bind.focusable
	bind.addField(huh.NewSelect[string]().
		Title(p.inheritTitle(t("config.git_branch_mode"), config.GitBranchModeLabel(mode), "git", "branch_mode")).
		Options(options...).Inline(true).Value(bind.gitBranchMode))
}

const gitBranchModeFocusKey = "git:branch_mode"

func (b *formBinding) applyGitBranchMode(p *optionsPanel) {
	if b.gitBranchMode == nil || *b.gitBranchMode == p.session.Config.Git.BranchMode {
		return
	}
	before := p.overridePresence("git", "branch_mode")
	if err := p.session.SetGitBranchMode(*b.gitBranchMode); err != nil {
		*b.gitBranchMode = p.session.Config.Git.BranchMode
		p.showReport(t("config.git_branch_mode"), nil, err.Error())
		p.rebuildAt(gitBranchModeFocusKey)
		return
	}
	p.markDirty()
	p.rebuildIfOverrideChanged(before, gitBranchModeFocusKey, "git", "branch_mode")
}

func (b *formBinding) applyIssueResult(p *optionsPanel) {
	if b.issueResult == nil || *b.issueResult == p.session.Config.Issue.ResultOnDone {
		return
	}
	before := p.overridePresence("issue", "result_on_done")
	if err := p.session.SetIssueResultOnDone(*b.issueResult); err != nil {
		*b.issueResult = p.session.Config.Issue.ResultOnDone
		p.showReport(t("config.issue_result_on_done"), nil, err.Error())
		p.rebuildAt(issueResultFocusKey)
		return
	}
	p.markDirty()
	p.rebuildIfOverrideChanged(before, issueResultFocusKey, "issue", "result_on_done")
}

func (b *formBinding) applyWorkflow(p *optionsPanel) {
	b.applyGitBranchMode(p)
	b.applyIssueResult(p)
}
