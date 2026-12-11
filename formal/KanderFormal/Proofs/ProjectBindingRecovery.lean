import KanderFormal.Proofs.ProjectBinding

/-! Restart recovery convergence proofs for `Machines.ProjectBinding` (E4).

## Trusted Computing Base (TCB) assumptions

`binding_recovery_converges`, `binding_recovery_with_retry_converges`, and the
five constructive crash-cut witnesses below hold under these explicit
operational assumptions of the `internal/server` storage shell:

1. **Lean 4 kernel and standard axioms**: proofs rely only on `propext`,
   `Classical.choice`, and `Quot.sound`; the unverified Go/vector emitters are
   compensated by depth-4 differential vectors and SHA-256 source-digest checks.
2. **Lock ordering and serialization**: every mutation of `p.info.Remote`
   (`bindRepository`, `rebind`, `writeBinding`) acquires `p.lockBoard()` before
   `s.mu`, preventing deadlocks and racing mutations. First-bind registration
   (`bindRepository`) runs its `bindingBlockers()` scan outside `s.mu` and
   takes `s.mu` only in `publishBinding` for the in-memory/registry commit, so
   registration scans do not stall other projects; explicit `rebind` holds both
   `p.lockBoard()` and `s.mu` across its check/scan, write, and receipt scope.
3. **Atomic registry replacement**: `writeRegistry` (`writeJSON` /
   `fs.WriteTextAtomic`) replaces `projects.json` (including `binding_revisions`)
   atomically on the same volume, so a crash leaves either the complete prior
   registry or the complete new registry with `bindingRevisions[id] = attemptRev`.
4. **Durable write-ahead audit log and torn-tail framing**: `appendBindingLine`
   appends JSON lines to `control/binding-audit.jsonl` via `fs.OpenAppendFile`
   and `Sync`; `readBindingAudit` terminates a torn trailing line with `\n` and
   skips unparseable torn tails without modifying earlier lines.
5. **Eventual storage availability on restart**: after a crash or
   `bindingBroken` latch, storage becomes readable and writable so
   `openBindingAudit` can read `projects.json` and `control/binding-audit.jsonl`,
   append required void lines, and allow retries with `uint64` revision headroom.
-/
namespace KanderFormal.Proofs.ProjectBindingRecovery

open KanderFormal KanderFormal.Machines.ProjectBinding KanderFormal.Proofs.ProjectBinding

/-- Faithful recovery/retry events bound to the persisted disk state of `x`.
Once an attempt is already `applied` (`x.attempt = 2`), `rebindBegin` is
forbidden during recovery of that same key (the retry must replay via
`checkApplied` instead of committing a duplicate revision). -/
inductive FaithfulBindingEvent (x : PB) : Event → Prop where
  | recoverOpen :
      FaithfulBindingEvent x ⟨"recoverOpen", []⟩
  | checkApplied :
      FaithfulBindingEvent x ⟨"checkApplied", [boolV true]⟩
  | rollbackFirstBind :
      FaithfulBindingEvent x ⟨"rollbackFirstBind", []⟩
  | rebindVoid :
      FaithfulBindingEvent x ⟨"rebindVoid", []⟩
  | rebindBegin (tk : Nat) (htk : tk = 1 ∨ tk = 2) (hnotApp : x.attempt ≠ 2) :
      FaithfulBindingEvent x ⟨"rebindBegin",
        [enumV tk, boolV true, boolV true, boolV true, enumV 0,
         boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩
  | rebindCommit :
      FaithfulBindingEvent x ⟨"rebindCommit", []⟩
  | rebindFinish :
      FaithfulBindingEvent x ⟨"rebindFinish", []⟩

/-- Count of physical rebind commits (`rebindCommit`) in a step. -/
def stepCommits (e : Event) : Nat :=
  if e.name = "rebindCommit" then 1 else 0

/-- Multi-step faithful recovery trace accumulating the exact number of
`rebindCommit` transitions performed. -/
inductive FaithfulBindingTrace (p : Params) : PB → PB → Nat → Prop where
  | refl (x : PB) : FaithfulBindingTrace p x x 0
  | cons {x y z : PB} {e : Event} {k : Nat}
      (hstep : step M p (enc x) e = some (enc y))
      (hfaith : FaithfulBindingEvent x e)
      (rest : FaithfulBindingTrace p y z k) :
      FaithfulBindingTrace p x z (stepCommits e + k)

theorem FaithfulBindingTrace.trans {p : Params} {x y z : PB} {k1 k2 : Nat}
    (h1 : FaithfulBindingTrace p x y k1) (h2 : FaithfulBindingTrace p y z k2) :
    FaithfulBindingTrace p x z (k1 + k2) := by
  induction h1 with
  | refl _ => simpa using h2
  | cons hs hf _ ih =>
    simpa [Nat.add_assoc] using FaithfulBindingTrace.cons hs hf (ih h2)

theorem FaithfulBindingTrace.reachable {p : Params} {x y : PB} {k : Nat}
    (hr : Reachable M p (enc x)) (ht : FaithfulBindingTrace p x y k) :
    Reachable M p (enc y) := by
  induction ht with
  | refl _ => exact hr
  | cons hs _ _ ih => exact ih (.step _ hr hs)

/-- Consistent recovered idle state: not broken, idle phase, `pendingKind = 0`,
no orphaned unvoided unapplied audit attempt (`attempt ≠ 1`), and at most one
rebind commit. -/
structure BindingRecovered (x y : PB) (commits : Nat) : Prop where
  idle : y.phase = 0
  notBroken : y.broken = false
  noPending : y.pendingKind = 0
  noOrphanUnapplied : y.attempt ≠ 1
  revNonDecreasing : x.bindingRev ≤ y.bindingRev
  kindPreservedWhenZeroCommits : commits = 0 → y.kind = x.kind
  commitsLeOne : commits ≤ 1
  firstBindRestoredUnbound : x.phase = 1 → commits = 0 → y.kind = 0 ∧ y.bindingRev = 0
  replacedPreservesNoDup : x.phase = 3 →
    commits = 0 ∧ y.bindingRev = x.bindingRev ∧ y.attempt = 2 ∧
      step M (fun _ => max y.bindingRev 1) (enc y) ⟨"checkApplied", [boolV true]⟩ = some (enc y)
  auditOrBrokenVoided : (x.phase = 2 ∨ x.broken = true) → commits = 0 →
    y.bindingRev = x.bindingRev ∧ y.attempt = 3 ∧
      ∀ p rm, step M p (enc y) ⟨"checkApplied", [boolV rm]⟩ = none

/-- Universal restart-recovery convergence theorem for `ProjectBinding`:
from ANY reachable state `x` (unregistered, clean idle, `firstBindPending`,
`rebindAuditAppended`, `rebindRegistryReplaced`, or `broken = true`), there
exists a finite faithful recovery trace with `0` duplicate commits reaching a
clean, non-broken idle state with zero orphaned unapplied audit rows. -/
theorem binding_recovery_converges {p : Params} {x : PB} (hr : Reachable M p (enc x)) :
    ∃ y, FaithfulBindingTrace p x y 0 ∧ BindingRecovered x y 0 := by
  have hb := bounds_of_reach hr
  have P := props_of_reach hr
  have hph : x.phase = 0 ∨ x.phase = 1 ∨ x.phase = 2 ∨ x.phase = 3 := by have := hb.2.2.1; omega
  rcases hph with h0 | h1 | h2 | h3
  · cases hbr : x.broken
    · have hne1 : x.attempt ≠ 1 := (binding_crash_audit_soundness_and_broken_lock hr).1 h0 hbr
      have hpk0 := P.phaseIdle h0
      refine ⟨x, .refl x, ⟨h0, hbr, hpk0, hne1, Nat.le_refl _, fun _ => rfl, by decide,
        fun h => by omega, fun h => by omega, fun h _ => by rcases h with h | h <;> simp_all⟩⟩
    · obtain ⟨hreg, _, _, _, ha1⟩ := P.brokenState hbr
      obtain ⟨_, _, harev_eq, _⟩ := P.attemptUnapplied ha1
      let y := { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x }
      have hrec : step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc y) := by
        rw [step_recoverOpen p x hb]; simp [hreg, y]
      have hy3 : y.attempt = 3 := by dsimp [y, recoverAttempt]; simp [ha1, harev_eq]
      refine ⟨y, .cons hrec .recoverOpen (.refl y),
        ⟨rfl, rfl, rfl, by omega, Nat.le_refl _, fun _ => rfl, by decide,
          fun h => by omega, fun h => by omega,
          fun _ _ => ⟨rfl, hy3, fun p' rm => by rw [step_checkApplied]; simp [hy3]⟩⟩⟩
  · obtain ⟨hreg, hk0, _, hbr0, ha0⟩ := P.phaseFirstBind h1
    obtain ⟨hr0, _, _, _⟩ := P.unboundClean hk0
    let y := { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x }
    have hrec : step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc y) := by
      rw [step_recoverOpen p x hb]; simp [hreg, y]
    have hy0 : y.attempt = 0 := by dsimp [y, recoverAttempt]; simp [ha0]
    refine ⟨y, .cons hrec .recoverOpen (.refl y),
      ⟨rfl, rfl, rfl, by omega, Nat.le_refl _, fun _ => rfl, by decide,
        fun _ _ => ⟨hk0, hr0⟩, fun h => by omega,
        fun h _ => by rcases h with h | h <;> simp_all⟩⟩
  · obtain ⟨hreg, _, _, hbr0, ha1, harev_eq⟩ := P.phaseRebindAudit h2
    let y := { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x }
    have hrec : step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc y) := by
      rw [step_recoverOpen p x hb]; simp [hreg, y]
    have hy3 : y.attempt = 3 := by dsimp [y, recoverAttempt]; simp [ha1, harev_eq]
    refine ⟨y, .cons hrec .recoverOpen (.refl y),
      ⟨rfl, rfl, rfl, by omega, Nat.le_refl _, fun _ => rfl, by decide,
        fun h => by omega, fun h => by omega,
        fun _ _ => ⟨rfl, hy3, fun p' rm => by rw [step_checkApplied]; simp [hy3]⟩⟩⟩
  · obtain ⟨hreg, _, _, _, ha2, hpos, harev_eq⟩ := P.phaseRebindReplaced h3
    let y := { x with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt x }
    have hrec : step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc y) := by
      rw [step_recoverOpen p x hb]; simp [hreg, y]
    have hy2 : y.attempt = 2 := by dsimp [y, recoverAttempt]; simp [ha2]
    have hca : step M p (enc y) ⟨"checkApplied", [boolV true]⟩ = some (enc y) := by
      rw [step_checkApplied]; simp [y, recoverAttempt, hreg, ha2, hpos, harev_eq]
    refine ⟨y, .cons hrec .recoverOpen (.cons hca .checkApplied (.refl y)),
      ⟨rfl, rfl, rfl, by omega, Nat.le_refl _, fun _ => rfl, by decide,
        fun h => by omega,
        fun _ => ⟨rfl, rfl, hy2, by rw [step_checkApplied]; simp [y, recoverAttempt, hreg, ha2, hpos, harev_eq]⟩,
        fun h _ => by
          rcases h with h | h
          · omega
          · have := (P.brokenState h).2.2.1; omega⟩⟩

/-- Full recovery + retry convergence from any unapplied rebind crash cut
(`rebindAuditAppended` or `broken = true`) when revision headroom exists
(`x.bindingRev < p "maxRev"`): after `recoverOpen` voids the unapplied attempt,
retrying `rebindBegin → rebindCommit → rebindFinish` commits exactly once
(`commits = 1`), updates `kind := tk`, advances `bindingRev` by 1, and leaves
`phase = 0, broken = false, attempt = 2`. -/
theorem binding_recovery_with_retry_converges {p : Params} {x : PB} {tk : Nat}
    (hr : Reachable M p (enc x)) (hcut : x.phase = 2 ∨ x.broken = true)
    (htk : tk = 1 ∨ tk = 2) (hroom : x.bindingRev < p "maxRev") :
    ∃ z, FaithfulBindingTrace p x z 1 ∧
      z.kind = tk ∧ z.bindingRev = x.bindingRev + 1 ∧ z.phase = 0 ∧
      z.broken = false ∧ z.attempt = 2 := by
  have P := props_of_reach hr
  have hreg_kind : x.registered = true ∧ x.kind ≠ 0 := by
    rcases hcut with h2 | hbr
    · have := P.phaseRebindAudit h2; exact ⟨this.1, this.2.1⟩
    · have := P.brokenState hbr; exact ⟨this.1, this.2.1⟩
  obtain ⟨y, ht1, hrec⟩ := binding_recovery_converges hr
  obtain ⟨hyrev, hy3, _⟩ := hrec.auditOrBrokenVoided hcut rfl
  have hry : Reachable M p (enc y) := ht1.reachable hr
  have hykind : y.kind = x.kind := hrec.kindPreservedWhenZeroCommits rfl
  have hyreg : y.registered = true := by
    have Py := props_of_reach hry
    cases hyr : y.registered
    · have := (Py.unregClean hyr).1; omega
    · rfl
  have hy_lt : y.bindingRev < p "maxRev" := by omega
  have htk_lt : tk < 3 := by rcases htk with rfl | rfl <;> decide
  have htk_ne : tk ≠ 0 := by rcases htk with rfl | rfl <;> decide
  let z1 := { y with phase := 2, pendingKind := tk, attempt := 1, attemptRev := y.bindingRev + 1 }
  have hs1 : step M p (enc y)
      ⟨"rebindBegin", [enumV tk, boolV true, boolV true, boolV true, enumV 0,
        boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc z1) := by
    rw [step_rebindBegin]
    simp [htk_lt, hyreg, hrec.idle, hrec.notBroken, hykind, hreg_kind.2, htk_ne, anyBlocker, hy_lt, z1]
  have hrz1 : Reachable M p (enc z1) := .step _ hry hs1
  have hbz1 := bounds_of_reach hrz1
  let z2 := { z1 with
    kind := z1.pendingKind, pendingKind := 0, bindingRev := z1.attemptRev,
    phase := 3, attempt := 2, lastAction := 7 }
  have hs2 : step M p (enc z1) ⟨"rebindCommit", []⟩ = some (enc z2) := by
    rw [step_rebindCommit p z1 hbz1]
    simp [z1, z2, hyreg, hrec.notBroken, hykind, hreg_kind.2, htk_ne]
  let z3 := { z2 with phase := 0 }
  have hs3 : step M p (enc z2) ⟨"rebindFinish", []⟩ = some (enc z3) := by
    rw [step_rebindFinish]; simp [z3, z2, z1, hyreg, hrec.notBroken]
  have ht2 : FaithfulBindingTrace p y z3 1 :=
    .cons hs1 (.rebindBegin tk htk (by omega))
      (.cons hs2 .rebindCommit
        (.cons hs3 .rebindFinish (.refl z3)))
  refine ⟨z3, by simpa using ht1.trans ht2, rfl, ?_, rfl, hrec.notBroken, rfl⟩
  simp [z3, z2, z1, hyrev]

/-! ## Constructive crash-cut witnesses from initial state -/

private theorem init_reach (p : Params) :
    Reachable M p (enc ⟨false, 0, 0, false, 0, 0, 0, 0, 0⟩) :=
  Reachable.init

private theorem reach_origin (p : Params) :
    Reachable M p (enc ⟨true, 1, 0, false, 0, 0, 0, 0, 1⟩) := by
  let x0 : PB := ⟨false, 0, 0, false, 0, 0, 0, 0, 0⟩
  have h1 : step M p (enc x0) ⟨"registerNew",
      [boolV true, boolV true, boolV true, boolV true, boolV false, boolV true, boolV false,
       boolV false, boolV false, boolV false, boolV false]⟩ =
      some (enc ⟨true, 1, 0, false, 0, 0, 0, 0, 1⟩) := by
    rw [step_registerNew]; simp [x0, newKind]
  exact .step _ (init_reach p) h1

private theorem reach_unbound (p : Params) :
    Reachable M p (enc ⟨true, 0, 0, false, 0, 0, 0, 0, 1⟩) := by
  let x0 : PB := ⟨false, 0, 0, false, 0, 0, 0, 0, 0⟩
  have h1 : step M p (enc x0) ⟨"registerNew",
      [boolV true, boolV true, boolV true, boolV true, boolV false, boolV false, boolV false,
       boolV false, boolV false, boolV false, boolV false]⟩ =
      some (enc ⟨true, 0, 0, false, 0, 0, 0, 0, 1⟩) := by
    rw [step_registerNew]; simp [x0, newKind]
  exact .step _ (init_reach p) h1

/-- Witness 1: first local bind interrupted by closing/write failure rolls back
cleanly to `unbound` (`kind = 0, bindingRev = 0, phase = 0`). -/
theorem witness_binding_first_bind_rollback_keeps_unbound (p : Params) :
    ∃ x_pend y,
      Reachable M p (enc x_pend) ∧ x_pend.phase = 1 ∧ x_pend.pendingKind = 2 ∧
      FaithfulBindingTrace p x_pend y 0 ∧ y.kind = 0 ∧ y.bindingRev = 0 ∧ y.phase = 0 := by
  let x0 : PB := ⟨true, 0, 0, false, 0, 0, 0, 0, 1⟩
  have hr0 := reach_unbound p
  let x1 : PB := { x0 with phase := 1, pendingKind := 2, lastAction := 5 }
  have h1 : step M p (enc x0) ⟨"registerExisting",
      [boolV true, enumV 0, enumV 1, enumV 0,
       boolV false, boolV false, boolV false, boolV false, boolV false]⟩ = some (enc x1) := by
    rw [step_registerExisting p x0 (bounds_of_reach hr0)]
    simp [x0, x1, regExistingGuard, regExistingNext, regWantLocalScan, regWillBindOrigin, regWillBindLocal, anyBlocker]
  have hr1 : Reachable M p (enc x1) := .step _ hr0 h1
  let y : PB := { x1 with pendingKind := 0, phase := 0, lastAction := 0 }
  have h2 : step M p (enc x1) ⟨"rollbackFirstBind", []⟩ = some (enc y) := by
    rw [step_rollbackFirstBind]; simp [x1, x0, y]
  exact ⟨x1, y, hr1, rfl, rfl, .cons h2 .rollbackFirstBind (.refl y), rfl, rfl, rfl⟩

/-- Witness 2: crash at `rebindAuditAppended` -> restart `recoverOpen` (voids) ->
retry rebind (`origin → local`) commits once at `bindingRev = 1`. -/
theorem witness_binding_audit_crash_voids_and_retries {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_cut z,
      Reachable M p (enc x_cut) ∧ x_cut.phase = 2 ∧ x_cut.kind = 1 ∧
      FaithfulBindingTrace p x_cut z 1 ∧ z.kind = 2 ∧ z.bindingRev = 1 ∧ z.phase = 0 ∧ z.attempt = 2 := by
  let x0 : PB := ⟨true, 1, 0, false, 0, 0, 0, 0, 1⟩
  let x1 := { x0 with phase := 2, pendingKind := 2, attempt := 1, attemptRev := 1 }
  have h1 : step M p (enc x0) ⟨"rebindBegin",
      [enumV 2, boolV true, boolV true, boolV true, enumV 0,
       boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc x1) := by
    rw [step_rebindBegin]; simp [x0, x1, anyBlocker]; omega
  have hr1 : Reachable M p (enc x1) := .step _ (reach_origin p) h1
  obtain ⟨z, ht, hkd, hrev, hph, _, ha⟩ :=
    binding_recovery_with_retry_converges hr1 (.inl rfl) (.inr rfl) (by simp [x1, x0]; omega)
  exact ⟨x1, z, hr1, rfl, rfl, ht, hkd, hrev, hph, ha⟩

/-- Witness 3: `rebindVoidFailed` latches `broken = true` (blocking rebinds) ->
restart `recoverOpen` clears & voids -> retry commits once at `bindingRev = 1`. -/
theorem witness_binding_void_failed_broken_restart_converges {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_broken z,
      Reachable M p (enc x_broken) ∧ x_broken.broken = true ∧
      (∀ tk cv tv em ss hc hi hgl hso hg rm,
        step M p (enc x_broken) ⟨"rebindBegin",
          [enumV tk, boolV cv, boolV tv, boolV em, enumV ss,
           boolV hc, boolV hi, boolV hgl, boolV hso, boolV hg, boolV rm]⟩ = none) ∧
      FaithfulBindingTrace p x_broken z 1 ∧ z.kind = 2 ∧ z.bindingRev = 1 ∧ z.broken = false ∧ z.attempt = 2 := by
  let x0 : PB := ⟨true, 1, 0, false, 0, 0, 0, 0, 1⟩
  let x1 := { x0 with phase := 2, pendingKind := 2, attempt := 1, attemptRev := 1 }
  have h1 : step M p (enc x0) ⟨"rebindBegin",
      [enumV 2, boolV true, boolV true, boolV true, enumV 0,
       boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc x1) := by
    rw [step_rebindBegin]; simp [x0, x1, anyBlocker]; omega
  let x2 := { x1 with phase := 0, pendingKind := 0, broken := true }
  have h2 : step M p (enc x1) ⟨"rebindVoidFailed", []⟩ = some (enc x2) := by
    rw [step_rebindVoidFailed]; simp [x1, x2, x0]
  have hr2 : Reachable M p (enc x2) := .step _ (.step _ (reach_origin p) h1) h2
  obtain ⟨z, ht, hkd, hrev, _, hbr, ha⟩ :=
    binding_recovery_with_retry_converges hr2 (.inr rfl) (.inr rfl) (by simp [x2, x1, x0]; omega)
  exact ⟨x2, z, hr2, rfl, (binding_crash_audit_soundness_and_broken_lock hr2).2.1 rfl |>.2.2.1,
    ht, hkd, hrev, hbr, ha⟩

/-- Witness 4: crash at `rebindRegistryReplaced` (before receipt done) -> restart
preserves `applied` -> `checkApplied` replays with 0 duplicate commits. -/
theorem witness_binding_registry_replaced_replays_no_dup {p : Params} (hmax : 1 ≤ p "maxRev") :
    ∃ x_cut y,
      Reachable M p (enc x_cut) ∧ x_cut.phase = 3 ∧ x_cut.kind = 2 ∧
      FaithfulBindingTrace p x_cut y 0 ∧ y.kind = 2 ∧ y.bindingRev = 1 ∧ y.phase = 0 ∧ y.attempt = 2 := by
  let x0 : PB := ⟨true, 1, 0, false, 0, 0, 0, 0, 1⟩
  let x1 := { x0 with phase := 2, pendingKind := 2, attempt := 1, attemptRev := 1 }
  have h1 : step M p (enc x0) ⟨"rebindBegin",
      [enumV 2, boolV true, boolV true, boolV true, enumV 0,
       boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc x1) := by
    rw [step_rebindBegin]; simp [x0, x1, anyBlocker]; omega
  have hr1 : Reachable M p (enc x1) := .step _ (reach_origin p) h1
  let x2 := { x1 with kind := 2, pendingKind := 0, bindingRev := 1, phase := 3, attempt := 2, lastAction := 7 }
  have h2 : step M p (enc x1) ⟨"rebindCommit", []⟩ = some (enc x2) := by
    rw [step_rebindCommit p x1 (bounds_of_reach hr1)]; simp [x1, x2, x0]
  have hr2 : Reachable M p (enc x2) := .step _ hr1 h2
  obtain ⟨y, ht, hrec⟩ := binding_recovery_converges hr2
  obtain ⟨_, hyrev, hya2, _⟩ := hrec.replacedPreservesNoDup rfl
  exact ⟨x2, y, hr2, rfl, rfl, ht, hrec.kindPreservedWhenZeroCommits rfl, hyrev, hrec.idle, hya2⟩

/-- Witness 5: at the revision ceiling (`bindingRev = maxRev`), a same-target
no-op rebind still succeeds without incrementing `bindingRev`, while a real
rebind is refused. -/
theorem witness_binding_noop_at_ceiling_and_real_rebind_refused :
    let p : Params := fun _ => 1
    ∃ x_ceil y_noop,
      Reachable M p (enc x_ceil) ∧ x_ceil.bindingRev = 1 ∧
      step M p (enc x_ceil) ⟨"rebindNoop", [boolV true, boolV true, boolV true]⟩ = some (enc y_noop) ∧
      y_noop.bindingRev = 1 ∧ y_noop.lastAction = 6 ∧
      step M p (enc x_ceil) ⟨"rebindBegin",
        [enumV 1, boolV true, boolV true, boolV true, enumV 0,
         boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = none := by
  let p : Params := fun _ => 1
  let x0 : PB := ⟨true, 1, 0, false, 0, 0, 0, 0, 1⟩
  let x1 := { x0 with phase := 2, pendingKind := 2, attempt := 1, attemptRev := 1 }
  have h1 : step M p (enc x0) ⟨"rebindBegin",
      [enumV 2, boolV true, boolV true, boolV true, enumV 0,
       boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = some (enc x1) := by
    rw [step_rebindBegin]; simp [x0, x1, anyBlocker, p]
  have hr1 : Reachable M p (enc x1) := .step _ (reach_origin p) h1
  let x2 := { x1 with kind := 2, pendingKind := 0, bindingRev := 1, phase := 3, attempt := 2, lastAction := 7 }
  have h2 : step M p (enc x1) ⟨"rebindCommit", []⟩ = some (enc x2) := by
    rw [step_rebindCommit p x1 (bounds_of_reach hr1)]; simp [x1, x2, x0]
  have hr2 : Reachable M p (enc x2) := .step _ hr1 h2
  let x3 := { x2 with phase := 0 }
  have h3 : step M p (enc x2) ⟨"rebindFinish", []⟩ = some (enc x3) := by
    rw [step_rebindFinish]; simp [x2, x3, x1, x0]
  have hr3 : Reachable M p (enc x3) := .step _ hr2 h3
  let y := { x3 with lastAction := 6 }
  have hnoop : step M p (enc x3) ⟨"rebindNoop", [boolV true, boolV true, boolV true]⟩ = some (enc y) := by
    rw [step_rebindNoop]; simp [x3, x2, x1, x0, y]
  have href : step M p (enc x3) ⟨"rebindBegin",
      [enumV 1, boolV true, boolV true, boolV true, enumV 0,
       boolV false, boolV false, boolV false, boolV false, boolV false, boolV true]⟩ = none := by
    rw [step_rebindBegin]; simp [x3, x2, x1, x0, p]
  exact ⟨x3, y, hr3, rfl, hnoop, rfl, rfl, href⟩

/-! ## Disk-reconstructed startup recovery and pending-receipt settlement -/

/-- Persisted project binding record loaded from `projects.json` on restart. -/
structure BindingDisk (Remote : Type) where
  remote : Remote
  kind : Nat
  bindingRev : Nat
  deriving DecidableEq, Repr

/-- Valid persisted binding state: `kind ∈ {0, 1, 2}` and an unbound project
has `bindingRev = 0`. -/
def BindingDisk.Valid {Remote : Type} (disk : BindingDisk Remote) : Prop :=
  disk.kind < 3 ∧ (disk.kind = 0 → disk.bindingRev = 0)

/-- One physical rebind attempt line persisted in `control/binding-audit.jsonl`. -/
structure BindingAuditWrite (ReceiptId AttemptId Payload : Type) where
  attemptId : AttemptId
  rev : Nat
  receipt : ReceiptId
  payload : Payload
  deriving DecidableEq, Repr

/-- Append-only line in `control/binding-audit.jsonl`: either a rebind attempt
or a void line cancelling `attemptId`. -/
inductive BindingAuditLine (ReceiptId AttemptId Payload : Type) where
  | write (w : BindingAuditWrite ReceiptId AttemptId Payload)
  | void (attemptId : AttemptId)
  deriving DecidableEq, Repr

/-- Exact production applied-revision check (`binding_kernel.go:246`). -/
abbrev bindingAppliedTo {Remote ReceiptId AttemptId Payload : Type}
    (disk : BindingDisk Remote) (w : BindingAuditWrite ReceiptId AttemptId Payload) : Prop :=
  0 < w.rev ∧ w.rev ≤ disk.bindingRev

/-- Exact production `bindingVoids` lookup (`binding.go:175`). -/
def voidedBindingAttempts {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) (aid : AttemptId) : Bool :=
  log.any fun
    | .void id => decide (id = aid)
    | .write _ => false

/-- Distinct `attemptId` per physical rebind attempt (`newPolicyID`, `binding.go:128`). -/
def UniqueBindingAttemptIds {ReceiptId AttemptId Payload : Type}
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) : Prop :=
  ∀ w1 w2, .write w1 ∈ log → .write w2 ∈ log → w1.attemptId = w2.attemptId → w1 = w2

/-- All write rows in `log` have projected revisions within `p "maxRev"`. -/
def BindingLogBounded {ReceiptId AttemptId Payload : Type}
    (p : Params) (log : List (BindingAuditLine ReceiptId AttemptId Payload)) : Prop :=
  ∀ w, .write w ∈ log → w.rev ≤ p "maxRev"

/-- Exact Go disk reconstruction in `decideBindingAuditVoid` (`binding_kernel.go:231`):
every unvoided disk audit row is projected with `attempt = 1` (`unapplied`),
even when `w.rev ≤ disk.bindingRev` after a `registry-replaced` crash. This
reconstructed state intentionally does NOT assume `Reachable`. -/
def reconstructBindingAuditState {Remote ReceiptId AttemptId Payload : Type}
    (disk : BindingDisk Remote) (w : BindingAuditWrite ReceiptId AttemptId Payload) : PB :=
  { registered := true
    kind := disk.kind
    bindingRev := disk.bindingRev
    broken := false
    phase := 0
    pendingKind := 0
    attempt := 1
    attemptRev := w.rev
    lastAction := 0 }

/-- Kernel decision for `decideBindingAuditVoid` (`binding_kernel.go:231-237`). -/
def decideBindingAuditVoidKernel {Remote ReceiptId AttemptId Payload : Type}
    (p : Params) (disk : BindingDisk Remote)
    (w : BindingAuditWrite ReceiptId AttemptId Payload) : Bool :=
  let st := reconstructBindingAuditState disk w
  match step M p (enc st) ⟨"recoverOpen", []⟩ with
  | some s' => decide (s' = enc { st with broken := false, phase := 0, pendingKind := 0, attempt := 3 })
  | none => false

/-- Exact Go startup `openBindingAudit` transformation (`binding.go:185-199`):
appends one `.void w.attemptId` line for every unvoided `.write w` that
`recoverOpen` classifies as `voided`, without modifying earlier lines. -/
def startupVoidBindingLog {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (p : Params) (disk : BindingDisk Remote)
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) :
    List (BindingAuditLine ReceiptId AttemptId Payload) :=
  let newVoids := log.filterMap fun
    | .write w =>
        if !voidedBindingAttempts log w.attemptId && decideBindingAuditVoidKernel p disk w then
          some (.void w.attemptId)
        else none
    | .void _ => none
  log ++ newVoids

/-- Exact Go disk reconstruction in `decideBindingApplied` (`binding_kernel.go:239-253`). -/
def reconstructBindingAppliedState {Remote ReceiptId AttemptId Payload : Type}
    (disk : BindingDisk Remote) (w : BindingAuditWrite ReceiptId AttemptId Payload)
    (voided : Bool) : PB :=
  { registered := true
    kind := disk.kind
    bindingRev := disk.bindingRev
    broken := false
    phase := 0
    pendingKind := 0
    attempt :=
      if voided then 3
      else if decide (bindingAppliedTo disk w) then 2
      else 1
    attemptRev := w.rev
    lastAction := 0 }

/-- Kernel decision for `decideBindingApplied` (`binding_kernel.go:239-253`). -/
def decideBindingAppliedKernel {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId]
    (p : Params) (disk : BindingDisk Remote)
    (w : BindingAuditWrite ReceiptId AttemptId Payload) (voided : Bool) (reqReceipt : ReceiptId) : Bool :=
  let st := reconstructBindingAppliedState disk w voided
  (step M p (enc st) ⟨"checkApplied", [boolV (decide (w.receipt = reqReceipt))]⟩).isSome

/-- Exact Go `rebind` `applied()` audit scan (`binding.go:78-94`). -/
def findBindingApplied {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    (p : Params) (disk : BindingDisk Remote)
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) (reqReceipt : ReceiptId) : Option Payload :=
  log.findSome? fun
    | .void _ => none
    | .write w =>
        if decideBindingAppliedKernel p disk w (voidedBindingAttempts log w.attemptId) reqReceipt then
          some w.payload
        else none

/-- Pending explicit rebind request retried after restart (`binding.go:48-96`,
`receipts.go:220-244`). -/
structure PendingBindingReq (Remote ReceiptId AttemptId Payload : Type) where
  receipt : ReceiptId
  expectedRemote : Remote
  targetRemote : Remote
  targetKind : Nat
  clientValid : Bool
  targetValid : Bool
  scanStatus : Nat
  hasCards : Bool
  hasIntegrations : Bool
  hasGroupLeases : Bool
  hasStartOrders : Bool
  hasGroups : Bool
  room : Bool
  newAttemptId : AttemptId
  newPayload : Payload
  noopPayload : Payload

inductive BindingSettleResult (Payload : Type) where
  | replayed (payload : Payload)
  | noop (payload : Payload)
  | committed (payload : Payload)
  | refused
  deriving DecidableEq, Repr

/-- Exact idle disk state passed to `rebindCheck`/`rebindNoop`/`rebindBegin`
(`binding_kernel.go:54-67`). -/
def idleBindingDiskState {Remote : Type} (disk : BindingDisk Remote) : PB :=
  ⟨true, disk.kind, disk.bindingRev, false, 0, 0, 0, 0, 0⟩

/-- Guard predicate matching `rebindCheck` + `rebindBegin` for a real rebind
(`req.targetRemote ≠ disk.remote`). -/
def bindingRealRebindAllowed {Remote ReceiptId AttemptId Payload : Type}
    (p : Params) (disk : BindingDisk Remote)
    (req : PendingBindingReq Remote ReceiptId AttemptId Payload) : Prop :=
  req.clientValid = true ∧ req.targetValid = true ∧
    req.expectedRemote = disk.remote ∧ disk.kind ≠ 0 ∧
    (req.targetKind = 1 ∨ req.targetKind = 2) ∧
    req.scanStatus = 0 ∧
    anyBlocker req.hasCards req.hasIntegrations req.hasGroupLeases req.hasStartOrders req.hasGroups = false ∧
    req.room = true ∧ disk.bindingRev < p "maxRev"

/-- `rebindCheck` event arguments derived from `(disk, req)`. -/
def rebindCheckEv {Remote ReceiptId AttemptId Payload : Type} [DecidableEq Remote]
    (disk : BindingDisk Remote) (req : PendingBindingReq Remote ReceiptId AttemptId Payload) : Event :=
  ⟨"rebindCheck",
    [boolV req.clientValid, boolV req.targetValid,
     boolV (decide (req.expectedRemote = disk.remote)),
     boolV (decide (req.targetRemote = disk.remote)),
     enumV req.scanStatus, boolV req.hasCards, boolV req.hasIntegrations,
     boolV req.hasGroupLeases, boolV req.hasStartOrders, boolV req.hasGroups, boolV req.room]⟩

/-- `rebindBegin` event arguments derived from `(disk, req)`. -/
def rebindBeginEv {Remote ReceiptId AttemptId Payload : Type} [DecidableEq Remote]
    (disk : BindingDisk Remote) (req : PendingBindingReq Remote ReceiptId AttemptId Payload) : Event :=
  ⟨"rebindBegin",
    [enumV req.targetKind, boolV req.clientValid, boolV req.targetValid,
     boolV (decide (req.expectedRemote = disk.remote)),
     enumV req.scanStatus, boolV req.hasCards, boolV req.hasIntegrations,
     boolV req.hasGroupLeases, boolV req.hasStartOrders, boolV req.hasGroups, boolV req.room]⟩

/-- Full production restart + pending-receipt settlement pipeline
(`openBindingAudit` -> `receipts.go:ActionCheckApplied` -> `applied()` ->
either replay original payload with 0 commits, or run `rebindCheck` ->
`rebindNoop` or `rebindBegin`/`rebindCommit`/`rebindFinish`). -/
def settlePendingBinding {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq Remote] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    (p : Params) (disk : BindingDisk Remote)
    (log : List (BindingAuditLine ReceiptId AttemptId Payload))
    (req : PendingBindingReq Remote ReceiptId AttemptId Payload) :
    BindingSettleResult Payload × BindingDisk Remote ×
      List (BindingAuditLine ReceiptId AttemptId Payload) × Nat :=
  let log1 := startupVoidBindingLog p disk log
  match findBindingApplied p disk log1 req.receipt with
  | some orig => (.replayed orig, disk, log1, 0)
  | none =>
      let st0 := idleBindingDiskState disk
      let em := decide (req.expectedRemote = disk.remote)
      match step M p (enc st0) (rebindCheckEv disk req) with
      | none => (.refused, disk, log1, 0)
      | some _ =>
          if req.targetRemote = disk.remote then
            match step M p (enc st0) ⟨"rebindNoop", [boolV req.clientValid, boolV req.targetValid, boolV em]⟩ with
            | some _ => (.noop req.noopPayload, disk, log1, 0)
            | none => (.refused, disk, log1, 0)
          else
            match step M p (enc st0) (rebindBeginEv disk req) with
            | none => (.refused, disk, log1, 0)
            | some s1 =>
                match step M p s1 ⟨"rebindCommit", []⟩ with
                | none => (.refused, disk, log1, 0)
                | some s2 =>
                    match step M p s2 ⟨"rebindFinish", []⟩ with
                    | none => (.refused, disk, log1, 0)
                    | some _ =>
                        let disk' : BindingDisk Remote :=
                          ⟨req.targetRemote, req.targetKind, disk.bindingRev + 1⟩
                        let newRow : BindingAuditWrite ReceiptId AttemptId Payload :=
                          ⟨req.newAttemptId, disk.bindingRev + 1, req.receipt, req.newPayload⟩
                        (.committed req.newPayload, disk', log1 ++ [.write newRow], 1)

private theorem bFindSome_none_of_forall {α β : Type} {xs : List α} {f : α → Option β}
    (h : ∀ a ∈ xs, f a = none) : xs.findSome? f = none := by
  induction xs with
  | nil => rfl
  | cons x rest ih =>
    simp [List.findSome?, h x (.head _), ih (fun a ha => h a (.tail _ ha))]

private theorem bFindSome_eq_some_of_unique {α β : Type} {xs : List α} {f : α → Option β} {b0 : β}
    (hex : ∃ a0 ∈ xs, f a0 = some b0) (huniq : ∀ a ∈ xs, ∀ b, f a = some b → b = b0) :
    xs.findSome? f = some b0 := by
  induction xs with
  | nil => obtain ⟨_, hm, _⟩ := hex; cases hm
  | cons x rest ih =>
    cases hx : f x with
    | none =>
      simp only [List.findSome?, hx]
      apply ih
      · obtain ⟨a0, ha0, hfa0⟩ := hex
        rcases List.mem_cons.mp ha0 with rfl | hrest
        · rw [hx] at hfa0; cases hfa0
        · exact ⟨a0, hrest, hfa0⟩
      · intro a ha b hfa; exact huniq a (.tail _ ha) b hfa
    | some b =>
      simp only [List.findSome?, hx]
      exact congrArg some (huniq x (.head _) b hx)

/-- Theorem 1 (disk-reconstructed `recoverOpen` classification): without assuming
`Reachable` on the reconstructed state (including when `attempt = 1` and
`w.rev ≤ disk.bindingRev` after a `registry-replaced` crash), `step ... recoverOpen`
succeeds on every valid `BindingDisk` and bounded `BindingAuditWrite`, promoting
to `applied` (`2`) iff `bindingAppliedTo disk w` and to `voided` (`3`) iff
`¬ bindingAppliedTo disk w`. -/
theorem binding_disk_recoverOpen_classifies_exact {Remote ReceiptId AttemptId Payload : Type}
    {p : Params} {disk : BindingDisk Remote}
    {w : BindingAuditWrite ReceiptId AttemptId Payload}
    (hvalid : disk.Valid) (hrev : disk.bindingRev ≤ p "maxRev") (hw : w.rev ≤ p "maxRev") :
    let st := reconstructBindingAuditState disk w
    ∃ y, step M p (enc st) ⟨"recoverOpen", []⟩ = some (enc y) ∧
      y.kind = disk.kind ∧ y.bindingRev = disk.bindingRev ∧ y.broken = false ∧ y.phase = 0 ∧
      (y.attempt = 2 ↔ bindingAppliedTo disk w) ∧
      (y.attempt = 3 ↔ ¬ bindingAppliedTo disk w) ∧
      (decideBindingAuditVoidKernel p disk w = true ↔ ¬ bindingAppliedTo disk w) := by
  dsimp only
  let st := reconstructBindingAuditState disk w
  have hb : Bounds p st := ⟨hvalid.1, hrev,
    by dsimp [st, reconstructBindingAuditState]; decide,
    by dsimp [st, reconstructBindingAuditState]; decide,
    by dsimp [st, reconstructBindingAuditState]; decide, hw,
    by dsimp [st, reconstructBindingAuditState]; decide⟩
  let y := { st with broken := false, phase := 0, pendingKind := 0, attempt := recoverAttempt st }
  have hstep : step M p (enc st) ⟨"recoverOpen", []⟩ = some (enc y) := by
    rw [step_recoverOpen p st hb]; simp [st, y, reconstructBindingAuditState]
  have ha_app : y.attempt = 2 ↔ bindingAppliedTo disk w := by
    dsimp [y, recoverAttempt, st, reconstructBindingAuditState, bindingAppliedTo]
    by_cases h : 0 < w.rev ∧ w.rev ≤ disk.bindingRev <;> simp [h]
  have ha_void : y.attempt = 3 ↔ ¬ bindingAppliedTo disk w := by
    dsimp [y, recoverAttempt, st, reconstructBindingAuditState, bindingAppliedTo]
    by_cases h : 0 < w.rev ∧ w.rev ≤ disk.bindingRev <;> simp [h]
  have hdec : decideBindingAuditVoidKernel p disk w = true ↔ ¬ bindingAppliedTo disk w := by
    dsimp [decideBindingAuditVoidKernel]
    rw [hstep]
    constructor
    · intro hd
      have heq : enc y = enc { st with broken := false, phase := 0, pendingKind := 0, attempt := 3 } := by
        simpa using hd
      have hy3 : y.attempt = 3 := by
        have := enc_inj heq
        simpa using congrArg PB.attempt this
      exact ha_void.mp hy3
    · intro hna
      have hy3 : recoverAttempt st = 3 := by simpa [y] using ha_void.mpr hna
      have hy_eq : y = { st with broken := false, phase := 0, pendingKind := 0, attempt := 3 } := by
        dsimp [y]; rw [hy3]
      simp [hy_eq, st]
  exact ⟨y, hstep, rfl, rfl, rfl, rfl, ha_app, ha_void, hdec⟩

/-- Theorem 2 (startup binding void log soundness and idempotence): on any valid
disk and bounded audit log with distinct attempt IDs, `startupVoidBindingLog`:
1. is strictly append-only with `.void` lines only;
2. marks every unapplied write in `log` as voided;
3. leaves the void status of every applied write unchanged;
4. is idempotent when re-executed on the recovered log. -/
theorem binding_startupVoidLog_sound_and_idempotent {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    (hvalid : disk.Valid) (hrev : disk.bindingRev ≤ p "maxRev")
    (hlog : BindingLogBounded p log) (huniq : UniqueBindingAttemptIds log) :
    let log' := startupVoidBindingLog p disk log
    (∃ vs, log' = log ++ vs ∧ ∀ v ∈ vs, ∃ aid, v = .void aid) ∧
    (∀ w, .write w ∈ log' ↔ .write w ∈ log) ∧
    (∀ w, .write w ∈ log → ¬ bindingAppliedTo disk w → voidedBindingAttempts log' w.attemptId = true) ∧
    (∀ w, .write w ∈ log → bindingAppliedTo disk w →
      voidedBindingAttempts log' w.attemptId = voidedBindingAttempts log w.attemptId) ∧
    startupVoidBindingLog p disk log' = log' := by
  dsimp only
  let newVoids : List (BindingAuditLine ReceiptId AttemptId Payload) := log.filterMap fun
    | .write w =>
        if !voidedBindingAttempts log w.attemptId && decideBindingAuditVoidKernel p disk w then
          some (.void w.attemptId)
        else none
    | .void _ => none
  have hv_only : ∀ v ∈ newVoids, ∃ aid, v = .void aid := by
    intro v hv
    rw [List.mem_filterMap] at hv
    obtain ⟨line, _, hline⟩ := hv
    cases line with
    | void _ => simp at hline
    | write w =>
      dsimp only at hline
      split at hline
      · exact ⟨w.attemptId, (Option.some.inj hline).symm⟩
      · cases hline
  have hmem_write : ∀ w, .write w ∈ log ++ newVoids ↔ .write w ∈ log := by
    intro w
    simp only [List.mem_append]
    constructor
    · rintro (h | h)
      · exact h
      · obtain ⟨aid, heq⟩ := hv_only _ h; cases heq
    · exact Or.inl
  have hunapp_voided : ∀ w, .write w ∈ log → ¬ bindingAppliedTo disk w →
      voidedBindingAttempts (log ++ newVoids) w.attemptId = true := by
    intro w hw hna
    obtain ⟨_, _, _, _, _, _, _, _, hdecIff⟩ := binding_disk_recoverOpen_classifies_exact hvalid hrev (hlog w hw)
    have hdec := hdecIff.mpr hna
    dsimp [voidedBindingAttempts]
    rw [List.any_append]
    cases hv : voidedBindingAttempts log w.attemptId
    · apply Bool.or_eq_true_iff.mpr; right
      rw [List.any_eq_true]
      refine ⟨BindingAuditLine.void w.attemptId, ?_, by simp⟩
      rw [List.mem_filterMap]
      exact ⟨BindingAuditLine.write w, hw, by simp [hv, hdec]⟩
    · apply Bool.or_eq_true_iff.mpr; left; exact hv
  have happ_pres : ∀ w, .write w ∈ log → bindingAppliedTo disk w →
      voidedBindingAttempts (log ++ newVoids) w.attemptId = voidedBindingAttempts log w.attemptId := by
    intro w hw happ
    dsimp [voidedBindingAttempts]
    rw [List.any_append]
    have hnone : (newVoids.any fun | .void id => decide (id = w.attemptId) | .write _ => false) = false := by
      cases h : (newVoids.any fun | .void id => decide (id = w.attemptId) | .write _ => false)
      · rfl
      · exfalso
        rw [List.any_eq_true] at h
        obtain ⟨v, hv, hmatch⟩ := h
        rw [List.mem_filterMap] at hv
        obtain ⟨line, hline_mem, hline⟩ := hv
        cases line with
        | void _ => simp at hline
        | write w2 =>
          dsimp only at hline
          split at hline
          · rename_i hcond
            have hv_eq := (Option.some.inj hline).symm
            subst hv_eq
            simp at hmatch
            have heq := huniq w2 w hline_mem hw hmatch
            subst heq
            have hdec : decideBindingAuditVoidKernel p disk w2 = true := (Bool.and_eq_true _ _).mp hcond |>.2
            obtain ⟨_, _, _, _, _, _, _, _, hdecIff⟩ := binding_disk_recoverOpen_classifies_exact hvalid hrev (hlog w2 hw)
            exact (hdecIff.mp hdec) happ
          · cases hline
    simp [hnone]
  have hidem : startupVoidBindingLog p disk (log ++ newVoids) = log ++ newVoids := by
    dsimp [startupVoidBindingLog]
    suffices hnil : List.filterMap (fun (x : BindingAuditLine ReceiptId AttemptId Payload) =>
        match x with
        | .write w =>
            if !voidedBindingAttempts (log ++ newVoids) w.attemptId && decideBindingAuditVoidKernel p disk w then
              some (BindingAuditLine.void w.attemptId)
            else none
        | .void _ => none) (log ++ newVoids) = [] by
      rw [hnil, List.append_nil]
    rw [List.filterMap_eq_nil_iff]
    intro line hline
    cases line with
    | void _ => rfl
    | write w =>
      have hw : .write w ∈ log := (hmem_write w).mp hline
      by_cases happ : bindingAppliedTo disk w
      · have hdec : decideBindingAuditVoidKernel p disk w = false := by
          cases hd : decideBindingAuditVoidKernel p disk w
          · rfl
          · exfalso
            obtain ⟨_, _, _, _, _, _, _, _, hdecIff⟩ := binding_disk_recoverOpen_classifies_exact hvalid hrev (hlog w hw)
            exact (hdecIff.mp hd) happ
        simp [hdec]
      · have hv := hunapp_voided w hw happ
        simp [hv]
  exact ⟨⟨newVoids, rfl, hv_only⟩, hmem_write, hunapp_voided, happ_pres, hidem⟩

private theorem decideBindingAppliedKernel_iff {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId]
    (p : Params) (disk : BindingDisk Remote)
    (w : BindingAuditWrite ReceiptId AttemptId Payload) (voided : Bool) (reqReceipt : ReceiptId) :
    decideBindingAppliedKernel p disk w voided reqReceipt = true ↔
      voided = false ∧ bindingAppliedTo disk w ∧ w.receipt = reqReceipt := by
  dsimp [decideBindingAppliedKernel, reconstructBindingAppliedState]
  rw [step_checkApplied]
  cases voided
  · by_cases happ : bindingAppliedTo disk w
    · obtain ⟨hpos, hle⟩ := happ
      by_cases hr : w.receipt = reqReceipt
      · simp [bindingAppliedTo, hpos, hle, hr]
      · simp [bindingAppliedTo, hpos, hle, hr]
    · simp [happ]
  · simp

/-- Theorem 3 (disk-reconstructed applied pending rebind replays original result):
if a pending rebind's committed write `w0` took effect in `disk` (including
after a `registry-replaced` crash or after later rebinds advanced
`disk.bindingRev ≥ w0.rev`), startup recovery preserves `w0`, `findBindingApplied`
selects `w0.payload` via `step ... checkApplied`, and `settlePendingBinding`
replays `w0.payload` with `0` duplicate commits and unchanged `disk` — even if
`req.expectedRemote ≠ disk.remote`, blockers now exist, or `req.room = false`. -/
theorem binding_disk_pending_applied_replays_original_no_dup
    {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq Remote] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {req : PendingBindingReq Remote ReceiptId AttemptId Payload}
    {w0 : BindingAuditWrite ReceiptId AttemptId Payload}
    (hvalid : disk.Valid) (hrev : disk.bindingRev ≤ p "maxRev")
    (hlog : BindingLogBounded p log) (huniq : UniqueBindingAttemptIds log)
    (hw0_mem : .write w0 ∈ log) (hw0_nv : voidedBindingAttempts log w0.attemptId = false)
    (hw0_app : bindingAppliedTo disk w0) (hw0_rec : w0.receipt = req.receipt)
    (hw0_uniq : ∀ w, .write w ∈ log → voidedBindingAttempts log w.attemptId = false →
      bindingAppliedTo disk w → w.receipt = req.receipt → w = w0) :
    let log1 := startupVoidBindingLog p disk log
    findBindingApplied p disk log1 req.receipt = some w0.payload ∧
    settlePendingBinding p disk log req = (.replayed w0.payload, disk, log1, 0) := by
  obtain ⟨_, hmem_w, _, happ_pres, _⟩ :=
    binding_startupVoidLog_sound_and_idempotent hvalid hrev hlog huniq
  dsimp only
  let log1 := startupVoidBindingLog p disk log
  have hfind : findBindingApplied p disk log1 req.receipt = some w0.payload := by
    dsimp [findBindingApplied]
    apply bFindSome_eq_some_of_unique
    · refine ⟨.write w0, (hmem_w w0).mpr hw0_mem, ?_⟩
      have hnv1 : voidedBindingAttempts log1 w0.attemptId = false := by
        rw [happ_pres w0 hw0_mem hw0_app, hw0_nv]
      have hok : decideBindingAppliedKernel p disk w0 (voidedBindingAttempts log1 w0.attemptId) req.receipt = true :=
        (decideBindingAppliedKernel_iff p disk w0 _ req.receipt).mpr ⟨hnv1, hw0_app, hw0_rec⟩
      simp [hok]
    · intro line hline b hb
      cases line with
      | void _ => simp at hb
      | write w =>
        cases hok : decideBindingAppliedKernel p disk w (voidedBindingAttempts log1 w.attemptId) req.receipt
        · simp [hok] at hb
        · simp [hok] at hb
          obtain ⟨hnv1, happ, hrec⟩ := (decideBindingAppliedKernel_iff p disk w _ req.receipt).mp hok
          have hw_mem : .write w ∈ log := (hmem_w w).mp hline
          have hnv0 : voidedBindingAttempts log w.attemptId = false := by
            rw [← happ_pres w hw_mem happ]; exact hnv1
          have heq := hw0_uniq w hw_mem hnv0 happ hrec
          subst heq; exact hb.symm
  refine ⟨hfind, ?_⟩
  dsimp [settlePendingBinding]
  rw [hfind]

/-- Theorem 4 (disk-reconstructed unapplied pending rebind is voided and guarded):
when no unvoided applied write for `req.receipt` exists in `log` (for instance
after a `rebindAuditAppended` crash), startup recovery voids every unapplied
row, `findBindingApplied` returns `none`, and `settlePendingBinding`:
- on a same-target no-op (`req.targetRemote = disk.remote`) with valid CAS and
  bound project, executes `rebindNoop` with `0` commits (even at ceiling);
- on a real rebind (`req.targetRemote ≠ disk.remote`), commits **exactly once**
  (`commits = 1`, `disk'.bindingRev = disk.bindingRev + 1`, `disk'.kind = req.targetKind`)
  iff CAS, valid inputs, bound project, clean scan, all 5 blockers empty, and
  revision ceiling headroom all hold;
- otherwise refuses with `0` commits and unchanged `disk`. -/
theorem binding_disk_pending_unapplied_voided_and_guarded
    {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq Remote] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {req : PendingBindingReq Remote ReceiptId AttemptId Payload}
    (hvalid : disk.Valid) (hrev : disk.bindingRev ≤ p "maxRev")
    (hlog : BindingLogBounded p log) (huniq : UniqueBindingAttemptIds log)
    (hnoapp : ∀ w, .write w ∈ log → voidedBindingAttempts log w.attemptId = false →
      w.receipt = req.receipt → ¬ bindingAppliedTo disk w) :
    let log1 := startupVoidBindingLog p disk log
    (∀ w, .write w ∈ log → ¬ bindingAppliedTo disk w → voidedBindingAttempts log1 w.attemptId = true) ∧
    findBindingApplied p disk log1 req.receipt = none ∧
    ((req.targetRemote = disk.remote ∧ req.scanStatus < 3 ∧
      req.clientValid = true ∧ req.targetValid = true ∧
      req.expectedRemote = disk.remote ∧ disk.kind ≠ 0) →
      settlePendingBinding p disk log req = (.noop req.noopPayload, disk, log1, 0)) ∧
    ((req.targetRemote ≠ disk.remote ∧ bindingRealRebindAllowed p disk req) →
      ∃ disk' log', settlePendingBinding p disk log req = (.committed req.newPayload, disk', log', 1) ∧
        disk'.remote = req.targetRemote ∧ disk'.kind = req.targetKind ∧
        disk'.bindingRev = disk.bindingRev + 1 ∧ disk'.Valid) ∧
    ((req.targetRemote ≠ disk.remote ∧ ¬ bindingRealRebindAllowed p disk req) →
      settlePendingBinding p disk log req = (.refused, disk, log1, 0)) := by
  obtain ⟨_, hmem_w, hunapp, happ_pres, _⟩ :=
    binding_startupVoidLog_sound_and_idempotent hvalid hrev hlog huniq
  dsimp only
  let log1 := startupVoidBindingLog p disk log
  have hfind : findBindingApplied p disk log1 req.receipt = none := by
    dsimp [findBindingApplied]
    apply bFindSome_none_of_forall
    intro line hline
    cases line with
    | void _ => rfl
    | write w =>
      have hw_mem : .write w ∈ log := (hmem_w w).mp hline
      have hfalse : decideBindingAppliedKernel p disk w (voidedBindingAttempts log1 w.attemptId) req.receipt = false := by
        cases h : decideBindingAppliedKernel p disk w (voidedBindingAttempts log1 w.attemptId) req.receipt
        · rfl
        · exfalso
          obtain ⟨hnv1, happ, hrec⟩ := (decideBindingAppliedKernel_iff p disk w _ req.receipt).mp h
          have hnv0 : voidedBindingAttempts log w.attemptId = false := by
            rw [← happ_pres w hw_mem happ]; exact hnv1
          exact hnoapp w hw_mem hnv0 hrec happ
      simp [hfalse]
  refine ⟨hunapp, hfind, ?_, ?_, ?_⟩
  · rintro ⟨hsame, hss, hcv, htv, hexp, hkd⟩
    have hchk : step M p (enc (idleBindingDiskState disk)) (rebindCheckEv disk req) =
        some (enc (idleBindingDiskState disk)) := by
      rw [rebindCheckEv, step_rebindCheck]
      simp [idleBindingDiskState, hsame, hss, hcv, htv, hexp, hkd]
    have hnoop : step M p (enc (idleBindingDiskState disk)) ⟨"rebindNoop",
        [boolV req.clientValid, boolV req.targetValid, boolV (decide (req.expectedRemote = disk.remote))]⟩ =
        some (enc { idleBindingDiskState disk with lastAction := 6 }) := by
      rw [step_rebindNoop]; simp [idleBindingDiskState, hcv, htv, hexp, hkd]
    dsimp [settlePendingBinding, log1]
    rw [hfind, hchk]
    simp [hsame, hnoop]
  · rintro ⟨hne, hcv, htv, hexp, hkd, htk, hss0, hnoBlk, hrm, hlt⟩
    have htk_lt : req.targetKind < 3 := by rcases htk with h | h <;> omega
    have htk_ne : req.targetKind ≠ 0 := by rcases htk with h | h <;> omega
    have hchk : step M p (enc (idleBindingDiskState disk)) (rebindCheckEv disk req) =
        some (enc (idleBindingDiskState disk)) := by
      rw [rebindCheckEv, step_rebindCheck]
      simp [idleBindingDiskState, hcv, htv, hexp, hkd, hss0, hnoBlk, hrm, hlt]
    let st1 : PB := { idleBindingDiskState disk with phase := 2, pendingKind := req.targetKind, attempt := 1, attemptRev := disk.bindingRev + 1 }
    have hs1 : step M p (enc (idleBindingDiskState disk)) (rebindBeginEv disk req) = some (enc st1) := by
      rw [rebindBeginEv, step_rebindBegin]
      simp [st1, idleBindingDiskState, htk_lt, htk_ne, hcv, htv, hexp, hkd, hss0, hnoBlk, hrm, hlt]
    have hb1 : Bounds p st1 := ⟨hvalid.1, hrev,
      by dsimp [st1, idleBindingDiskState]; decide, htk_lt,
      by dsimp [st1, idleBindingDiskState]; decide, by dsimp [st1, idleBindingDiskState]; omega,
      by dsimp [st1, idleBindingDiskState]; decide⟩
    let st2 : PB := { st1 with kind := req.targetKind, pendingKind := 0, bindingRev := disk.bindingRev + 1, phase := 3, attempt := 2, lastAction := 7 }
    have hs2 : step M p (enc st1) ⟨"rebindCommit", []⟩ = some (enc st2) := by
      rw [step_rebindCommit p st1 hb1]; simp [st1, st2, idleBindingDiskState, hkd, htk_ne]
    let st3 : PB := { st2 with phase := 0 }
    have hs3 : step M p (enc st2) ⟨"rebindFinish", []⟩ = some (enc st3) := by
      rw [step_rebindFinish]; simp [st2, st3, st1, idleBindingDiskState]
    let disk' : BindingDisk Remote := ⟨req.targetRemote, req.targetKind, disk.bindingRev + 1⟩
    let newRow : BindingAuditWrite ReceiptId AttemptId Payload :=
      ⟨req.newAttemptId, disk.bindingRev + 1, req.receipt, req.newPayload⟩
    refine ⟨disk', log1 ++ [.write newRow], ?_, rfl, rfl, rfl, ⟨htk_lt, fun h0 => absurd h0 htk_ne⟩⟩
    dsimp [settlePendingBinding, log1]
    rw [hfind, hchk]
    simp [hne, hs1, hs2, hs3, disk', newRow]
  · rintro ⟨hne, hnot⟩
    dsimp [settlePendingBinding]
    rw [hfind]
    cases hchk : step M p (enc (idleBindingDiskState disk)) (rebindCheckEv disk req) with
    | none => rfl
    | some _ =>
      simp only [hne, ↓reduceIte]
      have hbegNone : step M p (enc (idleBindingDiskState disk)) (rebindBeginEv disk req) = none := by
        rw [rebindBeginEv, step_rebindBegin]
        simp only [idleBindingDiskState]
        split
        · rename_i hg; exfalso; apply hnot
          obtain ⟨htk_lt, _, _, _, _, hcv, htv, hem, hkd, htk_ne, hss0, hnoBlk, hrm, hlt⟩ := hg
          exact ⟨hcv, htv, of_decide_eq_true hem, hkd, by omega, hss0, hnoBlk, hrm, hlt⟩
        · rfl
      rw [hbegNone]

def audited : List Lean.Name := [
  ``binding_recovery_converges,
  ``binding_recovery_with_retry_converges,
  ``witness_binding_first_bind_rollback_keeps_unbound,
  ``witness_binding_audit_crash_voids_and_retries,
  ``witness_binding_void_failed_broken_restart_converges,
  ``witness_binding_registry_replaced_replays_no_dup,
  ``witness_binding_noop_at_ceiling_and_real_rebind_refused,
  ``binding_disk_recoverOpen_classifies_exact,
  ``binding_startupVoidLog_sound_and_idempotent,
  ``binding_disk_pending_applied_replays_original_no_dup,
  ``binding_disk_pending_unapplied_voided_and_guarded
]

end KanderFormal.Proofs.ProjectBindingRecovery
