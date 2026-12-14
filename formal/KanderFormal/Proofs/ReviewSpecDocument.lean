import KanderFormal.Proofs.ReviewAdvanceEvidence

/-! The HTTP digest identifies the received bytes. The board can append
a CONTRACT_DECISIONS entry before storing those bytes. Keep the two
parts of that snapshot together and derive its digest on read. -/
namespace KanderFormal.Proofs.MultiTakeoverModel

/-- The model uses the new revision as the logical stamp of the decision.
Only the integration target changes in the frozen contract projection. -/
structure ContractDecision where
  stamp : Nat
  decision : String
  beforeTarget : String
  afterTarget : String
  deriving DecidableEq, Repr

/-- Parsed facts at the board boundary. Lines include the final empty
line of a terminated file. When assessment or legacy conversion rewrites
the submitted lines, the board supplies its validated LF result here.
The HTTP request still identifies the original bytes. -/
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

/-- Opaque positive key, caller attribution and holder digest. The
task/token generation pair represents the single claim token and proofs
represents the canonical multi-claim digest. The presented generation
header takes part in authorization but not in the receipt digest.
The final pair identifies the operation put:<task>:<path>. -/
abbrev ScopedKey := Nat × Nat × Nat × Nat × Nat × Nat × String

structure StoredSpec where
  normalized : Nat
  appended : Option ContractDecision
  deriving DecidableEq, Repr

/-- A symbolic encoding of the server-added record. The field delimiter
is outside the Unicode scalar range. Each digit is smaller than the radix. -/
def ContractDecision.digits (record : ContractDecision) : List Nat :=
  [toString record.stamp, record.decision, record.beforeTarget, record.afterTarget].flatMap
    fun field => field.toList.map Char.toNat ++ [0x110000]

private def extend (acc digit : Nat) := acc * 0x110001 + digit

/-- As in MemberEvidence, a natural number denotes a content digest.
The normalized identifier is retained when the board appends nothing.
The encoding models content identity under the collision-free digest
assumption. SHA-256 and JSON serialization remain external. -/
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
