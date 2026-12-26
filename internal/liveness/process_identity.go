package liveness

import (
	"context"
	"errors"
	"strconv"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal/direct"
)

type executionReaderKey struct{}

type ExecutionReader func(context.Context, board.Entry) (board.ExecutionView, error)

func WithExecutionReader(ctx context.Context, reader ExecutionReader) context.Context {
	return context.WithValue(ctx, executionReaderKey{}, reader)
}

func WithExecutionView(ctx context.Context, view board.ExecutionView) context.Context {
	return WithExecutionReader(ctx, func(context.Context, board.Entry) (board.ExecutionView, error) {
		return view, nil
	})
}

func readExecutionFromContext(ctx context.Context, entry board.Entry) (board.ExecutionView, error) {
	if reader, ok := ctx.Value(executionReaderKey{}).(ExecutionReader); ok && reader != nil {
		return reader(ctx, entry)
	}
	return board.ExecutionView{}, nil
}

var processProbe = struct {
	supported func() bool
	boot      func() (string, error)
	observe   func(context.Context, int) (process.ProcessFacts, error)
}{
	supported: func() bool { return process.ProcessIdentitySupported },
	boot:      process.BootIdentity,
	observe:   process.ObserveProcess,
}

func classifyProcess(ctx context.Context, entry board.Entry, text string, session TaskSession, window string) Report {
	done := func(status, detail string) Report {
		return report(entry, &session, status, window, window, detail, "")
	}
	failed := func(err error) Report {
		if errors.Is(err, process.ErrProcessDenied) || errors.Is(err, process.ErrProcessUnsupported) {
			return done(Unprobeable, t("liveness.process_probe_denied", probe.FailureDetail(err)))
		}
		return done(Unknown, probe.FailureDetail(err))
	}
	view, err := readExecutionFromContext(ctx, entry)
	if err != nil {
		return failed(err)
	}
	if !view.Exists || view.Record.Process == nil {
		if view.Stored {
			return done(Unknown, t("liveness.process_identity_unrecorded"))
		}
		return done(Unknown, t("liveness.process_identity_legacy"))
	}
	recorded := *view.Record.Process
	if !processProbe.supported() {
		return done(Unprobeable, t("liveness.process_platform_unsupported"))
	}
	boot, err := processProbe.boot()
	if err != nil {
		return failed(err)
	}
	if !process.SameBoot(recorded.BootID, boot) {
		return done(Stopped, t("liveness.process_rebooted"))
	}
	agent, err := processProbe.observe(ctx, recorded.AgentPID)
	if errors.Is(err, process.ErrProcessGone) {
		return done(Stopped, t("liveness.process_exited", strconv.Itoa(recorded.AgentPID)))
	}
	if err != nil {
		return failed(err)
	}
	if agent.Start != recorded.AgentStart {
		return done(Stopped, t("liveness.process_pid_reused", strconv.Itoa(recorded.AgentPID)))
	}
	if recorded.Executable != "" && agent.Executable != recorded.Executable {
		return done(IdentityMismatch, t("liveness.process_executable_mismatch", recorded.Executable, agent.Executable))
	}
	if view.Record.Owner != board.MetadataFrom(text, board.FieldOwner) || view.Record.Cycle != board.ExecutionCycle(entry, text) {
		return done(IdentityMismatch, t("liveness.process_card_transferred"))
	}
	alive := t("liveness.process_identity_matches", strconv.Itoa(recorded.AgentPID))
	if recorded.Launcher != direct.Foreground {
		return done(Alive, alive)
	}
	starter, err := processProbe.observe(ctx, recorded.KanderPID)
	switch {
	case errors.Is(err, process.ErrProcessGone):
		return done(AliveOrphaned, t("liveness.process_starter_gone", strconv.Itoa(recorded.KanderPID)))
	case err != nil:
		return failed(err)
	case starter.Start != recorded.KanderStart || agent.ParentPID != recorded.KanderPID:
		return done(AliveOrphaned, t("liveness.process_starter_gone", strconv.Itoa(recorded.KanderPID)))
	}
	return done(Alive, alive)
}
