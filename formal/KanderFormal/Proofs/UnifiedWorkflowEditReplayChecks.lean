import KanderFormal.Proofs.UnifiedWorkflowProdRequests

/-! A lost PUT response may be retried after a later successful edit.
The first response and the latest document then describe different snapshots. -/
namespace KanderFormal.Proofs.UnifiedWorkflowRefinement.EditReplayChecks

open KanderFormal UnifiedWorkflow MultiTakeoverModel CoreExamples WorkflowProgress

set_option maxRecDepth 16000
set_option maxHeartbeats 6000000

private def cfg := Prefix.config witnessUnifiedConfig
private def submitted := fromUnified submittedProject 100 (fun _ => 130)
private def notified := after submitted (.note firstInput)
private def retarget : SpecEdit where
  taskID := 1
  expected := 2
  generation := 1
  tokenGen := 1
  holderTask := 1
  scope := 12
  key := 202
  git := ⟨"task/1","release/v3"⟩
  decision := "approve target"
  digest := 210
  received := 210

private def branch := {retarget with
  expected := 3, key := 203, git := ⟨"task/repaired","release/v3"⟩
  decision := "", digest := 211, received := 211}

private def changed := after notified (.editSpec retarget)
private def latest := after changed (.editSpec branch)
private def original := MultiTakeoverProgress.reviewSlot 1 .deliver
private def targetRow := retarget.apply original
private def branchRow := branch.apply targetRow

theorem consecutive_edits :
    Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project latest) ∧
    ProdWellFormed cfg latest ∧
    ProdStep cfg submitted notified ∧ ProdStep cfg notified changed ∧ ProdStep cfg changed latest ∧
    (project latest).multiTakeover.members = [branchRow] ∧
    (readView latest).tasks.decisions = [(1,1)] := by
  have initial : ProdWellFormed cfg submitted :=
    fromUnified_wf (unified_safety_invariants published_submission.1 (Prefix.seed_inv _ _)).1 _ _
  have a : evalProdWrite cfg submitted (.core (.note firstInput)) = .accepted notified := rfl
  have b : evalProdWrite cfg notified (.core (.editSpec retarget)) = .accepted changed := rfl
  have c : evalProdWrite cfg changed (.core (.editSpec branch)) = .accepted latest := rfl
  obtain ⟨sa,ea⟩ := core_write_refines a
  obtain ⟨sb,eb⟩ := core_write_refines b
  obtain ⟨sc,ec⟩ := core_write_refines c
  have wf := (prod_step_refines_unified (prod_step_refines_unified initial sa).1 sb).1
  exact ⟨published_submission.1.append (.cons ea (.cons eb (.cons ec (.nil _)))),
    (prod_step_refines_unified wf sc).1,sa,sb,sc,rfl,rfl⟩

theorem late_retry_preserves_latest :
    Path (UnifiedStep cfg) (Prefix.seed witnessUnifiedConfig true) (project latest) ∧
    evalSpec cfg notified retarget = (.accepted changed, some ⟨200,targetRow⟩) ∧
    targetRow.cardRev = 3 ∧ targetRow.specDigest = some (retarget.committedDigest original) ∧
    retarget.committedDigest original ≠ retarget.received ∧
    evalSpec cfg latest retarget = (.accepted latest, some ⟨200,targetRow⟩) ∧
    evalSpec cfg latest branch = (.accepted latest, some ⟨200,branchRow⟩) ∧
    evalNote cfg latest firstInput = (.accepted latest, some (responseOf firstInput.receipt)) ∧
    execRead .getTaskDocument latest {taskID := 1,path := "spec.md"} =
      .getTaskDocument (.found ⟨1,"spec.md",4,.editedSpec 211 "task/repaired" "release/v3"⟩) ∧
    ProdRefused cfg latest (.core (.editSpec {retarget with key := 204})) .invalidTransition latest ∧
    ProdRefused cfg latest (.core (.editSpec {retarget with decision := "changed"}))
      .idempotencyMismatch latest :=
  ⟨consecutive_edits.1,rfl,rfl,rfl,by decide,rfl,rfl,rfl,rfl,rfl,rfl⟩

private def windowsText : BoardText := ⟨["TASK_BRANCH: task/repaired","SIZE: small",""],true,none⟩
private def crossPlatform := {branch with
  expected := 2, git := ⟨"task/repaired","v2"⟩, body := some windowsText
  digest := windowsText.original, received := windowsText.original}
private def normalized := after submitted (.editSpec crossPlatform)
private def normalizedRow := crossPlatform.apply original

theorem normalized_document :
    ProdStep cfg submitted normalized ∧
    normalizedRow.card.dec = 0 ∧
    crossPlatform.committedDigest original = bodyID windowsText.lines false ∧
    crossPlatform.committedDigest original ≠ crossPlatform.received ∧
    crossPlatform.committedDigest {original with crlf := true} = crossPlatform.received ∧
    execRead .getTaskDocument normalized {taskID := 1, path := "spec.md"} =
      .getTaskDocument (.found ⟨1,"spec.md",3,.editedSpec (bodyID windowsText.lines false) "task/repaired" "v2"⟩) ∧
    evalSpec cfg normalized crossPlatform = (.accepted normalized,some ⟨200,normalizedRow⟩) ∧
    ProdRefused cfg submitted (.core (.editSpec {crossPlatform with received := 211, digest := 211}))
      .invalidTransition submitted := by
  have ok : evalProdWrite cfg submitted (.core (.editSpec crossPlatform)) = .accepted normalized := rfl
  exact ⟨(core_write_refines ok).1,rfl,rfl,by decide,rfl,rfl,rfl,rfl⟩

private def sizedLines := ["TASK_BRANCH: task/repaired","SIZE: large",""]
private def sizedBody := {windowsText with derived := some sizedLines}
private def sizeEdit := {crossPlatform with body := some sizedBody}
private def sized := after submitted (.editSpec sizeEdit)

theorem derived_size_readback :
    ProdStep cfg submitted sized ∧
    execRead .getTaskDocument sized {taskID := 1, path := "spec.md"} =
      .getTaskDocument (.found ⟨1,"spec.md",3,.editedSpec (bodyID sizedLines false) "task/repaired" "v2"⟩) ∧
    evalSpec cfg sized crossPlatform = (.accepted sized,some ⟨200,sizeEdit.apply original⟩) := by
  have ok : evalProdWrite cfg submitted (.core (.editSpec sizeEdit)) = .accepted sized := rfl
  exact ⟨(core_write_refines ok).1,rfl,rfl⟩

def audited : List Lean.Name := [``normalized_document, ``derived_size_readback, ``consecutive_edits, ``late_retry_preserves_latest]

end KanderFormal.Proofs.UnifiedWorkflowRefinement.EditReplayChecks
