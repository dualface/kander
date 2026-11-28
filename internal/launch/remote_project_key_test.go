package launch

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/internal/terminal"
)

// projectKeyBackend wraps the tmux-session backend under a test launcher name
// to record the Project passed to Prepare and the startup cwd passed to
// CreateContainer.
type projectKeyBackend struct {
	terminal.Backend
	mu       sync.Mutex
	prepared []recordedPrepare
	created  []recordedCreate
}

type recordedPrepare struct {
	project string
	target  terminal.Target
}

type recordedCreate struct {
	project string
	session string
	cwd     string
}

func (b *projectKeyBackend) Name() string { return "tmux-session-project-key-test" }

func (b *projectKeyBackend) AutoDetect(func(string) string) bool { return false }

func (b *projectKeyBackend) ParseAddress(value string) (terminal.Address, bool) {
	rest, ok := strings.CutPrefix(value, b.Name()+":")
	if !ok {
		return terminal.Address{}, false
	}
	return b.Backend.ParseAddress("tmux-session:" + rest)
}

func (b *projectKeyBackend) ParseFocusAddress(fields []string) (terminal.Address, bool) {
	if len(fields) == 0 || fields[0] != b.Name() {
		return terminal.Address{}, false
	}
	return b.Backend.ParseFocusAddress(append([]string{"tmux-session"}, fields[1:]...))
}

func (b *projectKeyBackend) Prepare(req terminal.PrepareRequest) (terminal.Target, error) {
	target, err := b.Backend.Prepare(req)
	if err == nil {
		b.mu.Lock()
		b.prepared = append(b.prepared, recordedPrepare{project: req.Project, target: target})
		b.mu.Unlock()
	}
	return target, err
}

func (b *projectKeyBackend) CreateContainer(conn terminal.Conn, target terminal.Target, cwd, label string) (terminal.Address, error) {
	b.mu.Lock()
	b.created = append(b.created, recordedCreate{project: target.Project, session: target.Session, cwd: cwd})
	b.mu.Unlock()
	return b.Backend.CreateContainer(conn, target, cwd, label)
}

func (b *projectKeyBackend) reset() {
	b.mu.Lock()
	b.prepared = nil
	b.created = nil
	b.mu.Unlock()
}

var projectKeyProbe = &projectKeyBackend{}

func useProjectKeyBackend(t *testing.T) *projectKeyBackend {
	t.Helper()
	backend, ok := terminal.Lookup("tmux-session")
	if !ok {
		t.Fatal("tmux-session backend missing")
	}
	projectKeyProbe.mu.Lock()
	projectKeyProbe.Backend = backend
	projectKeyProbe.prepared = nil
	projectKeyProbe.created = nil
	projectKeyProbe.mu.Unlock()
	terminal.Register(projectKeyProbe)
	return projectKeyProbe
}

func TestRemoteStartUsesProjectDirForSessionKeyAndWorktreeForCWD(t *testing.T) {
	skipOnWindows(t)
	isolateExecutionDirTest(t)
	session, first, _ := remoteGitFixture(t, "project-key-first")
	terminal.ReloadDefinitions()
	probe := useProjectKeyBackend(t)

	checkout, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := realDir(t, checkout)
	wantSession := "kb-" + terminal.ProjectKey(projectDir)

	root, err := session.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	firstWorktree := filepath.Join(root, "worktrees", first.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", firstWorktree)
	enterSubdirectory(t, checkout)

	if _, err := StartRemote("claude", probe.Name(), first.TaskID); err != nil {
		t.Fatal(err)
	}
	if len(probe.prepared) < 2 {
		t.Fatalf("prepared calls = %d, want at least 2 (pre-claim and post-worktree)", len(probe.prepared))
	}
	for i, call := range probe.prepared {
		if realDir(t, call.project) != projectDir {
			t.Fatalf("first card prepare[%d].project = %q, want project dir %q", i, call.project, projectDir)
		}
		if call.target.Session != wantSession {
			t.Fatalf("first card prepare[%d].session = %q, want %q", i, call.target.Session, wantSession)
		}
	}
	if len(probe.created) != 1 {
		t.Fatalf("first card CreateContainer calls = %d, want 1", len(probe.created))
	}
	if realDir(t, probe.created[0].cwd) != realDir(t, firstWorktree) {
		t.Fatalf("first card CreateContainer cwd = %q, want worktree %q", probe.created[0].cwd, firstWorktree)
	}
	if probe.created[0].session != wantSession {
		t.Fatalf("first card CreateContainer session = %q, want %q", probe.created[0].session, wantSession)
	}
	firstSession := probe.created[0].session

	// Start a second card in the same project and verify it resolves the exact
	// same tmux-session name while running in its own execution worktree.
	probe.reset()
	second := remoteLifecycleTodo(t, session, "project-key-second")
	secondWorktree := filepath.Join(root, "worktrees", second.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", secondWorktree)

	if _, err := StartRemote("claude", probe.Name(), second.TaskID); err != nil {
		t.Fatal(err)
	}
	if len(probe.prepared) < 2 {
		t.Fatalf("second card prepared calls = %d, want at least 2", len(probe.prepared))
	}
	for i, call := range probe.prepared {
		if realDir(t, call.project) != projectDir {
			t.Fatalf("second card prepare[%d].project = %q, want project dir %q", i, call.project, projectDir)
		}
	}
	if len(probe.created) != 1 {
		t.Fatalf("second card CreateContainer calls = %d, want 1", len(probe.created))
	}
	if realDir(t, probe.created[0].cwd) != realDir(t, secondWorktree) {
		t.Fatalf("second card CreateContainer cwd = %q, want worktree %q", probe.created[0].cwd, secondWorktree)
	}
	if probe.created[0].session != firstSession {
		t.Fatalf("second card session = %q, want same project session %q", probe.created[0].session, firstSession)
	}
}

func TestRemoteNativeResumeUsesProjectDirForSessionKey(t *testing.T) {
	skipOnWindows(t)
	isolateExecutionDirTest(t)
	session, card, _ := remoteGitFixture(t, "project-key-native-resume")
	terminal.ReloadDefinitions()
	probe := useProjectKeyBackend(t)

	checkout, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	projectDir := realDir(t, checkout)
	wantSession := "kb-" + terminal.ProjectKey(projectDir)

	root, err := session.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	worktreeG1 := filepath.Join(root, "worktrees", card.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", worktreeG1)
	if _, err := StartRemote("claude", probe.Name(), card.TaskID); err != nil {
		t.Fatal(err)
	}
	markRemoteExecutorStopped(t, session, card.TaskID)

	probe.reset()
	worktreeG2 := filepath.Join(root, "worktrees", card.TaskID, "g2")
	t.Setenv("KANBAN_LAUNCH_CWD", worktreeG2)
	if _, err := ResumeRemote("claude", probe.Name(), card.TaskID, "Continue work", "user-approved", "", true); err != nil {
		t.Fatal(err)
	}
	if len(probe.prepared) < 2 {
		t.Fatalf("native resume prepared calls = %d, want at least 2", len(probe.prepared))
	}
	for i, call := range probe.prepared {
		if realDir(t, call.project) != projectDir {
			t.Fatalf("native resume prepare[%d].project = %q, want project dir %q", i, call.project, projectDir)
		}
		if call.target.Session != wantSession {
			t.Fatalf("native resume prepare[%d].session = %q, want %q", i, call.target.Session, wantSession)
		}
	}
	if len(probe.created) != 1 {
		t.Fatalf("native resume CreateContainer calls = %d, want 1", len(probe.created))
	}
	if realDir(t, probe.created[0].cwd) != realDir(t, worktreeG2) {
		t.Fatalf("native resume CreateContainer cwd = %q, want worktree %q", probe.created[0].cwd, worktreeG2)
	}
	if probe.created[0].session != wantSession {
		t.Fatalf("native resume CreateContainer session = %q, want %q", probe.created[0].session, wantSession)
	}
}
