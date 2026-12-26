import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ProjectRename
import KanderFormal.Proofs.ProjectRenameRecovery
import KanderFormal.Proofs.ProjectRenameJournal
import KanderFormal.Proofs.ProjectRenameRegistryWrite

namespace KanderFormal.Registry

namespace ProjectRenameAlphabet

def t := boolV true
def x := boolV false
def e := enumV

def init : Event := ⟨"registerInit", []⟩
def check : Event := ⟨"renameCheck", [t, t, t, x, x, e 0, x, x, x, x, t]⟩
def checkSame : Event := ⟨"renameCheck", [t, t, t, t, t, e 2, t, t, t, t, x]⟩
def noop : Event := ⟨"renameNoop", [t, t, t]⟩
def begin_ : Event := ⟨"renameBegin", [t, t, t, x, e 0, x, x, x, x, t]⟩
def commit : Event := ⟨"renameCommit", []⟩
def finish : Event := ⟨"renameFinish", []⟩
def void : Event := ⟨"renameVoid", []⟩
def voidFailed : Event := ⟨"renameVoidFailed", []⟩
def recover : Event := ⟨"recoverOpen", []⟩
def applied : Event := ⟨"checkApplied", [t]⟩
def appliedOther : Event := ⟨"checkApplied", [x]⟩

def events : List Event := [
  init,
  check,
  checkSame,
  ⟨"renameCheck", [x, t, t, t, x, e 0, x, x, x, x, t]⟩,
  ⟨"renameCheck", [t, x, t, t, x, e 0, x, x, x, x, t]⟩,
  ⟨"renameCheck", [t, t, x, t, x, e 0, x, x, x, x, t]⟩,
  ⟨"renameCheck", [t, t, t, x, t, e 0, x, x, x, x, t]⟩,
  ⟨"renameCheck", [t, t, t, x, x, e 1, x, x, x, x, t]⟩,
  ⟨"renameCheck", [t, t, t, x, x, e 2, x, x, x, x, t]⟩,
  ⟨"renameCheck", [t, t, t, x, x, e 0, t, x, x, x, t]⟩,
  ⟨"renameCheck", [t, t, t, x, x, e 0, x, t, x, x, t]⟩,
  ⟨"renameCheck", [t, t, t, x, x, e 0, x, x, t, x, t]⟩,
  ⟨"renameCheck", [t, t, t, x, x, e 0, x, x, x, t, t]⟩,
  ⟨"renameCheck", [t, t, t, x, x, e 0, x, x, x, x, x]⟩,
  noop,
  ⟨"renameNoop", [x, t, t]⟩,
  ⟨"renameNoop", [t, x, t]⟩,
  ⟨"renameNoop", [t, t, x]⟩,
  begin_,
  ⟨"renameBegin", [x, t, t, x, e 0, x, x, x, x, t]⟩,
  ⟨"renameBegin", [t, x, t, x, e 0, x, x, x, x, t]⟩,
  ⟨"renameBegin", [t, t, x, x, e 0, x, x, x, x, t]⟩,
  ⟨"renameBegin", [t, t, t, t, e 0, x, x, x, x, t]⟩,
  ⟨"renameBegin", [t, t, t, x, e 1, x, x, x, x, t]⟩,
  ⟨"renameBegin", [t, t, t, x, e 2, x, x, x, x, t]⟩,
  ⟨"renameBegin", [t, t, t, x, e 0, t, x, x, x, t]⟩,
  ⟨"renameBegin", [t, t, t, x, e 0, x, t, x, x, t]⟩,
  ⟨"renameBegin", [t, t, t, x, e 0, x, x, t, x, t]⟩,
  ⟨"renameBegin", [t, t, t, x, e 0, x, x, x, t, t]⟩,
  ⟨"renameBegin", [t, t, t, x, e 0, x, x, x, x, x]⟩,
  commit,
  finish,
  void,
  voidFailed,
  recover,
  applied,
  appliedOther
]

def traces : List (List Event) := [
  [init, check, begin_, commit, finish, applied, appliedOther, noop, checkSame, check,
    begin_, commit, finish, applied, check, begin_, checkSame, noop],
  [init, begin_, voidFailed, check, checkSame, noop, begin_, commit, finish, void, voidFailed,
    applied, recover, applied, begin_, commit, recover, applied, noop],
  [init, begin_, recover, applied, begin_, void, applied, begin_, commit, finish, applied, recover, applied]
]

end ProjectRenameAlphabet

def projectRenameEntries : List Entry := [
  { machine := Machines.ProjectRename.projectRenameMachine
    source := "KanderFormal/Machines/ProjectRename.lean"
    vectors := {
      depth := 4
      paramSets := [[("maxRev", 1)], [("maxRev", 2)]]
      natDomain := []
      events := ProjectRenameAlphabet.events
      traces := ProjectRenameAlphabet.traces
    }
    theorems := Proofs.ProjectRename.audited ++ Proofs.ProjectRenameRecovery.audited ++
      Proofs.ProjectRenameJournal.audited ++ Proofs.ProjectRenameRegistryWrite.audited }
]

end KanderFormal.Registry
