import KanderFormal.Semantics

/-! Client review publication. A route is one attempt. Durable history and
material are observed anew on each retry under their respective locks. -/
namespace KanderFormal.Machines.ClientPublicationRoute

open KanderFormal

def flags (ns : List String) : List ArgDecl := ns.map fun n => ⟨n, .scalar .bool⟩
def a (name : String) := Expr.arg name
def phase (name : String) := Expr.enumLit "phase" name
def atPhase (name : String) := Expr.cmp .eq (.field "phase") (phase name)
def route (name : String) (args : List String) (guard next : Expr) : EventDecl :=
  ⟨name, flags args, guard, [("phase", next)]⟩
def openRoute := Expr.or (atPhase "initial") (atPhase "eligible")

/-- A stale proof goes to the server for its takeover refusal. A coordinator
without the current credential goes through the normal publication path,
except on a holder-only disposition. Rechecking a saved single-member result
can still redirect to a current direct holder. -/
def single := route "single" ["direct", "coordinator", "stale", "disposition"] openRoute
  (.ite (a "direct") (phase "direct")
    (.ite (.and (a "coordinator") (.not (a "disposition"))) (phase "eligible")
      (.ite (a "stale") (phase "direct") (phase "denied"))))
def replay := route "replay" [] openRoute (phase "replayed")
def choose := route "choose" ["coordinator"] openRoute
  (.ite (a "coordinator") (phase "coordinator") (phase "joint"))
def freeze := route "freeze" [] (atPhase "joint") (phase "frozen")
def record := route "record" [] (atPhase "frozen") (phase "recorded")
def prepare := route "prepare" ["published"] (atPhase "recorded")
  (.ite (a "published") (phase "replayed") (phase "prepared"))
def member := route "member" ["pending"] (.or (atPhase "prepared") (atPhase "waiting"))
  (.ite (a "pending") (phase "waiting") (.field "phase"))
def canSubmit : QueryDecl := ⟨"canSubmit", .base .bool, atPhase "prepared"⟩

def publicationRoute : Machine where
  name := "clientpublicationroute"
  enums := [⟨"phase", ["initial", "eligible", "direct", "denied", "replayed", "coordinator",
    "joint", "frozen", "recorded", "prepared", "waiting"]⟩]
  params := []
  fields := [⟨"phase", .scalar (.enum "phase"), enumV 0⟩]
  events := [single, replay, choose, freeze, record, prepare, member]
  queries := [canSubmit]

/-- Each decision overwrites the result. No observation grants authority
to a later call. The history count is the length before a possible append. -/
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
def duplicate := check "duplicate" ["review", "sameGeneration", "superseded", "namesPublication"]
  (allow (.and (a "review") (.and (a "sameGeneration")
    (.and (.not (a "superseded")) (a "namesPublication")))))
def approval := check "approval" ["found", "sameDigest", "sameRevision", "sameGeneration"]
  (allow (.and (a "found") (.and (a "sameDigest") (.and (a "sameRevision") (a "sameGeneration")))))
def confirmation := check "confirmation" ["current", "approved"]
  (.ite (a "current") (result "confirm") (.ite (a "approved") (result "skip") (result "ask")))
def holder := check "holder" ["found", "lost", "sameGeneration"]
  (allow (.and (a "found") (.and (.not (a "lost")) (a "sameGeneration"))))
def live := check "live" ["active", "standing"]
  (.ite (a "active") (allow (a "standing")) (result "skip"))
def current := check "current" ["standing", "sameRevision", "sameGeneration"]
  (allow (.and (a "standing") (.and (a "sameRevision") (a "sameGeneration"))))
def abandon := check "abandon" ["holder", "coordinator"]
  (allow (.or (a "holder") (a "coordinator")))
def recheck := check "recheck" ["released", "single", "sameMember"]
  (allow (.and (.not (a "released")) (.and (a "single") (a "sameMember"))))
def confirmTarget := check "confirmTarget" ["available", "member"]
  (.ite (a "available") (.ite (a "member") (result "confirm") (result "skip")) (result "deny"))

def checks : Machine where
  name := "clientpublicationchecks"
  enums := [⟨"result", ["deny", "allow", "reuse", "append", "freeze", "replay", "skip", "confirm", "ask"]⟩]
  params := ["limit"]
  fields := [⟨"result", .scalar (.enum "result"), enumV 0⟩]
  events := [history, material, legacy, candidate, duplicate, approval, confirmation, holder, live,
    current, abandon, recheck, confirmTarget]
  queries := []

end KanderFormal.Machines.ClientPublicationRoute
