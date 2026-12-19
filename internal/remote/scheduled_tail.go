package remote

import (
	"context"
	"crypto/ed25519"
	"errors"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/fs"
)

type scheduledTail struct {
	SharedExecution
	Order, Authorization, Attempt, Tip string
	Proof                              string `json:"proof,omitempty"`
}

func (s *SharedHost) queueTail(run sharedRun) error {
	if run.Request.StartOrderID == "" || run.Request.AuthorizationID == "" || run.Phase != "drained" || run.DrainProof == "" {
		return sharedConflict()
	}
	p := scheduledTail{SharedExecution: run.SharedExecution, Order: run.Request.StartOrderID, Authorization: run.Request.AuthorizationID, Attempt: run.Attempt, Tip: run.Tip}
	p.Proof = s.subject(run).Sign(s.key, "scheduled-tail", p.Attempt, p)
	root, err := s.LocalDataRoot()
	if err != nil {
		return err
	}
	dir := filepath.Join(root, "scheduled-finishes")
	if err := fs.EnsurePrivateDirectory(s.Home, dir, true); err != nil {
		return err
	}
	path := filepath.Join(dir, p.ExecutionID+".json")
	if err := writePrivateJSON(s.Home, path, p); err != nil {
		return err
	}
	return fs.SyncFile(s.Home, path)
}

func (s *SharedHost) tailMarker(id string) (scheduledTail, string, error) {
	root, err := s.LocalDataRoot()
	if err != nil || !api.ValidIdentity(id) {
		return scheduledTail{}, "", errors.Join(err, sharedConflict())
	}
	path := filepath.Join(root, "scheduled-finishes", id+".json")
	p, err := readJSON[scheduledTail](s.Home, path)
	if err != nil {
		return p, path, err
	}
	proof := p.Proof
	p.Proof = ""
	if p.ExecutionID != id || !api.ValidIdentity(p.TaskID) || !s.subject(sharedRun{SharedExecution: p.SharedExecution}).Verify(s.key.Public().(ed25519.PublicKey), "scheduled-tail", p.Attempt, p, proof) {
		return p, path, sharedConflict()
	}
	return p, path, nil
}

func (s *SharedHost) ScheduledTail(ctx context.Context, id string) (execution SharedExecution, tip, decision string, err error) {
	err = s.withSharedLock(ctx, id, func(v api.TaskHandoffView, dir string) error {
		run, ok, err := s.loadShared(dir, id)
		if err != nil || !ok || run.Phase != "drained" || v.Role != board.HandoffRoleTail || v.Freeze == nil || v.Completion != nil {
			return errors.Join(err, writerUnconfirmed())
		}
		p, _, err := s.tailMarker(run.ExecutionID)
		if err != nil || p.SharedExecution != run.SharedExecution || run.Tip != p.Tip || p.Order != run.Request.StartOrderID || p.Authorization != run.Request.AuthorizationID || p.Attempt != run.Attempt {
			return errors.Join(err, sharedConflict())
		}
		auth, err := s.Client.Project(s.Info.ID).StartAuthorizations(ctx, id, "")
		if err != nil {
			return err
		}
		for _, a := range auth.Authorizations {
			st := a.Schedule[id]
			if a.ID == p.Authorization && a.ProjectID == s.Info.ID && a.TargetClientID == s.Client.ClientID() && a.Repository != nil && *a.Repository == v.Freeze.Binding && st.State == board.ScheduleConfirmed && st.OrderID == p.Order && st.ExecutionID == p.ExecutionID && st.Generation == p.Generation {
				execution, tip, decision = p.SharedExecution, p.Tip, a.DecisionRef
				return nil
			}
		}
		return sharedConflict()
	})
	return
}

func PendingScheduledFinishes(home string, reg ProjectRegistration) ([]string, error) {
	return pendingMarkers(home, reg, "scheduled-finishes")
}

func (s *SharedHost) RetryScheduledFinish(ctx context.Context, id string, recoverTail func(string) error) error {
	p, path, err := s.tailMarker(id)
	if err != nil {
		return err
	}
	v, err := s.Project.TaskHandoff(ctx, p.TaskID)
	if err != nil {
		return err
	}
	if v.Completion == nil {
		run, tip, _, err := s.ScheduledTail(ctx, p.TaskID)
		if err != nil || run != p.SharedExecution || tip != p.Tip {
			return errors.Join(err, sharedConflict())
		}
		if v.Flow != nil && strings.HasPrefix(v.Flow.Reason, "candidate_verification_required:") {
			return nil
		}
		return recoverTail(p.TaskID)
	}
	if v.Completion.ExecutionID != id || v.Completion.Generation != p.Generation || v.Completion.Confirmation.Head != p.Tip {
		return sharedConflict()
	}
	if v.Finish == nil || v.Finish.State != "complete" {
		if _, err := s.FinishHandoff(ctx, p.TaskID); err != nil {
			return err
		}
	}
	_, err = fs.RemoveRegularFileIfExists(s.Home, path)
	return err
}

func (s *SharedHost) RecordSharedBlock(ctx context.Context, run SharedExecution, reason string) error {
	key := client.NewKey()
	req := api.HandoffFinishRequest{ExecutionID: run.ExecutionID, Generation: run.Generation, State: "blocked", Reason: reason}
	req.Proof = s.subject(sharedRun{SharedExecution: run}).Sign(s.key, "finish", key, req)
	_, err := s.Project.FinishHandoff(ctx, key, run.TaskID, req)
	return err
}

func (s *SharedHost) RetryScheduledWriter(ctx context.Context, o api.StartOrder, attempt, agent, resolved string) (execution SharedExecution, session string, err error) {
	err = s.withSharedLock(ctx, o.TaskID, func(v api.TaskHandoffView, dir string) error {
		run, ok, err := s.loadShared(dir, o.TaskID)
		if err != nil || !ok || run.Phase != "drained" || attempt == "" || run.Attempt != attempt || run.Submit != nil || run.Generation != o.Generation || run.Request.StartOrderID != o.ID || run.Request.AuthorizationID != o.AuthorizationID || run.Request.Owner != agent || run.Request.Start.ExecResolved != resolved || run.Request.Start.Window != "foreground:managed" || run.Request.Launcher != "foreground" || v.Completion != nil || v.State != "working" || v.Record != nil {
			return errors.Join(err, sharedConflict())
		}
		if _, err := s.verifySharedOwner(ctx, run, v); err != nil {
			return err
		}
		policy := s.CurrentPolicy()
		for _, a := range v.Authorizations {
			st := a.Schedule[o.TaskID]
			if a.ID != o.AuthorizationID || a.Status != board.AuthorizationStatusActive || a.TargetClientID != s.Client.ClientID() || a.PolicyEpoch != policy.Epoch || a.PolicyRevision != policy.Revision || st.State != board.ScheduleConfirmed || st.ExecutionID != run.ExecutionID || st.Generation != run.Generation || st.OrderID != o.ID {
				continue
			}
			if st.Reason != "writer_failed" && st.Reason != api.CodeStopWriteRequired && st.Reason != "delivery_pending" {
				return sharedConflict()
			}
			execution, session = run.SharedExecution, run.Request.Start.Session
			return nil
		}
		return sharedConflict()
	})
	return
}
