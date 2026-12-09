import KanderFormal.Proofs.ReviewBatchDispositions
import KanderFormal.Proofs.ReviewConclusion
import KanderFormal.Proofs.ReviewCycle
import KanderFormal.Proofs.ReviewObligationModel
import KanderFormal.Proofs.NormalGroup
import KanderFormal.EvalLemmas

/-! Review batch closure in plan order. A batch view uses the service's
single-slot aggregate kernel. Closing uses the slot of the batch in the full
plan, with a separate spare slot in the service projection. -/
namespace KanderFormal.Proofs.ReviewBatchClosure
open KanderFormal Machines.ReviewPlan ReviewBatchDispositions

structure Batch where
  id : String
  plan : String
  previous : String
  base : String
  target : String
  revision : Nat
  members : List Nat
  /-- Role names and requirements in canonical key order. -/
  requirements : List (ReviewCycle.Role × String)
  language : String
  deriving DecidableEq

def Batch.required (b : Batch) := b.requirements.filterMap fun (role, requirement) =>
  if requirement = "required" then some role else none

structure Receipt where
  batch : Batch
  verified : Bool
  originals : ReviewCycle.Conclusions

/-- Receipts are read starting with the immediate predecessor. Each verified
closure contains the frozen batch that identifies the next predecessor. -/
def predecessors (b : Batch) : List Receipt → Bool
  | [] => b.previous == ""
  | r :: rs => b.previous != "" &&
      PlanEvidence.accepts "closedBinding" [true, r.batch.id == b.previous,
        r.batch.plan == b.plan, r.batch.target == b.base] &&
      r.verified && predecessors r.batch rs

/-- A damaged closure anywhere on the predecessor chain rejects the read. -/
theorem damaged_history (bad : r ∈ rs) (damaged : r.verified = false) : predecessors b rs = false := by
  induction rs generalizing b with
  | nil => contradiction
  | cons head tail ih =>
    rcases List.mem_cons.mp bad with eq | later
    · subst head; simp [predecessors, damaged]
    · simp [predecessors, ih later (b := head.batch)]

structure ViewRun where
  published : Bool
  lineage : Bool
  assignment : Option ReviewReworkProgress.Run
  ledger : ReviewReworkProgress.Ledger
  original : ReviewCycle.Run

def ViewRun.successful (r : ViewRun) := r.original.successful

def ViewRun.readable (r : ViewRun) :=
  !r.successful || r.assignment.any (ReviewReworkProgress.dispositionsPresent r.ledger)

def batchView : Plan := ⟨false, 1, [false], [false]⟩

def aggregate (runs : List ViewRun) :=
  step reviewPlanMachine (fun _ => 1) batchView.state
    ⟨"aggregate", natV 0 :: ([runs.all (·.published), runs.all (fun r => !r.successful || r.lineage),
      runs.all ViewRun.readable].map boolV)⟩

theorem aggregate_iff (runs : List ViewRun) :
    aggregate runs = some batchView.state ↔
      (∀ r ∈ runs, r.published = true) ∧
      (∀ r ∈ runs, (!r.successful || r.lineage) = true) ∧
      (∀ r ∈ runs, r.readable = true) := by
  simp only [← List.all_eq_true]
  unfold aggregate
  generalize runs.all (·.published) = a
  generalize runs.all (fun r => !r.successful || r.lineage) = b
  generalize runs.all ViewRun.readable = c
  cases a <;> cases b <;> cases c <;> decide

structure Request where
  batchID : String
  revision : Nat
  viewDigest : String
  author : String

/-- Checks produced by the role, Git, current-cycle and plan-copy validators
for this batch. Their correctness is independent of its position in the plan. -/
structure Materials where
  runs : List ViewRun
  digest : String
  conclusions : Bool
  git : Bool
  selected : ReviewCycle.Role → String
  snapshot : Nat → ReviewCycle.Snapshot
  excluded : Nat → Bool
  bound : Bool

def Materials.originals (v : Materials) : ReviewCycle.Conclusions :=
  ⟨v.selected, v.runs.map ViewRun.original⟩

def Materials.current (v : Materials) (b : Batch) :=
  ReviewCycle.accepted v.originals b.id b.required b.members v.snapshot v.excluded

def rawClose (p : Plan) (slot : Nat) (revision digest conclusions git current previous bound : Bool) :=
  step reviewPlanMachine (fun _ => p.closed.length) p.state ⟨"close", natV slot ::
    ([revision, digest, conclusions, git, current, previous, bound].map boolV)⟩

def closeWithPrevious (p : Plan) (slot : Nat) (previous : Bool) (b : Batch) (v : Materials) (r : Request) := do
  let _ ← aggregate v.runs
  guard (ReviewConclusion.accepts "closeRequest" [r.batchID == b.id, r.revision == b.revision,
    r.viewDigest == v.digest, ReviewAdvanceEvidence.nonblank r.author])
  rawClose p slot (r.batchID == b.id && r.revision == b.revision) (r.viewDigest == v.digest)
    v.conclusions v.git (v.current b) previous v.bound

def close (p : Plan) (slot : Nat) (history : List Receipt) (b : Batch) (v : Materials) (r : Request) :=
  closeWithPrevious p slot (predecessors b history) b v r

def mark (p : Plan) (slot : Nat) : Plan := {p with closed := p.closed.set slot true}

private theorem fieldClosed : reviewPlanMachine.fieldTy "closed" =
    some (.arr "maxBatch" (.scalar .bool)) := rfl

theorem close_slot (p : Plan) (slot : Nat) (inCount : slot < p.count)
    (limit : p.count ≤ p.closed.length) (unclosed : p.closed[slot]? = some false) :
    rawClose p slot true true true true true true true = some (mark p slot).state := by
  have inside := Nat.lt_of_lt_of_le inCount limit
  simp [rawClose, step, ReviewPlan.find_close, closeEvent, closeFacts, atArg, boolArgs, openAt, andE,
    f, a, lt, count, notE, tt, allArgs, bindArgs, Ty.conforms, STy.conforms, natV, boolV,
    Nat.le_of_lt inside, Plan.state, lookup, eval, evalCmp, arrGet, boolNot, boolAnd, inCount,
    evalAssigns, arrPut, inside, fieldClosed, applyUpdates, mark, List.map_set]
  constructor
  · simpa [inside] using unclosed
  · intro v hv
    change v ∈ (p.closed.map boolV).set slot (boolV true) at hv
    rw [← List.map_set] at hv
    obtain ⟨v, _, rfl⟩ := List.mem_map.mp hv
    rfl

/-- Slots outside the active count may remain open, including the spare slot
in the board's kernel projection. Every actual batch must be closed. -/
theorem closed_query (p : Plan) (sealed : p.sealed = true)
    (complete : ∀ i, i < p.count → p.closed[i]? = some true) :
    NormalGroup.closed p.state = true := by
  let params : Params := fun key => if key == "maxRev" then 3 else 1
  let env : Env := ⟨reviewPlanMachine, params, p.state, [], []⟩
  let body := notE (.aget (f "closed") (.bvar 0))
  have seen : eval env (.any (nat 0) count body) =
      some (boolV ((indexRange 0 p.count).any fun _ => false)) := by
    apply eval_any (g := fun _ => false) (by rfl) (by rfl)
    intro i _ hi
    have h := complete i hi
    simp [env, body, notE, f, Plan.state, eval, lookup, arrGet, h, boolV, natV, boolNot]
  have all : eval env (notE (.any (nat 0) count body)) = some (boolV true) := by
    have none : ((indexRange 0 p.count).any fun _ => false) = false := by
      apply Bool.eq_false_iff.mpr
      simp
    simpa [notE, none] using eval_not seen
  have q : (((reviewPlanMachine.queries.find? (fun q => q.name == "allClosed")).bind
      (evalQuery reviewPlanMachine params p.state)) == some (boolV true)) = true := by
    change (eval env (notE (.any (nat 0) count body)) == _) = true
    simp [all]
  have h : (lookup "sealed" p.state == some (boolV true)) = true := by simp [Plan.state, lookup, sealed]
  change ((true && (lookup "sealed" p.state == some (boolV true))) &&
    (((reviewPlanMachine.queries.find? (fun q => q.name == "allClosed")).bind
      (evalQuery reviewPlanMachine params p.state)) == some (boolV true))) = true
  rw [h, q]
  rfl

def sealPlan (p : Plan) (cas assigned noDrop covered : Bool) :=
  step reviewPlanMachine (fun _ => p.closed.length) p.state
    ⟨"seal", [cas, assigned, noDrop, covered].map boolV⟩

theorem seal_open (p : Plan) (openPlan : p.sealed = false) :
    sealPlan p true true true true = some ({p with sealed := true}.state) := by
  simp [sealPlan, step, ReviewPlan.find_seal, sealEvent, boolArgs, andE, f, a, notE, tt, allArgs,
    bindArgs, Ty.conforms, STy.conforms, boolV, Plan.state, lookup, eval, boolNot, boolAnd,
    openPlan, evalAssigns]
  rfl

/-- The next batch names the previous receipt in the same plan at the exact
base commit. A root names no predecessor. IDs are unique on the path. -/
def Linked (b : Batch) (history : List Receipt) : Prop :=
  b.id ≠ "" ∧ (∀ r ∈ history, r.batch.id ≠ b.id) ∧
    match history with
    | [] => b.previous = ""
    | r :: _ => b.previous = r.batch.id ∧ b.plan = r.batch.plan ∧ b.base = r.batch.target

inductive History : List Receipt → Prop
  | root : History []
  | record (h : History rs) (link : Linked b rs) (originals : ReviewCycle.Conclusions) : History (⟨b, true, originals⟩ :: rs)

private theorem read_history (h : History rs) (link : Linked b rs) : predecessors b rs = true := by
  induction h generalizing b with
  | root => simp [predecessors, link.2.2]
  | @record rs prev _ prevLink originals ih =>
    obtain ⟨id, plan, base⟩ := link.2.2
    have nonempty := prevLink.1
    have bound : PlanEvidence.accepts "closedBinding" [true, true, true, true] = true := by decide
    simp [predecessors, id, plan, base, bound, nonempty, ih prevLink]

structure Entry where
  batch : Batch
  view : Materials
  author : String

def Entry.request (e : Entry) : Request := ⟨e.batch.id, e.batch.revision, e.view.digest, e.author⟩

def Entry.receipt (e : Entry) : Receipt := ⟨e.batch, true, e.view.originals⟩

structure Validated (b : Batch) (v : Materials) : Prop where
  published : ∀ r ∈ v.runs, r.published = true
  lineage : ∀ r ∈ v.runs, (!r.successful || r.lineage) = true
  assigned : ∀ r ∈ v.runs, r.readable = true
  conclusions : v.conclusions = true
  git : v.git = true
  current : ReviewCycle.Current v.originals b.id b.required b.members v.snapshot v.excluded
  bound : v.bound = true

inductive Inputs : List Receipt → List Entry → Prop
  | nil : Inputs rs []
  | cons (link : Linked e.batch rs) (author : ReviewAdvanceEvidence.nonblank e.author = true) (localChecks : Validated e.batch e.view)
      (tail : Inputs (e.receipt :: rs) es) : Inputs rs (e :: es)

inductive Closures : Plan → List Receipt → List Entry → Plan → Prop
  | stop : Closures p rs [] p
  | record (accepted : close p rs.length rs e.batch e.view e.request = some (mark p rs.length).state)
      (rest : Closures (mark p rs.length) (e.receipt :: rs) es final) :
      Closures p rs (e :: es) final

theorem capacity_preserved (path : Closures p rs es final) : final.closed.length = p.closed.length := by
  induction path with
  | stop => rfl
  | record _ _ ih => simpa [mark] using ih

/-- After any verified prefix, the remaining regular batches close in order.
Their publications, per-assignment ledgers and local close validations must
hold. Predecessor closure is derived from the receipts produced on the path. -/
theorem close_remaining {rs : List Receipt} {es : List Entry} (history : History rs)
    (inputs : Inputs rs es) (p : Plan) (count : p.count = rs.length + es.length)
    (room : p.count < p.closed.length) (prefixSlots : ∀ i, i < p.count →
      p.closed[i]? = some (decide (i < rs.length))) :
    ∃ final, Closures p rs es final ∧ final.sealed = p.sealed ∧
      final.count = p.count ∧ final.touched = p.touched ∧
      (∀ i, i < final.count → final.closed[i]? = some true) := by
  induction inputs generalizing p with
  | @nil rs =>
    refine ⟨p, .stop, rfl, rfl, rfl, fun i hi => ?_⟩
    simp only [List.length_nil, Nat.add_zero] at count
    simpa [show i < rs.length by omega] using prefixSlots i hi
  | @cons rs es e link author valid tail ih =>
    have inside : rs.length < p.count := by simp at count; omega
    have wasOpen : p.closed[rs.length]? = some false := by simpa using prefixSlots _ inside
    have act := close_slot p rs.length inside (Nat.le_of_lt room) wasOpen
    have view := (aggregate_iff e.view.runs).2 ⟨valid.published, valid.lineage, valid.assigned⟩
    have accepted : close p rs.length rs e.batch e.view e.request = some (mark p rs.length).state := by
      simpa [close, closeWithPrevious, guard, Entry.request, view, ReviewConclusion.close_request, author, valid.conclusions, valid.git, Materials.current, ReviewCycle.accepted_iff.mpr valid.current, valid.bound,
        read_history history link] using act
    obtain ⟨final, actions, sealed, size, touched, complete⟩ :=
      ih (.record history link e.view.originals) (mark p rs.length) (by simp only [mark, List.length_cons] at count ⊢; omega)
        (by simpa [mark] using room) (by
          intro i hi
          change i < p.count at hi
          change (p.closed.set rs.length true)[i]? = _
          by_cases eq : rs.length = i
          · subst i
            simp [Nat.lt_trans inside room]
          · simp [eq, prefixSlots i hi]
            omega)
    exact ⟨final, .record accepted actions, sealed, size, touched, complete⟩

structure Debt where
  member : Nat
  roles : List (Fin 2)
  fromBatch : Nat

structure Peer where
  id : Nat
  pointed : Bool
  terminal : Bool

structure SealWindow where
  revision : Nat
  expected : Nat
  memberIDs : List Nat
  excluded : Nat → Bool
  member : Nat → ReviewObligation.St
  debts : List Debt
  peers : List Peer
  copiesIntact : Bool

/-- `sealFacts` ignores excluded members. The obligation model proves
`assignedS` and `dropOwedR` equal to the generated queries. A persisted drop
is tested alone using its own roles and floor. The peers are the scanned group
members (empty when the plan has no common group). -/
def assigned (w : SealWindow) :=
  w.memberIDs.all fun id => w.excluded id || ReviewObligation.assignedS (w.member id)

def dropClear (w : SealWindow) (d : Debt) :=
  let isolated := {w.member d.member with
    dropRec := fun role => d.roles.any (fun r => r.val == role), dropFloor := fun _ => d.fromBatch}
  w.excluded d.member || !d.roles.any (fun r => ReviewObligation.dropOwedR isolated false r)

def covered (w : SealWindow) (p : Peer) := p.pointed || !PlanEvidence.accepts "uncovered"
  [w.memberIDs.contains p.id, p.terminal, w.excluded p.id]

def shape := run reviewPlanMachine (fun _ => 0) (initial reviewPlanMachine (fun _ => 0))
  ⟨"extend", [false, false, true, false, false, false, false, false, false].map boolV⟩

def admit (p : Plan) (cas : Bool) := step reviewPlanMachine (fun _ => p.closed.length) p.state
  ⟨"admit", [cas, false, false, false].map boolV⟩

def finishSeal (p : Plan) (w : SealWindow) := do
  if p.sealed then return p.state
  guard shape.2
  let _ ← admit p (w.expected == w.revision)
  guard w.copiesIntact
  let sealed ← sealPlan p true (assigned w) (w.debts.all (dropClear w)) (w.peers.all (covered w))
  guard (ReviewAdvanceEvidence.revisionWritable w.revision)
  return sealed

structure CanSeal (w : SealWindow) : Prop where
  cas : w.expected = w.revision
  capacity : w.revision + 1 < 2^64
  copies : w.copiesIntact = true
  memberAssigned : ∀ id ∈ w.memberIDs, w.excluded id = false → ReviewObligation.assignedS (w.member id) = true
  debtsCovered : ∀ d ∈ w.debts, dropClear w d = true
  peersCovered : ∀ p ∈ w.peers, p.pointed = false → w.memberIDs.contains p.id = false →
    p.terminal = true ∨ w.excluded p.id = true

private theorem admit_open (p : Plan) (h : p.sealed = false) : admit p true = some p.state := by
  simp [admit, step, ReviewPlan.find_admit, admitEvent, boolArgs, andE, orE, f, a, notE,
    bindArgs, Ty.conforms, STy.conforms, boolV, Plan.state, lookup, eval, boolNot, boolOr,
    boolAnd, h, evalAssigns, applyUpdates]

theorem finish_seal (p : Plan) (w : SealWindow) (ready : p.sealed = false → CanSeal w) :
    finishSeal p w = some ({p with sealed := true}.state) := by
  cases h : p.sealed with
  | true => simp [finishSeal, h, Plan.state]
  | false =>
    have ok := ready h
    have shapeOK : shape.2 = true := by decide
    have allAssigned : assigned w = true := by
      apply List.all_eq_true.mpr
      intro id included
      cases ex : w.excluded id <;> simp_all [ok.memberAssigned]
    have allPeers : w.peers.all (covered w) = true := by
      apply List.all_eq_true.mpr
      intro peer hp
      rw [covered, PlanEvidence.active_uncovered]
      cases pt : peer.pointed <;> cases list : w.memberIDs.contains peer.id
      · rcases ok.peersCovered peer hp pt list with ht | hx <;> simp_all
      all_goals rfl
    have cap := ok.capacity
    have room : ReviewAdvanceEvidence.revisionWritable w.revision = true := by
      rw [ReviewAdvanceEvidence.revision_writable _ (by omega)]
      exact decide_eq_true cap
    simp [finishSeal, guard, h, shapeOK, ok.cas, admit_open p h, ok.copies, allAssigned,
      List.all_eq_true.mpr ok.debtsCovered, allPeers, seal_open p h, room]

/-- The closed-plan condition used by group reservation follows from the
ordered close commands and the standalone seal or an existing seal. -/
theorem reach_closed_plan (history : History rs) (inputs : Inputs rs es) (p : Plan) (w : SealWindow)
    (count : p.count = rs.length + es.length) (room : p.count < p.closed.length)
    (slots : ∀ i, i < p.count → p.closed[i]? = some (decide (i < rs.length)))
    (ready : p.sealed = false → CanSeal w) :
    ∃ final, Closures p rs es final ∧ ∃ result,
      finishSeal final w = some result ∧ NormalGroup.closed result = true := by
  obtain ⟨final, path, sealed, _, _, all⟩ := close_remaining history inputs p count room slots
  exact ⟨final, path, _, finish_seal final w (sealed ▸ ready), closed_query {final with sealed := true} rfl all⟩

end KanderFormal.Proofs.ReviewBatchClosure
