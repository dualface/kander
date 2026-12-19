package remote_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/api"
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
