package migrate

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
)

const maxScanDepth = 2

var skippedScanDirs = map[string]struct{}{
	".git":         {},
	".kander":      {},
	"kanban":       {},
	"node_modules": {},
	"vendor":       {},
	"worktrees":    {},
	"dist":         {},
	"build":        {},
	"target":       {},
}

type ScanIssue struct {
	Path string
	Err  error
}

type Candidate struct {
	Root               string
	BoardDir           string
	SuggestedName      string
	RemoteURL          string
	SafeOrigin         bool
	UnsafeOrigin       bool
	AlreadyBound       bool
	BoundProject       string
	HasLegacyInstall   bool
	LegacyTerminals    []string
	LegacyTerminalsErr error
}

func SanitizeProjectName(base string) string {
	var b strings.Builder
	for i := range len(base) {
		c := base[i]
		switch {
		case (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-':
			b.WriteByte(c)
		default:
			b.WriteByte('-')
		}
	}
	name := strings.Trim(b.String(), "-_")
	for strings.Contains(name, "--") {
		name = strings.ReplaceAll(name, "--", "-")
	}
	if name == "" || !((name[0] >= 'A' && name[0] <= 'Z') || (name[0] >= 'a' && name[0] <= 'z')) {
		name = "p-" + name
		name = strings.TrimRight(name, "-")
	}
	if len(name) > 128 {
		name = name[:128]
	}
	if !api.ValidProjectName(name) {
		return "project"
	}
	return name
}

func expandDir(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("empty path")
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", errors.New("cannot resolve home directory")
		}
		if trimmed == "~" {
			trimmed = home
		} else {
			trimmed = filepath.Join(home, trimmed[2:])
		}
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", err
	}
	if strings.EqualFold(filepath.Base(abs), "kanban") {
		if realParent, perr := filepath.EvalSymlinks(filepath.Dir(abs)); perr == nil {
			cand := filepath.Join(realParent, filepath.Base(abs))
			if linfo, lerr := os.Lstat(cand); lerr == nil && (linfo.Mode()&os.ModeSymlink != 0 || kfs.IsReparsePoint(cand)) {
				return "", errors.New("kanban directory is a symlink or reparse point")
			}
		}
	}
	realAbs, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	realAbs, err = filepath.Abs(realAbs)
	if err != nil {
		return "", err
	}
	if !rawPathSafe(realAbs) {
		return "", errors.New("path contains a symlink or reparse point")
	}
	info, err := os.Lstat(realAbs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || kfs.IsReparsePoint(realAbs) {
		return "", errors.New("not a regular directory")
	}
	return realAbs, nil
}

func InspectExplicitProjectDir(ctx context.Context, dir string) (Candidate, bool, error) {
	return inspectProjectDir(ctx, dir, false, true)
}

func InspectAutoCWDProjectDir(ctx context.Context, dir string) (Candidate, bool, error) {
	return inspectProjectDir(ctx, dir, true, false)
}

func InspectProjectDir(ctx context.Context, dir string) (Candidate, bool, error) {
	return inspectProjectDir(ctx, dir, true, true)
}

func inspectProjectDir(ctx context.Context, dir string, allowClimb, allowDirectBoard bool) (Candidate, bool, error) {
	abs, err := expandDir(dir)
	if err != nil {
		return Candidate{}, false, err
	}
	root := abs
	boardDir := ""
	switch {
	case install.IsV1BoardDir(filepath.Join(abs, "kanban")):
		boardDir = filepath.Join(abs, "kanban")
		root = abs
	case allowDirectBoard && install.IsV1BoardDir(abs):
		boardDir = abs
		root = filepath.Dir(abs)
	case allowClimb:
		if mainRoot, mainErr := safeMainWorktree(abs); mainErr == nil && mainRoot != "" {
			root = mainRoot
		}
		candidateBoard := filepath.Join(root, "kanban")
		if install.IsV1BoardDir(candidateBoard) {
			boardDir = candidateBoard
		}
	}
	if boardDir == "" {
		return Candidate{}, false, nil
	}
	return buildCandidate(ctx, root, boardDir), true, nil
}

func buildCandidate(ctx context.Context, root, boardDir string) Candidate {
	boundName := boundProjectName(root)
	suggested := boundName
	if suggested == "" {
		suggested = SanitizeProjectName(filepath.Base(root))
	}
	var originURL string
	var safeOrigin bool
	var unsafeOrigin bool
	if ctx == nil {
		ctx = context.Background()
	}
	hasGit := isGitDirNoFollow(root)
	if hasGit {
		remoteURL, rerr := remote.ResolveGitRemote(ctx, root)
		switch {
		case rerr == nil && remoteURL != "" && api.SafeGitRemote(remoteURL):
			originURL = remoteURL
			safeOrigin = true
		case errors.Is(rerr, remote.ErrUnsafeOrigin) || (rerr == nil && remoteURL != "" && !api.SafeGitRemote(remoteURL)):
			unsafeOrigin = true
		}
	}
	hasLegacy := false
	if hasGit || !hasAnyGitEntry(root) {
		hasLegacy = install.InspectLegacyProjectInstall(root).Found()
	}
	legacyTerminals, legacyTerminalsErr := findLegacyTerminals(root)
	return Candidate{
		Root:               root,
		BoardDir:           boardDir,
		SuggestedName:      suggested,
		RemoteURL:          originURL,
		SafeOrigin:         safeOrigin,
		UnsafeOrigin:       unsafeOrigin,
		AlreadyBound:       boundName != "",
		BoundProject:       boundName,
		HasLegacyInstall:   hasLegacy,
		LegacyTerminals:    legacyTerminals,
		LegacyTerminalsErr: legacyTerminalsErr,
	}
}

func ScanParentDir(ctx context.Context, parent string) ([]Candidate, error) {
	candidates, _, err := ScanParentDirWithIssues(ctx, parent)
	return candidates, err
}

func ScanParentDirWithIssues(ctx context.Context, parent string) ([]Candidate, []ScanIssue, error) {
	abs, err := expandDir(parent)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]struct{}{}
	var out []Candidate
	var issues []ScanIssue
	addCand := func(cand Candidate) {
		key := filepath.Clean(cand.Root)
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if _, exists := seen[key]; !exists {
			seen[key] = struct{}{}
			out = append(out, cand)
		}
	}
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if !rawPathSafe(dir) {
			return
		}
		directBoard := filepath.Join(dir, "kanban")
		if install.IsV1BoardDir(directBoard) {
			addCand(buildCandidate(ctx, dir, directBoard))
		} else if depth == 0 && isKanbanDirName(dir) && install.IsV1BoardDir(dir) {
			addCand(buildCandidate(ctx, filepath.Dir(dir), dir))
			return
		}
		if depth >= maxScanDepth {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			issues = append(issues, ScanIssue{Path: dir, Err: err})
			return
		}
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			if _, skip := skippedScanDirs[name]; skip {
				continue
			}
			if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			child := filepath.Join(dir, name)
			if kfs.IsReparsePoint(child) {
				continue
			}
			walk(child, depth+1)
		}
	}
	walk(abs, 0)
	slices.SortFunc(out, func(a, b Candidate) int {
		if a.AlreadyBound != b.AlreadyBound {
			if !a.AlreadyBound {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Root, b.Root)
	})
	slices.SortFunc(issues, func(a, b ScanIssue) int {
		return cmp.Compare(a.Path, b.Path)
	})
	return out, issues, nil
}

func boundProjectName(root string) string {
	return boundProjectNameAt(filepath.Join(root, config.OverlayFilename))
}

func boundProjectID(root string) string {
	return boundOverlayStringAt(filepath.Join(root, config.OverlayFilename), "project", "id")
}

func boundProjectNameAt(overlayPath string) string {
	return boundOverlayStringAt(overlayPath, "project", "name")
}

func boundOverlayStringAt(overlayPath string, keys ...string) string {
	if !rawPathSafe(overlayPath) {
		return ""
	}
	info, err := os.Lstat(overlayPath)
	if err != nil || !info.Mode().IsRegular() || kfs.IsReparsePoint(overlayPath) {
		return ""
	}
	overlay, err := config.ReadOverlayFile(overlayPath)
	if err != nil {
		return ""
	}
	raw, ok := config.OverlayGet(overlay, keys...)
	if !ok {
		return ""
	}
	val, _ := raw.(string)
	return val
}

func collectV1BoardCards(boardDir string) (allIDs, activeIDs []string) {
	for _, state := range board.States {
		stateDir := filepath.Join(boardDir, state)
		if !rawPathSafe(stateDir) {
			continue
		}
		info, err := os.Lstat(stateDir)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || kfs.IsReparsePoint(stateDir) {
			continue
		}
		entries, err := os.ReadDir(stateDir)
		if err != nil {
			continue
		}
		isActive := state == "working" || state == "review"
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			entryPath := filepath.Join(stateDir, entry.Name())
			einfo, eerr := os.Lstat(entryPath)
			if eerr != nil || einfo.Mode()&os.ModeSymlink != 0 || kfs.IsReparsePoint(entryPath) {
				continue
			}
			var cardID string
			if einfo.IsDir() {
				if !board.ValidTaskID(entry.Name()) {
					continue
				}
				specPath := filepath.Join(entryPath, "spec.md")
				sinfo, serr := os.Lstat(specPath)
				if serr == nil && sinfo.Mode().IsRegular() && sinfo.Mode()&os.ModeSymlink == 0 && !kfs.IsReparsePoint(specPath) {
					cardID = entry.Name()
				}
			} else if einfo.Mode().IsRegular() {
				if id, ok := strings.CutSuffix(entry.Name(), ".md"); ok && board.ValidTaskID(id) {
					cardID = id
				}
			}
			if cardID == "" {
				continue
			}
			allIDs = append(allIDs, cardID)
			if isActive {
				activeIDs = append(activeIDs, cardID)
			}
		}
	}
	slices.Sort(allIDs)
	allIDs = slices.Compact(allIDs)
	slices.Sort(activeIDs)
	activeIDs = slices.Compact(activeIDs)
	return allIDs, activeIDs
}

func isKanbanDirName(dir string) bool {
	base := filepath.Base(dir)
	if base == "kanban" {
		return true
	}
	if !strings.EqualFold(base, "kanban") {
		return false
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 || kfs.IsReparsePoint(dir) {
		return false
	}
	canonPath := filepath.Join(filepath.Dir(dir), "kanban")
	canonInfo, err := os.Lstat(canonPath)
	if err != nil {
		return false
	}
	return os.SameFile(dirInfo, canonInfo)
}

func findLegacyTerminals(root string) ([]string, error) {
	if !rawPathSafe(root) {
		return nil, nil
	}
	dir := root
	for _, part := range []string{config.LegacyProjectInstallDirname, "share", "terminals"} {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, nil
			}
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || kfs.IsReparsePoint(dir) || !info.IsDir() {
			return nil, nil
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if !kfs.IsReparsePoint(path) {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out, nil
}

func safeMainWorktree(dir string) (string, error) {
	if !isGitDirNoFollow(dir) {
		return "", nil
	}
	mainRoot, err := config.MainWorktree(dir)
	if err != nil || mainRoot == "" {
		return "", err
	}
	if resolved, rerr := filepath.EvalSymlinks(mainRoot); rerr == nil {
		mainRoot = resolved
	}
	if !rawPathSafe(mainRoot) {
		return "", nil
	}
	return mainRoot, nil
}

func hasAnyGitEntry(dir string) bool {
	cur := dir
	for {
		dotGit := filepath.Join(cur, ".git")
		if _, err := os.Lstat(dotGit); err == nil {
			return true
		} else if !os.IsNotExist(err) {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

func isGitDirNoFollow(dir string) bool {
	cur := dir
	for {
		dotGit := filepath.Join(cur, ".git")
		info, err := os.Lstat(dotGit)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 || kfs.IsReparsePoint(dotGit) {
				return false
			}
			if info.IsDir() {
				return gitMetaSafe(dotGit)
			}
			if info.Mode().IsRegular() {
				return gitFileTargetSafe(cur, dotGit)
			}
			return false
		}
		if !os.IsNotExist(err) {
			return false
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

func gitMetaSafe(gitDir string) bool {
	for _, name := range []string{"HEAD", "config", "commondir"} {
		if !rawPathSafe(filepath.Join(gitDir, name)) {
			return false
		}
	}
	return true
}

func gitFileTargetSafe(repoDir, dotGit string) bool {
	anchor, err := volumeAnchor(dotGit)
	if err != nil {
		return false
	}
	data, found, err := kfs.ReadRegularFileIfExists(anchor, dotGit)
	if err != nil || !found {
		return false
	}
	line := strings.TrimSpace(string(data))
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = strings.TrimSpace(line[:nl])
	}
	const prefix = "gitdir:"
	if !strings.HasPrefix(strings.ToLower(line), prefix) {
		return false
	}
	rawTarget := strings.TrimSpace(line[len(prefix):])
	if rawTarget == "" {
		return false
	}
	target := rawTarget
	if !filepath.IsAbs(target) {
		target = filepath.Join(repoDir, target)
	}
	if !rawPathSafe(target) {
		return false
	}
	info, err := os.Lstat(target)
	if err != nil || !info.IsDir() || kfs.IsReparsePoint(target) {
		return false
	}
	if !gitMetaSafe(target) {
		return false
	}
	commonPath := filepath.Join(target, "commondir")
	if commonData, commonFound, cerr := kfs.ReadRegularFileIfExists(anchor, commonPath); cerr == nil && commonFound {
		rawCommon := strings.TrimSpace(string(commonData))
		if rawCommon == "" {
			return false
		}
		commonDir := rawCommon
		if !filepath.IsAbs(commonDir) {
			commonDir = filepath.Join(target, commonDir)
		}
		if !rawPathSafe(commonDir) {
			return false
		}
		cinfo, serr := os.Lstat(commonDir)
		if serr != nil || !cinfo.IsDir() || kfs.IsReparsePoint(commonDir) {
			return false
		}
		return gitMetaSafe(commonDir)
	}
	return true
}

func rawPathSafe(raw string) bool {
	if raw == "" {
		return false
	}
	raw = filepath.FromSlash(raw)
	var current string
	var rest string
	if filepath.IsAbs(raw) {
		anchor, err := volumeAnchor(raw)
		if err != nil {
			return false
		}
		current = anchor
		rest = strings.TrimPrefix(raw, anchor)
	} else {
		wd, err := os.Getwd()
		if err != nil || !rawPathSafe(wd) {
			return false
		}
		current = wd
		rest = raw
	}
	missing := false
	for part := range strings.SplitSeq(filepath.ToSlash(rest), "/") {
		switch part {
		case "", ".":
			continue
		case "..":
			if missing {
				return false
			}
			current = filepath.Dir(current)
		default:
			current = filepath.Join(current, part)
			if missing {
				continue
			}
			info, err := os.Lstat(current)
			if err != nil {
				if os.IsNotExist(err) {
					missing = true
					continue
				}
				return false
			}
			if info.Mode()&os.ModeSymlink != 0 || kfs.IsReparsePoint(current) {
				return false
			}
		}
	}
	return true
}

func volumeAnchor(abs string) (string, error) {
	if runtime.GOOS == "windows" {
		vol := filepath.VolumeName(abs)
		if vol == "" {
			return "", errors.New("invalid path")
		}
		return vol + `\`, nil
	}
	return string(os.PathSeparator), nil
}
