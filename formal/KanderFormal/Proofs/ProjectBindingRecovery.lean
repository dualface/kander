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
   (`bindRepository`, `rebind`, `writeBinding`) holds `p.lockBoard()` before
   taking `s.mu` (`publishBinding` and `writeRegistry` hold `s.mu` only for the
   in-memory/registry commit), so in-flight scans never stall other projects
   and concurrent rebinds cannot race.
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

def audited : List Lean.Name := [
  ``binding_recovery_converges,
  ``binding_recovery_with_retry_converges,
  ``witness_binding_first_bind_rollback_keeps_unbound,
  ``witness_binding_audit_crash_voids_and_retries,
  ``witness_binding_void_failed_broken_restart_converges,
  ``witness_binding_registry_replaced_replays_no_dup,
  ``witness_binding_noop_at_ceiling_and_real_rebind_refused
]

end KanderFormal.Proofs.ProjectBindingRecovery
