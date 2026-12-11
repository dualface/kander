import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ProjectPolicy
import KanderFormal.Proofs.ProjectPolicyRecovery

/-
The differential vector alphabet and registry entry of `ProjectPolicy`.
Depth 4 covers every write/commit/void/broken/recovery/applied/enforcement/cache
path across `maxRev ∈ {1, 2}`.
-/
namespace KanderFormal.Registry

def projectPolicyEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let n := natV
  [ -- admitPut: clientValid, valuesValid, receiptExists, submitterValid
    ⟨"admitPut", [t, t, x, t]⟩,
    ⟨"admitPut", [x, t, x, t]⟩,
    ⟨"admitPut", [t, t, x, x]⟩,
    ⟨"admitPut", [t, t, t, x]⟩,
    -- writeBegin: expected, room, clientValid, valuesValid, submitterValid
    ⟨"writeBegin", [n 0, t, t, t, t]⟩,
    ⟨"writeBegin", [n 1, t, t, t, t]⟩,
    ⟨"writeBegin", [n 0, x, t, t, t]⟩,
    ⟨"writeBegin", [n 0, t, t, x, t]⟩,
    -- write lifecycle
    ⟨"writeCommit", []⟩,
    ⟨"writeFinish", []⟩,
    ⟨"writeVoid", []⟩,
    ⟨"writeVoidFailed", []⟩,
    -- recoverOpen: diskFound, diskRevPositive, diskHasEpoch, diskHasValues
    ⟨"recoverOpen", [x, x, x, x]⟩,
    ⟨"recoverOpen", [t, t, t, t]⟩,
    ⟨"recoverOpen", [t, x, t, t]⟩,
    -- checkApplied: keyMatch
    ⟨"checkApplied", [t]⟩,
    ⟨"checkApplied", [x]⟩,
    -- requireCurrent: reqRev
    ⟨"requireCurrent", [n 0]⟩,
    ⟨"requireCurrent", [n 1]⟩,
    -- checkSnapshotClaim: creates, reqRev, branchModeValid, branchModeEmpty
    ⟨"checkSnapshotClaim", [t, n 0, t, x]⟩,
    ⟨"checkSnapshotClaim", [t, n 1, t, x]⟩,
    ⟨"checkSnapshotClaim", [t, n 0, x, t]⟩,
    ⟨"checkSnapshotClaim", [x, n 0, x, t]⟩,
    -- selectSnapshotSource: branchModeValid
    ⟨"selectSnapshotSource", [t]⟩,
    ⟨"selectSnapshotSource", [x]⟩,
    -- checkBatchRole: anyMemberLarge, smallRequired, largeRequired, roleListed, markedNA, hasDecision, decisionOnMember
    ⟨"checkBatchRole", [x, t, t, t, t, t, t]⟩,
    ⟨"checkBatchRole", [x, t, t, t, t, t, x]⟩,
    ⟨"checkBatchRole", [t, x, t, t, t, x, x]⟩,
    ⟨"checkBatchRole", [x, t, t, t, x, x, x]⟩,
    -- cacheBehind: status (0 missing, 1 invalid, 2 unset, 3 set), sameEpoch, nextRevGtBase, nextRevPositive
    ⟨"cacheBehind", [enumV 0, t, x, x]⟩,
    ⟨"cacheBehind", [enumV 0, t, x, t]⟩,
    ⟨"cacheBehind", [enumV 2, x, t, t]⟩,
    ⟨"cacheBehind", [enumV 3, t, x, t]⟩,
    ⟨"cacheBehind", [enumV 3, t, t, t]⟩,
    -- cacheStore: status, sameEpoch, nextRevGtBase
    ⟨"cacheStore", [enumV 0, t, x]⟩,
    ⟨"cacheStore", [enumV 1, t, x]⟩,
    ⟨"cacheStore", [enumV 3, t, x]⟩,
    ⟨"cacheStore", [enumV 3, x, x]⟩
  ]

def projectPolicyEntries : List Entry := [
  { machine := Machines.ProjectPolicy.projectPolicyMachine
    source := "KanderFormal/Machines/ProjectPolicy.lean"
    vectors := {
      depth := 4
      paramSets := [[("maxRev", 1)], [("maxRev", 2)]]
      natDomain := []
      events := projectPolicyEvents
    }
    theorems := Proofs.ProjectPolicy.audited ++ Proofs.ProjectPolicyRecovery.audited }
]

end KanderFormal.Registry
