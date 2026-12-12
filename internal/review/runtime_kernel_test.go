package review

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientreviewpair"
	"github.com/dualface/kander/v2/internal/statemachine/clientreviewruntime"
)

func TestReviewWriterEpoch(t *testing.T) {
	s := &remoteReviewStore{root: t.TempDir()}
	const id = "writer-run"
	unlock, err := s.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	secret := s.writers[id]
	if !validWriterSecret(secret) {
		t.Fatal("missing private writer")
	}
	for _, file := range []string{id + ".lock", filepath.Join(id, "runtime.lock")} {
		probe, err := fs.OpenExistingLockFile(s.root, filepath.Join(s.root, file))
		if err != nil || probe == nil {
			t.Fatalf("lock unavailable: %s %v", file, err)
		}
		other, ok, err := fs.TryLockExclusive(probe)
		if ok {
			_ = other.Unlock()
		}
		_ = probe.Close()
		if err != nil || ok {
			t.Fatalf("not exclusive: %s %v", file, err)
		}
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if s.writers[id] != "" || s.runtimes[id] != nil {
		t.Fatal("writer survived unlock")
	}
	if _, err := s.Staging(id); err == nil {
		t.Fatal("unlocked staging")
	}
	if err := s.Artifact(id, "prompt.txt", nil); err == nil {
		t.Fatal("upload without locks")
	}
	second, err := s.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	if s.writers[id] != secret || unlock() == nil || s.writers[id] != secret {
		t.Fatal("stale unlock affected another epoch")
	}
	if err := second(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.root, id, "writer-secret"), []byte(strings.Repeat("z", 64)), 0600); err != nil {
		t.Fatal(err)
	}
	if release, err := s.Lock(id); err == nil {
		_ = release()
		t.Fatal("accepted a malformed writer secret")
	}
}

func TestPendingReviewCannotBeReplaced(t *testing.T) {
	const id = "pending"
	s := &remoteReviewStore{root: t.TempDir()}
	unlock, err := s.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err := s.runtimes[id].step(clientreviewruntime.Admit{Existing: false, Pending: true}); err == nil {
		t.Fatal("pending evidence admitted a new run")
	}
	run := board.ReviewRun{ReviewInput: board.ReviewInput{RunID: id, Role: "PMQA"}, Phase: "prepared"}
	if err := s.prepared(run.ReviewInput, board.ReviewPreparation{Run: run, Fresh: true}); err != nil {
		t.Fatal(err)
	}
	run.ExecutionStatus = "ok"
	if _, err := s.pendingRequest(run, []byte("frozen")); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(s.pendingPath(id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pendingRequest(run, []byte("replacement")); err == nil {
		t.Fatal("pending report overwritten")
	}
	if data, err := os.ReadFile(s.pendingPath(id)); err != nil || !bytes.Equal(original, data) {
		t.Fatal("pending material changed")
	}
	run.ExecutionStatus = "interrupted"
	req, err := s.pendingRequest(run, nil)
	if err != nil || req.Run.ExecutionStatus != "ok" || string(req.Report) != "frozen" {
		t.Fatalf("wrong pending replay: %v %+v", err, req)
	}
	req.Run.Role = "Security"
	changed, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.pendingPath(id), changed, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pendingRequest(run, nil); err == nil {
		t.Fatal("replayed another identity")
	}
	if err := s.runtimes[id].step(clientreviewruntime.Clean{Writer: true, Confirmed: true}); err == nil {
		t.Fatal("cleaned unpublished run")
	}
}

func TestCombinedPreparationMatrix(t *testing.T) {
	for _, exists := range [][2]bool{{}, {true, false}, {false, true}, {true, true}} {
		var r combinedRuntime
		if err := r.inspect(exists); err != nil {
			t.Fatal(err)
		}
		if err := r.step(clientreviewpair.Launch{BothReady: true}); err == nil {
			t.Fatalf("premature launch for %v", exists)
		}
		if exists == [2]bool{} {
			if err := r.step(clientreviewpair.AuthorizeFirst{Authorized: true}); err != nil {
				t.Fatal(err)
			}
			if err := r.step(clientreviewpair.PrepareFirst{Fresh: true, Matching: true}); err == nil {
				t.Fatal("prepared before second authorization")
			}
		}
	}
}

func TestReviewNoWriterBypass(t *testing.T) {
	s := &remoteReviewStore{}
	run := board.ReviewRun{ReviewInput: board.ReviewInput{RunID: "no-lock"}}
	if _, _, err := s.Prepare(run.ReviewInput, nil, nil, nil, "v"); err == nil {
		t.Fatal("prepared without writer")
	}
	if _, err := s.Finalize(run, nil); err == nil {
		t.Fatal("finalized without writer")
	}
	if _, _, err := s.Publish(run.RunID); err == nil {
		t.Fatal("published without writer")
	}
	if err := s.Complete(run.RunID); err == nil {
		t.Fatal("cleaned without writer")
	}
}
