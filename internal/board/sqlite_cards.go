package board

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/cardmanagement"
	"github.com/dualface/kander/v2/internal/statemachine/issueimport"
)

type NewTaskInput struct {
	Kind, Slug, Title, Language, Submitter, Description string
	Large                                               bool
	Assessment                                          *Assessment
}

func (tx *Tx) NewTask(input NewTaskInput) (Snapshot, error) {
	kind, slug, title := input.Kind, input.Slug, strings.TrimSpace(input.Title)
	slugValid := slugRe.MatchString(slug)
	titleValid := title != "" && !strings.ContainsAny(title, "\n\r")
	_, kindValid := typeNames[kind]
	submitter, submitterErr := personField(FieldSubmitter, input.Submitter)
	description, descErr := normalizeRequestDescription(input.Description)
	if _, accepted := checkCreateCardGuard(cardmanagement.CreateCard{
		SlugValid: slugValid, TitleValid: titleValid, KindValid: kindValid,
		SubmitterValid: submitterErr == nil, DescValid: descErr == nil, IdFree: true, HasRequestDesc: description != "",
	}); !accepted {
		switch {
		case !slugValid:
			return Snapshot{}, kanbanError("board.slug_may_contain_only_lowercase_ascii_letters_digits_and")
		case !titleValid:
			return Snapshot{}, kanbanError("board.title_must_not_be_empty_or_contain_newlines")
		case !kindValid:
			return Snapshot{}, kanbanError("board.unknown_task_type", kind)
		case submitterErr != nil:
			return Snapshot{}, submitterErr
		default:
			return Snapshot{}, descErr
		}
	}
	taskKind, includeSmallExtra, err := resolveCreateSize(input.Large, input.Assessment)
	if err != nil {
		return Snapshot{}, err
	}
	taskID := todayPrefix() + "-" + slug + "-task"
	exists, err := tx.TaskExists(taskID)
	if err != nil {
		return Snapshot{}, err
	}
	if _, accepted := checkCreateCardGuard(cardmanagement.CreateCard{
		SlugValid: slugValid, TitleValid: titleValid, KindValid: kindValid,
		SubmitterValid: submitterErr == nil, DescValid: descErr == nil, IdFree: !exists, HasRequestDesc: description != "",
	}); !accepted {
		return Snapshot{}, kanbanError("board.task_already_exists", taskID)
	}
	contract := renderContract(title, kind, input.Language, submitter, description != "", taskKind, input.Assessment)
	if includeSmallExtra {
		contract += smallTaskExtra()
	}
	if err := tx.PutTaskRaw(taskID, "backlog", 1, tx.opID, false, contract, "null"); err != nil {
		return Snapshot{}, err
	}
	if description != "" {
		if err := tx.PutDocumentNoBump(taskID, requestDocument, []byte(description)); err != nil {
			return Snapshot{}, err
		}
	}
	return tx.Snapshot(taskID)
}

func (tx *Tx) ImportTask(request ImportRequest) (ImportResult, error) {
	var err error
	if request.Submitter, err = personField(FieldSubmitter, request.Submitter); err != nil {
		return ImportResult{}, err
	}
	if err := validateImportRequest(request); err != nil {
		return ImportResult{}, err
	}
	prefix := todayPrefix()
	canonical := prefix + "-" + request.Slug + "-task"
	alternative := prefix + "-" + request.Slug + "-" + importHash(request.SourceKey) + "-task"
	size, includeSmallExtra, err := resolveCreateSize(request.Large, request.Assessment)
	if err != nil {
		return ImportResult{}, err
	}
	view, err := tx.BoardView()
	if err != nil {
		return ImportResult{}, err
	}
	st := issueimport.Initial(boardImportParams)
	var existing Entry
	var existingErr error
	if request.Existing != nil {
		var found bool
		existing, found, existingErr = request.Existing(view)
		if existingErr != nil {
			st, _ = issueimport.Step(st, issueimport.InspectCard{Kind: issueimport.CardKindCorruptOrReadError}, boardImportParams)
		} else if found {
			st, _ = issueimport.Step(st, issueimport.InspectCard{Kind: issueimport.CardKindValidSameKeyKnownSchema}, boardImportParams)
		}
	}
	id, decided := importTaskID(st, canonical, alternative, view)
	if issueimport.ShouldReuse(decided, boardImportParams) {
		return ImportResult{TaskID: existing.TaskID, State: existing.State, Path: existing.Path, Existing: true, SourceKey: request.SourceKey}, nil
	}
	if !issueimport.ShouldCreate(decided, boardImportParams) || id == "" {
		if existingErr != nil {
			return ImportResult{}, existingErr
		}
		return ImportResult{}, kanbanError("board.task_already_exists", canonical)
	}
	seen := make([]string, 0, len(request.Files))
	for _, file := range request.Files {
		if err := validStoreDocumentPath(file.Name); err != nil {
			return ImportResult{}, err
		}
		if file.Name == "spec.md" {
			return ImportResult{}, kanbanError("board.transaction_invalid", file.Name)
		}
		if slices.ContainsFunc(seen, func(prev string) bool { return strings.EqualFold(prev, file.Name) }) {
			return ImportResult{}, kanbanError("board.import_attachment_name_must_be_unique", file.Name)
		}
		seen = append(seen, file.Name)
	}
	if err := tx.PutTaskRaw(id, "backlog", 1, tx.opID, false, renderImportedContract(request, size, includeSmallExtra), "null"); err != nil {
		return ImportResult{}, err
	}
	for _, file := range request.Files {
		if err := tx.PutDocumentNoBump(id, file.Name, file.Data); err != nil {
			return ImportResult{}, err
		}
	}
	return ImportResult{TaskID: id, State: "backlog", Path: "backlog/" + id, SourceKey: request.SourceKey}, nil
}

func (tx *Tx) MoveTask(taskID, target string, options MoveOptions) (Snapshot, error) {
	s, err := tx.Snapshot(taskID)
	if err != nil {
		return Snapshot{}, err
	}
	if _, err := tx.moveEntryTx(s.Entry, target, options); err != nil {
		return Snapshot{}, err
	}
	return tx.Snapshot(s.Entry.TaskID)
}

func (tx *Tx) Assign(taskID, assignee string, expected *uint64) (Snapshot, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return Snapshot{}, err
	}
	assignee, assignErr := NormalizeAssignee(assignee)
	if err := checkAssignInputGuard(assignErr); err != nil {
		return Snapshot{}, err
	}
	var s Snapshot
	if expected == nil {
		s, err = tx.Snapshot(id)
	} else {
		s, err = tx.Expect(id, "", *expected)
	}
	if err != nil {
		return Snapshot{}, err
	}
	ks, ok := projectCardManagement(s)
	if !ok {
		return Snapshot{}, kanbanError("board.transaction_invalid", s.Entry.State)
	}
	dupAssignee := len(fieldLines(s.Text, FieldAssignee)) > 1
	if _, accepted := cardManagementStep(ks, cardmanagement.AssignCard{
		CanonicalID: true, AssigneeValid: true, AuthAllowed: true, RevisionMatch: true, DupAssignee: dupAssignee,
	}); !accepted {
		if ks.Column == cardmanagement.ColumnTrash {
			return Snapshot{}, kanbanError("board.assign_trash", id)
		}
		if dupAssignee {
			return Snapshot{}, kanbanError("board.transaction_invalid", FieldAssignee)
		}
		return Snapshot{}, kanbanError("board.archived_final", s.Entry.TaskID)
	}
	text, err := setMetadata(s.Text, FieldAssignee, assignee)
	if err != nil {
		return Snapshot{}, err
	}
	if err := tx.PutDocument(id, "spec.md", []byte(text)); err != nil {
		return Snapshot{}, err
	}
	return tx.Snapshot(id)
}

func (tx *Tx) ConfirmRequest(taskID string, input ConfirmInput) (Snapshot, error) {
	return tx.MoveTask(taskID, "todo", MoveOptions{ExpectedRevision: &input.ExpectedRevision, confirmation: &input})
}

func (tx *Tx) SetDecisionMode(taskID string, mode DecisionMode) (Snapshot, error) {
	if err := checkSetDecisionModeInputGuard(mode); err != nil {
		return Snapshot{}, err
	}
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return Snapshot{}, err
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return Snapshot{}, err
	}
	ks, ok := projectCardManagement(s)
	if !ok {
		return Snapshot{}, kanbanError("board.transaction_invalid", s.Entry.State)
	}
	dupDecisionMode := len(fieldLines(s.Text, FieldDecisionMode)) > 1
	if _, accepted := cardManagementStep(ks, cardmanagement.SetDecisionMode{
		CanonicalID: true, ModeValid: true, Mode: managementDecisionMode(mode), DupDecisionMode: dupDecisionMode,
	}); !accepted {
		if err := decisionWritable(s); err != nil {
			return Snapshot{}, err
		}
		return Snapshot{}, kanbanError("board.transaction_invalid", FieldDecisionMode)
	}
	text, err := setMetadata(s.Text, FieldDecisionMode, string(mode))
	if err != nil {
		return Snapshot{}, err
	}
	if err := tx.PutDocument(id, "spec.md", []byte(text)); err != nil {
		return Snapshot{}, err
	}
	return tx.Snapshot(id)
}

func (tx *Tx) RecordDecision(taskID string, kind DecisionKind, in DecisionInput, now time.Time) (DecisionRecord, error) {
	var zero DecisionRecord
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return zero, err
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return zero, err
	}
	ks, ok := projectCardManagement(s)
	if !ok {
		return zero, kanbanError("board.transaction_invalid", s.Entry.State)
	}
	dupDecisionMode := len(fieldLines(s.Text, FieldDecisionMode)) > 1
	kernelKind, kindValid := managementDecisionKind(kind)
	writableErr, valErr := decisionWritable(s), validateDecision(kind, in)
	recBy, recByErr := personField("recorded_by", in.RecordedBy)
	recordedByValid, hasAuth, authFieldsValid := recByErr == nil && recBy != "", in.Authorization != nil, false
	if hasAuth {
		gb, gbErr := personField("authorization.granted_by", in.Authorization.GrantedBy)
		date, dateErr := time.Parse(time.DateOnly, in.Authorization.Date)
		authFieldsValid = gbErr == nil && gb != "" && decisionText(in.Authorization.Wording, 8192) && dateErr == nil && date.Format(time.DateOnly) == in.Authorization.Date
	}
	_, accepted := cardManagementStep(ks, cardmanagement.RecordDecision{
		CanonicalID: true, Kind: kernelKind, DupDecisionMode: dupDecisionMode,
		ChannelValid: valErr == nil, QuestionValid: valErr == nil, AnswerValid: valErr == nil, OptionsValid: valErr == nil,
		RecordedByValid: recordedByValid, HasAuthorization: hasAuth, AuthFieldsValid: authFieldsValid,
	})
	if !kindValid || !accepted {
		switch {
		case writableErr != nil:
			return zero, writableErr
		case kind == DecisionLeader && (DecisionModeOf(s.Text) != DecisionModeLeader || dupDecisionMode):
			return zero, kanbanError("board.decision_reserved")
		case valErr != nil:
			return zero, valErr
		case !recordedByValid:
			return zero, kanbanError("board.decision_invalid", "recorded_by")
		default:
			return zero, kanbanError("board.decision_reserved")
		}
	}
	recordID, err := operationID()
	if err != nil {
		return zero, err
	}
	record := DecisionRecord{Schema: 1, ID: recordID, TaskID: id, Kind: kind, CreatedAt: now.UTC(), DecisionInput: in}
	path := decisionPath(record.ID)
	if _, exists, err := tx.ReadDocument(id, path); err != nil {
		return zero, err
	} else if exists {
		return zero, kanbanError("board.decision_corrupt", id)
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return zero, err
	}
	indexEntry, err := json.Marshal(decisionIndexEntry{record.ID, record.Kind, record.CreatedAt, record.RecordedBy, path})
	if err != nil {
		return zero, err
	}
	if err := tx.PutDocumentNoBump(id, path, append(data, '\n')); err != nil {
		return zero, err
	}
	text := appendRecordSection(lfLineEndings(s.Text), SectionDecisions, string(indexEntry))
	if strings.Contains(s.Text, "\r\n") {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	return record, tx.PutDocument(id, "spec.md", []byte(text))
}

func (r *ReadTx) Decisions(taskID string) ([]DecisionRecord, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return nil, err
	}
	s, err := r.Snapshot(id)
	if err != nil {
		return nil, err
	}
	section, _ := SectionBody(s.Text, SectionDecisions)
	records, seen := []DecisionRecord{}, map[string]bool{}
	for line := range strings.SplitSeq(section, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var item decisionIndexEntry
		if json.Unmarshal([]byte(line), &item) != nil || !validDecisionID(item.ID) || item.Path != decisionPath(item.ID) || seen[item.ID] {
			return nil, kanbanError("board.decision_corrupt", id)
		}
		seen[item.ID] = true
		raw, exists, err := r.ReadDocument(id, item.Path)
		if err != nil {
			return nil, err
		}
		var record DecisionRecord
		if !exists || json.Unmarshal(raw, &record) != nil || record.Schema != 1 || record.ID != item.ID ||
			record.TaskID != id || record.Kind != item.Kind || !record.CreatedAt.Equal(item.CreatedAt) || record.RecordedBy != item.RecordedBy {
			return nil, kanbanError("board.decision_corrupt", id)
		}
		records = append(records, record)
	}
	return records, nil
}

func sortedMapKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}
