import KanderFormal.Machines.CoordinatorEvidence
import KanderFormal.Obligations

namespace KanderFormal.Proofs.CoordinatorEvidence

open KanderFormal KanderFormal.Machines.CoordinatorEvidence

private abbrev M := coordinatorEvidenceMachine
private def accepts (name : String) (facts : List Bool) :=
  (run M (fun _ => 0) (initial M (fun _ => 0)) ⟨name, facts.map boolV⟩).2

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) :
    M.StateConforms p s := cert.reachable h

private def choice (field event : String) (facts : List Bool) :=
  lookup field (run M (fun _ => 0) (initial M (fun _ => 0)) ⟨event, facts.map boolV⟩).1

theorem review_scope (rev group first same : Bool) :
    accepts "reviewMember" [rev, group, first, same] = (rev && group && (first || same)) := by
  cases rev <;> cases group <;> cases first <;> cases same <;> rfl

theorem member_set (nonempty count present unique : Bool) :
    accepts "exactMembers" [nonempty, count, present, unique] = (nonempty && count && present && unique) := by
  cases nonempty <;> cases count <;> cases present <;> cases unique <;> rfl

theorem no_mixed_proofs (pub claims bad : Bool) :
    accepts "exclusiveProof" [pub, claims, bad] = (!pub && !claims && !bad) := by
  cases pub <;> cases claims <;> cases bad <;> rfl

theorem unused_header (early started mirror auth : Bool) :
    choice "removal" "removalHeader" [early, started, mirror, auth] = some (enumV (if !early then 1 else if started then 2 else if !mirror then 3 else if auth then 4 else 0)) := by
  cases early <;> cases started <;> cases mirror <;> cases auth <;> rfl

theorem recover_mode (active finished : Bool) :
    choice "recovery" "recoverMode" [active, finished] = some (enumV (if active then 1 else if finished then 2 else 0)) := by
  cases active <;> cases finished <;> rfl

theorem fix_shape (hasFix hasWrap : Bool) :
    choice "shape" "evidenceShape" [true, false, false, hasFix, hasWrap] = some (enumV (if hasFix && !hasWrap then 0 else 1)) := by
  cases hasFix <;> cases hasWrap <;> rfl

theorem terminal_original (durable : Bool) :
    accepts "terminalOriginal" [false, durable] = !durable := by
  cases durable <;> rfl

theorem current_receipt (completed current : Bool) :
    accepts "currentReceipt" [completed, current] = (completed && current) := by
  cases completed <;> cases current <;> rfl

theorem exact_dispatch (auth base : Bool) :
    accepts "dispatchBinding" [auth, base] = (auth && base) := by
  cases auth <;> cases base <;> rfl

theorem completion_record (commit valid review done : Bool) :
    accepts "completionRecord" [commit, valid, review, done] = (commit && valid && (review || done)) := by
  cases commit <;> cases valid <;> cases review <;> cases done <;> rfl

theorem dispatch_monotone (monotone terminal same : Bool) :
    accepts "sameRound" [monotone, terminal, same] = (monotone && (!terminal || same)) := by
  cases monotone <;> cases terminal <;> cases same <;> rfl

theorem standing_holder (found lost generation : Bool) :
    accepts "localHolder" [found, lost, generation] = (found && !lost && generation) := by
  cases found <;> cases lost <;> cases generation <;> rfl

theorem claimed_member (found : Bool) :
    accepts "unclaimed" [found] = !found := by
  cases found <;> rfl

theorem historical_fix (same : Bool) :
    accepts "currentFixTarget" [true, same] = true := by
  cases same <;> rfl

theorem exact_original (cycle prev member round input : Bool) :
    accepts "dispatchSubject" [cycle, prev, member, round, input] = (cycle && prev && member && round && input) := by
  cases cycle <;> cases prev <;> cases member <;> cases round <;> cases input <;> rfl

theorem grant_bound (round epoch rev created deadline : Bool) :
    accepts "roundGrant" [round, epoch, rev, created, deadline] = (round && epoch && rev && created && deadline) := by
  cases round <;> cases epoch <;> cases rev <;> cases created <;> cases deadline <;> rfl

theorem completed_receipts (accepted complete : Bool) :
    accepts "stateReceipts" [false, true, accepted, complete] = (accepted && complete) := by
  cases accepted <;> cases complete <;> rfl

theorem write_snapshot (same : Bool) :
    accepts "sameRevision" [same] = same := by cases same <;> rfl

theorem removal_requires_authority (group rev epoch decision reason : Bool) :
    accepts "removalRequest" [group, rev, epoch, decision, reason] =
      (group && rev && epoch && decision && reason) := by
  cases group <;> cases rev <;> cases epoch <;> cases decision <;> cases reason <;> rfl

theorem removal_history (current transition rounds reviews plan excluded : Bool) :
    choice "removal" "removalHistory" [current, transition, rounds, reviews, plan, excluded] =
      some (enumV (if current || transition then 5 else if rounds then 6 else if reviews then 7
        else if plan then 8 else if excluded then 9 else 0)) := by
  cases current <;> cases transition <;> cases rounds <;> cases reviews <;> cases plan <;> cases excluded <;> rfl

private theorem find_binding : M.findEvent "fixRunBinding" = some fixRunBinding := rfl
private theorem chain_ctors : M.ctorsOf "chain" = some ["valid", "offChain", "afterBase"] := rfl

private theorem initial_fields (p : Params) : initial M p =
    [("chain", enumV 0), ("predecessor", boolV false), ("member", boolV false),
     ("removal", enumV 0), ("recovery", enumV 0), ("shape", enumV 0)] := rfl
private theorem chain_ty : M.fieldTy "chain" = some (.scalar (.enum "chain")) := rfl
private theorem predecessor_ty : M.fieldTy "predecessor" = some (.scalar .bool) := rfl
private theorem member_ty : M.fieldTy "member" = some (.scalar .bool) := rfl
private theorem chain_size : M.enumSize "chain" = some 3 := rfl

private def wordPosition (high low : Nat) := high * 4294967296 + low

theorem fix_original (p : Params) (known prev member : Bool) (rh rl bh bl : Nat)
    (hrh : rh ≤ p "maxWord") (hrl : rl ≤ p "maxWord") (hbh : bh ≤ p "maxWord") (hbl : bl ≤ p "maxWord")
    (rw : rl < 4294967296) (bw : bl < 4294967296) :
    let next := (run M p (initial M p) ⟨"fixRunBinding",
      [boolV known, natV rh, natV rl, natV bh, natV bl, boolV prev, boolV member]⟩).1
    lookup "chain" next = some (enumV (if !known then 0 else if wordPosition rh rl = 0 then 1
      else if wordPosition rh rl ≤ wordPosition bh bl then 0 else 2)) ∧
    lookup "predecessor" next = some (boolV prev) ∧ lookup "member" next = some (boolV member) := by
  have zero : wordPosition rh rl = 0 ↔ rh = 0 ∧ rl = 0 := by unfold wordPosition; omega
  have order : wordPosition rh rl ≤ wordPosition bh bl ↔ rh < bh ∨ rh = bh ∧ rl ≤ bl := by
    unfold wordPosition; omega
  simp only [zero, order]
  cases known <;> by_cases z : rh = 0 ∧ rl = 0 <;> by_cases o : rh < bh ∨ rh = bh ∧ rl ≤ bl <;>
    simp [run, step, find_binding, fixRunBinding, bindArgs, Ty.conforms, STy.conforms, eval, evalCmp,
      chain_ctors, lookup, evalAssigns, initial_fields, chain_ty, predecessor_ty, member_ty,
      boolNot, boolAnd, boolOr, indexOf, boolV, enumV, natV, applyUpdates, chain_size,
      hrh, hrl, hbh, hbl, ← Bool.decide_and, ← Bool.decide_or, z, o]

/-- First and last occurrences decide whether any matching run precedes or coincides with a base. -/
theorem fix_occurrence_order (runs bases : List Nat) (first last : Nat)
    (hr : first ∈ runs) (hb : last ∈ bases)
    (lo : ∀ r ∈ runs, first ≤ r) (hi : ∀ b ∈ bases, b ≤ last) :
    first ≤ last ↔ ∃ r ∈ runs, ∃ b ∈ bases, r ≤ b := by
  constructor
  · intro h
    exact ⟨first, hr, last, hb, h⟩
  · rintro ⟨r, rmem, b, bmem, h⟩
    exact Nat.le_trans (lo r rmem) (Nat.le_trans h (hi b bmem))

theorem foreign_original (found same : Bool) :
    accepts "lookupFixRun" [found, same] = (!found || same) := by cases found <;> cases same <;> rfl

def audited := [``fix_occurrence_order, ``removal_history, ``fix_original, ``foreign_original, ``write_snapshot, ``removal_requires_authority, ``reachable_inv, ``wellTyped, ``review_scope, ``member_set, ``no_mixed_proofs, ``unused_header, ``recover_mode, ``fix_shape, ``terminal_original, ``current_receipt, ``exact_dispatch, ``completion_record, ``dispatch_monotone, ``standing_holder, ``claimed_member, ``historical_fix, ``exact_original, ``grant_bound, ``completed_receipts]

end KanderFormal.Proofs.CoordinatorEvidence
