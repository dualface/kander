import KanderFormal.Semantics

/-! Stateful decision kernel for project open isolation, background reopen
publication, in-process board transaction recovery, claim/lease settlement
handoff, index rebuild worker lifecycle, and broken-import blocking
(`internal/server/board_recovery.go`, `internal/server/task_index.go`,
`internal/server/project_reopen.go`, and `internal/server/server.go`). -/
namespace KanderFormal.Machines.BoardRecovery

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def eqE (x y : Expr) : Expr := .cmp .eq x y
def neE (x y : Expr) : Expr := .cmp .ne x y

def phaseLit (c : String) : Expr := .enumLit "projectPhase" c
def phaseIs (c : String) : Expr := eqE (f "phase") (phaseLit c)
def phaseNe (c : String) : Expr := neE (f "phase") (phaseLit c)
def boolArg (n : String) : ArgDecl := ⟨n, .scalar .bool⟩

/-- Initial project open succeeded through all 9 stages (`Server.attach` / `project.open`). -/
def openSucceedEvent : EventDecl where
  name := "openSucceed"
  args := []
  guard := phaseIs "unopened"
  assigns := [
    ("phase", phaseLit "ready"),
    ("leasesSettled", .boolLit true),
    ("indexValid", .boolLit true)
  ]

/-- Initial project open failed (`Server.load`). An offline maintenance or offline
import target fails fast (`openFailed`); any other project stays `unopened`
(serving `not_ready` and retrying in the background without blocking healthy projects). -/
def openFailEvent : EventDecl where
  name := "openFail"
  args := [boolArg "offlineTarget"]
  guard := phaseIs "unopened"
  assigns := [("phase", .ite (a "offlineTarget") (phaseLit "openFailed") (phaseLit "unopened"))]

/-- Background reopen (`Server.reopenProject`) publishes a freshly opened project
only when the server is not closing; if closing, the unpublished project is discarded. -/
def reopenPublishEvent : EventDecl where
  name := "reopenPublish"
  args := [boolArg "closing"]
  guard := phaseIs "unopened"
  assigns := [
    ("phase", .ite (a "closing") (phaseLit "unopened") (phaseLit "ready")),
    ("leasesSettled", .ite (a "closing") (f "leasesSettled") (.boolLit true)),
    ("indexValid", .ite (a "closing") (f "indexValid") (.boolLit true))
  ]

/-- An interrupted board write left a `prepared` operation record; either the
publication barrier immediately marked the index rebuilding and launched the
worker (`withWorker = true`), or the record awaits `handOffPreparedRecords`
(`withWorker = false`). -/
def faultPreparedEvent : EventDecl where
  name := "faultPrepared"
  args := [boolArg "withWorker"]
  guard := phaseIs "ready"
  assigns := [
    ("prepared", .boolLit true),
    ("indexValid", .boolLit false),
    ("phase", .ite (a "withWorker") (phaseLit "rebuilding") (phaseLit "ready")),
    ("workerActive", a "withWorker")
  ]

/-- A two-step commit interrupted at `"journal-committed-phase"` left an
`unpartitioned` committed record in `pending/`, invalidating the index and
starting the rebuild worker. -/
def faultUnpartitionedEvent : EventDecl where
  name := "faultUnpartitioned"
  args := []
  guard := phaseIs "ready"
  assigns := [
    ("phase", phaseLit "rebuilding"),
    ("unpartitioned", .boolLit true),
    ("indexValid", .boolLit false),
    ("workerActive", .boolLit true)
  ]

/-- `handOffPreparedRecords`: invalidates the index for pending prepared records
only when no rebuild worker is already active (never interrupts worker backoff). -/
def handOffEvent : EventDecl where
  name := "handOff"
  args := []
  guard := andE (orE (phaseIs "ready") (phaseIs "rebuilding"))
    (andE (notE (f "workerActive")) (f "prepared"))
  assigns := [
    ("phase", phaseLit "rebuilding"),
    ("indexValid", .boolLit false)
  ]

/-- `startIndexRebuild`: starts at most one background rebuild worker when the
project is rebuilding and the server is not closing. -/
def startWorkerEvent : EventDecl where
  name := "startWorker"
  args := [boolArg "closing"]
  guard := andE (notE (a "closing")) (andE (phaseIs "rebuilding") (notE (f "workerActive")))
  assigns := [("workerActive", .boolLit true)]

/-- One in-process replay attempt (`recoverBoardTransactions` before settlement).
Explicit conservation constraints enforce that departing or remaining records
must come from the pre-state (and newly created `unpartitioned` records can
only arise from departing `prepared` records). Only departing `prepared` records
set `recoverySettle`; departing `unpartitioned` records never trigger lease
settlement. -/
def replayStepEvent : EventDecl where
  name := "replayStep"
  args := [
    boolArg "preparedDeparted",
    boolArg "preparedRemain",
    boolArg "unpartitionedDeparted",
    boolArg "unpartitionedRemain"
  ]
  guard :=
    andE (orE (phaseIs "rebuilding") (andE (phaseIs "ready") (orE (f "recoverySettle") (notE (f "leasesSettled")))))
      (andE (f "workerActive")
        (andE (orE (f "prepared") (f "unpartitioned"))
          (andE (orE (notE (a "preparedDeparted")) (f "prepared"))
            (andE (orE (notE (a "preparedRemain")) (f "prepared"))
              (andE (orE (notE (a "unpartitionedDeparted")) (f "unpartitioned"))
                (andE (orE (notE (a "unpartitionedRemain")) (orE (f "unpartitioned") (a "preparedDeparted")))
                  (andE (orE (notE (f "prepared")) (orE (a "preparedDeparted") (a "preparedRemain")))
                    (orE (notE (f "unpartitioned")) (orE (a "unpartitionedDeparted") (a "unpartitionedRemain"))))))))))
  assigns := [
    ("prepared", a "preparedRemain"),
    ("unpartitioned", a "unpartitionedRemain"),
    ("recoverySettle", orE (f "recoverySettle") (a "preparedDeparted")),
    ("leasesSettled", .ite (a "preparedDeparted") (.boolLit false) (f "leasesSettled"))
  ]

/-- `unlockBoard` `indexFull` path (`task_index.go:79-88`): a full import
reconciliation succeeds (only possible when no `prepared` record blocks scan),
marking `indexRebuilding=false` (`phase := ready, indexValid := true`) while
leaving `recoverySettle` and `workerActive` intact for the woken worker. -/
def fullImportReconciledEvent : EventDecl where
  name := "fullImportReconciled"
  args := []
  guard := andE (phaseIs "rebuilding") (andE (notE (f "prepared")) (f "workerActive"))
  assigns := [
    ("phase", phaseLit "ready"),
    ("indexValid", .boolLit true)
  ]

/-- `reconcileClaims` + `startupLeases` inside `recoverBoardTransactions`:
runs once `after.Prepared == 0 && recoverySettle` (even when `unpartitioned`
records still remain or `phase == ready` after `fullImportReconciled`),
preserving `phase`, `indexValid`, and `leasesSettled = false` until the
publication-boundary lease refresh passes its `> ttl/2` health gate
(`confirmRecoveryLeases`). -/
def settleClaimsEvent : EventDecl where
  name := "settleClaims"
  args := []
  guard := andE (orE (phaseIs "rebuilding") (phaseIs "ready"))
    (andE (f "workerActive") (andE (notE (f "prepared")) (f "recoverySettle")))
  assigns := [
    ("recoverySettle", .boolLit false)
  ]

/-- Publication-boundary lease refresh (`boundaryRefreshStartupLeases` +
`startupLeaseHealthy(s.now())`) inside `tryIndexRebuild`: clears the pending
recovery lease obligation (`leasesSettled := true`) only after all prepared and
unpartitioned records are drained, claims are settled, and the boundary refresh
retains `> ttl/2` reserve. -/
def confirmRecoveryLeasesEvent : EventDecl where
  name := "confirmRecoveryLeases"
  args := []
  guard := andE (orE (phaseIs "rebuilding") (phaseIs "ready"))
    (andE (f "workerActive")
      (andE (notE (f "prepared"))
        (andE (notE (f "unpartitioned"))
          (andE (notE (f "recoverySettle")) (notE (f "leasesSettled"))))))
  assigns := [
    ("leasesSettled", .boolLit true)
  ]

/-- `reconcileIndex` completion inside `tryIndexRebuild`: runs only when
`Prepared == 0 && Unpartitioned == 0 && !recoverySettle && leasesSettled`,
marking the index trusted (`phase := ready, indexValid := true`) and releasing
worker ownership. -/
def finishIndexRebuildEvent : EventDecl where
  name := "finishIndexRebuild"
  args := []
  guard := andE (orE (phaseIs "rebuilding") (phaseIs "ready"))
    (andE (f "workerActive")
      (andE (notE (f "prepared"))
        (andE (notE (f "unpartitioned"))
          (andE (notE (f "recoverySettle")) (f "leasesSettled")))))
  assigns := [
    ("phase", phaseLit "ready"),
    ("indexValid", .boolLit true),
    ("workerActive", .boolLit false)
  ]

/-- Unrecoverable in-process board import failure marks the project `broken`
until the next server restart. -/
def markImportBrokenEvent : EventDecl where
  name := "markImportBroken"
  args := []
  guard := orE (phaseIs "ready") (phaseIs "rebuilding")
  assigns := [
    ("phase", phaseLit "broken"),
    ("indexValid", .boolLit false)
  ]

/-- Early exit of `tryIndexRebuild` (`task_index.go`): clears worker ownership
on server closing/shutdown, `importBroken`, or when neither `indexRebuilding`,
`recoverySettle`, nor pending recovery lease confirmation (`!leasesSettled`)
requires work. -/
def workerExitEvent : EventDecl where
  name := "workerExit"
  args := [boolArg "closing"]
  guard := andE (f "workerActive")
    (orE (a "closing")
      (orE (phaseIs "broken")
        (andE (phaseNe "rebuilding") (andE (notE (f "recoverySettle")) (f "leasesSettled")))))
  assigns := [("workerActive", .boolLit false)]

/-- Whether `recoverBoardTransactions` may execute claim and lease settlement. -/
def canSettleClaimsQuery : QueryDecl where
  name := "canSettleClaims"
  ty := .base .bool
  body := andE (notE (f "prepared")) (f "recoverySettle")

/-- Whether `reconcileIndex` is permitted after recovery. -/
def canReconcileIndexQuery : QueryDecl where
  name := "canReconcileIndex"
  ty := .base .bool
  body := andE (orE (phaseIs "rebuilding") (phaseIs "ready"))
    (andE (notE (f "prepared")) (andE (notE (f "unpartitioned")) (notE (f "recoverySettle"))))

/-- Whether a new rebuild worker may be started. -/
def canStartWorkerQuery : QueryDecl where
  name := "canStartWorker"
  ty := .base .bool
  body := andE (phaseIs "rebuilding") (notE (f "workerActive"))

/-- Whether the project is ready to serve ordinary board requests. -/
def servesRequestsQuery : QueryDecl where
  name := "servesRequests"
  ty := .base .bool
  body := phaseIs "ready"

/-- Whether in-process recovery lease settlement and publication-boundary
refresh are complete, allowing lease-liveness-sensitive competing claims,
takeovers, reclaims, and lost-member audits to proceed. -/
def leasesReadyQuery : QueryDecl where
  name := "leasesReady"
  ty := .base .bool
  body := andE (notE (f "recoverySettle")) (f "leasesSettled")

def boardRecoveryMachine : Machine where
  name := "boardrecovery"
  enums := [⟨"projectPhase", ["unopened", "openFailed", "ready", "rebuilding", "broken"]⟩]
  params := []
  fields := [
    ⟨"phase", .scalar (.enum "projectPhase"), enumV 0⟩,
    ⟨"prepared", .scalar .bool, boolV false⟩,
    ⟨"unpartitioned", .scalar .bool, boolV false⟩,
    ⟨"recoverySettle", .scalar .bool, boolV false⟩,
    ⟨"leasesSettled", .scalar .bool, boolV false⟩,
    ⟨"indexValid", .scalar .bool, boolV false⟩,
    ⟨"workerActive", .scalar .bool, boolV false⟩
  ]
  events := [
    openSucceedEvent,
    openFailEvent,
    reopenPublishEvent,
    faultPreparedEvent,
    faultUnpartitionedEvent,
    handOffEvent,
    startWorkerEvent,
    replayStepEvent,
    fullImportReconciledEvent,
    settleClaimsEvent,
    confirmRecoveryLeasesEvent,
    finishIndexRebuildEvent,
    markImportBrokenEvent,
    workerExitEvent
  ]
  queries := [
    canSettleClaimsQuery,
    canReconcileIndexQuery,
    canStartWorkerQuery,
    servesRequestsQuery,
    leasesReadyQuery
  ]

end KanderFormal.Machines.BoardRecovery
