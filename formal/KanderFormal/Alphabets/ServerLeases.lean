import KanderFormal.Semantics

namespace KanderFormal.Registry

def serverEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let g (n : Nat) : List Val := [natV n, natV n]
  [ ⟨"claim", [t]⟩, ⟨"claim", [x]⟩, ⟨"renew", g 1⟩, ⟨"renew", g 0⟩, ⟨"write", g 1 ++ [x]⟩, ⟨"write", g 2 ++ [x]⟩,
    ⟨"write", g 0 ++ [t]⟩, ⟨"write", [natV 0, natV 1, t]⟩,
    ⟨"leave", g 1 ++ [x]⟩, ⟨"leave", g 0 ++ [t]⟩, ⟨"leave", g 1 ++ [t]⟩, ⟨"release", g 1⟩, ⟨"rollback", g 1⟩,
    ⟨"takeover", [natV 1, t, x] ++ g 0⟩, ⟨"takeover", [natV 1, t, t] ++ g 1⟩,
    ⟨"takeover", [natV 0, t, x] ++ g 0⟩, ⟨"takeover", [natV 2, t, x] ++ g 0⟩,
    ⟨"expire", []⟩, ⟨"pending", [t]⟩, ⟨"pending", [x]⟩, ⟨"reconcile", [t]⟩, ⟨"reconcile", [x]⟩,
    ⟨"startup", []⟩, ⟨"standing", [natV 1]⟩, ⟨"standing", [natV 2]⟩ ]

end KanderFormal.Registry
