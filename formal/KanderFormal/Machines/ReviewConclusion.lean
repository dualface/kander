import KanderFormal.Semantics

/-! Role conclusions, successful replacements and competing review chains. -/
namespace KanderFormal.Machines.ReviewConclusion
open KanderFormal

private def a := Expr.arg
private def gate (name : String) (facts : List String) (guard : Expr) : EventDecl :=
  ⟨name, facts.map (fun n => ⟨n, .scalar .bool⟩), guard, []⟩
private def all (facts : List String) : Expr := facts.foldr (fun n g => .and (a n) g) (.boolLit true)
private def required (name : String) (facts : List String) := gate name facts (all facts)

def machine : Machine where
  name := "reviewconclusion"
  enums := []
  params := []
  fields := []
  events := [
    required "roleCandidate" ["supplied", "found", "role", "success", "basis"],
    gate "tip" ["referenced"] (.not (a "referenced")),
    required "replacement" ["found", "onChain", "success"],
    required "twin" ["commit", "reviewer", "previous"],
    gate "supersede" ["twin", "retiredPrevious", "commit", "reviewer", "decision", "root", "previousDecision"]
      (.or (a "twin") (.or (all ["retiredPrevious", "commit", "reviewer"])
        (.and (a "decision") (.or (a "root") (a "previousDecision")))))]
  queries := []

end KanderFormal.Machines.ReviewConclusion
