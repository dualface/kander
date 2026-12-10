import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ServerReceipt
import KanderFormal.Proofs.ServerReceiptRecovery
import KanderFormal.Proofs.ServerReceiptWitnesses

/-! Differential vector alphabet and registry entry for `Machines.ServerReceipt` (E6). -/
namespace KanderFormal.Registry

open KanderFormal

/-- Explicit vector alphabet for `serverreceipt`, exercising both `scoped` and
`liveSlot` modes, legacy fallbacks, prepared-transaction blocks, applied hits,
staged commits, crash cuts, board recovery, `finish` precedence, `confirm:`
publication gates, and observation input checks. -/
def serverReceiptEvents : List Event :=
  let t := boolV true
  let f := boolV false
  let look (m : Nat) (kv skm : Bool) (ls : Nat) (lm odm inew sc c200 cp : Bool) : Event :=
    ⟨"lookup", [enumV m, boolV kv, boolV skm, enumV ls, boolV lm, boolV odm,
      boolV inew, boolV sc, boolV c200, boolV cp]⟩
  [ -- Scoped lookup variants: normal, invalid key, digest mismatch, legacy done,
    -- legacy pending (ordinary and schema-0 new), confirm 200 unpublished.
    look 0 true  true  0 false true  false true  false true,
    look 0 false false 0 false true  false true  false true,
    look 0 true  true  0 false false false true  false true,
    look 0 true  false 2 true  true  false true  false true,
    look 0 true  false 2 true  true  false true  true  false,
    look 0 true  false 1 true  true  false true  false true,
    look 0 true  false 1 true  true  true  false false true,
    look 0 true  true  0 false true  false true  true  false,
    -- Live-slot lookup variants: same key, different key (slot overwrite candidate).
    look 1 true  true  0 false true  false true  false true,
    look 1 true  false 0 false true  false true  false true,
    -- Staged pending / new gating events.
    ⟨"pendingTxCheck", [f]⟩,
    ⟨"pendingTxCheck", [t]⟩,
    ⟨"inspectApplied", [f]⟩,
    ⟨"inspectApplied", [t]⟩,
    ⟨"gateCheckPending", [t]⟩,
    ⟨"gateCheckPending", [f]⟩,
    ⟨"gateCheckNew", [t]⟩,
    ⟨"gateCheckNew", [f]⟩,
    ⟨"slotPendingTxCheck", [f]⟩,
    ⟨"slotPendingTxCheck", [t]⟩,
    -- Scope isolation, staged commit, crash cuts, and recovery.
    ⟨"otherScopeWrite", []⟩,
    ⟨"stageTxCommit", [t, f, t]⟩,
    ⟨"stageTxCommit", [t, t, f]⟩,
    ⟨"stageTxCommit", [f, f, t]⟩,
    ⟨"crashInRunning", [f, f, f]⟩,
    ⟨"crashInRunning", [t, f, f]⟩,
    ⟨"crashInRunning", [f, t, f]⟩,
    ⟨"recoverBoardTx", []⟩,
    -- Finish outcomes (ok, apiErr, transient, committed precedence, confirm unpublished).
    ⟨"finish", [f, t, enumV 0, f, t]⟩,
    ⟨"finish", [f, t, enumV 1, f, t]⟩,
    ⟨"finish", [f, t, enumV 2, f, t]⟩,
    ⟨"finish", [t, f, enumV 0, f, t]⟩,
    ⟨"finish", [t, t, enumV 2, t, f]⟩,
    -- Replay and observation input guard.
    ⟨"replay", [f, t]⟩,
    ⟨"replay", [t, f]⟩,
    ⟨"checkObservation", [t, t, t, t]⟩,
    ⟨"checkObservation", [t, f, t, t]⟩ ]

def serverReceiptEntries : List Entry := [
  { machine := Machines.ServerReceipt.serverReceiptMachine
    source := "KanderFormal/Machines/ServerReceipt.lean"
    vectors := { depth := 4, paramSets := [[("maxOps", 2)]], natDomain := [],
                 events := serverReceiptEvents }
    theorems := Proofs.ServerReceipt.audited ++ Proofs.ServerReceiptRecovery.audited ++
      Proofs.ServerReceiptWitnesses.audited }
]

end KanderFormal.Registry
