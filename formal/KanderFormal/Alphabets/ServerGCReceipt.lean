import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ServerGCReceipt

/-! Differential vector alphabet and registry entry for `ServerGCReceipt`
(`depth := 4`, 35 curated events within the `≤ 40` budget, plus targeted
multi-step traces covering recovery re-verification after `externalUnreadable`
-> `recoverReadable`, `beginRecovery` stale-due clearing, and `!due` handoff). -/
namespace KanderFormal.Registry

open KanderFormal

/-- Curated 35-event alphabet (`≤ 40` budget) at `depth := 4`:
- 14 `checkDue` tuples spanning all 5 operation kinds (`liveness`,
  `groupRelease`, `taskRefusedTerminal`, `taskOther`, `unbound`), pending
  status, zero `CreatedAt`, young age, non-200 `groupRelease`, active/done/
  archived/trash/groupEnded targets, and latching both `due` and `notDue`.
- 5 `stageIntent` tuples (normal, `importPend`, `txPending`, `dryRun`, and
  refusal when `dueState ≠ due`).
- 2 `removeInBatch` tuples (`ok = true/false`).
- 2 `settleBatch` tuples (`rewriteOk = true/false`).
- 4 recovery/environment events (`beginRecovery`, `externalReplace`,
  `externalUnreadable`, `recoverReadable`).
- 6 `resumeShardMember` tuples (normal due remove, `notDue` handoff,
  `rewriteOk = false`, `lockBusy = true`, `dryRun = true`, `txPending = true`).
- 2 `dropInvalidIntentMember` tuples (real drop, `dryRun`). -/
def serverGCReceiptEvents : List Event :=
  let t := boolV true
  let f := boolV false
  [ -- checkDue (14 representative matrix points across all 5 opKinds & 6 targetStates)
    ⟨"checkDue", [f, t, enumV 0, t, t, t, enumV 3]⟩,        -- pending -> notDue
    ⟨"checkDue", [t, f, enumV 0, t, t, t, enumV 3]⟩,        -- zero CreatedAt -> notDue
    ⟨"checkDue", [t, t, enumV 0, t, f, f, enumV 0]⟩,        -- liveness due -> due
    ⟨"checkDue", [t, t, enumV 0, f, t, t, enumV 3]⟩,        -- liveness young -> notDue
    ⟨"checkDue", [t, t, enumV 1, f, t, t, enumV 5]⟩,        -- groupRelease 200 groupEnded -> due
    ⟨"checkDue", [t, t, enumV 1, f, t, f, enumV 5]⟩,        -- groupRelease non-200 -> notDue
    ⟨"checkDue", [t, t, enumV 1, f, t, t, enumV 1]⟩,        -- groupRelease active -> notDue
    ⟨"checkDue", [t, t, enumV 2, f, t, t, enumV 2]⟩,        -- taskRefusedTerminal done -> due
    ⟨"checkDue", [t, t, enumV 2, f, t, t, enumV 4]⟩,        -- taskRefusedTerminal trash -> due
    ⟨"checkDue", [t, t, enumV 2, f, t, t, enumV 1]⟩,        -- taskRefusedTerminal active -> notDue
    ⟨"checkDue", [t, t, enumV 3, f, t, t, enumV 3]⟩,        -- taskOther archived -> due
    ⟨"checkDue", [t, t, enumV 3, f, t, t, enumV 2]⟩,        -- taskOther done -> notDue
    ⟨"checkDue", [t, t, enumV 3, f, f, t, enumV 3]⟩,        -- taskOther age < olderThan -> notDue
    ⟨"checkDue", [t, t, enumV 4, t, t, t, enumV 3]⟩,        -- unbound -> notDue
    -- stageIntent (4)
    ⟨"stageIntent", [f, f, f]⟩,
    ⟨"stageIntent", [t, f, f]⟩,
    ⟨"stageIntent", [f, t, f]⟩,
    ⟨"stageIntent", [f, f, t]⟩,
    -- removeInBatch (2)
    ⟨"removeInBatch", [t]⟩,
    ⟨"removeInBatch", [f]⟩,
    -- settleBatch (2)
    ⟨"settleBatch", [t]⟩,
    ⟨"settleBatch", [f]⟩,
    -- recovery & external faults (4)
    ⟨"beginRecovery", []⟩,
    ⟨"externalReplace", []⟩,
    ⟨"externalUnreadable", []⟩,
    ⟨"recoverReadable", []⟩,
    -- resumeShardMember (6)
    ⟨"resumeShardMember", [f, f, f, f, t, t]⟩,              -- real remove / absent / replaced / notDue handoff
    ⟨"resumeShardMember", [f, f, f, f, t, f]⟩,              -- rewriteOk = false (no Settled count)
    ⟨"resumeShardMember", [f, f, f, f, f, t]⟩,              -- removeOk = false (kept in intent)
    ⟨"resumeShardMember", [f, f, f, t, f, f]⟩,              -- lockBusy = true (stops shard)
    ⟨"resumeShardMember", [f, f, t, f, t, t]⟩,              -- dryRun (zero mutation)
    ⟨"resumeShardMember", [f, t, f, f, t, t]⟩,              -- txPending refusal
    -- dropInvalidIntentMember (2)
    ⟨"dropInvalidIntentMember", [f, f, f, t]⟩,
    ⟨"dropInvalidIntentMember", [f, f, t, t]⟩,
    -- importPend refusal on resumeShardMember (1)
    ⟨"resumeShardMember", [t, f, f, f, t, t]⟩ ]

/-- Targeted multi-step traces covering recovery re-verification (stale `due`
cleared by `externalUnreadable`/`recoverReadable`/`beginRecovery`, refusal of
`resumeShardMember` while `dueState = unchecked`, then re-checking via
`checkDue` to either delete or hand off). -/
def serverGCReceiptTraces : List (List Event) :=
  let t := boolV true
  let f := boolV false
  let dueArchived := ⟨"checkDue", [t, t, enumV 3, f, t, t, enumV 3]⟩
  let notDueYoung := ⟨"checkDue", [t, t, enumV 3, f, f, t, enumV 3]⟩
  [ -- Unreadable receipt refuses resume deletion after recoverReadable until checkDue re-verifies current facts.
    [ dueArchived,
      ⟨"stageIntent", [f, f, f]⟩,
      ⟨"externalUnreadable", []⟩,
      ⟨"resumeShardMember", [f, f, f, f, t, t]⟩,
      ⟨"recoverReadable", []⟩,
      ⟨"resumeShardMember", [f, f, f, f, t, t]⟩, -- refused: dueState = unchecked!
      dueArchived,
      ⟨"resumeShardMember", [f, f, f, f, t, t]⟩ ],
    -- Recovery boundary clears stale due, re-check sees notDue, rewrite failure keeps intent, retry hands off to scan.
    [ dueArchived,
      ⟨"stageIntent", [f, f, f]⟩,
      ⟨"beginRecovery", []⟩,
      ⟨"resumeShardMember", [f, f, f, f, t, t]⟩, -- refused: dueState = unchecked!
      notDueYoung,
      ⟨"resumeShardMember", [f, f, f, f, t, f]⟩, -- rewriteOk = false keeps intent
      ⟨"resumeShardMember", [f, f, f, f, t, t]⟩ ] ]

def serverGCReceiptEntries : List Entry := [
  { machine := Machines.ServerGCReceipt.serverGCReceiptMachine
    source := "KanderFormal/Machines/ServerGCReceipt.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [],
                 events := serverGCReceiptEvents, traces := serverGCReceiptTraces }
    theorems := Proofs.ServerGCReceipt.audited }
]

end KanderFormal.Registry
