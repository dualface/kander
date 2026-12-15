import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ResidualEffective

namespace KanderFormal.Proofs.ResidualEffective

open KanderFormal KanderFormal.Machines.ResidualEffective KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := residualEffectiveMachine

theorem wellTyped : M.wellTyped = true := by decide

structure EffSt where
  hasDecision : Bool
  decisionState : Nat
  decisionSeqHi : Nat
  decisionSeqLo : Nat
  hasProposal : Bool
  proposalState : Nat
  proposalSeqHi : Nat
  proposalSeqLo : Nat
  decisionUpdated : Bool
  proposalUpdated : Bool
  deriving DecidableEq, Repr

def enc (x : EffSt) : State := [
  ("hasDecision", boolV x.hasDecision),
  ("decisionState", enumV x.decisionState),
  ("decisionSeqHi", natV x.decisionSeqHi),
  ("decisionSeqLo", natV x.decisionSeqLo),
  ("hasProposal", boolV x.hasProposal),
  ("proposalState", enumV x.proposalState),
  ("proposalSeqHi", natV x.proposalSeqHi),
  ("proposalSeqLo", natV x.proposalSeqLo),
  ("decisionUpdated", boolV x.decisionUpdated),
  ("proposalUpdated", boolV x.proposalUpdated)
]

theorem enc_inj {x y : EffSt} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

def initEffSt : EffSt := ⟨false, 0, 0, 0, false, 0, 0, 0, false, false⟩

theorem initial_eq_enc (pr : Params) : initial M pr = enc initEffSt := rfl

def seqGtBool (aHi aLo bHi bLo : Nat) : Bool :=
  decide (aHi > bHi) || (decide (aHi = bHi) && decide (aLo > bLo))

theorem seqGtBool_iff (B aHi aLo bHi bLo : Nat) (hALo : aLo < B) (hBLo : bLo < B) :
    seqGtBool aHi aLo bHi bLo = decide (aHi * B + aLo > bHi * B + bLo) := by
  unfold seqGtBool
  by_cases hgt : aHi > bHi
  · have h1 : aHi * B + aLo > bHi * B + bLo := by
      have : (bHi + 1) * B ≤ aHi * B := Nat.mul_le_mul_right B hgt
      rw [Nat.add_mul, Nat.one_mul] at this
      omega
    simp [hgt, h1]
  · by_cases heq : aHi = bHi
    · subst heq
      by_cases hlo : aLo > bLo <;> simp [hgt, hlo]
    · have hlt : aHi < bHi := by omega
      have h1 : ¬ (aHi * B + aLo > bHi * B + bLo) := by
        have : (aHi + 1) * B ≤ bHi * B := Nat.mul_le_mul_right B hlt
        rw [Nat.add_mul, Nat.one_mul] at this
        omega
      simp [hgt, heq, h1]

def hi32 (n : Nat) : Nat := n / 4294967296
def lo32 (n : Nat) : Nat := n % 4294967296

theorem hi_lo_eq (n : Nat) : hi32 n * 4294967296 + lo32 n = n := by
  unfold hi32 lo32
  rw [Nat.mul_comm]
  exact Nat.div_add_mod n 4294967296

theorem seq64_gt_iff (a b : Nat) :
    seqGtBool (hi32 a) (lo32 a) (hi32 b) (lo32 b) = decide (a > b) := by
  have h1 := seqGtBool_iff 4294967296 (hi32 a) (lo32 a) (hi32 b) (lo32 b)
    (Nat.mod_lt a (by decide)) (Nat.mod_lt b (by decide))
  rw [hi_lo_eq a, hi_lo_eq b] at h1
  exact h1

def effStateOf (x : EffSt) : Nat :=
  if x.hasDecision then x.decisionState else 0

def pendingOf (x : EffSt) : Bool :=
  x.hasProposal && (!x.hasDecision || seqGtBool x.proposalSeqHi x.proposalSeqLo x.decisionSeqHi x.decisionSeqLo)

def propWinsBool (x : EffSt) (sameItem : Bool) (kind seqHi seqLo : Nat) : Bool :=
  sameItem && decide (kind = 0) &&
    (!x.hasProposal || seqGtBool seqHi seqLo x.proposalSeqHi x.proposalSeqLo)

def decWinsBool (x : EffSt) (sameItem : Bool) (kind seqHi seqLo : Nat) : Bool :=
  sameItem && decide (kind ≠ 0) &&
    (!x.hasDecision || seqGtBool seqHi seqLo x.decisionSeqHi x.decisionSeqLo)

def observeNext (x : EffSt) (sameItem : Bool) (kind st seqHi seqLo : Nat) : EffSt :=
  let propW := propWinsBool x sameItem kind seqHi seqLo
  let decW := decWinsBool x sameItem kind seqHi seqLo
  { hasDecision := if decW then true else x.hasDecision
    decisionState := if decW then st else x.decisionState
    decisionSeqHi := if decW then seqHi else x.decisionSeqHi
    decisionSeqLo := if decW then seqLo else x.decisionSeqLo
    hasProposal := if propW then true else x.hasProposal
    proposalState := if propW then st else x.proposalState
    proposalSeqHi := if propW then seqHi else x.proposalSeqHi
    proposalSeqLo := if propW then seqLo else x.proposalSeqLo
    decisionUpdated := decW
    proposalUpdated := propW }

theorem shape {pr : Params} {s : State} (h : M.StateConforms pr s) :
    ∃ x : EffSt, s = enc x ∧
      x.decisionState < 7 ∧ x.decisionSeqHi ≤ pr "maxWord" ∧ x.decisionSeqLo ≤ pr "maxWord" ∧
      x.proposalState < 7 ∧ x.proposalSeqHi ≤ pr "maxWord" ∧ x.proposalSeqLo ≤ pr "maxWord" := by
  prove_shape

def ValidSt (pr : Params) (x : EffSt) : Prop :=
  x.decisionState < 7 ∧ x.decisionSeqHi ≤ pr "maxWord" ∧ x.decisionSeqLo ≤ pr "maxWord" ∧
  x.proposalState < 7 ∧ x.proposalSeqHi ≤ pr "maxWord" ∧ x.proposalSeqLo ≤ pr "maxWord"

private def obsArgs (sameItem : Bool) (kind st seqHi seqLo : Nat) : List (String × Val) :=
  [("sameItem", boolV sameItem), ("kind", enumV kind), ("state", enumV st),
   ("seqHi", natV seqHi), ("seqLo", natV seqLo)]

private theorem eval_propWins (pr : Params) (x : EffSt) (sameItem : Bool) (kind st seqHi seqLo : Nat) :
    eval ⟨M, pr, enc x, obsArgs sameItem kind st seqHi seqLo, []⟩ propWins =
      some (boolV (propWinsBool x sameItem kind seqHi seqLo)) := by
  kander_step_simp [enc, obsArgs, propWins, propWinsBool, seqGtBool]

private theorem eval_decWins (pr : Params) (x : EffSt) (sameItem : Bool) (kind st seqHi seqLo : Nat) :
    eval ⟨M, pr, enc x, obsArgs sameItem kind st seqHi seqLo, []⟩ decWins =
      some (boolV (decWinsBool x sameItem kind seqHi seqLo)) := by
  by_cases hk0 : kind = 0 <;>
    kander_step_simp [enc, obsArgs, decWins, decWinsBool, seqGtBool, hk0]

theorem step_observe (pr : Params) (x : EffSt) (hv : ValidSt pr x)
    (sameItem : Bool) (kind st seqHi seqLo : Nat) :
    step M pr (enc x) ⟨"observe", [boolV sameItem, enumV kind, enumV st, natV seqHi, natV seqLo]⟩ =
      if kind < 3 ∧ st < 7 ∧ seqHi ≤ pr "maxWord" ∧ seqLo ≤ pr "maxWord" then
        some (enc (observeNext x sameItem kind st seqHi seqLo))
      else none := by
  obtain ⟨hds, hdhi, hdlo, hps, hphi, hplo⟩ := hv
  by_cases hargs : kind < 3 ∧ st < 7 ∧ seqHi ≤ pr "maxWord" ∧ seqLo ≤ pr "maxWord"
  · obtain ⟨hk, hst, hhi, hlo⟩ := hargs
    have hbind : bindArgs M pr observeEvent.args
        [boolV sameItem, enumV kind, enumV st, natV seqHi, natV seqLo] =
        some (obsArgs sameItem kind st seqHi seqLo) := by
      kander_step_simp [obsArgs, observeEvent, hk, hst, hhi, hlo]
    have hP := eval_propWins pr x sameItem kind st seqHi seqLo
    have hD := eval_decWins pr x sameItem kind st seqHi seqLo
    simp only [hk, hst, hhi, hlo, and_self, ↓reduceIte]
    cases hdw : decWinsBool x sameItem kind seqHi seqLo <;>
      cases hpw : propWinsBool x sameItem kind seqHi seqLo
    all_goals (
      rw [hdw] at hD; rw [hpw] at hP
      simp only [step, show M.findEvent "observe" = some observeEvent from rfl, Option.bind_some]
      rw [hbind]
      simp only [observeEvent, eval, evalAssigns, hD, hP, boolV, Option.bind_some]
      kander_step_simp [enc, obsArgs, observeNext, hdw, hpw, hst, hhi, hlo, hds, hdhi, hdlo, hps, hphi, hplo]
    )
  · simp only [hargs, ↓reduceIte]
    kander_step_simp [enc]
    grind

theorem eval_effectiveState (pr : Params) (x : EffSt) :
    eval ⟨M, pr, enc x, [], []⟩ (M.queries[0]!.body) = some (enumV (effStateOf x)) := by
  have hbody : M.queries[0]!.body =
      .ite (.field "hasDecision") (.field "decisionState") (.enumLit "triageState" "open") := rfl
  rw [hbody]
  cases hhd : x.hasDecision <;> kander_step_simp [enc, effStateOf, hhd]

theorem eval_proposalPending (pr : Params) (x : EffSt) :
    eval ⟨M, pr, enc x, [], []⟩ (M.queries[1]!.body) = some (boolV (pendingOf x)) := by
  have hbody : M.queries[1]!.body =
      andE (.field "hasProposal")
        (orE (notE (.field "hasDecision"))
          (seqGt (.field "proposalSeqHi") (.field "proposalSeqLo")
            (.field "decisionSeqHi") (.field "decisionSeqLo"))) := rfl
  rw [hbody]
  cases hhp : x.hasProposal <;> cases hhd : x.hasDecision <;>
    kander_step_simp [enc, pendingOf, seqGtBool, hhp, hhd]

def Inv (pr : Params) (s : State) : Prop :=
  M.StateConforms pr s ∧
    ∀ x, s = enc x → (x.hasDecision = false → x.decisionState = 0 ∧ x.decisionSeqHi = 0 ∧ x.decisionSeqLo = 0) ∧
      (x.hasProposal = false → x.proposalState = 0 ∧ x.proposalSeqHi = 0 ∧ x.proposalSeqLo = 0) ∧
      !(x.decisionUpdated && x.proposalUpdated) = true

theorem init (pr : Params) : Inv pr (initial M pr) := by
  refine ⟨initial_conforms wellTyped pr, ?_⟩
  intro x hx
  have h0 : x = initEffSt := enc_inj (hx.symm.trans rfl)
  subst h0
  exact ⟨fun _ => ⟨rfl, rfl, rfl⟩, fun _ => ⟨rfl, rfl, rfl⟩, rfl⟩

theorem step_inv (pr : Params) (s s' : State) (e : Event) (hi : Inv pr s)
    (h : KanderFormal.step M pr s e = some s') : Inv pr s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hds, hdhi, hdlo, hps, hphi, hplo⟩ := shape hc
  obtain ⟨hD0, hP0, _⟩ := hp x rfl
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  have hev : ev = observeEvent := by simpa [residualEffectiveMachine] using hmem
  subst hev
  obtain ⟨sameItem, kind, st, seqHi, seqLo, heq⟩ :
      ∃ sameItem kind st seqHi seqLo,
        (⟨observeEvent.name, vs⟩ : Event) =
          ⟨"observe", [boolV sameItem, enumV kind, enumV st, natV seqHi, natV seqLo]⟩ := by
    unpack_bindArgs hb; close_accepted
  rw [heq, step_observe pr x ⟨hds, hdhi, hdlo, hps, hphi, hplo⟩] at h
  obtain ⟨_, h⟩ := ite_some h
  intro y hy
  have hyEq : y = observeNext x sameItem kind st seqHi seqLo := enc_inj (hy.symm.trans h.symm)
  subst hyEq
  dsimp only [observeNext]
  refine ⟨?_, ?_, ?_⟩
  · intro hnd
    by_cases hdw : decWinsBool x sameItem kind seqHi seqLo = true
    · simp [hdw] at hnd
    · simp only [hdw, Bool.false_eq_true, ↓reduceIte] at hnd ⊢
      exact hD0 hnd
  · intro hnp
    by_cases hpw : propWinsBool x sameItem kind seqHi seqLo = true
    · simp [hpw] at hnp
    · simp only [hpw, Bool.false_eq_true, ↓reduceIte] at hnp ⊢
      exact hP0 hnp
  · unfold decWinsBool propWinsBool
    by_cases hk0 : kind = 0 <;> simp [hk0]

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pr : Params} {s : State} (h : Reachable M pr s) : Inv pr s := cert.reachable h

theorem cross_item_isolation_step (x : EffSt) (kind st seqHi seqLo : Nat) :
    let y := observeNext x false kind st seqHi seqLo
    y.hasDecision = x.hasDecision ∧ y.decisionState = x.decisionState ∧
    y.decisionSeqHi = x.decisionSeqHi ∧ y.decisionSeqLo = x.decisionSeqLo ∧
    y.hasProposal = x.hasProposal ∧ y.proposalState = x.proposalState ∧
    y.proposalSeqHi = x.proposalSeqHi ∧ y.proposalSeqLo = x.proposalSeqLo ∧
    effStateOf y = effStateOf x ∧ pendingOf y = pendingOf x := by
  simp [observeNext, propWinsBool, decWinsBool, effStateOf, pendingOf]

theorem agent_never_changes_effective_state (x : EffSt) (sameItem : Bool) (st seqHi seqLo : Nat) :
    let y := observeNext x sameItem 0 st seqHi seqLo
    y.hasDecision = x.hasDecision ∧ y.decisionState = x.decisionState ∧
    y.decisionSeqHi = x.decisionSeqHi ∧ y.decisionSeqLo = x.decisionSeqLo ∧
    effStateOf y = effStateOf x := by
  simp [observeNext, decWinsBool, effStateOf]

theorem equal_seq_tie_keeps_first_proposal (x : EffSt) (hP : x.hasProposal = true) (st : Nat) :
    let y := observeNext x true 0 st x.proposalSeqHi x.proposalSeqLo
    y.proposalState = x.proposalState ∧ y.proposalSeqHi = x.proposalSeqHi ∧
    y.proposalSeqLo = x.proposalSeqLo ∧ y.proposalUpdated = false := by
  have hnotgt : seqGtBool x.proposalSeqHi x.proposalSeqLo x.proposalSeqHi x.proposalSeqLo = false := by
    simp [seqGtBool]
  simp [observeNext, propWinsBool, hP, hnotgt]

theorem equal_seq_tie_keeps_first_decision (x : EffSt) (hD : x.hasDecision = true)
    (kind st : Nat) (hDec : kind ≠ 0) :
    let y := observeNext x true kind st x.decisionSeqHi x.decisionSeqLo
    y.decisionState = x.decisionState ∧ y.decisionSeqHi = x.decisionSeqHi ∧
    y.decisionSeqLo = x.decisionSeqLo ∧ y.decisionUpdated = false := by
  have hnotgt : seqGtBool x.decisionSeqHi x.decisionSeqLo x.decisionSeqHi x.decisionSeqLo = false := by
    simp [seqGtBool]
  simp [observeNext, decWinsBool, hD, hDec, hnotgt]

theorem equal_or_older_proposal_not_pending (x : EffSt) (hD : x.hasDecision = true)
    (pSeq dSeq : Nat)
    (hP : x.proposalSeqHi = hi32 pSeq ∧ x.proposalSeqLo = lo32 pSeq)
    (hDec : x.decisionSeqHi = hi32 dSeq ∧ x.decisionSeqLo = lo32 dSeq)
    (hle : pSeq ≤ dSeq) :
    pendingOf x = false := by
  unfold pendingOf
  rw [hD, hP.1, hP.2, hDec.1, hDec.2, seq64_gt_iff]
  have hng : ¬ (pSeq > dSeq) := by omega
  simp [hng]

theorem newer_proposal_pending_keeps_effective_state (x : EffSt) (st pSeq : Nat)
    (hDecSeq : x.hasDecision = true →
      x.decisionSeqHi * 4294967296 + x.decisionSeqLo < pSeq)
    (hPropSeq : x.hasProposal = true →
      x.proposalSeqHi * 4294967296 + x.proposalSeqLo < pSeq)
    (hDLo : x.decisionSeqLo < 4294967296) (hPLo : x.proposalSeqLo < 4294967296) :
    let y := observeNext x true 0 st (hi32 pSeq) (lo32 pSeq)
    effStateOf y = effStateOf x ∧ pendingOf y = true ∧ y.proposalState = st ∧ y.proposalUpdated = true := by
  have hPgt : (!x.hasProposal || seqGtBool (hi32 pSeq) (lo32 pSeq) x.proposalSeqHi x.proposalSeqLo) = true := by
    cases hhp : x.hasProposal
    · rfl
    · have hlt := hPropSeq hhp
      have hcmp := seqGtBool_iff 4294967296 (hi32 pSeq) (lo32 pSeq) x.proposalSeqHi x.proposalSeqLo
        (Nat.mod_lt pSeq (by decide)) hPLo
      rw [hi_lo_eq pSeq] at hcmp
      simp [hcmp, hlt]
  have hDgt : (!x.hasDecision || seqGtBool (hi32 pSeq) (lo32 pSeq) x.decisionSeqHi x.decisionSeqLo) = true := by
    cases hhd : x.hasDecision
    · rfl
    · have hlt := hDecSeq hhd
      have hcmp := seqGtBool_iff 4294967296 (hi32 pSeq) (lo32 pSeq) x.decisionSeqHi x.decisionSeqLo
        (Nat.mod_lt pSeq (by decide)) hDLo
      rw [hi_lo_eq pSeq] at hcmp
      simp [hcmp, hlt]
  refine ⟨by simp [observeNext, decWinsBool, effStateOf], ?_, ?_, ?_⟩
  · simp [observeNext, propWinsBool, decWinsBool, pendingOf, hPgt, hDgt]
  · simp [observeNext, propWinsBool, hPgt]
  · simp [observeNext, propWinsBool, hPgt]

theorem higher_decision_clears_pending_proposal (x : EffSt) (kind st dSeq : Nat)
    (hDecKind : kind = 1 ∨ kind = 2)
    (hDecSeq : x.hasDecision = true →
      x.decisionSeqHi * 4294967296 + x.decisionSeqLo < dSeq)
    (hPropLe : x.hasProposal = true →
      x.proposalSeqHi * 4294967296 + x.proposalSeqLo ≤ dSeq)
    (hDLo : x.decisionSeqLo < 4294967296) (hPLo : x.proposalSeqLo < 4294967296) :
    let y := observeNext x true kind st (hi32 dSeq) (lo32 dSeq)
    effStateOf y = st ∧ pendingOf y = false ∧ y.decisionUpdated = true := by
  have hkNe : kind ≠ 0 := by rcases hDecKind with rfl | rfl <;> decide
  have hDgt : (!x.hasDecision || seqGtBool (hi32 dSeq) (lo32 dSeq) x.decisionSeqHi x.decisionSeqLo) = true := by
    cases hhd : x.hasDecision
    · rfl
    · have hlt := hDecSeq hhd
      have hcmp := seqGtBool_iff 4294967296 (hi32 dSeq) (lo32 dSeq) x.decisionSeqHi x.decisionSeqLo
        (Nat.mod_lt dSeq (by decide)) hDLo
      rw [hi_lo_eq dSeq] at hcmp
      simp [hcmp, hlt]
  have hPnotGt : x.hasProposal = true → seqGtBool x.proposalSeqHi x.proposalSeqLo (hi32 dSeq) (lo32 dSeq) = false := by
    intro hhp
    have hle := hPropLe hhp
    have hcmp := seqGtBool_iff 4294967296 x.proposalSeqHi x.proposalSeqLo (hi32 dSeq) (lo32 dSeq)
      hPLo (Nat.mod_lt dSeq (by decide))
    rw [hi_lo_eq dSeq] at hcmp
    have hng : ¬ (x.proposalSeqHi * 4294967296 + x.proposalSeqLo > dSeq) := by omega
    simp [hcmp, hng]
  have hkNot0 : decide (kind = 0) = false := decide_eq_false hkNe
  have hkNeT : decide (kind ≠ 0) = true := decide_eq_true hkNe
  refine ⟨?_, ?_, ?_⟩
  · simp [observeNext, decWinsBool, effStateOf, hkNeT, hDgt]
  · simp only [observeNext, propWinsBool, decWinsBool, pendingOf, hkNot0, hkNeT, hDgt,
      Bool.true_and, Bool.false_and, Bool.false_eq_true, ↓reduceIte, Bool.not_true, Bool.false_or]
    cases hhp : x.hasProposal
    · rfl
    · simp [hPnotGt hhp]
  · simp [observeNext, decWinsBool, hkNeT, hDgt]

structure TriageEntry where
  itemID : String
  kind : Nat
  state : Nat
  seq : Nat
  deriving DecidableEq, Repr

def bestRecAux (target : String) (wantAgent : Bool) (cur : Option TriageEntry) :
    List TriageEntry → Option TriageEntry
  | [] => cur
  | r :: rs =>
    let cur' :=
      if r.itemID == target && (decide (r.kind = 0) == wantAgent) then
        match cur with
        | none => some r
        | some prev => if r.seq > prev.seq then some r else some prev
      else cur
    bestRecAux target wantAgent cur' rs

def foldObserve (target : String) (x : EffSt) : List TriageEntry → EffSt
  | [] => x
  | r :: rs =>
    foldObserve target (observeNext x (r.itemID == target) r.kind r.state (hi32 r.seq) (lo32 r.seq)) rs

def matchesBest (has : Bool) (st hi lo : Nat) (opt : Option TriageEntry) : Prop :=
  match opt with
  | none => has = false ∧ st = 0 ∧ hi = 0 ∧ lo = 0
  | some r => has = true ∧ st = r.state ∧ hi = hi32 r.seq ∧ lo = lo32 r.seq

private theorem foldObserve_aux (target : String) (rs : List TriageEntry)
    (hBound : ∀ r ∈ rs, r.seq < 2^64)
    (x : EffSt) (curD curP : Option TriageEntry)
    (hD : matchesBest x.hasDecision x.decisionState x.decisionSeqHi x.decisionSeqLo curD)
    (hP : matchesBest x.hasProposal x.proposalState x.proposalSeqHi x.proposalSeqLo curP) :
    let final := foldObserve target x rs
    matchesBest final.hasDecision final.decisionState final.decisionSeqHi final.decisionSeqLo
      (bestRecAux target false curD rs) ∧
    matchesBest final.hasProposal final.proposalState final.proposalSeqHi final.proposalSeqLo
      (bestRecAux target true curP rs) := by
  induction rs generalizing x curD curP with
  | nil => exact ⟨hD, hP⟩
  | cons r rest ih =>
    have hBoundRest : ∀ e ∈ rest, e.seq < 2^64 := fun e he => hBound e (List.mem_cons_of_mem _ he)
    apply ih hBoundRest
    · dsimp only [observeNext, decWinsBool, bestRecAux]
      by_cases hItem : (r.itemID == target) = true
      · by_cases hK : r.kind = 0
        · simp [hItem, hK, hD]
        · have hKne : decide (r.kind ≠ 0) = true := decide_eq_true hK
          have hKeqF : decide (r.kind = 0) = false := decide_eq_false hK
          cases curD with
          | none =>
            obtain ⟨hhd, _, _, _⟩ := hD
            simp [hItem, hKne, hKeqF, hhd, matchesBest]
          | some prev =>
            obtain ⟨hhd, hst, hhi, hlo⟩ := hD
            have hcmp := seq64_gt_iff r.seq prev.seq
            by_cases hgt : r.seq > prev.seq <;>
              simp [hItem, hKne, hKeqF, hhd, hhi, hlo, hcmp, hgt, hst, matchesBest]
      · have hItemF : (r.itemID == target) = false := Bool.eq_false_iff.mpr hItem
        simp [hItemF, hD]
    · dsimp only [observeNext, propWinsBool, bestRecAux]
      by_cases hItem : (r.itemID == target) = true
      · by_cases hK : r.kind = 0
        · have hKeqT : decide (r.kind = 0) = true := decide_eq_true hK
          cases curP with
          | none =>
            obtain ⟨hhp, _, _, _⟩ := hP
            simp [hItem, hKeqT, hhp, matchesBest]
          | some prev =>
            obtain ⟨hhp, hst, hhi, hlo⟩ := hP
            have hcmp := seq64_gt_iff r.seq prev.seq
            by_cases hgt : r.seq > prev.seq <;>
              simp [hItem, hKeqT, hhp, hhi, hlo, hcmp, hgt, hst, matchesBest]
        · have hKeqF : decide (r.kind = 0) = false := decide_eq_false hK
          simp [hItem, hKeqF, hP]
      · have hItemF : (r.itemID == target) = false := Bool.eq_false_iff.mpr hItem
        simp [hItemF, hP]

theorem fold_observe_spec (target : String) (rs : List TriageEntry)
    (hBound : ∀ r ∈ rs, r.seq < 2^64) :
    let final := foldObserve target initEffSt rs
    let dec := bestRecAux target false none rs
    let prop := bestRecAux target true none rs
    effStateOf final = (match dec with | none => 0 | some d => d.state) ∧
    pendingOf final = (match prop, dec with
      | none, _ => false
      | some _, none => true
      | some p, some d => decide (p.seq > d.seq)) := by
  have ⟨hD, hP⟩ := foldObserve_aux target rs hBound initEffSt none none
    ⟨rfl, rfl, rfl, rfl⟩ ⟨rfl, rfl, rfl, rfl⟩
  dsimp only
  constructor
  · cases hDec : bestRecAux target false none rs with
    | none => rw [hDec] at hD; simp [effStateOf, hD.1]
    | some d => rw [hDec] at hD; simp [effStateOf, hD.1, hD.2.1]
  · cases hProp : bestRecAux target true none rs with
    | none => rw [hProp] at hP; simp [pendingOf, hP.1]
    | some p =>
      rw [hProp] at hP
      cases hDec : bestRecAux target false none rs with
      | none => rw [hDec] at hD; simp [pendingOf, hP.1, hD.1]
      | some d =>
        rw [hDec] at hD
        simp [pendingOf, hP.1, hD.1, hP.2.2.1, hP.2.2.2, hD.2.2.1, hD.2.2.2, seq64_gt_iff]

theorem cross_item_isolation_list (target : String) (x : EffSt) (rs : List TriageEntry)
    (hOther : ∀ r ∈ rs, r.itemID ≠ target) :
    let y := foldObserve target x rs
    y.hasDecision = x.hasDecision ∧ y.decisionState = x.decisionState ∧
    y.decisionSeqHi = x.decisionSeqHi ∧ y.decisionSeqLo = x.decisionSeqLo ∧
    y.hasProposal = x.hasProposal ∧ y.proposalState = x.proposalState ∧
    y.proposalSeqHi = x.proposalSeqHi ∧ y.proposalSeqLo = x.proposalSeqLo ∧
    effStateOf y = effStateOf x ∧ pendingOf y = pendingOf x := by
  induction rs generalizing x with
  | nil => simp [foldObserve]
  | cons r rest ih =>
    have hNe : (r.itemID == target) = false := beq_false_of_ne (hOther r List.mem_cons_self)
    have hstep := cross_item_isolation_step x r.kind r.state (hi32 r.seq) (lo32 r.seq)
    have hrest := ih (observeNext x false r.kind r.state (hi32 r.seq) (lo32 r.seq))
      (fun e he => hOther e (List.mem_cons_of_mem _ he))
    simp only [foldObserve, hNe]
    exact ⟨hrest.1.trans hstep.1, hrest.2.1.trans hstep.2.1,
      hrest.2.2.1.trans hstep.2.2.1, hrest.2.2.2.1.trans hstep.2.2.2.1,
      hrest.2.2.2.2.1.trans hstep.2.2.2.2.1, hrest.2.2.2.2.2.1.trans hstep.2.2.2.2.2.1,
      hrest.2.2.2.2.2.2.1.trans hstep.2.2.2.2.2.2.1, hrest.2.2.2.2.2.2.2.1.trans hstep.2.2.2.2.2.2.2.1,
      hrest.2.2.2.2.2.2.2.2.1.trans hstep.2.2.2.2.2.2.2.2.1, hrest.2.2.2.2.2.2.2.2.2.trans hstep.2.2.2.2.2.2.2.2.2⟩

def observeNextMutatedNoRoleGuard (x : EffSt) (sameItem : Bool) (_kind st seqHi seqLo : Nat) : EffSt :=
  let decW := sameItem && (!x.hasDecision || seqGtBool seqHi seqLo x.decisionSeqHi x.decisionSeqLo)
  { x with
    hasDecision := if decW then true else x.hasDecision
    decisionState := if decW then st else x.decisionState
    decisionSeqHi := if decW then seqHi else x.decisionSeqHi
    decisionSeqLo := if decW then seqLo else x.decisionSeqLo
    decisionUpdated := decW }

theorem neg_control_agent_as_decision_breaks_effective_state :
    effStateOf (observeNext initEffSt true 0 1 0 1) = 0 ∧
    effStateOf (observeNextMutatedNoRoleGuard initEffSt true 0 1 0 1) = 1 := by
  decide

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``seq64_gt_iff,
  ``step_observe,
  ``eval_effectiveState,
  ``eval_proposalPending,
  ``cross_item_isolation_step,
  ``cross_item_isolation_list,
  ``agent_never_changes_effective_state,
  ``equal_seq_tie_keeps_first_proposal,
  ``equal_seq_tie_keeps_first_decision,
  ``equal_or_older_proposal_not_pending,
  ``newer_proposal_pending_keeps_effective_state,
  ``higher_decision_clears_pending_proposal,
  ``fold_observe_spec,
  ``neg_control_agent_as_decision_breaks_effective_state
]

end KanderFormal.Proofs.ResidualEffective
