import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ServerGCReceipt

/-! Differential vector alphabet and registry entry for `ServerGCReceipt`
(`depth := 4`, 34 curated events within the `≤ 40` budget,
`34^4 = 1,336,336` steps, plus targeted multi-step recovery traces). -/
namespace KanderFormal.Registry

open KanderFormal

/-- Curated 34-event alphabet for `ServerGCReceipt` at `depth := 4`:
- 18 `checkDue` tuples spanning all 5 `receiptOpKind`s and key `targetStatus` /
  age / status / HTTP due and not-due paths (all 960 combinations are proved
  symbolically in `Proofs.ServerGCReceipt.checkDue_complete_spec`).
- 16 shard/intent lifecycle tuples covering `checkDue -> stageIntent`,
  `importPending` / `txPending` / `dryRun` refusals, batch removal and
  settlement, external replacement, external unreadable + `recoverReadable`,
  dual handoff to scan on both hash-change/damage and `!lastDue`, `LockBusy`
  stop, `rewriteOk = false` blocking `canCountSettled`, `DryRun` zero mutation,
  and invalid intent member drop. -/
def serverGCReceiptEvents : List Event :=
  let t := boolV true
  let f := boolV false
  -- opKind: 0 liveness, 1 groupRelease, 2 taskRefusedTerminal, 3 taskOther, 4 unbound
  -- targetState: 0 unknown, 1 active, 2 done, 3 archived, 4 trash, 5 groupEnded
  [ ⟨"checkDue", [f, t, enumV 0, t, t, t, enumV 0]⟩,
    ⟨"checkDue", [t, f, enumV 0, t, t, t, enumV 0]⟩,
    ⟨"checkDue", [t, t, enumV 0, t, f, f, enumV 0]⟩,
    ⟨"checkDue", [t, t, enumV 0, f, t, t, enumV 3]⟩,
    ⟨"checkDue", [t, t, enumV 1, t, t, t, enumV 5]⟩,
    ⟨"checkDue", [t, t, enumV 1, t, t, f, enumV 5]⟩,
    ⟨"checkDue", [t, t, enumV 1, t, t, t, enumV 1]⟩,
    ⟨"checkDue", [t, t, enumV 1, t, f, t, enumV 5]⟩,
    ⟨"checkDue", [t, t, enumV 2, f, t, f, enumV 2]⟩,
    ⟨"checkDue", [t, t, enumV 2, f, t, f, enumV 3]⟩,
    ⟨"checkDue", [t, t, enumV 2, f, t, f, enumV 4]⟩,
    ⟨"checkDue", [t, t, enumV 2, f, t, f, enumV 1]⟩,
    ⟨"checkDue", [t, t, enumV 2, f, t, f, enumV 0]⟩,
    ⟨"checkDue", [t, t, enumV 3, f, t, f, enumV 3]⟩,
    ⟨"checkDue", [t, t, enumV 3, f, t, f, enumV 2]⟩,
    ⟨"checkDue", [t, t, enumV 3, f, t, f, enumV 4]⟩,
    ⟨"checkDue", [t, t, enumV 4, t, t, t, enumV 3]⟩,
    ⟨"checkDue", [t, t, enumV 4, t, t, t, enumV 5]⟩,
    -- Shard/intent recovery tuples (stageIntent takes [importPend, txPending, dryRun])
    ⟨"stageIntent", [f, f, f]⟩,
    ⟨"stageIntent", [t, f, f]⟩,
    ⟨"stageIntent", [f, t, f]⟩,
    ⟨"stageIntent", [f, f, t]⟩,
    ⟨"removeInBatch", [t]⟩,
    ⟨"removeInBatch", [f]⟩,
    ⟨"settleBatch", [t]⟩,
    ⟨"externalReplace", []⟩,
    ⟨"externalUnreadable", []⟩,
    ⟨"recoverReadable", []⟩,
    -- resumeShardMember takes [importPend, txPending, dryRun, lockBusy, removeOk, rewriteOk]
    ⟨"resumeShardMember", [f, f, f, f, t, t]⟩,
    ⟨"resumeShardMember", [f, f, f, t, t, t]⟩,
    ⟨"resumeShardMember", [f, f, f, f, t, f]⟩,
    ⟨"resumeShardMember", [f, f, t, f, t, t]⟩,
    ⟨"resumeShardMember", [f, f, f, f, f, t]⟩,
    ⟨"dropInvalidIntentMember", [f, f, f, t]⟩ ]

/-- Targeted multi-step traces covering 5-to-6-step recovery sequences beyond
the `depth := 4` BFS horizon: unreadable -> recoverReadable -> resume, and
stageIntent -> checkDue(!due) -> resume(rewriteFail) -> resume(handoff). -/
def serverGCReceiptTraces : List (List Event) :=
  let t := boolV true
  let f := boolV false
  [ -- Unreadable file recovers readability, rechecks due, and completes removal.
    [ ⟨"checkDue", [t, t, enumV 0, t, f, f, enumV 0]⟩,
      ⟨"stageIntent", [f, f, f]⟩,
      ⟨"externalUnreadable", []⟩,
      ⟨"resumeShardMember", [f, f, f, f, t, t]⟩,
      ⟨"recoverReadable", []⟩,
      ⟨"resumeShardMember", [f, f, f, f, t, t]⟩ ],
    -- Staged member re-evaluates !due -> rewrite failure blocks canCountSettled -> retry hands off to scan.
    [ ⟨"checkDue", [t, t, enumV 0, t, f, f, enumV 0]⟩,
      ⟨"stageIntent", [f, f, f]⟩,
      ⟨"checkDue", [t, t, enumV 0, f, f, f, enumV 0]⟩,
      ⟨"resumeShardMember", [f, f, f, f, t, f]⟩,
      ⟨"resumeShardMember", [f, f, f, f, t, t]⟩ ] ]

def serverGCReceiptEntries : List Entry := [
  { machine := Machines.ServerGCReceipt.serverGCReceiptMachine
    source := "KanderFormal/Machines/ServerGCReceipt.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [],
                 events := serverGCReceiptEvents, traces := serverGCReceiptTraces }
    theorems := Proofs.ServerGCReceipt.audited }
]

end KanderFormal.Registry
