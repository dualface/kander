package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/server/taskindex"
	"github.com/dualface/kander/v2/internal/statemachine/boardrecovery"
)

const (
	indexIOTimeout    = 2 * time.Minute
	indexRetryInitial = time.Second
	indexRetryMax     = time.Minute
	indexLogInterval  = 10 * time.Minute
)

func rebuildingError() *api.Error {
	return apiError(api.CodeIndexRebuilding, i18n.Text("en", "remote.error_index_rebuilding"))
}

// indexPublication is attached to board write producers. It uses the actual
// commit set, not the request's task ID, because group and review operations
// may change multiple cards. Claim-only transactions have no card revision.
func (p *project) indexPublication(changes board.TransactionChanges, err error) {
	for _, id := range changes.Tasks {
		p.markIndexTask(id)
	}
	// Claim records are producer-owned control files inside the board journal.
	claims := filepath.ToSlash(filepath.Dir(claimPath("task"))) + "/"
	claims = strings.TrimPrefix(claims, "board/")
	outbox := outboxBoardPrefix()
	for _, name := range changes.Files {
		slashed := filepath.ToSlash(name)
		if strings.HasPrefix(slashed, outbox) {
			p.outboxPending = true
		}
		relative, ok := strings.CutPrefix(slashed, claims)
		if ok {
			id, ok := strings.CutSuffix(relative, ".json")
			if ok && !strings.Contains(id, "/") {
				p.markIndexTask(id)
			}
		}
	}
	if err != nil && p.index != nil {
		p.invalidateIndex(err)
	}
}

func (p *project) markIndexTask(id string) {
	if p.index == nil {
		return // Startup will reconcile every row after settling the leases.
	}
	if p.indexDirty == nil {
		p.indexDirty = map[string]struct{}{}
	}
	p.indexDirty[id] = struct{}{}
}

// lockBoard takes mu for board access. Check closure and import failure after
// acquiring it so an already queued request cannot reach the board.
func (p *project) lockBoard() error {
	return p.lockBoardOnWait(nil)
}

// With a wait observer, TryLock is the acquisition itself. On contention
// the request is committed to the blocking path before it signals the test.
func (p *project) lockBoardOnWait(onWait func()) error {
	if onWait == nil || !p.mu.TryLock() {
		if onWait != nil {
			onWait()
		}
		p.mu.Lock()
	}
	if p.server.closing.Load() {
		p.mu.Unlock()
		return closingError()
	}
	if p.importBroken {
		p.mu.Unlock()
		return apiError(api.CodeNotReady, "project "+p.info.Name+" has an unfinished board import; restart the server to recover it")
	}
	return nil
}

// unlockBoard is the publication barrier for every project operation. Its
// caller still holds the project lock, so readers cannot see committed files
// paired with stale index rows, even when an operation returns a domain error.
func (p *project) unlockBoard() {
	defer p.mu.Unlock()
	importLockedAt := p.takeImportPause()
	if importLockedAt.IsZero() && len(p.indexDirty) == 0 && !p.indexFull && !p.indexRebuilding.Load() && !p.outboxPending {
		return
	}
	// A closure, because the lease pause below can create the map.
	defer func() { clear(p.indexDirty) }()
	if p.importBroken {
		// Project the phase before the import failure was latched.
		state := p.recoveryState(false, false)
		state.Phase = boardrecovery.ProjectPhaseReady
		if p.indexRebuilding.Load() {
			state.Phase = boardrecovery.ProjectPhaseRebuilding
		}
		state.IndexValid = state.Phase == boardrecovery.ProjectPhaseReady && p.index != nil
		next, ok := boardRecoveryStep(state, boardrecovery.MarkImportBroken{}, boardrecovery.Params{})
		if !ok || next.Phase != boardrecovery.ProjectPhaseBroken || next.IndexValid {
			p.invalidateIndex(errors.New("board recovery kernel refused broken import"))
			return
		}
		p.indexRebuilding.Store(!next.IndexValid)
		if next.WorkerActive {
			p.wakeIndexRebuild()
		}
		return
	}
	if p.indexFull {
		p.indexFull = false
		if err := p.reconcileIndex(); err != nil {
			p.invalidateIndex(err)
		} else {
			clear(p.indexDirty)
			if !p.recoveryLeasePending {
				if p.indexRebuilding.Load() && p.indexWake != nil {
					if next, ok := boardRecoveryStep(p.recoveryState(false, false), boardrecovery.FullImportReconciled{}, boardrecovery.Params{}); ok {
						p.indexRebuilding.Store(next.Phase == boardrecovery.ProjectPhaseRebuilding)
					}
				} else if !p.importBroken {
					p.indexRebuilding.Store(false)
				}
			}
			p.wakeIndexRebuild()
		}
	}
	// After the full reconciliation, so the pause covers it too, and before
	// the refresh, which publishes the rows of the claims it rewrites.
	if !importLockedAt.IsZero() {
		p.pauseImportLeases(importLockedAt)
	}
	if !p.indexRebuilding.Load() && len(p.indexDirty) > 0 {
		if err := p.refreshIndex(); err != nil {
			p.invalidateIndex(err)
		}
	}
	if p.outboxPending {
		p.drainOutbox()
	}
	if p.indexRebuilding.Load() {
		p.startIndexRebuild()
	}
}

func (p *project) invalidateIndex(err error) {
	if !p.indexRebuilding.Swap(true) {
		p.log().Warn("task index is untrusted", "error", err)
	}
}

func (p *project) startIndexRebuild() {
	closing := p.server.closing.Load() || p.server.shutdown.Err() != nil
	if _, ok := boardrecovery.Step(
		p.recoveryState(false, false),
		boardrecovery.StartWorker{Closing: closing},
		boardrecovery.Params{},
	); !ok {
		return
	}
	wake := make(chan struct{}, 1)
	p.indexWake = wake
	p.server.indexWorkers.Go(func() { p.rebuildIndex(wake) })
}

// wakeIndexRebuild lets a worker observe a full import or an unusable board.
// Ordinary requests do not interrupt its backoff. The caller holds p.mu.
func (p *project) wakeIndexRebuild() {
	select {
	case p.indexWake <- struct{}{}:
	default:
	}
}

func (p *project) rebuildIndex(wake <-chan struct{}) {
	var failure indexRebuildFailure
	for attempt, delay := 1, indexRetryInitial; ; attempt, delay = attempt+1, min(delay*2, indexRetryMax) {
		rebuilt, err := p.tryIndexRebuild()
		if err == nil {
			if rebuilt && attempt > 1 {
				p.log().Info("task index rebuild recovered", "attempts", attempt, "failing_since", failure.since)
			}
			return
		}
		failure.logAttempt(p, attempt, err)
		wait := delay
		if retryDelay := p.server.indexRetryDelay; retryDelay != nil {
			wait = retryDelay(attempt)
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-wake:
		case <-p.server.shutdown.Done():
			timer.Stop()
			p.mu.Lock()
			p.indexWake = nil
			p.mu.Unlock()
			return
		}
		timer.Stop()
	}
}

type indexRebuildFailure struct {
	since, lastErrorAt time.Time
	lastMessage        string
}

func (f *indexRebuildFailure) logAttempt(p *project, attempt int, err error) {
	now, message := p.server.now(), err.Error()
	first := attempt == 1
	if first {
		f.since = now
	}
	log := p.log()
	switch {
	case first || f.lastMessage != message:
		var conflict *boardReplayConflict
		if errors.As(err, &conflict) {
			log.Error("unfinished board transaction cannot be replayed; the service operator must inspect the evidence", "operations", conflict.operations, "error", err)
		} else {
			log.Error("task index rebuild failed", "attempt", attempt, "error", err)
		}
	case now.Sub(f.lastErrorAt) >= indexLogInterval:
		log.Error("task index rebuild still failing", "attempts", attempt, "failing_since", f.since, "error", err)
	default:
		log.Debug("task index rebuild retry failed", "attempt", attempt, "error", err)
		return
	}
	f.lastErrorAt, f.lastMessage = now, message
}

// A nil result ends this worker's ownership of retries while it still holds
// the project lock. A subsequent invalidation can then start a new worker.
func (p *project) tryIndexRebuild() (bool, error) {
	var err error
	if fault := p.server.indexFault; fault != nil && p.server.shutdown.Err() == nil {
		err = fault(p, "rebuild")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	closing := p.server.closing.Load() || p.server.shutdown.Err() != nil
	if _, exit := boardRecoveryStep(
		p.recoveryState(false, false),
		boardrecovery.WorkerExit{Closing: closing},
		boardrecovery.Params{},
	); exit {
		p.indexWake = nil
		return false, nil
	}
	var state boardrecovery.State
	if err == nil {
		state, err = p.recoverBoardTransactions()
	}
	if err == nil {
		if !boardRecoveryCanReconcile(state, boardrecovery.Params{}) {
			err = fmt.Errorf("board recovery kernel refused index reconciliation (phase=%v prepared=%v unpartitioned=%v settle=%v)",
				state.Phase, state.Prepared, state.Unpartitioned, state.RecoverySettle)
		} else {
			err = p.reconcileIndex()
			if err == nil {
				clear(p.indexDirty)
				if p.recoveryLeasePending {
					err = boundaryRefreshStartupLeases(p)
					if err == nil && !p.startupLeaseHealthy(p.server.now()) {
						err = errors.New("startup lease reserve below threshold during index rebuild")
					}
					if err == nil {
						next, ok := boardRecoveryStep(state, boardrecovery.ConfirmRecoveryLeases{}, boardrecovery.Params{})
						if !ok {
							err = fmt.Errorf("board recovery kernel refused ConfirmRecoveryLeases (phase=%v prepared=%v unpartitioned=%v settle=%v leasesSettled=%v)",
								state.Phase, state.Prepared, state.Unpartitioned, state.RecoverySettle, state.LeasesSettled)
						} else {
							state = next
							p.recoveryLeasePending = !next.LeasesSettled
						}
					}
				}
			}
		}
	}
	if err == nil {
		next, ok := boardRecoveryStep(state, boardrecovery.FinishIndexRebuild{}, boardrecovery.Params{})
		if !ok {
			err = fmt.Errorf("board recovery kernel refused FinishIndexRebuild (phase=%v prepared=%v unpartitioned=%v settle=%v)",
				state.Phase, state.Prepared, state.Unpartitioned, state.RecoverySettle)
		} else {
			p.indexRebuilding.Store(next.Phase == boardrecovery.ProjectPhaseRebuilding)
			if !next.WorkerActive {
				p.indexWake = nil
			}
		}
	}
	return err == nil, err
}

func (p *project) refreshIndex() error {
	if fault := p.server.indexFault; fault != nil {
		if err := fault(p, "update"); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(p.server.shutdown, indexIOTimeout)
	defer cancel()
	var warnings board.WarningLog
	captured, err := board.ScanTargetsContext(ctx, p.board, slices.Collect(maps.Keys(p.indexDirty)), &warnings)
	if err != nil {
		return err
	}
	rows := make([]taskindex.Row, 0, len(p.indexDirty))
	for id := range p.indexDirty {
		row, err := p.indexRow(captured, id)
		if err != nil {
			return err
		}
		rows = append(rows, row)
	}
	return p.index.Apply(ctx, rows, warnings.Messages())
}

// reconcileIndex scans the canonical board once, fixes its projection in
// place, and recreates the SQLite file if the existing copy is unusable.
func (p *project) reconcileIndex() error {
	if fault := p.server.indexFault; fault != nil {
		if err := fault(p, "reconcile"); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(p.server.shutdown, indexIOTimeout)
	defer cancel()
	rows, warnings, err := p.scanIndex(ctx)
	if err != nil {
		return err
	}
	if p.index != nil {
		if err := p.index.Close(); err != nil {
			return err
		}
		p.index = nil
	}
	p.index, err = p.openIndex(ctx, rows, warnings)
	if err == nil || ctx.Err() != nil {
		return err
	}
	p.log().Warn("recreating task index", "error", err)
	if resetErr := taskindex.Reset(p.root); resetErr != nil {
		return errors.Join(err, resetErr)
	}
	p.index, err = p.openIndex(ctx, rows, warnings)
	return err
}

func (p *project) openIndex(ctx context.Context, rows []taskindex.Row, warnings []string) (*taskindex.Store, error) {
	idx, err := taskindex.Open(ctx, p.root)
	if err != nil {
		return nil, err
	}
	if err := idx.Reconcile(ctx, rows, warnings, p.server.now()); err != nil {
		return nil, errors.Join(err, idx.Close())
	}
	return idx, nil
}

// scanIndex is the canonical scan used at startup and by differential tests.
// It retains the previous list's summaries, revisions, claims and advisories.
func (p *project) scanIndex(ctx context.Context) ([]taskindex.Row, []string, error) {
	var warnings board.WarningLog
	view, err := board.ScanContext(ctx, p.board, &warnings)
	if err != nil {
		return nil, nil, err
	}
	rows := make([]taskindex.Row, 0, len(view.Entries))
	for id := range view.Entries {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		row, err := p.indexRow(view, id)
		if err != nil {
			return nil, nil, err
		}
		rows = append(rows, row)
	}
	return rows, warnings.Messages(), nil
}

func (p *project) indexRow(view board.Board, id string) (taskindex.Row, error) {
	revision, err := view.Revision(id)
	if err != nil {
		return taskindex.Row{}, err
	}
	text, err := view.Document(id)
	if err != nil {
		return taskindex.Row{}, err
	}
	t := board.TaskSummaryOf(view.Entries[id], text)
	row := taskindex.Row{
		StateRank: slices.Index(board.States, t.State),
		Summary: api.TaskSummary{
			Difficulty: t.Difficulty, Risk: t.Risk, Scale: t.Scale,
			TaskID: t.TaskID, Revision: revision, Title: t.Title, State: t.State, Kind: t.Kind, Type: t.Type, Session: t.Session, Window: t.Window,
			TaskGroup: t.TaskGroup, Owner: t.Owner, Submitter: t.Submitter, Request: t.Request, Assignee: t.Assignee, DecisionMode: t.DecisionMode, CreatedAt: t.CreatedAt,
			StartedAt: t.StartedAt, CompletedAt: t.CompletedAt, Time: t.Time, Result: t.Result,
		},
	}
	r, found, err := p.readClaim(t.TaskID)
	if err == nil && found {
		view := r.storedView()
		row.Claim = &view
	}
	return row, err
}

func (p *project) lockIndex() error {
	if p.server.closing.Load() {
		return closingError()
	}
	// Do not wait for a long scan once the index is known to be untrusted.
	if p.indexRebuilding.Load() {
		return rebuildingError()
	}
	if err := p.lockBoard(); err != nil {
		return err
	}
	if p.indexRebuilding.Load() || p.index == nil {
		p.mu.Unlock()
		return rebuildingError()
	}
	return nil
}

func (p *project) indexReadError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	p.invalidateIndex(err)
	return rebuildingError()
}
