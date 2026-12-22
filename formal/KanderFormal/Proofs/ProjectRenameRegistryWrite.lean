import KanderFormal.Proofs.ProjectRenameJournal
import KanderFormal.Proofs.RegistryReadBack

namespace KanderFormal.Proofs.ProjectRenameRegistryWrite

open KanderFormal KanderFormal.Machines.ProjectRename KanderFormal.Proofs.ProjectRename
open KanderFormal.Proofs.ProjectRenameRecovery KanderFormal.Proofs.ProjectRenameJournal
open KanderFormal.Proofs.ProofKit KanderFormal.Proofs.AuditLogVoid KanderFormal.Proofs.RegistryReadBack

def diskAfter {Name : Type} (disk : RenameDisk Name) (name : Name) (replaced : Bool) : RenameDisk Name :=
  if replaced then ⟨name, disk.renameRev + 1⟩ else disk

def failedWriteRows {ReceiptId AttemptId Payload : Type} (outcome : Outcome) (voidSaved : Bool)
    (w : RenameAuditWrite ReceiptId AttemptId Payload) : List (RenameAuditLine ReceiptId AttemptId Payload) :=
  if outcome = .kept ∧ voidSaved = true then [.void w.attemptId] else []

structure FailedRenameWrite {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (p : Params) (disk : RenameDisk Name)
    (log : List (RenameAuditLine ReceiptId AttemptId Payload))
    (w : RenameAuditWrite ReceiptId AttemptId Payload) : Prop where
  settled : JournalSettled p disk log
  freshAttempt : FreshRenameAttempt log w.attemptId
  freshReceipt : FreshRenameReceipt log w.receipt
  rev : w.rev = disk.renameRev + 1
  room : disk.renameRev < p "maxRev"

private theorem voided_mono {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {log rows : List (RenameAuditLine ReceiptId AttemptId Payload)} {aid : AttemptId}
    (h : voidedRenameAttempts log aid = true) : voidedRenameAttempts (log ++ rows) aid = true := by
  unfold voidedRenameAttempts isVoided at h ⊢
  rw [List.any_append, h, Bool.true_or]

theorem rename_failed_write_kept_restart {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq Name] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {w : RenameAuditWrite ReceiptId AttemptId Payload}
    (h : FailedRenameWrite p disk log w) (voidRow : Bool) :
    let stored := log ++ [.write w] ++ (if voidRow then [.void w.attemptId] else [])
    let log' := log ++ [.write w] ++ [.void w.attemptId]
    RenameRecordsValid p disk stored ∧ settleRenameLog p disk stored = some log' ∧
    findRenameApplied p disk log' w.receipt = none ∧
    ∀ req : PendingRenameReq Name ReceiptId AttemptId Payload, req.receipt = w.receipt →
      req.newName ≠ disk.name → realRenameAllowed p disk req → FreshRenameAttempt stored req.newAttemptId →
      settlePendingRename p disk stored req =
        (.committed req.newPayload, ⟨req.newName, disk.renameRev + 1⟩,
          log' ++ [.write ⟨req.newAttemptId, disk.renameRev + 1, req.receipt, req.newPayload⟩], 1) := by
  intro stored log'
  have hbound := h.rev
  have hroom := h.room
  have valid := (rename_crash_after_audit_append_keeps_records_valid h.settled.valid h.freshAttempt
    h.freshReceipt h.rev h.room).1
  have hrows := pending_settles h.settled h.freshAttempt h.rev (by omega)
  obtain ⟨_, _, _, _, _, valid', again⟩ := rename_startupVoidLog_sound_and_idempotent valid
  have hstored : RenameRecordsValid p disk stored ∧ startupVoidRenameLog p disk stored = log' := by
    cases voidRow
    · exact ⟨by simpa [stored] using valid, by simpa [stored, log'] using hrows⟩
    · rw [hrows] at valid' again
      exact ⟨valid', Option.some.inj ((rename_startupVoidLog_sound_and_idempotent valid').1.symm.trans again)⟩
  obtain ⟨hvalid, hlog⟩ := hstored
  have hna : ¬ renameAppliedTo disk w := fun happ => by have := happ.2; omega
  have hnoapp : ∀ w', .write w' ∈ stored → voidedRenameAttempts stored w'.attemptId = false →
      w'.receipt = w.receipt → ¬ renameAppliedTo disk w' := by
    intro w' hmem hnv hrec happ
    have hmem' : .write w' ∈ log ∨ w' = w := by
      cases voidRow <;> simpa [stored] using hmem
    rcases hmem' with hmem' | rfl
    · refine h.freshReceipt w' (mem_liveRenames.mpr ⟨hmem', ?_⟩) hrec
      cases hv : voidedRenameAttempts log w'.attemptId
      · rfl
      · have := voided_mono (rows := .write w :: (if voidRow then [.void w.attemptId] else [])) hv
        rw [show stored = log ++ (.write w :: (if voidRow then [.void w.attemptId] else [])) by simp [stored],
          this] at hnv
        cases hnv
    · exact hna happ
  refine ⟨hvalid, hlog ▸ (rename_startupVoidLog_sound_and_idempotent hvalid).1, ?_, ?_⟩
  · have := (rename_disk_pending_unapplied_voided_and_guarded (Name := Name)
      (req := ⟨w.receipt, disk.name, disk.name, false, false, false, 0, false, false, false, false, false,
        w.attemptId, w.payload, w.payload⟩) hvalid hnoapp).2.1
    simpa [hlog] using this
  · intro req hrec hne hok hfresh
    have := (rename_disk_pending_unapplied_voided_and_guarded (req := req) hvalid
      (by rw [hrec]; exact hnoapp)).2.2.2.1 ⟨hne, hok, hfresh⟩
    simpa only [hlog] using this

theorem rename_failed_write_replaced_restart {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq Name] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {w : RenameAuditWrite ReceiptId AttemptId Payload}
    (h : FailedRenameWrite p disk log w) (name : Name) :
    let actual : RenameDisk Name := ⟨name, disk.renameRev + 1⟩
    let stored := log ++ [.write w]
    JournalSettled p actual stored ∧ settleRenameLog p actual stored = some stored ∧
    findRenameApplied p actual stored w.receipt = some w.payload ∧
    ∀ req : PendingRenameReq Name ReceiptId AttemptId Payload, req.receipt = w.receipt →
      settlePendingRename p actual stored req = (.replayed w.payload, actual, stored, 0) := by
  intro actual stored
  obtain ⟨settled, live⟩ := journal_commit h.settled h.freshAttempt h.freshReceipt h.rev h.room name
  have happ : renameAppliedTo actual w := ⟨by have := h.rev; omega, Nat.le_of_eq h.rev⟩
  have hlog : startupVoidRenameLog p actual stored = stored := by
    have hnil : newVoidLines renameAuditOps (decideRenameAuditVoidKernel p actual) stored = [] := by
      unfold newVoidLines
      refine List.filterMap_eq_nil_iff.mpr fun line hline => ?_
      cases line with
      | void _ => rfl
      | write w' =>
        by_cases ha : renameAppliedTo actual w'
        · have hk : decideRenameAuditVoidKernel p actual w' = false := by
            obtain ⟨_, _, _, _, _, _, _, _, hk⟩ := rename_disk_recoverOpen_classifies_exact (disk := actual)
              (w := w') settled.valid.diskBounded (settled.valid.logBounded w' (mem_renameWrites.mpr hline))
            cases hd : decideRenameAuditVoidKernel p actual w'
            · rfl
            · exact absurd ha (hk.mp hd)
          simp [hk]
        · have hv : isVoided renameAuditOps stored w'.attemptId = true := settled.noOrphans w' hline ha
          simp [hv]
    unfold startupVoidRenameLog startupVoidLog
    rw [hnil, List.append_nil]
  have replay := fun (req : PendingRenameReq Name ReceiptId AttemptId Payload)
      (hrec : w.receipt = req.receipt) =>
    rename_disk_pending_applied_replays_original_no_dup (req := req) settled.valid
      (List.mem_append_right _ (.head _)) live happ hrec
  have found : findRenameApplied p actual (startupVoidRenameLog p actual stored) w.receipt = some w.payload :=
    (replay ⟨w.receipt, name, name, false, false, false, 0, false, false, false, false,
      false, w.attemptId, w.payload, w.payload⟩ rfl).1
  rw [hlog] at found
  refine ⟨settled, (rename_startupVoidLog_sound_and_idempotent settled.valid).1.trans (congrArg some hlog),
    found, fun req hrec => (replay req hrec.symm).2.trans ?_⟩
  exact congrArg (fun rows => (RenameSettleResult.replayed w.payload, actual, rows, 0)) hlog

theorem rename_failed_write_restart {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq Name] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {w : RenameAuditWrite ReceiptId AttemptId Payload}
    (h : FailedRenameWrite p disk log w) (name : Name) {replaced : Bool} (voidSaved : Bool) {read : Option Nat}
    (faithful : read = none ∨ read = some (diskAfter disk name replaced).renameRev) :
    let actual := diskAfter disk name replaced
    let outcome := readBack disk.renameRev w.rev read
    let stored := log ++ [.write w] ++ failedWriteRows outcome voidSaved w
    ((outcome = .replaced → replaced = true) ∧ (outcome = .kept → replaced = false) ∧
      (outcome = .undecided ↔ read = none)) ∧
    RenameRecordsValid p actual stored ∧
    ∃ log', settleRenameLog p actual stored = some log' ∧
      voidedRenameAttempts log' w.attemptId = !replaced ∧
      findRenameApplied p actual log' w.receipt = (if replaced then some w.payload else none) ∧
      ∀ req : PendingRenameReq Name ReceiptId AttemptId Payload, req.receipt = w.receipt →
        (replaced = true → settlePendingRename p actual stored req = (.replayed w.payload, actual, log', 0)) ∧
        (replaced = false → req.newName ≠ disk.name → realRenameAllowed p disk req →
          FreshRenameAttempt stored req.newAttemptId →
          settlePendingRename p actual stored req =
            (.committed req.newPayload, ⟨req.newName, disk.renameRev + 1⟩,
              log' ++ [.write ⟨req.newAttemptId, disk.renameRev + 1, req.receipt, req.newPayload⟩], 1)) := by
  intro actual outcome stored
  have hread : read = none ∨ read = some (if replaced then disk.renameRev + 1 else disk.renameRev) := by
    cases replaced <;> simpa [diskAfter] using faithful
  obtain ⟨hrep, hkept, hund⟩ := readBack_exact hread
  rw [← h.rev] at hrep hkept hund
  refine ⟨⟨fun ho => (hrep.mp ho).1, fun ho => (hkept.mp ho).1, hund⟩, ?_⟩
  cases replaced
  · obtain ⟨valid, settles, missing, commits⟩ := rename_failed_write_kept_restart h
      (decide (outcome = .kept ∧ voidSaved = true))
    have hs : stored = log ++ [.write w] ++
        (if decide (outcome = .kept ∧ voidSaved = true) then [.void w.attemptId] else []) := by
      simp [stored, failedWriteRows]
    rw [hs]
    refine ⟨valid, _, settles, ?_, missing, fun req hrec => ⟨fun h => (by cases h), fun _ => commits req hrec⟩⟩
    simp [voidedRenameAttempts, isVoided]
  · have hs : stored = log ++ [.write w] := by
      have : outcome ≠ .kept := fun ho => by have := (hkept.mp ho).1; cases this
      simp [stored, failedWriteRows, this]
    obtain ⟨settled, settles, found, replays⟩ := rename_failed_write_replaced_restart h name
    rw [hs]
    refine ⟨settled.valid, _, settles, ?_, found, fun req hrec => ⟨fun _ => replays req hrec, fun h => by cases h⟩⟩
    exact (voided_append_write log w w.attemptId).trans (not_voided_of_fresh h.freshAttempt)

theorem rename_void_after_replacement_refused {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq Name] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {w : RenameAuditWrite ReceiptId AttemptId Payload}
    (h : FailedRenameWrite p disk log w) (name : Name) :
    let actual : RenameDisk Name := ⟨name, disk.renameRev + 1⟩
    let stored := log ++ [.write w, .void w.attemptId]
    ¬ RenameRecordsValid p actual stored ∧ settleRenameLog p actual stored = none ∧
    ∀ req : PendingRenameReq Name ReceiptId AttemptId Payload,
      settlePendingRename p actual stored req = (.corruptRecords, actual, stored, 0) := by
  intro actual stored
  have invalid : ¬ RenameRecordsValid p actual stored := by
    intro valid
    obtain ⟨w', hw, hrev⟩ := List.mem_map.mp
      (valid.historyComplete disk.renameRev (List.mem_range.mpr (Nat.lt_succ_self _)))
    obtain ⟨hmem, live, _⟩ := mem_liveAppliedRenames.mp hw
    have hmem' : .write w' ∈ log ∨ w' = w := by simpa [stored] using hmem
    rcases hmem' with hmem' | rfl
    · have old := h.settled.noOrphans w' hmem' fun happ => by have := happ.2; omega
      rw [voided_mono old] at live; cases live
    · simp [stored, voidedRenameAttempts, isVoided] at live
  exact ⟨invalid, rename_invalid_records_refused.1.mpr invalid, rename_invalid_records_refused.2 invalid⟩

theorem rename_pending_write {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {x : PR} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    (hr : Reachable M p (enc x)) (h : RenameJournal p x disk log) (unapplied : x.attempt = 1) :
    ∃ before w, log = before ++ [.write w] ∧ w.rev = x.attemptRev ∧ FailedRenameWrite p disk before w := by
  cases h with
  | settled _ _ closed => exact absurd unapplied closed
  | pending before w split hs rev _ hfresh hreceipt wrev =>
    have harev := ((props_of_reach hr).attemptUnapplied unapplied).2.1
    have hbound := (bounds_of_reach hr).2.2.2
    exact ⟨before, w, split, wrev, hs, hfresh, hreceipt, by omega, by omega⟩

theorem rename_failed_write_machine_steps {p : Params} {x : PR} {log : List (RenameAuditLine Nat Nat Nat)}
    (h : JournalReachable p x log) (audited : x.phase = 1) :
    ∃ before w, log = before ++ [.write w] ∧ w.rev = x.renameRev + 1 ∧
      (∀ name : Nat, FailedRenameWrite p (⟨name, x.renameRev⟩ : RenameDisk Nat) before w) ∧
      (∃ y z, step M p (enc x) ⟨"renameCommit", []⟩ = some (enc y) ∧
        step M p (enc y) ⟨"renameFinish", []⟩ = some (enc z) ∧
        Refuses p y ⟨"renameVoid", []⟩ ∧ Refuses p y ⟨"renameVoidFailed", []⟩ ∧
        z.phase = 0 ∧ z.broken = false ∧ z.attempt = 2 ∧ z.renameRev = x.renameRev + 1 ∧
        JournalReachable p z log ∧ recovered y = z ∧
        step M p (enc y) ⟨"recoverOpen", []⟩ = some (enc z)) ∧
      (∃ y, step M p (enc x) ⟨"renameVoid", []⟩ = some (enc y) ∧ y.phase = 0 ∧ y.broken = false ∧
        y.attempt = 3 ∧ y.renameRev = x.renameRev ∧ JournalReachable p y (log ++ [.void w.attemptId])) ∧
      (∃ y, step M p (enc x) ⟨"renameVoidFailed", []⟩ = some (enc y) ∧ y.broken = true ∧
        y.renameRev = x.renameRev ∧ JournalReachable p y log ∧ recovered y = recovered x) ∧
      (∀ cv nv em, (∀ same nc ss hc hi hso hsch rm, Refuses p x (checkEv cv nv em same nc ss hc hi hso hsch rm)) ∧
        (∀ nc ss hc hi hso hsch rm, Refuses p x (beginEv cv nv em nc ss hc hi hso hsch rm)) ∧
        Refuses p x (noopEv cv nv em)) ∧
      step M p (enc x) ⟨"recoverOpen", []⟩ = some (enc (recovered x)) ∧ (recovered x).attempt = 3 ∧
      JournalReachable p (recovered x) (log ++ [.void w.attemptId]) := by
  obtain ⟨hr, hj⟩ := rename_reachable_records_valid h
  have hb := bounds_of_reach hr
  obtain ⟨hreg, hbr, ha1, harev⟩ := (props_of_reach hr).phaseAudit audited
  have hbound := hb.2.2.2
  obtain ⟨journal, valid, _⟩ := hj 0
  cases journal with
  | settled _ _ closed => exact absurd ha1 closed
  | pending before w split hs rev _ hfresh hreceipt wrev =>
  subst split
  have failed : ∀ name : Nat, FailedRenameWrite p (⟨name, x.renameRev⟩ : RenameDisk Nat) before w := fun name =>
    ⟨⟨⟨hs.valid.diskBounded, hs.valid.logBounded, hs.valid.attemptsUnique, hs.valid.receiptsUnique,
      hs.valid.revisionsUnique, hs.valid.historyComplete⟩, hs.noOrphans⟩, hfresh, hreceipt,
      by dsimp only; omega, by dsimp only; omega⟩
  have live : voidedRenameAttempts (before ++ [.write w]) w.attemptId = false := by
    rw [voided_append_write]; exact not_voided_of_fresh hfresh
  have hcommit : step M p (enc x) ⟨"renameCommit", []⟩ =
      some (enc ⟨x.registered, x.attemptRev, x.broken, 2, 2, x.attemptRev⟩) := by
    rw [step_renameCommit p x hb]; simp [hreg, hbr, ha1, harev, audited]
  have hfinish : step M p (enc ⟨x.registered, x.attemptRev, x.broken, 2, 2, x.attemptRev⟩) ⟨"renameFinish", []⟩ =
      some (enc ⟨x.registered, x.attemptRev, x.broken, 0, 2, x.attemptRev⟩) := by
    rw [step_renameFinish]; simp [hreg, hbr]
  have hvoid : step M p (enc x) ⟨"renameVoid", []⟩ = some (enc { x with phase := 0, attempt := 3 }) := by
    rw [step_renameVoid]; simp [hreg, hbr, ha1, audited]
  have hfail : step M p (enc x) ⟨"renameVoidFailed", []⟩ = some (enc { x with phase := 0, broken := true }) := by
    rw [step_renameVoidFailed]; simp [hreg, hbr, ha1, audited]
  have silent : ∀ {y : PR} {e : Event}, e.name ≠ "renameBegin" → e.name ≠ "renameVoid" → e.name ≠ "recoverOpen" →
      step M p (enc x) e = some (enc y) → JournalReachable p y (before ++ [.write w]) := by
    intro y e h1 h2 h3 hstep
    simpa using JournalReachable.step h h3 hstep (.silent h1 h2)
  have committed := silent (by decide) (by decide) (by decide) hcommit
  have finished : JournalReachable p ⟨x.registered, x.attemptRev, x.broken, 0, 2, x.attemptRev⟩
      (before ++ [.write w]) := by
    simpa using JournalReachable.step committed (by decide) hfinish (.silent (by decide) (by decide))
  have refuses := (rename_enforces_cas_uniqueness_blockers_and_fail_closed p x).1
  have hrecover := ((rename_crash_audit_soundness_and_broken_lock hr).2.2.1 audited)
  have hsettle := (rename_failed_write_kept_restart (failed 0) false).2.1
  refine ⟨before, w, rfl, by omega, failed, ⟨_, _, hcommit, hfinish, ?_, ?_, rfl, hbr, rfl, harev, finished,
    ?_, ?_⟩, ⟨_, hvoid, rfl, hbr, rfl, rfl, ?_⟩, ⟨_, hfail, rfl, rfl, silent (by decide) (by decide) (by decide) hfail,
    ?_⟩, fun cv nv em => refuses cv nv em (.inr (.inr (.inl (by omega)))), hrecover.1, hrecover.2.1, ?_⟩
  · exact refuses_of_none (by rw [step_renameVoid]; simp)
  · exact refuses_of_none (by rw [step_renameVoidFailed]; simp)
  · simp [recovered, recoverAttempt, hbr]
  · rw [step_recoverOpen p _ (bounds_of_reach (rename_reachable_records_valid committed).1)]
    simp [hreg, recovered, recoverAttempt, hbr]
  · exact JournalReachable.step h (by decide) hvoid (.voided w rfl (by simp) (by omega) live)
  · simp [recovered, recoverAttempt]
  · exact .recover (name := 0) h (.inl rfl) (by simpa using hsettle)

theorem witness_rename_failed_write_outcomes :
    let p : Params := fun _ => 2
    let disk : RenameDisk Nat := ⟨10, 1⟩
    let moved : RenameDisk Nat := ⟨20, 2⟩
    let before : List (RenameAuditLine Nat Nat Nat) := [.write ⟨1, 1, 9, 100⟩]
    let pending := before ++ [.write ⟨2, 2, 10, 200⟩]
    let voided := pending ++ [.void 2]
    let retry : PendingRenameReq Nat Nat Nat Nat :=
      ⟨10, 10, 20, true, true, false, 0, false, false, false, false, true, 3, 300, 400⟩
    (readBack 1 2 (some 2) = .replaced ∧ readBack 1 2 (some 1) = .kept ∧ readBack 1 2 none = .undecided) ∧
    (settleRenameLog p moved pending = some pending ∧
      settlePendingRename p moved pending retry = (.replayed 200, moved, pending, 0)) ∧
    (settleRenameLog p disk pending = some voided ∧ settleRenameLog p disk voided = some voided ∧
      settlePendingRename p disk pending retry =
        (.committed 300, moved, voided ++ [.write ⟨3, 2, 10, 300⟩], 1)) ∧
    (settleRenameLog p moved voided = none ∧
      settlePendingRename p moved voided retry = (.corruptRecords, moved, voided, 0)) := by
  intro p disk moved before pending voided retry
  exact ⟨by decide, by decide, by decide, by decide⟩

def audited : List Lean.Name := [
  ``rename_failed_write_kept_restart,
  ``rename_failed_write_replaced_restart,
  ``rename_failed_write_restart,
  ``rename_void_after_replacement_refused,
  ``rename_pending_write,
  ``rename_failed_write_machine_steps,
  ``witness_rename_failed_write_outcomes
]

end KanderFormal.Proofs.ProjectRenameRegistryWrite
