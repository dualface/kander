package board

import (
	"encoding/json"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/statemachine/cardlifecycle"
	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

func setMetadata(text, field, value string) (string, error) {
	if strings.ContainsAny(value, "\n\r") {
		return "", kanbanError("board.transaction_invalid", field)
	}
	matches := FieldLineRe(field).FindAllStringIndex(CardHeader(text), -1)
	if len(matches) > 1 {
		return "", kanbanError("board.transaction_invalid", field)
	}
	line := RenderField(field, value)
	if len(matches) == 1 {
		start, end := matches[0][0], matches[0][1]
		if text[end-1] == '\r' {
			end--
		}
		return text[:start] + line + text[end:], nil
	}
	at := strings.Index(text, "\n## ")
	ending := "\n"
	if at > 0 && text[at-1] == '\r' {
		at--
		ending = "\r\n"
	}
	if at < 0 {
		at = len(text)
	}
	return text[:at] + ending + line + ending + text[at:], nil
}

var moveTargets = map[string]completionevidence.MoveTarget{
	"working":  completionevidence.MoveTargetWorking,
	"done":     completionevidence.MoveTargetDone,
	"archived": completionevidence.MoveTargetArchived,
	"trash":    completionevidence.MoveTargetTrash,
}
var moveResults = map[string]completionevidence.MoveResult{
	"completed": completionevidence.MoveResultCompleted,
	"trashed":   completionevidence.MoveResultTrashed,
	"cancelled": completionevidence.MoveResultCancelled,
	"duplicate": completionevidence.MoveResultDuplicate,
	"wontfix":   completionevidence.MoveResultWontfix,
}

func moveMetadata(text, from, to string, o MoveOptions) (string, error) {
	var err error
	target := moveTargets[to]
	if !workflow.CompletionAllows(completionevidence.MoveOwner{Target: target, Owner: o.Owner != ""}) {
		return "", kanbanError("board.transaction_invalid", "--owner")
	}
	if o.start != nil {
		if text, err = renderStart(text, o.Owner, *o.start); err != nil {
			return "", err
		}
	} else if o.Owner != "" {
		text, err = setMetadata(text, FieldOwner, o.Owner)
		if err != nil {
			return "", err
		}

		if MetadataFrom(text, FieldSession) != "" {
			text, err = setMetadata(text, FieldSession, "")
			if err != nil {
				return "", err
			}
		}
		if MetadataFrom(text, FieldWindow) != "" {
			text, err = setMetadata(text, FieldWindow, "")
			if err != nil {
				return "", err
			}
		}
		text, err = setMetadata(text, FieldStartedAt, nowStamp())
		if err != nil {
			return "", err
		}
		text, err = NewClaimMetadata(text)
		if err != nil {
			return "", err
		}
	}
	if o.Result != "" {
		if !workflow.CompletionAllows(completionevidence.ExplicitResult{Target: target, Result: moveResults[o.Result], FromDone: from == "done"}) {
			return "", kanbanError("board.transaction_invalid", "--result")
		}
		text, err = setMetadata(text, FieldResult, o.Result)
		if err != nil {
			return "", err
		}
	}
	if workflow.CompletionAllows(completionevidence.TerminationRecord{Target: target}) {
		if !workflow.CompletionAllows(completionevidence.TerminationDecision{Reason: strings.TrimSpace(o.Reason) != "", Decision: strings.TrimSpace(o.Decision) != ""}) {
			return "", kanbanError("board.transaction_decision_required")
		}
		result := moveResults[MetadataFrom(text, FieldResult)]
		if !workflow.CompletionAllows(completionevidence.ArchiveStanding{Target: target, Result: result, FromDone: from == "done"}) {
			return "", kanbanError("board.transaction_invalid", "completed")
		}
		if workflow.CompletionAllows(completionevidence.NeedsDuplicateTarget{Result: result}) {
			if _, err = NormalizeTaskID(o.DuplicateOf); err != nil {
				return "", err
			}
		}
		record := map[string]string{"at": nowStamp(), "reason": o.Reason, "decision_reference": o.Decision, "duplicate_of": o.DuplicateOf}
		b, _ := json.Marshal(record)
		text = appendRecordSection(text, "LIFECYCLE_DECISION", string(b))
	} else if !workflow.CompletionAllows(completionevidence.OrdinaryMoveOptions{
		Target: target, FromReview: from == "review", Owner: o.Owner != "",
		Reason: o.Reason != "", Duplicate: o.DuplicateOf != "", Decision: o.Decision != "",
	}) {
		return "", kanbanError("board.transaction_invalid", "termination options")
	}
	return text, nil
}

type UpdateOptions struct {
	Document         string
	Text             string
	ExpectedRevision uint64
	ContractDecision string
}

var managedFields = []string{FieldOwner, FieldSession, FieldWindow, FieldStartedAt, FieldFinishedAt, FieldResult, FieldLanguage, FieldCreatedAt, FieldSubmitter, FieldRequest, FieldAssignee, FieldDecisionMode, "REVISION", "OPERATION_ID", "EXECUTION_EPOCH", "DISPATCH_ID", "REVIEWS"}
var frozenSections = []string{SectionGoal, SectionUserDecisions, SectionExpectedOutcome, SectionAcceptanceCriteria, SectionOutOfScope}

func frozenContract(text string) map[string]string {
	group := TaskGroupFrom(text)
	if group == "" {
		if lines := fieldLines(text, FieldTaskGroup); len(lines) > 1 {
			group = strings.Join(lines, "\n")
		}
	}
	fields := map[string]string{"TASK_GROUP": group, "SIZE": MetadataFrom(text, "SIZE")}
	if handoffTo := HandoffToFrom(text); handoffTo != "" {
		fields[FieldHandoffTo] = handoffTo
	}
	if a, err := AssessmentOf("large", text); err == nil && a.Present {
		fields[FieldDifficulty] = a.Difficulty
		fields[FieldRisk] = a.Risk
		fields[FieldScale] = a.Scale
	}

	if target := MetadataFrom(text, FieldIntegrationTarget); target != "" {
		fields[FieldIntegrationTarget] = target
	}
	for name, lines := range pinFrozenFields(text) {
		fields[name] = lines
	}
	for _, h := range frozenSections {
		body, ok := SectionBody(text, h)
		if ok {
			fields[h] = body
		}
	}

	discussion, _ := SectionBody(text, SectionDiscussion)
	for _, line := range strings.Split(discussion, "\n") {
		if HasMarkerPrefix(line, MarkerPrerequisites) {
			fields["PREREQUISITES"] = line
		}
	}
	return fields
}

var acceptanceTickRe = regexp.MustCompile(`(?m)^- \[x\] `)

func fieldLines(text, name string) []string {
	return FieldLineRe(name).FindAllString(CardHeader(text), -1)
}
func validSpecUpdate(id, old, next, state, decision string) (string, error) {
	converting := ConvertsRetiredSpec(id, old, next)

	for _, field := range append(append([]string(nil), managedFields...), FieldTaskGroup, FieldHandoffTo, "SIZE", FieldDifficulty, FieldRisk, FieldScale, FieldType, FieldTaskBranch, FieldIntegrationTarget) {
		if len(fieldLines(next, field)) > 1 {
			return "", withUpdateHint(kanbanError("board.transaction_invalid", field), "board.update_hint_duplicate")
		}
	}
	for _, section := range append(append([]string(nil), frozenSections...), SectionDiscussion, "REVIEWS", SectionDecisions, "DISPATCHES", "CONTRACT_DECISIONS", "LIFECYCLE_DECISION", SectionConfirmations) {
		re := regexp.MustCompile(`(?m)^## ` + regexp.QuoteMeta(section) + `[ \t\r]*$`)
		if len(re.FindAllStringIndex(next, -1)) > 1 {
			return "", withUpdateHint(kanbanError("board.transaction_invalid", section), "board.update_hint_duplicate")
		}
	}
	if _, err := prerequisiteIDsFrom(next, "update"); err != nil {
		return "", err
	}
	if _, err := IntegrationTargetOf(next); err != nil {
		return "", err
	}
	if out, err := ValidateHandoffToSyntax(id, HandoffToFrom(next)); err != nil {
		return "", err
	} else if out != "" && TaskGroupFrom(next) != "" {
		return "", kanbanError("board.handoff_group_forbidden", id)
	}
	if field := pinDuplicateField(next); field != "" {
		return "", withUpdateHint(kanbanError("board.transaction_invalid", field), "board.update_hint_duplicate")
	}
	if field := pinManagedViolation(old, next); field != "" {
		return "", withUpdateHint(kanbanError("board.transaction_managed", field), "board.update_hint_resolved")
	}

	for _, field := range managedFields {
		if converting && (field == "DISPATCH_ID" || field == "EXECUTION_EPOCH") && len(fieldLines(next, field)) == 0 {
			continue
		}
		if !reflect.DeepEqual(fieldLines(old, field), fieldLines(next, field)) {
			return "", withUpdateHint(kanbanError("board.transaction_managed", field), managedFieldHint(field))
		}
	}
	for _, section := range []string{"REVIEWS", SectionDecisions, "DISPATCHES", "REVIEW_DISPOSITIONS", "CONTRACT_DECISIONS", "LIFECYCLE_DECISION", SectionConfirmations} {
		a, ok := SectionBody(old, section)
		b, present := SectionBody(next, section)
		if ok != present || a != b {
			return "", withUpdateHint(kanbanError("board.transaction_managed", section), managedSectionHints[section])
		}
	}
	if state != "backlog" && state != "archived" {
		if err := checkAssessmentNotLowered(old, next); err != nil {
			return "", err
		}
	}
	before, after := frozenContract(old), frozenContract(next)
	k, ok := updateState(state, old)
	if !ok {
		return "", kanbanError("board.transaction_invalid", state)
	}
	change, decided := contractChange(before, after), strings.TrimSpace(decision) != ""
	updated, accepted := lifecycleStep(k, cardlifecycle.Update{Change: change, Decision: decided})
	if !accepted {
		if change != cardlifecycle.ChangeNone && !decided {
			return "", withUpdateHint(kanbanError("board.transaction_decision_required"), "board.update_hint_frozen")
		}
		return "", kanbanError("board.archived_final", id)
	}
	if updated.Decisions > k.Decisions {

		next = appendRecordSection(next, "CONTRACT_DECISIONS", contractDecisionRecord(decision, before, after))
	}
	return next, nil
}

func withUpdateHint(err *Error, hint string) *Error {
	err.Message += "\n" + t(hint)
	return err
}

func managedFieldHint(field string) string {
	switch field {
	case FieldOwner, FieldStartedAt:
		return "board.update_hint_owner"
	case FieldSession, FieldWindow:
		return "board.update_hint_session"
	case FieldFinishedAt, FieldResult:
		return "board.update_hint_result"
	case FieldLanguage, FieldCreatedAt:
		return "board.update_hint_created"
	case FieldSubmitter:
		return "board.update_hint_submitter"
	case FieldAssignee:
		return "board.update_hint_assignee"
	case FieldRequest:
		return "board.update_hint_request"
	case FieldDecisionMode:
		return "board.update_hint_decision_mode"
	case "DISPATCH_ID", "EXECUTION_EPOCH":
		return "board.update_hint_dispatch_field"
	}
	return "board.update_hint_internal"
}

var managedSectionHints = map[string]string{
	"REVIEWS":             "board.update_hint_reviews_section",
	SectionDecisions:      "board.update_hint_decisions_section",
	"DISPATCHES":          "board.update_hint_dispatches_section",
	"REVIEW_DISPOSITIONS": "board.update_hint_dispositions_section",
	"CONTRACT_DECISIONS":  "board.update_hint_contract_decisions_section",
	"LIFECYCLE_DECISION":  "board.update_hint_lifecycle_section",
	SectionConfirmations:  "board.update_hint_confirmations_section",
}

func managedDocumentPart(part string) bool {
	switch strings.ToLower(part) {
	case "reviews", "decisions", "dispatches", "manifest.json", "checkpoint.json", "index.json":
		return true
	}
	return false
}

func (tx *Tx) UpdateDocumentFull(id string, o UpdateOptions) error {
	id, err := NormalizeTaskID(id)
	if err != nil {
		return err
	}
	if err := checkPutDocumentUTF8Guard(utf8.ValidString(o.Text) && utf8.ValidString(o.ContractDecision), o.Document); err != nil {
		return err
	}
	return tx.runBoardTx(func(tx *Transaction) error {
		s, err := tx.Expect(id, "", o.ExpectedRevision)
		if err != nil {
			return err
		}
		crlfCard := false
		if o.Document == "spec.md" {
			crlfCard = strings.Contains(s.Text, "\r\n")
			s.Text = lfLineEndings(s.Text)
			o.Text = lfLineEndings(o.Text)
			o.Text = normalizeLegacyInput(o.Text, s.legacy)
		}
		converting := o.Document == "spec.md" && ConvertsRetiredSpec(id, s.Text, o.Text)
		execErr := tx.requireFullExecution(s)
		if converting {
			execErr = nil
		}
		var pathErr error
		if execErr == nil {
			_, pathErr = documentPath(s.Entry, o.Document)
		}
		if err = checkPutDocumentPathGuard(s, o.Document, o.ContractDecision != "", execErr, nil, pathErr); err != nil {
			return err
		}
		text := o.Text
		var specErr error
		if o.Document == "spec.md" {
			state := s.Entry.State
			version, err := tx.readVersionRecord(id)
			if err != nil {
				return err
			}
			if version.ContractFrozen && state == "backlog" {
				state = "frozen"
			}
			specErr = CheckLegacyGroupCard(id, text)
			if specErr == nil {
				specErr = CheckAddedGroupPrerequisites(id, s.Text, text)
			}
			if specErr == nil && !converting && len(fieldLines(text, FieldTaskGroup)) > len(fieldLines(s.Text, FieldTaskGroup)) {
				specErr = kanbanError("board.groups_retired")
			}
			if specErr == nil && converting {
				specErr = tx.checkLegacyGroupConversionDependents(id, s.Text)
			}
			if specErr == nil {
				specErr = rejectFrozenHandoffMutation(tx, s, text)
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
					if text, err = tx.readRawCardDocument(s); err != nil {
						return err
					}
				} else if crlfCard {
					text = strings.ReplaceAll(text, "\n", "\r\n")
				}
			}
		}
		if err = checkPutDocumentCommitGuard(s, o.Document, o.ContractDecision != "", specErr); err != nil {
			return err
		}
		return tx.Put(id, o.Document, text)
	})
}

func lfLineEndings(text string) string {
	return strings.ReplaceAll(text, "\r\n", "\n")
}

func appendRecordSection(text, heading, record string) string {
	re := regexp.MustCompile(`(?m)^## ` + regexp.QuoteMeta(heading) + `[ \t\r]*$`)
	at := re.FindStringIndex(text)
	if at == nil {
		return strings.TrimRight(text, "\n") + "\n\n## " + heading + "\n\n" + record + "\n"
	}
	end := len(text)
	if next := headingRe.FindStringIndex(text[at[1]:]); next != nil {
		end = at[1] + next[0]
	}
	return strings.TrimRight(text[:end], "\n") + "\n\n" + record + "\n\n" + text[end:]
}

func contractDecisionRecord(decision string, before, after map[string]string) string {
	record := struct {
		At            string `json:"at"`
		Decision      string `json:"decision"`
		Before, After map[string]string
	}{nowStamp(), decision, before, after}
	b, _ := json.MarshalIndent(record, "", "  ")
	return "```json\n" + string(b) + "\n```"
}

func (tx *Transaction) checkLegacyGroupConversionDependents(id, oldText string) error {
	groups := LegacyGroupIDsOf(oldText)
	if len(groups) == 0 {
		return nil
	}
	groupSet := make(map[string]struct{}, len(groups))
	for _, g := range groups {
		if ValidTaskGroup(g) {
			groupSet[g] = struct{}{}
		}
	}
	if len(groupSet) == 0 {
		return nil
	}
	b, err := tx.sqliteRead.BoardView()
	if err != nil {
		return err
	}
	var dependents []string
	matched := map[string]struct{}{}
	for _, otherID := range slices.Sorted(maps.Keys(b.Entries)) {
		if otherID == id {
			continue
		}
		if _, closed := closedImportStates[b.Entries[otherID].State]; closed {
			continue
		}
		otherText, err := b.Document(otherID)
		if err != nil || IsLegacyGroupCard(otherText) {
			continue
		}
		refs, err := PrerequisiteIDsFrom(otherText, otherID)
		if err != nil {
			continue
		}
		for _, ref := range refs {
			if _, ok := groupSet[ref]; ok {
				dependents = append(dependents, otherID)
				matched[ref] = struct{}{}
				break
			}
		}
	}
	if len(dependents) == 0 {
		return nil
	}
	return kanbanError(
		"legacy_group.conversion_blocked_by_dependents",
		id,
		strings.Join(slices.Sorted(maps.Keys(matched)), ", "),
		strings.Join(dependents, ", "),
	)
}
