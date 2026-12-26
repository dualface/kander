import KanderFormal.RegistryTypes
import KanderFormal.Proofs.IntegrationClient
import KanderFormal.Proofs.IntegrationAction
import KanderFormal.Proofs.IntegrationClientGuards

/-!
Aggregate differential vector alphabets and registry entries for
`IntegrationClient`, `IntegrationAction`, and `IntegrationClientGuards`.
Lives in its own module so `Registry.lean` takes a single import and concat line.
-/
namespace KanderFormal.Registry

/-- Curated 19-event alphabet for `IntegrationClient` (`depth := 5`,
`19 + 19^2 + 19^3 + 19^4 + 19^5 = 2,613,659` replayed steps).
Reaches `cleaned`, `finished`, `releasing` + `releaseFailed`, initial and
replayed `claim(false)` / `claimRefresh(false)` carrying pinned auto-merges,
all three retirement outcomes (`carry`, `target_moved`, `auto_merge_lost`),
and `passesExhausted ∧ exhaustedByMove` followed by `newInvocation` within
`reachableWithin 4`. -/
def integrationClientEvents : List Event :=
  let t := boolV true
  let x := boolV false
  [ ⟨"prepare", [t, x, x]⟩,
    ⟨"prepare", [x, x, x]⟩,
    ⟨"prepare", [x, t, x]⟩,
    ⟨"prepare", [x, t, t]⟩,
    ⟨"prepTargetMoved", []⟩,
    ⟨"claim", [t]⟩,
    ⟨"claim", [x]⟩,
    ⟨"claimRefresh", [t]⟩,
    ⟨"claimRefresh", [x]⟩,
    ⟨"enterPushing", []⟩,
    ⟨"startRelease", []⟩,
    ⟨"releaseFailed", []⟩,
    ⟨"retire", [t, x]⟩,
    ⟨"retire", [x, t]⟩,
    ⟨"retire", [x, x]⟩,
    ⟨"confirmOk", []⟩,
    ⟨"recoverIntegrated", []⟩,
    ⟨"cleanupDone", []⟩,
    ⟨"newInvocation", []⟩ ]

/-- Curated 12-event alphabet for `IntegrationAction` (`depth := 5`,
`12 + 12^2 + 12^3 + 12^4 + 12^5 = 271,452` replayed steps).
Covers `observeConfirmMove` up to `obsBudgetExhausted` (`maxObs = 3`),
`stageCall` across all three `actionKind`s and every refusal reason,
`sendUncertain`, `sendKnownFailure` restaging, `sendSucceeded`, and
zero-RPC `replaySucceeded`. -/
def integrationActionEvents : List Event :=
  let t := boolV true
  let x := boolV false
  [ ⟨"observeConfirmMove", [t, t]⟩,
    ⟨"observeConfirmMove", [x, t]⟩,
    ⟨"stageCall", [enumV 0, t, x, x]⟩,
    ⟨"stageCall", [enumV 1, t, t, t]⟩,
    ⟨"stageCall", [enumV 2, t, x, x]⟩,
    ⟨"stageCall", [enumV 0, x, t, t]⟩,
    ⟨"stageCall", [enumV 1, t, x, t]⟩,
    ⟨"stageCall", [enumV 1, t, t, x]⟩,
    ⟨"sendSucceeded", []⟩,
    ⟨"sendKnownFailure", []⟩,
    ⟨"sendUncertain", []⟩,
    ⟨"replaySucceeded", []⟩ ]

def integrationClientEntries : List Entry := [
  { machine := Machines.IntegrationClient.integrationClientMachine
    source := "KanderFormal/Machines/IntegrationClient.lean"
    vectors := {
      depth := 5
      paramSets := [[("maxAttempts", 2), ("maxPasses", 2)]]
      natDomain := []
      events := integrationClientEvents
    }
    theorems := Proofs.IntegrationClient.audited },
  { machine := Machines.IntegrationAction.integrationActionMachine
    source := "KanderFormal/Machines/IntegrationAction.lean"
    vectors := {
      depth := 5
      paramSets := [[("maxObs", 3), ("maxCalls", 2)]]
      natDomain := []
      events := integrationActionEvents
    }
    theorems := Proofs.IntegrationAction.audited },
  { machine := Machines.IntegrationClientGuards.integrationClientGuardsMachine
    source := "KanderFormal/Machines/IntegrationClientGuards.lean"
    vectors := {
      depth := 1
      paramSets := [[]]
      natDomain := []
      events := []
    }
    theorems := Proofs.IntegrationClientGuards.audited }
]

end KanderFormal.Registry
