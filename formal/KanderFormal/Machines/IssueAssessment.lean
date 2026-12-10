import KanderFormal.Semantics

/-! Evidence and eligibility at the issue result provider boundary. The caller
reads complete documents, card headers and provider replies. These guards also
apply when a later inspection reconciles a reply lost after publication. -/
namespace KanderFormal.Machines.IssueAssessment
open KanderFormal

private def flag (name : String) : ArgDecl := ⟨name, .scalar .bool⟩
private def arg (name : String) := Expr.arg name
private def accepts (name : String) (fields : List String) (guard : Expr) : EventDecl :=
  ⟨name, fields.map flag, guard, []⟩
private def all (xs : List String) : Expr := xs.foldr (fun n rest => .and (arg n) rest) (.boolLit true)
private def required (name : String) (fields : List String) : EventDecl :=
  accepts name fields (all fields)
private def anyOf (xs : List String) : Expr := xs.foldr (fun n rest => .or (arg n) rest) (.boolLit false)

def machine : Machine where
  name := "issueassessment"
  enums := []
  params := []
  fields := []
  events := [
    accepts "complete" ["done", "archived", "completed"]
      (.or (arg "done") (.and (arg "archived") (arg "completed"))),
    accepts "withdrawn" ["trash", "archived", "completed"]
      (.or (arg "trash") (.and (arg "archived") (.not (arg "completed")))),
    accepts "criteria" ["nonempty", "sameCount"] (all ["nonempty", "sameCount"]),
    accepts "knownOutcome" ["met", "unmet", "unknown"] (anyOf ["met", "unmet", "unknown"]),
    accepts "resolution" ["full", "met"] (.or (.not (arg "full")) (arg "met")),
    accepts "citation" ["full", "nonblank", "inCompletion"]
      (.or (.not (arg "full")) (all ["nonblank", "inCompletion"])),
    accepts "verification" ["nonblank", "inDocument", "passed", "failed", "notRun", "na"]
      (.and (all ["nonblank", "inDocument"]) (anyOf ["passed", "failed", "notRun", "na"])),
    accepts "uniqueCommand" ["duplicate"] (.not (arg "duplicate")),
    accepts "publishedEvidence" ["published", "equivalent", "sameEvidence"]
      (.and (anyOf ["published", "equivalent"]) (arg "sameEvidence")),
    required "closeAfterAppend" ["consent", "uncertain"],
    required "currentObservation" ["matches"],
    accepts "decisionFields" ["yes", "no", "reference"] (.and (anyOf ["yes", "no"]) (arg "reference")),
    accepts "remote" ["sameSource", "issueId", "actorId", "revision", "stateVersion", "isOpen", "isClosed"]
      (.and (all ["sameSource", "issueId", "actorId", "revision", "stateVersion"]) (anyOf ["isOpen", "isClosed"])),
    required "store" ["schema", "source", "anchor", "records", "validId"],
    accepts "taskKey" ["legacy", "multiple", "firstAnchor"]
      (.or (arg "legacy") (all ["multiple", "firstAnchor"])),
    required "record" ["sameVersion", "taskKey", "calculatedVersion"],
    required "sound" ["positiveActor", "knownOutcomes", "version"],
    accepts "report" ["large", "found", "nonblank"] (.or (.not (arg "large")) (all ["found", "nonblank"])),
    required "currentWork" ["digest", "members"],
    required "workAdmission" ["found", "anchorMatch", "ready"],
    required "serviceWork" ["hasCards", "anchorMatch", "hasDigest"],
    required "saveReceipt" ["schema", "sameInput"],
    accepts "launchResume" ["fresh", "prepared", "sessionReady"] (anyOf ["fresh", "prepared", "sessionReady"]),
    required "launchReplay" ["complete", "validOutcome"],
    accepts "storedDecision" ["stateVersion", "yes", "no", "reference"]
      (.and (all ["stateVersion", "reference"]) (anyOf ["yes", "no"])),
    accepts "siblingInclusion" ["knownSource", "anchorMatch", "alreadyIncluded"]
      (.and (all ["knownSource", "anchorMatch"]) (.not (arg "alreadyIncluded"))),
    required "resultBody" ["nonblank", "withinLimit", "validUtf8", "sanitized", "redacted", "noPrivateText"],
    accepts "freshConsent" ["yes", "reusedPrior"] (.or (.not (arg "yes")) (.not (arg "reusedPrior"))),
    accepts "comment" ["positiveId", "sameAuthor", "sameBody"] (all ["positiveId", "sameAuthor", "sameBody"])]
  queries := []

end KanderFormal.Machines.IssueAssessment
