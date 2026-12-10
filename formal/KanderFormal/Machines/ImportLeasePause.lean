import KanderFormal.Semantics

/-! Stateless decision-table kernel for board import lease-clock pause guards
(`takeImportPause` and `pauseImportLeases` in
`internal/server/import_lease_pause.go`).

Every transition depends solely on event arguments (`params := []`), so
differential vector replay runs exhaustively at `depth := 1` over all 132 input
combinations (128 `projectPauseGate` + 4 `leaseExtendGate`). -/
namespace KanderFormal.Machines.ImportLeasePause

open KanderFormal

private def a (n : String) : Expr := .arg n
private def flag (n : String) : ArgDecl := ⟨n, .scalar .bool⟩
private def dec (v : String) : Expr := .enumLit "pauseDecision" v

/-- Project-level gate deciding whether `pauseImportLeases` may rewrite active
leases after a board import held `p.mu`. Any broken import, simulated crash,
non-positive hold duration, remaining `control/import-pending.json` (or read
error), or pending `serviceGroup` board transaction (or read error) forces
`skip` so recovery digests and staged lease bytes are never overwritten. -/
def projectPauseGateEvent : EventDecl where
  name := "projectPauseGate"
  args := [
    flag "importBroken",
    flag "crashed",
    flag "heldPositive",
    flag "importPending",
    flag "pendingErr",
    flag "serviceGroupPending",
    flag "serviceGroupErr"
  ]
  guard := .boolLit true
  assigns := [(
    "decision",
    .ite
      (.and (.not (a "importBroken"))
        (.and (.not (a "crashed"))
          (.and (a "heldPositive")
            (.and (.not (a "importPending"))
              (.and (.not (a "pendingErr"))
                (.and (.not (a "serviceGroupPending"))
                  (.not (a "serviceGroupErr"))))))))
      (dec "allow")
      (dec "skip")
  )]

/-- Per-lease gate deciding whether an individual lease may be shifted forward
by `+held`. Only leases that are active under their lease kernel's `Startup`
event AND had not yet expired before the import acquired `p.mu` (`expires.After(lockedAt)`)
are extended; leases already lapsed before the lock stay lapsed. -/
def leaseExtendGateEvent : EventDecl where
  name := "leaseExtendGate"
  args := [flag "startupActive", flag "expiresAfterLock"]
  guard := .boolLit true
  assigns := [(
    "decision",
    .ite (.and (a "startupActive") (a "expiresAfterLock"))
      (dec "allow")
      (dec "skip")
  )]

def importLeasePauseMachine : Machine where
  name := "importleasepause"
  enums := [⟨"pauseDecision", ["skip", "allow"]⟩]
  params := []
  fields := [⟨"decision", .scalar (.enum "pauseDecision"), enumV 0⟩]
  events := [projectPauseGateEvent, leaseExtendGateEvent]
  queries := []

end KanderFormal.Machines.ImportLeasePause
