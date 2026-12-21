package launch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

type scheduleOptions struct {
	host, agent, launcher, confirm, by, source, decision, reason string
	retry, candidate, verification, via                          string
}

func addScheduleCommands(root *cobra.Command) {
	for _, name := range []string{"plan", "authorize", "status", "report", "recover", "revoke"} {
		var o scheduleOptions
		c := command.RequireProject(&cobra.Command{Use: name + " <task-id>", Args: command.Args(1, 1)})
		switch name {
		case "plan", "authorize":
			c.Use = name + " <task-id>..."
			c.Args = command.Args(1, -1)
			AddAgentFlags(c, &o.agent, &o.launcher)
			command.OnceNonEmpty(c.Flags(), &o.host, "host", "")
			if name == "authorize" {
				command.OnceNonEmpty(c.Flags(), &o.confirm, "confirm", "")
				command.OnceNonEmpty(c.Flags(), &o.decision, "decision", "")
				command.OnceNonEmpty(c.Flags(), &o.by, "by", "")
				command.OnceNonEmpty(c.Flags(), &o.source, "source", "")
				c.PreRunE = func(c *cobra.Command, _ []string) error {
					return command.Required(c, "confirm", "decision", "by", "source")
				}
			}
		case "revoke":
			c.Use = "revoke <authorization-id>"
			command.OnceNonEmpty(c.Flags(), &o.reason, "reason", "")
			c.PreRunE = func(c *cobra.Command, _ []string) error { return command.Required(c, "reason") }
		case "recover":
			command.OnceNonEmpty(c.Flags(), &o.retry, "retry-attempt", "")
			command.OnceNonEmpty(c.Flags(), &o.candidate, "candidate", "")
			command.OnceNonEmpty(c.Flags(), &o.verification, "verification", "")
			command.OnceNonEmpty(c.Flags(), &o.via, "via", "")
			c.PreRunE = func(c *cobra.Command, _ []string) error {
				if o.retry != "" && (o.via != "" || o.candidate != "" || !api.ValidIdentity(o.retry)) || o.candidate == "" && o.verification != "" || o.candidate != "" && (o.verification == "" || !api.CommitSHA(o.candidate)) || o.via != "" && !api.CommitSHA(o.via) {
					return command.Usage("handoff.verify")
				}
				return nil
			}
		}
		c.RunE = func(c *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(c.Context(), 5*time.Minute)
			defer cancel()
			if o.retry != "" {
				ctx = c.Context()
			}
			data, text, err := o.run(ctx, name, args)
			if err != nil {
				return command.Exit(fail(err))
			}
			if command.JSON() {
				return command.Exit(command.Result(data))
			}
			fmt.Fprintln(os.Stdout, text)
			return nil
		}
		root.AddCommand(c)
	}
}

func (o scheduleOptions) run(ctx context.Context, name string, ids []string) (any, string, error) {
	cfg, err := config.Load(false)
	if err != nil {
		return nil, "", err
	}
	dir, err := os.Getwd()
	if err != nil {
		return nil, "", err
	}
	s, err := remote.OpenWith(ctx, cfg, dir, remote.OpenOptions{SkipWorkerStart: true})
	if err != nil {
		return nil, "", err
	}
	if s.Client.Protocol() < api.FinishProtocolVersion {
		return nil, "", launchError("handoff.upgrade")
	}
	id := ids[0]
	switch name {
	case "plan", "authorize":
		plan, err := schedulePlan(ctx, s, cfg, ids, o.host, o.agent, o.launcher)
		if err != nil {
			return nil, "", err
		}
		if name == "plan" {
			return plan, plan.Text(), nil
		}
		if o.confirm != plan.Digest {
			return nil, "", launchError("handoff.confirm")
		}
		if plan.Request.TargetClientID == s.Client.ClientID() {
			if notice, err := remote.EnsureWorkerChecked(s.Home); err != nil {
				return nil, "", err
			} else if notice != "" {
				command.Notify("worker", notice)
			}
		}
		a, err := plan.authorize(ctx, s, o.confirm, o.by, o.source, o.decision)
		if err == nil {
			captureOriginTerminalContext(ctx, s, a)
		}
		return a, t("handoff.granted", a.ID, a.TargetHost, strings.Join(ids, ", ")), err
	case "revoke":
		a, err := s.Client.Project(s.Info.ID).RevokeStartAuthorization(ctx, client.NewKey(), id, api.RevokeStartAuthorization{Reason: o.reason, RevokedBy: remote.GitSubmitter(ctx)})
		if err == nil {
			_ = remote.DeleteAuthTerminalContext(s.Home, id)
		}
		return a, a.ID + " · " + a.Status, err
	}
	v, err := s.Project.TaskHandoff(ctx, id)
	if err != nil {
		return nil, "", err
	}
	switch name {
	case "report":
		if v.Finish == nil {
			return nil, "", launchError("handoff.pending_report", id)
		}
		return v.Finish, v.Finish.Report, nil
	case "recover":
		if os.Getenv(remote.EnvExecutionID) != "" || os.Getenv(remote.EnvCoordinatorExecutionID) != "" {
			return nil, "", launchError("remote.shared_conflict")
		}
		host, err := s.ScheduledSharedHost(dir)
		if err != nil {
			return nil, "", err
		}
		if o.retry != "" {
			if v.Flow == nil || v.Flow.Start == nil || v.Flow.Start.State != board.ScheduleConfirmed || v.Flow.Status != board.AuthorizationStatusActive || v.State != "working" || v.Role == board.HandoffRoleStandalone {
				return nil, "", launchError("remote.shared_conflict")
			}
			order, err := s.Project.StartOrder(ctx, v.Flow.Start.OrderID)
			if err != nil {
				return nil, "", err
			}
			if err := runScheduledWriter(ctx, s, cfg, dir, order.ID, id, order.Agent, o.retry); err != nil {
				return nil, "", err
			}
			after, err := s.Project.TaskHandoff(ctx, id)
			if err != nil {
				return nil, "", err
			}
			return after, remote.FlowText(after.Flow), nil
		}
		if v.Role != board.HandoffRoleTail {
			if v.Role == board.HandoffRoleStandalone || v.State != "working" || o.via != "" || o.candidate != "" {
				return nil, "", launchError("remote.shared_conflict")
			}
			status, err := host.InspectSharedWorktree(ctx, id)
			if err != nil {
				return nil, "", err
			}
			if status.Pending != nil {
				_, err = host.RecoverHandoff(ctx, id)
			} else {
				err = host.SubmitScheduledHandoff(ctx, status.ExecutionID)
			}
			if err != nil {
				return nil, "", err
			}
			after, err := s.Project.TaskHandoff(ctx, id)
			if err != nil {
				return nil, "", err
			}
			if after.Record == nil || after.Record.FromExecutionID != status.ExecutionID {
				return nil, "", launchError("remote.shared_stop_required")
			}
			return after, after.State + " → " + after.OutgoingTaskID, nil
		}
		finish, err := finishScheduledTail(ctx, host, cfg, id, o)
		if err != nil && finish.Report != "" {
			command.Notify("handoff_report", finish.Report)
		}
		return finish, finish.Report, err
	}
	if v.Flow != nil && v.Flow.Role != board.HandoffRoleStandalone && v.State == "working" && v.Flow.Start != nil && v.Flow.Start.Reason != "" {
		if host, err := s.ScheduledSharedHost(dir); err == nil {
			if st, err := host.InspectSharedWorktree(ctx, id); err == nil && st.Phase == "drained" && st.Attempt != "" && st.Pending == nil {
				if v.Flow.Status == board.AuthorizationStatusActive && (v.Flow.Start.Reason == "writer_failed" || v.Flow.Start.Reason == api.CodeStopWriteRequired || v.Flow.Start.Reason == "delivery_pending") {
					v.RetryAttempt = st.Attempt
					if v.Flow.Start.Reason != "delivery_pending" {
						v.Flow.Action = "kander start recover " + v.TaskID + " --retry-attempt " + st.Attempt
					}
				}
			}
		}
	}
	b, err := json.MarshalIndent(v, "", "  ")
	return v, string(b), err
}
