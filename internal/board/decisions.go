package board

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/statemachine/cardmanagement"
)

type DecisionMode string

const (
	DecisionModeLeader   DecisionMode = "leader"
	DecisionModeAssignee DecisionMode = "assignee"
)

func (m DecisionMode) Valid() bool { return m == DecisionModeLeader || m == DecisionModeAssignee }

func DecisionModeOf(text string) DecisionMode {
	if len(fieldLines(text, FieldDecisionMode)) == 0 {
		return DecisionModeLeader
	}
	return DecisionMode(MetadataFrom(text, FieldDecisionMode))
}

type DecisionKind string

const (
	DecisionHuman  DecisionKind = "human"
	DecisionLeader DecisionKind = "leader"
)

func (k DecisionKind) Valid() bool { return k == DecisionHuman || k == DecisionLeader }

type DecisionOption struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

type DecisionAuthorization struct {
	GrantedBy string `json:"granted_by"`
	Wording   string `json:"wording"`
	Date      string `json:"date"`
}

type DecisionInput struct {
	Question      string                 `json:"question"`
	Options       []DecisionOption       `json:"options"`
	Answer        string                 `json:"answer"`
	RecordedBy    string                 `json:"recorded_by"`
	Channel       string                 `json:"channel"`
	Authorization *DecisionAuthorization `json:"authorization,omitempty"`
}

type DecisionRecord struct {
	DecisionInput
	Schema    int          `json:"schema"`
	ID        string       `json:"id"`
	TaskID    string       `json:"task_id"`
	CreatedAt time.Time    `json:"created_at"`
	Kind      DecisionKind `json:"kind"`
}

type decisionIndexEntry struct {
	ID         string       `json:"id"`
	Kind       DecisionKind `json:"kind"`
	CreatedAt  time.Time    `json:"created_at"`
	RecordedBy string       `json:"recorded_by"`
	Path       string       `json:"path"`
}

func decisionPath(id string) string { return "decisions/" + id + ".json" }

func validateDecision(kind DecisionKind, in DecisionInput) error {
	if !kind.Valid() {
		return kanbanError("board.decision_invalid", "kind")
	}
	switch in.Channel {
	case "web", "cli", "pane", "notify":
	default:
		return kanbanError("board.decision_invalid", "channel")
	}
	for _, field := range []struct {
		name, value string
		limit       int
	}{
		{"question", in.Question, 4096}, {"answer", in.Answer, 4096},
	} {
		if !decisionText(field.value, field.limit) {
			return kanbanError("board.decision_invalid", field.name)
		}
	}
	if in.Options == nil || len(in.Options) > 32 {
		return kanbanError("board.decision_invalid", "options")
	}
	keys := make(map[string]bool, len(in.Options))
	for _, option := range in.Options {
		if !decisionText(option.Key, 128) || !decisionText(option.Label, 512) || keys[option.Key] {
			return kanbanError("board.decision_invalid", "options")
		}
		keys[option.Key] = true
	}
	if kind == DecisionHuman {
		if in.Authorization != nil {
			return kanbanError("board.decision_invalid", "authorization")
		}
		return nil
	}
	a := in.Authorization
	if a == nil {
		return kanbanError("board.decision_invalid", "authorization")
	}
	if v, err := personField("authorization.granted_by", a.GrantedBy); err != nil || v == "" {
		return kanbanError("board.decision_invalid", "authorization.granted_by")
	}
	if !decisionText(a.Wording, 8192) {
		return kanbanError("board.decision_invalid", "authorization.wording")
	}
	if date, err := time.Parse(time.DateOnly, a.Date); err != nil || date.Format(time.DateOnly) != a.Date {
		return kanbanError("board.decision_invalid", "authorization.date")
	}
	return nil
}

func decisionText(value string, limit int) bool {
	return len(value) <= limit && utf8.ValidString(value) && !strings.ContainsRune(value, 0) && strings.TrimSpace(value) != ""
}

func decisionWritable(s Snapshot) error {
	ks, ok := projectCardManagement(s)
	if !ok {
		return kanbanError("board.transaction_invalid", s.Entry.State)
	}
	if cardmanagement.DecisionWritable(ks, cardManagementParams(ks)) {
		return nil
	}
	if err := requireNotArchived(s); err != nil {
		return err
	}
	if ks.Column == cardmanagement.ColumnTrash {
		return kanbanError("board.decision_trash", s.Entry.TaskID)
	}
	return kanbanError("board.transaction_invalid", s.Entry.State)
}

func validDecisionID(id string) bool {
	return len(id) == 32 && !strings.ContainsFunc(id, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f')
	})
}
