package board

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ResidualControlGroup holds the residual ledger of a project: the unresolved
// items of its cards and their triage records. The reserved prefix keeps the
// archive evidence cleanup (prune.go) and the board import away from it, so the
// ledger outlives the review evidence it copies.
const ResidualControlGroup = "00000000-residual-group"

const (
	residualSchema         = 1
	residualActivationName = "activation.json"
	residualSeqName        = "seq.json"
	residualIndexName      = "index.json"

	maxResidualText   = 4096
	maxResidualField  = 2048
	maxResidualItems  = 200
	maxResidualTriage = 500
	maxResidualLabel  = 64
)

// Residual sources.
const (
	ResidualSourceRecord = "record"
	ResidualSourceReview = "review"
)

// Residual categories of a review snapshot.
const (
	ResidualCategoryReviewDeferred     = "review-deferred"
	ResidualCategoryReviewUnverifiable = "review-unverifiable"
	ResidualCategoryAcceptedRisk       = "accepted-risk"
	ResidualCategoryOutOfScopeFinding  = "out-of-scope-finding"
)

// Residual triage author kinds.
const (
	ResidualAuthorAgent  = "agent"
	ResidualAuthorHuman  = "human"
	ResidualAuthorLeader = "leader"
)

// ResidualStateOpen is the effective state of an item without a triage decision.
const ResidualStateOpen = "open"

// residualRecordCategories are the categories a completion record may use.
var residualRecordCategories = []string{"verification-gap", "environment", "known-defect", "tradeoff", "scope", "follow-up"}

// residualStates are the triage states; any state may follow any other.
var residualStates = []string{ResidualStateOpen, "covered", "batched", "no-action", "carded", "duplicate"}

// ResidualRecordCategories returns the categories of a completion record.
func ResidualRecordCategories() []string { return slices.Clone(residualRecordCategories) }

// ResidualCategories returns every category, the review snapshot ones last.
func ResidualCategories() []string {
	return append(ResidualRecordCategories(), ResidualCategoryReviewDeferred, ResidualCategoryReviewUnverifiable, ResidualCategoryAcceptedRisk, ResidualCategoryOutOfScopeFinding)
}

// ResidualStates returns the triage states.
func ResidualStates() []string { return slices.Clone(residualStates) }

// ResidualActivation is the time the server first opened the project with the
// residual ledger. It is written once and never changed.
type ResidualActivation struct {
	Schema      int    `json:"schema"`
	ActivatedAt string `json:"activated_at"`
}

// ResidualSource says where an item came from: a completion record, or the
// review disposition a done move copied.
type ResidualSource struct {
	Kind              string `json:"kind"`
	RunID             string `json:"run_id,omitempty"`
	FindingID         string `json:"finding_id,omitempty"`
	RecordID          string `json:"record_id,omitempty"`
	DispositionStatus string `json:"disposition_status,omitempty"`
}

// ResidualItem is one unresolved issue of a card.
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

// ResidualTriage is one append-only triage record of an item. An agent record
// is a proposal; a human or leader record is a decision.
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

// ResidualInput is one item of a completion record as the executing agent
// writes it.
type ResidualInput struct {
	Category string `json:"category"`
	Text     string `json:"text"`
	Impact   string `json:"impact,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Evidence string `json:"evidence,omitempty"`
	Hint     string `json:"hint,omitempty"`
}

// ResidualRecordInput is a completion record. None records an explicit empty
// list and excludes Items.
type ResidualRecordInput struct {
	None          bool                   `json:"none,omitempty"`
	Items         []ResidualInput        `json:"items,omitempty"`
	RecordedBy    string                 `json:"recorded_by,omitempty"`
	Authorization ExecutionAuthorization `json:"authorization"`
}

// ResidualTriageInput is one triage record as a session writes it. The author
// kind comes from the route, never from the input.
type ResidualTriageInput struct {
	ItemID   string `json:"item_id"`
	State    string `json:"state"`
	Ref      string `json:"ref,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

// ResidualFilter selects the items of a listing. State is open (the default),
// decided, or all.
type ResidualFilter struct {
	State           string   `json:"state,omitempty"`
	Task            string   `json:"task,omitempty"`
	Group           string   `json:"group,omitempty"`
	Categories      []string `json:"categories,omitempty"`
	Source          string   `json:"source,omitempty"`
	IncludeDeferred bool     `json:"include_deferred,omitempty"`
}

// ResidualView is an item with its effective state, its latest decision, and
// its pending proposal: the latest agent record that is newer than the latest
// decision.
type ResidualView struct {
	ResidualItem
	TaskState      string          `json:"task_state,omitempty"`
	TaskTitle      string          `json:"task_title,omitempty"`
	EffectiveState string          `json:"effective_state"`
	Decision       *ResidualTriage `json:"decision,omitempty"`
	Proposal       *ResidualTriage `json:"proposal,omitempty"`
}

// ResidualDetail is an item with every triage record in write order.
type ResidualDetail struct {
	Item    ResidualView     `json:"item"`
	Records []ResidualTriage `json:"records"`
}

// residualCard is the ledger file of one card: its items, the next item
// number, whether its completion record exists, and the triage records of
// its items. One file per card keeps a write to one card's items a single
// group file change.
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

// residualItemID names the n-th item of a card: at least three digits, never
// reused.
func residualItemID(task string, n uint64) string {
	number := strconv.FormatUint(n, 10)
	if len(number) < 3 {
		number = strings.Repeat("0", 3-len(number)) + number
	}
	return task + "." + number
}

// residualTaskOf returns the task ID of an item ID, or false.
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

func readResidualJSON(tx *Transaction, name string, value any) (bool, error) {
	b, exists, err := tx.StagedGroup(ResidualControlGroup, name)
	if err != nil || !exists {
		return exists, err
	}
	if err := json.Unmarshal(b, value); err != nil {
		return true, kanbanError("board.residual_corrupt", name)
	}
	return true, nil
}

func putResidualJSON(tx *Transaction, name string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return tx.PutGroup(ResidualControlGroup, name, string(b)+"\n")
}

// residualLedger collects the changes of one transaction so every group file
// is written once, as the transaction requires.
type residualLedger struct {
	tx      *Transaction
	cards   map[string]*residualCard
	changed map[string]bool
	seq     *residualSeq
	index   *residualIndex
}

func newResidualLedger(tx *Transaction) *residualLedger {
	return &residualLedger{tx: tx, cards: map[string]*residualCard{}, changed: map[string]bool{}}
}

func (l *residualLedger) card(id string) (*residualCard, error) {
	if c, ok := l.cards[id]; ok {
		return c, nil
	}
	c := &residualCard{}
	found, err := readResidualJSON(l.tx, residualCardName(id), c)
	if err != nil {
		return nil, err
	}
	if !found {
		c = &residualCard{Schema: residualSchema, TaskID: id, Next: 1, Items: []ResidualItem{}, Triage: []ResidualTriage{}}
	} else if c.Schema != residualSchema || c.TaskID != id || c.Next == 0 {
		return nil, kanbanError("board.residual_corrupt", residualCardName(id))
	}
	l.cards[id] = c
	return c, nil
}

// existing reads a card file without creating it.
func (l *residualLedger) existing(id string) (*residualCard, bool, error) {
	if c, ok := l.cards[id]; ok {
		return c, true, nil
	}
	c := &residualCard{}
	found, err := readResidualJSON(l.tx, residualCardName(id), c)
	if err != nil || !found {
		return nil, false, err
	}
	if c.Schema != residualSchema || c.TaskID != id || c.Next == 0 {
		return nil, false, kanbanError("board.residual_corrupt", residualCardName(id))
	}
	l.cards[id] = c
	return c, true, nil
}

func (l *residualLedger) nextSeq() (uint64, error) {
	if l.seq == nil {
		l.seq = &residualSeq{Schema: residualSchema}
		if _, err := readResidualJSON(l.tx, residualSeqName, l.seq); err != nil {
			return 0, err
		}
	}
	l.seq.Seq++
	return l.seq.Seq, nil
}

func (l *residualLedger) indexed() (*residualIndex, error) {
	if l.index == nil {
		l.index = &residualIndex{Schema: residualSchema, Tasks: []string{}}
		if _, err := readResidualJSON(l.tx, residualIndexName, l.index); err != nil {
			return nil, err
		}
	}
	return l.index, nil
}

func (l *residualLedger) touch(id string) { l.changed[id] = true }

// flush writes every changed card, the index when a card joined it, and the
// sequence counter.
func (l *residualLedger) flush() error {
	if len(l.changed) == 0 {
		return nil
	}
	index, err := l.indexed()
	if err != nil {
		return err
	}
	grew := false
	for _, id := range sortedKeys(l.changed) {
		if !slices.Contains(index.Tasks, id) {
			index.Tasks = append(index.Tasks, id)
			grew = true
		}
		if err := putResidualJSON(l.tx, residualCardName(id), l.cards[id]); err != nil {
			return err
		}
	}
	if grew {
		slices.Sort(index.Tasks)
		if err := putResidualJSON(l.tx, residualIndexName, index); err != nil {
			return err
		}
	}
	if l.seq != nil {
		return putResidualJSON(l.tx, residualSeqName, l.seq)
	}
	return nil
}

// ReadResidualActivation returns the activation of the project's ledger.
func ReadResidualActivation(tx *Transaction) (ResidualActivation, bool, error) {
	var a ResidualActivation
	found, err := readResidualJSON(tx, residualActivationName, &a)
	if err != nil || !found {
		return a, found, err
	}
	if a.Schema != residualSchema || !validResidualStamp(a.ActivatedAt) {
		return a, true, kanbanError("board.residual_corrupt", residualActivationName)
	}
	return a, true, nil
}

// EnsureResidualActivation writes the activation time once. A later call keeps
// the stored time.
func EnsureResidualActivation(root string, extensions ...TransactionExtension) (ResidualActivation, error) {
	var a ResidualActivation
	err := WithTransaction(root, LockScope{Groups: []string{ResidualControlGroup}}, func(tx *Transaction) error {
		current, found, err := ReadResidualActivation(tx)
		if err != nil || found {
			a = current
			return err
		}
		a = ResidualActivation{Schema: residualSchema, ActivatedAt: nowStamp()}
		return putResidualJSON(tx, residualActivationName, a)
	}, extensions...)
	return a, err
}

func validResidualStamp(value string) bool {
	_, err := time.ParseInLocation("2006-01-02 15:04", value, time.Local)
	return err == nil
}

// residualText validates one text field of an input: valid UTF-8, no control
// character other than TAB and LF, and at most limit bytes.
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
	if !slices.Contains(residualRecordCategories, in.Category) {
		return in, kanbanError("board.residual_category_invalid", in.Category, strings.Join(residualRecordCategories, ", "))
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

// effectiveResidual computes the effective state, the latest decision, and the
// pending proposal of an item from the card's triage records.
func effectiveResidual(item ResidualItem, triage []ResidualTriage) (state string, decision, proposal *ResidualTriage) {
	state = ResidualStateOpen
	var latestProposal *ResidualTriage
	for i := range triage {
		r := &triage[i]
		if r.ItemID != item.ItemID {
			continue
		}
		if r.AuthorKind == ResidualAuthorAgent {
			if latestProposal == nil || r.Seq > latestProposal.Seq {
				latestProposal = r
			}
			continue
		}
		if decision == nil || r.Seq > decision.Seq {
			decision = r
		}
	}
	if decision != nil {
		state = decision.State
	}
	if latestProposal != nil && (decision == nil || latestProposal.Seq > decision.Seq) {
		proposal = latestProposal
	}
	return state, cloneTriage(decision), cloneTriage(proposal)
}

func cloneTriage(r *ResidualTriage) *ResidualTriage {
	if r == nil {
		return nil
	}
	c := *r
	return &c
}
