import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.IssueImport

namespace KanderFormal.Proofs.IssueImport

open KanderFormal KanderFormal.Machines.IssueImport KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := issueImportMachine

theorem wellTyped : M.wellTyped = true := by decide

structure ISt where
  anchorCount : Nat
  scanState : Nat
  decision : Nat
  deriving DecidableEq

def enc (x : ISt) : State := [
  ("anchorCount", natV x.anchorCount),
  ("scanState", enumV x.scanState),
  ("decision", enumV x.decision)
]

theorem enc_inj {x y : ISt} (h : enc x = enc y) : x = y := by
  prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.anchorCount ≤ p "maxAnchors" ∧ x.scanState < 3 ∧ x.decision < 5 := by
  prove_shape

theorem step_validateIdentity (pr : Params) (x : ISt) (rv np km um rm : Bool) :
    step M pr (enc x) ⟨"validateIdentity", [boolV rv, boolV np, boolV km, boolV um, boolV rm]⟩ =
      if rv = true ∧ np = true ∧ km = true ∧ um = true ∧ rm = true then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_fastPathReuse (pr : Params) (x : ISt) (inIdx : Bool) :
    step M pr (enc x) ⟨"fastPathReuse", [boolV inIdx]⟩ =
      if inIdx = true then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_beginAttempt (pr : Params) (x : ISt) :
    step M pr (enc x) ⟨"beginAttempt", []⟩ = some (enc ⟨x.anchorCount, 0, 0⟩) := by
  kander_step_simp [enc]

def inspectNextScan (ss k : Nat) : Nat :=
  if ss = 0 then
    if k = 1 ∨ k = 2 then 1
    else if k = 4 then 2
    else 0
  else ss

def inspectNextAnchor (maxA : Nat) (x : ISt) (k : Nat) : Nat :=
  if x.scanState = 0 ∧ (k = 1 ∨ k = 2) ∧ x.anchorCount = 0 ∧ 1 ≤ maxA then 1 else x.anchorCount

theorem step_inspectCard (pr : Params) (x : ISt) (hac : x.anchorCount ≤ pr "maxAnchors") (hss : x.scanState < 3) (k : Nat) :
    step M pr (enc x) ⟨"inspectCard", [enumV k]⟩ =
      if k < 5 ∧ x.decision = 0 then
        some (enc ⟨inspectNextAnchor (pr "maxAnchors") x k, inspectNextScan x.scanState k, x.decision⟩)
      else none := by
  kander_step_simp [enc, inspectNextScan, inspectNextAnchor, hac, hss]
  ite_close

def decideNextDecision (x : ISt) (idOk canFree altFree : Bool) : Nat :=
  if idOk = false ∨ x.scanState = 2 then 4
  else if x.scanState = 1 then 1
  else if x.anchorCount = 0 ∧ canFree = true then 2
  else if x.anchorCount = 0 ∧ altFree = true then 3
  else 4

def decideWillCreate (x : ISt) (idOk canFree altFree : Bool) : Bool :=
  idOk && decide (x.scanState = 0) && decide (x.anchorCount = 0) && (canFree || altFree)

def decideNextAnchor (x : ISt) (idOk canFree altFree : Bool) : Nat :=
  if decideWillCreate x idOk canFree altFree = true then 1 else x.anchorCount

theorem step_decide (pr : Params) (x : ISt) (hac : x.anchorCount ≤ pr "maxAnchors")
    (idOk canFree altFree : Bool) :
    step M pr (enc x) ⟨"decide", [boolV idOk, boolV canFree, boolV altFree]⟩ =
      if x.decision = 0 ∧ (decideWillCreate x idOk canFree altFree = false ∨ 1 ≤ pr "maxAnchors") then
        some (enc ⟨decideNextAnchor x idOk canFree altFree, x.scanState, decideNextDecision x idOk canFree altFree⟩)
      else none := by
  kander_step_simp [enc, decideNextDecision, decideNextAnchor, decideWillCreate, hac]
  ite_close

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = validateIdentityEvent ∨ ev = fastPathReuseEvent ∨ ev = beginAttemptEvent ∨
      ev = inspectCardEvent ∨ ev = decideEvent := by
  simpa [issueImportMachine] using h

theorem accepted_cases {pr : Params} {s s' : State} {e : Event} (h : step M pr s e = some s') :
    (∃ rv np km um rm, e = ⟨"validateIdentity", [boolV rv, boolV np, boolV km, boolV um, boolV rm]⟩) ∨
    (∃ ii, e = ⟨"fastPathReuse", [boolV ii]⟩) ∨
    e = ⟨"beginAttempt", []⟩ ∨
    (∃ k, e = ⟨"inspectCard", [enumV k]⟩) ∨
    (∃ iv cf af, e = ⟨"decide", [boolV iv, boolV cf, boolV af]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

structure Props (x : ISt) : Prop where
  atMostOneAnchor : x.anchorCount ≤ 1
  createMeansAnchor : (x.decision = 2 ∨ x.decision = 3) → x.anchorCount = 1 ∧ x.scanState = 0
  reuseMeansMatched : x.decision = 1 → x.scanState = 1

def Inv (pr : Params) (s : State) : Prop :=
  M.StateConforms pr s ∧ ∀ x, s = enc x → Props x

theorem init (pr : Params) : Inv pr (initial M pr) := by
  refine ⟨initial_conforms wellTyped pr, fun x hx => ?_⟩
  have h0 : x = ⟨0, 0, 0⟩ := enc_inj (hx.symm.trans rfl)
  subst h0; props_close

theorem step_inv (pr : Params) (s s' : State) (e : Event) (hi : Inv pr s)
    (h : KanderFormal.step M pr s e = some s') : Inv pr s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, hac, hss, hdc⟩ := shape hc
  have P := hp x rfl
  intro y hy; subst hy
  rcases accepted_cases h with ⟨rv, np, km, um, rm, rfl⟩ | ⟨ii, rfl⟩ | rfl | ⟨k, rfl⟩ | ⟨iv, cf, af, rfl⟩
  · unpack_step step_validateIdentity at h; exact P
  · unpack_step step_fastPathReuse at h; exact P
  · rw [step_beginAttempt] at h; cases enc_inj (Option.some.inj h); exact ⟨P.atMostOneAnchor, by simp, by simp⟩
  · unpack_step (step_inspectCard pr x hac hss) at h with hg
    have h1 := P.atMostOneAnchor
    dsimp [inspectNextAnchor]
    props_close
  · unpack_step (step_decide pr x hac) at h
    have h1 := P.atMostOneAnchor
    dsimp [decideNextDecision, decideNextAnchor, decideWillCreate]
    props_close

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {pr : Params} {s : State} (h : Reachable M pr s) : Inv pr s := cert.reachable h

theorem unique_anchor_le_one {pr : Params} {x : ISt} (hr : Reachable M pr (enc x)) :
    x.anchorCount ≤ 1 :=
  ((reachable_inv hr).2 x rfl).atMostOneAnchor

theorem no_second_creation_after_anchor {pr : Params} {x y : ISt}
    (hac : x.anchorCount ≤ pr "maxAnchors") (hge : 1 ≤ x.anchorCount)
    {iv cf af : Bool}
    (h : step M pr (enc x) ⟨"decide", [boolV iv, boolV cf, boolV af]⟩ = some (enc y)) :
    y.decision ≠ 2 ∧ y.decision ≠ 3 ∧ y.anchorCount = x.anchorCount := by
  unpack_step (step_decide pr x hac) at h
  dsimp [decideNextDecision, decideNextAnchor, decideWillCreate]
  grind

theorem inspectCard_latched {pr : Params} {x : ISt} (hac : x.anchorCount ≤ pr "maxAnchors")
    (hss : x.scanState < 3) (hdone : x.scanState ≠ 0) (hdc : x.decision = 0)
    (ks : List Nat) (hks : ∀ k ∈ ks, k < 5) :
    ∀ {s' : State},
      ks.foldl (fun acc k => acc.bind fun s => step M pr s ⟨"inspectCard", [enumV k]⟩) (some (enc x)) = some s' →
      s' = enc x := by
  induction ks with
  | nil => intro s' h; cases h; rfl
  | cons k rest ih =>
    intro s' h
    simp only [List.foldl, Option.bind_some] at h
    have hk : k < 5 := hks k List.mem_cons_self
    have hstep : step M pr (enc x) ⟨"inspectCard", [enumV k]⟩ = some (enc x) := by
      rw [step_inspectCard pr x hac hss k]
      cases x; simp only at hac hss hdone hdc; simp [hk, hdc, inspectNextScan, inspectNextAnchor, hdone]
    rw [hstep] at h
    exact ih (fun j hj => hks j (List.mem_cons_of_mem _ hj)) h

theorem existing_known_or_future_schema_always_reuses (pr : Params) (x : ISt)
    (hac : x.anchorCount ≤ pr "maxAnchors") (hs0 : x.scanState = 0) (hd0 : x.decision = 0)
    (k : Nat) (hk : k = 1 ∨ k = 2) (canFree altFree : Bool) :
    ∃ x1 x2 : ISt,
      step M pr (enc x) ⟨"inspectCard", [enumV k]⟩ = some (enc x1) ∧
      x1.scanState = 1 ∧
      step M pr (enc x1) ⟨"decide", [boolV true, boolV canFree, boolV altFree]⟩ = some (enc x2) ∧
      x2.decision = 1 ∧
      x2.anchorCount = x1.anchorCount := by
  have h1 : step M pr (enc x) ⟨"inspectCard", [enumV k]⟩ =
      some (enc ⟨inspectNextAnchor (pr "maxAnchors") x k, 1, 0⟩) := by
    rw [step_inspectCard pr x hac (by omega) k]; simp [show k < 5 by omega, hd0, inspectNextScan, hs0, hk]
  have hac1 : inspectNextAnchor (pr "maxAnchors") x k ≤ pr "maxAnchors" := by unfold inspectNextAnchor; split <;> omega
  exact ⟨⟨inspectNextAnchor (pr "maxAnchors") x k, 1, 0⟩,
    ⟨inspectNextAnchor (pr "maxAnchors") x k, 1, 1⟩, h1, rfl,
    by rw [step_decide pr _ hac1]; simp [decideNextDecision, decideNextAnchor, decideWillCreate], rfl, rfl⟩

theorem corrupt_attachment_always_refuses (pr : Params) (x : ISt)
    (hac : x.anchorCount ≤ pr "maxAnchors") (hs0 : x.scanState = 0) (hd0 : x.decision = 0)
    (idOk canFree altFree : Bool) :
    ∃ x1 x2 : ISt,
      step M pr (enc x) ⟨"inspectCard", [enumV 4]⟩ = some (enc x1) ∧
      x1.scanState = 2 ∧
      x1.anchorCount = x.anchorCount ∧
      step M pr (enc x1) ⟨"decide", [boolV idOk, boolV canFree, boolV altFree]⟩ = some (enc x2) ∧
      x2.decision = 4 ∧
      x2.anchorCount = x.anchorCount :=
  ⟨⟨x.anchorCount, 2, 0⟩, ⟨x.anchorCount, 2, 4⟩,
    by rw [step_inspectCard pr x hac (by omega) 4]; simp [hd0, inspectNextScan, inspectNextAnchor, hs0],
    rfl, rfl,
    by rw [step_decide pr ⟨x.anchorCount, 2, 0⟩ hac]; simp [decideNextDecision, decideNextAnchor, decideWillCreate], rfl, rfl⟩

theorem identity_mismatch_always_refuses (pr : Params) (x : ISt)
    (hac : x.anchorCount ≤ pr "maxAnchors") (hd0 : x.decision = 0)
    (rv np km um rm canFree altFree : Bool) :
    (step M pr (enc x) ⟨"validateIdentity", [boolV rv, boolV np, boolV km, boolV um, boolV rm]⟩ ≠ none ↔
      rv = true ∧ np = true ∧ km = true ∧ um = true ∧ rm = true) ∧
    step M pr (enc x) ⟨"decide", [boolV false, boolV canFree, boolV altFree]⟩ =
      some (enc ⟨x.anchorCount, x.scanState, 4⟩) :=
  ⟨by rw [step_validateIdentity, ite_ne_none_iff],
   by rw [step_decide pr x hac]; simp [hd0, decideNextDecision, decideNextAnchor, decideWillCreate]⟩

theorem fast_path_reuse_spec (pr : Params) (x : ISt) (inIdx : Bool) :
    step M pr (enc x) ⟨"fastPathReuse", [boolV inIdx]⟩ ≠ none ↔ inIdx = true := by
  rw [step_fastPathReuse, ite_ne_none_iff]

theorem id_fallback_deterministic (pr : Params) (hma : 1 ≤ pr "maxAnchors") :
    let x0 : ISt := ⟨0, 0, 0⟩
    step M pr (enc x0) ⟨"decide", [boolV true, boolV true, boolV true]⟩ = some (enc ⟨1, 0, 2⟩) ∧
    step M pr (enc x0) ⟨"decide", [boolV true, boolV true, boolV false]⟩ = some (enc ⟨1, 0, 2⟩) ∧
    step M pr (enc x0) ⟨"decide", [boolV true, boolV false, boolV true]⟩ = some (enc ⟨1, 0, 3⟩) ∧
    step M pr (enc x0) ⟨"decide", [boolV true, boolV false, boolV false]⟩ = some (enc ⟨0, 0, 4⟩) := by
  have hac : (0 : Nat) ≤ pr "maxAnchors" := Nat.zero_le _
  refine ⟨?_, ?_, ?_, ?_⟩ <;>
    (rw [step_decide pr ⟨0, 0, 0⟩ hac]; simp [hma, decideNextDecision, decideNextAnchor, decideWillCreate])

inductive Attachment where
  | absent
  | valid (schemaVersion : Nat) (sourceKey : String)
  | corrupt
  | readError
  deriving DecidableEq, Inhabited

structure BoardCard where
  taskID : String
  attachment : Attachment
  deriving DecidableEq, Inhabited

abbrev BoardCards := List BoardCard

def knownSchemaVersion : Nat := 1

def classifyAttachment (sourceKey : String) : Attachment → Nat
  | .absent => 0
  | .valid ver key => if key = sourceKey then (if ver = knownSchemaVersion then 1 else 2) else 3
  | .corrupt => 4
  | .readError => 4

def countBoundCards (sourceKey : String) (cards : BoardCards) : Nat :=
  (cards.filter fun c => match c.attachment with
    | .valid _ key => decide (key = sourceKey)
    | _ => false).length

def hasCorrupt (cards : BoardCards) : Bool :=
  cards.any fun c => match c.attachment with
    | .corrupt | .readError => true
    | _ => false

inductive FirstDecisive where
  | none
  | matched (taskID : String)
  | error (taskID : String)
  deriving DecidableEq, Repr

def firstDecisive (sourceKey : String) : BoardCards → FirstDecisive
  | [] => .none
  | c :: rest =>
    match c.attachment with
    | .valid _ key => if key = sourceKey then .matched c.taskID else firstDecisive sourceKey rest
    | .corrupt | .readError => .error c.taskID
    | .absent => firstDecisive sourceKey rest

def scanBoard (pr : Params) (sourceKey : String) (st : State) (matched : Option String) : BoardCards → State × Option String
  | [] => (st, matched)
  | card :: rest =>
    match lookup "scanState" st with
    | some (.scalar (.enum 0)) =>
      match step M pr st ⟨"inspectCard", [enumV (classifyAttachment sourceKey card.attachment)]⟩ with
      | some st' =>
        let matched' :=
          match lookup "scanState" st' with
          | some (.scalar (.enum 1)) => some card.taskID
          | _ => matched
        scanBoard pr sourceKey st' matched' rest
      | none => (st, matched)
    | _ => (st, matched)

structure BoardImportOp where
  repoValid : Bool
  numberPositive : Bool
  keyMatches : Bool
  urlMatches : Bool
  replyMatches : Bool
  canonicalID : String
  alternativeID : String
  canonicalFree : Bool
  alternativeFree : Bool

def boardImportStep (sourceKey : String) (cards : BoardCards) (op : BoardImportOp) : BoardCards × Nat × Option String :=
  let pr : Params := fun _ => 2
  let idOk := (step M pr (initial M pr)
    ⟨"validateIdentity", [boolV op.repoValid, boolV op.numberPositive, boolV op.keyMatches,
                          boolV op.urlMatches, boolV op.replyMatches]⟩).isSome
  let (stScan, matchedID) := scanBoard pr sourceKey (initial M pr) none cards
  match step M pr stScan ⟨"decide", [boolV idOk, boolV op.canonicalFree, boolV op.alternativeFree]⟩ with
  | none => (cards, 4, none)
  | some stDec =>
    match lookup "decision" stDec with
    | some (.scalar (.enum 1)) => (cards, 1, matchedID)
    | some (.scalar (.enum 2)) =>
      (cards ++ [⟨op.canonicalID, .valid knownSchemaVersion sourceKey⟩], 2, some op.canonicalID)
    | some (.scalar (.enum 3)) =>
      (cards ++ [⟨op.alternativeID, .valid knownSchemaVersion sourceKey⟩], 3, some op.alternativeID)
    | _ => (cards, 4, none)

private theorem scanBoard_already_stopped (pr : Params) (sourceKey : String) (x : ISt) (hne : x.scanState ≠ 0)
    (matched : Option String) :
    ∀ cards, scanBoard pr sourceKey (enc x) matched cards = (enc x, matched)
  | [] => rfl
  | _ :: _ => by
    unfold scanBoard
    cases hs : x.scanState with
    | zero => exact absurd hs hne
    | succ _ => simp [enc, lookup, enumV, hs]

private theorem scanBoard_enc (sourceKey : String) (cards : BoardCards) :
    ∀ (ac : Nat), ac ≤ 2 →
      ∃ ss ac' matched,
        scanBoard (fun _ => 2) sourceKey (enc ⟨ac, 0, 0⟩) none cards = (enc ⟨ac', ss, 0⟩, matched) ∧
        ss < 3 ∧ ac' ≤ 2 ∧
        (ss = 0 → firstDecisive sourceKey cards = .none ∧ countBoundCards sourceKey cards = 0 ∧ hasCorrupt cards = false ∧ ac' = ac) ∧
        (∀ tid, firstDecisive sourceKey cards = .matched tid → ss = 1 ∧ matched = some tid) ∧
        (∀ tid, firstDecisive sourceKey cards = .error tid → ss = 2 ∧ matched = none) := by
  induction cards with
  | nil =>
    intro ac hac
    exact ⟨0, ac, none, rfl, by omega, hac, fun _ => ⟨rfl, rfl, rfl, rfl⟩, (fun _ h => by cases h), (fun _ h => by cases h)⟩
  | cons card rest ih =>
    intro ac hac
    have hcls : classifyAttachment sourceKey card.attachment < 5 := by
      cases card.attachment <;> simp only [classifyAttachment] <;> (try split) <;> (try split) <;> omega
    have hstep : step M (fun _ => 2) (enc ⟨ac, 0, 0⟩)
        ⟨"inspectCard", [enumV (classifyAttachment sourceKey card.attachment)]⟩ =
        some (enc ⟨inspectNextAnchor 2 ⟨ac, 0, 0⟩ (classifyAttachment sourceKey card.attachment),
                   inspectNextScan 0 (classifyAttachment sourceKey card.attachment), 0⟩) := by
      rw [step_inspectCard (fun _ => 2) ⟨ac, 0, 0⟩ hac (by dsimp; decide) _]; simp [hcls]
    have hscanStep : scanBoard (fun _ => 2) sourceKey (enc ⟨ac, 0, 0⟩) none (card :: rest) =
        scanBoard (fun _ => 2) sourceKey
          (enc ⟨inspectNextAnchor 2 ⟨ac, 0, 0⟩ (classifyAttachment sourceKey card.attachment),
                inspectNextScan 0 (classifyAttachment sourceKey card.attachment), 0⟩)
          (if inspectNextScan 0 (classifyAttachment sourceKey card.attachment) = 1 then some card.taskID else none)
          rest := by
      have hl : lookup "scanState" (enc ⟨ac, 0, 0⟩) = some (.scalar (.enum 0)) := rfl
      conv => lhs; rw [scanBoard, hl, hstep]
      dsimp only
      cases hns : inspectNextScan 0 (classifyAttachment sourceKey card.attachment) with
      | zero => rfl
      | succ n => cases n <;> rfl
    rw [hscanStep]
    cases hat : card.attachment with
    | absent =>
      have hna : inspectNextAnchor 2 ⟨ac, 0, 0⟩ (classifyAttachment sourceKey .absent) = ac := by simp [classifyAttachment, inspectNextAnchor]
      rw [show inspectNextScan 0 (classifyAttachment sourceKey .absent) = 0 from rfl, hna]
      simp only [Nat.reduceEqDiff, ↓reduceIte]
      obtain ⟨ss, ac', matched, hsc, hss, hac', h0, hm, he⟩ := ih ac hac
      refine ⟨ss, ac', matched, hsc, hss, hac', fun hs0 => ?_,
        fun tid hfd => by simp only [firstDecisive, hat] at hfd; exact hm tid hfd,
        fun tid hfd => by simp only [firstDecisive, hat] at hfd; exact he tid hfd⟩
      obtain ⟨hfd, hc0, hcr, heq⟩ := h0 hs0
      exact ⟨by simp [firstDecisive, hat, hfd], by unfold countBoundCards; rw [List.filter_cons, hat]; exact hc0,
        by unfold hasCorrupt; rw [List.any_cons, hat]; exact hcr, heq⟩
    | valid ver key =>
      by_cases hkey : key = sourceKey
      · subst hkey
        have hck : classifyAttachment key (.valid ver key) = 1 ∨ classifyAttachment key (.valid ver key) = 2 := by
          unfold classifyAttachment; simp only [↓reduceIte]; split <;> simp
        have hns : inspectNextScan 0 (classifyAttachment key (.valid ver key)) = 1 := by
          unfold inspectNextScan; rcases hck with h | h <;> simp [h]
        have hna : inspectNextAnchor 2 ⟨ac, 0, 0⟩ (classifyAttachment key (.valid ver key)) ≤ 2 := by
          unfold inspectNextAnchor; split <;> omega
        rw [hns]; simp only [↓reduceIte]; rw [scanBoard_already_stopped _ _ _ (by dsimp; omega)]
        exact ⟨1, inspectNextAnchor 2 ⟨ac, 0, 0⟩ (classifyAttachment key (.valid ver key)), some card.taskID,
          rfl, by omega, hna, by simp,
          fun tid hfd => by simp only [firstDecisive, hat, ↓reduceIte, FirstDecisive.matched.injEq] at hfd; exact ⟨rfl, by rw [hfd]⟩,
          fun tid hfd => by simp [firstDecisive, hat] at hfd⟩
      · have hck : classifyAttachment sourceKey (.valid ver key) = 3 := by simp [classifyAttachment, hkey]
        simp only [hck, inspectNextScan, inspectNextAnchor, ↓reduceIte, Nat.reduceEqDiff, or_self]
        obtain ⟨ss, ac', matched, hsc, hss, hac', h0, hm, he⟩ := ih ac hac
        refine ⟨ss, ac', matched, hsc, hss, hac', fun hs0 => ?_,
          fun tid hfd => by simp only [firstDecisive, hat, hkey, ↓reduceIte] at hfd; exact hm tid hfd,
          fun tid hfd => by simp only [firstDecisive, hat, hkey, ↓reduceIte] at hfd; exact he tid hfd⟩
        obtain ⟨hfd, hc0, hcr, heq⟩ := h0 hs0
        exact ⟨by simp [firstDecisive, hat, hkey, hfd],
          by unfold countBoundCards; rw [List.filter_cons, hat]; simp only [hkey, decide_false, Bool.false_eq_true, ↓reduceIte]; exact hc0,
          by unfold hasCorrupt; rw [List.any_cons, hat]; exact hcr, heq⟩
    | corrupt =>
      simp only [classifyAttachment, inspectNextScan, inspectNextAnchor, ↓reduceIte, Nat.reduceEqDiff, or_self]
      rw [scanBoard_already_stopped _ _ _ (by dsimp; omega)]
      exact ⟨2, ac, none, rfl, by omega, hac, by simp, fun _ hfd => by simp [firstDecisive, hat] at hfd, fun _ _ => ⟨rfl, rfl⟩⟩
    | readError =>
      simp only [classifyAttachment, inspectNextScan, inspectNextAnchor, ↓reduceIte, Nat.reduceEqDiff, or_self]
      rw [scanBoard_already_stopped _ _ _ (by dsimp; omega)]
      exact ⟨2, ac, none, rfl, by omega, hac, by simp, fun _ hfd => by simp [firstDecisive, hat] at hfd, fun _ _ => ⟨rfl, rfl⟩⟩

private theorem firstDecisive_of_bound_clean (sourceKey : String) :
    ∀ cards, countBoundCards sourceKey cards ≥ 1 → hasCorrupt cards = false →
      ∃ tid, firstDecisive sourceKey cards = .matched tid
  | [], hb, _ => by simp [countBoundCards] at hb
  | c :: rest, hb, hc => by
    cases hat : c.attachment with
    | absent =>
      simp only [countBoundCards, List.filter_cons, hat] at hb
      simp only [hasCorrupt, List.any_cons, hat] at hc
      simpa [firstDecisive, hat] using firstDecisive_of_bound_clean sourceKey rest hb hc
    | valid ver key =>
      by_cases hkey : key = sourceKey
      · exact ⟨c.taskID, by simp [firstDecisive, hat, hkey]⟩
      · simp only [countBoundCards, List.filter_cons, hat, hkey, decide_false, Bool.false_eq_true, ↓reduceIte] at hb
        simp only [hasCorrupt, List.any_cons, hat] at hc
        simpa [firstDecisive, hat, hkey] using firstDecisive_of_bound_clean sourceKey rest hb hc
    | corrupt | readError => simp [hasCorrupt, hat] at hc

private theorem firstDecisive_of_corrupt_no_bound (sourceKey : String) :
    ∀ cards, countBoundCards sourceKey cards = 0 → hasCorrupt cards = true →
      ∃ tid, firstDecisive sourceKey cards = .error tid
  | [], _, hc => by simp [hasCorrupt] at hc
  | c :: rest, hb, hc => by
    cases hat : c.attachment with
    | absent =>
      simp only [countBoundCards, List.filter_cons, hat] at hb
      simp only [hasCorrupt, List.any_cons, hat] at hc
      simpa [firstDecisive, hat] using firstDecisive_of_corrupt_no_bound sourceKey rest hb hc
    | valid ver key =>
      by_cases hkey : key = sourceKey
      · simp [countBoundCards, hat, hkey] at hb
      · simp only [countBoundCards, List.filter_cons, hat, hkey, decide_false, Bool.false_eq_true, ↓reduceIte] at hb
        simp only [hasCorrupt, List.any_cons, hat] at hc
        simpa [firstDecisive, hat, hkey] using firstDecisive_of_corrupt_no_bound sourceKey rest hb hc
    | corrupt | readError => exact ⟨c.taskID, by simp [firstDecisive, hat]⟩

private theorem countBoundCards_append (sourceKey : String) (cards : BoardCards) (c : BoardCard) :
    countBoundCards sourceKey (cards ++ [c]) = countBoundCards sourceKey cards + countBoundCards sourceKey [c] := by
  simp [countBoundCards, List.filter_append]

theorem board_first_match_reuses (sourceKey : String) (cards : BoardCards) (op : BoardImportOp) (tid : String)
    (hfirst : firstDecisive sourceKey cards = .matched tid)
    (hrv : op.repoValid = true) (hnp : op.numberPositive = true)
    (hkm : op.keyMatches = true) (hum : op.urlMatches = true) (hrm : op.replyMatches = true) :
    boardImportStep sourceKey cards op = (cards, 1, some tid) := by
  unfold boardImportStep; dsimp only
  rw [show initial M (fun _ => 2) = enc ⟨0, 0, 0⟩ from rfl, step_validateIdentity]
  simp only [hrv, hnp, hkm, hum, hrm, and_self, ↓reduceIte, Option.isSome_some]
  obtain ⟨ss, ac', matched, hsc, _, hac', _, hm, _⟩ := scanBoard_enc sourceKey cards 0 (by omega)
  obtain ⟨rfl, rfl⟩ := hm tid hfirst
  rw [hsc, step_decide (fun _ => 2) ⟨ac', 1, 0⟩ hac']
  simp [decideNextDecision, decideNextAnchor, decideWillCreate, enc, lookup, enumV]

theorem board_first_error_refuses (sourceKey : String) (cards : BoardCards) (op : BoardImportOp) (tid : String)
    (hfirst : firstDecisive sourceKey cards = .error tid) :
    boardImportStep sourceKey cards op = (cards, 4, none) := by
  unfold boardImportStep; dsimp only
  rw [show initial M (fun _ => 2) = enc ⟨0, 0, 0⟩ from rfl]
  obtain ⟨ss, ac', matched, hsc, _, hac', _, _, he⟩ := scanBoard_enc sourceKey cards 0 (by omega)
  obtain ⟨rfl, rfl⟩ := he tid hfirst
  rw [hsc, step_decide (fun _ => 2) ⟨ac', 2, 0⟩ hac']
  simp [decideNextDecision, decideNextAnchor, decideWillCreate, enc, lookup, enumV]

theorem board_existing_any_schema_reuses (sourceKey : String) (cards : BoardCards) (op : BoardImportOp)
    (hexists : countBoundCards sourceKey cards ≥ 1) (hclean : hasCorrupt cards = false)
    (hrv : op.repoValid = true) (hnp : op.numberPositive = true)
    (hkm : op.keyMatches = true) (hum : op.urlMatches = true) (hrm : op.replyMatches = true) :
    ∃ tid, boardImportStep sourceKey cards op = (cards, 1, some tid) := by
  obtain ⟨tid, hfirst⟩ := firstDecisive_of_bound_clean sourceKey cards hexists hclean
  exact ⟨tid, board_first_match_reuses sourceKey cards op tid hfirst hrv hnp hkm hum hrm⟩

theorem board_corrupt_fails_closed (sourceKey : String) (cards : BoardCards) (op : BoardImportOp)
    (hnone : countBoundCards sourceKey cards = 0) (hbad : hasCorrupt cards = true) :
    boardImportStep sourceKey cards op = (cards, 4, none) := by
  obtain ⟨tid, hfirst⟩ := firstDecisive_of_corrupt_no_bound sourceKey cards hnone hbad
  exact board_first_error_refuses sourceKey cards op tid hfirst

theorem board_invalid_identity_refuses (sourceKey : String) (cards : BoardCards) (op : BoardImportOp)
    (hinvalid : ¬ (op.repoValid = true ∧ op.numberPositive = true ∧ op.keyMatches = true ∧
                   op.urlMatches = true ∧ op.replyMatches = true)) :
    boardImportStep sourceKey cards op = (cards, 4, none) := by
  unfold boardImportStep; dsimp only
  rw [show initial M (fun _ => 2) = enc ⟨0, 0, 0⟩ from rfl, step_validateIdentity]
  simp only [hinvalid, ↓reduceIte, Option.isSome_none]
  obtain ⟨ss, ac', matched, hsc, -, hac', -, -, -⟩ := scanBoard_enc sourceKey cards 0 (by omega)
  rw [hsc, step_decide (fun _ => 2) ⟨ac', ss, 0⟩ hac']
  simp [decideNextDecision, decideNextAnchor, decideWillCreate, enc, lookup, enumV]

theorem boardImportStep_preserves_unique (sourceKey : String) {cards cards' : BoardCards} {op : BoardImportOp}
    {dec : Nat} {ret : Option String}
    (hu : countBoundCards sourceKey cards ≤ 1)
    (hs : boardImportStep sourceKey cards op = (cards', dec, ret)) :
    countBoundCards sourceKey cards' ≤ 1 := by
  unfold boardImportStep at hs; dsimp only at hs
  rw [show initial M (fun _ => 2) = enc ⟨0, 0, 0⟩ from rfl] at hs
  obtain ⟨ss, ac', matched, hsc, hss, hac', h0, _, _⟩ := scanBoard_enc sourceKey cards 0 (by omega)
  rw [hsc, step_decide (fun _ => 2) ⟨ac', ss, 0⟩ hac'] at hs
  generalize (step M (fun _ => 2) (enc ⟨0, 0, 0⟩)
    ⟨"validateIdentity", [boolV op.repoValid, boolV op.numberPositive, boolV op.keyMatches,
                          boolV op.urlMatches, boolV op.replyMatches]⟩).isSome = idOk at hs
  have hcond : ((0 : Nat) = 0 ∧ (decideWillCreate ⟨ac', ss, 0⟩ idOk op.canonicalFree op.alternativeFree = false ∨ 1 ≤ (2 : Nat))) :=
    ⟨rfl, .inr (by omega)⟩
  simp only [hcond, enc, enumV] at hs
  by_cases hss0 : ss = 0
  · obtain ⟨_, hc0, _, _⟩ := h0 hss0
    subst hss0
    dsimp only [decideNextDecision] at hs
    cases idOk
    · simp [lookup] at hs; obtain ⟨rfl, rfl, rfl⟩ := hs; exact hu
    · by_cases hcf : ac' = 0 ∧ op.canonicalFree = true
      · simp [hcf, lookup] at hs; obtain ⟨rfl, rfl, rfl⟩ := hs; rw [countBoundCards_append, hc0]; simp [countBoundCards]
      · by_cases haf : ac' = 0 ∧ op.alternativeFree = true
        · have hcfF : op.canonicalFree = false := by cases h : op.canonicalFree <;> simp_all
          simp [hcfF, haf, lookup] at hs; obtain ⟨rfl, rfl, rfl⟩ := hs; rw [countBoundCards_append, hc0]; simp [countBoundCards]
        · simp [hcf, haf, lookup] at hs; obtain ⟨rfl, rfl, rfl⟩ := hs; exact hu
  · have hdec : decideNextDecision ⟨ac', ss, 0⟩ idOk op.canonicalFree op.alternativeFree = 1 ∨
                decideNextDecision ⟨ac', ss, 0⟩ idOk op.canonicalFree op.alternativeFree = 4 := by
      dsimp only [decideNextDecision]; by_cases hbad : idOk = false ∨ ss = 2
      · simp [hbad]
      · simp [show ss = 1 by omega]
    rcases hdec with hd | hd <;> (rw [hd] at hs; simp [lookup] at hs; obtain ⟨rfl, rfl, rfl⟩ := hs; exact hu)

inductive BoardReachable (sourceKey : String) (initCards : BoardCards) : BoardCards → Prop where
  | init : BoardReachable sourceKey initCards initCards
  | step (op : BoardImportOp) {cards cards' : BoardCards} {dec : Nat} {ret : Option String} :
      BoardReachable sourceKey initCards cards →
      boardImportStep sourceKey cards op = (cards', dec, ret) →
      BoardReachable sourceKey initCards cards'

theorem board_unique_anchor (sourceKey : String) {initCards cards : BoardCards}
    (hu : countBoundCards sourceKey initCards ≤ 1)
    (hr : BoardReachable sourceKey initCards cards) :
    countBoundCards sourceKey cards ≤ 1 := by
  induction hr with
  | init => exact hu
  | step _ _ hs ih => exact boardImportStep_preserves_unique sourceKey ih hs

def buggyClassifyIgnoreUnknownSchema (sourceKey : String) : Attachment → Nat
  | .absent => 0
  | .valid ver key => if key = sourceKey ∧ ver = knownSchemaVersion then 1 else 3
  | .corrupt => 4
  | .readError => 4

theorem neg_control_drop_unknown_schema_match :
    let key := "github://github.com/dualface/kander/issues/42"
    let card : BoardCard := ⟨"20261210-gh-dualface-kander-42-task", .valid 2 key⟩
    let existing : BoardCards := [card]
    let pr : Params := fun _ => 2
    let buggyKind := buggyClassifyIgnoreUnknownSchema key card.attachment
    let stAfterBuggy := (step M pr (initial M pr) ⟨"inspectCard", [enumV buggyKind]⟩).getD (initial M pr)
    let stDec := (step M pr stAfterBuggy ⟨"decide", [boolV true, boolV true, boolV true]⟩).getD stAfterBuggy
    countBoundCards key existing = 1 ∧
    lookup "decision" stDec = some (enumV 2) ∧
    countBoundCards key (existing ++ [⟨"20261210-gh-dualface-kander-42-alt-task", .valid 1 key⟩]) = 2 := by
  decide

def buggyClassifySkipCorrupt (sourceKey : String) : Attachment → Nat
  | .absent => 0
  | .valid ver key => if key = sourceKey then (if ver = knownSchemaVersion then 1 else 2) else 3
  | .corrupt => 0
  | .readError => 0

theorem neg_control_drop_corrupt_refusal :
    let key := "github://github.com/dualface/kander/issues/42"
    let card : BoardCard := ⟨"20261210-gh-dualface-kander-42-task", .corrupt⟩
    let corruptBoard : BoardCards := [card]
    let pr : Params := fun _ => 2
    let buggyKind := buggyClassifySkipCorrupt key card.attachment
    let stBuggy := (step M pr (initial M pr) ⟨"inspectCard", [enumV buggyKind]⟩).getD (initial M pr)
    let stBuggyDec := (step M pr stBuggy ⟨"decide", [boolV true, boolV true, boolV true]⟩).getD stBuggy
    lookup "decision" stBuggyDec = some (enumV 2) ∧
    boardImportStep key corruptBoard ⟨true, true, true, true, true, "c", "a", true, true⟩ = (corruptBoard, 4, none) := by
  decide

end KanderFormal.Proofs.IssueImport
