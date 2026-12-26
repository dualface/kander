package worker

import (
	"context"
	"errors"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
)

type hostCheck struct {
	server string
	check  api.StartCheck
}

func (h *hostAgent) takeChecks(ctx context.Context, c *client.Client, checks []api.StartCheck) {
	for _, check := range checks {
		key := hostCheck{c.ServerURL(), check}
		h.mu.Lock()
		if h.checking == nil {
			h.checking = map[hostCheck]bool{}
		}
		if h.paused != nil || len(h.checking) >= 8 {
			h.mu.Unlock()
			return
		}
		if h.checking[key] {
			h.mu.Unlock()
			continue
		}
		h.checking[key] = true
		h.mu.Unlock()
		h.wg.Go(func() {
			defer func() { h.mu.Lock(); delete(h.checking, key); h.mu.Unlock() }()
			checkCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
			defer cancel()
			project := c.Project(check.ProjectID)
			req, err := h.prepareOrder(checkCtx, c, check)
			if err == nil {
				_, err = project.CreateStartOrder(checkCtx, client.NewKey(), req)
			}
			if err == nil || ctx.Err() != nil {
				return
			}
			code := "host_check_failed"
			var reason *api.Error
			if errors.As(err, &reason) && api.ValidIdentity(reason.Code) {
				code = reason.Code
			}
			h.log.Warn("scheduled start check failed", "task", check.TaskID, "code", code)
			reportCtx, stop := context.WithTimeout(ctx, 30*time.Second)
			defer stop()
			_, err = project.ReportStartCheckFailure(reportCtx, client.NewKey(), check.AuthorizationID, api.StartCheckFailure{TaskID: check.TaskID, Attempt: check.Attempt, Code: code})
			if err != nil && !api.IsCode(err, api.CodeStartOrderRefused) {
				h.log.Warn("schedule check failure could not be reported", "task", check.TaskID, "error", err)
			}
		})
	}
}

func (h *hostAgent) prepareOrder(ctx context.Context, c *client.Client, check api.StartCheck) (api.NewStartOrder, error) {
	record, err := remote.ReadHostRecord(h.o.Home)
	if err != nil {
		return api.NewStartOrder{}, err
	}
	reg, found := registrationFor(record, c, check.ProjectID)
	if !found {
		return api.NewStartOrder{}, &api.Error{Code: api.CodeHostProjectMissing}
	}
	if err := remote.CheckRegistration(ctx, c, reg, h.o.Home); err != nil {
		return api.NewStartOrder{}, err
	}
	session, cfg, err := remote.OpenRegistered(ctx, h.o.Home, reg)
	if err != nil {
		return api.NewStartOrder{}, err
	}
	return session.PrepareScheduledStart(ctx, reg.Root, cfg, check)
}
