package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

type importRecord struct {
	Snapshot             string                          `json:"snapshot"`
	Source               string                          `json:"source"`
	Files                int                             `json:"files"`
	Tasks                int                             `json:"tasks"`
	ImportedAt           time.Time                       `json:"imported_at"`
	DefaultedSize        []string                        `json:"defaulted_size,omitempty"`
	Warnings             []api.ImportWarning             `json:"warnings,omitempty"`
	UnfinishedTaskGroups []api.ImportUnfinishedTaskGroup `json:"unfinished_task_groups,omitempty"`
	AddedTasks           int                             `json:"added_tasks,omitzero"`
	ExistingTasks        []string                        `json:"existing_tasks,omitempty"`
	SkippedConflicts     []api.ImportConflict            `json:"skipped_conflicts,omitempty"`
}

func (r importRecord) existing(info api.Project, source string) api.ImportResult {
	result := r.result(info, source)
	result.Existing = true
	return result
}

func (r importRecord) result(info api.Project, source string) api.ImportResult {
	return api.ImportResult{
		Project: info, Source: source, Files: r.Files, Tasks: r.Tasks, Snapshot: r.Snapshot,
		DefaultedSize: r.DefaultedSize, Warnings: r.Warnings, UnfinishedTaskGroups: r.UnfinishedTaskGroups,
		AddedTasks: r.AddedTasks, ExistingTasks: r.ExistingTasks, SkippedConflicts: r.SkippedConflicts,
	}
}

func (s *Server) Import(name, remote, source string) (api.ImportResult, error) {
	return s.ImportContext(context.Background(), name, remote, source)
}

const ImportTimeout = 5 * time.Minute

func (s *Server) ImportContext(ctx context.Context, name, remote, source string) (api.ImportResult, error) {
	return s.ImportWithProgress(ctx, name, remote, source, nil)
}

func (s *Server) ImportWithProgress(ctx context.Context, name, remote, source string, report func(api.ImportProgress)) (result api.ImportResult, err error) {
	return s.importV1Board(ctx, api.ImportRequest{Project: name, Remote: remote, From: source}, report)
}

func checkNoPendingV1Operations(source string) error {
	pendingDir := filepath.Join(source, ".kander", "operations", "pending")
	exists, err := fs.DirectoryExists(source, pendingDir)
	if err != nil || !exists {
		return err
	}
	entries, err := fs.ListDirectory(source, pendingDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Kind == fs.KindFile && strings.HasSuffix(entry.Name, ".json") {
			return importRejected("source board has unfinished transactions in .kander/operations/pending; recover the source board first")
		}
	}
	return nil
}

var v1RequiredStateDirectories = []string{
	"backlog",
	"todo",
	"working",
	"review",
	"done",
	"archived",
	"trash",
}

func checkV1StateDirectories(source string) error {
	for _, state := range v1RequiredStateDirectories {
		exists, err := fs.DirectoryExists(source, filepath.Join(source, state))
		if err != nil {
			return err
		}
		if !exists {
			return importRejected("source board is missing the directory " + state)
		}
	}
	return nil
}

func (s *Server) importV1Board(ctx context.Context, req api.ImportRequest, report func(api.ImportProgress)) (result api.ImportResult, err error) {
	defer func() {
		if err != nil {
			s.logImportFailure(req.Project, err)
		}
	}()
	progress := newImportEmitter(report)
	defer progress.stop()
	progress.phase(api.ImportPhaseLock)
	source, err := filepath.Abs(req.From)
	if err != nil {
		return api.ImportResult{}, err
	}
	if importPathsOverlap(source, s.data) {
		return api.ImportResult{}, apiError(api.CodeInvalidRequest, "source board and server data directories must not overlap")
	}
	if err := checkV1StateDirectories(source); err != nil {
		return api.ImportResult{}, err
	}
	if err := s.importCheckpoint("recovered"); err != nil {
		return api.ImportResult{}, err
	}
	return s.importPreparedSource(ctx, req, source, source, nil, progress)
}

func (s *Server) importPreparedSource(ctx context.Context, req api.ImportRequest, source, displaySource string, upload *treeScan, progress *importEmitter) (result api.ImportResult, err error) {
	if err := ctx.Err(); err != nil {
		return result, s.classifyImportCancel(err, ctx, nil)
	}
	if !api.ValidProjectName(req.Project) {
		return result, apiError(api.CodeInvalidRequest, "invalid project name: "+api.ProjectNameRule)
	}
	if req.Remote != "" && !api.SafeGitRemote(req.Remote) {
		return result, apiError(api.CodeInvalidRequest, "Git remote must not contain credentials or query parameters")
	}
	var lockedProj *project
	if existing, existsErr := s.projectByName(req.Project); existsErr == nil {
		if lockedProj, err = s.project(existing.ID); err != nil {
			return result, err
		}
		lockedProj.maintenance.Lock()
		defer lockedProj.maintenance.Unlock()
	} else if !api.IsCode(existsErr, api.CodeNotFound) {
		return result, existsErr
	}

	uploaded := upload != nil
	var snap board.V1DirectorySnapshot
	scanSource := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := checkNoPendingV1Operations(source); err != nil {
			return err
		}
		progress.phase(api.ImportPhaseScan)
		s, err := board.ReadV1Directory(ctx, source, progress.counter(api.ImportPhaseScan, 0))
		if err != nil {
			var be *board.Error
			if errors.As(err, &be) && be.Code == "board.transaction_pending" {
				return importRejected("source board has unfinished transactions in .kander/operations/pending; recover the source board first")
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return importRejected(sourcePaths(err.Error(), source, displaySource))
		}
		snap = s
		return nil
	}
	if !uploaded {
		lockWait, cancelLockWait := context.WithTimeout(ctx, s.importLockWait)
		err = board.WithImportSnapshot(lockWait, source, scanSource)
		err = s.classifyImportCancel(err, ctx, lockWait)
		cancelLockWait()
	} else {
		err = s.classifyImportCancel(scanSource(), ctx, nil)
	}
	if err != nil {
		return result, err
	}

	for path := range snap.SharedFiles {
		if group, _, ok := sharedRecordLocation(path); ok && group == serviceGroup {
			return result, importRejected("service control records cannot be imported from a v1 board")
		}
	}
	info, _, err := s.register(api.RegisterProject{Name: req.Project, Remote: req.Remote}, registerMeta{ctx: ctx})
	if err != nil {
		return result, err
	}
	p, err := s.project(info.ID)
	if err != nil {
		return result, err
	}
	if lockedProj != p {
		p.maintenance.Lock()
		defer p.maintenance.Unlock()
	}
	if err := p.lockBoard(); err != nil {
		return result, err
	}
	defer p.unlockBoard()
	snapshotKey := snap.Digest
	if uploaded && upload.digest != "" && len(snap.Remnants) == 0 {
		snapshotKey = upload.digest
	}

	var committed importRecord
	var repeated bool
	origin := eventOriginOf(ctx)
	if ctx == nil || ctx.Value(eventOriginKey{}) == nil {
		origin = serverEventOrigin
	}
	actor := resolveEventActor(ctx, "server")

	txErr := p.writeImportTx(ctx, func(tx *board.Tx) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		previous, err := p.readImportRecordTx(&tx.ReadTx, snapshotKey)
		if err != nil {
			return err
		}
		if previous.Snapshot != "" {
			repeated = true
			result = previous.existing(info, displaySource)
			if uploaded && previous.Source != displaySource {
				for i := range result.Warnings {
					result.Warnings[i].Message = sourcePaths(result.Warnings[i].Message, previous.Source, displaySource)
				}
			}
			return nil
		}

		plan, err := planSQLiteImport(&tx.ReadTx, snap, req.SkipConflicts)
		if err != nil {
			return err
		}

		progress.phaseCounts(api.ImportPhaseCopy, 0, snap.FileCount, 0, snap.TotalBytes)
		doneFiles := 0
		var doneBytes int64
		stepCopy := func(n int64) error {
			if err := s.importCheckpoint("copying"); err != nil {
				return err
			}
			doneFiles++
			doneBytes += n
			return nil
		}
		for _, id := range plan.addedCards {
			if err := ctx.Err(); err != nil {
				return err
			}
			card := snap.Cards[id]
			rev := card.Revision
			if rev == 0 {
				rev = 1
			}
			if err := stepCopy(card.SpecRawBytes); err != nil {
				return err
			}
			if err := tx.PutTaskRaw(id, card.State, rev, card.OperationID, card.ContractFrozen, card.Spec, "null"); err != nil {
				return err
			}
			progress.count(api.ImportPhaseCopy, doneFiles, snap.FileCount, doneBytes, snap.TotalBytes)
			for _, docPath := range slices.Sorted(maps.Keys(card.Documents)) {
				if docPath == "spec.md" {
					continue
				}
				if err := stepCopy(int64(len(card.Documents[docPath]))); err != nil {
					return err
				}
				if err := tx.PutDocumentNoBump(id, docPath, card.Documents[docPath]); err != nil {
					return err
				}
				progress.count(api.ImportPhaseCopy, doneFiles, snap.FileCount, doneBytes, snap.TotalBytes)
			}
		}
		for _, rel := range slices.Sorted(maps.Keys(snap.SharedFiles)) {
			if err := ctx.Err(); err != nil {
				return err
			}
			key := board.ImportRecord(rel)
			if !plan.copyRecords[key] {
				continue
			}
			groupID, docPath, ok := sharedRecordLocation(rel)
			if !ok {
				continue
			}
			if err := stepCopy(int64(len(snap.SharedFiles[rel]))); err != nil {
				return err
			}
			if err := tx.PutGroupDocument(groupID, docPath, snap.SharedFiles[rel]); err != nil {
				return err
			}
			progress.count(api.ImportPhaseCopy, doneFiles, snap.FileCount, doneBytes, snap.TotalBytes)
		}
		progress.count(api.ImportPhaseCopy, snap.FileCount, snap.FileCount, snap.TotalBytes, snap.TotalBytes)
		if err := s.importCheckpoint("copied"); err != nil {
			return err
		}

		progress.phase(api.ImportPhaseVerify)
		progress.phase(api.ImportPhaseCheck)
		check, err := tx.CheckBoardForImportProblems()
		if err != nil {
			return err
		}
		if len(check.Blocking) > 0 {
			if uploaded {
				return importRejected(fmt.Sprintf("staged board from %q fails check; nothing was published; %s", displaySource, importCheckHint))
			}
			problems := make([]string, len(check.Blocking))
			for i, line := range check.Blocking {
				problems[i] = sourcePaths(line, source, displaySource)
			}
			return importRejected("staged board fails check; nothing was published: " + strings.Join(problems, "; ") + "; " + importCheckHint)
		}
		var warnings []api.ImportWarning
		for _, rem := range snap.Remnants {
			warnings = append(warnings, formatRemnantWarning(rem))
		}
		for _, f := range check.Warnings {
			warnings = append(warnings, api.ImportWarning{
				TaskIDs: f.TaskIDs,
				Message: sourcePaths(f.Message, source, displaySource),
			})
		}

		unfinishedGroups, err := collectImportUnfinishedTaskGroups(&tx.ReadTx, snap)
		if err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}
		progress.phase(api.ImportPhasePublish)
		if err := s.importCheckpoint("prepared"); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.closing.Load() {
			return closingError()
		}
		now := p.server.now()
		rec := importRecord{
			Snapshot:             snapshotKey,
			Source:               displaySource,
			Files:                snap.FileCount,
			Tasks:                plan.tasks,
			ImportedAt:           now,
			DefaultedSize:        plan.defaultedSize,
			Warnings:             warnings,
			UnfinishedTaskGroups: unfinishedGroups,
			ExistingTasks:        plan.existingCards,
			SkippedConflicts:     plan.skipped,
		}
		if plan.merge {
			rec.AddedTasks = len(plan.addedCards)
		}
		recBytes, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		if err := tx.PutImportRecord(board.StoredImportRecord{
			Snapshot:   snapshotKey,
			Payload:    recBytes,
			ImportedAt: now.UTC().Format(time.RFC3339Nano),
		}); err != nil {
			return err
		}
		ev, err := newProjectImportedEvent(p.info, rec, origin, actor, now)
		if err != nil {
			return err
		}
		if err := p.stageOutboxBatchWithOptions(tx, "import:"+snapshotKey, []api.Event{ev}, true); err != nil {
			return err
		}
		committed = rec
		return nil
	})
	if txErr != nil {
		return result, s.classifyImportCancel(txErr, ctx, nil)
	}
	if repeated {
		return result, nil
	}
	p.importPublished()
	result = committed.result(info, displaySource)
	p.log().Info("board imported", "files", result.Files, "tasks", result.Tasks, "added_tasks", result.AddedTasks, "snapshot", result.Snapshot, "defaulted_size", len(result.DefaultedSize), "warnings", len(result.Warnings))
	return result, nil
}

func (p *project) readImportRecordTx(r *board.ReadTx, snapshot string) (importRecord, error) {
	stored, found, err := r.GetImportRecord(snapshot)
	if err != nil || !found {
		return importRecord{}, err
	}
	var rec importRecord
	if err := json.Unmarshal(stored.Payload, &rec); err != nil {
		return importRecord{}, errors.Join(errors.New("import record "+snapshot+" is damaged"), err)
	}
	return rec, nil
}

func (p *project) readImportRecord(snapshot string) (importRecord, error) {
	var rec importRecord
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		var e error
		rec, e = p.readImportRecordTx(r, snapshot)
		return e
	})
	return rec, err
}

func formatRemnantWarning(rem board.V1AtomicRemnant) api.ImportWarning {
	taskIDs := []string{}
	parts := strings.Split(rem.Path, "/")
	if len(parts) >= 3 && !strings.EqualFold(parts[0], ".kander") {
		if id, err := board.NormalizeTaskID(parts[1]); err == nil {
			taskIDs = []string{id}
		}
	}
	var msg string
	switch {
	case !rem.TargetExists:
		msg = config.Text("server.import_remnant_missing", rem.Path, rem.Target)
	case rem.Same:
		msg = config.Text("server.import_remnant_same", rem.Path, rem.Target)
	default:
		msg = config.Text("server.import_remnant_different", rem.Path, rem.Target)
	}
	return api.ImportWarning{TaskIDs: taskIDs, Message: msg}
}

const importCheckHint = "fix these cards on the source or destination board, or wait until no review or agent writes to the source, then import again"

func importRejected(message string) error {
	return apiError(api.CodeBoardRejected, message)
}

func sourcePaths(text, staging, source string) string {
	if staging == "" {
		return text
	}
	return strings.NewReplacer(quotedPath(staging), quotedPath(source), staging, source).Replace(text)
}

func quotedPath(path string) string {
	q := strconv.Quote(path)
	return q[1 : len(q)-1]
}

func (p *project) importPublished() {
	clear(p.starts)
	p.openOrders = nil
}

func (s *Server) importCheckpoint(step string) error {
	if s.importFault != nil {
		return s.importFault(step)
	}
	return nil
}

func importPathsOverlap(first, second string) bool {
	contains := func(parent, child string) bool {
		rel, err := filepath.Rel(parent, child)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return contains(first, second) || contains(second, first)
}

func collectImportUnfinishedTaskGroups(r *board.ReadTx, snap board.V1DirectorySnapshot) ([]api.ImportUnfinishedTaskGroup, error) {
	sourceGroups := map[string]bool{}
	for _, card := range snap.Cards {
		if card.State == "done" || card.State == "archived" || card.State == "trash" {
			continue
		}
		if !board.IsLegacyGroupCard(card.Spec) {
			continue
		}
		groups := board.LegacyGroupIDsOf(card.Spec)
		if len(groups) == 0 {
			sourceGroups[""] = true
		} else {
			for _, g := range groups {
				sourceGroups[g] = true
			}
		}
	}
	if len(sourceGroups) == 0 {
		return nil, nil
	}
	view, err := r.BoardView()
	if err != nil {
		return nil, err
	}
	var out []api.ImportUnfinishedTaskGroup
	for _, g := range view.UnfinishedLegacyTaskGroups() {
		if !sourceGroups[g.GroupID] {
			continue
		}
		out = append(out, api.ImportUnfinishedTaskGroup{
			GroupID:           g.GroupID,
			UnfinishedMembers: g.UnfinishedMembers,
			ReferencingTasks:  g.ReferencingTasks,
		})
	}
	return out, nil
}
