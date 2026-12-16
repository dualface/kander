package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

const (
	exportTxnFile       = ".kander-export-txn.json"
	exportTxnTempPrefix = ".kander-export-txn-tmp-"
)

var (
	afterExportWriteTxnTempHook func(outDir, name string) error
	afterExportStageFileHook    func(outDir, rel string) error
	beforeExportInstallFileHook func(outDir, rel string)
	afterExportInstallFileHook  func(outDir, rel string) error
)

type ExportOptions struct {
	DataDir     string
	Project     string
	Out         string
	States      []string
	IncludeMeta bool
	Overwrite   bool
}

type ExportResult struct {
	Project     api.Project `json:"project"`
	Out         string      `json:"out"`
	States      []string    `json:"states"`
	IncludeMeta bool        `json:"include_meta"`
	TaskCount   int         `json:"task_count"`
	FileCount   int         `json:"file_count"`
	Digest      string      `json:"digest"`
	Manifest    string      `json:"manifest"`
	GeneratedAt string      `json:"generated_at"`
}

type exportPublishTxn struct {
	SchemaVersion int                   `json:"schema_version"`
	StageDir      string                `json:"stage_dir"`
	BackupDir     string                `json:"backup_dir,omitempty"`
	StaleTemps    []string              `json:"stale_temps,omitempty"`
	PrevManifest  *board.ExportManifest `json:"prev_manifest,omitempty"`
	PrevFiles     map[string]string     `json:"prev_files,omitempty"`
	NewManifest   board.ExportManifest  `json:"new_manifest"`
}

func NewExportCommand() *cobra.Command { return newExportCommand(os.Stdout, os.Stderr) }

func newExportCommand(stdout, stderr io.Writer) *cobra.Command {
	var opts ExportOptions
	c := &cobra.Command{
		Use:  "export",
		Args: command.Args(0, 0),
		PreRunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(opts.Project) == "" {
				return command.Required(cmd, "project")
			}
			if !api.ValidProjectName(opts.Project) {
				return command.UsageText(config.Text("config.project_name_invalid"))
			}
			if strings.TrimSpace(opts.Out) == "" {
				return command.Required(cmd, "out")
			}
			for _, st := range opts.States {
				if !slices.Contains(board.States, st) {
					return command.UsageText(config.Text("server.export_invalid_state", st))
				}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return command.Exit(runExport(cmd.Context(), opts, stdout, stderr))
		},
	}
	f := c.Flags()
	f.StringVar(&opts.DataDir, "data", "", "")
	f.StringVar(&opts.Project, "project", "", "")
	f.StringVar(&opts.Out, "out", "", "")
	f.StringArrayVar(&opts.States, "state", nil, "")
	f.BoolVar(&opts.IncludeMeta, "include-meta", false, "")
	f.BoolVar(&opts.Overwrite, "overwrite", false, "")
	return c
}

func failExport(stderr io.Writer, err error) int {
	if command.JSON() {
		return command.Fail(err)
	}
	fmt.Fprintln(stderr, "kander server:", err)
	return 1
}

func runExport(ctx context.Context, opts ExportOptions, stdout, stderr io.Writer) int {
	res, err := ExportProject(ctx, opts)
	if err != nil {
		return failExport(stderr, err)
	}
	if command.JSON() {
		return command.Result(res)
	}
	fmt.Fprintln(stdout, config.Text("server.export_summary", res.Project.Name, res.Out, res.TaskCount, res.FileCount, res.Digest))
	return 0
}

type exportTarget struct {
	absOut        string
	anchor        string
	parts         []string
	absData       string
	resolvedData  string
	dataID        fs.Identity
	dataAncestors map[fs.Identity]bool
	overwrite     bool
	existed       bool
	outDir        *fs.PinnedDir
	outID         fs.Identity
	existingDepth int
	existingDir   *fs.PinnedDir
	existingID    fs.Identity
}

func (t *exportTarget) close() {
	if t.outDir != nil {
		_ = t.outDir.Close()
		t.outDir = nil
	}
	if t.existingDir != nil {
		_ = t.existingDir.Close()
		t.existingDir = nil
	}
}

type existingExportPlan struct {
	files          map[string]bool
	dirs           map[string]bool
	dirIDs         map[string]fs.Identity
	verifiedFiles  map[string]string
	prevManifest   *board.ExportManifest
	staleTemps     map[string]bool
	staleTxnTmps   map[string]bool
	staleEmptyDirs []string
	hadTxn         bool
}

func ExportProject(ctx context.Context, opts ExportOptions) (ExportResult, error) {
	if !api.ValidProjectName(opts.Project) {
		return ExportResult{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("config.project_name_invalid")}
	}
	if strings.TrimSpace(opts.Out) == "" {
		return ExportResult{}, &api.Error{Code: api.CodeInvalidRequest, Message: "export output directory is required"}
	}
	for _, st := range opts.States {
		if !slices.Contains(board.States, st) {
			return ExportResult{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_invalid_state", st)}
		}
	}
	dir, err := dataDir(opts.DataDir)
	if err != nil {
		return ExportResult{}, err
	}
	absData, resolvedData, dataID, dataAncestors, err := resolveSourceDataDir(dir)
	if err != nil {
		return ExportResult{}, err
	}
	projects, err := readRegistry(resolvedData)
	if err != nil {
		return ExportResult{}, err
	}
	var targetProj api.Project
	found := false
	for _, p := range projects {
		if p.Name == opts.Project {
			targetProj = p
			found = true
			break
		}
	}
	if !found {
		return ExportResult{}, &api.Error{Code: api.CodeNotFound, Message: config.Text("server.export_project_not_found", opts.Project)}
	}
	target, err := prepareExportTarget(opts.Out, absData, resolvedData, dataID, dataAncestors, opts.Overwrite)
	if err != nil {
		return ExportResult{}, err
	}
	defer target.close()

	dbPath := targetProj.BoardPath
	if filepath.Base(dbPath) != board.ProjectStoreFilename {
		dbPath = filepath.Join(dbPath, board.ProjectStoreFilename)
	}
	dbInfo, err := os.Lstat(dbPath)
	if err != nil || !dbInfo.Mode().IsRegular() || fs.IsReparsePoint(dbPath) {
		return ExportResult{}, &api.Error{Code: api.CodeNotFound, Message: config.Text("server.export_store_missing", targetProj.Name)}
	}
	resolvedDB, err := filepath.EvalSymlinks(dbPath)
	if err != nil {
		return ExportResult{}, &api.Error{Code: api.CodeNotFound, Message: config.Text("server.export_store_missing", targetProj.Name)}
	}
	snap, err := board.ExportSnapshotContext(ctx, resolvedDB, opts.States, opts.IncludeMeta)
	if err != nil {
		return ExportResult{}, err
	}
	if err := publishExportSnapshot(&target, snap); err != nil {
		return ExportResult{}, err
	}
	return ExportResult{
		Project:     targetProj,
		Out:         target.absOut,
		States:      snap.Manifest.States,
		IncludeMeta: snap.Manifest.IncludeMeta,
		TaskCount:   snap.Manifest.TaskCount,
		FileCount:   snap.Manifest.FileCount,
		Digest:      snap.Manifest.Digest,
		Manifest:    filepath.Join(target.absOut, "export-manifest.json"),
		GeneratedAt: snap.Manifest.GeneratedAt,
	}, nil
}

func resolveSourceDataDir(dir string) (string, string, fs.Identity, map[fs.Identity]bool, error) {
	absData, err := filepath.Abs(dir)
	if err != nil {
		return "", "", fs.Identity{}, nil, err
	}
	resolved, err := filepath.EvalSymlinks(absData)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", fs.Identity{}, nil, &api.Error{Code: api.CodeNotFound, Message: config.Text("server.export_data_missing", dir)}
		}
		return "", "", fs.Identity{}, nil, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_data_missing", dir)}
	}
	info, err := os.Stat(resolved)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", fs.Identity{}, nil, &api.Error{Code: api.CodeNotFound, Message: config.Text("server.export_data_missing", dir)}
		}
		return "", "", fs.Identity{}, nil, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_data_missing", dir)}
	}
	if !info.IsDir() {
		return "", "", fs.Identity{}, nil, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_data_missing", dir)}
	}
	anchor, parts := pathComponents(resolved)
	ancestors := map[fs.Identity]bool{}
	cur := anchor
	if id, err := fs.StatIdentity(cur); err == nil {
		ancestors[id] = true
	}
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		if id, err := fs.StatIdentity(cur); err == nil {
			ancestors[id] = true
		}
	}
	dataID, err := fs.StatIdentity(resolved)
	if err != nil {
		return "", "", fs.Identity{}, nil, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_data_missing", dir)}
	}
	ancestors[dataID] = true
	return absData, resolved, dataID, ancestors, nil
}

func exportPathAnchor(absPath string) string {
	vol := filepath.VolumeName(absPath)
	if vol != "" {
		return vol + string(os.PathSeparator)
	}
	return string(os.PathSeparator)
}

func pathComponents(absPath string) (string, []string) {
	clean := filepath.Clean(absPath)
	anchor := exportPathAnchor(clean)
	rest := strings.TrimPrefix(clean, anchor)
	rest = strings.TrimLeft(rest, `/\`)
	if rest == "" {
		return anchor, nil
	}
	raw := strings.Split(rest, string(os.PathSeparator))
	parts := make([]string, 0, len(raw))
	for _, p := range raw {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return anchor, parts
}

func mapPinnedStepError(nextPath string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrUnsafe) {
		if info, statErr := os.Lstat(nextPath); statErr == nil && info.Mode()&os.ModeSymlink == 0 && !fs.IsReparsePoint(nextPath) && !info.IsDir() {
			return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_dir", nextPath)}
		}
		return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", nextPath)}
	}
	return err
}

func prepareExportTarget(outDir, absData, resolvedData string, dataID fs.Identity, dataAncestors map[fs.Identity]bool, overwrite bool) (exportTarget, error) {
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return exportTarget{}, err
	}
	anchor, parts := pathComponents(absOut)
	if len(parts) == 0 || pathsOverlap(resolvedData, absOut) || pathsOverlap(absData, absOut) {
		return exportTarget{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_overlap", absOut, resolvedData)}
	}
	cur, err := fs.OpenPinnedAnchor(anchor)
	if err != nil {
		return exportTarget{}, mapPinnedStepError(anchor, err)
	}
	depth := 0
	for i, part := range parts {
		isLeaf := i == len(parts)-1
		nextPath := filepath.Join(cur.Path(), part)
		next, err := cur.OpenSubdir(part)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				break
			}
			_ = cur.Close()
			return exportTarget{}, mapPinnedStepError(nextPath, err)
		}
		if next.Identity() == dataID || (isLeaf && dataAncestors[next.Identity()]) {
			_ = next.Close()
			_ = cur.Close()
			return exportTarget{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_overlap", absOut, resolvedData)}
		}
		_ = cur.Close()
		cur, depth = next, i+1
	}
	target := exportTarget{
		absOut:        absOut,
		anchor:        anchor,
		parts:         parts,
		absData:       absData,
		resolvedData:  resolvedData,
		dataID:        dataID,
		dataAncestors: dataAncestors,
		overwrite:     overwrite,
	}
	if depth == len(parts) {
		target.existed = true
		target.outDir = cur
		target.outID = cur.Identity()
		if _, err := inspectExistingExportDir(target.outDir, target.absOut, target.overwrite, nil); err != nil {
			target.close()
			return exportTarget{}, err
		}
	} else {
		target.existingDepth = depth
		target.existingDir = cur
		target.existingID = cur.Identity()
	}
	return target, nil
}

func verifyTargetPathIntact(target *exportTarget) error {
	checkDepth := target.existingDepth
	expectedID := target.existingID
	if target.existed {
		checkDepth = len(target.parts)
		expectedID = target.outID
	}
	cur, err := fs.OpenPinnedAnchor(target.anchor)
	if err != nil {
		return mapPinnedStepError(target.anchor, err)
	}
	defer func() { _ = cur.Close() }()
	for i := 0; i < checkDepth; i++ {
		part := target.parts[i]
		nextPath := filepath.Join(cur.Path(), part)
		next, err := cur.OpenSubdir(part)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", nextPath)}
			}
			return mapPinnedStepError(nextPath, err)
		}
		if next.Identity() == target.dataID || (target.existed && i == len(target.parts)-1 && target.dataAncestors[next.Identity()]) {
			_ = next.Close()
			return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_overlap", target.absOut, target.resolvedData)}
		}
		_ = cur.Close()
		cur = next
	}
	if cur.Identity() != expectedID {
		return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", cur.Path())}
	}
	return nil
}

func pathsOverlap(a, b string) bool {
	return pathContains(a, b) || pathContains(b, a)
}

func pathContains(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
}
