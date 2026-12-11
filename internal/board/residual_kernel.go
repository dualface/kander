package board

import (
	"math"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/residualeffective"
	"github.com/dualface/kander/v2/internal/statemachine/residualledger"
)

const residualReservedPrefix = "00000000-"

var (
	residualLedgerParams    = residualledger.Params{MaxWord: math.MaxUint32}
	residualEffectiveParams = residualeffective.Params{MaxWord: math.MaxUint32}
)

func splitUint64Words(v uint64) (hi, lo uint64) {
	return v >> 32, v & math.MaxUint32
}

func stepResidualLedger(ev residualledger.Event) (residualledger.State, bool) {
	return residualledger.Step(residualledger.Initial(residualLedgerParams), ev, residualLedgerParams)
}

func residualLedgerCardState(state string) residualledger.CardState {
	switch state {
	case "working":
		return residualledger.CardStateWorking
	case "review":
		return residualledger.CardStateReview
	case "done":
		return residualledger.CardStateDone
	case "archived":
		return residualledger.CardStateArchived
	case "trash":
		return residualledger.CardStateTrash
	default:
		return residualledger.CardStateOther
	}
}

func residualLedgerSourceKind(kind string) residualledger.SourceKind {
	switch kind {
	case ResidualSourceRecord:
		return residualledger.SourceKindRecord
	case ResidualSourceReview:
		return residualledger.SourceKindReview
	default:
		return residualledger.SourceKindOther
	}
}

func residualLedgerCategory(category string) residualledger.Category {
	switch category {
	case "verification-gap":
		return residualledger.CategoryVerificationGap
	case "environment":
		return residualledger.CategoryEnvironment
	case "known-defect":
		return residualledger.CategoryKnownDefect
	case "tradeoff":
		return residualledger.CategoryTradeoff
	case "scope":
		return residualledger.CategoryScope
	case "follow-up":
		return residualledger.CategoryFollowUp
	case ResidualCategoryReviewDeferred:
		return residualledger.CategoryReviewDeferred
	case ResidualCategoryReviewUnverifiable:
		return residualledger.CategoryReviewUnverifiable
	case ResidualCategoryAcceptedRisk:
		return residualledger.CategoryAcceptedRisk
	case ResidualCategoryOutOfScopeFinding:
		return residualledger.CategoryOutOfScopeFinding
	default:
		return residualledger.CategoryUnknown
	}
}

func residualLedgerAuthorKind(kind string) residualledger.AuthorKind {
	switch kind {
	case ResidualAuthorAgent:
		return residualledger.AuthorKindAgent
	case ResidualAuthorHuman:
		return residualledger.AuthorKindHuman
	case ResidualAuthorLeader:
		return residualledger.AuthorKindLeader
	default:
		return residualledger.AuthorKindUnknown
	}
}

func residualLedgerTriageState(state string) residualledger.TriageState {
	switch state {
	case ResidualStateOpen:
		return residualledger.TriageStateOpen
	case "covered":
		return residualledger.TriageStateCovered
	case "batched":
		return residualledger.TriageStateBatched
	case "no-action":
		return residualledger.TriageStateNoAction
	case "carded":
		return residualledger.TriageStateCarded
	case "duplicate":
		return residualledger.TriageStateDuplicate
	default:
		return residualledger.TriageStateUnknown
	}
}

func residualLedgerFilterState(state string) residualledger.FilterState {
	switch state {
	case "", ResidualStateOpen:
		return residualledger.FilterStateOpen
	case "decided":
		return residualledger.FilterStateDecided
	case "all":
		return residualledger.FilterStateAll
	default:
		return residualledger.FilterStateUnknown
	}
}

func residualLedgerFilterSource(source string) residualledger.FilterSource {
	switch source {
	case "":
		return residualledger.FilterSourceAny
	case ResidualSourceRecord:
		return residualledger.FilterSourceRecord
	case ResidualSourceReview:
		return residualledger.FilterSourceReview
	default:
		return residualledger.FilterSourceUnknown
	}
}

func residualEffectiveAuthorKind(kind string) residualeffective.AuthorKind {
	switch kind {
	case ResidualAuthorAgent:
		return residualeffective.AuthorKindAgent
	case ResidualAuthorHuman:
		return residualeffective.AuthorKindHuman
	default:
		return residualeffective.AuthorKindLeader
	}
}

func residualEffectiveTriageState(state string) residualeffective.TriageState {
	switch state {
	case ResidualStateOpen:
		return residualeffective.TriageStateOpen
	case "covered":
		return residualeffective.TriageStateCovered
	case "batched":
		return residualeffective.TriageStateBatched
	case "no-action":
		return residualeffective.TriageStateNoAction
	case "carded":
		return residualeffective.TriageStateCarded
	case "duplicate":
		return residualeffective.TriageStateDuplicate
	default:
		return residualeffective.TriageStateOther
	}
}

func residualEffectiveStateString(st residualeffective.TriageState, fallback string) string {
	switch st {
	case residualeffective.TriageStateOpen:
		return ResidualStateOpen
	case residualeffective.TriageStateCovered:
		return "covered"
	case residualeffective.TriageStateBatched:
		return "batched"
	case residualeffective.TriageStateNoAction:
		return "no-action"
	case residualeffective.TriageStateCarded:
		return "carded"
	case residualeffective.TriageStateDuplicate:
		return "duplicate"
	default:
		return fallback
	}
}

// checkResidualCounter verifies through the residualledger kernel that counter
// cur can advance by one without overflowing uint64.
func checkResidualCounter(cur uint64, name string) error {
	hi, lo := splitUint64Words(cur)
	if _, ok := stepResidualLedger(residualledger.CheckCounter{High: hi, Low: lo}); !ok {
		return kanbanError("board.residual_counter_overflow", name)
	}
	return nil
}

// checkResidualCounterRoom verifies through the residualledger kernel that
// counter cur can accommodate count sequential increments without overflowing
// uint64. Zero increments require no counter room.
func checkResidualCounterRoom(cur uint64, count int, name string) error {
	v := cur
	for range count {
		if err := checkResidualCounter(v, name); err != nil {
			return err
		}
		v++
	}
	return nil
}

// checkResidualCardHeader validates a persisted card ledger file header through
// the residualledger kernel.
func checkResidualCardHeader(c *residualCard, id string) error {
	hi, lo := splitUint64Words(c.Next)
	_, ok := stepResidualLedger(residualledger.CheckCardRecord{
		SchemaOK:    c.Schema == residualSchema,
		TaskMatches: c.TaskID == id,
		NextHigh:    hi,
		NextLow:     lo,
	})
	if !ok {
		return kanbanError("board.residual_corrupt", residualCardName(id))
	}
	return nil
}

// checkResidualLedgerSchema validates a persisted project-level ledger file
// (seq.json or index.json) through the residualledger kernel.
func checkResidualLedgerSchema(found bool, schema int, name string) error {
	_, ok := stepResidualLedger(residualledger.CheckLedgerSchema{
		Found:    found,
		SchemaOK: schema == residualSchema,
	})
	if !ok {
		return kanbanError("board.residual_corrupt", name)
	}
	return nil
}

func admitResidualRecordState(id, cardState string) error {
	st, _ := stepResidualLedger(residualledger.AdmitRecordState{State: residualLedgerCardState(cardState)})
	if !residualledger.IsAccepted(st, residualLedgerParams) {
		return kanbanError("board.residual_card_state", id, cardState)
	}
	return nil
}

func admitResidualRecordShape(noneFlag bool, itemCount int) error {
	st, _ := stepResidualLedger(residualledger.AdmitRecordShape{
		NoneFlag:  noneFlag,
		HasItems:  itemCount > 0,
		OverLimit: itemCount > maxResidualItems,
	})
	switch st.Rejection {
	case residualledger.RejectionNone:
		return nil
	case residualledger.RejectionNoneWithItems:
		return kanbanError("board.residual_none_with_items")
	case residualledger.RejectionItemsRequired:
		return kanbanError("board.residual_items_required")
	case residualledger.RejectionTooManyItems:
		return kanbanError("board.residual_too_many_items", maxResidualItems)
	default:
		return kanbanError("board.residual_items_required")
	}
}

func admitResidualRecordCategory(category string) error {
	if _, ok := stepResidualLedger(residualledger.AdmitRecordCategory{Cat: residualLedgerCategory(category)}); !ok {
		return kanbanError("board.residual_category_invalid", category, strings.Join(residualRecordCategories, ", "))
	}
	return nil
}

func admitResidualAnyCategory(category string) error {
	if _, ok := stepResidualLedger(residualledger.AdmitAnyCategory{Cat: residualLedgerCategory(category)}); !ok {
		return kanbanError("board.residual_category_invalid", category, strings.Join(ResidualCategories(), ", "))
	}
	return nil
}

func residualShouldSupersede(grant bool, sourceKind string) bool {
	st, _ := stepResidualLedger(residualledger.SupersedeOnRecord{
		Grant:  grant,
		Source: residualLedgerSourceKind(sourceKind),
	})
	return residualledger.ShouldSupersede(st, residualLedgerParams)
}

func admitResidualTriageAuthorKind(acceptMode bool, kind string) error {
	st, _ := stepResidualLedger(residualledger.AdmitTriageAuthor{
		AcceptMode:       acceptMode,
		Kind:             residualLedgerAuthorKind(kind),
		AuthorPresent:    true,
		DecisionValid:    true,
		DecisionNonblank: false,
	})
	if st.Rejection == residualledger.RejectionAuthorKindInvalid {
		return kanbanError("board.residual_author_kind_invalid", kind)
	}
	return nil
}

func admitResidualTriageAuthor(acceptMode bool, kind string, authorPresent, decisionValid, decisionNonblank bool) error {
	st, _ := stepResidualLedger(residualledger.AdmitTriageAuthor{
		AcceptMode:       acceptMode,
		Kind:             residualLedgerAuthorKind(kind),
		AuthorPresent:    authorPresent,
		DecisionValid:    decisionValid,
		DecisionNonblank: decisionNonblank,
	})
	switch st.Rejection {
	case residualledger.RejectionNone:
		return nil
	case residualledger.RejectionAuthorKindInvalid:
		return kanbanError("board.residual_author_kind_invalid", kind)
	case residualledger.RejectionAuthorRequired:
		return kanbanError("board.residual_author_required")
	case residualledger.RejectionDecisionRequired:
		return kanbanError("board.residual_decision_required")
	case residualledger.RejectionDecisionUnexpected:
		return kanbanError("board.residual_decision_unexpected", kind)
	default:
		return kanbanError("board.residual_author_required")
	}
}

func admitResidualTriageBatch(count int) error {
	st, _ := stepResidualLedger(residualledger.AdmitTriageBatch{
		Empty:     count == 0,
		OverLimit: count > maxResidualTriage,
	})
	switch st.Rejection {
	case residualledger.RejectionNone:
		return nil
	case residualledger.RejectionTriageEmpty:
		return kanbanError("board.residual_triage_empty")
	case residualledger.RejectionTriageTooMany:
		return kanbanError("board.residual_triage_too_many", maxResidualTriage)
	default:
		return kanbanError("board.residual_triage_empty")
	}
}

func admitResidualLiveItem(itemID string, syntaxOK, cardFound, itemFound, superseded bool) error {
	st, _ := stepResidualLedger(residualledger.AdmitLiveItem{
		SyntaxOK:   syntaxOK,
		CardFound:  cardFound,
		ItemFound:  itemFound,
		Superseded: superseded,
	})
	switch st.Rejection {
	case residualledger.RejectionNone:
		return nil
	case residualledger.RejectionItemSuperseded:
		return kanbanError("board.residual_item_superseded", itemID)
	default:
		return kanbanError("board.residual_item_unknown", itemID)
	}
}

func admitResidualTriageState(state string) error {
	st, _ := stepResidualLedger(residualledger.AdmitTriageRecord{
		State:          residualLedgerTriageState(state),
		RefEmpty:       true,
		RefCardExists:  true,
		RefSelf:        false,
		RefDupLive:     true,
		RefLabelValid:  true,
		ReasonNonblank: true,
	})
	if st.Rejection == residualledger.RejectionStateInvalid {
		return kanbanError("board.residual_state_invalid", state, strings.Join(residualStates, ", "))
	}
	return nil
}

func admitResidualTriageRecord(in ResidualTriageInput, refCardExists, refDupLive, refLabelValid bool) error {
	st, _ := stepResidualLedger(residualledger.AdmitTriageRecord{
		State:          residualLedgerTriageState(in.State),
		RefEmpty:       in.Ref == "",
		RefCardExists:  refCardExists,
		RefSelf:        in.Ref == in.ItemID,
		RefDupLive:     refDupLive,
		RefLabelValid:  refLabelValid,
		ReasonNonblank: strings.TrimSpace(in.Reason) != "",
	})
	switch st.Rejection {
	case residualledger.RejectionNone:
		return nil
	case residualledger.RejectionStateInvalid:
		return kanbanError("board.residual_state_invalid", in.State, strings.Join(residualStates, ", "))
	case residualledger.RejectionReasonRequired:
		return kanbanError("board.residual_reason_required", in.ItemID)
	default:
		return kanbanError("board.residual_ref_invalid", in.ItemID, in.State, in.Ref)
	}
}

func admitResidualListFilter(f ResidualFilter, taskValid, groupValid, categoriesValid bool, badCategory string) error {
	st, _ := stepResidualLedger(residualledger.AdmitListFilter{
		FState:          residualLedgerFilterState(f.State),
		FSource:         residualLedgerFilterSource(f.Source),
		TaskValid:       taskValid,
		GroupValid:      groupValid,
		CategoriesValid: categoriesValid,
	})
	switch st.Rejection {
	case residualledger.RejectionNone:
		return nil
	case residualledger.RejectionFilterStateInvalid:
		return kanbanError("board.residual_filter_invalid", "state", f.State)
	case residualledger.RejectionFilterSourceInvalid:
		return kanbanError("board.residual_filter_invalid", "source", f.Source)
	case residualledger.RejectionFilterTaskInvalid:
		return kanbanError("board.residual_filter_invalid", "task", f.Task)
	case residualledger.RejectionFilterGroupInvalid:
		return kanbanError("board.residual_filter_invalid", "group", f.Group)
	case residualledger.RejectionCategoryInvalid:
		return kanbanError("board.residual_category_invalid", badCategory, strings.Join(ResidualCategories(), ", "))
	default:
		return kanbanError("board.residual_filter_invalid", "state", f.State)
	}
}

func selectResidualListItem(f ResidualFilter, item ResidualItem, effState string) bool {
	st, _ := stepResidualLedger(residualledger.SelectListItem{
		Superseded:        item.Superseded,
		TaskMatch:         f.Task == "" || item.TaskID == f.Task,
		GroupMatch:        f.Group == "" || item.GroupID == f.Group,
		SourceMatch:       f.Source == "" || item.Source.Kind == f.Source,
		HasCategoryFilter: len(f.Categories) > 0,
		CategoryMatch:     slices.Contains(f.Categories, item.Category),
		IsReviewDeferred:  item.Category == ResidualCategoryReviewDeferred,
		IncludeDeferred:   f.IncludeDeferred,
		DeferredRequested: slices.Contains(f.Categories, ResidualCategoryReviewDeferred),
		FState:            residualLedgerFilterState(f.State),
		EffState:          residualLedgerTriageState(effState),
	})
	return residualledger.IsSelected(st, residualLedgerParams)
}

func selectResidualAcceptItem(categories []string, item ResidualItem, proposalPending bool) bool {
	st, _ := stepResidualLedger(residualledger.SelectAcceptItem{
		Superseded:        item.Superseded,
		HasCategoryFilter: len(categories) > 0,
		CategoryMatch:     slices.Contains(categories, item.Category),
		ProposalPending:   proposalPending,
	})
	return residualledger.IsSelected(st, residualLedgerParams)
}

func residualPruneGroupEligible(name string) bool {
	_, ok := stepResidualLedger(residualledger.PruneGroupEligible{
		ValidTaskGroup: taskGroupRe.MatchString(name),
		ReservedPrefix: strings.HasPrefix(name, residualReservedPrefix),
	})
	return ok
}

// projectResidualEffective drives the generated residualeffective kernel across
// the card's triage records for itemID and returns the final kernel state along
// with pointers to the winning decision and latest proposal records.
func projectResidualEffective(itemID string, triage []ResidualTriage) (residualeffective.State, *ResidualTriage, *ResidualTriage) {
	st := residualeffective.Initial(residualEffectiveParams)
	var decision, latestProposal *ResidualTriage
	for i := range triage {
		r := &triage[i]
		hi, lo := splitUint64Words(r.Seq)
		next, ok := residualeffective.Step(st, residualeffective.Observe{
			SameItem: r.ItemID == itemID,
			Kind:     residualEffectiveAuthorKind(r.AuthorKind),
			State:    residualEffectiveTriageState(r.State),
			SeqHi:    hi,
			SeqLo:    lo,
		}, residualEffectiveParams)
		if !ok {
			continue
		}
		st = next
		if st.DecisionUpdated {
			decision = r
		}
		if st.ProposalUpdated {
			latestProposal = r
		}
	}
	return st, decision, latestProposal
}
