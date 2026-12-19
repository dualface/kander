package board

import (
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/cardmanagement"
)

var managementColumns = [cardmanagement.ColumnCount]string{
	cardmanagement.ColumnBacklog:   "backlog",
	cardmanagement.ColumnTodo:      "todo",
	cardmanagement.ColumnWorking:   "working",
	cardmanagement.ColumnReview:    "review",
	cardmanagement.ColumnDone:      "done",
	cardmanagement.ColumnArchived:  "archived",
	cardmanagement.ColumnTrash:     "trash",
	cardmanagement.ColumnHandedOff: "handed_off",
}

func managementColumn(state string) (cardmanagement.Column, bool) {
	at := slices.Index(managementColumns[:], state)
	return cardmanagement.Column(at), at >= 0
}

func managementDecisionMode(mode DecisionMode) cardmanagement.DecisionMode {
	if mode == DecisionModeAssignee {
		return cardmanagement.DecisionModeAssignee
	}
	return cardmanagement.DecisionModeLeader
}

func managementDecisionKind(kind DecisionKind) (cardmanagement.DecisionKind, bool) {
	switch kind {
	case DecisionHuman:
		return cardmanagement.DecisionKindHuman, true
	case DecisionLeader:
		return cardmanagement.DecisionKindLeader, true
	default:
		return 0, false
	}
}

func recordSectionCount(text, section string) uint64 {
	body, ok := SectionBody(text, section)
	if !ok {
		return 0
	}
	var count uint64
	for line := range strings.SplitSeq(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "{") {
			count++
		}
	}
	return count
}

func projectCardManagement(s Snapshot) (cardmanagement.State, bool) {
	col, ok := managementColumn(s.Entry.State)
	if !ok {
		return cardmanagement.State{}, false
	}
	return cardmanagement.State{
		Exists:        true,
		Column:        col,
		IsRequest:     IsRequestCard(s.Text),
		DecisionMode:  managementDecisionMode(DecisionModeOf(s.Text)),
		ConfirmCount:  recordSectionCount(s.Text, SectionConfirmations),
		DecisionCount: recordSectionCount(s.Text, SectionDecisions),
	}, true
}

func cardManagementParams(s cardmanagement.State) cardmanagement.Params {
	return cardmanagement.Params{
		MaxConfirm:  uint32(s.ConfirmCount + 1),
		MaxDecision: uint32(s.DecisionCount + 1),
	}
}

var cardManagementStep = defaultCardManagementStep

func defaultCardManagementStep(s cardmanagement.State, e cardmanagement.Event) (cardmanagement.State, bool) {
	return cardmanagement.Step(s, e, cardManagementParams(s))
}

func classifyDocPathKind(doc string) cardmanagement.DocPathKind {
	if doc == "spec.md" {
		return cardmanagement.DocPathKindSpec
	}
	if strings.EqualFold(doc, requestDocument) {
		return cardmanagement.DocPathKindRequestMd
	}
	for part := range strings.SplitSeq(strings.ToLower(doc), "/") {
		if managedDocumentPart(part) {
			return cardmanagement.DocPathKindProducerManaged
		}
	}
	return cardmanagement.DocPathKindOrdinary
}

func checkCreateCardGuard(ev cardmanagement.CreateCard) (cardmanagement.State, bool) {
	p := cardmanagement.Params{MaxConfirm: 1, MaxDecision: 1}
	return cardManagementStep(cardmanagement.Initial(p), ev)
}

func checkPutDocumentUTF8Guard(utf8Valid bool, doc string) error {
	ks := cardmanagement.State{Exists: true, Column: cardmanagement.ColumnBacklog}
	_, accepted := cardManagementStep(ks, cardmanagement.PutDocument{
		PathMatch:           true,
		DigestMatch:         true,
		Utf8Valid:           utf8Valid,
		RevisionMatch:       true,
		ClaimHolderOk:       true,
		WrapUpOk:            true,
		PathSafe:            true,
		PathKind:            cardmanagement.DocPathKindOrdinary,
		HasContractDecision: false,
		SpecContentOk:       true,
	})
	if !accepted {
		return kanbanError("board.task_document_is_not_valid_utf_8", doc)
	}
	return nil
}

func checkPutDocumentPathGuard(s Snapshot, doc string, hasContractDecision bool, execErr, wrapErr, pathErr error) error {
	ks, ok := projectCardManagement(s)
	if !ok {
		return kanbanError("board.transaction_invalid", s.Entry.State)
	}
	preState := ks
	preState.Column = cardmanagement.ColumnBacklog
	kind := classifyDocPathKind(doc)
	_, accepted := cardManagementStep(preState, cardmanagement.PutDocument{
		PathMatch:           true,
		DigestMatch:         true,
		Utf8Valid:           true,
		RevisionMatch:       true,
		ClaimHolderOk:       execErr == nil,
		WrapUpOk:            wrapErr == nil,
		PathSafe:            pathErr == nil,
		PathKind:            kind,
		HasContractDecision: hasContractDecision,
		SpecContentOk:       true,
	})
	if accepted {
		return nil
	}
	if execErr != nil {
		return execErr
	}
	if wrapErr != nil {
		return wrapErr
	}
	if pathErr != nil {
		return pathErr
	}
	if kind == cardmanagement.DocPathKindRequestMd && ks.IsRequest {
		return withUpdateHint(kanbanError("board.transaction_managed", doc), "board.update_hint_request")
	}
	if kind == cardmanagement.DocPathKindProducerManaged {
		return withUpdateHint(kanbanError("board.transaction_managed", doc), "board.update_hint_managed_path")
	}
	if kind != cardmanagement.DocPathKindSpec && hasContractDecision {
		return kanbanError("board.transaction_invalid", "--contract-decision-file")
	}
	return kanbanError("board.transaction_invalid", doc)
}

func checkPutDocumentCommitGuard(s Snapshot, doc string, hasContractDecision bool, specErr error) error {
	ks, ok := projectCardManagement(s)
	if !ok {
		return kanbanError("board.transaction_invalid", s.Entry.State)
	}
	_, accepted := cardManagementStep(ks, cardmanagement.PutDocument{
		PathMatch:           true,
		DigestMatch:         true,
		Utf8Valid:           true,
		RevisionMatch:       true,
		ClaimHolderOk:       true,
		WrapUpOk:            true,
		PathSafe:            true,
		PathKind:            classifyDocPathKind(doc),
		HasContractDecision: hasContractDecision,
		SpecContentOk:       specErr == nil,
	})
	if !accepted {
		if specErr != nil {
			return specErr
		}
		return kanbanError("board.archived_final", s.Entry.TaskID)
	}
	return nil
}

func checkAssignInputGuard(assigneeErr error) error {
	ks := cardmanagement.State{Exists: true, Column: cardmanagement.ColumnBacklog}
	_, accepted := cardManagementStep(ks, cardmanagement.AssignCard{
		CanonicalID:   true,
		AssigneeValid: assigneeErr == nil,
		AuthAllowed:   true,
		RevisionMatch: true,
		DupAssignee:   false,
	})
	if !accepted {
		return assigneeErr
	}
	return nil
}

func checkSetDecisionModeInputGuard(mode DecisionMode) error {
	ks := cardmanagement.State{Exists: true, Column: cardmanagement.ColumnBacklog}
	_, accepted := cardManagementStep(ks, cardmanagement.SetDecisionMode{
		CanonicalID:     true,
		ModeValid:       mode.Valid(),
		Mode:            managementDecisionMode(mode),
		DupDecisionMode: false,
	})
	if !accepted {
		return kanbanError("board.decision_invalid", "mode")
	}
	return nil
}

func checkPlainMoveToTodoGuard(s Snapshot) error {
	ks, ok := projectCardManagement(s)
	if !ok {
		return nil
	}
	if !cardmanagement.RequiresConfirmForTodo(ks, cardManagementParams(ks)) {
		return nil
	}
	if _, accepted := cardManagementStep(ks, cardmanagement.LifecycleMove{To: cardmanagement.ColumnTodo}); !accepted {
		return kanbanError("board.confirmation_required")
	}
	return nil
}
