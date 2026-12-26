import KanderFormal.Semantics

/-! Containment of a reviewed commit in the integration target. A missing Git
observation is a request to read it, distinct from a negative observation. -/
namespace KanderFormal.Machines.Containment

open KanderFormal

private def f := Expr.field
private def lit := Expr.enumLit
private def isVal (field enumName value : String) := Expr.cmp .eq (f field) (lit enumName value)
private def kind (value : String) := lit "kind" value
private def commit (value : String) := lit "commit" value
private def route (value : String) := lit "route" value

def effective := Expr.ite (isVal "declared" "kind" "legacy")
  (.ite (f "contained") (kind "contained") (kind "forward")) (f "declared")
private def isKind (value : String) := Expr.cmp .eq effective (kind value)

private def observed (field ask yes : String) (no : Expr) :=
  Expr.ite (isVal field "answer" "unknown") (route ask)
    (.ite (isVal field "answer" "yes") (route yes) no)

def selectRoute := Expr.ite (.not (f "deliver")) (route "legacy")
  (.ite (f "via") (route "carrier")
    (observed "direct" "checkDirect" "contained"
      (observed "forward" "checkForward" "forward"
        (observed "replayed" "checkReplay" "replay" (route "merge")))))

def carrierRoute := Expr.ite (isVal "direct" "answer" "unknown") (route "checkDirect")
  (.ite (isVal "direct" "answer" "no") (route "refuse")
    (observed "forward" "checkForward" "forward"
      (observed "kept" "checkKept" "contained" (route "merge"))))

private def enumField (n ty : String) : FieldDecl := ⟨n, .scalar (.enum ty), enumV 0⟩
private def boolField (n : String) : FieldDecl := ⟨n, .scalar .bool, boolV false⟩
private def fields := [enumField "declared" "kind", boolField "contained", boolField "via",
  boolField "hasReplay", boolField "hasSource", boolField "deliver", enumField "direct" "answer",
  enumField "forward" "answer", enumField "replayed" "answer", enumField "kept" "answer"]

/-- The events set individual facts for differential replay. The production
shell can project the same facts together from its immutable request. -/
private def observe (d : FieldDecl) : EventDecl :=
  ⟨"set" ++ d.name.capitalize, [⟨"value", d.ty⟩], .boolLit true, [(d.name, .arg "value")]⟩

def containmentMachine : Machine where
  name := "containment"
  enums := [
    ⟨"kind", ["legacy", "forward", "contained", "via", "replayed", "invalid"]⟩,
    ⟨"commit", ["reviewed", "via", "target", "replay"]⟩,
    ⟨"answer", ["unknown", "no", "yes"]⟩,
    ⟨"route", ["legacy", "carrier", "checkDirect", "contained", "checkForward", "forward",
      "checkReplay", "replay", "merge", "checkKept", "refuse"]⟩,
    ⟨"edge", ["baseReviewed", "reviewedTarget", "targetVia", "reviewedVia", "sourceVia", "replayTarget"]⟩]
  params := []
  fields := fields
  events := fields.map observe
  queries := [
    ⟨"effectiveKind", .base (.enum "kind"), effective⟩,
    ⟨"finalCommit", .base (.enum "commit"), .ite (isKind "forward") (commit "reviewed")
      (.ite (isKind "via") (commit "via") (commit "target"))⟩,
    ⟨"pushCommit", .base (.enum "commit"), .ite (f "via") (commit "via") (commit "reviewed")⟩,
    ⟨"confirmAncestor", .base (.enum "commit"), .ite (.and (isKind "replayed") (f "hasReplay"))
      (commit "replay") (commit "reviewed")⟩,
    ⟨"edges", .set "edge", .setOf "edge"
      (let edge := fun n => Expr.cmp .eq (.bvar 0) (lit "edge" n)
       .ite (isKind "contained") (edge "reviewedTarget")
        (.ite (isKind "via") (.or (edge "targetVia") (.or (edge "reviewedVia") (.and (f "hasSource") (edge "sourceVia"))))
          (.ite (isKind "replayed") (.and (f "hasReplay") (edge "replayTarget")) (edge "baseReviewed"))))⟩,
    ⟨"selectRoute", .base (.enum "route"), selectRoute⟩,
    ⟨"carrierRoute", .base (.enum "route"), carrierRoute⟩]

end KanderFormal.Machines.Containment
