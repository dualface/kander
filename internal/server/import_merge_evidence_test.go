package server

import (
	"bytes"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/client"
)

func TestImportMergeKeepsImmutableReviewEvidence(t *testing.T) {
	target, _ := newImportFixture(t, "existing")
	source := v1Board(t)
	id := workingImportTask(t, source)
	var review boardtest.Reviewed
	v1WithStore(t, source, func(tx *board.Tx) error {
		return nil
	})
	reviewStorePath := filepath.Join(t.TempDir(), board.ProjectStoreFilename)
	{
		st, err := board.OpenStore(reviewStorePath)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := board.ReadV1Directory(t.Context(), source, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Write(t.Context(), func(tx *board.Tx) error {
			return applyV1SnapForTest(tx, snap)
		}); err != nil {
			t.Fatal(err)
		}
		_ = st.Close()
		review = boardtest.ReviewedFinding(t, reviewStorePath, id)
		st2, err := board.OpenStore(reviewStorePath)
		if err != nil {
			t.Fatal(err)
		}
		v1WriteFromStore(t, st2, source)
		_ = st2.Close()
	}
	s, h := openTest(t, t.TempDir(), nil)
	defer h.Close()
	defer s.Close()
	project, _ := importProject(t, s, target)
	result, err := s.Import("demo", "", source)
	if err != nil || result.AddedTasks != 2 {
		t.Fatalf("merge evidence: %+v %v", result, err)
	}
	original := v1ReadReviewOriginal(t, source, review.RunID, "report.md")
	var merged []byte
	var checked board.ImportCheck
	if err := project.readTx(t.Context(), func(r *board.ReadTx) error {
		var found bool
		var err error
		merged, found, err = r.ReadGroupDocument("00000000-review-archive-group", "runs/"+review.RunID+"/originals/report.md")
		if err != nil {
			return err
		}
		if !found {
			t.Fatalf("missing merged original report.md")
		}
		checked, err = r.CheckBoardForImportProblems()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(original, merged) {
		t.Fatalf("imported report bytes differ")
	}
	if len(checked.Blocking) != 0 || len(checked.Warnings) != 0 {
		t.Fatalf("imported evidence did not check: %+v", checked)
	}
}

func TestImportMergeDoesNotRewriteExistingClaims(t *testing.T) {
	target := v1Board(t)
	source, _ := newImportFixture(t, "incoming")
	var now atomic.Int64
	now.Store(time.Now().UnixNano())
	s, h := openTest(t, t.TempDir(), func() time.Time { return time.Unix(0, now.Load()) })
	defer h.Close()
	defer s.Close()
	project, initial := importProject(t, s, target)
	id := workingImportTask(t, target)
	c, _ := client.New(h.URL, "host-a")
	remote := c.Project(initial.Project.ID)
	if _, err := remote.Takeover(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "exec-a", Owner: "codex", Decision: "user:test"}); err != nil {
		t.Fatal(err)
	}
	var beforeClaim claimRecord
	if err := project.readTx(t.Context(), func(r *board.ReadTx) error {
		var found bool
		var err error
		beforeClaim, found, err = project.readClaimTx(r, id)
		if err != nil || !found {
			t.Fatalf("claim before merge: found=%v err=%v", found, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	now.Add(int64(time.Second))
	result, err := s.Import("demo", "", source)
	if err != nil || result.AddedTasks != 1 {
		t.Fatalf("merge: %+v %v", result, err)
	}
	var afterClaim claimRecord
	if err := project.readTx(t.Context(), func(r *board.ReadTx) error {
		var found bool
		var err error
		afterClaim, found, err = project.readClaimTx(r, id)
		if err != nil || !found {
			t.Fatalf("claim after merge: found=%v err=%v", found, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(afterClaim, beforeClaim) {
		t.Fatalf("merge modified existing claim: before=%+v after=%+v", beforeClaim, afterClaim)
	}
}

func workingImportTask(t *testing.T, root string) string {
	t.Helper()
	snap, err := board.ReadV1Directory(t.Context(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	for id, card := range snap.Cards {
		if card.State == "working" {
			return id
		}
	}
	t.Fatal("fixture has no working task")
	return ""
}
