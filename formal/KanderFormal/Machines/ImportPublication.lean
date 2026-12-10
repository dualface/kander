import KanderFormal.Semantics

/-! Decisions for v1 board import publication intent validation (Schema 1 and
Schema 2), atomic directory publication and crash recovery (`recoverImport` and
`publishImport` in `internal/server/migrate_publication.go`), and in-process
failure settlement (`settleFailedImport` in `internal/server/migrate.go`).

This is a stateless decision-table machine (`params := []`). The server shell
scans existing directories at most once on entry (skipping backup/staging
digests after `recorded` so partial post-recorded removals still converge) and
advances an in-memory projection through `decideStep` after each atomic OS
operation. -/
namespace KanderFormal.Machines.ImportPublication

open KanderFormal

private def a := Expr.arg
private def flag (name : String) : ArgDecl := ⟨name, .scalar .bool⟩
private def eqEnum (arg ty ctor : String) : Expr := .cmp .eq (a arg) (.enumLit ty ctor)
private def neEnum (arg ty ctor : String) : Expr := .cmp .ne (a arg) (.enumLit ty ctor)
private def act (v : String) : Expr := .enumLit "pubAction" v
private def settleLit (v : String) : Expr := .enumLit "settleAction" v

private def schemaIs := eqEnum "schema" "intentSchema"
private def boardIs := eqEnum "board" "boardState"
private def boardNe := neEnum "board" "boardState"
private def stagingIs := eqEnum "staging" "stagingState"
private def stagingNe := neEnum "staging" "stagingState"
private def backupIs := eqEnum "backup" "backupState"
private def backupNe := neEnum "backup" "backupState"
private def receiptIs := eqEnum "receipt" "receiptState"

private def validIntentExpr : Expr :=
  .and (a "snapshotValid")
    (.and (a "sourceNonEmpty")
      (.and (a "countsValid")
        (.or
          (.and (schemaIs "schema1")
            (.and (a "emptyDigestValid")
              (.or (.not (a "stagedDigestPresent")) (a "stagedDigestValid"))))
          (.and (schemaIs "schema2")
            (.and (a "targetDigestValid")
              (.and (a "stagedDigestPresent") (a "stagedDigestValid")))))))

private def decideStepExpr : Expr :=
  .ite (.not (a "intentPresent"))
    (.ite (stagingNe "absent") (act "discardStaging") (act "done"))
    (.ite (.not (a "intentValid"))
      (act "rejectInvalidIntent")
      (.ite (boardIs "other")
        (act "rejectBoardDigest")
        (.ite (receiptIs "conflicts")
          (act "rejectRecordConflict")
          (.ite (.and (receiptIs "matches") (boardNe "staged"))
            (act "rejectRecordedWithoutPublished")
            (.ite (.and (receiptIs "absent")
                (.and (backupNe "absent")
                  (.or (backupNe "target") (.or (boardIs "target") (a "sameDigest")))))
              (act "rejectBackupConflict")
              (.ite (.and (boardNe "staged") (stagingIs "absent"))
                (act "rejectMissingStaging")
                (.ite (.and (receiptIs "absent") (.and (stagingNe "absent") (stagingNe "staged")))
                  (act "rejectStagingDigest")
                  (.ite (boardNe "staged")
                    (.ite (a "sameDigest")
                      (.ite (boardIs "absent")
                        (act "rejectMissingBoard")
                        (act "rejectBoardDigest"))
                      (.ite (backupIs "absent")
                        (.ite (boardIs "absent")
                          (act "rejectMissingBoard")
                          (act "renameBoardToBackup"))
                        (act "renameStagingToBoard")))
                    (.ite (receiptIs "absent")
                      (.ite (a "sameDigest")
                        (.ite (stagingIs "absent")
                          (act "rejectMissingStaging")
                          (act "writeRecord"))
                        (.ite (stagingNe "absent")
                          (act "rejectBoardDigest")
                          (.ite (backupNe "target")
                            (act "rejectBackupConflict")
                            (act "writeRecord"))))
                      (.ite (stagingNe "absent")
                        (act "removeStaging")
                        (.ite (backupNe "absent")
                          (act "removeBackup")
                          (act "removeIntent"))))))))))))

private def settleFailureExpr : Expr :=
  .ite (a "simulatedCrash")
    (settleLit "leaveForStartup")
    (.ite (a "intentReadErr")
      (settleLit "markBroken")
      (.ite (.not (a "intentPresent"))
        (settleLit "discardStaging")
        (.ite (a "recoverErr")
          (settleLit "markBroken")
          (settleLit "markRecovered"))))

def importPublicationMachine : Machine where
  name := "importpublication"
  enums := [
    ⟨"intentSchema", ["schema1", "schema2", "other"]⟩,
    ⟨"boardState", ["absent", "target", "staged", "other"]⟩,
    ⟨"stagingState", ["absent", "staged", "partial", "other"]⟩,
    ⟨"backupState", ["absent", "target", "partial", "other"]⟩,
    ⟨"receiptState", ["absent", "matches", "conflicts"]⟩,
    ⟨"pubAction", [
      "done",
      "discardStaging",
      "renameBoardToBackup",
      "renameStagingToBoard",
      "writeRecord",
      "removeStaging",
      "removeBackup",
      "removeIntent",
      "rejectInvalidIntent",
      "rejectBoardDigest",
      "rejectRecordConflict",
      "rejectRecordedWithoutPublished",
      "rejectBackupConflict",
      "rejectMissingStaging",
      "rejectStagingDigest",
      "rejectMissingBoard"
    ]⟩,
    ⟨"settleAction", ["leaveForStartup", "discardStaging", "markBroken", "markRecovered"]⟩
  ]
  params := []
  fields := [
    ⟨"action", .scalar (.enum "pubAction"), enumV 0⟩,
    ⟨"settle", .scalar (.enum "settleAction"), enumV 0⟩
  ]
  events := [
    { name := "validateIntent"
      args := [
        ⟨"schema", .scalar (.enum "intentSchema")⟩,
        flag "snapshotValid",
        flag "emptyDigestValid",
        flag "targetDigestValid",
        flag "stagedDigestPresent",
        flag "stagedDigestValid",
        flag "sourceNonEmpty",
        flag "countsValid"
      ]
      guard := validIntentExpr
      assigns := [] },
    { name := "decideStep"
      args := [
        flag "intentPresent",
        flag "intentValid",
        flag "sameDigest",
        ⟨"board", .scalar (.enum "boardState")⟩,
        ⟨"staging", .scalar (.enum "stagingState")⟩,
        ⟨"backup", .scalar (.enum "backupState")⟩,
        ⟨"receipt", .scalar (.enum "receiptState")⟩
      ]
      guard := .boolLit true
      assigns := [("action", decideStepExpr)] },
    { name := "settleFailure"
      args := [
        flag "simulatedCrash",
        flag "intentReadErr",
        flag "intentPresent",
        flag "recoverErr"
      ]
      guard := .boolLit true
      assigns := [("settle", settleFailureExpr)] }
  ]
  queries := []

end KanderFormal.Machines.ImportPublication
