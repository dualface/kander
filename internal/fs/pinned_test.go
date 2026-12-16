package fs

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func openPinnedTestDir(t *testing.T, dir string) *PinnedDir {
	t.Helper()
	abs, err := filepath.Abs(dir)
	testassert.NoErr(t, err)
	resolved, err := filepath.EvalSymlinks(abs)
	testassert.NoErr(t, err)
	anchor, err := pathAnchor(resolved)
	testassert.NoErr(t, err)
	_, _, parts, err := relativeParts(anchor, resolved)
	testassert.NoErr(t, err)
	cur, err := OpenPinnedAnchor(anchor)
	testassert.NoErr(t, err)
	for _, part := range parts {
		next, err := cur.OpenSubdir(part)
		_ = cur.Close()
		testassert.NoErr(t, err)
		cur = next
	}
	return cur
}

func TestPinnedDirPrivateCreationNoReplaceAndNoFollow(t *testing.T) {
	base := t.TempDir()
	shared := filepath.Join(base, "shared-parent")
	testassert.NoErr(t, os.Mkdir(shared, 0o777))
	if runtime.GOOS != "windows" {
		testassert.NoErr(t, os.Chmod(shared, 0o777))
	}

	parent := openPinnedTestDir(t, shared)
	defer func() { _ = parent.Close() }()

	sub, err := parent.CreatePrivateSubdir("exported")
	testassert.NoErr(t, err)
	defer func() { _ = sub.Close() }()

	testassert.NoErr(t, sub.WritePrivateFileExclusive("a.txt", []byte("alpha")))
	testassert.ErrIs(t, sub.WritePrivateFileExclusive("a.txt", []byte("overwrite")), os.ErrExist)

	got, err := sub.ReadRegularFile("a.txt")
	testassert.NoErr(t, err)
	testassert.Eq(t, string(got), "alpha")

	testassert.NoErr(t, sub.WritePrivateFileExclusive("b.txt", []byte("beta")))
	testassert.ErrIs(t, sub.MoveFileNoReplace("b.txt", sub, "a.txt"), os.ErrExist)
	got, err = sub.ReadRegularFile("a.txt")
	testassert.NoErr(t, err)
	testassert.Eq(t, string(got), "alpha")

	testassert.NoErr(t, sub.MoveFileNoReplace("b.txt", sub, "c.txt"))
	got, err = sub.ReadRegularFile("c.txt")
	testassert.NoErr(t, err)
	testassert.Eq(t, string(got), "beta")

	if runtime.GOOS != "windows" {
		subInfo, err := os.Stat(sub.Path())
		testassert.NoErr(t, err)
		testassert.Eq(t, subInfo.Mode().Perm(), os.FileMode(0o700))
		fileInfo, err := os.Stat(filepath.Join(sub.Path(), "a.txt"))
		testassert.NoErr(t, err)
		testassert.Eq(t, fileInfo.Mode().Perm(), os.FileMode(0o600))

		target := filepath.Join(shared, "outside")
		testassert.NoErr(t, os.Mkdir(target, 0o700))
		testassert.NoErr(t, os.Symlink(target, filepath.Join(sub.Path(), "link-dir")))
		_, err = sub.OpenSubdir("link-dir")
		testassert.ErrIs(t, err, ErrUnsafe)

		entries, err := sub.ListWithLinks()
		testassert.NoErr(t, err)
		foundLink := false
		for _, e := range entries {
			if e.Name == "link-dir" && e.Kind == KindLink {
				foundLink = true
			}
		}
		testassert.True(t, foundLink, "ListWithLinks must report symlink entry")
		testassert.NoErr(t, os.Remove(filepath.Join(sub.Path(), "link-dir")))
	}

	nested, err := sub.CreatePrivateSubdir("nested")
	testassert.NoErr(t, err)
	testassert.NoErr(t, nested.WritePrivateFileExclusive("x.txt", []byte("nested")))
	testassert.NoErr(t, nested.Close())
	testassert.NoErr(t, sub.RemovePrivateTreeIfExists("nested"))
	_, err = sub.OpenSubdir("nested")
	testassert.ErrIs(t, err, os.ErrNotExist)
	testassert.False(t, strings.Contains(sub.Path(), ".."))
}
