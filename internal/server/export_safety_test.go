package server

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestExportProjectOverwriteRefusesUnverifiedUserFilesAndPreservesThem(t *testing.T) {
	dataDir, srv, _, proj, _, t2ID := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	t.Run("user hand-saved file in done/ is refused and preserved", func(t *testing.T) {
		outDir := filepath.Join(realTempDir(t), "out-user-done")
		_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
		testassert.NoErr(t, err)
		handFile := filepath.Join(outDir, "done", "user-saved-note.md")
		testassert.NoErr(t, os.WriteFile(handFile, []byte("precious user notes"), 0o600))

		_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
		testassert.Err(t, err, "overwrite must refuse when unverified file exists in done/")
		got, readErr := os.ReadFile(handFile)
		testassert.NoErr(t, readErr)
		testassert.Eq(t, string(got), "precious user notes")
	})

	t.Run("user modified exported card file is refused and preserved", func(t *testing.T) {
		outDir := filepath.Join(realTempDir(t), "out-user-edited")
		_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
		testassert.NoErr(t, err)
		cardPath := filepath.Join(outDir, "todo", t2ID, "spec.md")
		orig, err := os.ReadFile(cardPath)
		testassert.NoErr(t, err)
		edited := string(orig) + "\nUSER EDIT\n"
		testassert.NoErr(t, os.WriteFile(cardPath, []byte(edited), 0o600))

		_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
		testassert.Err(t, err, "overwrite must refuse when previously exported file was modified")
		got, readErr := os.ReadFile(cardPath)
		testassert.NoErr(t, readErr)
		testassert.Eq(t, string(got), edited)
	})

	t.Run("user file in meta/ is refused and preserved", func(t *testing.T) {
		outDir := filepath.Join(realTempDir(t), "out-user-meta")
		_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, IncludeMeta: true})
		testassert.NoErr(t, err)
		metaNote := filepath.Join(outDir, "meta", "custom-user.txt")
		testassert.NoErr(t, os.WriteFile(metaNote, []byte("keep meta"), 0o600))

		_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
		testassert.Err(t, err)
		got, readErr := os.ReadFile(metaNote)
		testassert.NoErr(t, readErr)
		testassert.Eq(t, string(got), "keep meta")
	})

	t.Run("missing manifest with existing done/ file is refused and preserved", func(t *testing.T) {
		outDir := realTempDir(t)
		handFile := filepath.Join(outDir, "done", "orphan.md")
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(handFile), 0o700))
		testassert.NoErr(t, os.WriteFile(handFile, []byte("orphan"), 0o600))

		_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
		testassert.Err(t, err)
		got, readErr := os.ReadFile(handFile)
		testassert.NoErr(t, readErr)
		testassert.Eq(t, string(got), "orphan")
	})
}

func TestExportProjectExistingOutWithReadOnlyParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX chmod 0500 parent dir test")
	}
	dataDir, srv, _, proj, _, _ := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	parentDir := filepath.Join(realTempDir(t), "ro-parent")
	outDir := filepath.Join(parentDir, "exports")
	testassert.NoErr(t, os.MkdirAll(outDir, 0o700))
	testassert.NoErr(t, os.Chmod(parentDir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(parentDir, 0o700) })

	res1, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
	testassert.NoErr(t, err)
	testassert.Eq(t, res1.TaskCount, 2)

	res2, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
	testassert.NoErr(t, err)
	testassert.Eq(t, res2.TaskCount, 2)

	entries, err := os.ReadDir(outDir)
	testassert.NoErr(t, err)
	for _, e := range entries {
		testassert.False(t, strings.HasPrefix(e.Name(), ".kander-export-"), "leftover temp dir %q", e.Name())
	}
}

func TestExportProjectSymlinkedDataDirAllowedAndOverlapStillRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink test")
	}
	dataDir, srv, _, proj, _, _ := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	linkParent := realTempDir(t)
	linkData := filepath.Join(linkParent, "data-link")
	testassert.NoErr(t, os.Symlink(dataDir, linkData))

	outDir := filepath.Join(realTempDir(t), "clean-out")
	res, err := ExportProject(t.Context(), ExportOptions{DataDir: linkData, Project: proj.Name, Out: outDir})
	testassert.NoErr(t, err)
	testassert.Eq(t, res.TaskCount, 2)

	for _, overlapping := range []string{dataDir, filepath.Join(dataDir, "sub"), filepath.Dir(dataDir)} {
		_, err := ExportProject(t.Context(), ExportOptions{DataDir: linkData, Project: proj.Name, Out: overlapping, Overwrite: true})
		testassert.Err(t, err, "overlap %s via symlinked --data must be refused", overlapping)
	}
}

func TestExportProjectOverwriteRefusesCaseCollidingNamespace(t *testing.T) {
	dataDir, srv, _, proj, _, t2ID := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	t.Run("uppercase Done/ card is refused and preserved", func(t *testing.T) {
		outDir := realTempDir(t)
		userCard := filepath.Join(outDir, "Done", t2ID, "spec.md")
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(userCard), 0o700))
		testassert.NoErr(t, os.WriteFile(userCard, []byte("hand-edited Done card\n"), 0o600))

		_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
		testassert.Err(t, err, "overwrite must refuse case-colliding Done/ directory")
		got, readErr := os.ReadFile(userCard)
		testassert.NoErr(t, readErr)
		testassert.Eq(t, string(got), "hand-edited Done card\n")
	})

	t.Run("uppercase Todo/ beside valid export is refused and preserved", func(t *testing.T) {
		outDir := filepath.Join(realTempDir(t), "export-case-clash")
		_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
		testassert.NoErr(t, err)

		aliasFile := filepath.Join(outDir, "Todo", t2ID, "spec.md")
		if _, statErr := os.Stat(aliasFile); os.IsNotExist(statErr) {
			testassert.NoErr(t, os.MkdirAll(filepath.Dir(aliasFile), 0o700))
			testassert.NoErr(t, os.WriteFile(aliasFile, []byte("manual Todo copy\n"), 0o600))
		} else {
			testassert.NoErr(t, os.WriteFile(aliasFile, []byte("manual Todo copy\n"), 0o600))
		}

		_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
		testassert.Err(t, err, "overwrite must refuse case-colliding Todo/ file")
		got, readErr := os.ReadFile(aliasFile)
		testassert.NoErr(t, readErr)
		testassert.Eq(t, string(got), "manual Todo copy\n")
	})
}

func TestExportProjectCreatesPrivatePermissionsInsideSharedParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits checked here; Windows DACL checked in internal/fs")
	}
	dataDir, srv, _, proj, _, t2ID := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	sharedParent := filepath.Join(realTempDir(t), "shared-parent")
	testassert.NoErr(t, os.Mkdir(sharedParent, 0o777))
	testassert.NoErr(t, os.Chmod(sharedParent, 0o777))

	outDir := filepath.Join(sharedParent, "private-export")
	_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
	testassert.NoErr(t, err)

	for _, dirPath := range []string{outDir, filepath.Join(outDir, "todo"), filepath.Join(outDir, "todo", t2ID)} {
		info, err := os.Stat(dirPath)
		testassert.NoErr(t, err)
		testassert.Eq(t, info.Mode().Perm(), os.FileMode(0o700), "dir %s must be private 0700", dirPath)
	}
	for _, filePath := range []string{filepath.Join(outDir, "todo", t2ID, "spec.md"), filepath.Join(outDir, "export-manifest.json")} {
		info, err := os.Stat(filePath)
		testassert.NoErr(t, err)
		testassert.Eq(t, info.Mode().Perm(), os.FileMode(0o600), "file %s must be private 0600", filePath)
	}
}

func TestExportProjectMidPublishSubdirSymlinkSwapRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink test")
	}
	dataDir, srv, _, proj, _, t2ID := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	outDir := filepath.Join(realTempDir(t), "mid-publish-swap")
	_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
	testassert.NoErr(t, err)
	decoyDir := filepath.Join(outDir, "notes-decoy")
	testassert.NoErr(t, os.MkdirAll(decoyDir, 0o700))

	targetRel := "todo/" + t2ID + "/spec.md"
	var swapped atomic.Bool
	prevHook := beforeExportInstallFileHook
	beforeExportInstallFileHook = func(dir, rel string) {
		if dir == outDir && rel == targetRel && swapped.CompareAndSwap(false, true) {
			cardDir := filepath.Join(outDir, "todo", t2ID)
			_ = os.RemoveAll(cardDir)
			_ = os.Symlink(filepath.Join("..", "notes-decoy"), cardDir)
		}
	}
	defer func() { beforeExportInstallFileHook = prevHook }()

	_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
	testassert.Err(t, err, "in-root relative subdir symlink swap during publish must be refused")
	testassert.True(t, swapped.Load(), "swap hook must have fired")

	decoyEntries, readErr := os.ReadDir(decoyDir)
	testassert.NoErr(t, readErr)
	testassert.Eq(t, len(decoyEntries), 0, "in-root decoy directory must receive zero files")
}

func TestExportProjectInterruptedOverwriteRecoversOnRetry(t *testing.T) {
	dataDir, srv, p, proj, t1ID, t2ID := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	outDir := filepath.Join(realTempDir(t), "interrupted-overwrite")
	_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
	testassert.NoErr(t, err)

	t1, err := p.Show(t.Context(), t1ID)
	testassert.NoErr(t, err)
	ready := strings.ReplaceAll(t1.Text, board.Placeholder, "Moved before crash.")
	ready = strings.Replace(ready, "## DISCUSSION", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	ready = strings.Replace(ready, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	t1, err = p.PutDocument(t.Context(), "", t1ID, api.Document{Path: "spec.md", Text: ready, ExpectedRevision: t1.Revision}, nil)
	testassert.NoErr(t, err)
	rev := t1.Revision
	_, err = p.Move(t.Context(), "", t1ID, api.Move{State: "todo", ExpectedRevision: &rev}, nil)
	testassert.NoErr(t, err)

	var crashed atomic.Bool
	prevHook := afterExportInstallFileHook
	afterExportInstallFileHook = func(dir, rel string) error {
		if dir == outDir && rel != "export-manifest.json" && crashed.CompareAndSwap(false, true) {
			return fmt.Errorf("simulated crash after installing %s", rel)
		}
		return nil
	}
	_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
	afterExportInstallFileHook = prevHook
	testassert.Err(t, err, "simulated crash must abort publish")
	testassert.True(t, crashed.Load(), "crash hook must have fired")

	_, err = os.Stat(filepath.Join(outDir, "export-manifest.json"))
	testassert.True(t, os.IsNotExist(err), "manifest must be absent after crash before manifest install")
	_, err = os.Stat(filepath.Join(outDir, exportTxnFile))
	testassert.NoErr(t, err, "publish journal must persist across crash")

	handFile := filepath.Join(outDir, "done", "user-after-crash.md")
	testassert.NoErr(t, os.WriteFile(handFile, []byte("keep user file\n"), 0o600))
	_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
	testassert.Err(t, err, "recovery must still refuse unverified user files")
	gotHand, err := os.ReadFile(handFile)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(gotHand), "keep user file\n")
	testassert.NoErr(t, os.Remove(handFile))

	res, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
	testassert.NoErr(t, err)
	testassert.Eq(t, res.TaskCount, 2)

	_, err = os.Stat(filepath.Join(outDir, "backlog", t1ID))
	testassert.True(t, os.IsNotExist(err), "stale backlog card must be gone after recovery")
	_, err = os.Stat(filepath.Join(outDir, "todo", t1ID, "spec.md"))
	testassert.NoErr(t, err)
	_, err = os.Stat(filepath.Join(outDir, "todo", t2ID, "spec.md"))
	testassert.NoErr(t, err)

	entries, err := os.ReadDir(outDir)
	testassert.NoErr(t, err)
	for _, e := range entries {
		testassert.False(t, strings.HasPrefix(e.Name(), ".kander-export-"), "leftover export temp/txn %q after recovery", e.Name())
	}

	recomputed, fileCount := recomputeExportDigest(t, outDir)
	testassert.Eq(t, recomputed, res.Digest)
	testassert.Eq(t, fileCount, res.FileCount)

	srv2, err := Open(Options{DataDir: realTempDir(t), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	defer func() { _ = srv2.Close() }()
	imported, err := srv2.Import("recovered-roundtrip", "", outDir)
	testassert.NoErr(t, err)
	testassert.Eq(t, imported.Tasks, 2)
}
