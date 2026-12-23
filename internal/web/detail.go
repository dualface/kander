package web

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
)

type DocumentRef struct {
	Path  string `json:"path"`
	Label string `json:"label"`
}

type PrerequisiteRef struct {
	TaskID    string `json:"task_id"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Satisfied bool   `json:"satisfied"`
}

type TaskDetail struct {
	Card
	Text             string               `json:"text"`
	Sections         []TaskSection        `json:"sections"`
	Acceptance       AcceptanceProgress   `json:"acceptance"`
	Prerequisites    []PrerequisiteRef    `json:"prerequisites"`
	Documents        []DocumentRef        `json:"documents"`
	Decisions        []api.DecisionRecord `json:"decisions"`
	AvailableActions []string             `json:"available_actions"`
	StartProblem     string               `json:"start_problem,omitempty"`
	TalkPrompt       string               `json:"talk_prompt,omitempty"`
	Warnings         []string             `json:"warnings,omitempty"`
}

type DocumentResponse struct {
	Path     string `json:"path"`
	Text     string `json:"text"`
	HTML     string `json:"html,omitempty"`
	SHA256   string `json:"sha256"`
	Revision uint64 `json:"revision"`
}

var documentOrder = map[string]int{"spec.md": 0, "plan.md": 1, "report.md": 2, "request.md": 3, "source/github-issue.md": 4, "source/github-issue.json": 5}

var knownDocuments = []string{"plan.md", "report.md", "source/github-issue.md", "source/github-issue.json"}

func documentPathValid(name string) bool {
	if name == "" || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") || strings.TrimRight(part, " .") != part {
			return false
		}
	}
	return true
}

func cardOfTask(task api.Task, local bool, now time.Time) Card {
	entry := board.Entry{TaskID: task.TaskID, State: task.State, Kind: board.MetadataFrom(task.Text, board.FieldSize)}
	summary := board.TaskSummaryOf(entry, task.Text)
	item := api.TaskSummary{
		Revision: task.Revision, TaskID: task.TaskID, Title: summary.Title, State: task.State, Kind: summary.Kind, Type: summary.Type,
		Difficulty: summary.Difficulty, Risk: summary.Risk, Scale: summary.Scale, Owner: summary.Owner,
		Submitter: summary.Submitter, Request: summary.Request, Assignee: summary.Assignee, DecisionMode: summary.DecisionMode,
		CreatedAt: summary.CreatedAt, StartedAt: summary.StartedAt, CompletedAt: summary.CompletedAt, Time: summary.Time, Result: summary.Result,
		Claim: task.Claim, Flow: task.Flow,
	}
	card := cardOf(item, local, task.ObservedAt, now)
	card.HandoffReport = task.HandoffReport
	return card
}

func (s *server) buildDetail(ctx context.Context, reader ReadOnlyProject, isLocal bool, id, lang string) (TaskDetail, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	task, err := reader.Task(ctx, id)
	if err != nil {
		return TaskDetail{}, err
	}
	window := board.MetadataFrom(task.Text, board.FieldWindow)
	session := board.MetadataFrom(task.Text, board.FieldSession)
	local := isLocal && task.Claim != nil && s.backend.SceneIsLocal(task.TaskID, task.Claim, window, session)
	card := cardOfTask(task, local, s.now())
	sections, acceptance := parseTaskSections(task.Text)
	prereqIDs, prereqErr := board.PrerequisiteIDsFrom(task.Text, task.TaskID)
	detail := TaskDetail{
		Card: card, Text: task.Text,
		Sections: sections, Acceptance: acceptance, Prerequisites: []PrerequisiteRef{},
		Documents: []DocumentRef{{Path: "spec.md", Label: "spec.md"}}, Decisions: []api.DecisionRecord{}, AvailableActions: []string{},
	}
	if prereqErr != nil {
		detail.Warnings = append(detail.Warnings, prereqErr.Error())
	}
	if isLocal {
		var problem error
		if task.State == "backlog" {
			problem = s.backend.StartProblem(task)
			if problem == nil && board.IsLegacyGroupCard(task.Text) {
				problem = board.CheckLegacyGroupCard(task.TaskID, task.Text)
			}
		}
		detail.AvailableActions = boardActions(task, local, window, problem)
		if detail.AvailableActions == nil {
			detail.AvailableActions = []string{}
		}
		if problem != nil {
			detail.StartProblem = problem.Error()
			if board.IsLegacyGroupCard(task.Text) {
				groupIDs := board.LegacyGroupIDsOf(task.Text)
				if len(groupIDs) == 0 {
					groupIDs = []string{task.TaskID}
				}
				detail.TalkPrompt = config.LegacyGroupConversionPrompt(lang, s.backend.Project().Name, groupIDs)
			} else {
				detail.TalkPrompt = i18n.Text(lang, "actions.talk_prompt", task.TaskID, s.backend.Location(task.TaskID), problem.Error())
			}
		}
	}
	var wait sync.WaitGroup
	var mu sync.Mutex
	probe := func(path string) {
		doc, err := reader.Document(ctx, id, path)
		mu.Lock()
		defer mu.Unlock()
		switch {
		case err == nil:
			if strings.TrimSpace(doc.Text) != "" {
				detail.Documents = append(detail.Documents, DocumentRef{Path: path, Label: path})
			}
		case !api.IsCode(err, api.CodeNotFound):
			detail.Warnings = append(detail.Warnings, err.Error())
		}
	}
	paths := append([]string(nil), knownDocuments...)
	if card.Request {
		paths = append([]string{"request.md"}, paths...)
	}
	for _, path := range paths {
		wait.Go(func() { probe(path) })
	}
	var groupMembers map[string][]api.TaskSummary
	var groupListErr error
	if slices.ContainsFunc(prereqIDs, board.ValidTaskGroup) {
		list, err := reader.List(ctx, "")
		if err != nil {
			groupListErr = err
			mu.Lock()
			detail.Warnings = append(detail.Warnings, err.Error())
			mu.Unlock()
		} else {
			groupMembers = map[string][]api.TaskSummary{}
			for _, item := range list.Tasks {
				if item.TaskGroup != "" {
					groupMembers[item.TaskGroup] = append(groupMembers[item.TaskGroup], item)
				}
			}
			for g := range groupMembers {
				slices.SortFunc(groupMembers[g], func(a, b api.TaskSummary) int { return cmp.Compare(a.TaskID, b.TaskID) })
			}
		}
	}
	type prereqSlot struct {
		ref   PrerequisiteRef
		fetch bool
	}
	var slots []prereqSlot
	seenPrereq := map[string]struct{}{}
	for _, prereqID := range prereqIDs {
		if board.ValidTaskGroup(prereqID) {
			if groupListErr != nil {
				continue
			}
			members := groupMembers[prereqID]
			if len(members) == 0 {
				mu.Lock()
				detail.Warnings = append(detail.Warnings, i18n.Text(lang, "board.task_references_a_missing_prerequisite_id", task.TaskID, prereqID))
				mu.Unlock()
				continue
			}
			for _, member := range members {
				if _, dup := seenPrereq[member.TaskID]; dup {
					continue
				}
				seenPrereq[member.TaskID] = struct{}{}
				slots = append(slots, prereqSlot{
					ref: PrerequisiteRef{
						TaskID:    member.TaskID,
						Title:     member.Title,
						State:     member.State,
						Satisfied: board.TaskSummarySatisfiesPrerequisite(member.State, member.Result),
					},
				})
			}
			continue
		}
		if _, dup := seenPrereq[prereqID]; dup {
			continue
		}
		seenPrereq[prereqID] = struct{}{}
		slots = append(slots, prereqSlot{ref: PrerequisiteRef{TaskID: prereqID}, fetch: true})
	}
	detail.Prerequisites = make([]PrerequisiteRef, len(slots))
	for i, slot := range slots {
		if !slot.fetch {
			detail.Prerequisites[i] = slot.ref
			continue
		}
		prereqID := slot.ref.TaskID
		wait.Go(func() {
			prereqTask, err := reader.Task(ctx, prereqID)
			if err != nil {
				mu.Lock()
				detail.Prerequisites[i] = PrerequisiteRef{TaskID: prereqID}
				detail.Warnings = append(detail.Warnings, err.Error())
				mu.Unlock()
				return
			}
			entry := board.Entry{TaskID: prereqTask.TaskID, State: prereqTask.State, Kind: board.MetadataFrom(prereqTask.Text, board.FieldSize)}
			summary := board.TaskSummaryOf(entry, prereqTask.Text)
			mu.Lock()
			detail.Prerequisites[i] = PrerequisiteRef{
				TaskID:    prereqID,
				Title:     summary.Title,
				State:     prereqTask.State,
				Satisfied: board.TaskSatisfiesPrerequisite(prereqTask.State, prereqTask.Text),
			}
			mu.Unlock()
		})
	}
	decisions, decisionErr := reader.Decisions(ctx, id)
	wait.Wait()
	if decisionErr != nil && !api.IsCode(decisionErr, api.CodeNotFound) {
		detail.Warnings = append(detail.Warnings, decisionErr.Error())
	} else if decisionErr == nil && decisions.Decisions != nil {
		detail.Decisions = decisions.Decisions
	}
	slices.SortFunc(detail.Documents, func(a, b DocumentRef) int { return documentOrder[a.Path] - documentOrder[b.Path] })
	return detail, nil
}

func (s *server) handleTask(w http.ResponseWriter, r *http.Request, reader ReadOnlyProject, isLocal bool) {
	id, err := taskID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	detail, err := s.buildDetail(r.Context(), reader, isLocal, id, s.requestLanguage(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *server) handleDocument(w http.ResponseWriter, r *http.Request, reader ReadOnlyProject, _ bool) {
	id, err := taskID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	path := r.PathValue("path")
	if !documentPathValid(path) {
		writeError(w, newStatusError(http.StatusBadRequest, "invalid_path", "document path is not canonical"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), readTimeout)
	defer cancel()
	var document api.Document
	if path == "spec.md" {
		task, taskErr := reader.Task(ctx, id)
		if taskErr != nil {
			writeError(w, taskErr)
			return
		}
		document = api.Document{Path: "spec.md", Text: task.Text, ExpectedRevision: task.Revision}
	} else {
		document, err = reader.Document(ctx, id, path)
		if err != nil {
			writeError(w, err)
			return
		}
	}
	response := DocumentResponse{Path: document.Path, Text: document.Text, SHA256: document.SHA256, Revision: document.ExpectedRevision}
	if response.Path == "" {
		response.Path = path
	}
	if strings.HasSuffix(path, ".md") {
		response.HTML = RenderMarkdown(document.Text)
	}
	writeJSON(w, http.StatusOK, response)
}
