package remote_test

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestGroupDeliveryWithPushInFlight(t *testing.T) {
	for _, order := range []string{"old-before-observation", "both-old-first", "both-new-first"} {
		t.Run(order, func(t *testing.T) { testInFlightHandoff(t, order) })
	}
}

func testInFlightHandoff(t *testing.T, order string) {
	t.Helper()
	g := newClaimedDeliveryGroup(t, "20261209-inflight-group")
	f, ref := g.f, g.options.TargetRef
	archived, initialLog := prepareReviewedGroup(t, g)
	gate := newReceiveGate(t, f)
	oldReply := gate.start(f.a, f.first, g.options)
	gate.arrived(t, "old", oldReply, ref)
	first := currentIntegration(t, g)
	testassert.False(t, first.Phase != "pushing" || first.Request.AlreadyContained || f.targetHead() != f.base, "original push was not pending at takeover", first)
	grant := handoffCoordinator(t, g)
	member := g.takeOver(t, 0)
	g.redeliver(t, g.ids[0], member)
	wantLog := append([]string{f.commit}, initialLog...)
	checkAdvanced := func() {
		t.Helper()
		head, log := f.targetHead(), f.targetLog(ref)
		testassert.False(t, head != f.commit || !slices.Equal(log, wantLog), "expected one target advance: head=%s reflog=%v", head, log)
	}
	contained := order == "old-before-observation"
	oldFinishes := func() {
		t.Helper()
		gate.release(t, "old")
		err := gate.result(t, oldReply).err
		if contained {
			testassert.True(t, api.IsCode(err, api.CodeLeaseInvalid), "old coordinator confirmation: %v", err)
		} else if err == nil || err.Error() != config.Text("remote.integration_recovery_required") {
			t.Fatalf("old confirmation after target replacement: %v", err)
		}
		checkAdvanced()
	}
	if contained {
		oldFinishes()
		checkRestartReceipts(t, g, first, false)
	}

	options := g.options
	options.OperationID = "successor-inflight-delivery"
	next := gate.start(f.b, f.second, options)
	if !contained {
		gate.arrived(t, "new", next, ref)
		pending := currentIntegration(t, g)
		testassert.False(t, pending.Generation != first.Generation+1 || pending.AuthorityGeneration != grant.Claim.Generation || pending.Phase != "pushing" || f.targetHead() != f.base || !slices.Equal(f.targetLog(ref), initialLog), "two outstanding pushes must target the original base", pending)
		checkRestartReceipts(t, g, pending, false)
		if order == "both-old-first" {
			oldFinishes()
			checkRestartReceipts(t, g, pending, false)
		}
		gate.release(t, "new")
	}
	result := gate.result(t, next)
	final := result.record
	testassert.False(t, result.err != nil || final.Phase != "integrated" || final.ObservedTarget != f.commit || final.Generation != first.Generation+1 || final.Request.ExecutionID == first.Request.ExecutionID || final.Request.ActorExecutionID != grant.Claim.ExecutionID || final.AuthorityGeneration != grant.Claim.Generation || final.Request.AlreadyContained != contained, "successor confirmation: %+v %v", final, result.err)
	checkAdvanced()
	checkRestartReceipts(t, g, final, true)
	if order == "both-new-first" {
		oldFinishes()
	}
	oldStatus, newStatus := "ok", "ng"
	if contained {
		newStatus = ""
	} else if order == "both-new-first" {
		oldStatus, newStatus = "ng", "ok"
	}
	gate.checkStatus(t, "old", ref, oldStatus)
	gate.checkStatus(t, "new", ref, newStatus)
	checkRestartReceipts(t, g, final, true)
	old, err := f.b.Project.IntegrationExecution(t.Context(), first.ID, first.Request.ExecutionID)
	testassert.False(t, err != nil || old.Phase != "pushing" || old.Generation != first.Generation || old.Request.ExecutionID != first.Request.ExecutionID, "old execution acquired a confirmation or disappeared: %+v %v", old, err)
	testassert.DeepEq(t, currentIntegration(t, g), final, "late push changed the confirmed record")
	contributors := map[string]uint64{}
	for _, m := range final.Request.Members {
		if m.DeliveryCommit != "" {
			testassert.Eq(t, m.DeliveryCommit, f.commit, "unexpected member commit", m)
			contributors[m.TaskID] = m.Generation
		}
	}
	testassert.False(t, len(final.Request.Members) != 3 || !reflect.DeepEqual(contributors, map[string]uint64{g.ids[0]: member.Generation, g.ids[1]: g.owners[1].Generation}), "incorrect member generations in final receipt", final.Request.Members)
	g.finishRedelivery(t, g.ids[0], member, final)
	g.moveDone(t, 1)
	excluded, err := f.b.Project.Show(t.Context(), archived.TaskID)
	testassert.False(t, err != nil || excluded.Revision != archived.Revision || excluded.Text != archived.Text || excluded.State != "archived", "archived member changed", err)
	checkAdvanced()
}

type integrationCut struct {
	name, action, phase string
	committed, pushed   bool
	downtime            time.Duration
}

func TestGroupDeliverySurvivesServerRestart(t *testing.T) {
	for _, cut := range []integrationCut{
		{"intent-before-push", "pushing", "pushing", true, false, 0},
		{"push-before-confirm", "confirm", "pushing", false, true, 0},
		{"expired-uncommitted-confirm", "confirm", "pushing", false, true, time.Minute},
		{"lost-confirmation-response", "confirm", "integrated", true, true, time.Minute},
	} {
		t.Run(cut.name, func(t *testing.T) { testGroupRestart(t, cut) })
	}
}

func (f *integrationFixture) targetLog(ref string) []string {
	return strings.Fields(deliveryGit(f.t, f.bare, "reflog", "show", "--format=%H", ref))
}

func prepareReviewedGroup(t *testing.T, g *redeliverGroup) (api.Task, []string) {
	t.Helper()
	ctx, f := t.Context(), g.f
	archived, err := f.a.Project.Move(ctx, "", g.ids[2], api.Move{State: "archived", Result: "cancelled", Reason: "member withdrawn", Decision: "fixture decision"}, g.owners[2].Claim())
	testassert.NoErr(t, err)
	testassert.False(t, archived.State != "archived" || !strings.Contains(archived.Text, "- RESULT: cancelled"), "withdrawn card: %+v", archived)
	g.reviewContributors(t, 2)
	for i := range 2 {
		g.prepareCompletion(t, i)
	}
	deliveryGit(t, f.bare, "config", "core.logAllRefUpdates", "true")
	return archived, f.targetLog(g.options.TargetRef)
}

func interruptReviewedGroup(t *testing.T, g *redeliverGroup, cut integrationCut, observe func(string, api.IntegrationCommand)) (api.Task, api.Integration, []string) {
	t.Helper()
	ctx, f := t.Context(), g.f
	archived, initialLog := prepareReviewedGroup(t, g)
	pushedLog := append([]string{f.commit}, initialLog...)
	var enabled atomic.Bool
	enabled.Store(true)
	fault := interruptIntegrationAction(t, cut.action, cut.committed, &enabled, observe)
	var interrupted atomic.Bool
	f.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
		if !fault(w, r, next) {
			return false
		}
		interrupted.Store(true)
		return true
	}
	_, err := f.a.Integrate(ctx, f.first, g.options)
	testassert.False(t, err == nil || !interrupted.Load(), "did not interrupt %s: %v", cut.action, err)
	enabled.Store(false)

	before := currentIntegration(t, g)
	testassert.Eq(t, before.Phase, cut.phase, "at interruption")
	wantHead, wantLog := f.base, initialLog
	if cut.pushed {
		wantHead, wantLog = f.commit, pushedLog
	}
	head, log := f.targetHead(), f.targetLog(g.options.TargetRef)
	testassert.False(t, head != wantHead || !slices.Equal(log, wantLog), "at interruption head=%s reflog=%v", head, log)
	checkRestartReceipts(t, g, before, cut.phase == "integrated")

	return archived, before, pushedLog
}

func testGroupRestart(t *testing.T, cut integrationCut) {
	t.Helper()
	ctx := t.Context()
	g := newClaimedDeliveryGroup(t, "20261208-restart-group")
	f := g.f
	archived, before, pushedLog := interruptReviewedGroup(t, g, cut, nil)
	// Keep the address and private journals. Reopen the board on disk and
	// build fresh client transports without retaining an in-memory result.
	f.restartServer(cut.downtime)
	for _, session := range []*remote.Session{f.a, f.b} {
		c, err := client.New(session.ServerURL, session.Client.ClientID())
		testassert.NoErr(t, err)
		c.Retries = 0
		session.Client, session.Project = c, c.Project(session.Info.ID)
	}
	restored := currentIntegration(t, g)
	testassert.False(t, restored.Phase != before.Phase || restored.Generation != before.Generation || restored.Request.ExecutionID != before.Request.ExecutionID, "persisted interruption changed: %+v -> %+v", before, restored)
	checkRestartReceipts(t, g, restored, cut.phase == "integrated")
	if cut.pushed && restored.Phase == "pushing" {
		checkPrematureCompletion(t, g)
	}
	if cut.downtime > 0 && !cut.committed {
		_, err := f.a.Integrate(ctx, f.first, g.options)
		testassert.False(t, !api.IsCode(err, api.CodeEvidenceIncomplete) || !strings.Contains(err.Error(), "observation is stale"), "expired confirmation observation: %v", err)
	}
	final, err := f.a.Integrate(ctx, f.first, g.options)
	testassert.False(t, err != nil || final.Phase != "integrated" || final.Request.ExecutionID != before.Request.ExecutionID || final.Generation != before.Generation || final.ObservedTarget != f.commit, "recovery: %+v, %v", final, err)
	checkRestartReceipts(t, g, final, true)
	testassert.Eq(t, len(final.Request.Members), 3, "confirmed roster")
	checkCompletionReplay(t, g, final, archived)
	head, log := f.targetHead(), f.targetLog(g.options.TargetRef)
	testassert.False(t, head != f.commit || !slices.Equal(log, pushedLog), "expected one target advance: head=%s log=%v", head, log)
}

func checkPrematureCompletion(t *testing.T, g *redeliverGroup) {
	t.Helper()
	ctx := t.Context()
	for i := range 2 {
		project, id := g.session(i).Project, g.ids[i]
		before, err := project.Show(ctx, id)
		testassert.False(t, err != nil || before.State != "review", "expected reviewed member: %+v %v", before, err)
		_, err = project.Move(ctx, "", id, api.Move{State: "done", Result: "completed"}, g.owners[i].Claim())
		testassert.False(t, !api.IsCode(err, api.CodeNotFound) || !strings.Contains(err.Error(), "no published final integration"), "expected refusal for missing confirmation of %s: %v", id, err)
		after, err := project.Show(ctx, id)
		testassert.False(t, err != nil || after.State != before.State || after.Revision != before.Revision || after.Text != before.Text, "premature completion changed %s: %+v %v", id, after, err)
	}
}

func checkRestartReceipts(t *testing.T, g *redeliverGroup, record api.Integration, confirmed bool) {
	t.Helper()
	for i, id := range g.ids {
		receipt, err := g.f.b.Project.TaskIntegration(t.Context(), id)
		if !confirmed || i == 2 {
			testassert.True(t, api.IsCode(err, api.CodeNotFound), "unexpected receipt for %s: %+v %v", id, receipt, err)
			continue
		}
		testassert.False(t, err != nil || receipt.Request.ExecutionID != record.Request.ExecutionID || receipt.Generation != record.Generation || receipt.ObservedTarget != g.f.commit, "receipt for %s: %+v %v", id, receipt, err)
	}
}

func currentIntegration(t *testing.T, g *redeliverGroup) api.Integration {
	t.Helper()
	v, err := g.f.b.Project.Integration(t.Context(), api.IntegrationID(g.options.TargetRef))
	testassert.NoErr(t, err)
	return v
}

func checkCompletionReplay(t *testing.T, g *redeliverGroup, final api.Integration, archived api.Task) {
	t.Helper()
	f, ctx := g.f, t.Context()
	// Capture the keys of the actual MoveTask requests. Replaying each service
	// mutation after the holder is released must return its original receipt.
	keys := make(chan string, 2)
	f.intercept = func(_ http.ResponseWriter, r *http.Request, _ http.Handler) bool {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/move") {
			select {
			case keys <- r.Header.Get(api.HeaderIdempotencyKey):
			default:
				t.Error("more completion requests than members")
			}
		}
		return false
	}
	var done [2]api.Task
	var moveKeys [2]string
	for i := range done {
		done[i] = g.moveDone(t, i)
		select {
		case moveKeys[i] = <-keys:
		default:
			t.Fatal("completion request missing")
		}
		testassert.NotEq(t, moveKeys[i], "", "completion key missing")
		if done[i].OperationID == "" || !strings.Contains(done[i].Text, "- RESULT: completed") || done[i].MoveReceipt == nil {
			t.Fatalf("incomplete move result: %+v", done[i])
		}
	}
	f.intercept = nil
	replayed, err := f.a.Integrate(ctx, f.first, g.options)
	testassert.False(t, err != nil || !reflect.DeepEqual(replayed, final), "replayed integration: %+v %v", replayed, err)
	checkRestartReceipts(t, g, replayed, true)
	for i, card := range done {
		got, err := g.session(i).Project.Move(ctx, moveKeys[i], card.TaskID, api.Move{State: "done", Result: "completed"}, g.owners[i].Claim())
		testassert.False(t, err != nil || got.TaskID != card.TaskID || got.State != card.State || got.Text != card.Text || got.Revision != card.Revision || got.OperationID != card.OperationID || !reflect.DeepEqual(got.MoveReceipt, card.MoveReceipt), "replayed completion: %+v %v", got, err)
	}
	for _, card := range []api.Task{done[0], done[1], archived} {
		got, err := f.b.Project.Show(ctx, card.TaskID)
		testassert.False(t, err != nil || got.State != card.State || got.Text != card.Text || got.Revision != card.Revision, "replay changed %s: %+v %v", card.TaskID, got, err)
	}
}

func integrationGroupCards(t *testing.T, f *integrationFixture, group string) ([]string, []remote.Credential) {
	t.Helper()
	return integrationGroupCardsOf(t, f, group, []*remote.Session{f.a, f.b})
}

// integrationGroupCardsOf creates one claimed group member per session, in
// order; a session may hold more than one member.
func integrationGroupCardsOf(t *testing.T, f *integrationFixture, group string, sessions []*remote.Session) ([]string, []remote.Credential) {
	t.Helper()
	var ids []string
	var owners []remote.Credential
	for i, s := range sessions {
		slug := []string{"group-first", "group-second", "group-third"}[i]
		task, err := s.Project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: slug, Title: "Deliver independent group work", Language: "en"})
		testassert.NoErr(t, err)
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
		text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: task/"+slug, 1)
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
		task, err = s.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(s.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
		ids = append(ids, task.TaskID)
	}
	usedExecutions := map[string]bool{}
	for i, s := range sessions {
		execution := "group-owner-" + s.Client.ClientID()
		if i >= 2 || usedExecutions[execution] {
			execution += "-" + strconv.Itoa(i)
		}
		usedExecutions[execution] = true
		grant, err := s.Project.Claim(t.Context(), "", ids[i], api.ClaimRequest{BranchMode: "main-develop", ClientID: s.Client.ClientID(), ExecutionID: execution, Owner: "codex"})
		testassert.NoErr(t, err)
		c := remote.Credential{ServerURL: s.ServerURL, ClientID: s.Client.ClientID(), ProjectID: s.Info.ID, TaskID: ids[i], ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
		testassert.NoErr(t, s.SaveCredential(c))
		recordNoResiduals(t, s, ids[i], c)
		owners = append(owners, c)
	}
	return ids, owners
}
func integrationJointClose(t *testing.T, f *integrationFixture, ids []string, commit string) {
	t.Helper()
	plan := board.ReviewPlan{Schema: 1, PlanID: "cross-clone-plan", Sealed: true, Author: "coordinator", Basis: "joint review at the merged group target", CWD: "project:" + f.a.Info.ID, ReportLanguage: "en", TaskIDs: ids, Batches: []board.ReviewPlanBatch{{BatchID: "cross-clone-batch", TaskIDs: ids, Base: f.base, TargetCommit: commit, Requirements: map[string]string{"PMQA": "N/A: integration fixture", "Security": "N/A: repository policy"}}}}
	confirm := func(operation string, body any) *client.Claim {
		_, err := f.a.ReviewAuthority(t.Context(), operation, body, ids)
		publication := pendingPublicationID(t, err)
		testassert.NoErr(t, testassert.ErrOf(f.b.ConfirmReviewPublication(t.Context(), publication, ids[1])))
		proof, err := f.a.ReviewAuthority(t.Context(), operation, body, ids)
		testassert.NoErr(t, err)
		return proof
	}
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.ReviewPlan(t.Context(), "joint-git-plan", plan, confirm("review-plan", plan))))
	raw, err := f.a.Project.ReviewBatchView(t.Context(), "cross-clone-batch")
	testassert.NoErr(t, err)
	view := testkit.UnmarshalJSON[board.ReviewBatchView](t, raw)
	request := board.ReviewCloseRequest{BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, request)
	testassert.NoErr(t, err)
	body := map[string]any{"request": request, "evidence": board.ReviewGitEvidence{CWD: plan.CWD, Head: commit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}}
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.ReviewClose(t.Context(), "joint-git-close", body, confirm("review-close:cross-clone-batch", body))))
}
func TestIntegrationGroupAssemblyAndJointReviewAcrossIndependentClones(t *testing.T) {
	f := newIntegrationGitFixture(t)
	group := "20261112-cross-clone-group"
	ids, owners := integrationGroupCards(t, f, group)
	testassert.NoErr(t, testassert.ErrOf(f.a.AcquireCoordinator(t.Context(), board.CoordinatorClaim{GroupID: group, Owner: "coordinator", Token: "cross-clone-session", Basis: "explicitly coordinate the complete group", Members: ids}, "explicit group coordination")))
	target := "refs/heads/group/" + group
	options := remote.IntegrationOptions{OperationID: "initialize-cross-clone-group", Purpose: "initialize", TargetRef: target, Commit: f.base, GroupID: group, Decision: "initialize the confirmed common anchor"}
	initialized, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.False(t, err != nil || initialized.Phase != "integrated", "group anchor: %+v %v", initialized, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(f.second, "second.txt"), []byte("second clone contribution\n"), 0600))
	deliveryGit(t, f.second, "add", "second.txt")
	deliveryGit(t, f.second, "commit", "-m", "Deliver second clone work")
	secondCommit := deliveryGit(t, f.second, "rev-parse", "HEAD")
	for i, s := range []*remote.Session{f.a, f.b} {
		dir, commit := []string{f.first, f.second}[i], []string{f.commit, secondCommit}[i]
		testassert.NoErr(t, testassert.ErrOf(s.PublishCommit(t.Context(), dir, ids[i], commit, owners[i])))
		testassert.NoErr(t, testassert.ErrOf(s.Project.Move(t.Context(), "", ids[i], api.Move{State: "review", DeliveryCommit: commit}, owners[i].Claim())))
	}
	options.OperationID, options.Purpose, options.Commit, options.Contributors = "assemble-first-delivery", "assemble", f.commit, []string{ids[0]}
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, options)))
	testassert.NoErr(t, testassert.ErrOf(f.a.FetchDelivery(t.Context(), f.first, ids[1], secondCommit)))
	deliveryGit(t, f.first, "merge", "--no-edit", secondCommit)
	merged := deliveryGit(t, f.first, "rev-parse", "HEAD")
	// The composed merge has never been published under a task delivery ref.
	// Its own integration source ref must carry it to the other clone.
	options.OperationID, options.Commit, options.Contributors = "assemble-both-deliveries", merged, ids
	assembled, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.False(t, err != nil || assembled.Request.Commit != merged, "composed assembly: %+v %v", assembled, err)
	deliveryGit(t, f.second, "fetch", "origin", assembled.SourceRef)
	testassert.Eq(t, deliveryGit(t, f.second, "show", merged+":work.txt"), "reviewed delivery")
	testassert.Eq(t, deliveryGit(t, f.second, "show", merged+":second.txt"), "second clone contribution")
	integrationJointClose(t, f, ids, merged)
	options.OperationID, options.Purpose, options.TargetRef, options.Contributors = "deliver-reviewed-group", "deliver", "refs/heads/v2", nil
	final, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.False(t, err != nil || final.Phase != "integrated" || final.ObservedTarget != merged, "final group delivery: %+v %v", final, err)
	testassert.NoErr(t, f.b.VerifyIntegration(t.Context(), f.second, final))
	for _, id := range ids {
		value, err := f.b.Project.TaskIntegration(t.Context(), id)
		testassert.False(t, err != nil || value.Request.ExecutionID != final.Request.ExecutionID, "member final receipt: %+v %v", value, err)
	}
	// A delayed old CAS from the original base cannot erase the merged result.
	cmd := []string{"push", "--force-with-lease=refs/heads/v2:" + f.base, "origin", f.commit + ":refs/heads/v2"}
	testassert.Err(t, exec.CommandContext(t.Context(), "git", append([]string{"-C", f.first}, cmd...)...).Run(), "late old target CAS succeeded")
	got := deliveryGit(t, f.second, "ls-remote", "--refs", "origin", "refs/heads/v2")
	testassert.True(t, strings.HasPrefix(got, merged+"\t"), "late CAS overwrote the reviewed group")
}

func TestIntegrationGroupRefusesAMemberThatNeverDeliveredAndLeavesTheTarget(t *testing.T) {
	f := newIntegrationGitFixture(t)
	group := "20261119-undelivered-member-group"
	ids, _ := integrationGroupCards(t, f, group)
	testassert.NoErr(t, testassert.ErrOf(f.a.AcquireCoordinator(t.Context(), board.CoordinatorClaim{GroupID: group, Owner: "coordinator", Token: "undelivered-member-session", Basis: "explicitly coordinate the complete group", Members: ids}, "explicit group coordination")))
	target := "refs/heads/group/" + group
	options := remote.IntegrationOptions{OperationID: "initialize-undelivered-group", Purpose: "initialize", TargetRef: target, Commit: f.base, GroupID: group, Decision: "initialize the confirmed common anchor"}
	initialized, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.False(t, err != nil || initialized.Phase != "integrated", "group anchor: %+v %v", initialized, err)
	before := deliveryGit(t, f.bare, "rev-parse", target)
	// The member stays in working/: no delivery is published and the card never moves into review/.
	options.OperationID, options.Purpose, options.Commit, options.Contributors = "assemble-undelivered-member", "assemble", f.commit, []string{ids[0]}
	if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
		t.Fatal("a member without a current delivery was integrated")
	} else if !strings.Contains(err.Error(), ids[0]) || !strings.Contains(err.Error(), "working/") {
		t.Fatalf("the refusal does not name the member and its state: %v", err)
	}
	testassert.Eq(t, deliveryGit(t, f.bare, "rev-parse", target), before, "the refused integration moved the target from")
}

// TestIntegrationFixtureIgnoresHostileUserGitConfig guards the order of the
// fixture: its repositories and commits must not read the developer's own Git
// configuration, whatever that configuration asks Git to do.
func TestIntegrationFixtureIgnoresHostileUserGitConfig(t *testing.T) {
	for name, hostile := range map[string]func(t *testing.T, dir string) string{
		"commit signing": func(*testing.T, string) string {
			return "[commit]\n\tgpgsign = true\n[gpg]\n\tprogram = /nonexistent/bogus-gpg\n"
		},
		"global hook and default branch": func(t *testing.T, dir string) string {
			hooks := filepath.Join(dir, "hooks")
			testassert.NoErr(t, os.Mkdir(hooks, 0o700))
			testassert.NoErr(t, os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\nexit 1\n"), 0o700))
			return "[core]\n\thooksPath = " + filepath.ToSlash(hooks) + "\n[init]\n\tdefaultBranch = trunk\n"
		},
		// Git reads the default ignore file below XDG_CONFIG_HOME when no
		// configuration names one, so the file is placed there.
		"default ignore file": func(t *testing.T, dir string) string {
			home := filepath.Join(dir, "xdg")
			testassert.NoErr(t, os.MkdirAll(filepath.Join(home, "git"), 0o700))
			testassert.NoErr(t, os.WriteFile(filepath.Join(home, "git", "ignore"), []byte("work.txt\n"), 0o600))
			t.Setenv("XDG_CONFIG_HOME", home)
			return ""
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "hostile.gitconfig")
			testassert.NoErr(t, os.WriteFile(path, []byte(hostile(t, dir)), 0o600))
			t.Setenv("GIT_CONFIG_GLOBAL", path)
			f := newIntegrationFixture(t)
			testassert.False(t, f.base == "" || f.commit == f.base, "the fixture did not commit: base %q, delivery %q", f.base, f.commit)
		})
	}
}

// Local sessions share one checkout and client home, as the local binding
// requires. The optional origin is a decoy whose refs must remain unchanged.
func newLocalIntegrationFixture(t *testing.T, origin bool) *integrationFixture {
	t.Helper()
	t.Setenv(remote.EnvExecutionID, "")
	f := &integrationFixture{t: t, root: t.TempDir()}
	f.isolateGit()
	f.first, f.second = filepath.Join(f.root, "task"), filepath.Join(f.root, "main")
	deliveryGit(t, f.root, "init", "-b", "v2", f.second)
	f.base = commitFile(t, f.second, "work.txt", "base\n", "base")
	commitFile(t, f.second, "untouched.txt", "base\n", "untouched")
	f.base = deliveryGit(t, f.second, "rev-parse", "HEAD")
	if origin {
		f.bare = filepath.Join(f.root, "decoy.git")
		deliveryGit(t, f.root, "clone", "--bare", f.second, f.bare)
		deliveryGit(t, f.second, "remote", "add", "origin", f.bare)
	}
	deliveryGit(t, f.second, "worktree", "add", "-b", "task/local", f.first, f.base)
	f.commit = commitFile(t, f.first, "work.txt", "delivery\n", "delivery")
	home := filepath.Join(shortTempDir(t), "client")
	testassert.NoErr(t, os.MkdirAll(home, 0700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(home, "client-id"), []byte("host-a\n"), 0600))
	binding, err := remote.ResolveRepositoryBinding(t.Context(), home, f.second, true)
	testassert.NoErr(t, err)
	c, err := client.New(localInitService(t), "host-a")
	testassert.NoErr(t, err)
	info, err := c.RegisterBinding(t.Context(), api.RegisterProject{Name: "local-integration", Local: binding.Local, Mode: "local"})
	testassert.NoErr(t, err)
	f.a = &remote.Session{Client: c, Project: c.Project(info.ID), Info: info, ServerURL: c.ServerURL(), Home: home, WorkerStarter: func(string) error { return nil }}
	f.b = f.a
	return f
}

func TestLocalStandaloneIntegrationAndCleanup(t *testing.T) {
	for _, origin := range []bool{false, true} {
		t.Run(map[bool]string{false: "no-origin", true: "decoy-origin"}[origin], func(t *testing.T) {
			f := newLocalIntegrationFixture(t, origin)
			before := ""
			if origin {
				before = deliveryGit(t, f.bare, "for-each-ref", "--format=%(objectname) %(refname)")
			}
			card := f.claimedTask()
			f.credential.Worktree = f.first
			testassert.NoErr(t, f.a.SaveCredential(f.credential))
			testassert.NoErr(t, testassert.ErrOf(f.a.PublishBaseline(t.Context(), f.first, card.TaskID, f.base, f.credential)))
			f.closeReviewPlan(card)
			f.moveIntoReview()
			for _, sha := range []string{f.base, f.commit} {
				ref := "refs/kander/evidence/" + f.a.Info.ID + "/" + card.TaskID + "/g1/" + sha
				testassert.Eq(t, deliveryGit(t, f.second, "rev-parse", ref), sha)
			}
			testassert.NoErr(t, os.WriteFile(filepath.Join(f.second, "untouched.txt"), []byte("user changes\n"), 0600))
			status := deliveryGit(t, f.second, "status", "--porcelain")
			result, err := f.a.Integrate(t.Context(), f.first, f.options("local-deliver"))
			testassert.NoErr(t, err)
			testassert.Eq(t, deliveryGit(t, f.second, "rev-parse", "HEAD"), f.commit)
			testassert.Eq(t, deliveryGit(t, f.second, "status", "--porcelain"), status, "status")
			data, err := os.ReadFile(filepath.Join(f.second, "untouched.txt"))
			testassert.False(t, err != nil || string(data) != "user changes\n", "content %q %v", data, err)
			f.complete(result)
			report := f.a.CleanTaskEvidence(t.Context(), card.TaskID, f.first)
			testassert.False(t, report.Err != nil || len(report.Kept) > 0, "cleanup: %+v", report)
			testassert.Eq(t, deliveryGit(t, f.second, "for-each-ref", "--format=%(refname)", "refs/kander/evidence/"), "")
			testassert.Eq(t, deliveryGit(t, f.second, "for-each-ref", "--format=%(refname)", "refs/heads/kander/"), "")
			testassert.False(t, origin && before != deliveryGit(t, f.bare, "for-each-ref", "--format=%(objectname) %(refname)"), "local lifecycle changed origin refs")
		})
	}
}

func TestLocalIntegrationRetriesTheSameOperationAfterCheckoutObstruction(t *testing.T) {
	f := newLocalIntegrationFixture(t, false)
	f.closeReviewPlan(f.claimedTask())
	f.credential.Worktree = f.first
	testassert.NoErr(t, f.a.SaveCredential(f.credential))
	f.moveIntoReview()
	file := filepath.Join(f.second, "work.txt")
	testassert.NoErr(t, os.WriteFile(file, []byte("user changes\n"), 0600))
	index := deliveryGit(t, f.second, "ls-files", "--stage")
	opts := f.options("retry-local-obstruction")
	_, err := f.a.Integrate(t.Context(), f.first, opts)
	code, message := command.Describe(err)
	testassert.False(t, code != "integration_target_checkout_blocked" || !strings.Contains(message, f.second), "refusal: %s %s (%v)", code, message, err)
	testassert.Eq(t, deliveryGit(t, f.second, "rev-parse", "HEAD"), f.base)
	testassert.Eq(t, deliveryGit(t, f.second, "ls-files", "--stage"), index, "index changed")
	data, err := os.ReadFile(file)
	testassert.False(t, err != nil || string(data) != "user changes\n", "content %q %v", data, err)
	testassert.
		// This test owns the fixture file; simulate the user resolving its change.
		NoErr(t, os.WriteFile(file, []byte("base\n"), 0600))
	result, err := f.a.Integrate(t.Context(), f.first, opts)
	testassert.False(t, err != nil || result.Phase != "integrated", "retry %+v %v", result, err)
}

func TestLocalGroupInitializeAssembleDeliverAndDone(t *testing.T) {
	f := newLocalIntegrationFixture(t, false)
	group := "20261130-local-transport-group"
	ids, owners := integrationGroupCardsOf(t, f, group, []*remote.Session{f.a, f.a})
	testassert.NoErr(t, testassert.ErrOf(f.a.AcquireCoordinator(t.Context(), board.CoordinatorClaim{GroupID: group, Owner: "coordinator", Token: "local-group-session", Basis: "local group test", Members: ids}, "local group test")))
	opts := remote.IntegrationOptions{OperationID: "local-initialize", Purpose: "initialize", TargetRef: "refs/heads/group/" + group, Commit: f.base, GroupID: group, Decision: "local group test"}
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, opts)))
	// The group branch is checked out, exercising the same safe advancement path.
	groupDir := filepath.Join(f.root, "group")
	deliveryGit(t, f.second, "worktree", "add", groupDir, "group/"+group)
	secondWorktree := filepath.Join(f.root, "second-member")
	deliveryGit(t, f.first, "worktree", "add", "-b", "task/local-second", secondWorktree, f.commit)
	for i := range owners {
		owners[i].Worktree = []string{f.first, secondWorktree}[i]
		testassert.NoErr(t, f.a.SaveCredential(owners[i]))
		testassert.NoErr(t, testassert.ErrOf(f.a.MoveTask(t.Context(), ids[i], api.Move{State: "review", DeliveryCommit: f.commit})))
	}

	opts.OperationID, opts.Purpose, opts.Commit, opts.Contributors = "local-assemble", "assemble", f.commit, ids
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, opts)))
	// Use the coordinator's authority to close the two-member fixture plan.
	plan := board.ReviewPlan{Schema: 1, PlanID: "local-group-plan", Sealed: true, Author: "coordinator", Basis: "local transport fixture", CWD: "project:" + f.a.Info.ID, ReportLanguage: "en", TaskIDs: ids, Batches: []board.ReviewPlanBatch{{BatchID: "local-group-batch", TaskIDs: ids, Base: f.base, TargetCommit: f.commit, Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}}}}
	proof, err := f.a.ReviewAuthority(t.Context(), "review-plan", plan, ids)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.ReviewPlan(t.Context(), "", plan, proof)))
	raw, err := f.a.Project.ReviewBatchView(t.Context(), "local-group-batch")
	testassert.NoErr(t, err)
	view := testkit.UnmarshalJSON[board.ReviewBatchView](t, raw)
	request := board.ReviewCloseRequest{BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, request)
	testassert.NoErr(t, err)
	body := map[string]any{"request": request, "evidence": board.ReviewGitEvidence{CWD: plan.CWD, Head: f.commit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}}
	proof, err = f.a.ReviewAuthority(t.Context(), "review-close:local-group-batch", body, ids)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.ReviewClose(t.Context(), "", body, proof)))
	opts.OperationID, opts.Purpose, opts.TargetRef, opts.Contributors = "local-group-deliver", "deliver", "refs/heads/v2", nil
	result, err := f.a.Integrate(t.Context(), f.first, opts)
	testassert.NoErr(t, err)
	testassert.Eq(t, result.ObservedTarget, f.commit, result.ObservedTarget)
	f.second = secondWorktree
	f.completeGroupMembers(ids, owners)
	report := f.a.CleanGroupEvidence(t.Context(), group, f.first)
	testassert.False(t, report.Err != nil || len(report.Kept) > 0, "cleanup %+v", report)
}

type integrationChildInput struct {
	Server, Home, Client, Dir, Result string
	Info                              api.Project
	Options                           remote.IntegrationOptions
}

func TestIntegrationChildHelper(t *testing.T) {
	path := os.Getenv("KANDER_TEST_INTEGRATION_CHILD")
	if path == "" {
		return
	}
	data := []byte(testkit.ReadFile(t, path))
	input := testkit.UnmarshalJSON[integrationChildInput](t, data)
	cl, err := client.New(input.Server, input.Client)
	testassert.NoErr(t, err)
	cl.Retries = 0
	session := &remote.Session{Client: cl, Project: cl.Project(input.Info.ID), Info: input.Info, ServerURL: input.Server, Home: input.Home, WorkerStarter: func(string) error { return nil }}
	value, err := session.Integrate(t.Context(), input.Dir, input.Options)
	testassert.NoErr(t, err)
	data, err = json.Marshal(value)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(input.Result, data, 0600))
}
func TestIntegrationNewProcessRotatesOwnedTargetBeforeResuming(t *testing.T) {
	f := newIntegrationFixture(t)
	var hidden atomic.Bool
	hidden.Store(true)
	f.intercept = integrationDropAction(t, "pushing", &hidden)
	input := integrationChildInput{Server: f.a.ServerURL, Home: f.a.Home, Client: f.a.Client.ClientID(), Info: f.a.Info, Dir: f.first, Options: f.options("new-process-recovery"), Result: filepath.Join(f.root, "child-result.json")}
	data, err := json.Marshal(input)
	testassert.NoErr(t, err)
	file := filepath.Join(f.root, "child-input.json")
	testassert.NoErr(t, os.WriteFile(file, data, 0600))
	run := func() ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestIntegrationChildHelper$", "-test.count=1")
		cmd.Env = append(os.Environ(), "KANDER_TEST_INTEGRATION_CHILD="+file)
		return cmd.CombinedOutput()
	}
	output, err := run()
	testassert.False(t, err == nil, "first process should see hidden response: %s", output)
	before, err := f.b.Project.Integration(t.Context(), api.IntegrationID(input.Options.TargetRef))
	testassert.False(t, err != nil || before.Phase != "pushing", "durable first intent: %+v %v", before, err)
	got := deliveryGit(t, f.second, "ls-remote", "--refs", "origin", "refs/heads/v2")
	testassert.True(t, strings.HasPrefix(got, f.base+"\t"), "uncertain intent already changed target")
	hidden.Store(false)
	if output, err := run(); err != nil {
		t.Fatalf("successor process: %s %v", output, err)
	}
	data, err = os.ReadFile(input.Result)
	testassert.NoErr(t, err)
	result := testkit.UnmarshalJSON[api.Integration](t, data)
	testassert.False(t, result.Phase != "integrated" || result.Generation != before.Generation+1 || result.Request.ActorExecutionID != before.Request.ActorExecutionID, "new process borrowed a target execution: %+v", result)
	old, err := f.b.Project.IntegrationExecution(t.Context(), before.ID, before.Request.ExecutionID)
	testassert.False(t, err != nil || old.Phase != "uncertain" || old.Status != api.ClaimReleased, "old push authority was not audited and released: %+v %v", old, err)
}
