import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ServerGCReceipt

/-! Differential vector alphabet and registry entry for `ServerGCReceipt`
(`depth := 4`, 34 curated events within the `≤ 40` budget,
`34^4 = 1,336,336` steps). -/
namespace KanderFormal.Registry

open KanderFormal

/-- Curated 34-event alphabet for `ServerGCReceipt` at `depth := 4`:
- 18 `checkDue` tuples spanning all 5 `receiptOpKind`s and key `targetStatus` /
  age / status / HTTP accept and refuse paths (all 960 combinations are proved
  symbolically in `Proofs.ServerGCReceipt.checkDue_complete_spec`).
- 16 shard/intent lifecycle tuples covering staging, `importPending` /
  `txPending` / `dryRun` / `!due` refusals, batch removal and settlement,
  external replacement and unreadable transitions, dual handoff to scan on both
  hash-change/damage and `!due`, `LockBusy` stop, `rewriteOk = false` blocking
  `canCountSettled`, `DryRun` zero mutation, and invalid intent member drop. -/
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
    -- Shard/intent recovery tuples
    ⟨"stageIntent", [f, f, f, t]⟩,
    ⟨"stageIntent", [t, f, f, t]⟩,
    ⟨"stageIntent", [f, t, f, t]⟩,
    ⟨"stageIntent", [f, f, t, t]⟩,
    ⟨"stageIntent", [f, f, f, f]⟩,
    ⟨"removeInBatch", [t]⟩,
    ⟨"removeInBatch", [f]⟩,
    ⟨"settleBatch", [t]⟩,
    ⟨"externalReplace", []⟩,
    ⟨"externalUnreadable", []⟩,
    ⟨"resumeShardMember", [f, f, f, t, f, t, t]⟩,
    ⟨"resumeShardMember", [f, f, f, f, f, t, t]⟩,
    ⟨"resumeShardMember", [f, f, f, t, t, t, t]⟩,
    ⟨"resumeShardMember", [f, f, f, f, f, t, f]⟩,
    ⟨"resumeShardMember", [f, f, t, t, f, t, t]⟩,
    ⟨"dropInvalidIntentMember", [f, f, f, t]⟩ ]

def serverGCReceiptEntries : List Entry := [
  { machine := Machines.ServerGCReceipt.serverGCReceiptMachine
    source := "KanderFormal/Machines/ServerGCReceipt.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [], events := serverGCReceiptEvents }
    theorems := Proofs.ServerGCReceipt.audited }
]

end KanderFormal.Registry
