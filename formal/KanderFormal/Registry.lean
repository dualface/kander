import KanderFormal.Alphabets.ReviewMechanical
import KanderFormal.Alphabets.BoardImport
import KanderFormal.Alphabets.ServerReceipt
import KanderFormal.Alphabets.CardManagement
import KanderFormal.Alphabets.CompletionEvidence
import KanderFormal.Alphabets.JournalRecovery
import KanderFormal.Alphabets.RosterAssembly
import KanderFormal.Alphabets.PlanEvidence
import KanderFormal.Alphabets.MemberDelivery
import KanderFormal.Proofs.Example
import KanderFormal.Proofs.ReviewObligation
import KanderFormal.Proofs.ReviewPlan
import KanderFormal.Proofs.ReviewCopyProgress
import KanderFormal.Proofs.ReviewCycle
import KanderFormal.Proofs.ReviewConclusion
import KanderFormal.Proofs.ReviewReclaimCycle
import KanderFormal.Proofs.CardLifecycle
import KanderFormal.Proofs.ExecutionLedger
import KanderFormal.Proofs.ServerClaim
import KanderFormal.Proofs.ServerRequestInvariant
import KanderFormal.Proofs.ServerDelivery
import KanderFormal.Proofs.ReviewRun
import KanderFormal.Proofs.ReviewFindings
import KanderFormal.Proofs.ReviewDisposition
import KanderFormal.Proofs.ReviewResolution
import KanderFormal.Gen.Vectors
import KanderFormal.Alphabets.StartOrder
import KanderFormal.Alphabets.IssueResult
import KanderFormal.Alphabets.ReviewRun
import KanderFormal.Alphabets.ServerIntegration
import KanderFormal.Alphabets.ServerLeases
import KanderFormal.Alphabets.HostRegistry
import KanderFormal.Alphabets.IssueImport
import KanderFormal.Alphabets.ResidualLedger
import KanderFormal.Alphabets.ReviewPublication
import KanderFormal.Alphabets.ProjectPolicy
import KanderFormal.Alphabets.ProjectBinding
import KanderFormal.Alphabets.ProjectRename
import KanderFormal.Alphabets.IntegrationClient
import KanderFormal.Alphabets.WorkerClientRecovery
import KanderFormal.Alphabets.ClientAdoption
import KanderFormal.Alphabets.ClientTransport
import KanderFormal.Alphabets.ClientProjectChange
import KanderFormal.Alphabets.ClientLaunchReceipt
import KanderFormal.Alphabets.ClientPublicationRoute
import KanderFormal.Alphabets.PruneCompactionGC
import KanderFormal.Alphabets.HandoffContract

namespace KanderFormal.Registry

open Lean (Name)

def genericTheorems : List Name := [
  ``KanderFormal.run_refused_unchanged,
  ``KanderFormal.run_accepted_iff,
  ``KanderFormal.step_deterministic,
  ``KanderFormal.run_deterministic,
  ``KanderFormal.step_assign_reads_prestate,
  ``KanderFormal.wellTyped_assign_reads_prestate,
  ``KanderFormal.step_unassigned_unchanged,
  ``KanderFormal.step_refuses_out_of_bound,
  ``KanderFormal.step_preserves_conforms,
  ``KanderFormal.initial_conforms,
  ``KanderFormal.SafetyCert.reachable,
  ``KanderFormal.reachable_conforms
]

def roles (pmqa security : Bool) : Val := .set [pmqa, security]

def obligationEvents : List Event := [
  ⟨"create", []⟩,
  ⟨"addBatch", [boolV true, roles true false]⟩,
  ⟨"addBatch", [boolV true, roles false false]⟩,
  ⟨"addBatch", [boolV false, roles false true]⟩,
  ⟨"close", [natV 0, roles true true, roles true true]⟩,
  ⟨"close", [natV 0, roles false false, roles false false]⟩,
  ⟨"close", [natV 1, roles true false, roles true false]⟩,
  ⟨"close", [natV 1, roles false false, roles true false]⟩,
  ⟨"newCycle", []⟩,
  ⟨"reset", []⟩,
  ⟨"rebind", []⟩,
  ⟨"drop", [natV 1, boolV false]⟩,
  ⟨"drop", [natV 1, boolV true]⟩,
  ⟨"dropTakes", [boolV false]⟩,
  ⟨"dropTakes", [boolV true]⟩,
  ⟨"releaseDrop", []⟩,
  ⟨"releaseRecovery", []⟩,
  ⟨"done", [boolV true]⟩,
  ⟨"done", [boolV false]⟩
]

def planEvents : List Event :=
  let t := boolV true
  let x := boolV false
  [ ⟨"create", [natV 1, x, t, t, t, t, t, t]⟩,
    ⟨"create", [natV 2, t, t, t, t, t, t, t]⟩,
    ⟨"create", [natV 1, t, x, t, t, t, t, t]⟩,
    ⟨"create", [natV 1, x, t, t, t, t, x, t]⟩,
    ⟨"create", [natV 1, t, t, t, t, t, t, x]⟩,
    ⟨"create", [natV 1, x, t, t, t, t, t, x]⟩,
    ⟨"extend", [t, x, x, x, x, x, x, x]⟩,
    ⟨"extend", [t, t, x, x, x, x, x, x]⟩,
    ⟨"extend", [x, x, x, x, t, x, x, t]⟩,
    ⟨"extend", [x, x, x, x, x, x, t, x]⟩,
    ⟨"extend", [x, x, x, x, x, x, t, t]⟩,
    ⟨"admit", [t, x, t, t]⟩,
    ⟨"admit", [t, x, t, x]⟩,
    ⟨"append", [x, x, t, t, t, t, t, t, t, t]⟩,
    ⟨"append", [x, t, t, t, t, t, t, t, t, t]⟩,
    ⟨"append", [t, x, t, t, t, t, t, t, t, t]⟩,
    ⟨"append", [t, x, t, t, t, t, t, t, t, x]⟩,
    ⟨"append", [x, x, t, t, t, t, t, t, t, x]⟩,
    ⟨"seal", [t, t, t, t]⟩,
    ⟨"seal", [t, t, t, x]⟩,
    ⟨"rebind", [t, t, t]⟩,
    ⟨"sync", [t, t, t]⟩,
    ⟨"retarget", [natV 0, t, t, t, t]⟩,
    ⟨"retarget", [natV 0, t, t, t, x]⟩,
    ⟨"drop", [natV 1, t, t, x, x, t, t]⟩, ⟨"drop", [natV 1, t, t, t, t, t, t]⟩,
    ⟨"drop", [natV 1, t, t, t, t, x, t]⟩, ⟨"drop", [natV 1, t, t, t, t, t, x]⟩,
    ⟨"release", [t, t, t, t]⟩,
    ⟨"resolve", [t, t, t, t, t]⟩,
    ⟨"resolve", [t, t, t, t, x]⟩,
    ⟨"run", [natV 1]⟩,
    ⟨"advance", [natV 0, t, t, t, t, t, t]⟩,
    ⟨"advance", [natV 0, t, x, t, t, t, t]⟩,
    ⟨"aggregate", [natV 0, t, t, t]⟩,
    ⟨"close", [natV 0, t, t, t, t, t, t, t]⟩,
    ⟨"close", [natV 1, t, t, t, t, t, t, t]⟩,
    ⟨"close", [natV 0, t, x, t, t, t, t, t]⟩ ]

def cardEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let move (c : Nat) (m : Val) : Event := ⟨"move", [enumV c, m]⟩
  [ move 0 x, move 1 x, move 2 x, move 3 x, move 4 x, move 5 t, move 5 x, move 6 t, move 7 x,
    ⟨"rollback", [t, t]⟩, ⟨"rollback", [x, t]⟩, ⟨"rollback", [t, x]⟩,
    ⟨"update", [enumV 0, x]⟩, ⟨"update", [enumV 1, x]⟩, ⟨"update", [enumV 2, x]⟩, ⟨"update", [enumV 2, t]⟩ ]

def ledgerEvents : List Event :=
  let t := boolV true
  let x := boolV false
  [ ⟨"claim", [natV 0, t, x, x, t]⟩, ⟨"claim", [natV 1, t, x, x, t]⟩, ⟨"claim", [natV 0, x, x, x, t]⟩,
    ⟨"claim", [natV 0, t, t, x, t]⟩, ⟨"start", [natV 0, t]⟩, ⟨"start", [natV 2, t]⟩, ⟨"start", [natV 0, x]⟩,
    ⟨"reclaim", [natV 2, t, t]⟩, ⟨"reclaim", [natV 2, x, t]⟩, ⟨"recover", [natV 1, t, t]⟩,
    ⟨"recover", [natV 2, t, t]⟩, ⟨"relocate", [natV 1, enumV 2]⟩, ⟨"relocate", [natV 2, enumV 1]⟩,
    ⟨"relocate", [natV 1, enumV 3]⟩, ⟨"relocate", [natV 0, enumV 0]⟩, ⟨"write", [natV 1]⟩,
    ⟨"confirm", [natV 1, t, x]⟩, ⟨"confirm", [natV 1, t, t]⟩, ⟨"confirm", [natV 2, t, x]⟩,
    ⟨"unresolve", [natV 1, natV 1, t, t]⟩, ⟨"unresolve", [natV 1, natV 0, t, x]⟩,
    ⟨"adopt", [natV 1, t, t]⟩, ⟨"takeover", [natV 1, t, t]⟩, ⟨"takeover", [natV 1, x, x]⟩,
    ⟨"rollback", [natV 1, natV 1, t, t, enumV 0, enumV 0]⟩,
    ⟨"rollback", [natV 2, natV 2, t, x, enumV 2, enumV 2]⟩,
    ⟨"field", [natV 1, t]⟩, ⟨"field", [natV 2, x]⟩, ⟨"restore", [natV 1, t, t]⟩, ⟨"restore", [natV 1, x, t]⟩ ]

def requestEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let n := natV
  let answers : List (List Val) :=
    [ [t, n 1, enumV 2, n 0, t, t, n 1], [t, n 1, enumV 2, n 0, x, t, n 1], [t, n 1, enumV 3, n 0, t, t, n 1],
      [t, n 1, enumV 3, n 0, x, t, n 1], [t, n 1, enumV 4, n 0, t, t, n 1], [t, n 1, enumV 4, n 0, x, t, n 1],
      [t, n 1, enumV 2, n 0, t, x, n 1], [t, n 1, enumV 2, n 0, t, t, n 2], [x, n 1, enumV 2, n 0, t, t, n 1],
      [t, n 2, enumV 2, n 0, t, t, n 1], [t, n 1, enumV 2, n 1, t, t, n 1], [t, n 1, enumV 2, n 2, t, t, n 1],
      [t, n 1, enumV 1, n 0, t, t, n 1], [t, n 1, enumV 5, n 0, t, t, n 1] ]
  [ ⟨"create", [t, t, n 1, x, n 0]⟩, ⟨"create", [t, t, n 1, t, n 1]⟩,
    ⟨"create", [t, t, n 2, t, n 2]⟩, ⟨"create", [t, t, n 1, t, n 0]⟩,
    ⟨"create", [t, t, n 1, x, n 1]⟩, ⟨"create", [x, t, n 1, x, n 0]⟩,
    ⟨"create", [t, x, n 1, x, n 0]⟩, ⟨"create", [t, x, n 2, x, n 0]⟩ ] ++
  answers.map (fun args => ⟨"answerSame", args⟩) ++ answers.map (fun args => ⟨"answer", args⟩) ++
  [ ⟨"supersede", [n 1]⟩, ⟨"supersede", [n 2]⟩, ⟨"supersede", [n 3]⟩ ]

def deliveryEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let n := natV
  [ ⟨"publish", [t, t, x, n 1, n 1, n 1, n 1]⟩, ⟨"publish", [t, t, t, n 1, n 1, n 1, n 1]⟩,
    ⟨"publish", [t, t, x, n 2, n 2, n 1, n 1]⟩, ⟨"publish", [t, t, x, n 1, n 1, n 2, n 2]⟩,
    ⟨"publish", [x, t, x, n 1, n 1, n 1, n 1]⟩, ⟨"publish", [t, x, x, n 1, n 1, n 1, n 1]⟩,
    ⟨"publish", [t, t, x, n 1, n 2, n 1, n 1]⟩, ⟨"publish", [t, t, x, n 1, n 1, n 1, n 2]⟩,
    ⟨"publish", [t, t, x, n 0, n 0, n 1, n 1]⟩, ⟨"publish", [t, t, x, n 1, n 1, n 0, n 0]⟩,
    ⟨"other", [x]⟩, ⟨"other", [t]⟩,
    ⟨"guard", [t, t, n 1, n 1]⟩, ⟨"guard", [t, t, n 2, n 1]⟩, ⟨"guard", [t, t, n 1, n 2]⟩,
    ⟨"guard", [t, t, n 2, n 2]⟩, ⟨"guard", [x, t, n 1, n 1]⟩, ⟨"guard", [t, x, n 1, n 1]⟩ ]

def findingsEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let opn (s : Nat) (st fe co : Val) : Event := ⟨"open", [enumV s, st, fe, co]⟩
  [ opn 0 x x t, opn 0 x t t, opn 0 t t t, opn 1 x x t, opn 1 t t t, opn 2 x x t, opn 2 x t t, opn 2 t t t,
    opn 2 x x x, opn 2 t x t,
    ⟨"close", []⟩,
    ⟨"interpret", [t, t, t]⟩, ⟨"interpret", [t, x, t]⟩, ⟨"interpret", [x, t, t]⟩, ⟨"interpret", [t, t, x]⟩,
    ⟨"mapLegacy", [t, t, t]⟩, ⟨"mapLegacy", [t, x, t]⟩, ⟨"mapLegacy", [x, t, t]⟩, ⟨"mapLegacy", [t, t, x]⟩,
    ⟨"assign", [t, t, t, t, t, t, t]⟩, ⟨"assign", [x, t, t, t, t, t, t]⟩, ⟨"assign", [t, x, t, t, t, t, t]⟩,
    ⟨"assign", [t, t, x, t, t, t, t]⟩, ⟨"assign", [t, t, t, x, t, t, t]⟩, ⟨"assign", [t, t, t, t, x, t, t]⟩,
    ⟨"assign", [t, t, t, t, t, x, t]⟩, ⟨"assign", [t, t, t, t, t, t, x]⟩ ]

def factsWith (n : Nat) (i : Option Nat) : List Val :=
  (List.range n).map fun k => boolV (i != some k)

def dispositionEvents : List Event :=
  let sub (st du rf : Nat) (g se : Bool) (i : Option Nat) : Event :=
    ⟨"submit", [enumV st, enumV du, enumV rf, boolV g, boolV se] ++ factsWith 12 i⟩
  let wd (du rf : Nat) (i : Option Nat) : Event := ⟨"withdraw", [enumV du, enumV rf] ++ factsWith 12 i⟩
  [ ⟨"assign", []⟩, ⟨"close", []⟩,
    sub 0 0 0 true true none, sub 1 0 0 true true none, sub 1 0 0 false true none, sub 2 0 0 false true none,
    sub 3 0 0 false true none, sub 4 0 0 true true none, sub 4 0 0 true false none, sub 5 0 0 true true none,
    sub 5 0 0 false true none, sub 6 0 0 true true none, sub 7 0 0 true true none,
    sub 1 0 1 true true none, sub 1 0 2 true true none, sub 1 1 1 true true none, sub 1 2 1 true true none,
    sub 1 1 0 true true none ] ++
  (List.range 12).map (fun i => sub 1 0 0 true true (some i)) ++
  [ wd 0 0 none, wd 0 1 none, wd 0 2 none, wd 1 1 none, wd 2 1 none ] ++
  (List.range 12).map (fun i => wd 0 0 (some i))

def resolutionTraces : List (List Event) :=
  Machines.ReviewDisposition.resolutionChecks.flatMap fun ev =>
    (Gen.argTuples Machines.ReviewDisposition.reviewDispositionMachine [] ev.args).map fun args =>
      [⟨ev.name, args⟩]

def entries : List Entry := serverReceiptEntries ++ cardManagementEntries ++ boardImportEntries ++ journalRecoveryEntries ++ rosterAssemblyEntries ++ completionEvidenceEntries ++ planEvidenceEntries ++ reviewMechanicalEntries ++ memberDeliveryEntries ++ issueAssessmentEntries ++ issueResultEntries ++ hostRegistryEntries ++ issueImportEntries ++ residualEntries ++ reviewPublicationEntries ++ projectPolicyEntries ++ projectBindingEntries ++ projectRenameEntries ++ integrationClientEntries ++ workerClientRecoveryEntries ++ clientAdoptionEntries ++ clientTransportEntries ++ clientProjectChangeEntries ++ clientLaunchReceiptEntries ++ clientPublicationEntries ++ pruneCompactionGCEntries ++ [
  { machine := Machines.ReviewCycle.machine, source := "KanderFormal/Machines/ReviewCycle.lean"
    vectors := { depth := 2, paramSets := [[]], natDomain := [] }, theorems := Proofs.ReviewCycle.audited },
  { machine := Machines.ReviewConclusion.machine, source := "KanderFormal/Machines/ReviewConclusion.lean"
    vectors := { depth := 1, paramSets := [[]], natDomain := [] }, theorems := Proofs.ReviewConclusion.audited },
  { machine := Machines.ReviewAdvance.reviewAdvanceMachine, source := "KanderFormal/Machines/ReviewAdvance.lean"
    vectors := { depth := 1, paramSets := [[("maxWord", 2)]], natDomain := [0, 1, 2] }
    theorems := [``Proofs.ReviewAdvanceEvidence.wellTyped, ``Proofs.ReviewAdvanceEvidence.reachable_inv,
      ``Proofs.ReviewAdvanceEvidence.advance_target] },
  { machine := Machines.exampleMachine
    source := "KanderFormal/Machines/Example.lean"
    vectors := { depth := 4, paramSets := [[("maxEpoch", 0)], [("maxEpoch", 1)], [("maxEpoch", 2)]],
                 natDomain := [0, 1, 2, 3] }
    theorems := [
      ``KanderFormal.Proofs.Example.wellTyped,
      ``KanderFormal.Proofs.Example.init,
      ``KanderFormal.Proofs.Example.step_inv,
      ``KanderFormal.Proofs.Example.reachable_inv,
      ``KanderFormal.Proofs.Example.reachable_sealed_passed
    ] },
  { machine := Machines.ReviewObligation.reviewObligationMachine
    source := "KanderFormal/Machines/ReviewObligation.lean"
    vectors := { depth := 5, paramSets := [[("maxBatch", 2)]], natDomain := [], events := obligationEvents }
    theorems := [
      ``KanderFormal.Proofs.ReviewObligation.wellTyped,
      ``KanderFormal.Proofs.ReviewObligation.step_enc,
      ``KanderFormal.Proofs.ReviewObligation.debt_safety,
      ``KanderFormal.Proofs.ReviewObligation.evidence_floor,
      ``KanderFormal.Proofs.ReviewObligation.release_once,
      ``KanderFormal.Proofs.ReviewObligation.reachable_inv,
      ``KanderFormal.Proofs.ReviewObligation.counter_dropReleased,
      ``KanderFormal.Proofs.ReviewObligation.counter_releaseDrop,
      ``KanderFormal.Proofs.ReviewObligation.counter_staleClose,
      ``KanderFormal.Proofs.ReviewObligation.witness_members,
      ``KanderFormal.Proofs.ReviewObligation.witness_twoResets,
      ``KanderFormal.Proofs.ReviewObligation.witness_releasedRole,
      ``KanderFormal.Proofs.ReviewObligation.completes_reachable
    ] },
  { machine := Machines.ReviewPlan.reviewPlanMachine
    source := "KanderFormal/Machines/ReviewPlan.lean"
    vectors := { depth := 5, paramSets := [[("maxBatch", 2)]], natDomain := [], events := planEvents }
    theorems := Proofs.ReviewReclaimCycle.audited ++ [
      ``KanderFormal.Proofs.ReviewPlan.wellTyped,
      ``KanderFormal.Proofs.ReviewPlan.integrity_refused,
      ``KanderFormal.Proofs.ReviewPlan.sealed_append,
      ``KanderFormal.Proofs.ReviewPlan.sealed_seal,
      ``KanderFormal.Proofs.ReviewPlan.sealed_admit,
      ``KanderFormal.Proofs.ReviewPlan.create_groupFree_refused,
      ``KanderFormal.Proofs.ReviewPlan.create_seal_groupCovered_refused,
      ``KanderFormal.Proofs.ReviewPlan.seal_groupCovered_refused,
      ``KanderFormal.Proofs.ReviewPlan.append_seal_groupCovered_refused,
      ``KanderFormal.Proofs.ReviewPlan.drop_sealed_groupFree_refused,
      ``KanderFormal.Proofs.ReviewPlan.drop_sealed_noUnplannedRuns_refused,
      ``KanderFormal.Proofs.ReviewPlan.reachable_inv
    ] },
  { machine := Machines.CardLifecycle.cardLifecycleMachine
    source := "KanderFormal/Machines/CardLifecycle.lean"
    vectors := { depth := 5, paramSets := [[("maxDecision", 2)]], natDomain := [], events := cardEvents }
    theorems := [
      ``KanderFormal.Proofs.CardLifecycle.wellTyped,
      ``KanderFormal.Proofs.CardLifecycle.move_accepted_iff,
      ``KanderFormal.Proofs.CardLifecycle.pick_accepted_iff,
      ``KanderFormal.Proofs.CardLifecycle.handed_off_not_done_or_working,
      ``KanderFormal.Proofs.CardLifecycle.rollback_spec,
      ``KanderFormal.Proofs.CardLifecycle.frozen_change,
      ``KanderFormal.Proofs.CardLifecycle.reachable_frozen_change,
      ``KanderFormal.Proofs.CardLifecycle.decisions_only_update,
      ``KanderFormal.Proofs.CardLifecycle.init,
      ``KanderFormal.Proofs.CardLifecycle.step_inv,
      ``KanderFormal.Proofs.CardLifecycle.reachable_inv
    ] },
  { machine := Machines.ExecutionLedger.executionLedgerMachine
    source := "KanderFormal/Machines/ExecutionLedger.lean"
    vectors := { depth := 4, paramSets := [[("maxSeq", 3), ("maxRev", 4)]], natDomain := [], events := ledgerEvents }
    theorems := [
      ``KanderFormal.Proofs.ExecutionLedger.wellTyped,
      ``KanderFormal.Proofs.ExecutionLedger.stale_revision_refused,
      ``KanderFormal.Proofs.ExecutionLedger.unresolve_stale,
      ``KanderFormal.Proofs.ExecutionLedger.stale_fence_refused,
      ``KanderFormal.Proofs.ExecutionLedger.init,
      ``KanderFormal.Proofs.ExecutionLedger.step_inv,
      ``KanderFormal.Proofs.ExecutionLedger.reachable_inv
    ] },
  { machine := Machines.ServerClaim.serverClaimMachine
    source := "KanderFormal/Machines/ServerClaim.lean"
    vectors := { depth := 5, paramSets := [[("maxGen", 3)]], natDomain := [], events := serverEvents }
    theorems := [
      ``KanderFormal.Proofs.ServerClaim.wellTyped,
      ``KanderFormal.Proofs.ServerClaim.holder_unique,
      ``KanderFormal.Proofs.ServerClaim.reachable_valid_held,
      ``KanderFormal.Proofs.ServerClaim.gen_monotone,
      ``KanderFormal.Proofs.ServerClaim.stale_holder_refused,
      ``KanderFormal.Proofs.ServerClaim.stale_terminate_refused,
      ``KanderFormal.Proofs.ServerClaim.stale_takeover_refused,
      ``KanderFormal.Proofs.ServerClaim.renew_lapsed_keeps_gen,
      ``KanderFormal.Proofs.ServerClaim.taken_over_refused,
      ``KanderFormal.Proofs.ServerClaim.startup_spec,
      ``KanderFormal.Proofs.ServerClaim.reachable_not_lapsed,
      ``KanderFormal.Proofs.ServerClaim.standing_iff_write,
      ``KanderFormal.Proofs.ServerClaim.standing_unique,
      ``KanderFormal.Proofs.ServerClaim.init,
      ``KanderFormal.Proofs.ServerClaim.step_inv,
      ``KanderFormal.Proofs.ServerClaim.reachable_inv
    ] },
  { machine := Machines.ServerRequest.serverRequestMachine
    source := "KanderFormal/Machines/ServerRequest.lean"
    vectors := { depth := 4, paramSets := [[("maxGen", 2), ("maxRev", 3)]], natDomain := [], events := requestEvents }
    theorems := [
      ``KanderFormal.Proofs.ServerRequest.wellTyped,
      ``KanderFormal.Proofs.ServerRequest.create_spec,
      ``KanderFormal.Proofs.ServerRequest.create_result,
      ``KanderFormal.Proofs.ServerRequest.create_refused,
      ``KanderFormal.Proofs.ServerRequest.legacy_create_refused,
      ``KanderFormal.Proofs.ServerRequest.flow,
      ``KanderFormal.Proofs.ServerRequest.settled_frozen,
      ``KanderFormal.Proofs.ServerRequest.answer_same_spec,
      ``KanderFormal.Proofs.ServerRequest.answer_same_keeps,
      ``KanderFormal.Proofs.ServerRequest.answer_same_accepted,
      ``KanderFormal.Proofs.ServerRequest.answer_spec,
      ``KanderFormal.Proofs.ServerRequest.answer_result,
      ``KanderFormal.Proofs.ServerRequest.settled_answer,
      ``KanderFormal.Proofs.ServerRequest.answer_exclusive,
      ``KanderFormal.Proofs.ServerRequest.answer_bumps,
      ``KanderFormal.Proofs.ServerRequest.answer_expected,
      ``KanderFormal.Proofs.ServerRequest.answer_accept_proposal,
      ``KanderFormal.Proofs.ServerRequest.answer_holder,
      ``KanderFormal.Proofs.ServerRequest.superseded_unanswerable,
      ``KanderFormal.Proofs.ServerRequest.stale_unanswerable,
      ``KanderFormal.Proofs.ServerRequest.non_holder_unanswerable,
      ``KanderFormal.Proofs.ServerRequest.supersede_spec,
      ``KanderFormal.Proofs.ServerRequest.supersede_result,
      ``KanderFormal.Proofs.ServerRequest.supersede_others,
      ``KanderFormal.Proofs.ServerRequest.supersede_then_unanswerable,
      ``KanderFormal.Proofs.ServerRequest.proposal_immutable,
      ``KanderFormal.Proofs.ServerRequest.init,
      ``KanderFormal.Proofs.ServerRequest.step_inv,
      ``KanderFormal.Proofs.ServerRequest.reachable_inv,
      ``KanderFormal.Proofs.ServerRequest.reachable_revision,
      ``KanderFormal.Proofs.ServerRequest.reachable_answered,
      ``KanderFormal.Proofs.ServerRequest.reachable_ordinary
    ] },
  { machine := Machines.ServerDelivery.serverDeliveryMachine
    source := "KanderFormal/Machines/ServerDelivery.lean"
    vectors := { depth := 5, paramSets := [[("maxGen", 2), ("maxRev", 2)]], natDomain := [], events := deliveryEvents }
    theorems := [
      ``KanderFormal.Proofs.ServerDelivery.wellTyped,
      ``KanderFormal.Proofs.ServerDelivery.publish_spec,
      ``KanderFormal.Proofs.ServerDelivery.publish_result,
      ``KanderFormal.Proofs.ServerDelivery.publish_refused,
      ``KanderFormal.Proofs.ServerDelivery.publish_purpose,
      ``KanderFormal.Proofs.ServerDelivery.keeps_query,
      ``KanderFormal.Proofs.ServerDelivery.publish_replaces_keeps,
      ``KanderFormal.Proofs.ServerDelivery.publish_first_keeps_nothing,
      ``KanderFormal.Proofs.ServerDelivery.publish_latest,
      ``KanderFormal.Proofs.ServerDelivery.other_spec,
      ``KanderFormal.Proofs.ServerDelivery.hasDelivery_query,
      ``KanderFormal.Proofs.ServerDelivery.publish_delivery_sets_everDelivered,
      ``KanderFormal.Proofs.ServerDelivery.baseline_never_clears_delivery,
      ``KanderFormal.Proofs.ServerDelivery.guard_spec,
      ``KanderFormal.Proofs.ServerDelivery.guard_keeps,
      ``KanderFormal.Proofs.ServerDelivery.guard_refused,
      ``KanderFormal.Proofs.ServerDelivery.guard_after_publish,
      ``KanderFormal.Proofs.ServerDelivery.baseline_never_guards,
      ``KanderFormal.Proofs.ServerDelivery.init,
      ``KanderFormal.Proofs.ServerDelivery.step_inv,
      ``KanderFormal.Proofs.ServerDelivery.reachable_inv,
      ``KanderFormal.Proofs.ServerDelivery.reachable_bound,
      ``KanderFormal.Proofs.ServerDelivery.reachable_latest_record,
      ``KanderFormal.Proofs.ServerDelivery.reachable_delivery_has_everDelivered
    ] },
  { machine := Machines.ReviewRun.reviewRunMachine
    source := "KanderFormal/Machines/ReviewRun.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [], events := runEvents }
    theorems := reviewRunTheorems },
  { machine := Machines.ReviewFindings.reviewFindingsMachine
    source := "KanderFormal/Machines/ReviewFindings.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [], events := findingsEvents }
    theorems := [
      ``KanderFormal.Proofs.ReviewFindings.wellTyped,
      ``KanderFormal.Proofs.ReviewFindings.open_spec,
      ``KanderFormal.Proofs.ReviewFindings.open_refused_unconsumable,
      ``KanderFormal.Proofs.ReviewFindings.open_once,
      ``KanderFormal.Proofs.ReviewFindings.unopened_refused,
      ``KanderFormal.Proofs.ReviewFindings.interpret_refused_schema,
      ``KanderFormal.Proofs.ReviewFindings.mapLegacy_refused_schema,
      ``KanderFormal.Proofs.ReviewFindings.mapLegacy_refused_fenced,
      ``KanderFormal.Proofs.ReviewFindings.interpret_refused_structured,
      ``KanderFormal.Proofs.ReviewFindings.reachable_structured_no_source,
      ``KanderFormal.Proofs.ReviewFindings.reachable_one_source,
      ``KanderFormal.Proofs.ReviewFindings.interpret_spec,
      ``KanderFormal.Proofs.ReviewFindings.mapLegacy_spec,
      ``KanderFormal.Proofs.ReviewFindings.interpret_replay,
      ``KanderFormal.Proofs.ReviewFindings.interpret_conflict,
      ``KanderFormal.Proofs.ReviewFindings.mapLegacy_replay,
      ``KanderFormal.Proofs.ReviewFindings.mapLegacy_conflict,
      ``KanderFormal.Proofs.ReviewFindings.assign_replay,
      ``KanderFormal.Proofs.ReviewFindings.assign_conflict,
      ``KanderFormal.Proofs.ReviewFindings.written_frozen,
      ``KanderFormal.Proofs.ReviewFindings.assign_refused_unavailable,
      ``KanderFormal.Proofs.ReviewFindings.assign_refused_pending,
      ``KanderFormal.Proofs.ReviewFindings.reachable_pending_unassigned,
      ``KanderFormal.Proofs.ReviewFindings.assign_spec,
      ``KanderFormal.Proofs.ReviewFindings.assign_refused_coverage,
      ``KanderFormal.Proofs.ReviewFindings.assign_refused_foreign,
      ``KanderFormal.Proofs.ReviewFindings.assign_refused_excluded,
      ``KanderFormal.Proofs.ReviewFindings.closed_writes_refused,
      ``KanderFormal.Proofs.ReviewFindings.interpret_closed,
      ``KanderFormal.Proofs.ReviewFindings.init,
      ``KanderFormal.Proofs.ReviewFindings.step_inv,
      ``KanderFormal.Proofs.ReviewFindings.reachable_inv
    ] },
  { machine := Machines.ReviewDisposition.reviewDispositionMachine
    source := "KanderFormal/Machines/ReviewDisposition.lean"
    vectors := { depth := 4, paramSets := [[]], natDomain := [], events := dispositionEvents,
                 traces := resolutionTraces }
    theorems := Proofs.ReviewDisposition.resolutionTheorems ++ Proofs.ReviewCopyProgress.audited ++ Proofs.ReviewAdvanceRounds.audited ++ Proofs.ReviewBatchDispositions.audited ++ [
      ``KanderFormal.Proofs.ReviewDisposition.wellTyped,
      ``KanderFormal.Proofs.ReviewDisposition.reachable_chain_assigned,
      ``KanderFormal.Proofs.ReviewDisposition.assign_once,
      ``KanderFormal.Proofs.ReviewDisposition.submit_spec,
      ``KanderFormal.Proofs.ReviewDisposition.submit_refused_unassigned,
      ``KanderFormal.Proofs.ReviewDisposition.submit_refused_gate_deferred,
      ``KanderFormal.Proofs.ReviewDisposition.submit_refused_nongate,
      ``KanderFormal.Proofs.ReviewDisposition.submit_refused_waiver_role,
      ``KanderFormal.Proofs.ReviewDisposition.submit_refused_other_status,
      ``KanderFormal.Proofs.ReviewDisposition.submit_refuses_withdrawn,
      ``KanderFormal.Proofs.ReviewDisposition.withdraw_spec,
      ``KanderFormal.Proofs.ReviewDisposition.withdraw_refused_not_excluded,
      ``KanderFormal.Proofs.ReviewDisposition.withdraw_refused_unnamed,
      ``KanderFormal.Proofs.ReviewDisposition.withdraw_refused_unassigned,
      ``KanderFormal.Proofs.ReviewDisposition.submit_refused_no_findings,
      ``KanderFormal.Proofs.ReviewDisposition.withdraw_refused_no_findings,
      ``KanderFormal.Proofs.ReviewDisposition.submit_chain_spec,
      ``KanderFormal.Proofs.ReviewDisposition.submit_stale_predecessor,
      ``KanderFormal.Proofs.ReviewDisposition.submit_replay,
      ``KanderFormal.Proofs.ReviewDisposition.submit_conflict,
      ``KanderFormal.Proofs.ReviewDisposition.withdraw_conflict,
      ``KanderFormal.Proofs.ReviewDisposition.submit_same_needs_chain,
      ``KanderFormal.Proofs.ReviewDisposition.withdraw_chain_spec,
      ``KanderFormal.Proofs.ReviewDisposition.closed_refused,
      ``KanderFormal.Proofs.ReviewDisposition.written_frozen,
      ``KanderFormal.Proofs.ReviewDisposition.init,
      ``KanderFormal.Proofs.ReviewDisposition.step_inv,
      ``KanderFormal.Proofs.ReviewDisposition.reachable_inv
    ] },
  { machine := Machines.ServerIntegration.serverIntegrationMachine
    source := "KanderFormal/Machines/ServerIntegration.lean"
    vectors := { depth := 4, paramSets := [[("maxGen", 2), ("maxRev", 4), ("maxAuth", 2)]], natDomain := [], events := integrationEvents }
    theorems := serverIntegrationTheorems },
  { machine := Machines.StartOrder.startOrderMachine
    source := "KanderFormal/Machines/StartOrder.lean"
    vectors := { depth := 4, paramSets := [[("maxGen", 2)]], natDomain := [], events := startOrderEvents }
    theorems := startOrderTheorems },
  { machine := Machines.HandoffContract.handoffContractMachine
    source := "KanderFormal/Machines/HandoffContract.lean"
    vectors := { depth := 4, paramSets := [[("maxGen", 2)]], natDomain := [], events := handoffContractEvents }
    theorems := handoffContractTheorems }
]

end KanderFormal.Registry
