package board

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/residualeffective"
	"github.com/dualface/kander/v2/internal/statemachine/residualledger"
)

func TestResidualEffectiveKernelRefinementAndBoundaries(t *testing.T) {
	const (
		target = "20261209-demo-task.001"
		other  = "20261209-demo-task.002"
	)
	item := ResidualItem{ItemID: target, TaskID: "20261209-demo-task"}

	cases := []struct {
		name        string
		triage      []ResidualTriage
		wantState   string
		wantDecID   string
		wantPropID  string
		wantPending bool
	}{
		{
			name:        "empty defaults to open with no proposal",
			wantState:   ResidualStateOpen,
			wantPending: false,
		},
		{
			name: "agent proposal keeps effective state open",
			triage: []ResidualTriage{
				{RecordID: "p1", ItemID: target, State: "batched", Ref: "run-1", AuthorKind: ResidualAuthorAgent, Seq: 10},
			},
			wantState:   ResidualStateOpen,
			wantPropID:  "p1",
			wantPending: true,
		},
		{
			name: "legacy large uint64 seq above 2^32 and cross-item isolation",
			triage: []ResidualTriage{
				{RecordID: "other-high", ItemID: other, State: "covered", AuthorKind: ResidualAuthorHuman, Seq: (1 << 50) + 999},
				{RecordID: "p-lo", ItemID: target, State: "batched", AuthorKind: ResidualAuthorAgent, Seq: (1 << 40) + 5},
				{RecordID: "d-hi", ItemID: target, State: "no-action", AuthorKind: ResidualAuthorLeader, Seq: (1 << 40) + 10},
				{RecordID: "p-newer", ItemID: target, State: "covered", AuthorKind: ResidualAuthorAgent, Seq: (1 << 41) + 1},
			},
			wantState:   "no-action",
			wantDecID:   "d-hi",
			wantPropID:  "p-newer",
			wantPending: true,
		},
		{
			name: "equal seq tie keeps first decision and hides equal-seq proposal",
			triage: []ResidualTriage{
				{RecordID: "d1", ItemID: target, State: "batched", AuthorKind: ResidualAuthorHuman, Seq: (1 << 35) + 7},
				{RecordID: "d2", ItemID: target, State: "covered", AuthorKind: ResidualAuthorLeader, Seq: (1 << 35) + 7},
				{RecordID: "p1", ItemID: target, State: "no-action", AuthorKind: ResidualAuthorAgent, Seq: (1 << 35) + 7},
			},
			wantState:   "batched",
			wantDecID:   "d1",
			wantPending: false,
		},
		{
			name: "equal seq tie keeps first proposal",
			triage: []ResidualTriage{
				{RecordID: "p1", ItemID: target, State: "batched", AuthorKind: ResidualAuthorAgent, Seq: 42},
				{RecordID: "p2", ItemID: target, State: "covered", AuthorKind: ResidualAuthorAgent, Seq: 42},
			},
			wantState:   ResidualStateOpen,
			wantPropID:  "p1",
			wantPending: true,
		},
		{
			name: "older agent proposal behind newer decision is not pending",
			triage: []ResidualTriage{
				{RecordID: "d1", ItemID: target, State: "carded", AuthorKind: ResidualAuthorHuman, Seq: 100},
				{RecordID: "p-old", ItemID: target, State: "batched", AuthorKind: ResidualAuthorAgent, Seq: 99},
			},
			wantState:   "carded",
			wantDecID:   "d1",
			wantPending: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotState, gotDec, gotProp := effectiveResidual(item, tc.triage)
			// Verify step-by-step correspondence with generated residualeffective kernel.
			kState := residualeffective.Initial(residualEffectiveParams)
			for _, r := range tc.triage {
				hi, lo := splitUint64Words(r.Seq)
				next, ok := residualeffective.Step(kState, residualeffective.Observe{
					SameItem: r.ItemID == item.ItemID,
					Kind:     residualEffectiveAuthorKind(r.AuthorKind),
					State:    residualEffectiveTriageState(r.State),
					SeqHi:    hi,
					SeqLo:    lo,
				}, residualEffectiveParams)
				if !ok {
					t.Fatalf("residualeffective refused valid record %+v", r)
				}
				kState = next
			}
			kEff := residualEffectiveStateString(residualeffective.EffectiveState(kState, residualEffectiveParams), ResidualStateOpen)
			kPend := residualeffective.ProposalPending(kState, residualEffectiveParams)
			if gotState != tc.wantState || gotState != kEff {
				t.Fatalf("effective state = %q (kernel %q), want %q", gotState, kEff, tc.wantState)
			}
			if (gotProp != nil) != tc.wantPending || kPend != tc.wantPending {
				t.Fatalf("pending = %v (kernel %v), want %v", gotProp != nil, kPend, tc.wantPending)
			}
			if tc.wantDecID == "" && gotDec != nil || tc.wantDecID != "" && (gotDec == nil || gotDec.RecordID != tc.wantDecID) {
				t.Fatalf("decision = %+v, want %q", gotDec, tc.wantDecID)
			}
			if tc.wantPropID == "" && gotProp != nil || tc.wantPropID != "" && (gotProp == nil || gotProp.RecordID != tc.wantPropID) {
				t.Fatalf("proposal = %+v, want %q", gotProp, tc.wantPropID)
			}
		})
	}
}

func TestResidualReviewDeferredListVsAcceptContrast(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "residual-deferred-contrast")
	err := WithTransaction(root, LockScope{Groups: []string{ResidualControlGroup}}, func(tx *Transaction) error {
		l := newResidualLedger(tx)
		c, err := l.card(id)
		if err != nil {
			return err
		}
		c.Recorded = true
		c.Items = append(c.Items, ResidualItem{
			ItemID:   residualItemID(id, c.Next),
			TaskID:   id,
			GroupID:  "20260907-evidence-group",
			Source:   ResidualSource{Kind: ResidualSourceReview, RunID: "r1", FindingID: "PM-02"},
			Category: ResidualCategoryReviewDeferred,
			Text:     "deferred review item",
			Seq:      1,
		})
		c.Next++
		l.touch(id)
		return l.flush()
	})
	if err != nil {
		t.Fatal(err)
	}
	itemID := id + ".001"
	if _, err := triageResiduals(root, ResidualAuthorAgent, "triage-agent", "",
		ResidualTriageInput{ItemID: itemID, State: "no-action", Reason: "intentionally deferred"}); err != nil {
		t.Fatal(err)
	}
	// ListResiduals hides review-deferred by default unless IncludeDeferred or Categories names it.
	defList, err := ListResiduals(root, ResidualFilter{})
	if err != nil || len(defList) != 0 {
		t.Fatalf("default list should hide review-deferred: %+v, %v", defList, err)
	}
	incList, err := ListResiduals(root, ResidualFilter{IncludeDeferred: true})
	if err != nil || len(incList) != 1 || incList[0].ItemID != itemID || incList[0].Proposal == nil {
		t.Fatalf("include-deferred list = %+v, %v", incList, err)
	}
	catList, err := ListResiduals(root, ResidualFilter{Categories: []string{ResidualCategoryReviewDeferred}})
	if err != nil || len(catList) != 1 || catList[0].ItemID != itemID {
		t.Fatalf("explicit category list = %+v, %v", catList, err)
	}
	// AcceptResidualProposals with empty Categories does NOT hide review-deferred.
	accepted, err := acceptResiduals(root, ResidualAuthorHuman, "", ResidualFilter{})
	if err != nil || len(accepted) != 1 || accepted[0].ItemID != itemID || accepted[0].State != "no-action" {
		t.Fatalf("accept with empty categories = %+v, %v", accepted, err)
	}
	// Ordinary replace on the card keeps review-sourced items unsuperseded.
	if _, err := recordResiduals(root, id, ResidualRecordInput{None: true}); err != nil {
		t.Fatal(err)
	}
	detail, err := ReadResidual(root, itemID)
	if err != nil || detail.Item.Superseded || detail.Item.EffectiveState != "no-action" {
		t.Fatalf("review item after ordinary --none = %+v, %v", detail, err)
	}
}

func TestResidualCounterOverflowAndBatchBounds(t *testing.T) {
	t.Run("record batch limit and none-with-items precedence", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "residual-record-limit")
		many := make([]ResidualInput, maxResidualItems)
		for i := range many {
			many[i] = ResidualInput{Category: "scope", Text: "item"}
		}
		got, err := recordResiduals(root, id, ResidualRecordInput{Items: many})
		if err != nil || len(got) != maxResidualItems {
			t.Fatalf("200 items: len=%d err=%v", len(got), err)
		}
		before := residualFiles(t, root)
		tooMany := append(slices.Clone(many), ResidualInput{Category: "scope", Text: "overflow"})
		_, err = recordResiduals(root, id, ResidualRecordInput{Items: tooMany})
		requireBoardCode(t, err, "board.residual_too_many_items")
		// None+201 items must still report residual_none_with_items first.
		_, err = recordResiduals(root, id, ResidualRecordInput{None: true, Items: tooMany})
		requireBoardCode(t, err, "board.residual_none_with_items")
		if after := residualFiles(t, root); !slices.Equal(after, before) {
			t.Fatal("refused record batch mutated ledger files")
		}
	})

	t.Run("triage batch limit 500 allowed and 501 refused atomically", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "residual-triage-limit")
		if _, err := recordResiduals(root, id, ResidualRecordInput{Items: items("one")}); err != nil {
			t.Fatal(err)
		}
		itemID := id + ".001"
		entries := make([]ResidualTriageInput, maxResidualTriage)
		for i := range entries {
			entries[i] = ResidualTriageInput{ItemID: itemID, State: "batched", Ref: "batch-run"}
		}
		before := residualFiles(t, root)
		over := append(slices.Clone(entries), ResidualTriageInput{ItemID: itemID, State: "batched", Ref: "batch-run"})
		_, err := triageResiduals(root, ResidualAuthorAgent, "agent", "", over...)
		requireBoardCode(t, err, "board.residual_triage_too_many")
		if after := residualFiles(t, root); !slices.Equal(after, before) {
			t.Fatal("refused 501-entry triage batch mutated ledger")
		}
		out, err := triageResiduals(root, ResidualAuthorAgent, "agent", "", entries...)
		if err != nil || len(out) != maxResidualTriage {
			t.Fatalf("500-entry triage batch: len=%d err=%v", len(out), err)
		}
		_, err = triageResiduals(root, ResidualAuthorAgent, "agent", "")
		requireBoardCode(t, err, "board.residual_triage_empty")
	})

	t.Run("uint64 Seq ceiling refuses writes atomically while --none succeeds", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "residual-seq-ceiling")
		if _, err := recordResiduals(root, id, ResidualRecordInput{Items: items("a", "b")}); err != nil {
			t.Fatal(err)
		}
		if _, err := triageResiduals(root, ResidualAuthorAgent, "agent", "",
			ResidualTriageInput{ItemID: id + ".001", State: "batched", Ref: "batch-a"},
			ResidualTriageInput{ItemID: id + ".002", State: "batched", Ref: "batch-b"}); err != nil {
			t.Fatal(err)
		}
		writeSeq := func(v uint64) {
			t.Helper()
			data, err := json.MarshalIndent(residualSeq{Schema: residualSchema, Seq: v}, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			p := control(root, "groups", ResidualControlGroup, residualSeqName)
			if err := os.WriteFile(p, append(data, '\n'), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		// Two pending items cannot fit at MaxUint64-1 (batch must fail atomically).
		writeSeq(math.MaxUint64 - 1)
		before := residualFiles(t, root)
		_, err := recordResiduals(root, id, ResidualRecordInput{Items: items("x", "y")})
		requireBoardCode(t, err, "board.residual_counter_overflow")
		_, err = triageResiduals(root, ResidualAuthorHuman, "user", "",
			ResidualTriageInput{ItemID: id + ".001", State: "batched", Ref: "batch-a"},
			ResidualTriageInput{ItemID: id + ".002", State: "batched", Ref: "batch-b"})
		requireBoardCode(t, err, "board.residual_counter_overflow")
		_, err = acceptResiduals(root, ResidualAuthorHuman, "", ResidualFilter{})
		requireBoardCode(t, err, "board.residual_counter_overflow")
		if after := residualFiles(t, root); !slices.Equal(after, before) {
			t.Fatal("overflow refusal mutated ledger files at MaxUint64-1")
		}

		// At exact MaxUint64, any 1-step write fails, but --none consumes 0 Seq and succeeds.
		writeSeq(math.MaxUint64)
		before = residualFiles(t, root)
		_, err = recordResiduals(root, id, ResidualRecordInput{Items: items("z")})
		requireBoardCode(t, err, "board.residual_counter_overflow")
		_, err = triageResiduals(root, ResidualAuthorHuman, "user", "",
			ResidualTriageInput{ItemID: id + ".001", State: "batched", Ref: "batch-a"})
		requireBoardCode(t, err, "board.residual_counter_overflow")
		if after := residualFiles(t, root); !slices.Equal(after, before) {
			t.Fatal("overflow refusal mutated ledger files at MaxUint64")
		}
		got, err := recordResiduals(root, id, ResidualRecordInput{None: true})
		if err != nil || len(got) != 0 {
			t.Fatalf("--none at MaxUint64 seq = %v, %v", got, err)
		}
		// Verify seq.json never wrapped to 0.
		rawSeq, err := os.ReadFile(control(root, "groups", ResidualControlGroup, residualSeqName))
		if err != nil {
			t.Fatal(err)
		}
		var persistedSeq residualSeq
		if err := json.Unmarshal(rawSeq, &persistedSeq); err != nil || persistedSeq.Seq != math.MaxUint64 {
			t.Fatalf("seq wrapped or damaged: %+v, %v", persistedSeq, err)
		}
	})

	t.Run("uint64 Next ceiling refuses item allocation while --none succeeds", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "residual-next-ceiling")
		if _, err := recordResiduals(root, id, ResidualRecordInput{Items: items("initial")}); err != nil {
			t.Fatal(err)
		}
		cardPath := control(root, "groups", ResidualControlGroup, filepath.FromSlash(residualCardName(id)))
		raw, err := os.ReadFile(cardPath)
		if err != nil {
			t.Fatal(err)
		}
		var card residualCard
		if err := json.Unmarshal(raw, &card); err != nil {
			t.Fatal(err)
		}
		card.Next = math.MaxUint64
		data, err := json.MarshalIndent(card, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cardPath, append(data, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}

		before := residualFiles(t, root)
		_, err = recordResiduals(root, id, ResidualRecordInput{Items: items("overflow-next")})
		requireBoardCode(t, err, "board.residual_counter_overflow")
		if after := residualFiles(t, root); !slices.Equal(after, before) {
			t.Fatal("Next overflow refusal mutated ledger files")
		}
		// --none consumes 0 Next, preserves Next == MaxUint64 without wrapping to 0.
		if _, err := recordResiduals(root, id, ResidualRecordInput{None: true}); err != nil {
			t.Fatalf("--none at MaxUint64 Next failed: %v", err)
		}
		rawAfter, err := os.ReadFile(cardPath)
		if err != nil {
			t.Fatal(err)
		}
		var afterCard residualCard
		if err := json.Unmarshal(rawAfter, &afterCard); err != nil || afterCard.Next != math.MaxUint64 {
			t.Fatalf("Next wrapped or damaged: %+v, %v", afterCard, err)
		}
	})

	t.Run("corrupt seq.json and index.json schema are refused", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "residual-corrupt-schema")
		if _, err := recordResiduals(root, id, ResidualRecordInput{Items: items("ok")}); err != nil {
			t.Fatal(err)
		}
		seqPath := control(root, "groups", ResidualControlGroup, residualSeqName)
		origSeq, err := os.ReadFile(seqPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(seqPath, []byte(`{"schema":99,"seq":1}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err = recordResiduals(root, id, ResidualRecordInput{Items: items("fail")})
		requireBoardCode(t, err, "board.residual_corrupt")
		if err := os.WriteFile(seqPath, origSeq, 0o600); err != nil {
			t.Fatal(err)
		}
		idxPath := control(root, "groups", ResidualControlGroup, residualIndexName)
		if err := os.WriteFile(idxPath, []byte(`{"schema":99,"tasks":[]}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err = ListResiduals(root, ResidualFilter{})
		requireBoardCode(t, err, "board.residual_corrupt")
	})
}

func TestResidualPruneExemptionRefinesKernel(t *testing.T) {
	for _, tc := range []struct {
		name string
		want bool
	}{
		{ResidualControlGroup, false},
		{"00000000-service-group", false},
		{"20261209-demo-group", true},
		{"not-a-group", false},
	} {
		got := residualPruneGroupEligible(tc.name)
		_, kernelOK := residualledger.Step(residualledger.Initial(residualLedgerParams), residualledger.PruneGroupEligible{
			ValidTaskGroup: taskGroupRe.MatchString(tc.name),
			ReservedPrefix: strings.HasPrefix(tc.name, residualReservedPrefix),
		}, residualLedgerParams)
		if got != tc.want || got != kernelOK {
			t.Errorf("pruneGroupEligible(%q) = %v (kernel %v), want %v", tc.name, got, kernelOK, tc.want)
		}
	}
}

func TestResidualGeneratedGuardNegativeControl(t *testing.T) {
	t.Run("bypassing CheckCounter wraps MaxUint64 to corrupt zero header", func(t *testing.T) {
		cur := uint64(math.MaxUint64)
		// Generated guard refuses advancement at MaxUint64.
		if err := checkResidualCounter(cur, "cards/demo.json"); err == nil {
			t.Fatal("generated CheckCounter accepted MaxUint64")
		}
		// Negative control: bypassing CheckCounter wraps uint64 to 0, which then
		// violates the persisted card-header invariant (Next > 0).
		wrapped := cur + 1
		if wrapped != 0 {
			t.Fatalf("expected uint64 wraparound to 0, got %d", wrapped)
		}
		err := checkResidualCardHeader(&residualCard{Schema: residualSchema, TaskID: "20261209-demo-task", Next: wrapped}, "20261209-demo-task")
		requireBoardCode(t, err, "board.residual_corrupt")
	})

	t.Run("bypassing AdmitTriageRecord commits stale cross-card duplicate while production guard refuses", func(t *testing.T) {
		root := tempBoard(t)
		cardA := gateCard(t, root, "negctrl-a")
		cardB := gateCard(t, root, "negctrl-b")
		if _, err := recordResiduals(root, cardA, ResidualRecordInput{Items: items("a1", "a2")}); err != nil {
			t.Fatal(err)
		}
		if _, err := recordResiduals(root, cardB, ResidualRecordInput{Items: items("b1")}); err != nil {
			t.Fatal(err)
		}
		if _, err := triageResiduals(root, ResidualAuthorAgent, "agent", "",
			ResidualTriageInput{ItemID: cardA + ".001", State: "duplicate", Ref: cardB + ".001"},
			ResidualTriageInput{ItemID: cardA + ".002", State: "batched", Ref: "device-run"}); err != nil {
			t.Fatal(err)
		}
		// Card B supersedes b1, invalidating cardA.001's duplicate reference.
		if _, err := recordResiduals(root, cardB, ResidualRecordInput{None: true}); err != nil {
			t.Fatal(err)
		}
		before := residualFiles(t, root)
		// Production AcceptResidualProposals calls the generated AdmitTriageRecord guard and refuses atomically.
		_, err := acceptResiduals(root, ResidualAuthorHuman, "", ResidualFilter{})
		requireBoardCode(t, err, "board.residual_ref_invalid")
		if after := residualFiles(t, root); !slices.Equal(after, before) {
			t.Fatal("production AcceptResidualProposals wrote partial records on stale duplicate")
		}
		// Negative control: the exact same pending proposal WOULD be written if
		// AdmitTriageRecord revalidation were omitted.
		var staleCandidate *ResidualTriage
		if err := WithTransaction(root, LockScope{Groups: []string{ResidualControlGroup}, ReadOnly: true}, func(tx *Transaction) error {
			c, found, err := newResidualLedger(tx).existing(cardA)
			if err != nil || !found {
				return err
			}
			_, _, staleCandidate = effectiveResidual(c.Items[0], c.Triage)
			return nil
		}); err != nil || staleCandidate == nil {
			t.Fatalf("missing pending stale proposal: %+v, %v", staleCandidate, err)
		}
		// Confirm the kernel directly distinguishes the stale duplicate target.
		st, _ := stepResidualLedger(residualledger.AdmitTriageRecord{
			State:      residualledger.TriageStateDuplicate,
			RefDupLive: false,
		})
		if st.Rejection != residualledger.RejectionRefInvalid {
			t.Fatalf("kernel rejection for stale duplicate = %v, want RejectionRefInvalid", st.Rejection)
		}
		// Recovery: replacing the stale proposal with a valid state restores batch acceptance.
		if _, err := triageResiduals(root, ResidualAuthorAgent, "agent", "",
			ResidualTriageInput{ItemID: cardA + ".001", State: "no-action", Reason: "target superseded on card B"}); err != nil {
			t.Fatal(err)
		}
		accepted, err := acceptResiduals(root, ResidualAuthorHuman, "", ResidualFilter{})
		if err != nil || len(accepted) != 2 {
			t.Fatalf("recovery accept = %+v, %v", accepted, err)
		}
		// Idempotent repeat returns zero records.
		repeat, err := acceptResiduals(root, ResidualAuthorHuman, "", ResidualFilter{})
		if err != nil || len(repeat) != 0 {
			t.Fatalf("repeat accept = %+v, %v", repeat, err)
		}
	})
}

func TestResidualReviewSnapshotCounterOverflow(t *testing.T) {
	root := tempBoard(t)
	const activation = "2000-01-01 00:00"
	id := gateCard(t, root, "residual-snap-overflow")
	batch := "snap-overflow-batch"
	plan := ReviewPlan{
		Schema: 1, Sealed: true, PlanID: "plan-snap-overflow", Author: "coordinator", Basis: "overflow fixture",
		CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id},
		Batches: []ReviewPlanBatch{{BatchID: batch, TaskIDs: []string{id}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: archiveRequirements()}},
	}
	if err := CreateReviewPlan(root, plan); err != nil {
		t.Fatal(err)
	}
	input := archiveInput([]string{id}, "snap-overflow-run", "PMQA")
	input.BatchID = batch
	deferred := ReviewFinding{ID: "PM-01", Tier: "low", Text: "deferred item", Evidence: "a.go:1"}
	run := gateRun(t, root, input, ReviewFindings{Findings: []ReviewFinding{}, NonBlocking: []ReviewFinding{deferred}})
	assignGate(t, root, run, map[string][]string{deferred.ID: {id}})
	d := ReviewDisposition{
		RecordID: "record-pm01", RunID: run.RunID, FindingID: deferred.ID, BatchID: run.BatchID,
		TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: deferred.Text,
		Status: "deferred", Basis: "follow up later",
	}
	if err := SubmitReviewDisposition(root, d, transactionSnapshot(t, root, id).Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := recordResiduals(root, id, ResidualRecordInput{None: true}); err != nil {
		t.Fatal(err)
	}
	// Set seq.json to MaxUint64 so review snapshotting hits the generated counter guard.
	seqPath := control(root, "groups", ResidualControlGroup, residualSeqName)
	data, err := json.MarshalIndent(residualSeq{Schema: residualSchema, Seq: math.MaxUint64}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(seqPath, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	before := residualFiles(t, root)
	s := transactionSnapshot(t, root, id)
	err = WithTransaction(root, LockScope{Tasks: []string{id}, Groups: []string{ResidualControlGroup, reviewControlGroup}}, func(tx *Transaction) error {
		return stageResidualCompletion(tx, id, s.Text, activation)
	})
	requireBoardCode(t, err, "board.residual_counter_overflow")
	if after := residualFiles(t, root); !slices.Equal(after, before) {
		t.Fatal("review snapshot overflow mutated ledger files")
	}
	// Also test Next == MaxUint64 with normal Seq on snapshotReviewResiduals.
	if err := os.WriteFile(seqPath, []byte(`{"schema":1,"seq":10}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cardPath := control(root, "groups", ResidualControlGroup, filepath.FromSlash(residualCardName(id)))
	rawCard, err := os.ReadFile(cardPath)
	if err != nil {
		t.Fatal(err)
	}
	var card residualCard
	if err := json.Unmarshal(rawCard, &card); err != nil {
		t.Fatal(err)
	}
	card.Next = math.MaxUint64
	cardBytes, err := json.MarshalIndent(card, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cardPath, append(cardBytes, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	before = residualFiles(t, root)
	err = WithTransaction(root, LockScope{Tasks: []string{id}, Groups: []string{ResidualControlGroup, reviewControlGroup}}, func(tx *Transaction) error {
		return stageResidualCompletion(tx, id, s.Text, activation)
	})
	requireBoardCode(t, err, "board.residual_counter_overflow")
	if after := residualFiles(t, root); !slices.Equal(after, before) {
		t.Fatal("review snapshot Next overflow mutated ledger files")
	}
}

func TestResidualWrapUpGrantNonePreservesPriorItems(t *testing.T) {
	root, d, exit := wrapUpGrantFixture(t, true)
	id := d.Input.TaskID
	next, err := AuthorizeDispatchWrapUp(root, id, d.Input.ID, d.Revision, "coordinator", "wrap-up only", exit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dispatchMove(t, root, next, "working"); err != nil {
		t.Fatal(err)
	}
	first, err := recordResiduals(root, id, ResidualRecordInput{Items: items("existing item"), Authorization: next.Authorization})
	if err != nil || len(first) != 1 {
		t.Fatalf("grant first record = %+v, %v", first, err)
	}
	// Under wrap-up grant, None=true must NOT supersede the existing item and must keep seq/next unchanged.
	var seqBefore uint64
	if err := WithTransaction(root, LockScope{Groups: []string{ResidualControlGroup}, ReadOnly: true}, func(tx *Transaction) error {
		s, err := newResidualLedger(tx).loadSeq()
		if err != nil {
			return err
		}
		seqBefore = s.Seq
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := recordResiduals(root, id, ResidualRecordInput{None: true, Authorization: next.Authorization})
	if err != nil || len(got) != 1 || got[0].ItemID != first[0].ItemID || got[0].Superseded {
		t.Fatalf("grant --none superseded existing item: %+v, %v", got, err)
	}
	var seqAfter uint64
	if err := WithTransaction(root, LockScope{Groups: []string{ResidualControlGroup}, ReadOnly: true}, func(tx *Transaction) error {
		s, err := newResidualLedger(tx).loadSeq()
		if err != nil {
			return err
		}
		seqAfter = s.Seq
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if seqAfter != seqBefore {
		t.Fatalf("grant --none advanced seq: %d -> %d", seqBefore, seqAfter)
	}
	// Verify timestamp format helper agrees with NewResidualActivation.
	act := NewResidualActivation()
	if !act.HasCurrentSchema() || !act.HasValidStamp() || !act.Valid() {
		t.Fatalf("fresh activation invalid: %+v", act)
	}
	if (ResidualActivation{Schema: 2, ActivatedAt: time.Now().Format("2006-01-02 15:04")}).Valid() {
		t.Fatal("activation with wrong schema reported valid")
	}
}
