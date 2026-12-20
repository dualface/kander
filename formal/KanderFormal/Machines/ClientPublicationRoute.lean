import KanderFormal.Semantics

namespace KanderFormal.Machines.ClientPublicationRoute

open KanderFormal

def flags (ns : List String) : List ArgDecl := ns.map fun n => ⟨n, .scalar .bool⟩
def a (name : String) := Expr.arg name
def phase (name : String) := Expr.enumLit "phase" name
def atPhase (name : String) := Expr.cmp .eq (.field "phase") (phase name)
def route (name : String) (args : List String) (guard next : Expr) : EventDecl :=
  ⟨name, flags args, guard, [("phase", next)]⟩

def single := route "single" ["direct", "stale"] (atPhase "initial")
  (.ite (.or (a "direct") (a "stale")) (phase "direct") (phase "denied"))
def replay := route "replay" [] (atPhase "initial") (phase "replayed")

def publicationRoute : Machine where
  name := "clientpublicationroute"
  enums := [⟨"phase", ["initial", "direct", "denied", "replayed"]⟩]
  params := []
  fields := [⟨"phase", .scalar (.enum "phase"), enumV 0⟩]
  events := [single, replay]
  queries := []

def result (name : String) := Expr.enumLit "result" name
def check (name : String) (args : List String) (choice : Expr) : EventDecl :=
  ⟨name, flags args, .boolLit true, [("result", choice)]⟩
def allow (p : Expr) := Expr.ite p (result "allow") (result "deny")

def history : EventDecl :=
  ⟨"history", ⟨"count", .scalar (.nat "limit")⟩ :: flags ["locked", "valid", "add", "present"],
    .and (a "locked") (a "valid"),
    [("result", .ite (.and (a "add") (.not (a "present")))
      (.ite (.cmp .lt (a "count") (.param "limit")) (result "append") (result "deny"))
      (result "reuse"))]⟩
def material := check "material" ["locked", "found", "same"]
  (.ite (a "locked") (.ite (a "found") (.ite (a "same") (result "reuse") (result "deny"))
    (result "freeze")) (result "deny"))
def legacy := check "legacy" ["hit", "prepare", "recorded"]
  (allow (.and (.not (a "hit")) (.and (a "prepare") (a "recorded"))))
def candidate := check "candidate" ["sameOperation", "sameMaterial", "published"]
  (.ite (.and (a "sameOperation") (a "sameMaterial"))
    (.ite (a "published") (result "replay") (result "skip")) (result "deny"))
def approval := check "approval" ["found", "sameDigest", "sameRevision", "sameGeneration"]
  (allow (.and (a "found") (.and (a "sameDigest") (.and (a "sameRevision") (a "sameGeneration")))))
def live := check "live" ["active", "standing"]
  (.ite (a "active") (allow (a "standing")) (result "skip"))
def current := check "current" ["standing", "sameRevision", "sameGeneration"]
  (allow (.and (a "standing") (.and (a "sameRevision") (a "sameGeneration"))))
def recheck := check "recheck" ["released", "single", "sameMember"]
  (allow (.and (.not (a "released")) (.and (a "single") (a "sameMember"))))
def confirmTarget := check "confirmTarget" ["available", "member"]
  (.ite (a "available") (.ite (a "member") (result "confirm") (result "skip")) (result "deny"))

def checks : Machine where
  name := "clientpublicationchecks"
  enums := [⟨"result", ["deny", "allow", "reuse", "append", "freeze", "replay", "skip", "confirm"]⟩]
  params := ["limit"]
  fields := [⟨"result", .scalar (.enum "result"), enumV 0⟩]
  events := [history, material, legacy, candidate, approval, live,
    current, recheck, confirmTarget]
  queries := []

end KanderFormal.Machines.ClientPublicationRoute
