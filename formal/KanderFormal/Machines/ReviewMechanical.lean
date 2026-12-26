import KanderFormal.Semantics

/-! Admissibility of a mechanical exemption. The host supplies comparisons on
opaque Git identities and strings. Each accepted key is consumed exactly once. -/
namespace KanderFormal.Machines.ReviewMechanical
open KanderFormal

private def requireAll (name : String) (names : List String) : EventDecl :=
  { name, args := names.map fun n => ⟨n, .scalar .bool⟩
    guard := names.foldr (fun n g => .and (.arg n) g) (.boolLit true)
    assigns := [] }

def reviewMechanicalMachine : Machine where
  name := "reviewmechanical"
  enums := []
  params := []
  fields := []
  events := [
    requireAll "insertKey" ["unused"],
    requireAll "attribute" ["present", "sameAuthor", "namedAuthor", "sameFinding", "sameCategory"],
    requireAll "justify" ["reportedCategory", "reportHash", "fixCommit", "basis", "facts"],
    requireAll "scope" ["digestLength", "hex", "nonempty", "sorted", "unique"],
    requireAll "path" ["named", "relative", "clean", "safeBytes"],
    requireAll "finish" ["exhausted"],
    requireAll "bindEvidence" ["sameCount", "sameClaims"]]
  queries := []

end KanderFormal.Machines.ReviewMechanical
