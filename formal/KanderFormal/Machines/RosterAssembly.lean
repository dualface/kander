import KanderFormal.Semantics

/-! Bounded transport for a complete roster. Index and identity comparisons
refer to the persisted upload, under its project lock. -/
namespace KanderFormal.Machines.RosterAssembly
open KanderFormal

def limit : Nat := 256
private def count (n : String) : ArgDecl := ⟨n, .scalar (.nat "maxCount")⟩
private def all (xs : List Expr) : Expr := xs.foldr .and (.boolLit true)
private def flags (name : String) (xs : List String) : EventDecl :=
  ⟨name, xs.map (fun n => ⟨n, .scalar .bool⟩), all (xs.map .arg), []⟩

def rosterAssemblyMachine : Machine where
  name := "rosterassembly"
  enums := []
  params := ["maxCount"]
  fields := []
  events := [
    ⟨"partSize", [count "members", count "edges"], all [
      .cmp .le (.arg "members") (.natLit limit), .cmp .le (.arg "edges") (.natLit limit),
      .or (.cmp .gt (.arg "members") (.natLit 0)) (.cmp .gt (.arg "edges") (.natLit 0))], []⟩,
    flags "sameSubject" ["group", "client", "execution", "actor", "generation", "count"],
    flags "append" ["nextIndex", "inRange", "ordered"],
    flags "repeat" ["stored", "identical"],
    flags "ready" ["stored", "nonempty", "complete"],
    flags "partBinding" ["index", "count", "subject"],
    flags "material" ["digest"],
    flags "refresh" ["unclaimed", "target", "revision", "generation", "members"],
    flags "confirmReplay" ["published", "observed", "ticket", "material"],
    flags "claim" ["digest", "subject"],
    flags "receiptRef" ["target", "execution", "generation", "revision"],
    flags "receiptVersion" ["target", "execution", "generation", "revision"],
    flags "receiptOriginal" ["present", "integrated", "delivery", "member"],
    ⟨"publicationPage", ["size", "inRange", "last", "full"].map (fun n => ⟨n, .scalar .bool⟩),
      all [.arg "size", .arg "inRange", .or (.arg "last") (.arg "full")], []⟩,
    flags "quota" ["partsInBound", "dirsInBound", "bytesInBound"]]
  queries := []

end KanderFormal.Machines.RosterAssembly
