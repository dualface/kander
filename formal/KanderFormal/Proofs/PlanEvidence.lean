import KanderFormal.Machines.PlanEvidence
import KanderFormal.Obligations

namespace KanderFormal.Proofs.PlanEvidence

open KanderFormal KanderFormal.Machines.PlanEvidence

private abbrev M := planEvidenceMachine
def accepts (name : String) (facts : List Bool) :=
  (run M (fun _ => 0) (initial M (fun _ => 0)) ⟨name, facts.map boolV⟩).2

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) :
    M.StateConforms p s := cert.reachable h

theorem delivered_peer (listed : Bool) :
    accepts "ignorePeerBatch" [true, listed] = !listed := by
  cases listed <;> rfl

theorem live_peer (listed : Bool) :
    accepts "ignorePeerBatch" [false, listed] = false := by
  cases listed <;> rfl

theorem cycle_error (completion historical : Bool) :
    accepts "needsCurrentCycle" [completion, historical] = (completion && !historical) := by
  cases completion <;> cases historical <;> rfl

theorem seal_needed (sealed historical : Bool) :
    accepts "needsSeal" [sealed, historical] = (!sealed && !historical) := by
  cases sealed <;> cases historical <;> rfl

theorem pending_blocks (completion historical : Bool) :
    accepts "rejectPending" [completion, historical] = (completion || historical) := by
  cases completion <;> cases historical <;> rfl

theorem batch_void_and_target (members gone : Bool) :
    (accepts "voidBatch" [members, gone] || accepts "activeBatch" [members, gone]) = members := by
  cases members <;> cases gone <;> rfl

theorem withdrawal_still_owed (gone recorded confirmed unknown : Bool) :
    accepts "withdrawal" [gone, recorded, confirmed, unknown] = (gone && (!recorded || confirmed || unknown)) := by
  cases gone <;> cases recorded <;> cases confirmed <;> cases unknown <;> rfl

theorem missing_conclusion (named found same : Bool) :
    accepts "cycleConclusion" [named, found, false, same] = false := by
  cases named <;> cases found <;> cases same <;> rfl

theorem matching_conclusion (named found bound same : Bool) :
    accepts "cycleConclusion" [named, found, bound, same] = (named && found && bound && same) := by
  cases named <;> cases found <;> cases bound <;> cases same <;> rfl

theorem active_uncovered (listed terminal excluded : Bool) :
    accepts "uncovered" [listed, terminal, excluded] = (!listed && !terminal && !excluded) := by
  cases listed <;> cases terminal <;> cases excluded <;> rfl

theorem member_free (listed pointed excluded : Bool) :
    accepts "freeMember" [listed, pointed, excluded] = (!listed && !pointed && !excluded) := by
  cases listed <;> cases pointed <;> cases excluded <;> rfl

theorem retarget_snapshot (base target planBase planTarget : Bool) :
    accepts "retargetCAS" [base, target, planBase, planTarget] = (base && target && planBase && planTarget) := by
  cases base <;> cases target <;> cases planBase <;> cases planTarget <;> rfl

theorem obligations_after_exit (working review : Bool) :
    accepts "takesObligations" [true, working, review] = false := by
  cases working <;> cases review <;> rfl

theorem plan_predecessor (first empty same : Bool) :
    accepts "planPredecessor" [first, empty, same] = (if first then empty else same) := by
  cases first <;> cases empty <;> cases same <;> decide

theorem finding_source (prior same seen : Bool) :
    accepts "newFinding" [prior] = !prior ∧
    accepts "lineageIdentity" [same, seen] = (same && !seen) := by
  cases prior <;> cases same <;> cases seen <;> decide

theorem advance_target (previous unchanged valid reason : Bool) :
    accepts "advanceTarget" [previous, unchanged, valid, reason] = (previous && !unchanged && valid && reason) := by
  cases previous <;> cases unchanged <;> cases valid <;> cases reason <;> decide

theorem disposition_author (submitted sameOwner : Bool) :
    accepts "dispositionAuthor" [submitted, sameOwner] = (submitted || sameOwner) := by
  cases submitted <;> cases sameOwner <;> decide

theorem previous_pair (previous reviewed : Bool) :
    accepts "previousPair" [previous, reviewed] = (previous == reviewed) := by
  cases previous <;> cases reviewed <;> decide

theorem previous_run (found batch role reviewer base commit : Bool) :
    accepts "previousRun" [found, batch, role, reviewer, base, commit] =
      (found && batch && role && reviewer && base && commit) := by
  cases found <;> cases batch <;> cases role <;> cases reviewer <;> cases base <;> cases commit <;> decide

def audited := [``previous_pair, ``previous_run, ``advance_target, ``disposition_author, ``plan_predecessor, ``finding_source, ``reachable_inv, ``wellTyped, ``delivered_peer, ``live_peer, ``cycle_error, ``seal_needed, ``pending_blocks, ``batch_void_and_target, ``withdrawal_still_owed, ``missing_conclusion, ``matching_conclusion, ``active_uncovered, ``member_free, ``retarget_snapshot, ``obligations_after_exit]

end KanderFormal.Proofs.PlanEvidence
