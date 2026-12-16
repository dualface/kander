package server_test

import (
	"encoding/json"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

type unpublished struct {
	f      *fixture
	p      *client.Project
	grant  api.ClaimGrant
	run    board.ReviewRun
	writer client.Claim
	holder client.Claim
}

func finalizedUnpublished(t *testing.T) unpublished {
	t.Helper()
	f := newFixture(t)
	p := f.project("host-a")
	grant, run, writer := prepareRuntime(t, f, p)
	raw, err := p.ReviewRuntime(t.Context(), "abandon-finalize", run.RunID, "finalize", runtimeFinalization(run), &writer)
	testassert.NoErr(t, err)
	testassert.NoErr(t, json.Unmarshal(raw, &run))

	return unpublished{f: f, p: p, grant: grant, run: run, writer: writer, holder: client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}}
}

func (u unpublished) request() board.ReviewAbandonRequest {
	return board.ReviewAbandonRequest{RunID: u.run.RunID, Decision: "user decision 2026-11-19", Reason: "the writer can no longer publish"}
}

func (u unpublished) record(t *testing.T) board.ReviewRun {
	t.Helper()
	raw, err := u.p.ReviewResource(t.Context(), "runs", u.run.RunID)
	testassert.NoErr(t, err)

	var run board.ReviewRun
	testassert.NoErr(t, json.Unmarshal(raw, &run))

	return run
}

func (u unpublished) files(t *testing.T, part string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(u.f.dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.Contains(filepath.ToSlash(path), part) {
			found = append(found, path)
		}
		return err
	})
	testassert.NoErr(t, err)

	return found
}

func (u unpublished) abandonedState(t *testing.T) {
	t.Helper()
	if run := u.record(t); run.Abandonment == nil {
		t.Fatalf("the run is not abandoned: %+v", run)
	}
}

func (u unpublished) notAbandoned(t *testing.T) {
	t.Helper()
	if run := u.record(t); run.Abandonment != nil || run.Published[u.grant.Task.TaskID] {
		t.Fatalf("a refused abandon changed the run: %+v", run)
	}
}

func TestPublishFailsOnceTheWriterIsLost(t *testing.T) {
	t.Parallel()
	t.Run("the claim was taken over", func(t *testing.T) {
		u := finalizedUnpublished(t)
		u.f.clock.advance(91 * time.Second)
		successor := u.f.project("host-b")
		testassert.NoErr(t, testassert.ErrOf(successor.Takeover(t.Context(), "", u.grant.Task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "successor", Owner: "codex", ExpectedGeneration: u.grant.Claim.Generation, Decision: "explicit test takeover"})))
		testassert.Err(t, testassert.ErrOf(u.p.ReviewRuntime(t.Context(), "publish-after-takeover", u.run.RunID, "publish", map[string]string{}, &u.writer)), "the publish succeeded after the claim moved on")

		u.notAbandoned(t)
	})
	t.Run("another writer secret", func(t *testing.T) {
		u := finalizedUnpublished(t)
		foreign := u.writer
		foreign.ReviewWriter = strings.Repeat("b", 64)
		_, err := u.p.ReviewRuntime(t.Context(), "publish-foreign-secret", u.run.RunID, "publish", map[string]string{}, &foreign)
		expectCode(t, err, api.CodeHeldByOther)
	})
	t.Run("another client", func(t *testing.T) {
		u := finalizedUnpublished(t)
		other := u.f.project("host-b")
		testassert.Err(t, testassert.ErrOf(other.ReviewRuntime(t.Context(), "publish-other-client", u.run.RunID, "publish", map[string]string{}, &u.writer)), "the publish succeeded for another client")
	})
}

func TestAbandonByTheHolderWritesOnceWithoutPublicationOrRequest(t *testing.T) {
	t.Parallel()
	u := finalizedUnpublished(t)
	before, err := u.p.Show(t.Context(), u.grant.Task.TaskID)
	testassert.NoErr(t, err)

	publications := len(u.files(t, "/publications/"))
	first, err := u.p.ReviewAction(t.Context(), "abandon-once", "abandon", u.request(), &u.holder)
	testassert.NoErr(t, err)

	var body map[string]string
	if err := json.Unmarshal(first, &body); err != nil || body["run_id"] != u.run.RunID {
		t.Fatalf("response body: %s %v", first, err)
	}
	u.abandonedState(t)
	if got := len(u.files(t, "/publications/")); got != publications {
		t.Fatalf("a direct abandon created a joint publication: %d to %d", publications, got)
	}
	requests, err := u.p.Requests(t.Context(), u.grant.Task.TaskID)
	testassert.False(t, err != nil || len(requests) != 0, "a direct abandon created a collaboration request: %+v %v", requests, err)

	readAbandonReceipts := func() []string {
		root, err := u.f.srv.BoardRoot(u.p.ID())
		testassert.NoErr(t, err)

		var out []string
		testassert.NoErr(t, board.WithReadOnlySnapshot(root, func(r *board.ReadTx) error {
			rows, err := r.ListReceipts()
			if err != nil {
				return err
			}
			for _, row := range rows {
				if strings.Contains(string(row.Payload), "review-abandon") {
					out = append(out, string(row.Payload))
				}
			}
			return nil
		}))

		return out
	}
	saved := readAbandonReceipts()
	testassert.False(t, len(saved) != 1 || !strings.Contains(saved[0], u.run.RunID), "saved receipt: %q", saved)

	runBefore := u.record(t)
	again, err := u.p.ReviewAction(t.Context(), "abandon-once", "abandon", u.request(), &u.holder)
	testassert.False(t, err != nil || !sameJSON(t, first, again), "the retry did not return the saved result: %s %v", again, err)

	if after := u.record(t); !jsonEqual(t, runBefore, after) {
		t.Fatalf("the retry rewrote the run: %+v", after)
	}
	receiptsAfter := readAbandonReceipts()
	testassert.False(t, len(receiptsAfter) != 1 || receiptsAfter[0] != saved[0], "the retry changed the receipt: %q", receiptsAfter)

	after, err := u.p.Show(t.Context(), u.grant.Task.TaskID)
	testassert.False(t, err != nil || after.Revision != before.Revision, "an abandon changed the member card revision: %+v %v", after, err)
}

func jsonEqual(t *testing.T, a, b any) bool {
	t.Helper()
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	testassert.False(t, err1 != nil || err2 != nil, err1, err2)

	return string(x) == string(y)
}

func TestAbandonNeedsNoWriterCredentialAndBlocksALaterPublish(t *testing.T) {
	t.Parallel()
	u := finalizedUnpublished(t)
	testassert.NoErr(t, testassert.ErrOf(u.p.ReviewAction(t.Context(), "abandon-no-writer", "abandon", u.request(), &u.holder)))

	_, err := u.p.ReviewRuntime(t.Context(), "publish-after-abandon", u.run.RunID, "publish", map[string]string{}, &u.writer)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "abandoned"), "the publish of an abandoned run: %v", err)

	after, err := u.p.Show(t.Context(), u.grant.Task.TaskID)
	testassert.NoErr(t, err)

	if indexes, err := board.ParseReviewIndexes(after.Text); err != nil || len(indexes) != 0 {
		t.Fatalf("the member card has a copy: %+v %v", indexes, err)
	}
}

func TestAbandonAfterPublishIsRefused(t *testing.T) {
	t.Parallel()
	u := finalizedUnpublished(t)
	testassert.NoErr(t, testassert.ErrOf(u.p.ReviewRuntime(t.Context(), "publish-first", u.run.RunID, "publish", map[string]string{}, &u.writer)))
	testassert.Err(t, testassert.ErrOf(u.p.ReviewAction(t.Context(), "abandon-late", "abandon", u.request(), &u.holder)), "a published run was abandoned")

	if run := u.record(t); run.Abandonment != nil {
		t.Fatalf("a published run records an abandonment: %+v", run)
	}
}

func TestAbandonAfterTheClaimWasTakenOver(t *testing.T) {
	t.Parallel()
	u := finalizedUnpublished(t)
	u.f.clock.advance(91 * time.Second)
	successor := u.f.project("host-b")
	taken, err := successor.Takeover(t.Context(), "", u.grant.Task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "successor", Owner: "codex", ExpectedGeneration: u.grant.Claim.Generation, Decision: "explicit test takeover"})
	testassert.NoErr(t, err)
	testassert.Err(t, testassert.ErrOf(u.p.ReviewAction(t.Context(), "abandon-old-generation", "abandon", u.request(), &u.holder)), "the credential of the old generation abandoned the run")

	u.notAbandoned(t)
	current := client.Claim{Token: taken.Token, Generation: taken.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(successor.ReviewAction(t.Context(), "abandon-new-generation", "abandon", u.request(), &current)), "the holder of the new generation was refused")

	u.abandonedState(t)
}

func TestAbandonByAnotherProcessIsRefused(t *testing.T) {
	t.Parallel()
	u := finalizedUnpublished(t)
	_, err := u.f.project("host-b").ReviewAction(t.Context(), "abandon-stranger", "abandon", u.request(), nil)
	expectCode(t, err, api.CodeHeldByOther)
	u.notAbandoned(t)
	testassert.Err(t, testassert.ErrOf(u.p.ReviewAction(t.Context(), "abandon-forged", "abandon", u.request(), &client.Claim{Token: strings.Repeat("0", 64), Generation: u.grant.Claim.Generation})), "a forged token abandoned the run")

	u.notAbandoned(t)
}

func TestAbandonWithoutALiveMemberIsRefusedForEveryCaller(t *testing.T) {
	t.Parallel()
	u := finalizedUnpublished(t)
	testassert.NoErr(t, testassert.ErrOf(u.p.Move(t.Context(), "leave-batch", u.grant.Task.TaskID, api.Move{State: "trash", Result: "trashed", Reason: "left the batch", Decision: "fixture decision"}, &u.holder)))

	for name, proof := range map[string]*client.Claim{"holder": &u.holder, "nobody": nil} {
		testassert.Err(t, testassert.ErrOf(u.p.ReviewAction(t.Context(), "abandon-no-live-"+name, "abandon", u.request(), proof)), "%s abandoned a run without a live member", name)
	}
	u.notAbandoned(t)
}

func TestAbandonOfAJointRunNeedsEveryHolder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	first := todoTask(t, a, "abandon-joint-first", "20261119-abandon-group")
	second := todoTask(t, b, "abandon-joint-second", "20261119-abandon-group")
	one, err := claim(t, a, first.TaskID, "host-a")
	testassert.NoErr(t, err)

	two, err := claim(t, b, second.TaskID, "host-b")
	testassert.NoErr(t, err)

	secret := strings.Repeat("a", 64)
	prepare := api.ReviewPrepare{Input: board.ReviewInput{RunID: "abandon-joint-run", BatchID: "abandon-joint-batch", TaskIDs: []string{first.TaskID, second.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", CWD: "project:" + a.ID(), Base: strings.Repeat("a", 40), Commit: strings.Repeat("b", 40), ReportLanguage: "en"}, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}, Originals: map[string][]byte{"task-context.md": []byte("frozen tasks"), "review-context.md": []byte("context")}, Version: "test", WriterHash: board.ReviewDigest([]byte(secret))}
	members := []api.PublicationMember{{TaskID: first.TaskID, Revision: one.Task.Revision, Generation: one.Claim.Generation}, {TaskID: second.TaskID, Revision: two.Task.Revision, Generation: two.Claim.Generation}}
	holders := map[string]struct {
		p     *client.Project
		grant api.ClaimGrant
	}{first.TaskID: {a, one}, second.TaskID: {b, two}}
	confirm := func(publication api.Publication, only ...string) {
		t.Helper()
		for _, member := range publication.Members {
			if len(only) > 0 && member.TaskID != only[0] {
				continue
			}
			h := holders[member.TaskID]
			testassert.NoErr(t, testassert.ErrOf(h.p.ConfirmPublication(t.Context(), publication.ID, api.PublicationApproval{TaskID: member.TaskID, Digest: publication.Digest, Revision: member.Revision, Generation: member.Generation}, client.Claim{Token: h.grant.Token, Generation: h.grant.Claim.Generation})))
		}
	}
	payload, _ := json.Marshal(prepare)
	material, err := a.PreparePublication(t.Context(), api.PublicationPrepare{ID: "abandon-joint-prepare", Operation: "review-prepare", Payload: payload, Members: members})
	testassert.NoErr(t, err)

	confirm(material)
	raw, err := a.ReviewRuntime(t.Context(), "abandon-joint-prepare", prepare.Input.RunID, "prepare", prepare, &client.Claim{PublicationID: material.ID, ReviewWriter: secret})
	testassert.NoErr(t, err)

	var preparation board.ReviewPreparation
	testassert.NoErr(t, json.Unmarshal(raw, &preparation))

	writer := client.Claim{Token: one.Token, Generation: one.Claim.Generation, ReviewWriter: secret}
	testassert.NoErr(t, testassert.ErrOf(a.ReviewRuntime(t.Context(), "abandon-joint-finalize", prepare.Input.RunID, "finalize", runtimeFinalization(preparation.Run), &writer)))

	request := board.ReviewAbandonRequest{RunID: prepare.Input.RunID, Decision: "user decision 2026-11-19", Reason: "the writer can no longer publish"}
	body, _ := json.Marshal(request)
	joint, err := a.PreparePublication(t.Context(), api.PublicationPrepare{ID: "abandon-joint-material", Operation: "review-abandon", Payload: body, Members: members})
	testassert.NoErr(t, err)

	proof := &client.Claim{PublicationID: joint.ID}
	testassert.Err(t, testassert.ErrOf(a.ReviewAction(t.Context(), "abandon-joint-direct", "abandon", request, &client.Claim{Token: one.Token, Generation: one.Claim.Generation})), "one holder abandoned a joint run alone")

	confirm(joint, first.TaskID)
	testassert.Err(t, testassert.ErrOf(a.ReviewAction(t.Context(), "abandon-joint-partial", "abandon", request, proof)), "the abandon was written before every holder confirmed")

	stored := func() board.ReviewRun {
		raw, err := a.ReviewResource(t.Context(), "runs", request.RunID)
		testassert.NoErr(t, err)

		var run board.ReviewRun
		testassert.NoErr(t, json.Unmarshal(raw, &run))

		return run
	}
	testassert.Nil(t, stored().Abandonment, "a partial confirmation wrote the abandonment")

	confirm(joint, second.TaskID)
	testassert.NoErr(t, testassert.ErrOf(a.ReviewAction(t.Context(), "abandon-joint-full", "abandon", request, proof)), "the confirmed abandon was refused")

	if run := stored(); run.Abandonment == nil || !run.Published[first.TaskID] || !run.Published[second.TaskID] {
		t.Fatalf("the joint run is not abandoned: %+v", run)
	}
}

func TestAbandonThroughTheCoordinatorWaitsForTheHolder(t *testing.T) {
	t.Parallel()
	u := finalizedUnpublished(t)
	coordinator := u.f.project("coordinator")
	request := u.request()
	body, _ := json.Marshal(request)
	publication, err := coordinator.PreparePublication(t.Context(), api.PublicationPrepare{ID: "abandon-coordinated", Operation: "review-abandon", Payload: body, Members: []api.PublicationMember{{TaskID: u.grant.Task.TaskID, Revision: u.grant.Task.Revision, Generation: u.grant.Claim.Generation}}})
	testassert.NoErr(t, err)

	proof := &client.Claim{PublicationID: publication.ID}
	_, err = coordinator.ReviewAction(t.Context(), "abandon-unconfirmed", "abandon", request, proof)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	u.notAbandoned(t)
	testassert.NoErr(t, testassert.ErrOf(u.p.ConfirmPublication(t.Context(), publication.ID, api.PublicationApproval{TaskID: u.grant.Task.TaskID, Digest: publication.Digest, Revision: u.grant.Task.Revision, Generation: u.grant.Claim.Generation}, u.holder)))

	other := request
	other.Decision = "another decision"
	testassert.Err(t, testassert.ErrOf(coordinator.ReviewAction(t.Context(), "abandon-other-material", "abandon", other, proof)), "a confirmation of other material abandoned the run")

	u.notAbandoned(t)
	testassert.NoErr(t, testassert.ErrOf(coordinator.ReviewAction(t.Context(), "abandon-confirmed", "abandon", request, proof)), "the confirmed abandon was refused")

	u.abandonedState(t)
}

func TestPrepareOfAnAbandonedRunIsRefused(t *testing.T) {
	t.Parallel()
	u := finalizedUnpublished(t)
	testassert.NoErr(t, testassert.ErrOf(u.p.ReviewAction(t.Context(), "abandon-then-prepare", "abandon", u.request(), &u.holder)))

	request := api.ReviewPrepare{Input: board.ReviewInput{RunID: u.run.RunID, BatchID: u.run.BatchID, TaskIDs: u.run.TaskIDs, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", CWD: "/independent/clone", Base: strings.Repeat("a", 40), Commit: strings.Repeat("b", 40), ReportLanguage: "en"}, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}, Originals: map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")}, Version: "test", WriterHash: board.ReviewDigest([]byte(strings.Repeat("a", 64)))}
	_, err := u.p.ReviewRuntime(t.Context(), "prepare-abandoned", u.run.RunID, "prepare", request, &u.writer)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "abandoned"), "the prepare of an abandoned run: %v", err)
}

func TestConfirmedPublishIsRefusedAfterTheAbandon(t *testing.T) {
	t.Parallel()
	u := finalizedUnpublished(t)
	before, err := u.p.Show(t.Context(), u.grant.Task.TaskID)
	testassert.NoErr(t, err)

	payload, err := json.Marshal(u.run.RunID)
	testassert.NoErr(t, err)

	publication, err := u.p.PreparePublication(t.Context(), api.PublicationPrepare{ID: "confirmed-before-abandon", Operation: "review-publish:" + u.run.RunID, Payload: payload, Members: []api.PublicationMember{{TaskID: u.grant.Task.TaskID, Revision: before.Revision, Generation: u.grant.Claim.Generation}}})
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(u.p.ConfirmPublication(t.Context(), publication.ID, api.PublicationApproval{TaskID: u.grant.Task.TaskID, Digest: publication.Digest, Revision: before.Revision, Generation: u.grant.Claim.Generation}, u.holder)))
	testassert.NoErr(t, testassert.ErrOf(u.p.ReviewAction(t.Context(), "abandon-after-confirm", "abandon", u.request(), &u.holder)))

	proof := &client.Claim{PublicationID: publication.ID, ReviewWriter: u.writer.ReviewWriter}
	_, err = u.p.ReviewRuntime(t.Context(), "publish-confirmed-material", u.run.RunID, "publish", map[string]string{}, proof)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "abandoned"), "the confirmed material published an abandoned run: %v", err)

	after, err := u.p.Show(t.Context(), u.grant.Task.TaskID)
	testassert.False(t, err != nil || after.Revision != before.Revision, "the refused publish changed the member card: %+v %v", after, err)

	if indexes, err := board.ParseReviewIndexes(after.Text); err != nil || len(indexes) != 0 {
		t.Fatalf("the member card has a copy: %+v %v", indexes, err)
	}
	if got, err := u.p.Publication(t.Context(), publication.ID); err != nil || got.Status == "published" {
		t.Fatalf("the publication was marked published: %+v %v", got, err)
	}
}
