import KanderFormal.Semantics

/-! Stateless decision-table kernel for legacy single-file card to directory
card migration (`internal/board/migration.go`, `internal/board/migration_write.go`,
and `internal/board/migration_structure.go`).

Every transition depends solely on event arguments (`params := []`), so
differential vector replay runs exhaustively at `depth := 1` over all 142 input
combinations (54 `applyDecision` + 48 `rewriteDecision` + 8 `stagingParentDecision`
+ 8 `stagingChildDecision` + 8 `windowDecision` + 16 `structureDecision`). -/
namespace KanderFormal.Machines.FormMigration

open KanderFormal

private def a (n : String) : Expr := .arg n
private def flag (n : String) : ArgDecl := ⟨n, .scalar .bool⟩
private def act (v : String) : Expr := .enumLit "migrationAction" v
private def eqE (arg ty ctor : String) : Expr := .cmp .eq (a arg) (.enumLit ty ctor)
private def neE (arg ty ctor : String) : Expr := .cmp .ne (a arg) (.enumLit ty ctor)

private def srcIs := eqE "source" "srcState"
private def srcNe := neE "source" "srcState"
private def tgtIs := eqE "target" "tgtState"
private def tgtNe := neE "target" "tgtState"
private def stgIs := eqE "stage" "stageState"
private def stgNe := neE "stage" "stageState"
private def specIs := eqE "spec" "specState"
private def rwIs := eqE "rewrite" "rewriteState"
private def rwNe := neE "rewrite" "rewriteState"
private def origIs := eqE "original" "origState"

/-- Path and staging decision for `applyMigration` (`internal/board/migration.go`).
When `target != absent` and `(source != absent || stage != absent)`, conflict is
decided without inspecting `target/spec.md`, preserving the shell's I/O
short-circuit. When `stage == valid` and `source == before`, `stageHasFile` is
checked after the `"migration-stage"` checkpoint. -/
def applyDecisionEvent : EventDecl where
  name := "applyDecision"
  args := [
    ⟨"source", .scalar (.enum "srcState")⟩,
    ⟨"target", .scalar (.enum "tgtState")⟩,
    ⟨"stage", .scalar (.enum "stageState")⟩,
    flag "stageHasFile"
  ]
  guard := .boolLit true
  assigns := [(
    "action",
    .ite (tgtNe "absent")
      (.ite (.or (srcNe "absent") (stgNe "absent"))
        (act "conflict")
        (.ite (tgtIs "after") (act "done") (act "conflict")))
      (.ite (srcIs "other")
        (act "conflict")
        (.ite (stgIs "invalid")
          (act "conflict")
          (.ite (stgIs "absent")
            (.ite (srcIs "before") (act "createStage") (act "conflict"))
            (.ite (srcIs "before")
              (.ite (a "stageHasFile") (act "conflict") (act "moveSource"))
              (act "rewrite")))))
  )]

/-- Three-file rewrite matrix for `rewriteMigrationDocument`
(`internal/board/migration_write.go`). The shell projects `spec` by testing
`string(current) == m.After` before `== m.Before`, preserving the `After == Before`
fast path. -/
def rewriteDecisionEvent : EventDecl where
  name := "rewriteDecision"
  args := [
    ⟨"spec", .scalar (.enum "specState")⟩,
    ⟨"rewrite", .scalar (.enum "rewriteState")⟩,
    ⟨"original", .scalar (.enum "origState")⟩
  ]
  guard := .boolLit true
  assigns := [(
    "action",
    .ite (origIs "other")
      (act "conflict")
      (.ite (specIs "after")
        (.ite (rwNe "absent")
          (act "conflict")
          (.ite (origIs "before") (act "removeOriginal") (act "done")))
        (.ite (specIs "other")
          (act "conflict")
          (.ite (.and (specIs "before") (origIs "before"))
            (act "conflict")
            (.ite (.and (specIs "absent") (origIs "absent"))
              (act "conflict")
              (.ite (rwIs "other")
                (act "conflict")
                (.ite (specIs "before")
                  (act "appendAndSave")
                  (act "appendAndPublish")))))))
  )]

/-- Top-level `control/migrations/<opID>` entry validation in
`validateMigrationStaging`. -/
def stagingParentDecisionEvent : EventDecl where
  name := "stagingParentDecision"
  args := [flag "recordKnown", flag "hasMigrations", flag "isDirectory"]
  guard := .boolLit true
  assigns := [(
    "action",
    .ite (.and (a "recordKnown") (.and (a "hasMigrations") (a "isDirectory")))
      (act "allow")
      (act "rejectInvalid")
  )]

/-- Child `control/migrations/<opID>/<taskID>` entry validation in
`validateMigrationStaging`. -/
def stagingChildDecisionEvent : EventDecl where
  name := "stagingChildDecision"
  args := [flag "matchesTarget", flag "isDirectory", flag "recordPrepared"]
  guard := .boolLit true
  assigns := [(
    "action",
    .ite (.and (a "matchesTarget") (.and (a "isDirectory") (a "recordPrepared")))
      (act "allow")
      (act "conflict")
  )]

/-- Maintenance window gate shared by `requireMigrationWindow` and `MigrateCards`. -/
def windowDecisionEvent : EventDecl where
  name := "windowDecision"
  args := [flag "acknowledged", flag "needsWindow", flag "hasActiveCards"]
  guard := .boolLit true
  assigns := [(
    "action",
    .ite (.or (a "acknowledged") (.or (.not (a "needsWindow")) (.not (a "hasActiveCards"))))
      (act "allow")
      (act "rejectMaintenance")
  )]

/-- Board structure problem admission in `migrationStructure`. -/
def structureDecisionEvent : EventDecl where
  name := "structureDecision"
  args := [flag "hasProblems", flag "hasChanges", flag "hasBlocked", flag "allHarmlessFiles"]
  guard := .boolLit true
  assigns := [(
    "action",
    .ite (.not (a "hasProblems"))
      (act "allow")
      (.ite (.and (.not (a "hasChanges")) (.and (.not (a "hasBlocked")) (a "allHarmlessFiles")))
        (act "warnIgnore")
        (act "rejectStructure"))
  )]

def formMigrationMachine : Machine where
  name := "formmigration"
  enums := [
    ⟨"srcState", ["absent", "before", "other"]⟩,
    ⟨"tgtState", ["absent", "after", "other"]⟩,
    ⟨"stageState", ["absent", "valid", "invalid"]⟩,
    ⟨"specState", ["absent", "before", "after", "other"]⟩,
    ⟨"rewriteState", ["absent", "prefix", "fullAfter", "other"]⟩,
    ⟨"origState", ["absent", "before", "other"]⟩,
    ⟨"migrationAction", [
      "allow",
      "done",
      "createStage",
      "moveSource",
      "rewrite",
      "appendAndSave",
      "appendAndPublish",
      "removeOriginal",
      "warnIgnore",
      "conflict",
      "rejectInvalid",
      "rejectMaintenance",
      "rejectStructure"
    ]⟩
  ]
  params := []
  fields := [⟨"action", .scalar (.enum "migrationAction"), enumV 0⟩]
  events := [
    applyDecisionEvent,
    rewriteDecisionEvent,
    stagingParentDecisionEvent,
    stagingChildDecisionEvent,
    windowDecisionEvent,
    structureDecisionEvent
  ]
  queries := []

end KanderFormal.Machines.FormMigration
