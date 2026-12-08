import KanderFormal.Semantics

/-! Read-side evidence for coordinator authority, dispatch and recovery. The mirror, group and claim kernels own their state transitions. -/
namespace KanderFormal.Machines.CoordinatorEvidence

open KanderFormal

private def a := Expr.arg
private def guardEvent (name : String) (args : List String) (guard : Expr) : EventDecl :=
  { name, args := args.map fun n => ⟨n, .scalar .bool⟩, guard, assigns := [] }

/-- Go bound parameters are 32 bits wide. Represent each one-based position with two
words so every Go slice index fits. Both words zero denotes absence. -/
def fixRunBinding : EventDecl where
  name := "fixRunBinding"
  args := [⟨"chainKnown", .scalar .bool⟩, ⟨"runHigh", .scalar (.nat "maxWord")⟩,
    ⟨"runLow", .scalar (.nat "maxWord")⟩, ⟨"baseHigh", .scalar (.nat "maxWord")⟩,
    ⟨"baseLow", .scalar (.nat "maxWord")⟩, ⟨"predecessor", .scalar .bool⟩, ⟨"member", .scalar .bool⟩]
  guard := .boolLit true
  assigns := [("chain", .ite (.not (.arg "chainKnown")) (.enumLit "chain" "valid")
    (.ite (.and (.cmp .eq (.arg "runHigh") (.natLit 0)) (.cmp .eq (.arg "runLow") (.natLit 0)))
      (.enumLit "chain" "offChain")
      (.ite (.or (.cmp .lt (.arg "runHigh") (.arg "baseHigh"))
        (.and (.cmp .eq (.arg "runHigh") (.arg "baseHigh")) (.cmp .le (.arg "runLow") (.arg "baseLow"))))
        (.enumLit "chain" "valid") (.enumLit "chain" "afterBase")))),
    ("predecessor", .arg "predecessor"), ("member", .arg "member")]

def coordinatorEvidenceMachine : Machine where
  name := "coordinatorevidence"
  enums := [⟨"chain", ["valid", "offChain", "afterBase"]⟩, ⟨"removal", ["allow", "state", "started", "mirror", "dispatch", "execution", "rounds", "reviews", "plan", "excluded"]⟩, ⟨"recovery", ["refuse", "reset", "confirm"]⟩, ⟨"shape", ["valid", "missingFix", "missingWrap", "unexpected"]⟩]
  params := ["maxWord"]
  fields := [⟨"chain", .scalar (.enum "chain"), enumV 0⟩, ⟨"predecessor", .scalar .bool, boolV false⟩, ⟨"member", .scalar .bool, boolV false⟩, ⟨"removal", .scalar (.enum "removal"), enumV 0⟩, ⟨"recovery", .scalar (.enum "recovery"), enumV 0⟩, ⟨"shape", .scalar (.enum "shape"), enumV 0⟩]
  events := [
    { guardEvent "removalHistory" ["current", "transition", "rounds", "reviews", "plan", "excluded"] (.boolLit true) with
      assigns := [("removal", .ite (.not (.cmp .eq (.field "removal") (.enumLit "removal" "allow"))) (.field "removal")
        (.ite (.or (a "current") (a "transition")) (.enumLit "removal" "execution")
          (.ite (a "rounds") (.enumLit "removal" "rounds")
            (.ite (a "reviews") (.enumLit "removal" "reviews")
              (.ite (a "plan") (.enumLit "removal" "plan")
                (.ite (a "excluded") (.enumLit "removal" "excluded") (.enumLit "removal" "allow")))))))] },
    guardEvent "fixBatchMember" ["member"] (a "member"),
    guardEvent "fixReferences" ["nonempty"] (a "nonempty"),
    guardEvent "lookupFixRun" ["found", "sameBatch"] (.or (.not (a "found")) (a "sameBatch")),
    fixRunBinding,
    guardEvent "removalRequest" ["group", "revision", "epoch", "decision", "reason"]
      (.and (a "group") (.and (a "revision") (.and (a "epoch") (.and (a "decision") (a "reason"))))),
    guardEvent "sameRevision" ["same"]
      (a "same"),
    guardEvent "coordinatorScope" ["nonempty", "write"]
      (.and (a "nonempty") (a "write")),
    guardEvent "basisMember" ["identity", "revision", "generation", "duplicate"]
      (.and (a "identity") (.and (a "revision") (.and (a "generation") (.not (a "duplicate"))))),
    guardEvent "exclusiveProof" ["publication", "claims", "invalid"]
      (.and (.not (a "publication")) (.and (.not (a "claims")) (.not (a "invalid")))),
    guardEvent "operation" ["disposition"]
      (.not (a "disposition")),
    guardEvent "exactMembers" ["nonempty", "sameCount", "present", "unique"]
      (.and (a "nonempty") (.and (a "sameCount") (.and (a "present") (a "unique")))),
    guardEvent "reviewMember" ["review", "grouped", "first", "sameGroup"]
      (.and (a "review") (.and (a "grouped") (.or (a "first") (a "sameGroup")))),
    guardEvent "localHolder" ["found", "lost", "sameGeneration"]
      (.and (a "found") (.and (.not (a "lost")) (a "sameGeneration"))),
    guardEvent "groupHolder" ["found", "lost", "group"]
      (.and (a "found") (.and (.not (a "lost")) (a "group"))),
    guardEvent "unclaimed" ["found"]
      (.not (a "found")),
    guardEvent "earlyColumn" ["backlog", "todo"]
      (.or (a "backlog") (a "todo")),
    guardEvent "unusedMirror" ["awaiting", "dispatch", "review"]
      (.and (a "awaiting") (.and (.not (a "dispatch")) (.not (a "review")))),
    guardEvent "memberReviewed" ["found", "member"]
      (.and (a "found") (a "member")),
    guardEvent "canReset" ["working", "review"]
      (.or (a "working") (a "review")),
    guardEvent "canConfirm" ["done", "archive", "trash"]
      (.or (a "done") (.or (a "archive") (a "trash"))),
    guardEvent "auditOriginal" ["same", "schema", "group"]
      (.and (a "same") (.and (a "schema") (a "group"))),
    guardEvent "lookupAttempt" ["awaiting", "emptyCycle"]
      (.or (a "awaiting") (a "emptyCycle")),
    guardEvent "rollbackConflict" ["rollback", "fromOld", "toOld", "awaiting", "review", "dispatch", "delivered"]
      (.and (a "rollback") (.and (a "fromOld") (.and (.not (a "toOld")) (.and (.not (a "awaiting")) (.or (a "review") (.or (a "dispatch") (a "delivered"))))))),
    guardEvent "retainCycle" ["same", "awaiting"]
      (.and (a "same") (.not (a "awaiting"))),
    guardEvent "terminalRecord" ["state", "result", "cycle"]
      (.and (a "state") (.and (a "result") (a "cycle"))),
    guardEvent "completedArchive" ["archive", "completed"]
      (.and (a "archive") (a "completed")),
    guardEvent "terminalOriginal" ["excluded", "durable"]
      (.or (a "excluded") (.not (a "durable"))),
    guardEvent "lastReceipt" ["completed", "legacy", "sameCycle"]
      (.and (a "completed") (.or (a "legacy") (a "sameCycle"))),
    guardEvent "roundOriginal" ["base", "kind"]
      (.and (a "base") (a "kind")),
    guardEvent "maySkipRound" ["successor", "terminal"]
      (.and (a "successor") (a "terminal")),
    guardEvent "currentReceipt" ["completed", "sameCycle"]
      (.and (a "completed") (a "sameCycle")),
    guardEvent "terminalExit" ["archive", "trash"]
      (.or (a "archive") (a "trash")),
    guardEvent "forgetDelivery" ["changed", "awaiting", "oldAwaiting", "oldEmpty"]
      (.and (a "changed") (.and (.not (a "awaiting")) (.and (.not (a "oldAwaiting")) (.not (a "oldEmpty"))))),
    guardEvent "observeDelivery" ["unconfirmed", "delivered"]
      (.or (.not (a "unconfirmed")) (.not (a "delivered"))),
    guardEvent "publishedReview" ["complete", "abandoned"]
      (.and (a "complete") (.not (a "abandoned"))),
    guardEvent "unboundObservation" ["dispatch", "epoch", "base"]
      (.and (.not (a "dispatch")) (.and (.not (a "epoch")) (.not (a "base")))),
    guardEvent "firstDelivery" ["review", "branch", "commit", "verifier"]
      (.and (a "review") (.and (a "branch") (.and (a "commit") (a "verifier")))),
    guardEvent "dispatchBinding" ["authorization", "base"]
      (.and (a "authorization") (a "base")),
    guardEvent "completionRecord" ["commit", "valid", "review", "done"]
      (.and (a "commit") (.and (a "valid") (.or (a "review") (a "done")))),
    guardEvent "previousRound" ["epoch", "terminal"]
      (.and (a "epoch") (a "terminal")),
    guardEvent "sameRound" ["monotone", "terminal", "sameState"]
      (.and (a "monotone") (.or (.not (a "terminal")) (a "sameState"))),
    guardEvent "wrapUpResult" ["completed", "done", "archive", "result"]
      (.or (.not (a "completed")) (.and (.or (a "done") (a "archive")) (a "result"))),
    guardEvent "roundTerminal" ["completed", "failed", "cancelled"]
      (.or (a "completed") (.or (a "failed") (a "cancelled"))),
    guardEvent "inProgress" ["prepared", "uncertain", "accepted"]
      (.or (a "prepared") (.or (a "uncertain") (a "accepted"))),
    guardEvent "findingLineage" ["batch", "role", "members"]
      (.and (a "batch") (.and (a "role") (a "members"))),
    guardEvent "authorSubject" ["task", "finding"]
      (.and (a "task") (a "finding")),
    guardEvent "currentFixTarget" ["completed", "matches"]
      (.or (a "completed") (a "matches")),
    guardEvent "supersededFix" ["completed", "successor", "abandoned"]
      (.and (.not (a "completed")) (.and (a "successor") (.not (a "abandoned")))),
    guardEvent "sectionBinding" ["given", "matches"]
      (.or (.not (a "given")) (a "matches")),
    guardEvent "dispatchSchema" ["legacy", "current", "cycle"]
      (.and (.or (a "legacy") (a "current")) (.or (.not (a "current")) (a "cycle"))),
    guardEvent "dispatchSubject" ["sameCycle", "previous", "member", "round", "input"]
      (.and (a "sameCycle") (.and (a "previous") (.and (a "member") (.and (a "round") (a "input"))))),
    guardEvent "immutableIntent" ["hash", "input", "originalHash"]
      (.and (a "hash") (.and (a "input") (a "originalHash"))),
    guardEvent "roundGrant" ["round", "epoch", "revision", "created", "deadline"]
      (.and (a "round") (.and (a "epoch") (.and (a "revision") (.and (a "created") (a "deadline"))))),
    guardEvent "stateReceipts" ["accepted", "completed", "acceptedReceipt", "completedReceipt"]
      (.and (.or (.and (.not (a "accepted")) (.not (a "completed"))) (a "acceptedReceipt")) (.or (.not (a "completed")) (a "completedReceipt"))),
    guardEvent "dispatchCycle" ["legacy", "matches"]
      (.or (a "legacy") (a "matches")),
    guardEvent "intentKind" ["fix", "sync", "wrap"]
      (.or (a "fix") (.or (a "sync") (a "wrap"))),
    guardEvent "intentInput" ["round", "task", "message", "utf", "base"]
      (.and (a "round") (.and (a "task") (.and (a "message") (.and (a "utf") (a "base"))))),
    guardEvent "executionDeadline" ["wrapGrant", "sameEpoch", "issued", "deadline"]
      (.and (.not (a "wrapGrant")) (.and (a "sameEpoch") (.and (a "issued") (a "deadline")))),
    guardEvent "executionOriginal" ["decoded", "authorization", "input", "execution"]
      (.and (a "decoded") (.and (a "authorization") (.and (a "input") (a "execution")))),
    { guardEvent "removalHeader" ["early", "started", "mirrorClear", "authorized"] (.boolLit true) with
      assigns := [("removal", (.ite (.not (a "early")) (.enumLit "removal" "state")
          (.ite (a "started") (.enumLit "removal" "started")
          (.ite (.not (a "mirrorClear")) (.enumLit "removal" "mirror")
          (.ite (a "authorized") (.enumLit "removal" "dispatch")
          (.enumLit "removal" "allow"))))))] },
    { guardEvent "recoverMode" ["active", "finished"] (.boolLit true) with
      assigns := [("recovery", (.ite (a "active") (.enumLit "recovery" "reset")
          (.ite (a "finished") (.enumLit "recovery" "confirm")
          (.enumLit "recovery" "refuse"))))] },
    { guardEvent "evidenceShape" ["fix", "wrap", "sync", "hasFix", "hasWrap"] (.boolLit true) with
      assigns := [("shape", (.ite (.and (a "fix") (.or (.not (a "hasFix")) (a "hasWrap"))) (.enumLit "shape" "missingFix")
          (.ite (.and (a "wrap") (.or (.not (a "hasWrap")) (a "hasFix"))) (.enumLit "shape" "missingWrap")
          (.ite (.and (a "sync") (.or (a "hasFix") (a "hasWrap"))) (.enumLit "shape" "unexpected")
          (.enumLit "shape" "valid")))))] }]
  queries := []

end KanderFormal.Machines.CoordinatorEvidence
