import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Machines.ReviewRun

namespace KanderFormal.Proofs.ReviewRun

open KanderFormal KanderFormal.Machines.ReviewRun KanderFormal.Proofs.Scalar

abbrev M := reviewRunMachine

theorem wellTyped : M.wellTyped = true := by decide

structure Rn where
  phase : Nat
  launch : Nat
  exec : Nat
  exitZero : Bool
  prompt : Bool
  contract : Bool
  evidence : Bool
  originals : Bool
  published : Bool
  skipped : Bool
  abandoned : Bool

def enc (x : Rn) : State :=
  [("phase", enumV x.phase), ("launch", enumV x.launch), ("exec", enumV x.exec), ("exitZero", boolV x.exitZero),
    ("prompt", boolV x.prompt), ("contract", boolV x.contract), ("evidence", boolV x.evidence),
    ("originals", boolV x.originals), ("published", boolV x.published), ("skipped", boolV x.skipped), ("abandoned", boolV x.abandoned)]

theorem enc_inj {x y : Rn} (h : enc x = enc y) : x = y := by
  cases x; cases y; simp [enc, enumV, boolV] at h; obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := h; rfl

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.phase < 8 ∧ x.launch < 4 ∧ x.exec < 6 := by
  obtain ⟨hn, hc⟩ := h
  match s, hn with
  | [(_, v1), (_, v2), (_, v3), (_, v4), (_, v5), (_, v6), (_, v7), (_, v8), (_, v9), (_, v10), (_, v11)], hn =>
    simp [reviewRunMachine] at hn
    obtain ⟨rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl⟩ := hn
    obtain ⟨_, ht1, c1⟩ := hc "phase" v1 (by simp [lookup])
    obtain ⟨_, ht2, c2⟩ := hc "launch" v2 (by simp [lookup])
    obtain ⟨_, ht3, c3⟩ := hc "exec" v3 (by simp [lookup])
    obtain ⟨_, ht4, c4⟩ := hc "exitZero" v4 (by simp [lookup])
    obtain ⟨_, ht5, c5⟩ := hc "prompt" v5 (by simp [lookup])
    obtain ⟨_, ht6, c6⟩ := hc "contract" v6 (by simp [lookup])
    obtain ⟨_, ht7, c7⟩ := hc "evidence" v7 (by simp [lookup])
    obtain ⟨_, ht8, c8⟩ := hc "originals" v8 (by simp [lookup])
    obtain ⟨_, ht9, c9⟩ := hc "published" v9 (by simp [lookup])
    obtain ⟨_, ht10, c10⟩ := hc "skipped" v10 (by simp [lookup])
    obtain ⟨_, ht11, c11⟩ := hc "abandoned" v11 (by simp [lookup])
    cases (rfl : M.fieldTy "phase" = some (.scalar (.enum "phase"))).symm.trans ht1
    cases (rfl : M.fieldTy "launch" = some (.scalar (.enum "launch"))).symm.trans ht2
    cases (rfl : M.fieldTy "exec" = some (.scalar (.enum "exec"))).symm.trans ht3
    cases (rfl : M.fieldTy "exitZero" = some (.scalar .bool)).symm.trans ht4
    cases (rfl : M.fieldTy "prompt" = some (.scalar .bool)).symm.trans ht5
    cases (rfl : M.fieldTy "contract" = some (.scalar .bool)).symm.trans ht6
    cases (rfl : M.fieldTy "evidence" = some (.scalar .bool)).symm.trans ht7
    cases (rfl : M.fieldTy "originals" = some (.scalar .bool)).symm.trans ht8
    cases (rfl : M.fieldTy "published" = some (.scalar .bool)).symm.trans ht9
    cases (rfl : M.fieldTy "skipped" = some (.scalar .bool)).symm.trans ht10
    cases (rfl : M.fieldTy "abandoned" = some (.scalar .bool)).symm.trans ht11
    obtain ⟨i1, rfl, h1⟩ := conforms_enum (rfl : M.enumSize "phase" = some 8) c1
    obtain ⟨i2, rfl, h2⟩ := conforms_enum (rfl : M.enumSize "launch" = some 4) c2
    obtain ⟨i3, rfl, h3⟩ := conforms_enum (rfl : M.enumSize "exec" = some 6) c3
    obtain ⟨b4, rfl⟩ := conforms_bool c4; obtain ⟨b5, rfl⟩ := conforms_bool c5
    obtain ⟨b6, rfl⟩ := conforms_bool c6; obtain ⟨b7, rfl⟩ := conforms_bool c7
    obtain ⟨b8, rfl⟩ := conforms_bool c8; obtain ⟨b9, rfl⟩ := conforms_bool c9
    obtain ⟨b10, rfl⟩ := conforms_bool c10; obtain ⟨b11, rfl⟩ := conforms_bool c11
    exact ⟨⟨i1, i2, i3, b4, b5, b6, b7, b8, b9, b10, b11⟩, rfl, h1, h2, h3⟩

private theorem bind_ite_none {α β : Type} (c : Prop) [Decidable c] (x : Option α) (f : α → Option β) :
    (if c then x else none).bind f = if c then x.bind f else none := by split <;> rfl

local macro "rn_step" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, M, reviewRunMachine, Machine.findEvent, Machine.enumSize, Machine.ctorsOf,
      Machine.fieldTy, Machine.findField, lookup, createEvent, retryEvent, updateEvent, storePromptEvent,
      storeContractEvent, storeEvidenceEvent, storeEvent, finalizeEvent, stageEvent, skipEvent, verifyEvent,
      passSkippedEvent, abandonEvent, abandonFacts, createFacts, retryFacts, finalizeFacts,
      phaseArg, launchArg, execArg, phaseIs, execIs, launchIs, exists_, open_, nonFinalPhase, allArgs,
      boolArgs, bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, natAdd, boolAnd, boolOr, boolNot,
      indexOf, enumV, boolV, natV, f, a, tt, ff, andE, orE, notE, eq, evalAssigns, applyUpdates, enc,
      or_assoc, and_assoc, Bool.and_assoc, Bool.or_assoc, map_ite, bind_ite_none, ite_and_self, ite_ite_none, $ts,*])

theorem step_create (p : Params) (x : Rn) (i c b r : Bool) :
    step M p (enc x) ⟨"create", [boolV i, boolV c, boolV b, boolV r]⟩ =
      if x.phase = 0 ∧ i = true ∧ c = true ∧ b = true ∧ r = true then
        some (enc { x with phase := 1, launch := 0, exec := 0, exitZero := true }) else none := by
  rn_step []

theorem step_retry (p : Params) (x : Rn) (i c s b r : Bool) :
    step M p (enc x) ⟨"retry", [boolV i, boolV c, boolV s, boolV b, boolV r]⟩ =
      if x.phase ≠ 0 ∧ i = true ∧ c = true ∧ s = true ∧ b = true ∧ r = true ∧ x.abandoned = false then
        some (enc x) else none := by
  rn_step []

theorem step_update (p : Params) (x : Rn) (tp tl te : Nat) (ez si : Bool) :
    step M p (enc x) ⟨"update", [enumV tp, enumV tl, enumV te, boolV ez, boolV si]⟩ =
      if tp < 8 ∧ tl < 4 ∧ te < 6 ∧ x.phase ≠ 0 ∧ x.phase ≠ 6 ∧ tp ≠ 0 ∧ tp ≠ 6 ∧ tp ≠ 7 ∧ si = true then
        some (enc { x with phase := tp, launch := tl, exec := te, exitZero := ez }) else none := by
  rn_step []
  split <;> split <;> first | rfl | (exfalso; simp_all; done) | (exfalso; simp_all; omega)

theorem step_storePrompt (p : Params) (x : Rn) (s : Bool) :
    step M p (enc x) ⟨"storePrompt", [boolV s]⟩ =
      if x.phase = 1 ∧ (x.prompt = false ∨ s = true) then some (enc { x with prompt := true }) else none := by
  rn_step []

theorem step_storeContract (p : Params) (x : Rn) (s : Bool) :
    step M p (enc x) ⟨"storeContract", [boolV s]⟩ =
      if x.phase = 1 ∧ (x.contract = false ∨ s = true) then some (enc { x with contract := true }) else none := by
  rn_step []

theorem step_storeEvidence (p : Params) (x : Rn) (s : Bool) :
    step M p (enc x) ⟨"storeEvidence", [boolV s]⟩ =
      if x.phase = 1 ∧ (x.evidence = false ∨ s = true) then some (enc { x with evidence := true }) else none := by
  rn_step []

def finalized (x : Rn) (l e : Nat) (ez inv : Bool) : Rn :=
  let ex := if e = 1 ∧ inv = true then 3 else e
  let z := if e = 1 ∧ inv = true then false else ez
  { x with phase := 6, launch := l, exec := ex, exitZero := z, originals := true }

theorem step_finalize (p : Params) (x : Rn) (l e : Nat) (ez ro rs inv cm si : Bool) :
    step M p (enc x) ⟨"finalize", [enumV l, enumV e, boolV ez, boolV ro, boolV rs, boolV inv, boolV cm, boolV si]⟩ =
      if l < 4 ∧ e < 6 ∧ x.phase ≠ 0 ∧ x.phase ≠ 6 ∧ si = true ∧ (e ≠ 1 ∨ ez = true ∧ l = 2 ∧ ro = true) ∧
          (e = 1 ∨ ez = false ∧ rs = true) ∧ cm = true then
        some (enc (finalized x l e ez inv)) else none := by
  cases inv <;> by_cases he : e = 1 <;> rn_step [he, finalized] <;>
    (split <;> split <;> first | rfl | (exfalso; simp_all; done) | (exfalso; simp_all; omega))

theorem step_stage (p : Params) (x : Rn) (si g ex m ig : Bool) :
    step M p (enc x) ⟨"stage", [boolV si, boolV g, boolV ex, boolV m, boolV ig]⟩ =
      if x.phase = 6 ∧ si = true ∧ g = true ∧ x.skipped = false ∧ x.published = false ∧ ex = false ∧ m = true ∧
          ig = true ∧ x.abandoned = false then some (enc { x with published := true }) else none := by
  rn_step []

theorem step_skip (p : Params) (x : Rn) (si g ex : Bool) :
    step M p (enc x) ⟨"skip", [boolV si, boolV g, boolV ex]⟩ =
      if x.phase = 6 ∧ si = true ∧ g = true ∧ x.skipped = false ∧ x.published = false ∧ ex = true ∧
          x.abandoned = false then
        some (enc { x with published := true, skipped := true }) else none := by
  rn_step []

theorem step_verify (p : Params) (x : Rn) (si g ig v : Bool) :
    step M p (enc x) ⟨"verify", [boolV si, boolV g, boolV ig, boolV v]⟩ =
      if x.phase = 6 ∧ si = true ∧ g = true ∧ x.published = true ∧ x.skipped = false ∧ ig = true ∧ v = true ∧
          x.abandoned = false then
        some (enc x) else none := by
  rn_step []

theorem step_passSkipped (p : Params) (x : Rn) (si g : Bool) :
    step M p (enc x) ⟨"passSkipped", [boolV si, boolV g]⟩ =
      if x.phase = 6 ∧ si = true ∧ g = true ∧ x.skipped = true ∧ x.abandoned = false then
        some (enc x) else none := by
  rn_step []

theorem step_abandon (p : Params) (x : Rn) (si g d lv nc bo ns : Bool) :
    step M p (enc x) ⟨"abandon", [boolV si, boolV g, boolV d, boolV lv, boolV nc, boolV bo, boolV ns]⟩ =
      if x.phase = 6 ∧ (x.published = false ∨ x.skipped = true) ∧ x.abandoned = false ∧ si = true ∧ g = true ∧
          d = true ∧ lv = true ∧ nc = true ∧ bo = true ∧ ns = true then
        some (enc { x with published := true, skipped := true, abandoned := true }) else none := by
  rn_step []

end KanderFormal.Proofs.ReviewRun
