import KanderFormal.Machines.CompletionEvidence
import KanderFormal.Obligations

namespace KanderFormal.Proofs.CompletionEvidence

open KanderFormal KanderFormal.Machines.CompletionEvidence

private abbrev M := completionEvidenceMachine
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

theorem receipt_owner (task gen commit : Bool) :
    accepts "receiptMember" [task, gen, commit] = (task && gen && commit) := by
  cases task <;> cases gen <;> cases commit <;> rfl

theorem no_baseline (found : Bool) :
    accepts "realDelivery" [found, true] = false := by
  cases found <;> rfl

theorem no_delivery_batch (commit same req required : Bool) :
    accepts "noDeliveryBatch" [commit, same, req, required] = (commit && same && req && !required) := by
  cases commit <;> cases same <;> cases req <;> cases required <;> rfl

theorem span_member (empty same : Bool) :
    accepts "noDeliverySpan" [empty, same] = (empty && same) := by
  cases empty <;> cases same <;> rfl

theorem range_binding (rebased source valid : Bool) :
    accepts "reviewRange" [true, true, rebased, source, valid] = (if rebased then valid else source) := by
  cases rebased <;> cases source <;> cases valid <;> rfl

theorem receipt_identity (i e g : Bool) :
    accepts "wrapIdentity" [false, i, e, g] = (i && e && g) := by
  cases i <;> cases e <;> cases g <;> rfl

theorem residual_activation (start activation before : Bool) :
    accepts "residualApplies" [start, activation, before] = (start && activation && !before) := by
  cases start <;> cases activation <;> cases before <;> rfl

theorem residual_scope (scope : Bool) :
    choice "category" "residualDisposition" [false, false, false, true, scope] = some (enumV (if scope then 4 else 0)) := by
  cases scope <;> rfl

theorem cleanup_group (readable members ended : Bool) :
    accepts "settledGroup" [readable, members, ended] = (readable && members && ended) := by
  cases readable <;> cases members <;> cases ended <;> rfl

theorem git_membership (done archive trash : Bool) :
    choice "settlement" "evidenceMember" [done,archive,trash] = some (enumV (if done then 1 else if archive || trash then 2 else 0)) := by
  cases done <;> cases archive <;> cases trash <;> rfl

theorem retain_reader (kept candidate : Bool) :
    accepts "retainDependency" [kept, candidate] = (kept && candidate) := by
  cases kept <;> cases candidate <;> rfl

theorem owner_direction (batch plan : Bool) :
    accepts "reverseDependency" [batch, plan] = (batch || plan) := by
  cases batch <;> cases plan <;> rfl

theorem held_run (owners parent droppable : Bool) :
    accepts "pruneCandidate" [true, owners, parent, droppable] = false := by
  cases owners <;> cases parent <;> cases droppable <;> rfl

theorem active_parent (owners : Bool) :
    accepts "pruneCandidate" [false, owners, true, false] = false := by
  cases owners <;> rfl

theorem witness_reader (wrap complete : Bool) :
    accepts "needsWitness" [wrap, complete] = (wrap && complete) := by
  cases wrap <;> cases complete <;> rfl

theorem bound_witness (grouped bound : Bool) :
    accepts "witnessInput" [grouped, bound] = (grouped && bound) := by
  cases grouped <;> cases bound <;> rfl

theorem actual_publication (valid remote : Bool) :
    accepts "publicationOriginal" [valid, true, true, remote] = false := by
  cases valid <;> cases remote <;> rfl

theorem original_target (planned present : Bool) :
    accepts "historicalTarget" [planned, present] = (planned && present) := by
  cases planned <;> cases present <;> rfl

/-- A dependency path uses the references of readable records, including reverse ownership
edges admitted by the kernel. The graph can contain cycles. -/
inductive DependencyPath {α : Type} (edge : α → α → Prop) : α → α → Prop where
  | direct {a b} : edge a b → DependencyPath edge a b
  | extend {a b c} : DependencyPath edge a b → edge b c → DependencyPath edge a c

/-- At a fixed point of the generated retention guard, every record reachable from a
kept reader is kept, at every finite path length. -/
theorem retained_path {α : Type} (edge : α → α → Prop) (drop : α → Bool)
    (stable : ∀ x y, edge x y → accepts "retainDependency" [!(drop x), drop y] = false)
    {a b} (path : DependencyPath edge a b) : drop a = false → drop b = false := by
  have one : ∀ x y, edge x y → drop x = false → drop y = false := by
    intro x y he hx
    have h := stable x y he
    rw [retain_reader, hx] at h
    simpa using h
  induction path with
  | direct he => exact one _ _ he
  | extend _ he ih => exact fun hk => one _ _ he (ih hk)

/-- Exhaust the wire projection, including an unrecognized explicit result. -/
theorem explicit_result_matrix :
    ((M.enums.find? (·.name == "moveTarget")).map (·.ctors)) =
      some ["other", "working", "done", "archived", "trash"] ∧
    ((M.enums.find? (·.name == "moveResult")).map (·.ctors)) =
      some ["other", "completed", "trashed", "cancelled", "duplicate", "wontfix"] ∧
    (List.range 5).all (fun target => (List.range 6).all (fun result =>
      [false, true].all fun fromDone =>
        let accepted := (run M (fun _ => 0) (initial M (fun _ => 0))
          ⟨"explicitResult", [enumV target, enumV result, boolV fromDone]⟩).2
        accepted == (match target with
          | 2 => result == 1
          | 3 => if fromDone then result == 1 else [3, 4, 5].contains result
          | 4 => result == 2
          | _ => false))) = true := by decide +kernel

/-- A stored result also goes through the final column validation, including
when the caller inherits it from an older card. -/
theorem stored_result_matrix :
    (List.range 5).all (fun target => (List.range 6).all (fun result =>
      (run M (fun _ => 0) (initial M (fun _ => 0))
        ⟨"storedTerminalResult", [enumV target, enumV result]⟩).2 ==
        (match target with
        | 2 => result == 1
        | 3 => [1, 3, 4, 5].contains result
        | 4 => result == 2
        | _ => false))) = true := by decide +kernel

def audited := [``explicit_result_matrix, ``stored_result_matrix, ``reachable_inv, ``retained_path, ``wellTyped, ``receipt_owner, ``no_baseline, ``no_delivery_batch, ``span_member, ``range_binding, ``receipt_identity, ``residual_activation, ``residual_scope, ``cleanup_group, ``git_membership, ``retain_reader, ``owner_direction, ``held_run, ``active_parent, ``witness_reader, ``bound_witness, ``actual_publication, ``original_target]

end KanderFormal.Proofs.CompletionEvidence
