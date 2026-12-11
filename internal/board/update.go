package board

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/cardlifecycle"
	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

func baseEntryName(e Entry) string { return filepath.Base(e.Path) }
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

// Unknown and absent strings project to Other. A missing result preserves the
// existing metadata, which is checked after any explicit result is written.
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
		// Manual claim/reclaim starts no launcher session; clear stale SESSION/WINDOW
		// only when non-empty so minimal cards without those header lines stay untouched.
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

// UpdateOptions constrains an agent-authored replacement to one expected revision.
type UpdateOptions struct {
	Transaction      TransactionExtension
	Document         string
	Text             string
	ExpectedRevision uint64
	ContractDecision string
	Authorization    ExecutionAuthorization
}

var managedFields = []string{FieldOwner, FieldSession, FieldWindow, FieldStartedAt, FieldFinishedAt, FieldResult, FieldLanguage, FieldCreatedAt, FieldSubmitter, FieldRequest, FieldAssignee, FieldDecisionMode, "REVISION", "OPERATION_ID", "EXECUTION_EPOCH", "DISPATCH_ID", "REVIEWS"}
var frozenSections = []string{SectionGoal, SectionUserDecisions, SectionExpectedOutcome, SectionAcceptanceCriteria, SectionOutOfScope}

func frozenContract(text string) map[string]string {
	fields := map[string]string{"TASK_GROUP": TaskGroupFrom(text), "SIZE": MetadataFrom(text, "SIZE")}
	if a, err := AssessmentOf("large", text); err == nil && a.Present {
		fields[FieldDifficulty] = a.Difficulty
		fields[FieldRisk] = a.Risk
		fields[FieldScale] = a.Scale
	}
	// Like the pin fields, the target joins the frozen record only when set, so
	// cards without it keep the exact shape of their contract decisions.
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
	// Keep dependency records frozen even when the rest of DISCUSSION is edited.
	discussion, _ := SectionBody(text, SectionDiscussion)
	for _, line := range strings.Split(discussion, "\n") {
		if HasMarkerPrefix(line, MarkerPrerequisites) {
			fields["PREREQUISITES"] = line
		}
	}
	return fields
}

// acceptanceTickRe matches the top-level acceptance checkbox markers the
// executing agent may toggle; indented and uppercase markers stay frozen.
var acceptanceTickRe = regexp.MustCompile(`(?m)^- \[x\] `)

// fieldLines returns the header lines of one metadata field.
func fieldLines(text, name string) []string {
	return FieldLineRe(name).FindAllString(CardHeader(text), -1)
}
func validSpecUpdate(id, old, next, state, decision string) (string, error) {
	// Duplicate headings and metadata create ambiguous contracts across readers.
	for _, field := range append(append([]string(nil), managedFields...), FieldTaskGroup, "SIZE", FieldDifficulty, FieldRisk, FieldScale, FieldType, FieldTaskBranch, FieldIntegrationTarget) {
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
	if field := pinDuplicateField(next); field != "" {
		return "", withUpdateHint(kanbanError("board.transaction_invalid", field), "board.update_hint_duplicate")
	}
	if field := pinManagedViolation(old, next); field != "" {
		return "", withUpdateHint(kanbanError("board.transaction_managed", field), "board.update_hint_resolved")
	}

	for _, field := range managedFields {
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
		// Store the authoritative authorization and diff in the operation's staged
		// body; this section is protected on subsequent agent updates.
		next = appendRecordSection(next, "CONTRACT_DECISIONS", contractDecisionRecord(decision, before, after))
	}
	return next, nil
}

// withUpdateHint appends the recovery step for an update rejection. The code and
// the shared message stay unchanged, so move and other callers of the same key
// keep their exact text.
func withUpdateHint(err *Error, hint string) *Error {
	err.Message += "\n" + t(hint)
	return err
}

// managedFieldHint names the command that owns a managed metadata line.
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

// Producer-owned paths are excluded from ordinary updates and migration edits.
func managedDocumentPart(part string) bool {
	switch strings.ToLower(part) {
	case "reviews", "decisions", "dispatches", "manifest.json", "checkpoint.json", "index.json":
		return true
	}
	return false
}

// UpdateDocument accepts only ordinary documents; lifecycle fields and producer
// records require their dedicated APIs, including on backlog cards.
func UpdateDocument(root, id string, o UpdateOptions) error {
	id, err := NormalizeTaskID(id)
	if err != nil {
		return err
	}
	if err := checkPutDocumentUTF8Guard(utf8.ValidString(o.Text) && utf8.ValidString(o.ContractDecision), o.Document); err != nil {
		return err
	}
	scope := LockScope{Tasks: []string{id}}
	if o.Document == "spec.md" {
		scope.Groups = []string{reviewControlGroup}
	}
	return WithTransaction(root, scope, func(tx *Transaction) error {
		s, err := tx.Expect(id, "", o.ExpectedRevision)
		if err != nil {
			return err
		}
		// Every check of the body compares lines byte for byte, so both sides use
		// LF: a card or a submission may carry CRLF from a Windows editor or from
		// a template a CRLF build embedded. The stored body then takes the line
		// ending of the card, as the other producers of a CRLF card do.
		crlfCard := false
		if o.Document == "spec.md" {
			crlfCard = strings.Contains(s.Text, "\r\n")
			s.Text = lfLineEndings(s.Text)
			o.Text = lfLineEndings(o.Text)
			// The snapshot text already carries English schema names. A submission
			// for a legacy card, or one that is itself a legacy card, is read the
			// same way, so both sides of every comparison below agree.
			o.Text = normalizeLegacyInput(o.Text, s.legacy)
		}
		execErr := tx.requireExecution(s, o.Authorization, true)
		var wrapErr, pathErr error
		if execErr == nil {
			wrapErr = tx.validateWrapUpUpdate(s, o)
		}
		if execErr == nil && wrapErr == nil {
			_, pathErr = documentPath(s.Entry, o.Document)
		}
		if err = checkPutDocumentPathGuard(s, o.Document, o.ContractDecision != "", execErr, wrapErr, pathErr); err != nil {
			return err
		}
		text := o.Text
		var specErr error
		if o.Document == "spec.md" {
			state := s.Entry.State
			version, err := readVersion(root, id)
			if err != nil {
				return err
			}
			if version.ContractFrozen && state == "backlog" {
				state = "frozen"
			}
			specErr = rejectCheckpointedRegroup(tx, s.Text, text)
			if specErr == nil {
				specErr = rejectReviewedRegroup(tx, s, text)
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
					// Nothing changed, so the card keeps the bytes it has; the write
					// still publishes a new revision.
					if text, err = readDocument(s.Entry); err != nil {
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
	}, o.Transaction)
}

// lfLineEndings replaces each CRLF line ending with LF. A lone CR is content,
// not a line ending, and stays.
func lfLineEndings(text string) string {
	return strings.ReplaceAll(text, "\r\n", "\n")
}

// rejectCheckpointedRegroup keeps the member set a coordinator froze: a card can
// neither leave nor enter a group that has a checkpoint. The check reads the
// checkpoint file under the shared board lock, which excludes a concurrent claim.
func rejectCheckpointedRegroup(tx *Transaction, before, after string) error {
	old, next := TaskGroupFrom(before), TaskGroupFrom(after)
	if old == next {
		return nil
	}
	for _, group := range []string{old, next} {
		if !validDispatchID(group) {
			continue
		}
		exists, err := fs.RegularFileExists(tx.root, control(tx.root, "groups", group, "checkpoint.json"))
		if err != nil {
			return err
		}
		if exists {
			return withUpdateHint(kanbanError("board.update_group_checkpointed", group), "board.update_hint_group_checkpointed")
		}
	}
	return nil
}

// rejectReviewedRegroup keeps review runs and review plan membership bound to
// the card's task group: a card that already holds a plan pointer or any review
// run record cannot change TASK_GROUP through an ordinary update.
func rejectReviewedRegroup(tx *Transaction, s Snapshot, after string) error {
	if s.Entry.State == "archived" || TaskGroupFrom(s.Text) == TaskGroupFrom(after) {
		return nil
	}
	if p, planned, err := readTaskPlan(tx, s.Entry.TaskID); err != nil {
		return err
	} else if planned {
		return reviewError("cannot change TASK_GROUP of " + s.Entry.TaskID + ": card belongs to review plan " + p.PlanID)
	}
	if reviewed, err := memberReviewed(tx, s); err != nil {
		return err
	} else if reviewed {
		return reviewError("cannot change TASK_GROUP of " + s.Entry.TaskID + ": card has review run records")
	}
	return nil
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
