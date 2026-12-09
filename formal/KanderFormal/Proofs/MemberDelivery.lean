import KanderFormal.Machines.MemberDelivery
import KanderFormal.Obligations

namespace KanderFormal.Proofs.MemberDelivery

open KanderFormal KanderFormal.Machines.MemberDelivery

private abbrev M := memberDeliveryMachine
def runFacts (name : String) (facts : List Bool) :=
  run M (fun _ => 0) (initial M (fun _ => 0)) ⟨name, facts.map boolV⟩

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) :
    M.StateConforms p s := cert.reachable h

theorem review_entry (plan tracked excluded completion done archived : Bool) :
    (runFacts "reviewEntry" [plan, tracked, excluded, completion, done, archived]).1 =
      [("gate", enumV (if !plan && tracked then 1 else if excluded then 2 else if plan then 0
        else if completion then 3 else if done || archived then 4 else 5)), ("action", enumV 0)] := by
  cases plan <;> cases tracked <;> cases excluded <;> cases completion <;> cases done <;> cases archived <;> rfl

theorem historical_archive (completed finished : Bool) :
    (runFacts "historical" [false, true, completed, finished]).2 = (completed && finished) := by
  cases completed <;> cases finished <;> rfl

theorem group_contribution (remaining historical : Bool) :
    (runFacts "contributes" [false, true, remaining, true, historical]).2 = (remaining && !historical) := by
  cases remaining <;> cases historical <;> rfl

theorem publication_exact (found baseline commit generation execution : Bool) :
    (runFacts "publication" [found, baseline, commit, generation, execution]).2 =
      (found && !baseline && commit && generation && execution) := by
  cases found <;> cases baseline <;> cases commit <;> cases generation <;> cases execution <;> rfl

theorem exact_edge (reviewed final : Bool) :
    ((runFacts "reviewEdge" [true, reviewed, true, final]).2 ||
      (runFacts "finalEdge" [true, reviewed, true, final]).2) = (reviewed != final) := by
  cases reviewed <;> cases final <;> rfl

theorem archive_decision (reason sameReason reference sameReference : Bool) :
    (runFacts "archiveDecision" [reason, sameReason, reference, sameReference]).2 =
      (reason && sameReason && reference && sameReference) := by
  cases reason <;> cases sameReason <;> cases reference <;> cases sameReference <;> rfl

theorem archive_version (operation revision : Bool) :
    (runFacts "archiveVersion" [operation, revision]).2 = (operation && revision) := by
  cases operation <;> cases revision <;> rfl

theorem archive_original (image schema task write source : Bool) :
    (runFacts "archiveOriginal" [image, schema, task, write, source]).2 =
      (image && schema && task && write && source) := by
  cases image <;> cases schema <;> cases task <;> cases write <;> cases source <;> rfl

theorem retain_withdrawal (grouped archived : Bool) :
    (runFacts "retainWithdrawal" [grouped, archived]).2 = (grouped && archived) := by
  cases grouped <;> cases archived <;> rfl

theorem withdrawal_plan (same absent retired : Bool) :
    (runFacts "withdrawalPlan" [same, absent, retired]).2 = (same || (absent && retired)) := by
  cases same <;> cases absent <;> cases retired <;> rfl

theorem exclusion_binding (moved state result cycle group plan planned grouped : Bool) :
    (runFacts "exclusionBinding" [moved, state, result, cycle, group, plan, planned, grouped]).2 =
      (moved && state && result && cycle && group && plan && (planned || grouped)) := by
  cases moved <;> cases state <;> cases result <;> cases cycle <;> cases group <;> cases plan <;> cases planned <;> cases grouped <;> rfl

private def decideMember (purpose : Nat) (facts : List Bool) :=
  lookup "action" (run M (fun _ => 0) (initial M (fun _ => 0))
    ⟨"memberAction", enumV purpose :: facts.map boolV⟩).1

theorem closed_target (historical : Bool) :
    decideMember 2 [false, false, true, false, true, historical] = some (enumV 3) := by
  cases historical <;> rfl

theorem excluded_contribution (named closed same : Bool) :
    decideMember 2 [named, true, closed, same, true, false] =
      some (enumV (if named then 2 else 0)) := by cases named <;> cases closed <;> cases same <;> rfl

theorem historical_delivery (named : Bool) :
    decideMember 2 [named, false, true, true, true, true] =
      some (enumV (if named then 5 else 0)) := by cases named <;> rfl

theorem contributor_required (initializing present : Bool) :
    (runFacts "sufficientDeliveries" [initializing, present]).2 = (initializing || present) := by
  cases initializing <;> cases present <;> rfl

theorem receipt_member (integrated deliver named : Bool) :
    (runFacts "receiptMember" [integrated, deliver, named]).2 = (integrated && deliver && named) := by
  cases integrated <;> cases deliver <;> cases named <;> rfl

theorem stored_withdrawal (op named matched absent : Bool) :
    (runFacts "storedWithdrawal" [op, named, matched, absent]).2 =
      (op && (if named then matched else absent)) := by
  cases op <;> cases named <;> cases matched <;> cases absent <;> rfl

theorem retired_marker (retired cycle archived missing : Bool) :
    (runFacts "retiredMarker" [retired,cycle,archived,missing]).2 = (retired && cycle && archived && missing) := by
  cases retired <;> cases cycle <;> cases archived <;> cases missing <;> rfl

theorem archive_sources (committed schema identity owner : Bool) :
    (runFacts "archiveJournal" [committed, schema, identity, owner]).2 =
      (committed && schema && identity && owner) := by
  cases committed <;> cases schema <;> cases identity <;> cases owner <;> rfl

theorem archive_history (receipt unique created complete : Bool) :
    (runFacts "archivePlanHistory" [receipt, unique, created, complete]).2 =
      (if receipt then unique else created && complete) := by
  cases receipt <;> cases unique <;> cases created <;> cases complete <;> rfl

theorem retired_pointer (retired matchesPlan missing : Bool) :
    (runFacts "retiredPointer" [retired, matchesPlan, missing]).2 = (retired && matchesPlan && missing) := by
  cases retired <;> cases matchesPlan <;> cases missing <;> rfl

theorem retired_instance (found valid member cycleEntry : Bool) :
    (runFacts "retiredInstance" [found, valid, member, cycleEntry]).2 =
      (!found || (valid && !member && !cycleEntry)) := by
  cases found <;> cases valid <;> cases member <;> cases cycleEntry <;> rfl

theorem legacy_withdrawal (present receipt sameOriginal : Bool) :
    (runFacts "legacyWithdrawal" [present, receipt, sameOriginal]).2 =
      (!present || (receipt && sameOriginal)) := by
  cases present <;> cases receipt <;> cases sameOriginal <;> rfl

def audited := [``retired_instance, ``legacy_withdrawal, ``archive_sources, ``archive_history, ``retired_pointer, ``stored_withdrawal, ``retired_marker, ``archive_decision, ``archive_version, ``archive_original, ``retain_withdrawal, ``withdrawal_plan, ``reachable_inv, ``wellTyped, ``review_entry, ``historical_archive, ``group_contribution, ``publication_exact, ``exact_edge,
  ``exclusion_binding, ``closed_target, ``contributor_required, ``receipt_member, ``excluded_contribution, ``historical_delivery]

end KanderFormal.Proofs.MemberDelivery
