package server

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestExportProjectOverwriteRefusesUnverifiedUserFilesAndPreservesThem(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	cardDir := filepath.Join(outDir, "todo", t2ID)
	var swapped atomic.Bool
	var resolvedTarget string
	var resolveErr error
	prevHook := beforeExportInstallFileHook
	beforeExportInstallFileHook = func(dir, rel string) {
		if dir == outDir && rel == targetRel && swapped.CompareAndSwap(false, true) {
			_ = os.RemoveAll(cardDir)
			_ = os.Symlink(filepath.Join("..", "notes-decoy"), cardDir)
			resolvedTarget, resolveErr = filepath.EvalSymlinks(cardDir)
		}
	}
	defer func() { beforeExportInstallFileHook = prevHook }()

	_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
	testassert.Err(t, err, "in-root relative subdir symlink swap during publish must be refused")
	testassert.True(t, swapped.Load(), "swap hook must have fired")
	testassert.NoErr(t, resolveErr)
	testassert.Eq(t, resolvedTarget, decoyDir, "relative symlink must resolve to real notes-decoy directory")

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

func TestExportProjectRollbackFailurePreservesBackupAndTxn(t *testing.T) {
	dataDir, srv, _, proj, _, t2ID := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	outDir := filepath.Join(realTempDir(t), "rollback-preserve")
	_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
	testassert.NoErr(t, err)

	origBytes, err := os.ReadFile(filepath.Join(outDir, "todo", t2ID, "spec.md"))
	testassert.NoErr(t, err)

	targetRel := "todo/" + t2ID + "/spec.md"
	cardDir := filepath.Join(outDir, "todo", t2ID)
	var swapped atomic.Bool
	prevHook := beforeExportInstallFileHook
	beforeExportInstallFileHook = func(dir, rel string) {
		if dir == outDir && rel == targetRel && swapped.CompareAndSwap(false, true) {
			replacementDir := filepath.Join(outDir, "todo", "replacement-"+t2ID)
			_ = os.Mkdir(replacementDir, 0o700)
			_ = os.RemoveAll(cardDir)
			_ = os.Rename(replacementDir, cardDir)
		}
	}
	_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
	beforeExportInstallFileHook = prevHook
	testassert.Err(t, err, "replaced card directory must fail install and preserve backup")
	testassert.True(t, swapped.Load())

	txnBytes, err := os.ReadFile(filepath.Join(outDir, exportTxnFile))
	testassert.NoErr(t, err, "publish journal must be preserved when rollback is incomplete")

	var txn exportPublishTxn
	testassert.NoErr(t, json.Unmarshal(txnBytes, &txn))
	testassert.True(t, txn.BackupDir != "", "backup dir must be recorded in preserved journal")

	backedCard, err := os.ReadFile(filepath.Join(outDir, txn.BackupDir, "todo", t2ID, "spec.md"))
	testassert.NoErr(t, err, "unrestored original card must remain intact inside preserved backup directory")
	testassert.Eq(t, string(backedCard), string(origBytes))
	testassert.NoErr(t, os.Remove(cardDir))

	res, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
	testassert.NoErr(t, err)
	testassert.Eq(t, res.TaskCount, 2)

	entries, err := os.ReadDir(outDir)
	testassert.NoErr(t, err)

	for _, e := range entries {
		testassert.False(t, strings.HasPrefix(e.Name(), ".kander-export-"), "leftover %q after recovery", e.Name())
	}
}

func TestExportProjectInterruptedStagingRecoversOnRetry(t *testing.T) {
	dataDir, srv, _, proj, _, t2ID := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	outDir := filepath.Join(realTempDir(t), "interrupted-staging")
	_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
	testassert.NoErr(t, err)

	origCard, err := os.ReadFile(filepath.Join(outDir, "todo", t2ID, "spec.md"))
	testassert.NoErr(t, err)

	var crashed atomic.Bool
	prevHook := afterExportStageFileHook
	afterExportStageFileHook = func(dir, rel string) error {
		if dir == outDir && crashed.CompareAndSwap(false, true) {
			return fmt.Errorf("simulated crash while staging %s", rel)
		}
		return nil
	}
	_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
	afterExportStageFileHook = prevHook
	testassert.Err(t, err)
	testassert.True(t, crashed.Load())

	txnBytes, err := os.ReadFile(filepath.Join(outDir, exportTxnFile))
	testassert.NoErr(t, err, "publish journal must exist before staging begins")

	var txn exportPublishTxn
	testassert.NoErr(t, json.Unmarshal(txnBytes, &txn))

	_, err = os.Stat(filepath.Join(outDir, txn.StageDir))
	testassert.NoErr(t, err, "interrupted stage dir must exist")

	gotCard, err := os.ReadFile(filepath.Join(outDir, "todo", t2ID, "spec.md"))
	testassert.NoErr(t, err)
	testassert.Eq(t, string(gotCard), string(origCard))

	res, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
	testassert.NoErr(t, err)
	testassert.Eq(t, res.TaskCount, 2)

	entries, err := os.ReadDir(outDir)
	testassert.NoErr(t, err)

	for _, e := range entries {
		testassert.False(t, strings.HasPrefix(e.Name(), ".kander-export-"), "leftover %q after staging recovery", e.Name())
	}
	recomputed, fileCount := recomputeExportDigest(t, outDir)
	testassert.Eq(t, recomputed, res.Digest)
	testassert.Eq(t, fileCount, res.FileCount)
}

func TestExportProjectTraverseOnlySourceDataAncestor(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("non-root POSIX 0111 traverse-only ancestor test")
	}
	base := realTempDir(t)
	gate := filepath.Join(base, "traverse-only")
	dataDir := filepath.Join(gate, "data")
	testassert.NoErr(t, os.MkdirAll(dataDir, 0o700))

	srv, err := Open(Options{DataDir: dataDir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)

	defer func() { _ = srv.Close() }()
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()
	c, err := client.New(hs.URL, "export-traverse-host")
	testassert.NoErr(t, err)

	proj, err := c.Register(t.Context(), "demo", "git@example.invalid:demo.git")
	testassert.NoErr(t, err)

	p := c.Project(proj.ID)
	_, err = p.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "trav-one", Title: "Traverse one", Language: "en"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.Chmod(gate, 0o111))

	t.Cleanup(func() { _ = os.Chmod(gate, 0o700) })

	outDir := filepath.Join(realTempDir(t), "traverse-out")
	res, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
	testassert.NoErr(t, err)
	testassert.Eq(t, res.TaskCount, 1)

	_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: filepath.Join(dataDir, "nested"), Overwrite: true})
	testassert.Err(t, err, "overlap inside data dir must still be refused under 0111 ancestor")
}

func TestExportProjectPostPublishCleanupFailureRecoversOnRetry(t *testing.T) {
	if runtime.GOOS != "windows" && os.Geteuid() == 0 {
		t.Skip("non-root POSIX permission block test")
	}
	dataDir, srv, _, proj, _, _ := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	outDir := filepath.Join(realTempDir(t), "cleanup-fail-retry")
	_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
	testassert.NoErr(t, err)

	var blockedPath string
	var lockedFile *os.File
	var hooked atomic.Bool
	prevHook := afterExportInstallFileHook
	afterExportInstallFileHook = func(dir, rel string) error {
		if dir == outDir && rel == "export-manifest.json" && hooked.CompareAndSwap(false, true) {
			entries, readErr := os.ReadDir(outDir)
			if readErr != nil {
				return readErr
			}
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".kander-export-backup-") {
					backupPath := filepath.Join(outDir, e.Name())
					if runtime.GOOS == "windows" {
						f, openErr := os.Open(filepath.Join(backupPath, "export-manifest.json"))
						if openErr != nil {
							return openErr
						}
						lockedFile = f
						blockedPath = backupPath
					} else {
						todoDir := filepath.Join(backupPath, "todo")
						if chmodErr := os.Chmod(todoDir, 0o500); chmodErr != nil {
							return chmodErr
						}
						blockedPath = todoDir
					}
					break
				}
			}
		}
		return nil
	}
	t.Cleanup(func() {
		if lockedFile != nil {
			_ = lockedFile.Close()
		}
		if runtime.GOOS != "windows" && blockedPath != "" {
			_ = os.Chmod(blockedPath, 0o700)
		}
	})
	_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
	afterExportInstallFileHook = prevHook
	testassert.Err(t, err, "blocked backup cleanup must report an error")
	testassert.True(t, hooked.Load())
	testassert.True(t, blockedPath != "", "backup directory must have been located and blocked")

	txnBytes, err := os.ReadFile(filepath.Join(outDir, exportTxnFile))
	testassert.NoErr(t, err, "publish journal must be retained when post-publish cleanup fails")

	var txn exportPublishTxn
	testassert.NoErr(t, json.Unmarshal(txnBytes, &txn))
	testassert.True(t, txn.BackupDir != "", "backup dir must remain recorded in journal")

	_, err = os.Stat(filepath.Join(outDir, txn.BackupDir))
	testassert.NoErr(t, err, "blocked backup dir must still exist before retry")

	if lockedFile != nil {
		testassert.NoErr(t, lockedFile.Close())

		lockedFile = nil
	} else {
		testassert.NoErr(t, os.Chmod(blockedPath, 0o700))

		blockedPath = ""
	}

	res, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
	testassert.NoErr(t, err)
	testassert.Eq(t, res.TaskCount, 2)

	entries, err := os.ReadDir(outDir)
	testassert.NoErr(t, err)

	for _, e := range entries {
		testassert.False(t, strings.HasPrefix(e.Name(), ".kander-export-"), "leftover %q after cleanup recovery", e.Name())
	}
	recomputed, fileCount := recomputeExportDigest(t, outDir)
	testassert.Eq(t, recomputed, res.Digest)
	testassert.Eq(t, fileCount, res.FileCount)
}

func TestExportProjectInterruptedTxnTempFileRecoveredAndUserFilePreserved(t *testing.T) {
	dataDir, srv, _, proj, _, t2ID := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	outDir := filepath.Join(realTempDir(t), "interrupted-txn-tmp")
	_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
	testassert.NoErr(t, err)

	userNotePath := filepath.Join(outDir, "notes.md")
	testassert.NoErr(t, os.WriteFile(userNotePath, []byte("keep user note\n"), 0o600))

	origCard, err := os.ReadFile(filepath.Join(outDir, "todo", t2ID, "spec.md"))
	testassert.NoErr(t, err)

	var leftTxnTmp string
	var crashed atomic.Bool
	prevHook := afterExportWriteTxnTempHook
	afterExportWriteTxnTempHook = func(dir, name string) error {
		if dir == outDir && crashed.CompareAndSwap(false, true) {
			leftTxnTmp = name
			return fmt.Errorf("simulated crash before renaming %s", name)
		}
		return nil
	}
	_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
	afterExportWriteTxnTempHook = prevHook
	testassert.Err(t, err)
	testassert.True(t, crashed.Load())
	testassert.True(t, strings.HasPrefix(leftTxnTmp, exportTxnTempPrefix))

	_, err = os.Stat(filepath.Join(outDir, leftTxnTmp))
	testassert.NoErr(t, err, "interrupted txn temp file must exist")

	_, err = os.Stat(filepath.Join(outDir, exportTxnFile))
	testassert.True(t, os.IsNotExist(err), "active publish journal must not exist yet")

	emptyTmp := filepath.Join(outDir, exportTxnTempPrefix+"0000000000000001")
	testassert.NoErr(t, os.WriteFile(emptyTmp, nil, 0o600))

	truncatedTmp := filepath.Join(outDir, exportTxnTempPrefix+"0000000000000002")
	testassert.NoErr(t, os.WriteFile(truncatedTmp, []byte("{\"schema_version\":1"), 0o600))

	unverifiedTmp := filepath.Join(outDir, exportTxnTempPrefix+"0123456789abcdef")
	testassert.NoErr(t, os.WriteFile(unverifiedTmp, []byte("user-owned content\n"), 0o600))

	res, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
	testassert.NoErr(t, err)
	testassert.Eq(t, res.TaskCount, 2)

	_, err = os.Stat(filepath.Join(outDir, leftTxnTmp))
	testassert.True(t, os.IsNotExist(err), "verified complete txn temp file must be cleaned up")

	_, err = os.Stat(filepath.Join(outDir, exportTxnFile))
	testassert.True(t, os.IsNotExist(err), "publish journal must be cleaned up")

	preserved := map[string]string{filepath.Base(emptyTmp): "", filepath.Base(truncatedTmp): "{\"schema_version\":1", filepath.Base(unverifiedTmp): "user-owned content\n"}

	entries, err := os.ReadDir(outDir)
	testassert.NoErr(t, err)

	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".kander-export-") {
			_, expected := preserved[e.Name()]
			testassert.True(t, expected, "unexpected leftover %q after txn-tmp recovery", e.Name())
		}
	}
	for name, want := range preserved {
		p := filepath.Join(outDir, name)
		got, readErr := os.ReadFile(p)
		testassert.NoErr(t, readErr)
		testassert.Eq(t, string(got), want)
		testassert.NoErr(t, os.Remove(p))
	}
	gotNote, err := os.ReadFile(userNotePath)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(gotNote), "keep user note\n")
	testassert.NoErr(t, os.Remove(userNotePath))

	gotCard, err := os.ReadFile(filepath.Join(outDir, "todo", t2ID, "spec.md"))
	testassert.NoErr(t, err)
	testassert.Eq(t, string(gotCard), string(origCard))

	recomputed, fileCount := recomputeExportDigest(t, outDir)
	testassert.Eq(t, recomputed, res.Digest)
	testassert.Eq(t, fileCount, res.FileCount)
}
