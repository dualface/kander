import KanderFormal.Semantics

/-! The two locks are already held in role order. New pairs authorize
both roles before preparing either. One existing role can only be
settled through recovery, never used to start a combined process. -/
namespace KanderFormal.Machines.ClientReviewPair
open KanderFormal

def phases : List String :=
  ["locked", "absent", "firstAuthorized", "bothAuthorized", "firstPrepared", "bothPrepared", "replaying", "firstOnly", "secondOnly", "recovering", "launching", "settled"]

def inPhase : List String → Expr
  | [] => .boolLit false
  | x :: xs => .or (.cmp .eq (.field "phase") (.enumLit "phase" x)) (inPhase xs)

def edge (name : String) (before : List String) (after : Option String)
    (args : List String) (guard : Expr) : EventDecl where
  name := name
  args := args.map fun n => { name := n, ty := .scalar .bool }
  guard := .and (inPhase before) guard
  assigns := match after with
    | some target => [("phase", .enumLit "phase" target)]
    | none => []

def startEvent :=
  edge "start" ["locked"] (some "absent") ["first", "second"]
    (.and (.not (.arg "first")) (.not (.arg "second")))

def bothEvent :=
  edge "both" ["locked"] (some "replaying") ["first", "second"]
    (.and (.arg "first") (.arg "second"))

def loneFirstEvent :=
  edge "loneFirst" ["locked"] (some "firstOnly") ["first", "second"]
    (.and (.arg "first") (.not (.arg "second")))

def loneSecondEvent :=
  edge "loneSecond" ["locked"] (some "secondOnly") ["first", "second"]
    (.and (.not (.arg "first")) (.arg "second"))

def authorizeFirstEvent :=
  edge "authorizeFirst" ["absent"] (some "firstAuthorized") ["authorized"]
    (.arg "authorized")

def authorizeSecondEvent :=
  edge "authorizeSecond" ["firstAuthorized"] (some "bothAuthorized") ["authorized"]
    (.arg "authorized")

def prepareFirstEvent :=
  edge "prepareFirst" ["bothAuthorized"] (some "firstPrepared") ["fresh", "matching"]
    (.and (.arg "fresh") (.arg "matching"))

def prepareSecondEvent :=
  edge "prepareSecond" ["firstPrepared"] (some "bothPrepared") ["fresh", "matching"]
    (.and (.arg "fresh") (.arg "matching"))

def launchEvent :=
  edge "launch" ["bothPrepared"] (some "launching") ["bothReady"]
    (.arg "bothReady")

def replayEvent :=
  edge "replay" ["replaying"] (some "settled") ["freshFirst", "freshSecond"]
    (.and (.not (.arg "freshFirst")) (.not (.arg "freshSecond")))

def recoverEvent :=
  edge "recover" ["firstPrepared", "firstOnly", "secondOnly"] (some "recovering") ["matching", "unfinished", "unpublished", "independent"]
    (.and (.arg "matching") (.or (.arg "unfinished") (.or (.arg "unpublished") (.arg "independent"))))

def retireEvent :=
  edge "retire" ["recovering"] (some "settled") ["fresh", "matching"]
    (.and (.not (.arg "fresh")) (.arg "matching"))

def clientReviewPairMachine : Machine where
  name := "clientreviewpair"
  enums := [{ name := "phase", ctors := phases }]
  params := []
  fields := [{ name := "phase", ty := .scalar (.enum "phase"), init := enumV 0 }]
  events := [
    startEvent,
    bothEvent,
    loneFirstEvent,
    loneSecondEvent,
    authorizeFirstEvent,
    authorizeSecondEvent,
    prepareFirstEvent,
    prepareSecondEvent,
    launchEvent,
    replayEvent,
    recoverEvent,
    retireEvent]
  queries := []

end KanderFormal.Machines.ClientReviewPair
