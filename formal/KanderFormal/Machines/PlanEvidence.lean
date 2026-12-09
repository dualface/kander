import KanderFormal.Semantics

/-! Facts binding persisted plan membership, cycle conclusions, open obligations, and batch targets to the review and integration gates. -/
namespace KanderFormal.Machines.PlanEvidence

open KanderFormal

private def a := Expr.arg
private def guardEvent (name : String) (args : List String) (guard : Expr) : EventDecl :=
  { name, args := args.map fun n => ⟨n, .scalar .bool⟩, guard, assigns := [] }

def revisionWrite : EventDecl where
  name := "revisionWrite"
  args := [⟨"high", .scalar (.nat "maxWord")⟩, ⟨"low", .scalar (.nat "maxWord")⟩]
  guard := .or (.cmp .lt (.arg "high") (.param "maxWord")) (.cmp .lt (.arg "low") (.param "maxWord"))
  assigns := []

def planEvidenceMachine : Machine where
  name := "planevidence"
  enums := []
  params := ["maxWord"]
  fields := []
  events := [revisionWrite,
    guardEvent "needsCurrentCycle" ["completion", "historical"]
      (.and (a "completion") (.not (a "historical"))),
    guardEvent "needsSeal" ["sealed", "historical"]
      (.and (.not (a "sealed")) (.not (a "historical"))),
    guardEvent "memberOpen" ["done", "archived"]
      (.and (.not (a "done")) (.not (a "archived"))),
    guardEvent "ignorePeerBatch" ["historical", "listed"]
      (.and (a "historical") (.not (a "listed"))),
    guardEvent "rejectPending" ["completion", "historical"]
      (.or (a "completion") (a "historical")),
    guardEvent "brokenChain" ["first", "samePrevious", "hasTarget", "sameBase"]
      (.and (.not (a "first")) (.or (.not (a "samePrevious")) (.and (a "hasTarget") (.not (a "sameBase"))))),
    guardEvent "closedPredecessor" ["first", "hasTarget"]
      (.or (a "first") (a "hasTarget")),
    guardEvent "closureBinding" ["schema", "plan", "batch", "target", "head", "cwd"]
      (.and (a "schema") (.and (a "plan") (.and (a "batch") (.and (a "target") (.and (a "head") (a "cwd")))))),
    guardEvent "unplannedRun" ["enforce", "member", "planned", "resolved"]
      (.and (a "enforce") (.and (a "member") (.and (.not (a "planned")) (.not (a "resolved"))))),
    guardEvent "terminal" ["done", "archived", "trash"]
      (.or (a "done") (.or (a "archived") (a "trash"))),
    guardEvent "uncovered" ["listed", "terminal", "excluded"]
      (.and (.not (a "listed")) (.and (.not (a "terminal")) (.not (a "excluded")))),
    guardEvent "inspectForeignPlan" ["own", "seen"]
      (.and (.not (a "own")) (.not (a "seen"))),
    guardEvent "activeCandidate" ["found", "terminal"]
      (.and (a "found") (.not (a "terminal"))),
    guardEvent "takesBatches" ["working", "review"]
      (.or (a "working") (a "review")),
    guardEvent "freeMember" ["listed", "pointed", "excluded"]
      (.and (.not (a "listed")) (.and (.not (a "pointed")) (.not (a "excluded")))),
    guardEvent "sameGroup" ["grouped", "matches"]
      (.and (a "grouped") (a "matches")),
    guardEvent "takesObligations" ["excluded", "working", "review"]
      (.and (.not (a "excluded")) (.or (a "working") (a "review"))),
    guardEvent "recoveryRecord" ["schema", "task", "planned", "roles"]
      (.and (a "schema") (.and (a "task") (.or (.not (a "planned")) (a "roles")))),
    guardEvent "cycleConclusion" ["named", "found", "bound", "matches"]
      (.and (a "named") (.and (a "found") (.and (a "bound") (a "matches")))),
    guardEvent "voidBatch" ["nonempty", "allExcluded"]
      (.and (a "nonempty") (a "allExcluded")),
    guardEvent "withdrawal" ["excluded", "recorded", "confirmed", "unverifiable"]
      (.and (a "excluded") (.or (.not (a "recorded")) (.or (a "confirmed") (a "unverifiable")))),
    guardEvent "amendment" ["rebind", "sync", "retarget", "drop", "release"]
      (.or (a "rebind") (.or (a "sync") (.or (a "retarget") (.or (a "drop") (a "release"))))),
    guardEvent "batchOnly" ["batch", "seal"]
      (.and (a "batch") (.not (a "seal"))),
    guardEvent "batchRecord" ["found", "samePlan", "sameBatch"]
      (.and (a "found") (.and (a "samePlan") (a "sameBatch"))),
    guardEvent "appendBinding" ["validID", "targets", "predecessor"]
      (.and (a "validID") (.and (a "targets") (a "predecessor"))),
    guardEvent "retargetCAS" ["previousBase", "previousTarget", "planBase", "planTarget"]
      (.and (a "previousBase") (.and (a "previousTarget") (.and (a "planBase") (a "planTarget")))),
    guardEvent "planPredecessor" ["first", "empty", "samePrevious"]
      (.ite (a "first") (a "empty") (a "samePrevious")),
    guardEvent "advanceTarget" ["previous", "unchanged", "valid", "reason"]
      (.and (a "previous") (.and (.not (a "unchanged")) (.and (a "valid") (a "reason")))),
    guardEvent "memberDelivery" ["validCommit", "member"] (.and (a "validCommit") (a "member")),
    guardEvent "foreignAttribution" ["validCommit", "reason"] (.and (a "validCommit") (a "reason")),
    guardEvent "advanceHistory" ["matchesTarget", "reason"] (.and (a "matchesTarget") (a "reason")),
    guardEvent "dispositionAuthor" ["submitted", "sameOwner"] (.or (a "submitted") (a "sameOwner")),
    guardEvent "previousPair" ["previous", "reviewed"] (.cmp .eq (a "previous") (a "reviewed")),
    guardEvent "previousRun" ["found", "batch", "role", "reviewer", "base", "commit"]
      (.and (a "found") (.and (a "batch") (.and (a "role") (.and (a "reviewer") (.and (a "base") (a "commit")))))),
    guardEvent "newFinding" ["previouslyReported"] (.not (a "previouslyReported")),
    guardEvent "lineageIdentity" ["sameRun", "alreadyUsed"]
      (.and (a "sameRun") (.not (a "alreadyUsed"))),
    guardEvent "newBatch" ["validID", "duplicate", "targets"]
      (.and (a "validID") (.and (.not (a "duplicate")) (a "targets"))),
    guardEvent "voidPredecessor" ["found", "samePlan", "sameBase"]
      (.and (a "found") (.and (a "samePlan") (a "sameBase"))),
    guardEvent "closedBinding" ["found", "sameBatch", "samePlan", "sameBase"]
      (.and (a "found") (.and (a "sameBatch") (.and (a "samePlan") (a "sameBase")))),
    guardEvent "planRecord" ["schema", "identity", "batches"]
      (.and (a "schema") (.and (a "identity") (a "batches"))),
    guardEvent "activeBatch" ["members", "voided"]
      (.and (a "members") (.not (a "voided"))),
    guardEvent "copyMember" ["excluded", "archived"]
      (.and (.not (a "excluded")) (.not (a "archived"))),
    guardEvent "retargetChange" ["sameBase", "sameTarget"]
      (.or (.not (a "sameBase")) (.not (a "sameTarget"))),
    guardEvent "batchCopy" ["base", "members", "requirements", "predecessor", "language"]
      (.and (a "base") (.and (a "members") (.and (a "requirements") (.and (a "predecessor") (a "language"))))),
    guardEvent "trackedCycle" ["found", "matches"]
      (.and (a "found") (a "matches")),
    guardEvent "coveredAtCreation" ["sealed", "covered"]
      (.or (.not (a "sealed")) (a "covered"))]
  queries := []

end KanderFormal.Machines.PlanEvidence
