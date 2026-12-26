package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func legacyGroupSpec(title, size, group, state, result, prereq string, extras ...string) string {
	var b strings.Builder
	b.WriteString("# " + title + "\n\n")
	b.WriteString("- TYPE: Feature\n")
	b.WriteString("- SIZE: " + size + "\n")
	if group != "" {
		b.WriteString("- TASK_GROUP: " + group + "\n")
	} else {
		b.WriteString("- TASK_GROUP:\n")
	}
	b.WriteString("- LANGUAGE: en\n")
	b.WriteString("- CREATED_AT: 2026-12-19 10:00\n")
	b.WriteString("- OWNER: codex\n")
	b.WriteString("- SESSION:\n")
	b.WriteString("- WINDOW:\n")
	if state == "working" || state == "review" || state == "done" {
		b.WriteString("- STARTED_AT: 2026-12-19 10:05\n")
	} else {
		b.WriteString("- STARTED_AT:\n")
	}
	if state == "done" || state == "archived" || state == "trash" {
		b.WriteString("- FINISHED_AT: 2026-12-19 11:00\n")
	} else {
		b.WriteString("- FINISHED_AT:\n")
	}
	if state == "review" || state == "done" {
		b.WriteString("- TASK_BRANCH: kander-task/demo/card/g1\n")
	} else {
		b.WriteString("- TASK_BRANCH:\n")
	}
	if result != "" {
		b.WriteString("- RESULT: " + result + "\n")
	} else {
		b.WriteString("- RESULT:\n")
	}
	for _, line := range extras {
		b.WriteString(line + "\n")
	}
	b.WriteString("\n## GOAL\n\nComplete the legacy task.\n\n")
	b.WriteString("## USER_DECISIONS\n\nN/A\n\n")
	b.WriteString("## EXPECTED_OUTCOME\n\nExpected outcome verified.\n\n")
	b.WriteString("## ACCEPTANCE_CRITERIA\n\n")
	if state == "done" {
		b.WriteString("- [x] Verified\n\n")
	} else {
		b.WriteString("- [ ] Verified\n\n")
	}
	b.WriteString("## THREAT_MODEL\n\nN/A\n\n")
	b.WriteString("## OUT_OF_SCOPE\n\nOther changes.\n\n")
	b.WriteString("## DISCUSSION\n\n")
	if prereq != "" {
		b.WriteString("```text\nPREREQUISITES: " + prereq + "\n```\n\n")
	}
	b.WriteString("SELF_REVIEW: passed\n")
	if size == "large" || group != "" {
		b.WriteString("CARD_REVIEW: passed\n")
	}
	b.WriteString("\n## IMPLEMENTATION\n\nRecorded.\n\n## SUMMARY\n\n")
	if state == "done" {
		b.WriteString("Completed.\n")
	} else {
		b.WriteString("\n")
	}
	return b.String()
}

func legacyCheckpointJSON(t *testing.T, group string, members map[string]board.CoordinatorMember) string {
	t.Helper()
	ids := make([]string, 0, len(members))
	for id := range members {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	hashOf := func(v any) string {
		b, err := json.Marshal(v)
		testassert.NoErr(t, err)
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	}
	c := board.CoordinatorCheckpoint{
		Schema:        4,
		GroupID:       group,
		Revision:      1,
		Authority:     board.CoordinatorAuthority{Owner: "codex", Token: "coord-tok-1", Epoch: 1},
		ClaimHash:     "claim-hash-1",
		Basis:         "group completed",
		MemberVersion: hashOf(ids),
		Members:       members,
	}
	c.ContentHash = hashOf(c)
	b, err := json.MarshalIndent(c, "", "  ")
	testassert.NoErr(t, err)
	return string(b) + "\n"
}

func writeLegacyDispatchFiles(t *testing.T, root, state, taskID, dispatchID string) map[string]string {
	t.Helper()
	now := time.Date(2026, 12, 19, 10, 30, 0, 0, time.UTC)
	base := strings.Repeat("a", 40)
	commit := strings.Repeat("b", 40)
	msg := "fix task"
	sum := sha256.Sum256([]byte(msg))
	msgHash := hex.EncodeToString(sum[:])
	auth := board.ExecutionAuthorization{DispatchID: dispatchID, Epoch: 1}
	accepted := &board.DispatchReceipt{At: now.Add(time.Minute), CardRevision: 1, State: "working"}
	completed := &board.DispatchReceipt{At: now.Add(2 * time.Minute), CardRevision: 1, State: "review", DeliveryCommit: commit}
	settlement := &board.DispatchSettlement{Authorization: auth, Cycle: "cycle-1", CardRevision: 1, At: "2026-12-19 10:35"}
	in := board.DispatchInput{
		ID:        dispatchID,
		TaskID:    taskID,
		Kind:      "fix",
		Message:   msg,
		Base:      base,
		CreatedAt: now,
		ConfirmBy: now.Add(10 * time.Minute),
	}
	intent := board.Dispatch{
		Schema:        2,
		Input:         in,
		Cycle:         "cycle-1",
		MessageHash:   msgHash,
		Authorization: auth,
		Revision:      1,
		State:         board.DispatchPrepared,
	}
	d := board.Dispatch{
		Schema:        2,
		Input:         in,
		Cycle:         "cycle-1",
		MessageHash:   msgHash,
		Authorization: auth,
		Revision:      3,
		State:         board.DispatchCompleted,
		Accepted:      accepted,
		Completed:     completed,
		Settlement:    settlement,
	}
	mustJSON := func(v any) string {
		b, err := json.MarshalIndent(v, "", "  ")
		testassert.NoErr(t, err)
		return string(b) + "\n"
	}
	files := map[string]string{
		".kander/groups/00000000-dispatch-group/" + dispatchID + ".json":         mustJSON(map[string]any{"dispatch_id": dispatchID, "task_id": taskID}),
		state + "/" + taskID + "/dispatches/" + dispatchID + "/intent.json":      mustJSON(intent),
		state + "/" + taskID + "/dispatches/" + dispatchID + "/state.json":       mustJSON(d),
		state + "/" + taskID + "/dispatches/" + dispatchID + "/accepted-1.json":  mustJSON(accepted),
		state + "/" + taskID + "/dispatches/" + dispatchID + "/completed-1.json": mustJSON(completed),
		state + "/" + taskID + "/dispatches/" + dispatchID + "/settlement.json":  mustJSON(settlement),
	}
	for rel, content := range files {
		writeImportFixture(t, root, rel, content)
	}
	return files
}

func completeReviewAndResiduals(t *testing.T, proj *project, taskID, cwd, suffix string) {
	t.Helper()
	sha := strings.Repeat("a", 40)
	planID := "plan-" + suffix
	batchID := "batch-" + suffix
	plan := board.ReviewPlan{
		Schema: 1, PlanID: planID, Author: "codex", Basis: "no code", CWD: cwd, ReportLanguage: "en",
		TaskIDs: []string{taskID},
		Batches: []board.ReviewPlanBatch{{
			BatchID: batchID, TaskIDs: []string{taskID}, Base: sha, TargetCommit: sha,
			Requirements: map[string]string{"PMQA": "N/A: test", "Security": "N/A: repo exception"},
		}},
		Sealed: true,
	}
	testassert.NoErr(t, proj.writeTx(t.Context(), func(tx *board.Tx) error {
		if err := tx.CreateHistoricalReviewPlan(plan); err != nil {
			return err
		}
		view, err := tx.ReadReviewBatchView(batchID)
		if err != nil {
			return err
		}
		req := board.ReviewCloseRequest{
			BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision,
			ViewHash: board.ReviewViewDigest(view), Author: "codex", Roles: map[string]board.ReviewRoleConclusion{},
		}
		edges, _, err := board.ReviewClosureEdges(view, req)
		if err != nil {
			return err
		}
		if _, err := tx.CloseReviewBatchFull(req, board.ReviewGitEvidence{
			CWD:        plan.CWD,
			Head:       sha,
			VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano),
			Edges:      edges,
		}); err != nil {
			return err
		}
		_, err = tx.RecordResiduals(taskID, board.ResidualRecordInput{None: true, RecordedBy: "codex"}, time.Now())
		return err
	}))
}

func writeLegacyCompletedGroupBoard(t *testing.T) (source, group string, memberIDs map[string]string, ordinaryID string, expectedDocs map[string]string, expectedShared map[string]string) {
	t.Helper()
	source = filepath.Join(FastTempDir(t), "kanban")
	v1InitDir(t, source)
	group = "20261219-completed-group"
	memberIDs = map[string]string{
		"done":     "20261219-member-done-task",
		"archived": "20261219-member-archived-task",
		"trash":    "20261219-member-trash-task",
	}
	ordinaryID = "20261219-ordinary-card-task"
	expectedDocs = map[string]string{}
	expectedShared = map[string]string{}

	doneSpec := legacyGroupSpec("Member done", "small", group, "done", "completed", "")
	archivedSpec := legacyGroupSpec("Member archived", "small", group, "archived", "completed", "")
	trashSpec := legacyGroupSpec("Member trash", "small", group, "trash", "trashed", "")
	ordSpec := legacyGroupSpec("Ordinary card", "small", "", "todo", "", "")

	writeCard := func(state, id, spec string) {
		writeImportFixture(t, source, state+"/"+id+"/spec.md", spec)
		expectedDocs[id+":spec.md"] = spec
	}
	writeCard("done", memberIDs["done"], doneSpec)
	writeCard("archived", memberIDs["archived"], archivedSpec)
	writeCard("trash", memberIDs["trash"], trashSpec)
	writeCard("todo", ordinaryID, ordSpec)
	writeImportFixture(t, source, "done/"+memberIDs["done"]+"/notes.md", "member note\n")
	expectedDocs[memberIDs["done"]+":notes.md"] = "member note\n"

	dispatchFiles := writeLegacyDispatchFiles(t, source, "done", memberIDs["done"], "d-completed-1")
	for rel, content := range dispatchFiles {
		if strings.HasPrefix(rel, ".kander/groups/") {
			expectedShared[rel] = content
		} else {
			_, rest, _ := strings.Cut(rel, "/")
			id, sub, _ := strings.Cut(rest, "/")
			expectedDocs[id+":"+sub] = content
		}
	}

	cp := legacyCheckpointJSON(t, group, map[string]board.CoordinatorMember{
		memberIDs["done"]:     {Revision: 1, State: "done"},
		memberIDs["archived"]: {Revision: 1, State: "archived"},
		memberIDs["trash"]:    {Revision: 1, State: "trash"},
	})
	for rel, content := range map[string]string{
		".kander/groups/" + group + "/checkpoint.json":                cp,
		".kander/groups/" + group + "/checkpoints/1.json":             cp,
		".kander/groups/" + group + "/recoveries/rec-1.json":          "{\"schema\":1,\"recovery_id\":\"rec-1\",\"group_id\":\"" + group + "\"}\n",
		".kander/groups/" + group + "/removals/rem-1.json":            "{\"schema\":1,\"group_id\":\"" + group + "\"}\n",
		".kander/groups/" + group + "/wrap-up-git/d-completed-1.json": "{\"schema\":1,\"dispatch_id\":\"d-completed-1\",\"task_id\":\"" + memberIDs["done"] + "\"}\n",
	} {
		writeImportFixture(t, source, rel, content)
		expectedShared[rel] = content
	}
	return source, group, memberIDs, ordinaryID, expectedDocs, expectedShared
}

func TestLegacyGroupImportCompletedLocalAndUpload(t *testing.T) {
	source, _, memberIDs, ordinaryID, expectedDocs, expectedShared := writeLegacyCompletedGroupBoard(t)
	beforeTree := scanImportTestTree(t, source)

	for _, method := range []string{"local", "upload"} {
		t.Run(method, func(t *testing.T) {
			dir := FastTempDir(t)
			s, h := openTest(t, dir, nil)
			var res api.ImportResult
			var err error
			if method == "local" {
				res, err = s.Import("demo", "", source)
			} else {
				res, err = uploadTestBoard(t, h.URL, api.ImportRequest{Project: "demo", From: source})
			}
			testassert.NoErr(t, err)
			testassert.Eq(t, res.Tasks, 4)
			testassert.False(t, res.Existing)
			testassert.Eq(t, len(res.UnfinishedTaskGroups), 0)
			rawJSON, err := json.Marshal(res)
			testassert.NoErr(t, err)
			testassert.NotContains(t, string(rawJSON), `"unfinished_task_groups"`)

			var replay api.ImportResult
			if method == "local" {
				replay, err = s.Import("demo", "", source)
			} else {
				replay, err = uploadTestBoard(t, h.URL, api.ImportRequest{Project: "demo", From: source})
			}
			testassert.NoErr(t, err)
			testassert.True(t, replay.Existing)

			h.Close()
			testassert.NoErr(t, s.Close())
			s, h = openTest(t, dir, nil)
			defer func() { h.Close(); testassert.NoErr(t, s.Close()) }()

			pInfo, err := s.projectByName("demo")
			testassert.NoErr(t, err)
			proj, err := s.project(pInfo.ID)
			testassert.NoErr(t, err)

			for state, id := range memberIDs {
				task, err := proj.show(id)
				testassert.NoErr(t, err)
				testassert.Eq(t, task.State, state)
			}
			ord, err := proj.show(ordinaryID)
			testassert.NoErr(t, err)
			testassert.Eq(t, ord.State, "todo")

			testassert.NoErr(t, proj.readTx(t.Context(), func(r *board.ReadTx) error {
				for key, want := range expectedDocs {
					id, docPath, _ := strings.Cut(key, ":")
					got, found, err := r.ReadDocument(id, docPath)
					testassert.NoErr(t, err)
					testassert.True(t, found, "missing doc %s:%s", id, docPath)
					testassert.Eq(t, string(got), want, "doc bytes differ for %s:%s", id, docPath)
				}
				for rel, want := range expectedShared {
					g, sub, ok := sharedRecordLocation(rel)
					testassert.True(t, ok, "shared path %s", rel)
					got, found, err := r.ReadGroupDocument(g, sub)
					testassert.NoErr(t, err)
					testassert.True(t, found, "missing shared doc %s", rel)
					testassert.Eq(t, string(got), want, "shared bytes differ for %s", rel)
				}
				code, out, diags, _, err := r.CheckBoard(nil, true)
				testassert.NoErr(t, err)
				testassert.Eq(t, code, 0, "check --all failed: %s %v", out, diags)
				return nil
			}))
		})
	}
	assertOriginalImportFiles(t, beforeTree, scanImportTestTree(t, source))
}

func TestLegacyGroupImportUnfinishedLocalAndUpload(t *testing.T) {
	source := filepath.Join(FastTempDir(t), "kanban")
	v1InitDir(t, source)
	group := "20261219-active-group"
	members := map[string]string{
		"backlog": "20261219-u-backlog-task",
		"todo":    "20261219-u-todo-task",
		"working": "20261219-u-working-task",
		"review":  "20261219-u-review-task",
	}
	ordinaryID := "20261219-u-ordinary-task"
	specs := map[string]string{}
	for state, id := range members {
		spec := legacyGroupSpec("Unfinished "+state, "small", group, state, "", "")
		writeImportFixture(t, source, state+"/"+id+"/spec.md", spec)
		specs[id] = spec
	}
	ordSpec := legacyGroupSpec("Ordinary", "small", "", "todo", "", "")
	writeImportFixture(t, source, "todo/"+ordinaryID+"/spec.md", ordSpec)
	specs[ordinaryID] = ordSpec

	for _, method := range []string{"local", "upload"} {
		t.Run(method, func(t *testing.T) {
			dir := FastTempDir(t)
			s, h := openTest(t, dir, nil)
			defer func() { h.Close(); testassert.NoErr(t, s.Close()) }()
			var res api.ImportResult
			var err error
			if method == "local" {
				res, err = s.Import("demo", "", source)
			} else {
				res, err = uploadTestBoard(t, h.URL, api.ImportRequest{Project: "demo", From: source})
			}
			testassert.NoErr(t, err)
			testassert.Eq(t, res.Tasks, 5)
			proj, err := s.project(res.Project.ID)
			testassert.NoErr(t, err)
			for state, id := range members {
				task, err := proj.show(id)
				testassert.NoErr(t, err)
				testassert.Eq(t, task.State, state)
				testassert.Eq(t, task.Text, specs[id])
			}
			ord, err := proj.show(ordinaryID)
			testassert.NoErr(t, err)
			testassert.Eq(t, ord.State, "todo")
			testassert.Eq(t, ord.Text, specs[ordinaryID])
		})
	}
}

func TestLegacyGroupImportInvalidStateWarnings(t *testing.T) {
	source := filepath.Join(FastTempDir(t), "kanban")
	v1InitDir(t, source)

	badCPGroup := "20261219-badcp-group"
	mismatchGroup := "20261219-mismatch-group"
	emptyGroup := "20261219-empty-group"
	evGroup := "20261219-ev-group"

	dupCard := "20261219-dup-group-task"
	badFmtCard := "20261219-badfmt-group-task"
	mismatchCard := "20261219-mismatch-card-task"
	emptyRefOrd := "20261219-ord-empty-ref-task"
	brokenEvCard := "20261219-broken-ev-task"

	writeImportFixture(t, source, "todo/"+dupCard+"/spec.md", legacyGroupSpec("Dup group", "small", badCPGroup, "todo", "", "", "- TASK_GROUP: 20261219-other-group"))
	writeImportFixture(t, source, "todo/"+badFmtCard+"/spec.md", legacyGroupSpec("Bad fmt", "small", "not-a-valid-group", "todo", "", ""))
	writeImportFixture(t, source, "todo/"+mismatchCard+"/spec.md", legacyGroupSpec("Mismatch", "small", mismatchGroup, "todo", "", ""))
	writeImportFixture(t, source, "todo/"+emptyRefOrd+"/spec.md", legacyGroupSpec("Empty ref", "small", "", "todo", "", emptyGroup))

	revIndex := `{"run_id":"run-broken-1","batch_id":"batch-broken-1","role":"PMQA","execution_status":"ok","base":"` + strings.Repeat("a", 40) + `","commit":"` + strings.Repeat("b", 40) + `","report":"reviews/run-broken-1/report.md"}`
	brokenSpec := legacyGroupSpec("Broken evidence", "small", evGroup, "review", "", "", "- DISPATCH_ID: d-broken-1", "- EXECUTION_EPOCH: 1") + "\n## REVIEWS\n\n- " + revIndex + "\n"
	writeImportFixture(t, source, "review/"+brokenEvCard+"/spec.md", brokenSpec)
	writeImportFixture(t, source, "review/"+brokenEvCard+"/dispatches/d-broken-1/state.json", "{not-json")
	writeImportFixture(t, source, ".kander/groups/00000000-dispatch-group/d-broken-1.json", "{not-json")
	writeImportFixture(t, source, ".kander/groups/00000000-review-archive-group/runs/run-broken-1/sidecar.json", `{"schema":1,"run_id":"run-broken-1","batch_id":"batch-broken-1","role":"PMQA","task_group":"`+evGroup+`","task_ids":["`+brokenEvCard+`"]}`)

	writeImportFixture(t, source, ".kander/groups/"+badCPGroup+"/checkpoint.json", "{unparseable")
	mismatchCP := legacyCheckpointJSON(t, mismatchGroup, map[string]board.CoordinatorMember{
		"20261219-ghost-member-task": {Revision: 1, State: "todo"},
	})
	writeImportFixture(t, source, ".kander/groups/"+mismatchGroup+"/checkpoint.json", mismatchCP)
	writeImportFixture(t, source, ".kander/groups/"+mismatchGroup+"/checkpoints/1.json", mismatchCP)

	for _, method := range []string{"local", "upload"} {
		t.Run(method, func(t *testing.T) {
			dir := FastTempDir(t)
			s, h := openTest(t, dir, nil)
			defer func() { h.Close(); testassert.NoErr(t, s.Close()) }()

			var res api.ImportResult
			var err error
			if method == "local" {
				res, err = s.Import("demo", "", source)
			} else {
				res, err = uploadTestBoard(t, h.URL, api.ImportRequest{Project: "demo", From: source})
			}
			testassert.NoErr(t, err)
			testassert.Eq(t, res.Tasks, 5)

			var msgs []string
			for _, w := range res.Warnings {
				msgs = append(msgs, w.Message)
			}
			joined := strings.Join(msgs, "\n")
			for _, want := range []string{
				badCPGroup,
				"20261219-ghost-member-task",
				mismatchCard,
				"duplicate TASK_GROUP",
				"invalid TASK_GROUP",
				emptyGroup,
				"run-broken-1",
				brokenEvCard,
			} {
				testassert.Contains(t, joined, want, "warnings missing %q:\n%s", want, joined)
			}
		})
	}
}

func TestLegacyGroupImportOrdinaryCardProblemStillBlocks(t *testing.T) {
	source := filepath.Join(FastTempDir(t), "kanban")
	v1InitDir(t, source)
	writeImportFixture(t, source, "done/20261219-lg-done-task/spec.md", legacyGroupSpec("Legacy done", "small", "20261219-done-group", "done", "completed", ""))
	badOrd := strings.Replace(legacyGroupSpec("Bad ordinary", "small", "", "todo", "", ""), "- [ ] Verified", "no checkboxes here", 1)
	writeImportFixture(t, source, "todo/20261219-bad-ord-task/spec.md", badOrd)

	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); testassert.NoErr(t, s.Close()) }()

	_, err := s.Import("demo", "", source)
	testassert.Err(t, err)
	testassert.True(t, api.IsCode(err, api.CodeBoardRejected), "want board_rejected, got %v", err)

	ordSidecarSource := filepath.Join(FastTempDir(t), "kanban-ord-sidecar")
	v1InitDir(t, ordSidecarSource)
	ordRevIndex := `{"run_id":"run-ord-broken-1","batch_id":"batch-ord-broken-1","role":"PMQA","execution_status":"ok","base":"` + strings.Repeat("a", 40) + `","commit":"` + strings.Repeat("b", 40) + `","report":"reviews/run-ord-broken-1/report.md"}`
	writeImportFixture(t, ordSidecarSource, "review/20261219-ord-broken-rev-task/spec.md", legacyGroupSpec("Ord broken rev", "small", "", "review", "", "")+"\n## REVIEWS\n\n- "+ordRevIndex+"\n")
	writeImportFixture(t, ordSidecarSource, ".kander/groups/00000000-review-archive-group/runs/run-ord-broken-1/sidecar.json", `{"schema":1,"run_id":"run-ord-broken-1","batch_id":"batch-ord-broken-1","role":"PMQA","task_ids":["20261219-ord-broken-rev-task"]}`)
	_, err = s.Import("demo-ord-sidecar", "", ordSidecarSource)
	testassert.Err(t, err)
	testassert.True(t, api.IsCode(err, api.CodeBoardRejected), "ordinary card missing run.json should still reject, got %v", err)

	ordCorruptRunSource := filepath.Join(FastTempDir(t), "kanban-ord-corrupt-run")
	v1InitDir(t, ordCorruptRunSource)
	writeImportFixture(t, ordCorruptRunSource, "review/20261219-ord-corrupt-rev-task/spec.md", legacyGroupSpec("Ord corrupt rev", "small", "", "review", "", ""))
	writeImportFixture(t, ordCorruptRunSource, ".kander/groups/00000000-review-archive-group/runs/run-ord-corrupt-1/sidecar.json", `{"schema":1,"run_id":"run-ord-corrupt-1","batch_id":"batch-ord-corrupt-1","role":"PMQA","task_ids":["20261219-ord-corrupt-rev-task"]}`)
	writeImportFixture(t, ordCorruptRunSource, ".kander/groups/00000000-review-archive-group/runs/run-ord-corrupt-1/run.json", "{not-json")
	_, err = s.Import("demo-ord-corrupt-run", "", ordCorruptRunSource)
	testassert.Err(t, err)
	testassert.True(t, api.IsCode(err, api.CodeBoardRejected), "ordinary card corrupt run.json should still reject, got %v", err)
}

func TestLegacyGroupImportCorruptRunJSONWithValidSidecarWarns(t *testing.T) {
	source := filepath.Join(FastTempDir(t), "kanban")
	v1InitDir(t, source)
	evGroup := "20261219-ev-group"
	brokenEvCard := "20261219-broken-ev-task"

	writeImportFixture(t, source, "review/"+brokenEvCard+"/spec.md", legacyGroupSpec("Broken evidence", "small", evGroup, "review", "", "", "- DISPATCH_ID: d-broken-1", "- EXECUTION_EPOCH: 1"))
	writeImportFixture(t, source, ".kander/groups/00000000-review-archive-group/runs/run-broken-1/sidecar.json", `{"schema":1,"run_id":"run-broken-1","batch_id":"batch-broken-1","role":"PMQA","task_group":"`+evGroup+`","task_ids":["`+brokenEvCard+`"]}`)
	writeImportFixture(t, source, ".kander/groups/00000000-review-archive-group/runs/run-broken-1/run.json", "{not-json")

	for _, method := range []string{"local", "upload"} {
		t.Run(method, func(t *testing.T) {
			dir := FastTempDir(t)
			s, h := openTest(t, dir, nil)
			defer func() { h.Close(); testassert.NoErr(t, s.Close()) }()

			var res api.ImportResult
			var err error
			if method == "local" {
				res, err = s.Import("demo", "", source)
			} else {
				res, err = uploadTestBoard(t, h.URL, api.ImportRequest{Project: "demo", From: source})
			}
			testassert.NoErr(t, err)
			testassert.Eq(t, res.Tasks, 1)

			var msgs []string
			for _, w := range res.Warnings {
				msgs = append(msgs, w.Message)
			}
			joined := strings.Join(msgs, "\n")
			testassert.Contains(t, joined, "run-broken-1", "warnings missing run-broken-1:\n%s", joined)
		})
	}
}

func TestLegacyGroupImportSkipConflictsRetainsSourceUnfinishedGroup(t *testing.T) {
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); testassert.NoErr(t, s.Close()) }()

	destSrc := filepath.Join(FastTempDir(t), "dest-kanban")
	v1InitDir(t, destSrc)
	memberID := "20261219-merge-member-task"
	extraID := "20261219-merge-extra-task"
	groupID := "20261219-merge-group"
	writeImportFixture(t, destSrc, "todo/"+memberID+"/spec.md", legacyGroupSpec("Destination ordinary", "small", "", "todo", "", ""))
	_, err := s.Import("demo", "", destSrc)
	testassert.NoErr(t, err)

	mergeSrc := filepath.Join(FastTempDir(t), "merge-kanban")
	v1InitDir(t, mergeSrc)
	writeImportFixture(t, mergeSrc, "todo/"+memberID+"/spec.md", legacyGroupSpec("Source legacy member", "small", groupID, "todo", "", ""))
	writeImportFixture(t, mergeSrc, "todo/"+extraID+"/spec.md", legacyGroupSpec("Source new ordinary", "small", "", "todo", "", ""))

	req := api.ImportRequest{Project: "demo", From: mergeSrc, SkipConflicts: true}
	first, err := s.importV1Board(t.Context(), req, nil)
	testassert.NoErr(t, err)
	testassert.False(t, first.Existing)
	testassert.Eq(t, first.AddedTasks, 1)
	testassert.DeepEq(t, first.SkippedConflicts, []api.ImportConflict{{Kind: "task", ID: memberID}})
	testassert.Eq(t, len(first.UnfinishedTaskGroups), 1)
	testassert.Eq(t, first.UnfinishedTaskGroups[0].GroupID, groupID)
	testassert.DeepEq(t, first.UnfinishedTaskGroups[0].UnfinishedMembers, []string{memberID})
	testassert.Eq(t, len(first.UnfinishedTaskGroups[0].ReferencingTasks), 0)

	replay, err := s.importV1Board(t.Context(), req, nil)
	testassert.NoErr(t, err)
	testassert.True(t, replay.Existing)
	testassert.DeepEq(t, replay.SkippedConflicts, []api.ImportConflict{{Kind: "task", ID: memberID}})
	testassert.DeepEq(t, replay.UnfinishedTaskGroups, first.UnfinishedTaskGroups)
}

func TestLegacyGroupImportUnfinishedJSONAndStderrAllLocales(t *testing.T) {
	source := filepath.Join(FastTempDir(t), "kanban")
	v1InitDir(t, source)
	group := "20261219-unfinished-group"
	mDone := "20261219-m-done-task"
	mTodo := "20261219-m-todo-task"
	mWorking := "20261219-m-working-task"
	ordActive := "20261219-ord-ref-active-task"
	ordClosed := "20261219-ord-ref-closed-task"

	writeImportFixture(t, source, "done/"+mDone+"/spec.md", legacyGroupSpec("Done", "small", group, "done", "completed", ""))
	writeImportFixture(t, source, "todo/"+mTodo+"/spec.md", legacyGroupSpec("Todo", "small", group, "todo", "", ""))
	writeImportFixture(t, source, "working/"+mWorking+"/spec.md", legacyGroupSpec("Working", "small", group, "working", "", ""))
	writeImportFixture(t, source, "backlog/"+ordActive+"/spec.md", legacyGroupSpec("Ord active", "small", "", "backlog", "", group))
	writeImportFixture(t, source, "done/"+ordClosed+"/spec.md", legacyGroupSpec("Ord closed", "small", "", "done", "completed", group))

	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)

	for _, lang := range []string{"en", "cn", "ja"} {
		t.Run(lang, func(t *testing.T) {
			config.ApplyLanguageArgument([]string{"--lang", lang})
			dir := FastTempDir(t)
			var stdout, stderr bytes.Buffer
			code := importCommand(importOptions{data: dir, name: "demo", from: source}, "http://"+DefaultListen, &stdout, &stderr, false, make(chan os.Signal, 1))
			testassert.Eq(t, code, 0, "stderr: %s", stderr.String())

			var got api.ImportResult
			testassert.NoErr(t, json.Unmarshal(stdout.Bytes(), &got), "stdout must be valid JSON only: %q", stdout.String())
			testassert.False(t, got.Existing)
			testassert.Eq(t, len(got.UnfinishedTaskGroups), 1)
			testassert.Eq(t, got.UnfinishedTaskGroups[0].GroupID, group)
			testassert.DeepEq(t, got.UnfinishedTaskGroups[0].UnfinishedMembers, []string{mTodo, mWorking})
			testassert.DeepEq(t, got.UnfinishedTaskGroups[0].ReferencingTasks, []string{ordActive})

			wantPrompt := config.LegacyGroupConversionPrompt("", "demo", []string{group})
			testassert.Contains(t, wantPrompt, "demo")
			testassert.Contains(t, wantPrompt, group)
			testassert.Contains(t, wantPrompt, filepath.FromSlash(config.LegacyGroupConversionGuideRelPath))
			testassert.Contains(t, stderr.String(), wantPrompt)
			testassert.NotContains(t, stdout.String(), wantPrompt)

			stdout.Reset()
			stderr.Reset()
			code = importCommand(importOptions{data: dir, name: "demo", from: source}, "http://"+DefaultListen, &stdout, &stderr, false, make(chan os.Signal, 1))
			testassert.Eq(t, code, 0, "replay stderr: %s", stderr.String())
			var replay api.ImportResult
			testassert.NoErr(t, json.Unmarshal(stdout.Bytes(), &replay))
			testassert.True(t, replay.Existing)
			testassert.DeepEq(t, replay.UnfinishedTaskGroups, got.UnfinishedTaskGroups)
			testassert.Contains(t, stderr.String(), wantPrompt)
		})
	}
}
