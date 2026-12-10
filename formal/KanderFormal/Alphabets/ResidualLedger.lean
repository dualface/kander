import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ResidualLedger
import KanderFormal.Proofs.ResidualEffective

/-!
Differential vector alphabets and audited theorem lists for the
`residualledger` and `residualeffective` state machines.
-/
namespace KanderFormal.Registry

def residualLedgerEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let n := natV
  let e := enumV
  [ -- openActivation (all 8 Boolean combinations)
    ⟨"openActivation", [x, x, x]⟩, ⟨"openActivation", [x, t, t]⟩,
    ⟨"openActivation", [t, t, t]⟩, ⟨"openActivation", [t, x, t]⟩,
    ⟨"openActivation", [t, t, x]⟩, ⟨"openActivation", [t, x, x]⟩,
    -- resolveActor (hooked/unhooked, missing/blank/valid)
    ⟨"resolveActor", [x, x, x]⟩, ⟨"resolveActor", [x, t, t]⟩,
    ⟨"resolveActor", [t, x, x]⟩, ⟨"resolveActor", [t, t, x]⟩,
    ⟨"resolveActor", [t, t, t]⟩,
    -- checkCounter (room vs overflow at (maxWord, maxWord) = (2, 2))
    ⟨"checkCounter", [n 0, n 0]⟩, ⟨"checkCounter", [n 0, n 2]⟩,
    ⟨"checkCounter", [n 2, n 0]⟩, ⟨"checkCounter", [n 2, n 1]⟩,
    ⟨"checkCounter", [n 1, n 2]⟩, ⟨"checkCounter", [n 2, n 2]⟩,
    -- checkCardRecord (zero next vs positive high/low word, schema/task mismatches)
    ⟨"checkCardRecord", [t, t, n 0, n 0]⟩, ⟨"checkCardRecord", [t, t, n 0, n 1]⟩,
    ⟨"checkCardRecord", [t, t, n 1, n 0]⟩, ⟨"checkCardRecord", [x, t, n 0, n 1]⟩,
    ⟨"checkCardRecord", [t, x, n 0, n 1]⟩,
    -- checkLedgerSchema
    ⟨"checkLedgerSchema", [x, x]⟩, ⟨"checkLedgerSchema", [t, t]⟩, ⟨"checkLedgerSchema", [t, x]⟩,
    -- admitRecordState (all 6 cardState values)
    ⟨"admitRecordState", [e 0]⟩, ⟨"admitRecordState", [e 1]⟩, ⟨"admitRecordState", [e 2]⟩,
    ⟨"admitRecordState", [e 3]⟩, ⟨"admitRecordState", [e 4]⟩, ⟨"admitRecordState", [e 5]⟩,
    -- admitRecordShape (all 8 Boolean combinations, testing precedence)
    ⟨"admitRecordShape", [x, x, x]⟩, ⟨"admitRecordShape", [x, t, x]⟩,
    ⟨"admitRecordShape", [x, t, t]⟩, ⟨"admitRecordShape", [t, x, x]⟩,
    ⟨"admitRecordShape", [t, t, x]⟩, ⟨"admitRecordShape", [t, t, t]⟩,
    -- admitRecordCategory & admitAnyCategory (record, review, unknown)
    ⟨"admitRecordCategory", [e 0]⟩, ⟨"admitRecordCategory", [e 5]⟩,
    ⟨"admitRecordCategory", [e 6]⟩, ⟨"admitRecordCategory", [e 9]⟩, ⟨"admitRecordCategory", [e 10]⟩,
    ⟨"admitAnyCategory", [e 0]⟩, ⟨"admitAnyCategory", [e 6]⟩,
    ⟨"admitAnyCategory", [e 9]⟩, ⟨"admitAnyCategory", [e 10]⟩,
    -- supersedeOnRecord (grant x source, including legacy unknown source = other)
    ⟨"supersedeOnRecord", [x, e 0]⟩, ⟨"supersedeOnRecord", [x, e 1]⟩, ⟨"supersedeOnRecord", [x, e 2]⟩,
    ⟨"supersedeOnRecord", [t, e 0]⟩, ⟨"supersedeOnRecord", [t, e 1]⟩, ⟨"supersedeOnRecord", [t, e 2]⟩,
    -- admitTriageAuthor (triage vs accept x all 4 author kinds x missing/decision branches)
    ⟨"admitTriageAuthor", [x, e 0, t, t, x]⟩,
    ⟨"admitTriageAuthor", [x, e 1, t, x, x]⟩, ⟨"admitTriageAuthor", [x, e 1, t, x, t]⟩,
    ⟨"admitTriageAuthor", [x, e 1, x, x, x]⟩,
    ⟨"admitTriageAuthor", [x, e 2, t, x, x]⟩, ⟨"admitTriageAuthor", [x, e 2, t, x, t]⟩,
    ⟨"admitTriageAuthor", [x, e 3, t, t, t]⟩, ⟨"admitTriageAuthor", [x, e 3, t, x, x]⟩,
    ⟨"admitTriageAuthor", [t, e 1, t, x, x]⟩, ⟨"admitTriageAuthor", [t, e 2, t, x, x]⟩,
    ⟨"admitTriageAuthor", [t, e 2, t, x, t]⟩, ⟨"admitTriageAuthor", [t, e 3, t, t, t]⟩,
    ⟨"admitTriageAuthor", [t, e 3, t, x, x]⟩,
    -- admitTriageBatch
    ⟨"admitTriageBatch", [t, x]⟩, ⟨"admitTriageBatch", [t, t]⟩,
    ⟨"admitTriageBatch", [x, t]⟩, ⟨"admitTriageBatch", [x, x]⟩,
    -- admitLiveItem
    ⟨"admitLiveItem", [x, t, t, x]⟩, ⟨"admitLiveItem", [t, x, t, x]⟩,
    ⟨"admitLiveItem", [t, t, x, x]⟩, ⟨"admitLiveItem", [t, t, t, t]⟩,
    ⟨"admitLiveItem", [t, t, t, x]⟩,
    -- admitTriageRecord (all 7 states: accept and reject cases)
    ⟨"admitTriageRecord", [e 0, t, x, x, x, x, x]⟩, ⟨"admitTriageRecord", [e 0, x, x, x, x, x, x]⟩,
    ⟨"admitTriageRecord", [e 1, x, t, x, x, x, x]⟩, ⟨"admitTriageRecord", [e 1, x, x, x, x, x, x]⟩,
    ⟨"admitTriageRecord", [e 2, x, x, x, x, t, x]⟩, ⟨"admitTriageRecord", [e 2, x, x, x, x, x, x]⟩,
    ⟨"admitTriageRecord", [e 3, t, x, x, x, x, t]⟩, ⟨"admitTriageRecord", [e 3, t, x, x, x, x, x]⟩,
    ⟨"admitTriageRecord", [e 3, x, x, x, x, x, x]⟩,
    ⟨"admitTriageRecord", [e 4, x, t, x, x, x, x]⟩, ⟨"admitTriageRecord", [e 4, x, x, x, x, x, x]⟩,
    ⟨"admitTriageRecord", [e 5, x, x, x, t, x, x]⟩, ⟨"admitTriageRecord", [e 5, x, x, t, t, x, x]⟩,
    ⟨"admitTriageRecord", [e 5, x, x, x, x, x, x]⟩, ⟨"admitTriageRecord", [e 6, t, t, x, t, t, t]⟩,
    -- admitListFilter (exact priority order)
    ⟨"admitListFilter", [e 3, e 3, x, x, x]⟩, ⟨"admitListFilter", [e 0, e 3, x, x, x]⟩,
    ⟨"admitListFilter", [e 0, e 0, x, x, x]⟩, ⟨"admitListFilter", [e 0, e 0, t, x, x]⟩,
    ⟨"admitListFilter", [e 0, e 0, t, t, x]⟩, ⟨"admitListFilter", [e 0, e 0, t, t, t]⟩,
    -- selectListItem (including review-deferred hidden/included/requested and state filters)
    ⟨"selectListItem", [t, t, t, t, x, x, x, x, x, e 0, e 0]⟩,
    ⟨"selectListItem", [x, t, t, t, x, x, t, x, x, e 0, e 0]⟩,
    ⟨"selectListItem", [x, t, t, t, x, x, t, t, x, e 0, e 0]⟩,
    ⟨"selectListItem", [x, t, t, t, t, t, t, x, t, e 0, e 0]⟩,
    ⟨"selectListItem", [x, t, t, t, x, x, x, x, x, e 0, e 1]⟩,
    ⟨"selectListItem", [x, t, t, t, x, x, x, x, x, e 1, e 1]⟩,
    ⟨"selectListItem", [x, t, t, t, x, x, x, x, x, e 1, e 0]⟩,
    ⟨"selectListItem", [x, t, t, t, x, x, x, x, x, e 1, e 6]⟩,
    ⟨"selectListItem", [x, t, t, t, x, x, x, x, x, e 2, e 0]⟩,
    ⟨"selectListItem", [x, t, t, t, x, x, x, x, x, e 2, e 5]⟩,
    -- selectAcceptItem (contrast: review-deferred is not hidden when hasCategoryFilter = false)
    ⟨"selectAcceptItem", [x, x, x, t]⟩, ⟨"selectAcceptItem", [x, x, x, x]⟩,
    ⟨"selectAcceptItem", [t, x, x, t]⟩, ⟨"selectAcceptItem", [x, t, t, t]⟩,
    ⟨"selectAcceptItem", [x, t, x, t]⟩,
    -- pruneGroupEligible
    ⟨"pruneGroupEligible", [t, x]⟩, ⟨"pruneGroupEligible", [t, t]⟩,
    ⟨"pruneGroupEligible", [x, x]⟩, ⟨"pruneGroupEligible", [x, t]⟩ ]

/-- Differential vector alphabet for `residualeffective`: exercises cross-item
isolation, agent/human/leader separation, strict 64-bit `(hi, lo)` sequence
precedence, equal-sequence ties, and pending proposal toggling across depth 4. -/
def residualEffectiveEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let n := natV
  let e := enumV
  [ ⟨"observe", [x, e 1, e 1, n 2, n 2]⟩,
    ⟨"observe", [x, e 0, e 2, n 2, n 2]⟩,
    ⟨"observe", [t, e 0, e 1, n 0, n 1]⟩,
    ⟨"observe", [t, e 0, e 2, n 0, n 1]⟩,
    ⟨"observe", [t, e 0, e 5, n 1, n 0]⟩,
    ⟨"observe", [t, e 0, e 4, n 2, n 2]⟩,
    ⟨"observe", [t, e 1, e 3, n 0, n 1]⟩,
    ⟨"observe", [t, e 1, e 0, n 0, n 2]⟩,
    ⟨"observe", [t, e 2, e 1, n 1, n 0]⟩,
    ⟨"observe", [t, e 2, e 5, n 2, n 2]⟩ ]

def residualEntries : List Entry := [
  { machine := Machines.ResidualLedger.residualLedgerMachine
    source := "KanderFormal/Machines/ResidualLedger.lean"
    vectors := {
      depth := 1
      paramSets := [[("maxWord", 2)]]
      natDomain := []
      events := residualLedgerEvents
    }
    theorems := Proofs.ResidualLedger.audited },
  { machine := Machines.ResidualEffective.residualEffectiveMachine
    source := "KanderFormal/Machines/ResidualEffective.lean"
    vectors := {
      depth := 4
      paramSets := [[("maxWord", 2)]]
      natDomain := []
      events := residualEffectiveEvents
    }
    theorems := Proofs.ResidualEffective.audited }
]

end KanderFormal.Registry
