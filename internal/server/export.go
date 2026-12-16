package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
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
	anchor        string
	parts         []string
	absData       string
	resolvedData  string
	dataInfo      os.FileInfo
	dataAncestors []os.FileInfo
	overwrite     bool
	existed       bool
	outRoot       *os.Root
	outInfo       os.FileInfo
	existingDepth int
	existingRoot  *os.Root
	existingInfo  os.FileInfo
}

func (t *exportTarget) close() {
	if t.outRoot != nil {
		_ = t.outRoot.Close()
		t.outRoot = nil
	}
	if t.existingRoot != nil {
		_ = t.existingRoot.Close()
		t.existingRoot = nil
	}
}

type existingExportPlan struct {
	files         map[string]bool
	dirs          map[string]bool
	verifiedFiles map[string]bool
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
	absData, resolvedData, dataInfo, dataAncestors, err := resolveSourceDataDir(dir)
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
	target, err := prepareExportTarget(opts.Out, absData, resolvedData, dataInfo, dataAncestors, opts.Overwrite)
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

func resolveSourceDataDir(dir string) (string, string, os.FileInfo, []os.FileInfo, error) {
	absData, err := filepath.Abs(dir)
	if err != nil {
		return "", "", nil, nil, err
	}
	resolved, err := filepath.EvalSymlinks(absData)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", nil, nil, &api.Error{Code: api.CodeNotFound, Message: config.Text("server.export_data_missing", dir)}
		}
		return "", "", nil, nil, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_data_missing", dir)}
	}
	info, err := os.Stat(resolved)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", "", nil, nil, &api.Error{Code: api.CodeNotFound, Message: config.Text("server.export_data_missing", dir)}
		}
		return "", "", nil, nil, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_data_missing", dir)}
	}
	if !info.IsDir() {
		return "", "", nil, nil, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_data_missing", dir)}
	}
	anchor, parts := pathComponents(resolved)
	var ancestors []os.FileInfo
	cur := anchor
	if fi, err := os.Stat(cur); err == nil {
		ancestors = append(ancestors, fi)
	}
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		if fi, err := os.Stat(cur); err == nil {
			ancestors = append(ancestors, fi)
		}
	}
	return absData, resolved, info, ancestors, nil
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

func matchesAnyFileInfo(info os.FileInfo, list []os.FileInfo) bool {
	for _, other := range list {
		if os.SameFile(info, other) {
			return true
		}
	}
	return false
}

func openNoFollowStep(cur *os.Root, curPath, part string) (*os.Root, os.FileInfo, error) {
	nextPath := filepath.Join(curPath, part)
	info, err := cur.Lstat(part)
	if err != nil {
		return nil, nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || fs.IsReparsePoint(nextPath) {
		return nil, nil, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", nextPath)}
	}
	if !info.IsDir() {
		return nil, nil, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_dir", nextPath)}
	}
	next, err := cur.OpenRoot(part)
	if err != nil {
		return nil, nil, mapExportFSError(nextPath, err)
	}
	nextInfo, err := next.Stat(".")
	if err != nil || !os.SameFile(info, nextInfo) {
		_ = next.Close()
		return nil, nil, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", nextPath)}
	}
	return next, nextInfo, nil
}

func prepareExportTarget(outDir, absData, resolvedData string, dataInfo os.FileInfo, dataAncestors []os.FileInfo, overwrite bool) (exportTarget, error) {
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return exportTarget{}, err
	}
	anchor, parts := pathComponents(absOut)
	if len(parts) == 0 || pathsOverlap(resolvedData, absOut) || pathsOverlap(absData, absOut) {
		return exportTarget{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_overlap", absOut, resolvedData)}
	}
	cur, err := os.OpenRoot(anchor)
	if err != nil {
		return exportTarget{}, err
	}
	curInfo, err := cur.Stat(".")
	if err != nil {
		_ = cur.Close()
		return exportTarget{}, err
	}
	curPath := anchor
	depth := 0
	for i, part := range parts {
		isLeaf := i == len(parts)-1
		next, nextInfo, err := openNoFollowStep(cur, curPath, part)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				break
			}
			_ = cur.Close()
			return exportTarget{}, err
		}
		if os.SameFile(nextInfo, dataInfo) || (isLeaf && matchesAnyFileInfo(nextInfo, dataAncestors)) {
			_ = next.Close()
			_ = cur.Close()
			return exportTarget{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_overlap", absOut, resolvedData)}
		}
		_ = cur.Close()
		cur, curInfo, curPath, depth = next, nextInfo, filepath.Join(curPath, part), i+1
	}
	target := exportTarget{
		absOut:        absOut,
		anchor:        anchor,
		parts:         parts,
		absData:       absData,
		resolvedData:  resolvedData,
		dataInfo:      dataInfo,
		dataAncestors: dataAncestors,
		overwrite:     overwrite,
	}
	if depth == len(parts) {
		target.existed = true
		target.outRoot = cur
		target.outInfo = curInfo
		if _, err := inspectExistingExportRoot(target.outRoot, target.absOut, target.overwrite); err != nil {
			target.close()
			return exportTarget{}, err
		}
	} else {
		target.existingDepth = depth
		target.existingRoot = cur
		target.existingInfo = curInfo
	}
	return target, nil
}

func verifyTargetPathIntact(target *exportTarget) error {
	checkDepth := target.existingDepth
	expectedInfo := target.existingInfo
	if target.existed {
		checkDepth = len(target.parts)
		expectedInfo = target.outInfo
	}
	cur, err := os.OpenRoot(target.anchor)
	if err != nil {
		return err
	}
	defer func() { _ = cur.Close() }()
	curInfo, err := cur.Stat(".")
	if err != nil {
		return err
	}
	curPath := target.anchor
	for i := 0; i < checkDepth; i++ {
		part := target.parts[i]
		next, nextInfo, err := openNoFollowStep(cur, curPath, part)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", filepath.Join(curPath, part))}
			}
			return err
		}
		if os.SameFile(nextInfo, target.dataInfo) || (target.existed && i == len(target.parts)-1 && matchesAnyFileInfo(nextInfo, target.dataAncestors)) {
			_ = next.Close()
			return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_overlap", target.absOut, target.resolvedData)}
		}
		_ = cur.Close()
		cur, curInfo, curPath = next, nextInfo, filepath.Join(curPath, part)
	}
	if !os.SameFile(curInfo, expectedInfo) {
		return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", curPath)}
	}
	return nil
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

func validExportManifestPath(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") {
		return false
	}
	if path.Clean(rel) != rel || rel == "." || strings.HasPrefix(rel, "../") {
		return false
	}
	top, rest, hasSlash := strings.Cut(rel, "/")
	if !hasSlash || rest == "" {
		return false
	}
	return top == ".kander" || top == "meta" || slices.Contains(board.States, top)
}

func computeManifestDigest(files map[string]string) string {
	var taskFiles, sharedFiles, metaFiles []string
	for rel := range files {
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
	for _, list := range [][]string{taskFiles, sharedFiles, metaFiles} {
		for _, rel := range list {
			fmt.Fprintf(h, "%s\x00%s\n", rel, files[rel])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func walkRootTreeNoFollow(cur *os.Root, absCur, relPrefix string, files, dirs map[string]bool) error {
	f, err := cur.Open(".")
	if err != nil {
		return err
	}
	entries, readErr := f.ReadDir(-1)
	_ = f.Close()
	if readErr != nil {
		return readErr
	}
	for _, entry := range entries {
		name := entry.Name()
		rel := name
		if relPrefix != "" {
			rel = relPrefix + "/" + name
		}
		absChild := filepath.Join(absCur, name)
		info, err := cur.Lstat(name)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || fs.IsReparsePoint(absChild) {
			return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", absChild)}
		}
		if info.IsDir() {
			sub, subInfo, err := openNoFollowStep(cur, absCur, name)
			if err != nil {
				return err
			}
			_ = subInfo
			dirs[rel] = true
			walkErr := walkRootTreeNoFollow(sub, absChild, rel, files, dirs)
			_ = sub.Close()
			if walkErr != nil {
				return walkErr
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", absChild)}
		}
		files[rel] = true
	}
	return nil
}

func inspectExistingExportRoot(outRoot *os.Root, absOut string, overwrite bool) (existingExportPlan, error) {
	plan := existingExportPlan{
		files:         map[string]bool{},
		dirs:          map[string]bool{},
		verifiedFiles: map[string]bool{},
	}
	if err := walkRootTreeNoFollow(outRoot, absOut, "", plan.files, plan.dirs); err != nil {
		return existingExportPlan{}, err
	}
	if len(plan.files) == 0 && len(plan.dirs) == 0 {
		return plan, nil
	}
	if !overwrite {
		return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_empty", absOut)}
	}
	manifestVerified := false
	if plan.dirs["export-manifest.json"] {
		return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_dir", filepath.Join(absOut, "export-manifest.json"))}
	}
	if plan.files["export-manifest.json"] {
		raw, err := outRoot.ReadFile("export-manifest.json")
		if err != nil {
			return existingExportPlan{}, err
		}
		var prev board.ExportManifest
		if err := json.Unmarshal(raw, &prev); err != nil || prev.SchemaVersion != board.ExportManifestSchemaVersion || len(prev.Files) != prev.FileCount {
			return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: export-manifest.json is invalid or unverified", absOut)}
		}
		for rel, hash := range prev.Files {
			if !validExportManifestPath(rel) || len(hash) != 64 {
				return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: export-manifest.json contains invalid entry %q", absOut, rel)}
			}
			if _, err := hex.DecodeString(hash); err != nil || hash != strings.ToLower(hash) {
				return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: export-manifest.json contains invalid digest for %q", absOut, rel)}
			}
		}
		if computeManifestDigest(prev.Files) != prev.Digest {
			return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: export-manifest.json digest mismatch", absOut)}
		}
		for rel, expectedHash := range prev.Files {
			if !plan.files[rel] {
				continue
			}
			data, err := outRoot.ReadFile(filepath.FromSlash(rel))
			if err != nil {
				return existingExportPlan{}, err
			}
			sum := sha256.Sum256(data)
			if hex.EncodeToString(sum[:]) == expectedHash {
				plan.verifiedFiles[rel] = true
			}
		}
		plan.verifiedFiles["export-manifest.json"] = true
		manifestVerified = true
	}
	verifiedDirs := map[string]bool{}
	if manifestVerified {
		for _, st := range board.States {
			verifiedDirs[st] = true
		}
	}
	for rel := range plan.verifiedFiles {
		for dir := path.Dir(rel); dir != "." && dir != "/"; dir = path.Dir(dir) {
			verifiedDirs[dir] = true
		}
	}
	for rel := range plan.files {
		top, _, _ := strings.Cut(rel, "/")
		if isRecognizedExportEntry(top) && !plan.verifiedFiles[rel] {
			return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: unverified file %q inside export path", absOut, rel)}
		}
	}
	for rel := range plan.dirs {
		top, _, _ := strings.Cut(rel, "/")
		if isRecognizedExportEntry(top) && !verifiedDirs[rel] {
			return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: unverified directory %q inside export path", absOut, rel)}
		}
	}
	return plan, nil
}

func randomExportToken() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func snapshotAllFiles(snap board.BoardExportSnapshot) ([]board.ExportFile, error) {
	total := len(snap.TaskFiles) + len(snap.SharedFiles) + len(snap.MetaFiles) + 1
	files := make([]board.ExportFile, 0, total)
	files = append(files, snap.TaskFiles...)
	files = append(files, snap.SharedFiles...)
	files = append(files, snap.MetaFiles...)
	manifestBytes, err := json.MarshalIndent(snap.Manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	files = append(files, board.ExportFile{Path: "export-manifest.json", Content: append(manifestBytes, '\n')})
	return files, nil
}

func writeFilesIntoRoot(root *os.Root, includeStateDirs bool, files []board.ExportFile) error {
	if includeStateDirs {
		for _, st := range board.States {
			if err := root.Mkdir(st, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
		}
	}
	for _, f := range files {
		relOS := filepath.FromSlash(f.Path)
		if dir := path.Dir(f.Path); dir != "." {
			if err := root.MkdirAll(filepath.FromSlash(dir), 0o700); err != nil {
				return err
			}
		}
		if err := root.WriteFile(relOS, f.Content, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func mkdirAllTrackInRoot(root *os.Root, relDir string, created *[]string, seen map[string]bool) error {
	if relDir == "" || relDir == "." {
		return nil
	}
	parts := strings.Split(relDir, "/")
	cur := ""
	for _, part := range parts {
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		if seen[cur] {
			continue
		}
		if err := root.Mkdir(filepath.FromSlash(cur), 0o700); err != nil {
			if errors.Is(err, os.ErrExist) {
				seen[cur] = true
				continue
			}
			return err
		}
		seen[cur] = true
		*created = append(*created, cur)
	}
	return nil
}

func publishExportSnapshot(target *exportTarget, snap board.BoardExportSnapshot) error {
	if err := verifyTargetPathIntact(target); err != nil {
		return err
	}
	files, err := snapshotAllFiles(snap)
	if err != nil {
		return err
	}
	if !target.existed {
		return publishNewExportTarget(target, files)
	}
	return publishExistingExportTarget(target, files)
}

func publishNewExportTarget(target *exportTarget, files []board.ExportFile) error {
	missing := target.parts[target.existingDepth:]
	cur := target.existingRoot
	curPath := target.anchor
	for i := 0; i < target.existingDepth; i++ {
		curPath = filepath.Join(curPath, target.parts[i])
	}
	type openedDir struct {
		parent  *os.Root
		name    string
		root    *os.Root
		created bool
	}
	var createdParents []openedDir
	cleanupCreatedParents := func() {
		for i := len(createdParents) - 1; i >= 0; i-- {
			_ = createdParents[i].root.Close()
			if createdParents[i].created {
				_ = createdParents[i].parent.Remove(createdParents[i].name)
			}
		}
	}
	for i := 0; i < len(missing)-1; i++ {
		part := missing[i]
		created := true
		if err := cur.Mkdir(part, 0o755); err != nil {
			if !errors.Is(err, os.ErrExist) {
				cleanupCreatedParents()
				return err
			}
			created = false
		}
		next, _, err := openNoFollowStep(cur, curPath, part)
		if err != nil {
			cleanupCreatedParents()
			return err
		}
		createdParents = append(createdParents, openedDir{parent: cur, name: part, root: next, created: created})
		cur = next
		curPath = filepath.Join(curPath, part)
	}
	defer func() {
		for i := len(createdParents) - 1; i >= 0; i-- {
			_ = createdParents[i].root.Close()
		}
	}()
	parentRoot := cur
	leafName := missing[len(missing)-1]
	tok, err := randomExportToken()
	if err != nil {
		cleanupCreatedParents()
		return err
	}
	stageName := ".kander-export-stage-" + tok
	if err := parentRoot.Mkdir(stageName, 0o700); err != nil {
		cleanupCreatedParents()
		return err
	}
	stageRoot, err := parentRoot.OpenRoot(stageName)
	if err != nil {
		_ = parentRoot.RemoveAll(stageName)
		cleanupCreatedParents()
		return err
	}
	writeErr := writeFilesIntoRoot(stageRoot, true, files)
	_ = stageRoot.Close()
	if writeErr != nil {
		_ = parentRoot.RemoveAll(stageName)
		cleanupCreatedParents()
		return writeErr
	}
	if err := parentRoot.Mkdir(leafName, 0o700); err != nil {
		_ = parentRoot.RemoveAll(stageName)
		cleanupCreatedParents()
		if errors.Is(err, os.ErrExist) {
			return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_empty", target.absOut)}
		}
		return mapExportFSError(target.absOut, err)
	}
	stageF, err := parentRoot.Open(stageName)
	if err != nil {
		_ = parentRoot.RemoveAll(leafName)
		_ = parentRoot.RemoveAll(stageName)
		cleanupCreatedParents()
		return err
	}
	stageEntries, readErr := stageF.ReadDir(-1)
	_ = stageF.Close()
	if readErr != nil {
		_ = parentRoot.RemoveAll(leafName)
		_ = parentRoot.RemoveAll(stageName)
		cleanupCreatedParents()
		return readErr
	}
	for _, entry := range stageEntries {
		src := filepath.Join(stageName, entry.Name())
		dst := filepath.Join(leafName, entry.Name())
		if err := parentRoot.Rename(src, dst); err != nil {
			_ = parentRoot.RemoveAll(leafName)
			_ = parentRoot.RemoveAll(stageName)
			cleanupCreatedParents()
			return err
		}
	}
	_ = parentRoot.RemoveAll(stageName)
	return nil
}

func publishExistingExportTarget(target *exportTarget, files []board.ExportFile) error {
	outRoot := target.outRoot
	plan, err := inspectExistingExportRoot(outRoot, target.absOut, target.overwrite)
	if err != nil {
		return err
	}
	tok, err := randomExportToken()
	if err != nil {
		return err
	}
	stageName := ".kander-export-stage-" + tok
	backupName := ".kander-export-backup-" + tok
	if err := outRoot.Mkdir(stageName, 0o700); err != nil {
		return err
	}
	defer func() { _ = outRoot.RemoveAll(stageName) }()
	stageRoot, err := outRoot.OpenRoot(stageName)
	if err != nil {
		return err
	}
	writeErr := writeFilesIntoRoot(stageRoot, false, files)
	_ = stageRoot.Close()
	if writeErr != nil {
		return writeErr
	}
	if err := outRoot.Mkdir(backupName, 0o700); err != nil {
		return err
	}
	defer func() { _ = outRoot.RemoveAll(backupName) }()
	backupRoot, err := outRoot.OpenRoot(backupName)
	if err != nil {
		return err
	}
	var verifiedList []string
	for rel := range plan.verifiedFiles {
		verifiedList = append(verifiedList, rel)
	}
	slices.Sort(verifiedList)
	var backedUp []string
	var installed []string
	var createdDirs []string
	dirSeen := map[string]bool{}
	for d := range plan.dirs {
		dirSeen[d] = true
	}
	rollback := func() {
		for _, rel := range installed {
			_ = outRoot.Remove(filepath.FromSlash(rel))
		}
		for i := len(createdDirs) - 1; i >= 0; i-- {
			_ = outRoot.Remove(filepath.FromSlash(createdDirs[i]))
		}
		for _, rel := range backedUp {
			if dir := path.Dir(rel); dir != "." {
				_ = outRoot.MkdirAll(filepath.FromSlash(dir), 0o700)
			}
			_ = outRoot.Rename(filepath.Join(backupName, filepath.FromSlash(rel)), filepath.FromSlash(rel))
		}
	}
	for _, rel := range verifiedList {
		if dir := path.Dir(rel); dir != "." {
			if err := backupRoot.MkdirAll(filepath.FromSlash(dir), 0o700); err != nil {
				_ = backupRoot.Close()
				rollback()
				return err
			}
		}
		if err := outRoot.Rename(filepath.FromSlash(rel), filepath.Join(backupName, filepath.FromSlash(rel))); err != nil {
			_ = backupRoot.Close()
			rollback()
			return err
		}
		backedUp = append(backedUp, rel)
	}
	_ = backupRoot.Close()

	for _, st := range board.States {
		if err := mkdirAllTrackInRoot(outRoot, st, &createdDirs, dirSeen); err != nil {
			rollback()
			return err
		}
	}
	newFileSet := make(map[string]bool, len(files))
	for _, f := range files {
		newFileSet[f.Path] = true
		if err := mkdirAllTrackInRoot(outRoot, path.Dir(f.Path), &createdDirs, dirSeen); err != nil {
			rollback()
			return err
		}
		src := filepath.Join(stageName, filepath.FromSlash(f.Path))
		dst := filepath.FromSlash(f.Path)
		if err := outRoot.Rename(src, dst); err != nil {
			rollback()
			return err
		}
		installed = append(installed, f.Path)
	}
	for _, rel := range backedUp {
		if newFileSet[rel] {
			continue
		}
		for dir := path.Dir(rel); dir != "." && dir != "/"; dir = path.Dir(dir) {
			if slices.Contains(board.States, dir) {
				break
			}
			if err := outRoot.Remove(filepath.FromSlash(dir)); err != nil {
				break
			}
		}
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
