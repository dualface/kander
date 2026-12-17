package launch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/remote"
)

type DispatchOptions struct {
	ID, Kind, Base, EvidenceFile string
	Decision                     string
	Takeover                     bool
}

func DispatchInstruction(paths config.InstallPaths, d board.Dispatch) (string, error) {
	source := ""
	if w := d.Input.Evidence.WrapUp; w != nil {
		source = w.Git.SourceCommit
	}
	text, err := render(paths, "dispatch.md", map[string]any{
		"Command":       commandName,
		"TaskID":        d.Input.TaskID,
		"DispatchID":    d.Input.ID,
		"Epoch":         d.Authorization.Epoch,
		"Kind":          d.Input.Kind,
		"SourceCommit":  source,
		"PhaseSnippets": phaseSnippets(paths, dispatchSnippets(d.Input.Kind)...),
	})
	if err != nil {
		return "", err
	}
	return text + "\n" + board.DispatchEvidenceInstruction(d), nil
}

func DispatchObservation(ctx context.Context, s board.Snapshot) liveness.Report {
	reports := liveness.ClassifyTasksContext(ctx, []liveness.TaskInput{{Entry: s.Entry, Text: s.Text}}, liveness.BatchOptions{})
	return reports[0]
}

type dispatchArguments struct {
	action   string
	args     []string
	decision string
}

func dispatchProposalKey(task, dispatch string) string {
	digest := sha256.Sum256([]byte(task + "\x00" + dispatch))
	return "dispatch-proposal-" + hex.EncodeToString(digest[:])
}

func runRemoteDispatch(a dispatchArguments, cfg *config.Config) int {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var input board.DispatchInput
	if a.action == "prepare" {
		data, err := command.ReadInput(a.args[0], command.MaxJSONInputBytes)
		if err != nil {
			return fail(err)
		}
		if err := board.DecodeReviewJSON(data, &input); err != nil {
			return fail(err)
		}
		if input.Kind == "check-integration" {
			return runIntegrationPreflight(ctx, cfg, a.args[0], input)
		}
	}
	if a.action == "authorize-wrap-up" && command.IsStdinPath(a.args[0]) {
		if _, err := command.ReadInput(a.args[0], command.MaxJSONInputBytes); err != nil {
			return fail(err)
		}
	}
	ctx, session, cwd, finishOperation, err := openRemoteOperation(ctx, cfg)
	if err != nil {
		return fail(err)
	}
	defer finishOperation()
	args := a.args
	if a.action == "show" {
		value, err := session.Project.Dispatch(ctx, args[0], args[1])
		if err != nil {
			return fail(err)
		}
		return command.Object(value)
	}
	var task string
	logical := remote.DispatchProposal(input)
	var act api.DispatchCommand
	action := a.action
	switch action {
	case "prepare":
		task = input.TaskID
		if recovered, found, err := session.RecoverRequest(ctx, logical); err != nil {
			return fail(err)
		} else if found {
			return command.Object(recovered)
		}
		if input.ID == "" {
			input.ID, err = board.NewDispatchID()
			if err != nil {
				return fail(err)
			}
		}
		act.Input = &input
	case "fail", "cancel":
		task, act.DispatchID, act.Reason, act.Decision = args[0], args[1], args[3], a.decision
		act.Revision, err = strconv.ParseUint(args[2], 10, 64)
		if err != nil {
			return fail(err)
		}
		act.State = board.DispatchFailed
		if action == "cancel" {
			act.State = board.DispatchCancelled
		}
		action = "end"
	case "settle":
		task, act.DispatchID = args[0], args[1]
		act.Revision, err = strconv.ParseUint(args[2], 10, 64)
		if err != nil {
			return fail(err)
		}
	case "authorize-wrap-up":
		data, err := command.ReadInput(args[0], command.MaxJSONInputBytes)
		if err != nil {
			return fail(err)
		}
		var input WrapUpRequest
		if err := board.DecodeReviewJSON(data, &input); err != nil {
			return fail(err)
		}
		value, err := authorizeRemoteWrapUp(ctx, session, cwd, input)
		if err != nil {
			return fail(err)
		}
		return command.Object(value)
	}
	current, err := session.Project.Show(ctx, task)
	if err != nil {
		return fail(err)
	}
	act.CardRevision = current.Revision
	if action == "prepare" {
		if err := completeRemoteDispatchInput(ctx, session, cwd, current, act.Input); err != nil {
			return fail(err)
		}
	}
	credential, found, err := session.Credential(current.TaskID)
	if err != nil {
		return fail(err)
	}
	if !found || current.Claim == nil || current.Claim.ClientID != session.Client.ClientID() || current.Claim.ExecutionID != credential.ExecutionID {
		if act.Input == nil || current.Claim == nil {
			return fail(&api.Error{Code: api.CodeHeldByOther, Message: config.Text("remote.dispatch_holder_required")})
		}
		previous, err := session.Project.Requests(ctx, current.TaskID)
		if err != nil {
			return fail(err)
		}
		for _, candidate := range previous {
			if candidate.Dispatch == nil || candidate.Dispatch.ID != act.Input.ID {
				continue
			}
			stored := *candidate.Dispatch
			if candidate.AcceptWithin != 0 && act.Input.CreatedAt.IsZero() && act.Input.ConfirmBy.IsZero() {
				stored.CreatedAt, stored.ConfirmBy = time.Time{}, time.Time{}
			}
			left, _ := json.Marshal(stored)
			right, _ := json.Marshal(act.Input)
			if !bytes.Equal(left, right) {
				return fail(&api.Error{Code: api.CodeIdempotencyMismatch, Message: config.Text("remote.dispatch_proposal_changed")})
			}
			return command.Object(candidate)
		}
		if err := remote.CheckRequestMessage(act.Input.Message); err != nil {
			return fail(err)
		}
		if board.CheckDispatchEvidenceShape(act.Input.Kind, act.Input.Evidence) != nil {
			return fail(&board.Error{Code: "board.dispatch_evidence_invalid", Message: config.Text("remote.dispatch_proposal_shape_" + act.Input.Kind)})
		}
		kind, err := api.DispatchRequestKind(act.Input.Kind)
		if err != nil {
			return fail(err)
		}
		key := dispatchProposalKey(current.TaskID, act.Input.ID)
		request, err := session.SendRequest(ctx, key, current.TaskID, api.NewCollabRequest{
			Kind: kind, Message: act.Input.Message, Dispatch: act.Input,
			CardRevision: current.Revision, TargetGeneration: current.Claim.Generation,
		}, logical)
		if err != nil {
			return fail(err)
		}
		return command.Object(request)
	}
	value, err := session.Project.DispatchAction(ctx, client.NewKey(), current.TaskID, action, act, *credential.Claim())
	if err != nil {
		return fail(err)
	}
	return command.Object(value)
}

func fillWrapUpGitDefaults(dst *board.DispatchIntegration, old board.DispatchIntegration) {
	if dst.ReviewBase == "" {
		dst.ReviewBase = old.ReviewBase
	}
	if dst.ReviewTarget == "" {
		dst.ReviewTarget = old.ReviewTarget
	}
	if dst.VerifiedAt.IsZero() {
		dst.VerifiedAt = old.VerifiedAt
	}
}

func verifyRemoteWrapUpTarget(ctx context.Context, session *remote.Session, cwd string, card api.Task, targetRef string) error {
	target, err := board.IntegrationTargetOf(card.Text)
	if err != nil {
		return err
	}
	var snapshot *api.BranchSnapshot
	if portableTargetNeedsSnapshot(target) {
		if snapshot, err = branchSnapshotOf(ctx, session, card); err != nil {
			return err
		}
	}
	return verifyPortableWrapUpTarget(cwd, target, targetRef, snapshot)
}

func completeRemoteDispatchInput(ctx context.Context, session *remote.Session, cwd string, card api.Task, input *board.DispatchInput) error {
	if session.Info.Remote != "" {
		if err := session.FetchCommit(ctx, cwd, input.Base); err != nil {
			return err
		}
	}
	w := input.Evidence.WrapUp
	if w == nil {
		return nil
	}
	copy := *w
	input.Evidence.WrapUp = &copy
	w = &copy
	if w.Git.DispatchID == "" {
		w.Git.DispatchID = input.ID
	}
	if w.Git.TaskID == "" {
		w.Git.TaskID = input.TaskID
	}
	if w.Artifact == (board.ArtifactReference{}) {
		w.Artifact = board.ArtifactReference{TaskID: input.TaskID, Path: "dispatches/" + input.ID + "/integration.json"}
	}
	previous, err := session.Project.Dispatch(ctx, input.TaskID, input.ID)
	if err == nil && previous.Input.Evidence.WrapUp != nil {
		fillWrapUpGitDefaults(&w.Git, previous.Input.Evidence.WrapUp.Git)
		return nil
	}
	if err != nil && !api.IsCode(err, api.CodeNotFound) {
		return err
	}
	proposals, err := session.Project.Requests(ctx, input.TaskID)
	if err != nil {
		return err
	}
	for _, proposal := range proposals {
		if proposal.Dispatch == nil || proposal.Dispatch.ID != input.ID || proposal.Dispatch.Evidence.WrapUp == nil {
			continue
		}
		fillWrapUpGitDefaults(&w.Git, proposal.Dispatch.Evidence.WrapUp.Git)
	}
	edge, err := session.Project.DispatchRange(ctx, input.TaskID)
	if err != nil {
		return err
	}
	if w.Git.ReviewBase == "" {
		w.Git.ReviewBase = edge.Ancestor
	}
	if w.Git.ReviewTarget == "" {
		w.Git.ReviewTarget = edge.Descendant
	}
	w.Git.CWD = "project:" + session.Info.ID
	if err := session.VerifyWrapUpIntegration(ctx, cwd, w.Git); err != nil {
		return err
	}
	if err := verifyRemoteWrapUpTarget(ctx, session, cwd, card, w.Git.TargetRef); err != nil {
		return err
	}
	if w.Git.VerifiedAt.IsZero() {
		w.Git.VerifiedAt = time.Now().UTC()
	}
	return nil
}

func authorizeRemoteWrapUp(ctx context.Context, session *remote.Session, cwd string, input WrapUpRequest) (board.Dispatch, error) {
	var value board.Dispatch
	if strings.TrimSpace(input.Author) == "" || strings.TrimSpace(input.Reason) == "" {
		return value, errors.New(config.Text("remote.wrap_up_author_required"))
	}
	credential, found, err := session.Credential(input.TaskID)
	if err != nil {
		return value, err
	}
	if !found || credential.Lost {
		return value, &api.Error{Code: api.CodeHeldByOther, Message: config.Text("remote.wrap_up_holder_required")}
	}
	if input.Intent != nil {
		if input.Intent.Kind != "wrap-up" || input.Intent.TaskID != input.TaskID || input.Intent.ID != input.DispatchID {
			return value, errors.New(config.Text("remote.wrap_up_identity_mismatch"))
		}
		current, err := session.Project.Show(ctx, input.TaskID)
		if err != nil {
			return value, err
		}
		if err := completeRemoteDispatchInput(ctx, session, cwd, current, input.Intent); err != nil {
			return value, err
		}
		value, err = session.Project.DispatchAction(ctx, client.NewKey(), input.TaskID, "prepare", api.DispatchCommand{Input: input.Intent, CardRevision: current.Revision}, *credential.Claim())
		if err != nil {
			return value, err
		}
		if input.ExpectedRevision == 0 {
			input.ExpectedRevision = value.Revision
		}
	}
	value, err = session.Project.Dispatch(ctx, input.TaskID, input.DispatchID)
	if err != nil {
		return value, err
	}
	if value.State == board.DispatchCompleted {
		return value, nil
	}
	if value.WrapUpAuthority != nil {
		if value.WrapUpAuthority.Author == input.Author && value.WrapUpAuthority.Reason == input.Reason && value.WrapUpAuthority.Exit.Decision == input.ReclaimDecision {
			return value, nil
		}
		return value, errors.New(config.Text("remote.wrap_up_decision_conflict"))
	}
	if err := session.Project.ValidateDispatch(ctx, input.TaskID, input.DispatchID); err != nil {
		return value, err
	}
	current, err := session.Project.Show(ctx, input.TaskID)
	if err != nil {
		return value, err
	}
	if current.Claim == nil || current.Claim.ClientID != session.Client.ClientID() || current.Claim.ExecutionID != credential.ExecutionID {
		return value, errors.New(config.Text("remote.wrap_up_foreign_terminal"))
	}
	if w := value.Input.Evidence.WrapUp; w != nil {
		if err := verifyRemoteWrapUpTarget(ctx, session, cwd, current, w.Git.TargetRef); err != nil {
			return value, err
		}
		if err := session.VerifyWrapUpIntegration(ctx, cwd, w.Git); err != nil {
			return value, err
		}
	}
	state, err := session.Project.ExecutionState(ctx, input.TaskID, *credential.Claim())
	if err != nil {
		return value, err
	}
	if state.Task.TaskID != current.TaskID || state.Task.Revision != current.Revision {
		return value, errors.New(config.Text("remote.wrap_up_decision_conflict"))
	}
	snapshot := board.Snapshot{Entry: board.Entry{TaskID: state.Task.TaskID, State: state.Task.State}, Text: state.Task.Text, Revision: state.Task.Revision}
	view := wrapUpExecutionView(snapshot, state.Record, credential, *current.Claim)
	obsCtx := liveness.WithExecutionReader(ctx, func(_ context.Context, entry board.Entry) (board.ExecutionView, error) {
		if entry.TaskID != snapshot.Entry.TaskID {
			return board.ExecutionView{}, nil
		}
		return view, nil
	})
	exit, err := observedDispatchExit(obsCtx, snapshot, input.DispatchID)
	if err != nil {
		return value, err
	}
	if input.ReclaimDecision != "" {
		exit.Outcome, exit.Decision = "reclaimed", input.ReclaimDecision
	}
	return session.Project.DispatchAction(ctx, client.NewKey(), input.TaskID, "authorize-wrap-up", api.DispatchCommand{DispatchID: input.DispatchID, Revision: input.ExpectedRevision, CardRevision: state.Task.Revision, Author: input.Author, Reason: input.Reason, Exit: &exit}, *credential.Claim())
}

func wrapUpExecutionView(snapshot board.Snapshot, record board.ExecutionRecord, credential remote.Credential, claim api.ClaimView) board.ExecutionView {
	view := board.ExecutionView{Exists: record.ID != "", Stored: record.ID != "", Record: record}
	if view.Record.Process != nil {
		return view
	}
	if credential.AgentPID <= 0 || credential.AgentStart == "" || credential.BootID == "" {
		return view
	}
	if credential.TaskID != snapshot.Entry.TaskID || credential.Generation != claim.Generation || credential.ExecutionID != claim.ExecutionID {
		return view
	}
	if !view.Exists {
		view.Exists = true
		view.Stored = true
		view.Record.TaskID = snapshot.Entry.TaskID
		view.Record.Owner = board.MetadataFrom(snapshot.Text, board.FieldOwner)
		view.Record.Cycle = board.ExecutionCycle(snapshot.Entry, snapshot.Text)
		view.Record.Window = board.MetadataFrom(snapshot.Text, board.FieldWindow)
		view.Record.Session = board.MetadataFrom(snapshot.Text, board.FieldSession)
	}
	view.Record.Process = &board.ExecutionProcess{
		Launcher:   board.MetadataFrom(snapshot.Text, board.FieldWindow),
		BootID:     credential.BootID,
		AgentPID:   credential.AgentPID,
		AgentStart: credential.AgentStart,
	}
	return view
}
