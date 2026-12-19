package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

func SharedHostSeedPath(root, server, project, client string) string {
	id := sha256.Sum256([]byte(server + "\x00" + project + "\x00" + client))
	return filepath.Join(root, "kander", "handoff-hosts", hex.EncodeToString(id[:])+".seed")
}

func (s *Session) ScheduledSharedHost(dir string) (*SharedHost, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return nil, sharedConflict()
	}
	return s.ScheduledSharedHostAt(dir, root)
}

func (s *Session) ScheduledSharedHostAt(dir, root string) (*SharedHost, error) {
	if runtime.GOOS != "linux" || !filepath.IsAbs(root) {
		return nil, sharedConflict()
	}
	path := SharedHostSeedPath(root, s.ServerURL, s.Info.ID, s.Client.ClientID())
	for _, base := range []string{dir, s.Home} {
		rel, err := filepath.Rel(base, path)
		if err != nil || filepath.IsLocal(rel) {
			return nil, sharedConflict()
		}
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() != ed25519.SeedSize {
		return nil, writerUnconfirmed()
	}
	data, err := fs.ReadRegularFile(volumeRoot(root), path)
	if err != nil || len(data) != ed25519.SeedSize {
		return nil, writerUnconfirmed()
	}
	return NewSharedHost(s, ed25519.NewKeyFromSeed(data)), nil
}

func (s *Session) PrepareScheduledStart(ctx context.Context, dir string, cfg *config.Config, check api.StartCheck) (api.NewStartOrder, error) {
	var req api.NewStartOrder
	if check.ProjectID != s.Info.ID || check.Attempt <= 0 || s.Client.Protocol() < api.ScheduleProtocolVersion {
		return req, sharedConflict()
	}
	if err := s.transport().Verify(ctx, dir); err != nil {
		return req, err
	}
	list, err := s.Client.Project(s.Info.ID).StartAuthorizations(ctx, check.TaskID, board.AuthorizationStatusActive)
	if err != nil {
		return req, err
	}
	idx := slices.IndexFunc(list.Authorizations, func(a board.StartAuthorization) bool { return a.ID == check.AuthorizationID })
	if idx < 0 {
		return req, sharedConflict()
	}
	auth := list.Authorizations[idx]
	start := auth.Schedule[check.TaskID]
	binding, ok := auth.BindingFor(check.TaskID)
	if !ok || auth.TargetClientID != s.Client.ClientID() || start.State != board.ScheduleReady || start.Attempt != check.Attempt || auth.Repository == nil || auth.Repository.Remote != s.Info.Remote {
		return req, sharedConflict()
	}
	card, err := s.Project.Show(ctx, check.TaskID)
	if err != nil {
		return req, err
	}
	if card.State != "todo" || card.Revision != start.Revision || board.ContractDigest(card.Text) != binding.ContractDigest {
		return req, sharedConflict()
	}
	local, effective := *s, *cfg
	s, cfg = &local, &effective
	applySessionPolicy(cfg, s.Info, nil, true)
	s.config = cfg
	target, err := ResolveTaskIntegrationTarget(card.Text, card.Claim, cfg)
	if err != nil || target != binding.IntegrationTarget {
		return req, errors.Join(err, sharedConflict())
	}
	req = api.NewStartOrder{TaskID: check.TaskID, Host: auth.TargetHost, Agent: auth.Agent, Launcher: auth.Launcher, StartMode: api.StartModeAutoAdvance, AuthorizationID: auth.ID, ScheduleAttempt: check.Attempt}
	if binding.Role == board.HandoffRoleStandalone {
		req.PrerequisiteCheck, err = s.verifyPrerequisites(ctx, dir, cfg, card, nil, true)
		return req, err
	}
	shared, err := s.ScheduledSharedHost(dir)
	if err != nil {
		return req, err
	}
	view, err := s.Project.TaskHandoff(ctx, card.TaskID)
	if err != nil {
		return req, err
	}
	if binding.Role == board.HandoffRoleHead {
		req.PrerequisiteCheck, err = shared.sharedBase(ctx, dir, card, view.Members, true)
		return req, err
	}
	if view.Intent == nil || view.Intent.AuthorizationID != auth.ID || view.Intent.Status != board.IntentPending {
		return req, sharedConflict()
	}
	result, err := shared.ConfirmSharedStop(ctx, dir, card.TaskID)
	if err != nil {
		return req, err
	}
	rec := result.Record
	req.IntentDedupeKey = view.Intent.DedupeKey
	req.HandoffCheck = &api.HandoffClaimCheck{FromTaskID: rec.FromTaskID, FromGeneration: rec.FromGeneration, HandoffCommit: rec.HandoffCommit, WorktreeID: rec.WorktreeID, ConfirmationID: result.Confirmation.ConfirmationID}
	return req, nil
}

func (s *SharedHost) ScheduledExecution(ctx context.Context, dir string, o api.StartOrder, start SharedStart) (SharedExecution, error) {
	var prior sharedRun
	var found bool
	err := s.withSharedLock(ctx, o.TaskID, func(view api.TaskHandoffView, root string) error {
		run, ok, err := s.loadShared(root, o.TaskID)
		if err != nil {
			return err
		}
		if !ok || run.Phase == "refused" {
			return nil
		}
		if run.Request.StartOrderID != o.ID || run.Request.AuthorizationID != o.AuthorizationID {
			if run.Phase != "claiming" || run.Generation != 0 || view.State != "todo" {
				return sharedConflict()
			}
			previous, err := s.Project.StartOrder(ctx, run.Request.StartOrderID)
			if err != nil || !api.StartOrderFinal(previous.State) || previous.Generation != 0 || previous.TaskID != o.TaskID {
				return errors.Join(err, sharedConflict())
			}
			run.Phase = "refused"
			return s.storeShared(root, run)
		}
		if run.Request.Owner != start.Owner || run.Request.Launcher != start.Launcher || run.Request.Start.ExecResolved != start.Start.ExecResolved || run.Submit != nil || run.Attempt != "" || run.Main != dir {
			return sharedConflict()
		}
		prior, found = run, true
		return nil
	})
	if err != nil {
		return SharedExecution{}, err
	}
	if found {
		if prior.Request.Start.Session != start.Start.Session {
			return SharedExecution{}, sharedConflict()
		}
		return s.RecoverSharedWorktree(ctx, o.TaskID, prior.ExecutionID)
	}
	if o.Generation != 0 {
		return SharedExecution{}, writerUnconfirmed()
	}
	return s.ClaimSharedWorktree(ctx, dir, o.TaskID, start)
}

func (s *SharedHost) ScheduledSession(ctx context.Context, o api.StartOrder) (string, error) {
	var session string
	err := s.withSharedLock(ctx, o.TaskID, func(view api.TaskHandoffView, root string) error {
		run, ok, err := s.loadShared(root, o.TaskID)
		if err != nil {
			return err
		}
		if ok && run.Request.StartOrderID == o.ID && run.Phase != "refused" {
			if run.Attempt != "" || run.Submit != nil {
				return writerUnconfirmed()
			}
			session = run.Request.Start.Session
		}
		return nil
	})
	return session, err
}
