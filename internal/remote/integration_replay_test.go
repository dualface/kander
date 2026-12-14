package remote_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/spf13/cobra"
)

// replayFixture reviews a range of two commits: the first changes work.txt, the
// second adds extra.txt. mid is the first commit of the range.
func replayFixture(t *testing.T) (f *integrationFixture, mid string) {
	t.Helper()
	f = newIntegrationGitFixture(t)
	f.mergeIdentity()
	mid = f.commit
	f.commit = commitFile(t, f.first, "extra.txt", "extra work\n", "Add extra work")
	f.reviewedTask()
	testassert.NoErr(t, testassert.ErrOf(f.b.FetchDelivery(t.Context(), f.second, f.task.TaskID, f.commit)))
	deliveryGit(t, f.second, "fetch", "-q", "origin")
	return f, mid
}

// pickOnTarget lands foreign work on the target and then replays commits onto
// it from the second clone, outside kander. Each step is a commit to cherry-pick
// or a file write written as name=content. It returns the foreign commit and the
// new target.
func (f *integrationFixture) pickOnTarget(steps ...string) (foreign, target string) {
	f.t.Helper()
	deliveryGit(f.t, f.second, "fetch", "-q", "origin")
	deliveryGit(f.t, f.second, "checkout", "-q", "-B", "replay", "origin/v2")
	foreign = commitFile(f.t, f.second, "foreign.txt", "foreign\n", "Foreign work")
	for _, step := range steps {
		if name, content, ok := strings.Cut(step, "="); ok {
			commitFile(f.t, f.second, name, content+"\n", "Write "+name)
			continue
		}
		deliveryGit(f.t, f.second, "cherry-pick", step)
	}
	deliveryGit(f.t, f.second, "push", "origin", "HEAD:refs/heads/v2")
	return foreign, deliveryGit(f.t, f.second, "rev-parse", "HEAD")
}

func TestIntegrationReplayedRangeAlreadyInTheTargetPushesNothing(t *testing.T) {
	f, mid := replayFixture(t)
	foreign, tail := f.pickOnTarget(mid, f.commit)
	laterForeign := commitFile(t, f.second, "later.txt", "foreign later\n", "Foreign work after the replay")
	deliveryGit(t, f.second, "push", "origin", "HEAD:refs/heads/v2")
	result, err := f.a.Integrate(t.Context(), f.first, f.options("replayed-range"))
	testassert.NoErr(t, err)
	request := result.Request
	testassert.False(t, request.Containment != api.IntegrationReplayed || !request.AlreadyContained || request.Commit != f.commit || request.ViaCommit != "", "receipt: %+v", request)
	replay := request.Replay
	testassert.False(t, replay == nil || replay.ReviewBase != f.base || replay.ReviewTarget != f.commit || replay.ReplayBase != foreign || replay.ReplayTarget != tail, "replay record: %+v (want base %s, tail %s)", replay, foreign, tail)
	got := f.targetHead()
	testassert.False(t, got != laterForeign || result.ObservedTarget != laterForeign, "a replayed integration moved the target: %s, observed %s", got, result.ObservedTarget)
	f.complete(result)
}

func TestIntegrationReplayRejectsRangesThatAreNotEqualCommitByCommit(t *testing.T) {
	cases := []struct {
		name     string
		steps    func(mid, top string) []string
		conflict bool
	}{
		{"fewer commits than the review range", func(mid, top string) []string { return []string{mid} }, false},
		{"the review range in another order", func(mid, top string) []string { return []string{top, mid} }, false},
		{"a foreign commit inside the range", func(mid, top string) []string { return []string{mid, "other.txt=foreign", top} }, false},
		{"a commit with another patch", func(mid, top string) []string { return []string{mid, "extra.txt=different work"} }, true},
		{"only the second commit", func(mid, top string) []string { return []string{top} }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, mid := replayFixture(t)
			_, target := f.pickOnTarget(c.steps(mid, f.commit)...)
			result, err := f.a.Integrate(t.Context(), f.first, f.options("not-equal"))
			if c.conflict {
				testassert.
					// The target holds another version of a file the range adds, so the
					// client cannot merge it either.
					ErrContains(t, err, "via_commit", "unequal range accepted or unhelpful")
				testassert.Eq(t, f.targetHead(), target, "rejected integration moved the target")
				if _, err := f.a.Project.Integration(t.Context(), api.IntegrationID("refs/heads/v2")); !api.IsCode(err, api.CodeNotFound) {
					t.Fatalf("rejected integration claimed the target: %v", err)
				}
				return
			}
			testassert.
				// An unequal range is never judged a replay; the client merges instead.
				False(t, err != nil || result.Request.Containment != api.IntegrationVia || !result.Request.ViaAutoMerge || result.Request.Replay != nil, "unequal range was not merged: %+v %v", result.Request, err)
		})
	}
}

func TestIntegrationReplayRejectsAMergeInTheReviewRange(t *testing.T) {
	f := newIntegrationGitFixture(t)
	f.mergeIdentity()
	deliveryGit(t, f.first, "checkout", "-q", "-b", "side", f.base)
	side := commitFile(t, f.first, "side.txt", "side work\n", "Side work")
	deliveryGit(t, f.first, "checkout", "-q", "-")
	deliveryGit(t, f.first, "merge", "--no-edit", side)
	f.commit = deliveryGit(t, f.first, "rev-parse", "HEAD")
	f.reviewedTask()
	testassert.NoErr(t, testassert.ErrOf(f.b.FetchDelivery(t.Context(), f.second, f.task.TaskID, f.commit)))
	deliveryGit(t, f.second, "fetch", "-q", "origin")
	deliveryGit(t, f.second, "checkout", "-q", "-B", "replay", "origin/v2")
	commitFile(t, f.second, "foreign.txt", "foreign\n", "Foreign work")
	deliveryGit(t, f.second, "cherry-pick", "-m", "1", f.commit)
	deliveryGit(t, f.second, "push", "origin", "HEAD:refs/heads/v2")
	result, err := f.a.Integrate(t.Context(), f.first, f.options("merge-range"))
	testassert.False(t, err != nil || result.Request.Containment == api.IntegrationReplayed || result.Request.Replay != nil, "a review range with a merge was judged equal: %+v %v", result.Request, err)
}

func TestIntegrationReplayMayReuseAnOriginalCommitOfTheRange(t *testing.T) {
	f, mid := replayFixture(t)
	// The target received the first reviewed commit under its own SHA and the
	// second one as a copy, so the matching run starts at an original commit.
	deliveryGit(t, f.second, "checkout", "-q", "-B", "reuse", "origin/v2")
	deliveryGit(t, f.second, "cherry-pick", "--ff", mid)
	deliveryGit(t, f.second, "cherry-pick", "-x", f.commit)
	copied := deliveryGit(t, f.second, "rev-parse", "HEAD")
	deliveryGit(t, f.second, "push", "origin", "HEAD:refs/heads/v2")
	testassert.NotEq(t, copied, f.commit, "the copy kept the reviewed SHA")
	result, err := f.a.Integrate(t.Context(), f.first, f.options("replay-original-commit"))
	testassert.NoErr(t, err)
	replay := result.Request.Replay
	testassert.False(t, result.Request.Containment != api.IntegrationReplayed || replay == nil || replay.ReplayBase != f.base || replay.ReplayTarget != copied || f.targetHead() != copied, "receipt: %+v", result.Request)
	f.complete(result)
}

func TestIntegrationReplayMayEnterTheTargetThroughAMerge(t *testing.T) {
	f, mid := replayFixture(t)
	deliveryGit(t, f.second, "checkout", "-q", "-B", "pull-request", "origin/v2")
	commitFile(t, f.second, "pr-base.txt", "pull request base\n", "Pull request base")
	deliveryGit(t, f.second, "cherry-pick", mid)
	deliveryGit(t, f.second, "cherry-pick", f.commit)
	copied := deliveryGit(t, f.second, "rev-parse", "HEAD")
	deliveryGit(t, f.second, "checkout", "-q", "-B", "mainline", "origin/v2")
	commitFile(t, f.second, "mainline.txt", "mainline work\n", "Mainline work")
	deliveryGit(t, f.second, "merge", "--no-ff", "--no-edit", "pull-request")
	merged := deliveryGit(t, f.second, "rev-parse", "HEAD")
	deliveryGit(t, f.second, "push", "origin", "HEAD:refs/heads/v2")
	result, err := f.a.Integrate(t.Context(), f.first, f.options("replay-behind-merge"))
	testassert.NoErr(t, err)
	replay := result.Request.Replay
	testassert.False(t, result.Request.Containment != api.IntegrationReplayed || replay == nil || replay.ReplayTarget != copied || result.ObservedTarget != merged || f.targetHead() != merged, "receipt: %+v", result.Request)
	f.complete(result)
}

func TestIntegrationReplayTriesEveryChildWithTheSamePatch(t *testing.T) {
	f := newIntegrationGitFixture(t)
	mid := f.commit
	second := commitFile(t, f.first, "extra.txt", "extra work\n", "Add extra work")
	f.commit = commitFile(t, f.first, "third.txt", "third work\n", "Add third work")
	f.reviewedTask()
	testassert.NoErr(t, testassert.ErrOf(f.b.FetchDelivery(t.Context(), f.second, f.task.TaskID, f.commit)))
	deliveryGit(t, f.second, "fetch", "-q", "origin")
	deliveryGit(t, f.second, "checkout", "-q", "-B", "forked", "origin/v2")
	foreign := commitFile(t, f.second, "foreign.txt", "foreign\n", "Foreign work")
	deliveryGit(t, f.second, "cherry-pick", mid)
	root := deliveryGit(t, f.second, "rev-parse", "HEAD")
	// A side copy of the second commit comes first and has no third commit. The
	// complete chain goes through another copy with the same patch.
	t.Setenv("GIT_COMMITTER_DATE", "2001-01-01T00:00:00Z")
	deliveryGit(t, f.second, "checkout", "-q", "-B", "partial", root)
	deliveryGit(t, f.second, "cherry-pick", "-x", second)
	t.Setenv("GIT_COMMITTER_DATE", "2002-01-01T00:00:00Z")
	deliveryGit(t, f.second, "checkout", "-q", "forked")
	deliveryGit(t, f.second, "cherry-pick", second)
	deliveryGit(t, f.second, "commit", "-q", "--amend", "-m", "Second copy of the second commit")
	deliveryGit(t, f.second, "cherry-pick", f.commit)
	tail := deliveryGit(t, f.second, "rev-parse", "HEAD")
	deliveryGit(t, f.second, "merge", "--no-ff", "--no-edit", "partial")
	deliveryGit(t, f.second, "push", "origin", "HEAD:refs/heads/v2")
	result, err := f.a.Integrate(t.Context(), f.first, f.options("replay-forked-copies"))
	testassert.NoErr(t, err)
	replay := result.Request.Replay
	testassert.False(t, result.Request.Containment != api.IntegrationReplayed || replay == nil || replay.ReplayBase != foreign || replay.ReplayTarget != tail, "receipt: %+v", result.Request)
	f.complete(result)
}

// closedPlanFixture leaves a standalone card in working with the task branch
// filled and its review plan closed on the fixture commit, the order the
// released rules prescribe before the card moves into review.
func closedPlanFixture(t *testing.T) *integrationFixture {
	t.Helper()
	f := newIntegrationGitFixture(t)
	f.closeReviewPlan(f.claimedTask())
	f.credential.Worktree = f.first
	testassert.NoErr(t, f.a.SaveCredential(f.credential))
	return f
}

func (f *integrationFixture) moveIntoReview() api.Task {
	f.t.Helper()
	task, err := f.a.MoveTask(f.t.Context(), f.task.TaskID, api.Move{State: "review", DeliveryCommit: f.commit})
	testassert.NoErr(f.t, err, "move review --delivery-commit")
	testassert.False(f.t, task.State != "review" || task.Delivery == nil || task.Delivery.Commit != f.commit, "moved card: state %q delivery %+v", task.State, task.Delivery)
	return task
}

func TestStandaloneCardIntegratesAfterMovingIntoReviewAtTheClosedTarget(t *testing.T) {
	f := closedPlanFixture(t)
	f.moveIntoReview()
	result, err := f.a.Integrate(t.Context(), f.first, f.options("standalone-review"))
	testassert.NoErr(t, err)
	testassert.Eq(t, result.Request.Commit, f.commit, "receipt names")
	f.complete(result)
}

func TestStandaloneCardInReviewReturnsToWorkingWithoutAnOwner(t *testing.T) {
	f := closedPlanFixture(t)
	f.moveIntoReview()
	before, err := f.a.Project.Show(t.Context(), f.task.TaskID)
	testassert.False(t, err != nil || before.Claim == nil, "claim before the return: %+v %v", before.Claim, err)
	back, err := f.a.MoveTask(t.Context(), f.task.TaskID, api.Move{State: "working"})
	testassert.NoErr(t, err, "move working")
	testassert.False(t, back.State != "working" || back.Claim == nil || back.Claim.ExecutionID != before.Claim.ExecutionID || back.Claim.Generation != before.Claim.Generation, "returned card: state %q claim %+v, want the claim %+v", back.State, back.Claim, before.Claim)
	check, err := f.a.Project.Check(t.Context(), api.CheckQuery{Tasks: []string{f.task.TaskID}})
	testassert.False(t, err != nil || check.Code != 0, "check after the return: %+v %v", check, err)
	f.moveIntoReview()
}

func TestIntegrationOfAStandaloneCardInWorkingNamesTheMoveIntoReview(t *testing.T) {
	f := closedPlanFixture(t)
	before := f.targetHead()
	_, err := f.a.Integrate(t.Context(), f.first, f.options("standalone-working"))
	testassert.Err(t, err, "a card in working was integrated")
	for _, want := range []string{f.task.TaskID, "working/", "kander move " + f.task.TaskID + " review --delivery-commit " + f.commit} {
		testassert.Contains(t, err.Error(), want, "refusal")
	}
	testassert.Eq(t, f.targetHead(), before, "rejected integration moved the target")
}

func TestIntegrationOfAStandaloneCardInReviewWithoutItsDeliveryNamesTheReturn(t *testing.T) {
	f := closedPlanFixture(t)
	f.moveIntoReview()
	testassert.
		// A baseline replaces the latest delivery, so the card in review no longer
		// has a delivery of its current execution.
		NoErr(t, testassert.ErrOf(f.a.PublishBaseline(t.Context(), f.first, f.task.TaskID, f.base, f.credential)))
	_, err := f.a.Integrate(t.Context(), f.first, f.options("standalone-stale"))
	testassert.Err(t, err, "a card without a current delivery was integrated")
	back, publish := "kander move "+f.task.TaskID+" working", "kander move "+f.task.TaskID+" review --delivery-commit "+f.commit
	at, from := strings.Index(err.Error(), back), strings.Index(err.Error(), publish)
	testassert.False(t, at < 0 || from < at, "refusal %q must name the return before the publication", err)
}

func TestDeliveryRefusalsHaveTheSamePlaceholdersInEveryLanguage(t *testing.T) {
	const sha = "0123456789abcdef"
	for _, lang := range []string{"en", "ja", "cn"} {
		for _, text := range []struct {
			text  string
			wants []string
		}{
			{i18n.Text(lang, "remote.integration_delivery_required", "member-card", "working", sha), []string{"member-card", "working/", "kander move member-card review --delivery-commit " + sha, "review/"}},
			{i18n.Text(lang, "remote.integration_delivery_stale", "member-card", sha), []string{"member-card", "kander move member-card working", "kander move member-card review --delivery-commit " + sha, "review/"}},
		} {
			for _, want := range text.wants {
				testassert.CheckContains(t, text.text, want, "%s text %q lacks %q", lang, text.text, want)
			}
			testassert.CheckFalse(t, strings.Contains(text.text, "{{") || strings.Contains(text.text, "%!"), "%s text keeps an unfilled placeholder: %q", lang, text.text)
		}
	}
}

func TestIntegrationPushesReviewedSourceAcrossClonesAndReplaysReceipt(t *testing.T) {
	f := newIntegrationFixture(t)
	testassert.NoErr(t, testassert.ErrOf(f.b.FetchDelivery(t.Context(), f.second, f.task.TaskID, f.commit)))
	result, err := f.a.Integrate(t.Context(), f.first, f.options("integrate-reviewed"))
	testassert.NoErr(t, err)
	testassert.False(t, result.Phase != "integrated" || result.Status != api.ClaimReleased || result.ObservedTarget != f.commit, "completion: %+v", result)
	got := deliveryGit(t, f.second, "ls-remote", "--refs", "origin", "refs/heads/v2")
	testassert.True(t, strings.HasPrefix(got, f.commit+"\t"), got)
	reopened := *f.a
	again, err := reopened.Integrate(t.Context(), f.first, f.options("integrate-reviewed"))
	testassert.False(t, err != nil || again.Revision != result.Revision || again.Generation != result.Generation, "replay: %+v %v", again, err)
	current, err := f.a.Project.Show(t.Context(), f.task.TaskID)
	testassert.False(t, err != nil || current.Revision != f.task.Revision, "integration wrote card content")
	credentials, err := remote.Credentials(f.a.Home)
	testassert.False(t, err != nil || len(credentials) != 1 || credentials[0].ResourceKind != "", "integration secret not removed: %+v %v", credentials, err)
	for _, dir := range []string{f.first, f.second} {
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(dir, "kanban")))), "integration created a client board")
	}
}
func TestIntegrationMissingDeliveryRefBlocksEvenWithCachedCommit(t *testing.T) {
	f := newIntegrationFixture(t)
	testassert.NoErr(t, testassert.ErrOf(f.b.FetchDelivery(t.Context(), f.second, f.task.TaskID, f.commit)))
	deliveryGit(t, f.first, "push", "origin", ":"+f.task.Delivery.Ref)
	testassert.Err(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, f.options("missing-delivery"))), "cached object concealed missing delivery")
	_, err := f.a.Project.Integration(t.Context(), api.IntegrationID("refs/heads/v2"))
	testassert.True(t, api.IsCode(err, api.CodeNotFound), "missing ref acquired target: %v", err)
	got := deliveryGit(t, f.second, "ls-remote", "--refs", "origin", "refs/heads/v2")
	testassert.True(t, strings.HasPrefix(got, f.base+"\t"), "missing delivery changed target")
}
func TestIntegrationRejectsDivergentRemoteBeforeTargetClaim(t *testing.T) {
	f := newIntegrationFixture(t)
	testassert.
		// The foreign commit rewrites the line the reviewed commit changes, so the
		// two cannot merge on their own.
		NoErr(t, os.WriteFile(filepath.Join(f.second, "work.txt"), []byte("foreign branch work\n"), 0600))
	deliveryGit(t, f.second, "commit", "-am", "Concurrent target work")
	other := deliveryGit(t, f.second, "rev-parse", "HEAD")
	deliveryGit(t, f.second, "push", "origin", "HEAD:refs/heads/v2")
	testassert.Err(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, f.options("divergent-delivery"))), "divergent target accepted")
	got := deliveryGit(t, f.first, "ls-remote", "--refs", "origin", "refs/heads/v2")
	testassert.True(t, strings.HasPrefix(got, other+"\t"), "divergent target overwritten")
	_, err := f.a.Project.Integration(t.Context(), api.IntegrationID("refs/heads/v2"))
	testassert.True(t, api.IsCode(err, api.CodeNotFound), "invalid ancestry claimed target: %v", err)
}
func TestIntegrationRecoversCommittedConfirmationAfterResponseLoss(t *testing.T) {
	f := newIntegrationFixture(t)
	var hidden atomic.Bool
	hidden.Store(true)
	f.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
		if !hidden.Load() || r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, api.IntegrationID("refs/heads/v2")) {
			return false
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return false
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		var command api.IntegrationCommand
		if json.Unmarshal(data, &command) != nil || command.Action != "confirm" {
			return false
		}
		recorded := httptest.NewRecorder()
		next.ServeHTTP(recorded, r)
		testassert.CheckEq(t, recorded.Code, http.StatusOK, "confirmation before dropped response")
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	}
	options := f.options("lost-confirmation")
	testassert.Err(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, options)), "confirmation response was not hidden")
	stored, err := f.b.Project.Integration(t.Context(), api.IntegrationID(options.TargetRef))
	testassert.False(t, err != nil || stored.Phase != "integrated", "server completion: %+v %v", stored, err)
	hidden.Store(false)
	testassert.
		// A receipt remains recoverable after the source task no longer authorizes
		// new integration writes. The original push is not repeated.
		NoErr(t, testassert.ErrOf(f.a.Project.Move(t.Context(), "later-cancellation", f.task.TaskID, api.Move{State: "trash", Result: "trashed", Reason: "fixture cancellation after integration", Decision: "fixture decision"}, f.credential.Claim())))
	testassert.NoErr(t, remote.RemoveCredential(f.a.Home, f.credential))
	reopened := *f.a
	result, err := reopened.Integrate(t.Context(), f.first, options)
	testassert.False(t, err != nil || result.Generation != stored.Generation || result.Phase != "integrated", "read-only completion recovery: %+v %v", result, err)
}

// proofFixture is a session with one task-launch receipt of an execution that records no
// address. The receipt is written the way a launch writes it, and its lock is released.
type proofFixture struct {
	session    *remote.Session
	credential remote.Credential
	path       string
}

func newProofFixture(t *testing.T, edit func(*remote.LocalAction)) proofFixture {
	t.Helper()
	session := &remote.Session{Info: api.Project{ID: "proof-project"}, ServerURL: "http://proof.invalid", Home: t.TempDir()}
	credential := remote.Credential{TaskID: "20261203-proof-task", ExecutionID: remote.NewExecutionID()}
	return proofFixture{session: session, credential: credential, path: writeLaunchReceipt(t, session, credential, "start", edit)}
}

// writeLaunchReceipt stores the receipt of one launch of credential's execution and releases its
// lock. logical makes the receipt name distinct.
func writeLaunchReceipt(t *testing.T, session *remote.Session, credential remote.Credential, logical string, edit func(*remote.LocalAction)) string {
	t.Helper()
	journal, _, err := session.BeginActionGated("task-launch", logical, true, nil)
	testassert.NoErr(t, err)
	journal.Value.ExecutionID, journal.Value.TaskID = credential.ExecutionID, credential.TaskID
	journal.Value.Phase, journal.Value.AgentCommand = "launching", remote.AgentCommandPending
	if edit != nil {
		edit(&journal.Value)
	}
	testassert.NoErr(t, journal.Save())
	testassert.NoErr(t, journal.Close())
	return journal.Path
}

func (f proofFixture) prove(t *testing.T, stopped bool, reason string) {
	t.Helper()
	proof, err := f.session.TaskLaunchStopProof(t.Context(), f.credential)
	testassert.NoErr(t, err)
	testassert.False(t, proof.Stopped != stopped || proof.Reason != reason, "proof = %+v, want stopped=%t reason=%s", proof, stopped, reason)
	text := config.Text(proof.Reason)
	testassert.False(t, text == proof.Reason || strings.Contains(text, f.session.Home) || strings.Contains(text, filepath.Base(f.path)), "the reason is not a fixed sentence: %q", text)
}

func TestTaskLaunchStopProofReadsAFreeUnsentReceiptAsStopped(t *testing.T) {
	f := newProofFixture(t, nil)
	f.prove(t, true, remote.LaunchProofStopped)
	// The proof released the lock: a new holder takes it without waiting.
	file, err := fs.OpenExistingLockFile(f.session.Home, f.path+".lock")
	testassert.False(t, err != nil || file == nil, "lock file: %v", err)
	defer file.Close()
	lock, held, err := fs.TryLockExclusive(file)
	testassert.False(t, err != nil || !held, "the proof kept the lock: held=%t err=%v", held, err)
	_ = lock.Unlock()
}

func TestTaskLaunchStopProofReadsAClaimPendingReceiptAsStopped(t *testing.T) {
	f := newProofFixture(t, func(action *remote.LocalAction) { action.Phase = "claim-pending" })
	f.prove(t, true, remote.LaunchProofStopped)
}

func TestTaskLaunchStopProofRefusesAHeldLock(t *testing.T) {
	f := newProofFixture(t, nil)
	file, err := fs.OpenLockFile(f.session.Home, f.path+".lock")
	testassert.NoErr(t, err)
	defer file.Close()
	lock, err := fs.LockExclusive(file)
	testassert.NoErr(t, err)
	defer lock.Unlock()
	f.prove(t, false, remote.LaunchProofStarterRunning)
}

func TestTaskLaunchStopProofRefusesWhatTheReceiptDoesNotProve(t *testing.T) {
	for _, tc := range []struct {
		name   string
		edit   func(*remote.LocalAction)
		reason string
	}{
		{"sent while launching", func(a *remote.LocalAction) { a.AgentCommand = remote.AgentCommandSent }, remote.LaunchProofCommandSent},
		{"sent after the prompt", func(a *remote.LocalAction) {
			a.Phase, a.AgentCommand = "prompt-attempted", remote.AgentCommandSent
		}, remote.LaunchProofCommandSent},
		{"written by an older version", func(a *remote.LocalAction) { a.AgentCommand = "" }, remote.LaunchProofCommandUnrecorded},
		{"window recorded", func(a *remote.LocalAction) { a.Window = "tmux:%1" }, remote.LaunchProofWindowRecorded},
		{"other task", func(a *remote.LocalAction) { a.TaskID = "20261203-other-task" }, remote.LaunchProofOtherTask},
		{"empty task id", func(a *remote.LocalAction) { a.TaskID = "" }, remote.LaunchProofAmbiguous},
		{"unknown schema", func(a *remote.LocalAction) { a.Schema = 2 }, remote.LaunchProofAmbiguous},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newProofFixture(t, tc.edit).prove(t, false, tc.reason)
		})
	}
}

func TestTaskLaunchStopProofNeedsExactlyOneReceipt(t *testing.T) {
	f := newProofFixture(t, nil)
	writeLaunchReceipt(t, f.session, f.credential, "second", nil)
	f.prove(t, false, remote.LaunchProofAmbiguous)

	other := newProofFixture(t, nil)
	other.credential.ExecutionID = remote.NewExecutionID()
	other.prove(t, false, remote.LaunchProofNoReceipt)
}

func TestTaskLaunchStopProofNeverCreatesAMissingLockOrDirectory(t *testing.T) {
	f := newProofFixture(t, nil)
	testassert.NoErr(t, os.Remove(f.path+".lock"))
	f.prove(t, false, remote.LaunchProofLockMissing)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(f.path+".lock"))), "the proof created the lock file")

	empty := &remote.Session{Info: api.Project{ID: "empty-project"}, ServerURL: "http://proof.invalid", Home: t.TempDir()}
	proof, err := empty.TaskLaunchStopProof(t.Context(), f.credential)
	testassert.False(t, err != nil || proof.Stopped || proof.Reason != remote.LaunchProofNoReceipt, "proof = %+v, %v", proof, err)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(filepath.Join(empty.Home, "projects")))), "the proof created the project directory")
}

func TestTaskLaunchStopProofScopesReceiptsByTaskWithoutLockingOtherTask(t *testing.T) {
	t.Run("locked other-task receipt returns LaunchProofOtherTask", func(t *testing.T) {
		f := newProofFixture(t, func(a *remote.LocalAction) { a.TaskID = "20261203-other-task" })
		file, err := fs.OpenLockFile(f.session.Home, f.path+".lock")
		testassert.NoErr(t, err)
		defer file.Close()
		lock, err := fs.LockExclusive(file)
		testassert.NoErr(t, err)
		defer lock.Unlock()
		// Even while the other task's starter holds its lock, proof must not try to lock it.
		f.prove(t, false, remote.LaunchProofOtherTask)
	})

	t.Run("other-task receipt plus corrupt json stays ambiguous", func(t *testing.T) {
		f := newProofFixture(t, func(a *remote.LocalAction) { a.TaskID = "20261203-other-task" })
		testassert.NoErr(t, os.WriteFile(filepath.Join(filepath.Dir(f.path), "damaged.json"), []byte("{corrupt"), 0o600))
		f.prove(t, false, remote.LaunchProofAmbiguous)
	})

	t.Run("this-task receipt coexisting with locked other-task receipt still reads this task", func(t *testing.T) {
		f := newProofFixture(t, nil)
		otherPath := writeLaunchReceipt(t, f.session, f.credential, "other-task-launch", func(a *remote.LocalAction) {
			a.TaskID = "20261203-other-task"
			a.AgentCommand = remote.AgentCommandSent
		})
		file, err := fs.OpenLockFile(f.session.Home, otherPath+".lock")
		testassert.NoErr(t, err)
		defer file.Close()
		lock, err := fs.LockExclusive(file)
		testassert.NoErr(t, err)
		defer lock.Unlock()
		f.prove(t, true, remote.LaunchProofStopped)
	})
}

func localInitService(t *testing.T) string {
	t.Helper()
	service, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { service.Close() })
	httpServer := httptest.NewServer(service.Handler())
	t.Cleanup(httpServer.Close)
	return httpServer.URL
}

func TestLocalInitModes(t *testing.T) {
	for _, tc := range []struct {
		name             string
		origin, explicit bool
	}{{"automatic", false, false}, {"explicit", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			localInitIsolation(t)
			url := localInitService(t)
			localInitClient(t, url, nil)
			repo := localInitRepository(t)
			if !tc.origin {
				localInitGit(t, "-C", repo, "remote", "remove", "origin")
			}
			before := localInitRead(t, filepath.Join(repo, ".git", "config"))
			t.Chdir(repo)
			args := []string{"--json"}
			if tc.explicit {
				args = append(args, "--local")
			}
			code, out, errOut := localInitCommand(remote.NewInitCommand, args...)
			testassert.Eq(t, code, 0, "init: %d %s %s", code, out, errOut)
			var result struct {
				Binding string `json:"binding"`
				Notices []struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"notices"`
			}
			if err := json.Unmarshal([]byte(out), &result); err != nil || result.Binding != "local" {
				t.Fatalf("result %s: %v", out, err)
			}
			hint := false
			for _, notice := range result.Notices {
				if notice.Code == "project_rules_commit" {
					hint = notice.Message == config.Text("projectrules.init_commit_hint_local")
				}
			}
			testassert.True(t, hint, "local commit notice: %s", out)
			c, _ := client.New(url, "reader")
			info, err := c.ProjectByName(t.Context(), "golf")
			testassert.False(t, err != nil || !api.IsLocalRemote(info.Remote), "project: %+v %v", info, err)
			testassert.Eq(t, before, localInitRead(t, filepath.Join(repo, ".git", "config")), "init edited Git config")
			if !tc.origin {
				localInitGit(t, "-C", repo, "remote", "add", "origin", "https://example.invalid/added.git")
				configWithOrigin := localInitRead(t, filepath.Join(repo, ".git", "config"))
				code, out, errOut = localInitCommand(remote.NewInitCommand, "--json")
				testassert.Eq(t, code, 0, "init after adding origin: %d %s %s", code, out, errOut)
				after, err := c.ProjectByName(t.Context(), "golf")
				testassert.False(t, err != nil || after.Remote != info.Remote, "adding origin changed binding: %+v %v", after, err)
				testassert.Eq(t, localInitRead(t, filepath.Join(repo, ".git", "config")), configWithOrigin, "repeated init edited Git config")
			}
			cfg, err := config.Load(false)
			testassert.NoErr(t, err)
			testassert.NoErr(t, testassert.ErrOf(remote.OpenReadOnly(t.Context(), cfg, repo)), "read-only local")
			copy := filepath.Join(t.TempDir(), "copy")
			localInitGit(t, "clone", "-q", repo, copy)
			if _, err := remote.OpenReadOnly(t.Context(), cfg, copy); !api.IsCode(err, api.CodeProjectMismatch) {
				t.Fatalf("read-only copy: %v", err)
			}
		})
	}
}

func TestLocalInitRejectsNonCheckouts(t *testing.T) {
	for _, bare := range []bool{false, true} {
		t.Run(map[bool]string{false: "not-git", true: "bare"}[bare], func(t *testing.T) {
			localInitIsolation(t)
			localInitClient(t, localInitService(t), nil)
			dir := t.TempDir()
			if bare {
				localInitGit(t, "init", "-q", "--bare", dir)
			}
			t.Chdir(dir)
			code, out, errOut := localInitCommand(remote.NewInitCommand, "--local")
			testassert.False(t, code != 1 || !strings.Contains(out+errOut, config.Text("remote.local_requires_checkout")), "init: %d %s %s", code, out, errOut)
		})
	}
}

func TestLocalInitProtocolFive(t *testing.T) {
	localInitIsolation(t)
	posts := 0
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" {
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: 5, MinProtocol: 5, ServerVersion: version.String()})
			return
		}
		testassert.CheckEq(t, r.Header.Get(api.HeaderProtocol), "5", "old server received protocol header %q", r.Header.Get(api.HeaderProtocol))
		if r.Method == http.MethodPost {
			posts++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, key := range []string{"local", "mode"} {
				testassert.CheckNoKey(t, body, key, "protocol 5 received %s", key)
			}
		}
		_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("golf"), Name: "golf"})
	}))
	defer old.Close()
	localInitClient(t, old.URL, func(cfg *config.Config) { cfg.Language = "cn" })
	repo := localInitRepository(t)
	localInitGit(t, "-C", repo, "remote", "remove", "origin")
	t.Chdir(repo)
	code, out, errOut := localInitCommand(remote.NewInitCommand, "--local")
	testassert.False(t, code != 1 || !strings.Contains(out+errOut, "服务端版本过旧") || posts != 0, "old explicit: %d %s %s posts=%d", code, out, errOut, posts)
	code, out, errOut = localInitCommand(remote.NewInitCommand)
	testassert.False(t, code != 0 || posts != 1 || strings.Contains(out+errOut, config.Text("remote.local_binding_deferred")), "old implicit: %d %s %s posts=%d", code, out, errOut, posts)
}

func TestLocalInitDeferredAndBindingMismatch(t *testing.T) {
	localInitIsolation(t)
	url := localInitService(t)
	localInitClient(t, url, func(cfg *config.Config) { cfg.Language = "cn" })
	repo := localInitRepository(t)
	localInitGit(t, "-C", repo, "remote", "remove", "origin")
	t.Chdir(repo)
	c, _ := client.New(url, "setup")
	info, err := c.Register(t.Context(), "golf", "")
	testassert.NoErr(t, err)
	p := c.Project(info.ID)
	task, err := p.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "busy", Title: "Busy", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\nSELF_REVIEW: PASS\n", 1)
	task, err = p.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
	testassert.NoErr(t, testassert.ErrOf(p.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{ClientID: "setup", ExecutionID: "busy-exec", Owner: "codex", BranchMode: "main-only"})))
	code, out, errOut := localInitCommand(remote.NewInitCommand)
	testassert.False(t, code != 0 || !strings.Contains(out+errOut, "暂不绑定"), "deferred: %d %s %s", code, out, errOut)
	testassert.False(t, !strings.Contains(errOut, config.Text("projectrules.init_commit_hint_local")) || !strings.Contains(out, config.Text("remote.project_repository_binding", config.Text("remote.rebind_unbound"))), "deferred hints: %s %s", out, errOut)
	if info, err := c.ProjectByName(t.Context(), "golf"); err != nil || info.Remote != "" {
		t.Fatalf("busy binding changed: %+v %v", info, err)
	}
	// Only init reports automatic deferral.
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(remote.Open(t.Context(), cfg, repo)))
	for _, kind := range []string{"origin", "local"} {
		name := "bound-" + kind
		req := api.RegisterProject{Name: name, Remote: "https://example.invalid/repo"}
		if kind == "local" {
			req.Remote = ""
			req.Local = api.LocalRemote("other", strings.Repeat("a", 64))
		}
		testassert.NoErr(t, testassert.ErrOf(c.RegisterBinding(t.Context(), req)))
		args := []string{"--project", name}
		if kind == "origin" {
			args = append(args, "--local")
		}
		code, out, errOut := localInitCommand(remote.NewInitCommand, args...)
		testassert.False(t, code != 1 || !strings.Contains(out+errOut, config.Text("remote.binding_mismatch_"+kind, name)), "mismatch %s: %d %s %s", kind, code, out, errOut)
	}
}

func TestLocalReadOnlyWithoutClientHome(t *testing.T) {
	localInitIsolation(t)
	url := localInitService(t)
	pc := localInitClient(t, url, nil)
	repo := localInitRepository(t)
	c, _ := client.New(url, "setup")
	testassert.NoErr(t, testassert.ErrOf(c.RegisterBinding(t.Context(), api.RegisterProject{Name: "golf", Local: api.LocalRemote("setup", strings.Repeat("a", 64))})))
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(remote.OpenReadOnly(t.Context(), cfg, repo)))
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(pc.home))), "read-only created client home")
}

func localInitIsolation(t *testing.T) {
	t.Helper()
	langtest.Preserve(t)
	previousLanguage := config.CLILanguage()
	t.Cleanup(func() {
		if previousLanguage == "" {
			config.ApplyLanguageArgument(nil)
		} else {
			config.ApplyLanguageArgument([]string{"--lang", previousLanguage})
		}
	})
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv(config.EnvLang, "en")
	t.Chdir(t.TempDir())
}

func localInitClient(t *testing.T, url string, adjust func(*config.Config)) struct{ home string } {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "client")
	t.Setenv(remote.EnvClientHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(root, "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Server.URL = url
	cfg.Project.Name = "golf"
	if adjust != nil {
		adjust(cfg)
	}
	t.Setenv(config.EnvLang, cfg.Language)
	config.ApplyLanguageArgument([]string{"--lang", cfg.Language})
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	return struct{ home string }{home}
}

func localInitRepository(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "app")
	localInitGit(t, "init", "-q", repo)
	localInitGit(t, "-C", repo, "remote", "add", "origin", "https://example.invalid/app.git")
	localInitGit(t, "-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-q", "--allow-empty", "-m", "Initial")
	return repo
}

func localInitGit(t *testing.T, args ...string) {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput()
	testassert.False(t, err != nil, "git %v: %v %s", args, err, out)
}

func localInitRead(t *testing.T, path string) string {
	t.Helper()
	data := []byte(testkit.ReadFile(t, path))
	return string(data)
}

func localInitCommand(build func() *cobra.Command, args ...string) (int, string, string) {
	return commandtest.Capture(func() int { return commandtest.Run(build(), args...) })
}
