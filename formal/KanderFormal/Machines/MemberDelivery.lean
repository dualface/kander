import KanderFormal.Semantics

/-! Review entry and integration guards evaluated against one transaction's evidence.
The client projects the same member and publication facts before requesting a lease. -/
namespace KanderFormal.Machines.MemberDelivery

open KanderFormal

private def a := Expr.arg
private def allOf (xs : List Expr) := xs.foldr Expr.and (.boolLit true)
private def guardEvent (name : String) (args : List String) (guard : Expr) : EventDecl :=
  { name, args := args.map fun n => ⟨n, .scalar .bool⟩, guard, assigns := [] }
private def gate (name : String) := Expr.enumLit "gate" name

def reviewEntry : EventDecl :=
  { guardEvent "reviewEntry" ["plan", "tracked", "excluded", "completion", "done", "archived"] (.boolLit true) with
    assigns := [("gate", .ite (.and (.not (a "plan")) (a "tracked")) (gate "missingTracked")
      (.ite (a "excluded") (gate "withdrawn")
        (.ite (a "plan") (gate "planned")
          (.ite (a "completion") (gate "missingRequired")
            (.ite (.or (a "done") (a "archived")) (gate "legacy") (gate "needsPlan"))))))] }

/-- A completed archive keeps its history only with the producer's completion metadata. -/
def historical := guardEvent "historical" ["done", "archived", "completed", "finished"]
  (.or (a "done") (allOf [a "archived", a "completed", a "finished"]))

private def contribution (selected deliver remaining grouped historic : Expr) :=
  Expr.or selected (allOf [deliver, remaining, .not (.and grouped historic)])

private def action (n : String) := Expr.enumLit "action" n
def memberAction : EventDecl :=
  { name := "memberAction"
    args := [⟨"purpose", .scalar (.enum "purpose")⟩] ++
      ["named", "excluded", "closed", "sameTarget", "grouped", "historical"].map fun n => ⟨n, .scalar .bool⟩
    guard := .boolLit true
    assigns := [("action",
      let deliver := Expr.cmp .eq (a "purpose") (.enumLit "purpose" "deliver")
      let wanted := contribution (.boolLit false) deliver (.not (a "excluded")) (a "grouped") (a "historical")
      .ite (.cmp .eq (a "purpose") (.enumLit "purpose" "init"))
        (.ite (a "named") (action "unexpectedInit") (action "skip"))
        (.ite (.and deliver (a "excluded")) (.ite (a "named") (action "unexpectedExcluded") (action "skip"))
          (.ite (.and deliver (.not (.and (a "closed") (a "sameTarget")))) (action "wrongTarget")
            (.ite (a "named") (action "checkPublication") (.ite wanted (action "missingDelivery") (action "skip"))))))] }

def memberDeliveryMachine : Machine where
  name := "memberdelivery"
  enums := [⟨"gate", ["planned", "missingTracked", "withdrawn", "missingRequired", "legacy", "needsPlan"]⟩,
    ⟨"purpose", ["init", "assemble", "deliver"]⟩,
    ⟨"action", ["skip", "unexpectedInit", "unexpectedExcluded", "wrongTarget", "missingDelivery", "checkPublication"]⟩]
  params := []
  fields := [⟨"gate", .scalar (.enum "gate"), enumV 0⟩, ⟨"action", .scalar (.enum "action"), enumV 0⟩]
  events := [
    reviewEntry, historical, memberAction,
    guardEvent "optionSubject" ["grouped", "validGroup", "hasTask", "canonicalTask", "deliver"]
      (.ite (a "grouped") (.and (a "validGroup") (.not (a "hasTask"))) (.and (a "canonicalTask") (a "deliver"))),
    guardEvent "optionContributors" ["assemble", "hasContributors"] (.cmp .eq (a "assemble") (a "hasContributors")),
    guardEvent "optionVia" ["via", "validVia", "deliver"] (.or (.not (a "via")) (.and (a "validVia") (a "deliver"))),
    guardEvent "credential" ["found", "lost", "grouped", "groupCredential", "cardCredential"]
      (allOf [a "found", .not (a "lost"), .ite (a "grouped") (a "groupCredential") (a "cardCredential")]),
    guardEvent "selection" ["member", "duplicate"] (.and (a "member") (.not (a "duplicate"))),
    guardEvent "topology" ["grouped", "single"] (.or (a "grouped") (a "single")),
    guardEvent "clientDeliveries" ["deliver", "grouped", "hasContributor"]
      (.or (.not (.and (a "deliver") (a "grouped"))) (a "hasContributor")),
    guardEvent "archiveDecision" ["reason", "sameReason", "reference", "sameReference"]
      (allOf [a "reason", a "sameReason", a "reference", a "sameReference"]),
    guardEvent "storedWithdrawal" ["operation", "named", "namedPlan", "noPlan"]
      (.and (a "operation") (.ite (a "named") (a "namedPlan") (a "noPlan"))),
    guardEvent "retiredMarker" ["retired", "matchingCycle", "archived", "planAbsent"]
      (allOf [a "retired", a "matchingCycle", a "archived", a "planAbsent"]),
    guardEvent "archiveJournal" ["committed", "schema", "identity", "ownsReview"]
      (allOf [a "committed", a "schema", a "identity", a "ownsReview"]),
    guardEvent "archivePlanHistory" ["hasReceipt", "uniqueValidPlan", "created", "complete"]
      (.ite (a "hasReceipt") (a "uniqueValidPlan") (.and (a "created") (a "complete"))),
    guardEvent "retiredInstance" ["found", "valid", "member", "cycleEntry"]
      (.or (.not (a "found")) (allOf [a "valid", .not (a "member"), .not (a "cycleEntry")])),
    guardEvent "legacyWithdrawal" ["present", "receipt", "sameOriginal"]
      (.or (.not (a "present")) (.and (a "receipt") (a "sameOriginal"))),
    guardEvent "retiredPointer" ["retired", "matches", "missing"]
      (allOf [a "retired", a "matches", a "missing"]),
    guardEvent "archiveVersion" ["operation", "revision"] (.and (a "operation") (a "revision")),
    guardEvent "archiveOriginal" ["image", "schema", "task", "write", "source"]
      (allOf [a "image", a "schema", a "task", a "write", a "source"]),
    guardEvent "retainWithdrawal" ["grouped", "archived"] (.and (a "grouped") (a "archived")),
    guardEvent "withdrawalPlan" ["same", "absent", "retired"]
      (.or (a "same") (.and (a "absent") (a "retired"))),
    guardEvent "exclusionBinding" ["producerMove", "sameState", "sameResult", "sameCycle", "sameGroup", "samePlan", "planned", "grouped"]
      (allOf [a "producerMove", a "sameState", a "sameResult", a "sameCycle", a "sameGroup", a "samePlan", .or (a "planned") (a "grouped")]),
    guardEvent "contributes" ["selected", "deliver", "remaining", "grouped", "historical"]
      (contribution (a "selected") (a "deliver") (a "remaining") (a "grouped") (a "historical")),
    guardEvent "contributorStanding" ["inReview", "standing"] (.and (a "inReview") (a "standing")),
    guardEvent "publication" ["found", "baseline", "sameCommit", "sameGeneration", "sameExecution"]
      (allOf [a "found", .not (a "baseline"), a "sameCommit", a "sameGeneration", a "sameExecution"]),
    guardEvent "versionBound" ["exact", "deliver", "named"] (.or (a "exact") (.or (a "deliver") (a "named"))),
    guardEvent "sufficientDeliveries" ["initialize", "hasContributor"] (.or (a "initialize") (a "hasContributor")),
    guardEvent "containmentFields" ["deliver", "explicitKind", "hasVia", "autoMerge", "hasSource", "replay", "via"]
      (.and (.or (a "deliver") (.not (List.foldr Expr.or (.boolLit false)
        [a "explicitKind", a "hasVia", a "autoMerge", a "hasSource", a "replay"])))
        (.or (a "via") (.not (.or (a "autoMerge") (a "hasSource"))))),
    guardEvent "directFields" ["containedKind", "contained", "hasVia", "replay"]
      (allOf [.cmp .eq (a "containedKind") (a "contained"), .not (a "hasVia"), .not (a "replay")]),
    guardEvent "viaFields" ["validCommit", "contained", "atTarget", "replay", "autoMerge"]
      (allOf [a "validCommit", .cmp .eq (a "contained") (a "atTarget"), .not (a "replay"),
        .not (.and (a "autoMerge") (a "contained"))]),
    guardEvent "viaSource" ["present", "validCommit", "sameVia", "autoMerge", "contained"]
      (.or (.not (a "present")) (allOf [a "validCommit", .not (a "sameVia"), .or (a "autoMerge") (a "contained")])),
    guardEvent "replayFields" ["present", "contained", "hasVia", "sameTarget", "reviewBase", "reviewTarget", "replayBase", "replayTarget"]
      (allOf [a "present", a "contained", .not (a "hasVia"), a "sameTarget", a "reviewBase", a "reviewTarget",
        a "replayBase", a "replayTarget"]),
    guardEvent "targetScope" ["deliver", "grouped", "groupTarget", "ownBranch"]
      (.ite (a "deliver") (.not (a "groupTarget")) (.and (a "grouped") (a "ownBranch"))),
    guardEvent "baseBinding" ["initialize", "expected", "baseMatchesExpected", "anchor", "expectedMatchesAnchor"]
      (.ite (a "initialize") (.and (a "anchor") (.or (.not (a "expected")) (a "expectedMatchesAnchor")))
        (.and (a "expected") (a "baseMatchesExpected"))),
    guardEvent "sameVersion" ["bound", "revision", "generation"]
      (.or (.not (a "bound")) (.and (a "revision") (a "generation"))),
    guardEvent "receiptMember" ["integrated", "deliver", "named"]
      (allOf [a "integrated", a "deliver", a "named"]),
    guardEvent "reviewEdge" ["explicitKind", "reviewed", "differentFinal", "final"]
      (.or (.not (a "explicitKind")) (.and (a "reviewed") (.not (.and (a "differentFinal") (a "final"))))),
    guardEvent "finalEdge" ["explicitKind", "reviewed", "differentFinal", "final"]
      (allOf [a "explicitKind", .not (a "reviewed"), a "differentFinal", a "final"])]
  queries := [⟨"entryGate", .base (.enum "gate"), .field "gate"⟩]

end KanderFormal.Machines.MemberDelivery
