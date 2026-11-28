package board

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func recordResiduals(root, id string, in ResidualRecordInput) ([]ResidualItem, error) {
	var items []ResidualItem
	err := WithTransaction(root, LockScope{Tasks: []string{id}, Groups: []string{ResidualControlGroup}}, func(tx *Transaction) error {
		var err error
		items, err = tx.RecordResiduals(id, in, time.Now())
		return err
	})
	return items, err
}

func triageResiduals(root, kind, author, decision string, entries ...ResidualTriageInput) ([]ResidualTriage, error) {
	var out []ResidualTriage
	err := WithTransaction(root, LockScope{Groups: []string{ResidualControlGroup}}, func(tx *Transaction) error {
		var err error
		out, err = tx.TriageResiduals(kind, entries, author, decision, time.Now())
		return err
	})
	return out, err
}

func acceptResiduals(root, kind, decision string, f ResidualFilter) ([]ResidualTriage, error) {
	var out []ResidualTriage
	err := WithTransaction(root, LockScope{Groups: []string{ResidualControlGroup}}, func(tx *Transaction) error {
		var err error
		out, err = tx.AcceptResidualProposals(kind, f, "user", decision, time.Now())
		return err
	})
	return out, err
}

func residualFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	dir := control(root, "groups", ResidualControlGroup)
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, _ := os.ReadFile(path)
			files = append(files, path+"\n"+string(data))
		}
		return nil
	})
	return files
}

func items(texts ...string) []ResidualInput {
	out := make([]ResidualInput, 0, len(texts))
	for _, text := range texts {
		out = append(out, ResidualInput{Category: "verification-gap", Text: text})
	}
	return out
}

func TestResidualRecordReplacesAndKeepsSupersededItemsReadable(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "residual-replace")
	first, err := recordResiduals(root, id, ResidualRecordInput{Items: items("真机未验证", "Windows 未验证"), RecordedBy: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 || first[0].ItemID != id+".001" || first[1].ItemID != id+".002" || first[0].GroupID != "20260907-evidence-group" || first[0].Seq >= first[1].Seq {
		t.Fatalf("first record = %+v", first)
	}
	second, err := recordResiduals(root, id, ResidualRecordInput{Items: []ResidualInput{{Category: "known-defect", Text: "并发未覆盖", Hint: "可能由另一张卡覆盖"}}, RecordedBy: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 1 || second[0].ItemID != id+".003" {
		t.Fatalf("second record = %+v", second)
	}
	listed, err := ListResiduals(root, ResidualFilter{State: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ItemID != id+".003" || listed[0].TaskState != "working" || listed[0].EffectiveState != ResidualStateOpen {
		t.Fatalf("list shows replaced items: %+v", listed)
	}
	detail, err := ReadResidual(root, id+".001")
	if err != nil {
		t.Fatal(err)
	}
	if !detail.Item.Superseded || detail.Item.Text != "真机未验证" || len(detail.Records) != 0 {
		t.Fatalf("superseded detail = %+v", detail)
	}
	if _, err = triageResiduals(root, ResidualAuthorHuman, "user", "", ResidualTriageInput{ItemID: id + ".001", State: "no-action", Reason: "obsolete"}); err == nil {
		t.Fatal("triage of a superseded item accepted")
	}
}

func TestResidualRecordNoneAndInputRules(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "residual-none")
	before := residualFiles(t, root)
	for _, tc := range []struct {
		name string
		in   ResidualRecordInput
		code string
	}{
		{"none with items", ResidualRecordInput{None: true, Items: items("x")}, "board.residual_none_with_items"},
		{"no items", ResidualRecordInput{}, "board.residual_items_required"},
		{"category", ResidualRecordInput{Items: []ResidualInput{{Category: "review-deferred", Text: "x"}}}, "board.residual_category_invalid"},
		{"blank text", ResidualRecordInput{Items: []ResidualInput{{Category: "scope", Text: " \n"}}}, "board.residual_input_invalid"},
		{"control", ResidualRecordInput{Items: []ResidualInput{{Category: "scope", Text: "a\x07b"}}}, "board.residual_input_invalid"},
		{"long field", ResidualRecordInput{Items: []ResidualInput{{Category: "scope", Text: "x", Reason: strings.Repeat("r", maxResidualField+1)}}}, "board.residual_input_invalid"},
	} {
		_, err := recordResiduals(root, id, tc.in)
		requireBoardCode(t, err, tc.code)
	}
	if after := residualFiles(t, root); len(after) != len(before) {
		t.Fatalf("refused records changed the ledger: %v", after)
	}
	got, err := recordResiduals(root, id, ResidualRecordInput{None: true})
	if err != nil || len(got) != 0 {
		t.Fatalf("none record = %v %v", got, err)
	}
}

func TestResidualRecordNeedsWorkingOrReview(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "residual-backlog", false)
	_, err := recordResiduals(root, s.Entry.TaskID, ResidualRecordInput{None: true})
	requireBoardCode(t, err, "board.residual_card_state")
}

func TestResidualRecordAppendsUnderWrapUpGrant(t *testing.T) {
	root, d, exit := wrapUpGrantFixture(t, true)
	id := d.Input.TaskID
	next, err := AuthorizeDispatchWrapUp(root, id, d.Input.ID, d.Revision, "coordinator", "原执行者退出，仅代收尾", exit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = dispatchMove(t, root, next, "working"); err != nil {
		t.Fatal(err)
	}
	if _, err = recordResiduals(root, id, ResidualRecordInput{None: true}); err == nil {
		t.Fatal("record without the dispatch authorization accepted on a bound card")
	}
	if _, err = recordResiduals(root, id, ResidualRecordInput{None: true, Authorization: d.Authorization}); err == nil {
		t.Fatal("record with a stale epoch accepted")
	}
	got, err := recordResiduals(root, id, ResidualRecordInput{None: true, Authorization: next.Authorization})
	if err != nil || len(got) != 0 {
		t.Fatalf("grant none = %v %v", got, err)
	}
	if _, err = recordResiduals(root, id, ResidualRecordInput{Items: items("组级：真机未验证"), Authorization: next.Authorization}); err != nil {
		t.Fatal(err)
	}
	got, err = recordResiduals(root, id, ResidualRecordInput{Items: items("组级：清理待确认"), Authorization: next.Authorization})
	if err != nil || len(got) != 2 {
		t.Fatalf("append under grant replaced items: %v %v", got, err)
	}
	got, err = recordResiduals(root, id, ResidualRecordInput{None: true, Authorization: next.Authorization})
	if err != nil || len(got) != 2 {
		t.Fatalf("none under grant changed items: %v %v", got, err)
	}
}

func TestResidualTriageProposalsDecisionsAndAccept(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "residual-triage")
	other := gateCard(t, root, "residual-other")
	if _, err := recordResiduals(root, id, ResidualRecordInput{Items: items("a", "b", "c")}); err != nil {
		t.Fatal(err)
	}
	a, b, c := id+".001", id+".002", id+".003"
	before := residualFiles(t, root)
	for _, tc := range []struct {
		name    string
		kind    string
		dec     string
		entries []ResidualTriageInput
		code    string
	}{
		{"unknown item", ResidualAuthorAgent, "", []ResidualTriageInput{{ItemID: id + ".009", State: "open"}}, "board.residual_item_unknown"},
		{"state", ResidualAuthorAgent, "", []ResidualTriageInput{{ItemID: a, State: "closed"}}, "board.residual_state_invalid"},
		{"covered needs card", ResidualAuthorAgent, "", []ResidualTriageInput{{ItemID: a, State: "covered", Ref: "20990101-missing-task"}}, "board.residual_ref_invalid"},
		{"duplicate of self", ResidualAuthorAgent, "", []ResidualTriageInput{{ItemID: a, State: "duplicate", Ref: a}}, "board.residual_ref_invalid"},
		{"batched label", ResidualAuthorAgent, "", []ResidualTriageInput{{ItemID: a, State: "batched", Ref: "Device Run"}}, "board.residual_ref_invalid"},
		{"open with ref", ResidualAuthorAgent, "", []ResidualTriageInput{{ItemID: a, State: "open", Ref: "x"}}, "board.residual_ref_invalid"},
		{"no-action reason", ResidualAuthorHuman, "", []ResidualTriageInput{{ItemID: a, State: "no-action"}}, "board.residual_reason_required"},
		{"leader decision", ResidualAuthorLeader, " ", []ResidualTriageInput{{ItemID: a, State: "open"}}, "board.residual_decision_required"},
		{"agent decision", ResidualAuthorAgent, "user said", []ResidualTriageInput{{ItemID: a, State: "open"}}, "board.residual_decision_unexpected"},
		{"one bad record refuses the batch", ResidualAuthorHuman, "", []ResidualTriageInput{{ItemID: a, State: "covered", Ref: other}, {ItemID: b, State: "batched", Ref: "-x"}}, "board.residual_ref_invalid"},
	} {
		_, err := triageResiduals(root, tc.kind, "user", tc.dec, tc.entries...)
		if err == nil {
			t.Fatalf("%s accepted", tc.name)
		}
		requireBoardCode(t, err, tc.code)
	}
	if after := residualFiles(t, root); strings.Join(after, "") != strings.Join(before, "") {
		t.Fatal("refused triage changed the ledger")
	}
	if _, err := triageResiduals(root, ResidualAuthorAgent, "triage-agent", "",
		ResidualTriageInput{ItemID: a, State: "covered", Ref: other, Evidence: "other card handles it"},
		ResidualTriageInput{ItemID: b, State: "batched", Ref: "device-verification"},
		ResidualTriageInput{ItemID: c, State: "duplicate", Ref: a}); err != nil {
		t.Fatal(err)
	}
	open, err := ListResiduals(root, ResidualFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 3 || open[0].Proposal == nil || open[0].Proposal.Ref != other || open[0].EffectiveState != ResidualStateOpen {
		t.Fatalf("proposals changed the effective state: %+v", open)
	}
	if _, err = triageResiduals(root, ResidualAuthorHuman, "user", "", ResidualTriageInput{ItemID: b, State: "no-action", Reason: "以后集中处理"}); err != nil {
		t.Fatal(err)
	}
	if _, err = acceptResiduals(root, ResidualAuthorLeader, "", ResidualFilter{}); err == nil {
		t.Fatal("leader accept without a decision reference")
	}
	accepted, err := acceptResiduals(root, ResidualAuthorLeader, "user 2026-11-29: leader may triage", ResidualFilter{Categories: []string{"verification-gap"}, Task: id})
	if err != nil {
		t.Fatal(err)
	}
	if len(accepted) != 2 || accepted[0].ItemID != a || accepted[0].State != "covered" || accepted[0].AcceptedFrom == "" || accepted[1].ItemID != c || accepted[0].Decision == "" {
		t.Fatalf("accepted = %+v", accepted)
	}
	again, err := acceptResiduals(root, ResidualAuthorHuman, "", ResidualFilter{})
	if err != nil || len(again) != 0 {
		t.Fatalf("second accept = %v %v", again, err)
	}
	decided, err := ListResiduals(root, ResidualFilter{State: "decided"})
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, v := range decided {
		states[v.ItemID] = v.EffectiveState
	}
	if states[a] != "covered" || states[b] != "no-action" || states[c] != "duplicate" {
		t.Fatalf("effective states = %v", states)
	}
	detail, err := ReadResidual(root, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Records) != 2 || detail.Records[0].AuthorKind != ResidualAuthorAgent || detail.Records[1].AuthorKind != ResidualAuthorHuman || detail.Records[0].Seq >= detail.Records[1].Seq {
		t.Fatalf("records out of order: %+v", detail.Records)
	}
}

func TestResidualAcceptRefusesAProposalWhoseReferenceWasReplaced(t *testing.T) {
	root := tempBoard(t)
	first := gateCard(t, root, "residual-accept-a")
	second := gateCard(t, root, "residual-accept-b")
	if _, err := recordResiduals(root, first, ResidualRecordInput{Items: items("a", "c")}); err != nil {
		t.Fatal(err)
	}
	if _, err := recordResiduals(root, second, ResidualRecordInput{Items: items("b")}); err != nil {
		t.Fatal(err)
	}
	if _, err := triageResiduals(root, ResidualAuthorAgent, "triage-agent", "",
		ResidualTriageInput{ItemID: first + ".001", State: "duplicate", Ref: second + ".001"},
		ResidualTriageInput{ItemID: first + ".002", State: "batched", Ref: "device-verification"}); err != nil {
		t.Fatal(err)
	}
	// The executing agent of the second card replaces the item the duplicate names.
	if _, err := recordResiduals(root, second, ResidualRecordInput{None: true}); err != nil {
		t.Fatal(err)
	}
	before := residualFiles(t, root)
	_, err := acceptResiduals(root, ResidualAuthorHuman, "", ResidualFilter{})
	requireBoardCode(t, err, "board.residual_ref_invalid")
	if after := residualFiles(t, root); strings.Join(after, "") != strings.Join(before, "") {
		t.Fatal("a refused accept wrote decisions")
	}
	open, err := ListResiduals(root, ResidualFilter{Task: first})
	if err != nil || len(open) != 2 || open[0].Decision != nil || open[1].Decision != nil {
		t.Fatalf("items after the refused accept = %+v, %v", open, err)
	}
}

func TestResidualListFilters(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "residual-filter")
	if _, err := recordResiduals(root, id, ResidualRecordInput{Items: []ResidualInput{{Category: "environment", Text: "e"}, {Category: "scope", Text: "s"}}}); err != nil {
		t.Fatal(err)
	}
	err := WithTransaction(root, LockScope{Groups: []string{ResidualControlGroup}}, func(tx *Transaction) error {
		l := newResidualLedger(tx)
		c, err := l.card(id)
		if err != nil {
			return err
		}
		c.Items = append(c.Items, ResidualItem{ItemID: residualItemID(id, c.Next), TaskID: id, Source: ResidualSource{Kind: ResidualSourceReview, RunID: "r", FindingID: "F"}, Category: ResidualCategoryReviewDeferred, Text: "d", Seq: 99})
		c.Next++
		l.touch(id)
		return l.flush()
	})
	if err != nil {
		t.Fatal(err)
	}
	count := func(f ResidualFilter) int {
		t.Helper()
		got, err := ListResiduals(root, f)
		if err != nil {
			t.Fatal(err)
		}
		return len(got)
	}
	for name, tc := range map[string]struct {
		f    ResidualFilter
		want int
	}{
		"default hides deferred": {ResidualFilter{}, 2},
		"include deferred":       {ResidualFilter{IncludeDeferred: true}, 3},
		"category names it":      {ResidualFilter{Categories: []string{ResidualCategoryReviewDeferred}}, 1},
		"category":               {ResidualFilter{Categories: []string{"environment"}}, 1},
		"source review":          {ResidualFilter{Source: ResidualSourceReview, IncludeDeferred: true}, 1},
		"task":                   {ResidualFilter{Task: id}, 2},
		"other task":             {ResidualFilter{Task: "20990101-other-task"}, 0},
		"group":                  {ResidualFilter{Group: "20260907-evidence-group"}, 2},
		"decided":                {ResidualFilter{State: "decided"}, 0},
	} {
		if got := count(tc.f); got != tc.want {
			t.Errorf("%s: %d items, want %d", name, got, tc.want)
		}
	}
	if _, err := ListResiduals(root, ResidualFilter{State: "closed"}); err == nil {
		t.Fatal("invalid state filter accepted")
	}
}

func TestResidualReviewCategoryRule(t *testing.T) {
	for _, tc := range []struct {
		status, ground, want string
	}{
		{"unverifiable", "", ResidualCategoryReviewUnverifiable},
		{"waived", "", ResidualCategoryAcceptedRisk},
		{"deferred", "", ResidualCategoryReviewDeferred},
		{"rejected", DispositionGroundScope, ResidualCategoryOutOfScopeFinding},
		{"rejected", DispositionGroundFactual, ""},
		{"rejected", "", ""},
		{"fixed", "", ""},
		{"confirmed", "", ""},
		{"withdrawn", "", ""},
	} {
		got, keep := ResidualReviewCategory(ReviewDisposition{Status: tc.status, Ground: tc.ground})
		if got != tc.want || keep != (tc.want != "") {
			t.Errorf("%s/%s = %q %v, want %q", tc.status, tc.ground, got, keep, tc.want)
		}
	}
}

func residualDoneCard(t *testing.T, root, slug, started string) string {
	t.Helper()
	id := gateCard(t, root, slug)
	s := transactionSnapshot(t, root, id)
	text, err := setMetadata(s.Text, FieldStartedAt, started)
	if err != nil {
		t.Fatal(err)
	}
	text = strings.Replace(text, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\n完成", 1)
	if err = WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error { return tx.Put(id, "spec.md", text) }); err != nil {
		t.Fatal(err)
	}
	exemptReviewFixture(t, root, id)
	return id
}

// moveDone completes a card with the activation the server would pass.
func moveDone(t *testing.T, root, id, activation string) error {
	t.Helper()
	s := transactionSnapshot(t, root, id)
	_, err := MoveWithOptions(s.Entry, root, "done", MoveOptions{Result: "completed", ResidualActivation: activation})
	return err
}

func TestResidualDoneGateFollowsActivation(t *testing.T) {
	root := tempBoard(t)
	const activation = "2026-11-29 10:00"
	gated := residualDoneCard(t, root, "residual-gated", "2026-11-29 10:00")
	err := moveDone(t, root, gated, activation)
	requireBoardCode(t, err, "board.residual_record_required")
	if !strings.Contains(err.Error(), "kander residual record "+gated) {
		t.Fatalf("refusal names no next step: %v", err)
	}
	if _, err = recordResiduals(root, gated, ResidualRecordInput{None: true}); err != nil {
		t.Fatal(err)
	}
	if err = moveDone(t, root, gated, activation); err != nil {
		t.Fatal(err)
	}
	for slug, started := range map[string]string{"residual-earlier": "2026-11-29 09:59", "residual-empty": "", "residual-unparsable": "yesterday"} {
		if err := moveDone(t, root, residualDoneCard(t, root, slug, started), activation); err != nil {
			t.Fatalf("%s: %v", slug, err)
		}
	}
	if err := moveDone(t, root, residualDoneCard(t, root, "residual-no-activation", "2026-11-29 11:00"), ""); err != nil {
		t.Fatalf("a move without an activation checked the record: %v", err)
	}
	requireBoardCode(t, moveDone(t, root, residualDoneCard(t, root, "residual-bad-activation", "2026-11-29 11:00"), "soon"), "board.residual_corrupt")
}

func TestResidualDoneSnapshotsSelectedReviewFindings(t *testing.T) {
	root := tempBoard(t)
	const activation = "2000-01-01 00:00"
	id := gateCard(t, root, "residual-snapshot")
	batch := "residual-batch"
	plan := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-residual", Author: "coordinator", Basis: "residual fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id},
		Batches: []ReviewPlanBatch{{BatchID: batch, TaskIDs: []string{id}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: archiveRequirements()}}}
	if err := CreateReviewPlan(root, plan); err != nil {
		t.Fatal(err)
	}
	input := archiveInput([]string{id}, "residual-run", "PMQA")
	input.BatchID = batch
	scope := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "scope finding " + strings.Repeat("x", maxResidualText), Evidence: "a.go:1"}
	deferred := ReviewFinding{ID: "PM-02", Tier: "low", Text: "deferred finding", Evidence: "b.go:2"}
	factual := ReviewFinding{ID: "PM-03", Tier: "low", Text: "wrong finding", Evidence: "c.go:3"}
	run := gateRun(t, root, input, ReviewFindings{Findings: []ReviewFinding{scope}, NonBlocking: []ReviewFinding{deferred, factual}})
	assignGate(t, root, run, map[string][]string{"PM-01": {id}, "PM-02": {id}, "PM-03": {id}})
	submit := func(f ReviewFinding, status, ground string) {
		t.Helper()
		d := ReviewDisposition{RecordID: "record-" + strings.ToLower(f.ID), RunID: run.RunID, FindingID: f.ID, BatchID: run.BatchID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: status, Ground: ground, Basis: "已核对"}
		s := transactionSnapshot(t, root, id)
		if err := SubmitReviewDisposition(root, d, s.Revision); err != nil {
			t.Fatal(err)
		}
	}
	bad := ReviewDisposition{RecordID: "record-bad", RunID: run.RunID, FindingID: deferred.ID, BatchID: run.BatchID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: deferred.Text, Status: "deferred", Ground: DispositionGroundScope, Basis: "x"}
	if err := SubmitReviewDisposition(root, bad, transactionSnapshot(t, root, id).Revision); err == nil || !strings.Contains(err.Error(), "ground") {
		t.Fatalf("ground on a deferred disposition: %v", err)
	}
	bad.Status, bad.Ground = "rejected", "maybe"
	if err := SubmitReviewDisposition(root, bad, transactionSnapshot(t, root, id).Revision); err == nil || !strings.Contains(err.Error(), "ground") {
		t.Fatalf("unknown ground: %v", err)
	}
	submit(scope, "rejected", DispositionGroundScope)
	submit(deferred, "deferred", "")
	submit(factual, "rejected", DispositionGroundFactual)
	v, err := ReadReviewBatchView(root, batch)
	if err != nil {
		t.Fatal(err)
	}
	r := ReviewCloseRequest{BatchID: batch, ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "coordinator", Roles: map[string]ReviewRoleConclusion{"PMQA": passRole(run)}}
	edges, _, err := ReviewClosureEdges(v, r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = CloseReviewBatch(root, r, ReviewGitEvidence{CWD: "/repo", Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}); err != nil {
		t.Fatal(err)
	}
	s := transactionSnapshot(t, root, id)
	updateSnapshot(t, root, s, strings.Replace(s.Text, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\n完成", 1))
	if err = moveDone(t, root, id, activation); err != nil {
		t.Fatal(err)
	}
	all, err := ListResiduals(root, ResidualFilter{State: "all", IncludeDeferred: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Source.FindingID != "PM-01" || all[0].Category != ResidualCategoryOutOfScopeFinding || all[0].Text != scope.Text || all[0].TaskState != "done" ||
		all[1].Source.FindingID != "PM-02" || all[1].Category != ResidualCategoryReviewDeferred || all[1].Reason != "已核对" || all[1].Source.DispositionStatus != "deferred" {
		t.Fatalf("snapshot = %+v", all)
	}
	err = WithTransaction(root, LockScope{Tasks: []string{id}, Groups: []string{ResidualControlGroup, reviewControlGroup}}, func(tx *Transaction) error {
		return stageResidualCompletion(tx, id, "", activation)
	})
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := ListResiduals(root, ResidualFilter{State: "all", IncludeDeferred: true}); len(again) != 2 {
		t.Fatalf("second snapshot duplicated items: %+v", again)
	}
}

func TestResidualLedgerSurvivesArchiveCleanup(t *testing.T) {
	root := tempBoard(t)
	id := residualDoneCard(t, root, "residual-archive", "")
	if _, err := recordResiduals(root, id, ResidualRecordInput{Items: items("真机未验证")}); err != nil {
		t.Fatal(err)
	}
	if _, err := triageResiduals(root, ResidualAuthorHuman, "user", "", ResidualTriageInput{ItemID: id + ".001", State: "batched", Ref: "device-verification"}); err != nil {
		t.Fatal(err)
	}
	if err := moveDone(t, root, id, "2000-01-01 00:00"); err != nil {
		t.Fatal(err)
	}
	s := transactionSnapshot(t, root, id)
	if _, err := MoveWithOptions(s.Entry, root, "archived", MoveOptions{Result: "completed", Reason: "done", Decision: "user"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(control(root, "groups", reviewControlGroup, "plans")); err == nil {
		entries, _ := os.ReadDir(control(root, "groups", reviewControlGroup, "plans"))
		for _, e := range entries {
			if strings.Contains(e.Name(), id) {
				t.Fatalf("review evidence was not cleaned: %s", e.Name())
			}
		}
	}
	listed, err := ListResiduals(root, ResidualFilter{State: "all"})
	if err != nil || len(listed) != 1 || listed[0].EffectiveState != "batched" || listed[0].TaskState != "archived" {
		t.Fatalf("ledger after archive = %+v %v", listed, err)
	}
	if detail, err := ReadResidual(root, id+".001"); err != nil || len(detail.Records) != 1 {
		t.Fatalf("detail after archive = %+v %v", detail, err)
	}
	if !strings.HasPrefix(ResidualControlGroup, "00000000-") {
		t.Fatal("the ledger group lost the reserved prefix the archive cleanup skips")
	}
}
