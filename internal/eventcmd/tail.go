package eventcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

var (
	initialReconnectBackoff = 250 * time.Millisecond
	maxReconnectBackoff     = 5 * time.Second
	livePollWait            = 30 * time.Second
)

type tailOptions struct {
	server      string
	projects    []string
	allProjects bool
	types       []string
	task        string
	group       string
	cursor      string
	since       *time.Time
	limit       int
	timeout     int
}

func newTailCommand() *cobra.Command {
	var opts tailOptions
	cmd := &cobra.Command{
		Use:  "tail",
		Args: command.Args(0, 0),
		PreRunE: func(c *cobra.Command, _ []string) error {
			return validateTailOptions(c, opts)
		},
		RunE: func(c *cobra.Command, _ []string) error {
			return runTail(c, opts)
		},
	}
	f := cmd.Flags()
	registerCheckedOnce(f, &opts.server, "server", func(raw string) error {
		_, err := validateServerURL(raw)
		return err
	})
	registerProjectFlag(f, &opts.projects)
	f.BoolVar(&opts.allProjects, "all-projects", false, "")
	registerTypeFlag(f, &opts.types)
	command.OnceNonEmpty(f, &opts.task, "task", "")
	command.OnceNonEmpty(f, &opts.group, "group", "")
	registerCheckedOnce(f, &opts.cursor, "cursor", func(raw string) error {
		if _, _, ok := eventstore.ParseCursor(raw); !ok {
			return command.Usage("events.invalid_cursor", command.Escape(raw))
		}
		return nil
	})
	registerTimestampFlag(f, &opts.since, "since")
	f.Var(&intFlagValue{dst: &opts.limit, flag: "--limit", minVal: 1, errCode: "events.invalid_tail_limit"}, "limit", "")
	f.Var(&intFlagValue{dst: &opts.timeout, flag: "--timeout", minVal: 1, errCode: "events.invalid_timeout"}, "timeout", "")
	return command.Streaming(command.RequireProject(cmd, "project", "all-projects"))
}

func validateTailOptions(c *cobra.Command, opts tailOptions) error {
	if opts.allProjects && len(opts.projects) > 0 {
		return command.Usage("events.project_all_conflict")
	}
	if c.Flags().Changed("cursor") && c.Flags().Changed("since") {
		return command.Usage("events.cursor_since_conflict")
	}
	return nil
}

func matchesClientFilters(ev api.Event, opts tailOptions) bool {
	if opts.task != "" && ev.TaskID != opts.task {
		return false
	}
	if opts.group != "" && ev.GroupID != opts.group {
		return false
	}
	if len(opts.types) > 0 && !api.MatchEventType(ev.Type, opts.types) {
		return false
	}
	return true
}

func retryTransient[T any](ctx context.Context, deadline time.Time, finishOnContext func() error, call func() (T, error)) (T, bool, error) {
	backoff := initialReconnectBackoff
	for {
		if ctx.Err() != nil || (!deadline.IsZero() && !time.Now().Before(deadline)) {
			var zero T
			return zero, false, finishOnContext()
		}
		res, err := call()
		if err == nil {
			return res, true, nil
		}
		if ctx.Err() != nil || (!deadline.IsZero() && !time.Now().Before(deadline)) {
			var zero T
			return zero, false, finishOnContext()
		}
		if !isTransientStreamError(err) {
			var zero T
			return zero, false, command.Exit(command.Fail(err))
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			var zero T
			return zero, false, finishOnContext()
		case <-timer.C:
		}
		backoff = min(backoff*2, maxReconnectBackoff)
	}
}

func runTail(_ *cobra.Command, opts tailOptions) error {
	scope, err := openReadOnlyScope(opts.server, opts.projects, opts.allProjects)
	if err != nil {
		return command.Exit(command.Fail(err))
	}
	scope.client.Retries = 0

	sigCtx, stopSig := tailSignalContext()
	defer stopSig()

	ctx := sigCtx
	var deadline time.Time
	if opts.timeout > 0 {
		deadline = time.Now().Add(time.Duration(opts.timeout) * time.Second)
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(sigCtx, deadline)
		defer cancel()
	}

	var (
		cursor         string
		epoch          string
		lastEmittedSeq uint64
		emitted        int
	)

	finishOnContext := func() error {
		if sigCtx.Err() != nil {
			return nil
		}
		if opts.timeout > 0 && (errors.Is(ctx.Err(), context.DeadlineExceeded) || !time.Now().Before(deadline)) {
			if opts.limit > 0 && emitted < opts.limit {
				return command.Exit(command.FailStatus(3, command.Coded("timeout", errors.New(config.Text("events.tail_timeout", opts.timeout, emitted, opts.limit)))))
			}
			return nil
		}
		return nil
	}

	emitEvent := func(ev api.Event) (bool, error) {
		if !matchesClientFilters(ev, opts) {
			return false, nil
		}
		if ev.Seq <= lastEmittedSeq {
			return false, nil
		}
		if command.JSON() {
			if code := command.Emit(ev); code != 0 {
				return false, command.Exit(code)
			}
		} else {
			if _, err := fmt.Fprintln(os.Stdout, formatTailLine(ev)); err != nil {
				return false, command.Exit(command.Fail(err))
			}
		}
		lastEmittedSeq = ev.Seq
		emitted++
		return opts.limit > 0 && emitted >= opts.limit, nil
	}

	switch {
	case opts.cursor != "":
		cursor = opts.cursor
		epoch, lastEmittedSeq, _ = eventstore.ParseCursor(cursor)
	case opts.since != nil:
		var afterSeq uint64
		var handoffHeadSeq uint64
		for {
			page, ok, callErr := retryTransient(ctx, deadline, finishOnContext, func() (api.EventHistoryPage, error) {
				return scope.history(ctx, api.EventHistoryOptions{
					TaskID:   opts.task,
					GroupID:  opts.group,
					Types:    opts.types,
					Since:    opts.since,
					AfterSeq: afterSeq,
					Order:    "asc",
					Limit:    api.MaxEventLimit,
				})
			})
			if !ok {
				return callErr
			}
			if epoch == "" {
				epoch = page.Epoch
			} else if page.Epoch != "" && page.Epoch != epoch {
				epoch = page.Epoch
				lastEmittedSeq = 0
				afterSeq = 0
				handoffHeadSeq = 0
				command.Notify("event_stream_reset", config.Text("events.stream_reset", eventstore.FormatCursor(page.Epoch, 0)))
				continue
			}
			for _, ev := range page.Events {
				done, emitErr := emitEvent(ev)
				if emitErr != nil {
					return emitErr
				}
				if done {
					return nil
				}
			}
			handoffHeadSeq = page.HeadSeq
			if !page.HasMore || page.NextAfterSeq == 0 {
				break
			}
			afterSeq = page.NextAfterSeq
		}
		if epoch != "" {
			cursor = eventstore.FormatCursor(epoch, handoffHeadSeq)
		}
	default:
		page, ok, callErr := retryTransient(ctx, deadline, finishOnContext, func() (api.EventPage, error) {
			return scope.stream(ctx, api.EventStreamOptions{
				Cursor:  "",
				Wait:    0,
				Limit:   1,
				TaskID:  opts.task,
				GroupID: opts.group,
				Types:   opts.types,
			})
		})
		if !ok {
			return callErr
		}
		cursor = page.Cursor
		epoch, lastEmittedSeq, _ = eventstore.ParseCursor(cursor)
		if !page.Reset {
			for _, ev := range page.Events {
				done, emitErr := emitEvent(ev)
				if emitErr != nil {
					return emitErr
				}
				if done {
					return nil
				}
			}
		}
	}

	for {
		page, ok, callErr := retryTransient(ctx, deadline, finishOnContext, func() (api.EventPage, error) {
			wait := livePollWait
			if opts.timeout > 0 {
				rem := time.Until(deadline)
				if rem <= 0 {
					return api.EventPage{}, context.DeadlineExceeded
				}
				secs := max(int(rem/time.Second), 1)
				wait = min(wait, time.Duration(secs)*time.Second)
			}
			return scope.stream(ctx, api.EventStreamOptions{
				Cursor:  cursor,
				Wait:    wait,
				Limit:   api.DefaultEventLimit,
				TaskID:  opts.task,
				GroupID: opts.group,
				Types:   opts.types,
			})
		})
		if !ok {
			return callErr
		}
		if page.Reset {
			if page.Cursor != "" {
				cursor = page.Cursor
				if newEpoch, newSeq, ok := eventstore.ParseCursor(cursor); ok {
					epoch, lastEmittedSeq = newEpoch, newSeq
				}
			}
			command.Notify("event_stream_reset", config.Text("events.stream_reset", cursor))
			continue
		}
		for _, ev := range page.Events {
			done, emitErr := emitEvent(ev)
			if emitErr != nil {
				return emitErr
			}
			if done {
				return nil
			}
		}
		if page.Cursor != "" {
			cursor = page.Cursor
		}
	}
}
