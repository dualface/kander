package server_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

type preparedIdentity struct {
	f       *fixture
	p       *client.Project
	request api.ReviewPrepare
	proof   client.Claim
}

func newPrepareIdentity(t *testing.T, version string) preparedIdentity {
	t.Helper()
	f := newFixture(t)
	p := f.project("host-a")
	task := todoTask(t, p, "identity-version")
	grant, err := claim(t, p, task.TaskID, "host-a")
	testassert.NoErr(t, err)

	secret := strings.Repeat("a", 64)
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation, ReviewWriter: secret}
	request := api.ReviewPrepare{
		Input:        board.ReviewInput{RunID: "identity-run", BatchID: "identity-batch", TaskIDs: []string{task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", CWD: "/independent/clone", Base: strings.Repeat("a", 40), Commit: strings.Repeat("b", 40), ReportLanguage: "en"},
		Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repository policy"},
		Originals:    map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")},
		Version:      version,
		WriterHash:   board.ReviewDigest([]byte(secret)),
	}
	return preparedIdentity{f: f, p: p, request: request, proof: proof}
}

func prepareWithVersion(t *testing.T, version string) preparedIdentity {
	t.Helper()
	s := newPrepareIdentity(t, version)
	prepared, err := s.retry(t, "prepare", s.request, s.proof)
	testassert.False(t, err != nil || !prepared.Fresh, "first prepare: %+v %v", prepared, err)

	return s
}

func TestPrepareRetryConcurrentSameKey(t *testing.T) {
	t.Parallel()
	s := newPrepareIdentity(t, "test")
	type result struct {
		prepared board.ReviewPreparation
		err      error
	}
	const attempts = 6
	results := make(chan result, attempts)
	start := make(chan struct{})
	for range attempts {
		go func() {
			<-start
			prepared, err := s.retry(t, "prepare", s.request, s.proof)
			results <- result{prepared, err}
		}()
	}
	close(start)
	fresh := 0
	for range attempts {
		r := <-results
		testassert.CheckFalse(t, r.err != nil || r.prepared.Run.RunID != s.request.Input.RunID, "concurrent prepare: %+v %v", r.prepared, r.err)

		if r.prepared.Fresh {
			fresh++
		}
	}
	testassert.Eq(t, fresh, 1, "fresh authorizations = %d, want one", fresh)
}

func (s preparedIdentity) retry(t *testing.T, key string, request api.ReviewPrepare, proof client.Claim) (board.ReviewPreparation, error) {
	t.Helper()
	raw, err := s.p.ReviewRuntime(t.Context(), key, request.Input.RunID, "prepare", request, &proof)
	var prepared board.ReviewPreparation
	if err == nil {
		err = json.Unmarshal(raw, &prepared)
	}
	return prepared, err
}

func (s preparedIdentity) records(t *testing.T) (run, writer []byte) {
	t.Helper()
	root, err := s.f.srv.BoardRoot(s.p.ID())
	testassert.NoErr(t, err)
	testassert.NoErr(t, board.WithReadOnlySnapshot(root, func(r *board.ReadTx) error {
		var ok bool
		var e error
		run, ok, e = r.ReadGroupDocument("00000000-review-archive-group", "runs/identity-run/run.json")
		if e != nil || !ok {
			t.Fatalf("record identity-run/run.json not found: ok=%v err=%v", ok, e)
		}
		writer, ok, e = r.ReadGroupDocument("00000000-service-group", "review-writers/identity-run.json")
		if e != nil || !ok {
			t.Fatalf("record review-writers/identity-run.json not found: ok=%v err=%v", ok, e)
		}
		return nil
	}))

	return run, writer
}

func TestPrepareRetryIgnoresRequestVersion(t *testing.T) {
	t.Parallel()
	s := prepareWithVersion(t, "v-a")
	runBefore, writerBefore := s.records(t)

	again := s.request
	again.Version = "v-b"
	prepared, err := s.retry(t, "retry-b", again, s.proof)
	testassert.NoErr(t, err)
	testassert.False(t, prepared.Fresh || prepared.Run.KanderVersion != "v-a", "retry from another version: %+v", prepared)

	runAfter, writerAfter := s.records(t)
	testassert.False(t, string(runBefore) != string(runAfter) || string(writerBefore) != string(writerAfter), "a retry from another version rewrote the run or its writer record")

	var run board.ReviewRun
	if err := json.Unmarshal(runAfter, &run); err != nil || run.KanderVersion != "v-a" {
		t.Fatalf("recorded version changed: %+v %v", run, err)
	}
}

func TestPrepareRetryStillRejectsChangedInput(t *testing.T) {
	t.Parallel()
	cases := map[string]func(*api.ReviewPrepare){
		"originals": func(r *api.ReviewPrepare) {
			r.Originals = map[string][]byte{"task-context.md": []byte("changed intent"), "review-context.md": []byte("context")}
		},
		"requirements": func(r *api.ReviewPrepare) {
			r.Requirements = map[string]string{"PMQA": "required", "Security": "required"}
		},
		"advance": func(r *api.ReviewPrepare) {
			r.Advance = &board.ReviewAdvance{PreviousTarget: strings.Repeat("a", 40), Target: strings.Repeat("b", 40), Reason: "moved"}
		},
		"model":  func(r *api.ReviewPrepare) { r.Input.Model = "other" },
		"commit": func(r *api.ReviewPrepare) { r.Input.Commit = strings.Repeat("c", 40) },
	}
	s := prepareWithVersion(t, "v-a")
	runBefore, writerBefore := s.records(t)
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			request := s.request
			request.Originals = maps.Clone(request.Originals)
			request.Requirements = maps.Clone(request.Requirements)
			request.Version = "v-b"
			change(&request)
			_, err := s.retry(t, "changed-"+name, request, s.proof)
			expectCode(t, err, api.CodeIdempotencyMismatch)
			runAfter, writerAfter := s.records(t)
			testassert.False(t, string(runBefore) != string(runAfter) || string(writerBefore) != string(writerAfter), "a rejected retry rewrote the run or its writer record")
		})
	}
}

func TestPrepareRetryKeepsWriterBinding(t *testing.T) {
	t.Parallel()
	s := prepareWithVersion(t, "v-a")

	mismatched := s.request
	mismatched.Version = "v-b"
	mismatched.WriterHash = board.ReviewDigest([]byte(strings.Repeat("b", 64)))
	prepared, err := s.retry(t, "hash-mismatch", mismatched, s.proof)
	expectCode(t, err, api.CodeInvalidRequest)
	testassert.Eq(t, prepared.Run.RunID, "", "a mismatched writer hash returned the run: %+v", prepared)

	foreign := s.proof
	foreign.ReviewWriter = strings.Repeat("b", 64)
	other := s.request
	other.Version = "v-b"
	other.WriterHash = board.ReviewDigest([]byte(foreign.ReviewWriter))
	prepared, err = s.retry(t, "foreign-secret", other, foreign)
	expectCode(t, err, api.CodeHeldByOther)
	testassert.Eq(t, prepared.Run.RunID, "", "a foreign writer secret returned the run: %+v", prepared)
}

func TestPrepareRetryAcceptsDigestWrittenByOlderBinary(t *testing.T) {
	t.Parallel()
	const older = "v2.0.0-dev+a658b2c"
	s := prepareWithVersion(t, older)
	_, writerRecord := s.records(t)

	legacy := s.request
	legacy.Input.CWD = "project:" + s.p.ID()
	data, err := json.Marshal(legacy)
	testassert.NoErr(t, err)

	sum := sha256.Sum256(append([]byte("review-prepare\n"), data...))
	var writer struct {
		PrepareDigest string `json:"prepare_digest"`
	}
	if err := json.Unmarshal(writerRecord, &writer); err != nil || writer.PrepareDigest != hex.EncodeToString(sum[:]) {
		t.Fatalf("writer digest %q is not the pre-change digest: %v", writer.PrepareDigest, err)
	}

	again := s.request
	again.Version = "v2.0.0-dev+07e79ad"
	prepared, err := s.retry(t, "retry-newer", again, s.proof)
	testassert.False(t, err != nil || prepared.Fresh, "retry of a run an older binary prepared: %+v %v", prepared, err)
}

func TestPrepareRetryRevalidatesBoard(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, reason string
	}{{"missing-batch", "missing batch"}, {"requirements", "requirements conflict"}, {"card", "report_language"}} {
		t.Run(test.name, func(t *testing.T) {
			s := prepareWithVersion(t, "test")
			before, writer := s.records(t)
			root, err := s.f.srv.BoardRoot(s.p.ID())
			testassert.NoErr(t, err)

			taskID := s.request.Input.TaskIDs[0]
			batchDoc := "batches/" + s.request.Input.BatchID + ".json"
			var savedSpec string
			var savedBatch []byte
			store, err := board.OpenStore(root)
			testassert.NoErr(t, err)

			if err := store.Write(t.Context(), func(tx *board.Tx) error {
				switch test.name {
				case "card":
					snap, err := tx.Snapshot(taskID)
					if err != nil {
						return err
					}
					savedSpec = snap.Text
					changed := strings.Replace(savedSpec, "- LANGUAGE: en", "- LANGUAGE: ja", 1)
					if changed == savedSpec {
						t.Fatal("expected English card")
					}
					return tx.PutDocumentNoBump(taskID, "spec.md", []byte(changed))
				case "missing-batch":
					var ok bool
					savedBatch, ok, err = tx.ReadGroupDocument("00000000-review-archive-group", batchDoc)
					if err != nil || !ok {
						t.Fatalf("missing batch doc: %v %v", ok, err)
					}
					_, err = tx.DeleteGroupDocument("00000000-review-archive-group", batchDoc)
					return err
				case "requirements":
					var ok bool
					savedBatch, ok, err = tx.ReadGroupDocument("00000000-review-archive-group", batchDoc)
					if err != nil || !ok {
						t.Fatalf("missing batch doc: %v %v", ok, err)
					}
					var batch board.ReviewBatch
					if err := json.Unmarshal(savedBatch, &batch); err != nil {
						return err
					}
					batch.Requirements["Security"] = "required"
					changed, err := json.Marshal(batch)
					if err != nil {
						return err
					}
					return tx.PutGroupDocument("00000000-review-archive-group", batchDoc, changed)
				}
				return nil
			}); err != nil {
				_ = store.Close()
				t.Fatal(err)
			}
			_ = store.Close()
			for _, key := range []string{"prepare", "separate-key"} {
				if replay, err := s.retry(t, key, s.request, s.proof); err == nil || !strings.Contains(err.Error(), test.reason) || replay.Fresh {
					t.Fatalf("retry %s returned %+v err=%v", key, replay, err)
				}
			}
			after, writerAfter := s.records(t)
			testassert.False(t, string(before) != string(after) || string(writer) != string(writerAfter), "refusal changed prepared records")

			store, err = board.OpenStore(root)
			testassert.NoErr(t, err)

			if err := store.Write(t.Context(), func(tx *board.Tx) error {
				if test.name == "card" {
					return tx.PutDocumentNoBump(taskID, "spec.md", []byte(savedSpec))
				}
				return tx.PutGroupDocument("00000000-review-archive-group", batchDoc, savedBatch)
			}); err != nil {
				_ = store.Close()
				t.Fatal(err)
			}
			_ = store.Close()
			if replay, err := s.retry(t, "prepare", s.request, s.proof); err != nil || replay.Fresh {
				t.Fatalf("restored retry: %+v %v", replay, err)
			}
		})
	}
}
