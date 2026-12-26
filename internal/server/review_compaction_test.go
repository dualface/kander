package server_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func markCompacted(t *testing.T, u unpublished, name string) {
	t.Helper()
	root, err := u.f.srv.BoardRoot(u.p.ID())
	testassert.NoErr(t, err)

	st, err := board.OpenStore(root)
	testassert.NoErr(t, err)

	defer st.Close()
	receipt := map[string]any{"schema": 1, "run_id": u.run.RunID, "task_ids": u.run.TaskIDs, "files": []map[string]any{{"location": "inputs", "name": "*", "bytes": 1}, {"location": "originals", "name": name, "bytes": 1}}, "compacted_at": "2026-11-27T00:00:00Z", "kander_version": "test"}
	data, err := json.Marshal(receipt)
	testassert.NoErr(t, err)
	testassert.NoErr(t, st.Write(t.Context(), func(tx *board.Tx) error {
		if err := tx.PutGroupDocument("00000000-prune-group", "compactions/"+u.run.RunID+".json", data); err != nil {
			return err
		}
		if _, err := tx.DeleteGroupDocument("00000000-review-archive-group", "runs/"+u.run.RunID+"/originals/"+name); err != nil {
			return err
		}
		_, _, err := tx.DeleteGroupPrefix("00000000-review-archive-group", "runs/"+u.run.RunID+"/inputs/")
		return err
	}))
}

func compactionState(t *testing.T, p *client.Project, run string) bool {
	t.Helper()
	raw, err := p.ReviewResource(t.Context(), "runs", run)
	testassert.NoErr(t, err)

	var value api.ReviewRunState
	if err = json.Unmarshal(raw, &value); err != nil || value.RunID != run {
		t.Fatalf("run resource: %+v %v", value.ReviewRun, err)
	}
	return value.Compacted
}

func TestCompactedRunReadsAndPublicationsCarryTheState(t *testing.T) {
	t.Parallel()
	u := finalizedUnpublished(t)
	payload, err := json.Marshal(u.run.RunID)
	testassert.NoErr(t, err)

	members := []api.PublicationMember{{TaskID: u.grant.Task.TaskID, Revision: u.grant.Task.Revision, Generation: u.grant.Claim.Generation}}
	prepared, err := u.p.PreparePublication(t.Context(), api.PublicationPrepare{ID: "compaction-publish", Operation: "review-publish:" + u.run.RunID, Payload: payload, Members: members})
	testassert.NoErr(t, err)

	nested := map[string]string{
		"review-close:runtime-batch": `{"request":{"batch_id":"runtime-batch","roles":{"PMQA":{"run_id":"` + u.run.RunID + `","passed_at":"b","basis":"x"}}},"evidence":{}}`,
		"review-prepare":             `{"input":{"run_id":"runtime-next","previous_run_id":"` + u.run.RunID + `"}}`,

		"review-close:failed-batch": `{"request":{"batch_id":"failed-batch","resolved_failures":{"` + u.run.RunID + `":"runtime-replacement"}},"evidence":{}}`,
	}
	var nestedIDs []string
	for operation, material := range nested {
		p, err := u.p.PreparePublication(t.Context(), api.PublicationPrepare{ID: "compaction-" + strings.NewReplacer(":", "-").Replace(operation), Operation: operation, Payload: json.RawMessage(material), Members: members})
		testassert.NoErr(t, err)

		nestedIDs = append(nestedIDs, p.ID)
	}
	_, err = u.p.ReviewEvidence(t.Context(), u.run.RunID, "input", "evidence.txt")
	testassert.False(t, err == nil || api.IsCode(err, api.CodeReviewCompacted), "an uncompacted stored input: %v", err)

	before, err := u.p.Publication(t.Context(), prepared.ID)
	testassert.False(t, err != nil || before.CompactedRuns != nil || compactionState(t, u.p, u.run.RunID), "an uncompacted run is marked: %+v %v", before.CompactedRuns, err)

	if raw, err := json.Marshal(before); err != nil || strings.Contains(string(raw), "compacted_runs") {
		t.Fatalf("an uncompacted publication names the field: %s %v", raw, err)
	}

	markCompacted(t, u, "error.log")
	testassert.True(t, compactionState(t, u.p, u.run.RunID), "the compacted run is not reported")

	_, err = u.p.ReviewEvidence(t.Context(), u.run.RunID, "original", "error.log")
	expectCode(t, err, api.CodeReviewCompacted)
	testassert.NoErr(t, testassert.ErrOf(u.p.ReviewEvidence(t.Context(), u.run.RunID, "original", "stdout.log")), "an unlisted original")

	after, err := u.p.Publication(t.Context(), prepared.ID)
	testassert.False(t, err != nil || !slices.Equal(after.CompactedRuns, []string{u.run.RunID}), "publication state: %+v %v", after.CompactedRuns, err)
	testassert.Eq(t, after.Digest, before.Digest, "the compaction state changed the material")

	for _, id := range nestedIDs {
		if got, err := u.p.Publication(t.Context(), id); err != nil || !slices.Equal(got.CompactedRuns, []string{u.run.RunID}) {
			t.Fatalf("%s: %+v %v", id, got.CompactedRuns, err)
		}
	}
	for _, name := range []string{"evidence.txt", "task-context.md"} {
		_, err = u.p.ReviewEvidence(t.Context(), u.run.RunID, "input", name)
		expectCode(t, err, api.CodeReviewCompacted)
	}
}

func TestRunResourceKeepsMetadataWhenTheReceiptIsInvalid(t *testing.T) {
	t.Parallel()
	u := finalizedUnpublished(t)
	markCompacted(t, u, "error.log")
	root, err := u.f.srv.BoardRoot(u.p.ID())
	testassert.NoErr(t, err)

	st, err := board.OpenStore(root)
	testassert.NoErr(t, err)

	defer st.Close()
	testassert.NoErr(t, st.Write(t.Context(), func(tx *board.Tx) error {
		data, found, err := tx.ReadGroupDocument("00000000-prune-group", "compactions/"+u.run.RunID+".json")
		if err != nil || !found {
			t.Fatalf("compaction receipt: found=%v err=%v", found, err)
		}
		var receipt map[string]any
		if err := json.Unmarshal(data, &receipt); err != nil {
			return err
		}
		receipt["task_ids"] = []string{"20990101-other-task"}
		updated, err := json.Marshal(receipt)
		if err != nil {
			return err
		}
		return tx.PutGroupDocument("00000000-prune-group", "compactions/"+u.run.RunID+".json", updated)
	}))

	raw, err := u.p.ReviewResource(t.Context(), "runs", u.run.RunID)
	testassert.NoErr(t, err, "an invalid receipt hid the run")

	var value api.ReviewRunState
	if err = json.Unmarshal(raw, &value); err != nil || value.RunID != u.run.RunID || value.Phase != u.run.Phase {
		t.Fatalf("run metadata: %+v %v", value.ReviewRun, err)
	}
	testassert.False(t, value.Compacted || !strings.Contains(value.CompactionError, "invalid compaction receipt"), "compaction state: compacted=%v error=%q", value.Compacted, value.CompactionError)

	material := `{"request":{"batch_id":"failed-batch","resolved_failures":{"` + u.run.RunID + `":"runtime-replacement"}},"evidence":{}}`
	members := []api.PublicationMember{{TaskID: u.grant.Task.TaskID, Revision: u.grant.Task.Revision, Generation: u.grant.Claim.Generation}}
	prepared, err := u.p.PreparePublication(t.Context(), api.PublicationPrepare{ID: "compaction-invalid-close", Operation: "review-close:failed-batch", Payload: json.RawMessage(material), Members: members})
	testassert.NoErr(t, err)

	got, err := u.p.Publication(t.Context(), prepared.ID)
	testassert.NoErr(t, err, "an invalid receipt hid the publication")
	testassert.False(t, got.Digest != prepared.Digest || len(got.CompactedRuns) != 0 || !strings.Contains(got.CompactionErrors[u.run.RunID], "invalid compaction receipt"), "publication: digest %s, compacted %v, errors %v", got.Digest, got.CompactedRuns, got.CompactionErrors)
}
