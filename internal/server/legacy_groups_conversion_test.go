package server

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestLegacyGroupOrdinaryCardReferencingCompletedGroupLifecycle(t *testing.T) {
	source := filepath.Join(FastTempDir(t), "kanban")
	v1InitDir(t, source)
	group := "20261219-done-prereq-group"
	m1 := "20261219-done-m1-task"
	m2 := "20261219-done-m2-task"
	ordID := "20261219-after-group-task"

	writeImportFixture(t, source, "done/"+m1+"/spec.md", legacyGroupSpec("Done m1", "small", group, "done", "completed", ""))
	writeImportFixture(t, source, "archived/"+m2+"/spec.md", legacyGroupSpec("Archived m2", "small", group, "archived", "completed", ""))
	writeImportFixture(t, source, "backlog/"+ordID+"/spec.md", legacyGroupSpec("Ordinary after group", "small", "", "backlog", "", group))

	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); testassert.NoErr(t, s.Close()) }()

	res, err := s.Import("demo", "", source)
	testassert.NoErr(t, err)
	proj, err := s.project(res.Project.ID)
	testassert.NoErr(t, err)

	ord, err := proj.show(ordID)
	testassert.NoErr(t, err)
	rev := ord.Revision
	picked := proj.move(receiptScope{key: "pick-ord"}, ordID, api.Move{State: "todo", ExpectedRevision: &rev}, holder{})
	testassert.Eq(t, picked.status, http.StatusOK, "pick failed: %v %+v", picked.err, picked.body)

	claimed := proj.claim(receiptScope{key: "claim-ord"}, ordID, api.ClaimRequest{
		BranchMode: "main-only", ClientID: "host-a", ExecutionID: "exec-ord-1", Owner: "codex",
	})
	testassert.Eq(t, claimed.status, http.StatusOK, "claim failed: %v %+v", claimed.err, claimed.body)
	grant := claimed.body.(api.ClaimGrant)
	claimHolder := holder{clientID: "host-a", generation: grant.Claim.Generation, token: grant.Token}

	ord, err = proj.show(ordID)
	testassert.NoErr(t, err)
	updatedSpec := strings.Replace(ord.Text, "- [ ] Verified", "- [x] Verified", 1)
	updatedSpec = strings.Replace(updatedSpec, "- TASK_BRANCH:", "- TASK_BRANCH: kander-task/demo/"+ordID+"/g1", 1)
	updatedSpec = strings.Replace(updatedSpec, "## SUMMARY\n\n\n", "## SUMMARY\n\nDone.\n", 1)
	put := proj.putDocument(receiptScope{key: "update-ord"}, ordID, api.Document{
		Path: "spec.md", Text: updatedSpec, SHA256: digest(updatedSpec), ExpectedRevision: ord.Revision,
	}, claimHolder)
	testassert.Eq(t, put.status, http.StatusOK, "update failed: %v %+v", put.err, put.body)

	completeReviewAndResiduals(t, proj, ordID, dir, "ord-done")

	ord, err = proj.show(ordID)
	testassert.NoErr(t, err)
	rev = ord.Revision
	done := proj.move(receiptScope{key: "done-ord"}, ordID, api.Move{
		State: "done", Result: "completed", ExpectedRevision: &rev,
	}, claimHolder)
	testassert.Eq(t, done.status, http.StatusOK, "move done failed: %v %+v", done.err, done.body)
}

func TestLegacyGroupOrdinaryCardReferencingUnfinishedGroup(t *testing.T) {
	source := filepath.Join(FastTempDir(t), "kanban")
	v1InitDir(t, source)
	group := "20261219-unfinished-ref-group"
	mDone := "20261219-ref-done-task"
	mTodo := "20261219-ref-todo-task"
	ordID := "20261219-ord-waits-task"

	writeImportFixture(t, source, "done/"+mDone+"/spec.md", legacyGroupSpec("Done", "small", group, "done", "completed", ""))
	writeImportFixture(t, source, "todo/"+mTodo+"/spec.md", legacyGroupSpec("Todo", "small", group, "todo", "", ""))
	writeImportFixture(t, source, "todo/"+ordID+"/spec.md", legacyGroupSpec("Waiting ordinary", "small", "", "todo", "", group))

	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); testassert.NoErr(t, s.Close()) }()
	res, err := s.Import("demo", "", source)
	testassert.NoErr(t, err)
	proj, err := s.project(res.Project.ID)
	testassert.NoErr(t, err)

	ord, err := proj.show(ordID)
	testassert.NoErr(t, err)
	edited := strings.Replace(ord.Text, "Recorded.", "Updated note.", 1)
	put := proj.putDocument(receiptScope{key: "update-waiting-ord"}, ordID, api.Document{
		Path: "spec.md", Text: edited, SHA256: digest(edited), ExpectedRevision: ord.Revision,
	}, holder{})
	testassert.Eq(t, put.status, http.StatusOK, "update ordinary card failed: %v %+v", put.err, put.body)

	claimed := proj.claim(receiptScope{key: "claim-waiting-ord"}, ordID, api.ClaimRequest{
		BranchMode: "main-only", ClientID: "host-a", ExecutionID: "exec-wait-1", Owner: "codex",
	})
	testassert.Eq(t, claimed.status, http.StatusUnprocessableEntity)
	raw, err := json.Marshal(claimed.body)
	testassert.NoErr(t, err)
	var apiErr api.Error
	testassert.NoErr(t, json.Unmarshal(raw, &apiErr))
	testassert.Contains(t, apiErr.Message, mTodo)
	testassert.Contains(t, apiErr.Message, group)
	testassert.Contains(t, apiErr.Message, filepath.FromSlash(config.LegacyGroupConversionGuideRelPath))
}

func TestLegacyGroupWorkingCardConvertWithoutClaim(t *testing.T) {
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); testassert.NoErr(t, s.Close()) }()
	info, _, err := s.register(api.RegisterProject{Name: "demo"})
	testassert.NoErr(t, err)
	proj, err := s.project(info.ID)
	testassert.NoErr(t, err)

	id := "20261219-working-legacy-task"
	group := "20261219-work-group"
	spec := legacyGroupSpec("Working legacy", "small", group, "working", "", "", "- DISPATCH_ID: d-1", "- EXECUTION_EPOCH: 1")
	testassert.NoErr(t, proj.store.Write(t.Context(), func(tx *board.Tx) error {
		return tx.PutTaskRaw(id, "working", 1, "", true, spec, "null")
	}))

	converted := legacyGroupSpec("Working legacy", "small", "", "working", "", "")
	put := proj.putDocument(receiptScope{key: "convert-working"}, id, api.Document{
		Path: "spec.md", Text: converted, SHA256: digest(converted), ExpectedRevision: 1,
		ContractDecision: "user approved conversion to standalone card",
	}, holder{})
	testassert.Eq(t, put.status, http.StatusOK, "convert working without claim failed: %v %+v", put.err, put.body)
}

func TestLegacyGroupConversionAllStatesAndLeftoverDispatches(t *testing.T) {
	source := filepath.Join(FastTempDir(t), "kanban")
	v1InitDir(t, source)
	group := "20261219-convert-all-group"
	ids := map[string]string{
		"backlog": "20261219-conv-backlog-task",
		"todo":    "20261219-conv-todo-task",
		"working": "20261219-conv-working-task",
		"review":  "20261219-conv-review-task",
	}
	for state, id := range ids {
		var extras []string
		if state == "working" || state == "review" {
			extras = []string{"- DISPATCH_ID: d-" + state, "- EXECUTION_EPOCH: 1"}
		}
		writeImportFixture(t, source, state+"/"+id+"/spec.md", legacyGroupSpec("Conv "+state, "small", group, state, "", "", extras...))
		writeLegacyDispatchFiles(t, source, state, id, "d-"+state)
	}

	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); testassert.NoErr(t, s.Close()) }()
	res, err := s.Import("demo", "", source)
	testassert.NoErr(t, err)
	proj, err := s.project(res.Project.ID)
	testassert.NoErr(t, err)

	finishConverted := func(id string, claimHolder holder, suffix string) {
		t.Helper()
		task, err := proj.show(id)
		testassert.NoErr(t, err)
		updated := strings.Replace(task.Text, "- [ ] Verified", "- [x] Verified", 1)
		if board.MetadataFrom(updated, board.FieldTaskBranch) == "" {
			updated = strings.Replace(updated, "- TASK_BRANCH:", "- TASK_BRANCH: kander-task/demo/"+id+"/g1", 1)
		}
		updated = strings.Replace(updated, "## SUMMARY\n", "## SUMMARY\n\nDone.\n", 1)
		put := proj.putDocument(receiptScope{key: "upd-" + suffix}, id, api.Document{
			Path: "spec.md", Text: updated, SHA256: digest(updated), ExpectedRevision: task.Revision,
		}, claimHolder)
		testassert.Eq(t, put.status, http.StatusOK, "update %s failed: %v %+v", id, put.err, put.body)
		completeReviewAndResiduals(t, proj, id, dir, suffix)
		task, err = proj.show(id)
		testassert.NoErr(t, err)
		rev := task.Revision
		done := proj.move(receiptScope{key: "done-" + suffix}, id, api.Move{State: "done", Result: "completed", ExpectedRevision: &rev}, claimHolder)
		testassert.Eq(t, done.status, http.StatusOK, "done %s failed: %v %+v", id, done.err, done.body)
	}

	for _, state := range []string{"backlog", "todo"} {
		id := ids[state]
		task, err := proj.show(id)
		testassert.NoErr(t, err)
		converted := legacyGroupSpec("Conv "+state, "small", "", state, "", "")
		doc := api.Document{Path: "spec.md", Text: converted, SHA256: digest(converted), ExpectedRevision: task.Revision}
		if state == "todo" {
			doc.ContractDecision = "user approved conversion"
		}
		put := proj.putDocument(receiptScope{key: "conv-" + state}, id, doc, holder{})
		testassert.Eq(t, put.status, http.StatusOK, "convert %s failed: %v %+v", state, put.err, put.body)
		if state == "backlog" {
			task, err = proj.show(id)
			testassert.NoErr(t, err)
			rev := task.Revision
			pick := proj.move(receiptScope{key: "pick-" + state}, id, api.Move{State: "todo", ExpectedRevision: &rev}, holder{})
			testassert.Eq(t, pick.status, http.StatusOK, "pick %s failed: %v %+v", state, pick.err, pick.body)
		}
		cl := proj.claim(receiptScope{key: "claim-" + state}, id, api.ClaimRequest{
			BranchMode: "main-only", ClientID: "host-a", ExecutionID: "exec-" + state, Owner: "codex",
		})
		testassert.Eq(t, cl.status, http.StatusOK, "claim %s failed: %v %+v", state, cl.err, cl.body)
		g := cl.body.(api.ClaimGrant)
		finishConverted(id, holder{clientID: "host-a", generation: g.Claim.Generation, token: g.Token}, state)
	}

	for _, state := range []string{"working", "review"} {
		id := ids[state]
		task, err := proj.show(id)
		testassert.NoErr(t, err)
		converted := legacyGroupSpec("Conv "+state, "small", "", state, "", "")
		put := proj.putDocument(receiptScope{key: "conv-" + state}, id, api.Document{
			Path: "spec.md", Text: converted, SHA256: digest(converted), ExpectedRevision: task.Revision,
			ContractDecision: "user approved conversion",
		}, holder{})
		testassert.Eq(t, put.status, http.StatusOK, "convert %s failed: %v %+v", state, put.err, put.body)

		task, err = proj.show(id)
		testassert.NoErr(t, err)
		taken := proj.takeover(receiptScope{key: "takeover-" + state}, id, api.ClaimRequest{
			BranchMode: "main-only", ClientID: "host-a", ExecutionID: "exec-" + state, Owner: "codex",
			Decision: "user approved takeover", ExpectedRevision: task.Revision, ExpectedGeneration: 0,
		}, holder{})
		testassert.Eq(t, taken.status, http.StatusOK, "takeover %s failed: %v %+v", state, taken.err, taken.body)
		g := taken.body.(api.ClaimGrant)
		finishConverted(id, holder{clientID: "host-a", generation: g.Claim.Generation, token: g.Token}, state)
	}
}

func TestLegacyGroupConversionBlockedWhileOrdinaryCardReferencesGroup(t *testing.T) {
	source := filepath.Join(FastTempDir(t), "kanban")
	v1InitDir(t, source)
	group := "20261219-dep-guard-group"
	mDone := "20261219-dg-done-task"
	mTodo := "20261219-dg-todo-task"
	ordID := "20261219-dg-ord-task"

	writeImportFixture(t, source, "done/"+mDone+"/spec.md", legacyGroupSpec("Done", "small", group, "done", "completed", ""))
	writeImportFixture(t, source, "todo/"+mTodo+"/spec.md", legacyGroupSpec("Todo", "small", group, "todo", "", ""))
	writeImportFixture(t, source, "todo/"+ordID+"/spec.md", legacyGroupSpec("Ord", "small", "", "todo", "", group))

	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); testassert.NoErr(t, s.Close()) }()
	res, err := s.Import("demo", "", source)
	testassert.NoErr(t, err)
	proj, err := s.project(res.Project.ID)
	testassert.NoErr(t, err)

	mTask, err := proj.show(mTodo)
	testassert.NoErr(t, err)
	converted := legacyGroupSpec("Todo", "small", "", "todo", "", "")
	blocked := proj.putDocument(receiptScope{key: "convert-blocked"}, mTodo, api.Document{
		Path: "spec.md", Text: converted, SHA256: digest(converted), ExpectedRevision: mTask.Revision,
		ContractDecision: "user approved conversion",
	}, holder{})
	testassert.NotEq(t, blocked.status, http.StatusOK, "conversion must be refused while ordinary card references group")
	raw, _ := json.Marshal(blocked.body)
	testassert.Contains(t, string(raw), ordID)

	ord, err := proj.show(ordID)
	testassert.NoErr(t, err)
	rewritten := strings.Replace(ord.Text, "PREREQUISITES: "+group, "PREREQUISITES: "+mDone+", "+mTodo, 1)
	putOrd := proj.putDocument(receiptScope{key: "rewrite-ord"}, ordID, api.Document{
		Path: "spec.md", Text: rewritten, SHA256: digest(rewritten), ExpectedRevision: ord.Revision,
		ContractDecision: "rewrite group prerequisite to member IDs",
	}, holder{})
	testassert.Eq(t, putOrd.status, http.StatusOK, "rewriting ordinary card failed: %v %+v", putOrd.err, putOrd.body)

	mTask, err = proj.show(mTodo)
	testassert.NoErr(t, err)
	putMember := proj.putDocument(receiptScope{key: "convert-after-rewrite"}, mTodo, api.Document{
		Path: "spec.md", Text: converted, SHA256: digest(converted), ExpectedRevision: mTask.Revision,
		ContractDecision: "user approved conversion",
	}, holder{})
	testassert.Eq(t, putMember.status, http.StatusOK, "conversion after rewrite failed: %v %+v", putMember.err, putMember.body)

	premature := proj.claim(receiptScope{key: "claim-ord-premature"}, ordID, api.ClaimRequest{
		BranchMode: "main-only", ClientID: "host-a", ExecutionID: "exec-premature", Owner: "codex",
	})
	testassert.Eq(t, premature.status, http.StatusUnprocessableEntity, "ordinary card must still be blocked by %s", mTodo)
}

func TestLegacyGroupActiveClaimBlocksNonHolderConversion(t *testing.T) {
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); testassert.NoErr(t, s.Close()) }()
	info, _, err := s.register(api.RegisterProject{Name: "demo"})
	testassert.NoErr(t, err)
	proj, err := s.project(info.ID)
	testassert.NoErr(t, err)

	id := "20261219-held-legacy-task"
	group := "20261219-held-group"
	spec := legacyGroupSpec("Held legacy", "small", group, "working", "", "")
	tok := s.token(info.ID, id, "exec-holder", 1)
	now := s.now()
	testassert.NoErr(t, proj.store.Write(t.Context(), func(tx *board.Tx) error {
		if err := tx.PutTaskRaw(id, "working", 1, "", true, spec, "null"); err != nil {
			return err
		}
		return proj.writeClaimTx(tx, claimRecord{
			TaskID: id, ClientID: "host-holder", ExecutionID: "exec-holder", Owner: "codex",
			Generation: 1, Status: api.ClaimActive, RenewedAt: now, ExpiresAt: now.Add(time.Hour),
			TokenHash: tokenHash(tok),
		})
	}))

	converted := legacyGroupSpec("Held legacy", "small", "", "working", "", "")
	nonHolder := proj.putDocument(receiptScope{key: "convert-non-holder"}, id, api.Document{
		Path: "spec.md", Text: converted, SHA256: digest(converted), ExpectedRevision: 1,
		ContractDecision: "user approved conversion",
	}, holder{})
	testassert.Eq(t, nonHolder.status, http.StatusConflict, "non-holder must not convert held card: %d %+v", nonHolder.status, nonHolder.body)

	asHolder := proj.putDocument(receiptScope{key: "convert-as-holder"}, id, api.Document{
		Path: "spec.md", Text: converted, SHA256: digest(converted), ExpectedRevision: 1,
		ContractDecision: "user approved conversion",
	}, holder{clientID: "host-holder", generation: 1, token: tok})
	testassert.Eq(t, asHolder.status, http.StatusOK, "active holder conversion failed: %d %v %+v", asHolder.status, asHolder.err, asHolder.body)
}

func TestLegacyGroupNewWritesRestrictedAndExistingRefEditable(t *testing.T) {
	source := filepath.Join(FastTempDir(t), "kanban")
	v1InitDir(t, source)
	group := "20261219-kept-group"
	writeImportFixture(t, source, "done/20261219-kept-m1-task/spec.md", legacyGroupSpec("M1", "small", group, "done", "completed", ""))
	ordID := "20261219-ord-edit-task"
	writeImportFixture(t, source, "backlog/"+ordID+"/spec.md", legacyGroupSpec("Ord edit", "small", "", "backlog", "", group))

	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); testassert.NoErr(t, s.Close()) }()
	res, err := s.Import("demo", "", source)
	testassert.NoErr(t, err)
	proj, err := s.project(res.Project.ID)
	testassert.NoErr(t, err)

	ord, err := proj.show(ordID)
	testassert.NoErr(t, err)

	keepRef := strings.Replace(ord.Text, "Recorded.", "Still referencing existing group.", 1)
	putKeep := proj.putDocument(receiptScope{key: "keep-ref"}, ordID, api.Document{
		Path: "spec.md", Text: keepRef, SHA256: digest(keepRef), ExpectedRevision: ord.Revision,
	}, holder{})
	testassert.Eq(t, putKeep.status, http.StatusOK, "keeping existing group ref failed: %v %+v", putKeep.err, putKeep.body)

	ord, err = proj.show(ordID)
	testassert.NoErr(t, err)
	addNewRef := strings.Replace(ord.Text, "PREREQUISITES: "+group, "PREREQUISITES: "+group+", 20261219-brand-new-group", 1)
	putAddRef := proj.putDocument(receiptScope{key: "add-new-ref"}, ordID, api.Document{
		Path: "spec.md", Text: addNewRef, SHA256: digest(addNewRef), ExpectedRevision: ord.Revision,
	}, holder{})
	testassert.NotEq(t, putAddRef.status, http.StatusOK, "adding new group ref must be rejected")

	addGroupHeader := strings.Replace(ord.Text, "- TASK_GROUP:", "- TASK_GROUP: 20261219-brand-new-group", 1)
	putAddGroup := proj.putDocument(receiptScope{key: "add-group-hdr"}, ordID, api.Document{
		Path: "spec.md", Text: addGroupHeader, SHA256: digest(addGroupHeader), ExpectedRevision: ord.Revision,
	}, holder{})
	testassert.NotEq(t, putAddGroup.status, http.StatusOK, "adding TASK_GROUP must be rejected")

	removeRef := strings.Replace(ord.Text, "PREREQUISITES: "+group, "PREREQUISITES: N/A", 1)
	putRemove := proj.putDocument(receiptScope{key: "remove-ref"}, ordID, api.Document{
		Path: "spec.md", Text: removeRef, SHA256: digest(removeRef), ExpectedRevision: ord.Revision,
	}, holder{})
	testassert.Eq(t, putRemove.status, http.StatusOK, "deleting existing group ref failed: %v %+v", putRemove.err, putRemove.body)

	created := proj.newTask(receiptScope{key: "new-ord"}, api.NewTask{
		Type: "feature", Slug: "fresh-ord", Title: "Fresh ordinary card", Language: "en",
	}, "tester", api.ProtocolVersion)
	testassert.Eq(t, created.status, http.StatusCreated)
	rawFresh, err := json.Marshal(created.body)
	testassert.NoErr(t, err)
	var freshTask api.Task
	testassert.NoErr(t, json.Unmarshal(rawFresh, &freshTask))
	testassert.Eq(t, board.TaskGroupFrom(freshTask.Text), "")

	err = proj.writeTx(t.Context(), func(tx *board.Tx) error {
		_, err := tx.ImportTask(board.ImportRequest{
			SourceKey: "github://github.com/org/repo/issues/99",
			Slug:      "issue-with-group",
			Title:     "Issue with group",
			Kind:      "bug",
			Language:  "en",
			Contract: board.ImportContract{
				Goal:               "- TASK_GROUP: 20261219-bad-group",
				UserDecisions:      "N/A",
				ExpectedOutcome:    "Done",
				AcceptanceCriteria: "- [ ] Done",
				ThreatModel:        "N/A",
				OutOfScope:         "None",
				Discussion:         "PREREQUISITES: 20261219-bad-group",
			},
			Files: []board.ImportFile{{Name: "source/github-issue.md", Data: []byte("issue\n")}},
		})
		return err
	})
	testassert.Err(t, err, "issue import with TASK_GROUP or PREREQUISITES must be rejected")
}
