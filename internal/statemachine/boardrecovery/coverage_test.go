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

type traceRow struct {
	Params   int             `json:"params"`
	Trace    int             `json:"trace"`
	Step     int             `json:"step"`
	State    json.RawMessage `json:"state"`
	Event    json.RawMessage `json:"event"`
	Accepted bool            `json:"accepted"`
	Next     json.RawMessage `json:"next"`
	Queries  json.RawMessage `json:"queries"`
}

// TestVectorsAndTargetedTracesCoverAllRecoveryPaths asserts PMQA-008 and PMQA-011:
//  1. testdata/vectors.jsonl (depth 5, all 22 events) contains and matches Lean
//     rows for normal startup isolation (openFail(false)) and partial Prepared
//     replay (replayStep(t,t,f,f)).
//  2. testdata/traces.jsonl (Lean-generated, byte-for-byte checked by
//     scripts/formal-check.sh) differentially replays every step (state, event,
//     accepted, next, and all 5 queries) against Go's Step for:
//     - Trace 0 (6 steps): Prepared replay -> SettleClaims -> ConfirmRecoveryLeases -> FinishIndexRebuild.
//     - Trace 1 (9 steps): FullImportReconciled ready-compat -> SettleClaims ->
//     WorkerExit(false) refused & FinishIndexRebuild refused (leasesReady=false) ->
//     ConfirmRecoveryLeases -> FinishIndexRebuild.
//     - Trace 2 (8 steps): Partial Prepared replay -> two-tier Unpartitioned ->
//     SettleClaims -> Unpartitioned clear -> ConfirmRecoveryLeases -> FinishIndexRebuild.
//     - Trace 3 (3 steps): Normal startup isolation openFail(false) -> reopenPublish(false) -> openFail(true) refused.
//     - Trace 4 (6 steps): PMQA-013 closing early exit (WorkerExit(true) accepted, clearing workerActive)
//     from {phase:"ready", recoverySettle:false, leasesSettled:false, workerActive:true}.
//     - Trace 5 (7 steps): MarkImportBroken from the same ready-compat state followed by accepted WorkerExit(false).
func TestVectorsAndTargetedTracesCoverAllRecoveryPaths(t *testing.T) {
	// Part 1: Verify vectors.jsonl retains openFail(false) and partial Prepared replay.
	vf, err := os.Open("testdata/vectors.jsonl")
	if err != nil {
		t.Fatalf("open vectors: %v", err)
	}
	defer vf.Close()

	vsc := bufio.NewScanner(vf)
	vsc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	if !vsc.Scan() {
		t.Fatalf("missing vectors header: %v", vsc.Err())
	}
	var vhdr struct {
		Depth  int               `json:"depth"`
		Events []json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal(vsc.Bytes(), &vhdr); err != nil {
		t.Fatalf("decode vectors header: %v", err)
	}
	eventByJSON := make(map[string]Event, len(vectorEvents))
	for _, ev := range vectorEvents {
		eventByJSON[encodeEvent(ev)] = ev
	}
	eventIdx := make(map[string]int, len(vhdr.Events))
	for i, raw := range vhdr.Events {
		eventIdx[string(raw)] = i
	}
	type vkey struct {
		state string
		event int
	}
	vrows := make(map[vkey]vectorRow)
	for vsc.Scan() {
		var r vectorRow
		if err := json.Unmarshal(vsc.Bytes(), &r); err != nil {
			t.Fatalf("decode vector row: %v", err)
		}
		vrows[vkey{string(r.State), r.Event}] = r
	}
	if err := vsc.Err(); err != nil {
		t.Fatalf("scan vectors: %v", err)
	}

	assertVectorRow := func(name string, st State, ev Event, wantAcc bool, wantNext State) {
		t.Helper()
		ei, ok := eventIdx[encodeEvent(ev)]
		if !ok {
			t.Fatalf("%s: event %s missing from vectors.jsonl alphabet", name, encodeEvent(ev))
		}
		row, ok := vrows[vkey{encodeState(st), ei}]
		if !ok {
			t.Fatalf("%s: Lean vectors.jsonl missing row for state=%s event=%s", name, encodeState(st), encodeEvent(ev))
		}
		if row.Accepted != wantAcc || string(row.Next) != encodeState(wantNext) {
			t.Fatalf("%s: Lean row=(%v,%s) want (%v,%s)", name, row.Accepted, row.Next, wantAcc, encodeState(wantNext))
		}
		gotNext, gotAcc := Step(st, ev, Params{})
		if gotAcc != row.Accepted || encodeState(gotNext) != string(row.Next) || encodeQueries(st, Params{}) != string(row.Queries) {
			t.Fatalf("%s: Go/Lean mismatch", name)
		}
	}

	initSt := Initial(Params{})
	assertVectorRow("openFail_false_isolation", initSt, OpenFail{OfflineTarget: false}, true, initSt)

	rebuildingPrep := State{Phase: ProjectPhaseRebuilding, Prepared: true, LeasesSettled: true, WorkerActive: true}
	partialNext := State{Phase: ProjectPhaseRebuilding, Prepared: true, RecoverySettle: true, LeasesSettled: false, WorkerActive: true}
	assertVectorRow("partial_prepared_replay", rebuildingPrep,
		ReplayStep{PreparedDeparted: true, PreparedRemain: true, UnpartitionedDeparted: false, UnpartitionedRemain: false},
		true, partialNext)

	// Part 2: Replay every step of Lean-generated testdata/traces.jsonl against Go Step + Queries.
	tf, err := os.Open("testdata/traces.jsonl")
	if err != nil {
		t.Fatalf("open traces: %v", err)
	}
	defer tf.Close()

	tsc := bufio.NewScanner(tf)
	tsc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	if !tsc.Scan() {
		t.Fatalf("missing traces header: %v", tsc.Err())
	}
	var thdr struct {
		Machine string            `json:"machine"`
		Params  []json.RawMessage `json:"params"`
		Traces  int               `json:"traces"`
	}
	if err := json.Unmarshal(tsc.Bytes(), &thdr); err != nil {
		t.Fatalf("decode traces header: %v", err)
	}
	if thdr.Machine != "boardrecovery" || thdr.Traces < 6 {
		t.Fatalf("unexpected traces header: %+v", thdr)
	}

	var (
		curTrace              = -1
		curStep               = 0
		st                    State
		hitConfirmFinish      bool
		hitReadyWorkerExitNo  bool
		hitReadyWorkerExitYes bool
		hitReadyBrokenExit    bool
		hitPartialPrepared    bool
		hitOpenFailFalse      bool
		totalSteps            int
	)
	for tsc.Scan() {
		var row traceRow
		if err := json.Unmarshal(tsc.Bytes(), &row); err != nil {
			t.Fatalf("decode trace row: %v", err)
		}
		if row.Params != 0 {
			t.Fatalf("unexpected params index %d", row.Params)
		}
		if row.Trace != curTrace {
			curTrace = row.Trace
			curStep = 0
			st = Initial(Params{})
		}
		if row.Step != curStep {
			t.Fatalf("trace %d: step=%d, want %d", row.Trace, row.Step, curStep)
		}
		curStep++
		totalSteps++

		if encodeState(st) != string(row.State) {
			t.Fatalf("trace %d step %d: pre-state Go=%s Lean=%s", row.Trace, row.Step, encodeState(st), row.State)
		}
		if gotQ := encodeQueries(st, Params{}); gotQ != string(row.Queries) {
			t.Fatalf("trace %d step %d: queries Go=%s Lean=%s", row.Trace, row.Step, gotQ, row.Queries)
		}
		ev, ok := eventByJSON[string(row.Event)]
		if !ok {
			t.Fatalf("trace %d step %d: unknown event %s", row.Trace, row.Step, row.Event)
		}
		next, accepted := Step(st, ev, Params{})
		if accepted != row.Accepted {
			t.Fatalf("trace %d step %d: accepted Go=%v Lean=%v (event=%s)", row.Trace, row.Step, accepted, row.Accepted, row.Event)
		}
		if encodeState(next) != string(row.Next) {
			t.Fatalf("trace %d step %d: next Go=%s Lean=%s (event=%s)", row.Trace, row.Step, encodeState(next), row.Next, row.Event)
		}

		// Record explicit coverage hits.
		if _, isFinish := ev.(FinishIndexRebuild); isFinish && accepted && row.Trace == 0 && row.Step == 5 {
			hitConfirmFinish = true
		}
		if we, isExit := ev.(WorkerExit); isExit && !we.Closing && !accepted &&
			st.Phase == ProjectPhaseReady && !st.RecoverySettle && !st.LeasesSettled && !LeasesReady(st, Params{}) {
			hitReadyWorkerExitNo = true
		}
		if we, isExit := ev.(WorkerExit); isExit && we.Closing && accepted &&
			st.Phase == ProjectPhaseReady && !st.RecoverySettle && !st.LeasesSettled && !next.WorkerActive {
			hitReadyWorkerExitYes = true
		}
		if we, isExit := ev.(WorkerExit); isExit && !we.Closing && accepted &&
			st.Phase == ProjectPhaseBroken && !st.RecoverySettle && !st.LeasesSettled && !next.WorkerActive {
			hitReadyBrokenExit = true
		}
		if rs, isReplay := ev.(ReplayStep); isReplay && rs.PreparedDeparted && rs.PreparedRemain && accepted &&
			next.Prepared && next.RecoverySettle && !next.LeasesSettled {
			hitPartialPrepared = true
		}
		if of, isOpenFail := ev.(OpenFail); isOpenFail && !of.OfflineTarget && accepted && next.Phase == ProjectPhaseUnopened {
			hitOpenFailFalse = true
		}
		st = next
	}
	if err := tsc.Err(); err != nil {
		t.Fatalf("scan traces: %v", err)
	}
	if totalSteps != 39 {
		t.Fatalf("replayed %d targeted trace steps, want 39", totalSteps)
	}
	if !hitConfirmFinish || !hitReadyWorkerExitNo || !hitReadyWorkerExitYes || !hitReadyBrokenExit || !hitPartialPrepared || !hitOpenFailFalse {
		t.Fatalf("missing targeted differential hits: confirmFinish=%v readyWorkerExitNo=%v readyWorkerExitYes=%v readyBrokenExit=%v partialPrepared=%v openFailFalse=%v",
			hitConfirmFinish, hitReadyWorkerExitNo, hitReadyWorkerExitYes, hitReadyBrokenExit, hitPartialPrepared, hitOpenFailFalse)
	}
}
