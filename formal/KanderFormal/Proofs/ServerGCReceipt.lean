import KanderFormal.Machines.ServerGCReceipt
import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar

/-! Proofs for server GC idempotency receipt expiration and sharded intent
recovery (`Machines.ServerGCReceipt`, `internal/server/gc.go`).

External Trusted Computing Base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by `depth := 4` differential vector replay across 35 curated events plus
   targeted multi-step traces and source SHA-256 checks in
   `scripts/formal-check.sh`.
3. OS/filesystem/server guarantees in `internal/server/gc.go`: project
   maintenance lock (`target.enter`), non-blocking project board mutex
   (`target.lock`), SHA-256 content-hash collision resistance (`contentHash`),
   atomic JSON replacement (`writeReceiptIntent`/`fs.WriteTextAtomic`), accurate
   no-follow regular-file reads/removals, accurate server clock (`g.now()`),
   eventual readability restoration for temporarily unreadable files
   (`recoverReadable`), and eventual storage/lock availability for recovery
   retries. -/
namespace KanderFormal.Proofs.ServerGCReceipt

open KanderFormal KanderFormal.Machines.ServerGCReceipt KanderFormal.Proofs.Scalar

private abbrev M := serverGCReceiptMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Decoded state of `ServerGCReceipt`.
- `file`: 0 = original, 1 = absent, 2 = replaced, 3 = unreadable.
- `dueState`: 0 = unchecked, 1 = notDue, 2 = due. -/
structure SGC where
  file : Nat
  dueState : Nat
  inIntent : Bool
  decided : Bool
  settled : Bool
  settledCounted : Bool
  intentRewritten : Bool
  stoppedBusy : Bool
  deriving DecidableEq

def enc (x : SGC) : State :=
  [ ("file", enumV x.file),
    ("dueState", enumV x.dueState),
    ("inIntent", boolV x.inIntent),
    ("decided", boolV x.decided),
    ("settled", boolV x.settled),
    ("settledCounted", boolV x.settledCounted),
    ("intentRewritten", boolV x.intentRewritten),
    ("stoppedBusy", boolV x.stoppedBusy) ]

/-- Inductive safety invariant for `ServerGCReceipt`:
1. `file < 4` and `dueState < 3`.
2. `stoppedBusy = true → inIntent = true` (a `LockBusy` interruption always
   preserves the member in `control/gc-receipts.json`).
3. `settledCounted = true → settled = true`. -/
def Good (x : SGC) : Prop :=
  x.file < 4 ∧
  x.dueState < 3 ∧
  (x.stoppedBusy = true → x.inIntent = true) ∧
  (x.settledCounted = true → x.settled = true)

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∃ x : SGC, s = enc x ∧ Good x

/-! ## Lookup helpers -/

private theorem size_op : M.enumSize "receiptOpKind" = some 5 := rfl
private theorem size_tgt : M.enumSize "targetStatus" = some 6 := rfl

/-! ## Complete 960-combination `checkDue` specification and short-circuit soundness -/

def expectedDue (statusDone hasCreatedAt : Bool) (opKind : Fin 5)
    (ageLivenessDue ageRetentionDue httpOK : Bool) (targetState : Fin 6) : Bool :=
  statusDone && hasCreatedAt &&
  match opKind.val with
  | 0 => ageLivenessDue
  | 1 => ageRetentionDue && httpOK && (targetState.val == 5)
  | 2 => ageRetentionDue && (targetState.val == 2 || targetState.val == 3 || targetState.val == 4)
  | 3 => ageRetentionDue && (targetState.val == 3)
  | _ => false

def dueVerdictOf (b : Bool) : Nat := if b then 2 else 1

/-- Exact specification of `checkDue` across ALL 960 input combinations
(`2 × 2 × 5 × 2 × 2 × 2 × 6`) in ANY state `x`: `checkDue` is total and latches
`dueState := due (2)` or `notDue (1)` (read via `isDue`), directly governing
`stageIntent`, `removeInBatch`, `canDeleteReceipt`, and `resumeShardMember`. -/
theorem checkDue_complete_spec (p : Params) (x : SGC)
    (statusDone hasCreatedAt : Bool) (opKind : Fin 5)
    (ageLivenessDue ageRetentionDue httpOK : Bool) (targetState : Fin 6) :
    let d := expectedDue statusDone hasCreatedAt opKind ageLivenessDue ageRetentionDue httpOK targetState
    step M p (enc x) ⟨"checkDue", [
      boolV statusDone, boolV hasCreatedAt, enumV opKind.val,
      boolV ageLivenessDue, boolV ageRetentionDue, boolV httpOK, enumV targetState.val
    ]⟩ = some (enc { x with dueState := dueVerdictOf d }) ∧
    evalQuery M p (enc { x with dueState := dueVerdictOf d }) isDueQuery = some (boolV d) := by
  rcases opKind with ⟨o, ho⟩
  rcases targetState with ⟨t, ht⟩
  have ho' : o = 0 ∨ o = 1 ∨ o = 2 ∨ o = 3 ∨ o = 4 := by omega
  have ht' : t = 0 ∨ t = 1 ∨ t = 2 ∨ t = 3 ∨ t = 4 ∨ t = 5 := by omega
  cases statusDone
  · rcases ho' with rfl | rfl | rfl | rfl | rfl <;>
      rcases ht' with rfl | rfl | rfl | rfl | rfl | rfl <;> exact ⟨rfl, rfl⟩
  · cases hasCreatedAt
    · rcases ho' with rfl | rfl | rfl | rfl | rfl <;>
        rcases ht' with rfl | rfl | rfl | rfl | rfl | rfl <;> exact ⟨rfl, rfl⟩
    · rcases ho' with rfl | rfl | rfl | rfl | rfl
      · cases ageLivenessDue <;> rcases ht' with rfl | rfl | rfl | rfl | rfl | rfl <;> exact ⟨rfl, rfl⟩
      · cases ageRetentionDue
        · rcases ht' with rfl | rfl | rfl | rfl | rfl | rfl <;> exact ⟨rfl, rfl⟩
        · cases httpOK
          · rcases ht' with rfl | rfl | rfl | rfl | rfl | rfl <;> exact ⟨rfl, rfl⟩
          · rcases ht' with rfl | rfl | rfl | rfl | rfl | rfl <;> exact ⟨rfl, rfl⟩
      · cases ageRetentionDue
        · rcases ht' with rfl | rfl | rfl | rfl | rfl | rfl <;> exact ⟨rfl, rfl⟩
        · rcases ht' with rfl | rfl | rfl | rfl | rfl | rfl <;> exact ⟨rfl, rfl⟩
      · cases ageRetentionDue
        · rcases ht' with rfl | rfl | rfl | rfl | rfl | rfl <;> exact ⟨rfl, rfl⟩
        · rcases ht' with rfl | rfl | rfl | rfl | rfl | rfl <;> exact ⟨rfl, rfl⟩
      · cases ageRetentionDue <;> rcases ht' with rfl | rfl | rfl | rfl | rfl | rfl <;> exact ⟨rfl, rfl⟩

/-- Lazy short-circuit soundness: probing `unknown` (0) and the operation's most
permissive target (`groupEnded` = 5 for `groupRelease`, `archived` = 3 otherwise)
determines `checkDue` (`dueState`/`isDue`) for EVERY `targetState` whenever the
two probes agree, so the Go shell never triggers `facts.scan()` on `!done`,
zero `CreatedAt`, `liveness`, `age < olderThan`, non-200 `group-release`, or
`unbound` receipts. -/
def permissiveTarget (opKind : Fin 5) : Fin 6 :=
  if opKind.val == 1 then ⟨5, by decide⟩ else ⟨3, by decide⟩

theorem checkDue_short_circuit_sound (statusDone hasCreatedAt : Bool) (opKind : Fin 5)
    (ageLivenessDue ageRetentionDue httpOK : Bool) (targetState : Fin 6)
    (hagree : expectedDue statusDone hasCreatedAt opKind ageLivenessDue ageRetentionDue httpOK ⟨0, by decide⟩ =
      expectedDue statusDone hasCreatedAt opKind ageLivenessDue ageRetentionDue httpOK (permissiveTarget opKind)) :
    expectedDue statusDone hasCreatedAt opKind ageLivenessDue ageRetentionDue httpOK targetState =
      expectedDue statusDone hasCreatedAt opKind ageLivenessDue ageRetentionDue httpOK ⟨0, by decide⟩ := by
  rcases opKind with ⟨o, ho⟩
  rcases targetState with ⟨t, ht⟩
  have ho' : o = 0 ∨ o = 1 ∨ o = 2 ∨ o = 3 ∨ o = 4 := by omega
  cases statusDone
  · rfl
  · cases hasCreatedAt
    · rfl
    · rcases ho' with rfl | rfl | rfl | rfl | rfl
      · rfl
      · cases ageRetentionDue
        · rfl
        · cases httpOK
          · rfl
          · simp [expectedDue, permissiveTarget] at hagree; omega
      · cases ageRetentionDue
        · rfl
        · simp [expectedDue, permissiveTarget] at hagree; omega
      · cases ageRetentionDue
        · rfl
        · simp [expectedDue, permissiveTarget] at hagree; omega
      · rfl

/-! ## Shard/intent step lemmas -/

theorem step_stageIntent (p : Params) (x : SGC) (hf : x.file < 4) (hd : x.dueState < 3)
    (importPend txPending dryRun : Bool) :
    step M p (enc x) ⟨"stageIntent", [boolV importPend, boolV txPending, boolV dryRun]⟩ =
      if x.inIntent = false ∧ x.file = 0 ∧ x.dueState = 2 ∧
         importPend = false ∧ txPending = false ∧ dryRun = false then
        some (enc ⟨0, 2, true, false, false, false, false, false⟩)
      else none := by
  cases x with | mk fl ds inInt dec set sc rewr busy =>
  simp only at hf hd
  have h0123 : fl = 0 ∨ fl = 1 ∨ fl = 2 ∨ fl = 3 := by omega
  have hd012 : ds = 0 ∨ ds = 1 ∨ ds = 2 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;> rcases hd012 with rfl | rfl | rfl <;>
    cases inInt <;> cases importPend <;> cases txPending <;> cases dryRun <;> rfl

theorem step_removeInBatch (p : Params) (x : SGC) (hf : x.file < 4) (hd : x.dueState < 3) (ok : Bool) :
    step M p (enc x) ⟨"removeInBatch", [boolV ok]⟩ =
      if x.inIntent = true ∧ x.file = 0 ∧ x.dueState = 2 ∧ x.stoppedBusy = false then
        some (enc { x with file := if ok then 1 else 0 })
      else none := by
  cases x with | mk fl ds inInt dec set sc rewr busy =>
  simp only at hf hd
  have h0123 : fl = 0 ∨ fl = 1 ∨ fl = 2 ∨ fl = 3 := by omega
  have hd012 : ds = 0 ∨ ds = 1 ∨ ds = 2 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;> rcases hd012 with rfl | rfl | rfl <;>
    cases inInt <;> cases busy <;> cases ok <;> rfl

theorem step_settleBatch (p : Params) (x : SGC) (hf : x.file < 4) (rewriteOk : Bool) :
    step M p (enc x) ⟨"settleBatch", [boolV rewriteOk]⟩ =
      if x.inIntent = true ∧ x.stoppedBusy = false ∧ (x.file = 1 ∨ x.file = 0) then
        some (enc { x with
          inIntent := if rewriteOk = true ∧ x.file = 1 then false else true,
          intentRewritten := rewriteOk })
      else none := by
  cases x with | mk fl ds inInt dec set sc rewr busy =>
  simp only at hf
  have h0123 : fl = 0 ∨ fl = 1 ∨ fl = 2 ∨ fl = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;> cases inInt <;> cases busy <;> cases rewriteOk <;> rfl

theorem step_beginRecovery (p : Params) (x : SGC) :
    step M p (enc x) ⟨"beginRecovery", []⟩ =
      if x.inIntent = true then
        some (enc { x with dueState := 0, stoppedBusy := false })
      else none := by
  cases x with | mk fl ds inInt dec set sc rewr busy =>
  cases inInt <;> rfl

theorem step_externalReplace (p : Params) (x : SGC) (hf : x.file < 4) :
    step M p (enc x) ⟨"externalReplace", []⟩ =
      if x.inIntent = true ∧ x.file = 0 then
        some (enc { x with file := 2, dueState := 0 })
      else none := by
  cases x with | mk fl ds inInt dec set sc rewr busy =>
  simp only at hf
  have h0123 : fl = 0 ∨ fl = 1 ∨ fl = 2 ∨ fl = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;> cases inInt <;> rfl

theorem step_externalUnreadable (p : Params) (x : SGC) (hf : x.file < 4) :
    step M p (enc x) ⟨"externalUnreadable", []⟩ =
      if x.inIntent = true ∧ x.file = 0 then
        some (enc { x with file := 3, dueState := 0 })
      else none := by
  cases x with | mk fl ds inInt dec set sc rewr busy =>
  simp only at hf
  have h0123 : fl = 0 ∨ fl = 1 ∨ fl = 2 ∨ fl = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;> cases inInt <;> rfl

theorem step_recoverReadable (p : Params) (x : SGC) (hf : x.file < 4) :
    step M p (enc x) ⟨"recoverReadable", []⟩ =
      if x.inIntent = true ∧ x.file = 3 then
        some (enc { x with file := 0, dueState := 0 })
      else none := by
  cases x with | mk fl ds inInt dec set sc rewr busy =>
  simp only at hf
  have h0123 : fl = 0 ∨ fl = 1 ∨ fl = 2 ∨ fl = 3 := by omega
  rcases h0123 with rfl | rfl | rfl | rfl <;> cases inInt <;> rfl

def resumeNext (x : SGC) (dryRun lockBusy removeOk rewriteOk : Bool) : SGC :=
  let nextFile :=
    if x.file == 0 && !lockBusy && x.dueState == 2 && !dryRun && removeOk then 1 else x.file
  let nextInIntent :=
    if dryRun || !rewriteOk then true
    else if x.file == 3 then true
    else if x.file == 1 || x.file == 2 then false
    else if lockBusy then true
    else if x.dueState == 1 then false
    else !removeOk
  let nextDecided :=
    if x.file == 3 || x.file == 1 then true
    else if x.file == 2 then false
    else !lockBusy && x.dueState == 2
  let nextSettled :=
    if x.file == 1 || x.file == 2 then true
    else x.file == 0 && !lockBusy && x.dueState == 1
  let nextSettledCounted := nextSettled && (dryRun || rewriteOk)
  let nextRewritten := if dryRun || (x.file == 0 && lockBusy) then false else rewriteOk
  let nextBusy := x.file == 0 && lockBusy
  ⟨nextFile, x.dueState, nextInIntent, nextDecided, nextSettled, nextSettledCounted, nextRewritten, nextBusy⟩

theorem step_resumeShardMember (p : Params) (x : SGC) (hf : x.file < 4) (hd : x.dueState < 3)
    (importPend txPending dryRun lockBusy removeOk rewriteOk : Bool) :
    step M p (enc x) ⟨"resumeShardMember", [
      boolV importPend, boolV txPending, boolV dryRun,
      boolV lockBusy, boolV removeOk, boolV rewriteOk
    ]⟩ =
      if x.inIntent = true ∧ importPend = false ∧ txPending = false ∧
         (x.file = 0 ∧ lockBusy = false → x.dueState ≠ 0) then
        some (enc (resumeNext x dryRun lockBusy removeOk rewriteOk))
      else none := by
  cases x with | mk fl ds inInt dec set sc rewr busy =>
  simp only at hf hd
  have h0123 : fl = 0 ∨ fl = 1 ∨ fl = 2 ∨ fl = 3 := by omega
  have hd012 : ds = 0 ∨ ds = 1 ∨ ds = 2 := by omega
  cases inInt
  · simp; rcases h0123 with rfl | rfl | rfl | rfl <;> rcases hd012 with rfl | rfl | rfl <;> cases lockBusy <;> rfl
  cases importPend
  · cases txPending
    · rcases h0123 with rfl | rfl | rfl | rfl
      · cases lockBusy
        · rcases hd012 with rfl | rfl | rfl
          · simp; rfl
          · cases dryRun <;> cases rewriteOk <;> rfl
          · cases dryRun <;> cases removeOk <;> cases rewriteOk <;> rfl
        · rcases hd012 with rfl | rfl | rfl <;> cases dryRun <;> cases rewriteOk <;> rfl
      · rcases hd012 with rfl | rfl | rfl <;> cases dryRun <;> cases rewriteOk <;> rfl
      · rcases hd012 with rfl | rfl | rfl <;> cases dryRun <;> cases rewriteOk <;> rfl
      · rcases hd012 with rfl | rfl | rfl <;> cases dryRun <;> cases rewriteOk <;> rfl
    · simp; rcases h0123 with rfl | rfl | rfl | rfl <;> rcases hd012 with rfl | rfl | rfl <;> cases lockBusy <;> rfl
  · simp; rcases h0123 with rfl | rfl | rfl | rfl <;> rcases hd012 with rfl | rfl | rfl <;> cases lockBusy <;> rfl

theorem step_dropInvalidIntentMember (p : Params) (x : SGC)
    (importPend txPending dryRun rewriteOk : Bool) :
    step M p (enc x) ⟨"dropInvalidIntentMember", [
      boolV importPend, boolV txPending, boolV dryRun, boolV rewriteOk
    ]⟩ =
      if x.inIntent = true ∧ importPend = false ∧ txPending = false then
        some (enc { x with
          inIntent := if !dryRun && rewriteOk then false else true,
          decided := false, settled := false, settledCounted := false,
          intentRewritten := if dryRun then false else rewriteOk,
          stoppedBusy := false })
      else none := by
  cases x with | mk fl ds inInt dec set sc rewr busy =>
  cases inInt <;> cases importPend <;> cases txPending <;>
    cases dryRun <;> cases rewriteOk <;> rfl

/-! ## SafetyCert and inductive invariant -/

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, ⟨0, 0, false, false, false, false, false, false⟩, rfl, ?_⟩
  simp [Good]

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = checkDueEvent ∨ ev = stageIntentEvent ∨ ev = removeInBatchEvent ∨
    ev = settleBatchEvent ∨ ev = beginRecoveryEvent ∨ ev = externalReplaceEvent ∨
    ev = externalUnreadableEvent ∨ ev = recoverReadableEvent ∨
    ev = resumeShardMemberEvent ∨ ev = dropInvalidIntentMemberEvent := by
  simpa [M, serverGCReceiptMachine] using h

private theorem args_3b {p : Params} {n1 n2 n3 : String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p [boolArg n1, boolArg n2, boolArg n3] vs = some args) :
    ∃ b1 b2 b3, vs = [boolV b1, boolV b2, boolV b3] := by
  obtain ⟨bs, rfl, hlen⟩ := args_bools (by
    intro d hd; simp [boolArg] at hd; rcases hd with rfl | rfl | rfl <;> rfl) h
  match bs, hlen with
  | [b1, b2, b3], _ => exact ⟨b1, b2, b3, rfl⟩

private theorem args_4b {p : Params} {n1 n2 n3 n4 : String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p [boolArg n1, boolArg n2, boolArg n3, boolArg n4] vs = some args) :
    ∃ b1 b2 b3 b4, vs = [boolV b1, boolV b2, boolV b3, boolV b4] := by
  obtain ⟨bs, rfl, hlen⟩ := args_bools (by
    intro d hd; simp [boolArg] at hd; rcases hd with rfl | rfl | rfl | rfl <;> rfl) h
  match bs, hlen with
  | [b1, b2, b3, b4], _ => exact ⟨b1, b2, b3, b4, rfl⟩

private theorem args_6b {p : Params} {n1 n2 n3 n4 n5 n6 : String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p [boolArg n1, boolArg n2, boolArg n3, boolArg n4, boolArg n5, boolArg n6] vs = some args) :
    ∃ b1 b2 b3 b4 b5 b6, vs = [boolV b1, boolV b2, boolV b3, boolV b4, boolV b5, boolV b6] := by
  obtain ⟨bs, rfl, hlen⟩ := args_bools (by
    intro d hd; simp [boolArg] at hd
    rcases hd with rfl | rfl | rfl | rfl | rfl | rfl <;> rfl) h
  match bs, hlen with
  | [b1, b2, b3, b4, b5, b6], _ => exact ⟨b1, b2, b3, b4, b5, b6, rfl⟩

private theorem args_checkDue {p : Params} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p checkDueEvent.args vs = some args) :
    ∃ (b1 b2 : Bool) (op : Fin 5) (b3 b4 b5 : Bool) (tgt : Fin 6),
      vs = [boolV b1, boolV b2, enumV op.val, boolV b3, boolV b4, boolV b5, enumV tgt.val] := by
  dsimp only [checkDueEvent, boolArg] at h
  obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons h
  obtain ⟨b1, rfl⟩ := conforms_bool c1
  obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
  obtain ⟨b2, rfl⟩ := conforms_bool c2
  obtain ⟨v3, vs3, _, rfl, c3, h3, -⟩ := bindArgs_cons h2
  obtain ⟨op, rfl, hop⟩ := conforms_enum size_op c3
  obtain ⟨v4, vs4, _, rfl, c4, h4, -⟩ := bindArgs_cons h3
  obtain ⟨b3, rfl⟩ := conforms_bool c4
  obtain ⟨v5, vs5, _, rfl, c5, h5, -⟩ := bindArgs_cons h4
  obtain ⟨b4, rfl⟩ := conforms_bool c5
  obtain ⟨v6, vs6, _, rfl, c6, h6, -⟩ := bindArgs_cons h5
  obtain ⟨b5, rfl⟩ := conforms_bool c6
  obtain ⟨v7, vs7, _, rfl, c7, h7, -⟩ := bindArgs_cons h6
  obtain ⟨tgt, rfl, htgt⟩ := conforms_enum size_tgt c7
  obtain ⟨rfl, -⟩ := bindArgs_nil h7
  exact ⟨b1, b2, ⟨op, hop⟩, b3, b4, b5, ⟨tgt, htgt⟩, rfl⟩

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' := by
  obtain ⟨hconf, x, rfl, hgood⟩ := hi
  refine ⟨step_preserves_conforms hconf hstep, ?_⟩
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event hstep
  obtain ⟨hf, hd, hbusy, hsc⟩ := hgood
  cases e with | mk en ea =>
  simp only at hname; subst hname
  rcases events_cases hev with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨b1, b2, op, b3, b4, b5, tgt, rfl⟩ := args_checkDue hargs
    dsimp only [checkDueEvent] at hstep
    have hcd := (checkDue_complete_spec p x b1 b2 op b3 b4 b5 tgt).1
    rw [hcd] at hstep; cases hstep
    refine ⟨_, rfl, hf, ?_, hbusy, hsc⟩
    dsimp [dueVerdictOf]; split <;> omega
  · obtain ⟨ip, txp, dr, rfl⟩ := args_3b hargs
    dsimp only [stageIntentEvent] at hstep; rw [step_stageIntent p x hf hd] at hstep
    split at hstep <;> cases hstep
    exact ⟨_, rfl, by simp [Good]⟩
  · obtain ⟨ok, rfl⟩ := args_b hargs
    dsimp only [removeInBatchEvent] at hstep; rw [step_removeInBatch p x hf hd] at hstep
    split at hstep <;> cases hstep
    cases ok <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨rok, rfl⟩ := args_b hargs
    dsimp only [settleBatchEvent] at hstep; rw [step_settleBatch p x hf] at hstep
    split at hstep <;> cases hstep
    cases rok <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [beginRecoveryEvent] at hstep; rw [step_beginRecovery] at hstep
    split at hstep <;> cases hstep
    exact ⟨_, rfl, hf, (by dsimp; omega), (fun h => by cases h), hsc⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [externalReplaceEvent] at hstep; rw [step_externalReplace p x hf] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    exact ⟨_, rfl, (by dsimp; omega), (by dsimp; omega), (fun _ => hg.1), hsc⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [externalUnreadableEvent] at hstep; rw [step_externalUnreadable p x hf] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    exact ⟨_, rfl, (by dsimp; omega), (by dsimp; omega), (fun _ => hg.1), hsc⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [recoverReadableEvent] at hstep; rw [step_recoverReadable p x hf] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    exact ⟨_, rfl, (by dsimp; omega), (by dsimp; omega), (fun _ => hg.1), hsc⟩
  · obtain ⟨ip, txp, dr, lb, rok, rew, rfl⟩ := args_6b hargs
    dsimp only [resumeShardMemberEvent] at hstep; rw [step_resumeShardMember p x hf hd] at hstep
    split at hstep <;> cases hstep
    have h0123 : x.file = 0 ∨ x.file = 1 ∨ x.file = 2 ∨ x.file = 3 := by omega
    have hd012 : x.dueState = 0 ∨ x.dueState = 1 ∨ x.dueState = 2 := by omega
    rcases h0123 with h | h | h | h <;> rcases hd012 with hds | hds | hds <;>
      cases dr <;> cases lb <;> cases rok <;> cases rew <;>
      refine ⟨_, rfl, ?_⟩ <;> simp [Good, resumeNext, h, hds]
  · obtain ⟨ip, txp, dr, rew, rfl⟩ := args_4b hargs
    dsimp only [dropInvalidIntentMemberEvent] at hstep; rw [step_dropInvalidIntentMember] at hstep
    split at hstep <;> cases hstep
    cases dr <;> cases rew <;> refine ⟨_, rfl, ?_⟩ <;> simp_all [Good]

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

/-! ## Recovery re-verification and authorization corollaries -/

/-- Recovery boundaries (`beginRecovery`, `externalReplace`, `externalUnreadable`,
and `recoverReadable`) ALWAYS clear stale pre-crash `dueState` to `unchecked` (0),
and while `dueState = unchecked` on an `original` file, `stageIntent`,
`removeInBatch`, `canDeleteReceipt`, AND non-`lockBusy` `resumeShardMember` are
ALL refused until `checkDue` re-evaluates current facts. -/
theorem stale_due_cleared_on_recovery (p : Params) (x : SGC) (hf : x.file < 4) (hd : x.dueState < 3) :
    (x.inIntent = true →
      step M p (enc x) ⟨"beginRecovery", []⟩ = some (enc { x with dueState := 0, stoppedBusy := false })) ∧
    (x.inIntent = true → x.file = 3 →
      step M p (enc x) ⟨"recoverReadable", []⟩ = some (enc { x with file := 0, dueState := 0 })) ∧
    (x.file = 0 → x.dueState = 0 →
      (∀ ip txp dr, step M p (enc x) ⟨"stageIntent", [boolV ip, boolV txp, boolV dr]⟩ = none) ∧
      (∀ ok, step M p (enc x) ⟨"removeInBatch", [boolV ok]⟩ = none) ∧
      evalQuery M p (enc x) canDeleteReceiptQuery = some (boolV false) ∧
      (∀ ip txp dr rok rew,
        step M p (enc x) ⟨"resumeShardMember",
          [boolV ip, boolV txp, boolV dr, boolV false, boolV rok, boolV rew]⟩ = none)) := by
  refine ⟨?_, ?_, ?_⟩
  · intro hin; rw [step_beginRecovery]; simp [hin]
  · intro hin h3; rw [step_recoverReadable p x hf]; simp [hin, h3]
  · intro h0 hds
    refine ⟨?_, ?_, ?_, ?_⟩
    · intro ip txp dr; rw [step_stageIntent p x hf hd]; simp [hds]
    · intro ok; rw [step_removeInBatch p x hf hd]; simp [hds]
    · cases x with | mk fl ds inInt dec set sc rewr busy =>
      simp only at h0 hds; subst h0 hds
      cases inInt <;> cases busy <;> rfl
    · intro ip txp dr rok rew
      rw [step_resumeShardMember p x hf hd]; simp [h0, hds]

/-- Direct connection between `checkDue` (`dueState = due`), staged intent
(`inIntent`), `canDeleteReceipt`, `removeInBatch`, and `resumeShardMember`:
1. Whenever `dueState ≠ due` (`unchecked` or `notDue`), `stageIntent` and
   `removeInBatch` are refused, `canDeleteReceipt` is `false`, and
   `resumeShardMember` NEVER deletes an `original` receipt file.
2. Whenever `inIntent = false` (not staged in `control/gc-receipts.json`),
   `removeInBatch` and `resumeShardMember` are refused and `canDeleteReceipt`
   is `false`. -/
theorem batch_and_shard_delete_require_checkDue_and_intent (p : Params) (x : SGC)
    (hf : x.file < 4) (hd : x.dueState < 3) :
    (x.dueState ≠ 2 →
      (∀ ip txp dr, step M p (enc x) ⟨"stageIntent", [boolV ip, boolV txp, boolV dr]⟩ = none) ∧
      (∀ ok, step M p (enc x) ⟨"removeInBatch", [boolV ok]⟩ = none) ∧
      evalQuery M p (enc x) canDeleteReceiptQuery = some (boolV false) ∧
      (x.file = 0 → ∀ dr lb rok rew, (resumeNext x dr lb rok rew).file = 0)) ∧
    (x.inIntent = false →
      (∀ ok, step M p (enc x) ⟨"removeInBatch", [boolV ok]⟩ = none) ∧
      evalQuery M p (enc x) canDeleteReceiptQuery = some (boolV false) ∧
      (∀ ip txp dr lb rok rew, step M p (enc x) ⟨"resumeShardMember",
        [boolV ip, boolV txp, boolV dr, boolV lb, boolV rok, boolV rew]⟩ = none)) := by
  constructor
  · intro hnd
    refine ⟨?_, ?_, ?_, ?_⟩
    · intro ip txp dr; rw [step_stageIntent p x hf hd]; simp [hnd]
    · intro ok; rw [step_removeInBatch p x hf hd]; simp [hnd]
    · cases x with | mk fl ds inInt dec set sc rewr busy =>
      simp only at hf hd hnd
      have h0123 : fl = 0 ∨ fl = 1 ∨ fl = 2 ∨ fl = 3 := by omega
      have hd01 : ds = 0 ∨ ds = 1 := by omega
      rcases h0123 with rfl | rfl | rfl | rfl <;> rcases hd01 with rfl | rfl <;>
        cases inInt <;> cases busy <;> rfl
    · intro h0 dr lb rok rew
      have hd01 : x.dueState = 0 ∨ x.dueState = 1 := by omega
      rcases hd01 with h | h <;> simp [resumeNext, h0, h]
  · intro hni
    refine ⟨?_, ?_, ?_⟩
    · intro ok; rw [step_removeInBatch p x hf hd]; simp [hni]
    · cases x with | mk fl ds inInt dec set sc rewr busy =>
      simp only at hf hd hni; subst hni
      have h0123 : fl = 0 ∨ fl = 1 ∨ fl = 2 ∨ fl = 3 := by omega
      have hd012 : ds = 0 ∨ ds = 1 ∨ ds = 2 := by omega
      rcases h0123 with rfl | rfl | rfl | rfl <;> rcases hd012 with rfl | rfl | rfl <;>
        cases busy <;> rfl
    · intro ip txp dr lb rok rew; rw [step_resumeShardMember p x hf hd]; simp [hni]

/-- BOTH content-hash-changed/damaged files (`file = replaced`) AND freshly
checked `notDue` members (`file = original, dueState = 1`) settle out of the
intent without being marked `decided` (`inIntent = false, decided = false,
settled = true, handsOffToScan = true`), handing them off to the subsequent
scan under current options, and NEVER delete the underlying file. -/
theorem hash_changed_and_not_due_both_hand_off_to_scan (p : Params) (x : SGC)
    (hd : x.dueState < 3) (hin : x.inIntent = true) :
    (x.file = 2 → ∀ lockBusy removeOk,
      ∃ s' : State,
        step M p (enc x) ⟨"resumeShardMember",
          [boolV false, boolV false, boolV false, boolV lockBusy, boolV removeOk, boolV true]⟩ = some s' ∧
        s' = enc ⟨2, x.dueState, false, false, true, true, true, false⟩ ∧
        evalQuery M p s' handsOffToScanQuery = some (boolV true)) ∧
    (x.file = 0 → x.dueState = 1 → ∀ removeOk,
      ∃ s' : State,
        step M p (enc x) ⟨"resumeShardMember",
          [boolV false, boolV false, boolV false, boolV false, boolV removeOk, boolV true]⟩ = some s' ∧
        s' = enc ⟨0, 1, false, false, true, true, true, false⟩ ∧
        evalQuery M p s' handsOffToScanQuery = some (boolV true)) := by
  constructor
  · intro h2 lockBusy removeOk
    refine ⟨enc ⟨2, x.dueState, false, false, true, true, true, false⟩, ?_, rfl, by rfl⟩
    rw [step_resumeShardMember p x (by omega) hd]
    simp [hin, h2, resumeNext]
  · intro h0 hnd removeOk
    refine ⟨enc ⟨0, 1, false, false, true, true, true, false⟩, ?_, rfl, by rfl⟩
    rw [step_resumeShardMember p x (by omega) hd]
    simp [hin, h0, hnd, resumeNext]

/-- Non-`DryRun` `settleReceiptIntent` failure (`rewriteOk = false`) NEVER
increments `project.Receipts.Settled` (`canCountSettled = false`) and preserves
`inIntent = true`. -/
theorem settle_count_requires_intent_rewrite (p : Params) (x : SGC)
    (hf : x.file < 4) (hd : x.dueState < 3)
    (hin : x.inIntent = true) (lockBusy removeOk : Bool)
    (hchecked : x.file = 0 ∧ lockBusy = false → x.dueState ≠ 0) :
    ∃ x' : SGC,
      step M p (enc x) ⟨"resumeShardMember",
        [boolV false, boolV false, boolV false, boolV lockBusy, boolV removeOk, boolV false]⟩ = some (enc x') ∧
      x'.inIntent = true ∧
      evalQuery M p (enc x') canCountSettledQuery = some (boolV false) := by
  refine ⟨resumeNext x false lockBusy removeOk false, ?_, ?_, ?_⟩
  · rw [step_resumeShardMember p x hf hd]; simp [hin]; exact fun h0 hl => hchecked ⟨h0, hl⟩
  · simp [resumeNext]
  · have h0123 : x.file = 0 ∨ x.file = 1 ∨ x.file = 2 ∨ x.file = 3 := by omega
    have hd012 : x.dueState = 0 ∨ x.dueState = 1 ∨ x.dueState = 2 := by omega
    cases x with | mk fl ds inInt dec set sc rewr busy =>
    simp only at h0123 hd012
    rcases h0123 with rfl | rfl | rfl | rfl <;> rcases hd012 with rfl | rfl | rfl <;>
      cases lockBusy <;> cases removeOk <;> rfl

/-- Pending imports (`importPend = true`), pending board transactions
(`txPending = true`), and `DryRun` (`dryRun = true`) NEVER mutate files or
`control/gc-receipts.json`. -/
theorem pending_or_import_or_dryRun_never_mutates (p : Params) (x : SGC)
    (hf : x.file < 4) (hd : x.dueState < 3) :
    (∀ txp dr, step M p (enc x) ⟨"stageIntent", [boolV true, boolV txp, boolV dr]⟩ = none) ∧
    (∀ ip dr, step M p (enc x) ⟨"stageIntent", [boolV ip, boolV true, boolV dr]⟩ = none) ∧
    (∀ ip txp, step M p (enc x) ⟨"stageIntent", [boolV ip, boolV txp, boolV true]⟩ = none) ∧
    (∀ txp dr lb rok rew, step M p (enc x) ⟨"resumeShardMember",
      [boolV true, boolV txp, boolV dr, boolV lb, boolV rok, boolV rew]⟩ = none) ∧
    (∀ ip dr lb rok rew, step M p (enc x) ⟨"resumeShardMember",
      [boolV ip, boolV true, boolV dr, boolV lb, boolV rok, boolV rew]⟩ = none) ∧
    (∀ lb rok rew s',
      step M p (enc x) ⟨"resumeShardMember",
        [boolV false, boolV false, boolV true, boolV lb, boolV rok, boolV rew]⟩ = some s' →
      ∃ x' : SGC, s' = enc x' ∧ x'.file = x.file ∧ x'.inIntent = x.inIntent) ∧
    (∀ rew s',
      step M p (enc x) ⟨"dropInvalidIntentMember",
        [boolV false, boolV false, boolV true, boolV rew]⟩ = some s' →
      ∃ x' : SGC, s' = enc x' ∧ x'.file = x.file ∧ x'.inIntent = x.inIntent) := by
  refine ⟨?_, ?_, ?_, ?_, ?_, ?_, ?_⟩
  · intro _ _; rw [step_stageIntent p x hf hd]; simp
  · intro _ _; rw [step_stageIntent p x hf hd]; simp
  · intro _ _; rw [step_stageIntent p x hf hd]; simp
  · intro _ _ _ _ _; rw [step_resumeShardMember p x hf hd]; simp
  · intro _ _ _ _ _; rw [step_resumeShardMember p x hf hd]; simp
  · intro lb rok rew s' hstep
    rw [step_resumeShardMember p x hf hd] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    refine ⟨resumeNext x true lb rok rew, rfl, ?_, ?_⟩
    · simp [resumeNext]
    · simp [resumeNext, hg.1]
  · intro rew s' hstep
    rw [step_dropInvalidIntentMember] at hstep
    split at hstep <;> cases hstep
    rename_i hg
    exact ⟨_, rfl, rfl, by simp [hg.1]⟩

/-- Receipts that are pending (`statusDone = false`), missing `CreatedAt`,
unbound (`opKind = 4`), non-200 group releases, or whose bound card/group is
still active are NEVER due; and `resumeShardMember` NEVER deletes a `replaced`,
`unreadable`, `unchecked`, or `notDue` file. -/
theorem never_deletes_inuse_pending_or_replaced_receipt (x : SGC)
    (hf : x.file < 4) (hd : x.dueState < 3) :
    (∀ hca op al ar ho tgt, expectedDue false hca op al ar ho tgt = false) ∧
    (∀ sd op al ar ho tgt, expectedDue sd false op al ar ho tgt = false) ∧
    (∀ sd hca al ar ho tgt, expectedDue sd hca ⟨4, by decide⟩ al ar ho tgt = false) ∧
    (∀ sd hca al ar tgt, expectedDue sd hca ⟨1, by decide⟩ al ar false tgt = false) ∧
    (∀ dr lb rok rew, (resumeNext x dr lb rok rew).file = 1 →
      x.file = 1 ∨ (x.file = 0 ∧ lb = false ∧ x.dueState = 2 ∧ dr = false ∧ rok = true)) := by
  refine ⟨by intro _ _ _ _ _ _; rfl, ?_, ?_, ?_, ?_⟩
  · intro sd _ _ _ _ _; cases sd <;> rfl
  · intro sd hca _ _ _ _; cases sd <;> cases hca <;> rfl
  · intro sd hca _ ar _; cases sd <;> cases hca <;> cases ar <;> rfl
  · intro dr lb rok rew h1
    have h0123 : x.file = 0 ∨ x.file = 1 ∨ x.file = 2 ∨ x.file = 3 := by omega
    have hd012 : x.dueState = 0 ∨ x.dueState = 1 ∨ x.dueState = 2 := by omega
    rcases h0123 with h | h | h | h <;> rcases hd012 with hds | hds | hds <;>
      cases dr <;> cases lb <;> cases rok <;>
      simp [resumeNext, h, hds] at h1 ⊢

/-- A temporarily `unreadable` staged receipt (`file = 3`) stays safely preserved
in `control/gc-receipts.json` without being deleted across any `resumeShardMember`
call, and `recoverReadable` clears `dueState := 0` (`unchecked`) so a fresh
`checkDue` is required before deletion or handoff. -/
theorem unreadable_blocked_until_recoverReadable (p : Params) (x : SGC)
    (hin : x.inIntent = true) (h3 : x.file = 3) :
    (∀ dr lb rok rew,
      let x' := resumeNext x dr lb rok rew
      x'.file = 3 ∧ x'.inIntent = true) ∧
    step M p (enc x) ⟨"recoverReadable", []⟩ = some (enc { x with file := 0, dueState := 0 }) := by
  refine ⟨fun dr lb rok rew => ?_, ?_⟩
  · cases dr <;> cases rew <;> simp [resumeNext, h3]
  · rw [step_recoverReadable p x (by omega)]; simp [hin, h3]

/-! ## Multi-member sharded `finishIntentShard` `LockBusy` suffix preservation and replay -/

section ShardSuffix

/-- Abstract outcome for one shard member inside `finishIntentShard`
(`internal/server/gc.go`). -/
inductive MemberOutcome where
  | dropInvalid
  | keepUnresolved
  | settleAbsentOrHandoff
  | removeDone
  | lockBusy
  deriving DecidableEq

/-- Functional model of `finishIntentShard` returning `(handled, left, settled, stopped)`. -/
def runShard {α : Type} (evalMember : α → MemberOutcome) :
    List α → Nat × List α × Nat × Bool
  | [] => (0, [], 0, false)
  | m :: ms =>
    match evalMember m with
    | .lockBusy => (0, [], 0, true)
    | .dropInvalid =>
      let (h, l, s, st) := runShard evalMember ms
      (h + 1, l, s, st)
    | .keepUnresolved =>
      let (h, l, s, st) := runShard evalMember ms
      (h + 1, m :: l, s, st)
    | .settleAbsentOrHandoff =>
      let (h, l, s, st) := runShard evalMember ms
      (h + 1, l, s + 1, st)
    | .removeDone =>
      let (h, l, s, st) := runShard evalMember ms
      (h + 1, l, s, st)

/-- `finishReceiptIntent` suffix preservation (`gc.go`):
When `shard = prefix ++ m :: suffix` where no member of `prefix` hits
`LockBusy` and `evalMember m = .lockBusy`, `runShard` stops at index
`prefix.length` (`handled = prefix.length`, `stopped = true`), so the
persisted intent `carry ++ left ++ shard.drop handled` preserves the ENTIRE
unhandled suffix `m :: suffix` verbatim. -/
theorem shard_lockBusy_preserves_suffix {α : Type} (evalMember : α → MemberOutcome)
    (pfx sfx : List α) (m : α)
    (hpfx : ∀ x ∈ pfx, evalMember x ≠ .lockBusy)
    (hbusy : evalMember m = .lockBusy) :
    let res := runShard evalMember (pfx ++ m :: sfx)
    res.1 = pfx.length ∧
    res.2.2.2 = true ∧
    (pfx ++ m :: sfx).drop res.1 = m :: sfx := by
  induction pfx with
  | nil =>
    simp [runShard, hbusy]
  | cons a t ih =>
    have ha : evalMember a ≠ .lockBusy := hpfx a List.mem_cons_self
    have ht : ∀ x ∈ t, evalMember x ≠ .lockBusy := fun x hx => hpfx x (List.mem_cons_of_mem _ hx)
    have ⟨hlen, hstop, _⟩ := ih ht
    simp only [List.cons_append, runShard]
    cases hma : evalMember a with
    | lockBusy => exact absurd hma ha
    | dropInvalid | keepUnresolved | settleAbsentOrHandoff | removeDone =>
      simp only [hlen, hstop, List.length_cons, List.drop_succ_cons, true_and]
      simp

/-- Once locks clear on retry (`∀ x ∈ xs, evalRetry x ≠ .lockBusy`), replaying
`runShard` over the preserved suffix `xs` processes every member (`handled =
xs.length`, `stopped = false`) and leaves only unresolved members (`left = []`
when every member settles, drops, or removes). -/
theorem shard_suffix_replay_converges {α : Type} (evalRetry : α → MemberOutcome) (xs : List α)
    (hclear : ∀ x ∈ xs, evalRetry x ≠ .lockBusy) :
    let res := runShard evalRetry xs
    res.1 = xs.length ∧ res.2.2.2 = false ∧
    ((∀ x ∈ xs, evalRetry x ≠ .keepUnresolved) → res.2.1 = []) := by
  induction xs with
  | nil =>
    simp [runShard]
  | cons a t ih =>
    have ha : evalRetry a ≠ .lockBusy := hclear a List.mem_cons_self
    have ht : ∀ x ∈ t, evalRetry x ≠ .lockBusy := fun x hx => hclear x (List.mem_cons_of_mem _ hx)
    have ⟨hlen, hstop, hleft⟩ := ih ht
    simp only [runShard]
    cases hma : evalRetry a with
    | lockBusy => exact absurd hma ha
    | dropInvalid | settleAbsentOrHandoff | removeDone =>
      refine ⟨by simp [hlen], hstop, fun hno => hleft (fun x hx => hno x (List.mem_cons_of_mem _ hx))⟩
    | keepUnresolved =>
      refine ⟨by simp [hlen], hstop, fun hno => absurd hma (hno a List.mem_cons_self)⟩

end ShardSuffix

/-! ## Arbitrary crash-cut restart convergence parameterized by current receipt facts -/

def runTrace (p : Params) : State → List Event → Option State
  | s, [] => some s
  | s, e :: es => (step M p s e).bind fun s' => runTrace p s' es

/-- Construct the `checkDue` event for arbitrary current-round receipt facts. -/
def mkCheckDue (sd hca : Bool) (op : Fin 5) (al ar ho : Bool) (tgt : Fin 6) : Event :=
  ⟨"checkDue", [boolV sd, boolV hca, enumV op.val, boolV al, boolV ar, boolV ho, enumV tgt.val]⟩

/-- Under the external TCB assumptions stated in the module header (no pending
import or board transaction, readability eventually restored for temporarily
unreadable files via `recoverReadable`, locks and intent storage eventually
available), restarting server GC from ANY reachable crash cut — parameterized
over ANY current-round receipt facts `(sd, hca, op, al, ar, ho, tgt)` —
clears stale pre-crash `dueState` (`beginRecovery`), re-evaluates `checkDue` on
those exact current facts (after `recoverReadable` if `unreadable`), and
converges to `isConverged = true`:
- deleting an `original` (or recovered `unreadable`) file iff `expectedDue = true`
  on those current facts (`file = absent ∧ decided = true`), or
- preserving the file and handing it off to the scan iff `expectedDue = false`
  on those current facts (`file = original ∧ handsOffToScan = true ∧ decided = false`). -/
theorem arbitrary_cut_restart_converges {p : Params} {s : State} (h : Reachable M p s)
    (sd hca : Bool) (op : Fin 5) (al ar ho : Bool) (tgt : Fin 6) :
    let d := expectedDue sd hca op al ar ho tgt
    ∃ x : SGC, s = enc x ∧
      ∃ trace : List Event, ∃ xFin : SGC,
        runTrace p (enc x) trace = some (enc xFin) ∧
        evalQuery M p (enc xFin) isConvergedQuery = some (boolV true) ∧
        (x.inIntent = true → (x.file = 0 ∨ x.file = 3) →
          (d = true → xFin.file = 1 ∧ xFin.decided = true) ∧
          (d = false → xFin.file = 0 ∧ xFin.decided = false ∧
            evalQuery M p (enc xFin) handsOffToScanQuery = some (boolV true))) ∧
        (x.inIntent = true → x.file = 2 →
          xFin.file = 2 ∧
          evalQuery M p (enc xFin) handsOffToScanQuery = some (boolV true)) := by
  intro d
  obtain ⟨_, x, rfl, hf, hd, hbusy, _⟩ := reachable_inv h
  cases x with | mk fl ds inInt dec set sc rewr busy =>
  refine ⟨⟨fl, ds, inInt, dec, set, sc, rewr, busy⟩, rfl, ?_⟩
  simp only at hf hd hbusy ⊢
  cases inInt
  · have hnb : busy = false := by cases busy with | false => rfl | true => exact absurd (hbusy rfl) (by decide)
    subst hnb
    exact ⟨[], ⟨fl, ds, false, dec, set, sc, rewr, false⟩, rfl, rfl,
      (fun h => by cases h), (fun h => by cases h)⟩
  · have h0123 : fl = 0 ∨ fl = 1 ∨ fl = 2 ∨ fl = 3 := by omega
    let evCheck := mkCheckDue sd hca op al ar ho tgt
    let evResume : Event := ⟨"resumeShardMember",
      [boolV false, boolV false, boolV false, boolV false, boolV true, boolV true]⟩
    rcases h0123 with rfl | rfl | rfl | rfl
    · -- file = original: beginRecovery clears stale due -> checkDue(current facts) -> resumeShardMember
      let x1 : SGC := ⟨0, 0, true, dec, set, sc, rewr, false⟩
      have h1 : step M p (enc ⟨0, ds, true, dec, set, sc, rewr, busy⟩) ⟨"beginRecovery", []⟩ = some (enc x1) := by
        rw [step_beginRecovery]; rfl
      have h2 : step M p (enc x1) evCheck = some (enc { x1 with dueState := dueVerdictOf d }) :=
        (checkDue_complete_spec p x1 sd hca op al ar ho tgt).1
      cases hdval : d
      · refine ⟨[⟨"beginRecovery", []⟩, evCheck, evResume],
          ⟨0, 1, false, false, true, true, true, false⟩, ?_, rfl, ?_, ?_⟩
        · simp only [runTrace, Option.bind, h1, h2, hdval, dueVerdictOf, Bool.false_eq_true, ↓reduceIte]
          rfl
        · intro _ _; exact ⟨fun hc => absurd hc (by simp), fun _ => ⟨rfl, rfl, rfl⟩⟩
        · intro _ hc; omega
      · refine ⟨[⟨"beginRecovery", []⟩, evCheck, evResume],
          ⟨1, 2, false, true, false, false, true, false⟩, ?_, rfl, ?_, ?_⟩
        · simp only [runTrace, Option.bind, h1, h2, hdval, dueVerdictOf, ↓reduceIte]
          rfl
        · intro _ _; exact ⟨fun _ => ⟨rfl, rfl⟩, fun hc => absurd hc (by simp)⟩
        · intro _ hc; omega
    · -- file = absent
      refine ⟨[⟨"beginRecovery", []⟩, evResume],
        ⟨1, 0, false, true, true, true, true, false⟩, rfl, rfl,
        fun _ hc => by rcases hc with hc | hc <;> omega,
        fun _ hc => by omega⟩
    · -- file = replaced
      refine ⟨[⟨"beginRecovery", []⟩, evResume],
        ⟨2, 0, false, false, true, true, true, false⟩, rfl, rfl,
        fun _ hc => by rcases hc with hc | hc <;> omega,
        fun _ _ => ⟨rfl, rfl⟩⟩
    · -- file = unreadable: beginRecovery -> recoverReadable -> checkDue(current facts) -> resumeShardMember
      let x1 : SGC := ⟨3, 0, true, dec, set, sc, rewr, false⟩
      let x2 : SGC := ⟨0, 0, true, dec, set, sc, rewr, false⟩
      have h1 : step M p (enc ⟨3, ds, true, dec, set, sc, rewr, busy⟩) ⟨"beginRecovery", []⟩ = some (enc x1) := by
        rw [step_beginRecovery]; rfl
      have h2 : step M p (enc x1) ⟨"recoverReadable", []⟩ = some (enc x2) := by
        rw [step_recoverReadable p x1 (by omega)]; rfl
      have h3 : step M p (enc x2) evCheck = some (enc { x2 with dueState := dueVerdictOf d }) :=
        (checkDue_complete_spec p x2 sd hca op al ar ho tgt).1
      cases hdval : d
      · refine ⟨[⟨"beginRecovery", []⟩, ⟨"recoverReadable", []⟩, evCheck, evResume],
          ⟨0, 1, false, false, true, true, true, false⟩, ?_, rfl, ?_, ?_⟩
        · simp only [runTrace, Option.bind, h1, h2, h3, hdval, dueVerdictOf, Bool.false_eq_true, ↓reduceIte]
          rfl
        · intro _ _; exact ⟨fun hc => absurd hc (by simp), fun _ => ⟨rfl, rfl, rfl⟩⟩
        · intro _ hc; omega
      · refine ⟨[⟨"beginRecovery", []⟩, ⟨"recoverReadable", []⟩, evCheck, evResume],
          ⟨1, 2, false, true, false, false, true, false⟩, ?_, rfl, ?_, ?_⟩
        · simp only [runTrace, Option.bind, h1, h2, h3, hdval, dueVerdictOf, ↓reduceIte]
          rfl
        · intro _ _; exact ⟨fun _ => ⟨rfl, rfl⟩, fun hc => absurd hc (by simp)⟩
        · intro _ hc; omega

/-! ## Non-vacuous reachability witnesses from `initial` -/

/-- Witness 1: `checkDue(archived taskOther) → stageIntent → externalReplace →
resumeShardMember` reaches `handsOffToScan = true` and `isConverged = true`. -/
theorem witness_hash_change_hands_off_to_scan (p : Params) :
    ∃ s4 : State,
      Reachable M p s4 ∧
      s4 = enc ⟨2, 0, false, false, true, true, true, false⟩ ∧
      evalQuery M p s4 handsOffToScanQuery = some (boolV true) ∧
      evalQuery M p s4 isConvergedQuery = some (boolV true) := by
  let evDue := mkCheckDue true true ⟨3, by decide⟩ false true true ⟨3, by decide⟩
  have h0 : Reachable M p (enc ⟨0, 0, false, false, false, false, false, false⟩) := Reachable.init
  have h1 : Reachable M p (enc ⟨0, 2, false, false, false, false, false, false⟩) :=
    Reachable.step evDue h0 rfl
  have h2 : Reachable M p (enc ⟨0, 2, true, false, false, false, false, false⟩) :=
    Reachable.step ⟨"stageIntent", [boolV false, boolV false, boolV false]⟩ h1 rfl
  have h3 : Reachable M p (enc ⟨2, 0, true, false, false, false, false, false⟩) :=
    Reachable.step ⟨"externalReplace", []⟩ h2 rfl
  have h4 : Reachable M p (enc ⟨2, 0, false, false, true, true, true, false⟩) :=
    Reachable.step ⟨"resumeShardMember", [boolV false, boolV false, boolV false, boolV false, boolV true, boolV true]⟩
      h3 rfl
  exact ⟨_, h4, rfl, rfl, rfl⟩

/-- Witness 2: `checkDue(due) → stageIntent → beginRecovery (clears stale due,
refusing resume) → checkDue(notDue) → resumeShardMember` reaches `handsOffToScan`
without deleting the file, while `rewriteOk = false` keeps `inIntent = true`
and `canCountSettled = false`. -/
theorem witness_not_due_handoff_and_rewrite_failure (p : Params) :
    ∃ sCleared sHandoff sFail : State,
      Reachable M p sCleared ∧ Reachable M p sHandoff ∧ Reachable M p sFail ∧
      step M p sCleared ⟨"resumeShardMember",
        [boolV false, boolV false, boolV false, boolV false, boolV true, boolV true]⟩ = none ∧
      evalQuery M p sHandoff handsOffToScanQuery = some (boolV true) ∧
      evalQuery M p sFail canCountSettledQuery = some (boolV false) ∧
      evalQuery M p sFail intentPreservedQuery = some (boolV true) := by
  let evDue := mkCheckDue true true ⟨3, by decide⟩ false true true ⟨3, by decide⟩
  let evNotDue := mkCheckDue true true ⟨3, by decide⟩ false false true ⟨3, by decide⟩
  have h0 : Reachable M p (enc ⟨0, 0, false, false, false, false, false, false⟩) := Reachable.init
  have h1 : Reachable M p (enc ⟨0, 2, false, false, false, false, false, false⟩) :=
    Reachable.step evDue h0 rfl
  have h2 : Reachable M p (enc ⟨0, 2, true, false, false, false, false, false⟩) :=
    Reachable.step ⟨"stageIntent", [boolV false, boolV false, boolV false]⟩ h1 rfl
  have h3 : Reachable M p (enc ⟨0, 0, true, false, false, false, false, false⟩) :=
    Reachable.step ⟨"beginRecovery", []⟩ h2 rfl
  have h4 : Reachable M p (enc ⟨0, 1, true, false, false, false, false, false⟩) :=
    Reachable.step evNotDue h3 rfl
  have hHandoff : Reachable M p (enc ⟨0, 1, false, false, true, true, true, false⟩) :=
    Reachable.step ⟨"resumeShardMember", [boolV false, boolV false, boolV false, boolV false, boolV true, boolV true]⟩
      h4 rfl
  have hFail : Reachable M p (enc ⟨0, 1, true, false, true, false, false, false⟩) :=
    Reachable.step ⟨"resumeShardMember", [boolV false, boolV false, boolV false, boolV false, boolV true, boolV false]⟩
      h4 rfl
  exact ⟨_, _, _, h3, hHandoff, hFail, rfl, rfl, rfl, rfl⟩

/-- Witness 3: `checkDue(due) → stageIntent → externalUnreadable →
resumeShardMember` safely preserves the intent; `recoverReadable` clears stale
`dueState` so `resumeShardMember` is refused until a fresh `checkDue` re-verifies
current facts, after which `resumeShardMember` deletes and converges. -/
theorem witness_unreadable_recovers_and_converges (p : Params) :
    ∃ sBlocked sRecovered sDone : State,
      Reachable M p sBlocked ∧ Reachable M p sRecovered ∧ Reachable M p sDone ∧
      sBlocked = enc ⟨3, 0, true, true, false, false, true, false⟩ ∧
      evalQuery M p sBlocked intentPreservedQuery = some (boolV true) ∧
      step M p sRecovered ⟨"resumeShardMember",
        [boolV false, boolV false, boolV false, boolV false, boolV true, boolV true]⟩ = none ∧
      sDone = enc ⟨1, 2, false, true, false, false, true, false⟩ ∧
      evalQuery M p sDone isConvergedQuery = some (boolV true) := by
  let evDue := mkCheckDue true true ⟨3, by decide⟩ false true true ⟨3, by decide⟩
  have h0 : Reachable M p (enc ⟨0, 0, false, false, false, false, false, false⟩) := Reachable.init
  have h1 : Reachable M p (enc ⟨0, 2, false, false, false, false, false, false⟩) :=
    Reachable.step evDue h0 rfl
  have h2 : Reachable M p (enc ⟨0, 2, true, false, false, false, false, false⟩) :=
    Reachable.step ⟨"stageIntent", [boolV false, boolV false, boolV false]⟩ h1 rfl
  have h3 : Reachable M p (enc ⟨3, 0, true, false, false, false, false, false⟩) :=
    Reachable.step ⟨"externalUnreadable", []⟩ h2 rfl
  have h4 : Reachable M p (enc ⟨3, 0, true, true, false, false, true, false⟩) :=
    Reachable.step ⟨"resumeShardMember", [boolV false, boolV false, boolV false, boolV false, boolV true, boolV true]⟩
      h3 rfl
  have h5 : Reachable M p (enc ⟨0, 0, true, true, false, false, true, false⟩) :=
    Reachable.step ⟨"recoverReadable", []⟩ h4 rfl
  have h6 : Reachable M p (enc ⟨0, 2, true, true, false, false, true, false⟩) :=
    Reachable.step evDue h5 rfl
  have h7 : Reachable M p (enc ⟨1, 2, false, true, false, false, true, false⟩) :=
    Reachable.step ⟨"resumeShardMember", [boolV false, boolV false, boolV false, boolV false, boolV true, boolV true]⟩
      h6 rfl
  exact ⟨_, _, _, h4, h5, h7, rfl, rfl, rfl, rfl, rfl⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``checkDue_complete_spec,
  ``checkDue_short_circuit_sound,
  ``stale_due_cleared_on_recovery,
  ``batch_and_shard_delete_require_checkDue_and_intent,
  ``hash_changed_and_not_due_both_hand_off_to_scan,
  ``settle_count_requires_intent_rewrite,
  ``pending_or_import_or_dryRun_never_mutates,
  ``never_deletes_inuse_pending_or_replaced_receipt,
  ``unreadable_blocked_until_recoverReadable,
  ``shard_lockBusy_preserves_suffix,
  ``shard_suffix_replay_converges,
  ``arbitrary_cut_restart_converges,
  ``witness_hash_change_hands_off_to_scan,
  ``witness_not_due_handoff_and_rewrite_failure,
  ``witness_unreadable_recovers_and_converges
]

end KanderFormal.Proofs.ServerGCReceipt
