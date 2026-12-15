import KanderFormal.Proofs.IssueAssessment
import KanderFormal.Proofs.IssueResultDecision
import KanderFormal.Proofs.IssueResultSpecs

namespace KanderFormal.Proofs.IssueDecisionProgress
open KanderFormal

structure Consent where
  version : String
  yes : Bool
  reference : String
  deriving DecidableEq

structure Entry where
  consent : Consent
  status : Fin 8

structure Observation where
  token : String
  version : String
  closed : Bool

def current (o : Observation) (history : List Entry) :=
  (history.filter (fun d => decide (d.consent.version = o.version))).map fun d => d.status.val

private theorem current_status (o : Observation) (history : List Entry) :
    ∀ d ∈ current o history, d < 8 := fun _ hd =>
  let ⟨e, _, he⟩ := List.mem_map.mp hd; he ▸ e.status.isLt

def scan (p : Params) (o : Observation) (history : List Entry) (reconsider newNo : Bool) :=
  IssueResultDecision.visitAll p reconsider newNo (IssueResultDecision.enc ⟨0, 0, 0⟩) (current o history)

theorem scan_current (p : Params) (o : Observation) (history : List Entry) (reconsider newNo : Bool) :
    scan p o history reconsider newNo =
      some (IssueResultDecision.enc ⟨0, IssueResultDecision.scanAcc reconsider newNo 0 (current o history), 0⟩) :=
  IssueResultDecision.visitAll_enc p _ _ _ _ (by decide) (current_status o history)

def isUnicodeSpace (c : Char) : Bool :=
  let n := c.val.toNat
  n == 0x09 || n == 0x0A || n == 0x0B || n == 0x0C || n == 0x0D || n == 0x20 ||
  n == 0x85 || n == 0xA0 || n == 0x1680 || (0x2000 ≤ n && n ≤ 0x200A) ||
  n == 0x2028 || n == 0x2029 || n == 0x202F || n == 0x205F || n == 0x3000

def consentRefKey (ref : String) : String :=
  String.ofList ((ref.toList.dropWhile isUnicodeSpace).reverse.dropWhile isUnicodeSpace).reverse

structure Request where
  token : String
  yes : Bool
  reference : String
  reconsider : Bool

def authorize (p : Params) (x : IssueResult.Rq) (digestOk : Bool) (o : Observation)
    (history : List Entry) (request : Request) (id : Nat) : Option (State × State) := do
  guard (IssueAssessment.accepts "currentObservation" [decide (request.token = o.token)] = true)
  let visited ← scan p o history request.reconsider (!request.yes)
  let some (.scalar (.enum acc)) := lookup "acc" visited | none
  let fields := IssueAssessment.accepts "decisionFields" [request.yes, !request.yes, !(consentRefKey request.reference).isEmpty]
  let updated ← step IssueResult.M p (IssueResult.enc x)
    ⟨"decide", [boolV digestOk, boolV o.closed, enumV acc, boolV fields]⟩
  let added ← step IssueResultDecision.M p (IssueResultDecision.enc ⟨0, 0, 0⟩)
    ⟨if request.yes then "appendYes" else "appendNo", [natV id]⟩
  return (updated, added)

private theorem fields (yes ref : Bool) :
    IssueAssessment.accepts "decisionFields" [yes, !yes, ref] = ref := by
  cases yes <;> cases ref <;> decide

theorem changed_snapshot_refused (p : Params) (x : IssueResult.Rq) (digestOk : Bool)
    (o : Observation) (history : List Entry) (q : Request) (id : Nat) (changed : q.token ≠ o.token) :
    authorize p x digestOk o history q id = none := by simp [authorize, IssueAssessment.current_observation, guard, changed]

private theorem lookupAcc (x : IssueResultDecision.Rq) :
    lookup "acc" (IssueResultDecision.enc x) = some (.scalar (.enum x.acc)) := rfl

private theorem lookupStatus (x : IssueResultDecision.Rq) :
    lookup "ds" (IssueResultDecision.enc x) = some (.scalar (.enum x.ds)) := rfl

theorem fresh_decision_appends (p : Params) (x : IssueResult.Rq) (o : Observation)
    (history : List Entry) (q : Request) (id : Nat)
    (published : x.st = 2 ∨ x.st = 3) (full : x.full = true) (room : x.nd+1 ≤ p "maxN")
    (fresh : q.token = o.token) (opened : o.closed = false) (ref : (consentRefKey q.reference).isEmpty = false)
    (identity : id ≠ 0) (bound : id ≤ p "maxId")
    (prior : ∀ d ∈ current o history, IssueResultDecision.cls d q.reconsider (!q.yes) = 0) :
    authorize p x true o history q id =
      some (IssueResult.enc { x with nd := x.nd+1 },
        IssueResultDecision.enc ⟨if q.yes then 2 else 1, 0, id⟩) := by
  have zero := (IssueResultDecision.scan_open_iff _ _ _).2 prior
  simp only [authorize, IssueAssessment.current_observation, scan_current, zero, fields]
  cases yes : q.yes <;>
    simp [lookupAcc, guard, fresh, ref, opened, IssueResult.step_decide, full, room, published,
      IssueResultDecision.step_appendNo, IssueResultDecision.step_appendYes, bound, identity]

def reconcile (p : Params) (o : Observation) (e : Entry) : Entry :=
  let result := step IssueResultDecision.M p (IssueResultDecision.enc ⟨e.status.val, 0, 0⟩)
    ⟨"reconcile", [boolV o.closed, boolV (decide (o.version = e.consent.version))]⟩
  { e with status := match result.bind (lookup "ds") with
    | some (.scalar (.enum ds)) => if h : ds < 8 then ⟨ds, h⟩ else e.status
    | _ => e.status }

theorem reconcile_status (p : Params) (o : Observation) (e : Entry) :
    (reconcile p o e).status.val =
      if e.status.val = 2 ∧ (o.closed = true ∨ o.version ≠ e.consent.version)
      then (if o.closed then 4 else 5) else e.status.val := by
  by_cases pending : e.status.val = 2 <;> cases closed : o.closed <;> by_cases same : o.version = e.consent.version <;>
    simp [reconcile, IssueResultDecision.step_reconcile, pending, closed, same, lookupStatus] <;> rfl

theorem consent_history_preserved (p : Params) (observations : List Observation) (history : List Entry) :
    (observations.foldl (fun h o => h.map (reconcile p o)) history).map Entry.consent = history.map Entry.consent := by
  induction observations generalizing history with
  | nil => rfl
  | cons o _ ih => simp only [List.foldl_cons, ih, List.map_map]; exact List.map_congr_left (fun _ _ => rfl)

theorem appended_effect (yes : Bool) :
    IssueAssessment.accepts "closeAfterAppend" [yes, decide ((if yes then 2 else 1 : Nat) = 2)] = yes := by
  cases yes <;> decide

theorem open_uncertain_stays (p : Params) (e : Entry) (pending : e.status.val = 2)
    (history : List Observation) (stable : ∀ o ∈ history, o.closed = false ∧ o.version = e.consent.version) :
    history.foldl (fun d o => reconcile p o d) e = e := by
  induction history with
  | nil => rfl
  | cons o _ ih =>
    obtain ⟨opened, same⟩ := stable o (by simp)
    have stays : reconcile p o e = e := by cases e; simp_all [reconcile, IssueResultDecision.step_reconcile]
    simpa [List.foldl, stays] using ih (fun a ha => stable a (by simp [ha]))

def saveDecision (p : Params) (x : IssueResult.Rq) (digestOk : Bool) (o : Observation)
    (history : List Entry) (q : Request) (id : Nat) : Option (List Entry × Bool) := do
  let (_, appended) ← authorize p x digestOk o history q id
  let some (.scalar (.enum status)) := lookup "ds" appended | none
  if h : status < 8 then
    let entry : Entry := ⟨⟨o.version, q.yes, q.reference⟩, ⟨status, h⟩⟩
    return (history ++ [entry], IssueAssessment.accepts "closeAfterAppend" [entry.consent.yes, decide (entry.status.val = 2)])
  else none

def freshEntry (o : Observation) (q : Request) : Entry :=
  ⟨⟨o.version, q.yes, q.reference⟩, if q.yes then 2 else 1⟩

theorem fresh_effect (p : Params) (x : IssueResult.Rq) (o : Observation)
    (history : List Entry) (q : Request) (id : Nat)
    (published : x.st = 2 ∨ x.st = 3) (full : x.full = true) (room : x.nd+1 ≤ p "maxN")
    (fresh : q.token = o.token) (opened : o.closed = false) (ref : (consentRefKey q.reference).isEmpty = false)
    (identity : id ≠ 0) (bound : id ≤ p "maxId")
    (prior : ∀ d ∈ current o history, IssueResultDecision.cls d q.reconsider (!q.yes) = 0) :
    saveDecision p x true o history q id = some (history ++ [freshEntry o q], q.yes) := by
  unfold saveDecision
  rw [fresh_decision_appends p x o history q id published full room fresh opened ref identity bound prior]
  cases yes : q.yes <;> simp [lookupStatus, yes, freshEntry, IssueAssessment.close_after_append]

theorem observed_close_settles (p : Params) (issued observed : Observation) (q : Request)
    (yes : q.yes = true) (closed : observed.closed = true) :
    (reconcile p observed (freshEntry issued q)).status.val = 4 ∧
    (reconcile p observed (freshEntry issued q)).consent = ⟨issued.version, true, q.reference⟩ :=
  ⟨by simp [reconcile_status, freshEntry, yes, closed], by change (freshEntry issued q).consent = _; simp [freshEntry, yes]⟩

theorem reopened_excludes_old (p : Params) (issued observed : Observation) (q : Request)
    (yes : q.yes = true) (opened : observed.closed = false) (changed : issued.version ≠ observed.version) :
    (reconcile p observed (freshEntry issued q)).status.val = 5 ∧
    current observed [reconcile p observed (freshEntry issued q)] = [] :=
  ⟨by simp [reconcile_status, freshEntry, yes, opened, Ne.symm changed],
   by change (List.filter (fun d : Entry => decide (d.consent.version = observed.version))
        [reconcile p observed (freshEntry issued q)]).map _ = []
      simp [reconcile, freshEntry, changed]⟩

theorem blocker_forbids_append (p : Params) (x : IssueResult.Rq) (digestOk : Bool) (o : Observation)
    (history : List Entry) (q : Request) (id : Nat) (status : Nat) (member : status ∈ current o history)
    (blocks : IssueResultDecision.cls status q.reconsider (!q.yes) ≠ 0) :
    authorize p x digestOk o history q id = none := by
  have stopped : IssueResultDecision.scanAcc q.reconsider (!q.yes) 0 (current o history) ≠ 0 :=
    fun openScan => blocks (((IssueResultDecision.scan_open_iff _ _ _).1 openScan) status member)
  by_cases fresh : q.token = o.token
  · simp [authorize, IssueAssessment.current_observation, scan_current, fresh, guard, lookupAcc,
      IssueResult.step_decide, stopped]
  · exact changed_snapshot_refused p x digestOk o history q id fresh

theorem already_closed_returns_original (p : Params) (x : IssueResult.Rq)
    (published : x.st = 2 ∨ x.st = 3) (full : x.full = true) :
    step IssueResult.M p (IssueResult.enc x) ⟨"keep", [boolV true, boolV true, enumV 0]⟩ =
      some (IssueResult.enc x) := by simp [IssueResult.step_keep, published, full]

theorem repeat_no_returns_original (p : Params) (x : IssueResult.Rq) (o : Observation)
    (history : List Entry) (opened : o.closed = false)
    (first : (current o history).find? (fun d => decide (IssueResultDecision.cls d false true ≠ 0)) = some 1)
    (published : x.st = 2 ∨ x.st = 3) (full : x.full = true) :
    scan p o history false true = some (IssueResultDecision.enc ⟨0, 4, 0⟩) ∧
    step IssueResult.M p (IssueResult.enc x) ⟨"keep", [boolV true, boolV o.closed, enumV 4]⟩ =
      some (IssueResult.enc x) :=
  ⟨by rw [scan_current, IssueResultDecision.scanAcc_first, first]; rfl,
   by simp [opened, IssueResult.step_keep, published, full]⟩

end KanderFormal.Proofs.IssueDecisionProgress
