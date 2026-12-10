import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.HostRegistry

/-
Step evaluation lemmas, state encoding, and safety certificate for the host
registry decision kernel (`formal/KanderFormal/Machines/HostRegistry.lean`).
-/
namespace KanderFormal.Proofs.HostRegistry

open KanderFormal KanderFormal.Machines.HostRegistry KanderFormal.Proofs.Scalar

abbrev M := hostRegistryMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Explicit state components of `hostregistry`.
`phase`: 0 `idle`, 1 `pendingWrite`. -/
structure HSt where
  phase : Nat
  found : Bool
  conflictActive : Bool
  conflictTriggered : Bool
  recentCount : Nat
  prevFound : Bool
  prevConflictActive : Bool
  prevRecentCount : Nat
  viewOnline : Bool
  viewConflict : Bool
  deriving DecidableEq

def enc (x : HSt) : State := [
  ("phase", enumV x.phase),
  ("found", boolV x.found),
  ("conflictActive", boolV x.conflictActive),
  ("conflictTriggered", boolV x.conflictTriggered),
  ("recentCount", natV x.recentCount),
  ("prevFound", boolV x.prevFound),
  ("prevConflictActive", boolV x.prevConflictActive),
  ("prevRecentCount", natV x.prevRecentCount),
  ("viewOnline", boolV x.viewOnline),
  ("viewConflict", boolV x.viewConflict)
]

theorem enc_inj {x y : HSt} (h : enc x = enc y) : x = y := by
  cases x; cases y
  simp [enc, enumV, boolV, natV] at h
  obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := h
  rfl

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.phase < 2 ∧ x.recentCount ≤ p "maxRecent" ∧ x.prevRecentCount ≤ p "maxRecent" := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4), (_, v5), (_, v6), (_, v7), (_, v8), (_, v9), (_, v10)], hn =>
    simp [hostRegistryMachine] at hn
    obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨t1, ht1, c1⟩ := hc "phase" v1 (by simp [lookup])
    obtain ⟨t2, ht2, c2⟩ := hc "found" v2 (by simp [lookup])
    obtain ⟨t3, ht3, c3⟩ := hc "conflictActive" v3 (by simp [lookup])
    obtain ⟨t4, ht4, c4⟩ := hc "conflictTriggered" v4 (by simp [lookup])
    obtain ⟨t5, ht5, c5⟩ := hc "recentCount" v5 (by simp [lookup])
    obtain ⟨t6, ht6, c6⟩ := hc "prevFound" v6 (by simp [lookup])
    obtain ⟨t7, ht7, c7⟩ := hc "prevConflictActive" v7 (by simp [lookup])
    obtain ⟨t8, ht8, c8⟩ := hc "prevRecentCount" v8 (by simp [lookup])
    obtain ⟨t9, ht9, c9⟩ := hc "viewOnline" v9 (by simp [lookup])
    obtain ⟨t10, ht10, c10⟩ := hc "viewConflict" v10 (by simp [lookup])
    cases (rfl : M.fieldTy "phase" = some (.scalar (.enum "phase"))).symm.trans ht1
    cases (rfl : M.fieldTy "found" = some (.scalar .bool)).symm.trans ht2
    cases (rfl : M.fieldTy "conflictActive" = some (.scalar .bool)).symm.trans ht3
    cases (rfl : M.fieldTy "conflictTriggered" = some (.scalar .bool)).symm.trans ht4
    cases (rfl : M.fieldTy "recentCount" = some (.scalar (.nat "maxRecent"))).symm.trans ht5
    cases (rfl : M.fieldTy "prevFound" = some (.scalar .bool)).symm.trans ht6
    cases (rfl : M.fieldTy "prevConflictActive" = some (.scalar .bool)).symm.trans ht7
    cases (rfl : M.fieldTy "prevRecentCount" = some (.scalar (.nat "maxRecent"))).symm.trans ht8
    cases (rfl : M.fieldTy "viewOnline" = some (.scalar .bool)).symm.trans ht9
    cases (rfl : M.fieldTy "viewConflict" = some (.scalar .bool)).symm.trans ht10
    obtain ⟨ph, rfl, hph⟩ := conforms_enum (rfl : M.enumSize "phase" = some 2) c1
    obtain ⟨fd, rfl⟩ := conforms_bool c2
    obtain ⟨ca, rfl⟩ := conforms_bool c3
    obtain ⟨ct, rfl⟩ := conforms_bool c4
    obtain ⟨rc, rfl, hrc⟩ := conforms_nat c5
    obtain ⟨pfd, rfl⟩ := conforms_bool c6
    obtain ⟨pca, rfl⟩ := conforms_bool c7
    obtain ⟨prc, rfl, hprc⟩ := conforms_nat c8
    obtain ⟨vo, rfl⟩ := conforms_bool c9
    obtain ⟨vc, rfl⟩ := conforms_bool c10
    exact ⟨⟨ph, fd, ca, ct, rc, pfd, pca, prc, vo, vc⟩, rfl, hph, hrc, hprc⟩

/-! ## Step evaluation lemmas -/

theorem find_begin : M.findEvent "beginHeartbeat" = some beginHeartbeatEvent := rfl
theorem find_commit : M.findEvent "commitWrite" = some commitWriteEvent := rfl
theorem find_rollback : M.findEvent "rollbackWrite" = some rollbackWriteEvent := rfl
theorem find_prune : M.findEvent "pruneEntry" = some pruneEntryEvent := rfl
theorem find_evict : M.findEvent "evictOrder" = some evictOrderEvent := rfl
theorem find_view : M.findEvent "viewStatus" = some viewStatusEvent := rfl
theorem ctors_phase : M.ctorsOf "phase" = some ["idle", "pendingWrite"] := rfl
theorem ctors_time : M.ctorsOf "timeOrder" = some ["lt", "eq", "gt"] := rfl
theorem size_phase : M.enumSize "phase" = some 2 := rfl
theorem size_time : M.enumSize "timeOrder" = some 3 := rfl
theorem ty_phase : M.fieldTy "phase" = some (.scalar (.enum "phase")) := rfl
theorem ty_found : M.fieldTy "found" = some (.scalar .bool) := rfl
theorem ty_conflictActive : M.fieldTy "conflictActive" = some (.scalar .bool) := rfl
theorem ty_conflictTriggered : M.fieldTy "conflictTriggered" = some (.scalar .bool) := rfl
theorem ty_recentCount : M.fieldTy "recentCount" = some (.scalar (.nat "maxRecent")) := rfl
theorem ty_prevFound : M.fieldTy "prevFound" = some (.scalar .bool) := rfl
theorem ty_prevConflictActive : M.fieldTy "prevConflictActive" = some (.scalar .bool) := rfl
theorem ty_prevRecentCount : M.fieldTy "prevRecentCount" = some (.scalar (.nat "maxRecent")) := rfl
theorem ty_viewOnline : M.fieldTy "viewOnline" = some (.scalar .bool) := rfl
theorem ty_viewConflict : M.fieldTy "viewConflict" = some (.scalar .bool) := rfl

macro "hr_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, find_begin, find_commit, find_rollback, find_prune, find_evict, find_view,
      ctors_phase, ctors_time, size_phase, size_time, ty_phase, ty_found, ty_conflictActive,
      ty_conflictTriggered, ty_recentCount, ty_prevFound, ty_prevConflictActive, ty_prevRecentCount,
      ty_viewOnline, ty_viewConflict, lookup, beginHeartbeatEvent, commitWriteEvent, rollbackWriteEvent,
      pruneEntryEvent, evictOrderEvent, viewStatusEvent, boolArg, countArg, phaseLit, phaseIs, timeLit,
      bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, natAdd, boolAnd, boolOr, boolNot, indexOf,
      enumV, boolV, natV, f, a, p, eq, lt, ge, andE, orE, notE, evalAssigns, applyUpdates, enc,
      map_ite, ite_and_self, ite_ite_none, $ts,*])

def nextRecent (maxR : Nat) (inRecent : Bool) (prunedCount : Nat) : Nat :=
  if inRecent then prunedCount
  else if prunedCount < maxR then prunedCount + 1
  else maxR

theorem nextRecent_le {maxR prunedCount : Nat} {inRecent : Bool} (h : prunedCount ≤ maxR) :
    nextRecent maxR inRecent prunedCount ≤ maxR := by
  unfold nextRecent
  split
  · exact h
  · split <;> omega

def beginNextState (maxR : Nat) (x : HSt) (sameWorker inPrunedRecent : Bool) (prunedCount : Nat) : HSt :=
  let trig := x.found && inPrunedRecent && !sameWorker
  { phase := 1
    found := true
    conflictActive := (x.found && x.conflictActive) || trig
    conflictTriggered := trig
    recentCount := nextRecent maxR inPrunedRecent prunedCount
    prevFound := x.found
    prevConflictActive := x.conflictActive
    prevRecentCount := x.recentCount
    viewOnline := x.viewOnline
    viewConflict := x.viewConflict }

set_option maxHeartbeats 800000 in
theorem step_beginHeartbeat (pr : Params) (x : HSt) (hrc : x.recentCount ≤ pr "maxRecent")
    (nameUsedByOther sameWorker inPrunedRecent : Bool) (prunedCount : Nat) :
    step M pr (enc x) ⟨"beginHeartbeat", [boolV nameUsedByOther, boolV sameWorker, boolV inPrunedRecent, natV prunedCount]⟩ =
      if prunedCount ≤ pr "maxRecent" ∧ x.phase = 0 ∧ nameUsedByOther = false ∧
          (x.found = true ∨ (sameWorker = false ∧ inPrunedRecent = false ∧ prunedCount = 0)) ∧
          (inPrunedRecent = false ∨ 1 ≤ prunedCount ∨ pr "maxRecent" = 0) then
        some (enc (beginNextState (pr "maxRecent") x sameWorker inPrunedRecent prunedCount))
      else none := by
  by_cases hpc : prunedCount ≤ pr "maxRecent"
  · by_cases hph : x.phase = 0
    · cases nameUsedByOther
      · cases hfd : x.found
        · cases sameWorker
          · cases inPrunedRecent
            · by_cases hpc0 : prunedCount = 0
              · subst hpc0
                by_cases hlt : 0 < pr "maxRecent"
                · have h1 : 1 ≤ pr "maxRecent" := by omega
                  hr_simp [beginNextState, nextRecent, hpc, hph, hrc, hfd, hlt, h1]
                · hr_simp [beginNextState, nextRecent, hpc, hph, hrc, hfd, hlt]
              · hr_simp [hpc, hph, hfd, hpc0]
            · hr_simp [hpc, hph, hfd]
          · hr_simp [hpc, hph, hfd]
        · cases inPrunedRecent
          · by_cases hlt : prunedCount < pr "maxRecent"
            · have h1 : prunedCount + 1 ≤ pr "maxRecent" := by omega
              cases sameWorker <;> cases hca : x.conflictActive <;>
                hr_simp [beginNextState, nextRecent, hpc, hph, hrc, hfd, hlt, h1, hca]
            · cases sameWorker <;> cases hca : x.conflictActive <;>
                hr_simp [beginNextState, nextRecent, hpc, hph, hrc, hfd, hlt, hca]
          · by_cases hok : 1 ≤ prunedCount ∨ pr "maxRecent" = 0
            · rcases hok with h1 | h0
              · cases sameWorker <;> cases hca : x.conflictActive <;>
                  hr_simp [beginNextState, nextRecent, hpc, hph, hrc, hfd, hca, h1]
              · have hpc0 : prunedCount = 0 := by omega
                have hrc0 : x.recentCount = 0 := by omega
                subst hpc0
                cases sameWorker <;> cases hca : x.conflictActive <;>
                  hr_simp [beginNextState, nextRecent, hpc, hph, hrc, hrc0, hfd, hca, h0]
            · have h1 : ¬ (1 ≤ prunedCount) := fun h => hok (.inl h)
              have h0 : pr "maxRecent" ≠ 0 := fun h => hok (.inr h)
              hr_simp [hpc, hph, hfd, h1, h0]
      · hr_simp [hpc, hph]
    · hr_simp [hpc, hph]
  · hr_simp [hpc]

theorem step_commitWrite (pr : Params) (x : HSt) :
    step M pr (enc x) ⟨"commitWrite", []⟩ =
      if x.phase = 1 then
        some (enc { x with phase := 0, conflictTriggered := false, prevFound := false,
                           prevConflictActive := false, prevRecentCount := 0 })
      else none := by
  hr_simp []

theorem step_rollbackWrite (pr : Params) (x : HSt) (hprc : x.prevRecentCount ≤ pr "maxRecent") :
    step M pr (enc x) ⟨"rollbackWrite", []⟩ =
      if x.phase = 1 then
        some (enc { x with phase := 0, found := x.prevFound, conflictActive := x.prevConflictActive,
                           recentCount := x.prevRecentCount, conflictTriggered := false,
                           prevFound := false, prevConflictActive := false, prevRecentCount := 0 })
      else none := by
  hr_simp [hprc]

theorem step_pruneEntry (pr : Params) (x : HSt) (elapsedLtWindow : Bool) :
    step M pr (enc x) ⟨"pruneEntry", [boolV elapsedLtWindow]⟩ =
      if elapsedLtWindow = true then some (enc x) else none := by
  cases elapsedLtWindow <;> hr_simp []

theorem step_evictOrder (pr : Params) (x : HSt) (timeCmp : Nat) (idLt : Bool) :
    step M pr (enc x) ⟨"evictOrder", [enumV timeCmp, boolV idLt]⟩ =
      if timeCmp < 3 ∧ (timeCmp = 0 ∨ (timeCmp = 1 ∧ idLt = true)) then some (enc x) else none := by
  by_cases hlt : timeCmp < 3
  · cases idLt <;> hr_simp [hlt] <;> split <;> simp_all <;> omega
  · hr_simp [hlt]

theorem step_viewStatus (pr : Params) (x : HSt) (lastLt conflictPresent conflictLt : Bool) :
    step M pr (enc x) ⟨"viewStatus", [boolV lastLt, boolV conflictPresent, boolV conflictLt]⟩ =
      if x.phase = 0 then
        some (enc { x with viewOnline := lastLt, viewConflict := conflictPresent && conflictLt })
      else none := by
  cases lastLt <;> cases conflictPresent <;> cases conflictLt <;> hr_simp []

/-! ## Accepted event classification -/

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = beginHeartbeatEvent ∨ ev = commitWriteEvent ∨ ev = rollbackWriteEvent ∨
      ev = pruneEntryEvent ∨ ev = evictOrderEvent ∨ ev = viewStatusEvent := by
  simpa [hostRegistryMachine] using h

theorem bool_cons {pr : Params} {n : String} {ds : List ArgDecl} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M pr (boolArg n :: ds) vs = some args) :
    ∃ b vs' args', vs = boolV b :: vs' ∧ bindArgs M pr ds vs' = some args' := by
  obtain ⟨v, vs', a, rfl, c, h', -⟩ := bindArgs_cons h
  obtain ⟨b, rfl⟩ := conforms_bool c
  exact ⟨b, vs', a, rfl, h'⟩

theorem count_cons {pr : Params} {n : String} {ds : List ArgDecl} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M pr (countArg n :: ds) vs = some args) :
    ∃ c vs' args', vs = natV c :: vs' ∧ c ≤ pr "maxRecent" ∧ bindArgs M pr ds vs' = some args' := by
  obtain ⟨v, vs', a, rfl, hc, h', -⟩ := bindArgs_cons h
  obtain ⟨c, rfl, hle⟩ := conforms_nat hc
  exact ⟨c, vs', a, rfl, hle, h'⟩

theorem time_cons {pr : Params} {ds : List ArgDecl} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M pr ({ name := "timeCmp", ty := .scalar (.enum "timeOrder") } :: ds) vs = some args) :
    ∃ tc vs' args', vs = enumV tc :: vs' ∧ tc < 3 ∧ bindArgs M pr ds vs' = some args' := by
  obtain ⟨v, vs', a, rfl, hc, h', -⟩ := bindArgs_cons h
  obtain ⟨tc, rfl, hlt⟩ := conforms_enum size_time hc
  exact ⟨tc, vs', a, rfl, hlt, h'⟩

theorem accepted_cases {pr : Params} {s s' : State} {e : Event} (h : step M pr s e = some s') :
    (∃ nu sw ir pc, e = ⟨"beginHeartbeat", [boolV nu, boolV sw, boolV ir, natV pc]⟩) ∨
    e = ⟨"commitWrite", []⟩ ∨
    e = ⟨"rollbackWrite", []⟩ ∨
    (∃ el, e = ⟨"pruneEntry", [boolV el]⟩) ∨
    (∃ tc il, e = ⟨"evictOrder", [enumV tc, boolV il]⟩) ∨
    (∃ ll cp cl, e = ⟨"viewStatus", [boolV ll, boolV cp, boolV cl]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨nu, vs1, a1, rfl, h1⟩ := bool_cons hb
    obtain ⟨sw, vs2, a2, rfl, h2⟩ := bool_cons h1
    obtain ⟨ir, vs3, a3, rfl, h3⟩ := bool_cons h2
    obtain ⟨pc, vs4, a4, rfl, -, h4⟩ := count_cons h3
    obtain ⟨rfl, -⟩ := bindArgs_nil h4
    exact .inl ⟨nu, sw, ir, pc, rfl⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb
    exact .inr (.inl rfl)
  · obtain ⟨rfl, -⟩ := bindArgs_nil hb
    exact .inr (.inr (.inl rfl))
  · obtain ⟨el, vs1, a1, rfl, h1⟩ := bool_cons hb
    obtain ⟨rfl, -⟩ := bindArgs_nil h1
    exact .inr (.inr (.inr (.inl ⟨el, rfl⟩)))
  · obtain ⟨tc, vs1, a1, rfl, -, h1⟩ := time_cons hb
    obtain ⟨il, vs2, a2, rfl, h2⟩ := bool_cons h1
    obtain ⟨rfl, -⟩ := bindArgs_nil h2
    exact .inr (.inr (.inr (.inr (.inl ⟨tc, il, rfl⟩))))
  · obtain ⟨ll, vs1, a1, rfl, h1⟩ := bool_cons hb
    obtain ⟨cp, vs2, a2, rfl, h2⟩ := bool_cons h1
    obtain ⟨cl, vs3, a3, rfl, h3⟩ := bool_cons h2
    obtain ⟨rfl, -⟩ := bindArgs_nil h3
    exact .inr (.inr (.inr (.inr (.inr ⟨ll, cp, cl, rfl⟩))))

/-! ## Safety invariant and certificate -/

structure Props (x : HSt) : Prop where
  idleClean : x.phase = 0 →
    x.conflictTriggered = false ∧ x.prevFound = false ∧ x.prevConflictActive = false ∧ x.prevRecentCount = 0
  unfoundClean : x.found = false → x.conflictActive = false ∧ x.recentCount = 0
  pendingFound : x.phase = 1 → x.found = true
  prevUnfoundClean : x.phase = 1 → x.prevFound = false → x.prevConflictActive = false ∧ x.prevRecentCount = 0
  triggerSound : x.phase = 1 → x.conflictTriggered = true → x.conflictActive = true ∧ x.prevFound = true

def Inv (pr : Params) (s : State) : Prop :=
  M.StateConforms pr s ∧ ∀ x, s = enc x → Props x

theorem init (pr : Params) : Inv pr (initial M pr) := by
  refine ⟨initial_conforms wellTyped pr, ?_⟩
  intro x hx
  have h0 : x = ⟨0, false, false, false, 0, false, false, 0, false, false⟩ := enc_inj (hx.symm.trans rfl)
  subst h0
  exact ⟨fun _ => ⟨rfl, rfl, rfl, rfl⟩, fun _ => ⟨rfl, rfl⟩, by simp, by simp, by simp⟩

theorem step_inv (pr : Params) (s s' : State) (e : Event) (hi : Inv pr s)
    (h : KanderFormal.step M pr s e = some s') : Inv pr s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hph, hrc, hprc⟩ := shape hc
  obtain ⟨Pidle, Punfound, Ppend, Pprev, Ptrig⟩ := hp x rfl
  intro y hy
  rcases accepted_cases h with ⟨nu, sw, ir, pc, rfl⟩ | rfl | rfl | ⟨el, rfl⟩ | ⟨tc, il, rfl⟩ | ⟨ll, cp, cl, rfl⟩
  · rw [step_beginHeartbeat pr x hrc] at h
    split at h
    · cases h
      obtain rfl := enc_inj hy
      refine ⟨by simp [beginNextState], by simp [beginNextState], fun _ => rfl, ?_, ?_⟩
      · intro _ hpf
        exact Punfound hpf
      · intro _ htr
        dsimp only [beginNextState] at htr ⊢
        simp only [Bool.and_eq_true, Bool.not_eq_true'] at htr
        simp [htr]
    · cases h
  · rw [step_commitWrite] at h
    split at h
    · rename_i hg
      cases h
      obtain rfl := enc_inj hy
      refine ⟨fun _ => ⟨rfl, rfl, rfl, rfl⟩, ?_, by simp, by simp, by simp⟩
      intro hf
      dsimp only at hf
      exact absurd (Ppend hg) (by simp [hf])
    · cases h
  · rw [step_rollbackWrite pr x hprc] at h
    split at h
    · rename_i hg
      cases h
      obtain rfl := enc_inj hy
      refine ⟨fun _ => ⟨rfl, rfl, rfl, rfl⟩, ?_, by simp, by simp, by simp⟩
      intro hpf
      exact Pprev hg hpf
    · cases h
  · rw [step_pruneEntry] at h
    split at h
    · cases h; obtain rfl := enc_inj hy; exact ⟨Pidle, Punfound, Ppend, Pprev, Ptrig⟩
    · cases h
  · rw [step_evictOrder] at h
    split at h
    · cases h; obtain rfl := enc_inj hy; exact ⟨Pidle, Punfound, Ppend, Pprev, Ptrig⟩
    · cases h
  · rw [step_viewStatus] at h
    split at h
    · cases h; obtain rfl := enc_inj hy; exact ⟨Pidle, Punfound, Ppend, Pprev, Ptrig⟩
    · cases h

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pr : Params} {s : State} (h : Reachable M pr s) : Inv pr s := cert.reachable h

end KanderFormal.Proofs.HostRegistry
