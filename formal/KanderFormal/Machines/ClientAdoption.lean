import KanderFormal.Semantics

/-!
An adoption reconstructs its first missing write from the current pane,
server and credential. A coordinator recovery reconstructs a frozen call
from the locked journal. Signal decisions use an independent fresh state
for each mutex-protected observation.
-/
namespace KanderFormal.Machines.ClientAdoption

open KanderFormal

def arg (name : String) : Expr := .arg name
def phase (name : String) : Expr := .enumLit "protocolPhase" name
def atPhase (name : String) : Expr := .cmp .eq (.field "phase") (phase name)
def event (name : String) (args : List String) (guard : Expr) (next : Option Expr := none) : EventDecl where
  name := name
  args := args.map fun n => ⟨n, .scalar .bool⟩
  guard := guard
  assigns := match next with
    | some dst => [("phase", dst)]
    | none => []

def holder := event "holder" ["found", "lost"]
  (.and (arg "found") (.not (arg "lost")))

def unfinished := event "unfinished" ["declared", "unfinishedStart"]
  (.and (.not (arg "declared")) (arg "unfinishedStart"))

def identify := event "identify" ["sessionKnown", "windowSame", "sessionSame", "reconcilable"]
  (.and (atPhase "fresh") (.and (arg "sessionKnown") (.and (arg "windowSame") (.or (arg "sessionSame") (arg
    "reconcilable")))))
  (some (phase "identified"))

def observe := event "observe" ["alive", "unmarked"]
  (.and (atPhase "identified") (.or (arg "alive") (arg "unmarked")))
  (some (phase "observed"))

def withoutPane := event "withoutPane" ["behind"]
  (.and (atPhase "observed") (.not (arg "behind")))
  (some (phase "checked"))

def candidate := event "candidate" ["unique", "nonempty"]
  (.and (arg "unique") (arg "nonempty"))

def inspectPane := event "inspectPane" ["empty", "markerSame", "bare", "behind"]
  (.and (atPhase "observed") (.or (.and (arg "empty") (.and (.not (arg "markerSame")) (.not (arg "behind"))))
    (.and (.not (arg "empty")) (.and (arg "markerSame") (.not (.and (arg "bare") (arg "behind")))))))
  (some (.ite (arg "empty") (.ite (arg "bare") (phase "markerBare") (phase "markerKnown")) (.ite (arg "bare")
    (phase "session") (.ite (arg "behind") (phase "credential") (phase "checked")))))

def verifySession := event "verifySession" ["record", "status", "card", "revision", "owner", "sessionSame",
    "windowSame", "before"]
  (.and (arg "record") (.and (arg "status") (.and (arg "card") (.and (.or (.not (arg "before")) (arg
    "revision")) (.and (arg "owner") (.and (arg "sessionSame") (arg "windowSame")))))))

def paneMarker := event "paneMarker" ["bare"]
  (.or (.and (atPhase "markerBare") (arg "bare")) (.and (atPhase "markerKnown") (.not (arg "bare"))))
  (some (.ite (arg "bare") (phase "session") (phase "repaired")))

def serverSession := event "serverSession" []
  (atPhase "session")
  (some (phase "credential"))

def localCredential := event "localCredential" []
  (atPhase "credential")
  (some (phase "repaired"))

def recheck := event "recheck" []
  (atPhase "repaired")
  (some (phase "checked"))

def serverAdopt := event "serverAdopt" ["alive"]
  (.and (atPhase "checked") (arg "alive"))
  (some (phase "adopted"))

def member := event "member" ["active", "missing", "lost", "lapsed", "released"]
  (atPhase "fresh")
  (some (.ite (arg "active") (.ite (.or (arg "missing") (.or (arg "lost") (.or (arg "lapsed") (arg
    "released")))) (phase "lostMember") (phase "heldMember")) (phase "finishedMember")))

def memberCredential := event "memberCredential" ["own", "found", "lost", "generation", "execution"]
  (.and (atPhase "heldMember") (.and (arg "own") (.and (arg "found") (.and (.not (arg "lost")) (.and (arg
    "generation") (arg "execution"))))))
  (some (phase "provenMember"))

def memberStop := event "memberStop" ["stopped"]
  (.and (atPhase "provenMember") (arg "stopped"))
  (some (phase "stoppedMember"))

def memberRevision := event "memberRevision" ["same"]
  (.and (atPhase "stoppedMember") (arg "same"))
  (some (phase "eligible"))

def authority := event "authority" []
  (.or (atPhase "eligible") (.or (atPhase "lostMember") (atPhase "finishedMember")))

def beginRecovery := event "beginRecovery" ["absent", "preparedOnly", "priorFailure", "payload", "hasResult"]
  (.and (atPhase "fresh") (.or (.and (.or (arg "absent") (arg "preparedOnly")) (.not (arg "payload"))) (.and
    (arg "priorFailure") (.and (arg "payload") (.not (arg "hasResult"))))))
  (some (phase "prepared"))

def validCall := event "validCall" ["schema", "key", "same", "execution"]
  (.and (arg "schema") (.and (arg "key") (.and (arg "same") (arg "execution"))))

def loadRecovery := event "loadRecovery" ["frozen", "done", "valid", "hasResult"]
  (.and (atPhase "fresh") (.and (arg "valid") (.or (.and (arg "frozen") (.and (.not (arg "done")) (.not (arg
    "hasResult")))) (.and (arg "done") (.and (.not (arg "frozen")) (arg "hasResult"))))))
  (some (.ite (arg "done") (phase "complete") (phase "pending")))

def freeze := event "freeze" []
  (atPhase "prepared")
  (some (phase "pending"))

def dispatch := event "dispatch" []
  (atPhase "pending")
  (some (phase "sent"))

def outcome := event "outcome" ["success", "known"]
  (.and (atPhase "sent") (.not (.and (arg "success") (arg "known"))))
  (some (.ite (arg "success") (phase "complete") (.ite (arg "known") (phase "failed") (phase "pending"))))

def signal := event "signal" ["finished", "foreground", "interrupt", "seen", "delivered"]
  (atPhase "fresh")
  (some (.ite (.or (arg "finished") (.and (arg "foreground") (arg "interrupt"))) (phase "ignored") (.ite (arg
    "seen") (phase "exitNow") (.ite (.not (arg "delivered")) (phase "stopping") (.ite (arg "foreground")
    (phase "silent") (phase "continuing"))))))

def checkpoint := event "checkpoint" ["delivered", "seen"]
  (.or (arg "delivered") (.not (arg "seen")))

def deliver := event "deliver" ["seen"]
  (.not (arg "seen"))

def cancellation := event "cancellation" ["interrupted", "unclaimed", "rolledBack", "released"]
  (.and (arg "interrupted") (.or (arg "unclaimed") (.or (arg "rolledBack") (arg "released"))))

def phases := ["fresh", "identified", "observed", "markerBare", "markerKnown", "session", "credential",
    "repaired", "checked", "adopted", "finishedMember", "lostMember", "heldMember", "stoppedMember",
    "eligible", "prepared", "pending", "sent", "failed", "complete", "ignored", "exitNow", "stopping",
    "continuing", "silent", "provenMember"]

def clientAdoptionMachine : Machine where
  name := "clientadoption"
  enums := [⟨"protocolPhase", phases⟩]
  params := []
  fields := [⟨"phase", .scalar (.enum "protocolPhase"), enumV 0⟩]
  events := [
    holder, unfinished, identify, observe, withoutPane, candidate, inspectPane, verifySession, paneMarker,
    serverSession, localCredential, recheck, serverAdopt, member, memberCredential, memberStop,
    memberRevision, authority, beginRecovery, validCall, loadRecovery, freeze, dispatch, outcome, signal,
    checkpoint, deliver, cancellation]
  queries := []

end KanderFormal.Machines.ClientAdoption
