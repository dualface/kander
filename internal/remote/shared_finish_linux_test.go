package remote_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

type lostFinish struct{ remote.ProjectService }

func (p lostFinish) FinishHandoff(ctx context.Context, key, id string, req api.HandoffFinishRequest) (api.HandoffFinish, error) {
	_, err := p.ProjectService.FinishHandoff(ctx, key, id, req)
	if err != nil {
		return api.HandoffFinish{}, err
	}
	return api.HandoffFinish{}, io.ErrUnexpectedEOF
}

func TestSharedFinish(t *testing.T) {
	for _, kind := range []string{"unchanged", "delivered"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			f := newSharedFixture(t, true)
			s := f.a
			var stages [3]string
			if kind == "delivered" {
				stages[1] = "stage"
			}
			run, h, tip := f.tail(t, stages)
			f.reviewTail(t, h, tip)
			if kind == "delivered" {
				_, err := launch.DeliverShared(ctx, s, nil, run, "approved", "", nil)
				testassert.NoErr(t, err)
			}
			_, err := s.FinishHandoff(ctx, h.Tail)
			testassert.Err(t, err)
			_, err = os.Stat(run.Path)
			testassert.NoErr(t, err)
			c, err := s.CompleteTail(ctx, run, nil)
			testassert.NoErr(t, err)
			testassert.Eq(t, c.Confirmation.Integration == "", kind == "unchanged")
			_, err = f.b.FinishHandoff(ctx, h.Tail)
			testassert.Err(t, err)
			_, err = s.FinishHandoff(ctx, h.Head)
			testassert.Err(t, err)
			other := "unrelated"
			deliveryGit(t, f.second, "branch", other, tip)
			path := filepath.Join(run.Path, "uncommitted")
			testassert.NoErr(t, os.WriteFile(path, []byte("keep"), 0600))
			saved := s.Project
			s.Project = lostFinish{saved}
			_, err = s.FinishHandoff(ctx, h.Tail)
			testassert.ErrIs(t, err, io.ErrUnexpectedEOF)
			s.Project = saved
			f.restartServer(0)
			pending, err := s.FinishHandoff(ctx, h.Tail)
			testassert.Err(t, err)
			testassert.Eq(t, pending.Reason, "cleanup_unconfirmed")
			testassert.Contains(t, pending.Report, "kander start recover")
			testassert.NoErr(t, os.Remove(path))
			done, err := s.FinishHandoff(ctx, h.Tail)
			testassert.NoErr(t, err)
			testassert.Eq(t, done.State, "complete")
			testassert.Eq(t, len(done.Dismissals), 2)
			for i, d := range done.Dismissals {
				testassert.Eq(t, d.TaskID, h.Cards[i].TaskID)
				testassert.Eq(t, d.Result, "no_session")
			}
			testassert.Contains(t, done.Report, "Shared middle")
			testassert.Contains(t, done.Report, "go test")
			if kind == "unchanged" {
				testassert.Contains(t, done.Report, "No delivery")
			}
			_, err = os.Stat(run.Path)
			testassert.True(t, os.IsNotExist(err))
			testassert.Eq(t, deliveryGit(t, f.second, "branch", "--list", run.Branch), "")
			testassert.Eq(t, deliveryGit(t, f.second, "rev-parse", other), tip)
			again, err := s.FinishHandoff(ctx, h.Tail)
			testassert.NoErr(t, err)
			testassert.Eq(t, again.Revision, done.Revision)
			view, err := s.Project.TaskHandoff(ctx, h.Head)
			testassert.NoErr(t, err)
			testassert.Eq(t, view.Finish.Report, done.Report)
		})
	}
}

func (f *sharedFixture) legacyStore(t *testing.T, fn func(*board.Tx) error) {
	t.Helper()
	store, err := board.OpenStore(filepath.Join(f.root, "server", "projects", api.ProjectDirName(f.a.Info.Name), "project.sqlite"))
	testassert.NoErr(t, err)
	err = store.Write(t.Context(), fn)
	testassert.NoErr(t, store.Close())
	testassert.NoErr(t, err)
}

func (f *sharedFixture) legacyTailReview(t *testing.T, h board.HandoffReview, tip string, closed bool) {
	t.Helper()
	ctx, s := t.Context(), f.a
	f.legacyStore(t, func(tx *board.Tx) error {
		snap, err := tx.Snapshot(h.Tail)
		if err != nil {
			return err
		}
		spec := strings.Replace(snap.Text, "- LANGUAGE: en", "- LANGUAGE: fr-CA", 1)
		return tx.PutDocumentNoBump(h.Tail, "spec.md", []byte(spec))
	})
	view, err := s.Project.TaskHandoff(ctx, h.Tail)
	testassert.NoErr(t, err)
	h = *view.Review
	testassert.Eq(t, h.ReportLanguage, "fr-CA")
	b, results := f.prepareTailReview(t, h, tip)
	results.Cards[0].Criteria[0] = board.HandoffCriterion{Passed: true, Evidence: "retested"}
	raw, err := json.Marshal(results)
	testassert.NoErr(t, err)
	task, err := s.Project.Show(ctx, h.Tail)
	testassert.NoErr(t, err)
	doc := api.Document{Path: board.HandoffResultsPath(tip), Text: string(raw), ExpectedRevision: task.Revision}
	_, err = s.Project.PutDocument(ctx, "", h.Tail, doc, f.credential.Claim())
	testassert.Err(t, err)
	testassert.Contains(t, err.Error(), "report_labels")
	f.legacyStore(t, func(tx *board.Tx) error {
		if _, err := tx.DeleteGroupDocument(board.HandoffControlGroup, "freezes/"+h.Tail+".json"); err != nil {
			return err
		}
		return tx.PutDocumentNoBump(h.Tail, doc.Path, raw)
	})
	input := board.ReviewInput{RunID: "legacy", BatchID: b.BatchID, TaskIDs: b.TaskIDs, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", CWD: "/independent", ReportLanguage: h.ReportLanguage, Base: h.Base, Commit: tip}
	req := api.ReviewPrepare{Input: input, Originals: map[string][]byte{"task-context.md": h.Context(), "review-context.md": []byte(results.Context())}, Version: "test", WriterHash: board.ReviewDigest([]byte(strings.Repeat("a", 64)))}
	roles := map[string]board.ReviewRoleConclusion{"PMQA": f.publishTailReview(t, req, false)}
	if closed {
		testassert.NoErr(t, f.closeTailReview(t, b, roles))
	}
	f.legacyStore(t, func(tx *board.Tx) error { return tx.PutHandoffFreeze(*view.Freeze) })
	f.restartServer(0)
	_, err = s.Client.CheckCompatible(ctx)
	testassert.NoErr(t, err)
	if !closed {
		err := f.closeTailReview(t, b, roles)
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "report_labels")
	}
}

func TestSharedFinishLegacyClosed(t *testing.T) {
	ctx := t.Context()
	f := newSharedFixture(t, false)
	run, h, tip := f.tail(t, [3]string{"change", "", ""})
	f.legacyTailReview(t, h, tip, true)
	s := f.a
	doc, err := s.Project.Document(ctx, h.Tail, board.HandoffResultsPath(tip))
	testassert.NoErr(t, err)
	original, err := h.CheckResults([]byte(doc.Text), tip, true)
	testassert.NoErr(t, err)
	view, err := s.Project.TaskHandoff(ctx, h.Tail)
	testassert.NoErr(t, err)
	testassert.Eq(t, view.Review.ReportLanguage, "fr-CA")
	_, err = view.Review.CheckResults([]byte(doc.Text), tip, true)
	testassert.Err(t, err)
	task, err := s.Project.Show(ctx, h.Tail)
	testassert.NoErr(t, err)
	draft := api.Document{Path: doc.Path, Text: strings.Replace(doc.Text, `"passed":true`, `"passed":false`, 1), ExpectedRevision: task.Revision}
	testassert.NotEq(t, draft.Text, doc.Text)
	_, err = view.Review.CheckResults([]byte(draft.Text), tip, false)
	testassert.NoErr(t, err)
	_, err = s.Project.PutDocument(ctx, "", h.Tail, draft, f.credential.Claim())
	testassert.Err(t, err)
	_, err = launch.DeliverShared(ctx, s, nil, run, "approved", "", nil)
	testassert.NoErr(t, err)
	c, err := s.CompleteTail(ctx, run, nil)
	testassert.NoErr(t, err)
	testassert.Eq(t, c.Confirmation.ResultsDigest, original.Digest())
	testassert.Eq(t, c.Confirmation.Context, board.ReviewDigest(h.Context()))
	testassert.NotEq(t, c.ReviewDigest, "")
	f.restartServer(0)
	done, err := s.FinishHandoff(ctx, h.Tail)
	testassert.NoErr(t, err)
	testassert.Eq(t, done.State, "complete")
	testassert.Contains(t, done.Report, "`cleanup`")
}

func TestSharedFinishLegacyChanged(t *testing.T) {
	ctx := t.Context()
	f := newSharedFixture(t, false)
	run, h, tip := f.tail(t, [3]string{"change", "", ""})
	f.legacyTailReview(t, h, tip, true)
	doc, err := f.a.Project.Document(ctx, h.Tail, board.HandoffResultsPath(tip))
	testassert.NoErr(t, err)
	altered := strings.Replace(doc.Text, "retested", "altered", 1)
	testassert.NotEq(t, altered, doc.Text)
	f.legacyStore(t, func(tx *board.Tx) error { return tx.PutDocumentNoBump(h.Tail, doc.Path, []byte(altered)) })
	_, err = launch.DeliverShared(ctx, f.a, nil, run, "approved", "", nil)
	testassert.ErrContains(t, err, "board.handoff_evidence")
}

func TestSharedFinishLegacyOpen(t *testing.T) {
	f := newSharedFixture(t, false)
	_, h, tip := f.tail(t, [3]string{"change", "", ""})
	f.legacyTailReview(t, h, tip, false)
}

type staleStage struct {
	remote.ProjectService
	id string
}

func (p staleStage) Show(ctx context.Context, id string) (api.Task, error) {
	v, err := p.ProjectService.Show(ctx, id)
	if id == p.id && v.Claim != nil {
		v.Claim.Generation++
	}
	return v, err
}

func TestSharedFinishRetainsUnverifiedStage(t *testing.T) {
	ctx := t.Context()
	f := newSharedFixture(t, true)
	run, h, tip := f.tail(t, [3]string{})
	f.reviewTail(t, h, tip)
	s := f.a
	_, err := s.CompleteTail(ctx, run, nil)
	testassert.NoErr(t, err)
	t.Setenv(remote.EnvExecutionID, run.ExecutionID)
	_, err = s.FinishHandoff(ctx, h.Tail)
	testassert.Err(t, err)
	t.Setenv(remote.EnvExecutionID, "")
	saved := s.Project
	s.Project = staleStage{saved, h.Head}
	retained, err := s.FinishHandoff(ctx, h.Tail)
	testassert.Err(t, err)
	testassert.Eq(t, retained.State, "retained")
	testassert.Eq(t, retained.Dismissals[0].Result, "unconfirmed")
	testassert.Contains(t, retained.Report, "Unconfirmed")
	_, err = os.Stat(run.Path)
	testassert.NoErr(t, err)
	scope, err := s.Project.TaskEvidenceCleanup(ctx, h.Tail)
	testassert.NoErr(t, err)
	testassert.True(t, !scope.Ready && scope.AwaitingDismissal)
	s.Project = saved
	done, err := s.FinishHandoff(ctx, h.Tail)
	testassert.NoErr(t, err)
	testassert.Eq(t, done.State, "complete")
	scope, err = s.Project.TaskEvidenceCleanup(ctx, h.Tail)
	testassert.NoErr(t, err)
	testassert.True(t, scope.Ready && len(scope.Tasks) == 0 && len(scope.HandoffGenerations) == 3)
}
