package testkit

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

type gitEntry struct {
	rel  string
	dir  bool
	mode os.FileMode
	data []byte
}

type gitTemplates struct {
	empty     []gitEntry
	committed []gitEntry
	bare      []gitEntry
}

var loadGitTemplates = sync.OnceValues(buildGitTemplates)

// GitOption customizes InitGitRepo.
type GitOption func(*gitOpts)

type gitOpts struct {
	dir           string
	branch        string
	bare          bool
	initialCommit bool
	commitMessage string
	files         map[string]string
}

// WithDir places the initialized repository at dir instead of a new tb.TempDir.
func WithDir(dir string) GitOption {
	return func(o *gitOpts) { o.dir = dir }
}

// WithBranch sets the repository's initial branch name (default "main").
func WithBranch(branch string) GitOption {
	return func(o *gitOpts) { o.branch = branch }
}

// WithBare initializes a bare repository.
func WithBare() GitOption {
	return func(o *gitOpts) { o.bare = true }
}

// WithInitialCommit creates an initial commit (default message "init").
func WithInitialCommit(message ...string) GitOption {
	return func(o *gitOpts) {
		o.initialCommit = true
		if len(message) > 0 && message[0] != "" {
			o.commitMessage = message[0]
		}
	}
}

// WithFiles writes files relative to the repository root before any initial commit.
func WithFiles(files map[string]string) GitOption {
	return func(o *gitOpts) { o.files = files }
}

// InitGitRepo creates an isolated Git repository by materializing a once-built
// in-memory Git template, avoiding repeated git-init subprocess overhead.
func InitGitRepo(tb testing.TB, opts ...GitOption) string {
	tb.Helper()
	o := gitOpts{branch: "main"}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if o.dir == "" {
		o.dir = tb.TempDir()
	} else {
		testassert.NoErr(tb, os.MkdirAll(o.dir, 0o755), "mkdir git dir %s", o.dir)
	}

	tpls, err := loadGitTemplates()
	testassert.NoErr(tb, err, "build git templates")

	if o.bare {
		materialize(tb, o.dir, tpls.bare)
		if o.branch != "main" {
			WriteFile(tb, filepath.Join(o.dir, "HEAD"), fmt.Sprintf("ref: refs/heads/%s\n", o.branch))
		}
		return o.dir
	}

	gitDir := filepath.Join(o.dir, ".git")
	useCommittedTemplate := o.initialCommit && len(o.files) == 0 && (o.commitMessage == "" || o.commitMessage == "init")
	if useCommittedTemplate {
		materialize(tb, gitDir, tpls.committed)
		if o.branch != "main" {
			srcRef := filepath.Join(gitDir, "refs", "heads", "main")
			dstRef := filepath.Join(gitDir, "refs", "heads", filepath.FromSlash(o.branch))
			testassert.NoErr(tb, os.MkdirAll(filepath.Dir(dstRef), 0o755))
			testassert.NoErr(tb, os.Rename(srcRef, dstRef))
			WriteFile(tb, filepath.Join(gitDir, "HEAD"), fmt.Sprintf("ref: refs/heads/%s\n", o.branch))
		}
		return o.dir
	}

	materialize(tb, gitDir, tpls.empty)
	if o.branch != "main" {
		WriteFile(tb, filepath.Join(gitDir, "HEAD"), fmt.Sprintf("ref: refs/heads/%s\n", o.branch))
	}
	for rel, content := range o.files {
		WriteFile(tb, filepath.Join(o.dir, filepath.FromSlash(rel)), content)
	}
	if o.initialCommit {
		msg := o.commitMessage
		if msg == "" {
			msg = "init"
		}
		if len(o.files) > 0 {
			RunGit(tb, o.dir, "add", "-A")
			RunGit(tb, o.dir, "commit", "-q", "-m", msg)
		} else {
			RunGit(tb, o.dir, "commit", "--allow-empty", "-q", "-m", msg)
		}
	}
	return o.dir
}

// RunGit runs git -C dir args... in an isolated Git environment, fails the test
// on error, and returns the trimmed stdout.
func RunGit(tb testing.TB, dir string, args ...string) string {
	tb.Helper()
	cmd := exec.CommandContext(tb.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = GitEnv(os.Environ())
	out, err := cmd.CombinedOutput()
	testassert.NoErr(tb, err, "git %s\n%s", strings.Join(args, " "), string(out))
	return strings.TrimSpace(string(out))
}

// GitEnv returns a copy of baseEnv with host Git config, dates, and ambient
// repository variables stripped and deterministic test author/committer
// identities set.
func GitEnv(baseEnv []string) []string {
	env := make([]string, 0, len(baseEnv)+8)
	for _, kv := range baseEnv {
		name, _, _ := strings.Cut(kv, "=")
		if isIsolatedGitEnvVar(name) {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Kander Test",
		"GIT_AUTHOR_EMAIL=kander@example.com",
		"GIT_COMMITTER_NAME=Kander Test",
		"GIT_COMMITTER_EMAIL=kander@example.com",
	)
}

func isIsolatedGitEnvVar(name string) bool {
	if runtime.GOOS == "windows" {
		name = strings.ToUpper(name)
	}
	switch name {
	case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE",
		"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_NAMESPACE", "GIT_TEMPLATE_DIR",
		"GIT_CONFIG", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM",
		"GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT",
		"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_AUTHOR_DATE", "GIT_AUTHOR_IDENT",
		"GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "GIT_COMMITTER_DATE", "GIT_COMMITTER_IDENT",
		"GIT_TERMINAL_PROMPT":
		return true
	}
	return strings.HasPrefix(name, "GIT_CONFIG_KEY_") || strings.HasPrefix(name, "GIT_CONFIG_VALUE_")
}

func buildGitTemplates() (gitTemplates, error) {
	tmp, err := os.MkdirTemp("", "kander-testkit-git-*")
	if err != nil {
		return gitTemplates{}, err
	}
	defer os.RemoveAll(tmp)

	emptyHookTpl := filepath.Join(tmp, "empty-tpl")
	if err := os.Mkdir(emptyHookTpl, 0o755); err != nil {
		return gitTemplates{}, err
	}

	env := GitEnv(os.Environ())
	run := func(dir string, args ...string) error {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return nil
	}

	repo := filepath.Join(tmp, "repo")
	if err := os.Mkdir(repo, 0o755); err != nil {
		return gitTemplates{}, err
	}
	if err := run(repo, "init", "-q", "--template="+emptyHookTpl, "-b", "main"); err != nil {
		return gitTemplates{}, err
	}
	repoConfig := filepath.Join(repo, ".git", "config")
	for _, kv := range [][2]string{
		{"user.name", "Kander Test"},
		{"user.email", "kander@example.com"},
		{"commit.gpgsign", "false"},
	} {
		if err := run(repo, "config", "--file", repoConfig, kv[0], kv[1]); err != nil {
			return gitTemplates{}, err
		}
	}
	emptySnap, err := snapshotDir(filepath.Join(repo, ".git"))
	if err != nil {
		return gitTemplates{}, err
	}
	if err := run(repo, "commit", "--allow-empty", "-q", "-m", "init"); err != nil {
		return gitTemplates{}, err
	}
	committedSnap, err := snapshotDir(filepath.Join(repo, ".git"))
	if err != nil {
		return gitTemplates{}, err
	}

	bare := filepath.Join(tmp, "bare.git")
	if err := os.Mkdir(bare, 0o755); err != nil {
		return gitTemplates{}, err
	}
	if err := run(bare, "init", "-q", "--bare", "--template="+emptyHookTpl, "-b", "main"); err != nil {
		return gitTemplates{}, err
	}
	bareSnap, err := snapshotDir(bare)
	if err != nil {
		return gitTemplates{}, err
	}

	return gitTemplates{empty: emptySnap, committed: committedSnap, bare: bareSnap}, nil
}

// DirSnapshot holds an in-memory snapshot of a directory tree for fast
// repeated materialization across tests.
type DirSnapshot struct {
	entries []gitEntry
}

// SnapshotDir captures root into an in-memory DirSnapshot.
func SnapshotDir(root string) (DirSnapshot, error) {
	entries, err := snapshotDir(root)
	return DirSnapshot{entries: entries}, err
}

// Materialize writes the snapshot into dst, replacing any old/new path pairs in
// .git/config files so cloned repositories point at the new bare path.
func (s DirSnapshot) Materialize(tb testing.TB, dst string, oldPath, newPath string) {
	tb.Helper()
	testassert.NoErr(tb, os.MkdirAll(dst, 0o755), "mkdir %s", dst)
	for _, e := range s.entries {
		p := filepath.Join(dst, e.rel)
		if e.dir {
			testassert.NoErr(tb, os.MkdirAll(p, e.mode))
			continue
		}
		data := e.data
		if oldPath != "" && filepath.ToSlash(e.rel) == ".git/config" {
			str := strings.ReplaceAll(string(data), oldPath, newPath)
			str = strings.ReplaceAll(str, filepath.ToSlash(oldPath), filepath.ToSlash(newPath))
			data = []byte(str)
		}
		testassert.NoErr(tb, os.MkdirAll(filepath.Dir(p), 0o755))
		testassert.NoErr(tb, os.WriteFile(p, data, e.mode))
	}
}

func snapshotDir(root string) ([]gitEntry, error) {
	var entries []gitEntry
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			entries = append(entries, gitEntry{rel: rel, dir: true, mode: 0o755})
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// Keep object files writable so TempDir cleanup succeeds on Windows.
		entries = append(entries, gitEntry{rel: rel, mode: info.Mode().Perm() | 0o200, data: data})
		return nil
	})
	return entries, err
}

func materialize(tb testing.TB, dst string, entries []gitEntry) {
	tb.Helper()
	testassert.NoErr(tb, os.MkdirAll(dst, 0o755), "mkdir %s", dst)
	for _, e := range entries {
		p := filepath.Join(dst, e.rel)
		if e.dir {
			testassert.NoErr(tb, os.MkdirAll(p, e.mode))
			continue
		}
		testassert.NoErr(tb, os.MkdirAll(filepath.Dir(p), 0o755))
		testassert.NoErr(tb, os.WriteFile(p, e.data, e.mode))
	}
}
