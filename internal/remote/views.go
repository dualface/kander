package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

type cachedList struct {
	Server   string       `json:"server"`
	Project  string       `json:"project"`
	Observed time.Time    `json:"observed"`
	List     api.TaskList `json:"list"`
}

func (s *Session) cachePath() string {

	return filepath.Join(s.Home, "cache", projectNamespace(s.ServerURL, s.Info.ID)+".v"+strconv.Itoa(api.ProtocolVersion)+".json")
}

func (s *Session) Location(task string) string { return location(s, task) }

func TaskSummaryFromAPI(item api.TaskSummary, observedAt, now time.Time) board.TaskSummary {
	summary := board.TaskSummary{
		Flow:         item.Flow,
		HandoffTo:    item.HandoffTo,
		Difficulty:   item.Difficulty,
		Risk:         item.Risk,
		Scale:        item.Scale,
		TaskID:       item.TaskID,
		Title:        item.Title,
		State:        item.State,
		Kind:         item.Kind,
		Type:         item.Type,
		TaskGroup:    item.TaskGroup,
		Owner:        item.Owner,
		Submitter:    item.Submitter,
		Request:      item.Request,
		Assignee:     item.Assignee,
		DecisionMode: item.DecisionMode,
		CreatedAt:    item.CreatedAt,
		StartedAt:    item.StartedAt,
		CompletedAt:  item.CompletedAt,
		Time:         item.Time,
		Result:       item.Result,
	}
	if item.Claim != nil {
		summary.ClaimStatus, summary.ClaimClientID = item.Claim.Status, item.Claim.ClientID
		if item.Claim.Observation != nil || item.Claim.Status == api.ClaimLost || item.Claim.Status == api.ClaimLapsed {
			agent := ClaimAgent(item.Claim, observedAt, now)
			summary.AgentObservation = &agent
		}
	}
	return summary
}

func (s *Session) ListView(ctx context.Context, allowStale bool) (board.BoardView, error) {
	list, err := s.Project.List(ctx, "")
	observed, stale := time.Now(), false
	if err != nil {
		if !allowStale || !client.IsUnreachable(err) {
			return board.BoardView{}, err
		}
		cached, exists, cacheErr := readJSONIfExists[cachedList](s.Home, s.cachePath())
		if cacheErr != nil {
			return board.BoardView{}, errors.Join(err, cacheErr)
		}
		if !exists {
			return board.BoardView{}, err
		}
		if cached.Server != s.ServerURL || cached.Project != s.Info.ID {
			return board.BoardView{}, errors.New("cached board identity mismatch")
		}
		list, observed, stale = cached.List, cached.Observed, true
	} else {
		path := s.cachePath()
		if err := fs.EnsurePrivateDirectory(s.Home, filepath.Dir(path), true); err != nil {
			return board.BoardView{}, err
		}
		if err := writeJSON(s.Home, path, cachedList{Server: s.ServerURL, Project: s.Info.ID, Observed: observed, List: list}); err != nil {
			return board.BoardView{}, err
		}
	}
	view := board.BoardView{Root: s.Location(""), GeneratedAt: observed.Format("2006-01-02 15:04:05"), Warnings: list.Warnings, Stale: stale, Cursor: list.Cursor, Tasks: []board.TaskSummary{}}
	if stale {
		view.Warnings = append(view.Warnings, config.Text("remote.stale_snapshot", view.GeneratedAt))
	}
	now := time.Now()
	for _, item := range list.Tasks {
		summary := TaskSummaryFromAPI(item, list.ObservedAt, now)
		if stale && summary.AgentObservation != nil {
			summary.AgentObservation.Status = "unknown"
			summary.AgentObservation.RuntimeState = "unknown"
			summary.AgentObservation.Valid = false
			summary.AgentObservation.Reason = config.Text("remote.stale_label")
		}
		if !stale && item.Claim != nil && s.SceneIsLocal(item.TaskID, item.Claim, item.Window, item.Session) {
			summary.Session, summary.Window = item.Session, item.Window
		}
		view.Tasks = append(view.Tasks, summary)
	}
	return view, nil
}

func (s *Session) TaskView(ctx context.Context, id string) (board.TaskSummary, error) {
	task, err := s.Project.Show(ctx, id)
	if err != nil {
		return board.TaskSummary{}, err
	}
	kind := board.MetadataFrom(task.Text, board.FieldSize)
	entry := board.Entry{TaskID: task.TaskID, State: task.State, Kind: kind}
	summary := board.TaskSummaryOf(entry, task.Text)

	if kind == "" && summary.Kind == "small" {
		summary.Kind = ""
	}
	summary.Flow = task.Flow
	summary.Document = task.Text
	summary.HandoffReport = task.HandoffReport
	if task.Claim != nil {
		summary.ClaimStatus, summary.ClaimClientID = task.Claim.Status, task.Claim.ClientID
		if task.Claim.Observation != nil || task.Claim.Status == api.ClaimLost || task.Claim.Status == api.ClaimLapsed {
			agent := ClaimAgent(task.Claim, task.ObservedAt, time.Now())
			summary.AgentObservation = &agent
		}
	}
	if !s.SceneIsLocal(task.TaskID, task.Claim, summary.Window, summary.Session) {
		summary.Session, summary.Window = "", ""
	}
	return summary, nil
}

func (s *Session) MoveTask(ctx context.Context, id string, request api.Move) (api.Task, error) {

	credential, found, err := s.MutationCredential(id)
	if err != nil {
		return api.Task{}, err
	}
	var claim *client.Claim
	if found {
		claim = credential.Claim()
	}
	if request.State == "review" && s.Info.Remote != "" {
		current, err := s.Project.Show(ctx, id)
		if err != nil {
			return api.Task{}, err
		}
		if request.ExpectedRevision != nil && *request.ExpectedRevision != current.Revision {
			return api.Task{}, &api.Error{Code: api.CodeRevisionConflict, Message: config.Text("remote.delivery_card_changed")}
		}
		if current.State == "working" {
			if !found {
				return api.Task{}, &api.Error{Code: api.CodeClaimRequired, Message: config.Text("remote.delivery_holder_required")}
			}
			dir := credential.Worktree
			if dir == "" {
				dir, err = os.Getwd()
			}
			if err != nil {
				return api.Task{}, err
			}
			delivery, err := s.PublishCommit(ctx, dir, current.TaskID, request.DeliveryCommit, credential)
			if err != nil {
				return api.Task{}, err
			}
			request.DeliveryCommit = delivery.Commit
			if request.ExpectedRevision == nil {
				revision := delivery.CardRevision
				request.ExpectedRevision = &revision
			}
		}
	}
	if request.State == "done" && s.Info.Remote != "" {
		value, err := s.Project.TaskIntegration(ctx, id)
		if err != nil {
			return api.Task{}, err
		}
		if value.Phase != "not-applicable" {
			dir, err := s.completionCheckout(ctx, credential.Worktree)
			if err != nil {
				return api.Task{}, err
			}
			if err := s.VerifyIntegration(ctx, dir, value); err != nil {
				return api.Task{}, err
			}
		}
	}
	return s.Project.Move(ctx, client.NewKey(), id, request, claim)
}

func (s *Session) LocalDataRoot() (string, error) {
	root := filepath.Join(s.Home, "projects", projectNamespace(s.ServerURL, s.Info.ID))
	if err := fs.EnsurePrivateDirectory(s.Home, root, true); err != nil {
		return "", err
	}
	if err := writeProjectIdentity(s.Home, root, s.ServerURL, s.Info.ID); err != nil {
		return "", err
	}
	return root, nil
}

func (s *Session) completionCheckout(ctx context.Context, recorded string) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for _, dir := range []string{recorded, cwd} {
		if dir == "" {
			continue
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue
		}
		if s.transport().Verify(ctx, dir) == nil {
			return dir, nil
		}
	}
	if recorded == "" {
		recorded = "-"
	}
	message := config.Text("remote.completion_checkout_required", recorded, s.Info.Remote)
	if api.IsLocalRemote(s.Info.Remote) {
		message = config.Text("remote.local_completion_checkout_required", recorded)
	}
	return "", &api.Error{Code: api.CodeEvidenceIncomplete, Message: message}
}

type listTask struct {
	Flow           *api.TaskFlow `json:"flow,omitempty"`
	HandoffOutcome string        `json:"handoff_outcome,omitempty"`
	board.ListTask
	Claim *api.ClaimView `json:"claim,omitempty"`
}

type listSnapshot struct {
	SchemaVersion int        `json:"schema_version"`
	ChangeToken   string     `json:"change_token"`
	GeneratedAt   string     `json:"generated_at"`
	Root          string     `json:"root"`
	ProjectID     string     `json:"project_id"`
	Cursor        string     `json:"cursor"`
	NextCursor    string     `json:"next_cursor,omitempty"`
	Tasks         []listTask `json:"tasks"`
}

func (s *Session) machineList(ctx context.Context, list api.TaskList, observe board.AgentStatusFunc) (listSnapshot, error) {
	out := listSnapshot{SchemaVersion: board.ListSnapshotSchemaVersion, GeneratedAt: time.Now().UTC().Format(time.RFC3339), Root: s.Location(""), ProjectID: s.Info.ID, Cursor: list.Cursor, NextCursor: list.NextCursor, Tasks: []listTask{}}
	var requests []board.AgentStatusRequest
	var positions []int
	for _, item := range list.Tasks {
		task := listTask{Flow: item.Flow, HandoffOutcome: item.HandoffOutcome, ListTask: board.ListTask{
			TaskID: item.TaskID, Title: item.Title, State: item.State, Size: item.Kind, Type: item.Type, TaskGroup: item.TaskGroup,
			Owner: item.Owner, Submitter: item.Submitter, Request: item.Request, Assignee: item.Assignee, DecisionMode: item.DecisionMode, CreatedAt: item.CreatedAt, StartedAt: item.StartedAt,
			FinishedAt: item.CompletedAt, Result: item.Result, Revision: item.Revision,
		}, Claim: item.Claim}
		if s.SceneIsLocal(item.TaskID, item.Claim, item.Window, item.Session) {
			task.Session, task.Window = item.Session, item.Window
			task.Launcher, _, _ = strings.Cut(item.Window, ":")
			if observe != nil && api.ClaimStands(item.Claim.Status) && item.Window != "" {
				positions = append(positions, len(out.Tasks))
				requests = append(requests, board.AgentStatusRequest{TaskID: item.TaskID, Session: item.Session, Window: item.Window})
			}
		}
		if item.Claim != nil && (item.Claim.Status == api.ClaimLost || item.Claim.Status == api.ClaimLapsed || observe != nil && item.Claim.Observation != nil) {
			agent := ClaimAgent(item.Claim, list.ObservedAt, time.Now())
			task.Agent = &agent
		}
		out.Tasks = append(out.Tasks, task)
	}
	if len(requests) != 0 {
		agents := observe(ctx, requests)
		for i, agent := range agents {
			if i < len(positions) {
				copy := agent
				out.Tasks[positions[i]].Agent = &copy
			}
		}
	}

	rows := append([]listTask(nil), out.Tasks...)
	for i := range rows {
		if rows[i].Agent != nil {
			agent := *rows[i].Agent
			agent.ObservedAt = ""
			rows[i].Agent = &agent
		}
		if rows[i].Claim != nil {
			claim := *rows[i].Claim
			claim.RenewedAt, claim.ExpiresAt = time.Time{}, time.Time{}
			if claim.Observation != nil {
				observation := *claim.Observation
				observation.ObservedAt = time.Time{}
				claim.Observation = &observation
			}
			rows[i].Claim = &claim
		}
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return listSnapshot{}, err
	}
	digest := sha256.Sum256(raw)
	out.ChangeToken = hex.EncodeToString(digest[:])
	return out, nil
}
