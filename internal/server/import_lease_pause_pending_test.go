package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

// stagedRenewal is a pause rig whose holder renewal failed after its board
// transaction became durable: one prepared service-group record stages the
// claim file, which still holds the bytes the record names as before. The
// in-process recovery stays blocked until release is called.
type stagedRenewal struct {
	*pauseRig
	id      string
	claim   []byte
	blocked *atomic.Bool
}

func newStagedRenewal(t *testing.T, prepare func(*pauseRig)) *stagedRenewal {
	t.Helper()
	r := newPauseRigLogging(t, &syncBuffer{})
	if prepare != nil {
		prepare(r)
	}
	blocked := &atomic.Bool{}
	blocked.Store(true)
	r.s.indexFault = func(_ *project, phase string) error {
		if phase == "recover" && blocked.Load() {
			return errInterruptedPublication
		}
		return nil
	}
	r.s.indexRetryDelay = func(int) time.Duration { return 5 * time.Millisecond }
	claim := r.claimFile()
	failPublicationOnce(r.s, "prepared")
	if _, err := r.remote.Renew(t.Context(), r.task, r.holder()); err == nil {
		t.Fatal("renewal published although its publication failed")
	}
	if now := r.claimFile(); !bytes.Equal(now, claim) {
		t.Fatalf("failed renewal changed the claim file:\n%s", now)
	}
	return &stagedRenewal{pauseRig: r, id: onlyPreparedID(t, r.p), claim: claim, blocked: blocked}
}

func (r *pauseRig) holder() client.Claim {
	return client.Claim{Token: r.grant.Token, Generation: r.grant.Claim.Generation}
}

// importHeld imports source into the demo project and advances the clock by
// pauseHeld while the import holds the project lock: the scan phase is
// reported under that lock.
func (r *pauseRig) importHeld(source string) (api.ImportResult, error) {
	var once sync.Once
	return r.s.ImportWithProgress(r.t.Context(), "demo", "", source, func(p api.ImportProgress) {
		if p.Phase == api.ImportPhaseScan {
			once.Do(func() { r.now.Add(int64(pauseHeld)) })
		}
	})
}

func (r *stagedRenewal) requireClaimUnchanged() {
	r.t.Helper()
	if now := r.claimFile(); !bytes.Equal(now, r.claim) {
		r.t.Fatalf("import rewrote the staged claim file:\nbefore %s\nnow %s", r.claim, now)
	}
}

// release lets the in-process recovery run and waits until it replayed the
// record and settled the claims.
func (r *stagedRenewal) release() {
	r.t.Helper()
	r.blocked.Store(false)
	deadline := time.Now().Add(10 * time.Second)
	for len(preparedIDs(r.t, r.p)) > 0 {
		if time.Now().After(deadline) {
			r.t.Fatalf("prepared records remain: %v", preparedIDs(r.t, r.p))
		}
		time.Sleep(5 * time.Millisecond)
	}
	// The replay and the settlement run in one recovery step under the
	// project lock, so the settlement has finished once the lock is free.
	r.p.mu.Lock()
	settling := r.p.recoverySettle
	r.p.mu.Unlock()
	if settling {
		r.t.Fatal("recovery replayed the record but left the settlement pending")
	}
}

func (r *pauseRig) requireSettledLease() {
	r.t.Helper()
	got := readRecoveryClaim(r.t, r.p, r.task)
	if want := r.clock().Add(r.s.ttl); got.Status != api.ClaimActive || !got.ExpiresAt.Equal(want) {
		r.t.Fatalf("claim after recovery: %s until %v, want active until %v", got.Status, got.ExpiresAt, want)
	}
}

// logRecords returns the captured JSON log records that carry attr.
func (r *pauseRig) logRecords(level, attr string) []map[string]any {
	r.t.Helper()
	var records []map[string]any
	lines := bufio.NewScanner(strings.NewReader(r.logs.String()))
	for lines.Scan() {
		var record map[string]any
		if err := json.Unmarshal(lines.Bytes(), &record); err != nil {
			r.t.Fatalf("log line %q: %v", lines.Text(), err)
		}
		if _, ok := record[attr]; record["level"] == level && (attr == "" || ok) {
			records = append(records, record)
		}
	}
	return records
}

func (r *pauseRig) requireNoLog(level, msg string) {
	r.t.Helper()
	for _, record := range r.logRecords(level, "") {
		if record["msg"] == msg {
			r.t.Fatalf("unexpected %s log %q: %v", level, msg, record)
		}
	}
}

func TestImportLeavesLeasesStagedByUnfinishedTransaction(t *testing.T) {
	t.Run("rejected-merge", func(t *testing.T) {
		r := newStagedRenewal(t, nil)
		source, _ := newImportFixture(t, "staged-incoming")
		var refusal *api.Error
		if _, err := r.importHeld(source); !errors.As(err, &refusal) || refusal.Code != api.CodeBoardRejected {
			t.Fatalf("import over an unfinished transaction: %v", err)
		}
		r.requireClaimUnchanged()
		held := r.logRecords("WARN", "held")
		if len(held) != 1 || !strings.Contains(held[0]["error"].(string), r.id) {
			t.Fatalf("held warnings = %v; want one naming %s", held, r.id)
		}
		r.requireNoLog("ERROR", "board import could not pause a lease")
	})
	t.Run("failed-copy", func(t *testing.T) {
		r := newStagedRenewal(t, nil)
		source, _ := newImportFixture(t, "copy-fails-incoming")
		failure := errors.New("injected copy failure")
		r.s.importFault = func(step string) error {
			if step == "copying" {
				return failure
			}
			return nil
		}
		if _, err := r.importHeld(source); !errors.Is(err, failure) {
			t.Fatalf("import with a failed copy: %v", err)
		}
		r.requireClaimUnchanged()
	})
	t.Run("repeated-snapshot", func(t *testing.T) {
		source, _ := newImportFixture(t, "repeated-incoming")
		r := newStagedRenewal(t, func(r *pauseRig) {
			if _, err := r.s.Import("demo", "", source); err != nil {
				t.Fatal(err)
			}
		})
		if result, err := r.importHeld(source); err != nil || !result.Existing {
			t.Fatalf("repeated import: %+v %v", result, err)
		}
		r.requireClaimUnchanged()
	})
}

func TestRecoverySettlesLeasesAnImportLeftUnpaused(t *testing.T) {
	t.Run("in-process", func(t *testing.T) {
		r := newStagedRenewal(t, nil)
		source, _ := newImportFixture(t, "in-process-incoming")
		if _, err := r.importHeld(source); err == nil {
			t.Fatal("import over an unfinished transaction published")
		}
		r.release()
		r.requireNoLog("ERROR", "unfinished board transaction cannot be replayed")
		r.requireSettledLease()
		if _, err := r.remote.Renew(t.Context(), r.task, r.holder()); err != nil {
			t.Fatalf("renew after recovery: %v", err)
		}
	})
	t.Run("restart", func(t *testing.T) {
		r := newStagedRenewal(t, nil)
		source, _ := newImportFixture(t, "restart-incoming")
		if _, err := r.importHeld(source); err == nil {
			t.Fatal("import over an unfinished transaction published")
		}
		r.restart()
		if ids := preparedIDs(t, r.p); len(ids) != 0 {
			t.Fatalf("prepared records after restart: %v", ids)
		}
		r.requireSettledLease()
	})
}

// A prepared record that names only a card cannot stage a lease file, so it
// does not stop the pause.
func TestImportPausesLeasesBesideCardOnlyTransaction(t *testing.T) {
	r := newPauseRig(t)
	record := board.OperationRecord{Schema: 1, ID: "fedcba9876543210fedcba9876543210", Phase: "prepared", Revisions: map[string]uint64{r.task: 1}}
	dir := filepath.Join(r.p.board, ".kander", "operations", "pending")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, record.ID+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	source, _ := newImportFixture(t, "card-only-incoming")
	_, _ = r.importHeld(source)
	// The record keeps the card's requests refused, so read the file.
	got := readRecoveryClaim(t, r.p, r.task)
	if want := r.grant.Claim.ExpiresAt.Add(pauseHeld); got.Status != api.ClaimActive || !got.ExpiresAt.Equal(want) {
		t.Fatalf("claim after import: %s until %v, want active until %v", got.Status, got.ExpiresAt, want)
	}
}

func TestImportLeavesLeasesWhenTransactionsUnreadable(t *testing.T) {
	r := newPauseRigLogging(t, &syncBuffer{})
	dir := filepath.Join(r.p.board, ".kander", "operations", "pending")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "00112233445566778899aabbccddeeff.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	claim := r.claimFile()
	source, _ := newImportFixture(t, "unreadable-incoming")
	_, _ = r.importHeld(source)
	if now := r.claimFile(); !bytes.Equal(now, claim) {
		t.Fatalf("import rewrote the claim file:\nbefore %s\nnow %s", claim, now)
	}
	if held := r.logRecords("ERROR", "held"); len(held) != 1 {
		t.Fatalf("held errors = %v; want one", held)
	}
}
