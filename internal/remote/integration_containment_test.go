package remote_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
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

func (f *integrationFixture) advanceTarget(name string) string {
	f.t.Helper()
	deliveryGit(f.t, f.second, "fetch", "-q", "origin")
	deliveryGit(f.t, f.second, "checkout", "-q", "-B", "advance", "origin/v2")
	commit := commitFile(f.t, f.second, name, "foreign "+name+"\n", "Foreign "+name)
	deliveryGit(f.t, f.second, "push", "origin", "HEAD:refs/heads/v2")
	return commit
}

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
	group.Purpose, group.TaskID, group.ViaCommit = "initialize", "", f.commit
	group.TargetRef = "refs/heads/group/20261117-via-group"
	testassert.Err(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, group)), "a via commit outside delivery was accepted")
}

func TestIntegrationReceiptWithoutContainmentStillVerifies(t *testing.T) {
	f := newIntegrationFixture(t)
	deliveryGit(t, f.first, "push", "origin", f.commit+":refs/heads/v2")
	result, err := f.a.Integrate(t.Context(), f.first, f.options("historical-receipt"))
	testassert.NoErr(t, err)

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

func movingFixture(t *testing.T) (*integrationFixture, string) {
	t.Helper()
	f := newIntegrationFixture(t)
	f.mergeIdentity()
	return f, f.advanceTarget("first.txt")
}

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

	attempts := f.attempts(options.OperationID)
	testassert.False(t, len(attempts) != 1 || attempts[0].Retired || !result.Request.ViaAutoMerge || f.targetHead() != result.Request.ViaCommit, "attempts: %+v receipt: %+v", attempts, result.Request)
	testassert.Eq(t, f.privateRefs(), "", "the abandoned preparation kept its merge ref")
	got := f.parents(result.Request.ViaCommit)
	testassert.False(t, len(got) != 2 || got[1] != f.commit || deliveryGit(t, f.first, "show", result.Request.ViaCommit+":second.txt") == "", "the new attempt did not merge the moved target: %v", got)
	f.complete(result)
}

func TestIntegrationTargetThatMovedToTheReviewedCommitNeedsNoPush(t *testing.T) {
	f, _ := movingFixture(t)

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
