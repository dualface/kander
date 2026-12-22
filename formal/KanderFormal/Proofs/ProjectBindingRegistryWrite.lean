import KanderFormal.Proofs.ProjectBindingJournal
import KanderFormal.Proofs.RegistryReadBack

namespace KanderFormal.Proofs.ProjectBindingRegistryWrite

open KanderFormal KanderFormal.Machines.ProjectBinding KanderFormal.Proofs.ProjectBinding
open KanderFormal.Proofs.ProjectBindingRecovery KanderFormal.Proofs.ProjectBindingJournal
open KanderFormal.Proofs.ProofKit KanderFormal.Proofs.AuditLogVoid KanderFormal.Proofs.RegistryReadBack

def diskAfter {Remote : Type} (disk : BindingDisk Remote) (remote : Remote) (kind : Nat) (replaced : Bool) : BindingDisk Remote :=
  if replaced then ⟨remote, kind, disk.bindingRev + 1⟩ else disk

def failedWriteRows {ReceiptId AttemptId Payload : Type} (outcome : Outcome) (voidSaved : Bool)
    (w : BindingAuditWrite ReceiptId AttemptId Payload) : List (BindingAuditLine ReceiptId AttemptId Payload) :=
  if outcome = .kept ∧ voidSaved = true then [.void w.attemptId] else []

structure FailedBindingWrite {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (p : Params) (disk : BindingDisk Remote)
    (log : List (BindingAuditLine ReceiptId AttemptId Payload))
    (w : BindingAuditWrite ReceiptId AttemptId Payload) : Prop where
  settled : JournalSettled p disk log
  freshAttempt : FreshBindingAttempt log w.attemptId
  freshReceipt : FreshBindingReceipt log w.receipt
  rev : w.rev = disk.bindingRev + 1
  room : disk.bindingRev < p "maxRev"

private theorem voided_mono {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {log rows : List (BindingAuditLine ReceiptId AttemptId Payload)} {aid : AttemptId}
    (h : voidedBindingAttempts log aid = true) : voidedBindingAttempts (log ++ rows) aid = true := by
  unfold voidedBindingAttempts isVoided at h ⊢
  rw [List.any_append, h, Bool.true_or]

theorem binding_failed_write_kept_restart {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq Remote] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {w : BindingAuditWrite ReceiptId AttemptId Payload}
    (h : FailedBindingWrite p disk log w) (voidRow : Bool) :
    let stored := log ++ [.write w] ++ (if voidRow then [.void w.attemptId] else [])
    let log' := log ++ [.write w] ++ [.void w.attemptId]
    BindingRecordsValid p disk stored ∧ settleBindingLog p disk stored = some log' ∧
    findBindingApplied p disk log' w.receipt = none ∧
    ∀ req : PendingBindingReq Remote ReceiptId AttemptId Payload, req.receipt = w.receipt →
      req.targetRemote ≠ disk.remote → bindingRealRebindAllowed p disk req → FreshBindingAttempt stored req.newAttemptId →
      settlePendingBinding p disk stored req =
        (.committed req.newPayload, ⟨req.targetRemote, req.targetKind, disk.bindingRev + 1⟩,
          log' ++ [.write ⟨req.newAttemptId, disk.bindingRev + 1, req.receipt, req.newPayload⟩], 1) := by
  intro stored log'
  have hbound := h.rev
  have hroom := h.room
  have valid := (binding_crash_after_audit_append_keeps_records_valid h.settled.valid h.freshAttempt
    h.freshReceipt h.rev h.room).1
  have hrows := pending_settles h.settled h.freshAttempt h.rev (by omega)
  obtain ⟨_, _, _, _, _, valid', again⟩ := binding_startupVoidLog_sound_and_idempotent valid
  have hstored : BindingRecordsValid p disk stored ∧ startupVoidBindingLog p disk stored = log' := by
    cases voidRow
    · exact ⟨by simpa [stored] using valid, by simpa [stored, log'] using hrows⟩
    · rw [hrows] at valid' again
      exact ⟨valid', Option.some.inj ((binding_startupVoidLog_sound_and_idempotent valid').1.symm.trans again)⟩
  obtain ⟨hvalid, hlog⟩ := hstored
  have hna : ¬ bindingAppliedTo disk w := fun happ => by have := happ.2; omega
  have hnoapp : ∀ w', .write w' ∈ stored → voidedBindingAttempts stored w'.attemptId = false →
      w'.receipt = w.receipt → ¬ bindingAppliedTo disk w' := by
    intro w' hmem hnv hrec happ
    have hmem' : .write w' ∈ log ∨ w' = w := by
      cases voidRow <;> simpa [stored] using hmem
    rcases hmem' with hmem' | rfl
    · refine h.freshReceipt w' (mem_liveBindings.mpr ⟨hmem', ?_⟩) hrec
      cases hv : voidedBindingAttempts log w'.attemptId
      · rfl
      · have := voided_mono (rows := .write w :: (if voidRow then [.void w.attemptId] else [])) hv
        rw [show stored = log ++ (.write w :: (if voidRow then [.void w.attemptId] else [])) by simp [stored],
          this] at hnv
        cases hnv
    · exact hna happ
  refine ⟨hvalid, hlog ▸ (binding_startupVoidLog_sound_and_idempotent hvalid).1, ?_, ?_⟩
  · have := (binding_disk_pending_unapplied_voided_and_guarded (Remote := Remote)
      (req := ⟨w.receipt, disk.remote, disk.remote, 0, false, false, 0, false, false, false, false, false,
        w.attemptId, w.payload, w.payload⟩) hvalid hnoapp).2.1
    simpa [hlog] using this
  · intro req hrec hne hok hfresh
    have := (binding_disk_pending_unapplied_voided_and_guarded (req := req) hvalid
      (by rw [hrec]; exact hnoapp)).2.2.2.1 ⟨hne, hok, hfresh⟩
    simpa only [hlog] using this

theorem binding_failed_write_replaced_restart {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq Remote] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {w : BindingAuditWrite ReceiptId AttemptId Payload}
    (h : FailedBindingWrite p disk log w) (remote : Remote) {kind : Nat} (bound : kind ≠ 0) (hkind : kind < 3) :
    let actual : BindingDisk Remote := ⟨remote, kind, disk.bindingRev + 1⟩
    let stored := log ++ [.write w]
    JournalSettled p actual stored ∧ settleBindingLog p actual stored = some stored ∧
    findBindingApplied p actual stored w.receipt = some w.payload ∧
    ∀ req : PendingBindingReq Remote ReceiptId AttemptId Payload, req.receipt = w.receipt →
      settlePendingBinding p actual stored req = (.replayed w.payload, actual, stored, 0) := by
  intro actual stored
  obtain ⟨settled, live⟩ := journal_commit h.settled h.freshAttempt h.freshReceipt h.rev h.room remote bound hkind
  have happ : bindingAppliedTo actual w := ⟨by have := h.rev; omega, Nat.le_of_eq h.rev⟩
  have hlog : startupVoidBindingLog p actual stored = stored := by
    have hnil : newVoidLines bindingAuditOps (decideBindingAuditVoidKernel p actual) stored = [] := by
      unfold newVoidLines
      refine List.filterMap_eq_nil_iff.mpr fun line hline => ?_
      cases line with
      | void _ => rfl
      | write w' =>
        by_cases ha : bindingAppliedTo actual w'
        · have hk : decideBindingAuditVoidKernel p actual w' = false := by
            obtain ⟨_, _, _, _, _, _, _, _, hk⟩ := binding_disk_recoverOpen_classifies_exact (disk := actual)
              (w := w') settled.valid.diskValid settled.valid.diskBounded (settled.valid.logBounded w' (mem_bindingWrites.mpr hline))
            cases hd : decideBindingAuditVoidKernel p actual w'
            · rfl
            · exact absurd ha (hk.mp hd)
          simp [hk]
        · have hv : isVoided bindingAuditOps stored w'.attemptId = true := settled.noOrphans w' hline ha
          simp [hv]
    unfold startupVoidBindingLog startupVoidLog
    rw [hnil, List.append_nil]
  have replay := fun (req : PendingBindingReq Remote ReceiptId AttemptId Payload)
      (hrec : w.receipt = req.receipt) =>
    binding_disk_pending_applied_replays_original_no_dup (req := req) settled.valid
      (List.mem_append_right _ (.head _)) live happ hrec
  have found : findBindingApplied p actual (startupVoidBindingLog p actual stored) w.receipt = some w.payload :=
    (replay ⟨w.receipt, remote, remote, 0, false, false, 0, false, false, false, false,
      false, w.attemptId, w.payload, w.payload⟩ rfl).1
  rw [hlog] at found
  refine ⟨settled, (binding_startupVoidLog_sound_and_idempotent settled.valid).1.trans (congrArg some hlog),
    found, fun req hrec => (replay req hrec.symm).2.trans ?_⟩
  exact congrArg (fun rows => (BindingSettleResult.replayed w.payload, actual, rows, 0)) hlog

theorem binding_failed_write_restart {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq Remote] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {w : BindingAuditWrite ReceiptId AttemptId Payload}
    (h : FailedBindingWrite p disk log w) (remote : Remote) {kind : Nat} (bound : kind ≠ 0)
    (hkind : kind < 3) {replaced : Bool} (voidSaved : Bool) {read : Option Nat}
    (faithful : read = none ∨ read = some (diskAfter disk remote kind replaced).bindingRev) :
    let actual := diskAfter disk remote kind replaced
    let outcome := readBack disk.bindingRev w.rev read
    let stored := log ++ [.write w] ++ failedWriteRows outcome voidSaved w
    ((outcome = .replaced → replaced = true) ∧ (outcome = .kept → replaced = false) ∧
      (outcome = .undecided ↔ read = none)) ∧
    BindingRecordsValid p actual stored ∧
    ∃ log', settleBindingLog p actual stored = some log' ∧
      voidedBindingAttempts log' w.attemptId = !replaced ∧
      findBindingApplied p actual log' w.receipt = (if replaced then some w.payload else none) ∧
      ∀ req : PendingBindingReq Remote ReceiptId AttemptId Payload, req.receipt = w.receipt →
        (replaced = true → settlePendingBinding p actual stored req = (.replayed w.payload, actual, log', 0)) ∧
        (replaced = false → req.targetRemote ≠ disk.remote → bindingRealRebindAllowed p disk req →
          FreshBindingAttempt stored req.newAttemptId →
          settlePendingBinding p actual stored req =
            (.committed req.newPayload, ⟨req.targetRemote, req.targetKind, disk.bindingRev + 1⟩,
              log' ++ [.write ⟨req.newAttemptId, disk.bindingRev + 1, req.receipt, req.newPayload⟩], 1)) := by
  intro actual outcome stored
  have hread : read = none ∨ read = some (if replaced then disk.bindingRev + 1 else disk.bindingRev) := by
    cases replaced <;> simpa [diskAfter] using faithful
  obtain ⟨hrep, hkept, hund⟩ := readBack_exact hread
  rw [← h.rev] at hrep hkept hund
  refine ⟨⟨fun ho => (hrep.mp ho).1, fun ho => (hkept.mp ho).1, hund⟩, ?_⟩
  cases replaced
  · obtain ⟨valid, settles, missing, commits⟩ := binding_failed_write_kept_restart h
      (decide (outcome = .kept ∧ voidSaved = true))
    have hs : stored = log ++ [.write w] ++
        (if decide (outcome = .kept ∧ voidSaved = true) then [.void w.attemptId] else []) := by
      simp [stored, failedWriteRows]
    rw [hs]
    refine ⟨valid, _, settles, ?_, missing, fun req hrec => ⟨fun h => (by cases h), fun _ => commits req hrec⟩⟩
    simp [voidedBindingAttempts, isVoided]
  · have hs : stored = log ++ [.write w] := by
      have : outcome ≠ .kept := fun ho => by have := (hkept.mp ho).1; cases this
      simp [stored, failedWriteRows, this]
    obtain ⟨settled, settles, found, replays⟩ := binding_failed_write_replaced_restart h remote bound hkind
    rw [hs]
    refine ⟨settled.valid, _, settles, ?_, found, fun req hrec => ⟨fun _ => replays req hrec, fun h => by cases h⟩⟩
    exact (voided_append_write log w w.attemptId).trans (not_voided_of_fresh h.freshAttempt)

theorem binding_void_after_replacement_refused {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq Remote] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {w : BindingAuditWrite ReceiptId AttemptId Payload}
    (h : FailedBindingWrite p disk log w) (remote : Remote) (kind : Nat) :
    let actual : BindingDisk Remote := ⟨remote, kind, disk.bindingRev + 1⟩
    let stored := log ++ [.write w, .void w.attemptId]
    ¬ BindingRecordsValid p actual stored ∧ settleBindingLog p actual stored = none ∧
    ∀ req : PendingBindingReq Remote ReceiptId AttemptId Payload,
      settlePendingBinding p actual stored req = (.corruptRecords, actual, stored, 0) := by
  intro actual stored
  have invalid : ¬ BindingRecordsValid p actual stored := by
    intro valid
    obtain ⟨w', hw, hrev⟩ := List.mem_map.mp
      (valid.historyComplete disk.bindingRev (List.mem_range.mpr (Nat.lt_succ_self _)))
    obtain ⟨hmem, live, _⟩ := mem_liveAppliedBindings.mp hw
    have hmem' : .write w' ∈ log ∨ w' = w := by simpa [stored] using hmem
    rcases hmem' with hmem' | rfl
    · have old := h.settled.noOrphans w' hmem' fun happ => by have := happ.2; omega
      rw [voided_mono old] at live; cases live
    · simp [stored, voidedBindingAttempts, isVoided] at live
  exact ⟨invalid, binding_invalid_records_refused.1.mpr invalid, binding_invalid_records_refused.2 invalid⟩

theorem binding_pending_write {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {x : PB} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    (hr : Reachable M p (enc x)) (h : BindingJournal p x disk log) (unapplied : x.attempt = 1) :
    ∃ before w, log = before ++ [.write w] ∧ w.rev = x.attemptRev ∧ FailedBindingWrite p disk before w := by
  cases h with
  | settled _ _ _ closed => exact absurd unapplied closed
  | pending before w split hs rev _ _ hfresh hreceipt wrev =>
    have harev := ((props_of_reach hr).attemptUnapplied unapplied).2.2.1
    have hbound := (bounds_of_reach hr).2.2.2.2.2.1
    exact ⟨before, w, split, wrev, hs, hfresh, hreceipt, by omega, by omega⟩

theorem binding_failed_write_machine_steps {p : Params} {x : PB} {log : List (BindingAuditLine Nat Nat Nat)}
    (h : JournalReachable p x log) (audited : x.phase = 2) :
    ∃ before w, log = before ++ [.write w] ∧ w.rev = x.bindingRev + 1 ∧
      x.pendingKind ≠ 0 ∧ x.pendingKind < 3 ∧
      (∀ remote, FailedBindingWrite p (diskOf x remote) before w) ∧
      (∃ y z, step M p (enc x) ⟨"rebindCommit", []⟩ = some (enc y) ∧
        step M p (enc y) ⟨"rebindFinish", []⟩ = some (enc z) ∧
        step M p (enc y) ⟨"rebindVoid", []⟩ = none ∧ step M p (enc y) ⟨"rebindVoidFailed", []⟩ = none ∧
        z.phase = 0 ∧ z.broken = false ∧ z.attempt = 2 ∧ z.bindingRev = x.bindingRev + 1 ∧
        z.kind = x.pendingKind ∧ JournalReachable p z log ∧ recovered y = z ∧
        step M p (enc y) ⟨"recoverOpen", []⟩ = some (enc z)) ∧
      (∃ y, step M p (enc x) ⟨"rebindVoid", []⟩ = some (enc y) ∧ y.phase = 0 ∧ y.broken = false ∧
        y.attempt = 3 ∧ y.bindingRev = x.bindingRev ∧ y.kind = x.kind ∧
        JournalReachable p y (log ++ [.void w.attemptId])) ∧
      (∃ y, step M p (enc x) ⟨"rebindVoidFailed", []⟩ = some (enc y) ∧ y.broken = true ∧
        y.bindingRev = x.bindingRev ∧ y.kind = x.kind ∧ JournalReachable p y log ∧ recovered y = recovered x) ∧
      ((∀ cv tv em st ss hc hi hso hsch rm, step M p (enc x) ⟨"rebindCheck",
          [boolV cv, boolV tv, boolV em, boolV st, enumV ss,
           boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩ = none) ∧
        (∀ tk cv tv em ss hc hi hso hsch rm, step M p (enc x) ⟨"rebindBegin",
          [enumV tk, boolV cv, boolV tv, boolV em, enumV ss,
           boolV hc, boolV hi, boolV hso, boolV hsch, boolV rm]⟩ = none) ∧
        ∀ cv tv em, step M p (enc x) ⟨"rebindNoop", [boolV cv, boolV tv, boolV em]⟩ = none) ∧
      step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc (recovered x)) ∧ (recovered x).attempt = 3 ∧
      JournalReachable p (recovered x) (log ++ [.void w.attemptId]) := by
  obtain ⟨hr, hj⟩ := binding_reachable_records_valid h
  have hb := bounds_of_reach hr
  obtain ⟨hreg, hkind, hpk, hbr, ha1, harev⟩ := (props_of_reach hr).phaseRebindAudit audited
  have hbound := hb.2.2.2.2.2.1
  obtain ⟨journal, valid, _⟩ := hj 0
  cases journal with
  | settled _ _ _ closed => exact absurd ha1 closed
  | pending before w split hs rev _ _ hfresh hreceipt wrev =>
  subst split
  have failed : ∀ remote, FailedBindingWrite p (diskOf x remote) before w := fun remote =>
    ⟨⟨⟨hs.valid.diskValid, hs.valid.diskBounded, hs.valid.logBounded, hs.valid.attemptsUnique,
      hs.valid.receiptsUnique, hs.valid.revisionsUnique, hs.valid.historyComplete⟩, hs.noOrphans⟩, hfresh, hreceipt,
      by dsimp only [diskOf]; omega, by dsimp only [diskOf]; omega⟩
  have live : voidedBindingAttempts (before ++ [.write w]) w.attemptId = false := by
    rw [voided_append_write]; exact not_voided_of_fresh hfresh
  have hcommit : step M p (enc x) ⟨"rebindCommit", []⟩ = some (enc { x with
      kind := x.pendingKind, pendingKind := 0, bindingRev := x.attemptRev, phase := 3, attempt := 2,
      lastAction := 7 }) := by
    rw [step_rebindCommit p x hb]; simp [hreg, hbr, ha1, harev, audited, hkind, hpk]
  have hfinish : step M p (enc { x with
      kind := x.pendingKind, pendingKind := 0, bindingRev := x.attemptRev, phase := 3, attempt := 2,
      lastAction := 7 }) ⟨"rebindFinish", []⟩ = some (enc { x with
      kind := x.pendingKind, pendingKind := 0, bindingRev := x.attemptRev, phase := 0, attempt := 2,
      lastAction := 7 }) := by
    rw [step_rebindFinish]; simp [hreg, hbr]
  have hvoid : step M p (enc x) ⟨"rebindVoid", []⟩ =
      some (enc { x with phase := 0, pendingKind := 0, attempt := 3 }) := by
    rw [step_rebindVoid]; simp [hreg, hbr, ha1, audited]
  have hfail : step M p (enc x) ⟨"rebindVoidFailed", []⟩ =
      some (enc { x with phase := 0, pendingKind := 0, broken := true }) := by
    rw [step_rebindVoidFailed]; simp [hreg, hbr, ha1, audited]
  have silent : ∀ {y : PB} {e : Event}, e.name ≠ "rebindBegin" → e.name ≠ "rebindVoid" → e.name ≠ "recoverOpen" →
      step M p (enc x) e = some (enc y) → JournalReachable p y (before ++ [.write w]) := by
    intro y e h1 h2 h3 hstep
    simpa using JournalReachable.step h h3 hstep (.silent h1 h2)
  have committed := silent (by decide) (by decide) (by decide) hcommit
  have finished : JournalReachable p { x with
      kind := x.pendingKind, pendingKind := 0, bindingRev := x.attemptRev, phase := 0, attempt := 2,
      lastAction := 7 } (before ++ [.write w]) := by
    simpa using JournalReachable.step committed (by decide) hfinish (.silent (by decide) (by decide))
  have hsettle := (binding_failed_write_kept_restart (failed 0) false).2.1
  refine ⟨before, w, rfl, by omega, hpk, hb.2.2.2.1, failed, ⟨_, _, hcommit, hfinish, ?_, ?_, rfl, hbr, rfl, harev,
    rfl, finished, ?_, ?_⟩, ⟨_, hvoid, rfl, hbr, rfl, rfl, rfl, ?_⟩,
    ⟨_, hfail, rfl, rfl, rfl, silent (by decide) (by decide) (by decide) hfail, ?_⟩,
    ⟨fun _ _ _ _ _ _ _ _ _ _ => ?_, fun _ _ _ _ _ _ _ _ _ _ => ?_, fun _ _ _ => ?_⟩, ?_, ?_, ?_⟩
  · rw [step_rebindVoid]; simp
  · rw [step_rebindVoidFailed]; simp
  · simp [recovered, recoverAttempt, hbr]
  · rw [step_recoverOpen p _ (bounds_of_reach (binding_reachable_records_valid committed).1)]
    simp [hreg, recoverAttempt, hbr]
  · exact JournalReachable.step h (by decide) hvoid (.voided w rfl (by simp) (by omega) live)
  · simp [recovered, recoverAttempt]
  · rw [step_rebindCheck]; simp [audited]
  · rw [step_rebindBegin]; simp [audited]
  · rw [step_rebindNoop]; simp [audited]
  · rw [step_recoverOpen p x hb]; simp [hreg, recovered]
  · simp [recovered, recoverAttempt, ha1, harev]
  · exact .recover (remote := 0) h (.inl rfl) (by simpa using hsettle)

theorem witness_binding_failed_write_outcomes :
    let p : Params := fun _ => 2
    let disk : BindingDisk Nat := ⟨10, 1, 1⟩
    let moved : BindingDisk Nat := ⟨20, 2, 2⟩
    let before : List (BindingAuditLine Nat Nat Nat) := [.write ⟨1, 1, 9, 100⟩]
    let pending := before ++ [.write ⟨2, 2, 10, 200⟩]
    let voided := pending ++ [.void 2]
    let retry : PendingBindingReq Nat Nat Nat Nat :=
      ⟨10, 10, 20, 2, true, true, 0, false, false, false, false, true, 3, 300, 400⟩
    (readBack 1 2 (some 2) = .replaced ∧ readBack 1 2 (some 1) = .kept ∧ readBack 1 2 none = .undecided) ∧
    (settleBindingLog p moved pending = some pending ∧
      settlePendingBinding p moved pending retry = (.replayed 200, moved, pending, 0)) ∧
    (settleBindingLog p disk pending = some voided ∧ settleBindingLog p disk voided = some voided ∧
      settlePendingBinding p disk pending retry =
        (.committed 300, moved, voided ++ [.write ⟨3, 2, 10, 300⟩], 1)) ∧
    (settleBindingLog p moved voided = none ∧
      settlePendingBinding p moved voided retry = (.corruptRecords, moved, voided, 0)) := by
  intro p disk moved before pending voided retry
  exact ⟨by decide, by decide, by decide, by decide⟩

def audited : List Lean.Name := [
  ``binding_failed_write_kept_restart,
  ``binding_failed_write_replaced_restart,
  ``binding_failed_write_restart,
  ``binding_void_after_replacement_refused,
  ``binding_pending_write,
  ``binding_failed_write_machine_steps,
  ``witness_binding_failed_write_outcomes
]

end KanderFormal.Proofs.ProjectBindingRegistryWrite
