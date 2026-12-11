package boardrecovery

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
)

type vectorRow struct {
	Params   int             `json:"params"`
	State    json.RawMessage `json:"state"`
	Event    int             `json:"event"`
	Accepted bool            `json:"accepted"`
	Next     json.RawMessage `json:"next"`
	Queries  json.RawMessage `json:"queries"`
}

// TestVectorsCoverRecoveryConfirmAndReadyCompatGuards asserts PMQA-008:
// the Lean-generated differential vector table (depth >= 6) explicitly replays:
//  1. The full 6-step Prepared recovery trace through ConfirmRecoveryLeases
//     followed immediately by accepted FinishIndexRebuild.
//  2. The FullImportReconciled ready-compatibility trace reaching
//     {phase:"ready", recoverySettle:false, leasesSettled:false, workerActive:true},
//     differentially verifying WorkerExit(false) refusal, FinishIndexRebuild
//     refusal, leasesReady=false, accepted ConfirmRecoveryLeases, and final
//     accepted FinishIndexRebuild.
func TestVectorsCoverRecoveryConfirmAndReadyCompatGuards(t *testing.T) {
	f, err := os.Open("testdata/vectors.jsonl")
	if err != nil {
		t.Fatalf("open vectors: %v", err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	if !sc.Scan() {
		t.Fatalf("missing header: %v", sc.Err())
	}
	var hdr struct {
		Depth  int               `json:"depth"`
		Events []json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal(sc.Bytes(), &hdr); err != nil {
		t.Fatalf("decode header: %v", err)
	}
	if hdr.Depth < 6 {
		t.Fatalf("vectors depth = %d, want >= 6 to cover post-ConfirmRecoveryLeases FinishIndexRebuild and ready-compat WorkerExit(false)", hdr.Depth)
	}

	eventIdx := make(map[string]int, len(hdr.Events))
	for i, raw := range hdr.Events {
		eventIdx[string(raw)] = i
	}
	type key struct {
		state string
		event int
	}
	rows := make(map[key]vectorRow)
	for sc.Scan() {
		var r vectorRow
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("decode row: %v", err)
		}
		rows[key{string(r.State), r.Event}] = r
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan vectors: %v", err)
	}

	checkTrace := func(name string, steps []struct {
		ev       Event
		accepted bool
	}) State {
		t.Helper()
		st := Initial(Params{})
		for i, want := range steps {
			ei, ok := eventIdx[encodeEvent(want.ev)]
			if !ok {
				t.Fatalf("%s step %d: event %s missing from vector alphabet", name, i, encodeEvent(want.ev))
			}
			encSt := encodeState(st)
			row, ok := rows[key{encSt, ei}]
			if !ok {
				t.Fatalf("%s step %d: Lean vector table missing row for state=%s event=%s", name, i, encSt, encodeEvent(want.ev))
			}
			if row.Accepted != want.accepted {
				t.Fatalf("%s step %d: Lean accepted=%v, want %v (state=%s event=%s)", name, i, row.Accepted, want.accepted, encSt, encodeEvent(want.ev))
			}
			if gotQ := encodeQueries(st, Params{}); gotQ != string(row.Queries) {
				t.Fatalf("%s step %d: queries mismatch Go=%s Lean=%s", name, i, gotQ, row.Queries)
			}
			next, gotAcc := Step(st, want.ev, Params{})
			if gotAcc != row.Accepted || encodeState(next) != string(row.Next) {
				t.Fatalf("%s step %d: Go (%v, %s) != Lean (%v, %s)", name, i, gotAcc, encodeState(next), row.Accepted, row.Next)
			}
			st = next
		}
		return st
	}

	// Trace 1 (6 steps): Prepared replay -> SettleClaims -> ConfirmRecoveryLeases -> FinishIndexRebuild.
	finalPrepared := checkTrace("prepared_confirm_then_finish", []struct {
		ev       Event
		accepted bool
	}{
		{OpenSucceed{}, true},
		{FaultPrepared{WithWorker: true}, true},
		{ReplayStep{PreparedDeparted: true, PreparedRemain: false, UnpartitionedDeparted: false, UnpartitionedRemain: false}, true},
		{SettleClaims{}, true},
		{ConfirmRecoveryLeases{}, true},
		{FinishIndexRebuild{}, true},
	})
	if finalPrepared.Phase != ProjectPhaseReady || !finalPrepared.LeasesSettled || !finalPrepared.IndexValid || finalPrepared.WorkerActive {
		t.Fatalf("trace 1 final state unexpected: %+v", finalPrepared)
	}

	// Trace 2 (ready-compat path): FullImportReconciled -> SettleClaims ->
	// WorkerExit(false) refused & FinishIndexRebuild refused & LeasesReady=false
	// -> ConfirmRecoveryLeases -> FinishIndexRebuild.
	finalCompat := checkTrace("ready_compat_worker_exit_guard", []struct {
		ev       Event
		accepted bool
	}{
		{OpenSucceed{}, true},
		{FaultPrepared{WithWorker: true}, true},
		{ReplayStep{PreparedDeparted: true, PreparedRemain: false, UnpartitionedDeparted: false, UnpartitionedRemain: false}, true},
		{FullImportReconciled{}, true},
		{SettleClaims{}, true},
		{WorkerExit{Closing: false}, false},
		{FinishIndexRebuild{}, false},
		{ConfirmRecoveryLeases{}, true},
		{FinishIndexRebuild{}, true},
	})
	if finalCompat.Phase != ProjectPhaseReady || !finalCompat.LeasesSettled || !finalCompat.IndexValid || finalCompat.WorkerActive {
		t.Fatalf("trace 2 final state unexpected: %+v", finalCompat)
	}
}
