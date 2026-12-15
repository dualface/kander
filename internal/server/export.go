package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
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
	info, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ExportResult{}, &api.Error{Code: api.CodeNotFound, Message: config.Text("server.export_data_missing", dir)}
		}
		return ExportResult{}, err
	}
	if !info.IsDir() || fs.IsReparsePoint(dir) {
		return ExportResult{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_data_missing", dir)}
	}
	projects, err := readRegistry(dir)
	if err != nil {
		return ExportResult{}, err
	}
	var target api.Project
	found := false
	for _, p := range projects {
		if p.Name == opts.Project {
			target = p
			found = true
			break
		}
	}
	if !found {
		return ExportResult{}, &api.Error{Code: api.CodeNotFound, Message: config.Text("server.export_project_not_found", opts.Project)}
	}
	absOut, err := validateExportOut(opts.Out, dir, opts.Overwrite)
	if err != nil {
		return ExportResult{}, err
	}
	dbPath := target.BoardPath
	if filepath.Base(dbPath) != board.ProjectStoreFilename {
		dbPath = filepath.Join(dbPath, board.ProjectStoreFilename)
	}
	dbInfo, err := os.Lstat(dbPath)
	if err != nil || !dbInfo.Mode().IsRegular() || fs.IsReparsePoint(dbPath) {
		return ExportResult{}, &api.Error{Code: api.CodeNotFound, Message: config.Text("server.export_store_missing", target.Name)}
	}
	snap, err := board.ExportSnapshotContext(ctx, dbPath, opts.States, opts.IncludeMeta)
	if err != nil {
		return ExportResult{}, err
	}
	if err := board.WriteExportSnapshot(absOut, snap); err != nil {
		return ExportResult{}, err
	}
	return ExportResult{
		Project:     target,
		Out:         absOut,
		States:      snap.Manifest.States,
		IncludeMeta: snap.Manifest.IncludeMeta,
		TaskCount:   snap.Manifest.TaskCount,
		FileCount:   snap.Manifest.FileCount,
		Digest:      snap.Manifest.Digest,
		Manifest:    filepath.Join(absOut, "export-manifest.json"),
		GeneratedAt: snap.Manifest.GeneratedAt,
	}, nil
}

func validateExportOut(outDir, dataRoot string, overwrite bool) (string, error) {
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return "", err
	}
	if err := checkNoSymlinkComponents(absOut); err != nil {
		return "", err
	}
	canonData, err := canonicalPath(dataRoot)
	if err != nil {
		return "", err
	}
	canonOut, err := canonicalPath(absOut)
	if err != nil {
		return "", err
	}
	if pathsOverlap(canonData, canonOut) {
		return "", &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_overlap", absOut, dataRoot)}
	}
	info, err := os.Lstat(absOut)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return absOut, nil
		}
		return "", err
	}
	if fs.IsReparsePoint(absOut) {
		return "", &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", absOut)}
	}
	if !info.IsDir() {
		return "", &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_dir", absOut)}
	}
	entries, err := fs.ListDirectoryWithLinks(absOut, absOut)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.Kind == fs.KindLink {
			return "", &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", filepath.Join(absOut, entry.Name))}
		}
	}
	if len(entries) > 0 && !overwrite {
		return "", &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_empty", absOut)}
	}
	return absOut, nil
}

func checkNoSymlinkComponents(absPath string) error {
	clean := filepath.Clean(absPath)
	vol := filepath.VolumeName(clean)
	rest := strings.TrimPrefix(clean, vol)
	parts := strings.Split(strings.TrimLeft(rest, `/\`), string(os.PathSeparator))
	cur := vol + string(os.PathSeparator)
	for i, part := range parts {
		if part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		isLeaf := i == len(parts)-1
		if _, err := os.Lstat(cur); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if fs.IsReparsePoint(cur) {
			if runtime.GOOS == "darwin" && !isLeaf && (cur == "/var" || cur == "/tmp" || cur == "/etc") {
				continue
			}
			return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", cur)}
		}
	}
	return nil
}

func canonicalPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	cur := filepath.Clean(abs)
	var tail []string
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			slices.Reverse(tail)
			return filepath.Clean(filepath.Join(append([]string{resolved}, tail...)...)), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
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
