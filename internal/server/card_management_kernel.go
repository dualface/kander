package server

import (
	"slices"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/cardmanagement"
)

// Server-layer projections and HTTP pre-transaction guards backed by
// internal/statemachine/cardmanagement
// (formal/KanderFormal/Machines/CardManagement.lean).

var serverManagementColumns = [cardmanagement.ColumnCount]string{
	cardmanagement.ColumnBacklog:  "backlog",
	cardmanagement.ColumnTodo:     "todo",
	cardmanagement.ColumnWorking:  "working",
	cardmanagement.ColumnReview:   "review",
	cardmanagement.ColumnDone:     "done",
	cardmanagement.ColumnArchived: "archived",
	cardmanagement.ColumnTrash:    "trash",
}

func projectTaskManagement(t api.Task) (cardmanagement.State, bool) {
	at := slices.Index(serverManagementColumns[:], t.State)
	if at < 0 {
		return cardmanagement.State{}, false
	}
	mode := cardmanagement.DecisionModeLeader
	if board.DecisionModeOf(t.Text) == board.DecisionModeAssignee {
		mode = cardmanagement.DecisionModeAssignee
	}
	return cardmanagement.State{
		Exists:       true,
		Column:       cardmanagement.Column(at),
		IsRequest:    board.IsRequestCard(t.Text),
		DecisionMode: mode,
	}, true
}

// allowMoveAppliedToTodo decides whether an ordinary move into todo may treat
// the current card snapshot as already applied (internal/server/project.go).
func allowMoveAppliedToTodo(t api.Task, revAdvanced bool) bool {
	ks, ok := projectTaskManagement(t)
	if !ok {
		return false
	}
	_, accepted := cardmanagement.Step(ks, cardmanagement.CheckMoveAppliedToTodo{
		RevAdvanced: revAdvanced,
	}, cardmanagement.Params{MaxConfirm: 1, MaxDecision: 1})
	return accepted
}

func checkPutDocumentHTTPGuard(pathMatch, digestMatch bool) bool {
	s := cardmanagement.State{Exists: true, Column: cardmanagement.ColumnBacklog}
	_, accepted := cardmanagement.Step(s, cardmanagement.PutDocument{
		PathMatch:           pathMatch,
		DigestMatch:         digestMatch,
		Utf8Valid:           true,
		RevisionMatch:       true,
		ClaimHolderOk:       true,
		WrapUpOk:            true,
		PathSafe:            true,
		PathKind:            cardmanagement.DocPathKindOrdinary,
		HasContractDecision: false,
		SpecContentOk:       true,
	}, cardmanagement.Params{MaxConfirm: 1, MaxDecision: 1})
	return accepted
}

func checkConfirmHTTPGuard(canonicalID, expectedRevNonZero, actorPresent bool) bool {
	s := cardmanagement.State{Exists: true, Column: cardmanagement.ColumnBacklog, IsRequest: true}
	_, accepted := cardmanagement.Step(s, cardmanagement.ConfirmRequest{
		CanonicalID:           canonicalID,
		ExpectedRevNonZero:    expectedRevNonZero,
		RevisionMatch:         true,
		ActorPresent:          actorPresent,
		HasCardReview:         true,
		HasSubmitterQuestions: false,
	}, cardmanagement.Params{MaxConfirm: 1, MaxDecision: 1})
	return accepted
}

func checkAssignHTTPGuard(canonicalID, authAllowed bool) bool {
	s := cardmanagement.State{Exists: true, Column: cardmanagement.ColumnBacklog}
	_, accepted := cardmanagement.Step(s, cardmanagement.AssignCard{
		CanonicalID:   canonicalID,
		AssigneeValid: true,
		AuthAllowed:   authAllowed,
		RevisionMatch: true,
		DupAssignee:   false,
	}, cardmanagement.Params{MaxConfirm: 1, MaxDecision: 1})
	return accepted
}

func checkDecisionModeHTTPGuard(canonicalID bool) bool {
	s := cardmanagement.State{Exists: true, Column: cardmanagement.ColumnBacklog}
	_, accepted := cardmanagement.Step(s, cardmanagement.SetDecisionMode{
		CanonicalID:     canonicalID,
		ModeValid:       true,
		Mode:            cardmanagement.DecisionModeLeader,
		DupDecisionMode: false,
	}, cardmanagement.Params{MaxConfirm: 1, MaxDecision: 1})
	return accepted
}

func checkDecisionHTTPGuard(canonicalID, recordedByPresent bool) bool {
	s := cardmanagement.State{Exists: true, Column: cardmanagement.ColumnBacklog}
	_, accepted := cardmanagement.Step(s, cardmanagement.RecordDecision{
		CanonicalID:      canonicalID,
		Kind:             cardmanagement.DecisionKindHuman,
		DupDecisionMode:  false,
		ChannelValid:     true,
		QuestionValid:    true,
		AnswerValid:      true,
		OptionsValid:     true,
		RecordedByValid:  recordedByPresent,
		HasAuthorization: false,
		AuthFieldsValid:  false,
	}, cardmanagement.Params{MaxConfirm: 1, MaxDecision: 1})
	return accepted
}
