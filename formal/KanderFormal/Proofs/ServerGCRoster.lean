import KanderFormal.Machines.ServerGCRoster
import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar

/-! Proofs for server GC staged roster cleanup (`Machines.ServerGCRoster`,
`internal/server/gc_rosters.go`).

External Trusted Computing Base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by `depth := 4` differential vector replay plus targeted multi-step traces
   and source SHA-256 checks in `scripts/formal-check.sh`.
3. OS/filesystem/server guarantees in `internal/server/gc_rosters.go`: project
   maintenance lock (`target.enter`), non-blocking project board mutex
   (`target.lock`), no-follow regular-file/directory inspection and removal
   (`internal/fs`), accurate server clock (`g.now()`), and fail-closed
   `publications/*.json` / `integrations/<target>/current.json` reads. -/
namespace KanderFormal.Proofs.ServerGCRoster

open KanderFormal KanderFormal.Machines.ServerGCRoster KanderFormal.Proofs.Scalar

private abbrev M := serverGCRosterMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Decoded state of `ServerGCRoster`.
- `kind`: 0 = publication, 1 = integration.
- `verdict`: 0 = unchecked, 1 = skip, 2 = planDelete, 3 = delete, 4 = removed,
  5 = kept, 6 = stopped.
- `phase`: 0 = intact, 1 = headGone, 2 = partsGone. -/
structure SGR where
  kind : Nat
  verdict : Nat
  phase : Nat
  headPresent : Bool
  partsPresent : Bool
  dryRun : Bool
  deriving DecidableEq

def enc (x : SGR) : State :=
  [ ("kind", enumV x.kind),
    ("verdict", enumV x.verdict),
    ("phase", enumV x.phase),
    ("headPresent", boolV x.headPresent),
    ("partsPresent", boolV x.partsPresent),
    ("dryRun", boolV x.dryRun) ]

/-- Inductive safety invariant for `ServerGCRoster`:
1. Enum fields stay in bounds (`kind < 2`, `verdict < 7`, `phase < 3`).
2. `verdict = delete (3) → dryRun = false` (a dry run can NEVER reach `delete`).
3. `headPresent = true → kind = integration (1)` (`publication` never has a head).
4. `phase = headGone (1) → headPresent = false`.
5. `phase = partsGone (2) → headPresent = false ∧ partsPresent = false`.
6. `verdict = removed (4) → headPresent = false ∧ partsPresent = false ∧ dryRun = false`.
7. `dryRun = true → phase = intact (0) ∧ partsPresent = true`. -/
def Good (x : SGR) : Prop :=
  x.kind < 2 ∧
  x.verdict < 7 ∧
  x.phase < 3 ∧
  (x.verdict = 3 → x.dryRun = false) ∧
  (x.headPresent = true → x.kind = 1) ∧
  (x.phase = 1 → x.headPresent = false) ∧
  (x.phase = 2 → x.headPresent = false ∧ x.partsPresent = false) ∧
  (x.verdict = 4 → x.headPresent = false ∧ x.partsPresent = false ∧ x.dryRun = false) ∧
  (x.dryRun = true → x.phase = 0 ∧ x.partsPresent = true)

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∃ x : SGR, s = enc x ∧ Good x

private theorem size_kind : M.enumSize "rosterKind" = some 2 := rfl

def expectedVerdict (importPend txPending lockBusy damaged activeRef ageDue dryRun : Bool) : Nat :=
  if importPend || txPending || lockBusy then 6
  else if damaged then 5
  else if activeRef || !ageDue then 1
  else if dryRun then 2
  else 3

/-! ## Step lemmas -/

theorem step_evaluate (p : Params) (x : SGR) (hv : x.verdict < 7) (hp : x.phase < 3)
    (kind : Fin 2) (hasHead importPend txPending lockBusy damaged activeRef ageDue dryRun : Bool) :
    step M p (enc x) ⟨"evaluate", [
      enumV kind.val, boolV hasHead, boolV importPend, boolV txPending,
      boolV lockBusy, boolV damaged, boolV activeRef, boolV ageDue, boolV dryRun
    ]⟩ =
      if x.verdict = 0 ∧ x.phase = 0 then
        some (enc ⟨kind.val,
          expectedVerdict importPend txPending lockBusy damaged activeRef ageDue dryRun,
          0, (kind.val == 1) && hasHead, true, dryRun⟩)
      else none := by
  rcases x with ⟨k, v, ph, hd, pt, dr⟩
  rcases kind with ⟨kv, hkv⟩
  simp only at hv hp
  have hv' : v = 0 ∨ v = 1 ∨ v = 2 ∨ v = 3 ∨ v = 4 ∨ v = 5 ∨ v = 6 := by omega
  have hp' : ph = 0 ∨ ph = 1 ∨ ph = 2 := by omega
  have hk' : kv = 0 ∨ kv = 1 := by omega
  rcases hv' with rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · rcases hp' with rfl | rfl | rfl
    · rcases hk' with rfl | rfl <;> cases hasHead
      all_goals
        cases importPend
        · cases txPending
          · cases lockBusy
            · cases damaged
              · cases activeRef
                · cases ageDue
                  · rfl
                  · cases dryRun <;> rfl
                · rfl
              · rfl
            · rfl
          · rfl
        · rfl
    · rcases hk' with rfl | rfl <;> rfl
    · rcases hk' with rfl | rfl <;> rfl
  all_goals
    rcases hp' with rfl | rfl | rfl <;> rcases hk' with rfl | rfl <;> rfl

theorem step_removeHead (p : Params) (x : SGR) (hk : x.kind < 2) (hv : x.verdict < 7) (ok : Bool) :
    step M p (enc x) ⟨"removeHead", [boolV ok]⟩ =
      if x.verdict = 3 ∧ x.dryRun = false ∧ x.kind = 1 ∧ x.headPresent = true ∧ x.partsPresent = true then
        some (enc { x with
          headPresent := !ok,
          phase := if ok then 1 else 0,
          verdict := if ok then 3 else 5 })
      else none := by
  rcases x with ⟨k, v, ph, hd, pt, dr⟩
  simp only at hk hv
  have hk' : k = 0 ∨ k = 1 := by omega
  have hv' : v = 0 ∨ v = 1 ∨ v = 2 ∨ v = 3 ∨ v = 4 ∨ v = 5 ∨ v = 6 := by omega
  rcases hv' with rfl | rfl | rfl | rfl | rfl | rfl | rfl
  case inr.inr.inr.inl =>
    rcases hk' with rfl | rfl <;> cases dr <;> cases hd <;> cases pt <;> cases ok <;> rfl
  all_goals rfl

theorem step_removeParts (p : Params) (x : SGR) (hv : x.verdict < 7) (hp : x.phase < 3) (ok : Bool) :
    step M p (enc x) ⟨"removeParts", [boolV ok]⟩ =
      if x.verdict = 3 ∧ x.dryRun = false ∧ x.headPresent = false ∧ x.partsPresent = true then
        some (enc { x with
          partsPresent := !ok,
          phase := if ok then 2 else x.phase,
          verdict := if ok then 3 else 5 })
      else none := by
  rcases x with ⟨k, v, ph, hd, pt, dr⟩
  simp only at hv hp
  have hv' : v = 0 ∨ v = 1 ∨ v = 2 ∨ v = 3 ∨ v = 4 ∨ v = 5 ∨ v = 6 := by omega
  have hp' : ph = 0 ∨ ph = 1 ∨ ph = 2 := by omega
  rcases hv' with rfl | rfl | rfl | rfl | rfl | rfl | rfl
  case inr.inr.inr.inl =>
    rcases hp' with rfl | rfl | rfl <;> cases dr <;> cases hd <;> cases pt <;> cases ok <;> rfl
  all_goals rfl

theorem step_finishClean (p : Params) (x : SGR) (hv : x.verdict < 7) (ok : Bool) :
    step M p (enc x) ⟨"finishClean", [boolV ok]⟩ =
      if x.verdict = 3 ∧ x.dryRun = false ∧ x.headPresent = false ∧ x.partsPresent = false then
        some (enc { x with verdict := if ok then 4 else 5 })
      else none := by
  rcases x with ⟨k, v, ph, hd, pt, dr⟩
  simp only at hv
  have hv' : v = 0 ∨ v = 1 ∨ v = 2 ∨ v = 3 ∨ v = 4 ∨ v = 5 ∨ v = 6 := by omega
  rcases hv' with rfl | rfl | rfl | rfl | rfl | rfl | rfl
  case inr.inr.inr.inl =>
    cases dr <;> cases hd <;> cases pt <;> cases ok <;> rfl
  all_goals rfl

/-! ## Inductive invariant: `init`, `step_inv`, `reachable_inv` -/

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, ⟨0, 0, 0, false, true, false⟩, rfl, ?_⟩
  simp [Good]

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = evaluateEvent ∨ ev = removeHeadEvent ∨ ev = removePartsEvent ∨ ev = finishCleanEvent := by
  simpa [M, serverGCRosterMachine] using h

private theorem args_1b {p : Params} {n : String} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p [boolArg n] vs = some args) :
    ∃ b, vs = [boolV b] := by
  dsimp only [boolArg] at h
  obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons h
  obtain ⟨b, rfl⟩ := conforms_bool c1
  obtain ⟨rfl, -⟩ := bindArgs_nil h1
  exact ⟨b, rfl⟩

private theorem args_evaluate {p : Params} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p evaluateEvent.args vs = some args) :
    ∃ (kind : Fin 2) (b1 b2 b3 b4 b5 b6 b7 b8 : Bool),
      vs = [enumV kind.val, boolV b1, boolV b2, boolV b3, boolV b4, boolV b5, boolV b6, boolV b7, boolV b8] := by
  dsimp only [evaluateEvent, boolArg] at h
  obtain ⟨v0, vs0, _, rfl, c0, h0, -⟩ := bindArgs_cons h
  obtain ⟨kv, rfl, hkv⟩ := conforms_enum size_kind c0
  obtain ⟨v1, vs1, _, rfl, c1, h1, -⟩ := bindArgs_cons h0
  obtain ⟨b1, rfl⟩ := conforms_bool c1
  obtain ⟨v2, vs2, _, rfl, c2, h2, -⟩ := bindArgs_cons h1
  obtain ⟨b2, rfl⟩ := conforms_bool c2
  obtain ⟨v3, vs3, _, rfl, c3, h3, -⟩ := bindArgs_cons h2
  obtain ⟨b3, rfl⟩ := conforms_bool c3
  obtain ⟨v4, vs4, _, rfl, c4, h4, -⟩ := bindArgs_cons h3
  obtain ⟨b4, rfl⟩ := conforms_bool c4
  obtain ⟨v5, vs5, _, rfl, c5, h5, -⟩ := bindArgs_cons h4
  obtain ⟨b5, rfl⟩ := conforms_bool c5
  obtain ⟨v6, vs6, _, rfl, c6, h6, -⟩ := bindArgs_cons h5
  obtain ⟨b6, rfl⟩ := conforms_bool c6
  obtain ⟨v7, vs7, _, rfl, c7, h7, -⟩ := bindArgs_cons h6
  obtain ⟨b7, rfl⟩ := conforms_bool c7
  obtain ⟨v8, vs8, _, rfl, c8, h8, -⟩ := bindArgs_cons h7
  obtain ⟨b8, rfl⟩ := conforms_bool c8
  obtain ⟨rfl, -⟩ := bindArgs_nil h8
  exact ⟨⟨kv, hkv⟩, b1, b2, b3, b4, b5, b6, b7, b8, rfl⟩

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' := by
  obtain ⟨hconf, x, rfl, hgood⟩ := hi
  refine ⟨step_preserves_conforms hconf hstep, ?_⟩
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event hstep
  obtain ⟨hk, hv, hp, hdel, hhd, hp1, hp2, hrem, hdr⟩ := hgood
  cases e with | mk en ea =>
  simp only at hname; subst hname
  rcases events_cases hev with rfl | rfl | rfl | rfl
  · obtain ⟨kind, hasHead, importPend, txPending, lockBusy, damaged, activeRef, ageDue, dryRun, rfl⟩ :=
      args_evaluate hargs
    dsimp only [evaluateEvent] at hstep
    rw [step_evaluate p x hv hp kind hasHead importPend txPending lockBusy damaged activeRef ageDue dryRun] at hstep
    split at hstep
    · cases hstep
      refine ⟨_, rfl, ?_⟩
      refine ⟨kind.isLt, ?_, by show 0 < 3; decide, ?_, ?_, ?_, ?_, ?_, ?_⟩
      · dsimp only [expectedVerdict]
        cases importPend <;> cases txPending <;> cases lockBusy <;> cases damaged <;>
          cases activeRef <;> cases ageDue <;> cases dryRun <;> decide
      · intro hv3; dsimp only [expectedVerdict] at hv3 ⊢
        cases importPend <;> cases txPending <;> cases lockBusy <;> cases damaged <;>
          cases activeRef <;> cases ageDue <;> cases dryRun <;> simp at hv3 ⊢
      · intro hh; rcases kind with ⟨kv, hkv⟩; simp only [Bool.and_eq_true, beq_iff_eq] at hh ⊢; exact hh.1
      · intro h; cases h
      · intro h; cases h
      · intro hv4; dsimp only [expectedVerdict] at hv4
        cases importPend <;> cases txPending <;> cases lockBusy <;> cases damaged <;>
          cases activeRef <;> cases ageDue <;> cases dryRun <;> simp at hv4
      · intro _; exact ⟨rfl, rfl⟩
    · cases hstep
  · obtain ⟨ok, rfl⟩ := args_1b hargs
    dsimp only [removeHeadEvent] at hstep
    rw [step_removeHead p x hk hv ok] at hstep
    split at hstep
    · next hcond =>
      cases hstep
      obtain ⟨_, hdr0, hk1, _, _⟩ := hcond
      refine ⟨_, rfl, ?_⟩
      cases ok <;> simp [Good, hk1, hdr0]
    · cases hstep
  · obtain ⟨ok, rfl⟩ := args_1b hargs
    dsimp only [removePartsEvent] at hstep
    rw [step_removeParts p x hv hp ok] at hstep
    split at hstep
    · next hcond =>
      cases hstep
      obtain ⟨_, hdr0, hhd0, hpt0⟩ := hcond
      refine ⟨_, rfl, ?_⟩
      cases ok
      · simp [Good, hk, hp, hhd0, hdr0]
        intro hph2
        have := (hp2 hph2).2
        rw [hpt0] at this
        exact Bool.noConfusion this
      · simp [Good, hk, hhd0, hdr0]
    · cases hstep
  · obtain ⟨ok, rfl⟩ := args_1b hargs
    dsimp only [finishCleanEvent] at hstep
    rw [step_finishClean p x hv ok] at hstep
    split at hstep
    · next hcond =>
      cases hstep
      obtain ⟨_, hdr0, hhd0, hpt0⟩ := hcond
      refine ⟨_, rfl, ?_⟩
      cases ok <;> simp [Good, hk, hp, hhd0, hpt0, hdr0]
    · cases hstep

theorem reachable_inv {p : Params} {s : State} (hr : Reachable M p s) : Inv p s := by
  induction hr with
  | init => exact init p
  | step _ _ hs ih => exact step_inv p _ _ _ ih hs

/-! ## Safety theorems -/

/-- Exact specification of `evaluate` from the initial state across all 512 input combinations. -/
theorem evaluate_complete_spec (p : Params) (kind : Fin 2)
    (hasHead importPend txPending lockBusy damaged activeRef ageDue dryRun : Bool) :
    let v := expectedVerdict importPend txPending lockBusy damaged activeRef ageDue dryRun
    step M p (initial M p) ⟨"evaluate", [
      enumV kind.val, boolV hasHead, boolV importPend, boolV txPending,
      boolV lockBusy, boolV damaged, boolV activeRef, boolV ageDue, boolV dryRun
    ]⟩ = some (enc ⟨kind.val, v, 0, (kind.val == 1) && hasHead, true, dryRun⟩) := by
  simpa [initial, initVal, M, serverGCRosterMachine, enc] using
    step_evaluate p ⟨0, 0, 0, false, true, false⟩ (by decide) (by decide)
      kind hasHead importPend txPending lockBusy damaged activeRef ageDue dryRun

/-- Any blocking precondition (`importPend`, `txPending`, `lockBusy`, `damaged`,
`activeRef`, `!ageDue`, or `dryRun`) NEVER authorizes deletion (`canMutate = false`). -/
theorem blocked_never_deletes (p : Params) (kind : Fin 2)
    (hasHead importPend txPending lockBusy damaged activeRef ageDue dryRun : Bool)
    (hblock : importPend = true ∨ txPending = true ∨ lockBusy = true ∨ damaged = true ∨
      activeRef = true ∨ ageDue = false ∨ dryRun = true) :
    ∃ s', step M p (initial M p) ⟨"evaluate", [
      enumV kind.val, boolV hasHead, boolV importPend, boolV txPending,
      boolV lockBusy, boolV damaged, boolV activeRef, boolV ageDue, boolV dryRun
    ]⟩ = some s' ∧
    evalQuery M p s' canMutateQuery = some (boolV false) ∧
    evalQuery M p s' canDeleteHeadQuery = some (boolV false) ∧
    evalQuery M p s' canDeletePartsQuery = some (boolV false) ∧
    evalQuery M p s' canFinishCleanQuery = some (boolV false) := by
  refine ⟨_, evaluate_complete_spec p kind hasHead importPend txPending lockBusy damaged activeRef ageDue dryRun, ?_⟩
  rcases kind with ⟨kv, hkv⟩
  have hk' : kv = 0 ∨ kv = 1 := by omega
  rcases hk' with rfl | rfl <;> cases hasHead
  all_goals
    cases importPend
    · cases txPending
      · cases lockBusy
        · cases damaged
          · cases activeRef
            · cases ageDue
              · exact ⟨rfl, rfl, rfl, rfl⟩
              · cases dryRun
                · simp at hblock
                · exact ⟨rfl, rfl, rfl, rfl⟩
            · exact ⟨rfl, rfl, rfl, rfl⟩
          · exact ⟨rfl, rfl, rfl, rfl⟩
        · exact ⟨rfl, rfl, rfl, rfl⟩
      · exact ⟨rfl, rfl, rfl, rfl⟩
    · exact ⟨rfl, rfl, rfl, rfl⟩

/-- Active references (`prepared` publication or `reserved`/`pushing` integration)
and rosters inside `--older-than` retention classify as `skip` (NEVER `kept`,
NEVER `delete`). -/
theorem protected_or_young_skips_never_kept (p : Params) (kind : Fin 2)
    (hasHead activeRef ageDue dryRun : Bool)
    (hprot : activeRef = true ∨ ageDue = false) :
    ∃ s', step M p (initial M p) ⟨"evaluate", [
      enumV kind.val, boolV hasHead, boolV false, boolV false,
      boolV false, boolV false, boolV activeRef, boolV ageDue, boolV dryRun
    ]⟩ = some s' ∧
    evalQuery M p s' isSkippedQuery = some (boolV true) ∧
    evalQuery M p s' isKeptQuery = some (boolV false) ∧
    evalQuery M p s' canMutateQuery = some (boolV false) := by
  refine ⟨_, evaluate_complete_spec p kind hasHead false false false false activeRef ageDue dryRun, ?_⟩
  rcases kind with ⟨kv, hkv⟩
  have hk' : kv = 0 ∨ kv = 1 := by omega
  rcases hk' with rfl | rfl <;> cases hasHead <;> cases activeRef <;> cases ageDue <;> cases dryRun
  all_goals first | exact ⟨rfl, rfl, rfl⟩ | simp at hprot

/-- Damaged/corrupt/unexpected entries classify as `kept` and NEVER authorize mutation. -/
theorem damaged_becomes_kept_never_mutates (p : Params) (kind : Fin 2)
    (hasHead activeRef ageDue dryRun : Bool) :
    ∃ s', step M p (initial M p) ⟨"evaluate", [
      enumV kind.val, boolV hasHead, boolV false, boolV false,
      boolV false, boolV true, boolV activeRef, boolV ageDue, boolV dryRun
    ]⟩ = some s' ∧
    evalQuery M p s' isKeptQuery = some (boolV true) ∧
    evalQuery M p s' canMutateQuery = some (boolV false) := by
  refine ⟨_, evaluate_complete_spec p kind hasHead false false false true activeRef ageDue dryRun, ?_⟩
  rcases kind with ⟨kv, hkv⟩
  have hk' : kv = 0 ∨ kv = 1 := by omega
  rcases hk' with rfl | rfl <;> cases hasHead <;> cases activeRef <;> cases ageDue <;> cases dryRun <;>
    exact ⟨rfl, rfl⟩

/-- Any reachable state with `dryRun = true` refuses all mutation events and
satisfies `canMutate = false`. -/
theorem dryRun_never_mutates {p : Params} {s : State} (hr : Reachable M p s)
    (hdr : lookup "dryRun" s = some (boolV true)) (ok : Bool) :
    evalQuery M p s canMutateQuery = some (boolV false) ∧
    step M p s ⟨"removeHead", [boolV ok]⟩ = none ∧
    step M p s ⟨"removeParts", [boolV ok]⟩ = none ∧
    step M p s ⟨"finishClean", [boolV ok]⟩ = none := by
  obtain ⟨_, x, rfl, hk, hv, hp, hdel, _, _, _, _, _⟩ := reachable_inv hr
  have hdry : x.dryRun = true := by
    simp [enc, lookup, boolV] at hdr; exact hdr
  refine ⟨?_, ?_, ?_, ?_⟩
  · rcases x with ⟨k, v, ph, hd, pt, dr⟩
    simp only at hv hdry
    subst hdry
    have hv' : v = 0 ∨ v = 1 ∨ v = 2 ∨ v = 3 ∨ v = 4 ∨ v = 5 ∨ v = 6 := by omega
    rcases hv' with rfl | rfl | rfl | rfl | rfl | rfl | rfl <;> rfl
  · rw [step_removeHead p x hk hv ok]; simp [hdry]
  · rw [step_removeParts p x hv hp ok]; simp [hdry]
  · rw [step_finishClean p x hv ok]; simp [hdry]

/-- Crash-safe deletion order for `integration-rosters/`: while `head.json` is
still present (`headPresent = true`), `removeParts` and `finishClean` are
refused (`canDeleteParts = false`, `canFinishClean = false`). -/
theorem integration_parts_require_head_gone {p : Params} {s : State} (hr : Reachable M p s)
    (hhd : lookup "headPresent" s = some (boolV true)) (ok : Bool) :
    evalQuery M p s canDeletePartsQuery = some (boolV false) ∧
    step M p s ⟨"removeParts", [boolV ok]⟩ = none ∧
    step M p s ⟨"finishClean", [boolV ok]⟩ = none := by
  obtain ⟨_, x, rfl, _, hv, hp, _, _, _, _, _, _⟩ := reachable_inv hr
  have hh : x.headPresent = true := by
    simp [enc, lookup, boolV] at hhd; exact hhd
  refine ⟨?_, ?_, ?_⟩
  · rcases x with ⟨k, v, ph, hd, pt, dr⟩
    simp only at hv hh; subst hh
    have hv' : v = 0 ∨ v = 1 ∨ v = 2 ∨ v = 3 ∨ v = 4 ∨ v = 5 ∨ v = 6 := by omega
    rcases hv' with rfl | rfl | rfl | rfl | rfl | rfl | rfl <;> cases dr <;> cases pt <;> rfl
  · rw [step_removeParts p x hv hp ok]; simp [hh]
  · rw [step_finishClean p x hv ok]; simp [hh]

/-- Directory cleanup (`finishClean`) is refused until both `head.json` and
`parts/*.json` are gone. -/
theorem finishClean_requires_files_gone {p : Params} {s : State} (hr : Reachable M p s)
    (hrem : lookup "headPresent" s = some (boolV true) ∨ lookup "partsPresent" s = some (boolV true))
    (ok : Bool) :
    step M p s ⟨"finishClean", [boolV ok]⟩ = none := by
  obtain ⟨_, x, rfl, _, hv, _⟩ := reachable_inv hr
  rw [step_finishClean p x hv ok]
  rcases hrem with h | h
  · have hh : x.headPresent = true := by simp [enc, lookup, boolV] at h; exact h
    simp [hh]
  · have hp : x.partsPresent = true := by simp [enc, lookup, boolV] at h; exact h
    simp [hp]

private theorem kept_refuses_mutations (p : Params) (x : SGR) (hk : x.kind < 2) (hp : x.phase < 3) (hv : x.verdict = 5) (ok : Bool) :
    evalQuery M p (enc x) isKeptQuery = some (boolV true) ∧
    step M p (enc x) ⟨"removeHead", [boolV ok]⟩ = none ∧
    step M p (enc x) ⟨"removeParts", [boolV ok]⟩ = none ∧
    step M p (enc x) ⟨"finishClean", [boolV ok]⟩ = none := by
  have hvlt : x.verdict < 7 := by omega
  refine ⟨?_, ?_, ?_, ?_⟩
  · rcases x with ⟨k, v, ph, hd, pt, dr⟩; simp only at hv; subst hv; rfl
  · rw [step_removeHead p x hk hvlt ok]; simp [hv]
  · rw [step_removeParts p x hvlt hp ok]; simp [hv]
  · rw [step_finishClean p x hvlt ok]; simp [hv]

/-- A removal failure (`ok = false` on `removeHead`, `removeParts`, or
`finishClean`) transitions to `kept` (`isKept = true`) and refuses every
subsequent mutation. -/
theorem failure_transitions_to_kept_terminal {p : Params} {s s' : State}
    (hr : Reachable M p s) (evName : String)
    (hname : evName = "removeHead" ∨ evName = "removeParts" ∨ evName = "finishClean")
    (hs : step M p s ⟨evName, [boolV false]⟩ = some s') (ok : Bool) :
    evalQuery M p s' isKeptQuery = some (boolV true) ∧
    step M p s' ⟨"removeHead", [boolV ok]⟩ = none ∧
    step M p s' ⟨"removeParts", [boolV ok]⟩ = none ∧
    step M p s' ⟨"finishClean", [boolV ok]⟩ = none := by
  obtain ⟨_, x, rfl, hk, hv, hp, _⟩ := reachable_inv hr
  rcases hname with rfl | rfl | rfl
  · rw [step_removeHead p x hk hv false] at hs
    split at hs
    · cases hs
      exact kept_refuses_mutations p { x with headPresent := !false, phase := 0, verdict := 5 } hk (by show 0 < 3; decide) rfl ok
    · cases hs
  · rw [step_removeParts p x hv hp false] at hs
    split at hs
    · cases hs
      exact kept_refuses_mutations p { x with partsPresent := !false, phase := x.phase, verdict := 5 } hk hp rfl ok
    · cases hs
  · rw [step_finishClean p x hv false] at hs
    split at hs
    · cases hs
      exact kept_refuses_mutations p { x with verdict := 5 } hk hp rfl ok
    · cases hs

/-! ## Concrete reachability witnesses -/

theorem witness_publication_3step_removed :
    let p : Params := fun _ => 0
    ∃ s1 s2 s3,
      step M p (initial M p) ⟨"evaluate", [enumV 0, boolV false, boolV false, boolV false, boolV false, boolV false, boolV false, boolV true, boolV false]⟩ = some s1 ∧
      step M p s1 ⟨"removeParts", [boolV true]⟩ = some s2 ∧
      step M p s2 ⟨"finishClean", [boolV true]⟩ = some s3 ∧
      evalQuery M p s3 isRemovedQuery = some (boolV true) := by
  refine ⟨_, _, _, rfl, rfl, rfl, rfl⟩

theorem witness_integration_4step_removed :
    let p : Params := fun _ => 0
    ∃ s1 s2 s3 s4,
      step M p (initial M p) ⟨"evaluate", [enumV 1, boolV true, boolV false, boolV false, boolV false, boolV false, boolV false, boolV true, boolV false]⟩ = some s1 ∧
      step M p s1 ⟨"removeHead", [boolV true]⟩ = some s2 ∧
      step M p s2 ⟨"removeParts", [boolV true]⟩ = some s3 ∧
      step M p s3 ⟨"finishClean", [boolV true]⟩ = some s4 ∧
      evalQuery M p s4 isRemovedQuery = some (boolV true) := by
  refine ⟨_, _, _, _, rfl, rfl, rfl, rfl, rfl⟩

theorem witness_integration_crash_after_head_converges :
    let p : Params := fun _ => 0
    ∃ s1 s2 s3,
      step M p (initial M p) ⟨"evaluate", [enumV 1, boolV false, boolV false, boolV false, boolV false, boolV false, boolV false, boolV true, boolV false]⟩ = some s1 ∧
      step M p s1 ⟨"removeParts", [boolV true]⟩ = some s2 ∧
      step M p s2 ⟨"finishClean", [boolV true]⟩ = some s3 ∧
      evalQuery M p s3 isRemovedQuery = some (boolV true) := by
  refine ⟨_, _, _, rfl, rfl, rfl, rfl⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``evaluate_complete_spec,
  ``blocked_never_deletes,
  ``protected_or_young_skips_never_kept,
  ``damaged_becomes_kept_never_mutates,
  ``dryRun_never_mutates,
  ``integration_parts_require_head_gone,
  ``finishClean_requires_files_gone,
  ``failure_transitions_to_kept_terminal,
  ``witness_publication_3step_removed,
  ``witness_integration_4step_removed,
  ``witness_integration_crash_after_head_converges
]

end KanderFormal.Proofs.ServerGCRoster
