package web

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/launch"
)

var overridePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

type StartPreviewResponse struct {
	Plan               string   `json:"plan,omitempty"`
	Digest             string   `json:"digest,omitempty"`
	TaskID             string   `json:"task_id"`
	State              string   `json:"state"`
	Size               string   `json:"size"`
	Tier               string   `json:"tier"`
	Agent              string   `json:"agent"`
	Launcher           string   `json:"launcher"`
	ContainerSupported bool     `json:"container_supported"`
	Startable          bool     `json:"startable"`
	Warnings           []string `json:"warnings,omitempty"`
}

type StartRequest struct {
	Confirm          string  `json:"confirm,omitempty"`
	Agent            string  `json:"agent"`
	Launcher         string  `json:"launcher"`
	ExpectedRevision *uint64 `json:"expected_revision"`
}

type StartResponse struct {
	Authorization string   `json:"authorization,omitempty"`
	TaskID        string   `json:"task_id"`
	Agent         string   `json:"agent"`
	Launcher      string   `json:"launcher"`
	Address       string   `json:"address"`
	Superseded    bool     `json:"superseded"`
	Warnings      []string `json:"warnings,omitempty"`
}

type MoveRequest struct {
	Action           string  `json:"action"`
	ExpectedRevision *uint64 `json:"expected_revision"`
	Result           string  `json:"result"`
	Reason           string  `json:"reason"`
	Decision         string  `json:"decision"`
	DuplicateOf      string  `json:"duplicate_of"`
}

type MoveResponse struct {
	TaskID   string `json:"task_id"`
	State    string `json:"state"`
	Revision uint64 `json:"revision"`
}

type FocusResponse struct {
	Message string `json:"message"`
}

type ChatPreviewResponse struct {
	Agent              string `json:"agent"`
	Launcher           string `json:"launcher"`
	ContainerSupported bool   `json:"container_supported"`
}

type ChatRequest struct {
	Message string `json:"message"`
}

type ChatResponse struct {
	Agent    string   `json:"agent"`
	Launcher string   `json:"launcher"`
	Address  string   `json:"address"`
	Warnings []string `json:"warnings,omitempty"`
}

func override(r *http.Request, name string) (string, error) {
	value := strings.TrimSpace(r.URL.Query().Get(name))
	if value != "" && !overridePattern.MatchString(value) {
		return "", newStatusError(http.StatusBadRequest, "invalid_request", name+" override is not a valid name")
	}
	return value, nil
}

func startable(state string) bool { return state == "backlog" || state == "todo" }

func (s *server) handleStartPreview(w http.ResponseWriter, r *http.Request) {
	id, err := taskID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	agent, err := override(r, "agent")
	if err != nil {
		writeError(w, err)
		return
	}
	launcher, err := override(r, "launcher")
	if err != nil {
		writeError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), readTimeout)
	defer cancel()
	preview, err := s.backend.PreviewStart(ctx, id, agent, launcher)
	if err != nil {
		writeError(w, err)
		return
	}
	var plan, digest string
	if preview.Schedule != nil {
		plan, digest = preview.Schedule.Text(), preview.Schedule.Digest
	}
	writeJSON(w, http.StatusOK, StartPreviewResponse{Plan: plan, Digest: digest,
		TaskID: preview.TaskID, State: preview.State, Size: preview.Size, Tier: preview.Tier, Agent: preview.Agent, Launcher: preview.Launcher,
		ContainerSupported: preview.Schedule != nil || s.backend.ContainerLauncher(preview.Launcher), Startable: startable(preview.State), Warnings: preview.Warnings,
	})
}

func (s *server) handleStart(w http.ResponseWriter, r *http.Request) {
	id, err := taskID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var body StartRequest
	if err := decodeBody(r, &body); err != nil {
		writeError(w, err)
		return
	}
	if body.ExpectedRevision == nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "expected_revision is required")
		return
	}
	for _, value := range []string{body.Agent, body.Launcher} {
		if value != "" && !overridePattern.MatchString(value) {
			writeJSONError(w, http.StatusBadRequest, "invalid_request", "agent and launcher must be valid names")
			return
		}
	}
	if !s.acquire("task:" + id) {
		writeJSONError(w, http.StatusConflict, "busy", "another action on this card is still running")
		return
	}
	defer s.release("task:" + id)
	ctx, cancel := context.WithTimeout(r.Context(), writeTimeout)
	defer cancel()
	task, err := s.backend.Task(ctx, id)
	if err != nil {
		writeError(w, err)
		return
	}
	if task.Revision != *body.ExpectedRevision {
		writeJSONError(w, http.StatusConflict, api.CodeRevisionConflict, "card changed since it was loaded; reload and try again")
		return
	}
	if !startable(task.State) {
		writeJSONError(w, http.StatusConflict, "invalid_state", "only backlog and todo cards can be started")
		return
	}
	if task.State == "backlog" && board.IsRequestCard(task.Text) {
		writeJSONError(w, http.StatusConflict, api.CodeConfirmationRequired, "a request card must be confirmed before it can start")
		return
	}
	preview, err := s.backend.PreviewStart(ctx, id, body.Agent, body.Launcher)
	if err != nil {
		writeError(w, err)
		return
	}
	if preview.Schedule != nil || body.Confirm != "" {
		b, ok := s.backend.(*sessionBackend)
		if !ok || preview.Schedule == nil || body.Confirm == "" || body.Confirm != preview.Schedule.Digest {
			writeJSONError(w, http.StatusConflict, api.CodeConfirmationRequired, "confirm the current start plan")
			return
		}
		result, err := launch.ConfirmChain(ctx, b.session, preview, body.Confirm)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, StartResponse{TaskID: id, Agent: result.Agent, Launcher: result.Plan.Launcher, Authorization: result.Authorization, Warnings: result.Warnings})
		return
	}
	if !s.backend.ContainerLauncher(preview.Launcher) {
		writeJSONError(w, http.StatusConflict, "launcher_not_supported", "launcher "+preview.Launcher+" cannot start an agent without a terminal; use kander start in a terminal")
		return
	}
	expectedRev := *body.ExpectedRevision
	if task.State == "backlog" {
		moved, err := s.backend.Move(ctx, id, api.Move{State: "todo", ExpectedRevision: body.ExpectedRevision})
		if err != nil {
			writeError(w, err)
			return
		}
		expectedRev = moved.Revision
	}
	result, err := s.backend.Start(s.ctx, body.Agent, body.Launcher, id, &expectedRev)
	if err != nil {
		var unresolved *launch.UnresolvedError
		if errors.As(err, &unresolved) {
			writeJSONError(w, http.StatusConflict, "launch_unresolved", unresolved.Error()+" | "+strings.Join(unresolved.NextSteps(), " | "))
			return
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, StartResponse{
		TaskID: result.TaskID, Agent: result.Agent, Launcher: result.Plan.Launcher,
		Address: launch.OpaqueAddress(result.Plan, result.Outcome), Superseded: result.Superseded, Warnings: result.Warnings,
	})
}

var archiveResults = map[string]bool{"cancelled": true, "duplicate": true, "wontfix": true}

func moveRequest(action string, state string, body MoveRequest) (api.Move, error) {
	invalid := func(message string) (api.Move, error) {
		return api.Move{}, newStatusError(http.StatusBadRequest, "invalid_request", message)
	}
	move := api.Move{ExpectedRevision: body.ExpectedRevision}
	switch action {
	case board.TaskActionPick:
		move.State = "todo"
	case board.TaskActionBacklog:
		move.State = "backlog"
	case board.TaskActionArchive, board.TaskActionTrash:
		if strings.TrimSpace(body.Reason) == "" || strings.TrimSpace(body.Decision) == "" {
			return invalid("reason and decision are required")
		}
		move.Reason, move.Decision = strings.TrimSpace(body.Reason), strings.TrimSpace(body.Decision)
		if action == board.TaskActionTrash {
			move.State, move.Result = "trash", "trashed"
			break
		}
		move.State = "archived"
		if state == "done" {
			move.Result = "completed"
			break
		}
		if !archiveResults[body.Result] {
			return invalid("result must be cancelled, duplicate or wontfix")
		}
		move.Result = body.Result
		if body.Result == "duplicate" {
			if strings.TrimSpace(body.DuplicateOf) == "" {
				return invalid("duplicate_of is required for a duplicate card")
			}
			move.DuplicateOf = strings.TrimSpace(body.DuplicateOf)
		}
	default:
		return invalid("action must be pick, backlog, archive or trash")
	}
	return move, nil
}

func (s *server) handleMove(w http.ResponseWriter, r *http.Request) {
	id, err := taskID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var body MoveRequest
	if err := decodeBody(r, &body); err != nil {
		writeError(w, err)
		return
	}
	if body.ExpectedRevision == nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "expected_revision is required")
		return
	}
	if !s.acquire("task:" + id) {
		writeJSONError(w, http.StatusConflict, "busy", "another action on this card is still running")
		return
	}
	defer s.release("task:" + id)
	ctx, cancel := context.WithTimeout(r.Context(), writeTimeout)
	defer cancel()
	task, err := s.backend.Task(ctx, id)
	if err != nil {
		writeError(w, err)
		return
	}
	allowed := false
	for _, action := range board.AvailableTaskActions(task.State, "", false) {
		allowed = allowed || action == body.Action
	}
	if !allowed {
		if body.Action != board.TaskActionPick && body.Action != board.TaskActionBacklog && body.Action != board.TaskActionArchive && body.Action != board.TaskActionTrash {
			writeJSONError(w, http.StatusBadRequest, "invalid_request", "action must be pick, backlog, archive or trash")
			return
		}
		writeJSONError(w, http.StatusConflict, "invalid_state", "this action is not available in the current state")
		return
	}
	move, err := moveRequest(body.Action, task.State, body)
	if err != nil {
		writeError(w, err)
		return
	}
	moved, err := s.backend.Move(ctx, id, move)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, MoveResponse{TaskID: moved.TaskID, State: moved.State, Revision: moved.Revision})
}

func (s *server) handleFocus(w http.ResponseWriter, r *http.Request) {
	id, err := taskID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), writeTimeout)
	defer cancel()
	task, err := s.backend.Task(ctx, id)
	if err != nil {
		writeError(w, err)
		return
	}
	window := board.MetadataFrom(task.Text, board.FieldWindow)
	session := board.MetadataFrom(task.Text, board.FieldSession)
	if strings.TrimSpace(window) == "" || !s.backend.SceneIsLocal(task.TaskID, task.Claim, window, session) {
		writeJSONError(w, http.StatusConflict, "not_local", "the executing agent of this card does not run on this host")
		return
	}
	ok, message := s.backend.Focus(ctx, window)
	if !ok {
		writeJSONError(w, http.StatusConflict, "focus_failed", message)
		return
	}
	writeJSON(w, http.StatusOK, FocusResponse{Message: message})
}

func (s *server) handleChatPreview(w http.ResponseWriter, r *http.Request) {
	preview, err := s.backend.PreviewChat()
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ChatPreviewResponse{Agent: preview.Agent, Launcher: preview.Launcher, ContainerSupported: s.backend.ContainerLauncher(preview.Launcher)})
}

func (s *server) handleChatStart(w http.ResponseWriter, r *http.Request) {
	var body ChatRequest
	if err := decodeBody(r, &body); err != nil {
		writeError(w, err)
		return
	}
	if strings.TrimSpace(body.Message) == "" {
		writeJSONError(w, http.StatusBadRequest, "invalid_request", "message must not be empty")
		return
	}
	if !s.acquire("chat") {
		writeJSONError(w, http.StatusConflict, "busy", "a chat session is still starting")
		return
	}
	defer s.release("chat")
	preview, err := s.backend.PreviewChat()
	if err != nil {
		writeError(w, err)
		return
	}
	if !s.backend.ContainerLauncher(preview.Launcher) {
		writeJSONError(w, http.StatusConflict, "launcher_not_supported", "launcher "+preview.Launcher+" cannot start a chat without a terminal")
		return
	}
	result, err := s.backend.StartChat(body.Message)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ChatResponse{Agent: result.Agent, Launcher: result.Launcher, Address: result.Address, Warnings: result.Warnings})
}
