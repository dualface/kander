import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ClientProjectChange

namespace KanderFormal.Registry

def projectChangeEvents : List Event :=
  let t := boolV true
  let x := boolV false
  [ ⟨"inspect", [enumV 1, t, t, t, t, t]⟩,
    ⟨"inspect", [enumV 2, t, t, t, t, t]⟩,
    ⟨"inspect", [enumV 0, t, t, t, t, t]⟩,
    ⟨"inspect", [enumV 1, x, t, t, t, t]⟩,
    ⟨"inspect", [enumV 1, t, x, t, t, t]⟩,
    ⟨"inspect", [enumV 1, t, t, x, t, t]⟩,
    ⟨"inspect", [enumV 1, t, t, t, x, t]⟩,
    ⟨"inspect", [enumV 1, t, t, t, t, x]⟩,
    ⟨"verifySameServer", [t, t, t]⟩,
    ⟨"verifySameServer", [x, t, t]⟩,
    ⟨"verifySameServer", [t, x, t]⟩,
    ⟨"verifySameServer", [t, t, x]⟩,
    ⟨"verifyCrossServer", [enumV 0, t, t, enumV 1, enumV 0]⟩,
    ⟨"verifyCrossServer", [enumV 0, t, t, enumV 1, enumV 1]⟩,
    ⟨"verifyCrossServer", [enumV 1, t, t, enumV 0, enumV 1]⟩,
    ⟨"verifyCrossServer", [enumV 1, t, t, enumV 1, enumV 0]⟩,
    ⟨"verifyCrossServer", [enumV 2, t, t, enumV 1, enumV 1]⟩,
    ⟨"verifyCrossServer", [enumV 0, x, t, enumV 1, enumV 1]⟩,
    ⟨"verifyCrossServer", [enumV 0, t, x, enumV 1, enumV 1]⟩,
    ⟨"verifyCrossServer", [enumV 0, t, t, enumV 0, enumV 0]⟩,
    ⟨"verifyCrossServer", [enumV 1, t, t, enumV 0, enumV 0]⟩,
    ⟨"verifyCrossServer", [enumV 0, t, t, enumV 2, enumV 1]⟩,
    ⟨"verifyCrossServer", [enumV 0, t, t, enumV 1, enumV 2]⟩,
    ⟨"unchanged", [t]⟩,
    ⟨"unchanged", [x]⟩,
    ⟨"prompt", [t, x]⟩,
    ⟨"prompt", [x, t]⟩,
    ⟨"prompt", [x, x]⟩,
    ⟨"confirm", [t, t]⟩,
    ⟨"confirm", [x, t]⟩,
    ⟨"confirm", [t, x]⟩,
    ⟨"beginServerWrite", [t, t, t]⟩,
    ⟨"beginServerWrite", [x, t, t]⟩,
    ⟨"beginServerWrite", [t, x, t]⟩,
    ⟨"beginServerWrite", [t, t, x]⟩,
    ⟨"serverCommit", [t]⟩,
    ⟨"serverCommit", [x]⟩,
    ⟨"beginLocalWrite", [t, t, t]⟩,
    ⟨"beginLocalWrite", [x, t, t]⟩,
    ⟨"beginLocalWrite", [t, x, t]⟩,
    ⟨"beginLocalWrite", [t, t, x]⟩,
    ⟨"finishLocalWrite", [t]⟩,
    ⟨"finishLocalWrite", [x]⟩,
    ⟨"resetAfterFailure", [t]⟩,
    ⟨"resetAfterFailure", [x]⟩ ]

def projectChangeTraces : List (List Event) :=
  let t := boolV true
  let x := boolV false
  let insLocal : Event := ⟨"inspect", [enumV 1, t, t, t, t, t]⟩
  let insServer : Event := ⟨"inspect", [enumV 2, t, t, t, t, t]⟩
  let vSame : Event := ⟨"verifySameServer", [t, t, t]⟩
  let vCrossRead : Event := ⟨"verifyCrossServer", [enumV 0, t, t, enumV 1, enumV 1]⟩
  let vCrossOffEpoch : Event := ⟨"verifyCrossServer", [enumV 1, t, t, enumV 0, enumV 1]⟩
  let vCrossOffCreated : Event := ⟨"verifyCrossServer", [enumV 1, t, t, enumV 1, enumV 0]⟩
  let promptYes : Event := ⟨"prompt", [t, x]⟩
  let promptTerm : Event := ⟨"prompt", [x, t]⟩
  let confirmOk : Event := ⟨"confirm", [t, t]⟩
  let srvBegin : Event := ⟨"beginServerWrite", [t, t, t]⟩
  let srvCommit : Event := ⟨"serverCommit", [t]⟩
  let locBegin : Event := ⟨"beginLocalWrite", [t, t, t]⟩
  let locOk : Event := ⟨"finishLocalWrite", [t]⟩
  let locFail : Event := ⟨"finishLocalWrite", [x]⟩
  let resetOk : Event := ⟨"resetAfterFailure", [t]⟩
  [ [insLocal, vSame, ⟨"unchanged", [t]⟩, locBegin],
    [insLocal, vSame, promptTerm, confirmOk, srvBegin, locBegin, locOk],
    [insLocal, vCrossRead, promptYes, confirmOk, locBegin, locOk],
    [insLocal, vCrossOffEpoch, promptYes, confirmOk, locBegin, locOk],
    [insLocal, vCrossOffCreated, promptYes, confirmOk, locBegin, locOk],
    [insLocal, vSame, promptYes, confirmOk,
      ⟨"beginLocalWrite", [x, t, t]⟩, ⟨"beginLocalWrite", [t, x, t]⟩, ⟨"beginLocalWrite", [t, t, x]⟩,
      locBegin, locFail, locBegin, ⟨"resetAfterFailure", [x]⟩, resetOk,
      insLocal, vSame, promptYes, confirmOk, locBegin, locOk],
    [insServer, vSame, promptYes, confirmOk, locBegin, srvBegin,
      ⟨"serverCommit", [x]⟩, locBegin, srvCommit, locBegin, locOk],
    [insServer, vSame, promptYes, confirmOk, srvBegin, srvCommit,
      ⟨"beginLocalWrite", [t, x, t]⟩, locBegin, locFail, srvBegin, locBegin, resetOk,
      insLocal, vSame, promptYes, confirmOk, locBegin, locOk] ]

def clientProjectChangeEntries : List Entry := [
  { machine := Machines.ClientProjectChange.clientProjectChangeMachine
    source := "KanderFormal/Machines/ClientProjectChange.lean"
    vectors := {
      depth := 4,
      paramSets := [[]],
      natDomain := [],
      events := projectChangeEvents,
      traces := projectChangeTraces
    }
    theorems := Proofs.ClientProjectChange.audited }
]

end KanderFormal.Registry
