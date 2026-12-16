package server

import (
	"context"
	"encoding/json"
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
	parentDir     string
	anchor        string
	dataDir       string
	dataID        fs.Identity
	dataAncestors map[fs.Identity]bool
	existed       bool
	outID         fs.Identity
	parentExisted bool
	parentID      fs.Identity
	overwrite     bool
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
	absData, dataAnchor, dataID, err := verifyExistingDirectoryNoFollow(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ExportResult{}, &api.Error{Code: api.CodeNotFound, Message: config.Text("server.export_data_missing", dir)}
		}
		return ExportResult{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_data_missing", dir)}
	}
	projects, err := readRegistry(absData)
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
	target, err := prepareExportTarget(opts.Out, absData, dataAnchor, dataID, opts.Overwrite)
	if err != nil {
		return ExportResult{}, err
	}
	dbPath := targetProj.BoardPath
	if filepath.Base(dbPath) != board.ProjectStoreFilename {
		dbPath = filepath.Join(dbPath, board.ProjectStoreFilename)
	}
	dbInfo, err := os.Lstat(dbPath)
	if err != nil || !dbInfo.Mode().IsRegular() || fs.IsReparsePoint(dbPath) {
		return ExportResult{}, &api.Error{Code: api.CodeNotFound, Message: config.Text("server.export_store_missing", targetProj.Name)}
	}
	snap, err := board.ExportSnapshotContext(ctx, dbPath, opts.States, opts.IncludeMeta)
	if err != nil {
		return ExportResult{}, err
	}
	if err := publishExportSnapshot(target, snap); err != nil {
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

func verifyExistingDirectoryNoFollow(path string) (string, string, fs.Identity, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", "", fs.Identity{}, err
	}
	anchor, parts := pathComponents(abs)
	cur := anchor
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			return "", "", fs.Identity{}, err
		}
		if fs.IsReparsePoint(cur) {
			return "", "", fs.Identity{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", cur)}
		}
		if !info.IsDir() {
			return "", "", fs.Identity{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_dir", cur)}
		}
	}
	id, err := fs.DirectoryIdentity(anchor, abs)
	if err != nil {
		return "", "", fs.Identity{}, err
	}
	return abs, anchor, id, nil
}

func ancestorIdentities(anchor, absPath string) map[fs.Identity]bool {
	out := map[fs.Identity]bool{}
	_, parts := pathComponents(absPath)
	cur := anchor
	if id, err := fs.DirectoryIdentity(anchor, anchor); err == nil {
		out[id] = true
	}
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		if id, err := fs.DirectoryIdentity(anchor, cur); err == nil {
			out[id] = true
		}
	}
	return out
}

func prepareExportTarget(outDir, absData, dataAnchor string, dataID fs.Identity, overwrite bool) (exportTarget, error) {
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return exportTarget{}, err
	}
	anchor, parts := pathComponents(absOut)
	if len(parts) == 0 {
		return exportTarget{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_overlap", absOut, absData)}
	}
	if pathsOverlap(absData, absOut) {
		return exportTarget{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_overlap", absOut, absData)}
	}
	dataAncestors := ancestorIdentities(dataAnchor, absData)
	target := exportTarget{
		absOut:        absOut,
		parentDir:     filepath.Dir(absOut),
		anchor:        anchor,
		dataDir:       absData,
		dataID:        dataID,
		dataAncestors: dataAncestors,
		overwrite:     overwrite,
	}
	cur := anchor
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		isLeaf := i == len(parts)-1
		info, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				break
			}
			return exportTarget{}, err
		}
		if fs.IsReparsePoint(cur) {
			return exportTarget{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", cur)}
		}
		if !info.IsDir() {
			return exportTarget{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_dir", cur)}
		}
		id, err := fs.DirectoryIdentity(anchor, cur)
		if err != nil {
			return exportTarget{}, mapExportFSError(cur, err)
		}
		if id == dataID || (isLeaf && dataAncestors[id]) {
			return exportTarget{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_overlap", absOut, absData)}
		}
		if cur == target.parentDir {
			target.parentExisted = true
			target.parentID = id
		}
		if isLeaf {
			target.existed = true
			target.outID = id
		}
	}
	if target.parentDir == anchor {
		if id, err := fs.DirectoryIdentity(anchor, anchor); err == nil {
			target.parentExisted = true
			target.parentID = id
		}
	}
	if target.existed {
		if err := inspectExportOccupancy(anchor, absOut, overwrite); err != nil {
			return exportTarget{}, err
		}
	}
	return target, nil
}

func mapExportFSError(path string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrUnsafe) {
		return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", path)}
	}
	return err
}

func isRecognizedExportEntry(name string) bool {
	if name == "export-manifest.json" || name == "meta" || name == ".kander" {
		return true
	}
	return slices.Contains(board.States, name)
}

func inspectExportOccupancy(anchor, absOut string, overwrite bool) error {
	entries, err := fs.ListDirectoryWithLinks(anchor, absOut)
	if err != nil {
		return mapExportFSError(absOut, err)
	}
	for _, entry := range entries {
		child := filepath.Join(absOut, entry.Name)
		if entry.Kind == fs.KindLink {
			return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", child)}
		}
	}
	if len(entries) > 0 && !overwrite {
		return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_empty", absOut)}
	}
	for _, entry := range entries {
		if !isRecognizedExportEntry(entry.Name) || entry.Kind != fs.KindDirectory {
			continue
		}
		if err := checkNoLinksInSubtree(anchor, filepath.Join(absOut, entry.Name)); err != nil {
			return err
		}
	}
	return nil
}

func checkNoLinksInSubtree(anchor, dir string) error {
	entries, err := fs.ListDirectoryWithLinks(anchor, dir)
	if err != nil {
		return mapExportFSError(dir, err)
	}
	for _, entry := range entries {
		child := filepath.Join(dir, entry.Name)
		if entry.Kind == fs.KindLink {
			return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", child)}
		}
		if entry.Kind == fs.KindDirectory {
			if err := checkNoLinksInSubtree(anchor, child); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeSnapshotToStage(stageDir string, snap board.BoardExportSnapshot) error {
	for _, st := range board.States {
		if err := fs.EnsurePrivateDirectory(stageDir, filepath.Join(stageDir, st), true); err != nil {
			return err
		}
	}
	for _, list := range [][]board.ExportFile{snap.TaskFiles, snap.SharedFiles, snap.MetaFiles} {
		for _, f := range list {
			dst := filepath.Join(stageDir, filepath.FromSlash(f.Path))
			if err := fs.EnsurePrivateDirectory(stageDir, filepath.Dir(dst), true); err != nil {
				return err
			}
			if err := fs.WriteBytesAtomicInherited(stageDir, dst, f.Content, true); err != nil {
				return err
			}
		}
	}
	manifestBytes, err := json.MarshalIndent(snap.Manifest, "", "  ")
	if err != nil {
		return err
	}
	return fs.WriteBytesAtomicInherited(stageDir, filepath.Join(stageDir, "export-manifest.json"), append(manifestBytes, '\n'), true)
}

func publishExportSnapshot(target exportTarget, snap board.BoardExportSnapshot) error {
	if !target.parentExisted {
		if err := fs.EnsureInheritedDirectoryPath(target.parentDir); err != nil {
			return mapExportFSError(target.parentDir, err)
		}
	}
	parentID, err := fs.DirectoryIdentity(target.anchor, target.parentDir)
	if err != nil {
		return mapExportFSError(target.parentDir, err)
	}
	if target.parentExisted && parentID != target.parentID {
		return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", target.parentDir)}
	}
	if parentID == target.dataID {
		return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_overlap", target.absOut, target.dataDir)}
	}
	stage, err := fs.CreatePrivateTempDir(target.parentDir, ".kander-export-stage-")
	if err != nil {
		return mapExportFSError(target.parentDir, err)
	}
	defer func() { _ = stage.Close() }()
	if err := writeSnapshotToStage(stage.Path, snap); err != nil {
		return err
	}
	stageEntries, err := fs.ListDirectoryWithLinks(stage.Path, stage.Path)
	if err != nil {
		return err
	}
	if !target.existed {
		if err := fs.CreatePrivateDirectory(target.anchor, target.absOut); err != nil {
			if errors.Is(err, os.ErrExist) {
				return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_empty", target.absOut)}
			}
			return mapExportFSError(target.absOut, err)
		}
		var installed []string
		for _, entry := range stageEntries {
			src := filepath.Join(stage.Path, entry.Name)
			dst := filepath.Join(target.absOut, entry.Name)
			if err := fs.Rename(target.anchor, src, dst); err != nil {
				for _, name := range installed {
					_ = removeExportEntryNoFollow(target.anchor, filepath.Join(target.absOut, name))
				}
				_, _ = fs.RemoveEmptyDirectoryIfExists(target.anchor, target.absOut)
				return err
			}
			installed = append(installed, entry.Name)
		}
		return nil
	}
	curOutID, err := fs.DirectoryIdentity(target.anchor, target.absOut)
	if err != nil {
		return mapExportFSError(target.absOut, err)
	}
	if curOutID != target.outID || target.dataAncestors[curOutID] || curOutID == target.dataID {
		return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", target.absOut)}
	}
	if err := inspectExportOccupancy(target.anchor, target.absOut, target.overwrite); err != nil {
		return err
	}
	backup, err := fs.CreatePrivateTempDir(target.parentDir, ".kander-export-backup-")
	if err != nil {
		return mapExportFSError(target.parentDir, err)
	}
	defer func() { _ = backup.Close() }()
	existingEntries, err := fs.ListDirectoryWithLinks(target.anchor, target.absOut)
	if err != nil {
		return mapExportFSError(target.absOut, err)
	}
	var backedUp []string
	rollback := func(installed []string) {
		for _, name := range installed {
			_ = removeExportEntryNoFollow(target.anchor, filepath.Join(target.absOut, name))
		}
		for _, name := range backedUp {
			_ = fs.Rename(target.anchor, filepath.Join(backup.Path, name), filepath.Join(target.absOut, name))
		}
	}
	for _, entry := range existingEntries {
		if !isRecognizedExportEntry(entry.Name) {
			continue
		}
		if err := fs.Rename(target.anchor, filepath.Join(target.absOut, entry.Name), filepath.Join(backup.Path, entry.Name)); err != nil {
			rollback(nil)
			return err
		}
		backedUp = append(backedUp, entry.Name)
	}
	var installed []string
	for _, entry := range stageEntries {
		if err := fs.Rename(target.anchor, filepath.Join(stage.Path, entry.Name), filepath.Join(target.absOut, entry.Name)); err != nil {
			rollback(installed)
			return err
		}
		installed = append(installed, entry.Name)
	}
	return nil
}

func removeExportEntryNoFollow(anchor, target string) error {
	entries, err := fs.ListDirectoryWithLinks(anchor, target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		_, remErr := fs.RemoveRegularFileIfExists(anchor, target)
		return remErr
	}
	for _, entry := range entries {
		child := filepath.Join(target, entry.Name)
		if entry.Kind == fs.KindDirectory {
			if err := removeExportEntryNoFollow(anchor, child); err != nil {
				return err
			}
			continue
		}
		if _, err := fs.RemoveNonDirectoryIfExists(anchor, child); err != nil {
			return err
		}
	}
	_, err = fs.RemoveEmptyDirectoryIfExists(anchor, target)
	return err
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
