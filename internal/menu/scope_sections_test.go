package menu

import (
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

// sessionOpener builds an Options session over a loaded scope file. Every way the
// product or its tests builds the edit buffer is listed here, so the regression
// below covers all of them with the same assertions.
type sessionOpener struct {
	name string
	// setup prepares the process for the opener (agent probing, home directories).
	setup func(t *testing.T)
	open  func(t *testing.T, existing *config.Config) *Session
}

// extraOpeners holds the openers that need a platform the portable tests lack.
var extraOpeners []sessionOpener

func sessionOpeners() []sessionOpener {
	return append([]sessionOpener{{
		name:  "NewSessionForTest",
		setup: func(*testing.T) {},
		open: func(t *testing.T, existing *config.Config) *Session {
			t.Helper()
			session, err := NewSessionForTest(existing)
			if err != nil {
				t.Fatal(err)
			}
			return session
		},
	}}, extraOpeners...)
}

type scopeSectionSaver struct {
	name string
	save func(*Session) (string, error)
}

func scopeSectionSavers() []scopeSectionSaver {
	return []scopeSectionSaver{
		{"Save", func(s *Session) (string, error) { return s.Save() }},
		{"SaveAllDirty", func(s *Session) (string, error) { return s.SaveAllDirty() }},
	}
}

// scopeSectionsFile writes a global config.json that holds a value in each section
// the edit buffer must carry over, none of them at its default, and returns its path.
func scopeSectionsFile(t *testing.T) string {
	t.Helper()
	isolateOverlay(t)
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Server.URL = "http://127.0.0.1:7979"
	cfg.Project.Name = "kander"
	cfg.Host.Name = "devbox"
	cfg.Git.BranchMode = config.GitBranchModeMainOnly
	cfg.Issue.ResultOnDone = "off"
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	return path
}

func requireScopeSections(t *testing.T, path string) {
	t.Helper()
	saved := readDoc(t, path)
	for _, want := range []struct {
		path  []string
		value string
	}{
		{[]string{"server", "url"}, "http://127.0.0.1:7979"},
		{[]string{"project", "name"}, "kander"},
		{[]string{"host", "name"}, "devbox"},
		{[]string{"git", "branch_mode"}, config.GitBranchModeMainOnly},
		{[]string{"issue", "result_on_done"}, "off"},
	} {
		if got, _ := config.OverlayGet(saved, want.path...); got != want.value {
			t.Errorf("config.json holds %v at %v, want %q", got, want.path, want.value)
		}
	}
}

// Options builds its edit buffer from config.DefaultConfig. A section the builder
// does not copy is saved as its default: server, project, and host (omitzero)
// vanish from the file, and git and issue are rewritten to their defaults.
func TestOptionsSaveKeepsServerProjectHostGitAndIssue(t *testing.T) {
	for _, opener := range sessionOpeners() {
		for _, saver := range scopeSectionSavers() {
			t.Run(opener.name+"/"+saver.name, func(t *testing.T) {
				opener.setup(t)
				path := scopeSectionsFile(t)
				existing, err := config.LoadScope(true)
				if err != nil {
					t.Fatal(err)
				}
				session := opener.open(t, existing)
				// Without a server policy the panel shows the file values of both workflow options.
				if session.PolicyBacked() {
					t.Fatal("the session is backed by a policy")
				}
				if got := session.Config; got.Git.BranchMode != config.GitBranchModeMainOnly || got.Issue.ResultOnDone != "off" ||
					got.Server != existing.Server || got.Project != existing.Project || got.Host != existing.Host {
					t.Fatalf("the edit buffer differs from the file: git %+v issue %+v server %+v project %+v host %+v",
						got.Git, got.Issue, got.Server, got.Project, got.Host)
				}
				// An unrelated edit.
				session.SetLauncher("foreground")
				if _, err := saver.save(session); err != nil {
					t.Fatal(err)
				}
				requireScopeSections(t, path)
				if saved := readDoc(t, path); saved["launcher"] != "foreground" {
					t.Fatalf("the launcher edit was not written: %v", saved["launcher"])
				}
			})
		}
	}
}

// Editing the workflow options still writes the new values, and the sections the
// panel does not edit stay as they were.
func TestOptionsSaveWritesEditedWorkflowValuesAndKeepsTheRest(t *testing.T) {
	for _, opener := range sessionOpeners() {
		t.Run(opener.name, func(t *testing.T) {
			opener.setup(t)
			path := scopeSectionsFile(t)
			existing, err := config.LoadScope(true)
			if err != nil {
				t.Fatal(err)
			}
			session := opener.open(t, existing)
			if err := session.SetGitBranchMode(config.GitBranchModeMainDevelop); err != nil {
				t.Fatal(err)
			}
			if err := session.SetIssueResultOnDone("ask"); err != nil {
				t.Fatal(err)
			}
			if _, err := session.Save(); err != nil {
				t.Fatal(err)
			}
			saved := readDoc(t, path)
			if got, _ := config.OverlayGet(saved, "git", "branch_mode"); got != config.GitBranchModeMainDevelop {
				t.Errorf("git.branch_mode is %v after the edit", got)
			}
			if got, _ := config.OverlayGet(saved, "issue", "result_on_done"); got != "ask" {
				t.Errorf("issue.result_on_done is %v after the edit", got)
			}
			for _, want := range []struct {
				path  []string
				value string
			}{
				{[]string{"server", "url"}, "http://127.0.0.1:7979"},
				{[]string{"project", "name"}, "kander"},
				{[]string{"host", "name"}, "devbox"},
			} {
				if got, _ := config.OverlayGet(saved, want.path...); got != want.value {
					t.Errorf("config.json holds %v at %v, want %q", got, want.path, want.value)
				}
			}
		})
	}
}

// With a server policy the file keeps its own git and issue values while the panel
// shows the policy; the sections the policy does not cover stay too.
func TestOptionsSaveKeepsScopeSectionsUnderAServerPolicy(t *testing.T) {
	for _, opener := range sessionOpeners() {
		t.Run(opener.name, func(t *testing.T) {
			opener.setup(t)
			path := scopeSectionsFile(t)
			existing, err := config.LoadScope(true)
			if err != nil {
				t.Fatal(err)
			}
			session := opener.open(t, existing)
			session.AttachPolicy(serverPolicy(3))
			session.SetLauncher("foreground")
			if _, err := session.Save(); err != nil {
				t.Fatal(err)
			}
			requireScopeSections(t, path)
		})
	}
}
