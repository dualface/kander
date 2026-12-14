package remote_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func commitFile(t *testing.T, dir, name, content, message string) string {
	t.Helper()
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0600))
	deliveryGit(t, dir, "add", name)
	deliveryGit(t, dir, "commit", "-m", message)
	return deliveryGit(t, dir, "rev-parse", "HEAD")
}

func (f *integrationFixture) targetHead() string {
	f.t.Helper()
	got := deliveryGit(f.t, f.first, "ls-remote", "--refs", "origin", "refs/heads/v2")
	return strings.Fields(got)[0]
}

// advanceTarget lands foreign work on v2 from the second clone, outside kander.
func (f *integrationFixture) advanceTarget(name string) string {
	f.t.Helper()
	deliveryGit(f.t, f.second, "fetch", "-q", "origin")
	deliveryGit(f.t, f.second, "checkout", "-q", "-B", "advance", "origin/v2")
	commit := commitFile(f.t, f.second, name, "foreign "+name+"\n", "Foreign "+name)
	deliveryGit(f.t, f.second, "push", "origin", "HEAD:refs/heads/v2")
	return commit
}

// publishLatestDelivery replaces the member's newest delivery after review.
func (f *integrationFixture) publishLatestDelivery(commit string) {
	f.t.Helper()
	testassert.NoErr(f.t, testassert.ErrOf(f.a.PublishCommit(f.t.Context(), f.first, f.task.TaskID, commit, f.credential)))
}

func (f *integrationFixture) complete(result api.Integration) {
	f.t.Helper()
	testassert.NoErr(f.t, f.b.VerifyIntegration(f.t.Context(), f.second, result), "receipt verification")
	f.credential.Worktree = f.first
	testassert.NoErr(f.t, f.a.SaveCredential(f.credential))
	current, err := f.a.Project.Show(f.t.Context(), f.task.TaskID)
	testassert.NoErr(f.t, err)
	testassert.NoErr(f.t, testassert.ErrOf(f.a.Project.PutDocument(f.t.Context(), "", f.task.TaskID, api.Document{Path: "report.md", Text: "Completed through a contained integration.", ExpectedRevision: current.Revision}, f.credential.Claim())))
	done, err := f.a.MoveTask(f.t.Context(), f.task.TaskID, api.Move{State: "done", Result: "completed"})
	testassert.False(f.t, err != nil || done.State != "done", "completion: %+v %v", done, err)
}

func TestIntegrationAcceptsReviewedCommitContainedInTheTarget(t *testing.T) {
	f := newIntegrationFixture(t)
	f.advanceTarget("other.txt")
	// The executor merges the reviewed commit into the target and publishes the
	// merge directly. Its latest delivery then descends from the reviewed one.
	deliveryGit(t, f.first, "fetch", "-q", "origin")
	deliveryGit(t, f.first, "merge", "--no-edit", "origin/v2")
	merged := deliveryGit(t, f.first, "rev-parse", "HEAD")
	deliveryGit(t, f.first, "push", "origin", "HEAD:refs/heads/v2")
	f.publishLatestDelivery(merged)
	before := f.targetHead()
	result, err := f.a.Integrate(t.Context(), f.first, f.options("contained-descendant"))
	testassert.NoErr(t, err)
	request := result.Request
	testassert.False(t, request.Containment != api.IntegrationContained || !request.AlreadyContained || request.Commit != f.commit || result.ObservedTarget != merged || result.SourceRef != api.IntegrationSourceRef(f.a.Info.ID, request.ExecutionID, f.commit), "receipt: %+v", result)
	testassert.False(t, request.ViaCommit != "" || request.Replay != nil, "contained receipt carries other containment: %+v", request)
	testassert.Eq(t, f.targetHead(), before, "a contained integration moved the target")
	f.complete(result)
}

func TestIntegrationContainedRejectsADeliveryOutsideBothSides(t *testing.T) {
	f := newIntegrationFixture(t)
	deliveryGit(t, f.first, "push", "origin", f.commit+":refs/heads/v2")
	deliveryGit(t, f.first, "checkout", "-q", "-b", "stray", f.base)
	stray := commitFile(t, f.first, "stray.txt", "unreviewed\n", "Unreviewed delivery")
	f.publishLatestDelivery(stray)
	before := f.targetHead()
	testassert.ErrContains(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, f.options("stray-delivery"))), "latest delivery", "a delivery outside the target and the reviewed commit passed")
	testassert.Eq(t, f.targetHead(), before, "rejected integration moved the target")
	_, err := f.a.Project.Integration(t.Context(), api.IntegrationID("refs/heads/v2"))
	testassert.True(t, api.IsCode(err, api.CodeNotFound), "rejected integration claimed the target: %v", err)
}

func TestIntegrationViaCarrierFastForwardsTheDivergedTarget(t *testing.T) {
	f := newIntegrationFixture(t)
	foreign := f.advanceTarget("other.txt")
	deliveryGit(t, f.first, "fetch", "-q", "origin")
	deliveryGit(t, f.first, "merge", "--no-edit", "origin/v2")
	carrier := deliveryGit(t, f.first, "rev-parse", "HEAD")
	deliveryGit(t, f.first, "push", "origin", carrier+":refs/heads/carrier")
	testassert.Eq(t, f.targetHead(), foreign, "preparing a carrier moved the target")
	options := f.options("diverged-with-via")
	options.ViaCommit = carrier
	result, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.NoErr(t, err)
	request := result.Request
	testassert.False(t, request.Containment != api.IntegrationVia || request.ViaCommit != carrier || request.AlreadyContained || request.ViaAutoMerge || request.ViaSource != "" || request.Commit != f.commit || result.ObservedTarget != carrier, "receipt: %+v", result)
	testassert.Eq(t, f.targetHead(), carrier, "target is")
	f.complete(result)
}

func TestIntegrationViaEqualToTheTargetPushesNothing(t *testing.T) {
	f := newIntegrationFixture(t)
	f.advanceTarget("other.txt")
	deliveryGit(t, f.first, "fetch", "-q", "origin")
	deliveryGit(t, f.first, "merge", "--no-edit", "origin/v2")
	carrier := deliveryGit(t, f.first, "rev-parse", "HEAD")
	deliveryGit(t, f.first, "push", "origin", "HEAD:refs/heads/v2")
	options := f.options("via-is-target")
	options.ViaCommit = carrier
	result, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.NoErr(t, err)
	testassert.False(t, result.Request.Containment != api.IntegrationVia || !result.Request.AlreadyContained || result.ObservedTarget != carrier || f.targetHead() != carrier, "receipt: %+v", result)
	f.complete(result)
}

func TestIntegrationViaMustDescendFromTheReviewedCommitAndBeOnTheRemote(t *testing.T) {
	f := newIntegrationFixture(t)
	foreign := f.advanceTarget("other.txt")
	deliveryGit(t, f.first, "fetch", "-q", "origin")
	deliveryGit(t, f.first, "checkout", "-q", "-b", "side", "origin/v2")
	targetOnly := commitFile(t, f.first, "target-only.txt", "target only\n", "Only the target side")
	deliveryGit(t, f.first, "push", "origin", targetOnly+":refs/heads/target-only")
	deliveryGit(t, f.first, "checkout", "-q", "-b", "merge-side", f.commit)
	deliveryGit(t, f.first, "merge", "--no-edit", "origin/v2")
	unpushed := deliveryGit(t, f.first, "rev-parse", "HEAD")
	for name, via := range map[string]string{"not on the common remote": unpushed, "not below the reviewed commit": targetOnly} {
		options := f.options("bad-via-" + strings.ReplaceAll(name, " ", "-"))
		options.ViaCommit = via
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatalf("%s: carrier accepted", name)
		} else if name == "not on the common remote" && !strings.Contains(err.Error(), "Push it to the common remote") {
			t.Fatalf("%s: unhelpful error: %v", name, err)
		}
		testassert.Eq(t, f.targetHead(), foreign, "%s: rejected integration moved the target", name)
	}
	if _, err := f.a.Project.Integration(t.Context(), api.IntegrationID("refs/heads/v2")); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("rejected carrier claimed the target: %v", err)
	}
	invalid := f.options("via-not-a-sha")
	invalid.ViaCommit = "carrier"
	testassert.Err(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, invalid)), "a via value that is not a full SHA was accepted")
	group := f.options("via-for-initialize")
	group.Purpose, group.TaskID, group.GroupID, group.ViaCommit = "initialize", "", "20261117-via-group", f.commit
	group.TargetRef = "refs/heads/group/20261117-via-group"
	testassert.Err(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, group)), "a via commit outside delivery was accepted")
}

func TestIntegrationReceiptWithoutContainmentStillVerifies(t *testing.T) {
	f := newIntegrationFixture(t)
	deliveryGit(t, f.first, "push", "origin", f.commit+":refs/heads/v2")
	result, err := f.a.Integrate(t.Context(), f.first, f.options("historical-receipt"))
	testassert.NoErr(t, err)
	// A receipt written before the containment fields has only the contained
	// flag; it reads as a contained integration.
	result.Request.Containment = ""
	testassert.Eq(t, result.Request.EffectiveContainment(), api.IntegrationContained, "historical reading")
	testassert.NoErr(t, f.b.VerifyIntegration(t.Context(), f.second, result))
}

func TestPatchNormalizationIgnoresOnlyIndexLinesAndHunkOffsets(t *testing.T) {
	first := "diff --git a/f b/f\nindex 1111111111111111111111111111111111111111..2222222222222222222222222222222222222222 100644\n--- a/f\n+++ b/f\n@@ -3,2 +3,3 @@\n a\n+b\n c\n"
	second := "diff --git a/f b/f\nindex 3333333333333333333333333333333333333333..4444444444444444444444444444444444444444 100644\n--- a/f\n+++ b/f\n@@ -40,2 +41,3 @@\n a\n+b\n c\n"
	testassert.Eq(t, remote.NormalizePatch(first), remote.NormalizePatch(second), "index lines or hunk offsets changed the comparison")
	changed := strings.Replace(second, "+b", "+B", 1)
	testassert.NotEq(t, remote.NormalizePatch(first), remote.NormalizePatch(changed), "a changed line compared equal")
	spaced := strings.Replace(second, " c\n", " c \n", 1)
	testassert.NotEq(t, remote.NormalizePatch(first), remote.NormalizePatch(spaced), "a whitespace change compared equal")
	mode := strings.Replace(second, "--- a/f", "old mode 100644\nnew mode 100755\n--- a/f", 1)
	testassert.NotEq(t, remote.NormalizePatch(first), remote.NormalizePatch(mode), "a mode change compared equal")
}

func TestIntegrationInputAcceptsViaCommitAndStillRejectsUnknownFields(t *testing.T) {
	via := strings.Repeat("e", 40)
	input := `{"operation_id":"op","purpose":"deliver","target_ref":"refs/heads/v2","commit":"` + strings.Repeat("c", 40) + `","task_id":"20261117-via-task","via_commit":"` + via + `","decision":"d"}`
	var options remote.IntegrationOptions
	err := board.DecodeReviewJSON([]byte(input), &options)
	testassert.False(t, err != nil || options.ViaCommit != via, "via_commit input: %+v %v", options, err)
	testassert.Err(t, board.DecodeReviewJSON([]byte(strings.Replace(input, `"via_commit"`, `"via"`, 1)), &options), "a misspelled field was accepted")
}

func TestIntegrationContainedBySeveralCommitsNeedsNoSecondMemberEdge(t *testing.T) {
	f := newIntegrationFixture(t)
	// The delivery is the reviewed commit itself and the target is ahead of it.
	deliveryGit(t, f.first, "push", "origin", f.commit+":refs/heads/v2")
	ahead := f.advanceTarget("ahead.txt")
	result, err := f.a.Integrate(t.Context(), f.first, f.options("contained-ahead"))
	testassert.NoErr(t, err)
	testassert.False(t, result.Request.Containment != api.IntegrationContained || result.ObservedTarget != ahead || f.targetHead() != ahead, "receipt: %+v", result)
	testassert.Eq(t, len(result.Request.Edges), 1, "a delivery equal to the reviewed commit needs no extra edge")
	f.complete(result)
}

func TestIntegrationViaMayBeBelowARemoteTip(t *testing.T) {
	f := newIntegrationFixture(t)
	f.advanceTarget("other.txt")
	deliveryGit(t, f.first, "fetch", "-q", "origin")
	deliveryGit(t, f.first, "merge", "--no-edit", "origin/v2")
	carrier := deliveryGit(t, f.first, "rev-parse", "HEAD")
	commitFile(t, f.first, "after-carrier.txt", "later work\n", "Work after the carrier")
	deliveryGit(t, f.first, "push", "origin", "HEAD:refs/heads/carrier-branch")
	deliveryGit(t, f.first, "reset", "-q", "--hard", carrier)
	options := f.options("via-below-tip")
	options.ViaCommit = carrier
	result, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.False(t, err != nil || result.ObservedTarget != carrier, "a carrier below a remote tip was refused: %+v %v", result, err)
}

// The first two members are held by host-a and host-b. The third is held by
// host-a. Contributors publish the fixture commit from their own clones.
type redeliverGroup struct {
	f       *integrationFixture
	group   string
	ids     []string
	owners  []remote.Credential
	options remote.IntegrationOptions
}

func newRedeliverGroup(t *testing.T, group string) *redeliverGroup {
	t.Helper()
	g := newClaimedDeliveryGroup(t, group)
	g.reviewContributors(t, len(g.ids))
	return g
}

func newClaimedDeliveryGroup(t *testing.T, group string) *redeliverGroup {
	t.Helper()
	f := newIntegrationGitFixture(t)
	g := &redeliverGroup{f: f, group: group}
	g.ids, g.owners = integrationGroupCardsOf(t, f, group, []*remote.Session{f.a, f.b, f.a})
	testassert.NoErr(t, testassert.ErrOf(f.a.AcquireCoordinator(t.Context(), board.CoordinatorClaim{GroupID: group, Owner: "coordinator", Token: "redeliver-session", Basis: "explicitly coordinate the complete group", Members: g.ids}, "explicit group coordination")))
	g.options = remote.IntegrationOptions{OperationID: "deliver-redeliver-group", Purpose: "deliver", TargetRef: "refs/heads/v2", Commit: f.commit, GroupID: group, Decision: "integrate the reviewed group into v2"}
	return g
}

func (g *redeliverGroup) reviewContributors(t *testing.T, count int) {
	t.Helper()
	f := g.f
	ids := g.ids[:count]
	// host-b publishes the same commit from its own clone.
	deliveryGit(t, f.first, "push", "origin", f.commit+":refs/heads/redeliver-carrier")
	deliveryGit(t, f.second, "fetch", "-q", "origin", "refs/heads/redeliver-carrier")
	for i, id := range ids {
		session, dir := g.session(i), g.dir(i)
		testassert.NoErr(t, testassert.ErrOf(session.PublishCommit(t.Context(), dir, id, f.commit, g.owners[i])))
		testassert.NoErr(t, testassert.ErrOf(session.Project.Move(t.Context(), "", id, api.Move{State: "review", DeliveryCommit: f.commit}, g.owners[i].Claim())))
	}
	integrationJointClose(t, f, ids, f.commit)

}

func (g *redeliverGroup) session(i int) *remote.Session {
	return []*remote.Session{g.f.a, g.f.b, g.f.a}[i]
}
func (g *redeliverGroup) dir(i int) string { return []string{g.f.first, g.f.second, g.f.first}[i] }

func (g *redeliverGroup) prepareCompletion(t *testing.T, i int) {
	t.Helper()
	session, id := g.session(i), g.ids[i]
	g.owners[i].Worktree = g.dir(i)
	testassert.NoErr(t, session.SaveCredential(g.owners[i]))
	current, err := session.Project.Show(t.Context(), id)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(session.Project.PutDocument(t.Context(), "", id, api.Document{Path: "report.md", Text: "Completed through a group integration.", ExpectedRevision: current.Revision}, g.owners[i].Claim())))
}

// complete moves member i to done on its current receipt.
func (g *redeliverGroup) complete(t *testing.T, i int) {
	t.Helper()
	g.prepareCompletion(t, i)
	g.moveDone(t, i)
}

func (g *redeliverGroup) moveDone(t *testing.T, i int) api.Task {
	t.Helper()
	id := g.ids[i]
	done, err := g.session(i).MoveTask(t.Context(), id, api.Move{State: "done", Result: "completed"})
	testassert.False(t, err != nil || done.State != "done", "completion of %s: %+v %v", id, done, err)
	return done
}

// takeOver releases member i and hands it to a new execution on host-b; the
// returned credential belongs to the next generation.
func (g *redeliverGroup) takeOver(t *testing.T, i int) remote.Credential {
	t.Helper()
	session, id, own := g.session(i), g.ids[i], *g.owners[i].Claim()
	testassert.NoErr(t, testassert.ErrOf(session.Project.ObserveAgent(t.Context(), "", id, api.AgentObservation{Status: "stopped", Reason: "explicit fixture exit"}, own)))
	state, err := session.Project.ExecutionState(t.Context(), id, own)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(session.Project.Execution(t.Context(), "", id, api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Decision: "the holder releases for an explicit takeover", Presence: &api.AgentObservation{Status: "stopped"}}, own)))
	successor, err := g.f.b.Project.Takeover(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "redeliver-successor", Owner: "codex", Decision: "explicit takeover after the group integration", ExpectedGeneration: g.owners[i].Generation})
	testassert.NoErr(t, err)
	next := remote.Credential{ServerURL: g.f.b.ServerURL, ClientID: "host-b", ProjectID: g.f.b.Info.ID, TaskID: id, ExecutionID: successor.Claim.ExecutionID, Generation: successor.Claim.Generation, Token: successor.Token, Worktree: g.f.second}
	testassert.NoErr(t, g.f.b.SaveCredential(next))
	testassert.NoErr(t, testassert.ErrOf(g.f.b.Project.Execution(t.Context(), "", id, api.ExecutionUpdate{Action: api.ExecutionConfirm}, *next.Claim())))
	return next
}

// redeliver republishes the same commit for the new generation through an
// ID/epoch-bound sync round, the way a member in review/ delivers again.
func (g *redeliverGroup) redeliver(t *testing.T, id string, next remote.Credential) {
	t.Helper()
	ctx, p, proof := t.Context(), g.f.b.Project, *next.Claim()
	card, err := p.Show(ctx, id)
	testassert.NoErr(t, err)
	input := board.DispatchInput{ID: "redeliver-sync", TaskID: id, Kind: "sync", Message: "Publish the delivery of the new generation", Base: g.f.commit}
	prepared, err := p.DispatchAction(ctx, "", id, "prepare", api.DispatchCommand{Input: &input, CardRevision: card.Revision}, proof)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "", id, api.Move{State: "working", Authorization: prepared.Authorization}, &proof)))
	testassert.NoErr(t, testassert.ErrOf(g.f.b.PublishCommit(ctx, g.f.second, id, g.f.commit, next)))
	testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "", id, api.Move{State: "review", DeliveryCommit: g.f.commit, Authorization: prepared.Authorization}, &proof)))
}

// A member taken over after the first group integration, while its siblings
// are already done, integrates again for its new generation: done members stay
// in the topology without contributing, the target already contains the
// commit, and the new receipt completes the wrap-up.
func TestIntegrationGroupReintegratesATakenOverMemberAfterSiblingsAreDone(t *testing.T) {
	g := newRedeliverGroup(t, "20261125-redeliver-group")
	f, ids, ctx := g.f, g.ids, t.Context()
	first, err := f.a.Integrate(ctx, f.first, g.options)
	testassert.False(t, err != nil || first.Phase != "integrated" || f.targetHead() != f.commit, "first group integration: %+v %v", first, err)
	g.complete(t, 0)
	g.complete(t, 1)
	next := g.takeOver(t, 2)
	testassert.Eq(t, next.Generation, 2, "successor generation")
	g.redeliver(t, ids[2], next)

	g.options.OperationID = "redeliver-taken-over-member"
	second, err := f.a.Integrate(ctx, f.first, g.options)
	testassert.False(t, err != nil || second.Phase != "integrated", "re-integration: %+v %v", second, err)
	if second.Request.EffectiveContainment() != api.IntegrationContained || second.ObservedTarget != f.commit || f.targetHead() != f.commit {
		t.Fatalf("re-integration moved the target or did not record containment: %+v (target %s)", second.Request, f.targetHead())
	}
	testassert.Eq(t, len(second.Request.Members), 3, "members")
	for _, member := range second.Request.Members {
		testassert.Eq(t, member.DeliveryCommit != "", (member.TaskID == ids[2]), "contributors: %+v", second.Request.Members)
		testassert.False(t, member.TaskID == ids[2] && member.Generation != 2, "taken-over member generation: %+v", member)
	}

	g.finishRedelivery(t, ids[2], next, second)
	for _, id := range ids[:2] {
		value, err := f.b.Project.TaskIntegration(ctx, id)
		testassert.False(t, err != nil || value.Request.ExecutionID != first.Request.ExecutionID, "receipt of done member %s changed: %+v %v", id, value.Request, err)
	}
}

// finishRedelivery wraps the sync delivery up under its new generation.
func (g *redeliverGroup) finishRedelivery(t *testing.T, id string, next remote.Credential, second api.Integration) api.Task {
	t.Helper()
	f, ctx := g.f, t.Context()
	proof := *next.Claim()
	card, err := f.b.Project.Show(ctx, id)
	testassert.NoErr(t, err)
	wrap := board.DispatchIntegration{IntegrationID: second.ID, IntegrationExecution: second.Request.ExecutionID, IntegrationGeneration: second.Generation, DispatchID: "redeliver-wrap-up", TaskID: id, CWD: "project:" + f.a.Info.ID, SourceCommit: f.commit, ReviewTarget: f.commit, ReviewBase: f.base, TargetCommit: second.ObservedTarget, TargetRef: second.Request.TargetRef, Author: "coordinator", Basis: "receipt of the new generation", VerifiedAt: time.Now().UTC()}
	input := board.DispatchInput{ID: wrap.DispatchID, TaskID: id, Kind: "wrap-up", Message: "Record completion and clean the execution workspace", Base: f.commit, Evidence: board.DispatchEvidence{WrapUp: &board.DispatchWrapUpBinding{Artifact: board.ArtifactReference{TaskID: id, Path: "dispatches/" + wrap.DispatchID + "/integration.json"}, Git: wrap}}}
	prepared, err := f.b.Project.DispatchAction(ctx, "", id, "prepare", api.DispatchCommand{Input: &input, CardRevision: card.Revision}, proof)
	testassert.NoErr(t, err, "wrap-up on the new receipt")
	accepted, err := f.b.Project.Move(ctx, "", id, api.Move{State: "working", Authorization: prepared.Authorization}, &proof)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(f.b.Project.PutDocument(ctx, "", id, api.Document{Path: "report.md", Text: "Completed by the new generation.", ExpectedRevision: accepted.Revision, Authorization: prepared.Authorization}, &proof)))
	done, err := f.b.MoveTask(ctx, id, api.Move{State: "done", Result: "completed", Authorization: prepared.Authorization, DeliveryCommit: second.Request.Commit})
	testassert.False(t, err != nil || done.State != "done", "completion of the taken-over member: %+v %v", done, err)
	return done
}

// A done member still needs its closed review target to equal the commit
// the group delivers; the service names the member and both commits.
func TestIntegrationGroupRefusesADoneMemberWithAnotherClosedTarget(t *testing.T) {
	g := newRedeliverGroup(t, "20261125-done-target-group")
	f, ctx := g.f, t.Context()
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(ctx, f.first, g.options)))
	g.complete(t, 0)
	before := f.targetHead()
	other := commitFile(t, f.first, "later.txt", "later\n", "Later work")
	g.options.OperationID, g.options.Commit = "deliver-other-commit", other
	_, err := f.a.Integrate(ctx, f.first, g.options)
	testassert.Err(t, err, "a done member with another closed target was integrated")
	for _, want := range []string{g.ids[0], f.commit, other} {
		testassert.Contains(t, err.Error(), want, "the refusal omits")
	}
	testassert.Eq(t, f.targetHead(), before, "the refused integration moved the target from")
}

// When every member that is not excluded is done, the client refuses before
// it asks for the target lease.
func TestIntegrationGroupWithoutContributorIsRefusedBeforeTheLease(t *testing.T) {
	g := newRedeliverGroup(t, "20261125-no-contributor-group")
	f, ctx := g.f, t.Context()
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(ctx, f.first, g.options)))
	for i := range g.ids {
		g.complete(t, i)
	}
	before := f.targetHead()
	claims := 0
	f.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
		if r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/integrations/") && strings.HasSuffix(r.URL.Path, "/claim") {
			claims++
		}
		return false
	}
	g.options.OperationID = "deliver-without-contributor"
	_, err := f.a.Integrate(ctx, f.first, g.options)
	testassert.False(t, err == nil || err.Error() != config.Text("remote.integration_no_contributor", g.group), "refusal: %v", err)
	testassert.Eq(t, claims, 0, "the client asked the service")
	testassert.Eq(t, f.targetHead(), before, "the refused integration moved the target from")
}

// A working/ member of a group delivery is still refused by name and state.
func TestIntegrationGroupDeliverRefusesAWorkingMember(t *testing.T) {
	f := newIntegrationGitFixture(t)
	group := "20261125-working-member-group"
	ids, owners := integrationGroupCards(t, f, group)
	testassert.NoErr(t, testassert.ErrOf(f.a.AcquireCoordinator(t.Context(), board.CoordinatorClaim{GroupID: group, Owner: "coordinator", Token: "working-member-session", Basis: "explicitly coordinate the complete group", Members: ids}, "explicit group coordination")))
	testassert.NoErr(t, testassert.ErrOf(f.a.PublishCommit(t.Context(), f.first, ids[0], f.commit, owners[0])))
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.Move(t.Context(), "", ids[0], api.Move{State: "review", DeliveryCommit: f.commit}, owners[0].Claim())))
	before := f.targetHead()
	options := remote.IntegrationOptions{OperationID: "deliver-with-working-member", Purpose: "deliver", TargetRef: "refs/heads/v2", Commit: f.commit, GroupID: group, Decision: "integrate the group"}
	_, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.False(t, err == nil || err.Error() != config.Text("remote.integration_delivery_required", ids[1], "working", f.commit), "refusal: %v", err)
	testassert.Eq(t, f.targetHead(), before, "the refused integration moved the target from")
}

// A group member named by task ID is not a standalone delivery.
func TestIntegrationStandaloneDeliverOfAGroupMemberIsRefused(t *testing.T) {
	g := newRedeliverGroup(t, "20261125-standalone-member-group")
	options := g.options
	options.OperationID, options.GroupID, options.TaskID = "deliver-member-alone", "", g.ids[0]
	_, err := g.f.a.Integrate(t.Context(), g.f.first, options)
	testassert.False(t, err == nil || err.Error() != config.Text("remote.integration_members_changed"), "refusal: %v", err)
}

// A done standalone card still needs a current delivery: the client does not
// apply the group relaxation to it.
func TestIntegrationStandaloneDeliverOfADoneCardIsStillRefused(t *testing.T) {
	f := newIntegrationFixture(t)
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, f.options("done-standalone-first"))))
	f.credential.Worktree = f.first
	testassert.NoErr(t, f.a.SaveCredential(f.credential))
	current, err := f.a.Project.Show(t.Context(), f.task.TaskID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.PutDocument(t.Context(), "", f.task.TaskID, api.Document{Path: "report.md", Text: "Completed.", ExpectedRevision: current.Revision}, f.credential.Claim())))
	testassert.NoErr(t, testassert.ErrOf(f.a.MoveTask(t.Context(), f.task.TaskID, api.Move{State: "done", Result: "completed"})))
	if _, err := f.a.Integrate(t.Context(), f.first, f.options("done-standalone-again")); err == nil || err.Error() != config.Text("remote.integration_delivery_required", f.task.TaskID, "done", f.commit) {
		t.Fatalf("client refusal: %v", err)
	}
}

// Requests that bypass the client: a done member that names a delivery is not
// a contributor, and a group delivery without any contributor is refused.
func TestIntegrationServiceRefusesForgedGroupDeliveries(t *testing.T) {
	g := newRedeliverGroup(t, "20261125-forged-group")
	f, ctx := g.f, t.Context()
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(ctx, f.first, g.options)))
	for i := range g.ids {
		g.complete(t, i)
	}
	coordinator, found, err := f.a.CoordinatorCredential(g.group)
	testassert.False(t, err != nil || !found, "coordinator credential: %v %v", found, err)
	var members []api.IntegrationMember
	for _, id := range g.ids {
		card, err := f.a.Project.Show(ctx, id)
		testassert.NoErr(t, err)
		members = append(members, api.IntegrationMember{TaskID: id, Revision: card.Revision, Generation: card.Claim.Generation})
	}
	request := forgedDeliver(t, f, g.group, members)
	request.ActorExecutionID = coordinator.ExecutionID
	if _, err := f.a.Project.ClaimIntegration(ctx, "", request, *coordinator.Claim()); !api.IsCode(err, api.CodeEvidenceIncomplete) || !strings.Contains(err.Error(), "integration needs at least one delivered member") {
		t.Fatalf("no contributor: %v", err)
	}
	request = forgedDeliver(t, f, g.group, members)
	request.ActorExecutionID = coordinator.ExecutionID
	request.Members[0].DeliveryCommit = f.commit
	if _, err := f.a.Project.ClaimIntegration(ctx, "", request, *coordinator.Claim()); !api.IsCode(err, api.CodeLeaseInvalid) || !strings.Contains(err.Error(), "contributor must have an active review execution") {
		t.Fatalf("done contributor: %v", err)
	}
}

// forgedDeliver builds a deliver request for the target that already holds
// the fixture commit, as a client that skips its own checks would send it.
func forgedDeliver(t *testing.T, f *integrationFixture, group string, members []api.IntegrationMember) api.IntegrationRequest {
	t.Helper()
	target := "refs/heads/v2"
	observation, err := f.a.Project.IntegrationObservation(t.Context(), api.IntegrationID(target))
	testassert.NoErr(t, err)
	request := api.IntegrationRequest{Purpose: "deliver", TargetRef: target, BaseCommit: f.commit, ExpectedTarget: f.commit, Commit: f.commit, GroupID: group, ExecutionID: client.NewKey(), Decision: "forged request fixture", Members: members, ObservationTicket: observation.Ticket, AlreadyContained: true, Edges: []api.IntegrationEdge{{Ancestor: f.commit, Descendant: f.commit}}}
	if observation.Integration != nil {
		request.ExpectedRevision, request.ExpectedGeneration = observation.Integration.Revision, observation.Integration.Generation
	}
	return request
}

// An excluded member, a done member and a member in review/ with its current
// delivery: only the member in review/ contributes to the group delivery.
func TestIntegrationGroupDeliverWithExcludedAndDoneMembers(t *testing.T) {
	g := newRedeliverGroup(t, "20261125-excluded-done-group")
	f, ids, ctx := g.f, g.ids, t.Context()
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.Move(ctx, "", ids[0], api.Move{State: "archived", Result: "cancelled", Reason: "the user withdrew this member", Decision: "user decision fixture"}, g.owners[0].Claim())))
	first, err := f.a.Integrate(ctx, f.first, g.options)
	testassert.NoErr(t, err)
	g.complete(t, 1)
	g.options.OperationID = "deliver-excluded-done-group"
	second, err := f.a.Integrate(ctx, f.first, g.options)
	testassert.False(t, err != nil || second.Phase != "integrated" || f.targetHead() != f.commit, "delivery with excluded and done members: %+v %v", second, err)
	for _, member := range second.Request.Members {
		testassert.Eq(t, member.DeliveryCommit != "", (member.TaskID == ids[2]), "contributors: %+v", second.Request.Members)
	}
	value, err := f.b.Project.TaskIntegration(ctx, ids[1])
	testassert.False(t, err != nil || value.Request.ExecutionID != first.Request.ExecutionID, "receipt of the done member changed: %+v %v", value.Request, err)
}

func TestIntegrationGroupRedeliveryAfterCompletedArchive(t *testing.T) {
	g := newRedeliverGroup(t, "20261208-completed-archive-group")
	f, ctx := g.f, t.Context()
	first, err := f.a.Integrate(ctx, f.first, g.options)
	testassert.NoErr(t, err)
	g.complete(t, 0)
	id := g.ids[0]
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.Move(ctx, "", id, api.Move{State: "archived", Result: "completed", Reason: "completed work", Decision: "fixture"}, nil)))
	g.options.OperationID = "deliver-after-archive"
	next, err := f.a.Integrate(ctx, f.first, g.options)
	testassert.False(t, err != nil || next.Phase != "integrated", "redelivery after archive: %v %v", next.Phase, err)
	testassert.Eq(t, len(next.Request.Members), len(g.ids), "members")
	for _, member := range next.Request.Members {
		testassert.Eq(t, (member.DeliveryCommit != ""), (member.TaskID != id), "contribution")
	}
	receipt, err := f.a.Project.TaskIntegration(ctx, id)
	testassert.False(t, err != nil || receipt.Request.ExecutionID != first.Request.ExecutionID, "archived receipt: %s %v", receipt.Request.ExecutionID, err)
}

// movingFixture starts from a target the reviewed commit has diverged from, so
// the first attempt generates a merge, and returns the foreign target.
func movingFixture(t *testing.T) (*integrationFixture, string) {
	t.Helper()
	f := newIntegrationFixture(t)
	f.mergeIdentity()
	return f, f.advanceTarget("first.txt")
}

// moveOnce runs one foreign push at the n-th call of a kind, counted from the
// first call after `after` was seen (or from the start when after is empty).
func (f *integrationFixture) moveOnce(after, kind string, n int, name string) {
	seen, count := after == "", 0
	f.watch(func(call string) int {
		if call == after {
			seen = true
		}
		if seen && call == kind {
			count++
			if count == n {
				f.foreignPush(name)
			}
		}
		return 0
	})
}

// assertRestarted checks the common outcome of a target that moved while an
// attempt was in flight: the first attempt is retired for the move with its
// lease released and nothing of it on the target, and a second attempt merged
// the moved target.
func (f *integrationFixture) assertRestarted(operation string, pushes int, result api.Integration) {
	f.t.Helper()
	attempts := f.attempts(operation)
	testassert.False(f.t, len(attempts) != 2 || !attempts[0].Retired || attempts[0].RetiredFor != "target_moved" || !attempts[0].Request.ViaAutoMerge || attempts[0].PushAttempts != pushes, "attempts: %+v", attempts)
	abandoned, final := attempts[0].Request, f.targetHead()
	testassert.False(f.t, result.Request.ExecutionID != attempts[1].Request.ExecutionID || result.ObservedTarget != final || result.Request.ViaCommit != final, "receipt: %+v", result.Request)
	if got := f.parents(final); len(got) != 2 || got[1] != f.commit || got[0] == abandoned.ExpectedTarget {
		f.t.Fatalf("the new attempt did not merge the moved target: %v", got)
	}
	previous, err := f.b.Project.IntegrationExecution(f.t.Context(), api.IntegrationID("refs/heads/v2"), abandoned.ExecutionID)
	testassert.False(f.t, err != nil || previous.Status != api.ClaimReleased, "the abandoned attempt kept its lease: %+v %v", previous, err)
	credentials, err := remote.Credentials(f.a.Home)
	testassert.NoErr(f.t, err)
	for _, credential := range credentials {
		testassert.NotEq(f.t, credential.ExecutionID, abandoned.ExecutionID, "the abandoned attempt kept its credential")
	}
	testassert.NotContains(f.t, deliveryGit(f.t, f.first, "rev-list", final), abandoned.ViaCommit, "the abandoned merge reached the target")
}

func TestIntegrationRestartsWhenTheTargetMovesDuringPreparation(t *testing.T) {
	f, _ := movingFixture(t)
	f.moveOnce("", "observation", 1, "second.txt")
	options := f.options("moves-during-preparation")
	result, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.NoErr(t, err)
	// The preparation that saw the move never became an attempt.
	attempts := f.attempts(options.OperationID)
	testassert.False(t, len(attempts) != 1 || attempts[0].Retired || !result.Request.ViaAutoMerge || f.targetHead() != result.Request.ViaCommit, "attempts: %+v receipt: %+v", attempts, result.Request)
	testassert.Eq(t, f.privateRefs(), "", "the abandoned preparation kept its merge ref")
	got := f.parents(result.Request.ViaCommit)
	testassert.False(t, len(got) != 2 || got[1] != f.commit || deliveryGit(t, f.first, "show", result.Request.ViaCommit+":second.txt") == "", "the new attempt did not merge the moved target: %v", got)
	f.complete(result)
}

func TestIntegrationTargetThatMovedToTheReviewedCommitNeedsNoPush(t *testing.T) {
	f, _ := movingFixture(t)
	// The target is replaced by the reviewed commit itself while the attempt
	// prepares, so the next attempt finds it contained.
	moved := false
	f.watch(func(kind string) int {
		if kind == "observation" && !moved {
			moved = true
			deliveryGit(t, f.first, "push", "--force", "origin", f.commit+":refs/heads/v2")
		}
		return 0
	})
	result, err := f.a.Integrate(t.Context(), f.first, f.options("moves-to-reviewed"))
	testassert.NoErr(t, err)
	testassert.False(t, result.Request.Containment != api.IntegrationContained || !result.Request.AlreadyContained || result.Request.ViaAutoMerge || f.targetHead() != f.commit, "receipt: %+v", result.Request)
	f.complete(result)
}

func TestIntegrationRestartsWhenThePushIntentSeesAMovedTarget(t *testing.T) {
	f, _ := movingFixture(t)
	// The second observation belongs to the push intent: the target moves
	// after the attempt looked and before the intent looks again.
	f.moveOnce("", "observation", 2, "second.txt")
	options := f.options("moves-before-intent")
	result, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.NoErr(t, err)
	f.assertRestarted(options.OperationID, 0, result)
	testassert.Eq(t, f.privateRefs(), "", "private ref left behind")
	f.complete(result)
}

func TestIntegrationRestartsWhenTheTargetMovesBeforeThePush(t *testing.T) {
	f, _ := movingFixture(t)
	f.moveOnce("action:pushing", "renew", 1, "second.txt")
	options := f.options("moves-before-push")
	result, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.NoErr(t, err)
	f.assertRestarted(options.OperationID, 0, result)
	f.complete(result)
}

func TestIntegrationRestartsWhenTheLeaseRefusesThePushOfAMovedTarget(t *testing.T) {
	f, _ := movingFixture(t)
	// The renewals after the push intent are: the one before the observation,
	// then the one right before the push itself.
	f.moveOnce("action:pushing", "renew", 2, "second.txt")
	options := f.options("moves-during-push")
	result, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.NoErr(t, err)
	f.assertRestarted(options.OperationID, 1, result)
	f.complete(result)
}

func TestIntegrationRetriesTheConfirmationOfAMovedTarget(t *testing.T) {
	f := newIntegrationFixture(t)
	f.mergeIdentity()
	// A plain fast-forward: the third observation opens the confirmation and
	// the fourth is the one inside its re-observation. The target moved on past
	// the pushed commit between the two target reads and still holds it.
	f.moveOnce("", "observation", 4, "later.txt")
	options := f.options("moves-before-confirm")
	result, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.NoErr(t, err)
	final := f.targetHead()
	testassert.False(t, result.ObservedTarget != final || result.Request.Containment != api.IntegrationFastForward || final == f.commit, "receipt: %+v", result)
	attempts := f.attempts(options.OperationID)
	testassert.False(t, len(attempts) != 1 || attempts[0].Retired, "a confirmation on a moved target needs no new attempt: %+v", attempts)
	f.complete(result)
}

func TestIntegrationConfirmationRefusesATargetThatLostTheCommit(t *testing.T) {
	f := newIntegrationFixture(t)
	f.mergeIdentity()
	moved := 0
	f.watch(func(kind string) int {
		if kind == "observation" {
			moved++
			if moved == 4 {
				deliveryGit(t, f.first, "push", "--force", "origin", f.base+":refs/heads/v2")
			}
		}
		return 0
	})
	testassert.ErrContains(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, f.options("rewound-before-confirm"))), "unresolved", "a target that lost the commit must stay unresolved")
}

func TestIntegrationPushFailureWithoutAMovedTargetKeepsItsError(t *testing.T) {
	f := newIntegrationFixture(t)
	f.mergeIdentity()
	f.gitWrapper(`for a do case "$a" in *:refs/heads/v2) exit 1;; esac; done
exec "$KANDER_TEST_REAL_GIT" "$@"
`)
	options := f.options("push-refused")
	testassert.ErrContains(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, options)), "unresolved", "a refused push on a still target keeps the unresolved")
	attempts := f.attempts(options.OperationID)
	testassert.False(t, len(attempts) != 1 || attempts[0].Retired, "a push failure without a moved target must not retire the attempt: %+v", attempts)
	testassert.Eq(t, f.targetHead(), f.base, "the refused push moved the target")
}

func TestIntegrationTargetThatKeepsMovingAsksForARetryOfTheSameOperation(t *testing.T) {
	cases := map[string]string{"during preparation": "observation", "at the push intent": "intent"}
	for name, point := range cases {
		t.Run(name, func(t *testing.T) {
			f, _ := movingFixture(t)
			passes, enabled := 0, true
			f.watch(func(kind string) int {
				if !enabled || kind != "observation" {
					return 0
				}
				passes++
				// Every preparation observation is the odd one; the intent observation is the even one.
				if point == "observation" && passes%2 == 1 || point == "intent" && passes%2 == 0 {
					f.foreignPush("move-" + string(rune('a'+passes)) + ".txt")
				}
				return 0
			})
			options := f.options("keeps-moving")
			before := f.targetHead()
			testassert.ErrContains(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, options)), "operation ID", "a target that never settles must ask for a retry")
			testassert.False(t, f.targetHead() == before && point == "intent", "the foreign pushes did not land")
			for _, attempt := range f.attempts(options.OperationID) {
				testassert.False(t, !attempt.Retired || attempt.RetiredFor != "target_moved", "an attempt survived the moving target: %+v", attempt)
			}
			testassert.Eq(t, f.privateRefs(), "", "private ref left behind")
			enabled = false
			result, err := f.a.Integrate(t.Context(), f.first, options)
			testassert.NoErr(t, err, "the same operation ID must continue with a new attempt")
			f.complete(result)
		})
	}
}

func TestIntegrationOtherRetirementsKeepTheUnresolvedError(t *testing.T) {
	f := newIntegrationFixture(t)
	revision := 0
	// Every attempt finds the task changed right after it claims the target.
	f.watch(func(kind string) int {
		if kind != "integration" {
			return 0
		}
		revision++
		current, err := f.a.Project.Show(t.Context(), f.task.TaskID)
		if err != nil {
			t.Error(err)
			return 0
		}
		text := strings.Repeat("changed ", revision) + "while integrating."
		testassert.CheckNoErr(t, testassert.ErrOf(f.a.Project.PutDocument(t.Context(), "", f.task.TaskID, api.Document{Path: "report.md", Text: text, ExpectedRevision: current.Revision}, f.credential.Claim())))
		return 0
	})
	options := f.options("scope-keeps-changing")
	_, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "unresolved") || strings.Contains(err.Error(), "operation ID"), "another retirement reason keeps its error: %v", err)
	for _, attempt := range f.attempts(options.OperationID) {
		testassert.False(t, !attempt.Retired || attempt.RetiredFor != "scope_invalid", "attempt: %+v", attempt)
	}
}
