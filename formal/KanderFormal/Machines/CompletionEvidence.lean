import KanderFormal.Semantics

namespace KanderFormal.Machines.CompletionEvidence

open KanderFormal

private def a := Expr.arg
private def guardEvent (name : String) (args : List String) (guard : Expr) : EventDecl :=
  { name, args := args.map fun n => ⟨n, .scalar .bool⟩, guard, assigns := [] }

private def eqArg (arg ty value : String) : Expr := .cmp .eq (a arg) (.enumLit ty value)
private def targetIs := eqArg "target" "moveTarget"
private def resultIs := eqArg "result" "moveResult"
private def targetArg : ArgDecl := ⟨"target", .scalar (.enum "moveTarget")⟩
private def resultArg : ArgDecl := ⟨"result", .scalar (.enum "moveResult")⟩
private def flag (name : String) : ArgDecl := ⟨name, .scalar .bool⟩
private def terminating : Expr := .or (targetIs "archived") (targetIs "trash")
private def withdrawal : Expr := .or (resultIs "cancelled") (.or (resultIs "duplicate") (resultIs "wontfix"))
private def doneResult : Expr := .and (targetIs "done") (resultIs "completed")
private def trashResult : Expr := .and (targetIs "trash") (resultIs "trashed")

private def explicitResult : EventDecl where
  name := "explicitResult"
  args := [targetArg, resultArg, flag "fromDone"]
  guard := .or doneResult (.or trashResult
    (.and (targetIs "archived") (.ite (a "fromDone") (resultIs "completed") withdrawal)))
  assigns := []

def completionEvidenceMachine : Machine where
  name := "completionevidence"
  enums := [⟨"moveTarget", ["other", "working", "done", "archived", "trash"]⟩,
    ⟨"moveResult", ["other", "completed", "trashed", "cancelled", "duplicate", "wontfix"]⟩,
    ⟨"settlement", ["active", "done", "ended"]⟩, ⟨"category", ["omit", "unverifiable", "waived", "deferred", "outOfScope"]⟩]
  params := []
  fields := [⟨"settlement", .scalar (.enum "settlement"), enumV 0⟩, ⟨"category", .scalar (.enum "category"), enumV 0⟩]
  events := [
    ⟨"moveOwner", [targetArg, flag "owner"], .or (.not (a "owner")) (targetIs "working"), []⟩,
    explicitResult,
    ⟨"storedTerminalResult", [targetArg, resultArg], .or doneResult (.or trashResult
      (.and (targetIs "archived") (.or (resultIs "completed") withdrawal))), []⟩,
    ⟨"terminationRecord", [targetArg], terminating, []⟩,
    guardEvent "terminationDecision" ["reason", "decision"] (.and (a "reason") (a "decision")),
    ⟨"archiveStanding", [targetArg, resultArg, flag "fromDone"],
      .not (.and (targetIs "archived") (.and (.not (a "fromDone")) (resultIs "completed"))), []⟩,
    ⟨"needsDuplicateTarget", [resultArg], resultIs "duplicate", []⟩,
    ⟨"ordinaryMoveOptions", [targetArg, flag "fromReview", flag "owner", flag "reason",
        flag "duplicate", flag "decision"],
      .and (.not (.or (a "reason") (a "duplicate")))
        (.or (.not (a "decision")) (.and (a "fromReview") (.and (targetIs "working") (a "owner")))), []⟩,
    guardEvent "receiptMember" ["task", "generation", "commit"]
      (.and (a "task") (.and (a "generation") (a "commit"))),
    guardEvent "nonGitBatch" ["baseNA", "targetNA", "requirements", "required"]
      (.and (a "baseNA") (.and (a "targetNA") (.and (a "requirements") (.not (a "required"))))),
    guardEvent "noDeliveryBatch" ["commit", "same", "requirements", "required"]
      (.and (a "commit") (.and (a "same") (.and (a "requirements") (.not (a "required"))))),
    guardEvent "nonemptySpan" ["nonempty"]
      (a "nonempty"),
    guardEvent "noDeliverySpan" ["noDelivery", "sameBase"]
      (.and (a "noDelivery") (a "sameBase")),
    guardEvent "residualApplies" ["startValid", "activationValid", "before"]
      (.and (a "startValid") (.and (a "activationValid") (.not (a "before")))),
    guardEvent "sameResidual" ["review", "run", "finding"]
      (.and (a "review") (.and (a "run") (a "finding"))),
    guardEvent "knownGroup" ["readable", "members"]
      (.and (a "readable") (a "members")),
    guardEvent "epochRecord" ["decoded", "authorization", "input"]
      (.and (a "decoded") (.and (a "authorization") (a "input"))),
    guardEvent "pruneTerminal" ["archive", "trash"]
      (.or (a "archive") (a "trash")),
    guardEvent "settledGroup" ["readable", "nonempty", "allEnded"]
      (.and (a "readable") (.and (a "nonempty") (a "allEnded"))),
    guardEvent "settledCard" ["archive", "readable", "grouped", "settled"]
      (.and (a "archive") (.and (a "readable") (.or (.not (a "grouped")) (a "settled")))),
    guardEvent "allOwners" ["nonempty", "settled"]
      (.and (a "nonempty") (a "settled")),
    guardEvent "pruneCandidate" ["held", "owners", "parent", "parentCandidate"]
      (.and (.not (a "held")) (.and (a "owners") (.or (.not (a "parent")) (a "parentCandidate")))),
    guardEvent "authorityRound" ["wrap", "epoch", "round", "room", "next"]
      (.and (a "wrap") (.and (a "epoch") (.and (a "round") (.and (a "room") (a "next"))))),
    guardEvent "authorityStamp" ["author", "reason", "issued", "confirmBy"]
      (.and (a "author") (.and (a "reason") (.and (a "issued") (a "confirmBy")))),
    guardEvent "checkpointEligible" ["owners", "members"]
      (.and (a "owners") (a "members")),
    guardEvent "residualRecord" ["found", "recorded"]
      (.and (a "found") (a "recorded")),
    guardEvent "realDelivery" ["found", "baseline"]
      (.and (a "found") (.not (a "baseline"))),
    guardEvent "witnessSubject" ["dated", "schema", "dispatch", "task", "epoch"]
      (.and (a "dated") (.and (a "schema") (.and (a "dispatch") (.and (a "task") (a "epoch"))))),
    guardEvent "witnessSource" ["same", "completed", "reconciled"]
      (.and (a "same") (.or (a "completed") (a "reconciled"))),
    guardEvent "orphanRecovery" ["pointed", "settled"]
      (.and (.not (a "pointed")) (a "settled")),
    guardEvent "needsWitness" ["wrap", "completed"]
      (.and (a "wrap") (a "completed")),
    guardEvent "witnessInput" ["grouped", "bound"]
      (.and (a "grouped") (a "bound")),
    guardEvent "publicationSubject" ["task", "commit", "generation", "repository", "ref"]
      (.and (a "task") (.and (a "commit") (.and (a "generation") (.and (a "repository") (a "ref"))))),
    guardEvent "publicationOriginal" ["validPurpose", "deliveryRequired", "baseline", "repository"]
      (.and (a "validPurpose") (.and (.or (.not (a "deliveryRequired")) (.not (a "baseline"))) (a "repository"))),
    guardEvent "publicationInput" ["purpose", "execution", "revision", "dated"]
      (.and (a "purpose") (.and (a "execution") (.and (a "revision") (a "dated")))),
    guardEvent "targetPair" ["base", "target", "exempt"]
      (.or (.and (a "base") (a "target")) (a "exempt")),
    guardEvent "reverseDependency" ["batchMembership", "planMembership"]
      (.or (a "batchMembership") (a "planMembership")),
    guardEvent "retainDependency" ["ownerKept", "candidate"]
      (.and (a "ownerKept") (a "candidate")),
    { guardEvent "evidenceMember" ["done", "archive", "trash"] (.boolLit true) with
      assigns := [("settlement", (.ite (a "done") (.enumLit "settlement" "done")
          (.ite (.or (a "archive") (a "trash")) (.enumLit "settlement" "ended")
          (.enumLit "settlement" "active"))))] },
    { guardEvent "residualDisposition" ["unverifiable", "waived", "deferred", "rejected", "scope"] (.boolLit true) with
      assigns := [("category", (.ite (a "unverifiable") (.enumLit "category" "unverifiable")
          (.ite (a "waived") (.enumLit "category" "waived")
          (.ite (a "deferred") (.enumLit "category" "deferred")
          (.ite (.and (a "rejected") (a "scope")) (.enumLit "category" "outOfScope")
          (.enumLit "category" "omit"))))))] }]
  queries := []

end KanderFormal.Machines.CompletionEvidence
