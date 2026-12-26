package server

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func (p *project) executionState(id string, h holder) (api.ExecutionState, error) {
	var out api.ExecutionState
	id, err := board.NormalizeTaskID(id)
	if err != nil {
		return out, err
	}
	err = p.readTx(context.Background(), func(r *board.ReadTx) error {
		claim, err := p.requireHolderTx(r, id, h)
		if err != nil {
			return err
		}
		entry, err := p.cursorTx(r, id, claim.Generation)
		if err != nil {
			return err
		}
		out.Task, err = p.taskFromTx(r, id, nil)
		if err != nil {
			return err
		}
		out.Record, _, err = r.CurrentExecutionFull(id)
		if err != nil {
			return err
		}
		out.Standing, err = r.ReadExecutionStandingEntry(entry)
		if err != nil {
			return err
		}
		out.Standing.Evidence = out.Standing.Evidence || claim.ExecutorEvidence || claim.LaunchRevision == 0 || claim.LaunchRevision != out.Task.Revision
		stamp := strconv.FormatInt(p.server.now().UnixNano(), 10)
		out.ObservationTicket = stamp + "." + p.observationSignature(id, out.Task.Revision, claim.Generation, stamp)
		return nil
	})
	return out, err
}

func (p *project) observationSignature(id string, revision, generation uint64, stamp string) string {
	return p.server.token(p.info.ID, "observation:"+id+":"+strconv.FormatUint(revision, 10), stamp, generation)
}

func (p *project) validObservationTicket(id string, revision, generation uint64, ticket string) bool {
	at, ok := p.authenticatedObservationTime(id, revision, generation, ticket)
	age := p.server.now().Sub(at)
	return ok && age >= 0 && age <= 30*time.Second
}

func (p *project) authenticatedObservationTime(id string, revision, generation uint64, ticket string) (time.Time, bool) {
	stamp, signature, ok := strings.Cut(ticket, ".")
	at, err := strconv.ParseInt(stamp, 10, 64)
	if !ok || err != nil {
		return time.Time{}, false
	}
	expected := p.observationSignature(id, revision, generation, stamp)
	return time.Unix(0, at), subtle.ConstantTimeCompare([]byte(signature), []byte(expected)) == 1
}

type startCursor struct {
	entry      board.Entry
	generation uint64
}

func (p *project) cursorTx(r *board.ReadTx, task string, generation uint64) (board.Entry, error) {
	if c, ok := p.starts[task]; ok && c.generation == generation {
		return c.entry, nil
	}
	s, err := r.Snapshot(task)
	if err != nil {
		return board.Entry{}, err
	}
	claim, found, err := p.readClaimTx(r, task)
	if err != nil {
		return board.Entry{}, err
	}
	if found && claim.Generation == generation && claim.LaunchRecordID != "" {
		record, _, err := r.CurrentExecutionFull(task)
		if err != nil {
			return board.Entry{}, err
		}
		if record.ID == claim.LaunchRecordID && record.StartUnfinished() {
			if err := r.RestoreLauncherCursor(s.Entry, claim.LaunchRecordID, claim.LaunchRevision, claim.ExecutorEvidence); err != nil {
				return board.Entry{}, err
			}
			p.starts[task] = startCursor{entry: s.Entry, generation: generation}
			return s.Entry, nil
		}
	}
	if _, err := r.BindExecutionCursor(s.Entry); err != nil {
		return board.Entry{}, err
	}
	return s.Entry, nil
}

func (p *project) execution(scope receiptScope, id string, u api.ExecutionUpdate, h holder) outcome {
	id, err := board.NormalizeTaskID(id)
	if err != nil {
		return outcome{err: err}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	run := func() outcome {
		var updated api.Task
		var orders orderChanges
		clearCursor := false
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			event := writeEvent(false)
			switch u.Action {
			case api.ExecutionRelease:
				event = releaseEvent
			case api.ExecutionRollback:
				event = rollbackEvent
			}
			claim, _, err := p.holderDecisionTx(&tx.ReadTx, id, h, true, event)
			if err != nil {
				return err
			}
			entry, err := p.cursorTx(&tx.ReadTx, id, claim.Generation)
			if err != nil {
				return err
			}
			nextClaim := claim
			current, err := tx.Snapshot(id)
			if err != nil {
				return err
			}
			nextClaim.ExecutorEvidence = claim.ExecutorEvidence || claim.LaunchRevision == 0 || claim.LaunchRevision != current.Revision
			if u.Action == api.ExecutionConfirm || u.Action == api.ExecutionAdopt {
				nextClaim.OriginalText = ""
			}
			if u.Action == api.ExecutionRelease {
				nextClaim.Status, nextClaim.ExpiresAt = api.ClaimLost, p.server.now()
				if u.Presence != nil {
					observed := *u.Presence
					observed.ObservedAt = p.server.now()
					nextClaim.Observation = &observed
				}
			}
			if u.Action == api.ExecutionRollback {
				nextClaim.Status = api.ClaimReleased
			}
			if err := p.mutationGuardTx(tx, id, h, false); err != nil {
				return err
			}
			if u.Action == api.ExecutionRollback || u.Action == api.ExecutionRelease || u.Action == api.ExecutionAdopt {
				if freeze, ok, err := tx.GetHandoffFreeze(id); err != nil {
					return err
				} else if ok && freeze.WorktreeGeneration != 0 {
					return apiError(api.CodeHandoffConflict, "retry the shared worktree launch with its existing claim")
				}
			}
			if u.Action == api.ExecutionRollback {
				if claim.ExecutorEvidence || claim.LaunchRevision == 0 || current.Revision != claim.LaunchRevision {
					return apiError(api.CodeEvidenceIncomplete, "executor evidence prevents launch rollback")
				}
			}
			if u.Action == api.ExecutionAdopt || u.Action == api.ExecutionWorkspace || u.Action == api.ExecutionRelease {
				if _, err := tx.Expect(id, current.Entry.State, u.ExpectedRevision); err != nil {
					return err
				}
				if (u.Action == api.ExecutionAdopt || u.Action == api.ExecutionRelease) && !p.validObservationTicket(id, u.ExpectedRevision, claim.Generation, u.ObservationTicket) {
					return apiError(api.CodeEvidenceIncomplete, "executor observation ticket is stale or belongs to another version")
				}
			}
			switch u.Action {
			case api.ExecutionConfirm:
				orders, err = p.confirmOrdersTx(&tx.ReadTx, claim)
			case api.ExecutionRollback:
				orders, err = p.rollbackOrdersTx(&tx.ReadTx, claim)
			case api.ExecutionRelease:
				orders, err = p.supersedeOrdersTx(&tx.ReadTx, claim, "a release")
			}
			if err != nil {
				return err
			}
			rollbackReason := sanitizeExecutionReason(u)
			switch u.Action {
			case api.ExecutionRelease:
				if u.ExpectedRevision == 0 || strings.TrimSpace(u.Decision) == "" || u.Presence == nil || u.Presence.Status != "stopped" {
					return apiError(api.CodeEvidenceIncomplete, "lease release requires a decision and a fresh confirmed stopped executor")
				}
				name := "releases/" + id + "/" + digest(scope.key) + ".json"
				if _, found, err := tx.ReadGroupDocument(serviceGroup, name); err != nil || found {
					if err == nil {
						return apiError(api.CodeIdempotencyMismatch, "idempotency key already recorded another release")
					}
					return err
				}
				if err := p.putServiceJSON(tx, name, struct {
					Generation  uint64    `json:"generation"`
					ExecutionID string    `json:"execution_id"`
					ClientID    string    `json:"client_id"`
					Decision    string    `json:"decision"`
					Revision    uint64    `json:"revision"`
					At          time.Time `json:"at"`
				}{claim.Generation, claim.ExecutionID, claim.ClientID, u.Decision, u.ExpectedRevision, p.server.now()}); err != nil {
					return err
				}
			case api.ExecutionWorkspace:
				valid, err := p.executionBranchMatches(&tx.ReadTx, id, claim, u.Branch)
				if err != nil {
					return err
				}
				if p.info.Remote == "" || u.ExpectedRevision == 0 || !valid {
					return apiError(api.CodeEvidenceIncomplete, "workspace must name the current generation branch and inspected card revision")
				}
				if _, err := tx.RecordExecutionBranchEntry(entry, u.Branch); err != nil {
					return err
				}
			case api.ExecutionUnresolve:
				if _, err := tx.UnresolveExecutionEntry(entry, u.Window, u.Reason); err != nil {
					return err
				}
			case api.ExecutionAdopt:
				if u.ExpectedRevision == 0 || strings.TrimSpace(u.Decision) == "" || u.Presence == nil || u.Presence.Status != "alive" || u.Presence.ObservedAt.IsZero() {
					return apiError(api.CodeEvidenceIncomplete, "adoption requires an explicit decision and a fresh confirmed local executor observation")
				}
				current.Entry = entry
				if _, err := tx.AdoptExecutionEntry(current, u.Decision); err != nil {
					return err
				}
			case api.ExecutionWindow:
				if _, err := tx.RecordExecutionWindowEntry(entry, u.Window, u.ExecResolved); err != nil {
					return err
				}
			case api.ExecutionSession:
				if _, err := tx.RecordExecutionSessionEntry(entry, u.SessionBefore, u.SessionAfter); err != nil {
					return err
				}
			case api.ExecutionConfirm:
				if u.SessionBefore != "" || u.SessionAfter != "" {
					err = tx.ConfirmTaskStartSessionEntry(entry, u.SessionBefore, u.SessionAfter)
				} else {
					err = tx.ConfirmTaskStartEntry(entry)
				}
				if err != nil {
					return err
				}
				clearCursor = true
			case api.ExecutionRollback:
				if claim.OriginalText == "" {
					return apiError(api.CodeInvalidRequest, "only a launcher start can be rolled back")
				}
				if err := tx.RollbackDocumentEntry(entry, claim.OriginalText, "todo", rollbackReason); err != nil {
					return err
				}
				clearCursor = true
			default:
				return apiError(api.CodeInvalidRequest, "unknown execution action")
			}
			execActor := scope.eventActor(claim.Owner)
			var outbox outboxCollector
			updated, err = p.commitTaskWrite(tx, scope, "execution:"+id, u, id, &nextClaim, false, p.orderDecorator(orders, &outbox, scope.origin, execActor), func(tx *board.Tx, task *api.Task) error {
				if err := p.recoverHandoffIntentOnRollbackTx(tx, id, u.Action, claim.Generation, scope.origin, execActor, &outbox, p.server.now()); err != nil {
					return err
				}
				ev, err := p.buildExecutionEvent(*task, current.Entry.State, u, rollbackReason, claim, scope.origin, execActor)
				if err != nil {
					return err
				}
				outbox.add(ev)
				return outbox.stage(p, tx)
			})
			return err
		})
		if err != nil {
			return outcome{err: err}
		}
		if clearCursor {
			delete(p.starts, id)
		}
		p.orderPublished(orders)
		return outcome{status: http.StatusOK, body: updated}
	}
	return p.idempotent(scope, "execution:"+id, u, run, func() (outcome, bool) { return outcome{}, false })
}
