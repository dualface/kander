package remote_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// evidenceRefs lists the refs of the common remote below refs/heads/.
func (f *integrationFixture) evidenceRefs() []string {
	f.t.Helper()
	return strings.Fields(f.remoteRefs("refs/heads/"))
}

// pushRef writes commit to ref on the common remote from the first clone.
func (f *integrationFixture) pushRef(commit, ref string) {
	f.t.Helper()
	deliveryGit(f.t, f.first, "push", "-q", "origin", commit+":"+ref)
}

// completeCleaning finishes the fixture card the way kander move done does and
// returns the cleanup report.
func (f *integrationFixture) completeCleaning() remote.EvidenceCleanupReport {
	f.t.Helper()
	f.credential.Worktree = f.first
	testassert.NoErr(f.t, f.a.SaveCredential(f.credential))
	current, err := f.a.Project.Show(f.t.Context(), f.task.TaskID)
	testassert.NoErr(f.t, err)
	testassert.NoErr(f.t, testassert.ErrOf(f.a.Project.PutDocument(f.t.Context(), "", f.task.TaskID, api.Document{Path: "report.md", Text: "Completed and cleaned.", ExpectedRevision: current.Revision}, f.credential.Claim())))
	done, report, err := f.a.MoveTaskCleaningEvidence(f.t.Context(), f.task.TaskID, api.Move{State: "done", Result: "completed"})
	testassert.False(f.t, err != nil || done.State != "done", "completion: %+v %v", done, err)
	return report
}

// unrelatedRefs publishes refs a cleanup of the fixture card must keep: the
// evidence of another card and of another project, a ref below the card's
// prefix that no DeliveryRef names, the source ref of an execution of another
// card, a task branch, a group branch and the mainline branch.
func (f *integrationFixture) unrelatedRefs() []string {
	f.t.Helper()
	p, task := f.a.Info.ID, f.task.TaskID
	refs := []string{
		api.DeliveryRef(p, "20991231-other-card-task", 1, f.base),
		api.DeliveryRef("other-project", task, 1, f.base),
		"refs/heads/kander/" + p + "/" + task + "/notes",
		api.IntegrationSourceRef(p, "foreign-execution", f.base),
		"refs/heads/kander-task/" + task,
		"refs/heads/group/20991231-foreign-group",
	}
	for _, ref := range refs {
		f.pushRef(f.base, ref)
	}
	return append(refs, "refs/heads/v2")
}

// A done standalone card loses the task evidence of every generation and the
// source ref of every integration execution, including an attempt the moved
// target retired. Everything else on the remote stays.
func TestCompletionCleanupDeletesTheEvidenceOfAStandaloneCard(t *testing.T) {
	f, _ := movingFixture(t)
	ctx, p, task := t.Context(), f.a.Info.ID, f.task.TaskID
	// The baseline of the current generation, written the way PublishBaseline
	// writes it, and an earlier generation that left its own evidence.
	baseline, earlier := api.DeliveryRef(p, task, f.credential.Generation, f.base), api.DeliveryRef(p, task, 7, f.base)
	f.pushRef(f.base, baseline)
	f.pushRef(f.base, earlier)
	kept := f.unrelatedRefs()
	f.moveOnce("", "observation", 2, "second.txt")
	options := f.options("cleanup-after-rotation")
	result, err := f.a.Integrate(ctx, f.first, options)
	testassert.NoErr(t, err)
	attempts := f.attempts(options.OperationID)
	testassert.False(t, len(attempts) != 2 || !attempts[0].Retired, "attempts: %+v", attempts)
	owned := []string{earlier, baseline, api.DeliveryRef(p, task, f.credential.Generation, f.commit)}
	for _, attempt := range attempts {
		owned = append(owned, api.IntegrationSourceRef(p, attempt.Request.ExecutionID, attempt.Request.Commit))
	}
	before := f.evidenceRefs()
	for _, ref := range owned {
		testassert.True(t, slices.Contains(before, ref), "fixture lacks %s: %v", ref, before)
	}
	testassert.Eq(t, result.SourceRef, owned[len(owned)-1], "source ref of the final attempt")
	report := f.completeCleaning()
	testassert.False(t, report.Err != nil || len(report.Kept) != 0 || report.Warning() != "", "cleanup: %+v", report)
	slices.Sort(owned)
	testassert.True(t, slices.Equal(report.Deleted, owned), "deleted %v, want %v", report.Deleted, owned)
	after := f.evidenceRefs()
	for _, ref := range owned {
		testassert.False(t, slices.Contains(after, ref), "%s survived the cleanup", ref)
	}
	for _, ref := range kept {
		testassert.True(t, slices.Contains(after, ref), "the cleanup deleted %s", ref)
	}
	// Deleting again finds nothing and reports nothing.
	again := f.a.CleanTaskEvidence(ctx, task, f.first)
	testassert.False(t, again.Err != nil || len(again.Deleted) != 0 || again.Warning() != "", "repeated cleanup: %+v", again)
}

// A refused deletion keeps the card done and names every ref that stayed; a
// later run of the same cleanup, as a replayed bound move runs it, finishes it.
func TestCompletionCleanupRefusedByTheRemoteOnlyWarns(t *testing.T) {
	f := newIntegrationFixture(t)
	ctx, p, task := t.Context(), f.a.Info.ID, f.task.TaskID
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(ctx, f.first, f.options("refused-cleanup"))))
	hook := filepath.Join(f.bare, "hooks", "pre-receive")
	script := "#!/bin/sh\nwhile read old new ref; do\n  case \"$new\" in 0000000000000000000000000000000000000000) echo \"deletion refused\" >&2; exit 1;; esac\ndone\nexit 0\n"
	testassert.NoErr(t, os.WriteFile(hook, []byte(script), 0o755))
	report := f.completeCleaning()
	delivery := api.DeliveryRef(p, task, f.credential.Generation, f.commit)
	testassert.False(t, report.Err != nil || len(report.Deleted) != 0 || len(report.Kept) != 2, "refused cleanup: %+v", report)
	warning := report.Warning()
	testassert.False(t, !strings.Contains(warning, delivery) || !strings.Contains(warning, "deletion refused"), "warning %q", warning)
	card, err := f.a.Project.Show(ctx, task)
	testassert.False(t, err != nil || card.State != "done", "card after a refused cleanup: %+v %v", card.State, err)
	testassert.True(t, slices.Contains(f.evidenceRefs(), delivery), "a refused deletion removed the delivery ref")
	testassert.NoErr(t, os.Remove(hook))
	again := f.a.CleanTaskEvidence(ctx, task, f.first)
	testassert.False(t, again.Err != nil || len(again.Kept) != 0 || len(again.Deleted) != 2, "repeated cleanup: %+v", again)
	testassert.False(t, slices.Contains(f.evidenceRefs(), delivery), "the replayed cleanup kept the delivery ref")
}

// A checkout whose origin is not the registered remote deletes nothing.
func TestCompletionCleanupNeedsTheRegisteredRemote(t *testing.T) {
	f := newIntegrationFixture(t)
	ctx, p, task := t.Context(), f.a.Info.ID, f.task.TaskID
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(ctx, f.first, f.options("foreign-push-url"))))
	report := f.completeCleaningWith(func() {
		other := filepath.Join(f.root, "other.git")
		deliveryGit(t, f.root, "init", "-q", "--bare", other)
		deliveryGit(t, f.first, "remote", "set-url", "--push", "origin", other)
		t.Chdir(f.root)
	})
	testassert.False(t, report.Err == nil || len(report.Deleted) != 0 || report.Warning() == "", "cleanup through a foreign push URL: %+v", report)
	testassert.True(t, slices.Contains(f.evidenceRefs(), api.DeliveryRef(p, task, f.credential.Generation, f.commit)), "the delivery ref was deleted")
}

// completeCleaningWith runs before after the completion gate verified the
// integration, then the cleanup.
func (f *integrationFixture) completeCleaningWith(before func()) remote.EvidenceCleanupReport {
	f.t.Helper()
	f.credential.Worktree = f.first
	testassert.NoErr(f.t, f.a.SaveCredential(f.credential))
	current, err := f.a.Project.Show(f.t.Context(), f.task.TaskID)
	testassert.NoErr(f.t, err)
	testassert.NoErr(f.t, testassert.ErrOf(f.a.Project.PutDocument(f.t.Context(), "", f.task.TaskID, api.Document{Path: "report.md", Text: "Completed.", ExpectedRevision: current.Revision}, f.credential.Claim())))
	if done, err := f.a.MoveTask(f.t.Context(), f.task.TaskID, api.Move{State: "done", Result: "completed"}); err != nil || done.State != "done" {
		f.t.Fatalf("completion: %+v %v", done, err)
	}
	before()
	return f.a.CleanTaskEvidence(f.t.Context(), f.task.TaskID, f.first)
}

// completeMemberCleaning moves member i to done on its current receipt the way
// kander move done does and returns the cleanup report.
func (g *redeliverGroup) completeMemberCleaning(t *testing.T, i int) remote.EvidenceCleanupReport {
	t.Helper()
	session, id := g.session(i), g.ids[i]
	g.owners[i].Worktree = g.dir(i)
	testassert.NoErr(t, session.SaveCredential(g.owners[i]))
	current, err := session.Project.Show(t.Context(), id)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(session.Project.PutDocument(t.Context(), "", id, api.Document{Path: "report.md", Text: "Completed through a group integration.", ExpectedRevision: current.Revision}, g.owners[i].Claim())))
	done, report, err := session.MoveTaskCleaningEvidence(t.Context(), id, api.Move{State: "done", Result: "completed"})
	testassert.False(t, err != nil || done.State != "done", "completion of %s: %+v %v", id, done, err)
	return report
}

// reconcileGroup reconciles the group through the service. Each wrap-up fact
// is verified in Git from the second clone, as the coordinator's client does;
// it returns the number of facts that needed Git.
func (g *redeliverGroup) reconcileGroup(t *testing.T, bound map[string]board.CoordinatorObservation) (board.CoordinatorCheckpoint, int) {
	t.Helper()
	ctx, s := t.Context(), g.f.a
	view, err := s.Project.Group(ctx, g.group)
	testassert.False(t, err != nil || view.Checkpoint == nil, "group: %+v %v", view, err)
	request := board.CoordinatorReconcile{GroupID: g.group, ExpectedRevision: view.Checkpoint.Revision, Authority: view.Checkpoint.Authority, Members: map[string]board.CoordinatorObservation{}}
	for id := range view.Checkpoint.Members {
		card, err := s.Project.Show(ctx, id)
		testassert.NoErr(t, err)
		observation := bound[id]
		observation.Revision = card.Revision
		request.Members[id] = observation
	}
	facts, err := s.Project.CoordinatorFacts(ctx, g.group, request)
	testassert.NoErr(t, err)
	checks := []api.CoordinatorGitCheck{}
	for _, fact := range facts {
		check := api.CoordinatorGitCheck{Facts: fact}
		testassert.Nil(t, fact.Delivery, "unexpected delivery fact")
		if _, err := g.f.b.VerifyWrapUpIntegrationWitness(ctx, g.f.second, fact.Integration); err != nil {
			check.Error = remote.ServerText(err)
		}
		checks = append(checks, check)
	}
	proof, err := s.CoordinatorAuthority(g.group, nil)
	testassert.NoErr(t, err)
	checkpoint, err := s.Project.CoordinatorAction(ctx, "", g.group, "reconcile", api.GroupReconcile{Request: request, Checks: checks}, proof)
	testassert.NoErr(t, err)
	return checkpoint, len(facts)
}

// The evidence of a task group stays until the group is settled: through the
// first done member, an archived member, and the wrap-up of the last member,
// whose first Git verification by reconcile still reads the deliveries of all
// members and both integration sources. The reconcile that records that
// verification settles the group and its cleanup deletes the evidence of the
// done members; a later reconcile needs no Git and blocks no member.
func TestCompletionCleanupWaitsForTheSettledGroup(t *testing.T) {
	g := newRedeliverGroup(t, "20261125-cleanup-group")
	f, ids, ctx, p := g.f, g.ids, t.Context(), g.f.a.Info.ID
	foreign := api.IntegrationSourceRef(p, "foreign-group-execution", f.base)
	f.pushRef(f.base, foreign)
	first, err := f.a.Integrate(ctx, f.first, g.options)
	testassert.False(t, err != nil || first.Phase != "integrated", "group integration: %+v %v", first, err)
	group := []string{api.IntegrationSourceRef(p, first.Request.ExecutionID, first.Request.Commit)}
	for i, id := range ids {
		group = append(group, api.DeliveryRef(p, id, g.owners[i].Generation, f.commit))
	}
	present := func(refs ...string) {
		t.Helper()
		listed := f.evidenceRefs()
		for _, ref := range refs {
			testassert.True(t, slices.Contains(listed, ref), "%s is gone: %v", ref, listed)
		}
	}
	quiet := func(report remote.EvidenceCleanupReport) {
		t.Helper()
		testassert.False(t, report.Err != nil || len(report.Deleted) != 0 || len(report.Kept) != 0, "cleanup of an unsettled group: %+v", report)
	}
	present(group...)

	quiet(g.completeMemberCleaning(t, 0))
	present(group...)
	testassert.NoErr(t, testassert.ErrOf(f.b.Project.Move(ctx, "", ids[1], api.Move{State: "archived", Result: "cancelled", Reason: "the user dropped this member", Decision: "explicit fixture decision"}, g.owners[1].Claim())))
	quiet(f.a.CleanTaskEvidence(ctx, ids[1], f.first))
	present(group...)

	next := g.takeOver(t, 2)
	g.redeliver(t, ids[2], next)
	g.options.OperationID = "cleanup-reintegration"
	second, err := f.a.Integrate(ctx, f.first, g.options)
	testassert.False(t, err != nil || second.Phase != "integrated", "re-integration: %+v %v", second, err)
	group = append(group, api.IntegrationSourceRef(p, second.Request.ExecutionID, second.Request.Commit), api.DeliveryRef(p, ids[2], next.Generation, f.commit))
	present(group...)

	proof := *next.Claim()
	card, err := f.b.Project.Show(ctx, ids[2])
	testassert.NoErr(t, err)
	wrap := board.DispatchIntegration{IntegrationID: second.ID, IntegrationExecution: second.Request.ExecutionID, IntegrationGeneration: second.Generation, DispatchID: "cleanup-wrap-up", TaskID: ids[2], CWD: "project:" + p, SourceCommit: f.commit, ReviewTarget: f.commit, ReviewBase: f.base, TargetCommit: second.ObservedTarget, TargetRef: second.Request.TargetRef, Author: "coordinator", Basis: "receipt of the new generation", VerifiedAt: time.Now().UTC()}
	input := board.DispatchInput{ID: wrap.DispatchID, TaskID: ids[2], Kind: "wrap-up", Message: "Record completion and clean the execution workspace", Base: f.commit, Evidence: board.DispatchEvidence{WrapUp: &board.DispatchWrapUpBinding{Artifact: board.ArtifactReference{TaskID: ids[2], Path: "dispatches/" + wrap.DispatchID + "/integration.json"}, Git: wrap}}}
	prepared, err := f.b.Project.DispatchAction(ctx, "", ids[2], "prepare", api.DispatchCommand{Input: &input, CardRevision: card.Revision}, proof)
	testassert.NoErr(t, err)
	accepted, err := f.b.Project.Move(ctx, "", ids[2], api.Move{State: "working", Authorization: prepared.Authorization}, &proof)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(f.b.Project.PutDocument(ctx, "", ids[2], api.Document{Path: "report.md", Text: "Completed by the new generation.", ExpectedRevision: accepted.Revision, Authorization: prepared.Authorization}, &proof)))
	completion := api.Move{State: "done", Result: "completed", Authorization: prepared.Authorization, DeliveryCommit: second.Request.Commit}
	done, report, err := f.b.MoveTaskCleaningEvidence(ctx, ids[2], completion)
	testassert.False(t, err != nil || done.State != "done", "wrap-up of the last member: %+v %v", done, err)
	// Every member is finished, but the completed wrap-up has no record yet.
	quiet(report)
	present(group...)

	bound := map[string]board.CoordinatorObservation{ids[2]: {DispatchID: prepared.Input.ID, Epoch: prepared.Authorization.Epoch, Base: prepared.Input.Base, DeliveryCommit: second.Request.Commit}}
	checkpoint, facts := g.reconcileGroup(t, bound)
	if facts == 0 || len(checkpoint.BlockedMembers()) != 0 {
		t.Fatalf("first reconcile: %d facts, blocked %v", facts, checkpoint.BlockedMembers())
	}
	cleaned := f.a.CleanGroupEvidence(ctx, g.group, f.first)
	archived := api.DeliveryRef(p, ids[1], g.owners[1].Generation, f.commit)
	want := slices.DeleteFunc(slices.Clone(group), func(ref string) bool { return ref == archived })
	slices.Sort(want)
	testassert.False(t, cleaned.Err != nil || len(cleaned.Kept) != 0 || !slices.Equal(cleaned.Deleted, want), "group cleanup: %+v, want %v", cleaned, want)
	listed := f.evidenceRefs()
	for _, ref := range want {
		testassert.False(t, slices.Contains(listed, ref), "%s survived the group cleanup", ref)
	}
	present(archived, foreign, "refs/heads/v2")

	checkpoint, facts = g.reconcileGroup(t, bound)
	if facts != 0 || len(checkpoint.BlockedMembers()) != 0 {
		t.Fatalf("reconcile after the cleanup: %d facts, blocked %v", facts, checkpoint.BlockedMembers())
	}
	// A replayed completion runs the cleanup again and finds nothing left.
	replay, report, err := f.b.MoveTaskCleaningEvidence(ctx, ids[2], completion)
	testassert.False(t, err != nil || replay.MoveReceipt == nil || !replay.MoveReceipt.Replayed, "replayed completion: %+v %v", replay.MoveReceipt, err)
	testassert.False(t, report.Err != nil || len(report.Deleted) != 0 || len(report.Kept) != 0, "cleanup of the replay: %+v", report)
}

// A push to origin reaches every push URL it has. A checkout whose origin also
// pushes to a mirror deletes nothing, in neither repository, and the warning
// names the refs to check.
func TestCompletionCleanupRefusesAnExtraPushURL(t *testing.T) {
	f := newIntegrationFixture(t)
	ctx, p, task := t.Context(), f.a.Info.ID, f.task.TaskID
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(ctx, f.first, f.options("extra-push-url"))))
	delivery := api.DeliveryRef(p, task, f.credential.Generation, f.commit)
	mirror := filepath.Join(f.root, "mirror.git")
	deliveryGit(t, f.root, "init", "-q", "--bare", mirror)
	deliveryGit(t, f.first, "push", "-q", mirror, f.commit+":"+delivery)
	report := f.completeCleaningWith(func() {
		deliveryGit(t, f.first, "remote", "set-url", "--add", "--push", "origin", f.bare)
		deliveryGit(t, f.first, "remote", "set-url", "--add", "--push", "origin", mirror)
		t.Chdir(f.root)
	})
	testassert.False(t, report.Err == nil || len(report.Deleted) != 0 || len(report.Kept) != 0, "cleanup through two push URLs: %+v", report)
	testassert.Contains(t, report.Warning(), "refs/heads/kander/"+p+"/"+task+"/*", "warning")
	testassert.True(t, slices.Contains(f.evidenceRefs(), delivery), "the registered remote lost the delivery ref")
	testassert.Eq(t, deliveryGit(t, mirror, "for-each-ref", "--format=%(refname)", delivery), delivery, "the mirror lost the delivery ref")
}

// A deletion whose push fails and whose result cannot be listed again keeps
// every listed ref in the warning as unconfirmed, with both errors, and the
// card stays done.
func TestCompletionCleanupKeepsUnconfirmedRefsWhenTheRemoteGoesAway(t *testing.T) {
	// The warning text is asserted in English.
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	f := newIntegrationFixture(t)
	ctx, p, task := t.Context(), f.a.Info.ID, f.task.TaskID
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(ctx, f.first, f.options("unconfirmed-cleanup"))))
	marker := filepath.Join(f.root, "deletion-attempted")
	t.Setenv("KANDER_TEST_DELETION_MARKER", marker)
	f.gitWrapper(`for a do
 case "$a" in
  --delete) : > "$KANDER_TEST_DELETION_MARKER"; echo "fixture push failure" >&2; exit 1;;
  ls-remote) if [ -e "$KANDER_TEST_DELETION_MARKER" ]; then echo "fixture listing failure" >&2; exit 128; fi;;
 esac
done
exec "$KANDER_TEST_REAL_GIT" "$@"
`)
	report := f.completeCleaning()
	delivery := api.DeliveryRef(p, task, f.credential.Generation, f.commit)
	testassert.False(t, report.Err != nil || len(report.Deleted) != 0 || len(report.Kept) != 2, "unconfirmed cleanup: %+v", report)
	for _, kept := range report.Kept {
		testassert.False(t, !kept.Unconfirmed || !strings.Contains(kept.Reason, "fixture push failure") || !strings.Contains(kept.Reason, "fixture listing failure"), "kept ref %+v", kept)
	}
	warning := report.Warning()
	testassert.False(t, !strings.Contains(warning, delivery) || !strings.Contains(warning, "could not confirm") || !strings.Contains(warning, "deletion unconfirmed"), "warning %q", warning)
	card, err := f.a.Project.Show(ctx, task)
	testassert.False(t, err != nil || card.State != "done", "card after an unconfirmed cleanup: %+v %v", card.State, err)
}

// isolateGlobalGit keeps these tests away from the developer's own Git
// configuration, such as commit signing and global hooks.
func isolateGlobalGit(t *testing.T) {
	t.Helper()
	remote.IsolateGitConfig(t)
}

// publishedBaseline claims the fixture task and publishes the baseline of its
// generation, the state in which the task branch used to be unpushable.
func (f *integrationFixture) publishedBaseline() api.Task {
	f.t.Helper()
	task := f.claimedTask()
	testassert.NoErr(f.t, testassert.ErrOf(f.a.PublishBaseline(f.t.Context(), f.first, task.TaskID, f.base, f.credential)))
	return task
}

// recordWorktreeIntent leaves the intent of an interrupted first attempt that
// named branch, as a start of an earlier release would have.
func (f *integrationFixture) recordWorktreeIntent(task api.Task, branch string) {
	f.t.Helper()
	root, err := f.a.LocalDataRoot()
	testassert.NoErr(f.t, err)
	intent := remote.ExecutionWorktree{Path: filepath.Join(root, "worktrees", task.TaskID, "g1"), Branch: branch, Base: f.base, ExecutionID: f.credential.ExecutionID, Generation: f.credential.Generation, Phase: "creating"}
	data, err := json.Marshal(intent)
	testassert.NoErr(f.t, err)
	path := filepath.Join(root, "worktree-intents", task.TaskID, "g1.json")
	testassert.NoErr(f.t, os.MkdirAll(filepath.Dir(path), 0o700))
	testassert.NoErr(f.t, os.WriteFile(path, data, 0o600))
}

func (f *integrationFixture) remoteRefs(pattern string) string {
	f.t.Helper()
	return deliveryGit(f.t, f.bare, "for-each-ref", "--format=%(refname)", pattern)
}

func TestExecutionBranchPushesAfterBaselineAndDelivery(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationGitFixture(t)
	task := f.publishedBaseline()
	worktree, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
	testassert.NoErr(t, err)
	want := api.ExecutionBranch(f.a.Info.ID, task.TaskID, f.credential.Generation)
	testassert.False(t, worktree.Branch != want, "task branch = %q, want %q", worktree.Branch, want)
	commitFile(t, worktree.Path, "first.txt", "first\n", "First work")
	deliveryGit(t, worktree.Path, "push", "origin", worktree.Branch)
	delivered := commitFile(t, worktree.Path, "second.txt", "second\n", "Second work")
	// The managed worktree is published through the same boundary as `kander move`.
	moved, err := f.a.MoveTask(t.Context(), task.TaskID, api.Move{State: "review", DeliveryCommit: delivered})
	testassert.False(t, err != nil || moved.State != "review" || moved.Delivery == nil || moved.Delivery.Commit != delivered, "delivery move: %+v %v", moved, err)
	commitFile(t, worktree.Path, "third.txt", "third\n", "Work after the delivery")
	deliveryGit(t, worktree.Path, "push", "origin", worktree.Branch)
	testassert.Eq(t, f.remoteRefs("refs/heads/kander-task"), "refs/heads/"+worktree.Branch, "task branches on the common remote")
	for _, ref := range strings.Fields(f.remoteRefs("refs/heads/kander")) {
		testassert.True(t, strings.HasPrefix(ref, "refs/heads/kander/"+f.a.Info.ID+"/"+task.TaskID+"/g1/"), "a ref other than evidence below refs/heads/kander/: %q", ref)
	}
}

func TestExecutionBranchOfASuccessorGenerationPushesBesideThePredecessor(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationGitFixture(t)
	task := f.publishedBaseline()
	first, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
	testassert.NoErr(t, err)
	commitFile(t, first.Path, "first.txt", "first\n", "First generation work")
	deliveryGit(t, first.Path, "push", "origin", first.Branch)
	own := *f.credential.Claim()
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.ObserveAgent(t.Context(), "confirmed-exit", task.TaskID, api.AgentObservation{Status: "stopped", Reason: "explicit fixture exit"}, own)))
	state, err := f.a.Project.ExecutionState(t.Context(), task.TaskID, own)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.Execution(t.Context(), "release-source", task.TaskID, api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Decision: "source holder releases for explicit takeover", Presence: &api.AgentObservation{Status: "stopped"}}, own)))
	successor, err := f.b.Project.Takeover(t.Context(), "takeover-second-generation", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "task-successor", Owner: "codex", Decision: "explicit takeover to publish a second generation", ExpectedGeneration: f.credential.Generation})
	testassert.NoErr(t, err)
	next := remote.Credential{ServerURL: f.b.ServerURL, ClientID: "host-b", ProjectID: f.b.Info.ID, TaskID: task.TaskID, ExecutionID: successor.Claim.ExecutionID, Generation: successor.Claim.Generation, Token: successor.Token}
	testassert.NoErr(t, testassert.ErrOf(f.b.PublishBaseline(t.Context(), f.second, task.TaskID, f.base, next)))
	second, err := f.b.PrepareWorktree(t.Context(), f.second, f.base, next)
	testassert.NoErr(t, err)
	want := api.ExecutionBranch(f.b.Info.ID, task.TaskID, next.Generation)
	testassert.False(t, second.Branch != want || second.Branch == first.Branch, "successor task branch = %q, want %q", second.Branch, want)
	commitFile(t, second.Path, "second.txt", "second\n", "Second generation work")
	deliveryGit(t, second.Path, "push", "origin", second.Branch)
	remoteBranches := f.remoteRefs("refs/heads/kander-task")
	for _, branch := range []string{first.Branch, second.Branch} {
		testassert.Contains(t, remoteBranches, "refs/heads/"+branch)
	}
}

func TestPrepareWorktreeRetryKeepsTheNameItsIntentRecorded(t *testing.T) {
	for name, tc := range map[string]struct {
		branch func(f *integrationFixture, task api.Task) string
		ok     bool
	}{
		"legacy name": {func(f *integrationFixture, task api.Task) string {
			return api.LegacyExecutionBranch(f.a.Info.ID, task.TaskID, f.credential.Generation)
		}, true},
		"unknown name": {func(*integrationFixture, api.Task) string { return "kander-task/other/task/g1" }, false},
	} {
		t.Run(name, func(t *testing.T) {
			isolateGlobalGit(t)
			f := newIntegrationGitFixture(t)
			task := f.publishedBaseline()
			branch := tc.branch(f, task)
			f.recordWorktreeIntent(task, branch)
			result, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
			if !tc.ok {
				testassert.ErrContains(t, err, config.Text("remote.worktree_recovery_required"), "an intent naming %q was accepted: %v", branch, err)
				return
			}
			testassert.False(t, err != nil || result.Branch != branch, "retry: %+v %v", result, err)
			testassert.Eq(t, deliveryGit(t, result.Path, "symbolic-ref", "HEAD"), "refs/heads/"+branch, "worktree is on")
			saved, found, err := f.a.Credential(task.TaskID)
			testassert.False(t, err != nil || !found || saved.Branch != branch, "credential branch: %+v %v", saved, err)
		})
	}
}

func TestLegacyTaskBranchPushesToTheTaskNamespaceWithAnExplicitRefspec(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationGitFixture(t)
	task := f.publishedBaseline()
	legacy := api.LegacyExecutionBranch(f.a.Info.ID, task.TaskID, f.credential.Generation)
	deliveryGit(t, f.first, "checkout", "-q", "-b", legacy, f.base)
	commitFile(t, f.first, "legacy.txt", "legacy\n", "Work on a legacy task branch")
	// The legacy name still collides with the evidence refs of its generation.
	out, err := exec.CommandContext(t.Context(), "git", "-C", f.first, "push", "origin", legacy).CombinedOutput()
	testassert.False(t, err == nil, "pushing %s under its own name succeeded: %s", legacy, out)
	target := "refs/heads/kander-task/" + strings.TrimPrefix(legacy, "kander/")
	deliveryGit(t, f.first, "push", "origin", legacy+":"+target)
	testassert.Eq(t, f.remoteRefs(target), target, "remote refs")
}

func TestIntegrationOfACardRecordingALegacyTaskBranch(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationGitFixture(t)
	f.legacyBranch = true
	task := f.publishedBaseline()
	want := api.LegacyExecutionBranch(f.a.Info.ID, task.TaskID, f.credential.Generation)
	testassert.True(t, strings.Contains(task.Text, "- TASK_BRANCH: "+want+"\n"), "card does not record %q", want)
	// The execution of an in-flight card holds the legacy name in its worktree
	// and credential, as the card does.
	legacy := api.LegacyExecutionBranch(f.a.Info.ID, task.TaskID, f.credential.Generation)
	f.recordWorktreeIntent(task, legacy)
	worktree, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
	testassert.NoErr(t, err)
	saved, _, err := f.a.Credential(task.TaskID)
	testassert.False(t, err != nil || worktree.Branch != legacy || saved.Branch != legacy, "legacy execution: worktree %q, credential %+v, %v", worktree.Branch, saved, err)
	deliveryGit(t, worktree.Path, "merge", "--ff-only", f.commit)
	moved, err := f.a.MoveTask(t.Context(), task.TaskID, api.Move{State: "review", DeliveryCommit: f.commit})
	testassert.False(t, err != nil || moved.State != "review", "delivery move: %+v %v", moved, err)
	f.closeReviewPlan(moved)
	result, err := f.a.Integrate(t.Context(), f.first, f.options("legacy-task-branch"))
	testassert.NoErr(t, err)
	if result.Request.Commit != f.commit || f.targetHead() != f.commit {
		t.Fatalf("receipt: %+v, target %s", result, f.targetHead())
	}
}

func TestIntegrationViaCommitPushedOnTheTaskBranchName(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationFixture(t)
	foreign := f.advanceTarget("other.txt")
	deliveryGit(t, f.first, "fetch", "-q", "origin")
	deliveryGit(t, f.first, "merge", "--no-edit", "origin/v2")
	carrier := deliveryGit(t, f.first, "rev-parse", "HEAD")
	// The fixture already published the delivery below g1/, which is what made
	// the legacy name of this branch unpushable.
	branch := api.ExecutionBranch(f.a.Info.ID, f.task.TaskID, f.credential.Generation)
	deliveryGit(t, f.first, "push", "origin", carrier+":refs/heads/"+branch)
	testassert.Eq(t, f.targetHead(), foreign, "pushing the task branch moved the target")
	options := f.options("via-on-the-task-branch")
	options.ViaCommit = carrier
	result, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.NoErr(t, err)
	testassert.False(t, result.Request.Containment != api.IntegrationVia || result.Request.ViaCommit != carrier || result.ObservedTarget != carrier, "receipt: %+v", result)
	f.complete(result)
}

func TestIntegrationReceiptGatesDoneAndPortableWrapUp(t *testing.T) {
	f := newIntegrationFixture(t)
	if _, err := f.a.Project.Move(t.Context(), "premature-done", f.task.TaskID, api.Move{State: "done"}, f.credential.Claim()); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("done without final integration: %v", err)
	}
	result, err := f.a.Integrate(t.Context(), f.first, f.options("completion-gate"))
	testassert.NoErr(t, err)
	g := board.DispatchIntegration{IntegrationID: result.ID, IntegrationExecution: result.Request.ExecutionID, IntegrationGeneration: result.Generation, DispatchID: "portable-wrap", TaskID: f.task.TaskID, CWD: "project:" + f.a.Info.ID, SourceCommit: f.commit, ReviewTarget: f.commit, ReviewBase: f.base, TargetCommit: result.ObservedTarget, TargetRef: result.Request.TargetRef, Author: "coordinator", Basis: "published integration receipt", VerifiedAt: time.Now().UTC()}
	testassert.NoErr(t, f.b.VerifyWrapUpIntegration(t.Context(), f.second, g))
	forged := g
	forged.IntegrationGeneration++
	testassert.Err(t, f.b.VerifyWrapUpIntegration(t.Context(), f.second, forged), "forged generation accepted")
	input := board.DispatchInput{ID: g.DispatchID, TaskID: f.task.TaskID, Kind: "wrap-up", Message: "Record completion and clean the execution workspace", Base: f.commit, Evidence: board.DispatchEvidence{WrapUp: &board.DispatchWrapUpBinding{Artifact: board.ArtifactReference{TaskID: f.task.TaskID, Path: "dispatches/" + g.DispatchID + "/integration.json"}, Git: g}}}
	forgedInput := input
	copyBinding := *input.Evidence.WrapUp
	copyBinding.Git = forged
	forgedInput.Evidence.WrapUp = &copyBinding
	testassert.Err(t, testassert.ErrOf(f.a.Project.DispatchAction(t.Context(), "forged-wrap-receipt", f.task.TaskID, "prepare", api.DispatchCommand{Input: &forgedInput, CardRevision: f.task.Revision}, *f.credential.Claim())), "service accepted forged published receipt")
	prepared, err := f.a.Project.DispatchAction(t.Context(), "portable-wrap-receipt", f.task.TaskID, "prepare", api.DispatchCommand{Input: &input, CardRevision: f.task.Revision}, *f.credential.Claim())
	testassert.False(t, err != nil || prepared.Input.Evidence.WrapUp.Git.TargetRef != "refs/heads/v2", "portable wrap-up: %+v %v", prepared, err)
	accepted, err := f.a.Project.Move(t.Context(), "accept-portable-wrap", f.task.TaskID, api.Move{State: "working", Authorization: prepared.Authorization}, f.credential.Claim())
	testassert.NoErr(t, err)
	_, err = f.a.Project.PutDocument(t.Context(), "wrap-completion-report", f.task.TaskID, api.Document{Path: "report.md", Text: "Verified portable wrap-up through both independent clones.", ExpectedRevision: accepted.Revision, Authorization: prepared.Authorization}, f.credential.Claim())
	testassert.NoErr(t, err)
	f.credential.Worktree = f.first
	testassert.NoErr(t, f.a.SaveCredential(f.credential))
	completion := api.Move{State: "done", Result: "completed", Authorization: prepared.Authorization, DeliveryCommit: f.commit}
	done, err := f.a.MoveTask(t.Context(), f.task.TaskID, completion)
	testassert.False(t, err != nil || done.MoveReceipt == nil || done.MoveReceipt.Replayed || done.MoveReceipt.Dispatch == nil || done.MoveReceipt.Dispatch.State != board.DispatchCompleted, "wrap-up completion: %+v %v", done, err)
	replay, err := f.a.MoveTask(t.Context(), f.task.TaskID, completion)
	testassert.False(t, err != nil || replay.MoveReceipt == nil || !replay.MoveReceipt.Replayed || replay.Revision != done.Revision, "released dispatch receipt: %+v %v", replay, err)
	testassert.NoErr(t, remote.RemoveCredential(f.a.Home, f.credential))
	t.Setenv(remote.EnvExecutionID, f.credential.ExecutionID)
	historical, err := f.a.MoveTask(t.Context(), f.task.TaskID, completion)
	testassert.False(t, err != nil || historical.MoveReceipt == nil || !historical.MoveReceipt.Replayed || historical.Revision != done.Revision, "released fixed execution could not read the exact completed receipt: %+v %v", historical.MoveReceipt, err)
	forgedCompletion := completion
	forgedCompletion.DeliveryCommit = f.base
	testassert.Err(t, testassert.ErrOf(f.a.Project.Move(t.Context(), "forged-completed-replay", f.task.TaskID, forgedCompletion, f.credential.Claim())), "released holder changed the completion payload")
	testassert.Err(t, testassert.ErrOf(f.a.Project.PutDocument(t.Context(), "late-after-wrap", f.task.TaskID, api.Document{Path: "late.md", Text: "stale execution", ExpectedRevision: done.Revision, Authorization: prepared.Authorization}, f.credential.Claim())), "receipt replay restored mutation authority")
}
func TestIntegrationReceiptAllowsDoneButRewoundRemoteBlocksClient(t *testing.T) {
	f := newIntegrationFixture(t)
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, f.options("done-after-integration"))))
	// A client must inspect the real remote even after central publication.
	deliveryGit(t, f.second, "push", "--force-with-lease=refs/heads/v2:"+f.commit, "origin", f.base+":refs/heads/v2")
	f.credential.Worktree = f.first
	testassert.NoErr(t, f.a.SaveCredential(f.credential))
	testassert.ErrContains(t, testassert.ErrOf(f.a.MoveTask(t.Context(), f.task.TaskID, api.Move{State: "done"})), "git merge-base --is-ancestor "+f.commit+" "+f.base, "completion against the rewound remote")
	testassert.NoErr(t, testassert.ErrOf(f.b.FetchDelivery(t.Context(), f.second, f.task.TaskID, f.commit)))
	deliveryGit(t, f.second, "push", "origin", f.commit+":refs/heads/v2")
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.PutDocument(t.Context(), "completion-report", f.task.TaskID, api.Document{Path: "report.md", Text: "Completed and verified through the common remote.", ExpectedRevision: f.task.Revision}, f.credential.Claim())))
	value, err := f.a.MoveTask(t.Context(), f.task.TaskID, api.Move{State: "done", Result: "completed"})
	testassert.False(t, err != nil || value.State != "done" || value.Claim.Status != api.ClaimReleased, "final completion: %+v %v", value, err)
	for _, dir := range []string{f.first, f.second} {
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(dir, "kanban")))), "completion materialized a local board")
	}
}

func TestPortableWrapUpAcceptsAlreadyContainedReceipt(t *testing.T) {
	f := newIntegrationFixture(t)
	// Another path already published the reviewed commit on the target.
	deliveryGit(t, f.first, "push", "origin", f.commit+":refs/heads/v2")
	result, err := f.a.Integrate(t.Context(), f.first, f.options("already-contained"))
	testassert.False(t, err != nil || !result.Request.AlreadyContained || result.ObservedTarget != f.commit, "already contained integration: %+v %v", result, err)
	g := board.DispatchIntegration{IntegrationID: result.ID, IntegrationExecution: result.Request.ExecutionID, IntegrationGeneration: result.Generation, DispatchID: "contained-wrap", TaskID: f.task.TaskID, CWD: "project:" + f.a.Info.ID, SourceCommit: f.commit, ReviewTarget: f.commit, ReviewBase: f.base, TargetCommit: result.ObservedTarget, TargetRef: result.Request.TargetRef, Author: "coordinator", Basis: "published integration receipt", VerifiedAt: time.Now().UTC()}
	testassert.NoErr(t, f.b.VerifyWrapUpIntegration(t.Context(), f.second, g))
	g.IntegrationExecution = ""
	if err := f.b.VerifyWrapUpIntegration(t.Context(), f.second, g); !api.IsCode(err, api.CodeEvidenceIncomplete) || !strings.Contains(err.Error(), "integration_execution") {
		t.Fatalf("missing execution diagnostic: %v", err)
	}
}

// closeSameSHANoDeliveryPlan seals a one-batch plan whose base and target are
// both f.base with every role N/A and closes it with no_delivery evidence.
func (f *integrationFixture) closeSameSHANoDeliveryPlan(task api.Task) {
	t, s := f.t, f.a
	t.Helper()
	own := f.credential.Claim()
	plan := board.ReviewPlan{
		Schema: 1, PlanID: "same-sha-plan", Sealed: true, Author: "coordinator",
		Basis: "no delivery commit", CWD: "project:" + s.Info.ID, ReportLanguage: "en",
		TaskIDs: []string{task.TaskID},
		Batches: []board.ReviewPlanBatch{{
			BatchID: "same-sha-batch", TaskIDs: []string{task.TaskID},
			Base: f.base, TargetCommit: f.base,
			Requirements: map[string]string{"PMQA": "N/A: no delivery commit", "Security": "N/A: repository policy"},
		}},
	}
	testassert.NoErr(t, testassert.ErrOf(s.Project.ReviewPlan(t.Context(), "", plan, own)))
	raw, err := s.Project.ReviewBatchView(t.Context(), "same-sha-batch")
	testassert.NoErr(t, err)
	view := testkit.UnmarshalJSON[board.ReviewBatchView](t, raw)
	request := board.ReviewCloseRequest{
		BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision,
		ViewHash: board.ReviewViewDigest(view), Author: "coordinator",
		Roles: map[string]board.ReviewRoleConclusion{},
	}
	edges, _, err := board.ReviewClosureEdges(view, request)
	testassert.NoErr(t, err)
	evidence := board.ReviewGitEvidence{
		CWD: plan.CWD, Head: f.base, NoDelivery: true, ObservedHead: f.commit,
		VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges,
	}
	testassert.NoErr(t, testassert.ErrOf(s.Project.ReviewClose(t.Context(), "", map[string]any{"request": request, "evidence": evidence}, own)))
}

func TestSameSHANoDeliveryPlanCompletesFromWorkingWithoutReceipt(t *testing.T) {
	f := newIntegrationGitFixture(t)
	task := f.claimedTask()
	testassert.NoErr(t, testassert.ErrOf(f.a.PublishBaseline(t.Context(), f.first, task.TaskID, f.base, f.credential)))
	f.closeSameSHANoDeliveryPlan(task)
	done, err := f.a.MoveTask(t.Context(), task.TaskID, api.Move{State: "done", Result: "completed"})
	testassert.NoErr(t, err, "same-SHA no-delivery plan completion")
	testassert.Eq(t, done.State, "done", "expected card state done,")
}

func TestSameSHANoDeliveryPlanWithPublishedDeliveryStillNeedsReceipt(t *testing.T) {
	f := newIntegrationGitFixture(t)
	task := f.claimedTask()
	testassert.NoErr(t, testassert.ErrOf(f.a.PublishBaseline(t.Context(), f.first, task.TaskID, f.base, f.credential)))
	f.closeSameSHANoDeliveryPlan(task)
	delivery, err := f.a.PublishCommit(t.Context(), f.first, task.TaskID, f.commit, f.credential)
	testassert.NoErr(t, err)
	testassert.Eq(t, delivery.Purpose, "delivery", "expected delivery purpose,")
	if _, err := f.a.MoveTask(t.Context(), task.TaskID, api.Move{State: "done", Result: "completed"}); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("done with published delivery: %v", err)
	}
	if _, err := f.a.Project.Move(t.Context(), "direct-done-with-delivery", task.TaskID, api.Move{State: "done", Result: "completed"}, f.credential.Claim()); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("server move done with published delivery: %v", err)
	}
	shown, err := f.a.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, shown.State, "working", "expected card to remain in working,")
}

func TestDifferentSHAAllNAPlanStillNeedsReceipt(t *testing.T) {
	f := newIntegrationGitFixture(t)
	task := f.claimedTask()
	f.closeReviewPlan(task)
	if _, err := f.a.MoveTask(t.Context(), task.TaskID, api.Move{State: "done", Result: "completed"}); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("done with different-SHA all-N/A plan: %v", err)
	}
	if _, err := f.a.Project.Move(t.Context(), "direct-done-different-sha", task.TaskID, api.Move{State: "done", Result: "completed"}, f.credential.Claim()); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("server move done with different-SHA all-N/A plan: %v", err)
	}
	shown, err := f.a.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, shown.State, "working", "expected card to remain in working,")
}

func TestBaselineAfterTakeoverDoesNotMaskPriorDelivery(t *testing.T) {
	for _, sameSHA := range []bool{false, true} {
		name := "different_sha_baseline"
		if sameSHA {
			name = "same_sha_baseline"
		}
		t.Run(name, func(t *testing.T) {
			f := newIntegrationGitFixture(t)
			task := f.claimedTask()
			ctx := t.Context()

			// Generation 1 publishes a real delivery on f.commit.
			delivery, err := f.a.PublishCommit(ctx, f.first, task.TaskID, f.commit, f.credential)
			testassert.NoErr(t, err)
			testassert.Eq(t, delivery.Purpose, "delivery", "expected delivery purpose,")

			// Generation 1 releases so host-b takes over in generation 2.
			own := *f.credential.Claim()
			state, err := f.a.Project.ExecutionState(ctx, task.TaskID, own)
			testassert.NoErr(t, err)
			testassert.NoErr(t, testassert.ErrOf(f.a.Project.Execution(ctx, "release-for-takeover", task.TaskID, api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Decision: "release for explicit takeover", Presence: &api.AgentObservation{Status: "stopped"}}, own)))
			successor, err := f.b.Project.Takeover(ctx, "takeover-gen2", task.TaskID, api.ClaimRequest{
				BranchMode:         "main-develop",
				ClientID:           "host-b",
				ExecutionID:        "task-integration-successor",
				Owner:              "codex",
				Decision:           "explicit takeover after prior delivery",
				ExpectedGeneration: f.credential.Generation,
			})
			testassert.NoErr(t, err)
			next := remote.Credential{
				ServerURL:   f.b.ServerURL,
				ClientID:    "host-b",
				ProjectID:   f.b.Info.ID,
				TaskID:      task.TaskID,
				ExecutionID: successor.Claim.ExecutionID,
				Generation:  successor.Claim.Generation,
				Token:       successor.Token,
				Worktree:    f.second,
			}
			testassert.NoErr(t, f.b.SaveCredential(next))

			baselineCommit := f.base
			if sameSHA {
				testassert.NoErr(t, testassert.ErrOf(f.b.FetchDelivery(ctx, f.second, task.TaskID, f.commit)))
				baselineCommit = f.commit
			}
			baseline, err := f.b.PublishBaseline(ctx, f.second, task.TaskID, baselineCommit, next)
			testassert.NoErr(t, err)
			testassert.False(t, baseline.Purpose != "baseline" || baseline.Commit != baselineCommit, "unexpected gen 2 baseline: %+v", baseline)

			// Close a same-SHA no-delivery plan under generation 2.
			f.a, f.credential = f.b, next
			f.closeSameSHANoDeliveryPlan(successor.Task)

			if view, err := f.b.Project.TaskIntegration(ctx, task.TaskID); !api.IsCode(err, api.CodeNotFound) {
				t.Fatalf("taskIntegration should not return not-applicable: view=%+v err=%v", view, err)
			}
			if _, err := f.b.MoveTask(ctx, task.TaskID, api.Move{State: "done", Result: "completed"}); !api.IsCode(err, api.CodeNotFound) {
				t.Fatalf("client move done after baseline masking should fail with not_found: %v", err)
			}
			if _, err := f.b.Project.Move(ctx, "server-done-masked", task.TaskID, api.Move{State: "done", Result: "completed"}, next.Claim()); !api.IsCode(err, api.CodeNotFound) {
				t.Fatalf("server move done after baseline masking should fail with not_found: %v", err)
			}
			shown, err := f.b.Project.Show(ctx, task.TaskID)
			testassert.NoErr(t, err)
			testassert.Eq(t, shown.State, "working", "expected card to remain in working,")
			testassert.False(t, shown.Delivery == nil || shown.Delivery.Purpose != "baseline" || shown.Delivery.Commit != baselineCommit, "task.Delivery should still point at gen 2 baseline: %+v", shown.Delivery)
		})
	}
}
