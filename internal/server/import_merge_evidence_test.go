package server

import (
	"bytes"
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
	review := boardtest.ReviewedFinding(t, source, id)
	s, h := openTest(t, t.TempDir(), nil)
	defer h.Close()
	defer s.Close()
	project, _ := importProject(t, s, target)
	result, err := s.Import("demo", "", source)
	if err != nil || result.AddedTasks != 2 {
		t.Fatalf("merge evidence: %+v %v", result, err)
	}
	original, err := board.ReadReviewOriginal(source, review.RunID, "report.md")
	if err != nil {
		t.Fatal(err)
	}
	var merged []byte
	var checked board.ImportCheck
	if err := project.readTx(t.Context(), func(r *board.ReadTx) error {
		var err error
		merged, err = r.ReadReviewOriginal(review.RunID, "report.md")
		if err != nil {
			return err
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
	view, err := board.InspectImportCards(root)
	if err != nil {
		t.Fatal(err)
	}
	for id, entry := range view.Entries {
		if entry.State == "working" {
			return id
		}
	}
	t.Fatal("fixture has no working task")
	return ""
}
