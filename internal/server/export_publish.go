package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

func isRecognizedExportEntry(name string) bool {
	lower := strings.ToLower(name)
	if lower == "export-manifest.json" || lower == "meta" || lower == ".kander" || lower == exportTxnFile {
		return true
	}
	return slices.Contains(board.States, lower)
}

func isExportTempDirName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasPrefix(lower, ".kander-export-stage-") || strings.HasPrefix(lower, ".kander-export-backup-")
}

func isExportTxnTempName(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), exportTxnTempPrefix)
}

func verifyExportTxnTempFile(outDir *fs.PinnedDir, name, absOut string, prevManifest *board.ExportManifest, allowedManifestDigests map[string]bool) (bool, error) {
	raw, err := outDir.ReadRegularFile(name)
	if err != nil {
		return false, mapPinnedStepError(filepath.Join(absOut, name), err)
	}
	suffix := strings.TrimPrefix(name, exportTxnTempPrefix)
	var txn exportPublishTxn
	if err := json.Unmarshal(raw, &txn); err != nil || txn.SchemaVersion != 1 {
		return false, nil
	}
	if txn.StageDir != ".kander-export-stage-"+suffix {
		return false, nil
	}
	if txn.BackupDir != "" && txn.BackupDir != ".kander-export-backup-"+suffix {
		return false, nil
	}
	if err := validateExportManifest(txn.NewManifest, absOut); err != nil {
		return false, nil
	}
	if txn.PrevManifest != nil {
		if err := validateExportManifest(*txn.PrevManifest, absOut); err != nil {
			return false, nil
		}
		if !allowedManifestDigests[txn.PrevManifest.Digest] {
			return false, nil
		}
	} else if prevManifest != nil {
		return false, nil
	}
	for rel, h := range txn.PrevFiles {
		if !validExportManifestPath(rel) || len(h) != 64 {
			return false, nil
		}
		if _, err := hex.DecodeString(h); err != nil || h != strings.ToLower(h) {
			return false, nil
		}
	}
	for _, st := range txn.StaleTemps {
		if !validExportTempName(st, ".kander-export-stage-") && !validExportTempName(st, ".kander-export-backup-") {
			return false, nil
		}
	}
	return true, nil
}

func validExportTempName(name, prefix string) bool {
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	suffix := strings.TrimPrefix(name, prefix)
	if len(suffix) != 16 || suffix != strings.ToLower(suffix) {
		return false
	}
	_, err := hex.DecodeString(suffix)
	return err == nil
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

func validateExportManifest(m board.ExportManifest, absOut string) error {
	if m.SchemaVersion != board.ExportManifestSchemaVersion || len(m.Files) != m.FileCount {
		return &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: export-manifest.json is invalid or unverified", absOut)}
	}
	for rel, hash := range m.Files {
		if !validExportManifestPath(rel) || len(hash) != 64 {
			return &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: export-manifest.json contains invalid entry %q", absOut, rel)}
		}
		if _, err := hex.DecodeString(hash); err != nil || hash != strings.ToLower(hash) {
			return &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: export-manifest.json contains invalid digest for %q", absOut, rel)}
		}
	}
	if computeManifestDigest(m.Files) != m.Digest {
		return &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: export-manifest.json digest mismatch", absOut)}
	}
	return nil
}

func walkPinnedTreeNoFollow(cur *fs.PinnedDir, relPrefix string, plan *existingExportPlan) error {
	entries, err := cur.ListWithLinks()
	if err != nil {
		return mapPinnedStepError(cur.Path(), err)
	}
	for _, entry := range entries {
		rel := entry.Name
		if relPrefix != "" {
			rel = relPrefix + "/" + entry.Name
		}
		childPath := filepath.Join(cur.Path(), entry.Name)
		switch entry.Kind {
		case fs.KindLink:
			return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", childPath)}
		case fs.KindDirectory:
			sub, err := cur.OpenSubdir(entry.Name)
			if err != nil {
				return mapPinnedStepError(childPath, err)
			}
			plan.dirs[rel] = true
			plan.dirIDs[rel] = sub.Identity()
			walkErr := walkPinnedTreeNoFollow(sub, rel, plan)
			_ = sub.Close()
			if walkErr != nil {
				return walkErr
			}
		case fs.KindFile:
			plan.files[rel] = true
		default:
			return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", childPath)}
		}
	}
	return nil
}

func readFileInPinnedSession(sess *pinnedTreeSession, rel string) ([]byte, error) {
	dir, base := path.Dir(rel), path.Base(rel)
	if dir == "." {
		dir = ""
	}
	parent, owned, err := sess.openFreshDir(dir)
	if err != nil {
		return nil, err
	}
	if owned {
		defer func() { _ = parent.Close() }()
	}
	return parent.ReadRegularFile(base)
}

func pathInsideAnyDir(rel string, dirs map[string]bool) bool {
	if len(dirs) == 0 {
		return false
	}
	top, _, _ := strings.Cut(rel, "/")
	return dirs[top]
}

func inspectExistingExportDir(outDir *fs.PinnedDir, absOut string, overwrite bool, newFiles []board.ExportFile) (existingExportPlan, error) {
	plan := existingExportPlan{
		files:         map[string]bool{},
		dirs:          map[string]bool{},
		dirIDs:        map[string]fs.Identity{"": outDir.Identity()},
		verifiedFiles: map[string]string{},
		staleTemps:    map[string]bool{},
		staleTxnTmps:  map[string]bool{},
	}
	if err := walkPinnedTreeNoFollow(outDir, "", &plan); err != nil {
		return existingExportPlan{}, err
	}
	if len(plan.files) == 0 && len(plan.dirs) == 0 {
		return plan, nil
	}
	if !overwrite {
		return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_empty", absOut)}
	}
	if plan.dirs["export-manifest.json"] {
		return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_dir", filepath.Join(absOut, "export-manifest.json"))}
	}
	if plan.dirs[exportTxnFile] {
		return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_dir", filepath.Join(absOut, exportTxnFile))}
	}

	sess := newPinnedTreeSession(outDir, plan.dirIDs)

	manifestVerified := false
	allowedHashes := map[string]map[string]bool{}
	addAllowed := func(rel, hash string) {
		if allowedHashes[rel] == nil {
			allowedHashes[rel] = map[string]bool{}
		}
		allowedHashes[rel][hash] = true
	}
	allowedManifestDigests := map[string]bool{}

	if plan.files[exportTxnFile] {
		raw, err := outDir.ReadRegularFile(exportTxnFile)
		if err != nil {
			return existingExportPlan{}, mapPinnedStepError(filepath.Join(absOut, exportTxnFile), err)
		}
		var txn exportPublishTxn
		if err := json.Unmarshal(raw, &txn); err != nil || txn.SchemaVersion != 1 || !validExportTempName(txn.StageDir, ".kander-export-stage-") || (txn.BackupDir != "" && !validExportTempName(txn.BackupDir, ".kander-export-backup-")) {
			return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: interrupted export journal is invalid", absOut)}
		}
		if err := validateExportManifest(txn.NewManifest, absOut); err != nil {
			return existingExportPlan{}, err
		}
		allowedManifestDigests[txn.NewManifest.Digest] = true
		for rel, h := range txn.NewManifest.Files {
			addAllowed(rel, h)
		}
		if txn.PrevManifest != nil {
			if err := validateExportManifest(*txn.PrevManifest, absOut); err != nil {
				return existingExportPlan{}, err
			}
			allowedManifestDigests[txn.PrevManifest.Digest] = true
			for rel, h := range txn.PrevManifest.Files {
				addAllowed(rel, h)
			}
			plan.prevManifest = txn.PrevManifest
		}
		for rel, h := range txn.PrevFiles {
			if !validExportManifestPath(rel) || len(h) != 64 {
				return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: interrupted export journal contains invalid entry %q", absOut, rel)}
			}
			if _, err := hex.DecodeString(h); err != nil || h != strings.ToLower(h) {
				return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: interrupted export journal contains invalid digest for %q", absOut, rel)}
			}
			addAllowed(rel, h)
		}
		if plan.dirs[txn.StageDir] {
			plan.staleTemps[txn.StageDir] = true
		}
		if txn.BackupDir != "" && plan.dirs[txn.BackupDir] {
			plan.staleTemps[txn.BackupDir] = true
		}
		for _, st := range txn.StaleTemps {
			if !validExportTempName(st, ".kander-export-stage-") && !validExportTempName(st, ".kander-export-backup-") {
				return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: interrupted export journal contains invalid temp entry %q", absOut, st)}
			}
			if plan.dirs[st] {
				plan.staleTemps[st] = true
			}
		}
		plan.hadTxn = true
		manifestVerified = true
	} else if plan.files["export-manifest.json"] {
		raw, err := outDir.ReadRegularFile("export-manifest.json")
		if err != nil {
			return existingExportPlan{}, mapPinnedStepError(filepath.Join(absOut, "export-manifest.json"), err)
		}
		var prev board.ExportManifest
		if err := json.Unmarshal(raw, &prev); err != nil {
			return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: export-manifest.json is invalid or unverified", absOut)}
		}
		if err := validateExportManifest(prev, absOut); err != nil {
			return existingExportPlan{}, err
		}
		plan.prevManifest = &prev
		allowedManifestDigests[prev.Digest] = true
		for rel, h := range prev.Files {
			addAllowed(rel, h)
		}
		manifestVerified = true
	}

	for rel := range plan.files {
		if strings.Contains(rel, "/") || !validExportTempName(rel, exportTxnTempPrefix) {
			continue
		}
		ok, err := verifyExportTxnTempFile(outDir, rel, absOut, plan.prevManifest, allowedManifestDigests)
		if err != nil {
			return existingExportPlan{}, err
		}
		if ok {
			plan.staleTxnTmps[rel] = true
		}
	}

	if plan.files["export-manifest.json"] && manifestVerified {
		raw, err := outDir.ReadRegularFile("export-manifest.json")
		if err != nil {
			return existingExportPlan{}, mapPinnedStepError(filepath.Join(absOut, "export-manifest.json"), err)
		}
		var mf board.ExportManifest
		if err := json.Unmarshal(raw, &mf); err == nil && validateExportManifest(mf, absOut) == nil && allowedManifestDigests[mf.Digest] {
			sum := sha256.Sum256(raw)
			plan.verifiedFiles["export-manifest.json"] = hex.EncodeToString(sum[:])
		}
	}
	if plan.hadTxn {
		raw, err := outDir.ReadRegularFile(exportTxnFile)
		if err != nil {
			return existingExportPlan{}, mapPinnedStepError(filepath.Join(absOut, exportTxnFile), err)
		}
		sum := sha256.Sum256(raw)
		plan.verifiedFiles[exportTxnFile] = hex.EncodeToString(sum[:])
	}
	for rel, hashes := range allowedHashes {
		if !plan.files[rel] {
			continue
		}
		data, err := readFileInPinnedSession(sess, rel)
		if err != nil {
			return existingExportPlan{}, mapPinnedStepError(filepath.Join(absOut, filepath.FromSlash(rel)), err)
		}
		sum := sha256.Sum256(data)
		got := hex.EncodeToString(sum[:])
		if hashes[got] {
			plan.verifiedFiles[rel] = got
		}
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
	if plan.hadTxn {
		for rel := range allowedHashes {
			for dir := path.Dir(rel); dir != "." && dir != "/"; dir = path.Dir(dir) {
				if !verifiedDirs[dir] && plan.dirs[dir] {
					verifiedDirs[dir] = true
					plan.staleEmptyDirs = append(plan.staleEmptyDirs, dir)
				}
			}
		}
		slices.SortFunc(plan.staleEmptyDirs, func(a, b string) int { return len(b) - len(a) })
	}

	newPathsLower := map[string]bool{}
	for _, st := range board.States {
		newPathsLower[strings.ToLower(st)] = true
	}
	for _, f := range newFiles {
		newPathsLower[strings.ToLower(f.Path)] = true
		for dir := path.Dir(f.Path); dir != "." && dir != "/"; dir = path.Dir(dir) {
			newPathsLower[strings.ToLower(dir)] = true
		}
	}

	for rel := range plan.files {
		if pathInsideAnyDir(rel, plan.staleTemps) || plan.staleTxnTmps[rel] {
			continue
		}
		if _, verified := plan.verifiedFiles[rel]; verified {
			continue
		}
		top, _, _ := strings.Cut(rel, "/")
		if isRecognizedExportEntry(top) || isExportTempDirName(top) || isExportTxnTempName(top) || newPathsLower[strings.ToLower(rel)] {
			return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: unverified file %q inside export path", absOut, rel)}
		}
	}
	for rel := range plan.dirs {
		if pathInsideAnyDir(rel, plan.staleTemps) {
			continue
		}
		if verifiedDirs[rel] {
			continue
		}
		top, _, _ := strings.Cut(rel, "/")
		if isRecognizedExportEntry(top) || isExportTempDirName(top) || isExportTxnTempName(top) || newPathsLower[strings.ToLower(rel)] {
			return existingExportPlan{}, &api.Error{Code: api.CodeInvalidRequest, Message: fmt.Sprintf("refusing --overwrite on %s: unverified directory %q inside export path", absOut, rel)}
		}
	}
	return plan, nil
}

type pinnedTreeSession struct {
	root        *fs.PinnedDir
	expectedIDs map[string]fs.Identity
}

func newPinnedTreeSession(root *fs.PinnedDir, expected map[string]fs.Identity) *pinnedTreeSession {
	ids := map[string]fs.Identity{"": root.Identity()}
	for k, v := range expected {
		ids[k] = v
	}
	return &pinnedTreeSession{
		root:        root,
		expectedIDs: ids,
	}
}

func (s *pinnedTreeSession) openFreshDir(relDir string) (*fs.PinnedDir, bool, error) {
	if relDir == "" || relDir == "." {
		return s.root, false, nil
	}
	parts := strings.Split(relDir, "/")
	cur := s.root
	curRel := ""
	owned := false
	for _, part := range parts {
		if curRel == "" {
			curRel = part
		} else {
			curRel += "/" + part
		}
		childPath := filepath.Join(cur.Path(), part)
		next, err := cur.OpenSubdir(part)
		if owned {
			_ = cur.Close()
		}
		if err != nil {
			return nil, false, mapPinnedStepError(childPath, err)
		}
		if exp, ok := s.expectedIDs[curRel]; ok && next.Identity() != exp {
			_ = next.Close()
			return nil, false, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", childPath)}
		}
		s.expectedIDs[curRel] = next.Identity()
		cur, owned = next, true
	}
	return cur, owned, nil
}

func (s *pinnedTreeSession) ensureFreshPrivateDir(relDir string, created *[]string, requireExpected bool) (*fs.PinnedDir, bool, error) {
	if relDir == "" || relDir == "." {
		return s.root, false, nil
	}
	parts := strings.Split(relDir, "/")
	cur := s.root
	curRel := ""
	owned := false
	for _, part := range parts {
		if curRel == "" {
			curRel = part
		} else {
			curRel += "/" + part
		}
		childPath := filepath.Join(cur.Path(), part)
		next, err := cur.CreatePrivateSubdir(part)
		if err == nil {
			if owned {
				_ = cur.Close()
			}
			s.expectedIDs[curRel] = next.Identity()
			if created != nil {
				*created = append(*created, curRel)
			}
			cur, owned = next, true
			continue
		}
		if !errors.Is(err, os.ErrExist) {
			if owned {
				_ = cur.Close()
			}
			return nil, false, mapPinnedStepError(childPath, err)
		}
		next, openErr := cur.OpenSubdir(part)
		if owned {
			_ = cur.Close()
		}
		if openErr != nil {
			return nil, false, mapPinnedStepError(childPath, openErr)
		}
		exp, hasExp := s.expectedIDs[curRel]
		if (requireExpected && !hasExp) || (hasExp && next.Identity() != exp) {
			_ = next.Close()
			return nil, false, &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_symlink", childPath)}
		}
		s.expectedIDs[curRel] = next.Identity()
		cur, owned = next, true
	}
	return cur, owned, nil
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

func writeFilesIntoPinnedStage(stageDir *fs.PinnedDir, absOut string, files []board.ExportFile) error {
	sess := newPinnedTreeSession(stageDir, nil)
	for _, f := range files {
		dirRel := path.Dir(f.Path)
		if dirRel == "." {
			dirRel = ""
		}
		parent, owned, err := sess.ensureFreshPrivateDir(dirRel, nil, false)
		if err != nil {
			return err
		}
		writeErr := parent.WritePrivateFileExclusive(path.Base(f.Path), f.Content)
		if owned {
			_ = parent.Close()
		}
		if writeErr != nil {
			return writeErr
		}
		if afterExportStageFileHook != nil {
			if hookErr := afterExportStageFileHook(absOut, f.Path); hookErr != nil {
				return hookErr
			}
		}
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
		return publishNewExportTarget(target, snap.Manifest, files)
	}
	plan, err := inspectExistingExportDir(target.outDir, target.absOut, target.overwrite, files)
	if err != nil {
		return err
	}
	return publishIntoPinnedDir(target.outDir, target.absOut, snap.Manifest, files, plan)
}

func publishNewExportTarget(target *exportTarget, manifest board.ExportManifest, files []board.ExportFile) error {
	missing := target.parts[target.existingDepth:]
	cur := target.existingDir
	type openedDir struct {
		parent  *fs.PinnedDir
		name    string
		dir     *fs.PinnedDir
		created bool
	}
	var createdParents []openedDir
	cleanupCreatedParents := func() {
		for i := len(createdParents) - 1; i >= 0; i-- {
			_ = createdParents[i].dir.Close()
			if createdParents[i].created {
				_, _ = createdParents[i].parent.RemoveEmptySubdirIfExists(createdParents[i].name)
			}
		}
	}
	for i := 0; i < len(missing)-1; i++ {
		part := missing[i]
		nextPath := filepath.Join(cur.Path(), part)
		created := true
		next, err := cur.CreateInheritedSubdir(part)
		if err != nil {
			if !errors.Is(err, os.ErrExist) {
				cleanupCreatedParents()
				return mapPinnedStepError(nextPath, err)
			}
			created = false
			next, err = cur.OpenSubdir(part)
			if err != nil {
				cleanupCreatedParents()
				return mapPinnedStepError(nextPath, err)
			}
		}
		createdParents = append(createdParents, openedDir{parent: cur, name: part, dir: next, created: created})
		cur = next
	}
	defer func() {
		for i := len(createdParents) - 1; i >= 0; i-- {
			_ = createdParents[i].dir.Close()
		}
	}()
	parentDir := cur
	leafName := missing[len(missing)-1]
	outDir, err := parentDir.CreatePrivateSubdir(leafName)
	if err != nil {
		cleanupCreatedParents()
		if errors.Is(err, os.ErrExist) {
			return &api.Error{Code: api.CodeInvalidRequest, Message: config.Text("server.export_out_not_empty", target.absOut)}
		}
		return mapPinnedStepError(target.absOut, err)
	}
	emptyPlan := existingExportPlan{
		files:         map[string]bool{},
		dirs:          map[string]bool{},
		dirIDs:        map[string]fs.Identity{"": outDir.Identity()},
		verifiedFiles: map[string]string{},
		staleTemps:    map[string]bool{},
		staleTxnTmps:  map[string]bool{},
	}
	pubErr := publishIntoPinnedDir(outDir, target.absOut, manifest, files, emptyPlan)
	_ = outDir.Close()
	if pubErr != nil {
		if afterExportInstallFileHook == nil {
			_ = parentDir.RemovePrivateTreeIfExists(leafName)
			cleanupCreatedParents()
		}
		return pubErr
	}
	return nil
}

func publishIntoPinnedDir(outDir *fs.PinnedDir, absOut string, manifest board.ExportManifest, files []board.ExportFile, plan existingExportPlan) error {
	tok, err := randomExportToken()
	if err != nil {
		return err
	}
	stageName := ".kander-export-stage-" + tok
	backupName := ".kander-export-backup-" + tok

	prevFiles := map[string]string{}
	for rel, h := range plan.verifiedFiles {
		if rel != "export-manifest.json" && rel != exportTxnFile {
			prevFiles[rel] = h
		}
	}
	var staleList []string
	for st := range plan.staleTemps {
		staleList = append(staleList, st)
	}
	slices.Sort(staleList)
	txn := exportPublishTxn{
		SchemaVersion: 1,
		StageDir:      stageName,
		BackupDir:     backupName,
		StaleTemps:    staleList,
		PrevManifest:  plan.prevManifest,
		PrevFiles:     prevFiles,
		NewManifest:   manifest,
	}
	txnBytes, err := json.MarshalIndent(txn, "", "  ")
	if err != nil {
		return err
	}
	txnTmp := exportTxnTempPrefix + tok
	if err := outDir.WritePrivateFileExclusive(txnTmp, append(txnBytes, '\n')); err != nil {
		return err
	}
	if afterExportWriteTxnTempHook != nil {
		if crashErr := afterExportWriteTxnTempHook(absOut, txnTmp); crashErr != nil {
			return crashErr
		}
	}
	if err := outDir.ReplaceRegularFile(txnTmp, outDir, exportTxnFile); err != nil {
		_, _ = outDir.RemoveRegularFileIfExists(txnTmp)
		return err
	}
	removeTxn := !plan.hadTxn
	defer func() {
		if removeTxn {
			_, _ = outDir.RemoveRegularFileIfExists(exportTxnFile)
		}
	}()

	stageDir, err := outDir.CreatePrivateSubdir(stageName)
	if err != nil {
		return err
	}
	stageClosed := false
	closeStage := func() {
		if !stageClosed {
			stageClosed = true
			_ = stageDir.Close()
		}
	}
	removeStage := true
	defer func() {
		closeStage()
		if removeStage {
			if remErr := outDir.RemovePrivateTreeIfExists(stageName); remErr != nil {
				removeTxn = false
			}
		}
	}()
	if err := writeFilesIntoPinnedStage(stageDir, absOut, files); err != nil {
		if afterExportStageFileHook != nil {
			removeStage = false
			removeTxn = false
		}
		return err
	}
	backupDir, err := outDir.CreatePrivateSubdir(backupName)
	if err != nil {
		return err
	}
	backupClosed := false
	closeBackup := func() {
		if !backupClosed {
			backupClosed = true
			_ = backupDir.Close()
		}
	}
	removeBackup := true
	defer func() {
		closeBackup()
		if removeBackup {
			if remErr := outDir.RemovePrivateTreeIfExists(backupName); remErr != nil {
				removeTxn = false
			}
		}
	}()

	outSess := newPinnedTreeSession(outDir, plan.dirIDs)
	stageSess := newPinnedTreeSession(stageDir, nil)
	backupSess := newPinnedTreeSession(backupDir, nil)

	var verifiedList []string
	for rel := range plan.verifiedFiles {
		if rel == exportTxnFile {
			continue
		}
		verifiedList = append(verifiedList, rel)
	}
	slices.Sort(verifiedList)

	var backedUp []string
	var installed []string
	var createdDirs []string

	closeIf := func(d *fs.PinnedDir, owned bool) {
		if owned && d != nil {
			_ = d.Close()
		}
	}
	rollback := func(cause error) error {
		var restoreErrs []error
		for _, rel := range installed {
			dirRel := path.Dir(rel)
			if dirRel == "." {
				dirRel = ""
			}
			d, owned, e := outSess.openFreshDir(dirRel)
			if e != nil {
				restoreErrs = append(restoreErrs, e)
				continue
			}
			if _, remErr := d.RemoveRegularFileIfExists(path.Base(rel)); remErr != nil {
				restoreErrs = append(restoreErrs, remErr)
			}
			closeIf(d, owned)
		}
		for i := len(createdDirs) - 1; i >= 0; i-- {
			dirRel := createdDirs[i]
			parentRel := path.Dir(dirRel)
			if parentRel == "." {
				parentRel = ""
			}
			if p, owned, e := outSess.openFreshDir(parentRel); e == nil {
				_, _ = p.RemoveEmptySubdirIfExists(path.Base(dirRel))
				closeIf(p, owned)
			}
		}
		for _, rel := range backedUp {
			dirRel := path.Dir(rel)
			if dirRel == "." {
				dirRel = ""
			}
			srcParent, srcOwned, e1 := backupSess.openFreshDir(dirRel)
			dstParent, dstOwned, e2 := outSess.ensureFreshPrivateDir(dirRel, nil, false)
			if e1 != nil || e2 != nil {
				closeIf(srcParent, srcOwned)
				closeIf(dstParent, dstOwned)
				restoreErrs = append(restoreErrs, errors.Join(e1, e2))
				continue
			}
			moveErr := srcParent.MoveFileNoReplace(path.Base(rel), dstParent, path.Base(rel))
			closeIf(srcParent, srcOwned)
			closeIf(dstParent, dstOwned)
			if moveErr != nil {
				restoreErrs = append(restoreErrs, moveErr)
			}
		}
		if len(restoreErrs) > 0 {
			removeBackup = false
			removeTxn = false
			return errors.Join(cause, fmt.Errorf("rollback incomplete (backup %s preserved): %w", backupName, errors.Join(restoreErrs...)))
		}
		return cause
	}

	for _, rel := range verifiedList {
		dirRel := path.Dir(rel)
		if dirRel == "." {
			dirRel = ""
		}
		srcParent, srcOwned, err := outSess.openFreshDir(dirRel)
		if err != nil {
			return rollback(err)
		}
		dstParent, dstOwned, err := backupSess.ensureFreshPrivateDir(dirRel, nil, false)
		if err != nil {
			closeIf(srcParent, srcOwned)
			return rollback(err)
		}
		moveErr := srcParent.MoveFileNoReplace(path.Base(rel), dstParent, path.Base(rel))
		closeIf(srcParent, srcOwned)
		closeIf(dstParent, dstOwned)
		if moveErr != nil {
			return rollback(mapPinnedStepError(filepath.Join(absOut, filepath.FromSlash(rel)), moveErr))
		}
		backedUp = append(backedUp, rel)
	}

	for _, st := range board.States {
		d, owned, err := outSess.ensureFreshPrivateDir(st, &createdDirs, true)
		closeIf(d, owned)
		if err != nil {
			return rollback(err)
		}
	}

	newFileSet := make(map[string]bool, len(files))
	for _, f := range files {
		newFileSet[f.Path] = true
		if beforeExportInstallFileHook != nil {
			beforeExportInstallFileHook(absOut, f.Path)
		}
		dirRel := path.Dir(f.Path)
		if dirRel == "." {
			dirRel = ""
		}
		srcParent, srcOwned, err := stageSess.openFreshDir(dirRel)
		if err != nil {
			return rollback(err)
		}
		dstParent, dstOwned, err := outSess.ensureFreshPrivateDir(dirRel, &createdDirs, true)
		if err != nil {
			closeIf(srcParent, srcOwned)
			return rollback(err)
		}
		moveErr := srcParent.MoveFileNoReplace(path.Base(f.Path), dstParent, path.Base(f.Path))
		closeIf(srcParent, srcOwned)
		closeIf(dstParent, dstOwned)
		if moveErr != nil {
			return rollback(mapPinnedStepError(filepath.Join(absOut, filepath.FromSlash(f.Path)), moveErr))
		}
		installed = append(installed, f.Path)
		if afterExportInstallFileHook != nil {
			if crashErr := afterExportInstallFileHook(absOut, f.Path); crashErr != nil {
				removeStage = false
				removeBackup = false
				removeTxn = false
				return crashErr
			}
		}
	}

	pruneParents := func(startDir string) {
		for dirRel := startDir; dirRel != "." && dirRel != "/"; dirRel = path.Dir(dirRel) {
			if slices.Contains(board.States, dirRel) {
				break
			}
			parentRel := path.Dir(dirRel)
			if parentRel == "." {
				parentRel = ""
			}
			parent, owned, err := outSess.openFreshDir(parentRel)
			if err != nil {
				break
			}
			removed, remErr := parent.RemoveEmptySubdirIfExists(path.Base(dirRel))
			closeIf(parent, owned)
			if remErr != nil || !removed {
				break
			}
		}
	}
	for _, rel := range backedUp {
		if !newFileSet[rel] {
			pruneParents(path.Dir(rel))
		}
	}
	for _, dirRel := range plan.staleEmptyDirs {
		pruneParents(dirRel)
	}

	closeBackup()
	closeStage()

	removeTxn = false
	removeBackup = false
	removeStage = false

	if err := outDir.RemovePrivateTreeIfExists(backupName); err != nil {
		return err
	}
	if err := outDir.RemovePrivateTreeIfExists(stageName); err != nil {
		return err
	}
	for _, stale := range staleList {
		if err := outDir.RemovePrivateTreeIfExists(stale); err != nil {
			return err
		}
	}
	var staleTxnList []string
	for staleTxn := range plan.staleTxnTmps {
		staleTxnList = append(staleTxnList, staleTxn)
	}
	slices.Sort(staleTxnList)
	for _, staleTxn := range staleTxnList {
		if _, err := outDir.RemoveRegularFileIfExists(staleTxn); err != nil {
			return err
		}
	}
	_, err = outDir.RemoveRegularFileIfExists(exportTxnFile)
	return err
}
