package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func seedExportServer(t *testing.T) (string, *Server, api.Project, string, string) {
	t.Helper()
	dataDir := t.TempDir()
	srv, err := Open(Options{DataDir: dataDir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	cli, err := client.New(hs.URL, "export-host")
	testassert.NoErr(t, err)
	cli.Retries = 0
	proj, err := cli.Register(t.Context(), "export-demo", "")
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
	return dataDir, srv, proj, t1.TaskID, t2.TaskID
}

func TestExportProjectLiveConcurrentAndRoundTripImport(t *testing.T) {
	dataDir, srv, proj, t1ID, t2ID := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	outDir := filepath.Join(t.TempDir(), "exported")
	res, err := ExportProject(t.Context(), ExportOptions{
		DataDir:     dataDir,
		Project:     proj.Name,
		Out:         outDir,
		IncludeMeta: true,
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, res.TaskCount, 2)
	testassert.Eq(t, res.Project.Name, proj.Name)
	testassert.True(t, res.IncludeMeta)
	testassert.True(t, len(res.Digest) == 64)

	for _, st := range board.States {
		stInfo, err := os.Stat(filepath.Join(outDir, st))
		testassert.NoErr(t, err, "missing state dir %s", st)
		testassert.True(t, stInfo.IsDir(), "state %s not dir", st)
	}
	_, err = os.Stat(filepath.Join(outDir, "backlog", t1ID, "spec.md"))
	testassert.NoErr(t, err)
	_, err = os.Stat(filepath.Join(outDir, "todo", t2ID, "spec.md"))
	testassert.NoErr(t, err)
	manifestRaw, err := os.ReadFile(res.Manifest)
	testassert.NoErr(t, err)
	var manifest board.ExportManifest
	testassert.NoErr(t, json.Unmarshal(manifestRaw, &manifest))
	testassert.Eq(t, manifest.TaskCount, 2)
	testassert.Eq(t, manifest.Digest, res.Digest)

	roundTripData := t.TempDir()
	srv2, err := Open(Options{DataDir: roundTripData, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	defer func() { _ = srv2.Close() }()
	imported, err := srv2.Import("export-roundtrip", "", outDir)
	testassert.NoErr(t, err)
	testassert.Eq(t, imported.Tasks, 2)
}

func TestExportProjectZeroWriteOnReadOnlyDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX chmod 0500 read-only test")
	}
	dataDir, srv, proj, _, _ := seedExportServer(t)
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

	outDir := filepath.Join(t.TempDir(), "ro-export")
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
	dataDir, srv, proj, t1ID, t2ID := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	t.Run("overlap with data dir refused", func(t *testing.T) {
		for _, candidate := range []string{dataDir, filepath.Join(dataDir, "nested-out"), filepath.Dir(dataDir)} {
			_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: candidate, Overwrite: true})
			testassert.Err(t, err, "overlap %s accepted", candidate)
		}
	})

	t.Run("non-empty out requires overwrite", func(t *testing.T) {
		outDir := t.TempDir()
		testassert.NoErr(t, os.WriteFile(filepath.Join(outDir, "existing.txt"), []byte("keep"), 0o600))
		_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir})
		testassert.ErrContains(t, err, "--overwrite")
		res, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: outDir, Overwrite: true})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.TaskCount, 2)
	})

	t.Run("symlink out and ancestor refused", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX symlink test")
		}
		realTarget := t.TempDir()
		parent := t.TempDir()
		linkOut := filepath.Join(parent, "link-out")
		testassert.NoErr(t, os.Symlink(realTarget, linkOut))
		_, err := ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: linkOut})
		testassert.Err(t, err, "symlink leaf accepted")
		_, err = ExportProject(t.Context(), ExportOptions{DataDir: dataDir, Project: proj.Name, Out: filepath.Join(linkOut, "child")})
		testassert.Err(t, err, "symlink ancestor accepted")
	})

	t.Run("state filter", func(t *testing.T) {
		outDir := filepath.Join(t.TempDir(), "only-todo")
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
	dataDir, srv, proj, _, _ := seedExportServer(t)
	defer func() { _ = srv.Close() }()

	outDir := filepath.Join(t.TempDir(), "cli-json")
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
		return commandtest.Run(newExportCommand(&outBuf, &errBuf), "--data", dataDir, "--project", proj.Name, "--out", filepath.Join(t.TempDir(), "bad-state"), "--state", "nope")
	})
	testassert.Eq(t, code, 2)
}
