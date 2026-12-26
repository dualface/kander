import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ProjectBinding
import KanderFormal.Proofs.ProjectBindingJournal
import KanderFormal.Proofs.ProjectBindingRegistryWrite

namespace KanderFormal.Registry

def projectBindingEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let e := enumV
  [
    ⟨"registerNew", [t, t, t, t, x, x, x, x, x, x, x]⟩,
    ⟨"registerNew", [t, t, t, t, x, t, x, x, x, x, x]⟩,
    ⟨"registerNew", [t, t, t, t, t, t, t, x, x, x, x]⟩,
    ⟨"registerNew", [t, t, t, t, t, t, x, x, x, x, x]⟩,
    ⟨"registerNew", [t, t, t, t, x, t, x, t, x, x, x]⟩,
    ⟨"registerExisting", [x, e 1, e 0, e 0, x, x, x, x]⟩,
    ⟨"registerExisting", [x, e 2, e 0, e 0, x, x, x, x]⟩,
    ⟨"registerExisting", [x, e 0, e 1, e 0, x, x, x, x]⟩,
    ⟨"registerExisting", [x, e 0, e 2, e 0, x, x, x, x]⟩,
    ⟨"registerExisting", [t, e 0, e 1, e 0, x, x, x, x]⟩,
    ⟨"registerExisting", [x, e 0, e 1, e 1, x, x, x, x]⟩,
    ⟨"registerExisting", [t, e 0, e 1, e 1, x, x, x, x]⟩,
    ⟨"registerExisting", [x, e 0, e 1, e 2, x, x, x, x]⟩,
    ⟨"registerExisting", [x, e 0, e 1, e 0, t, x, x, x]⟩,
    ⟨"registerExisting", [t, e 0, e 1, e 0, x, t, x, x]⟩,
    ⟨"registerExisting", [t, e 0, e 1, e 0, x, x, t, x]⟩,
    ⟨"registerExisting", [t, e 0, e 1, e 0, x, x, x, t]⟩,
    ⟨"registerExisting", [x, e 0, e 1, e 0, x, x, x, t]⟩,
    ⟨"commitFirstBind", [x]⟩,
    ⟨"commitFirstBind", [t]⟩,
    ⟨"rollbackFirstBind", []⟩,
    ⟨"rebindCheck", [t, t, t, x, e 0, x, x, x, x, t]⟩,
    ⟨"rebindCheck", [t, t, t, t, e 1, t, t, t, t, x]⟩,
    ⟨"rebindCheck", [t, t, x, x, e 0, x, x, x, x, t]⟩,
    ⟨"rebindCheck", [t, t, t, x, e 1, x, x, x, x, t]⟩,
    ⟨"rebindCheck", [t, t, t, x, e 0, x, x, x, x, x]⟩,
    ⟨"rebindCheck", [t, t, t, x, e 0, x, x, x, t, t]⟩,
    ⟨"rebindNoop", [t, t, t]⟩,
    ⟨"rebindBegin", [e 1, t, t, t, e 0, x, x, x, x, t]⟩,
    ⟨"rebindBegin", [e 2, t, t, t, e 0, x, x, x, x, t]⟩,
    ⟨"rebindBegin", [e 2, t, t, t, e 0, x, x, x, x, x]⟩,
    ⟨"rebindBegin", [e 2, t, t, t, e 1, x, x, x, x, t]⟩,
    ⟨"rebindBegin", [e 2, t, t, t, e 0, x, x, x, t, t]⟩,
    ⟨"rebindCommit", []⟩,
    ⟨"rebindFinish", []⟩,
    ⟨"rebindVoid", []⟩,
    ⟨"rebindVoidFailed", []⟩,
    ⟨"recoverOpen", []⟩,
    ⟨"checkApplied", [t]⟩,
    ⟨"checkApplied", [x]⟩,
    ⟨"allowStartHost", [t]⟩,
    ⟨"allowStartHost", [x]⟩
  ]

def projectBindingEntries : List Entry := [
  { machine := Machines.ProjectBinding.projectBindingMachine
    source := "KanderFormal/Machines/ProjectBinding.lean"
    vectors := {
      depth := 4
      paramSets := [[("maxRev", 1)], [("maxRev", 2)]]
      natDomain := []
      events := projectBindingEvents
    }
    theorems := Proofs.ProjectBinding.audited ++ Proofs.ProjectBindingRecovery.audited ++
      Proofs.ProjectBindingJournal.audited ++ Proofs.ProjectBindingRegistryWrite.audited }
]

end KanderFormal.Registry
