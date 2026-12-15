import KanderFormal.Proofs.ReviewPlan
import KanderFormal.Proofs.ReviewedDelivery
import KanderFormal.Proofs.JointReviewUploadTypes

namespace KanderFormal.Proofs.DynamicRosterStrayClosure

open KanderFormal KanderFormal.Machines.ReviewPlan
open KanderFormal.Proofs.WorkflowProgress
open KanderFormal.Proofs.ReviewPlan (create_post addMembers_post append_post seal_post drop_post)

structure PlanBatchShape where
  batchID : Nat
  members : List Nat
  requirements : List (ReviewCycle.Role × String)
  deriving DecidableEq

structure RunRec where
  runID : String
  batch : PlanBatchShape
  role : ReviewCycle.Role
  cycle : String
  finalized : Bool
  successful : Bool
  published : Bool
  deriving DecidableEq

structure CardMeta where
  inGroup : Bool
  active : Bool
  plan : Option Nat
  runs : List RunRec
  deriving DecidableEq

structure PlanMeta where
  inGroup : Bool
  sealed : Bool
  members : List Nat
  batches : List Nat
  kparams : Params
  kstate : State

structure GroupStrayState where
  cards : Nat → CardMeta
  plans : Nat → Option PlanMeta
  nextPlan : Nat

def cardInGroupActive (s : GroupStrayState) (tid : Nat) : Prop :=
  (s.cards tid).inGroup = true ∧ (s.cards tid).active = true

def planActive (s : GroupStrayState) (pid : Nat) (p : PlanMeta) : Prop :=
  p.inGroup = true ∧ ∃ tid ∈ p.members, cardInGroupActive s tid ∧ (s.cards tid).plan = some pid

def groupFreeFor (s : GroupStrayState) (selfPid : Nat) : Prop :=
  ∀ pid p, pid ≠ selfPid → s.plans pid = some p → p.sealed = false → ¬ planActive s pid p

def unplannedSibling (s : GroupStrayState) (members : List Nat) (tid : Nat) : Prop :=
  cardInGroupActive s tid ∧ (s.cards tid).plan = none ∧ tid ∉ members

def groupCoveredFor (s : GroupStrayState) (members : List Nat) : Prop :=
  ∀ tid, ¬ unplannedSibling s members tid

def strayCoexistence (s : GroupStrayState) : Prop :=
  ∃ pid p, s.plans pid = some p ∧ p.sealed = false ∧ planActive s pid p ∧
    ∃ tid, cardInGroupActive s tid ∧ (s.cards tid).plan = none ∧ (s.cards tid).runs ≠ []

def noParallelUnsealed (s : GroupStrayState) : Prop :=
  ∀ pid1 p1 pid2 p2,
    s.plans pid1 = some p1 → s.plans pid2 = some p2 →
    p1.sealed = false → p2.sealed = false →
    planActive s pid1 p1 → planActive s pid2 p2 →
    pid1 = pid2

structure StrayInv (s : GroupStrayState) : Prop where
  wfPlanId : ∀ pid p, s.plans pid = some p → pid < s.nextPlan
  wfMemberPtr : ∀ pid p tid, s.plans pid = some p → tid ∈ p.members →
    (s.cards tid).plan = some pid ∧ (s.cards tid).inGroup = p.inGroup
  wfPtrPlan : ∀ tid pid, (s.cards tid).plan = some pid →
    ∃ p, s.plans pid = some p ∧ tid ∈ p.members
  wfKernel : ∀ pid p, s.plans pid = some p →
    lookup "planned" p.kstate = some (boolV true) ∧
    lookup "sealed" p.kstate = some (boolV p.sealed)
  noParallel : noParallelUnsealed s
  noStray : ¬ strayCoexistence s

def putCard (cards : Nat → CardMeta) (tid : Nat) (c : CardMeta) : Nat → CardMeta :=
  fun x => if x = tid then c else cards x

def putPlan (plans : Nat → Option PlanMeta) (pid : Nat) (p : PlanMeta) : Nat → Option PlanMeta :=
  fun x => if x = pid then some p else plans x

def setCardsPlan (cards : Nat → CardMeta) (members : List Nat) (pid : Nat) : Nat → CardMeta :=
  fun x => if x ∈ members then { cards x with plan := some pid } else cards x

def appendRun (cards : Nat → CardMeta) (members : List Nat) (rec : RunRec) : Nat → CardMeta :=
  fun x => if x ∈ members then { cards x with runs := rec :: (cards x).runs } else cards x

def finalizeCardRuns (cards : Nat → CardMeta) (runID : String) (ok : Bool) : Nat → CardMeta :=
  fun x => { cards x with runs := (cards x).runs.map fun r =>
    if r.runID == runID && !r.finalized then { r with finalized := true, successful := ok } else r }

def publishCardRuns (cards : Nat → CardMeta) (runID : String) : Nat → CardMeta :=
  fun x => { cards x with runs := (cards x).runs.map fun r =>
    if r.runID == runID && r.finalized then { r with published := true } else r }

def cleanInit (initInGroup initActive : Nat → Bool) : GroupStrayState :=
  { cards := fun tid => ⟨initInGroup tid, initActive tid, none, []⟩
    plans := fun _ => none
    nextPlan := 0 }

theorem cleanInit_satisfies_strayInv (initInGroup initActive : Nat → Bool) :
    StrayInv (cleanInit initInGroup initActive) where
  wfPlanId := fun _ _ h => by cases h
  wfMemberPtr := fun _ _ _ h => by cases h
  wfPtrPlan := fun _ _ h => by cases h
  wfKernel := fun _ _ h => by cases h
  noParallel := fun _ _ _ _ h => by cases h
  noStray := fun ⟨_, _, h, _⟩ => by cases h

inductive GroupPlanStrayStep : GroupStrayState → GroupStrayState → Prop
  | prepareOffPlanRun (runMembers : List Nat) (rec : RunRec)
      (hUnfin : rec.finalized = false) (hUnpub : rec.published = false)
      (hReqRole : (rec.role, "required") ∈ rec.batch.requirements)
      (hUnplanned : ∀ tid ∈ runMembers, (s.cards tid).plan = none)
      (hGroupFree : (∃ tid ∈ runMembers, (s.cards tid).inGroup = true) → groupFreeFor s s.nextPlan) :
      GroupPlanStrayStep s { s with cards := appendRun s.cards runMembers rec }
  | preparePlannedRun (pid : Nat) (p : PlanMeta) (runMembers : List Nat) (rec : RunRec)
      (hUnfin : rec.finalized = false) (hUnpub : rec.published = false)
      (hPlan : s.plans pid = some p)
      (hMem : ∀ tid ∈ runMembers, tid ∈ p.members) :
      GroupPlanStrayStep s { s with cards := appendRun s.cards runMembers rec }
  | finalizeReviewRun (tid : Nat) (rec : RunRec) (ok : Bool)
      (hMem : rec ∈ (s.cards tid).runs) (hUnfin : rec.finalized = false) :
      GroupPlanStrayStep s { s with cards := finalizeCardRuns s.cards rec.runID ok }
  | publishReviewRun (tid : Nat) (rec : RunRec)
      (hMem : rec ∈ (s.cards tid).runs) (hFin : rec.finalized = true) (hUnpub : rec.published = false) :
      GroupPlanStrayStep s { s with cards := publishCardRuns s.cards rec.runID }
  | createReviewPlan (members batches : List Nat) (sealFlag groupFree groupCovered noUnplannedRuns : Bool)
      (kparams : Params) (kstate' : State)
      (hGroupMembers : ∀ tid ∈ members, (s.cards tid).inGroup = true)
      (hMembersFree : ∀ tid ∈ members, (s.cards tid).plan = none)
      (hFreeFact : groupFree = true ↔ groupFreeFor s s.nextPlan)
      (hCovFact : groupCovered = true ↔ groupCoveredFor s members)
      (hNoUnpFact : noUnplannedRuns = true ↔
        (∀ tid ∈ members, ∀ r ∈ (s.cards tid).runs, r.batch.batchID ∈ batches) ∧
        (∀ tid, unplannedSibling s members tid → (s.cards tid).runs = []))
      (hKernel : step ReviewPlan.M kparams (initial ReviewPlan.M kparams)
        ⟨"create", [natV batches.length, boolV sealFlag, boolV true, boolV true,
          boolV noUnplannedRuns, boolV true, boolV groupFree, boolV groupCovered]⟩ =
        some kstate') :
      GroupPlanStrayStep s
        { cards := setCardsPlan s.cards members s.nextPlan
          plans := putPlan s.plans s.nextPlan ⟨true, sealFlag, members, batches, kparams, kstate'⟩
          nextPlan := s.nextPlan + 1 }
  | extendAddMembers (pid : Nat) (p : PlanMeta) (added : List Nat) (kstate' : State)
      (groupFree noUnplannedRuns : Bool)
      (hPlan : s.plans pid = some p)
      (hInGroup : p.inGroup = true)
      (hAddedValid : ∀ tid ∈ added,
        cardInGroupActive s tid ∧ (s.cards tid).plan = none ∧ (s.cards tid).runs = [])
      (hFreeFact : groupFree = true ↔ groupFreeFor s pid)
      (hRemFact : noUnplannedRuns = true ↔
        ∀ tid, unplannedSibling s (p.members ++ added) tid → (s.cards tid).runs = [])
      (hKernel : step ReviewPlan.M p.kparams p.kstate
        ⟨"addMembers", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV true,
          boolV groupFree, boolV noUnplannedRuns]⟩ =
        some kstate') :
      GroupPlanStrayStep s
        { s with
          cards := setCardsPlan s.cards added pid
          plans := putPlan s.plans pid { p with members := p.members ++ added, kstate := kstate' } }
  | extendAppend (pid : Nat) (p : PlanMeta) (bid : Nat) (sealFlag owed groupCovered : Bool) (kstate' : State)
      (hPlan : s.plans pid = some p)
      (hCovFact : groupCovered = true ↔ groupCoveredFor s p.members)
      (hKernel : step ReviewPlan.M p.kparams p.kstate
        ⟨"append", [boolV sealFlag, boolV owed, boolV true, boolV true, boolV true, boolV true,
          boolV true, boolV true, boolV true, boolV groupCovered]⟩ =
        some kstate') :
      GroupPlanStrayStep s
        { s with
          plans := putPlan s.plans pid
            { p with sealed := p.sealed || sealFlag, batches := p.batches ++ [bid], kstate := kstate' } }
  | extendSeal (pid : Nat) (p : PlanMeta) (groupCovered : Bool) (kstate' : State)
      (hPlan : s.plans pid = some p)
      (hCovFact : groupCovered = true ↔ groupCoveredFor s p.members)
      (hKernel : step ReviewPlan.M p.kparams p.kstate
        ⟨"seal", [boolV true, boolV true, boolV true, boolV groupCovered]⟩ =
        some kstate') :
      GroupPlanStrayStep s
        { s with plans := putPlan s.plans pid { p with sealed := true, kstate := kstate' } }
  | dropBatches (pid : Nat) (p : PlanMeta) (n : Nat) (wr rr groupFree noUnplannedRuns : Bool) (kstate' : State)
      (hPlan : s.plans pid = some p)
      (hFreeFact : groupFree = true ↔ groupFreeFor s pid)
      (hNoUnpFact : noUnplannedRuns = true ↔
        ∀ tid, unplannedSibling s p.members tid → (s.cards tid).runs = [])
      (hKernel : step ReviewPlan.M p.kparams p.kstate
        ⟨"drop", [natV n, boolV true, boolV true, boolV wr, boolV rr,
          boolV groupFree, boolV noUnplannedRuns]⟩ =
        some kstate') :
      GroupPlanStrayStep s
        { s with
          plans := putPlan s.plans pid
            { p with sealed := false, batches := p.batches.take (p.batches.length - n), kstate := kstate' } }
  | removeCoordinatorMember (tid : Nat)
      (hInGroup : (s.cards tid).inGroup = true)
      (hNoPlan : (s.cards tid).plan = none)
      (hNoRuns : (s.cards tid).runs = []) :
      GroupPlanStrayStep s { s with cards := putCard s.cards tid { s.cards tid with inGroup := false } }
  | addCardToGroup (tid : Nat)
      (hFresh : (s.cards tid).inGroup = false)
      (hNoPlan : (s.cards tid).plan = none)
      (hNoRuns : (s.cards tid).runs = []) :
      GroupPlanStrayStep s
        { s with cards := putCard s.cards tid { s.cards tid with inGroup := true, active := true } }
  | regroupCard (tid : Nat) (nextInGroup : Bool)
      (hNoPlan : (s.cards tid).plan = none)
      (hNoRuns : (s.cards tid).runs = []) :
      GroupPlanStrayStep s
        { s with cards := putCard s.cards tid { s.cards tid with inGroup := nextInGroup } }
  | terminalExit (tid : Nat) :
      GroupPlanStrayStep s
        { s with cards := putCard s.cards tid { s.cards tid with active := false } }

private theorem planActive_appendRun (s : GroupStrayState) (runMembers : List Nat) (rec : RunRec)
    (pid : Nat) (p : PlanMeta) :
    planActive { s with cards := appendRun s.cards runMembers rec } pid p ↔ planActive s pid p := by
  unfold planActive cardInGroupActive
  constructor
  · rintro ⟨hG, tid, hMem, ⟨hIG, hAct⟩, hPtr⟩
    by_cases hm : tid ∈ runMembers <;> simp [appendRun, hm] at hIG hAct hPtr <;> exact ⟨hG, tid, hMem, ⟨hIG, hAct⟩, hPtr⟩
  · rintro ⟨hG, tid, hMem, ⟨hIG, hAct⟩, hPtr⟩
    refine ⟨hG, tid, hMem, ?_, ?_⟩ <;> by_cases hm : tid ∈ runMembers <;> simp [appendRun, hm, hIG, hAct, hPtr]

private theorem appendRun_preserves_inv (hInv : StrayInv s) (runMembers : List Nat) (rec : RunRec)
    (hOnNew : ∀ pid p tid, s.plans pid = some p → p.sealed = false → planActive s pid p →
      tid ∈ runMembers → (s.cards tid).inGroup = true → (s.cards tid).plan = none → False) :
    StrayInv { s with cards := appendRun s.cards runMembers rec } := by
  have hSameActive := planActive_appendRun s runMembers rec
  refine ⟨hInv.wfPlanId, fun pid p tid hp hm => ?_, fun tid pid hPtr => ?_, hInv.wfKernel,
    fun pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2 =>
      hInv.noParallel pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ((hSameActive _ _).mp ha1) ((hSameActive _ _).mp ha2), ?_⟩
  · obtain ⟨hPtr, hIG⟩ := hInv.wfMemberPtr pid p tid hp hm
    by_cases hr : tid ∈ runMembers <;> simp [appendRun, hr, hPtr, hIG]
  · by_cases hr : tid ∈ runMembers <;> simp [appendRun, hr] at hPtr <;> exact hInv.wfPtrPlan tid pid hPtr
  · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
    have hActS := (hSameActive pid p).mp hAct
    by_cases hr : tid ∈ runMembers
    · simp [appendRun, hr] at hIG hNoPlan
      exact hOnNew pid p tid hp hUnsealed hActS hr hIG hNoPlan
    · simp [appendRun, hr] at hIG hActT hNoPlan hRunsNe
      exact hInv.noStray ⟨pid, p, hp, hUnsealed, hActS, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩

private theorem mapRuns_preserves_inv (hInv : StrayInv s) (f : RunRec → RunRec) :
    StrayInv { s with cards := fun x => { s.cards x with runs := (s.cards x).runs.map f } } := by
  have hSame : ∀ pid p, planActive { s with cards := fun x => { s.cards x with runs := (s.cards x).runs.map f } } pid p ↔ planActive s pid p :=
    fun _ _ => by simp [planActive, cardInGroupActive]
  refine ⟨hInv.wfPlanId, hInv.wfMemberPtr, hInv.wfPtrPlan, hInv.wfKernel,
    fun pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2 =>
      hInv.noParallel pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ((hSame _ _).mp ha1) ((hSame _ _).mp ha2), ?_⟩
  rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
  exact hInv.noStray ⟨pid, p, hp, hUnsealed, (hSame pid p).mp hAct, tid, ⟨hIG, hActT⟩, hNoPlan, fun hE => hRunsNe (by simp [hE])⟩

private theorem putPlan_preserves_wf (hInv : StrayInv s) {pid0 : Nat} {p0 : PlanMeta} (pNew : PlanMeta)
    (hPlan0 : s.plans pid0 = some p0) (hSameMem : pNew.members = p0.members) (hSameIG : pNew.inGroup = p0.inGroup)
    (hKNew : lookup "planned" pNew.kstate = some (boolV true) ∧ lookup "sealed" pNew.kstate = some (boolV pNew.sealed)) :
    (∀ pid p, putPlan s.plans pid0 pNew pid = some p → pid < s.nextPlan) ∧
    (∀ pid p tid, putPlan s.plans pid0 pNew pid = some p → tid ∈ p.members →
      (s.cards tid).plan = some pid ∧ (s.cards tid).inGroup = p.inGroup) ∧
    (∀ tid pid, (s.cards tid).plan = some pid → ∃ p, putPlan s.plans pid0 pNew pid = some p ∧ tid ∈ p.members) ∧
    (∀ pid p, putPlan s.plans pid0 pNew pid = some p →
      lookup "planned" p.kstate = some (boolV true) ∧ lookup "sealed" p.kstate = some (boolV p.sealed)) := by
  refine ⟨fun pid p hp => ?_, fun pid p tid hp hm => ?_, fun tid pid hPtr => ?_, fun pid p hp => ?_⟩
  · by_cases hEq : pid = pid0
    · rw [hEq]; exact hInv.wfPlanId pid0 p0 hPlan0
    · simp [putPlan, hEq] at hp; exact hInv.wfPlanId pid p hp
  · by_cases hEq : pid = pid0
    · rw [hEq] at hp ⊢; simp [putPlan] at hp; subst hp
      simpa [hSameIG] using hInv.wfMemberPtr pid0 p0 tid hPlan0 (hSameMem ▸ hm)
    · simp [putPlan, hEq] at hp; exact hInv.wfMemberPtr pid p tid hp hm
  · obtain ⟨p, hp, hm⟩ := hInv.wfPtrPlan tid pid hPtr
    by_cases hEq : pid = pid0
    · rw [hEq] at hp ⊢; rw [hPlan0] at hp; cases hp; exact ⟨pNew, by simp [putPlan], hSameMem ▸ hm⟩
    · exact ⟨p, by simp [putPlan, hEq, hp], hm⟩
  · by_cases hEq : pid = pid0
    · rw [hEq] at hp; simp [putPlan] at hp; subst hp; exact hKNew
    · simp [putPlan, hEq] at hp; exact hInv.wfKernel pid p hp

private theorem putCard_unplanned_preserves_inv (hInv : StrayInv s) {tid0 : Nat} (cNew : CardMeta)
    (hNoPlan0 : (s.cards tid0).plan = none) (hNewPlan : cNew.plan = none) (hNewRuns : cNew.runs = []) :
    StrayInv { s with cards := putCard s.cards tid0 cNew } := by
  have hActiveSub : ∀ pid p, planActive { s with cards := putCard s.cards tid0 cNew } pid p → planActive s pid p := by
    intro pid p ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
    have hNe : tid ≠ tid0 := fun h => by subst h; simp [putCard, hNewPlan] at hTPtr
    simp [putCard, hNe] at hTIG hTAct hTPtr; exact ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
  refine ⟨hInv.wfPlanId, fun pid p tid hp hm => ?_, fun tid pid hPtr => ?_, hInv.wfKernel,
    fun pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2 =>
      hInv.noParallel pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 (hActiveSub _ _ ha1) (hActiveSub _ _ ha2), ?_⟩
  · obtain ⟨hPtr, hIG⟩ := hInv.wfMemberPtr pid p tid hp hm
    have hNe : tid ≠ tid0 := fun h => by subst h; rw [hNoPlan0] at hPtr; cases hPtr
    simp [putCard, hNe, hPtr, hIG]
  · have hNe : tid ≠ tid0 := fun h => by subst h; simp [putCard, hNewPlan] at hPtr
    simp [putCard, hNe] at hPtr; exact hInv.wfPtrPlan tid pid hPtr
  · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
    by_cases hEq : tid = tid0
    · subst hEq; simp [putCard, hNewRuns] at hRunsNe
    · simp [putCard, hEq] at hIG hActT hNoPlan hRunsNe
      exact hInv.noStray ⟨pid, p, hp, hUnsealed, hActiveSub pid p hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩

private theorem noParallel_of_groupFree {s t : GroupStrayState} {pid0 : Nat} {pNew : PlanMeta}
    (hPlans : t.plans = putPlan s.plans pid0 pNew)
    (hFree : groupFreeFor s pid0)
    (hOldAct : ∀ pid p, pid ≠ pid0 → s.plans pid = some p → planActive t pid p → planActive s pid p) :
    noParallelUnsealed t := by
  intro pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
  rw [hPlans] at hp1 hp2
  by_cases h1 : pid1 = pid0
  · by_cases h2 : pid2 = pid0
    · exact h1.trans h2.symm
    · simp [putPlan, h2] at hp2; exact False.elim (hFree pid2 p2 h2 hp2 hs2 (hOldAct pid2 p2 h2 hp2 ha2))
  · simp [putPlan, h1] at hp1; exact False.elim (hFree pid1 p1 h1 hp1 hs1 (hOldAct pid1 p1 h1 hp1 ha1))

theorem groupPlanStrayStep_preserves_inv {s t : GroupStrayState}
    (hInv : StrayInv s) (hStep : GroupPlanStrayStep s t) : StrayInv t := by
  cases hStep with
  | prepareOffPlanRun runMembers rec _ _ _ _ hGroupFree =>
    exact appendRun_preserves_inv hInv runMembers rec fun pid p tid hp hUnsealed hActS hr hIG _ =>
      hGroupFree ⟨tid, hr, hIG⟩ pid p (Nat.ne_of_lt (hInv.wfPlanId pid p hp)) hp hUnsealed hActS
  | preparePlannedRun pid0 p0 runMembers rec _ _ hPlan0 hMem0 =>
    exact appendRun_preserves_inv hInv runMembers rec fun _ _ tid _ _ _ hr _ hNoPlan => by
      have := (hInv.wfMemberPtr pid0 p0 tid hPlan0 (hMem0 tid hr)).1; rw [hNoPlan] at this; cases this
  | finalizeReviewRun _ rec ok _ _ => exact mapRuns_preserves_inv hInv _
  | publishReviewRun _ rec _ _ _ => exact mapRuns_preserves_inv hInv _
  | createReviewPlan members batches sealFlag groupFree groupCovered noUnplannedRuns kparams kstate'
      hGroupMembers hMembersFree hFreeFact hCovFact hNoUnpFact hKernel =>
    obtain ⟨hKPl, hKSe, hNoUnpTrue, hGFreeTrue, _⟩ := create_post hKernel
    have hFreeS : groupFreeFor s s.nextPlan := hFreeFact.mp hGFreeTrue
    have hNoUnpS := hNoUnpFact.mp hNoUnpTrue
    let pNew : PlanMeta := ⟨true, sealFlag, members, batches, kparams, kstate'⟩
    let tState : GroupStrayState :=
      { cards := setCardsPlan s.cards members s.nextPlan
        plans := putPlan s.plans s.nextPlan pNew
        nextPlan := s.nextPlan + 1 }
    have hOldAct : ∀ pid p, pid ≠ s.nextPlan → s.plans pid = some p → planActive tState pid p → planActive s pid p := by
      intro pid p _ hP ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
      have hOldPtr := (hInv.wfMemberPtr pid p tid hP hMem).1
      have hNotIn : tid ∉ members := fun hm => by have := hMembersFree tid hm; rw [hOldPtr] at this; cases this
      simp [tState, setCardsPlan, hNotIn] at hTIG hTAct hTPtr
      exact ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
    refine ⟨?_, ?_, ?_, ?_, noParallel_of_groupFree rfl hFreeS hOldAct, ?_⟩
    · intro pid p hp; by_cases hEq : pid = s.nextPlan
      · simp [hEq]
      · simp [putPlan, hEq] at hp; have := hInv.wfPlanId pid p hp; simp; omega
    · intro pid p tid hp hm; by_cases hEq : pid = s.nextPlan
      · subst hEq; simp [putPlan] at hp; subst hp; simp [setCardsPlan, hm, hGroupMembers tid hm]
      · simp [putPlan, hEq] at hp
        obtain ⟨hOldPtr, hOldIG⟩ := hInv.wfMemberPtr pid p tid hp hm
        have hNotIn : tid ∉ members := fun h => by have := hMembersFree tid h; rw [hOldPtr] at this; cases this
        simp [setCardsPlan, hNotIn, hOldPtr, hOldIG]
    · intro tid pid hPtr; by_cases hm : tid ∈ members
      · simp [setCardsPlan, hm] at hPtr; subst hPtr; exact ⟨pNew, by simp [putPlan, pNew], hm⟩
      · simp [setCardsPlan, hm] at hPtr
        obtain ⟨p, hp, hMem⟩ := hInv.wfPtrPlan tid pid hPtr
        exact ⟨p, by simp [putPlan, Nat.ne_of_lt (hInv.wfPlanId pid p hp), hp], hMem⟩
    · intro pid p hp; by_cases hEq : pid = s.nextPlan
      · subst hEq; simp [putPlan] at hp; subst hp; exact ⟨hKPl, hKSe⟩
      · simp [putPlan, hEq] at hp; exact hInv.wfKernel pid p hp
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
      by_cases hEq : pid = s.nextPlan
      · subst hEq
        have hNotIn : tid ∉ members := fun hm => by simp [setCardsPlan, hm] at hNoPlan
        simp [setCardsPlan, hNotIn] at hIG hActT hNoPlan hRunsNe
        exact hRunsNe (hNoUnpS.2 tid ⟨⟨hIG, hActT⟩, hNoPlan, hNotIn⟩)
      · simp [putPlan, hEq] at hp; exact hFreeS pid p hEq hp hUnsealed (hOldAct pid p hEq hp hAct)
  | extendAddMembers pid0 p0 added kstate' free clear hPlan0 hInGroup0 hAddedValid hFreeFact hRemFact hKernel =>
    obtain ⟨-, -, -, -, -, -, hf, hc⟩ := ReviewPlan.addMembers_facts hKernel
    have hGroupFree0 := hFreeFact.mp (by simpa [boolV] using hf)
    have hRemNoStray := hRemFact.mp (by simpa [boolV] using hc)
    obtain ⟨hKPl0, hKSe0⟩ := hInv.wfKernel pid0 p0 hPlan0
    obtain ⟨_, hKId⟩ := addMembers_post hKPl0 hKSe0 hKernel; subst hKId
    let pNew : PlanMeta := { p0 with members := p0.members ++ added, kstate := p0.kstate }
    have hOldAct : ∀ pid p, pid ≠ pid0 → s.plans pid = some p →
        planActive { s with cards := setCardsPlan s.cards added pid0, plans := putPlan s.plans pid0 pNew } pid p →
        planActive s pid p := by
      intro pid p _ hP ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
      have hOldPtr := (hInv.wfMemberPtr pid p tid hP hMem).1
      have hNotIn : tid ∉ added := fun hm => by have := (hAddedValid tid hm).2.1; rw [hOldPtr] at this; cases this
      simp [setCardsPlan, hNotIn] at hTIG hTAct hTPtr
      exact ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
    refine ⟨?_, ?_, ?_, ?_, noParallel_of_groupFree rfl hGroupFree0 hOldAct, ?_⟩
    · intro pid p hp; by_cases hEq : pid = pid0
      · rw [hEq]; exact hInv.wfPlanId pid0 p0 hPlan0
      · simp [putPlan, hEq] at hp; exact hInv.wfPlanId pid p hp
    · intro pid p tid hp hm; by_cases hEq : pid = pid0
      · rw [hEq] at hp ⊢; simp [putPlan] at hp; subst hp
        rcases List.mem_append.mp hm with hOld | hNew
        · obtain ⟨hPtr, hIG⟩ := hInv.wfMemberPtr pid0 p0 tid hPlan0 hOld
          by_cases hAdd : tid ∈ added <;> simp [setCardsPlan, hAdd, hPtr, hIG]
        · simp [setCardsPlan, hNew, (hAddedValid tid hNew).1.1, hInGroup0]
      · simp [putPlan, hEq] at hp
        obtain ⟨hOldPtr, hOldIG⟩ := hInv.wfMemberPtr pid p tid hp hm
        have hNotIn : tid ∉ added := fun h => by have := (hAddedValid tid h).2.1; rw [hOldPtr] at this; cases this
        simp [setCardsPlan, hNotIn, hOldPtr, hOldIG]
    · intro tid pid hPtr; by_cases hAdd : tid ∈ added
      · simp [setCardsPlan, hAdd] at hPtr; rw [← hPtr]
        exact ⟨pNew, by simp [putPlan, pNew], List.mem_append_right _ hAdd⟩
      · simp [setCardsPlan, hAdd] at hPtr
        obtain ⟨p, hp, hMem⟩ := hInv.wfPtrPlan tid pid hPtr
        by_cases hEq : pid = pid0
        · rw [hEq] at hp ⊢; rw [hPlan0] at hp; cases hp; exact ⟨pNew, by simp [putPlan, pNew], List.mem_append_left _ hMem⟩
        · exact ⟨p, by simp [putPlan, hEq, hp], hMem⟩
    · intro pid p hp; by_cases hEq : pid = pid0
      · rw [hEq] at hp; simp [putPlan] at hp; subst hp; exact ⟨hKPl0, hKSe0⟩
      · simp [putPlan, hEq] at hp; exact hInv.wfKernel pid p hp
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
      by_cases hEq : pid = pid0
      · have hNotAdd : tid ∉ added := fun h => by simp [setCardsPlan, h] at hNoPlan
        simp [setCardsPlan, hNotAdd] at hIG hActT hNoPlan hRunsNe
        have hNotOld : tid ∉ p0.members := fun h => by
          have := (hInv.wfMemberPtr pid0 p0 tid hPlan0 h).1; rw [hNoPlan] at this; cases this
        exact hRunsNe (hRemNoStray tid ⟨⟨hIG, hActT⟩, hNoPlan, by simp [hNotOld, hNotAdd]⟩)
      · simp [putPlan, hEq] at hp; exact hGroupFree0 pid p hEq hp hUnsealed (hOldAct pid p hEq hp hAct)
  | extendAppend pid0 p0 bid sealFlag _ _ kstate' hPlan0 _ hKernel =>
    obtain ⟨hKPl0, hKSe0⟩ := hInv.wfKernel pid0 p0 hPlan0
    obtain ⟨hKPl', hKSe', _⟩ := append_post hKPl0 hKSe0 hKernel
    let pNew : PlanMeta := { p0 with sealed := p0.sealed || sealFlag, batches := p0.batches ++ [bid], kstate := kstate' }
    obtain ⟨h1, h2, h3, h4⟩ := putPlan_preserves_wf hInv pNew hPlan0 rfl rfl ⟨hKPl', hKSe'⟩
    have hOld : ∀ pid p, putPlan s.plans pid0 pNew pid = some p → p.sealed = false →
        planActive { s with plans := putPlan s.plans pid0 pNew } pid p →
        ∃ q, s.plans pid = some q ∧ q.sealed = false ∧ planActive s pid q := by
      intro pid p hp hUn hA; by_cases hEq : pid = pid0
      · rw [hEq] at hp hA ⊢; simp [putPlan] at hp; subst hp
        exact ⟨p0, hPlan0, by cases hS0 : p0.sealed <;> simp [pNew, hS0] at hUn ⊢, hA⟩
      · simp [putPlan, hEq] at hp; exact ⟨p, hp, hUn, hA⟩
    refine ⟨h1, h2, h3, h4, fun pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2 => ?_, ?_⟩
    · obtain ⟨q1, hq1, hq1s, hq1a⟩ := hOld pid1 p1 hp1 hs1 ha1
      obtain ⟨q2, hq2, hq2s, hq2a⟩ := hOld pid2 p2 hp2 hs2 ha2
      exact hInv.noParallel pid1 q1 pid2 q2 hq1 hq2 hq1s hq2s hq1a hq2a
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, hCA, hNoPlan, hRunsNe⟩
      obtain ⟨q, hq, hqs, hqa⟩ := hOld pid p hp hUnsealed hAct
      exact hInv.noStray ⟨pid, q, hq, hqs, hqa, tid, hCA, hNoPlan, hRunsNe⟩
  | extendSeal pid0 p0 _ kstate' hPlan0 _ hKernel =>
    obtain ⟨hKPl0, hKSe0⟩ := hInv.wfKernel pid0 p0 hPlan0
    obtain ⟨hKPl', hKSe', _⟩ := seal_post hKPl0 hKSe0 hKernel
    let pNew : PlanMeta := { p0 with sealed := true, kstate := kstate' }
    obtain ⟨h1, h2, h3, h4⟩ := putPlan_preserves_wf hInv pNew hPlan0 rfl rfl ⟨hKPl', hKSe'⟩
    have hOld : ∀ pid p, putPlan s.plans pid0 pNew pid = some p → p.sealed = false → s.plans pid = some p := by
      intro pid p hp hUn
      have hNe : pid ≠ pid0 := fun h => by rw [h] at hp; simp [putPlan] at hp; subst hp; simp at hUn
      simpa [putPlan, hNe] using hp
    exact ⟨h1, h2, h3, h4,
      fun pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2 =>
        hInv.noParallel pid1 p1 pid2 p2 (hOld _ _ hp1 hs1) (hOld _ _ hp2 hs2) hs1 hs2 ha1 ha2,
      fun ⟨pid, p, hp, hUnsealed, hAct, tid, hCA, hNoPlan, hRunsNe⟩ =>
        hInv.noStray ⟨pid, p, hOld _ _ hp hUnsealed, hUnsealed, hAct, tid, hCA, hNoPlan, hRunsNe⟩⟩
  | dropBatches pid0 p0 n _ _ _ _ kstate' hPlan0 hFreeFact hNoUnpFact hKernel =>
    obtain ⟨hKPl0, hKSe0⟩ := hInv.wfKernel pid0 p0 hPlan0
    obtain ⟨hKPl', hKSe', hReopen⟩ := drop_post hKPl0 hKSe0 hKernel
    let pNew : PlanMeta := { p0 with sealed := false, batches := p0.batches.take (p0.batches.length - n), kstate := kstate' }
    obtain ⟨h1, h2, h3, h4⟩ := putPlan_preserves_wf hInv pNew hPlan0 rfl rfl ⟨hKPl', hKSe'⟩
    refine ⟨h1, h2, h3, h4, ?_, ?_⟩
    · cases hWasSealed : p0.sealed with
      | false =>
        intro pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
        have hOrig : ∀ pid p, putPlan s.plans pid0 pNew pid = some p → p.sealed = false →
            planActive { s with plans := putPlan s.plans pid0 pNew } pid p →
            ∃ q, s.plans pid = some q ∧ q.sealed = false ∧ planActive s pid q := by
          intro pid p hp hUn hA; by_cases hEq : pid = pid0
          · rw [hEq] at hp hA ⊢; simp [putPlan] at hp; subst hp; exact ⟨p0, hPlan0, hWasSealed, hA⟩
          · simp [putPlan, hEq] at hp; exact ⟨p, hp, hUn, hA⟩
        obtain ⟨q1, hq1, hq1s, hq1a⟩ := hOrig pid1 p1 hp1 hs1 ha1
        obtain ⟨q2, hq2, hq2s, hq2a⟩ := hOrig pid2 p2 hp2 hs2 ha2
        exact hInv.noParallel pid1 q1 pid2 q2 hq1 hq2 hq1s hq2s hq1a hq2a
      | true =>
        exact noParallel_of_groupFree rfl (hFreeFact.mp (hReopen hWasSealed).1) (fun _ _ _ _ ha => ha)
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, hCA, hNoPlan, hRunsNe⟩
      cases hWasSealed : p0.sealed with
      | false =>
        by_cases hEq : pid = pid0
        · rw [hEq] at hp hAct; simp [putPlan] at hp; subst hp
          exact hInv.noStray ⟨pid0, p0, hPlan0, hWasSealed, hAct, tid, hCA, hNoPlan, hRunsNe⟩
        · simp [putPlan, hEq] at hp; exact hInv.noStray ⟨pid, p, hp, hUnsealed, hAct, tid, hCA, hNoPlan, hRunsNe⟩
      | true =>
        obtain ⟨hGF, hNU⟩ := hReopen hWasSealed
        by_cases hEq : pid = pid0
        · rw [hEq] at hp; simp [putPlan] at hp; subst hp
          have hNotIn : tid ∉ p0.members := fun hm => by
            have := (hInv.wfMemberPtr pid0 p0 tid hPlan0 hm).1; rw [hNoPlan] at this; cases this
          exact hRunsNe ((hNoUnpFact.mp hNU) tid ⟨hCA, hNoPlan, hNotIn⟩)
        · simp [putPlan, hEq] at hp; exact (hFreeFact.mp hGF) pid p hEq hp hUnsealed hAct
  | removeCoordinatorMember tid0 _ hNoPlan0 hNoRuns0 =>
    exact putCard_unplanned_preserves_inv hInv { s.cards tid0 with inGroup := false } hNoPlan0 hNoPlan0 hNoRuns0
  | addCardToGroup tid0 _ hNoPlan0 hNoRuns0 =>
    exact putCard_unplanned_preserves_inv hInv { s.cards tid0 with inGroup := true, active := true } hNoPlan0 hNoPlan0 hNoRuns0
  | regroupCard tid0 nextInGroup hNoPlan0 hNoRuns0 =>
    exact putCard_unplanned_preserves_inv hInv { s.cards tid0 with inGroup := nextInGroup } hNoPlan0 hNoPlan0 hNoRuns0
  | terminalExit tid0 =>
    have hActiveSub : ∀ pid p, planActive { s with cards := putCard s.cards tid0 { s.cards tid0 with active := false } } pid p → planActive s pid p := by
      intro pid p ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
      have hNe : tid ≠ tid0 := fun h => by subst h; simp [putCard] at hTAct
      simp [putCard, hNe] at hTIG hTAct hTPtr; exact ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
    refine ⟨hInv.wfPlanId, fun pid p tid hp hm => ?_, fun tid pid hPtr => ?_, hInv.wfKernel,
      fun pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2 =>
        hInv.noParallel pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 (hActiveSub _ _ ha1) (hActiveSub _ _ ha2), ?_⟩
    · obtain ⟨hPtr, hIG⟩ := hInv.wfMemberPtr pid p tid hp hm
      by_cases hEq : tid = tid0
      · subst hEq; simp [putCard, hPtr, hIG]
      · simp [putCard, hEq, hPtr, hIG]
    · by_cases hEq : tid = tid0
      · subst hEq; simp [putCard] at hPtr; exact hInv.wfPtrPlan tid pid hPtr
      · simp [putCard, hEq] at hPtr; exact hInv.wfPtrPlan tid pid hPtr
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
      have hNe : tid ≠ tid0 := fun h => by subst h; simp [putCard] at hActT
      simp [putCard, hNe] at hIG hActT hNoPlan hRunsNe
      exact hInv.noStray ⟨pid, p, hp, hUnsealed, hActiveSub pid p hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩

theorem stray_coexistence_unreachable (initInGroup initActive : Nat → Bool) {s : GroupStrayState}
    (hPath : Path GroupPlanStrayStep (cleanInit initInGroup initActive) s) :
    ¬ strayCoexistence s ∧ noParallelUnsealed s := by
  suffices hInv : StrayInv s from ⟨hInv.noStray, hInv.noParallel⟩
  have hAux : ∀ {a b}, Path GroupPlanStrayStep a b → StrayInv a → StrayInv b := fun p => by
    induction p with
    | nil => exact id
    | cons e _ ih => exact fun ha => ih (groupPlanStrayStep_preserves_inv ha e)
  exact hAux hPath (cleanInit_satisfies_strayInv initInGroup initActive)

def planCoversAllMembers (planMembers : List Nat) (batches : List PlanBatchShape) : Bool :=
  planMembers.all fun tid => batches.any fun b => b.members.contains tid

def RunRec.toPublishedOriginal (r : RunRec) : Option ReviewCycle.Run :=
  if r.finalized && r.published then
    some ⟨r.runID, toString r.batch.batchID, r.role, r.successful,
      some (fun id => if r.batch.members.contains id then some r.cycle else none)⟩
  else none

def EntryConsumesPublishedRun (s : GroupStrayState) (tid : Nat) (rec : RunRec)
    (e : ReviewBatchClosure.Entry) : Prop :=
  rec ∈ (s.cards tid).runs ∧ e.batch.id = toString rec.batch.batchID ∧
  e.batch.members = rec.batch.members ∧ e.batch.requirements = rec.batch.requirements ∧
  e.view.selected rec.role = rec.runID ∧
  ∃ orig, rec.toPublishedOriginal = some orig ∧
    ∃ vr ∈ e.view.runs, vr.published = true ∧ vr.original = orig

theorem unpublished_stray_run_cannot_close_batch (s : GroupStrayState) (tid : Nat) (rec : RunRec)
    (hNotReady : rec.finalized = false ∨ rec.published = false) :
    rec.toPublishedOriginal = none ∧ ∀ e, ¬ EntryConsumesPublishedRun s tid rec e := by
  have hNone : rec.toPublishedOriginal = none := by rcases hNotReady with h | h <;> simp [RunRec.toPublishedOriginal, h]
  exact ⟨hNone, fun _ ⟨_, _, _, _, _, _, hSome, _⟩ => by rw [hNone] at hSome; cases hSome⟩

theorem failed_published_stray_run_refused_for_closure (rec : RunRec)
    (e : ReviewBatchClosure.Entry) (vr : ReviewBatchClosure.ViewRun) (orig : ReviewCycle.Run)
    (hOrig : rec.toPublishedOriginal = some orig) (hFail : rec.successful = false)
    (hReq : rec.role ∈ e.batch.required) (hSel : e.view.selected rec.role = rec.runID)
    (hOnlyRun : e.view.runs = [vr]) (hVrOrig : vr.original = orig) :
    orig.successful = false ∧
    ¬ ReviewCycle.Current e.view.originals e.batch.id e.batch.required
        e.batch.members e.view.snapshot e.view.excluded := by
  have hOrigEq : orig.id = rec.runID ∧ orig.successful = false := by
    unfold RunRec.toPublishedOriginal at hOrig; split at hOrig
    · cases hOrig; exact ⟨rfl, hFail⟩
    · cases hOrig
  refine ⟨hOrigEq.2, fun hCur => ?_⟩
  obtain ⟨r, hFound, _, _, _, hSucc, _⟩ := hCur rec.role hReq
  simp only [ReviewBatchClosure.Materials.originals, ReviewCycle.Conclusions.source, hOnlyRun,
    List.map_cons, List.map_nil, hSel, hVrOrig, List.find?, hOrigEq.1, beq_self_eq_true, Option.some.injEq] at hFound
  subst hFound; simp [hOrigEq.2] at hSucc

theorem different_run_id_cannot_substitute_adopted_run (s : GroupStrayState) (tid : Nat) (rec : RunRec)
    (otherRunID : String) (hOnly : (s.cards tid).runs = [rec]) (hDiff : otherRunID ≠ rec.runID) :
    (∀ r' e, r'.runID = otherRunID → ¬ EntryConsumesPublishedRun s tid r' e) ∧
    (∀ e, EntryConsumesPublishedRun s tid rec e → e.view.selected rec.role ≠ otherRunID) :=
  ⟨fun r' _ hId hC => by have hIn : r' ∈ [rec] := hOnly ▸ hC.1; rw [List.mem_singleton] at hIn; subst hIn; exact hDiff hId.symm,
   fun _ hC hSel => hDiff (hSel.symm.trans hC.2.2.2.2.1)⟩

theorem pre_plan_stray_adopted_by_single_group_plan :
    let initIG : Nat → Bool := fun tid => decide (tid = 0 ∨ tid = 1)
    let initAct : Nat → Bool := fun tid => decide (tid = 0 ∨ tid = 1)
    let s0 := cleanInit initIG initAct
    let reqs42 : List (ReviewCycle.Role × String) := [(.pmqa, "required"), (.security, "N/A: repository")]
    let reqs43 : List (ReviewCycle.Role × String) := [(.pmqa, "N/A: fixture"), (.security, "N/A: repository")]
    let b42 : PlanBatchShape := ⟨42, [1], reqs42⟩
    let b43 : PlanBatchShape := ⟨43, [0], reqs43⟩
    let r42Init : RunRec := ⟨"stray-run-42", b42, .pmqa, "c", false, false, false⟩
    let r42Fin : RunRec := { r42Init with finalized := true, successful := true }
    let r42Pub : RunRec := { r42Fin with published := true }
    let r42FailPub : RunRec := { r42Init with finalized := true, successful := false, published := true }
    let kp : Params := fun _ => 4
    b42.requirements.any (fun r => r.1 == .pmqa && r.2 == "required") = true ∧
    planCoversAllMembers [0, 1] [b42] = false ∧
    step ReviewPlan.M kp (initial ReviewPlan.M kp)
      ⟨"create", [natV 1, boolV true, boolV (planCoversAllMembers [0, 1] [b42]),
        boolV true, boolV true, boolV true, boolV true, boolV true]⟩ = none ∧
    planCoversAllMembers [0, 1] [b42, b43] = true ∧
    ∃ (s1 sFin sPub s2 sFinFail sPubFail : GroupStrayState)
      (e42 e43 : ReviewBatchClosure.Entry) (bFinal : WorkflowProgress.Board),
      GroupPlanStrayStep s0 s1 ∧ (s1.cards 1).runs = [r42Init] ∧
      (∀ e, ¬ EntryConsumesPublishedRun s1 1 r42Init e) ∧
      GroupPlanStrayStep s1 sFinFail ∧ GroupPlanStrayStep sFinFail sPubFail ∧
      (sPubFail.cards 1).runs = [r42FailPub] ∧
      (∀ (eFail : ReviewBatchClosure.Entry) (vrFail : ReviewBatchClosure.ViewRun) (origFail : ReviewCycle.Run),
        r42FailPub.toPublishedOriginal = some origFail →
        .pmqa ∈ eFail.batch.required → eFail.view.selected .pmqa = "stray-run-42" →
        eFail.view.runs = [vrFail] → vrFail.original = origFail →
        ¬ ReviewCycle.Current eFail.view.originals eFail.batch.id eFail.batch.required
            eFail.batch.members eFail.view.snapshot eFail.view.excluded) ∧
      GroupPlanStrayStep s1 sFin ∧ (sFin.cards 1).runs = [r42Fin] ∧
      (∀ e, ¬ EntryConsumesPublishedRun sFin 1 r42Fin e) ∧
      GroupPlanStrayStep sFin sPub ∧ (sPub.cards 1).runs = [r42Pub] ∧
      (∀ r' e, r'.runID ≠ "stray-run-42" → ¬ EntryConsumesPublishedRun sPub 1 r' e) ∧
      GroupPlanStrayStep sPub s2 ∧ StrayInv s2 ∧
      (∃ p, s2.plans 0 = some p ∧ p.sealed = true ∧ p.members = [0, 1] ∧ p.batches = [42, 43]) ∧
      EntryConsumesPublishedRun s2 1 r42Pub e42 ∧
      ReviewCycle.explicitCycle e42.view.originals .pmqa 1 "c" = true ∧
      e43.batch.members = b43.members ∧ e43.batch.requirements = b43.requirements ∧
      Path (WorkflowProgress.Step true) (.review [.deliver, .deliver] .sealed) bFinal ∧
      WorkflowProgress.outcomes bFinal = some [.deliver, .deliver] := by
  intro initIG initAct s0 reqs42 reqs43 b42 b43 r42Init r42Fin r42Pub r42FailPub kp
  let r42FailFin : RunRec := { r42Init with finalized := true, successful := false }
  let s1 := { s0 with cards := appendRun s0.cards [1] r42Init }
  have hStep1 : GroupPlanStrayStep s0 s1 :=
    .prepareOffPlanRun [1] r42Init rfl rfl (by simp [r42Init, b42, reqs42]) (fun _ _ => rfl) (fun _ _ _ _ hp => by cases hp)
  let sFinFail := { s1 with cards := finalizeCardRuns s1.cards r42Init.runID false }
  have hFinFailRuns : (sFinFail.cards 1).runs = [r42FailFin] := by simp [sFinFail, finalizeCardRuns, s1, appendRun, s0, cleanInit, r42FailFin, r42Init]
  let sPubFail := { sFinFail with cards := publishCardRuns sFinFail.cards r42FailFin.runID }
  have hPubFailRuns : (sPubFail.cards 1).runs = [r42FailPub] := by simp [sPubFail, publishCardRuns, hFinFailRuns, r42FailPub, r42FailFin, r42Init]
  let sFin := { s1 with cards := finalizeCardRuns s1.cards r42Init.runID true }
  have hStepFin : GroupPlanStrayStep s1 sFin := .finalizeReviewRun 1 r42Init true (by simp [s1, appendRun]) rfl
  have hFinRuns : (sFin.cards 1).runs = [r42Fin] := by simp [sFin, finalizeCardRuns, s1, appendRun, s0, cleanInit, r42Fin, r42Init]
  let sPub := { sFin with cards := publishCardRuns sFin.cards r42Fin.runID }
  have hStepPub : GroupPlanStrayStep sFin sPub := .publishReviewRun 1 r42Fin (by simp [hFinRuns]) rfl rfl
  have hPubRuns : (sPub.cards 1).runs = [r42Pub] := by simp [sPub, publishCardRuns, hFinRuns, r42Pub, r42Fin, r42Init]
  obtain ⟨ks', hKs'⟩ : ∃ ks', step ReviewPlan.M kp (initial ReviewPlan.M kp)
      ⟨"create", [natV 2, boolV true, boolV (planCoversAllMembers [0, 1] [b42, b43]),
        boolV true, boolV true, boolV true, boolV true, boolV true]⟩ = some ks' := Option.isSome_iff_exists.mp (by decide)
  let s2 : GroupStrayState :=
    { cards := setCardsPlan sPub.cards [0, 1] 0
      plans := putPlan sPub.plans 0 ⟨true, true, [0, 1], [42, 43], kp, ks'⟩
      nextPlan := 1 }
  have hNoSib : ∀ tid, ¬ unplannedSibling sPub [0, 1] tid := fun tid ⟨⟨hIG, _⟩, _, hNotIn⟩ => by
    by_cases h1 : tid = 1
    · subst h1; simp at hNotIn
    · simp [sPub, publishCardRuns, sFin, finalizeCardRuns, s1, appendRun, h1, s0, cleanInit, initIG] at hIG; subst hIG; simp at hNotIn
  have hStep2 : GroupPlanStrayStep sPub s2 := by
    refine .createReviewPlan [0, 1] [42, 43] true true true true kp ks'
      (fun tid hm => by simp only [List.mem_cons, List.not_mem_nil, or_false] at hm; rcases hm with rfl | rfl <;> decide)
      (fun tid hm => by simp only [List.mem_cons, List.not_mem_nil, or_false] at hm; rcases hm with rfl | rfl <;> rfl)
      ⟨(fun _ _ _ _ hp _ _ => by cases hp), fun _ => rfl⟩ ⟨fun _ => hNoSib, fun _ => rfl⟩
      ⟨fun _ => ⟨fun tid hm r hr => ?_, fun tid hSib => False.elim (hNoSib tid hSib)⟩, fun _ => rfl⟩ hKs'
    simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
    rcases hm with rfl | rfl
    · simp [sPub, publishCardRuns, sFin, finalizeCardRuns, s1, appendRun, s0, cleanInit] at hr
    · rw [hPubRuns, List.mem_singleton] at hr; subst hr; simp [r42Pub, r42Fin, r42Init, b42]
  have hInv2 : StrayInv s2 :=
    groupPlanStrayStep_preserves_inv (groupPlanStrayStep_preserves_inv (groupPlanStrayStep_preserves_inv
      (groupPlanStrayStep_preserves_inv (cleanInit_satisfies_strayInv initIG initAct) hStep1) hStepFin) hStepPub) hStep2
  let baseSha := "0000000000000000000000000000000000000000"
  let sha1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  let sha2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
  let orig42 : ReviewCycle.Run :=
    ⟨r42Pub.runID, toString r42Pub.batch.batchID, r42Pub.role, r42Pub.successful,
      some (fun id => if r42Pub.batch.members.contains id then some r42Pub.cycle else none)⟩
  let vr42 : ReviewBatchClosure.ViewRun := ⟨true, true, some ⟨0, 0, 1, fun _ => 1, [], fun _ => false, false⟩, ⟨[], fun _ => 1⟩, orig42⟩
  let mat42 : ReviewBatchClosure.Materials :=
    ⟨[vr42], "d42", true, true, fun r => if r = r42Pub.role then r42Pub.runID else "", fun _ => ⟨"c", "e", []⟩, fun _ => false, true⟩
  let matNA : ReviewBatchClosure.Materials := ⟨[], "d43", true, true, fun _ => "", fun _ => ⟨"c", "e", []⟩, fun _ => false, true⟩
  let e42 : ReviewBatchClosure.Entry :=
    ⟨⟨toString r42Pub.batch.batchID, "p0", "", baseSha, sha1, 1, r42Pub.batch.members, r42Pub.batch.requirements, "en"⟩, mat42, "agy"⟩
  let e43 : ReviewBatchClosure.Entry := ⟨⟨"43", "p0", toString r42Pub.batch.batchID, sha1, sha2, 1, b43.members, b43.requirements, "en"⟩, matNA, "agy"⟩
  let plan2 : ReviewBatchDispositions.Plan := ⟨true, 2, [false, false, false], [false, false, false]⟩
  let stMem : Nat → ReviewObligation.St := fun id =>
    { planned := true, bound := true, done := false, count := 2,
      has := fun i => decide (if id = 1 then i = 0 else i = 1),
      req := fun i k => decide (id = 1 ∧ i = 0 ∧ k = 0),
      closed := fun _ => false, cur := fun _ _ => false, cycNeed := false, cycFrom := 0,
      dropRec := fun _ => false, dropFloor := fun _ => 0, droppedRoles := fun _ => false,
      recKind := 0, recRoles := fun _ => false, recFloor := 0, recReleased := false }
  let w0 : ReviewBatchClosure.SealWindow := ⟨1, 1, [0, 1], fun _ => false, stMem, [], [⟨0, true, false⟩, ⟨1, true, false⟩], true⟩
  let snap : ReviewedDelivery.DeliverySnapshot := JointReviewProgress.snapshotFromRecord ⟨0, "ex", 1, 2, sha2⟩ []
  let rows : List ReviewedDelivery.SourceRow := [⟨⟨0, 2, 1⟩, .inr snap⟩, ⟨⟨1, 2, 1⟩, .inr snap⟩]
  let page : UploadPage := ⟨[(⟨0, 2, 1⟩, .deliver), (⟨1, 2, 1⟩, .deliver)], [], by decide⟩
  let o : ReviewedDelivery.Observation := ⟨sha2, fun _ => 2, fun _ => 1⟩
  have hCur42 : ReviewCycle.Current mat42.originals e42.batch.id e42.batch.required e42.batch.members mat42.snapshot mat42.excluded := by
    intro role hRole
    have : role = .pmqa := by simpa [e42, r42Pub, r42Fin, r42Init, b42, reqs42, ReviewBatchClosure.Batch.required] using hRole
    subst this
    refine ⟨orig42, rfl, by decide, rfl, rfl, rfl, fun id hMem _ => ?_⟩
    have : id = 1 := by simpa [e42, r42Pub, r42Fin, r42Init, b42] using hMem
    subst this; decide
  have hInp : ReviewBatchSchedule.Inputs w0.excluded [] [.close e42, .close e43] :=
    .close (by decide) (by decide) (by decide)
      ⟨(fun r hr => by simp only [e42, mat42, List.mem_singleton] at hr; subst hr; rfl),
       (fun r hr => by simp only [e42, mat42, List.mem_singleton] at hr; subst hr; rfl),
       (fun r hr => by simp only [e42, mat42, List.mem_singleton] at hr; subst hr; decide), rfl, rfl, hCur42, rfl⟩
      (fun _ _ => rfl)
      (.close (by decide) (by decide) (by decide)
        ⟨(fun _ h => by cases h), (fun _ h => by cases h), (fun _ h => by cases h), rfl, rfl,
         (fun _ h => by simp [e43, b43, reqs43, ReviewBatchClosure.Batch.required] at h), rfl⟩
        (fun _ _ => rfl) .nil)
  obtain ⟨_, _, _, _, _, bFinal, hDelPath, hDelOut⟩ :=
    ReviewedDelivery.finish w0 (fun _ => "c") .root hInp plan2 rfl (by decide) rfl (by decide)
      (fun s hs => by simp only [ReviewBatchSchedule.order, List.reverse_nil, List.nil_append,
        List.map_cons, List.map_nil, List.mem_cons, List.not_mem_nil, or_false] at hs; rcases hs with rfl | rfl <;> trivial)
      (fun h => by cases h) rows [page] o (by decide) rfl
      (fun r hr => by simp only [rows, List.mem_cons, List.not_mem_nil, or_false] at hr; rcases hr with rfl | rfl <;> exact ⟨rfl, rfl⟩)
      (fun r hr _ hc => by simp only [rows, List.mem_cons, List.not_mem_nil, or_false] at hr; rcases hr with rfl | rfl <;> cases hc)
      (fun r hr d hd => by
        simp only [rows, List.mem_cons, List.not_mem_nil, or_false] at hr
        rcases hr with rfl | rfl
        · cases hd; exact ⟨by simp [ReviewedDelivery.recordedWindow, w0], rfl, rfl, rfl, by decide, rfl,
            ⟨rfl, rfl, rfl, ⟨1, Nat.zero_le _, by decide, by decide⟩, (fun h => by cases h),
             (fun _ _ h => by cases h), (fun h _ => absurd rfl h), (fun _ _ h => by cases h)⟩⟩
        · cases hd; exact ⟨by simp [ReviewedDelivery.recordedWindow, w0], rfl, rfl, rfl, by decide, rfl,
            ⟨rfl, rfl, rfl, ⟨0, Nat.zero_le _, by decide, by decide⟩, (fun h => by cases h),
             (fun _ _ h => by cases h), (fun h _ => absurd rfl h), (fun _ _ h => by cases h)⟩⟩)
      (by decide) rfl (by decide)
  exact ⟨by decide, by decide, by decide, by decide, s1, sFin, sPub, s2, sFinFail, sPubFail, e42, e43, bFinal,
    hStep1, rfl, (unpublished_stray_run_cannot_close_batch s1 1 r42Init (Or.inl rfl)).2,
    .finalizeReviewRun 1 r42Init false (by simp [s1, appendRun]) rfl,
    .publishReviewRun 1 r42FailFin (by simp [hFinFailRuns]) rfl rfl, hPubFailRuns,
    fun eFail vrFail origFail hO hRq hSl hRn hVr => (failed_published_stray_run_refused_for_closure r42FailPub eFail vrFail origFail hO rfl hRq hSl hRn hVr).2,
    hStepFin, hFinRuns, (unpublished_stray_run_cannot_close_batch sFin 1 r42Fin (Or.inr rfl)).2,
    hStepPub, hPubRuns, fun r' e hNe => (different_run_id_cannot_substitute_adopted_run sPub 1 r42Pub r'.runID hPubRuns hNe).1 r' e rfl,
    hStep2, hInv2, ⟨⟨true, true, [0, 1], [42, 43], kp, ks'⟩, by simp [s2, putPlan], rfl, rfl, rfl⟩,
    ⟨by simp [s2, setCardsPlan, hPubRuns], rfl, rfl, rfl, rfl, orig42, rfl, vr42, by simp [e42, mat42], rfl, rfl⟩,
    by decide, rfl, rfl, hDelPath, hDelOut⟩

theorem pathA_create_unsealed_with_sibling_stray_refused (p : Params) (s : State)
    (batches seal_ coversAll chain membersFree groupFree groupCovered : Val) :
    step ReviewPlan.M p s
      ⟨"create", [batches, seal_, coversAll, chain, boolV false, membersFree, groupFree, groupCovered]⟩ =
      none := by
  cases h : step ReviewPlan.M p s
      ⟨"create", [batches, seal_, coversAll, chain, boolV false, membersFree, groupFree, groupCovered]⟩ with
  | none => rfl
  | some s' =>
    obtain ⟨args, hb, hg⟩ := ReviewPlan.accepted_args ReviewPlan.find_create h
    have hf := ReviewPlan.allArgs_true (eval_and_true (eval_and_true (eval_and_true hg).2).2).2
    rw [ReviewPlan.bind_pairs hb] at hf
    have hnu := hf "noUnplannedRuns" (by decide)
    simp [createEvent, createFacts, boolArgs, lookup, boolV] at hnu

theorem pathB_drop_reopen_sealed_with_parallel_or_stray_refused (p : Params) (s : State)
    (hs : lookup "sealed" s = some (boolV true))
    (n cas trailing withoutRuns retainRoles other : Val) :
    step ReviewPlan.M p s ⟨"drop", [n, cas, trailing, withoutRuns, retainRoles, boolV false, other]⟩ = none ∧
    step ReviewPlan.M p s ⟨"drop", [n, cas, trailing, withoutRuns, retainRoles, other, boolV false]⟩ = none :=
  ⟨ReviewPlan.drop_sealed_groupFree_refused hs, ReviewPlan.drop_sealed_noUnplannedRuns_refused hs⟩

theorem pathC_regroup_with_plan_or_run_refused (s : GroupStrayState) (tid : Nat) (_nextInGroup : Bool)
    (hBlocked : (s.cards tid).plan ≠ none ∨ (s.cards tid).runs ≠ []) :
    ¬ ((s.cards tid).plan = none ∧ (s.cards tid).runs = []) := fun ⟨hNP, hNR⟩ =>
  hBlocked.elim (fun h => h hNP) (fun h => h hNR)

theorem addMembers_reactivate_with_parallel_or_stray_refused (s : GroupStrayState)
    (pid : Nat) (p : PlanMeta) (added : List Nat)
    (hConflict :
      (∃ pid2 p2, pid2 ≠ pid ∧ s.plans pid2 = some p2 ∧ p2.sealed = false ∧ planActive s pid2 p2) ∨
      (∃ tid, unplannedSibling s (p.members ++ added) tid ∧ (s.cards tid).runs ≠ [])) :
    ¬ (groupFreeFor s pid ∧ ∀ tid, unplannedSibling s (p.members ++ added) tid → (s.cards tid).runs = []) := fun ⟨hGF, hNoStray⟩ => by
  rcases hConflict with ⟨pid2, p2, hNe, hp2, hUn2, hAct2⟩ | ⟨tid, hUnp, hRuns⟩
  · exact hGF pid2 p2 hNe hp2 hUn2 hAct2
  · exact hRuns (hNoStray tid hUnp)

def audited : List Lean.Name := [
  ``cleanInit_satisfies_strayInv,
  ``groupPlanStrayStep_preserves_inv,
  ``stray_coexistence_unreachable,
  ``unpublished_stray_run_cannot_close_batch,
  ``failed_published_stray_run_refused_for_closure,
  ``different_run_id_cannot_substitute_adopted_run,
  ``pre_plan_stray_adopted_by_single_group_plan,
  ``pathA_create_unsealed_with_sibling_stray_refused,
  ``pathB_drop_reopen_sealed_with_parallel_or_stray_refused,
  ``pathC_regroup_with_plan_or_run_refused,
  ``addMembers_reactivate_with_parallel_or_stray_refused
]

end KanderFormal.Proofs.DynamicRosterStrayClosure
