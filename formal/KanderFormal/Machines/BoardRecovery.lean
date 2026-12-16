import KanderFormal.Semantics

namespace KanderFormal.Machines.BoardRecovery

open KanderFormal

def phaseLit (c : String) : Expr := .enumLit "projectPhase" c
def phaseIs (c : String) : Expr := .cmp .eq (.field "phase") (phaseLit c)
def boolArg (n : String) : ArgDecl := ⟨n, .scalar .bool⟩

def openSucceedEvent : EventDecl where
  name := "openSucceed"
  args := []
  guard := phaseIs "unopened"
  assigns := [("phase", phaseLit "ready")]

def openFailEvent : EventDecl where
  name := "openFail"
  args := [boolArg "offlineTarget"]
  guard := phaseIs "unopened"
  assigns := [("phase", .ite (.arg "offlineTarget") (phaseLit "openFailed") (phaseLit "unopened"))]

def reopenPublishEvent : EventDecl where
  name := "reopenPublish"
  args := [boolArg "closing"]
  guard := phaseIs "unopened"
  assigns := [("phase", .ite (.arg "closing") (phaseLit "unopened") (phaseLit "ready"))]

def servesRequestsQuery : QueryDecl where
  name := "servesRequests"
  ty := .base .bool
  body := phaseIs "ready"

def boardRecoveryMachine : Machine where
  name := "boardrecovery"
  enums := [⟨"projectPhase", ["unopened", "openFailed", "ready"]⟩]
  params := []
  fields := [⟨"phase", .scalar (.enum "projectPhase"), enumV 0⟩]
  events := [openSucceedEvent, openFailEvent, reopenPublishEvent]
  queries := [servesRequestsQuery]

end KanderFormal.Machines.BoardRecovery
