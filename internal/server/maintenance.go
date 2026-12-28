package server

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/server/eventstore"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/version"
)

type maintenanceRequest struct {
	Project      string
	Acknowledged bool
}

type MaintenanceResult struct {
	Project      api.Project `json:"project"`
	ChangedTasks int         `json:"changed_tasks"`
	Snapshot     string      `json:"snapshot"`
}

type ResetEventsResult struct {
	BackupPath      string `json:"backup_path,omitempty"`
	Epoch           string `json:"epoch"`
	DrainedProjects int    `json:"drained_projects"`
	DrainedEvents   int    `json:"drained_events"`
}

func Maintain(options Options, project string, acknowledged bool) (result MaintenanceResult, err error) {
	if !api.ValidProjectName(project) {
		return result, apiError(api.CodeInvalidRequest, "invalid maintenance project name: "+api.ProjectNameRule)
	}
	options.maintenance = &maintenanceRequest{Project: project, Acknowledged: acknowledged}
	service, err := Open(options)
	if err != nil {
		return result, err
	}
	return service.finishMaintenance(project)
}
func (service *Server) finishMaintenance(project string) (result MaintenanceResult, err error) {
	defer func() { err = errors.Join(err, service.Close()) }()
	info, err := service.projectByName(project)
	if err != nil {
		return result, err
	}
	p, err := service.project(info.ID)
	if err != nil {
		return result, err
	}
	if err := p.store.IntegrityCheck(context.Background()); err != nil {
		return result, err
	}
	var digest string
	err = p.readTx(context.Background(), func(r *board.ReadTx) error {
		code, _, problems, checkErr := r.CheckBoardForImport()
		if checkErr != nil {
			return checkErr
		}
		if code != 0 {
			return fmt.Errorf("maintained board requires repair: %s", strings.Join(problems, "; "))
		}
		digest, checkErr = r.SnapshotDigest()
		return checkErr
	})
	return MaintenanceResult{Project: info, ChangedTasks: service.maintenanceChanged, Snapshot: digest}, err
}

const (
	v2BetaMigrationMetaKey       = "v2_beta_migration_state"
	v2BetaMigrationPendingBackup = "pending_backup"
	v2BetaMigrationDone          = "done"
)

var (
	errLegacyV2BetaLayout  = errors.New("legacy v2-beta file layout")
	errAutoMigrationFailed = errors.New("automatic migration from legacy v2-beta layout failed")
)

func legacyV2BetaError(name string) error {
	return fmt.Errorf("%w: project %s uses the legacy v2-beta file layout; start the online server to migrate it automatically, or run `kander server maintain --project %s --maintenance` to migrate to project.sqlite", errLegacyV2BetaLayout, name, name)
}

func autoMigrationFailedError(name string) error {
	return fmt.Errorf("%w: project %s: automatic migration from the legacy v2-beta layout failed; see the server log; restart the server to retry", errAutoMigrationFailed, name)
}

func wrapAutoMigrationError(name string, err error) error {
	return fmt.Errorf("%w: project %s: %w", errAutoMigrationFailed, name, err)
}

func (p *project) migrateV2BetaBoard(acknowledged bool) (int, error) {
	if !acknowledged {
		return 0, legacyV2BetaError(p.info.Name)
	}
	startedAt := p.server.now()
	if p.server.initialLoad {
		p.server.log.Info("migrating legacy project", "project", p.info.ID, "name", p.info.Name)
	}
	prog := newMigrationProgress(p)
	succeeded := false
	defer func() {
		prog.stop()
		if !succeeded {
			p.server.startupProgress.clearMigration()
		}
	}()
	legacyBoardDir, backupDir := filepath.Join(p.root, "board"), filepath.Join(p.root, "board.v2-legacy")
	if err := checkNoPendingV1Operations(legacyBoardDir); err != nil {
		return 0, fmt.Errorf("cannot migrate project %s: %w", p.info.Name, err)
	}
	if found, err := fs.RegularFileExists(p.root, filepath.Join(p.root, "control", "import-pending.json")); err != nil || found {
		return 0, cmp.Or(err, fmt.Errorf("cannot migrate project %s: unfinished control/import-pending.json exists", p.info.Name))
	}
	if exists, err := fs.DirectoryExists(p.root, backupDir); err != nil || exists {
		return 0, cmp.Or(err, fmt.Errorf("cannot migrate project %s: backup directory %s already exists", p.info.Name, backupDir))
	}
	tmpPath := p.dbPath + ".tmp"
	removeSQLiteSidecars := func(includeMain bool) {
		if includeMain {
			_ = os.Remove(tmpPath)
		}
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			_ = os.Remove(tmpPath + suffix)
		}
	}
	removeSQLiteSidecars(true)
	tmpStore, err := board.OpenStore(tmpPath)
	if err != nil {
		removeSQLiteSidecars(true)
		return 0, fmt.Errorf("create temporary project database: %w", err)
	}
	tmpStore.WithClock(p.server.now)
	closed := false
	defer func() {
		if !closed {
			_ = tmpStore.Close()
			removeSQLiteSidecars(true)
		}
	}()
	var migratedTasks int
	if err := tmpStore.Write(context.Background(), func(tx *board.Tx) error {
		var err error
		if migratedTasks, err = migrateLegacyBoardTreeTx(tx, legacyBoardDir, prog, p.server.migrationFault); err != nil {
			return err
		}
		if err := migrateLegacyControlDirTx(tx, p.root); err != nil {
			return err
		}
		if err := tx.SetMeta(v2BetaMigrationMetaKey, v2BetaMigrationPendingBackup); err != nil {
			return err
		}
		prog.setPhase(servicectl.MigrationPhaseChecking)
		return nil
	}); err != nil {
		return 0, fmt.Errorf("migrate legacy project %s: %w", p.info.Name, err)
	}
	if err := tmpStore.Checkpoint(context.Background()); err != nil {
		return 0, fmt.Errorf("checkpoint migrated database: %w", err)
	}
	if err := tmpStore.IntegrityCheck(context.Background()); err != nil {
		return 0, fmt.Errorf("verify migrated database: %w", err)
	}
	prog.setPhase(servicectl.MigrationPhaseFinishing)
	closed = true
	if err := tmpStore.Close(); err != nil {
		removeSQLiteSidecars(true)
		return 0, fmt.Errorf("close migrated database: %w", err)
	}
	removeSQLiteSidecars(false)
	if err := os.Rename(tmpPath, p.dbPath); err != nil {
		removeSQLiteSidecars(true)
		return 0, fmt.Errorf("publish migrated database: %w", err)
	}
	if err := p.finishV2BetaBackup(acknowledged); err != nil {
		return migratedTasks, err
	}
	elapsed := max(p.server.now().Sub(startedAt), time.Duration(0))
	migratedFiles := prog.filesDoneCount()
	succeeded = true
	p.server.startupProgress.recordMigrated(p.info.Name, migratedTasks, migratedFiles, elapsed)
	if p.server.initialLoad {
		p.server.log.Info("migrated legacy project", "project", p.info.ID, "name", p.info.Name, "cards", migratedTasks, "files", migratedFiles, "duration", elapsed.Round(time.Millisecond).String(), "seconds", int64(elapsed/time.Second))
	}
	return migratedTasks, nil
}

func (p *project) finishV2BetaBackup(acknowledged bool) error {
	if !acknowledged {
		return legacyV2BetaError(p.info.Name)
	}
	p.server.startupProgress.setMigrationPhase(servicectl.MigrationPhaseFinishing)
	legacyBoardDir, backupDir := filepath.Join(p.root, "board"), filepath.Join(p.root, "board.v2-legacy")
	if exists, err := fs.DirectoryExists(p.root, backupDir); err != nil || exists {
		return cmp.Or(err, fmt.Errorf("cannot finish migrating project %s: backup directory %s already exists", p.info.Name, backupDir))
	}
	if p.server.migrationFault != nil {
		if err := p.server.migrationFault("before-backup-rename"); err != nil {
			return err
		}
	}
	if err := os.Rename(legacyBoardDir, backupDir); err != nil {
		return fmt.Errorf("migrated project.sqlite is published, but renaming legacy board to %s failed: %w", backupDir, err)
	}
	store, err := board.OpenStore(p.dbPath)
	if err != nil {
		return fmt.Errorf("reopen migrated database to finalize backup state: %w", err)
	}
	defer func() { _ = store.Close() }()
	store.WithClock(p.server.now)
	return p.finalizeV2BetaMeta(store)
}

func (p *project) finalizeV2BetaMeta(store *board.Store) error {
	if p.server.migrationFault != nil {
		if err := p.server.migrationFault("before-meta-done"); err != nil {
			return err
		}
	}
	return store.Write(context.Background(), func(tx *board.Tx) error { return tx.SetMeta(v2BetaMigrationMetaKey, v2BetaMigrationDone) })
}

func (p *project) hasPendingV2BetaBackup() (bool, error) {
	var state string
	err := board.WithReadOnlySnapshot(p.dbPath, func(r *board.ReadTx) error {
		var found bool
		var e error
		if state, found, e = r.GetMeta(v2BetaMigrationMetaKey); !found {
			state = ""
		}
		return e
	})
	return state == v2BetaMigrationPendingBackup, err
}

type legacyVersionRecord struct {
	Revision       uint64 `json:"revision"`
	OperationID    string `json:"operation_id,omitempty"`
	ContractFrozen bool   `json:"contract_frozen,omitempty"`
}

type legacyCard struct {
	id, state, spec   string
	specRel           string
	specPath, specDoc string
	docs              map[string]string
	hasSpec, fromFile bool
}

type legacyWalkedFile struct {
	rel  string
	size int64
}

type legacyVersionFile struct {
	id   string
	rel  string
	size int64
}

type legacyGroupDoc struct {
	groupID string
	docPath string
	rel     string
	size    int64
}

type legacyServiceFile struct {
	docPath string
	rel     string
	size    int64
}

func decodeLegacyJSON[T any](data []byte, what string) (T, error) {
	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		return out, fmt.Errorf("decode %s: %w", what, err)
	}
	return out, nil
}

func normalizeLegacySpec(id, state, path, doc string, data []byte) (string, error) {
	if !utf8.Valid(data) {
		return "", fmt.Errorf("legacy task %q is not valid UTF-8", id)
	}
	spec, err := board.EnsureEntrySize(board.Entry{TaskID: id, State: state, Path: path, Document: doc}, string(data))
	if err != nil {
		return "", fmt.Errorf("legacy task %q: %w", id, err)
	}
	return spec, nil
}

func readOptionalFile(root, path string, fn func([]byte) error) error {
	data, found, err := fs.ReadRegularFileIfExists(root, path)
	if err != nil || !found {
		return err
	}
	return fn(data)
}

func migrateLegacyBoardTreeTx(tx *board.Tx, boardRoot string, prog *migrationProgress, fault func(stage string) error) (int, error) {
	var allFiles []legacyWalkedFile
	var walk func(rel string) error
	walk = func(rel string) error {
		entries, err := fs.ListDirectory(boardRoot, filepath.Join(boardRoot, rel))
		if err != nil {
			return err
		}
		for _, e := range entries {
			child := filepath.Join(rel, e.Name)
			slash := filepath.ToSlash(child)
			switch e.Kind {
			case fs.KindDirectory:
				if slash != ".kander/locks" && slash != ".kander/caches" && slash != ".kander/operations" {
					if err := walk(child); err != nil {
						return err
					}
				}
			case fs.KindFile:
				if _, remnant := board.ImportAtomicRemnant(slash); !remnant {
					var size int64
					if info, statErr := os.Lstat(filepath.Join(boardRoot, child)); statErr == nil {
						size = info.Size()
					}
					allFiles = append(allFiles, legacyWalkedFile{rel: slash, size: size})
					prog.addScanned(1, size)
				}
			default:
				return fmt.Errorf("unsupported entry %q in legacy board", slash)
			}
		}
		return nil
	}
	if err := walk(""); err != nil {
		return 0, err
	}
	slices.SortFunc(allFiles, func(a, b legacyWalkedFile) int { return strings.Compare(a.rel, b.rel) })
	var versionFiles []legacyVersionFile
	cards := map[string]*legacyCard{}
	var serviceFiles []legacyServiceFile
	var groupDocs []legacyGroupDoc
	var totalFiles, totalBytes int64
	for _, wf := range allFiles {
		rel := wf.rel
		top, rest, hasSlash := strings.Cut(rel, "/")
		if strings.EqualFold(top, ".kander") {
			if id, ok := cutFlatJSON(rel, ".kander/versions/"); ok {
				versionFiles = append(versionFiles, legacyVersionFile{id: id, rel: rel, size: wf.size})
				totalFiles++
				totalBytes += wf.size
			} else if gRest, ok := strings.CutPrefix(rel, ".kander/groups/"); ok {
				if groupID, docPath, ok := strings.Cut(gRest, "/"); ok && docPath != "" {
					if groupID == serviceGroup {
						serviceFiles = append(serviceFiles, legacyServiceFile{docPath: docPath, rel: rel, size: wf.size})
					} else {
						groupDocs = append(groupDocs, legacyGroupDoc{groupID: groupID, docPath: docPath, rel: rel, size: wf.size})
					}
					totalFiles++
					totalBytes += wf.size
				}
			} else if iRest, ok := strings.CutPrefix(rel, ".kander/issue-results/v1/"); ok && iRest != "" && iRest != "lock" && !strings.HasSuffix(iRest, "/lock") {
				groupDocs = append(groupDocs, legacyGroupDoc{groupID: board.V1IssueResultsGroup, docPath: iRest, rel: rel, size: wf.size})
				totalFiles++
				totalBytes += wf.size
			}
			continue
		}
		if !hasSlash || !slices.Contains(board.States, top) {
			continue
		}
		name, subPath, inDir := strings.Cut(rest, "/")
		if !inDir {
			if !strings.HasSuffix(name, ".md") {
				continue
			}
			id, err := board.NormalizeTaskID(strings.TrimSuffix(name, ".md"))
			if err != nil {
				continue
			}
			if _, dup := cards[id]; dup {
				return 0, fmt.Errorf("duplicate legacy task card %q", id)
			}
			cards[id] = &legacyCard{id: id, state: top, specRel: rel, specPath: rel, specDoc: rel, hasSpec: true, fromFile: true, docs: map[string]string{}}
			totalFiles++
			totalBytes += wf.size
			continue
		}
		id, err := board.NormalizeTaskID(name)
		if err != nil {
			continue
		}
		c := cards[id]
		if c == nil {
			c = &legacyCard{id: id, state: top, docs: map[string]string{}}
			cards[id] = c
		} else if c.state != top || c.fromFile {
			return 0, fmt.Errorf("duplicate legacy task card %q", id)
		}
		if subPath == "spec.md" {
			c.specRel, c.specPath, c.specDoc, c.hasSpec = rel, top+"/"+name, rel, true
		} else {
			c.docs[subPath] = rel
		}
		totalFiles++
		totalBytes += wf.size
	}
	prog.beginWriting(totalFiles, totalBytes)
	if fault != nil {
		if err := fault("before-writing"); err != nil {
			return 0, err
		}
	}
	versions := make(map[string]legacyVersionRecord, len(versionFiles))
	for _, vf := range versionFiles {
		data, err := fs.ReadRegularFile(boardRoot, filepath.Join(boardRoot, filepath.FromSlash(vf.rel)))
		if err != nil {
			return 0, err
		}
		vr, err := decodeLegacyJSON[legacyVersionRecord](data, "version record "+vf.rel)
		if err != nil {
			return 0, err
		}
		versions[vf.id] = vr
		prog.addDone(1, int64(len(data)))
	}
	taskIDs := slices.Sorted(maps.Keys(cards))
	for _, id := range taskIDs {
		if fault != nil {
			if err := fault("during-writing"); err != nil {
				return 0, err
			}
		}
		c, vr := cards[id], versions[id]
		if !c.hasSpec {
			return 0, fmt.Errorf("legacy directory task %q is missing spec.md", id)
		}
		specData, err := fs.ReadRegularFile(boardRoot, filepath.Join(boardRoot, filepath.FromSlash(c.specRel)))
		if err != nil {
			return 0, err
		}
		spec, err := normalizeLegacySpec(id, c.state, c.specPath, c.specDoc, specData)
		if err != nil {
			return 0, err
		}
		c.spec = spec
		if err := tx.PutTaskRaw(id, c.state, max(vr.Revision, 1), vr.OperationID, vr.ContractFrozen, c.spec, "null"); err != nil {
			return 0, err
		}
		c.spec = ""
		prog.addDone(1, int64(len(specData)))
		for _, docPath := range slices.Sorted(maps.Keys(c.docs)) {
			data, err := fs.ReadRegularFile(boardRoot, filepath.Join(boardRoot, filepath.FromSlash(c.docs[docPath])))
			if err != nil {
				return 0, err
			}
			if err := tx.PutDocumentNoBump(id, docPath, data); err != nil {
				return 0, err
			}
			prog.addDone(1, int64(len(data)))
		}
		c.docs = nil
	}
	for _, gd := range groupDocs {
		data, err := fs.ReadRegularFile(boardRoot, filepath.Join(boardRoot, filepath.FromSlash(gd.rel)))
		if err != nil {
			return 0, err
		}
		if err := tx.PutGroupDocument(gd.groupID, gd.docPath, data); err != nil {
			return 0, err
		}
		prog.addDone(1, int64(len(data)))
	}
	slices.SortFunc(serviceFiles, func(a, b legacyServiceFile) int { return strings.Compare(a.docPath, b.docPath) })
	for _, sf := range serviceFiles {
		data, err := fs.ReadRegularFile(boardRoot, filepath.Join(boardRoot, ".kander", "groups", serviceGroup, filepath.FromSlash(sf.docPath)))
		if err != nil {
			return 0, err
		}
		if err := migrateServiceGroupFileTx(tx, sf.docPath, data, cards); err != nil {
			return 0, err
		}
		prog.addDone(1, int64(len(data)))
	}
	return len(taskIDs), nil
}

func cutFlatJSON(docPath, prefix string) (string, bool) {
	rest, ok := strings.CutPrefix(docPath, prefix)
	if !ok || !strings.HasSuffix(rest, ".json") || strings.Contains(rest, "/") {
		return "", false
	}
	return strings.TrimSuffix(rest, ".json"), true
}

func decodeAndStoreLegacy[T, S any](data []byte, what string, conv func(T) (S, error), put func(S) error) error {
	val, err := decodeLegacyJSON[T](data, what)
	if err != nil {
		return err
	}
	stored, err := conv(val)
	if err != nil {
		return err
	}
	return put(stored)
}

func migrateServiceGroupFileTx(tx *board.Tx, docPath string, data []byte, cards map[string]*legacyCard) error {
	if id, ok := cutFlatJSON(docPath, "claims/"); ok {
		rec, err := decodeLegacyJSON[claimRecord](data, "legacy claim "+docPath)
		if err != nil {
			return err
		}
		rec.TaskID = cmp.Or(rec.TaskID, id)
		sc, viewJSON, err := storedClaimFromRecord(rec)
		if err != nil {
			return err
		}
		if err := tx.PutClaim(sc); err != nil {
			return err
		}
		if _, exists := cards[rec.TaskID]; exists {
			return tx.SetTaskClaimJSON(rec.TaskID, viewJSON)
		}
		return nil
	}
	if groupID, ok := cutFlatJSON(docPath, "group-claims/"); ok {
		return decodeAndStoreLegacy(data, "legacy group claim "+docPath, func(rec claimRecord) (board.StoredGroupClaim, error) {
			return storedGroupClaimFromRecord(groupID, rec)
		}, tx.PutGroupClaim)
	}
	if _, ok := cutFlatJSON(docPath, "start-orders/"); ok {
		return decodeAndStoreLegacy(data, "legacy start order "+docPath, storedStartOrderFromAPI, tx.PutStartOrder)
	}
	if strings.HasPrefix(docPath, "receipts/") && strings.HasSuffix(docPath, ".json") {
		at := receiptAt{name: docPath, slot: strings.HasPrefix(docPath, "receipts/"+liveReceiptDir+"/")}
		return decodeAndStoreLegacy(data, "legacy receipt "+docPath, func(rec receipt) (board.StoredReceipt, error) {
			return storedReceiptFromRecord(at, rec)
		}, tx.PutReceipt)
	}
	if strings.HasPrefix(docPath, "publication-rosters/") || strings.HasPrefix(docPath, "integration-rosters/") {
		parts := strings.Split(docPath, "/")
		if strings.HasPrefix(docPath, "publication-rosters/") {
			if len(parts) == 6 && parts[4] == "parts" && strings.HasSuffix(parts[5], ".json") {
				if idx, err := strconv.Atoi(strings.TrimSuffix(parts[5], ".json")); err == nil && idx >= 0 {
					return tx.PutRosterPart(rosterKindPublication, strings.Join(parts[:4], "/"), idx, data)
				}
			}
		} else if len(parts) == 7 && parts[6] == "head.json" {
			return tx.PutRosterPart(rosterKindIntegration, strings.Join(parts[:6], "/"), board.RosterHeadPartIndex, data)
		} else if len(parts) == 8 && parts[6] == "parts" && strings.HasSuffix(parts[7], ".json") {
			if idx, err := strconv.Atoi(strings.TrimSuffix(parts[7], ".json")); err == nil && idx >= 0 {
				return tx.PutRosterPart(rosterKindIntegration, strings.Join(parts[:6], "/"), idx, data)
			}
		}
		return nil
	}
	if name, ok := cutFlatJSON(docPath, "outbox/"); ok {
		batch, err := decodeLegacyJSON[stagedOutboxBatch](data, "legacy outbox "+docPath)
		if err != nil {
			return err
		}
		_, err = tx.EnqueueOutbox(cmp.Or(batch.OpID, name), data)
		return err
	}
	return tx.PutGroupDocument(serviceGroup, docPath, data)
}

func scanJSONLFile(root, path string, fn func(line string) error) error {
	data, found, err := fs.ReadRegularFileIfExists(root, path)
	if err != nil || !found {
		return err
	}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		if line := strings.TrimSpace(scanner.Text()); line != "" {
			if err := fn(line); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func listSortedJSONFiles(root, dir string) ([]string, error) {
	entries, err := listDirectoryIfExists(root, dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.Kind == fs.KindFile && strings.HasSuffix(e.Name, ".json") {
			names = append(names, e.Name)
		}
	}
	slices.Sort(names)
	return names, nil
}

func migrateLegacyControlDirTx(tx *board.Tx, projectDir string) error {
	controlDir := filepath.Join(projectDir, "control")
	if exists, err := fs.DirectoryExists(projectDir, controlDir); err != nil || !exists {
		return err
	}
	if err := readOptionalFile(projectDir, filepath.Join(controlDir, "residual-activation.json"), func(data []byte) error {
		return tx.SetMeta("residual_activation", string(data))
	}); err != nil {
		return err
	}
	putImport := func(name string, data []byte) error {
		rec, err := decodeLegacyJSON[importRecord](data, "legacy import record "+name)
		if err != nil || rec.Snapshot == "" {
			return err
		}
		return tx.PutImportRecord(board.StoredImportRecord{Snapshot: rec.Snapshot, Payload: data, ImportedAt: formatOptionalTime(rec.ImportedAt)})
	}
	if err := readOptionalFile(projectDir, filepath.Join(controlDir, "import.json"), func(data []byte) error { return putImport("import.json", data) }); err != nil {
		return err
	}
	if err := forEachJSONFile(projectDir, filepath.Join(controlDir, "imports"), putImport); err != nil {
		return err
	}
	if err := readOptionalFile(projectDir, filepath.Join(controlDir, "policy.json"), func(data []byte) error {
		pol, err := decodeLegacyJSON[api.ProjectPolicy](data, "legacy policy.json")
		if err != nil {
			return err
		}
		return tx.PutPolicy(board.StoredPolicy{Epoch: pol.Epoch, Revision: pol.Revision, ValuesJSON: string(pol.Values), UpdatedAt: formatOptionalTime(pol.UpdatedAt), UpdatedBy: pol.UpdatedBy})
	}); err != nil {
		return err
	}
	if err := scanJSONLFile(projectDir, filepath.Join(controlDir, "policy-audit.jsonl"), func(line string) error {
		rec, err := decodeLegacyJSON[policyAuditRecord]([]byte(line), "legacy policy-audit.jsonl")
		if err != nil {
			return err
		}
		stored := board.StoredPolicyAudit{Attempt: rec.Attempt, Epoch: rec.Epoch, Revision: rec.Revision, Payload: []byte(line), CreatedAt: formatOptionalTime(rec.At)}
		if rec.Void != nil {
			stored.Attempt, stored.Epoch, stored.Revision, stored.VoidAttempt = rec.Void.Attempt, rec.Void.Epoch, rec.Void.Revision, rec.Void.Attempt
		}
		_, err = tx.AppendPolicyAudit(stored)
		return err
	}); err != nil {
		return err
	}
	if err := scanJSONLFile(projectDir, filepath.Join(controlDir, "binding-audit.jsonl"), func(line string) error {
		rec, err := decodeLegacyJSON[bindingAudit]([]byte(line), "legacy binding-audit.jsonl")
		if err != nil {
			return err
		}
		_, err = tx.AppendBindingAudit(board.StoredBindingAudit{Attempt: rec.Attempt, Revision: rec.Revision, VoidAttempt: rec.Void, Payload: []byte(line), CreatedAt: formatOptionalTime(rec.At)})
		return err
	}); err != nil {
		return err
	}
	return forEachJSONFile(projectDir, filepath.Join(controlDir, pendingControlEventsDir), func(name string, data []byte) error {
		_, err := tx.PutPendingControlEvent(strings.TrimSuffix(name, ".json"), data)
		return err
	})
}

const eventResetStateFile = "events-reset-in-progress.json"

type eventResetProgress struct {
	Schema     int    `json:"schema"`
	BackupPath string `json:"backup_path,omitempty"`
	Epoch      string `json:"epoch"`
}

func readEventResetProgress(dataDir string) (eventResetProgress, bool, error) {
	data, found, err := fs.ReadRegularFileIfExists(dataDir, filepath.Join(dataDir, eventResetStateFile))
	if err != nil || !found {
		return eventResetProgress{}, found, err
	}
	p, err := decodeLegacyJSON[eventResetProgress](data, eventResetStateFile)
	if err != nil {
		return eventResetProgress{}, true, err
	}
	if p.Schema != 1 || p.Epoch == "" {
		return eventResetProgress{}, true, fmt.Errorf("invalid %s", eventResetStateFile)
	}
	return p, true, nil
}

func writeEventResetProgress(dataDir string, p eventResetProgress) error {
	p.Schema = 1
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return fs.WriteTextAtomicPrivate(dataDir, filepath.Join(dataDir, eventResetStateFile), string(append(data, '\n')), true)
}

func ResetEvents(options Options) (result ResetEventsResult, err error) {
	dir := options.DataDir
	if !filepath.IsAbs(dir) {
		return result, errors.New("server data directory must be an absolute path")
	}
	if exists, err := fs.DirectoryExists(filepath.Dir(dir), dir); err != nil || !exists {
		return result, cmp.Or(err, errors.New("server data directory "+dir+" does not exist"))
	}
	if err := fs.EnsurePrivateDirectory(filepath.Dir(dir), dir, false); err != nil {
		return result, err
	}
	file, err := fs.OpenLockFile(dir, filepath.Join(dir, servicectl.DataLockName))
	if err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	lock, err := fs.LockExclusiveContext(ctx, file)
	cancel()
	if err != nil {
		file.Close()
		return result, fmt.Errorf("server data directory %s is in use by another kander server: %w", dir, ErrDataDirInUse)
	}
	defer func() { err = errors.Join(err, lock.Unlock(), file.Close()) }()
	now := options.Now
	if now == nil {
		now = time.Now
	}
	var store *eventstore.Store
	progress, found, readErr := readEventResetProgress(dir)
	if readErr != nil {
		return result, fmt.Errorf("read %s: %w (preserving active event store and reset progress)", eventResetStateFile, readErr)
	}
	if found {
		opened, openErr := eventstore.Open(dir, now)
		if openErr != nil {
			return result, fmt.Errorf("resume event store reset for epoch %s: %w (preserving active event store and reset progress)", progress.Epoch, openErr)
		}
		if opened.Epoch() != progress.Epoch {
			activeEpoch := opened.Epoch()
			_ = opened.Close()
			return result, fmt.Errorf("resume event store reset: active epoch %q does not match recorded progress epoch %q (preserving active event store and reset progress)", activeEpoch, progress.Epoch)
		}
		store, result = opened, ResetEventsResult{BackupPath: progress.BackupPath, Epoch: progress.Epoch}
	} else {
		backupPath, freshEpoch, resetErr := eventstore.ResetCorrupt(dir, now().UTC())
		if resetErr != nil {
			return result, resetErr
		}
		if err := writeEventResetProgress(dir, eventResetProgress{BackupPath: backupPath, Epoch: freshEpoch}); err != nil {
			return result, err
		}
		if store, err = eventstore.Open(dir, now); err != nil {
			return result, err
		}
		result = ResetEventsResult{BackupPath: backupPath, Epoch: freshEpoch}
	}
	storeClosed := false
	defer func() {
		if !storeClosed && store != nil {
			err = errors.Join(err, store.Close())
		}
	}()
	reg, _, err := readRegistryState(dir)
	if err != nil {
		return result, err
	}
	projects := reg.Projects
	slices.SortFunc(projects, func(a, b registryProject) int { return strings.Compare(a.ID, b.ID) })
	for _, info := range projects {
		drained, drainErr := drainProjectOutboxOffline(dir, info, store, options.resetEventsFault)
		if drainErr != nil {
			return result, fmt.Errorf("drain outbox for project %s: %w", info.Name, drainErr)
		}
		if drained > 0 {
			result.DrainedProjects++
			result.DrainedEvents += drained
		}
	}
	storeClosed = true
	if err := store.Close(); err != nil {
		return result, err
	}
	_, err = fs.RemoveRegularFileIfExists(dir, filepath.Join(dir, eventResetStateFile))
	return result, err
}

func runFaultHook(fault func(stage, name string) error, stage, name string) error {
	if fault != nil {
		return fault(stage, name)
	}
	return nil
}

func drainProjectOutboxOffline(dataDir string, rp registryProject, store *eventstore.Store, fault func(stage, name string) error) (int, error) {
	info := rp.apiProject()
	root, dbPath := projectRootForDir(dataDir, rp.Dir), projectBoardPathForDir(dataDir, rp.Dir)
	if hasDB, err := fs.RegularFileExists(root, dbPath); err != nil || !hasDB {
		return 0, err
	}
	projStore, err := board.OpenStore(dbPath)
	if err != nil {
		return 0, err
	}
	defer func() { _ = projStore.Close() }()
	var rows []board.StoredOutboxEntry
	if err := projStore.Read(context.Background(), func(r *board.ReadTx) error { rows, err = r.ListOutbox(0); return err }); err != nil {
		return 0, err
	}
	drained := 0
	for _, row := range rows {
		batch, err := decodeLegacyJSON[stagedOutboxBatch](row.Payload, fmt.Sprintf("outbox batch %d", row.Seq))
		if err != nil {
			return drained, err
		}
		opID := cmp.Or(batch.OpID, row.OpID, strconv.FormatInt(row.Seq, 10))
		name := fmt.Sprintf("%020d-%s.json", row.Seq, opID)
		if err := runFaultHook(fault, "before-append", name); err != nil {
			return drained, err
		}
		if len(batch.Events) > 0 {
			records := buildOutboxRecords(info, opID, batch)
			var inserted []api.Event
			if batch.ResetProject {
				inserted, err = store.RecordProjectReset(context.Background(), info.ID, records[0])
			} else {
				inserted, err = store.AppendBatch(context.Background(), records)
			}
			if err != nil {
				return drained, fmt.Errorf("append outbox batch %s: %w", name, err)
			}
			drained += len(inserted)
		}
		if err := projStore.Write(context.Background(), func(tx *board.Tx) error { return tx.DeleteOutbox([]int64{row.Seq}) }); err != nil {
			return drained, fmt.Errorf("remove drained outbox batch %s: %w", name, err)
		}
		if err := runFaultHook(fault, "after-unlink", name); err != nil {
			return drained, err
		}
	}
	return drained, nil
}

func NewMaintainCommand() *cobra.Command {
	var data, project string
	var maintenance, resetEvents bool
	c := &cobra.Command{
		Use:  "maintain",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error {
			return command.Exit(runMaintain(data, project, maintenance, resetEvents))
		},
		PreRunE: func(cmd *cobra.Command, _ []string) error {
			hasProject := cmd.Flags().Changed("project") || strings.TrimSpace(project) != ""
			switch {
			case resetEvents && hasProject:
				return command.Usage("server.maintain_reset_events_project_conflict")
			case !resetEvents && !hasProject:
				return command.Required(cmd, "project")
			case resetEvents && !maintenance:
				return command.Usage("server.maintain_reset_events_requires_maintenance")
			}
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&data, "data", "", "")
	f.StringVar(&project, "project", "", "")
	f.BoolVar(&maintenance, "maintenance", false, "")
	f.BoolVar(&resetEvents, "reset-events", false, "")
	return c
}

func runMaintain(data, project string, maintenance, resetEvents bool) int {
	dir, err := dataDir(data)
	if err != nil {
		return command.Fail(err)
	}
	logOutput := io.Writer(os.Stderr)
	if command.JSON() {
		logOutput = io.Discard
	}
	logger := slog.New(slog.NewJSONHandler(logOutput, nil))
	opts := Options{DataDir: dir, Logger: logger, Version: version.String()}
	failMaintain := func(err error, msg string, attrs ...any) int {
		logger.Error(msg, append(attrs, "error", err)...)
		if command.JSON() {
			return command.Fail(err)
		}
		return 1
	}
	if resetEvents {
		if result, err := ResetEvents(opts); err != nil {
			return failMaintain(err, "offline event store reset failed")
		} else {
			return command.Object(result)
		}
	}
	if result, err := Maintain(opts, project, maintenance); err != nil {
		return failMaintain(err, "offline maintenance failed", "project_name", project, "changed_tasks", result.ChangedTasks)
	} else {
		return command.Object(result)
	}
}
