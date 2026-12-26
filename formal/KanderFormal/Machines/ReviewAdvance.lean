import KanderFormal.Semantics

/-! Evidence binding a review target change to its source, member deliveries,
foreign commits and a representable next resource revision. -/
namespace KanderFormal.Machines.ReviewAdvance
open KanderFormal

private def a := Expr.arg
private def guardEvent (name : String) (args : List String) (guard : Expr) : EventDecl :=
  { name, args := args.map fun n => ⟨n, .scalar .bool⟩, guard, assigns := [] }

def revisionWrite : EventDecl where
  name := "revisionWrite"
  args := [⟨"high", .scalar (.nat "maxWord")⟩, ⟨"low", .scalar (.nat "maxWord")⟩]
  guard := .or (.cmp .lt (.arg "high") (.param "maxWord")) (.cmp .lt (.arg "low") (.param "maxWord"))
  assigns := []

def reviewAdvanceMachine : Machine where
  name := "reviewadvance"
  params := ["maxWord"]
  enums := []
  fields := []
  events := [revisionWrite,
    guardEvent "advanceTarget" ["previous", "unchanged", "valid", "reason"]
      (.and (a "previous") (.and (.not (a "unchanged")) (.and (a "valid") (a "reason")))),
    guardEvent "memberDelivery" ["validCommit", "member"] (.and (a "validCommit") (a "member")),
    guardEvent "foreignAttribution" ["validCommit", "reason"] (.and (a "validCommit") (a "reason")),
    guardEvent "advanceHistory" ["matchesTarget", "reason"] (.and (a "matchesTarget") (a "reason"))]
  queries := []

end KanderFormal.Machines.ReviewAdvance
