package board

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/statemachine/residualeffective"
)

const ResidualControlGroup = "00000000-residual-group"

const (
	residualSchema    = 1
	residualSeqName   = "seq.json"
	residualIndexName = "index.json"

	maxResidualText   = 4096
	maxResidualField  = 2048
	maxResidualItems  = 200
	maxResidualTriage = 500
	maxResidualLabel  = 64
)

const (
	ResidualSourceRecord = "record"
	ResidualSourceReview = "review"
)

const (
	ResidualCategoryReviewDeferred     = "review-deferred"
	ResidualCategoryReviewUnverifiable = "review-unverifiable"
	ResidualCategoryAcceptedRisk       = "accepted-risk"
	ResidualCategoryOutOfScopeFinding  = "out-of-scope-finding"
)

const (
	ResidualAuthorAgent  = "agent"
	ResidualAuthorHuman  = "human"
	ResidualAuthorLeader = "leader"
)

const ResidualStateOpen = "open"

var residualRecordCategories = []string{"verification-gap", "environment", "known-defect", "tradeoff", "scope", "follow-up"}

var residualStates = []string{ResidualStateOpen, "covered", "batched", "no-action", "carded", "duplicate"}

func ResidualRecordCategories() []string { return slices.Clone(residualRecordCategories) }

func ResidualCategories() []string {
	return append(ResidualRecordCategories(), ResidualCategoryReviewDeferred, ResidualCategoryReviewUnverifiable, ResidualCategoryAcceptedRisk, ResidualCategoryOutOfScopeFinding)
}

type ResidualActivation struct {
	Schema      int    `json:"schema"`
	ActivatedAt string `json:"activated_at"`
}

func NewResidualActivation() ResidualActivation {
	return ResidualActivation{Schema: residualSchema, ActivatedAt: nowStamp()}
}

func (a ResidualActivation) Valid() bool {
	return a.HasCurrentSchema() && a.HasValidStamp()
}

func (a ResidualActivation) HasCurrentSchema() bool {
	return a.Schema == residualSchema
}

func (a ResidualActivation) HasValidStamp() bool {
	return validResidualStamp(a.ActivatedAt)
}

type ResidualSource struct {
	Kind              string `json:"kind"`
	RunID             string `json:"run_id,omitempty"`
	FindingID         string `json:"finding_id,omitempty"`
	RecordID          string `json:"record_id,omitempty"`
	DispositionStatus string `json:"disposition_status,omitempty"`
}

type ResidualItem struct {
	ItemID     string         `json:"item_id"`
	TaskID     string         `json:"task_id"`
	GroupID    string         `json:"group_id,omitempty"`
	Source     ResidualSource `json:"source"`
	Category   string         `json:"category"`
	Text       string         `json:"text"`
	Impact     string         `json:"impact,omitempty"`
	Reason     string         `json:"reason,omitempty"`
	Evidence   string         `json:"evidence,omitempty"`
	Hint       string         `json:"hint,omitempty"`
	Superseded bool           `json:"superseded"`
	RecordedBy string         `json:"recorded_by,omitempty"`
	RecordedAt string         `json:"recorded_at"`
	Seq        uint64         `json:"seq"`
}

type ResidualTriage struct {
	RecordID     string `json:"record_id"`
	ItemID       string `json:"item_id"`
	State        string `json:"state"`
	Ref          string `json:"ref,omitempty"`
	Reason       string `json:"reason,omitempty"`
	Evidence     string `json:"evidence,omitempty"`
	Author       string `json:"author"`
	AuthorKind   string `json:"author_kind"`
	Decision     string `json:"decision,omitempty"`
	AcceptedFrom string `json:"accepted_from,omitempty"`
	RecordedAt   string `json:"recorded_at"`
	Seq          uint64 `json:"seq"`
}

type ResidualInput struct {
	Category string `json:"category"`
	Text     string `json:"text"`
	Impact   string `json:"impact,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Evidence string `json:"evidence,omitempty"`
	Hint     string `json:"hint,omitempty"`
}

type ResidualRecordInput struct {
	None          bool                   `json:"none,omitempty"`
	Items         []ResidualInput        `json:"items,omitempty"`
	RecordedBy    string                 `json:"recorded_by,omitempty"`
	Authorization ExecutionAuthorization `json:"authorization"`
}

type ResidualTriageInput struct {
	ItemID   string `json:"item_id"`
	State    string `json:"state"`
	Ref      string `json:"ref,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

type ResidualFilter struct {
	State           string   `json:"state,omitempty"`
	Task            string   `json:"task,omitempty"`
	Group           string   `json:"group,omitempty"`
	Categories      []string `json:"categories,omitempty"`
	Source          string   `json:"source,omitempty"`
	IncludeDeferred bool     `json:"include_deferred,omitempty"`
}

type ResidualView struct {
	ResidualItem
	TaskState      string          `json:"task_state,omitempty"`
	TaskTitle      string          `json:"task_title,omitempty"`
	EffectiveState string          `json:"effective_state"`
	Decision       *ResidualTriage `json:"decision,omitempty"`
	Proposal       *ResidualTriage `json:"proposal,omitempty"`
}

type ResidualDetail struct {
	Item    ResidualView     `json:"item"`
	Records []ResidualTriage `json:"records"`
}

type residualCard struct {
	Schema   int              `json:"schema"`
	TaskID   string           `json:"task_id"`
	Next     uint64           `json:"next"`
	Recorded bool             `json:"recorded"`
	Items    []ResidualItem   `json:"items"`
	Triage   []ResidualTriage `json:"triage"`
}

type residualIndex struct {
	Schema int      `json:"schema"`
	Tasks  []string `json:"tasks"`
}

type residualSeq struct {
	Schema int    `json:"schema"`
	Seq    uint64 `json:"seq"`
}

func residualCardName(id string) string { return "cards/" + id + ".json" }

func residualItemID(task string, n uint64) string {
	number := strconv.FormatUint(n, 10)
	if len(number) < 3 {
		number = strings.Repeat("0", 3-len(number)) + number
	}
	return task + "." + number
}

func residualTaskOf(item string) (string, bool) {
	task, number, ok := strings.Cut(item, ".")
	if !ok || len(number) < 3 || strings.Trim(number, "0123456789") != "" {
		return "", false
	}
	if _, err := NormalizeTaskID(task); err != nil {
		return "", false
	}
	return task, true
}

func nextCardItem(c *residualCard) (string, error) {
	if err := checkResidualCounter(c.Next, residualCardName(c.TaskID)); err != nil {
		return "", err
	}
	id := residualItemID(c.TaskID, c.Next)
	c.Next++
	return id, nil
}

func validResidualStamp(value string) bool {
	_, err := time.ParseInLocation("2006-01-02 15:04", value, time.Local)
	return err == nil
}

func residualText(field, value string, limit int, required bool) (string, error) {
	invalid := func() (string, error) { return "", kanbanError("board.residual_input_invalid", field, limit) }
	if !utf8.ValidString(value) || len(value) > limit {
		return invalid()
	}
	value = lfLineEndings(value)
	for _, char := range value {
		if char < 0x20 && char != '\t' && char != '\n' || char >= 0x7f && char <= 0x9f {
			return invalid()
		}
	}
	if required && strings.TrimSpace(value) == "" {
		return invalid()
	}
	return value, nil
}

func validateResidualInput(in ResidualInput) (ResidualInput, error) {
	if err := admitResidualRecordCategory(in.Category); err != nil {
		return in, err
	}
	var err error
	if in.Text, err = residualText("text", in.Text, maxResidualText, true); err != nil {
		return in, err
	}
	for _, f := range []struct {
		name  string
		value *string
	}{{"impact", &in.Impact}, {"reason", &in.Reason}, {"evidence", &in.Evidence}, {"hint", &in.Hint}} {
		if *f.value, err = residualText(f.name, *f.value, maxResidualField, false); err != nil {
			return in, err
		}
	}
	return in, nil
}

func effectiveResidual(item ResidualItem, triage []ResidualTriage) (state string, decision, proposal *ResidualTriage) {
	st, dec, latestProposal := projectResidualEffective(item.ItemID, triage)
	fallback := ResidualStateOpen
	if dec != nil {
		fallback = dec.State
	}
	state = residualEffectiveStateString(residualeffective.EffectiveState(st, residualEffectiveParams), fallback)
	if residualeffective.ProposalPending(st, residualEffectiveParams) {
		proposal = latestProposal
	}
	return state, cloneTriage(dec), cloneTriage(proposal)
}

func cloneTriage(r *ResidualTriage) *ResidualTriage {
	if r == nil {
		return nil
	}
	c := *r
	return &c
}

func currentResiduals(c *residualCard) []ResidualItem {
	out := []ResidualItem{}
	for _, item := range c.Items {
		if !item.Superseded {
			out = append(out, item)
		}
	}
	return out
}
