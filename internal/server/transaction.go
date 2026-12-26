package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

const (
	serviceGroup      = "00000000-service-group"
	pinnedReaderSlots = 16
)

func (p *project) readTx(ctx context.Context, fn func(*board.ReadTx) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	p.storeMu.RLock()
	defer p.storeMu.RUnlock()
	if p.store == nil {
		return apiError(api.CodeNotReady, "project "+p.currentName()+" store is not open")
	}
	if hook := p.readTxHook; hook != nil {
		return p.store.Read(ctx, func(r *board.ReadTx) error { hook(ctx); return fn(r) })
	}
	return p.store.Read(ctx, fn)
}

func (p *project) readPinnedTx(ctx context.Context, onPinned func() error, fn func(*board.ReadTx) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if p.pinnedSlots != nil {
		select {
		case p.pinnedSlots <- struct{}{}:
			defer func() { <-p.pinnedSlots }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := p.lockBoard(); err != nil {
		return err
	}
	if p.outboxPending && p.store != nil {
		p.drainOutbox()
	}
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			p.mu.Unlock()
		}
	}
	defer unlock()
	p.storeMu.RLock()
	defer p.storeMu.RUnlock()
	if p.store == nil {
		return apiError(api.CodeNotReady, "project "+p.currentName()+" store is not open")
	}
	return p.store.ReadPinned(ctx, func() error {
		var err error
		if onPinned != nil {
			err = onPinned()
		}
		unlock()
		return err
	}, func(r *board.ReadTx) error {
		if hook := p.readTxHook; hook != nil {
			hook(ctx)
		}
		return fn(r)
	})
}

func (p *project) writeTx(ctx context.Context, fn func(*board.Tx) error) error {
	return p.writeTxMode(ctx, true, fn)
}

func (p *project) writeImportTx(ctx context.Context, fn func(*board.Tx) error) error {
	return p.writeTxMode(ctx, false, fn)
}

func (p *project) writeTxMode(ctx context.Context, checkRetired bool, fn func(*board.Tx) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	p.storeMu.RLock()
	defer p.storeMu.RUnlock()
	if p.store == nil {
		return apiError(api.CodeNotReady, "project "+p.currentName()+" store is not open")
	}
	return p.store.Write(ctx, func(tx *board.Tx) error {
		if err := fn(tx); err != nil {
			return err
		}
		if checkRetired {
			if err := tx.CheckRetiredWrites(); err != nil {
				return apiError(api.CodeBoardRejected, err.Error())
			}
		}
		return nil
	})
}

func (p *project) readServiceJSON(r *board.ReadTx, name string, value any) (bool, error) {
	key := filepath.ToSlash(name)
	data, found, err := r.ReadGroupDocument(serviceGroup, key)
	if err != nil || !found {
		return false, err
	}
	if err := json.Unmarshal(data, value); err != nil {
		return true, errors.Join(errors.New("control record "+key+" is damaged"), err)
	}
	return true, nil
}

func (p *project) readServiceJSONOnce(name string, value any) (bool, error) {
	var found bool
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		var e error
		found, e = p.readServiceJSON(r, name, value)
		return e
	})
	return found, err
}

func (p *project) putServiceJSON(tx *board.Tx, name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return tx.PutGroupDocument(serviceGroup, filepath.ToSlash(name), append(data, '\n'))
}

func storedClaimFromRecord(r claimRecord) (board.StoredClaim, string, error) {
	payload, err := json.Marshal(r)
	if err != nil {
		return board.StoredClaim{}, "", err
	}
	viewJSON := "null"
	if r.Status != "" {
		rawView, err := json.Marshal(r.storedView())
		if err != nil {
			return board.StoredClaim{}, "", err
		}
		viewJSON = string(rawView)
	}
	return board.StoredClaim{
		TaskID:       r.TaskID,
		ClientID:     r.ClientID,
		ExecutionID:  r.ExecutionID,
		Owner:        r.Owner,
		Generation:   r.Generation,
		Status:       r.Status,
		ExpiresAt:    formatOptionalTime(r.ExpiresAt),
		RenewedAt:    formatOptionalTime(r.RenewedAt),
		StartOrderID: r.StartOrderID,
		Payload:      payload,
	}, viewJSON, nil
}

func claimRecordFromStored(sc board.StoredClaim) (claimRecord, error) {
	var r claimRecord
	if err := json.Unmarshal(sc.Payload, &r); err != nil {
		return claimRecord{}, errors.Join(errors.New("control record claims/"+sc.TaskID+".json is damaged"), err)
	}
	return r, nil
}

func storedGroupClaimFromRecord(group string, r claimRecord) (board.StoredGroupClaim, error) {
	payload, err := json.Marshal(r)
	if err != nil {
		return board.StoredGroupClaim{}, err
	}
	return board.StoredGroupClaim{
		GroupID:     group,
		ClientID:    r.ClientID,
		ExecutionID: r.ExecutionID,
		Owner:       r.Owner,
		Generation:  r.Generation,
		Status:      r.Status,
		ExpiresAt:   formatOptionalTime(r.ExpiresAt),
		RenewedAt:   formatOptionalTime(r.RenewedAt),
		Payload:     payload,
	}, nil
}

func groupClaimRecordFromStored(sc board.StoredGroupClaim) (claimRecord, error) {
	var r claimRecord
	if err := json.Unmarshal(sc.Payload, &r); err != nil {
		return claimRecord{}, errors.Join(errors.New("control record group-claims/"+sc.GroupID+".json is damaged"), err)
	}
	return r, nil
}

func formatOptionalTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func (p *project) readClaimTx(r *board.ReadTx, id string) (claimRecord, bool, error) {
	sc, found, err := r.GetClaim(id)
	if err != nil || !found {
		return claimRecord{}, false, err
	}
	rec, err := claimRecordFromStored(sc)
	return rec, true, err
}

func (p *project) readClaim(id string) (claimRecord, bool, error) {
	var rec claimRecord
	var found bool
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		var e error
		rec, found, e = p.readClaimTx(r, id)
		return e
	})
	return rec, found, err
}

func (p *project) writeClaimTx(tx *board.Tx, r claimRecord) error {
	sc, viewJSON, err := storedClaimFromRecord(r)
	if err != nil {
		return err
	}
	if err := tx.PutClaim(sc); err != nil {
		return err
	}
	return tx.SetTaskClaimJSON(r.TaskID, viewJSON)
}

func (p *project) writeClaim(r claimRecord) error {
	return p.writeTx(context.Background(), func(tx *board.Tx) error {
		return p.writeClaimTx(tx, r)
	})
}

func (p *project) taskFromTx(r *board.ReadTx, id string, claim *claimRecord) (api.Task, error) {
	s, err := r.Snapshot(id)
	if err != nil {
		return api.Task{}, err
	}
	t := api.Task{ObservedAt: p.server.now(), TaskID: s.Entry.TaskID, State: s.Entry.State, Revision: s.Revision, OperationID: s.OperationID, Text: s.Text}
	if freeze, ok, err := r.GetHandoffFreeze(id); err != nil {
		return api.Task{}, err
	} else if ok && freeze.WorktreeGeneration != 0 {
		t.SharedWorktreeID = freeze.WorktreeID
		if freeze.Role == board.HandoffRoleTail {
			t.HandoffBase, t.HandoffReviewSize = freeze.HeadBaseCommit, freeze.ReviewSize
		}
		t.HandoffOutcome, _, err = r.HandoffOutcome(freeze)
		if err != nil {
			return api.Task{}, err
		}
	}
	t.Delivery, err = p.latestDeliveryTx(r, s.Entry.TaskID)
	if err != nil {
		return api.Task{}, err
	}
	if claim != nil {
		t.Claim = p.claimViewTx(r, *claim, s.Text)
		return t, nil
	}
	if stored, found, err := p.readClaimTx(r, s.Entry.TaskID); err != nil {
		return api.Task{}, err
	} else if found && stored.Status != claimPending {
		t.Claim = p.claimViewTx(r, stored, s.Text)
	}
	return t, nil
}

func (p *project) allowsUnclaimedConversionTx(r *board.ReadTx, id string, h holder, converting bool) (bool, error) {
	if !converting || h.token != "" || h.generation != 0 || h.invalid != nil || h.members != nil {
		return false, nil
	}
	claim, found, err := p.readClaimTx(r, id)
	if err != nil {
		return false, err
	}
	return !found || (claim.Status != api.ClaimActive && claim.Status != claimPending), nil
}

func (p *project) mutationGuardTx(tx *board.Tx, id string, h holder, terminate bool, converting ...bool) error {
	s, err := tx.Snapshot(id)
	if err != nil {
		return err
	}
	isConverting := slices.Contains(converting, true)
	if !terminate && !isConverting {
		if err := board.CheckLegacyGroupCard(id, s.Text); err != nil {
			return apiError(api.CodeBoardRejected, err.Error())
		}
	}
	if !claimedState(s.Entry.State) && h.token == "" && h.generation == 0 {
		return nil
	}
	if unclaimed, err := p.allowsUnclaimedConversionTx(&tx.ReadTx, id, h, isConverting); err != nil {
		return err
	} else if unclaimed {
		return nil
	}
	_, _, err = p.holderDecisionTx(&tx.ReadTx, id, h, claimedState(s.Entry.State), writeEvent(terminate))
	return err
}

func (p *project) commitTaskWrite(
	tx *board.Tx,
	scope receiptScope,
	operation string,
	request any,
	id string,
	claim *claimRecord,
	grant bool,
	decorators ...func(*board.Tx, *api.Task) error,
) (api.Task, error) {
	if err := p.requireHandoffPeerTx(&tx.ReadTx, id, scope.peerProtocol); err != nil {
		return api.Task{}, err
	}
	if claim != nil {
		snap, err := tx.Snapshot(id)
		if err != nil {
			return api.Task{}, err
		}
		if grant {
			record, _, err := tx.CurrentExecutionFull(id)
			if err != nil {
				return api.Task{}, err
			}
			if record.StartUnfinished() {
				claim.LaunchRecordID = record.ID
			}
		}
		claim.LaunchRevision = snap.Revision
		if err := p.writeClaimTx(tx, *claim); err != nil {
			return api.Task{}, err
		}
	}
	task, err := p.taskFromTx(&tx.ReadTx, id, claim)
	if err != nil {
		return api.Task{}, err
	}
	for _, fn := range decorators {
		if fn != nil {
			if err := fn(tx, &task); err != nil {
				return api.Task{}, err
			}
		}
	}
	var body any = task
	if grant {
		body = api.ClaimGrant{
			Task:          task,
			Claim:         *p.claimViewTx(&tx.ReadTx, *claim, task.Text),
			RenewInterval: api.DurationOf(p.server.renew),
			TTL:           api.DurationOf(p.server.ttl),
		}
	}
	if err := p.stageOperationReceiptStatusTx(tx, scope, operation, request, http.StatusOK, body); err != nil {
		return api.Task{}, err
	}
	return task, nil
}
