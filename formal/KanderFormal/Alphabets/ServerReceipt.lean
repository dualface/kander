import KanderFormal.RegistryTypes
import KanderFormal.Proofs.ServerReceipt

namespace KanderFormal.Registry

open KanderFormal

def serverReceiptEvents : List Event :=
  let t := boolV true
  let f := boolV false
  let look (m : Nat) (kv skm odm : Bool) : Event :=
    ⟨"lookup", [enumV m, boolV kv, boolV skm, boolV odm]⟩
  [ look 0 true true true,
    look 0 false false true,
    look 0 true true false,
    look 1 true true true,
    look 1 true false true,
    look 1 true true false,
    ⟨"gateCheck", [t]⟩,
    ⟨"gateCheck", [f]⟩,
    ⟨"otherScopeWrite", []⟩,
    ⟨"finish", [f, t, enumV 0]⟩,
    ⟨"finish", [f, t, enumV 1]⟩,
    ⟨"finish", [f, t, enumV 2]⟩,
    ⟨"finish", [t, t, enumV 2]⟩,
    ⟨"finish", [t, f, enumV 0]⟩,
    ⟨"checkObservation", [t, t, t, t]⟩,
    ⟨"checkObservation", [t, f, t, t]⟩ ]

def serverReceiptEntries : List Entry := [
  { machine := Machines.ServerReceipt.serverReceiptMachine
    source := "KanderFormal/Machines/ServerReceipt.lean"
    vectors := { depth := 4, paramSets := [[("maxOps", 2)]], natDomain := [],
                 events := serverReceiptEvents }
    theorems := Proofs.ServerReceipt.audited }
]

end KanderFormal.Registry
