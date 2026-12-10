import KanderFormal.Proofs.HostRegistrySteps

/-
Safety theorems, strict online-window proofs, eviction total-order and
unique-minimum proofs, multi-host registry uniqueness/rollback/boundedness
model, and negative controls for `HostRegistry`.

External TCB assumptions:
- Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
  `Quot.sound`).
- Go emitter correspondence compensated by differential vectors (`depth ≥ 4`).
- Mutual exclusion of `s.hosts.mu`, atomic `hosts.json` persistence, and a
  monotonic server clock (`s.now()`).
-/
namespace KanderFormal.Proofs.HostRegistry

open KanderFormal KanderFormal.Machines.HostRegistry KanderFormal.Proofs.Scalar

/-! ## Machine-level safety theorems -/

private theorem boolAnd_false_left (b : Option Val) :
    (b.bind fun y => boolAnd (boolV false) y) ≠ some (boolV true) := by
  cases b with
  | none => simp
  | some v => cases v with
    | scalar s => cases s with
      | bool bb => cases bb <;> simp [boolAnd, boolV]
      | enum _ | nat _ => simp [boolAnd, boolV]
    | map _ | set _ | arr _ => simp [boolAnd, boolV]

private theorem boolAnd_not_true_right (a b : Option Val) (hb : b ≠ some (boolV true)) :
    (a.bind fun x => b.bind fun y => boolAnd x y) ≠ some (boolV true) := by
  cases a with
  | none => simp
  | some va =>
    cases b with
    | none => simp
    | some vb =>
      cases va with
      | scalar sa =>
        cases sa with
        | bool ba =>
          cases vb with
          | scalar sb =>
            cases sb with
            | bool bb =>
              cases ba <;> cases bb
              · simp [boolAnd, boolV]
              · simp [boolAnd, boolV]
              · simp [boolAnd, boolV]
              · exact absurd rfl hb
            | enum _ | nat _ => simp [boolAnd, boolV]
          | map _ | set _ | arr _ => simp [boolAnd, boolV]
        | enum _ | nat _ => simp [boolAnd, boolV]
      | map _ | set _ | arr _ => simp [boolAnd, boolV]

/-- A heartbeat whose hostname another client ID already uses is always refused
and leaves the kernel state unchanged. -/
theorem name_conflict_refused_unchanged (pr : Params) (s : State)
    (sameWorker inPrunedRecent : Bool) (prunedCount : Nat) :
    let e : Event := ⟨"beginHeartbeat", [boolV true, boolV sameWorker, boolV inPrunedRecent, natV prunedCount]⟩
    step M pr s e = none ∧ run M pr s e = (s, false) := by
  have hs : step M pr s ⟨"beginHeartbeat", [boolV true, boolV sameWorker, boolV inPrunedRecent, natV prunedCount]⟩ = none := by
    cases h : step M pr s ⟨"beginHeartbeat", [boolV true, boolV sameWorker, boolV inPrunedRecent, natV prunedCount]⟩ with
    | none => rfl
    | some s' =>
      exfalso
      obtain ⟨ev, args, -, hev, hargs, hguard, -, -⟩ := step_accepted h
      rw [find_begin] at hev; cases hev
      obtain ⟨v1, vs1, a1, hv1, -, hb1, ha1⟩ := bindArgs_cons hargs
      cases hv1
      obtain ⟨v2, vs2, a2, hv2, -, hb2, ha2⟩ := bindArgs_cons hb1
      cases hv2
      obtain ⟨v3, vs3, a3, hv3, -, hb3, ha3⟩ := bindArgs_cons hb2
      cases hv3
      obtain ⟨v4, vs4, a4, hv4, -, hb4, ha4⟩ := bindArgs_cons hb3
      cases hv4
      obtain ⟨-, ha5⟩ := bindArgs_nil hb4
      subst ha5; subst ha4; subst ha3; subst ha2; subst ha1
      simp only [beginHeartbeatEvent, andE, notE, a, eval, lookup, boolV] at hguard
      exact boolAnd_not_true_right _ _ (boolAnd_false_left _) hguard
  exact ⟨hs, by simp [run, hs]⟩

/-- Necessary and sufficient condition for newly triggering `client_id_conflict`:
an accepted `beginHeartbeat` triggers a new conflict iff the host was already
registered, the incoming `workerID` is still in the pruned online-window recent
set, and it differs from the current `previous.WorkerID`. -/
theorem replaced_worker_conflict_iff {pr : Params} {x y : HSt}
    (hrc : x.recentCount ≤ pr "maxRecent")
    {nu sw ir : Bool} {pc : Nat}
    (h : step M pr (enc x) ⟨"beginHeartbeat", [boolV nu, boolV sw, boolV ir, natV pc]⟩ = some (enc y)) :
    y.conflictTriggered = true ↔ x.found = true ∧ ir = true ∧ sw = false := by
  rw [step_beginHeartbeat pr x hrc] at h
  split at h
  · have hy := enc_inj (Option.some.inj h).symm
    subst hy
    cases hxf : x.found <;> cases ir <;> cases sw <;> simp [beginNextState, hxf]
  · cases h

/-- A heartbeat from the same `workerID` never newly triggers a conflict and
preserves `conflictActive`. -/
theorem same_worker_no_new_conflict {pr : Params} {x y : HSt}
    (hrc : x.recentCount ≤ pr "maxRecent") {nu ir : Bool} {pc : Nat}
    (h : step M pr (enc x) ⟨"beginHeartbeat", [boolV nu, boolV true, boolV ir, natV pc]⟩ = some (enc y)) :
    y.conflictTriggered = false ∧ y.conflictActive = (x.found && x.conflictActive) := by
  rw [step_beginHeartbeat pr x hrc] at h
  split at h
  · have hy := enc_inj (Option.some.inj h).symm
    subst hy
    simp [beginNextState]
  · cases h

/-- A heartbeat from a worker not in the pruned online-window set (either a new
restarted worker or a replaced worker returning after `≥ HostOnlineWindow`)
never newly triggers a conflict and preserves `conflictActive`. -/
theorem new_worker_no_new_conflict {pr : Params} {x y : HSt}
    (hrc : x.recentCount ≤ pr "maxRecent") {nu sw : Bool} {pc : Nat}
    (h : step M pr (enc x) ⟨"beginHeartbeat", [boolV nu, boolV sw, boolV false, natV pc]⟩ = some (enc y)) :
    y.conflictTriggered = false ∧ y.conflictActive = (x.found && x.conflictActive) := by
  rw [step_beginHeartbeat pr x hrc] at h
  split at h
  · have hy := enc_inj (Option.some.inj h).symm
    subst hy
    simp [beginNextState]
  · cases h

/-- The first heartbeat of an unregistered host never triggers a conflict. -/
theorem unregistered_no_new_conflict {pr : Params} {x y : HSt}
    (hrc : x.recentCount ≤ pr "maxRecent") (hxf : x.found = false) {nu sw ir : Bool} {pc : Nat}
    (h : step M pr (enc x) ⟨"beginHeartbeat", [boolV nu, boolV sw, boolV ir, natV pc]⟩ = some (enc y)) :
    y.conflictTriggered = false ∧ y.conflictActive = false := by
  rw [step_beginHeartbeat pr x hrc] at h
  split at h
  · have hy := enc_inj (Option.some.inj h).symm
    subst hy
    simp [beginNextState, hxf]
  · cases h

/-- In every reachable state, both current and rollback `recentCount` stay
within `maxRecent`. -/
theorem recent_count_le_maxRecent {pr : Params} {x : HSt} (hr : Reachable M pr (enc x)) :
    x.recentCount ≤ pr "maxRecent" ∧ x.prevRecentCount ≤ pr "maxRecent" := by
  obtain ⟨z, hz, -, hrc, hprc⟩ := shape (reachable_inv hr).1
  obtain rfl := enc_inj hz
  exact ⟨hrc, hprc⟩

/-- Rolling back a failed write restores the exact pre-heartbeat state for any
reachable `idle` host (both registered and unregistered). -/
theorem rollback_restores_exact_prestate {pr : Params} {x : HSt} {s1 s2 : State}
    (hr : Reachable M pr (enc x))
    {nu sw ir : Bool} {pc : Nat}
    (hb : step M pr (enc x) ⟨"beginHeartbeat", [boolV nu, boolV sw, boolV ir, natV pc]⟩ = some s1)
    (hrb : step M pr s1 ⟨"rollbackWrite", []⟩ = some s2) :
    s2 = enc x := by
  obtain ⟨hc, hp⟩ := reachable_inv hr
  obtain ⟨z, hz, -, hrc, -⟩ := shape hc
  obtain rfl := enc_inj hz
  obtain ⟨Pidle, -, -, -, -⟩ := hp x rfl
  rw [step_beginHeartbeat pr x hrc] at hb
  split at hb
  · rename_i hg
    cases hb
    obtain ⟨hct, hpf, hpca, hprc⟩ := Pidle hg.2.1
    rw [step_rollbackWrite pr (beginNextState (pr "maxRecent") x sw ir pc) hrc] at hrb
    dsimp only [beginNextState] at hrb
    simp only [↓reduceIte] at hrb
    cases hrb
    congr 1
    cases x
    simp only at hg hct hpf hpca hprc
    simp [hg.2.1, hct, hpf, hpca, hprc]
  · cases hb

/-! ## Strict online window semantics -/

/-- `pruneEntry` keeps an entry iff elapsed time is strictly less than
`HostOnlineWindow`. -/
theorem prune_entry_strict_window (pr : Params) (x : HSt) (elapsed window : Int) :
    step M pr (enc x) ⟨"pruneEntry", [boolV (decide (elapsed < window))]⟩ ≠ none ↔ elapsed < window := by
  rw [step_pruneEntry]
  by_cases h : elapsed < window <;> simp [h]

/-- At the exact `HostOnlineWindow` boundary (`elapsed = window`), `pruneEntry`
drops the entry. -/
theorem prune_entry_at_exact_window_drops (pr : Params) (x : HSt) (window : Int) :
    step M pr (enc x) ⟨"pruneEntry", [boolV (decide (window < window))]⟩ = none := by
  rw [step_pruneEntry]; simp

/-- `viewStatus` renders `online` and `conflictVisible` strictly within
`HostOnlineWindow`. -/
theorem view_status_strict_window (pr : Params) (x : HSt) (hph : x.phase = 0)
    (lastElapsed conflictElapsed window : Int) (conflictPresent : Bool) :
    step M pr (enc x)
      ⟨"viewStatus", [boolV (decide (lastElapsed < window)), boolV conflictPresent,
                      boolV (decide (conflictElapsed < window))]⟩ =
      some (enc { x with
        viewOnline := decide (lastElapsed < window),
        viewConflict := conflictPresent && decide (conflictElapsed < window) }) := by
  rw [step_viewStatus]; simp [hph]

/-! ## Eviction strict total order and unique minimum -/

/-- Maps two timestamps to the `timeOrder` enum (`0 = lt`, `1 = eq`, `2 = gt`). -/
def cmpTime (a b : Int) : Nat :=
  if a < b then 0 else if a = b then 1 else 2

/-- Eviction priority induced directly by `step M pr (enc x) evictOrder`. -/
def evictLt (pr : Params) (x : HSt) (a b : Int × String) : Prop :=
  step M pr (enc x) ⟨"evictOrder", [enumV (cmpTime a.1 b.1), boolV (decide (a.2 < b.2))]⟩ ≠ none

theorem evictLt_iff (pr : Params) (x : HSt) (a b : Int × String) :
    evictLt pr x a b ↔ a.1 < b.1 ∨ (a.1 = b.1 ∧ a.2 < b.2) := by
  unfold evictLt cmpTime
  rw [step_evictOrder]
  by_cases hlt : a.1 < b.1
  · simp [hlt]
  · by_cases heq : a.1 = b.1
    · by_cases hid : a.2 < b.2 <;> simp [heq, hid]
    · simp [hlt, heq]

/-- Lexicographic order on `List Char` is irreflexive, transitive, and total. -/
private theorem listChar_lt_irrefl : ∀ (l : List Char), ¬ (l < l)
  | [], h => nomatch h
  | _ :: xs, h => by
    cases h with
    | rel hlt => exact Nat.lt_irrefl _ hlt
    | cons htail => exact listChar_lt_irrefl xs htail

private theorem listChar_lt_trans : ∀ {a b c : List Char}, a < b → b < c → a < c
  | [], _ :: _, _ :: _, _, _ => List.Lex.nil
  | _ :: xs, _ :: ys, _ :: zs, h1, h2 => by
    cases h1 with
    | rel hxy =>
      cases h2 with
      | rel hyz => exact List.Lex.rel (Nat.lt_trans hxy hyz)
      | cons _ => exact List.Lex.rel hxy
    | cons hxs =>
      cases h2 with
      | rel hyz => exact List.Lex.rel hyz
      | cons hys => exact List.Lex.cons (listChar_lt_trans hxs hys)

private theorem listChar_lt_trichotomy : ∀ (a b : List Char), a < b ∨ a = b ∨ b < a
  | [], [] => .inr (.inl rfl)
  | [], _ :: _ => .inl List.Lex.nil
  | _ :: _, [] => .inr (.inr List.Lex.nil)
  | x :: xs, y :: ys => by
    by_cases hxy : x.val < y.val
    · exact .inl (List.Lex.rel hxy)
    · by_cases hyx : y.val < x.val
      · exact .inr (.inr (List.Lex.rel hyx))
      · have hceq : x = y := Char.ext (UInt32.eq_of_toBitVec_eq (by
          have h1 : x.val.toNat = y.val.toNat := by
            have : ¬ x.val.toNat < y.val.toNat := hxy
            have : ¬ y.val.toNat < x.val.toNat := hyx
            omega
          exact BitVec.eq_of_toNat_eq h1))
        subst hceq
        rcases listChar_lt_trichotomy xs ys with h | rfl | h
        · exact .inl (List.Lex.cons h)
        · exact .inr (.inl rfl)
        · exact .inr (.inr (List.Lex.cons h))

theorem string_lt_irrefl (a : String) : ¬ (a < a) :=
  listChar_lt_irrefl a.toList

theorem string_lt_trans {a b c : String} (h1 : a < b) (h2 : b < c) : a < c :=
  listChar_lt_trans h1 h2

theorem string_lt_trichotomy (a b : String) : a < b ∨ a = b ∨ b < a := by
  rcases listChar_lt_trichotomy a.toList b.toList with h | h | h
  · exact .inl h
  · exact .inr (.inl (String.ext h))
  · exact .inr (.inr h)

/-- `evictOrder` defines a strict total order on `(lastHeartbeat, workerID)`
pairs with distinct worker IDs: irreflexive, asymmetric, transitive, and total. -/
theorem evict_order_strict_total (pr : Params) (x : HSt) :
    (∀ a, ¬ evictLt pr x a a) ∧
    (∀ a b, evictLt pr x a b → ¬ evictLt pr x b a) ∧
    (∀ a b c, evictLt pr x a b → evictLt pr x b c → evictLt pr x a c) ∧
    (∀ a b, a.2 ≠ b.2 → evictLt pr x a b ∨ evictLt pr x b a) := by
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro a h
    rw [evictLt_iff] at h
    rcases h with hlt | ⟨-, hid⟩
    · omega
    · exact string_lt_irrefl a.2 hid
  · intro a b hab hba
    rw [evictLt_iff] at hab hba
    rcases hab with h1 | ⟨he1, hi1⟩ <;> rcases hba with h2 | ⟨he2, hi2⟩
    · omega
    · omega
    · omega
    · exact string_lt_irrefl a.2 (string_lt_trans hi1 hi2)
  · intro a b c hab hbc
    rw [evictLt_iff] at hab hbc ⊢
    rcases hab with h1 | ⟨he1, hi1⟩ <;> rcases hbc with h2 | ⟨he2, hi2⟩
    · exact .inl (Int.lt_trans h1 h2)
    · exact .inl (he2 ▸ h1)
    · exact .inl (he1.symm ▸ h2)
    · exact .inr ⟨he1.trans he2, string_lt_trans hi1 hi2⟩
  · intro a b hne
    rw [evictLt_iff, evictLt_iff]
    by_cases h1 : a.1 < b.1
    · exact .inl (.inl h1)
    · by_cases h2 : b.1 < a.1
      · exact .inr (.inl h2)
      · have heq : a.1 = b.1 := by omega
        rcases string_lt_trichotomy a.2 b.2 with hs | hs | hs
        · exact .inl (.inr ⟨heq, hs⟩)
        · exact absurd hs hne
        · exact .inr (.inr ⟨heq.symm, hs⟩)

/-- Uniqueness of the eviction minimum: in any list of `(timestamp, workerID)`
pairs with distinct worker IDs, at most one element is minimal under
`evictOrder`, so `capRecentWorkers` is independent of Go map iteration order. -/
theorem evict_order_unique_min (pr : Params) (x : HSt) {xs : List (Int × String)}
    {m1 m2 : Int × String}
    (h1 : m1 ∈ xs) (h2 : m2 ∈ xs)
    (hmin1 : ∀ y ∈ xs, y ≠ m1 → evictLt pr x m1 y)
    (hmin2 : ∀ y ∈ xs, y ≠ m2 → evictLt pr x m2 y) :
    m1 = m2 := by
  by_cases heq : m1 = m2
  · exact heq
  · have hlt1 := hmin1 m2 h2 (Ne.symm heq)
    have hlt2 := hmin2 m1 h1 heq
    exact absurd hlt2 ((evict_order_strict_total pr x).2.1 m1 m2 hlt1)

/-! ## Multi-host registry model -/

structure HostEntry where
  name : String
  workerID : String
  lastHeartbeat : Int
  conflictAt : Option Int
  recent : List (String × Int)
  deriving DecidableEq

abbrev HostTable := List (String × HostEntry)

def lookupHost (cid : String) : HostTable → Option HostEntry
  | [] => none
  | (c, e) :: rest => if cid = c then some e else lookupHost cid rest

def setHost (cid : String) (e : HostEntry) : HostTable → HostTable
  | [] => [(cid, e)]
  | (c, e') :: rest => if cid = c then (c, e) :: rest else (c, e') :: setHost cid e rest

def deleteHost (cid : String) : HostTable → HostTable
  | [] => []
  | (c, e) :: rest => if cid = c then rest else (c, e) :: deleteHost cid rest

def nameUsedByOther (reg : HostTable) (cid name : String) : Bool :=
  reg.any fun (c, e) => decide (e.name = name ∧ c ≠ cid)

def HostNameUnique (reg : HostTable) : Prop :=
  ∀ c1 e1 c2 e2, lookupHost c1 reg = some e1 → lookupHost c2 reg = some e2 → e1.name = e2.name → c1 = c2

def HostTableBounded (maxR : Nat) (reg : HostTable) : Prop :=
  ∀ c e, lookupHost c reg = some e → e.recent.length ≤ maxR

private theorem lookupHost_setHost_same (cid : String) (e : HostEntry) :
    ∀ reg, lookupHost cid (setHost cid e reg) = some e
  | [] => by simp [setHost, lookupHost]
  | (c, e') :: rest => by
    by_cases h : cid = c <;> simp [setHost, lookupHost, h, lookupHost_setHost_same]

private theorem lookupHost_setHost_ne {c1 c2 : String} (hne : c1 ≠ c2) (e : HostEntry) :
    ∀ reg, lookupHost c1 (setHost c2 e reg) = lookupHost c1 reg
  | [] => by simp [setHost, lookupHost, hne]
  | (c, e') :: rest => by
    by_cases h2 : c2 = c
    · subst h2; simp [setHost, lookupHost, hne]
    · by_cases h1 : c1 = c
      · subst h1; simp [setHost, lookupHost, h2]
      · simp [setHost, lookupHost, h1, h2, lookupHost_setHost_ne hne]

private theorem setHost_restore (cid : String) (e p : HostEntry) :
    ∀ reg, lookupHost cid reg = some p → setHost cid p (setHost cid e reg) = reg
  | [], h => by simp [lookupHost] at h
  | (c, e') :: rest, h => by
    simp only [lookupHost] at h
    by_cases hc : cid = c
    · subst hc
      simp only [↓reduceIte, Option.some.injEq] at h
      subst h
      simp [setHost]
    · simp only [hc, ↓reduceIte] at h
      simp [setHost, hc, setHost_restore cid e p rest h]

private theorem deleteHost_setHost_absent (cid : String) (e : HostEntry) :
    ∀ reg, lookupHost cid reg = none → deleteHost cid (setHost cid e reg) = reg
  | [], _ => by simp [setHost, deleteHost]
  | (c, e') :: rest, h => by
    simp only [lookupHost] at h
    by_cases hc : cid = c
    · subst hc; simp at h
    · simp only [hc, ↓reduceIte] at h
      simp [setHost, deleteHost, hc, deleteHost_setHost_absent cid e rest h]

private theorem nameUsedByOther_false_iff {reg : HostTable} {cid name : String}
    (h : nameUsedByOther reg cid name = false) :
    ∀ c e, lookupHost c reg = some e → e.name = name → c = cid := by
  induction reg with
  | nil => intro c e hl; simp [lookupHost] at hl
  | cons hd tl ih =>
    obtain ⟨c0, e0⟩ := hd
    simp only [nameUsedByOther, List.any_cons, Bool.or_eq_false_iff, decide_eq_false_iff_not, not_and] at h
    intro c e hl hnm
    simp only [lookupHost] at hl
    split at hl
    · rename_i hc
      cases hl
      subst hc
      by_cases hne : c = cid
      · exact hne
      · exact absurd hne (h.1 hnm)
    · exact ih h.2 c e hl hnm

/-- Projects a stored host entry into the idle kernel state without clamping
`recent.length`, matching `projectHostRecord` in `internal/server/host_kernel.go`. -/
def projectHostEntry : Option HostEntry → HSt
  | none => ⟨0, false, false, false, 0, false, false, 0, false, false⟩
  | some e => ⟨0, true, e.conflictAt.isSome, false, e.recent.length, false, false, 0, false, false⟩

/-- Heartbeat input for the multi-host registry model. -/
structure HeartbeatInput where
  clientID : String
  name : String
  workerID : String
  now : Int
  window : Int
  writeOk : Bool

/-- Prunes a recent-worker association list using `pruneEntry` of `HostRegistry`. -/
def pruneRecentList (pr : Params) (window now : Int) (xs : List (String × Int)) : List (String × Int) :=
  xs.filter fun (_, atTime) =>
    (step M pr (initial M pr) ⟨"pruneEntry", [boolV (decide (now - atTime < window))]⟩).isSome

def upsertWorker (wid : String) (now : Int) : List (String × Int) → List (String × Int)
  | [] => [(wid, now)]
  | (w, t) :: rest => if wid = w then (w, now) :: rest else (w, t) :: upsertWorker wid now rest

def removeWorker (wid : String) : List (String × Int) → List (String × Int)
  | [] => []
  | (w, t) :: rest => if wid = w then rest else (w, t) :: removeWorker wid rest

def pickEvictVictim (pr : Params) : List (String × Int) → Option (String × Int)
  | [] => none
  | hd :: tl =>
    some (tl.foldl (fun best cur =>
      if (step M pr (initial M pr)
            ⟨"evictOrder", [enumV (cmpTime cur.2 best.2), boolV (decide (cur.1 < best.1))]⟩).isSome
      then cur else best) hd)

/-- Caps `xs` to at most `maxR` entries by repeatedly evicting the minimum
under `evictOrder`. -/
def capRecentList (pr : Params) (maxR : Nat) (xs : List (String × Int)) : List (String × Int) :=
  let rec loop : Nat → List (String × Int) → List (String × Int)
    | 0, cur => cur
    | n + 1, cur =>
      if cur.length ≤ maxR then cur
      else match pickEvictVictim pr cur with
        | none => cur
        | some v => loop n (removeWorker v.1 cur)
  loop xs.length xs

private theorem pickEvictVictim_mem (pr : Params) :
    ∀ {xs : List (String × Int)} {v}, pickEvictVictim pr xs = some v → v ∈ xs
  | [], _, h => by simp [pickEvictVictim] at h
  | hd :: tl, v, h => by
    simp only [pickEvictVictim, Option.some.injEq] at h
    subst h
    suffices ∀ (acc : String × Int) (l : List (String × Int)),
        acc ∈ hd :: tl → (∀ z ∈ l, z ∈ hd :: tl) →
        (l.foldl (fun best cur =>
          if (step M pr (initial M pr)
                ⟨"evictOrder", [enumV (cmpTime cur.2 best.2), boolV (decide (cur.1 < best.1))]⟩).isSome
          then cur else best) acc) ∈ hd :: tl by
      exact this hd tl List.mem_cons_self (fun z hz => List.mem_cons_of_mem _ hz)
    intro acc l
    induction l generalizing acc with
    | nil => intro ha _; exact ha
    | cons y ys ih =>
      intro ha hl
      simp only [List.foldl]
      apply ih
      · split
        · exact hl y List.mem_cons_self
        · exact ha
      · intro z hz; exact hl z (List.mem_cons_of_mem _ hz)

private theorem removeWorker_length_lt {wid : String} {t : Int} :
    ∀ {xs : List (String × Int)}, (wid, t) ∈ xs → (removeWorker wid xs).length < xs.length
  | [], h => by cases h
  | (w, t') :: rest, h => by
    simp only [removeWorker]
    by_cases hw : wid = w
    · simp [hw]
    · simp only [hw, ↓reduceIte, List.length_cons]
      rcases List.mem_cons.mp h with heq | hmem
      · cases heq; exact absurd rfl hw
      · exact Nat.succ_lt_succ (removeWorker_length_lt hmem)

theorem capRecentList_length_le (pr : Params) (maxR : Nat) (xs : List (String × Int)) :
    (capRecentList pr maxR xs).length ≤ maxR := by
  unfold capRecentList
  suffices ∀ (fuel : Nat) (cur : List (String × Int)), cur.length ≤ fuel + maxR →
      (capRecentList.loop pr maxR fuel cur).length ≤ maxR by
    exact this xs.length xs (by omega)
  intro fuel
  induction fuel with
  | zero =>
    intro cur hle
    simp only [capRecentList.loop]
    omega
  | succ n ih =>
    intro cur hle
    simp only [capRecentList.loop]
    split
    · omega
    · rename_i hgt
      cases hv : pickEvictVictim pr cur with
      | none =>
        cases cur with
        | nil => simp at hgt
        | cons _ _ => simp [pickEvictVictim] at hv
      | some v =>
        have hmem := pickEvictVictim_mem pr hv
        have hlt := removeWorker_length_lt hmem
        exact ih (removeWorker v.1 cur) (by omega)

/-- Multi-host registry heartbeat step driven directly by `hostRegistryMachine`.
Consumes the kernel's `recentCount` as the eviction cap, checks the untruncated
post-write projection against `commitWrite`, and restores or deletes the staged
entry according to `rollbackWrite`'s `found` bit on write failure (mirroring
`recordHeartbeat` in `internal/server/hosts.go`). -/
def registryStep (maxR : Nat) (reg : HostTable) (hb : HeartbeatInput) : HostTable × Bool :=
  let pr : Params := fun _ => maxR
  let prev := lookupHost hb.clientID reg
  let nu := nameUsedByOther reg hb.clientID hb.name
  let baseRecent := match prev with
    | none => []
    | some e => upsertWorker e.workerID e.lastHeartbeat e.recent
  let pruned := pruneRecentList pr hb.window hb.now baseRecent
  let inRecent := pruned.any fun (w, _) => decide (w = hb.workerID)
  let sameW := match prev with
    | none => false
    | some e => decide (e.workerID = hb.workerID)
  let pc := min pruned.length maxR
  let st0 := projectHostEntry prev
  match step M pr (enc st0) ⟨"beginHeartbeat", [boolV nu, boolV sameW, boolV inRecent, natV pc]⟩ with
  | none => (reg, false)
  | some s1 =>
    let triggered := match lookup "conflictTriggered" s1 with
      | some (.scalar (.bool b)) => b
      | _ => false
    let targetCap := match lookup "recentCount" s1 with
      | some (.scalar (.nat n)) => n
      | _ => 0
    let conflictAt := if triggered then some hb.now else prev.bind HostEntry.conflictAt
    let capped := capRecentList pr targetCap (upsertWorker hb.workerID hb.now pruned)
    let newEntry : HostEntry := {
      name := hb.name
      workerID := hb.workerID
      lastHeartbeat := hb.now
      conflictAt := conflictAt
      recent := capped
    }
    let staged := setHost hb.clientID newEntry reg
    if hb.writeOk then
      match step M pr s1 ⟨"commitWrite", []⟩ with
      | some sCommit =>
        match decide (enc (projectHostEntry (some newEntry)) = sCommit) with
        | true => (staged, true)
        | false => (reg, false)
      | none => (reg, false)
    else
      match step M pr s1 ⟨"rollbackWrite", []⟩ with
      | some s2 =>
        let isReg := match lookup "found" s2 with
          | some (.scalar (.bool b)) => b
          | _ => false
        let rolledReg :=
          if isReg then
            match prev with
            | some p => setHost hb.clientID p staged
            | none => staged
          else
            deleteHost hb.clientID staged
        (rolledReg, false)
      | none => (staged, false)

inductive RegistryReachable (maxR : Nat) : HostTable → Prop where
  | init : RegistryReachable maxR []
  | step (hb : HeartbeatInput) {reg reg' : HostTable} {ok : Bool} :
      RegistryReachable maxR reg → registryStep maxR reg hb = (reg', ok) → RegistryReachable maxR reg'

private theorem beginHeartbeat_implies_rc_le (pr : Params) (x : HSt)
    (nu sw ir : Bool) (pc : Nat) {s1 : State}
    (hs : step M pr (enc x) ⟨"beginHeartbeat", [boolV nu, boolV sw, boolV ir, natV pc]⟩ = some s1) :
    x.recentCount ≤ pr "maxRecent" := by
  by_cases hle : x.recentCount ≤ pr "maxRecent"
  · exact hle
  · obtain ⟨ev, args, _, hev, hargs, _, _, _⟩ := step_accepted hs
    have hev0 : M.findEvent "beginHeartbeat" = some Machines.HostRegistry.beginHeartbeatEvent := rfl
    rw [hev0] at hev; cases hev
    have hnone := step_refuses_out_of_bound (m := M) (p := pr) (s := enc x)
      (e := ⟨"beginHeartbeat", [boolV nu, boolV sw, boolV ir, natV pc]⟩)
      (ev := Machines.HostRegistry.beginHeartbeatEvent) (args := args)
      (f := "prevRecentCount") (x := .field "recentCount") (v := natV x.recentCount)
      (t := .scalar (.nat "maxRecent"))
      hev0 hargs (by simp [Machines.HostRegistry.beginHeartbeatEvent, Machines.HostRegistry.f])
      (by rfl) (by decide)
      (by simp [Ty.conforms, STy.conforms, natV, hle])
    rw [hnone] at hs; cases hs

private theorem beginHeartbeat_some_elim (pr : Params) (x : HSt)
    (nu sw ir : Bool) (pc : Nat) {s1 : State}
    (hs : step M pr (enc x) ⟨"beginHeartbeat", [boolV nu, boolV sw, boolV ir, natV pc]⟩ = some s1) :
    x.recentCount ≤ pr "maxRecent" ∧ pc ≤ pr "maxRecent" ∧
    s1 = enc (beginNextState (pr "maxRecent") x sw ir pc) := by
  have hrc := beginHeartbeat_implies_rc_le pr x nu sw ir pc hs
  rw [step_beginHeartbeat pr x hrc nu sw ir pc] at hs
  split at hs
  · rename_i hok
    cases hs
    exact ⟨hrc, hok.1, rfl⟩
  · cases hs

theorem registry_name_conflict_unchanged (maxR : Nat) (reg : HostTable) (hb : HeartbeatInput)
    (hc : nameUsedByOther reg hb.clientID hb.name = true) :
    registryStep maxR reg hb = (reg, false) := by
  unfold registryStep
  dsimp only
  simp only [hc]
  have href := (name_conflict_refused_unchanged (fun _ => maxR) (enc (projectHostEntry (lookupHost hb.clientID reg)))
    (match lookupHost hb.clientID reg with | none => false | some e => decide (e.workerID = hb.workerID))
    ((pruneRecentList (fun _ => maxR) hb.window hb.now
      (match lookupHost hb.clientID reg with | none => [] | some e => upsertWorker e.workerID e.lastHeartbeat e.recent)).any
        fun (w, _) => decide (w = hb.workerID))
    (min (pruneRecentList (fun _ => maxR) hb.window hb.now
      (match lookupHost hb.clientID reg with | none => [] | some e => upsertWorker e.workerID e.lastHeartbeat e.recent)).length maxR)).1
  rw [href]

/-- On `writeHostsLocked` failure (`hb.writeOk = false`), mutating `staged` via
`setHost` (when `rollbackWrite` yields `found = true`) or `deleteHost` (when
`rollbackWrite` yields `found = false`) restores the exact prior `HostTable`. -/
theorem registry_write_failure_exact_rollback (maxR : Nat) (reg : HostTable) (hb : HeartbeatInput)
    (hf : hb.writeOk = false) :
    registryStep maxR reg hb = (reg, false) := by
  unfold registryStep
  dsimp only
  simp only [hf, Bool.false_eq_true, ↓reduceIte]
  split
  · rfl
  · rename_i s1 hs1
    obtain ⟨hrcLe, _, hs1Eq⟩ := beginHeartbeat_some_elim (fun _ => maxR)
      (projectHostEntry (lookupHost hb.clientID reg)) _ _ _ _ hs1
    subst hs1Eq
    rw [step_rollbackWrite (fun _ => maxR) _ (by simpa [beginNextState] using hrcLe)]
    simp [beginNextState, enc, lookup, boolV]
    cases hprev : lookupHost hb.clientID reg with
    | none =>
      simp only [projectHostEntry, Bool.false_eq_true, ↓reduceIte]
      rw [deleteHost_setHost_absent hb.clientID _ reg hprev]
    | some p =>
      simp only [projectHostEntry, ↓reduceIte]
      rw [setHost_restore hb.clientID _ p reg hprev]

theorem registryStep_preserves_unique {maxR : Nat} {reg reg' : HostTable} {hb : HeartbeatInput} {ok : Bool}
    (hu : HostNameUnique reg) (hs : registryStep maxR reg hb = (reg', ok)) :
    HostNameUnique reg' := by
  by_cases hnu : nameUsedByOther reg hb.clientID hb.name = true
  · rw [registry_name_conflict_unchanged maxR reg hb hnu] at hs
    cases hs; exact hu
  · by_cases hwo : hb.writeOk = false
    · rw [registry_write_failure_exact_rollback maxR reg hb hwo] at hs
      cases hs; exact hu
    · have hnuF : nameUsedByOther reg hb.clientID hb.name = false := by
        cases h : nameUsedByOther reg hb.clientID hb.name <;> simp_all
      have hwoT : hb.writeOk = true := by cases h : hb.writeOk <;> simp_all
      unfold registryStep at hs
      dsimp only at hs
      simp only [hnuF, hwoT, ↓reduceIte] at hs
      split at hs
      · cases hs; exact hu
      · split at hs
        · split at hs
          · cases hs
            intro c1 e1 c2 e2 hl1 hl2 hnm
            by_cases hc1 : c1 = hb.clientID <;> by_cases hc2 : c2 = hb.clientID
            · exact hc1.trans hc2.symm
            · subst hc1
              rw [lookupHost_setHost_same] at hl1; cases hl1
              rw [lookupHost_setHost_ne hc2] at hl2
              exact (nameUsedByOther_false_iff hnuF c2 e2 hl2 hnm.symm).symm
            · subst hc2
              rw [lookupHost_setHost_same] at hl2; cases hl2
              rw [lookupHost_setHost_ne hc1] at hl1
              exact nameUsedByOther_false_iff hnuF c1 e1 hl1 hnm
            · rw [lookupHost_setHost_ne hc1] at hl1
              rw [lookupHost_setHost_ne hc2] at hl2
              exact hu c1 e1 c2 e2 hl1 hl2 hnm
          · cases hs; exact hu
        · cases hs; exact hu

/-- Cross-`clientID` hostname exclusivity holds for every reachable multi-host
registry state. -/
theorem registry_host_name_unique {maxR : Nat} {reg : HostTable} (hr : RegistryReachable maxR reg) :
    HostNameUnique reg := by
  induction hr with
  | init => intro c1 e1 _ _ hl; simp [lookupHost] at hl
  | step _ _ hs ih => exact registryStep_preserves_unique ih hs

/-- On every accepted heartbeat commit, the stored entry's untruncated
`recent.length` equals the kernel's committed `recentCount` and satisfies
`≤ maxR`. -/
theorem registry_commit_recent_matches_kernel {maxR : Nat} {reg reg' : HostTable} {hb : HeartbeatInput}
    (hs : registryStep maxR reg hb = (reg', true)) :
    ∃ e s1 sCommit,
      lookupHost hb.clientID reg' = some e ∧
      step M (fun _ => maxR) (enc (projectHostEntry (lookupHost hb.clientID reg)))
        ⟨"beginHeartbeat", [boolV (nameUsedByOther reg hb.clientID hb.name),
          boolV (match lookupHost hb.clientID reg with | none => false | some p => decide (p.workerID = hb.workerID)),
          boolV ((pruneRecentList (fun _ => maxR) hb.window hb.now
            (match lookupHost hb.clientID reg with | none => [] | some p => upsertWorker p.workerID p.lastHeartbeat p.recent)).any
              fun (w, _) => decide (w = hb.workerID)),
          natV (min (pruneRecentList (fun _ => maxR) hb.window hb.now
            (match lookupHost hb.clientID reg with | none => [] | some p => upsertWorker p.workerID p.lastHeartbeat p.recent)).length maxR)]⟩ = some s1 ∧
      step M (fun _ => maxR) s1 ⟨"commitWrite", []⟩ = some sCommit ∧
      enc (projectHostEntry (some e)) = sCommit ∧
      lookup "recentCount" sCommit = some (natV e.recent.length) ∧
      e.recent.length ≤ maxR := by
  by_cases hwo : hb.writeOk = false
  · rw [registry_write_failure_exact_rollback maxR reg hb hwo] at hs
    cases hs
  · have hwoT : hb.writeOk = true := by cases h : hb.writeOk <;> simp_all
    unfold registryStep at hs
    dsimp only at hs
    simp only [hwoT, ↓reduceIte] at hs
    split at hs
    · cases hs
    · rename_i s1 hs1
      split at hs
      · rename_i sCommit hsCommit
        split at hs
        · rename_i hprojDec
          have hproj : enc (projectHostEntry (some _)) = sCommit := of_decide_eq_true hprojDec
          cases hs
          obtain ⟨_, hpcLe, hs1Eq⟩ := beginHeartbeat_some_elim (fun _ => maxR)
            (projectHostEntry (lookupHost hb.clientID reg)) _ _ _ _ hs1
          have hsCommit' := hsCommit
          rw [hs1Eq, step_commitWrite] at hsCommit'
          simp only [beginNextState, ↓reduceIte, Option.some.injEq] at hsCommit'
          have hrcEq : (capRecentList (fun _ => maxR)
              (match lookup "recentCount" s1 with | some (.scalar (.nat n)) => n | _ => 0)
              (upsertWorker hb.workerID hb.now
                (pruneRecentList (fun _ => maxR) hb.window hb.now
                  (match lookupHost hb.clientID reg with | none => [] | some p => upsertWorker p.workerID p.lastHeartbeat p.recent)))).length =
              nextRecent maxR
                ((pruneRecentList (fun _ => maxR) hb.window hb.now
                  (match lookupHost hb.clientID reg with | none => [] | some p => upsertWorker p.workerID p.lastHeartbeat p.recent)).any
                    fun (w, _) => decide (w = hb.workerID))
                (min (pruneRecentList (fun _ => maxR) hb.window hb.now
                  (match lookupHost hb.clientID reg with | none => [] | some p => upsertWorker p.workerID p.lastHeartbeat p.recent)).length maxR) := by
            have hl := congrArg (lookup "recentCount") (hproj.trans hsCommit'.symm)
            simp [enc, projectHostEntry, lookup, natV] at hl
            exact hl
          have hle : (capRecentList (fun _ => maxR)
              (match lookup "recentCount" s1 with | some (.scalar (.nat n)) => n | _ => 0)
              (upsertWorker hb.workerID hb.now
                (pruneRecentList (fun _ => maxR) hb.window hb.now
                  (match lookupHost hb.clientID reg with | none => [] | some p => upsertWorker p.workerID p.lastHeartbeat p.recent)))).length ≤ maxR := by
            rw [hrcEq]
            exact nextRecent_le hpcLe
          refine ⟨_, s1, sCommit, lookupHost_setHost_same hb.clientID _ reg, hs1, hsCommit, hproj, ?_, hle⟩
          rw [← hproj]; rfl
        · cases hs
      · cases hs

theorem registryStep_preserves_bounded {maxR : Nat} {reg reg' : HostTable} {hb : HeartbeatInput} {ok : Bool}
    (hbnd : HostTableBounded maxR reg) (hs : registryStep maxR reg hb = (reg', ok)) :
    HostTableBounded maxR reg' := by
  by_cases hwo : hb.writeOk = false
  · rw [registry_write_failure_exact_rollback maxR reg hb hwo] at hs
    cases hs; exact hbnd
  · cases ok with
    | false =>
      have hwoT : hb.writeOk = true := by cases h : hb.writeOk <;> simp_all
      unfold registryStep at hs
      dsimp only at hs
      simp only [hwoT, ↓reduceIte] at hs
      split at hs
      · cases hs; exact hbnd
      · split at hs
        · split at hs
          · cases hs
          · cases hs; exact hbnd
        · cases hs; exact hbnd
    | true =>
      obtain ⟨e, _, _, hlNew, _, _, _, _, hleNew⟩ := registry_commit_recent_matches_kernel hs
      have hwoT : hb.writeOk = true := by cases h : hb.writeOk <;> simp_all
      unfold registryStep at hs
      dsimp only at hs
      simp only [hwoT, ↓reduceIte] at hs
      split at hs
      · cases hs
      · split at hs
        · split at hs
          · cases hs
            intro c x hl
            by_cases hc : c = hb.clientID
            · subst hc
              rw [hlNew] at hl; cases hl; exact hleNew
            · rw [lookupHost_setHost_ne hc] at hl
              exact hbnd c x hl
          · cases hs
        · cases hs

/-- Every host in a reachable multi-host registry holds at most `maxR` recent
workers. -/
theorem registry_recent_bounded {maxR : Nat} {reg : HostTable} (hr : RegistryReachable maxR reg) :
    HostTableBounded maxR reg := by
  induction hr with
  | init => intro c e hl; simp [lookupHost] at hl
  | step _ _ hs ih => exact registryStep_preserves_bounded ih hs

/-! ## Negative controls -/

/-- Mutated multi-host step that drops the `nameUsedByOther` exclusivity check. -/
def buggyRegistryStepNoNameGuard (maxR : Nat) (reg : HostTable) (hb : HeartbeatInput) : HostTable :=
  let newEntry : HostEntry := {
    name := hb.name
    workerID := hb.workerID
    lastHeartbeat := hb.now
    conflictAt := none
    recent := [(hb.workerID, hb.now)].take maxR
  }
  setHost hb.clientID newEntry reg

/-- Negative control: dropping the `nameUsedByOther` guard allows two distinct
client IDs to share the same hostname, breaking `HostNameUnique`. -/
theorem neg_control_drop_name_conflict_guard :
    let r1 := buggyRegistryStepNoNameGuard 8 [] ⟨"c1", "alpha", "w1", 10, 60, true⟩
    let r2 := buggyRegistryStepNoNameGuard 8 r1 ⟨"c2", "alpha", "w2", 11, 60, true⟩
    ¬ HostNameUnique r2 := by
  intro r1 r2 hu
  have h1 : lookupHost "c1" r2 = some ⟨"alpha", "w1", 10, none, [("w1", 10)]⟩ := by decide
  have h2 : lookupHost "c2" r2 = some ⟨"alpha", "w2", 11, none, [("w2", 11)]⟩ := by decide
  have heq := hu "c1" _ "c2" _ h1 h2 rfl
  exact absurd heq (by decide)

/-- Negative control: dropping `!sameWorker` from the conflict expression
falsely flags a normal same-worker heartbeat as a conflict. -/
theorem neg_control_drop_same_worker_guard :
    let found := true
    let inPrunedRecent := true
    let sameWorker := true
    let buggyTriggered := found && inPrunedRecent
    let realTriggered := found && inPrunedRecent && !sameWorker
    buggyTriggered = true ∧ realTriggered = false := by
  decide

/-- Negative control: replacing strict `<` with `≤` at exact
`elapsed = window` (`60`) retains an expired worker and marks an expired host
online, violating the strict online-window boundary. -/
theorem neg_control_le_window_boundary (pr : Params) :
    let window : Int := 60
    let elapsed : Int := 60
    let buggyKeep := decide (elapsed ≤ window)
    let realKeep := decide (elapsed < window)
    step M pr (initial M pr) ⟨"pruneEntry", [boolV buggyKeep]⟩ ≠ none ∧
    step M pr (initial M pr) ⟨"pruneEntry", [boolV realKeep]⟩ = none := by
  dsimp only
  have h0 : initial M pr = enc ⟨0, false, false, false, 0, false, false, 0, false, false⟩ := rfl
  rw [h0, step_pruneEntry, step_pruneEntry]
  decide

end KanderFormal.Proofs.HostRegistry
