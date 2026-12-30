import KanderFormal.Semantics

namespace KanderFormal.Machines.ClientProjectChange

open KanderFormal

private def ph (name : String) : Expr := .enumLit "phase" name
private def md (name : String) : Expr := .enumLit "mode" name
private def os (name : String) : Expr := .enumLit "oldServer" name
private def ev (name : String) : Expr := .enumLit "evidence" name
private def atPhase (name : String) : Expr := .cmp .eq (.field "phase") (ph name)
private def atMode (name : String) : Expr := .cmp .eq (.field "mode") (md name)
private def a (name : String) : Expr := .arg name
private def boolArg (name : String) : ArgDecl := ⟨name, .scalar .bool⟩
private def enumArg (name e : String) : ArgDecl := ⟨name, .scalar (.enum e)⟩

def inspectEvent : EventDecl where
  name := "inspect"
  args := [
    enumArg "mode" "mode",
    boolArg "hasID",
    boolArg "compatible",
    boolArg "targetReadable",
    boolArg "idMatches",
    boolArg "nameValid"
  ]
  guard :=
    .and (atPhase "empty")
      (.and (.cmp .ne (a "mode") (md "none"))
        (.and (a "hasID")
          (.and (a "compatible")
            (.and (a "targetReadable")
              (.and (a "idMatches") (a "nameValid"))))))
  assigns := [
    ("phase", ph "inspected"),
    ("mode", a "mode")
  ]

def verifySameServerEvent : EventDecl where
  name := "verifySameServer"
  args := [
    boolArg "sameServer",
    boolArg "bindingMatches",
    boolArg "nameAllowed"
  ]
  guard :=
    .and (atPhase "inspected")
      (.and (a "sameServer")
        (.and (a "bindingMatches") (a "nameAllowed")))
  assigns := [("phase", ph "verified")]

def verifyCrossServerEvent : EventDecl where
  name := "verifyCrossServer"
  args := [
    enumArg "oldServer" "oldServer",
    boolArg "nameMatches",
    boolArg "bindingMatches",
    enumArg "createdEvidence" "evidence",
    enumArg "epochEvidence" "evidence"
  ]
  guard :=
    .and (atPhase "inspected")
      (.and (atMode "localSync")
        (.and (.cmp .ne (a "oldServer") (os "refused"))
          (.and (a "nameMatches")
            (.and (a "bindingMatches")
              (.and (.cmp .ne (a "createdEvidence") (ev "conflict"))
                (.and (.cmp .ne (a "epochEvidence") (ev "conflict"))
                  (.or (.cmp .eq (a "createdEvidence") (ev "matched"))
                    (.cmp .eq (a "epochEvidence") (ev "matched")))))))))
  assigns := [("phase", ph "verified")]

def unchangedEvent : EventDecl where
  name := "unchanged"
  args := [boolArg "alreadyAligned"]
  guard := .and (atPhase "verified") (a "alreadyAligned")
  assigns := [("phase", ph "unchanged")]

def promptEvent : EventDecl where
  name := "prompt"
  args := [boolArg "yes", boolArg "interactive"]
  guard := .and (atPhase "verified") (.or (a "yes") (a "interactive"))
  assigns := [("phase", ph "permitted")]

def confirmEvent : EventDecl where
  name := "confirm"
  args := [boolArg "confirmed", boolArg "notCancelled"]
  guard := .and (atPhase "permitted") (.and (a "confirmed") (a "notCancelled"))
  assigns := [("phase", ph "confirmed")]

def beginServerWriteEvent : EventDecl where
  name := "beginServerWrite"
  args := [boolArg "identityMatches", boolArg "baselineMatches", boolArg "notCancelled"]
  guard :=
    .and (atPhase "confirmed")
      (.and (atMode "serverThenLocal")
        (.and (a "identityMatches")
          (.and (a "baselineMatches") (a "notCancelled"))))
  assigns := [("phase", ph "serverWriting")]

def serverCommitEvent : EventDecl where
  name := "serverCommit"
  args := [boolArg "accepted"]
  guard := .and (atPhase "serverWriting") (a "accepted")
  assigns := [("phase", ph "serverCommitted")]

def beginLocalWriteEvent : EventDecl where
  name := "beginLocalWrite"
  args := [boolArg "identityMatches", boolArg "baselineMatches", boolArg "notCancelled"]
  guard :=
    .and
      (.or (.and (atPhase "confirmed") (atMode "localSync"))
        (.and (atPhase "serverCommitted") (atMode "serverThenLocal")))
      (.and (a "identityMatches")
        (.and (a "baselineMatches") (a "notCancelled")))
  assigns := [("phase", ph "localWriting")]

def finishLocalWriteEvent : EventDecl where
  name := "finishLocalWrite"
  args := [boolArg "succeeded"]
  guard := atPhase "localWriting"
  assigns := [("phase", .ite (a "succeeded") (ph "completed") (ph "localFailed"))]

def resetAfterFailureEvent : EventDecl where
  name := "resetAfterFailure"
  args := [boolArg "freshSnapshot"]
  guard := .and (atPhase "localFailed") (a "freshSnapshot")
  assigns := [
    ("phase", ph "empty"),
    ("mode", md "none")
  ]

def canWriteServerQuery : QueryDecl :=
  ⟨"canWriteServer", .base .bool, atPhase "serverWriting"⟩

def canWriteLocalQuery : QueryDecl :=
  ⟨"canWriteLocal", .base .bool, atPhase "localWriting"⟩

def needsFreshSnapshotQuery : QueryDecl :=
  ⟨"needsFreshSnapshot", .base .bool, atPhase "localFailed"⟩

def isSettledQuery : QueryDecl :=
  ⟨"isSettled", .base .bool, .or (atPhase "unchanged") (atPhase "completed")⟩

def clientProjectChangeMachine : Machine where
  name := "clientprojectchange"
  enums := [
    ⟨"phase", ["empty", "inspected", "verified", "unchanged", "permitted", "confirmed",
      "serverWriting", "serverCommitted", "localWriting", "completed", "localFailed"]⟩,
    ⟨"mode", ["none", "localSync", "serverThenLocal"]⟩,
    ⟨"oldServer", ["readable", "offline", "refused"]⟩,
    ⟨"evidence", ["absent", "matched", "conflict"]⟩
  ]
  params := []
  fields := [
    ⟨"phase", .scalar (.enum "phase"), enumV 0⟩,
    ⟨"mode", .scalar (.enum "mode"), enumV 0⟩
  ]
  events := [
    inspectEvent,
    verifySameServerEvent,
    verifyCrossServerEvent,
    unchangedEvent,
    promptEvent,
    confirmEvent,
    beginServerWriteEvent,
    serverCommitEvent,
    beginLocalWriteEvent,
    finishLocalWriteEvent,
    resetAfterFailureEvent
  ]
  queries := [
    canWriteServerQuery,
    canWriteLocalQuery,
    needsFreshSnapshotQuery,
    isSettledQuery
  ]

end KanderFormal.Machines.ClientProjectChange
