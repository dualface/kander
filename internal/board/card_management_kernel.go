package board

import (
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/cardmanagement"
)

// The card creation, document path protection, request confirmation, assignment,
// decision mode, and decision recording guards are decided by the generated
// kernel in internal/statemachine/cardmanagement
// (formal/KanderFormal/Machines/CardManagement.lean). This file projects a card
// snapshot into a kernel state and runs kernel events while preserving existing
// localized error codes, hints, and error priorities. See
// docs/formal-verification.md.

var managementColumns = [cardmanagement.ColumnCount]string{
	cardmanagement.ColumnBacklog:  "backlog",
	cardmanagement.ColumnTodo:     "todo",
	cardmanagement.ColumnWorking:  "working",
	cardmanagement.ColumnReview:   "review",
	cardmanagement.ColumnDone:     "done",
	cardmanagement.ColumnArchived: "archived",
	cardmanagement.ColumnTrash:    "trash",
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

// projectCardManagement projects a committed board Snapshot into the persistent
// cardmanagement kernel state.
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

func cardManagementStep(s cardmanagement.State, e cardmanagement.Event) (cardmanagement.State, bool) {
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

// checkCreateCardGuard steps cardmanagement.CreateCard from the initial
// non-existent card state.
func checkCreateCardGuard(ev cardmanagement.CreateCard) (cardmanagement.State, bool) {
	p := cardmanagement.Params{MaxConfirm: 1, MaxDecision: 1}
	return cardmanagement.Step(cardmanagement.Initial(p), ev, p)
}

// checkPutDocumentPathGuard enforces producer-owned paths, request.md on
// request cards, and non-spec contract decision refusal via cardmanagement
// before archived checks so existing error priorities and hints stay unchanged.
func checkPutDocumentPathGuard(s Snapshot, doc string, hasContractDecision bool) error {
	ks, ok := projectCardManagement(s)
	if !ok {
		return kanbanError("board.transaction_invalid", s.Entry.State)
	}
	kind := classifyDocPathKind(doc)
	_, accepted := cardManagementStep(ks, cardmanagement.PutDocument{
		PathMatch:           true,
		DigestMatch:         true,
		Utf8Valid:           true,
		RevisionMatch:       true,
		ClaimHolderOk:       true,
		WrapUpOk:            true,
		PathSafe:            true,
		PathKind:            kind,
		HasContractDecision: hasContractDecision,
		SpecContentOk:       true,
	})
	if accepted {
		return nil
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
	// Archived refusals are left to validSpecUpdate (for spec.md) or tx.Put
	// (for attachments) so spec validation and contract-decision error priority
	// remain identical.
	return nil
}

// checkPutDocumentCommitGuard runs the final cardmanagement.PutDocument gate
// after spec validation and before tx.Put.
func checkPutDocumentCommitGuard(s Snapshot, doc string, hasContractDecision bool) error {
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
		SpecContentOk:       true,
	})
	if !accepted {
		return kanbanError("board.archived_final", s.Entry.TaskID)
	}
	return nil
}

// checkPlainMoveToTodoGuard checks whether an ordinary (non-confirmation) move
// from backlog to todo is blocked because the card is a request card.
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
