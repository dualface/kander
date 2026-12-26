import KanderFormal.Semantics

/-! Decisions for v1 board import record layout validation, direct-copy vs merge
mode selection, card/record classification, direct conflict propagation,
shared-evidence transitive closure, conflict admission, and copy filtering.

This is a stateless decision-table machine (`params := []`) called per card,
record, or closure edge by `internal/server/import_merge.go` and
`internal/server/import_stage.go`, preserving linear merge complexity on large
boards while routing every pure merge decision through the generated kernel. -/
namespace KanderFormal.Machines.BoardImport

open KanderFormal

private def a := Expr.arg
private def flag (name : String) : ArgDecl := ⟨name, .scalar .bool⟩
private def layoutLit (v : String) : Expr := .enumLit "layoutDecision" v
private def modeLit (v : String) : Expr := .enumLit "importMode" v
private def cardActLit (v : String) : Expr := .enumLit "cardAction" v
private def recActLit (v : String) : Expr := .enumLit "recordAction" v

private def shouldBlockShared : Expr :=
  .and (.not (a "recordSame"))
    (.and (.not (a "isOperation"))
      (.and (a "anyOwnerBlocked")
        (.and (a "targetInSource")
          (.and (.not (a "targetIdentical")) (.not (a "targetBlocked"))))))

def boardImportMachine : Machine where
  name := "boardimport"
  enums := [
    ⟨"layoutDecision", ["allow", "rejectUnknownRecord"]⟩,
    ⟨"importMode", ["directCopy", "merge"]⟩,
    ⟨"cardAction", ["existing", "skipped", "add"]⟩,
    ⟨"recordAction", ["copy", "skip"]⟩
  ]
  params := []
  fields := [
    ⟨"layout", .scalar (.enum "layoutDecision"), enumV 0⟩,
    ⟨"mode", .scalar (.enum "importMode"), enumV 0⟩,
    ⟨"cardIdentical", .scalar .bool, boolV false⟩,
    ⟨"cardBlocked", .scalar .bool, boolV false⟩,
    ⟨"recordSame", .scalar .bool, boolV false⟩,
    ⟨"recordDifferent", .scalar .bool, boolV false⟩,
    ⟨"conflictRecorded", .scalar .bool, boolV false⟩,
    ⟨"propagateOwners", .scalar .bool, boolV false⟩,
    ⟨"changed", .scalar .bool, boolV false⟩,
    ⟨"cardIsConflict", .scalar .bool, boolV false⟩,
    ⟨"cardAction", .scalar (.enum "cardAction"), enumV 0⟩,
    ⟨"keepDefaulted", .scalar .bool, boolV false⟩,
    ⟨"recordAction", .scalar (.enum "recordAction"), enumV 1⟩
  ]
  events := [
    { name := "checkRecordLayout"
      args := [flag "isAtomicRemnant", flag "underKander", flag "knownRecord"]
      guard := .boolLit true
      assigns := [
        ("layout", .ite (a "isAtomicRemnant") (layoutLit "allow")
          (.ite (.and (a "underKander") (.not (a "knownRecord")))
            (layoutLit "rejectUnknownRecord")
            (layoutLit "allow")))
      ] },
    { name := "chooseImportMode"
      args := [flag "targetHasEntries", flag "targetHasProblems", flag "targetHasPersistentRecord"]
      guard := .boolLit true
      assigns := [
        ("mode", .ite (.and (.not (a "targetHasEntries"))
            (.and (.not (a "targetHasProblems")) (.not (a "targetHasPersistentRecord"))))
          (modeLit "directCopy")
          (modeLit "merge"))
      ] },
    { name := "classifyCard"
      args := [flag "inTarget", flag "filesSame", flag "targetClaim", flag "targetBlocked"]
      guard := .boolLit true
      assigns := [
        ("cardIdentical", .and (a "inTarget") (a "filesSame")),
        ("cardBlocked", .ite (a "inTarget") (.not (a "filesSame"))
          (.or (a "targetClaim") (a "targetBlocked"))),
        ("changed", .boolLit false)
      ] },
    { name := "classifyRecord"
      args := [flag "inTarget", flag "filesSame"]
      guard := .boolLit true
      assigns := [
        ("recordSame", .and (a "inTarget") (a "filesSame")),
        ("recordDifferent", .and (a "inTarget") (.not (a "filesSame"))),
        ("conflictRecorded", .and (a "inTarget") (.not (a "filesSame"))),
        ("propagateOwners", .and (a "inTarget") (.not (a "filesSame")))
      ] },
    { name := "propagateDirectConflict"
      args := [flag "ownerInSource", flag "ownerIdentical", flag "ownerBlocked"]
      guard := .boolLit true
      assigns := [
        ("cardIdentical", a "ownerIdentical"),
        ("cardBlocked", .ite (a "ownerInSource") (.boolLit true) (a "ownerBlocked")),
        ("changed", .boolLit false)
      ] },
    { name := "propagateShared"
      args := [
        flag "recordSame", flag "isOperation", flag "anyOwnerBlocked",
        flag "targetInSource", flag "targetIdentical", flag "targetBlocked"
      ]
      guard := .boolLit true
      assigns := [
        ("cardIdentical", a "targetIdentical"),
        ("cardBlocked", .or (a "targetBlocked") shouldBlockShared),
        ("changed", shouldBlockShared)
      ] },
    { name := "cardConflict"
      args := [flag "blocked", flag "identical"]
      guard := .boolLit true
      assigns := [
        ("cardIsConflict", .and (a "blocked") (.not (a "identical")))
      ] },
    { name := "admitMerge"
      args := [flag "hasConflicts", flag "skipConflicts"]
      guard := .or (.not (a "hasConflicts")) (a "skipConflicts")
      assigns := [] },
    { name := "selectCard"
      args := [flag "identical", flag "blocked"]
      guard := .boolLit true
      assigns := [
        ("cardAction", .ite (a "identical") (cardActLit "existing")
          (.ite (a "blocked") (cardActLit "skipped") (cardActLit "add"))),
        ("keepDefaulted", .and (.not (a "identical")) (.not (a "blocked")))
      ] },
    { name := "selectRecord"
      args := [
        flag "same", flag "different", flag "isOperation",
        flag "anyOwnerBlocked", flag "hasOwners", flag "anyOwnerAddedOrAbsentBoth"
      ]
      guard := .boolLit true
      assigns := [
        ("recordAction", .ite (.or (a "same") (a "different")) (recActLit "skip")
          (.ite (.and (.not (a "isOperation")) (a "anyOwnerBlocked")) (recActLit "skip")
            (.ite (.or (.not (a "hasOwners")) (a "anyOwnerAddedOrAbsentBoth"))
              (recActLit "copy")
              (recActLit "skip"))))
      ] }
  ]
  queries := []

end KanderFormal.Machines.BoardImport
