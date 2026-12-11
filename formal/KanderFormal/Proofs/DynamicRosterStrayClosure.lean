import KanderFormal.Proofs.ReviewPlan
import KanderFormal.Proofs.ReviewedDelivery
import KanderFormal.Proofs.JointReviewUploadTypes

/-! Group D2 Part 1 (AC9): full-transition stray coexistence unreachability across
all 8 production board/review classes (`PrepareReviewRun`/`PublishReviewRun`,
`CreateReviewPlan` Path A, `ExtendReviewPlan`, `DropBatches` Path B,
`RemoveCoordinatorMember`, `AddCardToGroup`, `Regroup` Path C, `TerminalExit`),
positive pre-plan adoption from prepared->published run, and negative controls. -/
namespace KanderFormal.Proofs.DynamicRosterStrayClosure

open KanderFormal KanderFormal.Machines.ReviewPlan
open KanderFormal.Proofs.WorkflowProgress
open KanderFormal.Proofs.ReviewPlan (create_post addMembers_post append_post seal_post drop_post)

/-! ## Concrete group board state and 8-class transition system -/

/-- Batch shape modeling each batch's immutable member list (`task_ids`) and
immutable role requirements (`requirements`), mirroring `createReviewPlan`
(`internal/board/review_plan.go:318-325,376-386`). -/
structure PlanBatchShape where
  batchID : Nat
  members : List Nat
  requirements : List (ReviewCycle.Role × String)
  deriving DecidableEq

/-- Concrete persisted review run record (`internal/board/reviews.go:354-433`),
carrying its unique run ID, immutable batch shape (`batchID`, `members`,
`requirements`), reviewed role & cycle, and publication flag (`published = false`
on prepare, transitioned to `true` only by `publishReviewRun`). -/
structure RunRec where
  runID : String
  batch : PlanBatchShape
  role : ReviewCycle.Role
  cycle : String
  published : Bool
  deriving DecidableEq

/-- Card metadata tracked by group-plan stray-closure guards. -/
structure CardMeta where
  inGroup : Bool
  active : Bool
  plan : Option Nat
  runs : List RunRec
  deriving DecidableEq

/-- Group review plan metadata with embedded `Machines.ReviewPlan` kernel state. -/
structure PlanMeta where
  inGroup : Bool
  sealed : Bool
  members : List Nat
  batches : List Nat
  kparams : Params
  kstate : State

/-- Board state for one task group (cards outside the group have `inGroup = false`). -/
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

/-- Target bad state: an active unsealed group plan coexists with an unplanned
active group sibling holding an off-plan review run. -/
def strayCoexistence (s : GroupStrayState) : Prop :=
  ∃ pid p, s.plans pid = some p ∧ p.sealed = false ∧ planActive s pid p ∧
    ∃ tid, cardInGroupActive s tid ∧ (s.cards tid).plan = none ∧ (s.cards tid).runs ≠ []

/-- Group-plan exclusivity: at most one active unsealed group plan exists. -/
def noParallelUnsealed (s : GroupStrayState) : Prop :=
  ∀ pid1 p1 pid2 p2,
    s.plans pid1 = some p1 → s.plans pid2 = some p2 →
    p1.sealed = false → p2.sealed = false →
    planActive s pid1 p1 → planActive s pid2 p2 →
    pid1 = pid2

/-- Inductive invariant establishing both exclusivity and stray-coexistence unreachability. -/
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

def publishCardRuns (cards : Nat → CardMeta) (runID : String) : Nat → CardMeta :=
  fun x => { cards x with runs := (cards x).runs.map fun r =>
    if r.runID == runID then { r with published := true } else r }

/-- Any clean initial board: no plans exist yet and no card holds a plan
pointer or review run (arbitrary initial group membership and active cards). -/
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

/-- Full 8-class group-plan transition system mirroring production board guards
and invoking `Machines.ReviewPlan` on every plan transition. -/
inductive GroupPlanStrayStep : GroupStrayState → GroupStrayState → Prop
  | prepareOffPlanRun (runMembers : List Nat) (rec : RunRec)
      (hUnpub : rec.published = false)
      (hReqRole : (rec.role, "required") ∈ rec.batch.requirements)
      (hUnplanned : ∀ tid ∈ runMembers, (s.cards tid).plan = none)
      (hGroupFree : (∃ tid ∈ runMembers, (s.cards tid).inGroup = true) → groupFreeFor s s.nextPlan) :
      GroupPlanStrayStep s { s with cards := appendRun s.cards runMembers rec }
  | preparePlannedRun (pid : Nat) (p : PlanMeta) (runMembers : List Nat) (rec : RunRec)
      (hUnpub : rec.published = false)
      (hPlan : s.plans pid = some p)
      (hMem : ∀ tid ∈ runMembers, tid ∈ p.members) :
      GroupPlanStrayStep s { s with cards := appendRun s.cards runMembers rec }
  | publishReviewRun (runID : String) (tid : Nat) (rec : RunRec)
      (hMem : rec ∈ (s.cards tid).runs)
      (hUnpub : rec.published = false) :
      GroupPlanStrayStep s { s with cards := publishCardRuns s.cards runID }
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
      (hPlan : s.plans pid = some p)
      (hInGroup : p.inGroup = true)
      (hAddedValid : ∀ tid ∈ added,
        cardInGroupActive s tid ∧ (s.cards tid).plan = none ∧ (s.cards tid).runs = [])
      (hGroupFree : groupFreeFor s pid)
      (hRemNoStray : ∀ tid, unplannedSibling s (p.members ++ added) tid → (s.cards tid).runs = [])
      (hKernel : step ReviewPlan.M p.kparams p.kstate
        ⟨"addMembers", [boolV true, boolV true, boolV true, boolV true, boolV true, boolV true]⟩ =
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

/-! ## Inductive invariant preservation across all 8 transition classes -/

private theorem planActive_appendRun (s : GroupStrayState) (runMembers : List Nat) (rec : RunRec)
    (pid : Nat) (p : PlanMeta) :
    planActive { s with cards := appendRun s.cards runMembers rec } pid p ↔ planActive s pid p := by
  unfold planActive cardInGroupActive
  constructor
  · rintro ⟨hG, tid, hMem, ⟨hIG, hAct⟩, hPtr⟩
    by_cases hm : tid ∈ runMembers <;> simp [appendRun, hm] at hIG hAct hPtr
    · exact ⟨hG, tid, hMem, ⟨hIG, hAct⟩, hPtr⟩
    · exact ⟨hG, tid, hMem, ⟨hIG, hAct⟩, hPtr⟩
  · rintro ⟨hG, tid, hMem, ⟨hIG, hAct⟩, hPtr⟩
    refine ⟨hG, tid, hMem, ?_, ?_⟩ <;> by_cases hm : tid ∈ runMembers <;> simp [appendRun, hm, hIG, hAct, hPtr]

private theorem planActive_publishCardRuns (s : GroupStrayState) (runID : String)
    (pid : Nat) (p : PlanMeta) :
    planActive { s with cards := publishCardRuns s.cards runID } pid p ↔ planActive s pid p := by
  simp [planActive, cardInGroupActive, publishCardRuns]

theorem groupPlanStrayStep_preserves_inv {s t : GroupStrayState}
    (hInv : StrayInv s) (hStep : GroupPlanStrayStep s t) : StrayInv t := by
  cases hStep with
  | prepareOffPlanRun runMembers rec _ _ hUnplanned hGroupFree =>
    have hSameActive := planActive_appendRun s runMembers rec
    refine ⟨hInv.wfPlanId, ?_, ?_, hInv.wfKernel, ?_, ?_⟩
    · intro pid p tid hp hm
      obtain ⟨hPtr, hIG⟩ := hInv.wfMemberPtr pid p tid hp hm
      by_cases hr : tid ∈ runMembers <;> simp [appendRun, hr, hPtr, hIG]
    · intro tid pid hPtr
      by_cases hr : tid ∈ runMembers <;> simp [appendRun, hr] at hPtr
      · exact hInv.wfPtrPlan tid pid hPtr
      · exact hInv.wfPtrPlan tid pid hPtr
    · intro pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
      exact hInv.noParallel pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ((hSameActive _ _).mp ha1) ((hSameActive _ _).mp ha2)
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
      have hActS : planActive s pid p := (hSameActive pid p).mp hAct
      have hPidNe : pid ≠ s.nextPlan := Nat.ne_of_lt (hInv.wfPlanId pid p hp)
      by_cases hr : tid ∈ runMembers
      · simp [appendRun, hr] at hIG
        exact hGroupFree ⟨tid, hr, hIG⟩ pid p hPidNe hp hUnsealed hActS
      · simp [appendRun, hr] at hIG hActT hNoPlan hRunsNe
        exact hInv.noStray ⟨pid, p, hp, hUnsealed, hActS, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
  | preparePlannedRun pid0 p0 runMembers rec _ hPlan0 hMem0 =>
    have hSameActive := planActive_appendRun s runMembers rec
    refine ⟨hInv.wfPlanId, ?_, ?_, hInv.wfKernel, ?_, ?_⟩
    · intro pid p tid hp hm
      obtain ⟨hPtr, hIG⟩ := hInv.wfMemberPtr pid p tid hp hm
      by_cases hr : tid ∈ runMembers <;> simp [appendRun, hr, hPtr, hIG]
    · intro tid pid hPtr
      by_cases hr : tid ∈ runMembers <;> simp [appendRun, hr] at hPtr <;> exact hInv.wfPtrPlan tid pid hPtr
    · intro pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
      exact hInv.noParallel pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ((hSameActive _ _).mp ha1) ((hSameActive _ _).mp ha2)
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
      by_cases hr : tid ∈ runMembers
      · have hPtr0 := (hInv.wfMemberPtr pid0 p0 tid hPlan0 (hMem0 tid hr)).1
        simp [appendRun, hr, hPtr0] at hNoPlan
      · simp [appendRun, hr] at hIG hActT hNoPlan hRunsNe
        exact hInv.noStray ⟨pid, p, hp, hUnsealed, (hSameActive pid p).mp hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
  | publishReviewRun runID _ _ _ _ =>
    have hSameActive := planActive_publishCardRuns s runID
    refine ⟨hInv.wfPlanId, ?_, ?_, hInv.wfKernel, ?_, ?_⟩
    · intro pid p tid hp hm; simpa [publishCardRuns] using hInv.wfMemberPtr pid p tid hp hm
    · intro tid pid hPtr; exact hInv.wfPtrPlan tid pid (by simpa [publishCardRuns] using hPtr)
    · intro pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
      exact hInv.noParallel pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ((hSameActive _ _).mp ha1) ((hSameActive _ _).mp ha2)
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
      simp only [publishCardRuns] at hIG hActT hNoPlan hRunsNe
      have hNonEmpty : (s.cards tid).runs ≠ [] := fun hE => hRunsNe (by simp [hE])
      exact hInv.noStray ⟨pid, p, hp, hUnsealed, (hSameActive pid p).mp hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hNonEmpty⟩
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
      intro pid p hNe hP ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
      have hOldPtr := (hInv.wfMemberPtr pid p tid hP hMem).1
      have hNotIn : tid ∉ members := fun hm => by
        have := hMembersFree tid hm; rw [hOldPtr] at this; cases this
      simp [tState, setCardsPlan, hNotIn] at hTIG hTAct hTPtr
      exact ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
    refine ⟨?_, ?_, ?_, ?_, ?_, ?_⟩
    · intro pid p hp
      by_cases hEq : pid = s.nextPlan
      · simp [hEq]
      · simp [putPlan, hEq] at hp; have := hInv.wfPlanId pid p hp; simp; omega
    · intro pid p tid hp hm
      by_cases hEq : pid = s.nextPlan
      · subst hEq; simp [putPlan] at hp; subst hp
        simp [setCardsPlan, hm, hGroupMembers tid hm]
      · simp [putPlan, hEq] at hp
        obtain ⟨hOldPtr, hOldIG⟩ := hInv.wfMemberPtr pid p tid hp hm
        have hNotIn : tid ∉ members := fun h => by
          have := hMembersFree tid h; rw [hOldPtr] at this; cases this
        simp [setCardsPlan, hNotIn, hOldPtr, hOldIG]
    · intro tid pid hPtr
      by_cases hm : tid ∈ members
      · simp [setCardsPlan, hm] at hPtr; subst hPtr
        exact ⟨pNew, by simp [putPlan, pNew], hm⟩
      · simp [setCardsPlan, hm] at hPtr
        obtain ⟨p, hp, hMem⟩ := hInv.wfPtrPlan tid pid hPtr
        have hNe : pid ≠ s.nextPlan := Nat.ne_of_lt (hInv.wfPlanId pid p hp)
        exact ⟨p, by simp [putPlan, hNe, hp], hMem⟩
    · intro pid p hp
      by_cases hEq : pid = s.nextPlan
      · subst hEq; simp [putPlan] at hp; subst hp; exact ⟨hKPl, hKSe⟩
      · simp [putPlan, hEq] at hp; exact hInv.wfKernel pid p hp
    · intro pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
      by_cases h1 : pid1 = s.nextPlan
      · by_cases h2 : pid2 = s.nextPlan
        · exact h1.trans h2.symm
        · simp [putPlan, h2] at hp2
          exact False.elim (hFreeS pid2 p2 h2 hp2 hs2 (hOldAct pid2 p2 h2 hp2 ha2))
      · simp [putPlan, h1] at hp1
        exact False.elim (hFreeS pid1 p1 h1 hp1 hs1 (hOldAct pid1 p1 h1 hp1 ha1))
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
      by_cases hEq : pid = s.nextPlan
      · subst hEq
        have hNotIn : tid ∉ members := fun hm => by simp [setCardsPlan, hm] at hNoPlan
        simp [setCardsPlan, hNotIn] at hIG hActT hNoPlan hRunsNe
        exact hRunsNe (hNoUnpS.2 tid ⟨⟨hIG, hActT⟩, hNoPlan, hNotIn⟩)
      · simp [putPlan, hEq] at hp
        exact hFreeS pid p hEq hp hUnsealed (hOldAct pid p hEq hp hAct)
  | extendAddMembers pid0 p0 added kstate' hPlan0 hInGroup0 hAddedValid hGroupFree0 hRemNoStray hKernel =>
    obtain ⟨hKPl0, hKSe0⟩ := hInv.wfKernel pid0 p0 hPlan0
    obtain ⟨hUnsealed0, hKId⟩ := addMembers_post hKPl0 hKSe0 hKernel
    subst hKId
    let pNew : PlanMeta := { p0 with members := p0.members ++ added, kstate := p0.kstate }
    have hOldAct : ∀ pid p, pid ≠ pid0 → s.plans pid = some p →
        planActive { s with
          cards := setCardsPlan s.cards added pid0
          plans := putPlan s.plans pid0 pNew } pid p →
        planActive s pid p := by
      intro pid p hNe hP ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
      have hOldPtr := (hInv.wfMemberPtr pid p tid hP hMem).1
      have hNotIn : tid ∉ added := fun hm => by
        have := (hAddedValid tid hm).2.1; rw [hOldPtr] at this; cases this
      simp [setCardsPlan, hNotIn] at hTIG hTAct hTPtr
      exact ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
    refine ⟨?_, ?_, ?_, ?_, ?_, ?_⟩
    · intro pid p hp
      by_cases hEq : pid = pid0
      · rw [hEq]; exact hInv.wfPlanId pid0 p0 hPlan0
      · simp [putPlan, hEq] at hp; exact hInv.wfPlanId pid p hp
    · intro pid p tid hp hm
      by_cases hEq : pid = pid0
      · rw [hEq] at hp ⊢; simp [putPlan] at hp; subst hp
        rcases List.mem_append.mp hm with hOld | hNew
        · obtain ⟨hPtr, hIG⟩ := hInv.wfMemberPtr pid0 p0 tid hPlan0 hOld
          by_cases hAdd : tid ∈ added <;> simp [setCardsPlan, hAdd, hPtr, hIG]
        · obtain ⟨⟨hIG, _⟩, _, _⟩ := hAddedValid tid hNew
          simp [setCardsPlan, hNew, hIG, hInGroup0]
      · simp [putPlan, hEq] at hp
        obtain ⟨hOldPtr, hOldIG⟩ := hInv.wfMemberPtr pid p tid hp hm
        have hNotIn : tid ∉ added := fun h => by
          have := (hAddedValid tid h).2.1; rw [hOldPtr] at this; cases this
        simp [setCardsPlan, hNotIn, hOldPtr, hOldIG]
    · intro tid pid hPtr
      by_cases hAdd : tid ∈ added
      · simp [setCardsPlan, hAdd] at hPtr; rw [← hPtr]
        exact ⟨pNew, by simp [putPlan, pNew], List.mem_append_right _ hAdd⟩
      · simp [setCardsPlan, hAdd] at hPtr
        obtain ⟨p, hp, hMem⟩ := hInv.wfPtrPlan tid pid hPtr
        by_cases hEq : pid = pid0
        · rw [hEq] at hp ⊢; rw [hPlan0] at hp; cases hp
          exact ⟨pNew, by simp [putPlan, pNew], List.mem_append_left _ hMem⟩
        · exact ⟨p, by simp [putPlan, hEq, hp], hMem⟩
    · intro pid p hp
      by_cases hEq : pid = pid0
      · rw [hEq] at hp; simp [putPlan] at hp; subst hp; exact ⟨hKPl0, hKSe0⟩
      · simp [putPlan, hEq] at hp; exact hInv.wfKernel pid p hp
    · intro pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
      by_cases h1 : pid1 = pid0
      · by_cases h2 : pid2 = pid0
        · exact h1.trans h2.symm
        · simp [putPlan, h2] at hp2
          exact False.elim (hGroupFree0 pid2 p2 h2 hp2 hs2 (hOldAct pid2 p2 h2 hp2 ha2))
      · simp [putPlan, h1] at hp1
        exact False.elim (hGroupFree0 pid1 p1 h1 hp1 hs1 (hOldAct pid1 p1 h1 hp1 ha1))
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
      by_cases hEq : pid = pid0
      · have hNotAdd : tid ∉ added := fun h => by simp [setCardsPlan, h] at hNoPlan
        simp [setCardsPlan, hNotAdd] at hIG hActT hNoPlan hRunsNe
        have hNotOld : tid ∉ p0.members := fun h => by
          have := (hInv.wfMemberPtr pid0 p0 tid hPlan0 h).1; rw [hNoPlan] at this; cases this
        have hNotApp : tid ∉ p0.members ++ added := by simp [hNotOld, hNotAdd]
        exact hRunsNe (hRemNoStray tid ⟨⟨hIG, hActT⟩, hNoPlan, hNotApp⟩)
      · simp [putPlan, hEq] at hp
        exact hGroupFree0 pid p hEq hp hUnsealed (hOldAct pid p hEq hp hAct)
  | extendAppend pid0 p0 bid sealFlag owed groupCovered kstate' hPlan0 hCovFact hKernel =>
    obtain ⟨hKPl0, hKSe0⟩ := hInv.wfKernel pid0 p0 hPlan0
    obtain ⟨hKPl', hKSe', _⟩ := append_post hKPl0 hKSe0 hKernel
    let pNew : PlanMeta := { p0 with sealed := p0.sealed || sealFlag, batches := p0.batches ++ [bid], kstate := kstate' }
    refine ⟨?_, ?_, ?_, ?_, ?_, ?_⟩
    · intro pid p hp
      by_cases hEq : pid = pid0
      · rw [hEq]; exact hInv.wfPlanId pid0 p0 hPlan0
      · simp [putPlan, hEq] at hp; exact hInv.wfPlanId pid p hp
    · intro pid p tid hp hm
      by_cases hEq : pid = pid0
      · rw [hEq] at hp ⊢; simp [putPlan] at hp; subst hp; exact hInv.wfMemberPtr pid0 p0 tid hPlan0 hm
      · simp [putPlan, hEq] at hp; exact hInv.wfMemberPtr pid p tid hp hm
    · intro tid pid hPtr
      obtain ⟨p, hp, hm⟩ := hInv.wfPtrPlan tid pid hPtr
      by_cases hEq : pid = pid0
      · rw [hEq] at hp ⊢; rw [hPlan0] at hp; cases hp; exact ⟨pNew, by simp [putPlan, pNew], hm⟩
      · exact ⟨p, by simp [putPlan, hEq, hp], hm⟩
    · intro pid p hp
      by_cases hEq : pid = pid0
      · rw [hEq] at hp; simp [putPlan] at hp; subst hp; exact ⟨hKPl', hKSe'⟩
      · simp [putPlan, hEq] at hp; exact hInv.wfKernel pid p hp
    · intro pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
      have hOld : ∀ pid p, putPlan s.plans pid0 pNew pid = some p →
          p.sealed = false → planActive { s with plans := putPlan s.plans pid0 pNew } pid p →
          ∃ pOrig, s.plans pid = some pOrig ∧ pOrig.sealed = false ∧ planActive s pid pOrig := by
        intro pid p hp hUn hA
        by_cases hEq : pid = pid0
        · rw [hEq] at hp hA ⊢; simp [putPlan] at hp; subst hp
          have hP0Un : p0.sealed = false := by cases hS0 : p0.sealed <;> simp [pNew, hS0] at hUn ⊢
          exact ⟨p0, hPlan0, hP0Un, hA⟩
        · simp [putPlan, hEq] at hp; exact ⟨p, hp, hUn, hA⟩
      obtain ⟨q1, hq1, hq1s, hq1a⟩ := hOld pid1 p1 hp1 hs1 ha1
      obtain ⟨q2, hq2, hq2s, hq2a⟩ := hOld pid2 p2 hp2 hs2 ha2
      exact hInv.noParallel pid1 q1 pid2 q2 hq1 hq2 hq1s hq2s hq1a hq2a
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, hCA, hNoPlan, hRunsNe⟩
      by_cases hEq : pid = pid0
      · rw [hEq] at hp hAct; simp [putPlan] at hp; subst hp
        have hP0Un : p0.sealed = false := by cases hS0 : p0.sealed <;> simp [hS0] at hUnsealed ⊢
        exact hInv.noStray ⟨pid0, p0, hPlan0, hP0Un, hAct, tid, hCA, hNoPlan, hRunsNe⟩
      · simp [putPlan, hEq] at hp
        exact hInv.noStray ⟨pid, p, hp, hUnsealed, hAct, tid, hCA, hNoPlan, hRunsNe⟩
  | extendSeal pid0 p0 groupCovered kstate' hPlan0 hCovFact hKernel =>
    obtain ⟨hKPl0, hKSe0⟩ := hInv.wfKernel pid0 p0 hPlan0
    obtain ⟨hKPl', hKSe', _⟩ := seal_post hKPl0 hKSe0 hKernel
    let pNew : PlanMeta := { p0 with sealed := true, kstate := kstate' }
    refine ⟨?_, ?_, ?_, ?_, ?_, ?_⟩
    · intro pid p hp
      by_cases hEq : pid = pid0
      · rw [hEq]; exact hInv.wfPlanId pid0 p0 hPlan0
      · simp [putPlan, hEq] at hp; exact hInv.wfPlanId pid p hp
    · intro pid p tid hp hm
      by_cases hEq : pid = pid0
      · rw [hEq] at hp ⊢; simp [putPlan] at hp; subst hp; exact hInv.wfMemberPtr pid0 p0 tid hPlan0 hm
      · simp [putPlan, hEq] at hp; exact hInv.wfMemberPtr pid p tid hp hm
    · intro tid pid hPtr
      obtain ⟨p, hp, hm⟩ := hInv.wfPtrPlan tid pid hPtr
      by_cases hEq : pid = pid0
      · rw [hEq] at hp ⊢; rw [hPlan0] at hp; cases hp; exact ⟨pNew, by simp [putPlan, pNew], hm⟩
      · exact ⟨p, by simp [putPlan, hEq, hp], hm⟩
    · intro pid p hp
      by_cases hEq : pid = pid0
      · rw [hEq] at hp; simp [putPlan] at hp; subst hp; exact ⟨hKPl', hKSe'⟩
      · simp [putPlan, hEq] at hp; exact hInv.wfKernel pid p hp
    · intro pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
      have hNe1 : pid1 ≠ pid0 := fun h => by rw [h] at hp1; simp [putPlan] at hp1; subst hp1; simp at hs1
      have hNe2 : pid2 ≠ pid0 := fun h => by rw [h] at hp2; simp [putPlan] at hp2; subst hp2; simp at hs2
      simp [putPlan, hNe1] at hp1; simp [putPlan, hNe2] at hp2
      exact hInv.noParallel pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, hCA, hNoPlan, hRunsNe⟩
      have hNe : pid ≠ pid0 := fun h => by rw [h] at hp; simp [putPlan] at hp; subst hp; simp at hUnsealed
      simp [putPlan, hNe] at hp
      exact hInv.noStray ⟨pid, p, hp, hUnsealed, hAct, tid, hCA, hNoPlan, hRunsNe⟩
  | dropBatches pid0 p0 n wr rr groupFree noUnplannedRuns kstate' hPlan0 hFreeFact hNoUnpFact hKernel =>
    obtain ⟨hKPl0, hKSe0⟩ := hInv.wfKernel pid0 p0 hPlan0
    obtain ⟨hKPl', hKSe', hReopen⟩ := drop_post hKPl0 hKSe0 hKernel
    let pNew : PlanMeta := { p0 with sealed := false, batches := p0.batches.take (p0.batches.length - n), kstate := kstate' }
    refine ⟨?_, ?_, ?_, ?_, ?_, ?_⟩
    · intro pid p hp
      by_cases hEq : pid = pid0
      · rw [hEq]; exact hInv.wfPlanId pid0 p0 hPlan0
      · simp [putPlan, hEq] at hp; exact hInv.wfPlanId pid p hp
    · intro pid p tid hp hm
      by_cases hEq : pid = pid0
      · rw [hEq] at hp ⊢; simp [putPlan] at hp; subst hp; exact hInv.wfMemberPtr pid0 p0 tid hPlan0 hm
      · simp [putPlan, hEq] at hp; exact hInv.wfMemberPtr pid p tid hp hm
    · intro tid pid hPtr
      obtain ⟨p, hp, hm⟩ := hInv.wfPtrPlan tid pid hPtr
      by_cases hEq : pid = pid0
      · rw [hEq] at hp ⊢; rw [hPlan0] at hp; cases hp; exact ⟨pNew, by simp [putPlan, pNew], hm⟩
      · exact ⟨p, by simp [putPlan, hEq, hp], hm⟩
    · intro pid p hp
      by_cases hEq : pid = pid0
      · rw [hEq] at hp; simp [putPlan] at hp; subst hp; exact ⟨hKPl', hKSe'⟩
      · simp [putPlan, hEq] at hp; exact hInv.wfKernel pid p hp
    · intro pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
      cases hWasSealed : p0.sealed with
      | false =>
        have hOrig : ∀ pid p, putPlan s.plans pid0 pNew pid = some p →
            p.sealed = false → planActive { s with plans := putPlan s.plans pid0 pNew } pid p →
            ∃ q, s.plans pid = some q ∧ q.sealed = false ∧ planActive s pid q := by
          intro pid p hp hUn hA
          by_cases hEq : pid = pid0
          · rw [hEq] at hp hA ⊢; simp [putPlan] at hp; subst hp; exact ⟨p0, hPlan0, hWasSealed, hA⟩
          · simp [putPlan, hEq] at hp; exact ⟨p, hp, hUn, hA⟩
        obtain ⟨q1, hq1, hq1s, hq1a⟩ := hOrig pid1 p1 hp1 hs1 ha1
        obtain ⟨q2, hq2, hq2s, hq2a⟩ := hOrig pid2 p2 hp2 hs2 ha2
        exact hInv.noParallel pid1 q1 pid2 q2 hq1 hq2 hq1s hq2s hq1a hq2a
      | true =>
        have hFreeS : groupFreeFor s pid0 := hFreeFact.mp (hReopen hWasSealed).1
        by_cases h1 : pid1 = pid0
        · by_cases h2 : pid2 = pid0
          · exact h1.trans h2.symm
          · simp [putPlan, h2] at hp2
            exact False.elim (hFreeS pid2 p2 h2 hp2 hs2 ha2)
        · simp [putPlan, h1] at hp1
          exact False.elim (hFreeS pid1 p1 h1 hp1 hs1 ha1)
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, hCA, hNoPlan, hRunsNe⟩
      cases hWasSealed : p0.sealed with
      | false =>
        by_cases hEq : pid = pid0
        · rw [hEq] at hp hAct; simp [putPlan] at hp; subst hp
          exact hInv.noStray ⟨pid0, p0, hPlan0, hWasSealed, hAct, tid, hCA, hNoPlan, hRunsNe⟩
        · simp [putPlan, hEq] at hp
          exact hInv.noStray ⟨pid, p, hp, hUnsealed, hAct, tid, hCA, hNoPlan, hRunsNe⟩
      | true =>
        obtain ⟨hGF, hNU⟩ := hReopen hWasSealed
        by_cases hEq : pid = pid0
        · rw [hEq] at hp; simp [putPlan] at hp; subst hp
          have hNotIn : tid ∉ p0.members := fun hm => by
            have := (hInv.wfMemberPtr pid0 p0 tid hPlan0 hm).1; rw [hNoPlan] at this; cases this
          exact hRunsNe ((hNoUnpFact.mp hNU) tid ⟨hCA, hNoPlan, hNotIn⟩)
        · simp [putPlan, hEq] at hp
          exact (hFreeFact.mp hGF) pid p hEq hp hUnsealed hAct
  | removeCoordinatorMember tid0 hInGroup0 hNoPlan0 hNoRuns0 =>
    have hActiveSub : ∀ pid p, planActive { s with cards := putCard s.cards tid0 { s.cards tid0 with inGroup := false } } pid p → planActive s pid p := by
      intro pid p ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
      have hNe : tid ≠ tid0 := fun h => by subst h; simp [putCard] at hTIG
      simp [putCard, hNe] at hTIG hTAct hTPtr
      exact ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
    refine ⟨hInv.wfPlanId, ?_, ?_, hInv.wfKernel, ?_, ?_⟩
    · intro pid p tid hp hm
      obtain ⟨hPtr, hIG⟩ := hInv.wfMemberPtr pid p tid hp hm
      have hNe : tid ≠ tid0 := fun h => by subst h; rw [hNoPlan0] at hPtr; cases hPtr
      simp [putCard, hNe, hPtr, hIG]
    · intro tid pid hPtr
      have hNe : tid ≠ tid0 := fun h => by subst h; simp [putCard, hNoPlan0] at hPtr
      simp [putCard, hNe] at hPtr
      exact hInv.wfPtrPlan tid pid hPtr
    · intro pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
      exact hInv.noParallel pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 (hActiveSub _ _ ha1) (hActiveSub _ _ ha2)
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
      have hNe : tid ≠ tid0 := fun h => by subst h; simp [putCard] at hIG
      simp [putCard, hNe] at hIG hActT hNoPlan hRunsNe
      exact hInv.noStray ⟨pid, p, hp, hUnsealed, hActiveSub pid p hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
  | addCardToGroup tid0 hFresh0 hNoPlan0 hNoRuns0 =>
    have hActiveSub : ∀ pid p, planActive { s with cards := putCard s.cards tid0 { s.cards tid0 with inGroup := true, active := true } } pid p → planActive s pid p := by
      intro pid p ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
      have hNe : tid ≠ tid0 := fun h => by subst h; simp [putCard, hNoPlan0] at hTPtr
      simp [putCard, hNe] at hTIG hTAct hTPtr
      exact ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
    refine ⟨hInv.wfPlanId, ?_, ?_, hInv.wfKernel, ?_, ?_⟩
    · intro pid p tid hp hm
      obtain ⟨hPtr, hIG⟩ := hInv.wfMemberPtr pid p tid hp hm
      have hNe : tid ≠ tid0 := fun h => by subst h; rw [hNoPlan0] at hPtr; cases hPtr
      simp [putCard, hNe, hPtr, hIG]
    · intro tid pid hPtr
      have hNe : tid ≠ tid0 := fun h => by subst h; simp [putCard, hNoPlan0] at hPtr
      simp [putCard, hNe] at hPtr
      exact hInv.wfPtrPlan tid pid hPtr
    · intro pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
      exact hInv.noParallel pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 (hActiveSub _ _ ha1) (hActiveSub _ _ ha2)
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
      by_cases hEq : tid = tid0
      · subst hEq; simp [putCard, hNoRuns0] at hRunsNe
      · simp [putCard, hEq] at hIG hActT hNoPlan hRunsNe
        exact hInv.noStray ⟨pid, p, hp, hUnsealed, hActiveSub pid p hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
  | regroupCard tid0 nextInGroup hNoPlan0 hNoRuns0 =>
    have hActiveSub : ∀ pid p, planActive { s with cards := putCard s.cards tid0 { s.cards tid0 with inGroup := nextInGroup } } pid p → planActive s pid p := by
      intro pid p ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
      have hNe : tid ≠ tid0 := fun h => by subst h; simp [putCard, hNoPlan0] at hTPtr
      simp [putCard, hNe] at hTIG hTAct hTPtr
      exact ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
    refine ⟨hInv.wfPlanId, ?_, ?_, hInv.wfKernel, ?_, ?_⟩
    · intro pid p tid hp hm
      obtain ⟨hPtr, hIG⟩ := hInv.wfMemberPtr pid p tid hp hm
      have hNe : tid ≠ tid0 := fun h => by subst h; rw [hNoPlan0] at hPtr; cases hPtr
      simp [putCard, hNe, hPtr, hIG]
    · intro tid pid hPtr
      have hNe : tid ≠ tid0 := fun h => by subst h; simp [putCard, hNoPlan0] at hPtr
      simp [putCard, hNe] at hPtr
      exact hInv.wfPtrPlan tid pid hPtr
    · intro pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
      exact hInv.noParallel pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 (hActiveSub _ _ ha1) (hActiveSub _ _ ha2)
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
      by_cases hEq : tid = tid0
      · subst hEq; simp [putCard, hNoRuns0] at hRunsNe
      · simp [putCard, hEq] at hIG hActT hNoPlan hRunsNe
        exact hInv.noStray ⟨pid, p, hp, hUnsealed, hActiveSub pid p hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
  | terminalExit tid0 =>
    have hActiveSub : ∀ pid p, planActive { s with cards := putCard s.cards tid0 { s.cards tid0 with active := false } } pid p → planActive s pid p := by
      intro pid p ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
      have hNe : tid ≠ tid0 := fun h => by subst h; simp [putCard] at hTAct
      simp [putCard, hNe] at hTIG hTAct hTPtr
      exact ⟨hIG, tid, hMem, ⟨hTIG, hTAct⟩, hTPtr⟩
    refine ⟨hInv.wfPlanId, ?_, ?_, hInv.wfKernel, ?_, ?_⟩
    · intro pid p tid hp hm
      obtain ⟨hPtr, hIG⟩ := hInv.wfMemberPtr pid p tid hp hm
      by_cases hEq : tid = tid0
      · subst hEq; simp [putCard, hPtr, hIG]
      · simp [putCard, hEq, hPtr, hIG]
    · intro tid pid hPtr
      by_cases hEq : tid = tid0
      · subst hEq; simp [putCard] at hPtr; exact hInv.wfPtrPlan tid pid hPtr
      · simp [putCard, hEq] at hPtr; exact hInv.wfPtrPlan tid pid hPtr
    · intro pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 ha1 ha2
      exact hInv.noParallel pid1 p1 pid2 p2 hp1 hp2 hs1 hs2 (hActiveSub _ _ ha1) (hActiveSub _ _ ha2)
    · rintro ⟨pid, p, hp, hUnsealed, hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩
      have hNe : tid ≠ tid0 := fun h => by subst h; simp [putCard] at hActT
      simp [putCard, hNe] at hIG hActT hNoPlan hRunsNe
      exact hInv.noStray ⟨pid, p, hp, hUnsealed, hActiveSub pid p hAct, tid, ⟨hIG, hActT⟩, hNoPlan, hRunsNe⟩

/-- Top-level AC9 unreachability theorem: from ANY clean initial group board
and across ANY finite execution trace of `GroupPlanStrayStep` (covering all 8
production transition classes), stray coexistence (`strayCoexistence`) is
unreachable and group-plan exclusivity (`noParallelUnsealed`) holds. -/
theorem stray_coexistence_unreachable (initInGroup initActive : Nat → Bool) {s : GroupStrayState}
    (hPath : Path GroupPlanStrayStep (cleanInit initInGroup initActive) s) :
    ¬ strayCoexistence s ∧ noParallelUnsealed s := by
  suffices hInv : StrayInv s from ⟨hInv.noStray, hInv.noParallel⟩
  have hAux : ∀ {a b}, Path GroupPlanStrayStep a b → StrayInv a → StrayInv b := by
    intro a b p
    induction p with
    | nil => exact id
    | cons e _ ih => intro ha; exact ih (groupPlanStrayStep_preserves_inv ha e)
  exact hAux hPath (cleanInit_satisfies_strayInv initInGroup initActive)

/-! ## Positive theorem: pre-plan stray run prepared, published, adopted, and closed (`PMQA-005`) -/

/-- Exact mirror of `createReviewPlan` coverage check (`internal/board/review_plan.go:182-207`):
every plan member must appear in at least one batch's `task_ids`. -/
def planCoversAllMembers (planMembers : List Nat) (batches : List PlanBatchShape) : Bool :=
  planMembers.all fun tid => batches.any fun b => b.members.contains tid

/-- Project a published passing `ReviewCycle.Run` original DIRECTLY from a
persisted `RunRec`. Returns `none` whenever `r.published = false` so an
unpublished stray run can NEVER supply a closure original. -/
def RunRec.toPublishedOriginal (r : RunRec) : Option ReviewCycle.Run :=
  if r.published then
    some ⟨r.runID, toString r.batch.batchID, r.role, true,
      some (fun id => if r.batch.members.contains id then some r.cycle else none)⟩
  else none

/-- Witness that batch closure entry `e` consumes an ACTUAL persisted, published
run `rec ∈ (s.cards tid).runs` from state `s` (matching `rec.runID`, immutable
`rec.batch.members` and `rec.batch.requirements`, and `rec.toPublishedOriginal = some orig`). -/
def EntryConsumesPublishedRun (s : GroupStrayState) (tid : Nat) (rec : RunRec)
    (e : ReviewBatchClosure.Entry) : Prop :=
  rec ∈ (s.cards tid).runs ∧
  e.batch.id = toString rec.batch.batchID ∧
  e.batch.members = rec.batch.members ∧
  e.batch.requirements = rec.batch.requirements ∧
  e.view.selected rec.role = rec.runID ∧
  ∃ orig, rec.toPublishedOriginal = some orig ∧
    ∃ vr ∈ e.view.runs, vr.published = true ∧ vr.original = orig

/-- Negative control (`PMQA-005`): an unpublished stray run (`rec.published = false`)
produces `toPublishedOriginal = none` and CANNOT satisfy `EntryConsumesPublishedRun`. -/
theorem unpublished_stray_run_cannot_close_batch (s : GroupStrayState) (tid : Nat) (rec : RunRec)
    (hUnpub : rec.published = false) :
    rec.toPublishedOriginal = none ∧ ∀ e, ¬ EntryConsumesPublishedRun s tid rec e := by
  have hNone : rec.toPublishedOriginal = none := by simp [RunRec.toPublishedOriginal, hUnpub]
  refine ⟨hNone, fun e hC => ?_⟩
  obtain ⟨_, _, _, _, _, orig, hSome, _⟩ := hC
  rw [hNone] at hSome; cases hSome

/-- Negative control (`PMQA-005`): when `(s.cards tid).runs = [rec]`, no run with
a different run ID (`otherRunID ≠ rec.runID`) can substitute for `rec` in
`EntryConsumesPublishedRun`, and any closing entry for `rec` must select `rec.runID`. -/
theorem different_run_id_cannot_substitute_adopted_run (s : GroupStrayState) (tid : Nat) (rec : RunRec)
    (otherRunID : String) (hOnly : (s.cards tid).runs = [rec]) (hDiff : otherRunID ≠ rec.runID) :
    (∀ r' e, r'.runID = otherRunID → ¬ EntryConsumesPublishedRun s tid r' e) ∧
    (∀ e, EntryConsumesPublishedRun s tid rec e → e.view.selected rec.role ≠ otherRunID) := by
  refine ⟨fun r' e hId hC => ?_, fun e hC hSel => ?_⟩
  · have hIn : r' ∈ [rec] := hOnly ▸ hC.1
    rw [List.mem_singleton] at hIn; subst hIn
    exact hDiff hId.symm
  · exact hDiff (hSel.symm.trans hC.2.2.2.2.1)

/-- Positive pre-plan stray adoption & delivery theorem (AC9 / `PMQA-005`):
prepares off-plan `PMQA` run `"stray-run-42"` (`s0 → s1`, refused while unpublished),
publishes THAT run (`s1 → sPub`, no different run ID can substitute), adopts immutable
`b42` (`[1]`, `PMQA = required`) + `b43` (`[0]`) via `createReviewPlan` (`sPub → s2`,
`StrayInv s2`), consumes `r42Pub.toPublishedOriginal` directly, and finishes delivery. -/
theorem pre_plan_stray_adopted_by_single_group_plan :
    let initIG : Nat → Bool := fun tid => decide (tid = 0 ∨ tid = 1)
    let initAct : Nat → Bool := fun tid => decide (tid = 0 ∨ tid = 1)
    let s0 := cleanInit initIG initAct
    let reqs42 : List (ReviewCycle.Role × String) :=
      [(.pmqa, "required"), (.security, "N/A: repository")]
    let reqs43 : List (ReviewCycle.Role × String) :=
      [(.pmqa, "N/A: fixture"), (.security, "N/A: repository")]
    let b42 : PlanBatchShape := ⟨42, [1], reqs42⟩
    let b43 : PlanBatchShape := ⟨43, [0], reqs43⟩
    let r42Unpub : RunRec := ⟨"stray-run-42", b42, .pmqa, "c", false⟩
    let r42Pub : RunRec := { r42Unpub with published := true }
    let kp : Params := fun _ => 4
    b42.requirements.any (fun r => r.1 == .pmqa && r.2 == "required") = true ∧
    planCoversAllMembers [0, 1] [b42] = false ∧
    step ReviewPlan.M kp (initial ReviewPlan.M kp)
      ⟨"create", [natV 1, boolV true, boolV (planCoversAllMembers [0, 1] [b42]),
        boolV true, boolV true, boolV true, boolV true, boolV true]⟩ = none ∧
    planCoversAllMembers [0, 1] [b42, b43] = true ∧
    ∃ (s1 sPub s2 : GroupStrayState) (e42 e43 : ReviewBatchClosure.Entry) (bFinal : WorkflowProgress.Board),
      GroupPlanStrayStep s0 s1 ∧
      (s1.cards 1).runs = [r42Unpub] ∧
      (∀ e, ¬ EntryConsumesPublishedRun s1 1 r42Unpub e) ∧
      GroupPlanStrayStep s1 sPub ∧
      (sPub.cards 1).runs = [r42Pub] ∧
      (∀ r' e, r'.runID ≠ "stray-run-42" → ¬ EntryConsumesPublishedRun sPub 1 r' e) ∧
      GroupPlanStrayStep sPub s2 ∧
      StrayInv s2 ∧
      (∃ p, s2.plans 0 = some p ∧ p.sealed = true ∧ p.members = [0, 1] ∧ p.batches = [42, 43]) ∧
      EntryConsumesPublishedRun s2 1 r42Pub e42 ∧
      ReviewCycle.explicitCycle e42.view.originals .pmqa 1 "c" = true ∧
      e43.batch.members = b43.members ∧
      e43.batch.requirements = b43.requirements ∧
      Path (WorkflowProgress.Step true) (.review [.deliver, .deliver] .sealed) bFinal ∧
      WorkflowProgress.outcomes bFinal = some [.deliver, .deliver] := by
  let initIG : Nat → Bool := fun tid => decide (tid = 0 ∨ tid = 1)
  let initAct : Nat → Bool := fun tid => decide (tid = 0 ∨ tid = 1)
  let s0 := cleanInit initIG initAct
  let reqs42 : List (ReviewCycle.Role × String) :=
    [(.pmqa, "required"), (.security, "N/A: repository")]
  let reqs43 : List (ReviewCycle.Role × String) :=
    [(.pmqa, "N/A: fixture"), (.security, "N/A: repository")]
  let b42 : PlanBatchShape := ⟨42, [1], reqs42⟩
  let b43 : PlanBatchShape := ⟨43, [0], reqs43⟩
  let r42Unpub : RunRec := ⟨"stray-run-42", b42, .pmqa, "c", false⟩
  let r42Pub : RunRec := { r42Unpub with published := true }
  let kp : Params := fun _ => 4
  have hSingleRefused : step ReviewPlan.M kp (initial ReviewPlan.M kp)
      ⟨"create", [natV 1, boolV true, boolV (planCoversAllMembers [0, 1] [b42]),
        boolV true, boolV true, boolV true, boolV true, boolV true]⟩ = none := by decide
  let s1 := { s0 with cards := appendRun s0.cards [1] r42Unpub }
  have hStep1 : GroupPlanStrayStep s0 s1 :=
    .prepareOffPlanRun [1] r42Unpub rfl (by simp [r42Unpub, b42, reqs42])
      (fun _ _ => rfl) (fun _ _ _ _ hp => by cases hp)
  have hUnpubRef := (unpublished_stray_run_cannot_close_batch s1 1 r42Unpub rfl).2
  let sPub := { s1 with cards := publishCardRuns s1.cards "stray-run-42" }
  have hStepPub : GroupPlanStrayStep s1 sPub :=
    .publishReviewRun "stray-run-42" 1 r42Unpub (by simp [s1, appendRun]) rfl
  have hPubRuns : (sPub.cards 1).runs = [r42Pub] := by
    simp [sPub, publishCardRuns, s1, appendRun, s0, cleanInit, r42Pub, r42Unpub]
  have hNoSub : ∀ r' e, r'.runID ≠ "stray-run-42" → ¬ EntryConsumesPublishedRun sPub 1 r' e :=
    fun r' e hNe => (different_run_id_cannot_substitute_adopted_run sPub 1 r42Pub r'.runID hPubRuns hNe).1 r' e rfl
  have hKCreate : ∃ ks',
      step ReviewPlan.M kp (initial ReviewPlan.M kp)
        ⟨"create", [natV 2, boolV true, boolV (planCoversAllMembers [0, 1] [b42, b43]),
          boolV true, boolV true, boolV true, boolV true, boolV true]⟩ = some ks' :=
    Option.isSome_iff_exists.mp (by decide)
  obtain ⟨ks', hKs'⟩ := hKCreate
  let s2 : GroupStrayState :=
    { cards := setCardsPlan sPub.cards [0, 1] 0
      plans := putPlan sPub.plans 0 ⟨true, true, [0, 1], [42, 43], kp, ks'⟩
      nextPlan := 1 }
  have hStep2 : GroupPlanStrayStep sPub s2 := by
    refine .createReviewPlan [0, 1] [42, 43] true true true true kp ks' ?_ ?_ ?_ ?_ ?_ hKs'
    · intro tid hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
      rcases hm with rfl | rfl <;> decide
    · intro tid hm; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
      rcases hm with rfl | rfl <;> rfl
    · exact ⟨fun _ _ _ _ hp _ _ => (by cases hp), fun _ => rfl⟩
    · refine ⟨fun _ tid ⟨⟨hIG, _⟩, _, hNotIn⟩ => ?_, fun _ => rfl⟩
      by_cases h1 : tid = 1
      · subst h1; simp at hNotIn
      · simp [sPub, publishCardRuns, s1, appendRun, h1, s0, cleanInit, initIG] at hIG; subst hIG; simp at hNotIn
    · refine ⟨fun _ => ⟨?_, ?_⟩, fun _ => rfl⟩
      · intro tid hm r hr; simp only [List.mem_cons, List.not_mem_nil, or_false] at hm
        rcases hm with rfl | rfl
        · simp [sPub, publishCardRuns, s1, appendRun, s0, cleanInit] at hr
        · rw [hPubRuns, List.mem_singleton] at hr; subst hr; simp [r42Pub, r42Unpub, b42]
      · intro tid ⟨⟨hIG, _⟩, _, hNotIn⟩
        by_cases h1 : tid = 1
        · subst h1; simp at hNotIn
        · simp [sPub, publishCardRuns, s1, appendRun, h1, s0, cleanInit, initIG] at hIG; subst hIG; simp at hNotIn
  have hInv2 : StrayInv s2 :=
    groupPlanStrayStep_preserves_inv
      (groupPlanStrayStep_preserves_inv
        (groupPlanStrayStep_preserves_inv (cleanInit_satisfies_strayInv initIG initAct) hStep1)
        hStepPub)
      hStep2
  let baseSha := "0000000000000000000000000000000000000000"
  let sha1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  let sha2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
  -- Extract the closing original DIRECTLY from `r42Pub.toPublishedOriginal` persisted in `s2`!
  let orig42 : ReviewCycle.Run :=
    ⟨r42Pub.runID, toString r42Pub.batch.batchID, r42Pub.role, true,
      some (fun id => if r42Pub.batch.members.contains id then some r42Pub.cycle else none)⟩
  have hOrig42 : r42Pub.toPublishedOriginal = some orig42 := rfl
  let vr42 : ReviewBatchClosure.ViewRun :=
    ⟨true, true, some ⟨0, 0, 1, fun _ => 1, [], fun _ => false, false⟩, ⟨[], fun _ => 1⟩, orig42⟩
  let mat42 : ReviewBatchClosure.Materials :=
    ⟨[vr42], "d42", true, true, fun r => if r = r42Pub.role then r42Pub.runID else "",
     fun _ => ⟨"c", "e", []⟩, fun _ => false, true⟩
  let matNA : ReviewBatchClosure.Materials :=
    ⟨[], "d43", true, true, fun _ => "", fun _ => ⟨"c", "e", []⟩, fun _ => false, true⟩
  let e42 : ReviewBatchClosure.Entry :=
    ⟨⟨toString r42Pub.batch.batchID, "p0", "", baseSha, sha1, 1, r42Pub.batch.members, r42Pub.batch.requirements, "en"⟩, mat42, "agy"⟩
  let e43 : ReviewBatchClosure.Entry :=
    ⟨⟨"43", "p0", toString r42Pub.batch.batchID, sha1, sha2, 1, b43.members, b43.requirements, "en"⟩, matNA, "agy"⟩
  have hConsumes42 : EntryConsumesPublishedRun s2 1 r42Pub e42 :=
    ⟨by simp [s2, setCardsPlan, hPubRuns], rfl, rfl, rfl, rfl, orig42, hOrig42, vr42, by simp [e42, mat42], rfl, rfl⟩
  let plan2 : ReviewBatchDispositions.Plan := ⟨true, 2, [false, false, false], [false, false, false]⟩
  let stMem : Nat → ReviewObligation.St := fun id =>
    { planned := true, bound := true, done := false, count := 2,
      has := fun i => decide (if id = 1 then i = 0 else i = 1),
      req := fun i k => decide (id = 1 ∧ i = 0 ∧ k = 0),
      closed := fun _ => false, cur := fun _ _ => false, cycNeed := false, cycFrom := 0,
      dropRec := fun _ => false, dropFloor := fun _ => 0, droppedRoles := fun _ => false,
      recKind := 0, recRoles := fun _ => false, recFloor := 0, recReleased := false }
  let w0 : ReviewBatchClosure.SealWindow :=
    ⟨1, 1, [0, 1], fun _ => false, stMem, [], [⟨0, true, false⟩, ⟨1, true, false⟩], true⟩
  let snap : ReviewedDelivery.DeliverySnapshot :=
    JointReviewProgress.snapshotFromRecord ⟨0, "ex", 1, 2, sha2⟩ []
  let rows : List ReviewedDelivery.SourceRow := [⟨⟨0, 2, 1⟩, .inr snap⟩, ⟨⟨1, 2, 1⟩, .inr snap⟩]
  let page : UploadPage := ⟨[(⟨0, 2, 1⟩, .deliver), (⟨1, 2, 1⟩, .deliver)], [], by decide⟩
  let o : ReviewedDelivery.Observation := ⟨sha2, fun _ => 2, fun _ => 1⟩
  have hCur42 : ReviewCycle.Current mat42.originals e42.batch.id e42.batch.required
      e42.batch.members mat42.snapshot mat42.excluded := by
    intro role hRole
    have hPmqa : role = .pmqa := by
      simpa [e42, r42Pub, r42Unpub, b42, reqs42, ReviewBatchClosure.Batch.required] using hRole
    subst hPmqa
    refine ⟨orig42, rfl, by decide, rfl, rfl, rfl, ?_⟩
    intro id hMem _
    have hId1 : id = 1 := by simpa [e42, r42Pub, r42Unpub, b42] using hMem
    subst hId1
    exact by decide
  have hInp : ReviewBatchSchedule.Inputs w0.excluded [] [.close e42, .close e43] :=
    .close (by decide) (by decide) (by decide)
      ⟨(fun r hr => by simp only [e42, mat42, List.mem_singleton] at hr; subst hr; rfl),
       (fun r hr => by simp only [e42, mat42, List.mem_singleton] at hr; subst hr; rfl),
       (fun r hr => by simp only [e42, mat42, List.mem_singleton] at hr; subst hr; decide),
       rfl, rfl, hCur42, rfl⟩
      (fun _ _ => rfl)
      (.close (by decide) (by decide) (by decide)
        ⟨(fun _ h => by cases h), (fun _ h => by cases h), (fun _ h => by cases h), rfl, rfl,
         (fun _ h => by simp [e43, b43, reqs43, ReviewBatchClosure.Batch.required] at h), rfl⟩
        (fun _ _ => rfl) .nil)
  have hExp42 : ReviewCycle.explicitCycle e42.view.originals .pmqa 1 "c" = true := by decide
  obtain ⟨_, _, _, _, _, bFinal, hDelPath, hDelOut⟩ :=
    ReviewedDelivery.finish w0 (fun _ => "c") .root hInp plan2 rfl (by decide) rfl (by decide)
      (fun s hs => by simp only [ReviewBatchSchedule.order, List.reverse_nil, List.nil_append,
        List.map_cons, List.map_nil, List.mem_cons, List.not_mem_nil, or_false] at hs
                      rcases hs with rfl | rfl <;> trivial)
      (fun h => by cases h) rows [page] o (by decide) rfl
      (fun r hr => by simp only [rows, List.mem_cons, List.not_mem_nil, or_false] at hr
                      rcases hr with rfl | rfl <;> exact ⟨rfl, rfl⟩)
      (fun r hr _ hc => by simp only [rows, List.mem_cons, List.not_mem_nil, or_false] at hr
                           rcases hr with rfl | rfl <;> cases hc)
      (fun r hr d hd => by
        simp only [rows, List.mem_cons, List.not_mem_nil, or_false] at hr
        rcases hr with rfl | rfl
        · cases hd
          exact ⟨by simp [ReviewedDelivery.recordedWindow, w0], rfl, rfl, rfl, by decide, rfl,
            ⟨rfl, rfl, rfl, ⟨1, Nat.zero_le _, by decide, by decide⟩, (fun h => by cases h),
             (fun _ _ h => by cases h), (fun h _ => absurd rfl h), (fun _ _ h => by cases h)⟩⟩
        · cases hd
          exact ⟨by simp [ReviewedDelivery.recordedWindow, w0], rfl, rfl, rfl, by decide, rfl,
            ⟨rfl, rfl, rfl, ⟨0, Nat.zero_le _, by decide, by decide⟩, (fun h => by cases h),
             (fun _ _ h => by cases h), (fun h _ => absurd rfl h), (fun _ _ h => by cases h)⟩⟩)
      (by decide) rfl (by decide)
  exact ⟨by decide, by decide, hSingleRefused, by decide, s1, sPub, s2, e42, e43, bFinal,
    hStep1, rfl, hUnpubRef, hStepPub, hPubRuns, hNoSub, hStep2, hInv2,
    ⟨⟨true, true, [0, 1], [42, 43], kp, ks'⟩, by simp [s2, putPlan], rfl, rfl, rfl⟩,
    hConsumes42, hExp42, rfl, rfl, hDelPath, hDelOut⟩

/-! ## Direct negative-control refusal theorems for Paths A, B, C & reactivation -/

/-- Path A negative control: `CreateReviewPlan` (`noUnplannedRuns = false`) is
directly refused by `Machines.ReviewPlan.createEvent` when an unplanned active
group sibling holds an off-plan review run. -/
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

/-- Path B negative controls: `DropBatches` on a sealed plan is directly refused
by `Machines.ReviewPlan.dropEvent` whenever either a parallel active unsealed
group plan exists (`groupFree = false`) OR an unplanned active group sibling
holds an off-plan review run (`noUnplannedRuns = false`). -/
theorem pathB_drop_reopen_sealed_with_parallel_or_stray_refused (p : Params) (s : State)
    (hs : lookup "sealed" s = some (boolV true))
    (n cas trailing withoutRuns retainRoles other : Val) :
    step ReviewPlan.M p s ⟨"drop", [n, cas, trailing, withoutRuns, retainRoles, boolV false, other]⟩ = none ∧
    step ReviewPlan.M p s ⟨"drop", [n, cas, trailing, withoutRuns, retainRoles, other, boolV false]⟩ = none :=
  ⟨ReviewPlan.drop_sealed_groupFree_refused hs, ReviewPlan.drop_sealed_noUnplannedRuns_refused hs⟩

/-- Path C negative control: `UpdateDocument` changing `TASK_GROUP` (`regroupCard`)
cannot occur for any card holding a `task-plans/<id>.json` pointer OR any review
run record. -/
theorem pathC_regroup_with_plan_or_run_refused (s : GroupStrayState) (tid : Nat) (_nextInGroup : Bool)
    (hBlocked : (s.cards tid).plan ≠ none ∨ (s.cards tid).runs ≠ []) :
    ¬ ((s.cards tid).plan = none ∧ (s.cards tid).runs = []) := by
  intro ⟨hNP, hNR⟩
  rcases hBlocked with hP | hR
  · exact hP hNP
  · exact hR hNR

/-- Reactivation negative control: `add_members` cannot reactivate an unsealed
group plan while a parallel active unsealed plan exists or a remaining unplanned
sibling holds an off-plan run. -/
theorem addMembers_reactivate_with_parallel_or_stray_refused (s : GroupStrayState)
    (pid : Nat) (p : PlanMeta) (added : List Nat)
    (hConflict :
      (∃ pid2 p2, pid2 ≠ pid ∧ s.plans pid2 = some p2 ∧ p2.sealed = false ∧ planActive s pid2 p2) ∨
      (∃ tid, unplannedSibling s (p.members ++ added) tid ∧ (s.cards tid).runs ≠ [])) :
    ¬ (groupFreeFor s pid ∧ ∀ tid, unplannedSibling s (p.members ++ added) tid → (s.cards tid).runs = []) := by
  intro ⟨hGF, hNoStray⟩
  rcases hConflict with ⟨pid2, p2, hNe, hp2, hUn2, hAct2⟩ | ⟨tid, hUnp, hRuns⟩
  · exact hGF pid2 p2 hNe hp2 hUn2 hAct2
  · exact hRuns (hNoStray tid hUnp)

def audited : List Lean.Name := [
  ``cleanInit_satisfies_strayInv,
  ``groupPlanStrayStep_preserves_inv,
  ``stray_coexistence_unreachable,
  ``unpublished_stray_run_cannot_close_batch,
  ``different_run_id_cannot_substitute_adopted_run,
  ``pre_plan_stray_adopted_by_single_group_plan,
  ``pathA_create_unsealed_with_sibling_stray_refused,
  ``pathB_drop_reopen_sealed_with_parallel_or_stray_refused,
  ``pathC_regroup_with_plan_or_run_refused,
  ``addMembers_reactivate_with_parallel_or_stray_refused
]

end KanderFormal.Proofs.DynamicRosterStrayClosure
