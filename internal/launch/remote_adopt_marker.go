package launch

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientadoption"
	"github.com/dualface/kander/v2/internal/terminal"
)

// repairRemoteAdoptSession orders the non-atomic writes so a retry can prove
// any completed step. It never treats a pane marker alone as proof of a bare
// session, or replaces a marker that belongs to another session.
func repairRemoteAdoptSession(ctx context.Context, cfg *config.Config, cwd string, service *remote.Session, state api.ExecutionState, credential *remote.Credential, protocol *adoptionProtocol) error {
	task, window := credential.TaskID, credential.Window
	cardSession := board.MetadataFrom(state.Task.Text, board.FieldSession)
	behind := credential.Session != cardSession
	withoutPane := func() error {
		if !protocol.advance(clientadoption.WithoutPane{Behind: behind}) {
			return launchError("launch.start_identity_changed")
		}
		return nil
	}
	backend, address, ok := terminal.ParseWindow(window)
	if credential.AgentPID > 0 || !ok || !backend.Capabilities().PaneMetadata {
		return withoutPane()
	}
	parsed := parseSessionValue(cardSession)
	if parsed == nil {
		return launchError("launch.start_identity_changed")
	}
	stop := t("launch.unmarked_executor_stop_first", window)
	reference := parsed.Reference
	if reference == "" {
		provider, err := sessionProviderOf(cfg, parsed.Agent)
		if err != nil {
			return launchError("launch.adopt_session_scan_failed", task, err.Error(), stop)
		}
		if !provider.Resumable() && !sessionDiscovers(provider) {
			return withoutPane()
		}
		repairer, ok := provider.(sessionMarkerRepairer)
		if !ok {
			return launchError("launch.adopt_unmarked_pane", task, stop)
		}
		reference, err = scanRemoteAdoptSession(ctx, repairer, service, *credential, state, cwd, stop)
		if err != nil {
			return err
		}
	}
	conn, facts, err := probeRemoteAdoptPane(ctx, backend, address.Pane)
	if err != nil {
		return launchError("launch.adopt_marker_write_failed", task, window, err.Error(), stop)
	}
	bare := parsed.Reference == ""
	if !protocol.advance(clientadoption.InspectPane{
		Empty: facts.SessionMarker == "", MarkerSame: facts.SessionMarker == reference, Bare: bare, Behind: behind,
	}) {
		return launchError("launch.adopt_marker_conflict", task, window, stop)
	}
	if protocol.Phase == clientadoption.ProtocolPhaseChecked {
		return nil
	}
	if _, err := recheckRemoteAdoption(ctx, service, *credential, state, cardSession, true); err != nil {
		return err
	}
	if protocol.Phase == clientadoption.ProtocolPhaseMarkerBare || protocol.Phase == clientadoption.ProtocolPhaseMarkerKnown {
		if !protocol.advance(clientadoption.PaneMarker{Bare: bare}) {
			return launchError("launch.start_identity_changed")
		}
		if err := backend.SetSessionMarker(conn, address.Pane, reference); err != nil {
			return launchError("launch.adopt_marker_write_failed", task, window, err.Error(), stop)
		}
		if !command.JSON() {
			fmt.Println(t("launch.adopt_marker_written", task, window, reference))
		}
	}
	if protocol.Phase == clientadoption.ProtocolPhaseSession {
		if !protocol.advance(clientadoption.ServerSession{}) {
			return launchError("launch.start_identity_changed")
		}
		cardSession = (AgentSession{Agent: parsed.Agent, Reference: reference}).Render()
		update := api.ExecutionUpdate{Action: api.ExecutionSession, SessionBefore: credential.Session, SessionAfter: cardSession}
		if _, err := service.Project.Execution(ctx, client.NewKey(), task, update, *credential.Claim()); err != nil {
			return err
		}
	}
	if protocol.Phase == clientadoption.ProtocolPhaseCredential {
		if !protocol.advance(clientadoption.LocalCredential{}) {
			return launchError("launch.start_identity_changed")
		}
		updated := *credential
		updated.Session = cardSession
		if err := remote.WriteCredential(service.Home, updated); err != nil {
			return err
		}
		*credential = updated
		_ = startRemoteWorker(service.Home)
	}
	return nil
}

func probeRemoteAdoptPane(ctx context.Context, backend terminal.Backend, pane string) (terminal.Conn, terminal.PaneFacts, error) {
	program, err := lookPath(backend.Executable())
	if err != nil {
		return terminal.Conn{}, terminal.PaneFacts{}, err
	}
	probeCtx, cancel := probe.WithDefaultTimeout(ctx)
	defer cancel()
	conn := terminal.Conn{Program: program, Run: terminal.ProbeRunner}
	facts, err := backend.PaneFacts(probeCtx, conn, pane)
	if err == nil && facts.Gone {
		err = launchError("launch.pane_does_not_exist_2", pane)
	}
	// SetSessionMarker has no context parameter. Keep its runner within the
	// adoption deadline as well as the default terminal probe budget.
	conn.Run = func(_ context.Context, program string, args []string) (probe.Result, error) {
		markerCtx, cancel := probe.WithDefaultTimeout(ctx)
		defer cancel()
		return terminal.ProbeRunner(markerCtx, program, args)
	}
	return conn, facts, err
}

func scanRemoteAdoptSession(ctx context.Context, repairer sessionMarkerRepairer, service *remote.Session, credential remote.Credential, state api.ExecutionState, cwd, stop string) (string, error) {
	task := credential.TaskID
	candidates, err := proveLaunchSession(ctx, repairer, service, credential, board.MetadataFrom(state.Task.Text, board.FieldStartedAt), cwd)
	if err != nil {
		return "", launchError("launch.adopt_session_scan_failed", task, err.Error(), stop)
	}
	if !adoptionAllows(clientadoption.Candidate{Unique: len(candidates) == 1, Nonempty: len(candidates) > 0 && candidates[0] != ""}) {
		return "", launchError("launch.adopt_session_unproven", task, strconv.Itoa(len(candidates)), stop)
	}
	return candidates[0], nil
}

// proveLaunchSession lists the sessions that the launch of the credential's
// execution may have created: those the provider finds in the launch
// directory, created no earlier than the card's STARTED_AT allows, whose first
// user message is this task's instruction. Exactly one candidate proves the
// session. Adoption and the native resume of a bare session share it, so both
// prove a session under the same conditions.
func proveLaunchSession(ctx context.Context, repairer sessionMarkerRepairer, service *remote.Session, credential remote.Credential, startedAt, cwd string) ([]string, error) {
	floor, err := remoteAdoptSessionFloor(startedAt)
	if err != nil {
		return nil, err
	}
	launchDir := credential.Worktree
	var taskFile string
	if launchDir == "" {
		launchDir = remote.ProjectDir(cwd)
		// A shared directory can hold older rollouts from this task or
		// the same task ID in another project. Only the task file in the
		// current execution's prompt distinguishes them.
		taskFile, err = service.TaskLaunchFile(ctx, credential)
		if err != nil {
			return nil, err
		}
		if taskFile == "" {
			return nil, errors.New(t("launch.adopt_launch_receipt_missing"))
		}
	}
	scan, err := repairer.AdoptionScan(credential.TaskID, launchDir, taskFile, floor)
	if err != nil {
		return nil, err
	}
	return scan.Candidates(ctx)
}

func remoteAdoptSessionFloor(startedAt string) (time.Time, error) {
	start, err := time.ParseInLocation("2006-01-02 15:04", startedAt, time.Local)
	if err != nil {
		return time.Time{}, err
	}
	// The card stores a server wall-clock time but relays no time zone.
	return start.Add(-codexRolloutNameSkew), nil
}

func recheckRemoteAdoption(ctx context.Context, service *remote.Session, credential remote.Credential, before api.ExecutionState, expectedSession string, beforeRepair bool) (api.ExecutionState, error) {
	current, err := service.Project.ExecutionState(ctx, credential.TaskID, *credential.Claim())
	key := "launch.adopt_changed_after_marker"
	if beforeRepair {
		key = "launch.adopt_changed_before_marker"
	}
	if err != nil {
		code, detail := command.Describe(err)
		message := t(key, credential.TaskID) + "\n" + detail
		return api.ExecutionState{}, &command.Failure{Code: code, Message: message, Err: err}
	}
	if !adoptionAllows(clientadoption.VerifySession{
		Record: current.Record.ID == before.Record.ID, Status: current.Record.Status == before.Record.Status,
		Card: current.Task.State == before.Task.State, Before: beforeRepair, Revision: current.Task.Revision == before.Task.Revision,
		Owner:       board.MetadataFrom(current.Task.Text, board.FieldOwner) == before.Record.Owner,
		SessionSame: board.MetadataFrom(current.Task.Text, board.FieldSession) == expectedSession,
		WindowSame:  board.MetadataFrom(current.Task.Text, board.FieldWindow) == credential.Window,
	}) {
		return api.ExecutionState{}, launchError(key, credential.TaskID)
	}
	return current, nil
}
