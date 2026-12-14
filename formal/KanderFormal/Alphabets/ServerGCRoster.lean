import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ServerGCRoster

/-! Differential vector alphabet and registry entry for `ServerGCRoster`
(`depth := 4`, 21 curated events + targeted multi-step traces covering
publication cleanup, integration head-before-parts ordering, head-removal
failure refusal, crash resumption after head removal, and dry-run refusal). -/
namespace KanderFormal.Registry

open KanderFormal

def serverGCRosterEvents : List Event :=
  let t := boolV true
  let f := boolV false
  let pub := enumV 0
  let integ := enumV 1
  [ -- evaluate (15 representative matrix points across both kinds and all verdicts)
    ⟨"evaluate", [pub, f, t, f, f, f, f, t, f]⟩,   -- importPend -> stopped
    ⟨"evaluate", [pub, f, f, t, f, f, f, t, f]⟩,   -- txPending -> stopped
    ⟨"evaluate", [integ, t, f, f, t, f, f, t, f]⟩, -- lockBusy -> stopped
    ⟨"evaluate", [pub, f, f, f, f, t, f, t, f]⟩,   -- pub damaged -> kept
    ⟨"evaluate", [integ, t, f, f, f, t, f, t, f]⟩, -- integ damaged -> kept
    ⟨"evaluate", [pub, f, f, f, f, f, t, t, f]⟩,   -- pub activeRef -> skip
    ⟨"evaluate", [integ, t, f, f, f, f, t, t, f]⟩, -- integ activeRef -> skip
    ⟨"evaluate", [pub, f, f, f, f, f, f, f, f]⟩,   -- pub young -> skip
    ⟨"evaluate", [integ, t, f, f, f, f, f, f, f]⟩, -- integ young -> skip
    ⟨"evaluate", [pub, f, f, f, f, f, f, t, t]⟩,   -- pub dryRun -> planDelete
    ⟨"evaluate", [integ, t, f, f, f, f, f, t, t]⟩, -- integ dryRun -> planDelete
    ⟨"evaluate", [pub, f, f, f, f, f, f, t, f]⟩,   -- pub eligible -> delete
    ⟨"evaluate", [pub, t, f, f, f, f, f, t, f]⟩,   -- pub with hasHead=true still has headPresent=false
    ⟨"evaluate", [integ, t, f, f, f, f, f, t, f]⟩, -- integ eligible with head -> delete
    ⟨"evaluate", [integ, f, f, f, f, f, f, t, f]⟩, -- integ crash-resumed without head -> delete
    -- removeHead (2)
    ⟨"removeHead", [t]⟩,
    ⟨"removeHead", [f]⟩,
    -- removeParts (2)
    ⟨"removeParts", [t]⟩,
    ⟨"removeParts", [f]⟩,
    -- finishClean (2)
    ⟨"finishClean", [t]⟩,
    ⟨"finishClean", [f]⟩ ]

def serverGCRosterTraces : List (List Event) :=
  let t := boolV true
  let f := boolV false
  let pub := enumV 0
  let integ := enumV 1
  [ -- Integration full 4-step deletion: head -> parts -> clean (refuses out-of-order parts first)
    [ ⟨"evaluate", [integ, t, f, f, f, f, f, t, f]⟩,
      ⟨"removeParts", [t]⟩,
      ⟨"removeHead", [t]⟩,
      ⟨"finishClean", [t]⟩,
      ⟨"removeParts", [t]⟩,
      ⟨"finishClean", [t]⟩ ],
    -- Integration head removal failure transitions to kept and blocks removeParts
    [ ⟨"evaluate", [integ, t, f, f, f, f, f, t, f]⟩,
      ⟨"removeHead", [f]⟩,
      ⟨"removeParts", [t]⟩ ],
    -- Integration crash recovery after head already removed
    [ ⟨"evaluate", [integ, f, f, f, f, f, f, t, f]⟩,
      ⟨"removeHead", [t]⟩,
      ⟨"removeParts", [t]⟩,
      ⟨"finishClean", [t]⟩ ],
    -- Publication 3-step deletion + failure on parts
    [ ⟨"evaluate", [pub, f, f, f, f, f, f, t, f]⟩,
      ⟨"removeHead", [t]⟩,
      ⟨"removeParts", [f]⟩,
      ⟨"finishClean", [t]⟩ ],
    -- DryRun refuses all mutation events
    [ ⟨"evaluate", [integ, t, f, f, f, f, f, t, t]⟩,
      ⟨"removeHead", [t]⟩,
      ⟨"removeParts", [t]⟩,
      ⟨"finishClean", [t]⟩ ] ]

def serverGCRosterEntries : List Entry := [
  { machine := Machines.ServerGCRoster.serverGCRosterMachine
    source := "KanderFormal/Machines/ServerGCRoster.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [],
                 events := serverGCRosterEvents, traces := serverGCRosterTraces }
    theorems := Proofs.ServerGCRoster.audited }
]

end KanderFormal.Registry
