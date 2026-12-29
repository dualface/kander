package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRepositoryBindingWithoutPathFormat(t *testing.T) {
	repo := initRulesRepository(t)
	wrapGit(t, `case " $* " in
  *" --no-flags --path-format=absolute --git-common-dir "*) printf '%s\n' .git; exit 0 ;;
  *" --path-format=absolute "*) printf '%s\n' --path-format=absolute .git; exit 0 ;;
esac
exec "$real" "$@"`)
	home := filepath.Join(t.TempDir(), "client")
	binding, err := ResolveRepositoryBinding(t.Context(), home, repo, false)
	testassert.NoErr(t, err)
	testassert.True(t, binding.Local != "")
}

func TestGitPathsAcrossCheckouts(t *testing.T) {
	repo := initRulesRepository(t)
	linked := filepath.Join(t.TempDir(), "linked tree")
	localTestGit(t, repo, "worktree", "add", "-b", "linked", linked)
	module := initRulesRepository(t)
	localTestGit(t, repo, "-c", "protocol.file.allow=always", "submodule", "add", module, "map-runtime")
	sub := filepath.Join(repo, "map-runtime")
	nested := filepath.Join(repo, "nested")
	testassert.NoErr(t, os.Mkdir(nested, 0o755))
	t.Chdir(filepath.Dir(repo))
	run := func(ctx context.Context, dir string, args ...string) (string, error) {
		testassert.True(t, len(args) >= 4 && slices.Equal(args[:3], []string{"rev-parse", "--no-flags", "--path-format=absolute"}), "Git path query: %v", args)
		return gitCommand(ctx, dir, append([]string{"rev-parse"}, args[3:]...)...)
	}
	common, err := filepath.EvalSymlinks(filepath.Join(repo, ".git"))
	testassert.NoErr(t, err)
	for _, dir := range []string{filepath.Base(repo), nested, linked, sub} {
		want := common
		if dir == sub {
			want = filepath.Join(common, "modules", "map-runtime")
		}
		got, err := gitCommonDir(t.Context(), run, dir)
		testassert.NoErr(t, err)
		testassert.Eq(t, got, want, "common dir for %q", dir)
		gitDir := filepath.FromSlash(localTestGit(t, dir, "rev-parse", "--absolute-git-dir"))
		path, err := GitAdminPath(t.Context(), run, dir, "MERGE_HEAD")
		testassert.NoErr(t, err)
		testassert.Eq(t, path, filepath.Join(gitDir, "MERGE_HEAD"), "private path for %q", dir)
		exclude, err := GitAdminPath(t.Context(), run, dir, "info/exclude")
		testassert.NoErr(t, err)
		testassert.Eq(t, exclude, filepath.Join(want, "info", "exclude"), "shared path for %q", dir)
	}
	if link := filepath.Join(t.TempDir(), "alias"); os.Symlink(nested, link) == nil {
		got, err := gitCommonDir(t.Context(), run, link)
		testassert.NoErr(t, err)
		testassert.Eq(t, got, common)
	}
}

func TestGitPathsRejectInvalidOutput(t *testing.T) {
	dir := t.TempDir()
	for _, path := range []string{"", "  ", "--git-common-dir", "--path-format=absolute\n.git", ".git\r\nother", ".git\x00"} {
		_, err := absoluteGitPath(dir, path)
		testassert.True(t, errors.Is(err, os.ErrInvalid), "path %q: %v", path, err)
	}
	run := func(context.Context, string, ...string) (string, error) {
		return ".git", os.ErrPermission
	}
	_, err := gitCommonDir(t.Context(), run, dir)
	testassert.True(t, errors.Is(err, os.ErrPermission))
	_, err = GitAdminPath(t.Context(), run, dir, "MERGE_HEAD")
	testassert.True(t, errors.Is(err, os.ErrPermission))
}
