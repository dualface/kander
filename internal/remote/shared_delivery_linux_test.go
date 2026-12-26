package remote_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

const sharedIssue = "github://github.com/acme/demo/issues/1"

func (f *sharedFixture) tail(t *testing.T, modes [3]string) (remote.SharedExecution, board.HandoffReview, string) {
	t.Helper()
	ctx, s := t.Context(), f.a
	cards, _ := sharedCards(t, s)
	raw, err := issue.MarshalImportSnapshot(issue.ImportSnapshot{SchemaVersion: issue.ImportSchema, SourceKey: sharedIssue, Repository: issue.ImportRepository{Host: "github.com", Owner: "acme", Name: "demo", URL: "https://github.com/acme/demo"}, Issue: issue.ImportIssue{Number: 1, UpdatedAt: "2026-12-19T00:00:00Z"}})
	testassert.NoErr(t, err)
	_, err = s.Project.PutDocument(ctx, "", cards[0].TaskID, api.Document{Path: issue.SourceFileName, Text: string(raw), ExpectedRevision: cards[0].Revision}, nil)
	testassert.NoErr(t, err)
	for i, card := range cards {
		run := startShared(t, s, f.second, card.TaskID, remote.SharedStart{Owner: "codex"})
		_, err := s.RunSharedWriter(ctx, run, "", writerInvocation(t, modes[i]))
		testassert.NoErr(t, err)
		c, ok, err := s.Credential(card.TaskID)
		testassert.NoErr(t, err)
		testassert.True(t, ok)
		if i == 2 {
			v, err := s.Project.TaskHandoff(ctx, run.TaskID)
			testassert.NoErr(t, err)
			testassert.True(t, v.Review != nil)
			f.credential = c
			return run, *v.Review, deliveryGit(t, run.Path, "rev-parse", "HEAD")
		}
		_, err = s.SubmitHandoff(ctx, run, sharedStage())
		testassert.NoErr(t, err)
		testassert.NoErr(t, remote.RemoveCredential(s.Home, c))
		_, err = s.ConfirmSharedStop(ctx, f.second, cards[i+1].TaskID)
		testassert.NoErr(t, err)
	}
	panic("missing tail")
}

func (f *sharedFixture) prepareTailReview(t *testing.T, h board.HandoffReview, tip string) (board.ReviewPlanBatch, board.HandoffResults) {
	t.Helper()
	ctx, s := t.Context(), f.a
	c := f.credential
	task, err := s.Project.Show(ctx, h.Tail)
	testassert.NoErr(t, err)
	testassert.Eq(t, task.HandoffBase, h.Base)
	results := board.HandoffResults{Commit: tip}
	for _, card := range h.Cards {
		item := board.HandoffAssessment{TaskID: card.TaskID, Digest: card.Digest, Verification: "go test", Risks: "none"}
		for range strings.Count(card.Contract[board.SectionAcceptanceCriteria], "- [ ]") {
			item.Criteria = append(item.Criteria, board.HandoffCriterion{Passed: true, Evidence: "tested"})
		}
		results.Cards = append(results.Cards, item)
	}
	requireReview := !api.IsLocalRemote(s.Info.Remote)
	if requireReview {
		results.Cards[0].Criteria[0] = board.HandoffCriterion{Passed: false, Evidence: "awaiting retest"}
	}
	raw, err := json.Marshal(results)
	testassert.NoErr(t, err)
	_, err = h.CheckResults(raw, tip, !requireReview)
	testassert.NoErr(t, err)
	task, err = s.Project.PutDocument(ctx, "", h.Tail, api.Document{Path: board.HandoffResultsPath(tip), Text: string(raw), ExpectedRevision: task.Revision}, c.Claim())
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "- [ ]", "- [x]") + "\n## SUMMARY\n\nAll checks passed\n"
	_, err = s.Project.PutDocument(ctx, "", h.Tail, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, c.Claim())
	testassert.NoErr(t, err)
	recordNoResiduals(t, s.Session, h.Tail, c)
	ids := []string{h.Tail}
	plan := board.ReviewPlan{Schema: 1, PlanID: "tail-plan", Sealed: true, Author: "codex", Basis: "cumulative check", CWD: "project:" + s.Info.ID, ReportLanguage: "en", TaskIDs: ids, Batches: []board.ReviewPlanBatch{{BatchID: "tail-batch", TaskIDs: ids, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: only documentation", "Security": "N/A: policy"}}}}
	_, err = s.Project.ReviewPlan(ctx, "", plan, c.Claim())
	testassert.Err(t, err)
	b := &plan.Batches[0]
	if h.Base != c.BaseCommit {
		b.Base, b.TargetCommit = c.BaseCommit, c.BaseCommit
		_, err = s.Project.ReviewPlan(ctx, "", plan, c.Claim())
		testassert.Err(t, err)
	}
	b.Base, b.TargetCommit = h.Base, tip
	if requireReview {
		b.Requirements["PMQA"] = "required"
	}
	_, err = s.Project.ReviewPlan(ctx, "", plan, c.Claim())
	testassert.NoErr(t, err)
	return *b, results
}

func (f *sharedFixture) reviewTail(t *testing.T, h board.HandoffReview, tip string) {
	t.Helper()
	b, results := f.prepareTailReview(t, h, tip)
	roles := map[string]board.ReviewRoleConclusion{}
	if b.Requirements["PMQA"] == "required" {
		roles["PMQA"] = f.reviewRun(t, h, results, b, false)
	}
	testassert.NoErr(t, f.closeTailReview(t, b, roles))
}

func (f *sharedFixture) tailBatch(t *testing.T, batch string) board.ReviewBatchView {
	t.Helper()
	data, err := f.a.Project.ReviewBatchView(t.Context(), batch)
	testassert.NoErr(t, err)
	var view board.ReviewBatchView
	testassert.NoErr(t, json.Unmarshal(data, &view))
	return view
}

func (f *sharedFixture) closeTailReview(t *testing.T, b board.ReviewPlanBatch, roles map[string]board.ReviewRoleConclusion, mechanical ...board.ReviewMechanicalAssessment) error {
	t.Helper()
	view := f.tailBatch(t, b.BatchID)
	req := board.ReviewCloseRequest{BatchID: b.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "codex", Roles: roles, Mechanical: mechanical}
	edges, _, err := board.ReviewClosureEdges(view, req)
	testassert.NoErr(t, err)
	claims, err := board.ReviewMechanicalClaims(view, req)
	testassert.NoErr(t, err)
	git := board.ReviewGitEvidence{CWD: "project:" + f.a.Info.ID, Head: b.TargetCommit, Edges: edges, Mechanical: claims, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if board.ReviewNoDelivery(b) {
		git.NoDelivery = true
		git.ObservedHead = b.TargetCommit
	}
	_, err = f.a.Project.ReviewClose(t.Context(), "", map[string]any{"request": req, "evidence": git}, f.credential.Claim())
	return err
}

func (f *sharedFixture) reviewRun(t *testing.T, h board.HandoffReview, results board.HandoffResults, b board.ReviewPlanBatch, finding bool) board.ReviewRoleConclusion {
	t.Helper()
	ctx, s := t.Context(), f.a
	proof := f.credential.Claim()
	proof.ReviewWriter = strings.Repeat("a", 64)
	id := "tail-run"
	input := board.ReviewInput{RunID: id, BatchID: b.BatchID, TaskIDs: b.TaskIDs, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", CWD: "/independent", ReportLanguage: "en", Base: h.Base, Commit: b.TargetCommit}
	request := api.ReviewPrepare{Input: input, Originals: map[string][]byte{"task-context.md": h.Context(), "review-context.md": []byte(results.Context())}, Version: "test", WriterHash: board.ReviewDigest([]byte(proof.ReviewWriter))}
	_, err := s.Project.ReviewRuntime(ctx, "", id, "prepare", request, proof)
	testassert.Err(t, err)
	task, err := s.Project.Show(ctx, h.Tail)
	testassert.NoErr(t, err)
	results.Cards[0].Criteria[0] = board.HandoffCriterion{Passed: true, Evidence: "retested after initial failure"}
	evidence, err := json.Marshal(results)
	testassert.NoErr(t, err)
	doc := api.Document{Path: board.HandoffResultsPath(b.TargetCommit), Text: string(evidence), ExpectedRevision: task.Revision}
	_, err = s.Project.PutDocument(ctx, "", h.Tail, doc, f.credential.Claim())
	testassert.NoErr(t, err)
	_, err = s.Project.ReviewRuntime(ctx, "", id, "prepare", request, proof)
	testassert.Err(t, err)
	request.Originals["review-context.md"] = []byte(results.Context())
	request.Originals["task-context.md"] = []byte("tail only")
	_, err = s.Project.ReviewRuntime(ctx, "", id, "prepare", request, proof)
	testassert.Err(t, err)
	request.Originals["task-context.md"] = h.Context()
	role := f.publishTailReview(t, request, finding)
	task, err = s.Project.Show(ctx, h.Tail)
	testassert.NoErr(t, err)
	doc.ExpectedRevision = task.Revision
	doc.Text = strings.Replace(doc.Text, "retested after initial failure", "amended after review", 1)
	_, err = s.Project.PutDocument(ctx, "", h.Tail, doc, f.credential.Claim())
	testassert.Err(t, err)
	return role
}

func (f *sharedFixture) publishTailReview(t *testing.T, request api.ReviewPrepare, finding bool) board.ReviewRoleConclusion {
	t.Helper()
	ctx, s, input := t.Context(), f.a, request.Input
	id := input.RunID
	proof := f.credential.Claim()
	proof.ReviewWriter = strings.Repeat("a", 64)
	raw, err := s.Project.ReviewRuntime(ctx, "", id, "prepare", request, proof)
	testassert.NoErr(t, err)
	var prep board.ReviewPreparation
	testassert.NoErr(t, json.Unmarshal(raw, &prep))
	run := prep.Run
	run.LaunchStatus = "started"
	run.ExecutionStatus = "ok"
	report := []byte("```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n")
	items := map[string][]string{}
	if finding {
		report = []byte(strings.Replace(string(report), "\"FINDINGS\":[]", "\"FINDINGS\":[{\"id\":\"PMQA-001\",\"tier\":\"medium\",\"text\":\"Missing notes\",\"evidence\":\"notes.txt\"}]", 1))
		items["PMQA-001"] = input.TaskIDs
	}
	final := api.ReviewFinalize{Run: run, Report: report}
	for _, name := range []string{"output.raw", "stdout.log", "error.log"} {
		data := []byte(name + "\n")
		final.Files = append(final.Files, api.ReviewArtifact{Name: name, Data: data, Digest: board.ReviewDigest(data)})
	}
	_, err = s.Project.ReviewRuntime(ctx, "", id, "finalize", final, proof)
	testassert.NoErr(t, err)
	_, err = s.Project.ReviewRuntime(ctx, "", id, "publish", map[string]string{}, proof)
	testassert.NoErr(t, err)
	_, err = s.Project.ReviewAction(ctx, "", "assign", board.ReviewAssignment{RunID: id, BatchID: input.BatchID, Author: "codex", Basis: "tail review", Items: items}, f.credential.Claim())
	testassert.NoErr(t, err)
	return board.ReviewRoleConclusion{RunID: id, PassedAt: input.Commit, Basis: "cumulative check passed"}
}

func TestSharedTailMechanicalReview(t *testing.T) {
	for _, change := range []string{"commit", "risk", "verification", "criterion"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			f := newSharedFixture(t, false)
			s := f.a
			run, h, tip := f.tail(t, [3]string{"one", "", ""})
			b, results := f.prepareTailReview(t, h, tip)
			role := f.reviewRun(t, h, results, b, true)
			status, err := s.InspectSharedWorktree(ctx, h.Tail)
			testassert.NoErr(t, err)
			_, err = s.RunSharedWriter(ctx, run, status.Attempt, writerInvocation(t, "notes"))
			testassert.NoErr(t, err)
			b.TargetCommit = deliveryGit(t, run.Path, "rev-parse", "HEAD")
			report, err := s.Project.Document(ctx, h.Tail, "reviews/"+role.RunID+"/report.md")
			testassert.NoErr(t, err)
			task, err := s.Project.Show(ctx, h.Tail)
			testassert.NoErr(t, err)
			d := board.ReviewDisposition{RecordID: "fix", RunID: role.RunID, BatchID: b.BatchID, TaskID: h.Tail, Author: "codex", FindingID: "PMQA-001", ReportHash: board.ReviewDigest([]byte(report.Text)), Original: "Missing notes", Status: "fixed", Basis: "Added notes", FixCommit: b.TargetCommit, Verification: "Checked the notes", Mechanical: "documentation"}
			_, err = s.Project.ReviewAction(ctx, "", "disposition", map[string]any{"disposition": d, "expected_revision": task.Revision}, f.credential.Claim())
			testassert.NoErr(t, err)
			view := f.tailBatch(t, b.BatchID)
			advance := board.ReviewAdvance{PreviousTarget: tip, Target: b.TargetCommit, Reason: "documentation", Deliveries: map[string]string{b.TargetCommit: h.Tail}}
			_, err = s.Project.ReviewAction(ctx, "", "advance", board.ReviewBatchAdvance{BatchID: b.BatchID, ExpectedRevision: view.Batch.Revision, Advance: advance}, f.credential.Claim())
			testassert.NoErr(t, err)
			results.Commit = b.TargetCommit
			switch change {
			case "risk":
				results.Cards[0].Risks = "new risk"
			case "verification":
				results.Cards[1].Verification = "other tests"
			case "criterion":
				results.Cards[2].Criteria[0].Evidence = "new evidence"
			}
			data, err := json.Marshal(results)
			testassert.NoErr(t, err)
			task, err = s.Project.Show(ctx, h.Tail)
			testassert.NoErr(t, err)
			_, err = s.Project.PutDocument(ctx, "", h.Tail, api.Document{Path: board.HandoffResultsPath(b.TargetCommit), Text: string(data), ExpectedRevision: task.Revision}, f.credential.Claim())
			testassert.NoErr(t, err)
			diff := deliveryGit(t, run.Path, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--binary", "--full-index", "--no-color", tip, b.TargetCommit, "--", ":(literal)notes.txt")
			mechanical := board.ReviewMechanicalAssessment{RecordID: d.RecordID, Finding: board.FindingRef{RunID: d.RunID, FindingID: d.FindingID}, TaskID: h.Tail, Author: "codex", Category: d.Mechanical, ReportHash: d.ReportHash, FixCommit: b.TargetCommit, Basis: d.Basis, Facts: d.Verification, Paths: []string{"notes.txt"}, DiffHash: board.ReviewDigest([]byte(diff + "\n"))}
			role.PassedAt = b.TargetCommit
			err = f.closeTailReview(t, b, map[string]board.ReviewRoleConclusion{"PMQA": role}, mechanical)
			if change != "commit" {
				testassert.ErrContains(t, err, "board.handoff_review_changed")
				input := view.Runs[0].Run.ReviewInput
				input.RunID, input.PreviousRunID, input.ReviewedCommit, input.Commit = "tail-again", role.RunID, tip, b.TargetCommit
				input.InputHashes = nil
				request := api.ReviewPrepare{Input: input, Originals: map[string][]byte{"task-context.md": h.Context(), "review-context.md": []byte(results.Context())}, Version: "test", WriterHash: board.ReviewDigest([]byte(strings.Repeat("a", 64)))}
				role = f.publishTailReview(t, request, false)
				err = f.closeTailReview(t, b, map[string]board.ReviewRoleConclusion{"PMQA": role})
			}
			testassert.NoErr(t, err)
			_, err = launch.DeliverShared(ctx, s, nil, run, "approved", "", nil)
			testassert.NoErr(t, err)
			receipt, err := s.CompleteTail(ctx, run, nil)
			testassert.NoErr(t, err)
			testassert.Eq(t, receipt.Confirmation.ResultsDigest, results.Digest())
		})
	}
}

type droppedCompletion struct{ remote.ProjectService }

func (d droppedCompletion) Move(ctx context.Context, key, id string, in api.Move, c *client.Claim) (api.Task, error) {
	if _, err := d.ProjectService.Move(ctx, key, id, in, c); err != nil {
		return api.Task{}, err
	}
	return api.Task{}, io.ErrUnexpectedEOF
}

func TestSharedTailDelivery(t *testing.T) {
	for _, tc := range []struct {
		name  string
		local bool
		modes [3]string
	}{
		{"empty", true, [3]string{}},
		{"empty-required", false, [3]string{}},
		{"unchanged-tail", false, [3]string{"one", "two", ""}},
		{"local", true, [3]string{"one", "", ""}},
		{"fix", false, [3]string{"one", "", "fix"}},
		{"conflict", false, [3]string{"one", "", ""}},
		{"moved", false, [3]string{"one", "", ""}},
		{"contained", true, [3]string{"one", "", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			f := newSharedFixture(t, tc.local)
			s := f.a
			run, h, tip := f.tail(t, tc.modes)
			f.reviewTail(t, h, tip)
			task, err := s.Project.Show(ctx, h.Tail)
			testassert.NoErr(t, err)
			_, err = s.Project.Move(ctx, "", h.Tail, api.Move{State: "done", Result: "completed", ExpectedRevision: &task.Revision, Handoff: &board.HandoffConfirmation{Head: h.Base}}, f.credential.Claim())
			testassert.Err(t, err)
			_, err = s.Project.TaskIntegration(ctx, h.Tail)
			testassert.True(t, api.IsCode(err, api.CodeNotFound), "%v", err)
			dirty := filepath.Join(run.Path, "dirty")
			testassert.NoErr(t, os.WriteFile(dirty, nil, 0600))
			_, err = s.CompleteTail(ctx, run, nil)
			testassert.Err(t, err)
			testassert.NoErr(t, os.Remove(dirty))
			wrong := run
			wrong.Generation++
			_, err = s.CompleteTail(ctx, wrong, nil)
			testassert.Err(t, err)
			if tc.name == "unchanged-tail" {
				deliveryGit(t, run.Path, "switch", "--detach")
				_, err = launch.DeliverShared(ctx, s, nil, run, "approved", "", nil)
				testassert.Err(t, err)
				deliveryGit(t, run.Path, "switch", run.Branch)
				rec := h.Cards[0].Record
				ref := api.DeliveryRef(s.Info.ID, h.Head, rec.FromGeneration, rec.HandoffCommit)
				deliveryGit(t, f.bare, "update-ref", "-d", ref, rec.HandoffCommit)
				_, err = launch.DeliverShared(ctx, s, nil, run, "approved", "", nil)
				testassert.Err(t, err)
				deliveryGit(t, f.bare, "update-ref", ref, rec.HandoffCommit)
			}
			outcome := "no_delivery"
			var finish remote.VerifyCandidate
			if tip == h.Base {
				_, err = launch.DeliverShared(ctx, s, nil, run, "approved", "", nil)
				testassert.Err(t, err)
			} else {
				outcome = "delivered"
				_, err = s.PublishCommit(ctx, run.Path, h.Tail, tip, f.credential)
				testassert.Err(t, err)
				via := ""
				if tc.name == "conflict" {
					target := commitFile(t, f.first, "one.txt", "target conflict", "Conflict")
					deliveryGit(t, f.first, "push", "origin", "HEAD:v2")
					_, err = launch.DeliverShared(ctx, s, nil, run, "approved", "", nil)
					testassert.Err(t, err)
					testassert.Eq(t, deliveryGit(t, f.bare, "rev-parse", "v2"), target)
					deliveryGit(t, f.first, "fetch", "origin", api.DeliveryRef(s.Info.ID, h.Head, 1, tip))
					deliveryGit(t, f.first, "merge", "--no-commit", "-s", "ours", tip)
					via = commitFile(t, f.first, "one.txt", "one and target", "Resolve conflict")
					deliveryGit(t, f.first, "push", "origin", "HEAD:refs/heads/candidate")
				} else if tc.name == "moved" {
					deliveryGit(t, f.second, "config", "user.name", "Tail")
					deliveryGit(t, f.second, "config", "user.email", "tail@example.invalid")
					commitFile(t, f.first, "other.txt", "unrelated", "Advance target")
					deliveryGit(t, f.first, "push", "origin", "HEAD:v2")
				} else if tc.name == "contained" {
					deliveryGit(t, f.second, "merge", "--ff-only", tip)
				}
				var checked string
				var verify remote.VerifyCandidate
				if tc.name == "moved" || via != "" {
					_, err = launch.DeliverShared(ctx, s, nil, run, "approved", via, nil)
					testassert.Err(t, err)
					verify = func(ctx context.Context, dir, reviewed, candidate string) (string, error) {
						testassert.Eq(t, reviewed, tip)
						deliveryGit(t, dir, "merge-base", "--is-ancestor", tip, candidate)
						checked = candidate
						return "tested integrated tree", nil
					}
				}
				receipt, err := launch.DeliverShared(ctx, s, nil, run, "approved", via, verify)
				testassert.NoErr(t, err)
				testassert.Eq(t, receipt.Phase, "integrated")
				if tc.name == "moved" || via != "" {
					testassert.Eq(t, checked, receipt.Request.FinalCommit())
				}
				testassert.Eq(t, len(receipt.Request.Members), 1)
				testassert.Eq(t, receipt.Request.ActorExecutionID, run.ExecutionID)
				if tc.name == "fix" {
					commitFile(t, f.second, "after.txt", "after", "Advance after receipt")
					deliveryGit(t, f.second, "push", "origin", "HEAD:v2")
					_, err = s.CompleteTail(ctx, run, nil)
					testassert.Err(t, err)
					finish = func(ctx context.Context, dir, reviewed, candidate string) (string, error) {
						testassert.Eq(t, candidate, deliveryGit(t, f.second, "rev-parse", "HEAD"))
						return "tested current target", nil
					}
				}
				f.restartServer(0)
				retry, err := launch.DeliverShared(ctx, s, nil, run, "approved", via, verify)
				testassert.NoErr(t, err)
				testassert.Eq(t, retry.Request.ExecutionID, receipt.Request.ExecutionID)
			}
			pending, err := s.Project.TaskHandoff(ctx, h.Head)
			testassert.NoErr(t, err)
			testassert.Eq(t, pending.Outcome, "pending")
			external := api.Task{TaskID: "20261219-dependent-task", Text: "# External\n\n- INTEGRATION_TARGET: v2\n\n## DISCUSSION\n\n```text\nPREREQUISITES: " + h.Tail + "\n```\n"}
			_, err = s.VerifyStandalonePrerequisites(ctx, f.second, nil, external)
			testassert.Err(t, err)
			before, err := issue.RemoteIndex(ctx, s.Session)
			testassert.NoErr(t, err)
			testassert.Eq(t, before[sharedIssue].TaskID, h.Head)
			testassert.False(t, before[sharedIssue].WorkReady)
			if tc.name == "empty" || tc.name == "local" {
				project := s.Project
				s.Project = droppedCompletion{project}
				_, err = s.CompleteTail(ctx, run, nil)
				testassert.ErrIs(t, err, io.ErrUnexpectedEOF)
				s.Project = project
				f.restartServer(0)
			}
			completion, err := s.CompleteTail(ctx, run, finish)
			testassert.NoErr(t, err)
			testassert.Eq(t, completion.Confirmation.Head, tip)
			testassert.Eq(t, completion.ExecutionID, run.ExecutionID)
			f.restartServer(0)
			again, err := s.CompleteTail(ctx, run, nil)
			testassert.NoErr(t, err)
			testassert.Eq(t, again.ReviewDigest, completion.ReviewDigest)
			testassert.Eq(t, again.Confirmation.Proof, completion.Confirmation.Proof)
			_, err = s.VerifyStandalonePrerequisites(ctx, f.second, nil, external)
			testassert.NoErr(t, err)
			after, err := issue.RemoteIndex(ctx, s.Session)
			testassert.NoErr(t, err)
			testassert.True(t, after[sharedIssue].WorkReady)
			testassert.Eq(t, after[sharedIssue].WorkDone, 1)
			state, err := s.Project.IssueResult(ctx, api.IssueResultQuery{SourceKey: sharedIssue, TaskID: h.Head})
			testassert.NoErr(t, err)
			testassert.Contains(t, string(state.Work), tip)
			tasks, err := s.Project.List(ctx, "")
			testassert.NoErr(t, err)
			testassert.Eq(t, len(tasks.Tasks), 3)
			for _, task := range tasks.Tasks {
				testassert.Eq(t, task.HandoffOutcome, outcome)
			}
			for _, card := range h.Cards {
				scope, err := s.Project.TaskEvidenceCleanup(ctx, card.TaskID)
				testassert.NoErr(t, err)
				testassert.True(t, scope.AwaitingDismissal && !scope.Ready)
				v, err := s.Project.TaskHandoff(ctx, card.TaskID)
				testassert.NoErr(t, err)
				testassert.Eq(t, v.Outcome, outcome)
				testassert.True(t, v.Completion != nil)
				if card.TaskID != h.Tail {
					testassert.Eq(t, v.State, "handed_off")
				} else {
					testassert.Eq(t, v.State, "done")
				}
			}
			_, err = os.Stat(run.Path)
			testassert.NoErr(t, err)
		})
	}
}
