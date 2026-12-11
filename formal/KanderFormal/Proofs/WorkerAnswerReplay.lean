import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.WorkerAnswerReplay

/-!
Safety proofs, step lemmas, non-empty reachability witnesses, and negative
controls for `WorkerAnswerReplay` (`internal/worker/answer_replay.go`).
-/
namespace KanderFormal.Proofs.WorkerAnswerReplay

open KanderFormal KanderFormal.Machines.WorkerAnswerReplay KanderFormal.Proofs.Scalar

abbrev M := workerAnswerReplayMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Explicit state of `WorkerAnswerReplay`.
`attempt`: 0 none, 1 open, 2 fallbackWait.
`openKind`: 0 typed, 1 result, 2 rejection.
`srv`: 0 activeNote, 1 acked, 2 rejected, 3 holderFinal. -/
structure War where
  attempt : Nat
  openKind : Nat
  rebuilt : Bool
  fbUsed : Bool
  closedRej : Bool
  tableRebuilt : Bool
  srv : Nat
  deriving DecidableEq, Repr

def enc (x : War) : State :=
  [("attempt", enumV x.attempt), ("openKind", enumV x.openKind),
    ("rebuilt", boolV x.rebuilt), ("fbUsed", boolV x.fbUsed),
    ("closedRej", boolV x.closedRej), ("tableRebuilt", boolV x.tableRebuilt),
    ("srv", enumV x.srv)]

theorem enc_inj {x y : War} (h : enc x = enc y) : x = y := by
  obtain ⟨_, _, _, _, _, _, _⟩ := x
  obtain ⟨_, _, _, _, _, _, _⟩ := y
  simp [enc, enumV, boolV] at h
  obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := h
  rfl

theorem shape {pm : Params} {s : State} (h : M.StateConforms pm s) :
    ∃ x, s = enc x ∧ x.attempt < 3 ∧ x.openKind < 3 ∧ x.srv < 4 := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4), (_, v5), (_, v6), (_, v7)], hn =>
    simp [workerAnswerReplayMachine] at hn
    obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "attempt" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "openKind" v2 (by simp [lookup])
    obtain ⟨t3, ht3, c3⟩ := hc "rebuilt" v3 (by simp [lookup])
    obtain ⟨t4, ht4, c4⟩ := hc "fbUsed" v4 (by simp [lookup])
    obtain ⟨t5, ht5, c5⟩ := hc "closedRej" v5 (by simp [lookup])
    obtain ⟨t6, ht6, c6⟩ := hc "tableRebuilt" v6 (by simp [lookup])
    obtain ⟨t7, ht7, c7⟩ := hc "srv" v7 (by simp [lookup])
    cases (rfl : M.fieldTy "attempt" = some (.scalar (.enum "attemptSlot"))).symm.trans ht1
    cases (rfl : M.fieldTy "openKind" = some (.scalar (.enum "ansKind"))).symm.trans ht2
    cases (rfl : M.fieldTy "rebuilt" = some (.scalar .bool)).symm.trans ht3
    cases (rfl : M.fieldTy "fbUsed" = some (.scalar .bool)).symm.trans ht4
    cases (rfl : M.fieldTy "closedRej" = some (.scalar .bool)).symm.trans ht5
    cases (rfl : M.fieldTy "tableRebuilt" = some (.scalar .bool)).symm.trans ht6
    cases (rfl : M.fieldTy "srv" = some (.scalar (.enum "srvView"))).symm.trans ht7
    obtain ⟨att, rfl, hatt⟩ := conforms_enum (rfl : M.enumSize "attemptSlot" = some 3) c1
    obtain ⟨kd, rfl, hkd⟩ := conforms_enum (rfl : M.enumSize "ansKind" = some 3) c2
    obtain ⟨rb, rfl⟩ := conforms_bool c3
    obtain ⟨fb, rfl⟩ := conforms_bool c4
    obtain ⟨cr, rfl⟩ := conforms_bool c5
    obtain ⟨tr, rfl⟩ := conforms_bool c6
    obtain ⟨sv, rfl, hsv⟩ := conforms_enum (rfl : M.enumSize "srvView" = some 4) c7
    exact ⟨⟨att, kd, rb, fb, cr, tr, sv⟩, rfl, hatt, hkd, hsv⟩

theorem find_submit : M.findEvent "submit" = some submitEvent := rfl
theorem find_sendOk : M.findEvent "sendOk" = some sendOkEvent := rfl
theorem find_sendRevConflict : M.findEvent "sendRevConflict" = some sendRevConflictEvent := rfl
theorem find_fallbackResolve : M.findEvent "fallbackResolve" = some fallbackResolveEvent := rfl
theorem find_settleDrop : M.findEvent "settleDrop" = some settleDropEvent := rfl
theorem find_holderDone : M.findEvent "holderDone" = some holderDoneEvent := rfl
theorem find_workerRestart : M.findEvent "workerRestart" = some workerRestartEvent := rfl
theorem find_rebuild : M.findEvent "rebuild" = some rebuildEvent := rfl

theorem sz_att : M.enumSize "attemptSlot" = some 3 := rfl
theorem sz_ak : M.enumSize "ansKind" = some 3 := rfl
theorem sz_srv : M.enumSize "srvView" = some 4 := rfl
theorem ct_att : M.ctorsOf "attemptSlot" = some ["none", "open", "fallbackWait"] := rfl
theorem ct_ak : M.ctorsOf "ansKind" = some ["typed", "result", "rejection"] := rfl
theorem ct_srv : M.ctorsOf "srvView" = some ["activeNote", "acked", "rejected", "holderFinal"] := rfl
theorem ty_att : M.fieldTy "attempt" = some (.scalar (.enum "attemptSlot")) := rfl
theorem ty_ak : M.fieldTy "openKind" = some (.scalar (.enum "ansKind")) := rfl
theorem ty_rb : M.fieldTy "rebuilt" = some (.scalar .bool) := rfl
theorem ty_fb : M.fieldTy "fbUsed" = some (.scalar .bool) := rfl
theorem ty_cr : M.fieldTy "closedRej" = some (.scalar .bool) := rfl
theorem ty_tr : M.fieldTy "tableRebuilt" = some (.scalar .bool) := rfl
theorem ty_srv : M.fieldTy "srv" = some (.scalar (.enum "srvView")) := rfl

macro "war_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, sz_att, sz_ak, sz_srv, ct_att, ct_ak, ct_srv,
      ty_att, ty_ak, ty_rb, ty_fb, ty_cr, ty_tr, ty_srv, lookup,
      attLit, akLit, srvLit, attIs, akIs, srvIs, enumArg, f, a, tt, ff, eq, ne, andE, orE, notE,
      bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, boolAnd, boolOr, boolNot,
      indexOf, enumV, boolV, evalAssigns, applyUpdates, enc, $ts,*])

theorem step_submit (pm : Params) (x : War) (k : Nat) (hk : k < 3) :
    step M pm (enc x) ⟨"submit", [enumV k]⟩ =
      if x.attempt = 0 ∧ (k ≠ 2 ∨ x.closedRej = false) then
        some (enc { x with attempt := 1, openKind := k, rebuilt := false, fbUsed := false })
      else none := by
  by_cases ha : x.attempt = 0
  · match k, hk with
    | 0, _ | 1, _ => war_simp [find_submit, submitEvent, ha]
    | 2, _ => cases hcr : x.closedRej <;> war_simp [find_submit, submitEvent, ha, hcr]
  · war_simp [find_submit, submitEvent, ha, hk]

theorem step_sendOk (pm : Params) (x : War) (hsrv : x.srv < 4) :
    step M pm (enc x) ⟨"sendOk", []⟩ =
      if x.attempt = 1 ∧ (x.rebuilt = true ∨ x.srv = 0) then
        some (enc { x with
          attempt := 0, rebuilt := false, fbUsed := false,
          closedRej := x.closedRej || decide (x.openKind = 2),
          srv := if x.rebuilt then x.srv
            else if x.openKind = 1 then 1
            else if x.openKind = 2 then 2
            else x.srv })
      else none := by
  by_cases ha : x.attempt = 1
  · cases hrb : x.rebuilt
    · by_cases hs0 : x.srv = 0
      · by_cases hk1 : x.openKind = 1 <;> by_cases hk2 : x.openKind = 2 <;>
          war_simp [find_sendOk, sendOkEvent, ha, hrb, hs0, hk1, hk2, hsrv]
      · war_simp [find_sendOk, sendOkEvent, ha, hrb, hs0, hsrv]
    · by_cases hk2 : x.openKind = 2 <;>
        war_simp [find_sendOk, sendOkEvent, ha, hrb, hk2, hsrv]
  · war_simp [find_sendOk, sendOkEvent, ha]

theorem step_sendRevConflict (pm : Params) (x : War) :
    step M pm (enc x) ⟨"sendRevConflict", []⟩ =
      if x.attempt = 1 ∧ x.openKind = 1 ∧ x.rebuilt = false ∧ x.fbUsed = false then
        some (enc { x with attempt := 2 })
      else none := by
  by_cases ha : x.attempt = 1 <;> by_cases hk : x.openKind = 1 <;> cases hrb : x.rebuilt <;> cases hfb : x.fbUsed <;>
    war_simp [find_sendRevConflict, sendRevConflictEvent, ha, hk, hrb, hfb]

theorem step_fallbackResolve (pm : Params) (x : War) :
    step M pm (enc x) ⟨"fallbackResolve", []⟩ =
      if x.attempt = 2 then
        some (enc { x with
          attempt := if x.srv = 0 then 1 else 0,
          fbUsed := decide (x.srv = 0) })
      else none := by
  by_cases ha : x.attempt = 2
  · by_cases hs : x.srv = 0 <;> war_simp [find_fallbackResolve, fallbackResolveEvent, ha, hs]
  · war_simp [find_fallbackResolve, fallbackResolveEvent, ha]

theorem step_settleDrop (pm : Params) (x : War) :
    step M pm (enc x) ⟨"settleDrop", []⟩ =
      if x.attempt = 1 then
        some (enc { x with
          attempt := 0, rebuilt := false, fbUsed := false,
          closedRej := x.closedRej || decide (x.openKind = 2) })
      else none := by
  by_cases ha : x.attempt = 1
  · by_cases hk2 : x.openKind = 2 <;> war_simp [find_settleDrop, settleDropEvent, ha, hk2]
  · war_simp [find_settleDrop, settleDropEvent, ha]

theorem step_holderDone (pm : Params) (x : War) :
    step M pm (enc x) ⟨"holderDone", []⟩ =
      if x.srv ≠ 3 then some (enc { x with srv := 3 }) else none := by
  by_cases hs : x.srv = 3 <;> war_simp [find_holderDone, holderDoneEvent, hs]

theorem step_workerRestart (pm : Params) (x : War) :
    step M pm (enc x) ⟨"workerRestart", []⟩ =
      some (enc { x with attempt := 0, rebuilt := false, fbUsed := false, closedRej := false, tableRebuilt := false }) := by
  war_simp [find_workerRestart, workerRestartEvent]

theorem step_rebuild (pm : Params) (x : War) :
    step M pm (enc x) ⟨"rebuild", []⟩ =
      if x.tableRebuilt = false ∧ x.attempt = 0 then
        some (enc { x with
          tableRebuilt := true,
          attempt := if x.srv = 3 then 0 else 1,
          openKind := if x.srv = 1 then 1 else if x.srv = 2 then 2 else 0,
          rebuilt := decide (x.srv ≠ 3),
          fbUsed := false })
      else none := by
  cases htr : x.tableRebuilt
  · by_cases ha : x.attempt = 0
    · by_cases hs3 : x.srv = 3
      · war_simp [find_rebuild, rebuildEvent, htr, ha, hs3]
      · by_cases hs1 : x.srv = 1
        · war_simp [find_rebuild, rebuildEvent, htr, ha, hs3, hs1]
        · by_cases hs2 : x.srv = 2 <;> war_simp [find_rebuild, rebuildEvent, htr, ha, hs3, hs1, hs2]
    · war_simp [find_rebuild, rebuildEvent, htr, ha]
  · war_simp [find_rebuild, rebuildEvent, htr]

/-! ## Accepted event decomposition -/

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = submitEvent ∨ ev = sendOkEvent ∨ ev = sendRevConflictEvent ∨ ev = fallbackResolveEvent ∨
    ev = settleDropEvent ∨ ev = holderDoneEvent ∨ ev = workerRestartEvent ∨ ev = rebuildEvent := by
  simpa [workerAnswerReplayMachine] using h

private theorem accepted_cases {pm : Params} {s s' : State} {e : Event} (h : step M pm s e = some s') :
    (∃ k, k < 3 ∧ e = ⟨"submit", [enumV k]⟩) ∨ e = ⟨"sendOk", []⟩ ∨ e = ⟨"sendRevConflict", []⟩ ∨
    e = ⟨"fallbackResolve", []⟩ ∨ e = ⟨"settleDrop", []⟩ ∨ e = ⟨"holderDone", []⟩ ∨
    e = ⟨"workerRestart", []⟩ ∨ e = ⟨"rebuild", []⟩ := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨v, vs1, a1, rfl, c, h1, -⟩ := bindArgs_cons hb
    obtain ⟨k, rfl, hk⟩ := conforms_enum sz_ak c
    obtain ⟨rfl, -⟩ := bindArgs_nil h1
    exact .inl ⟨k, hk, rfl⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inl rfl)
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inl rfl))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inl rfl)))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inl rfl))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inl rfl)))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inl rfl))))))
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr rfl))))))

private theorem ite_some_enc {c : Prop} [Decidable c] {z : War} {s' : State}
    (h : (if c then some (enc z) else none) = some s') : c ∧ s' = enc z := by
  split at h
  · cases h; exact ⟨‹_›, rfl⟩
  · cases h

theorem accepted_result {pm : Params} {x : War} {e : Event} {s' : State}
    (hsrv : x.srv < 4) (h : step M pm (enc x) e = some s') :
    (∃ k, k < 3 ∧ e = ⟨"submit", [enumV k]⟩ ∧ x.attempt = 0 ∧ (k ≠ 2 ∨ x.closedRej = false) ∧
      s' = enc { x with attempt := 1, openKind := k, rebuilt := false, fbUsed := false }) ∨
    (e = ⟨"sendOk", []⟩ ∧ x.attempt = 1 ∧ (x.rebuilt = true ∨ x.srv = 0) ∧
      s' = enc { x with
        attempt := 0, rebuilt := false, fbUsed := false,
        closedRej := x.closedRej || decide (x.openKind = 2),
        srv := if x.rebuilt then x.srv else if x.openKind = 1 then 1 else if x.openKind = 2 then 2 else x.srv }) ∨
    (e = ⟨"sendRevConflict", []⟩ ∧ x.attempt = 1 ∧ x.openKind = 1 ∧ x.rebuilt = false ∧ x.fbUsed = false ∧
      s' = enc { x with attempt := 2 }) ∨
    (e = ⟨"fallbackResolve", []⟩ ∧ x.attempt = 2 ∧
      s' = enc { x with attempt := if x.srv = 0 then 1 else 0, fbUsed := decide (x.srv = 0) }) ∨
    (e = ⟨"settleDrop", []⟩ ∧ x.attempt = 1 ∧
      s' = enc { x with
        attempt := 0, rebuilt := false, fbUsed := false,
        closedRej := x.closedRej || decide (x.openKind = 2) }) ∨
    (e = ⟨"holderDone", []⟩ ∧ x.srv ≠ 3 ∧ s' = enc { x with srv := 3 }) ∨
    (e = ⟨"workerRestart", []⟩ ∧
      s' = enc { x with attempt := 0, rebuilt := false, fbUsed := false, closedRej := false, tableRebuilt := false }) ∨
    (e = ⟨"rebuild", []⟩ ∧ x.tableRebuilt = false ∧ x.attempt = 0 ∧
      s' = enc { x with
        tableRebuilt := true,
        attempt := if x.srv = 3 then 0 else 1,
        openKind := if x.srv = 1 then 1 else if x.srv = 2 then 2 else 0,
        rebuilt := decide (x.srv ≠ 3), fbUsed := false }) := by
  rcases accepted_cases h with ⟨k, hk, rfl⟩ | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · rw [step_submit pm x k hk] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h; exact .inl ⟨k, hk, rfl, c1, c2, rfl⟩
  · rw [step_sendOk pm x hsrv] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h; exact .inr (.inl ⟨rfl, c1, c2, rfl⟩)
  · rw [step_sendRevConflict] at h; obtain ⟨⟨c1, c2, c3, c4⟩, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inl ⟨rfl, c1, c2, c3, c4, rfl⟩))
  · rw [step_fallbackResolve] at h; obtain ⟨c1, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inl ⟨rfl, c1, rfl⟩)))
  · rw [step_settleDrop] at h; obtain ⟨c1, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inr (.inl ⟨rfl, c1, rfl⟩))))
  · rw [step_holderDone] at h; obtain ⟨c1, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inr (.inr (.inl ⟨rfl, c1, rfl⟩)))))
  · rw [step_workerRestart] at h; cases h; exact .inr (.inr (.inr (.inr (.inr (.inr (.inl ⟨rfl, rfl⟩))))))
  · rw [step_rebuild] at h; obtain ⟨⟨c1, c2⟩, rfl⟩ := ite_some_enc h; exact .inr (.inr (.inr (.inr (.inr (.inr (.inr ⟨rfl, c1, c2, rfl⟩))))))

/-! ## Safety invariant and proof obligations -/

structure Props (x : War) : Prop where
  noneClean : x.attempt = 0 → x.rebuilt = false ∧ x.fbUsed = false
  fbWaitInv : x.attempt = 2 → x.openKind = 1 ∧ x.rebuilt = false ∧ x.fbUsed = false
  rebuiltInv : x.rebuilt = true → x.attempt = 1 ∧ x.fbUsed = false ∧ x.tableRebuilt = true
  fbUsedInv : x.fbUsed = true → x.attempt = 1 ∧ x.openKind = 1 ∧ x.rebuilt = false

def Inv (pm : Params) (s : State) : Prop :=
  M.StateConforms pm s ∧ ∀ x, s = enc x → Props x

theorem init (pm : Params) : Inv pm (initial M pm) := by
  refine ⟨initial_conforms wellTyped pm, ?_⟩
  intro x hx
  have : x = ⟨0, 0, false, false, false, false, 0⟩ := enc_inj (hx.symm.trans rfl)
  subst this
  exact ⟨fun _ => ⟨rfl, rfl⟩, by simp, by simp, by simp⟩

theorem step_inv (pm : Params) (s s' : State) (e : Event) (hi : Inv pm s)
    (h : KanderFormal.step M pm s e = some s') : Inv pm s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, -, -, hsrv⟩ := shape hc
  obtain ⟨hNC, hFW, hRb, hFU⟩ := hp x rfl
  intro y hy
  rcases accepted_result hsrv h with
      ⟨k, hk, -, c1, c2, rfl⟩ | ⟨-, c1, c2, rfl⟩ | ⟨-, c1, c2, c3, c4, rfl⟩ |
      ⟨-, c1, rfl⟩ | ⟨-, c1, rfl⟩ | ⟨-, c1, rfl⟩ | ⟨-, rfl⟩ | ⟨-, c1, c2, rfl⟩ <;>
    obtain rfl := enc_inj hy
  · exact ⟨by simp, by simp, by simp, by simp⟩
  · exact ⟨fun _ => ⟨rfl, rfl⟩, by simp, by simp, by simp⟩
  · exact ⟨by simp, fun _ => ⟨c2, c3, c4⟩, by simp [c3], by simp [c4]⟩
  · obtain ⟨hk1, hrb0, _⟩ := hFW c1
    by_cases hs : x.srv = 0
    · exact ⟨by simp [hs], by simp [hs], by simp [hrb0], fun _ => ⟨by simp [hs], hk1, hrb0⟩⟩
    · exact ⟨fun _ => ⟨hrb0, by simp [hs]⟩, by simp [hs], by simp [hrb0], by simp [hs]⟩
  · exact ⟨fun _ => ⟨rfl, rfl⟩, by simp, by simp, by simp⟩
  · exact ⟨hNC, hFW, hRb, hFU⟩
  · exact ⟨fun _ => ⟨rfl, rfl⟩, by simp, by simp, by simp⟩
  · by_cases hs3 : x.srv = 3
    · exact ⟨fun _ => ⟨by simp [hs3], rfl⟩, by simp [hs3], by simp [hs3], by simp⟩
    · exact ⟨by simp [hs3], by simp [hs3], fun _ => ⟨by simp [hs3], rfl, rfl⟩, by simp⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pm : Params} {s : State} (h : Reachable M pm s) : Inv pm s := cert.reachable h

/-- Single open attempt: while `attempt ≠ 0`, `submit` is refused for every kind. -/
theorem single_open_attempt (pm : Params) (x : War) (ho : x.attempt ≠ 0) (k : Nat) (hk : k < 3) :
    step M pm (enc x) ⟨"submit", [enumV k]⟩ = none := by
  rw [step_submit pm x k hk]; simp [ho]

/-- `closedRejections` permanence: once `closedRej = true`, `submit(rejection)` is refused. -/
theorem closed_rejection_blocks_resubmit (pm : Params) (x : War) (hc : x.closedRej = true) :
    step M pm (enc x) ⟨"submit", [enumV 2]⟩ = none := by
  rw [step_submit pm x 2 (by decide)]; simp [hc]

/-- Single-round fallback: once `fbUsed = true`, `sendRevConflict` is refused. -/
theorem fallback_at_most_once (pm : Params) (x : War) (hf : x.fbUsed = true) :
    step M pm (enc x) ⟨"sendRevConflict", []⟩ = none := by
  rw [step_sendRevConflict]; simp [hf]

/-- Fallback requires non-rebuilt `result` and `activeNote` on server. -/
theorem fallback_requires_non_rebuilt_result_and_active_note (pm : Params) (x : War) :
    (step M pm (enc x) ⟨"sendRevConflict", []⟩ ≠ none ↔
      x.attempt = 1 ∧ x.openKind = 1 ∧ x.rebuilt = false ∧ x.fbUsed = false) ∧
    (x.attempt = 2 → x.srv ≠ 0 →
      step M pm (enc x) ⟨"fallbackResolve", []⟩ = some (enc { x with attempt := 0, fbUsed := false })) := by
  constructor
  · rw [step_sendRevConflict]
    by_cases h : x.attempt = 1 ∧ x.openKind = 1 ∧ x.rebuilt = false ∧ x.fbUsed = false <;> simp [h]
  · intro ha hs
    rw [step_fallbackResolve]; simp [ha, hs]

/-- A `rebuilt` attempt never mutates `srv` on any worker action (`e ≠ holderDone`),
and refuses fallback (`sendRevConflict = none`). -/
theorem rebuilt_never_mutates_srv {pm : Params} {x y : War} {e : Event}
    (hr : Reachable M pm (enc x)) (hrb : x.rebuilt = true) (hne : e ≠ ⟨"holderDone", []⟩)
    (h : step M pm (enc x) e = some (enc y)) :
    y.srv = x.srv ∧ step M pm (enc x) ⟨"sendRevConflict", []⟩ = none := by
  obtain ⟨hc, hp⟩ := reachable_inv hr
  obtain ⟨_, heq, -, -, hsrv⟩ := shape hc
  obtain rfl := enc_inj heq
  constructor
  · rcases accepted_result hsrv h with
        ⟨_, _, -, c1, -, hs⟩ | ⟨-, -, -, hs⟩ | ⟨-, -, -, c3, -, hs⟩ |
        ⟨-, c1, hs⟩ | ⟨-, -, hs⟩ | ⟨he, -, _⟩ | ⟨-, hs⟩ | ⟨-, -, c2, hs⟩
    · have ha1 := ((hp x rfl).rebuiltInv hrb).1; omega
    · obtain rfl := enc_inj hs; simp [hrb]
    · rw [hrb] at c3; cases c3
    · have ha1 := ((hp x rfl).rebuiltInv hrb).1; omega
    · obtain rfl := enc_inj hs; rfl
    · exact absurd he hne
    · obtain rfl := enc_inj hs; rfl
    · have ha1 := ((hp x rfl).rebuiltInv hrb).1; omega
  · rw [step_sendRevConflict]; simp [hrb]

/-- Once the holder has finished (`srv = holderFinal`, 3), `fallbackResolve`
drops the pending fallback and every step preserves `srv = 3`. -/
theorem holder_done_drops_fallback {pm : Params} {x y : War} {e : Event}
    (hsrv : x.srv = 3) (h : step M pm (enc x) e = some (enc y)) :
    y.srv = 3 := by
  rcases accepted_result (by omega : x.srv < 4) h with
      ⟨_, _, -, -, -, hs⟩ | ⟨-, -, c2, hs⟩ | ⟨-, -, -, -, -, hs⟩ |
      ⟨-, -, hs⟩ | ⟨-, -, hs⟩ | ⟨-, c1, _⟩ | ⟨-, hs⟩ | ⟨-, -, -, hs⟩
  · obtain rfl := enc_inj hs; exact hsrv
  · obtain rfl := enc_inj hs
    rcases c2 with hrb | hs0
    · simp [hrb, hsrv]
    · omega
  · obtain rfl := enc_inj hs; exact hsrv
  · obtain rfl := enc_inj hs; exact hsrv
  · obtain rfl := enc_inj hs; exact hsrv
  · exact absurd hsrv c1
  · obtain rfl := enc_inj hs; exact hsrv
  · obtain rfl := enc_inj hs; exact hsrv

/-! ## Non-empty reachability witnesses and negative controls -/

private def p0 : Params := fun _ => 0

theorem witness_fallback_single_round :
    ∃ x, Reachable M p0 (enc x) ∧ x.attempt = 1 ∧ x.fbUsed = true ∧
      step M p0 (enc x) ⟨"sendRevConflict", []⟩ = none := by
  have h0 : Reachable M p0 (enc ⟨0, 0, false, false, false, false, 0⟩) := .init
  have h1 : Reachable M p0 (enc ⟨1, 1, false, false, false, false, 0⟩) :=
    .step _ h0 (by rw [step_submit p0 _ 1 (by decide)]; rfl)
  have h2 : Reachable M p0 (enc ⟨2, 1, false, false, false, false, 0⟩) :=
    .step _ h1 (by rw [step_sendRevConflict]; rfl)
  have h3 : Reachable M p0 (enc ⟨1, 1, false, true, false, false, 0⟩) :=
    .step _ h2 (by rw [step_fallbackResolve]; rfl)
  exact ⟨_, h3, rfl, rfl, fallback_at_most_once p0 _ rfl⟩

theorem witness_holder_done_drops_fallback :
    Reachable M p0 (enc ⟨0, 1, false, false, false, false, 3⟩) := by
  have h0 : Reachable M p0 (enc ⟨0, 0, false, false, false, false, 0⟩) := .init
  have h1 : Reachable M p0 (enc ⟨1, 1, false, false, false, false, 0⟩) :=
    .step _ h0 (by rw [step_submit p0 _ 1 (by decide)]; rfl)
  have h2 : Reachable M p0 (enc ⟨2, 1, false, false, false, false, 0⟩) :=
    .step _ h1 (by rw [step_sendRevConflict]; rfl)
  have h3 : Reachable M p0 (enc ⟨2, 1, false, false, false, false, 3⟩) :=
    .step _ h2 (by rw [step_holderDone]; rfl)
  exact .step _ h3 (by rw [step_fallbackResolve]; rfl)

theorem witness_restart_rebuild_replays_without_mutation :
    Reachable M p0 (enc ⟨0, 1, false, false, false, true, 1⟩) := by
  have h0 : Reachable M p0 (enc ⟨0, 0, false, false, false, false, 0⟩) := .init
  have h1 : Reachable M p0 (enc ⟨1, 1, false, false, false, false, 0⟩) :=
    .step _ h0 (by rw [step_submit p0 _ 1 (by decide)]; rfl)
  have h2 : Reachable M p0 (enc ⟨0, 1, false, false, false, false, 1⟩) :=
    .step _ h1 (by rw [step_sendOk p0 _ (by decide)]; rfl)
  have h3 : Reachable M p0 (enc ⟨0, 1, false, false, false, false, 1⟩) :=
    .step _ h2 (by rw [step_workerRestart])
  have h4 : Reachable M p0 (enc ⟨1, 1, true, false, false, true, 1⟩) :=
    .step _ h3 (by rw [step_rebuild]; rfl)
  exact .step _ h4 (by rw [step_sendOk p0 _ (by decide)]; rfl)

theorem witness_closed_rejection_blocks_resubmit :
    ∃ x, Reachable M p0 (enc x) ∧ x.closedRej = true ∧
      step M p0 (enc x) ⟨"submit", [enumV 2]⟩ = none := by
  have h0 : Reachable M p0 (enc ⟨0, 0, false, false, false, false, 0⟩) := .init
  have h1 : Reachable M p0 (enc ⟨1, 2, false, false, false, false, 0⟩) :=
    .step _ h0 (by rw [step_submit p0 _ 2 (by decide)]; rfl)
  have h2 : Reachable M p0 (enc ⟨0, 2, false, false, true, false, 0⟩) :=
    .step _ h1 (by rw [step_settleDrop]; rfl)
  exact ⟨_, h2, rfl, closed_rejection_blocks_resubmit p0 _ rfl⟩

theorem neg_rebuilt_fallback_refused (pm : Params) (x : War) (hrb : x.rebuilt = true) :
    step M pm (enc x) ⟨"sendRevConflict", []⟩ = none := by
  rw [step_sendRevConflict]; simp [hrb]

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``single_open_attempt,
  ``closed_rejection_blocks_resubmit,
  ``fallback_at_most_once,
  ``fallback_requires_non_rebuilt_result_and_active_note,
  ``rebuilt_never_mutates_srv,
  ``holder_done_drops_fallback,
  ``witness_fallback_single_round,
  ``witness_holder_done_drops_fallback,
  ``witness_restart_rebuild_replays_without_mutation,
  ``witness_closed_rejection_blocks_resubmit,
  ``neg_rebuilt_fallback_refused
]

end KanderFormal.Proofs.WorkerAnswerReplay
