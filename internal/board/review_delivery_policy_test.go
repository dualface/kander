package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func deliveryStatsFixture(base, target string) ReviewDeliveryStats {
	return ReviewDeliveryStats{
		Schema:         1,
		Base:           base,
		Target:         target,
		ChangedFiles:   15,
		MarkdownFiles:  2,
		GeneratedFiles: 1,
		CountedFiles:   12,
		AddedLines:     340,
		DeletedLines:   120,
	}
}

// B1 & B2: CreateReviewPlan stores delivery_stats on new batch records only,
// strips it from plan records and member copies without mutating caller input,
// and accepts plan replays with different or missing delivery_stats.
func TestReviewDeliveryStatsPlanCreateAndReplay(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "dstats-plan")
	base := strings.Repeat("a", 40)
	mid := strings.Repeat("b", 40)
	head := strings.Repeat("c", 40)
	reqs := map[string]string{"PMQA": "required", "Security": "N/A: fixture"}
	stats1 := deliveryStatsFixture(base, mid)
	stats2 := ReviewDeliveryStats{
		Schema:         1,
		Base:           base,
		Target:         head,
		ChangedFiles:   20,
		MarkdownFiles:  3,
		GeneratedFiles: 2,
		CountedFiles:   15,
		AddedLines:     500,
		DeletedLines:   180,
	}
	p := ReviewPlan{
		Schema: 1, PlanID: "plan-dstats", Author: "coordinator", Basis: "measure", CWD: "/repo", ReportLanguage: "en",
		TaskIDs: []string{id},
		Batches: []ReviewPlanBatch{
			{BatchID: "batch-1", TaskIDs: []string{id}, Base: base, TargetCommit: mid, Requirements: reqs, DeliveryStats: &stats1},
			{BatchID: "batch-2", PreviousBatchID: "batch-1", TaskIDs: []string{id}, Base: mid, TargetCommit: head, Requirements: reqs, DeliveryStats: &stats2},
		},
	}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	// Caller's ReviewPlan and its DeliveryStats pointers must remain untouched.
	if p.Batches[0].DeliveryStats != &stats1 || *p.Batches[0].DeliveryStats != stats1 {
		t.Fatalf("caller batch-1 delivery_stats mutated: %+v", p.Batches[0].DeliveryStats)
	}
	if p.Batches[1].DeliveryStats != &stats2 || *p.Batches[1].DeliveryStats != stats2 {
		t.Fatalf("caller batch-2 delivery_stats mutated: %+v", p.Batches[1].DeliveryStats)
	}

	// Batch records store delivery_stats with the exact nine JSON keys.
	for _, tc := range []struct {
		batchID string
		want    ReviewDeliveryStats
	}{
		{"batch-1", stats1},
		{"batch-2", stats2},
	} {
		batch, err := ReadReviewBatch(root, tc.batchID)
		testassert.NoErr(t, err)
		testassert.False(t, batch.DeliveryStats == nil || *batch.DeliveryStats != tc.want, "%s delivery_stats = %+v, want %+v", tc.batchID, batch.DeliveryStats, tc.want)
		raw, err := os.ReadFile(control(root, "groups", reviewControlGroup, reviewBatchName(tc.batchID)))
		testassert.NoErr(t, err)
		var doc map[string]any
		testassert.NoErr(t, json.Unmarshal(raw, &doc))
		ds, ok := doc["delivery_stats"].(map[string]any)
		testassert.True(t, ok, "%s missing delivery_stats object: %s", tc.batchID, raw)
		wantKeys := []string{"schema", "base", "target", "changed_files", "markdown_files", "generated_files", "counted_files", "added_lines", "deleted_lines"}
		if len(ds) != len(wantKeys) {
			t.Fatalf("%s delivery_stats has %d keys (%v), want %d", tc.batchID, len(ds), ds, len(wantKeys))
		}
		for _, k := range wantKeys {
			testassert.HasKey(t, ds, k, "%s delivery_stats missing key %q", tc.batchID, k)
		}
	}

	// Plan record and member copy must not contain delivery_stats.
	planRaw, err := os.ReadFile(control(root, "groups", reviewControlGroup, planName(p.PlanID)))
	testassert.NoErr(t, err)
	testassert.False(t, bytes.Contains(planRaw, []byte("delivery_stats")), "plan record must not contain delivery_stats: %s", planRaw)
	_, cardPlanRaw, err := readCardDocumentForTest(root, id, "reviews/plan.json")
	testassert.NoErr(t, err)
	testassert.NotContains(t, cardPlanRaw, "delivery_stats", "member plan copy must not contain delivery_stats: %s", cardPlanRaw)

	// B2: Replay with different delivery_stats succeeds and keeps stored batch.
	different := stats1
	different.CountedFiles = 99
	different.ChangedFiles = 102
	replay := p
	replay.Batches = []ReviewPlanBatch{
		{BatchID: "batch-1", TaskIDs: []string{id}, Base: base, TargetCommit: mid, Requirements: reqs, DeliveryStats: &different},
		{BatchID: "batch-2", PreviousBatchID: "batch-1", TaskIDs: []string{id}, Base: mid, TargetCommit: head, Requirements: reqs, DeliveryStats: nil},
	}
	testassert.NoErr(t, CreateReviewPlan(root, replay), "replay with different/missing delivery_stats")
	after, err := ReadReviewBatch(root, "batch-1")
	testassert.False(t, err != nil || after.DeliveryStats == nil || *after.DeliveryStats != stats1, "batch-1 changed on replay: %+v %v", after.DeliveryStats, err)
	after2, err := ReadReviewBatch(root, "batch-2")
	testassert.False(t, err != nil || after2.DeliveryStats == nil || *after2.DeliveryStats != stats2, "batch-2 changed on replay: %+v %v", after2.DeliveryStats, err)
}

// B3: A plan that adopts an already-existing batch does not add delivery_stats.
func TestReviewDeliveryStatsPlanAdoptsExistingBatchUnchanged(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "dstats-adopt")
	input := archiveInput([]string{id}, "adopt-run", "PMQA")
	testassert.NoErr(t, testassert.ErrOf3(PrepareReviewRunWithTransaction(root, input, archiveRequirements(), nil, nil, archiveOriginals(), "test")))
	stats := deliveryStatsFixture(input.Base, input.Commit)
	p := ReviewPlan{
		Schema: 1, PlanID: "plan-adopt", Author: "coordinator", Basis: "adopt", CWD: input.CWD, ReportLanguage: "en",
		TaskIDs: []string{id},
		Batches: []ReviewPlanBatch{
			{BatchID: input.BatchID, TaskIDs: []string{id}, Base: input.Base, TargetCommit: input.Commit, Requirements: archiveRequirements(), DeliveryStats: &stats},
		},
	}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	batch, err := ReadReviewBatch(root, input.BatchID)
	testassert.NoErr(t, err)
	testassert.Nil(t, batch.DeliveryStats, "adopted batch should not gain delivery_stats: %+v", batch.DeliveryStats)
}

// B4: Extending a plan stores delivery_stats on the new batch, strips it from
// the plan record, preserves it in plan-history request without mutating x.Batch,
// and re-appending a previously dropped batch keeps the stored delivery_stats.
func TestReviewDeliveryStatsPlanExtensionAndReappend(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "dstats-extend")
	base := strings.Repeat("a", 40)
	mid := strings.Repeat("b", 40)
	head := strings.Repeat("c", 40)
	reqs := map[string]string{"PMQA": "required", "Security": "N/A: fixture"}
	stats1 := deliveryStatsFixture(base, mid)
	p := ReviewPlan{
		Schema: 1, PlanID: "plan-ext", Author: "coordinator", Basis: "initial", CWD: "/repo", ReportLanguage: "en",
		TaskIDs: []string{id},
		Batches: []ReviewPlanBatch{
			{BatchID: "batch", TaskIDs: []string{id}, Base: base, TargetCommit: mid, Requirements: reqs, DeliveryStats: &stats1},
		},
	}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	run := gateRun(t, root, archiveInput([]string{id}, "pmqa-1", "PMQA"), emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(PublishReviewDisposition(root, "batch")))
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})))

	stats2 := ReviewDeliveryStats{
		Schema: 1, Base: base, Target: head,
		ChangedFiles: 10, MarkdownFiles: 1, GeneratedFiles: 2, CountedFiles: 7, AddedLines: 90, DeletedLines: 10,
	}
	ext := ReviewPlanExtension{
		PlanID: p.PlanID, ExpectedRevision: 1, Author: "coordinator", Basis: "append",
		Batch: &ReviewPlanBatch{
			BatchID: "batch-two", PreviousBatchID: "batch", TaskIDs: []string{id},
			Base: mid, TargetCommit: head, Requirements: reqs, DeliveryStats: &stats2,
		},
	}
	testassert.NoErr(t, ExtendReviewPlanWithTransaction(root, ext, nil))
	testassert.False(t, // Caller's x.Batch must not be mutated.
		ext.Batch.DeliveryStats != &stats2 || *ext.Batch.DeliveryStats != stats2, "caller ext.Batch.DeliveryStats mutated: %+v", ext.Batch.DeliveryStats)
	appended, err := ReadReviewBatch(root, "batch-two")
	testassert.False(t, err != nil || appended.DeliveryStats == nil || *appended.DeliveryStats != stats2, "appended batch = %+v, err = %v", appended.DeliveryStats, err)
	planRaw, err := os.ReadFile(control(root, "groups", reviewControlGroup, planName(p.PlanID)))
	testassert.NoErr(t, err)
	testassert.False(t, bytes.Contains(planRaw, []byte("delivery_stats")), "extended plan record contains delivery_stats: %s", planRaw)
	histRaw, err := os.ReadFile(control(root, "groups", reviewControlGroup, "plan-history", p.PlanID, "2.json"))
	testassert.NoErr(t, err)
	var hist struct {
		Previous json.RawMessage     `json:"previous"`
		Request  ReviewPlanExtension `json:"request"`
	}
	testassert.NoErr(t, json.Unmarshal(histRaw, &hist))
	testassert.False(t, bytes.Contains(hist.Previous, []byte("delivery_stats")), "plan-history previous contains delivery_stats: %s", hist.Previous)
	testassert.False(t, hist.Request.Batch == nil || hist.Request.Batch.DeliveryStats == nil || *hist.Request.Batch.DeliveryStats != stats2, "plan-history request.batch.delivery_stats = %+v, want %+v", hist.Request.Batch, stats2)

	// Drop the unused tail batch, then re-append with the same batch ID using
	// different delivery_stats and again with nil delivery_stats: both succeed
	// and preserve the original stored delivery_stats.
	dropReq := ReviewPlanExtension{
		PlanID: p.PlanID, ExpectedRevision: 2, Author: "coordinator", Basis: "drop tail",
		DropBatches: []string{"batch-two"},
	}
	testassert.NoErr(t, ExtendReviewPlanWithTransaction(root, dropReq, nil))
	diffStats := stats2
	diffStats.CountedFiles = 1
	diffStats.ChangedFiles = 4
	reappend1 := ReviewPlanExtension{
		PlanID: p.PlanID, ExpectedRevision: 3, Author: "coordinator", Basis: "reappend diff",
		Batch: &ReviewPlanBatch{
			BatchID: "batch-two", PreviousBatchID: "batch", TaskIDs: []string{id},
			Base: mid, TargetCommit: head, Requirements: reqs, DeliveryStats: &diffStats,
		},
	}
	testassert.NoErr(t, ExtendReviewPlanWithTransaction(root, reappend1, nil), "reappend with different delivery_stats")
	stored, err := ReadReviewBatch(root, "batch-two")
	testassert.False(t, err != nil || stored.DeliveryStats == nil || *stored.DeliveryStats != stats2, "stored delivery_stats changed after reappend1: %+v %v", stored.DeliveryStats, err)

	dropReq2 := ReviewPlanExtension{
		PlanID: p.PlanID, ExpectedRevision: 4, Author: "coordinator", Basis: "drop tail 2",
		DropBatches: []string{"batch-two"},
	}
	testassert.NoErr(t, ExtendReviewPlanWithTransaction(root, dropReq2, nil))
	reappend2 := ReviewPlanExtension{
		PlanID: p.PlanID, ExpectedRevision: 5, Author: "coordinator", Basis: "reappend nil",
		Batch: &ReviewPlanBatch{
			BatchID: "batch-two", PreviousBatchID: "batch", TaskIDs: []string{id},
			Base: mid, TargetCommit: head, Requirements: reqs, DeliveryStats: nil,
		},
	}
	testassert.NoErr(t, ExtendReviewPlanWithTransaction(root, reappend2, nil), "reappend with nil delivery_stats")
	stored, err = ReadReviewBatch(root, "batch-two")
	testassert.False(t, err != nil || stored.DeliveryStats == nil || *stored.DeliveryStats != stats2, "stored delivery_stats changed after reappend2: %+v %v", stored.DeliveryStats, err)
}

// B5: Invalid delivery_stats shapes are rejected without writing plan or batch records.
func TestReviewDeliveryStatsValidationRejections(t *testing.T) {
	base := strings.Repeat("a", 40)
	mid := strings.Repeat("b", 40)
	head := strings.Repeat("c", 40)
	reqs := map[string]string{"PMQA": "required", "Security": "N/A: fixture"}
	naReqs := map[string]string{"PMQA": "N/A: docs only", "Security": "N/A: docs only"}

	cases := []struct {
		name    string
		batchID string
		batches func(id string) []ReviewPlanBatch
	}{
		{
			name: "schema 0", batchID: "b-schema0",
			batches: func(id string) []ReviewPlanBatch {
				s := deliveryStatsFixture(base, mid)
				s.Schema = 0
				return []ReviewPlanBatch{{BatchID: "b-schema0", TaskIDs: []string{id}, Base: base, TargetCommit: mid, Requirements: reqs, DeliveryStats: &s}}
			},
		},
		{
			name: "schema 2", batchID: "b-schema2",
			batches: func(id string) []ReviewPlanBatch {
				s := deliveryStatsFixture(base, mid)
				s.Schema = 2
				return []ReviewPlanBatch{{BatchID: "b-schema2", TaskIDs: []string{id}, Base: base, TargetCommit: mid, Requirements: reqs, DeliveryStats: &s}}
			},
		},
		{
			name: "bad base sha", batchID: "b-badbase",
			batches: func(id string) []ReviewPlanBatch {
				s := deliveryStatsFixture("not-a-sha", mid)
				return []ReviewPlanBatch{{BatchID: "b-badbase", TaskIDs: []string{id}, Base: base, TargetCommit: mid, Requirements: reqs, DeliveryStats: &s}}
			},
		},
		{
			name: "bad target sha", batchID: "b-badtarget",
			batches: func(id string) []ReviewPlanBatch {
				s := deliveryStatsFixture(base, "short")
				return []ReviewPlanBatch{{BatchID: "b-badtarget", TaskIDs: []string{id}, Base: base, TargetCommit: mid, Requirements: reqs, DeliveryStats: &s}}
			},
		},
		{
			name: "target mismatch", batchID: "b-targetmm",
			batches: func(id string) []ReviewPlanBatch {
				s := deliveryStatsFixture(base, head)
				return []ReviewPlanBatch{{BatchID: "b-targetmm", TaskIDs: []string{id}, Base: base, TargetCommit: mid, Requirements: reqs, DeliveryStats: &s}}
			},
		},
		{
			name: "base mismatch on create second batch", batchID: "b-basemm2",
			batches: func(id string) []ReviewPlanBatch {
				s1 := deliveryStatsFixture(base, mid)
				s2 := deliveryStatsFixture(mid, head) // should be base, not mid
				return []ReviewPlanBatch{
					{BatchID: "b-first", TaskIDs: []string{id}, Base: base, TargetCommit: mid, Requirements: reqs, DeliveryStats: &s1},
					{BatchID: "b-basemm2", PreviousBatchID: "b-first", TaskIDs: []string{id}, Base: mid, TargetCommit: head, Requirements: reqs, DeliveryStats: &s2},
				}
			},
		},
		{
			name: "count sum mismatch", batchID: "b-sum",
			batches: func(id string) []ReviewPlanBatch {
				s := deliveryStatsFixture(base, mid)
				s.CountedFiles++
				return []ReviewPlanBatch{{BatchID: "b-sum", TaskIDs: []string{id}, Base: base, TargetCommit: mid, Requirements: reqs, DeliveryStats: &s}}
			},
		},
		{
			name: "count sum uint64 overflow", batchID: "b-overflow",
			batches: func(id string) []ReviewPlanBatch {
				s := deliveryStatsFixture(base, mid)
				s.ChangedFiles = 0
				s.MarkdownFiles = ^uint64(0)
				s.GeneratedFiles = 1
				s.CountedFiles = 0
				return []ReviewPlanBatch{{BatchID: "b-overflow", TaskIDs: []string{id}, Base: base, TargetCommit: mid, Requirements: reqs, DeliveryStats: &s}}
			},
		},
		{
			name: "non-git batch with stats", batchID: "b-nongit",
			batches: func(id string) []ReviewPlanBatch {
				s := deliveryStatsFixture(base, mid)
				return []ReviewPlanBatch{{BatchID: "b-nongit", TaskIDs: []string{id}, Base: "N/A", TargetCommit: "N/A", Requirements: naReqs, DeliveryStats: &s}}
			},
		},
		{
			name: "missing count keys from JSON", batchID: "b-missingkeys",
			batches: func(id string) []ReviewPlanBatch {
				var s ReviewDeliveryStats
				testassert.NoErr(t, json.Unmarshal([]byte(`{"schema":1,"base":"`+base+`","target":"`+mid+`"}`), &s))
				return []ReviewPlanBatch{{BatchID: "b-missingkeys", TaskIDs: []string{id}, Base: base, TargetCommit: mid, Requirements: reqs, DeliveryStats: &s}}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			id := gateCard(t, root, "dstats-reject")
			p := ReviewPlan{
				Schema: 1, PlanID: "plan-reject", Author: "coordinator", Basis: "reject", CWD: "/repo", ReportLanguage: "en",
				TaskIDs: []string{id},
				Batches: tc.batches(id),
			}
			err := CreateReviewPlan(root, p)
			testassert.Err(t, err, "expected error for %s", tc.name)
			if !strings.Contains(err.Error(), "delivery_stats") || !strings.Contains(err.Error(), tc.batchID) {
				t.Fatalf("error %q must contain delivery_stats and %q", err.Error(), tc.batchID)
			}
			testassert.Err(t, testassert.ErrOf(ReadReviewPlan(root, p.PlanID)), "plan record was written on rejection")
			testassert.Err(t, testassert.ErrOf(ReadReviewBatch(root, tc.batchID)), "batch record %s was written on rejection", tc.batchID)
		})
	}

	// Extension with wrong range base is also rejected without updating plan or writing batch.
	t.Run("base mismatch on extend", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "dstats-ext-reject")
		p := ReviewPlan{
			Schema: 1, PlanID: "plan-ext-rej", Author: "coordinator", Basis: "initial", CWD: "/repo", ReportLanguage: "en",
			TaskIDs: []string{id},
			Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: base, TargetCommit: mid, Requirements: reqs}},
		}
		testassert.NoErr(t, CreateReviewPlan(root, p))
		run := gateRun(t, root, archiveInput([]string{id}, "pmqa-ext-rej", "PMQA"), emptyFindings())
		assignGate(t, root, run, map[string][]string{})
		testassert.NoErr(t, testassert.ErrOf(PublishReviewDisposition(root, "batch")))
		testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})))
		badStats := deliveryStatsFixture(mid, head) // should be base, not mid
		ext := ReviewPlanExtension{
			PlanID: p.PlanID, ExpectedRevision: 1, Author: "coordinator", Basis: "bad extend",
			Batch: &ReviewPlanBatch{
				BatchID: "batch-bad-ext", PreviousBatchID: "batch", TaskIDs: []string{id},
				Base: mid, TargetCommit: head, Requirements: reqs, DeliveryStats: &badStats,
			},
		}
		err := ExtendReviewPlanWithTransaction(root, ext, nil)
		testassert.Err(t, err, "expected error for extension with wrong base")
		if !strings.Contains(err.Error(), "delivery_stats") || !strings.Contains(err.Error(), "batch-bad-ext") {
			t.Fatalf("error %q must contain delivery_stats and batch-bad-ext", err.Error())
		}
		stored, err := ReadReviewPlan(root, p.PlanID)
		testassert.False(t, err != nil || stored.Revision != 1, "plan record mutated on rejection: rev=%d err=%v", stored.Revision, err)
		testassert.Err(t, testassert.ErrOf(ReadReviewBatch(root, "batch-bad-ext")), "batch-bad-ext was written on rejection")
	})
}

// B6: Aggregate view excludes delivery_stats so view_hash is identical with or
// without delivery_stats, and closure succeeds.
func TestReviewDeliveryStatsExcludedFromAggregateViewAndDigest(t *testing.T) {
	base := strings.Repeat("a", 40)
	target := strings.Repeat("b", 40)
	reqs := map[string]string{"PMQA": "required", "Security": "N/A: fixture"}

	root := tempBoard(t)
	id := gateCard(t, root, "dstats-view")
	stats := deliveryStatsFixture(base, target)
	p := ReviewPlan{
		Schema: 1, PlanID: "plan-view", Author: "coordinator", Basis: "view", CWD: "/repo", ReportLanguage: "en",
		TaskIDs: []string{id},
		Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: base, TargetCommit: target, Requirements: reqs, DeliveryStats: &stats}},
	}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	run := gateRun(t, root, archiveInput([]string{id}, "pmqa-view", "PMQA"), emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(PublishReviewDisposition(root, "batch")))
	viewWith, err := ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	raw, err := json.Marshal(viewWith)
	testassert.NoErr(t, err)
	testassert.False(t, bytes.Contains(raw, []byte("delivery_stats")), "aggregate view JSON must not contain delivery_stats: %s", raw)
	hashWith := ReviewViewDigest(viewWith)

	// Compare against the exact same batch record with DeliveryStats cleared.
	stored, err := ReadReviewBatch(root, "batch")
	testassert.NoErr(t, err)
	testassert.NotNil(t, stored.DeliveryStats, "expected delivery_stats on stored batch")
	storedNoStats := stored
	storedNoStats.DeliveryStats = nil
	testassert.NoErr(t, WithTransaction(root, reviewScope([]string{id}, false), func(tx *Transaction) error {
		return tx.PutGroup(reviewControlGroup, reviewBatchName("batch"), reviewJSON(storedNoStats))
	}))
	viewWithout, err := ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	hashWithout := ReviewViewDigest(viewWithout)
	testassert.DeepEq(t, viewWithout, viewWith, "views differ:\nwithout=%+v\nwith=%+v", viewWithout, viewWith)
	testassert.Eq(t, hashWithout, hashWith, "view_hash differs: without=%s with=%s", hashWithout, hashWith)
	testassert.NoErr(t, // Restore DeliveryStats and verify the batch closes normally.
		WithTransaction(root, reviewScope([]string{id}, false), func(tx *Transaction) error {
			return tx.PutGroup(reviewControlGroup, reviewBatchName("batch"), reviewJSON(stored))
		}))
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})), "closing batch with delivery_stats")
}

// B7: advance, retarget_batches, and sync_targets preserve delivery_stats.
func TestReviewDeliveryStatsPreservedAcrossAdvanceRetargetAndSync(t *testing.T) {
	base := strings.Repeat("a", 40)
	t1 := strings.Repeat("b", 40)
	t2 := strings.Repeat("c", 40)
	t3 := strings.Repeat("d", 40)
	reqs := map[string]string{"PMQA": "required", "Security": "N/A: fixture"}

	t.Run("advance and sync_targets", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "dstats-adv")
		stats := deliveryStatsFixture(base, t1)
		p := ReviewPlan{
			Schema: 1, PlanID: "plan-adv", Author: "coordinator", Basis: "adv", CWD: "/repo", ReportLanguage: "en",
			TaskIDs: []string{id},
			Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: base, TargetCommit: t1, Requirements: reqs, DeliveryStats: &stats}},
		}
		testassert.NoErr(t, CreateReviewPlan(root, p))
		testassert.NoErr(t, AdvanceReviewBatch(root, ReviewBatchAdvance{
			BatchID:          "batch",
			ExpectedRevision: 1,
			Advance: ReviewAdvance{
				PreviousTarget: t1,
				Target:         t2,
				Reason:         "fix",
				Deliveries:     map[string]string{t2: id},
			},
		}))
		afterAdv, err := ReadReviewBatch(root, "batch")
		testassert.False(t, err != nil || afterAdv.DeliveryStats == nil || *afterAdv.DeliveryStats != stats, "after advance delivery_stats = %+v, err = %v", afterAdv.DeliveryStats, err)
		// Simulate a legacy plan whose batch target lags behind the runtime batch
		// so sync_targets rewrites the plan while preserving batch delivery_stats.
		plan, err := ReadReviewPlan(root, p.PlanID)
		testassert.NoErr(t, err)
		plan.Batches[0].TargetCommit = t1
		testassert.NoErr(t, WithTransaction(root, reviewScope([]string{id}, false), func(tx *Transaction) error {
			if err := putPlanCopies(tx, plan); err != nil {
				return err
			}
			return tx.PutGroup(reviewControlGroup, planName(plan.PlanID), reviewJSON(plan))
		}))
		testassert.NoErr(t, ExtendReviewPlanWithTransaction(root, ReviewPlanExtension{
			PlanID: p.PlanID, ExpectedRevision: plan.Revision, Author: "coordinator", Basis: "sync",
			SyncTargets: map[string]string{"batch": t2},
		}, nil))
		afterSync, err := ReadReviewBatch(root, "batch")
		testassert.False(t, err != nil || afterSync.DeliveryStats == nil || *afterSync.DeliveryStats != stats, "after sync_targets delivery_stats = %+v, err = %v", afterSync.DeliveryStats, err)
	})

	t.Run("retarget_batches", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "dstats-retarget")
		stats := deliveryStatsFixture(base, t1)
		p := ReviewPlan{
			Schema: 1, PlanID: "plan-ret", Author: "coordinator", Basis: "ret", CWD: "/repo", ReportLanguage: "en",
			TaskIDs: []string{id},
			Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: base, TargetCommit: t1, Requirements: reqs, DeliveryStats: &stats}},
		}
		testassert.NoErr(t, CreateReviewPlan(root, p))
		testassert.NoErr(t, ExtendReviewPlanWithTransaction(root, ReviewPlanExtension{
			PlanID: p.PlanID, ExpectedRevision: 1, Author: "coordinator", Basis: "retarget",
			RetargetBatches: map[string]ReviewBatchRetarget{
				"batch": {PreviousBase: base, PreviousTarget: t1, Base: base, Target: t3},
			},
		}, nil))
		afterRet, err := ReadReviewBatch(root, "batch")
		testassert.False(t, err != nil || afterRet.DeliveryStats == nil || *afterRet.DeliveryStats != stats, "after retarget_batches delivery_stats = %+v, err = %v", afterRet.DeliveryStats, err)
	})
}

// B8: Older batch records without delivery_stats re-encode byte-identically.
func TestReviewDeliveryStatsLegacyBatchReencodeBytesIdentical(t *testing.T) {
	orig := ReviewBatch{
		PlanID:          "plan-old",
		TaskContextHash: "ctx",
		Schema:          1,
		BatchID:         "batch-old",
		TaskIDs:         []string{"20261208-old-task"},
		Base:            strings.Repeat("a", 40),
		TargetCommit:    strings.Repeat("b", 40),
		ReportLanguage:  "en",
		Requirements:    map[string]string{"PMQA": "required", "Security": "N/A: fixture"},
		Revision:        1,
	}
	before := reviewJSON(orig)
	testassert.NotContains(t, before, "delivery_stats", "unexpected delivery_stats in legacy batch JSON: %s", before)
	var decoded ReviewBatch
	testassert.NoErr(t, DecodeReviewJSON([]byte(before), &decoded))
	after := reviewJSON(decoded)
	testassert.Eq(t, before, after, "re-encoded bytes differ:\nbefore=%s\nafter=%s", before, after)
}

// A batch keeps the policy revision and the decisions of the request that
// created it, from a plan, an extension, or a run. The plan record keeps the
// decisions its author gave and never the policy revision, so an exact retry
// with another revision is the same plan; progress lists the batch records.
func TestReviewBatchesKeepTheAttestationOfTheRequestThatCreatedThem(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "attested")
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: fixture"}
	given := map[string]string{"Security": "decision-1", "PMQA": "unused"}
	p := ReviewPlan{Schema: 1, PlanID: "plan-attested", Author: "coordinator", Basis: "attest", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, PolicyRevision: 7,
		Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: requirements, RequirementDecisions: given}}}
	used := map[string]string{"Security": "decision-1"}
	testassert.NoErr(t, createReviewPlan(root, p, true, BatchAttestations{"batch": {PolicyRevision: 7, RequirementDecisions: used}}))
	batch, err := ReadReviewBatch(root, "batch")
	testassert.False(t, err != nil || batch.PolicyRevision != 7 || !reflect.DeepEqual(batch.RequirementDecisions, used), "planned batch: %+v %v", batch, err)
	view, err := ReadReviewBatchView(root, "batch")
	testassert.False(t, err != nil || view.Batch.PolicyRevision != 7 || !reflect.DeepEqual(view.Batch.RequirementDecisions, used), "aggregate view: %+v %v", view.Batch, err)
	stored, err := ReadReviewPlan(root, p.PlanID)
	testassert.False(t, err != nil || stored.PolicyRevision != 0 || !reflect.DeepEqual(stored.Batches[0].RequirementDecisions, given), "plan record: %+v %v", stored, err)
	p.PolicyRevision = 9
	testassert.NoErr(t, createReviewPlan(root, p, true, nil), "exact retry with another policy revision")
	progress, err := ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || !reflect.DeepEqual(progress.BatchPolicies, map[string]ReviewBatchPolicy{"batch": {PolicyRevision: 7, RequirementDecisions: used}}), "progress: %+v %v", progress, err)

	run := gateRun(t, root, archiveInput([]string{id}, "pmqa", "PMQA"), emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(PublishReviewDisposition(root, "batch")))
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})))
	next := ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, Author: "coordinator", Basis: "append", PolicyRevision: 8,
		Batch: &ReviewPlanBatch{BatchID: "batch-two", PreviousBatchID: "batch", TaskIDs: []string{id}, Base: strings.Repeat("b", 40), TargetCommit: strings.Repeat("c", 40), Requirements: requirements}}
	testassert.NoErr(t, ExtendReviewPlanWithTransaction(root, next, BatchAttestations{"batch-two": {PolicyRevision: 8}}))
	appended, err := ReadReviewBatch(root, "batch-two")
	testassert.False(t, err != nil || appended.PolicyRevision != 8 || appended.RequirementDecisions != nil, "appended batch: %+v %v", appended, err)
	progress, err = ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || progress.BatchPolicies["batch-two"].PolicyRevision != 8 || len(progress.BatchPolicies) != 2, "progress after extension: %+v %v", progress, err)
}

// A run that creates its batch records the attestation; a later run of the
// same batch leaves the batch record as it was.
func TestReviewRunRecordsTheAttestationOnlyWhenItCreatesTheBatch(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "attested-run")
	attest := BatchAttestations{"batch": {PolicyRevision: 3, RequirementDecisions: map[string]string{"Security": "decision-2"}}}
	if _, fresh, err := PrepareReviewRunWithTransaction(root, archiveInput([]string{id}, "first", "PMQA"), archiveRequirements(), attest, nil, archiveOriginals(), "test"); err != nil || !fresh {
		t.Fatalf("first run: %v %v", fresh, err)
	}
	later := BatchAttestations{"batch": {PolicyRevision: 4}}
	testassert.NoErr(t, testassert.ErrOf3(PrepareReviewRunWithTransaction(root, archiveInput([]string{id}, "second", "PMQA"), archiveRequirements(), later, nil, archiveOriginals(), "test")))
	batch, err := ReadReviewBatch(root, "batch")
	testassert.False(t, err != nil || batch.PolicyRevision != 3 || batch.RequirementDecisions["Security"] != "decision-2", "batch: %+v %v", batch, err)
}

// A card without SIZE takes the size of its storage form.
func TestTaskSizeOfACardWithoutSize(t *testing.T) {
	for path, want := range map[string]string{"kanban/todo/20261127-old-task.md": "small", "kanban/todo/20261127-new-task": "large"} {
		if size, err := TaskSize(Entry{TaskID: "20261127-x-task", Path: path}, "# Old\n\n- TYPE: Feature\n"); err != nil || size != want {
			t.Fatalf("%s: %s %v", path, size, err)
		}
	}
	if size, err := TaskSize(Entry{Path: "kanban/todo/20261127-x-task"}, "# X\n\n- TYPE: Feature\n- SIZE: small\n"); err != nil || size != "small" {
		t.Fatalf("explicit size: %s %v", size, err)
	}
}

func TestAtomicReviewRunPublicationRollsBackEveryMemberOnReceiptFailure(t *testing.T) {
	root := tempBoard(t)
	ids := []string{archiveCard(t, root, "atomic-first"), archiveCard(t, root, "atomic-second")}
	run := finalizedRun(t, root, archiveInput(ids, "atomic-run", "PMQA"))
	before := make(map[string]Snapshot)
	for _, id := range ids {
		before[id] = transactionSnapshot(t, root, id)
	}
	rejected := errors.New("injected service receipt failure")
	_, err := PublishReviewRunAtomic(root, run.RunID, TransactionExtension{After: func(*Transaction) error { return rejected }})
	testassert.ErrIs(t, err, rejected)
	for _, id := range ids {
		after := transactionSnapshot(t, root, id)
		testassert.False(t, after.Revision != before[id].Revision || after.Text != before[id].Text, "partial member publication escaped the transaction")
	}
	published, err := PublishReviewRunAtomic(root, run.RunID)
	testassert.NoErr(t, err)
	operation := ""
	for _, id := range ids {
		after := transactionSnapshot(t, root, id)
		testassert.False(t, after.Revision != before[id].Revision+1 || !published.Published[id], "member missing atomic publication")
		testassert.False(t, operation != "" && after.OperationID != operation, "member copies used separate redo transactions")
		operation = after.OperationID
	}
	testassert.NoErr(t, ReviewPublicationComplete(root, run.RunID))
}

func TestIncrementalSupplementCannotReplaceAutomaticSource(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "source")
	gatePlan(t, root, []string{id}, archiveRequirements())
	input := archiveInput([]string{id}, "pm", "PMQA")
	input.FindingsSchema = 1
	run := gateRun(t, root, input, emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	source, err := ReviewIncrementalContext(root, run.RunID)
	testassert.NoErr(t, err)
	supplement := "Caller context\r\n多字节\n" + contextPrefix + "0\n" + contextSeparator
	merged := MergeReviewContext(source, supplement)
	actual, extra, err := SplitReviewContext(merged)
	testassert.False(t, err != nil || string(actual) != string(source) || extra != supplement, "source/supplement bytes lost")
	input.RunID, input.PreviousRunID, input.ReviewedCommit, input.Commit = "next", run.RunID, run.Commit, strings.Repeat("c", 40)
	advance := &ReviewAdvance{PreviousTarget: run.Commit, Target: input.Commit, Reason: "member fix", Deliveries: map[string]string{input.Commit: id}}
	originals := archiveOriginals()
	originals["review-context.md"] = MergeReviewContext([]byte("replacement source"), supplement)
	testassert.ErrContains(t, testassert.ErrOf3(PrepareReviewRun(root, input, nil, advance, originals, "test")), "incremental source changed", "source substitution accepted")
	originals["review-context.md"] = merged
	testassert.NoErr(t, testassert.ErrOf3(PrepareReviewRun(root, input, nil, advance, originals, "test")))
}

func TestRebindPreservesClosedEvidenceAndTerminalMember(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "active"), gateCard(t, root, "complete")}
	for _, id := range ids {
		s := transactionSnapshot(t, root, id)
		text, err := setMetadata(s.Text, FieldStartedAt, "2026-01-01 00:00")
		testassert.NoErr(t, err)
		text = strings.Replace(text, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\nFixture completion.", 1)
		if err = WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error { return tx.Put(id, "spec.md", text) }); err != nil {
			t.Fatal(err)
		}
	}
	p := gatePlan(t, root, ids, noReviewRequirements())
	closed, err := gateClose(t, root, map[string]ReviewRoleConclusion{})
	testassert.NoErr(t, err)
	s := transactionSnapshot(t, root, ids[1])
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "done", MoveOptions{Result: "completed"})))
	s = transactionSnapshot(t, root, ids[0])
	moved, err := MoveWithOptions(s.Entry, root, "review", MoveOptions{})
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(moved, root, "working", MoveOptions{Owner: "claude", Decision: "user-reclaim"})))
	progress, err := ReviewTaskProgress(root, ids[0])
	testassert.False(t, err != nil || progress.Status != "requirements-needed", "%+v %v", progress, err)
	x := ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, RebindCycles: progress.RebindCycles, Author: "main", Basis: "reclaim keeps closed evidence"}
	testassert.NoErr(t, ExtendReviewPlan(root, x))
	// The rebind keeps the closed evidence and owes the new cycle a batch.
	if progress, err = ReviewTaskProgress(root, ids[0]); err != nil || progress.Status != "pending" || !slices.Contains(progress.Pending, "cycle-batch:"+ids[0]) {
		t.Fatalf("%+v %v", progress, err)
	}
	if progress, err = ReviewTaskProgress(root, ids[1]); err != nil || progress.Status != "closed" {
		t.Fatalf("%+v %v", progress, err)
	}
	testassert.Eq(t, transactionSnapshot(t, root, ids[1]).Entry.State, "done", "terminal member moved during rebind")
	testassert.NoErr(t, WithTransaction(root, reviewScope(ids, true), func(tx *Transaction) error {
		var after ReviewClosure
		ok, err := readReviewJSON(tx, closureName("batch"), &after)
		if err != nil {
			return err
		}
		testassert.False(t, !ok || !reflect.DeepEqual(after, closed), "closed evidence rewritten")
		var history struct {
			Previous   ReviewPlan          `json:"previous"`
			Request    ReviewPlanExtension `json:"request"`
			RecordedAt string              `json:"recorded_at"`
		}
		ok, err = readReviewJSON(tx, "plan-history/"+p.PlanID+"/2.json", &history)
		if err != nil {
			return err
		}
		testassert.False(t, !ok || history.Previous.Revision != 1 || !reflect.DeepEqual(history.Previous.Batches, p.Batches), "old plan missing from recovery history")
		return nil
	}))
}

func TestTrackedCycleCorruptionCannotBeRebound(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "tracked")
	p := gatePlan(t, root, []string{id}, noReviewRequirements())
	testassert.NoErr(t, WithTransaction(root, reviewScope([]string{id}, false), func(tx *Transaction) error {
		return tx.PutGroup(reviewControlGroup, "tracked-cycles/"+id+".json", reviewJSON(map[string]string{"cycle": "wrong"}))
	}))
	testassert.ErrContains(t, testassert.ErrOf(ReviewTaskProgress(root, id)), "tracked cycle/plan mismatch", "corruption treated as pending")
	testassert.Err(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, RebindCycles: map[string]string{id: "wrong"}, Author: "main", Basis: "cannot repair by claiming a cycle"}), "rebind masked corrupted tracker")
}
