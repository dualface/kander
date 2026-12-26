import KanderFormal.Semantics

/-! Role conclusions, successful replacements and competing review chains. -/
namespace KanderFormal.Machines.ReviewConclusion
open KanderFormal

private def a := Expr.arg
private def gate (name : String) (facts : List String) (guard : Expr) : EventDecl :=
  ⟨name, facts.map (fun n => ⟨n, .scalar .bool⟩), guard, []⟩
private def all (facts : List String) : Expr := facts.foldr (fun n g => .and (a n) g) (.boolLit true)
private def required (name : String) (facts : List String) := gate name facts (all facts)

private def recordAction (name : String) := Expr.enumLit "recordAction" name

/-- Closure consumes the latest author record of each assigned (finding, member).
Claim collection can retain an equal fix to diagnose its unsatisfied Git edge. -/
private def classifyRecord : EventDecl where
  name := "classifyRecord"
  args := [⟨"status", .scalar (.enum "status")⟩] ++
    ["equalFix", "keepEqual", "mustFix", "conclusion", "mechanical"].map (fun n => ⟨n, .scalar .bool⟩)
  guard := .boolLit true
  assigns := [("action", result)]
where
  status (s : String) := Expr.cmp .eq (a "status") (.enumLit "status" s)
  result := Expr.ite (.or (status "confirmed") (status "unverifiable")) (recordAction "unresolved") <|
    .ite (status "waived") (recordAction "waiver") <|
    .ite (.not (status "fixed")) (recordAction "ignore") <|
    .ite (.and (a "equalFix") (.not (a "keepEqual"))) (recordAction "equalFix") <|
    .ite (.not (a "mustFix")) (recordAction "ordinaryFix") <|
    .ite (.not (a "conclusion")) (recordAction "priorFix") <|
    .ite (a "mechanical") (recordAction "mechanicalFix") (recordAction "needsReview")

def machine : Machine where
  name := "reviewconclusion"
  enums := [⟨"status", ["other", "confirmed", "unverifiable", "waived", "fixed"]⟩,
    ⟨"recordAction", ["ignore", "unresolved", "waiver", "equalFix", "ordinaryFix", "priorFix",
      "mechanicalFix", "needsReview"]⟩]
  params := []
  fields := [⟨"action", .scalar (.enum "recordAction"), enumV 0⟩]
  events := [
    classifyRecord,
    required "closeRequest" ["batch", "revision", "view", "author"],
    gate "passTarget" ["equal", "mechanical"] (.or (a "equal") (a "mechanical")),
    required "roleCandidate" ["supplied", "found", "role", "success", "basis"],
    gate "tip" ["referenced"] (.not (a "referenced")),
    required "replacement" ["found", "onChain", "success"],
    required "twin" ["commit", "reviewer", "previous"],
    gate "supersede" ["twin", "retiredPrevious", "commit", "reviewer", "decision", "root", "previousDecision"]
      (.or (a "twin") (.or (all ["retiredPrevious", "commit", "reviewer"])
        (.and (a "decision") (.or (a "root") (a "previousDecision")))))]
  queries := []

end KanderFormal.Machines.ReviewConclusion
