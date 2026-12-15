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
	defer func() { err = errors.Join(err, service.Close()) }()
	info, err := service.projectByName(project)
	if err != nil {
		return result, err
	}
	p, err := service.project(info.ID)
	if err != nil {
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

func (p *project) migrateV2BetaBoard(acknowledged bool) (int, error) {
	if !acknowledged {
		return 0, fmt.Errorf("project %s uses the legacy v2-beta file layout; rerun with `kander server maintain --project %s --maintenance` to migrate to project.sqlite", p.info.Name, p.info.Name)
	}
	legacyBoardDir := filepath.Join(p.root, "board")
	if err := checkNoPendingV1Operations(legacyBoardDir); err != nil {
		return 0, fmt.Errorf("cannot migrate project %s: %w", p.info.Name, err)
	}
	if found, err := fs.RegularFileExists(p.root, filepath.Join(p.root, "control", "import-pending.json")); err != nil {
		return 0, err
	} else if found {
		return 0, fmt.Errorf("cannot migrate project %s: unfinished control/import-pending.json exists", p.info.Name)
	}
	backupDir := filepath.Join(p.root, "board.v2-legacy")
	if exists, err := fs.DirectoryExists(p.root, backupDir); err != nil {
		return 0, err
	} else if exists {
		return 0, fmt.Errorf("cannot migrate project %s: backup directory %s already exists", p.info.Name, backupDir)
	}
	tmpPath := p.dbPath + ".tmp"
	cleanupTmp := func() {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			_ = os.Remove(tmpPath + suffix)
		}
	}
	cleanupTmp()
	tmpStore, err := board.OpenStore(tmpPath)
	if err != nil {
		cleanupTmp()
		return 0, fmt.Errorf("create temporary project database: %w", err)
	}
	tmpStore.WithClock(p.server.now)
	closed := false
	defer func() {
		if !closed {
			_ = tmpStore.Close()
			cleanupTmp()
		}
	}()
	var migratedTasks int
	if err := tmpStore.Write(context.Background(), func(tx *board.Tx) error {
		var err error
		if migratedTasks, err = migrateLegacyBoardTreeTx(tx, legacyBoardDir); err != nil {
			return err
		}
		return migrateLegacyControlDirTx(tx, p.root)
	}); err != nil {
		return 0, fmt.Errorf("migrate legacy project %s: %w", p.info.Name, err)
	}
	if err := tmpStore.Checkpoint(context.Background()); err != nil {
		return 0, fmt.Errorf("checkpoint migrated database: %w", err)
	}
	if err := tmpStore.IntegrityCheck(context.Background()); err != nil {
		return 0, fmt.Errorf("verify migrated database: %w", err)
	}
	closed = true
	if err := tmpStore.Close(); err != nil {
		cleanupTmp()
		return 0, fmt.Errorf("close migrated database: %w", err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(tmpPath + suffix)
	}
	if err := os.Rename(tmpPath, p.dbPath); err != nil {
		cleanupTmp()
		return 0, fmt.Errorf("publish migrated database: %w", err)
	}
	if err := os.Rename(legacyBoardDir, backupDir); err != nil {
		return migratedTasks, fmt.Errorf("migrated project.sqlite is published, but renaming legacy board to %s failed: %w", backupDir, err)
	}
	return migratedTasks, nil
}

type legacyVersionRecord struct {
	Revision       uint64 `json:"revision"`
	OperationID    string `json:"operation_id,omitempty"`
	ContractFrozen bool   `json:"contract_frozen,omitempty"`
}

type legacyCard struct {
	id, state, spec   string
	docs              map[string][]byte
	hasSpec, fromFile bool
}

func migrateLegacyBoardTreeTx(tx *board.Tx, boardRoot string) (int, error) {
	var allFiles []string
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
					allFiles = append(allFiles, slash)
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
	slices.Sort(allFiles)
	versions, cards := map[string]legacyVersionRecord{}, map[string]*legacyCard{}
	var serviceFiles []string
	var groupDocs [][3]string
	for _, rel := range allFiles {
		top, rest, hasSlash := strings.Cut(rel, "/")
		if strings.EqualFold(top, ".kander") {
			if id, ok := cutFlatJSON(rel, ".kander/versions/"); ok {
				data, err := fs.ReadRegularFile(boardRoot, filepath.Join(boardRoot, filepath.FromSlash(rel)))
				if err != nil {
					return 0, err
				}
				var vr legacyVersionRecord
				if err := json.Unmarshal(data, &vr); err != nil {
					return 0, fmt.Errorf("decode version record %s: %w", rel, err)
				}
				versions[id] = vr
			} else if gRest, ok := strings.CutPrefix(rel, ".kander/groups/"); ok {
				if groupID, docPath, ok := strings.Cut(gRest, "/"); ok && docPath != "" {
					if groupID == serviceGroup {
						serviceFiles = append(serviceFiles, docPath)
					} else {
						groupDocs = append(groupDocs, [3]string{groupID, docPath, rel})
					}
				}
			} else if iRest, ok := strings.CutPrefix(rel, ".kander/issue-results/v1/"); ok && iRest != "" && iRest != "lock" && !strings.HasSuffix(iRest, "/lock") {
				groupDocs = append(groupDocs, [3]string{board.V1IssueResultsGroup, iRest, rel})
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
			data, err := fs.ReadRegularFile(boardRoot, filepath.Join(boardRoot, filepath.FromSlash(rel)))
			if err != nil {
				return 0, err
			}
			if !utf8.Valid(data) {
				return 0, fmt.Errorf("legacy task %q is not valid UTF-8", id)
			}
			spec := string(data)
			if _, defaulted := board.ImportCardDetails(board.Entry{TaskID: id, State: top, Kind: "small", Path: rel, Document: rel}, data); defaulted != "" {
				spec = defaulted
			}
			cards[id] = &legacyCard{id: id, state: top, spec: spec, hasSpec: true, fromFile: true, docs: map[string][]byte{}}
			continue
		}
		id, err := board.NormalizeTaskID(name)
		if err != nil {
			continue
		}
		c := cards[id]
		if c == nil {
			c = &legacyCard{id: id, state: top, docs: map[string][]byte{}}
			cards[id] = c
		} else if c.state != top || c.fromFile {
			return 0, fmt.Errorf("duplicate legacy task card %q", id)
		}
		data, err := fs.ReadRegularFile(boardRoot, filepath.Join(boardRoot, filepath.FromSlash(rel)))
		if err != nil {
			return 0, err
		}
		if subPath == "spec.md" {
			if !utf8.Valid(data) {
				return 0, fmt.Errorf("legacy task %q spec.md is not valid UTF-8", id)
			}
			c.spec, c.hasSpec = string(data), true
		} else {
			c.docs[subPath] = data
		}
	}
	taskIDs := slices.Sorted(maps.Keys(cards))
	for _, id := range taskIDs {
		c, vr := cards[id], versions[id]
		if !c.hasSpec {
			return 0, fmt.Errorf("legacy directory task %q is missing spec.md", id)
		}
		if err := tx.PutTaskRaw(id, c.state, max(vr.Revision, 1), vr.OperationID, vr.ContractFrozen, c.spec, "null"); err != nil {
			return 0, err
		}
		for _, docPath := range slices.Sorted(maps.Keys(c.docs)) {
			if err := tx.PutDocumentNoBump(id, docPath, c.docs[docPath]); err != nil {
				return 0, err
			}
		}
	}
	for _, gd := range groupDocs {
		data, err := fs.ReadRegularFile(boardRoot, filepath.Join(boardRoot, filepath.FromSlash(gd[2])))
		if err != nil {
			return 0, err
		}
		if err := tx.PutGroupDocument(gd[0], gd[1], data); err != nil {
			return 0, err
		}
	}
	slices.Sort(serviceFiles)
	for _, docPath := range serviceFiles {
		data, err := fs.ReadRegularFile(boardRoot, filepath.Join(boardRoot, ".kander", "groups", serviceGroup, filepath.FromSlash(docPath)))
		if err != nil {
			return 0, err
		}
		if err := migrateServiceGroupFileTx(tx, docPath, data, cards); err != nil {
			return 0, err
		}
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

func migrateServiceGroupFileTx(tx *board.Tx, docPath string, data []byte, cards map[string]*legacyCard) error {
	if id, ok := cutFlatJSON(docPath, "claims/"); ok {
		var rec claimRecord
		if err := json.Unmarshal(data, &rec); err != nil {
			return fmt.Errorf("decode legacy claim %s: %w", docPath, err)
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
		var rec claimRecord
		if err := json.Unmarshal(data, &rec); err != nil {
			return fmt.Errorf("decode legacy group claim %s: %w", docPath, err)
		}
		sc, err := storedGroupClaimFromRecord(groupID, rec)
		if err != nil {
			return err
		}
		return tx.PutGroupClaim(sc)
	}
	if _, ok := cutFlatJSON(docPath, "start-orders/"); ok {
		var order api.StartOrder
		if err := json.Unmarshal(data, &order); err != nil {
			return fmt.Errorf("decode legacy start order %s: %w", docPath, err)
		}
		so, err := storedStartOrderFromAPI(order)
		if err != nil {
			return err
		}
		return tx.PutStartOrder(so)
	}
	if strings.HasPrefix(docPath, "receipts/") && strings.HasSuffix(docPath, ".json") {
		var rec receipt
		if err := json.Unmarshal(data, &rec); err != nil {
			return fmt.Errorf("decode legacy receipt %s: %w", docPath, err)
		}
		sr, err := storedReceiptFromRecord(receiptAt{name: docPath, slot: strings.HasPrefix(docPath, "receipts/"+liveReceiptDir+"/")}, rec)
		if err != nil {
			return err
		}
		return tx.PutReceipt(sr)
	}
	if strings.HasPrefix(docPath, "publication-rosters/") {
		parts := strings.Split(docPath, "/")
		if len(parts) == 6 && parts[4] == "parts" && strings.HasSuffix(parts[5], ".json") {
			if idx, err := strconv.Atoi(strings.TrimSuffix(parts[5], ".json")); err == nil && idx >= 0 {
				return tx.PutRosterPart(rosterKindPublication, strings.Join(parts[:4], "/"), idx, data)
			}
		}
		return nil
	}
	if strings.HasPrefix(docPath, "integration-rosters/") {
		parts := strings.Split(docPath, "/")
		if len(parts) == 7 && parts[6] == "head.json" {
			return tx.PutRosterPart(rosterKindIntegration, strings.Join(parts[:6], "/"), board.RosterHeadPartIndex, data)
		}
		if len(parts) == 8 && parts[6] == "parts" && strings.HasSuffix(parts[7], ".json") {
			if idx, err := strconv.Atoi(strings.TrimSuffix(parts[7], ".json")); err == nil && idx >= 0 {
				return tx.PutRosterPart(rosterKindIntegration, strings.Join(parts[:6], "/"), idx, data)
			}
		}
		return nil
	}
	if name, ok := cutFlatJSON(docPath, "outbox/"); ok {
		var batch stagedOutboxBatch
		if err := json.Unmarshal(data, &batch); err != nil {
			return fmt.Errorf("decode legacy outbox %s: %w", docPath, err)
		}
		_, err := tx.EnqueueOutbox(cmp.Or(batch.OpID, name), data)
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
	if data, found, err := fs.ReadRegularFileIfExists(projectDir, filepath.Join(controlDir, "residual-activation.json")); err != nil {
		return err
	} else if found {
		if err := tx.SetMeta("residual_activation", string(data)); err != nil {
			return err
		}
	}
	migrateImportFile := func(path string) error {
		data, found, err := fs.ReadRegularFileIfExists(projectDir, path)
		if err != nil || !found {
			return err
		}
		var rec importRecord
		if err := json.Unmarshal(data, &rec); err != nil {
			return fmt.Errorf("decode legacy import record %s: %w", filepath.Base(path), err)
		}
		if rec.Snapshot == "" {
			return nil
		}
		return tx.PutImportRecord(board.StoredImportRecord{Snapshot: rec.Snapshot, Payload: data, ImportedAt: formatOptionalTime(rec.ImportedAt)})
	}
	if err := migrateImportFile(filepath.Join(controlDir, "import.json")); err != nil {
		return err
	}
	importsDir := filepath.Join(controlDir, "imports")
	names, err := listSortedJSONFiles(projectDir, importsDir)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := migrateImportFile(filepath.Join(importsDir, name)); err != nil {
			return err
		}
	}
	if data, found, err := fs.ReadRegularFileIfExists(projectDir, filepath.Join(controlDir, "policy.json")); err != nil {
		return err
	} else if found {
		var pol api.ProjectPolicy
		if err := json.Unmarshal(data, &pol); err != nil {
			return fmt.Errorf("decode legacy policy.json: %w", err)
		}
		if err := tx.PutPolicy(board.StoredPolicy{Epoch: pol.Epoch, Revision: pol.Revision, ValuesJSON: string(pol.Values), UpdatedAt: formatOptionalTime(pol.UpdatedAt), UpdatedBy: pol.UpdatedBy}); err != nil {
			return err
		}
	}
	if err := scanJSONLFile(projectDir, filepath.Join(controlDir, "policy-audit.jsonl"), func(line string) error {
		var rec policyAuditRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return fmt.Errorf("decode legacy policy-audit.jsonl: %w", err)
		}
		stored := board.StoredPolicyAudit{Attempt: rec.Attempt, Epoch: rec.Epoch, Revision: rec.Revision, Payload: []byte(line), CreatedAt: formatOptionalTime(rec.At)}
		if rec.Void != nil {
			stored.Attempt, stored.Epoch, stored.Revision, stored.VoidAttempt = rec.Void.Attempt, rec.Void.Epoch, rec.Void.Revision, rec.Void.Attempt
		}
		_, err := tx.AppendPolicyAudit(stored)
		return err
	}); err != nil {
		return err
	}
	if err := scanJSONLFile(projectDir, filepath.Join(controlDir, "binding-audit.jsonl"), func(line string) error {
		var rec bindingAudit
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			return fmt.Errorf("decode legacy binding-audit.jsonl: %w", err)
		}
		_, err := tx.AppendBindingAudit(board.StoredBindingAudit{Attempt: rec.Attempt, Revision: rec.Revision, VoidAttempt: rec.Void, Payload: []byte(line), CreatedAt: formatOptionalTime(rec.At)})
		return err
	}); err != nil {
		return err
	}
	pendingDir := filepath.Join(controlDir, pendingControlEventsDir)
	if names, err = listSortedJSONFiles(projectDir, pendingDir); err != nil {
		return err
	}
	for _, name := range names {
		data, err := fs.ReadRegularFile(projectDir, filepath.Join(pendingDir, name))
		if err != nil {
			return err
		}
		if _, err := tx.PutPendingControlEvent(strings.TrimSuffix(name, ".json"), data); err != nil {
			return err
		}
	}
	return nil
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
	var p eventResetProgress
	if err := json.Unmarshal(data, &p); err != nil {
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
	if exists, err := fs.DirectoryExists(filepath.Dir(dir), dir); err != nil {
		return result, err
	} else if !exists {
		return result, errors.New("server data directory " + dir + " does not exist")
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
	projects, err := readRegistry(dir)
	if err != nil {
		return result, err
	}
	slices.SortFunc(projects, func(a, b api.Project) int { return strings.Compare(a.ID, b.ID) })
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

func drainProjectOutboxOffline(dataDir string, info api.Project, store *eventstore.Store, fault func(stage, name string) error) (int, error) {
	root, dbPath := projectRoot(dataDir, info.Name), projectBoardPath(dataDir, info.Name)
	if hasDB, err := fs.RegularFileExists(root, dbPath); err != nil || !hasDB {
		return 0, err
	}
	projStore, err := board.OpenStore(dbPath)
	if err != nil {
		return 0, err
	}
	defer func() { _ = projStore.Close() }()
	var rows []board.StoredOutboxEntry
	if err := projStore.Read(context.Background(), func(r *board.ReadTx) error {
		rows, err = r.ListOutbox(0)
		return err
	}); err != nil {
		return 0, err
	}
	drained := 0
	for _, row := range rows {
		var batch stagedOutboxBatch
		if err := json.Unmarshal(row.Payload, &batch); err != nil {
			return drained, fmt.Errorf("read outbox batch %d: %w", row.Seq, err)
		}
		opID := cmp.Or(batch.OpID, row.OpID, strconv.FormatInt(row.Seq, 10))
		name := fmt.Sprintf("%020d-%s.json", row.Seq, opID)
		if fault != nil {
			if err := fault("before-append", name); err != nil {
				return drained, err
			}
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
		if fault != nil {
			if err := fault("after-unlink", name); err != nil {
				return drained, err
			}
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
	}
	c.PreRunE = func(*cobra.Command, []string) error {
		hasProject := c.Flags().Changed("project") || strings.TrimSpace(project) != ""
		switch {
		case resetEvents && hasProject:
			return command.UsageText("--reset-events and --project cannot be used together")
		case !resetEvents && !hasProject:
			return command.Required(c, "project")
		case resetEvents && !maintenance:
			return command.UsageText("--reset-events requires --maintenance")
		}
		return nil
	}
	c.Flags().StringVar(&data, "data", "", "")
	c.Flags().StringVar(&project, "project", "", "")
	c.Flags().BoolVar(&maintenance, "maintenance", false, "")
	c.Flags().BoolVar(&resetEvents, "reset-events", false, "")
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
		result, err := ResetEvents(opts)
		if err != nil {
			return failMaintain(err, "offline event store reset failed")
		}
		return command.Object(result)
	}
	result, err := Maintain(opts, project, maintenance)
	if err != nil {
		return failMaintain(err, "offline maintenance failed", "project_name", project, "changed_tasks", result.ChangedTasks)
	}
	return command.Object(result)
}
