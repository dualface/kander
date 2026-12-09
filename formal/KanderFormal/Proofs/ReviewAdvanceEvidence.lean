import KanderFormal.Machines.ReviewAdvance
import KanderFormal.Obligations

/-! Values decoded from review JSON. A commit uses the board's lowercase
40/64-digit grammar. Go strings.TrimSpace uses Unicode White_Space. -/
namespace KanderFormal.Proofs.ReviewAdvanceEvidence

open KanderFormal Machines.ReviewAdvance

def accepts (name : String) (facts : List Bool) :=
  (run reviewAdvanceMachine (fun _ => 0) [] ⟨name, facts.map boolV⟩).2

theorem wellTyped : reviewAdvanceMachine.wellTyped = true := by decide

theorem reachable_inv {p : Params} {s : State} (h : Reachable reviewAdvanceMachine p s) :
    reviewAdvanceMachine.StateConforms p s :=
  (SafetyCert.mk _ (initial_conforms wellTyped)
    (fun _ _ _ _ ok hs => step_preserves_conforms ok hs)).reachable h

theorem advance_target (previous unchanged valid reason : Bool) :
    accepts "advanceTarget" [previous, unchanged, valid, reason] = (previous && !unchanged && valid && reason) := by
  cases previous <;> cases unchanged <;> cases valid <;> cases reason <;> decide

def revisionWritable (n : Nat) :=
  (run reviewAdvanceMachine (fun _ => 4294967295) []
    ⟨"revisionWrite", [natV (n / 4294967296), natV (n % 4294967296)]⟩).2

private theorem findRevision : reviewAdvanceMachine.findEvent "revisionWrite" = some revisionWrite := rfl

theorem revision_writable (n : Nat) (inRange : n < 2^64) :
    revisionWritable n = decide (n + 1 < 2^64) := by
  have hi : n / 4294967296 ≤ 4294967295 := by omega
  have lo : n % 4294967296 ≤ 4294967295 := by omega
  by_cases room : n + 1 < 2^64
  · have bits : n / 4294967296 < 4294967295 ∨ n % 4294967296 < 4294967295 := by omega
    rcases bits with h | h <;>
      simp [revisionWritable, run, step, findRevision, revisionWrite, bindArgs, Ty.conforms,
        STy.conforms, eval, evalCmp, lookup, natV, boolV, boolOr, hi, lo, h, room, evalAssigns, applyUpdates]
  · have eq : n = 18446744073709551615 := by omega
    subst n; decide

def whiteSpace (c : Char) : Bool :=
  let n := c.toNat
  (9 ≤ n && n ≤ 13) || n == 32 || n == 0x85 || n == 0xa0 || n == 0x1680 ||
    (0x2000 ≤ n && n ≤ 0x200a) || n == 0x2028 || n == 0x2029 ||
    n == 0x202f || n == 0x205f || n == 0x3000

def nonblank (s : String) : Bool := s.toList.any (fun c => !whiteSpace c)

def validCommit (s : String) : Bool :=
  (s.length == 40 || s.length == 64) && s.toList.all fun c =>
    ('0' ≤ c && c ≤ '9') || ('a' ≤ c && c ≤ 'f')

structure Change where
  previous : String
  target : String
  reason : String
  deliveries : List (String × String)
  foreignCommits : List (String × String)
  deriving DecidableEq

def attributed (members : List String) (change : Change) : Bool :=
  !change.deliveries.isEmpty &&
    change.deliveries.all (fun (commit, task) =>
      accepts "memberDelivery" [validCommit commit, members.contains task]) &&
    change.foreignCommits.all (fun (commit, reason) =>
      accepts "foreignAttribution" [validCommit commit, nonblank reason] &&
      !change.deliveries.any (fun d => d.1 == commit))

/-- Advances are read newest first, starting from the stored target.
Each entry contributes its previous target only after attribution is checked. -/
def readTargets (members : List String) (head : String) : List Change → Option (List String)
  | [] => some [head]
  | c :: cs => do
    guard (accepts "advanceHistory" [c.target == head, nonblank c.reason])
    guard (attributed members c)
    let older ← readTargets members c.previous cs
    return older ++ [head]

theorem history_guard (same reason : Bool) :
    accepts "advanceHistory" [same, reason] = (same && reason) := by
  cases same <;> cases reason <;> decide

theorem append_readback (members : List String) (c : Change)
    (reason : nonblank c.reason = true) (source : attributed members c = true)
    (prior : readTargets members c.previous changes = some targets) :
    readTargets members c.target (c :: changes) = some (targets ++ [c.target]) := by
  simp [readTargets, guard, history_guard, reason, source, prior]

theorem wrong_head_refused (members : List String) (c : Change) (head : String)
    (wrong : c.target ≠ head) : readTargets members head (c :: changes) = none := by
  simp [readTargets, guard, history_guard, wrong]

theorem unicode_blank_refused :
    nonblank (String.ofList (List.map Char.ofNat [0xb, 0x85, 0xa0, 0x2003, 0x202f, 0x3000])) = false ∧
    nonblank (String.singleton (Char.ofNat 0x200b)) = true := by decide

end KanderFormal.Proofs.ReviewAdvanceEvidence
