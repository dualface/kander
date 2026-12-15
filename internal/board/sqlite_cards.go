package board

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/statemachine/cardlifecycle"
	"github.com/dualface/kander/v2/internal/statemachine/cardmanagement"
	"github.com/dualface/kander/v2/internal/statemachine/issueimport"
)

func (tx *Tx) NewTask(input NewTaskInput) (Snapshot, error) {
	kind, slug, title := input.Kind, input.Slug, strings.TrimSpace(input.Title)
	slugValid := slugRe.MatchString(slug)
	titleValid := title != "" && !strings.ContainsAny(title, "\n\r")
	_, kindValid := typeNames[kind]
	submitter, submitterErr := personField(FieldSubmitter, input.Submitter)
	description, descErr := normalizeRequestDescription(input.Description)
	if _, accepted := checkCreateCardGuard(cardmanagement.CreateCard{
		SlugValid:      slugValid,
		TitleValid:     titleValid,
		KindValid:      kindValid,
		SubmitterValid: submitterErr == nil,
		DescValid:      descErr == nil,
		IdFree:         true,
		HasRequestDesc: description != "",
	}); !accepted {
		if !slugValid {
			return Snapshot{}, kanbanError("board.slug_may_contain_only_lowercase_ascii_letters_digits_and")
		}
		if !titleValid {
			return Snapshot{}, kanbanError("board.title_must_not_be_empty_or_contain_newlines")
		}
		if !kindValid {
			return Snapshot{}, kanbanError("board.unknown_task_type", kind)
		}
		if submitterErr != nil {
			return Snapshot{}, submitterErr
		}
		return Snapshot{}, descErr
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
		SlugValid:      slugValid,
		TitleValid:     titleValid,
		KindValid:      kindValid,
		SubmitterValid: submitterErr == nil,
		DescValid:      descErr == nil,
		IdFree:         !exists,
		HasRequestDesc: description != "",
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
	request.Submitter, err = personField(FieldSubmitter, request.Submitter)
	if err != nil {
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
		switch {
		case existingErr != nil:
			st, _ = issueimport.Step(st, issueimport.InspectCard{Kind: issueimport.CardKindCorruptOrReadError}, boardImportParams)
		case found:
			st, _ = issueimport.Step(st, issueimport.InspectCard{Kind: issueimport.CardKindValidSameKeyKnownSchema}, boardImportParams)
		}
	}
	id, decided := importTaskID(st, canonical, alternative, view)
	if issueimport.ShouldReuse(decided, boardImportParams) {
		return ImportResult{
			TaskID:    existing.TaskID,
			State:     existing.State,
			Path:      existing.Path,
			Existing:  true,
			SourceKey: request.SourceKey,
		}, nil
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
		for _, prev := range seen {
			if strings.EqualFold(prev, file.Name) {
				return ImportResult{}, kanbanError("board.import_attachment_name_must_be_unique", file.Name)
			}
		}
		seen = append(seen, file.Name)
	}

	text := renderImportedContract(request, size, includeSmallExtra)
	if err := tx.PutTaskRaw(id, "backlog", 1, tx.opID, false, text, "null"); err != nil {
		return ImportResult{}, err
	}
	for _, file := range request.Files {
		if err := tx.PutDocumentNoBump(id, file.Name, file.Data); err != nil {
			return ImportResult{}, err
		}
	}
	return ImportResult{
		TaskID:    id,
		State:     "backlog",
		Path:      "backlog/" + id,
		SourceKey: request.SourceKey,
	}, nil
}

func (tx *Tx) UpdateDocument(taskID string, o UpdateOptions) (Snapshot, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return Snapshot{}, err
	}
	if err := checkPutDocumentUTF8Guard(utf8.ValidString(o.Text) && utf8.ValidString(o.ContractDecision), o.Document); err != nil {
		return Snapshot{}, err
	}
	s, err := tx.Expect(id, "", o.ExpectedRevision)
	if err != nil {
		return Snapshot{}, err
	}
	row, _, err := tx.GetTaskRow(id)
	if err != nil {
		return Snapshot{}, err
	}
	crlfCard := false
	rawText := s.Text
	if o.Document == "spec.md" {
		crlfCard = strings.Contains(s.Text, "\r\n")
		s.Text = lfLineEndings(s.Text)
		o.Text = lfLineEndings(o.Text)
		o.Text = normalizeLegacyInput(o.Text, s.legacy)
	}
	execErr := tx.requireExecutionTx(s, o.Authorization, true)
	var wrapErr, pathErr error
	if execErr == nil {
		wrapErr = tx.validateWrapUpUpdateTx(s, o)
	}
	if execErr == nil && wrapErr == nil {
		pathErr = validStoreDocumentPath(o.Document)
	}
	if err := checkPutDocumentPathGuard(s, o.Document, o.ContractDecision != "", execErr, wrapErr, pathErr); err != nil {
		return Snapshot{}, err
	}

	text := o.Text
	var specErr error
	if o.Document == "spec.md" {
		state := s.Entry.State
		if row.ContractFrozen && state == "backlog" {
			state = "frozen"
		}
		specErr = tx.rejectCheckpointedRegroupTx(s.Text, text)
		if specErr == nil {
			specErr = tx.rejectReviewedRegroupTx(s, text)
		}
		if specErr == nil && len(fieldLines(s.Text, FieldSize)) > 0 && len(fieldLines(text, FieldSize)) == 0 {
			specErr = kanbanError("board.size_invalid", id)
		}
		if specErr == nil {
			if applied, err := applyAssessment(id, s.Text, text); err != nil {
				specErr = err
			} else {
				text = applied
			}
		}
		if specErr == nil {
			if validated, err := validSpecUpdate(id, s.Text, text, state, o.ContractDecision); err != nil {
				specErr = err
			} else {
				text = validated
			}
		}
		if specErr == nil {
			if s.legacy && text == s.Text {
				text = rawText
			} else if crlfCard {
				text = strings.ReplaceAll(text, "\n", "\r\n")
			}
		}
	}
	if err := checkPutDocumentCommitGuard(s, o.Document, o.ContractDecision != "", specErr); err != nil {
		return Snapshot{}, err
	}
	if err := tx.PutDocument(id, o.Document, []byte(text)); err != nil {
		return Snapshot{}, err
	}
	return tx.Snapshot(id)
}

func (tx *Tx) rejectCheckpointedRegroupTx(before, after string) error {
	oldGroup, nextGroup := TaskGroupFrom(before), TaskGroupFrom(after)
	if oldGroup == nextGroup {
		return nil
	}
	for _, group := range []string{oldGroup, nextGroup} {
		if !validDispatchID(group) {
			continue
		}
		if validStoreGroupID(group) != nil {
			continue
		}
		_, exists, err := tx.ReadGroupDocument(group, "checkpoint.json")
		if err != nil {
			return err
		}
		if exists {
			return withUpdateHint(kanbanError("board.update_group_checkpointed", group), "board.update_hint_group_checkpointed")
		}
	}
	return nil
}

func (tx *Tx) rejectReviewedRegroupTx(s Snapshot, after string) error {
	if s.Entry.State == "archived" || TaskGroupFrom(s.Text) == TaskGroupFrom(after) {
		return nil
	}
	if p, planned, err := tx.readTaskPlanTx(s.Entry.TaskID); err != nil {
		return err
	} else if planned {
		return reviewError("cannot change TASK_GROUP of " + s.Entry.TaskID + ": card belongs to review plan " + p.PlanID)
	}
	if idx, err := ParseReviewIndexes(s.Text); err != nil {
		return err
	} else if len(idx) > 0 {
		return reviewError("cannot change TASK_GROUP of " + s.Entry.TaskID + ": card has review run records")
	}
	return nil
}

func (tx *Tx) MoveTask(taskID, target string, options MoveOptions) (Snapshot, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return Snapshot{}, err
	}
	if _, ok := stateSet[target]; !ok {
		return Snapshot{}, kanbanError("board.unknown_state", target)
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return Snapshot{}, err
	}
	if options.ExpectedRevision != nil && s.Revision != *options.ExpectedRevision {
		return Snapshot{}, staleTaskError(id, *options.ExpectedRevision, s.Revision, "", s.Entry.State)
	}
	row, _, err := tx.GetTaskRow(id)
	if err != nil {
		return Snapshot{}, err
	}

	if options.confirmation != nil {
		if err := checkConfirmation(s); err != nil {
			return Snapshot{}, err
		}
	} else if s.Entry.State == "backlog" && target == "todo" {
		if err := checkPlainMoveToTodoGuard(s); err != nil {
			return Snapshot{}, err
		}
	}
	if err := requireNotArchived(s); err != nil {
		return Snapshot{}, err
	}

	replayed, settled, err := tx.stageDispatchMoveTx(s, target, options)
	if err != nil {
		return Snapshot{}, err
	}
	if options.Replayed != nil {
		*options.Replayed = replayed
	}
	if replayed {
		return s, nil
	}

	sameColumn := options.Authorization.DispatchID != "" && target == "working" && s.Entry.State == "working"
	if !allowedMove(s.Entry.State, target) && !(sameColumn && allowedDispatchMove(s.Entry.State, true)) {
		return Snapshot{}, kanbanError("board.move_not_allowed", s.Entry.State, target)
	}

	updated, err := moveMetadata(s.Text, s.Entry.State, target, options)
	if err != nil {
		return Snapshot{}, err
	}
	if settled {
		if updated, err = clearDispatchBinding(updated); err != nil {
			return Snapshot{}, err
		}
	}
	if err := tx.validateTargetTx(s.Entry, target, updated); err != nil {
		return Snapshot{}, err
	}
	if options.confirmation != nil {
		updated, err = appendConfirmation(updated, *options.confirmation)
		if err != nil {
			return Snapshot{}, err
		}
	}
	if target == "done" {
		if _, err := tx.ValidateTaskReview(id, true); err != nil {
			return Snapshot{}, err
		}
		if err := tx.stageResidualCompletionTx(id, updated, options.ResidualActivation); err != nil {
			return Snapshot{}, err
		}
		updated, err = completionMetadata(updated)
		if err != nil {
			return Snapshot{}, err
		}
	}

	if s.Revision == ^uint64(0) {
		return Snapshot{}, kanbanError("board.transaction_invalid", "revision overflow")
	}
	nextRev := s.Revision + 1
	frozen := row.ContractFrozen || target == "todo" || target == "working" || target == "review" || target == "done" || target == "archived"

	if err := tx.PutTaskRaw(id, target, nextRev, tx.opID, frozen, updated, row.ClaimJSON); err != nil {
		return Snapshot{}, err
	}
	if target == "archived" {
		if err := tx.stageArchivePruneIntentTx(id); err != nil {
			return Snapshot{}, err
		}
	}
	return tx.Snapshot(id)
}

func (tx *Tx) validateTargetTx(entry Entry, targetState, text string) error {
	if targetState != "done" {
		return validateTarget(entry, targetState, text)
	}
	if !storedTerminalResult(targetState, text) {
		return kanbanError("board.before_moving_to_done_set_completed")
	}
	if !UsesReport(entry.Kind, text) {
		summary, ok := SectionBody(text, SectionSummary)
		if !ok || summary == "" || ContainsPlaceholder(summary) {
			return kanbanError("board.complete_the_summary_before_moving_a_small_task_to")
		}
		return nil
	}
	data, found, err := tx.ReadDocument(entry.TaskID, "report.md")
	if err != nil {
		return kanbanError("board.cannot_read_large_task_report_md", err.Error())
	}
	if !found {
		return kanbanError("board.complete_report_md_before_moving_a_large_task_to")
	}
	if !utf8.Valid(data) {
		return kanbanError("board.large_task_report_md_is_not_valid_utf_8", "report.md")
	}
	if strings.TrimSpace(string(data)) == "" {
		return kanbanError("board.complete_report_md_before_moving_a_large_task_to")
	}
	return nil
}

func (tx *Tx) RollbackTask(taskID, originalText, targetState, reason string, expectedRevision uint64, fence ExecutionFence) (Snapshot, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return Snapshot{}, err
	}
	s, err := tx.Expect(id, "", expectedRevision)
	if err != nil {
		return Snapshot{}, err
	}
	if err := tx.requireExecutionTx(s, authFrom(s.Text), false); err != nil {
		return Snapshot{}, err
	}
	if authFrom(originalText) != authFrom(s.Text) {
		return Snapshot{}, dispatchError(id)
	}
	nextState := s.Entry.State
	if targetState != "" && targetState != s.Entry.State {
		k, _ := columnState(s.Entry.State)
		if _, ok := lifecycleStep(k, cardlifecycle.Rollback{ToTodo: targetState == "todo", Owns: true}); !ok || targetState != "todo" {
			return Snapshot{}, coordinatorError("start rollback binding")
		}
		nextState = targetState
	}
	if err := tx.stageExecutionRollbackTx(s, originalText, nextState, reason, fence); err != nil {
		return Snapshot{}, err
	}
	row, _, err := tx.GetTaskRow(id)
	if err != nil {
		return Snapshot{}, err
	}
	if s.Revision == ^uint64(0) {
		return Snapshot{}, kanbanError("board.transaction_invalid", "revision overflow")
	}
	if err := tx.PutTaskRaw(id, nextState, s.Revision+1, tx.opID, row.ContractFrozen, originalText, row.ClaimJSON); err != nil {
		return Snapshot{}, err
	}
	return tx.Snapshot(id)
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
		CanonicalID:   true,
		AssigneeValid: true,
		AuthAllowed:   true,
		RevisionMatch: true,
		DupAssignee:   dupAssignee,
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
	return tx.MoveTask(taskID, "todo", MoveOptions{
		ExpectedRevision: &input.ExpectedRevision,
		confirmation:     &input,
	})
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
		CanonicalID:     true,
		ModeValid:       true,
		Mode:            managementDecisionMode(mode),
		DupDecisionMode: dupDecisionMode,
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
	writableErr := decisionWritable(s)
	valErr := validateDecision(kind, in)
	recBy, recByErr := personField("recorded_by", in.RecordedBy)
	recordedByValid := recByErr == nil && recBy != ""
	hasAuth := in.Authorization != nil
	authFieldsValid := false
	if hasAuth {
		gb, gbErr := personField("authorization.granted_by", in.Authorization.GrantedBy)
		date, dateErr := time.Parse(time.DateOnly, in.Authorization.Date)
		authFieldsValid = gbErr == nil && gb != "" &&
			decisionText(in.Authorization.Wording, 8192) &&
			dateErr == nil && date.Format(time.DateOnly) == in.Authorization.Date
	}
	_, accepted := cardManagementStep(ks, cardmanagement.RecordDecision{
		CanonicalID:      true,
		Kind:             kernelKind,
		DupDecisionMode:  dupDecisionMode,
		ChannelValid:     valErr == nil,
		QuestionValid:    valErr == nil,
		AnswerValid:      valErr == nil,
		OptionsValid:     valErr == nil,
		RecordedByValid:  recordedByValid,
		HasAuthorization: hasAuth,
		AuthFieldsValid:  authFieldsValid,
	})
	if !kindValid || !accepted {
		if writableErr != nil {
			return zero, writableErr
		}
		if kind == DecisionLeader && (DecisionModeOf(s.Text) != DecisionModeLeader || dupDecisionMode) {
			return zero, kanbanError("board.decision_reserved")
		}
		if valErr != nil {
			return zero, valErr
		}
		if !recordedByValid {
			return zero, kanbanError("board.decision_invalid", "recorded_by")
		}
		return zero, kanbanError("board.decision_reserved")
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
	if err := tx.PutDocument(id, "spec.md", []byte(text)); err != nil {
		return zero, err
	}
	return record, nil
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
	records := []DecisionRecord{}
	seen := map[string]bool{}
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
		if !exists {
			return nil, kanbanError("board.decision_corrupt", id)
		}
		var record DecisionRecord
		if json.Unmarshal(raw, &record) != nil || record.Schema != 1 || record.ID != item.ID ||
			record.TaskID != id || record.Kind != item.Kind || !record.CreatedAt.Equal(item.CreatedAt) ||
			record.RecordedBy != item.RecordedBy {
			return nil, kanbanError("board.decision_corrupt", id)
		}
		records = append(records, record)
	}
	return records, nil
}

func (tx *Tx) stageArchivePruneIntentTx(taskID string) error {
	b, err := json.MarshalIndent(pruneIntent{Schema: 1, TaskID: taskID, At: nowStamp()}, "", "  ")
	if err != nil {
		return err
	}
	return tx.PutGroupDocument(pruneControlGroup, pruneIntentName(taskID), append(b, '\n'))
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
