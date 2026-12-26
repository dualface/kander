import KanderFormal.Proofs.ClientReviewRuntime
import KanderFormal.Proofs.ClientReviewPair
import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ReviewPublication

/-
The differential vector alphabet and registry entry of `ReviewPublication`.
Lives in its own file so that `Registry.lean` stays below the 1000-line limit.
-/
namespace KanderFormal.Registry

/-- The review publication vector alphabet (32 events, depth 4):
every event with all facts holding and with each single fact failing, including
`prepareRetry` mismatch, `confirm` replay vs conflicting approval and full-roster
freshness failures, and `commit` refusal on unapproved/unvalidated/out-of-scope/empty-result states. -/
def reviewPublicationEvents : List Event :=
  let t := boolV true
  let x := boolV false
  [ -- prepare: valid, rosterOk, membersValid, membersRevMatch, membersStanding
    ⟨"prepare", [t, t, t, t, t]⟩,
    ⟨"prepare", [x, t, t, t, t]⟩,
    ⟨"prepare", [t, x, t, t, t]⟩,
    ⟨"prepare", [t, t, x, t, t]⟩,
    ⟨"prepare", [t, t, t, x, t]⟩,
    ⟨"prepare", [t, t, t, t, x]⟩,
    -- prepareRetry: sameMaterial
    ⟨"prepareRetry", [t]⟩,
    ⟨"prepareRetry", [x]⟩,
    -- confirm: digestMatch, memberMatch, revMatch, holderOk, genMatch, rosterRevMatch, rosterStanding, sameApproval
    ⟨"confirm", [t, t, t, t, t, t, t, t]⟩,
    ⟨"confirm", [t, t, t, t, t, t, t, x]⟩,
    ⟨"confirm", [x, t, t, t, t, t, t, t]⟩,
    ⟨"confirm", [t, x, t, t, t, t, t, t]⟩,
    ⟨"confirm", [t, t, x, t, t, t, t, t]⟩,
    ⟨"confirm", [t, t, t, x, t, t, t, t]⟩,
    ⟨"confirm", [t, t, t, t, x, t, t, t]⟩,
    ⟨"confirm", [t, t, t, t, t, x, t, t]⟩,
    ⟨"confirm", [t, t, t, t, t, t, x, t]⟩,
    -- bindPrepared: opMatch, digestMatch, membersMatch
    ⟨"bindPrepared", [t, t, t]⟩,
    ⟨"bindPrepared", [x, t, t]⟩,
    ⟨"bindPrepared", [t, x, t]⟩,
    ⟨"bindPrepared", [t, t, x]⟩,
    -- replayPublished: opMatch, digestMatch
    ⟨"replayPublished", [t, t]⟩,
    ⟨"replayPublished", [x, t]⟩,
    ⟨"replayPublished", [t, x]⟩,
    -- validateMember: revMatch, standing, approvalMatch
    ⟨"validateMember", [t, t, t]⟩,
    ⟨"validateMember", [x, t, t]⟩,
    ⟨"validateMember", [t, x, t]⟩,
    ⟨"validateMember", [t, t, x]⟩,
    -- commit: allValidated, scopeOk, hasResult
    ⟨"commit", [t, t, t]⟩,
    ⟨"commit", [x, t, t]⟩,
    ⟨"commit", [t, x, t]⟩,
    ⟨"commit", [t, t, x]⟩
  ]

def reviewPublicationEntries : List Entry := [
  { machine := Machines.ClientReviewRuntime.clientReviewRuntimeMachine
    source := "KanderFormal/Machines/ClientReviewRuntime.lean"
    vectors := {
      depth := 2
      paramSets := [[]]
      natDomain := []
      traces :=
        let acquire := Proofs.ClientReviewRuntime.acquire
        let publication := Proofs.ClientReviewRuntime.publication
        [acquire ++ Proofs.ClientReviewRuntime.retryPending ++ publication,
         acquire ++ Proofs.ClientReviewRuntime.retryFinal ++ publication,
         acquire ++ [⟨"authorize", [boolV true]⟩, Proofs.ClientReviewRuntime.yes "prepare" 3,
            Proofs.ClientReviewRuntime.yes "launch" 2, ⟨"edit", [boolV true]⟩,
            ⟨"freeze", [boolV true, boolV true, boolV false]⟩,
            Proofs.ClientReviewRuntime.yes "clean" 2, Proofs.ClientReviewRuntime.yes "finalize" 2,
            Proofs.ClientReviewRuntime.yes "clean" 2] ++ publication ++ [⟨"unlock", [boolV true]⟩]]
    }
    theorems := Proofs.ClientReviewRuntime.audited },
  { machine := Machines.ClientReviewPair.clientReviewPairMachine
    source := "KanderFormal/Machines/ClientReviewPair.lean"
    vectors := {
      depth := 2
      paramSets := [[]]
      natDomain := []
      traces := [
        [⟨"start", [boolV false, boolV false]⟩, ⟨"authorizeFirst", [boolV true]⟩,
         ⟨"authorizeSecond", [boolV true]⟩, ⟨"prepareFirst", [boolV true, boolV true]⟩,
         ⟨"prepareSecond", [boolV false, boolV true]⟩] ++ Proofs.ClientReviewPair.retireLone,
        [⟨"loneFirst", [boolV true, boolV false]⟩] ++ Proofs.ClientReviewPair.retireLone,
        [⟨"start", [boolV false, boolV false]⟩, ⟨"authorizeFirst", [boolV true]⟩,
         ⟨"authorizeSecond", [boolV true]⟩, ⟨"prepareFirst", [boolV true, boolV true]⟩,
         ⟨"launch", [boolV true]⟩, ⟨"prepareSecond", [boolV true, boolV true]⟩,
         ⟨"launch", [boolV true]⟩],
        [⟨"both", [boolV true, boolV true]⟩, ⟨"replay", [boolV false, boolV false]⟩]]
    }
    theorems := Proofs.ClientReviewPair.audited },
  { machine := Machines.ReviewPublication.reviewPublicationMachine
    source := "KanderFormal/Machines/ReviewPublication.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [], events := reviewPublicationEvents }
    theorems := Proofs.ReviewPublication.audited }
]

end KanderFormal.Registry
