package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func realTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	resolved, err := filepath.EvalSymlinks(dir)
	testassert.NoErr(t, err)
	return resolved
}

func seedExportServer(t *testing.T) (string, *Server, *client.Project, api.Project, string, string) {
	t.Helper()
	dataDir := realTempDir(t)
	srv, err := Open(Options{DataDir: dataDir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	cli, err := client.New(hs.URL, "export-host")
	testassert.NoErr(t, err)
	cli.Retries = 0
	proj, err := cli.Register(t.Context(), "export-demo", "git@example.invalid:export-demo.git")
	testassert.NoErr(t, err)
	p := cli.Project(proj.ID)
	t1, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "alpha", Title: "Alpha task", Language: "en"})
	testassert.NoErr(t, err)
	t2, err := p.NewTask(t.Context(), "", api.NewTask{Type: "bug", Slug: "beta", Title: "Beta task", Language: "en"})
	testassert.NoErr(t, err)
	ready := strings.ReplaceAll(t2.Text, board.Placeholder, "Filled in.")
	ready = strings.Replace(ready, "## DISCUSSION", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	ready = strings.Replace(ready, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	t2, err = p.PutDocument(t.Context(), "", t2.TaskID, api.Document{Path: "spec.md", Text: ready, ExpectedRevision: t2.Revision}, nil)
	testassert.NoErr(t, err)
	rev := t2.Revision
	t2, err = p.Move(t.Context(), "", t2.TaskID, api.Move{State: "todo", ExpectedRevision: &rev}, nil)
	testassert.NoErr(t, err)
	return dataDir, srv, p, proj, t1.TaskID, t2.TaskID
}

func recomputeExportDigest(t *testing.T, outDir string) (string, int) {
	t.Helper()
	var rels []string
	err := filepath.WalkDir(outDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(outDir, path)
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(rel)
		if slash == "export-manifest.json" {
			return nil
		}
		rels = append(rels, slash)
		return nil
	})
	testassert.NoErr(t, err)
	var taskFiles, sharedFiles, metaFiles []string
	for _, rel := range rels {
		switch {
		case strings.HasPrefix(rel, "meta/"):
			metaFiles = append(metaFiles, rel)
		case strings.HasPrefix(rel, ".kander/"):
			sharedFiles = append(sharedFiles, rel)
		default:
			taskFiles = append(taskFiles, rel)
		}
	}
	slices.Sort(taskFiles)
	slices.Sort(sharedFiles)
	slices.Sort(metaFiles)
	h := sha256.New()
	total := 0
	for _, list := range [][]string{taskFiles, sharedFiles, metaFiles} {
		for _, rel := range list {
			raw, err := os.ReadFile(filepath.Join(outDir, filepath.FromSlash(rel)))
			testassert.NoErr(t, err)
			fmt.Fprintf(h, "%s\x00%x\n", rel, sha256.Sum256(raw))
			total++
		}
	}
	return hex.EncodeToString(h.Sum(nil)), total
}

func TestExportProjectLiveConcurrentWriteAndRoundTripImport(t *testing.T) {
	dataDir, srv, p, proj, t1ID, t2ID := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	var hookCalls atomic.Int32
	var t3ID string
	var writeErr error
	prevHook := board.AfterBoardSnapshotCallbackHook
	board.AfterBoardSnapshotCallbackHook = func() {
		if hookCalls.Add(1) == 1 {
			t1, err := p.Show(t.Context(), t1ID)
			if err != nil {
				writeErr = err
				return
			}
			ready := strings.ReplaceAll(t1.Text, board.Placeholder, "Moved during concurrent export.")
			ready = strings.Replace(ready, "## DISCUSSION", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
			ready = strings.Replace(ready, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
			t1, err = p.PutDocument(t.Context(), "", t1ID, api.Document{Path: "spec.md", Text: ready, ExpectedRevision: t1.Revision}, nil)
			if err != nil {
				writeErr = err
				return
			}
			rev := t1.Revision
			if _, err := p.Move(t.Context(), "", t1ID, api.Move{State: "todo", ExpectedRevision: &rev}, nil); err != nil {
				writeErr = err
				return
			}
			t3, err := p.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "gamma", Title: "Gamma concurrent", Language: "en"})
			if err != nil {
				writeErr = err
				return
			}
			t3ID = t3.TaskID
		}
	}
	defer func() { board.AfterBoardSnapshotCallbackHook = prevHook }()

	outDir := filepath.Join(realTempDir(t), "exported")
	res, err := ExportProject(t.Context(), ExportOptions{
		DataDir:     dataDir,
		Project:     proj.Name,
		Out:         outDir,
		IncludeMeta: true,
	})
	testassert.NoErr(t, writeErr)
	testassert.NoErr(t, err)
	testassert.True(t, hookCalls.Load() >= 2, "expected concurrent write to force snapshot retry, got %d", hookCalls.Load())
	testassert.Eq(t, res.TaskCount, 3)
	testassert.Eq(t, res.Project.Name, proj.Name)
	testassert.True(t, res.IncludeMeta)
	testassert.True(t, len(res.Digest) == 64)

	for _, st := range board.States {
		stInfo, err := os.Stat(filepath.Join(outDir, st))
		testassert.NoErr(t, err, "missing state dir %s", st)
		testassert.True(t, stInfo.IsDir(), "state %s not dir", st)
	}
	_, err = os.Stat(filepath.Join(outDir, "backlog", t1ID, "spec.md"))
	testassert.True(t, os.IsNotExist(err), "moved task t1 must not remain in backlog")
	_, err = os.Stat(filepath.Join(outDir, "todo", t1ID, "spec.md"))
	testassert.NoErr(t, err)
	_, err = os.Stat(filepath.Join(outDir, "todo", t2ID, "spec.md"))
	testassert.NoErr(t, err)
	_, err = os.Stat(filepath.Join(outDir, "backlog", t3ID, "spec.md"))
	testassert.NoErr(t, err)

	manifestRaw, err := os.ReadFile(res.Manifest)
	testassert.NoErr(t, err)
	var manifest board.ExportManifest
	testassert.NoErr(t, json.Unmarshal(manifestRaw, &manifest))
	testassert.Eq(t, manifest.TaskCount, 3)
	testassert.Eq(t, manifest.Digest, res.Digest)
	recomputed, fileCount := recomputeExportDigest(t, outDir)
	testassert.Eq(t, recomputed, manifest.Digest)
	testassert.Eq(t, fileCount, manifest.FileCount)

	roundTripData := realTempDir(t)
	srv2, err := Open(Options{DataDir: roundTripData, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	defer func() { _ = srv2.Close() }()
	imported, err := srv2.Import("export-roundtrip", "", outDir)
	testassert.NoErr(t, err)
	testassert.Eq(t, imported.Tasks, 3)
}

func TestExportProjectPublishedReviewClosureRoundTrip(t *testing.T) {
	dataDir, srv, p, proj, _, t2ID := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	grant, err := p.Claim(t.Context(), "", t2ID, api.ClaimRequest{ClientID: "export-host", ExecutionID: "exec-1", Owner: "claude", BranchMode: "main-develop", Start: &api.StartInput{Session: "claude export-review", Window: "tmux:$1:@1:%1"}})
	testassert.NoErr(t, err)
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	_, err = p.Execution(t.Context(), "", t2ID, api.ExecutionUpdate{Action: api.ExecutionWorkspace, Branch: api.ExecutionBranch(proj.ID, t2ID, grant.Claim.Generation), ExpectedRevision: grant.Task.Revision}, proof)
	testassert.NoErr(t, err)
	confirmed, err := p.Execution(t.Context(), "", t2ID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, proof)
	testassert.NoErr(t, err)
	baseSHA := strings.Repeat("a", 40)
	targetSHA := strings.Repeat("b", 40)
	_, err = p.PublishDelivery(t.Context(), "", api.DeliveryEvidence{
		Purpose: "delivery", TaskID: t2ID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation,
		CardRevision: confirmed.Revision, Commit: targetSHA, Ref: api.DeliveryRef(proj.ID, t2ID, grant.Claim.Generation, targetSHA),
		Remote: proj.Remote, ObservedAt: time.Now().UTC(),
	}, proof)
	testassert.NoErr(t, err)
	_, err = p.Move(t.Context(), "", t2ID, api.Move{State: "review", DeliveryCommit: targetSHA}, &proof)
	testassert.NoErr(t, err)

	projHandle, err := srv.project(proj.ID)
	testassert.NoErr(t, err)
	runID := "export-review-run-1"
	batchID := "export-review-b1"
	planID := "export-review-plan-1"
	report := []byte("```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n")
	testassert.NoErr(t, projHandle.writeTx(t.Context(), func(tx *board.Tx) error {
		plan := board.ReviewPlan{
			Schema:  1,
			PlanID:  planID,
			Author:  "coordinator",
			Basis:   "export roundtrip",
			CWD:     "/repo",
			TaskIDs: []string{t2ID},
			Batches: []board.ReviewPlanBatch{{
				BatchID:      batchID,
				TaskIDs:      []string{t2ID},
				Base:         baseSHA,
				TargetCommit: targetSHA,
				Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
			}},
		}
		if err := tx.CreateReviewPlanFull(plan, nil); err != nil {
			return err
		}
		run, _, err := tx.PrepareReviewRunFull(board.ReviewInput{
			RunID:          runID,
			BatchID:        batchID,
			TaskIDs:        []string{t2ID},
			Role:           "PMQA",
			Reviewer:       "codex",
			ReportLanguage: "en",
			Base:           baseSHA,
			Commit:         targetSHA,
			CWD:            "/repo",
		}, nil, nil, nil, map[string][]byte{"task-context.md": []byte("task context"), "review-context.md": []byte("review context")}, "2.0.0")
		if err != nil {
			return err
		}
		run.LaunchStatus = "started"
		run.ExecutionStatus = "ok"
		run.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := tx.FinalizeUploadedReview(run, report, map[string][]byte{"output.raw": []byte("review output")}); err != nil {
			return err
		}
		_, err = tx.PublishReviewRunFull(runID)
		return err
	}))

	for _, tc := range []struct {
		name        string
		states      []string
		includeMeta bool
		wantTasks   int
	}{
		{"without-meta", nil, false, 2},
		{"with-meta", nil, true, 2},
		{"state-filtered-review", []string{"review"}, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outDir := filepath.Join(realTempDir(t), "reviewed-export")
			res, err := ExportProject(t.Context(), ExportOptions{
				DataDir:     dataDir,
				Project:     proj.Name,
				Out:         outDir,
				States:      tc.states,
				IncludeMeta: tc.includeMeta,
			})
			testassert.NoErr(t, err)
			testassert.Eq(t, res.TaskCount, tc.wantTasks)
			recomputed, fileCount := recomputeExportDigest(t, outDir)
			testassert.Eq(t, recomputed, res.Digest)
			testassert.Eq(t, fileCount, res.FileCount)

			srv2, err := Open(Options{DataDir: realTempDir(t), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
			testassert.NoErr(t, err)
			defer func() { _ = srv2.Close() }()
			imported, err := srv2.Import("reviewed-roundtrip", "", outDir)
			testassert.NoErr(t, err)
			testassert.Eq(t, imported.Tasks, tc.wantTasks)

			p2, err := srv2.project(imported.Project.ID)
			testassert.NoErr(t, err)
			testassert.NoErr(t, p2.readTx(t.Context(), func(r *board.ReadTx) error {
				gotRun, err := r.ReadReviewRun(runID)
				if err != nil {
					return err
				}
				testassert.Eq(t, gotRun.RunID, runID)
				testassert.Eq(t, gotRun.Phase, "finalized")
				if err := r.ReviewPublicationComplete(runID); err != nil {
					return err
				}
				orig, err := r.ReadReviewOriginalFull(runID, "report.md")
				if err != nil {
					return err
				}
				testassert.Contains(t, string(orig), "kander-findings")
				problems := r.CheckReviewGate([]string{t2ID})
				testassert.Eq(t, len(problems), 0, "unexpected review problems after roundtrip: %+v", problems)
				return nil
			}))
		})
	}
}

func TestExportProjectOverwriteRemovesStaleMovedCardAndMeta(t *testing.T) {
	dataDir, srv, p, proj, t1ID, _ := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	outDir := filepath.Join(realTempDir(t), "overwrite-export")
	res1, err := ExportProject(t.Context(), ExportOptions{
		DataDir:     dataDir,
		Project:     proj.Name,
		Out:         outDir,
		IncludeMeta: true,
	})
	testassert.NoErr(t, err)
	_, err = os.Stat(filepath.Join(outDir, "backlog", t1ID, "spec.md"))
	testassert.NoErr(t, err)
	testassert.Eq(t, res1.TaskCount, 2)

	t1, err := p.Show(t.Context(), t1ID)
	testassert.NoErr(t, err)
	ready := strings.ReplaceAll(t1.Text, board.Placeholder, "Ready to move.")
	ready = strings.Replace(ready, "## DISCUSSION", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	ready = strings.Replace(ready, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	t1, err = p.PutDocument(t.Context(), "", t1ID, api.Document{Path: "spec.md", Text: ready, ExpectedRevision: t1.Revision}, nil)
	testassert.NoErr(t, err)
	rev := t1.Revision
	_, err = p.Move(t.Context(), "", t1ID, api.Move{State: "todo", ExpectedRevision: &rev}, nil)
	testassert.NoErr(t, err)

	res2, err := ExportProject(t.Context(), ExportOptions{
		DataDir:     dataDir,
		Project:     proj.Name,
		Out:         outDir,
		IncludeMeta: false,
		Overwrite:   true,
	})
	testassert.NoErr(t, err)
	_, err = os.Stat(filepath.Join(outDir, "backlog", t1ID))
	testassert.True(t, os.IsNotExist(err), "stale backlog copy must be removed on --overwrite")
	_, err = os.Stat(filepath.Join(outDir, "todo", t1ID, "spec.md"))
	testassert.NoErr(t, err)
	_, err = os.Stat(filepath.Join(outDir, "meta"))
	testassert.True(t, os.IsNotExist(err), "stale meta dir must be removed when re-exporting without --include-meta")

	recomputed, fileCount := recomputeExportDigest(t, outDir)
	testassert.Eq(t, recomputed, res2.Digest)
	testassert.Eq(t, fileCount, res2.FileCount)

	srv2, err := Open(Options{DataDir: realTempDir(t), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	defer func() { _ = srv2.Close() }()
	imported, err := srv2.Import("overwrite-roundtrip", "", outDir)
	testassert.NoErr(t, err)
	testassert.Eq(t, imported.Tasks, 2)
}

func TestExportProjectZeroWriteOnReadOnlyDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX chmod 0500 read-only test")
	}
	dataDir, srv, _, proj, _, _ := seedExportServer(t)
	testassert.NoErr(t, srv.Close())

	dbPath := proj.BoardPath
	if filepath.Base(dbPath) != board.ProjectStoreFilename {
		dbPath = filepath.Join(dbPath, board.ProjectStoreFilename)
	}
	projectDir := filepath.Dir(dbPath)
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(dbPath + suffix)
	}
	testassert.NoErr(t, os.Chmod(dbPath, 0o400))
	testassert.NoErr(t, os.Chmod(projectDir, 0o500))
	testassert.NoErr(t, os.Chmod(dataDir, 0o500))
	t.Cleanup(func() {
		_ = os.Chmod(dataDir, 0o700)
		_ = os.Chmod(projectDir, 0o700)
		_ = os.Chmod(dbPath, 0o600)
	})

	beforeEntries, err := os.ReadDir(projectDir)
	testassert.NoErr(t, err)
	beforeNames := make([]string, 0, len(beforeEntries))
	for _, e := range beforeEntries {
		beforeNames = append(beforeNames, e.Name())
	}

	outDir := filepath.Join(realTempDir(t), "ro-export")
	res, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
	testassert.NoErr(t, err)
	testassert.Eq(t, res.TaskCount, 2)

	afterEntries, err := os.ReadDir(projectDir)
	testassert.NoErr(t, err)
	afterNames := make([]string, 0, len(afterEntries))
	for _, e := range afterEntries {
		afterNames = append(afterNames, e.Name())
	}
	testassert.True(t, slices.Equal(beforeNames, afterNames), "export mutated project dir: before=%v after=%v", beforeNames, afterNames)
}

func TestExportProjectSafetyRefusalsAndStateFilter(t *testing.T) {
	dataDir, srv, _, proj, t1ID, t2ID := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	t.Run("overlap with data dir refused", func(t *testing.T) {
		for _, candidate := range []string{dataDir, filepath.Join(dataDir, "nested-out"), filepath.Dir(dataDir)} {
			_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: candidate, Overwrite: true})
			testassert.Err(t, err, "overlap %s accepted", candidate)
		}
	})

	t.Run("non-empty out requires overwrite", func(t *testing.T) {
		outDir := realTempDir(t)
		testassert.NoErr(t, os.WriteFile(filepath.Join(outDir, "existing.txt"), []byte("keep"), 0o600))
		_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
		testassert.ErrContains(t, err, "--overwrite")
		res, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.TaskCount, 2)
		keep, err := os.ReadFile(filepath.Join(outDir, "existing.txt"))
		testassert.NoErr(t, err)
		testassert.Eq(t, string(keep), "keep")
	})

	t.Run("symlink out, ancestor, and mid-export destination swap refused", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX symlink test")
		}
		realTarget := realTempDir(t)
		parent := realTempDir(t)
		linkOut := filepath.Join(parent, "link-out")
		testassert.NoErr(t, os.Symlink(realTarget, linkOut))
		_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: linkOut})
		testassert.Err(t, err, "symlink leaf accepted")
		_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: filepath.Join(linkOut, "child")})
		testassert.Err(t, err, "symlink ancestor accepted")

		swapOut := filepath.Join(realTempDir(t), "swap-target")
		decoyDir := realTempDir(t)
		testassert.NoErr(t, os.MkdirAll(swapOut, 0o700))
		var swapped atomic.Bool
		prevHook := board.AfterBoardSnapshotCallbackHook
		board.AfterBoardSnapshotCallbackHook = func() {
			if swapped.CompareAndSwap(false, true) {
				_ = os.Remove(swapOut)
				_ = os.Symlink(decoyDir, swapOut)
			}
		}
		defer func() { board.AfterBoardSnapshotCallbackHook = prevHook }()
		_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: swapOut, Overwrite: true})
		testassert.Err(t, err, "mid-export symlink swap must be refused")
		decoyEntries, readErr := os.ReadDir(decoyDir)
		testassert.NoErr(t, readErr)
		testassert.Eq(t, len(decoyEntries), 0, "swapped decoy directory must remain untouched")

		notesOut := realTempDir(t)
		notesDir := filepath.Join(notesOut, "notes")
		testassert.NoErr(t, os.MkdirAll(notesDir, 0o700))
		testassert.NoErr(t, os.Symlink(realTarget, filepath.Join(notesDir, "bad-link")))
		_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: notesOut, Overwrite: true})
		testassert.Err(t, err, "symlink inside unrelated notes/ subdir must be refused even with --overwrite")
	})

	t.Run("state filter", func(t *testing.T) {
		outDir := filepath.Join(realTempDir(t), "only-todo")
		res, err := ExportProject(t.Context(), ExportOptions{
			DataDir: dataDir,
			Project: proj.Name,
			Out:     outDir,
			States:  []string{"todo"},
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.TaskCount, 1)
		testassert.True(t, slices.Equal(res.States, []string{"todo"}))
		_, err = os.Stat(filepath.Join(outDir, "todo", t2ID, "spec.md"))
		testassert.NoErr(t, err)
		_, err = os.Stat(filepath.Join(outDir, "backlog", t1ID, "spec.md"))
		testassert.True(t, os.IsNotExist(err))
	})
}

func TestExportCommandCLIAndJSON(t *testing.T) {
	dataDir, srv, _, proj, _, _ := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	outDir := filepath.Join(realTempDir(t), "cli-json")
	var outBuf, errBuf bytes.Buffer
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(newExportCommand(&outBuf, &errBuf), "--data", dataDir, "--project", proj.Name, "--out", outDir, "--json")
	})
	testassert.Eq(t, code, 0, "stderr=%s errBuf=%s", stderr, errBuf.String())
	var decoded ExportResult
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &decoded))
	testassert.Eq(t, decoded.TaskCount, 2)
	testassert.Eq(t, decoded.Out, outDir)

	code, _, _ = commandtest.Capture(func() int {
		return commandtest.Run(newExportCommand(&outBuf, &errBuf), "--data", dataDir, "--project", proj.Name)
	})
	testassert.Eq(t, code, 2)

	code, _, _ = commandtest.Capture(func() int {
		return commandtest.Run(newExportCommand(&outBuf, &errBuf), "--data", dataDir, "--project", proj.Name, "--out", filepath.Join(realTempDir(t), "bad-state"), "--state", "nope")
	})
	testassert.Eq(t, code, 2)
}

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

func TestExportProjectExcludedMemberStateFilterAndCompactedRunRoundTrip(t *testing.T) {
	dataDir, srv, p, proj, _, _ := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	groupID := "20261216-export-excl-group"
	mkMember := func(slug, title string) string {
		t.Helper()
		task, err := p.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: title, Language: "en"})
		testassert.NoErr(t, err)
		ready := strings.ReplaceAll(task.Text, board.Placeholder, "Ready group member.")
		ready = strings.Replace(ready, "- TASK_GROUP:\n", "- TASK_GROUP: "+groupID+"\n", 1)
		ready = strings.Replace(ready, "## DISCUSSION", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
		ready = strings.Replace(ready, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		task, err = p.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: ready, ExpectedRevision: task.Revision}, nil)
		testassert.NoErr(t, err)
		rev := task.Revision
		_, err = p.Move(t.Context(), "", task.TaskID, api.Move{State: "todo", ExpectedRevision: &rev}, nil)
		testassert.NoErr(t, err)
		return task.TaskID
	}
	t1ID := mkMember("excl-member-one", "Excluded member one")
	t2ID := mkMember("excl-member-two", "Excluded member two")

	baseSHA := strings.Repeat("a", 40)
	targetSHA := strings.Repeat("b", 40)
	startMember := func(id, execID string, moveToReview bool) client.Claim {
		t.Helper()
		grant, err := p.Claim(t.Context(), "", id, api.ClaimRequest{ClientID: "export-host", ExecutionID: execID, Owner: "claude", BranchMode: "main-develop", Start: &api.StartInput{Session: "claude " + execID, Window: "tmux:$1:@1:%1"}})
		testassert.NoErr(t, err)
		proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
		_, err = p.Execution(t.Context(), "", id, api.ExecutionUpdate{Action: api.ExecutionWorkspace, Branch: api.ExecutionBranch(proj.ID, id, grant.Claim.Generation), ExpectedRevision: grant.Task.Revision}, proof)
		testassert.NoErr(t, err)
		confirmed, err := p.Execution(t.Context(), "", id, api.ExecutionUpdate{Action: api.ExecutionConfirm}, proof)
		testassert.NoErr(t, err)
		if moveToReview {
			_, err = p.PublishDelivery(t.Context(), "", api.DeliveryEvidence{
				Purpose: "delivery", TaskID: id, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation,
				CardRevision: confirmed.Revision, Commit: targetSHA, Ref: api.DeliveryRef(proj.ID, id, grant.Claim.Generation, targetSHA),
				Remote: proj.Remote, ObservedAt: time.Now().UTC(),
			}, proof)
			testassert.NoErr(t, err)
			_, err = p.Move(t.Context(), "", id, api.Move{State: "review", DeliveryCommit: targetSHA}, &proof)
			testassert.NoErr(t, err)
		}
		return proof
	}
	proof1 := startMember(t1ID, "exec-m1", false)
	_ = startMember(t2ID, "exec-m2", true)

	projHandle, err := srv.project(proj.ID)
	testassert.NoErr(t, err)
	planID := "joint-excl-plan-1"
	batchID := "joint-excl-b1"
	runID := "joint-excl-run-1"
	report := []byte("```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n")
	testassert.NoErr(t, projHandle.writeTx(t.Context(), func(tx *board.Tx) error {
		return tx.CreateReviewPlanFull(board.ReviewPlan{
			Schema:  1,
			PlanID:  planID,
			Author:  "coordinator",
			Basis:   "joint plan",
			CWD:     "/repo",
			TaskIDs: []string{t1ID, t2ID},
			Batches: []board.ReviewPlanBatch{{
				BatchID:      batchID,
				TaskIDs:      []string{t1ID, t2ID},
				Base:         baseSHA,
				TargetCommit: targetSHA,
				Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
			}},
		}, nil)
	}))

	_, err = p.Move(t.Context(), "", t1ID, api.Move{State: "archived", Result: "cancelled", Reason: "dropped from batch", Decision: "user approved drop"}, &proof1)
	testassert.NoErr(t, err)

	testassert.NoErr(t, projHandle.writeTx(t.Context(), func(tx *board.Tx) error {
		run, _, err := tx.PrepareReviewRunFull(board.ReviewInput{
			RunID:          runID,
			BatchID:        batchID,
			TaskIDs:        []string{t2ID},
			Role:           "PMQA",
			Reviewer:       "codex",
			ReportLanguage: "en",
			Base:           baseSHA,
			Commit:         targetSHA,
			CWD:            "/repo",
		}, nil, nil, nil, map[string][]byte{"task-context.md": []byte("task context"), "review-context.md": []byte("review context")}, "2.0.0")
		if err != nil {
			return err
		}
		run.LaunchStatus = "started"
		run.ExecutionStatus = "ok"
		run.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := tx.FinalizeUploadedReview(run, report, map[string][]byte{"output.raw": []byte("large raw output payload")}); err != nil {
			return err
		}
		_, err = tx.PublishReviewRunFull(runID)
		return err
	}))

	t.Run("state-filtered export carries excluded archived member exclusion record", func(t *testing.T) {
		outDir := filepath.Join(realTempDir(t), "state-review-excl")
		res, err := ExportProject(t.Context(), ExportOptions{
			DataDir: dataDir,
			Project: proj.Name,
			Out:     outDir,
			States:  []string{"review"},
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.TaskCount, 1)
		exclFile := filepath.Join(outDir, ".kander", "groups", "00000000-review-archive-group", "exclusions", t1ID+".json")
		_, err = os.Stat(exclFile)
		testassert.NoErr(t, err, "excluded member exclusion record must be exported")

		srv2, err := Open(Options{DataDir: realTempDir(t), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		testassert.NoErr(t, err)
		defer func() { _ = srv2.Close() }()
		imported, err := srv2.Import("excl-roundtrip", "", outDir)
		testassert.NoErr(t, err)
		testassert.Eq(t, imported.Tasks, 1)
	})

	t.Run("compacted review run receipt round-trips without missing original errors", func(t *testing.T) {
		testassert.NoErr(t, projHandle.writeTx(t.Context(), func(tx *board.Tx) error {
			if err := tx.AssignReviewFindings(board.ReviewAssignment{
				RunID:   runID,
				BatchID: batchID,
				Author:  "coordinator",
				Basis:   "no findings",
				Items:   map[string][]string{},
			}); err != nil {
				return err
			}
			agg, err := tx.ReadReviewBatchView(batchID)
			if err != nil {
				return err
			}
			closeReq := board.ReviewCloseRequest{
				BatchID:          batchID,
				ExpectedRevision: agg.Batch.Revision,
				ViewHash:         board.ReviewViewDigest(agg),
				Author:           "coordinator",
				Roles: map[string]board.ReviewRoleConclusion{
					"PMQA": {RunID: runID, PassedAt: targetSHA, Basis: "no findings"},
				},
				Opinions: []board.ReviewOpinion{{Author: "verifier", Basis: "verified"}},
			}
			edges, _, err := board.ReviewClosureEdges(agg, closeReq)
			if err != nil {
				return err
			}
			if _, err := tx.CloseReviewBatchFull(closeReq, board.ReviewGitEvidence{CWD: "/repo", Head: targetSHA, VerifiedAt: time.Now().UTC().Format(time.RFC3339), Edges: edges}); err != nil {
				return err
			}
			row, found, err := tx.GetTaskRow(t2ID)
			if err != nil || !found {
				return fmt.Errorf("missing %s: %v", t2ID, err)
			}
			specBytes, ok, err := tx.ReadDocument(t2ID, "spec.md")
			if err != nil || !ok {
				return fmt.Errorf("missing spec %s: %v", t2ID, err)
			}
			if err := tx.PutTaskRaw(t2ID, "done", row.Revision+1, row.OperationID, row.ContractFrozen, string(specBytes), "null"); err != nil {
				return err
			}
			compReport, err := tx.CompactReviewRuns(board.CompactionOptions{
				OlderThan:     time.Second,
				Now:           time.Now().UTC().Add(time.Hour),
				KanderVersion: "2.0.0",
			})
			if err != nil {
				return err
			}
			testassert.Eq(t, len(compReport.Runs), 1, "expected run %s to be compacted: %+v", runID, compReport)
			return nil
		}))

		outDir := filepath.Join(realTempDir(t), "compacted-export")
		_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
		testassert.NoErr(t, err)
		receiptPath := filepath.Join(outDir, ".kander", "groups", "00000000-prune-group", "compactions", runID+".json")
		_, err = os.Stat(receiptPath)
		testassert.NoErr(t, err, "compaction receipt must be exported")

		srv2, err := Open(Options{DataDir: realTempDir(t), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		testassert.NoErr(t, err)
		defer func() { _ = srv2.Close() }()
		imported, err := srv2.Import("compacted-roundtrip", "", outDir)
		testassert.NoErr(t, err)
		testassert.Eq(t, len(imported.Warnings), 0, "compacted run must not produce missing-original warnings: %+v", imported.Warnings)
		p2, err := srv2.project(imported.Project.ID)
		testassert.NoErr(t, err)
		testassert.NoErr(t, p2.readTx(t.Context(), func(r *board.ReadTx) error {
			check, err := r.CheckBoardForImportProblems()
			testassert.NoErr(t, err)
			testassert.Eq(t, len(check.Blocking), 0, "unexpected blocking problems: %+v", check.Blocking)
			testassert.Eq(t, len(check.Warnings), 0, "unexpected warnings: %+v", check.Warnings)
			return nil
		}))
	})
}
