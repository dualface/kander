package worker

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

type handoffJob struct {
	registration remote.ProjectRegistration
	execution    string
	finish       bool
}

func (h *hostAgent) recoverHandoffs(ctx context.Context, record remote.HostRecord) {
	var jobs []handoffJob
	for _, registration := range record.Projects {
		pending, err := remote.PendingScheduledHandoffs(h.o.Home, registration)
		if err != nil {
			h.log.Warn("scheduled handoff scan failed", "project", registration.Project, "error", err)
			continue
		}
		for _, execution := range pending {
			jobs = append(jobs, handoffJob{registration, execution, false})
		}
		finishes, err := remote.PendingScheduledFinishes(h.o.Home, registration)
		if err != nil {
			h.log.Warn("scheduled finish scan failed", "project", registration.Project, "error", err)
		}
		for _, execution := range finishes {
			jobs = append(jobs, handoffJob{registration, execution, true})
		}
	}
	for range jobs {
		h.mu.Lock()
		if h.paused != nil || len(h.handoffs) >= 4 || ctx.Err() != nil {
			h.mu.Unlock()
			return
		}
		job := jobs[h.handoffOffset%len(jobs)]
		h.handoffOffset = (h.handoffOffset + 1) % len(jobs)
		if h.handoffs[job] {
			h.mu.Unlock()
			continue
		}
		if h.handoffs == nil {
			h.handoffs = make(map[handoffJob]bool)
		}
		h.handoffs[job] = true
		h.mu.Unlock()
		h.wg.Go(func() {
			defer func() { h.mu.Lock(); delete(h.handoffs, job); h.mu.Unlock() }()
			call, cancel := context.WithTimeout(ctx, 3*time.Minute)
			defer cancel()
			if err := h.retryHandoff(call, job, record); err != nil && ctx.Err() == nil {
				h.log.Warn("scheduled handoff remains pending", "execution", job.execution, "error", err)
			}
		})
	}
}

func (h *hostAgent) retryHandoff(ctx context.Context, job handoffJob, record remote.HostRecord) error {
	reg := job.registration
	s, _, err := remote.OpenRegistered(ctx, h.o.Home, reg)
	if err != nil {
		return err
	}
	if err := remote.CheckRegistration(ctx, s.Client, reg, h.o.Home); err != nil {
		return err
	}
	scan, _ := record.ScanOf(reg.ServerURL, reg.EffectiveProjectID())
	env := process.DaemonEnvironmentOf(startEnvironment(h.o.Home, "", record, scan, process.Environ(), h.env.source()))
	var root string
	for _, entry := range env {
		if v, ok := strings.CutPrefix(entry, "XDG_CONFIG_HOME="); ok {
			root = v
		}
	}
	var shared *remote.SharedHost
	if root == "" {
		shared, err = s.ScheduledSharedHost(reg.Root)
	} else {
		shared, err = s.ScheduledSharedHostAt(reg.Root, root)
	}
	if err != nil {
		return err
	}
	if job.finish {
		return shared.RetryScheduledFinish(ctx, job.execution, func(task string) error {
			exe, err := h.o.StartExecutable()
			if err != nil {
				return err
			}
			cmd := exec.CommandContext(ctx, exe, "start", "recover", task)
			cmd.Dir = reg.Root
			cmd.Env = env
			return cmd.Run()
		})
	}
	return shared.SubmitScheduledHandoff(ctx, job.execution)
}
