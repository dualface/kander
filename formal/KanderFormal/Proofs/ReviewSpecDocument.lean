import KanderFormal.Proofs.ReviewAdvanceEvidence

namespace KanderFormal.Proofs.MultiTakeoverModel

structure ContractDecision where
  stamp : Nat
  decision : String
  beforeTarget : String
  afterTarget : String
  deriving DecidableEq, Repr

structure BoardText where
  lines : List String
  crlf : Bool
  derived : Option (List String) := none
  deriving DecidableEq, Repr

def bodyID (lines : List String) (crlf : Bool) : Nat :=
  let text := String.intercalate (if crlf then "\r\n" else "\n") lines
  text.toList.foldl (fun n c => n * 0x110000 + c.toNat) 1

def BoardText.original (b : BoardText) := bodyID b.lines b.crlf

def BoardText.normalized (b : BoardText) (crlf : Bool) :=
  bodyID (b.derived.getD b.lines) crlf

abbrev ScopedKey := Nat × Nat × Nat × Nat × Nat × Nat × String

structure StoredSpec where
  normalized : Nat
  appended : Option ContractDecision
  deriving DecidableEq, Repr

def ContractDecision.digits (record : ContractDecision) : List Nat :=
  [toString record.stamp, record.decision, record.beforeTarget, record.afterTarget].flatMap
    fun field => field.toList.map Char.toNat ++ [0x110000]

private def extend (acc digit : Nat) := acc * 0x110001 + digit

def StoredSpec.digest (spec : StoredSpec) : Nat :=
  match spec.appended with
  | none => spec.normalized
  | some record => record.digits.foldl extend (spec.normalized + 1)

private theorem extend_bound (digits : List Nat) (start : Nat) :
    start ≤ digits.foldl extend start := by
  induction digits generalizing start with
  | nil => exact Nat.le_refl _
  | cons h t ih =>
    exact Nat.le_trans (by unfold extend; omega : start ≤ extend start h) (ih _)

theorem appended_digest_ne_normalized (received : Nat) (record : ContractDecision) :
    (StoredSpec.mk received (some record)).digest ≠ received :=
  Nat.ne_of_gt (extend_bound record.digits (received + 1))

end KanderFormal.Proofs.MultiTakeoverModel
