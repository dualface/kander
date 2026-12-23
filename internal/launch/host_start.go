package launch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

const hostStartDefaultTimeout = 300

const hostStartPoll = 20 * time.Second

func takeStartOrder() string {
	order := os.Getenv(process.EnvStartOrder)
	_ = os.Unsetenv(process.EnvStartOrder)
	if order != "" && !api.ValidIdentity(order) {
		return ""
	}
	return order
}

func takeStartAuth() string {
	auth := os.Getenv(process.EnvStartAuth)
	_ = os.Unsetenv(process.EnvStartAuth)
	if auth != "" && !api.ValidIdentity(auth) {
		return ""
	}
	return auth
}

func runHostStart(host, agent, launcher string, timeout float64, task string) int {
	home, err := remote.Home()
	if err != nil {
		return fail(err)
	}
	self, err := remote.HostName(home)
	if err != nil {
		return fail(err)
	}
	if host == self {
		return runStart(agent, launcher, []string{task})
	}
	cfg, err := config.Load(false)
	if err != nil {
		return fail(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), remoteCall)
	session, err := remote.Open(ctx, cfg, cwd)
	cancel()
	if err != nil {
		return fail(err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), remoteCall)
	shown, err := session.Project.Show(ctx, task)
	cancel()
	if err != nil {
		return fail(err)
	}
	if remote.SharedCard(shown) {
		return fail(launchError("launch.handoff_start_not_enabled", shown.TaskID))
	}
	if board.IsLegacyGroupCard(shown.Text) {
		return fail(errors.New(config.LegacyGroupConversionPrompt("", session.Info.Name, legacyGroupIDsForTask(shown.TaskID, shown.Text))))
	}
	effCfg := *cfg
	if mode := session.BranchMode(); mode != "" {
		effCfg.Git.BranchMode = mode
	}
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Minute)
	prereqCheck, err := session.VerifyStandalonePrerequisites(ctx, cwd, &effCfg, shown)
	cancel()
	if err != nil {
		return fail(err)
	}
	if session.Client.Protocol() < api.PrerequisiteProtocolVersion {
		prereqCheck = nil
	}
	ctx, cancel = context.WithTimeout(context.Background(), remoteCall)
	order, err := session.Project.CreateStartOrder(ctx, client.NewKey(), api.NewStartOrder{TaskID: task, Host: host, Agent: agent, Launcher: launcher, PrerequisiteCheck: prereqCheck})
	cancel()
	if err != nil {
		return fail(remote.HostRouteError(err))
	}
	if !command.JSON() {
		fmt.Fprintln(os.Stderr, t("host.order_created", order.ID, order.TargetHost, order.TaskID))
	}
	order, err = waitStartOrder(session.Project, order, time.Duration(timeout*float64(time.Second)))
	if err != nil {
		return fail(err)
	}
	return startOrderExit(order)
}

func waitStartOrder(project remote.ProjectService, order api.StartOrder, timeout time.Duration) (api.StartOrder, error) {
	deadline := time.Now().Add(timeout)
	cursor := ""
	for !api.StartOrderFinal(order.State) {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return order, nil
		}
		wait := min(remaining, hostStartPoll)
		ctx, cancel := context.WithTimeout(context.Background(), wait+remoteCall)
		page, err := project.Events(ctx, cursor, wait)
		cancel()
		if err == nil {
			cursor = page.Cursor
		} else if !client.IsUnreachable(err) {
			return order, err
		} else {
			time.Sleep(min(time.Second, max(time.Until(deadline), 0)))
		}
		ctx, cancel = context.WithTimeout(context.Background(), remoteCall)
		current, err := project.StartOrder(ctx, order.ID)
		cancel()
		if err == nil {
			order = current
		} else if !client.IsUnreachable(err) {
			return order, err
		}
	}
	return order, nil
}

func startOrderExit(order api.StartOrder) int {
	status := 0
	switch {
	case !api.StartOrderFinal(order.State):
		status = 3
	case order.State != api.StartOrderStarted:
		status = 1
	}
	if command.JSON() {
		return command.ResultStatus(order, status)
	}
	switch status {
	case 0:
		fmt.Fprintln(os.Stdout, t("host.order_started", order.TaskID, order.TargetHost, order.Generation, order.Window))
	case 1:
		code, message := "", ""
		if order.Reason != nil {
			code, message = order.Reason.Code, order.Reason.Message
		}
		fmt.Fprintln(os.Stderr, t("host.order_finished", order.ID, order.State, code, message))
	default:
		fmt.Fprintln(os.Stderr, t("host.order_timeout", order.ID, order.State))
	}
	return status
}
