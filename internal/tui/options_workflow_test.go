package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// The workflow page holds the branch mode and the issue completion handoff and
// nothing else: no workflow preset, no rule module switch, no note.
func TestWorkflowPageHasOnlyBranchModeAndIssueResult(t *testing.T) {
	useInterfaceLanguage(t, "cn")
	_, panel := openPanel(t)
	var labels []string
	for _, option := range panel.menuOptions {
		labels = append(labels, option.Key)
	}
	joined := strings.Join(labels, "\n")
	if !strings.Contains(joined, "流程设置") || strings.Contains(joined, "规则模块") {
		t.Fatalf("root menu entries:\n%s", joined)
	}
	pumpPanel(panel, panel.dispatch(sectionWorkflow))
	if panel.current != sectionWorkflow || panel.bind.focusable != 2 || len(panel.bind.formFields) != 2 {
		t.Fatalf("workflow page: section %q, %d focusable of %d fields", panel.current, panel.bind.focusable, len(panel.bind.formFields))
	}
	if len(panel.bind.fieldIndex) != 2 || panel.bind.fieldIndex[gitBranchModeFocusKey] != 0 || panel.bind.fieldIndex[issueResultFocusKey] != 1 {
		t.Fatalf("workflow page fields %v", panel.bind.fieldIndex)
	}
	if panel.bind.gitBranchMode == nil || panel.bind.issueResult == nil {
		t.Fatal("workflow page lacks the branch mode or the issue result field")
	}
}

// On the project tab an override adds the page restore control and nothing else.
func TestWorkflowPageRestoreControlOnTheProjectTab(t *testing.T) {
	_, panel := openPanel(t)
	attachProjectTab(t, panel.session)
	if err := panel.session.SetGitBranchMode(config.GitBranchModeMainOnly); err != nil {
		t.Fatal(err)
	}
	pumpPanel(panel, panel.openSection(sectionWorkflow))
	if panel.bind.restoreFlag == nil || panel.bind.focusable != 3 || len(panel.bind.fieldIndex) != 2 {
		t.Fatalf("project workflow page: restore %v, %d focusable, fields %v", panel.bind.restoreFlag != nil, panel.bind.focusable, panel.bind.fieldIndex)
	}
}

func TestWorkflowPageSavesIssueResultOnDone(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	_, panel := openPanel(t)
	for _, mode := range []string{config.IssueResultAsk, config.IssueResultOff, config.IssueResultAuto} {
		pumpPanel(panel, panel.openSection(sectionWorkflow))
		if panel.bind.issueResult == nil {
			t.Fatal("workflow page has no issue.result_on_done field")
		}
		*panel.bind.issueResult = mode
		panel.bind.apply(panel)
		pumpPanel(panel, panel.finishSection())
		saved, err := config.Load(false)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Issue.ResultOnDone != mode {
			t.Fatalf("saved %q, want %q", saved.Issue.ResultOnDone, mode)
		}
	}
}

func TestWorkflowPageHasNoInstallRulesFields(t *testing.T) {
	_, panel := openPanel(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	pumpPanel(panel, panel.dispatch(sectionWorkflow))
	for key := range panel.bind.fieldIndex {
		if key == "install_rules" || key == "install_rules:codex" || key == "install_rules:claude" {
			t.Fatalf("scope workflow page still exposes install_rules field %q", key)
		}
	}
	attachProjectTab(t, panel.session)
	pumpPanel(panel, panel.openSection(sectionWorkflow))
	for key := range panel.bind.fieldIndex {
		if key == "install_rules" || key == "install_rules:codex" || key == "install_rules:claude" {
			t.Fatalf("project workflow page exposes install_rules field %q", key)
		}
	}
}

func TestWorkflowPageSavesGitBranchModeToScope(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	_, panel := openPanel(t)
	for _, mode := range []string{config.GitBranchModeMainOnly, config.GitBranchModeMainDevelop} {
		pumpPanel(panel, panel.openSection(sectionWorkflow))
		if panel.bind.gitBranchMode == nil {
			t.Fatal("workflow page has no git.branch_mode field")
		}
		*panel.bind.gitBranchMode = mode
		panel.bind.apply(panel)
		pumpPanel(panel, panel.finishSection())
		saved, err := config.LoadScope(false)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Git.BranchMode != mode {
			t.Fatalf("saved %q, want %q", saved.Git.BranchMode, mode)
		}
	}
}

func TestWorkflowPageSavesGitBranchModeToProjectOverlay(t *testing.T) {
	_, panel := openPanel(t)
	_, path := attachTempOverlay(t, panel.session)
	if err := panel.session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	pumpPanel(panel, panel.dispatch(sectionWorkflow))
	if panel.bind.gitBranchMode == nil {
		t.Fatal("project workflow page has no git.branch_mode field")
	}
	*panel.bind.gitBranchMode = config.GitBranchModeMainOnly
	panel.bind.apply(panel)
	if err := panel.persistNow(); err != nil {
		t.Fatal(err)
	}
	raw, err := config.ReadOverlayFile(path)
	if err != nil {
		t.Fatal(err)
	}
	git, _ := raw["git"].(map[string]any)
	if git["branch_mode"] != config.GitBranchModeMainOnly || len(raw) != 1 {
		t.Fatalf("overlay %#v", raw)
	}
	scope, err := config.LoadScope(true)
	if err != nil {
		t.Fatal(err)
	}
	if scope.Git.BranchMode != config.GitBranchModeMainDevelop {
		t.Fatalf("project save wrote %q into the scope file", scope.Git.BranchMode)
	}
}
