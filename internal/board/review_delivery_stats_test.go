package board

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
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
	if err := CreateReviewPlan(root, p); err != nil {
		t.Fatal(err)
	}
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
		if err != nil {
			t.Fatal(err)
		}
		if batch.DeliveryStats == nil || *batch.DeliveryStats != tc.want {
			t.Fatalf("%s delivery_stats = %+v, want %+v", tc.batchID, batch.DeliveryStats, tc.want)
		}
		raw, err := os.ReadFile(control(root, "groups", reviewControlGroup, reviewBatchName(tc.batchID)))
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		ds, ok := doc["delivery_stats"].(map[string]any)
		if !ok {
			t.Fatalf("%s missing delivery_stats object: %s", tc.batchID, raw)
		}
		wantKeys := []string{"schema", "base", "target", "changed_files", "markdown_files", "generated_files", "counted_files", "added_lines", "deleted_lines"}
		if len(ds) != len(wantKeys) {
			t.Fatalf("%s delivery_stats has %d keys (%v), want %d", tc.batchID, len(ds), ds, len(wantKeys))
		}
		for _, k := range wantKeys {
			if _, present := ds[k]; !present {
				t.Fatalf("%s delivery_stats missing key %q", tc.batchID, k)
			}
		}
	}

	// Plan record and member copy must not contain delivery_stats.
	planRaw, err := os.ReadFile(control(root, "groups", reviewControlGroup, planName(p.PlanID)))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(planRaw, []byte("delivery_stats")) {
		t.Fatalf("plan record must not contain delivery_stats: %s", planRaw)
	}
	_, cardPlanRaw, err := readCardDocumentForTest(root, id, "reviews/plan.json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cardPlanRaw, "delivery_stats") {
		t.Fatalf("member plan copy must not contain delivery_stats: %s", cardPlanRaw)
	}

	// B2: Replay with different delivery_stats succeeds and keeps stored batch.
	different := stats1
	different.CountedFiles = 99
	different.ChangedFiles = 102
	replay := p
	replay.Batches = []ReviewPlanBatch{
		{BatchID: "batch-1", TaskIDs: []string{id}, Base: base, TargetCommit: mid, Requirements: reqs, DeliveryStats: &different},
		{BatchID: "batch-2", PreviousBatchID: "batch-1", TaskIDs: []string{id}, Base: mid, TargetCommit: head, Requirements: reqs, DeliveryStats: nil},
	}
	if err := CreateReviewPlan(root, replay); err != nil {
		t.Fatalf("replay with different/missing delivery_stats: %v", err)
	}
	after, err := ReadReviewBatch(root, "batch-1")
	if err != nil || after.DeliveryStats == nil || *after.DeliveryStats != stats1 {
		t.Fatalf("batch-1 changed on replay: %+v %v", after.DeliveryStats, err)
	}
	after2, err := ReadReviewBatch(root, "batch-2")
	if err != nil || after2.DeliveryStats == nil || *after2.DeliveryStats != stats2 {
		t.Fatalf("batch-2 changed on replay: %+v %v", after2.DeliveryStats, err)
	}
}

// B3: A plan that adopts an already-existing batch does not add delivery_stats.
func TestReviewDeliveryStatsPlanAdoptsExistingBatchUnchanged(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "dstats-adopt")
	input := archiveInput([]string{id}, "adopt-run", "PMQA")
	if _, _, err := PrepareReviewRunWithTransaction(root, input, archiveRequirements(), nil, nil, archiveOriginals(), "test"); err != nil {
		t.Fatal(err)
	}
	stats := deliveryStatsFixture(input.Base, input.Commit)
	p := ReviewPlan{
		Schema: 1, PlanID: "plan-adopt", Author: "coordinator", Basis: "adopt", CWD: input.CWD, ReportLanguage: "en",
		TaskIDs: []string{id},
		Batches: []ReviewPlanBatch{
			{BatchID: input.BatchID, TaskIDs: []string{id}, Base: input.Base, TargetCommit: input.Commit, Requirements: archiveRequirements(), DeliveryStats: &stats},
		},
	}
	if err := CreateReviewPlan(root, p); err != nil {
		t.Fatal(err)
	}
	batch, err := ReadReviewBatch(root, input.BatchID)
	if err != nil {
		t.Fatal(err)
	}
	if batch.DeliveryStats != nil {
		t.Fatalf("adopted batch should not gain delivery_stats: %+v", batch.DeliveryStats)
	}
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
	if err := CreateReviewPlan(root, p); err != nil {
		t.Fatal(err)
	}
	run := gateRun(t, root, archiveInput([]string{id}, "pmqa-1", "PMQA"), emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	if _, err := PublishReviewDisposition(root, "batch"); err != nil {
		t.Fatal(err)
	}
	if _, err := gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)}); err != nil {
		t.Fatal(err)
	}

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
	if err := ExtendReviewPlanWithTransaction(root, ext, nil); err != nil {
		t.Fatal(err)
	}
	// Caller's x.Batch must not be mutated.
	if ext.Batch.DeliveryStats != &stats2 || *ext.Batch.DeliveryStats != stats2 {
		t.Fatalf("caller ext.Batch.DeliveryStats mutated: %+v", ext.Batch.DeliveryStats)
	}
	appended, err := ReadReviewBatch(root, "batch-two")
	if err != nil || appended.DeliveryStats == nil || *appended.DeliveryStats != stats2 {
		t.Fatalf("appended batch = %+v, err = %v", appended.DeliveryStats, err)
	}
	planRaw, err := os.ReadFile(control(root, "groups", reviewControlGroup, planName(p.PlanID)))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(planRaw, []byte("delivery_stats")) {
		t.Fatalf("extended plan record contains delivery_stats: %s", planRaw)
	}
	histRaw, err := os.ReadFile(control(root, "groups", reviewControlGroup, "plan-history", p.PlanID, "2.json"))
	if err != nil {
		t.Fatal(err)
	}
	var hist struct {
		Previous json.RawMessage     `json:"previous"`
		Request  ReviewPlanExtension `json:"request"`
	}
	if err := json.Unmarshal(histRaw, &hist); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(hist.Previous, []byte("delivery_stats")) {
		t.Fatalf("plan-history previous contains delivery_stats: %s", hist.Previous)
	}
	if hist.Request.Batch == nil || hist.Request.Batch.DeliveryStats == nil || *hist.Request.Batch.DeliveryStats != stats2 {
		t.Fatalf("plan-history request.batch.delivery_stats = %+v, want %+v", hist.Request.Batch, stats2)
	}

	// Drop the unused tail batch, then re-append with the same batch ID using
	// different delivery_stats and again with nil delivery_stats: both succeed
	// and preserve the original stored delivery_stats.
	dropReq := ReviewPlanExtension{
		PlanID: p.PlanID, ExpectedRevision: 2, Author: "coordinator", Basis: "drop tail",
		DropBatches: []string{"batch-two"},
	}
	if err := ExtendReviewPlanWithTransaction(root, dropReq, nil); err != nil {
		t.Fatal(err)
	}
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
	if err := ExtendReviewPlanWithTransaction(root, reappend1, nil); err != nil {
		t.Fatalf("reappend with different delivery_stats: %v", err)
	}
	stored, err := ReadReviewBatch(root, "batch-two")
	if err != nil || stored.DeliveryStats == nil || *stored.DeliveryStats != stats2 {
		t.Fatalf("stored delivery_stats changed after reappend1: %+v %v", stored.DeliveryStats, err)
	}

	dropReq2 := ReviewPlanExtension{
		PlanID: p.PlanID, ExpectedRevision: 4, Author: "coordinator", Basis: "drop tail 2",
		DropBatches: []string{"batch-two"},
	}
	if err := ExtendReviewPlanWithTransaction(root, dropReq2, nil); err != nil {
		t.Fatal(err)
	}
	reappend2 := ReviewPlanExtension{
		PlanID: p.PlanID, ExpectedRevision: 5, Author: "coordinator", Basis: "reappend nil",
		Batch: &ReviewPlanBatch{
			BatchID: "batch-two", PreviousBatchID: "batch", TaskIDs: []string{id},
			Base: mid, TargetCommit: head, Requirements: reqs, DeliveryStats: nil,
		},
	}
	if err := ExtendReviewPlanWithTransaction(root, reappend2, nil); err != nil {
		t.Fatalf("reappend with nil delivery_stats: %v", err)
	}
	stored, err = ReadReviewBatch(root, "batch-two")
	if err != nil || stored.DeliveryStats == nil || *stored.DeliveryStats != stats2 {
		t.Fatalf("stored delivery_stats changed after reappend2: %+v %v", stored.DeliveryStats, err)
	}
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
				if err := json.Unmarshal([]byte(`{"schema":1,"base":"`+base+`","target":"`+mid+`"}`), &s); err != nil {
					t.Fatal(err)
				}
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
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if !strings.Contains(err.Error(), "delivery_stats") || !strings.Contains(err.Error(), tc.batchID) {
				t.Fatalf("error %q must contain delivery_stats and %q", err.Error(), tc.batchID)
			}
			if _, err := ReadReviewPlan(root, p.PlanID); err == nil {
				t.Fatalf("plan record was written on rejection")
			}
			if _, err := ReadReviewBatch(root, tc.batchID); err == nil {
				t.Fatalf("batch record %s was written on rejection", tc.batchID)
			}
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
		if err := CreateReviewPlan(root, p); err != nil {
			t.Fatal(err)
		}
		run := gateRun(t, root, archiveInput([]string{id}, "pmqa-ext-rej", "PMQA"), emptyFindings())
		assignGate(t, root, run, map[string][]string{})
		if _, err := PublishReviewDisposition(root, "batch"); err != nil {
			t.Fatal(err)
		}
		if _, err := gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)}); err != nil {
			t.Fatal(err)
		}
		badStats := deliveryStatsFixture(mid, head) // should be base, not mid
		ext := ReviewPlanExtension{
			PlanID: p.PlanID, ExpectedRevision: 1, Author: "coordinator", Basis: "bad extend",
			Batch: &ReviewPlanBatch{
				BatchID: "batch-bad-ext", PreviousBatchID: "batch", TaskIDs: []string{id},
				Base: mid, TargetCommit: head, Requirements: reqs, DeliveryStats: &badStats,
			},
		}
		err := ExtendReviewPlanWithTransaction(root, ext, nil)
		if err == nil {
			t.Fatalf("expected error for extension with wrong base")
		}
		if !strings.Contains(err.Error(), "delivery_stats") || !strings.Contains(err.Error(), "batch-bad-ext") {
			t.Fatalf("error %q must contain delivery_stats and batch-bad-ext", err.Error())
		}
		stored, err := ReadReviewPlan(root, p.PlanID)
		if err != nil || stored.Revision != 1 {
			t.Fatalf("plan record mutated on rejection: rev=%d err=%v", stored.Revision, err)
		}
		if _, err := ReadReviewBatch(root, "batch-bad-ext"); err == nil {
			t.Fatalf("batch-bad-ext was written on rejection")
		}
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
	if err := CreateReviewPlan(root, p); err != nil {
		t.Fatal(err)
	}
	run := gateRun(t, root, archiveInput([]string{id}, "pmqa-view", "PMQA"), emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	if _, err := PublishReviewDisposition(root, "batch"); err != nil {
		t.Fatal(err)
	}
	viewWith, err := ReadReviewBatchView(root, "batch")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(viewWith)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("delivery_stats")) {
		t.Fatalf("aggregate view JSON must not contain delivery_stats: %s", raw)
	}
	hashWith := ReviewViewDigest(viewWith)

	// Compare against the exact same batch record with DeliveryStats cleared.
	stored, err := ReadReviewBatch(root, "batch")
	if err != nil {
		t.Fatal(err)
	}
	if stored.DeliveryStats == nil {
		t.Fatalf("expected delivery_stats on stored batch")
	}
	storedNoStats := stored
	storedNoStats.DeliveryStats = nil
	if err := WithTransaction(root, reviewScope([]string{id}, false), func(tx *Transaction) error {
		return tx.PutGroup(reviewControlGroup, reviewBatchName("batch"), reviewJSON(storedNoStats))
	}); err != nil {
		t.Fatal(err)
	}
	viewWithout, err := ReadReviewBatchView(root, "batch")
	if err != nil {
		t.Fatal(err)
	}
	hashWithout := ReviewViewDigest(viewWithout)
	if !reflect.DeepEqual(viewWithout, viewWith) {
		t.Fatalf("views differ:\nwithout=%+v\nwith=%+v", viewWithout, viewWith)
	}
	if hashWithout != hashWith {
		t.Fatalf("view_hash differs: without=%s with=%s", hashWithout, hashWith)
	}

	// Restore DeliveryStats and verify the batch closes normally.
	if err := WithTransaction(root, reviewScope([]string{id}, false), func(tx *Transaction) error {
		return tx.PutGroup(reviewControlGroup, reviewBatchName("batch"), reviewJSON(stored))
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)}); err != nil {
		t.Fatalf("closing batch with delivery_stats: %v", err)
	}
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
		if err := CreateReviewPlan(root, p); err != nil {
			t.Fatal(err)
		}
		if err := AdvanceReviewBatch(root, ReviewBatchAdvance{
			BatchID:          "batch",
			ExpectedRevision: 1,
			Advance: ReviewAdvance{
				PreviousTarget: t1,
				Target:         t2,
				Reason:         "fix",
				Deliveries:     map[string]string{t2: id},
			},
		}); err != nil {
			t.Fatal(err)
		}
		afterAdv, err := ReadReviewBatch(root, "batch")
		if err != nil || afterAdv.DeliveryStats == nil || *afterAdv.DeliveryStats != stats {
			t.Fatalf("after advance delivery_stats = %+v, err = %v", afterAdv.DeliveryStats, err)
		}
		// Simulate a legacy plan whose batch target lags behind the runtime batch
		// so sync_targets rewrites the plan while preserving batch delivery_stats.
		plan, err := ReadReviewPlan(root, p.PlanID)
		if err != nil {
			t.Fatal(err)
		}
		plan.Batches[0].TargetCommit = t1
		if err := WithTransaction(root, reviewScope([]string{id}, false), func(tx *Transaction) error {
			if err := putPlanCopies(tx, plan); err != nil {
				return err
			}
			return tx.PutGroup(reviewControlGroup, planName(plan.PlanID), reviewJSON(plan))
		}); err != nil {
			t.Fatal(err)
		}
		if err := ExtendReviewPlanWithTransaction(root, ReviewPlanExtension{
			PlanID: p.PlanID, ExpectedRevision: plan.Revision, Author: "coordinator", Basis: "sync",
			SyncTargets: map[string]string{"batch": t2},
		}, nil); err != nil {
			t.Fatal(err)
		}
		afterSync, err := ReadReviewBatch(root, "batch")
		if err != nil || afterSync.DeliveryStats == nil || *afterSync.DeliveryStats != stats {
			t.Fatalf("after sync_targets delivery_stats = %+v, err = %v", afterSync.DeliveryStats, err)
		}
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
		if err := CreateReviewPlan(root, p); err != nil {
			t.Fatal(err)
		}
		if err := ExtendReviewPlanWithTransaction(root, ReviewPlanExtension{
			PlanID: p.PlanID, ExpectedRevision: 1, Author: "coordinator", Basis: "retarget",
			RetargetBatches: map[string]ReviewBatchRetarget{
				"batch": {PreviousBase: base, PreviousTarget: t1, Base: base, Target: t3},
			},
		}, nil); err != nil {
			t.Fatal(err)
		}
		afterRet, err := ReadReviewBatch(root, "batch")
		if err != nil || afterRet.DeliveryStats == nil || *afterRet.DeliveryStats != stats {
			t.Fatalf("after retarget_batches delivery_stats = %+v, err = %v", afterRet.DeliveryStats, err)
		}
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
	if strings.Contains(before, "delivery_stats") {
		t.Fatalf("unexpected delivery_stats in legacy batch JSON: %s", before)
	}
	var decoded ReviewBatch
	if err := DecodeReviewJSON([]byte(before), &decoded); err != nil {
		t.Fatal(err)
	}
	after := reviewJSON(decoded)
	if before != after {
		t.Fatalf("re-encoded bytes differ:\nbefore=%s\nafter=%s", before, after)
	}
}
