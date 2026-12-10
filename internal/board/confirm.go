package board

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/cardmanagement"
)

var submitterQuestionsRe = regexp.MustCompile(`(?m)^(?:- )?` + MarkerSubmitterQuestions + `[ \t]*:[ \t]*\S`)

// ConfirmInput binds the confirmation to the revision the submitter read.
type ConfirmInput struct {
	ExpectedRevision uint64
	ConfirmedBy      string
	At               time.Time
}

type confirmationRecord struct {
	At       time.Time `json:"at"`
	By       string    `json:"by"`
	Revision uint64    `json:"revision"`
}

// ConfirmRequest commits the confirmation and the move to todo together.
func ConfirmRequest(root, id string, input ConfirmInput, extensions ...TransactionExtension) error {
	s, err := ReadSnapshot(root, id)
	if err != nil {
		return err
	}
	_, err = moveWithOptions(s.Entry, root, "todo", MoveOptions{
		ExpectedRevision: &input.ExpectedRevision, confirmation: &input,
	}, extensions...)
	return err
}

func checkConfirmation(s Snapshot) error {
	ks, ok := projectCardManagement(s)
	if !ok {
		return kanbanError("board.confirm_requires_backlog")
	}
	discussion, _ := rawSectionBody(s.Text, SectionDiscussion)
	hasQuestions := submitterQuestionsRe.MatchString(discussion)
	if _, accepted := cardManagementStep(ks, cardmanagement.ConfirmRequest{
		CanonicalID:           true,
		ExpectedRevNonZero:    true,
		RevisionMatch:         true,
		ActorPresent:          true,
		HasCardReview:         true,
		HasSubmitterQuestions: hasQuestions,
	}); !accepted {
		if !ks.IsRequest {
			return kanbanError("board.confirm_requires_request_card")
		}
		if ks.Column != cardmanagement.ColumnBacklog {
			return kanbanError("board.confirm_requires_backlog")
		}
		if hasQuestions {
			return kanbanError("board.request_questions_open")
		}
		return kanbanError("board.confirm_requires_backlog")
	}
	return nil
}

func appendConfirmation(text string, input ConfirmInput) (string, error) {
	discussion, _ := SectionBody(text, SectionDiscussion)
	hasCardReview := cardReviewRe.MatchString(discussion)
	actor, actorErr := personField("confirmed_by", input.ConfirmedBy)
	ks := cardmanagement.State{
		Exists:       true,
		Column:       cardmanagement.ColumnBacklog,
		IsRequest:    true,
		DecisionMode: managementDecisionMode(DecisionModeOf(text)),
		ConfirmCount: recordSectionCount(text, SectionConfirmations),
	}
	if _, accepted := cardManagementStep(ks, cardmanagement.ConfirmRequest{
		CanonicalID:           true,
		ExpectedRevNonZero:    true,
		RevisionMatch:         true,
		ActorPresent:          actorErr == nil && actor != "",
		HasCardReview:         hasCardReview,
		HasSubmitterQuestions: false,
	}); !accepted {
		if !hasCardReview {
			return "", kanbanError("board.task_requires_card_review_record")
		}
		if actorErr != nil {
			return "", actorErr
		}
		return "", kanbanError("board.confirmer_required")
	}
	record, err := json.Marshal(confirmationRecord{At: input.At.UTC(), By: actor, Revision: input.ExpectedRevision})
	if err != nil {
		return "", err
	}
	return appendRecordSection(lfLineEndings(text), SectionConfirmations, string(record)), nil
}

// LastConfirmer reads the actor from the most recent recorded confirmation.
func LastConfirmer(text string) (string, bool) {
	body, _ := SectionBody(text, SectionConfirmations)
	var record confirmationRecord
	if err := json.Unmarshal([]byte(body[strings.LastIndexByte(body, '\n')+1:]), &record); err != nil || record.By == "" {
		return "", false
	}
	return record.By, true
}
