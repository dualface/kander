package launch

import (
	"context"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
)

func ValidateTimeout(timeout float64, command string) error {
	return validateLivenessTimeout(timeout, command)
}

func ReadMessage(message string, messageSet bool, messageFile, command string) (string, error) {
	return readTaskMessage(message, messageSet, messageFile, command)
}

func NotifyRemote(task, message, messageFile, pane string, messageSet bool, timeout float64) (api.CollabRequest, error) {
	var out api.CollabRequest
	if err := ValidateTimeout(timeout, "notify"); err != nil {
		return out, err
	}
	if timeout > float64((24*time.Hour)/time.Second) {
		return out, launchError("remote.request_timeout_bound")
	}
	message, err := ReadMessage(message, messageSet, messageFile, "notify")
	if err != nil {
		return out, err
	}
	if !utf8.ValidString(message) {
		return out, launchError("board.task_document_is_not_valid_utf_8", messageFile)
	}
	if err := remote.CheckRequestMessage(message); err != nil {
		return out, err
	}
	cfg, err := loadEffective()
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ctx, session, _, finishOperation, err := openRemoteOperation(ctx, cfg)
	if err != nil {
		return out, err
	}
	defer finishOperation()
	card, err := session.Project.Show(ctx, task)
	if err != nil {
		return out, err
	}
	logical := struct {
		Task, Message, Pane string
	}{Task: card.TaskID, Message: message, Pane: pane}
	if recovered, found, err := session.RecoverRequest(ctx, logical); found || err != nil {
		return recovered, err
	}
	if card.State != "working" && card.State != "review" {
		return out, launchError("launch.only_tasks_in_review_or_working_can_be_resumed", card.TaskID, card.State)
	}
	credential, local, err := session.Credential(card.TaskID)
	if err != nil {
		return out, err
	}
	if pane != "" {
		if !local || card.Claim == nil || card.Claim.ClientID != session.Client.ClientID() || card.Claim.ExecutionID != credential.ExecutionID {
			return out, launchError("remote.foreign_pane_override")
		}
		backend, address, ok := terminal.ParseWindow(credential.Window)
		if !ok || pane != address.Pane && pane != backend.OpaqueAddress(address) {
			return out, launchError("remote.foreign_pane_override")
		}
	}
	if board.TaskGroupFrom(card.Text) != "" || board.MetadataFrom(card.Text, "DISPATCH_ID") != "" {
		return out, launchError("retirement.closed")
	}
	request := api.NewCollabRequest{Kind: api.RequestNote, Message: message}
	record, err := currentExecutionRecord(ctx, session, card.TaskID)
	if err != nil {
		return out, err
	}
	probe := func() localObservation { return observeExecution(ctx, session, credential) }
	if err := refuseUnresumable(card, record, holdsExecution(session, card, credential, local), probe); err != nil {
		return out, err
	}
	if card.Claim == nil || !api.ClaimStands(card.Claim.Status) {
		return out, &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text("remote.git_owner_changed")}
	}
	request.TargetGeneration = card.Claim.Generation
	key := client.NewKey()
	return session.SendRequest(ctx, key, card.TaskID, request, logical)
}
