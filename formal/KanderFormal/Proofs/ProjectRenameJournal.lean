import KanderFormal.Proofs.ProjectRenameRecovery

namespace KanderFormal.Proofs.ProjectRenameJournal

open KanderFormal KanderFormal.Machines.ProjectRename KanderFormal.Proofs.ProjectRename
open KanderFormal.Proofs.ProjectRenameRecovery KanderFormal.Proofs.ProofKit KanderFormal.Proofs.AuditLogVoid

structure JournalSettled {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (p : Params) (disk : RenameDisk Name)
    (log : List (RenameAuditLine ReceiptId AttemptId Payload)) : Prop where
  valid : RenameRecordsValid p disk log
  noOrphans : ∀ w, .write w ∈ log → ¬ renameAppliedTo disk w →
    voidedRenameAttempts log w.attemptId = true

theorem receipts_unique_append {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {w : RenameAuditWrite ReceiptId AttemptId Payload}
    (unique : ((liveRenames log).map RenameAuditWrite.receipt).Nodup)
    (hfresh : FreshRenameAttempt log w.attemptId) (hreceipt : FreshRenameReceipt log w.receipt) :
    ((liveRenames (log ++ [.write w])).map RenameAuditWrite.receipt).Nodup := by
  have hlive : liveRenames (log ++ [.write w]) = liveRenames log ++ [w] := by
    unfold liveRenames
    simp only [voided_append_write]
    rw [filterWrites_append]
    exact congrArg _ (by simp [filterWrites, not_voided_of_fresh hfresh])
  rw [hlive, List.map_append, List.nodup_append]
  refine ⟨unique, by simp, ?_⟩
  intro a ha b hb heq
  obtain ⟨w', hw, rfl⟩ := List.mem_map.mp ha
  exact hreceipt w' hw (by simpa [heq] using hb)

theorem rename_crash_after_audit_append_keeps_records_valid {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {w : RenameAuditWrite ReceiptId AttemptId Payload}
    (valid : RenameRecordsValid p disk log) (hfresh : FreshRenameAttempt log w.attemptId)
    (hreceipt : FreshRenameReceipt log w.receipt)
    (hrev : w.rev = disk.renameRev + 1) (hroom : disk.renameRev < p "maxRev") :
    RenameRecordsValid p disk (log ++ [.write w]) ∧
      ∃ log', settleRenameLog p disk (log ++ [.write w]) = some log' ∧
        voidedRenameAttempts log' w.attemptId = true := by
  have hna : ¬ renameAppliedTo disk w := fun h => by have := h.2; omega
  have hlive : liveAppliedRenames disk (log ++ [.write w]) = liveAppliedRenames disk log := by
    unfold liveAppliedRenames
    rw [filterWrites_append, filterWrites_eq_nil renameAuditOps (log := [.write w]) (by
      intro w' h
      have : w' = w := by simpa using h
      subst this; simp [hna]), List.append_nil]
    apply filterWrites_congr
    intro w' _
    simp [voidedRenameAttempts, isVoided]
  have valid' : RenameRecordsValid p disk (log ++ [.write w]) := {
    diskBounded := valid.diskBounded
    logBounded := by
      intro w' h
      rcases List.mem_append.mp (mem_renameWrites.mp h) with h | h
      · exact valid.logBounded w' (mem_renameWrites.mpr h)
      · have : w' = w := by simpa using h
        subst this; omega
    attemptsUnique := by
      have hids : writeAttemptIds renameAuditOps (log ++ [RenameAuditLine.write w]) =
          writeAttemptIds renameAuditOps log ++ [w.attemptId] := by simp [writeAttemptIds]
      rw [hids, List.nodup_append]
      refine ⟨valid.attemptsUnique, by simp, ?_⟩
      intro a ha b hb heq
      rw [writeAttemptIds, List.mem_filterMap] at ha
      obtain ⟨line, hline, hid⟩ := ha
      cases line with
      | void _ => simp at hid
      | write w' => exact hfresh.2 w' hline (by simp at hid hb; rw [hid, heq, hb])
    receiptsUnique := receipts_unique_append valid.receiptsUnique hfresh hreceipt
    revisionsUnique := by rw [hlive]; exact valid.revisionsUnique
    historyComplete := by rw [hlive]; exact valid.historyComplete }
  obtain ⟨settled, _, _, hun, _, _, _⟩ := rename_startupVoidLog_sound_and_idempotent valid'
  exact ⟨valid', _, settled, hun w (by simp) hna⟩

theorem journal_settle {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    (valid : RenameRecordsValid p disk log) :
    JournalSettled p disk (startupVoidRenameLog p disk log) := by
  obtain ⟨_, _, hmem, hun, _, valid', _⟩ := rename_startupVoidLog_sound_and_idempotent valid
  exact ⟨valid', fun w hw hna => hun w ((hmem w).mp hw) hna⟩

theorem journal_commit {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {w : RenameAuditWrite ReceiptId AttemptId Payload}
    (h : JournalSettled p disk log) (hfresh : FreshRenameAttempt log w.attemptId)
    (hreceipt : FreshRenameReceipt log w.receipt)
    (hrev : w.rev = disk.renameRev + 1) (hroom : disk.renameRev < p "maxRev") (name : Name) :
    JournalSettled p ⟨name, disk.renameRev + 1⟩ (log ++ [.write w]) ∧
      voidedRenameAttempts (log ++ [.write w]) w.attemptId = false := by
  let disk1 : RenameDisk Name := ⟨name, disk.renameRev + 1⟩
  have hnv : voidedRenameAttempts (log ++ [.write w]) w.attemptId = false := by
    rw [voided_append_write]; exact not_voided_of_fresh hfresh
  have happ_w : renameAppliedTo disk1 w := ⟨by omega, Nat.le_of_eq hrev⟩
  have hlive : liveAppliedRenames disk1 (log ++ [.write w]) = liveAppliedRenames disk log ++ [w] := by
    have hrow : filterWrites renameAuditOps [RenameAuditLine.write w] (fun w' =>
        !voidedRenameAttempts (log ++ [.write w]) w'.attemptId && decide (renameAppliedTo disk1 w')) =
        [w] := by
      have e : decide (renameAppliedTo disk1 w) = true := decide_eq_true happ_w
      simp only [filterWrites, List.filterMap_cons, hnv, e]
      rfl
    unfold liveAppliedRenames
    rw [filterWrites_append, hrow]
    congr 1
    apply filterWrites_congr
    intro w' hline
    have hv1 := voided_append_write log w w'.attemptId
    by_cases happ : renameAppliedTo disk w'
    · have happ1 : renameAppliedTo disk1 w' := ⟨happ.1, Nat.le_succ_of_le happ.2⟩
      have e : decide (renameAppliedTo disk w') = true := decide_eq_true happ
      have e1 : decide (renameAppliedTo disk1 w') = true := decide_eq_true happ1
      simp only [hv1, e, e1]
    · have hv2 := h.noOrphans w' hline happ
      simp [hv1, hv2]
  refine ⟨⟨{
    diskBounded := hroom
    logBounded := ?_
    attemptsUnique := ?_
    receiptsUnique := ?_
    revisionsUnique := ?_
    historyComplete := ?_ }, ?_⟩, hnv⟩
  · intro w' hw
    rcases List.mem_append.mp (mem_renameWrites.mp hw) with hw | hw
    · exact h.valid.logBounded w' (mem_renameWrites.mpr hw)
    · have : w' = w := by simpa using hw
      subst this; omega
  · have hids : writeAttemptIds renameAuditOps (log ++ [RenameAuditLine.write w]) =
        writeAttemptIds renameAuditOps log ++ [w.attemptId] := by simp [writeAttemptIds]
    rw [hids, List.nodup_append]
    refine ⟨h.valid.attemptsUnique, by simp, ?_⟩
    intro a ha b hb heq
    rw [writeAttemptIds, List.mem_filterMap] at ha
    obtain ⟨line, hline, hid⟩ := ha
    cases line with
    | void _ => simp at hid
    | write w' => exact hfresh.2 w' hline (by simp at hid hb; rw [hid, heq, hb])
  · exact receipts_unique_append h.valid.receiptsUnique hfresh hreceipt
  · rw [hlive, List.map_append, List.nodup_append]
    refine ⟨h.valid.revisionsUnique, by simp, ?_⟩
    intro a ha b hb heq
    obtain ⟨w', hw, rfl⟩ := List.mem_map.mp ha
    have hle := (mem_liveAppliedRenames.mp hw).2.2.2
    have : b = w.rev := by simpa using hb
    omega
  · intro r hr
    rw [hlive, List.map_append, List.mem_append]
    rcases Nat.lt_or_ge r disk.renameRev with hlt | hge
    · exact .inl (h.valid.historyComplete r (List.mem_range.mpr hlt))
    · have := List.mem_range.mp hr
      dsimp only at this
      exact .inr (by simp; omega)
  · intro w' hw hna
    rw [voided_append_write]
    rcases List.mem_append.mp hw with hw | hw
    · exact h.noOrphans w' hw fun happ => hna ⟨happ.1, Nat.le_succ_of_le happ.2⟩
    · have : w' = w := by simpa using hw
      subst this; exact absurd happ_w hna

theorem rename_disk_committed_retry_replays_original
    {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq Name] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk disk' : RenameDisk Name}
    {log log' : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {req : PendingRenameReq Name ReceiptId AttemptId Payload} {payload : Payload} {commits : Nat}
    (hset : settlePendingRename p disk log req = (.committed payload, disk', log', commits)) :
    (RenameRecordsValid p disk log ∧ FreshRenameAttempt log req.newAttemptId ∧
      req.newName ≠ disk.name ∧ realRenameAllowed p disk req) ∧
    (payload = req.newPayload ∧ commits = 1 ∧ disk' = ⟨req.newName, disk.renameRev + 1⟩ ∧
      log' = startupVoidRenameLog p disk log ++
        [.write ⟨req.newAttemptId, disk.renameRev + 1, req.receipt, req.newPayload⟩]) ∧
    RenameRecordsValid p disk' log' ∧
    settlePendingRename p disk' log' req =
      (.replayed req.newPayload, disk', startupVoidRenameLog p disk' log', 0) := by
  have valid : RenameRecordsValid p disk log := by
    apply Classical.byContradiction; intro h
    rw [rename_invalid_records_refused.2 h req] at hset; cases hset
  have hnoapp : ∀ w, .write w ∈ log → voidedRenameAttempts log w.attemptId = false →
      w.receipt = req.receipt → ¬ renameAppliedTo disk w := by
    intro w hw hnv hrec happ
    rw [(rename_disk_pending_applied_replays_original_no_dup valid hw hnv happ hrec).2] at hset
    cases hset
  obtain ⟨_, _, hnoop, hcommit, hrefused⟩ := rename_disk_pending_unapplied_voided_and_guarded valid hnoapp
  have accepted : ¬ (¬ renameRequestValid disk req ∨ ¬ req.scanStatus < 3 ∨
      (req.newName ≠ disk.name ∧
        ¬ (realRenameAllowed p disk req ∧ FreshRenameAttempt log req.newAttemptId))) := by
    intro h; rw [hrefused h] at hset; cases hset
  have hreq : renameRequestValid disk req := Classical.byContradiction fun h => accepted (.inl h)
  have hss : req.scanStatus < 3 := Classical.byContradiction fun h => accepted (.inr (.inl h))
  have hne : req.newName ≠ disk.name := by
    intro h; rw [hnoop ⟨h, hss, hreq⟩] at hset; cases hset
  obtain ⟨hok, hfresh⟩ : realRenameAllowed p disk req ∧ FreshRenameAttempt log req.newAttemptId :=
    Classical.byContradiction fun h => accepted (.inr (.inr ⟨hne, h⟩))
  rw [hcommit ⟨hne, hok, hfresh⟩] at hset
  obtain ⟨rfl, rfl, rfl, rfl⟩ : req.newPayload = payload ∧
      (⟨req.newName, disk.renameRev + 1⟩ : RenameDisk Name) = disk' ∧
      startupVoidRenameLog p disk log ++
        [.write ⟨req.newAttemptId, disk.renameRev + 1, req.receipt, req.newPayload⟩] = log' ∧
      1 = commits := by
    simpa using hset
  let row : RenameAuditWrite ReceiptId AttemptId Payload :=
    ⟨req.newAttemptId, disk.renameRev + 1, req.receipt, req.newPayload⟩
  have hsettled := journal_settle valid
  have hreceipt : FreshRenameReceipt (startupVoidRenameLog p disk log) row.receipt := by
    intro w hw hrec
    have happ : renameAppliedTo disk w := by
      apply Classical.byContradiction; intro h
      obtain ⟨hm, hnv⟩ := mem_liveRenames.mp hw
      rw [hsettled.noOrphans w hm h] at hnv; cases hnv
    obtain ⟨hm, hnv⟩ := mem_liveRenames.mp ((live_settled valid).subset hw)
    exact hnoapp w hm hnv hrec happ
  have hlt : disk.renameRev < p "maxRev" := hok.2.2.2.2.2.2.2.2
  obtain ⟨settled, hrow_nv⟩ := journal_commit (w := row) hsettled
    (fresh_settled.mpr hfresh) hreceipt rfl hlt req.newName
  exact ⟨⟨valid, hfresh, hne, hok⟩, ⟨rfl, rfl, rfl, rfl⟩, settled.valid,
    (rename_disk_pending_applied_replays_original_no_dup (w0 := row) (req := req)
      settled.valid (by simp [row]) hrow_nv ⟨Nat.succ_pos _, Nat.le_refl _⟩ rfl).2⟩

theorem witness_rename_reused_attempt_refused :
    let p : Params := fun _ => 2
    let disk : RenameDisk Nat := ⟨10, 1⟩
    let log : List (RenameAuditLine Nat Nat Nat) := [.write ⟨1, 1, 9, 100⟩]
    let req (aid : Nat) : PendingRenameReq Nat Nat Nat Nat :=
      ⟨10, 10, 20, true, true, false, 0, false, false, false, false, true, aid, 200, 300⟩
    let disk' : RenameDisk Nat := ⟨20, 2⟩
    let log' : List (RenameAuditLine Nat Nat Nat) := log ++ [.write ⟨2, 2, 10, 200⟩]
    settlePendingRename p disk log (req 1) = (.refused, disk, log, 0) ∧
    settlePendingRename p disk log (req 2) = (.committed 200, disk', log', 1) ∧
    RenameRecordsValid p disk' log' ∧
    settlePendingRename p disk' log' (req 2) = (.replayed 200, disk', log', 0) ∧
    settleRenameLog p disk' (log ++ [.write ⟨1, 2, 10, 200⟩]) = none := by
  intro p disk log req disk' log'
  exact ⟨by decide, by decide, by decide, by decide, by decide⟩

theorem pending_settles {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {before : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {w : RenameAuditWrite ReceiptId AttemptId Payload}
    (h : JournalSettled p disk before) (hfresh : FreshRenameAttempt before w.attemptId)
    (hrev : w.rev = disk.renameRev + 1) (hw : w.rev ≤ p "maxRev") :
    startupVoidRenameLog p disk (before ++ [.write w]) =
      before ++ [.write w] ++ [.void w.attemptId] := by
  have kernel : ∀ w' : RenameAuditWrite ReceiptId AttemptId Payload, w'.rev ≤ p "maxRev" →
      (decideRenameAuditVoidKernel p disk w' = true ↔ ¬ renameAppliedTo disk w') := by
    intro w' h'
    obtain ⟨_, _, _, _, _, _, _, _, hk⟩ :=
      rename_disk_recoverOpen_classifies_exact (disk := disk) (w := w') h.valid.diskBounded h'
    exact hk
  have old : newVoidLines renameAuditOps (decideRenameAuditVoidKernel p disk) (before ++ [.write w]) =
      [.void w.attemptId] := by
    unfold newVoidLines
    rw [List.filterMap_append]
    have join : ∀ {a b c : List (RenameAuditLine ReceiptId AttemptId Payload)},
        a = [] → b = c → a ++ b = c := by rintro _ _ _ rfl rfl; rfl
    refine join (List.filterMap_eq_nil_iff.mpr ?_) ?_
    · intro line hline
      cases line with
      | void _ => rfl
      | write w' =>
        by_cases happ : renameAppliedTo disk w'
        · have hk : decideRenameAuditVoidKernel p disk w' = false := by
            cases hk : decideRenameAuditVoidKernel p disk w'
            · rfl
            · exact absurd happ ((kernel w' (h.valid.logBounded w' (mem_renameWrites.mpr hline))).mp hk)
          simp [hk]
        · have hv : isVoided renameAuditOps (before ++ [.write w]) w'.attemptId = true :=
            (voided_append_write before w w'.attemptId).trans (h.noOrphans w' hline happ)
          simp [hv]
    · have hv : isVoided renameAuditOps (before ++ [.write w]) w.attemptId = false :=
        (voided_append_write before w w.attemptId).trans (not_voided_of_fresh hfresh)
      have hk : decideRenameAuditVoidKernel p disk w = true :=
        (kernel w hw).mpr fun happ => by have := happ.2; omega
      simp [hv, hk]
  exact congrArg (before ++ [.write w] ++ ·) old

inductive RenameJournal {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (p : Params) (x : PR) (disk : RenameDisk Name)
    (log : List (RenameAuditLine ReceiptId AttemptId Payload)) : Prop where
  | settled (h : JournalSettled p disk log) (rev : disk.renameRev = x.renameRev)
      (closed : x.attempt ≠ 1) : RenameJournal p x disk log
  | pending (before : List (RenameAuditLine ReceiptId AttemptId Payload))
      (w : RenameAuditWrite ReceiptId AttemptId Payload) (split : log = before ++ [.write w])
      (h : JournalSettled p disk before) (rev : disk.renameRev = x.renameRev)
      (unapplied : x.attempt = 1) (hfresh : FreshRenameAttempt before w.attemptId)
      (hreceipt : FreshRenameReceipt before w.receipt) (wrev : w.rev = x.attemptRev) :
      RenameJournal p x disk log

def RenameLogRead {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (p : Params) (disk : RenameDisk Name)
    (known stored : List (RenameAuditLine ReceiptId AttemptId Payload)) : Prop :=
  stored = known ∨ stored = startupVoidRenameLog p disk known

inductive RenameRows (x : PR) (log : List (RenameAuditLine Nat Nat Nat)) (e : Event) :
    List (RenameAuditLine Nat Nat Nat) → Prop where
  | begun (w : RenameAuditWrite Nat Nat Nat) (name : e.name = "renameBegin")
      (rev : w.rev = x.renameRev + 1) (hfresh : FreshRenameAttempt log w.attemptId)
      (hreceipt : ∀ w', .write w' ∈ log → voidedRenameAttempts log w'.attemptId = false →
        0 < w'.rev → w'.rev ≤ x.renameRev → w'.receipt ≠ w.receipt) : RenameRows x log e [.write w]
  | voided (w : RenameAuditWrite Nat Nat Nat) (name : e.name = "renameVoid")
      (written : .write w ∈ log) (rev : w.rev = x.attemptRev)
      (live : voidedRenameAttempts log w.attemptId = false) : RenameRows x log e [.void w.attemptId]
  | silent (notBegin : e.name ≠ "renameBegin") (notVoid : e.name ≠ "renameVoid") : RenameRows x log e []

theorem rename_journal_recoverable {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {x : PR} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    (hr : Reachable M p (enc x)) (h : RenameJournal p x disk log) : RenameRecordsValid p disk log := by
  cases h with
  | settled h _ _ => exact h.valid
  | pending before w split h rev unapplied hfresh hreceipt wrev =>
    subst split
    have hatt := ((props_of_reach hr).attemptUnapplied unapplied).2.1
    have hbound := (bounds_of_reach hr).2.2.2
    exact (rename_crash_after_audit_append_keeps_records_valid h.valid hfresh hreceipt (by omega) (by omega)).1

private theorem exists_not_mem (l : List Nat) : ∃ n, n ∉ l := by
  have : ∃ b, ∀ a ∈ l, a < b := by
    induction l with
    | nil => exact ⟨0, fun _ h => by cases h⟩
    | cons x xs ih =>
      obtain ⟨b, hb⟩ := ih
      refine ⟨max (x + 1) b, fun a ha => ?_⟩
      rcases List.mem_cons.mp ha with rfl | ha
      · omega
      · have := hb a ha; omega
  obtain ⟨b, hb⟩ := this
  exact ⟨b, fun h => Nat.lt_irrefl _ (hb b h)⟩

private theorem exists_fresh_attempt (log : List (RenameAuditLine Nat Nat Nat)) :
    ∃ aid, FreshRenameAttempt log aid := by
  obtain ⟨n, hn⟩ := exists_not_mem (log.map renameLineAttempt)
  exact ⟨n, freshRenameAttempt_iff.mp hn⟩

private theorem rows_silent {x : PR} {log rows : List (RenameAuditLine Nat Nat Nat)} {e : Event}
    (h : RenameRows x log e rows) (notBegin : e.name ≠ "renameBegin") (notVoid : e.name ≠ "renameVoid") :
    rows = [] := by
  cases h with
  | begun _ name _ _ _ => exact absurd name notBegin
  | voided _ name _ _ _ => exact absurd name notVoid
  | silent _ _ => rfl

theorem rename_journal_step {p : Params} {x : PR}
    {log rows : List (RenameAuditLine Nat Nat Nat)} {e : Event} {s : State}
    (hr : Reachable M p (enc x)) (h : ∀ name : Nat, RenameJournal p x ⟨name, x.renameRev⟩ log)
    (ordinary : e.name ≠ "recoverOpen") (hs : step M p (enc x) e = some s)
    (written : RenameRows x log e rows) :
    ∃ y : PR, s = enc y ∧ ∀ name : Nat, RenameJournal p y ⟨name, y.renameRev⟩ (log ++ rows) := by
  have P := props_of_reach hr
  have hb := bounds_of_reach hr
  have same : rows = [] → ∃ y : PR, enc x = enc y ∧
      ∀ name : Nat, RenameJournal p y ⟨name, y.renameRev⟩ (log ++ rows) := by
    rintro rfl; exact ⟨x, rfl, by simpa using h⟩
  have pendingOf : x.attempt = 1 → ∀ name : Nat, ∃ before w, log = before ++ [.write w] ∧
      JournalSettled p (⟨name, x.renameRev⟩ : RenameDisk Nat) before ∧
      FreshRenameAttempt before w.attemptId ∧
      FreshRenameReceipt before w.receipt ∧
      w.rev = x.attemptRev := by
    intro h1 name
    cases h name with
    | settled _ _ closed => exact absurd h1 closed
    | pending before w split h _ _ hf hrc wrev => exact ⟨before, w, split, h, hf, hrc, wrev⟩
  rcases accepted_cases hs with
    rfl |
    ⟨cv, nv, em, same', nc, ss, hc, hi_, hso, hsch, rm, hss, rfl⟩ |
    ⟨cv, nv, em, rfl⟩ |
    ⟨cv, nv, em, nc, ss, hc, hi_, hso, hsch, rm, hss, rfl⟩ |
    rfl | rfl | rfl | rfl | rfl | ⟨rm, rfl⟩
  · obtain rfl := rows_silent written (by simp) (by simp)
    unpack_step step_registerInit at hs with hg
    obtain ⟨hrev0, _, _, ha0, _⟩ := P.unregClean hg.1
    refine ⟨_, rfl, fun name => ?_⟩
    cases h name with
    | settled h _ _ => exact .settled (by simpa [hrev0] using h) rfl (by dsimp only; omega)
    | pending _ _ _ _ _ unapplied _ _ _ => omega
  · unpack_step step_renameCheck at hs; exact same (rows_silent written (by simp) (by simp))
  · unpack_step step_renameNoop at hs; exact same (rows_silent written (by simp) (by simp))
  · unpack_step step_renameBegin at hs with hg
    obtain ⟨_, ⟨_, hph0, hbr, _, _, _⟩, _, _, _, _, hlt⟩ := hg
    have hne := (rename_crash_audit_soundness_and_broken_lock hr).1 hph0 hbr
    cases written with
    | voided _ name _ _ _ => exact absurd name (by simp)
    | silent notBegin _ => exact absurd rfl notBegin
    | begun w _ rev hfresh hreceipt =>
      refine ⟨_, rfl, fun name => ?_⟩
      cases h name with
      | pending _ _ _ _ _ unapplied _ _ _ => exact absurd unapplied hne
      | settled h _ _ =>
        refine .pending log w rfl h rfl rfl hfresh (fun w' hw => ?_) rev
        obtain ⟨hm, hnv⟩ := mem_liveRenames.mp hw
        by_cases happ : renameAppliedTo (⟨name, x.renameRev⟩ : RenameDisk Nat) w'
        · exact hreceipt w' hm hnv happ.1 happ.2
        · rw [h.noOrphans w' hm happ] at hnv; cases hnv
  · obtain rfl := rows_silent written (by simp) (by simp)
    unpack_step (step_renameCommit p x hb) at hs with hg
    obtain ⟨_, _, _, ha1, harev⟩ := hg
    refine ⟨_, rfl, fun name => ?_⟩
    obtain ⟨before, w, rfl, h, hfresh, hrc, wrev⟩ := pendingOf ha1 name
    have hbound := hb.2.2.2
    have settled := (journal_commit h hfresh hrc (by dsimp only; omega) (by dsimp only; omega) name).1
    exact .settled (by simpa [harev] using settled) rfl (by dsimp only; decide)
  · obtain rfl := rows_silent written (by simp) (by simp)
    unpack_step step_renameFinish at hs with hg
    refine ⟨_, rfl, fun name => ?_⟩
    cases h name with
    | settled h _ closed => exact .settled (by simpa using h) rfl closed
    | pending _ _ _ _ _ unapplied _ _ _ => omega
  · unpack_step step_renameVoid at hs with hg
    cases written with
    | begun _ name _ _ _ => exact absurd name (by simp)
    | silent _ notVoid => exact absurd rfl notVoid
    | voided w' _ mem rev live =>
      refine ⟨_, rfl, fun name => ?_⟩
      have hatt := (P.attemptUnapplied hg.2.2.2).2.1
      have hbound := hb.2.2.2
      obtain ⟨before, w, rfl, hj, hfresh, hrc, wrev⟩ := pendingOf hg.2.2.2 name
      have hw : w' = w := by
        rcases List.mem_append.mp mem with mem | mem
        · have hv := hj.noOrphans w' mem fun happ => by have := happ.2; dsimp only at this; omega
          rw [voided_append_write, hv] at live
          cases live
        · simpa using mem
      subst hw
      have valid := (rename_crash_after_audit_append_keeps_records_valid hj.valid hfresh hrc
        (by dsimp only; omega) (by dsimp only; omega)).1
      have settled := journal_settle valid
      rw [pending_settles hj hfresh (by dsimp only; omega) (by omega)] at settled
      exact .settled settled rfl (by dsimp only; decide)
  · obtain rfl := rows_silent written (by simp) (by simp)
    unpack_step step_renameVoidFailed at hs with hg
    refine ⟨_, rfl, fun name => ?_⟩
    obtain ⟨before, w, rfl, h, hfresh, hrc, wrev⟩ := pendingOf hg.2.2.2 name
    exact .pending before w (by simp) h rfl hg.2.2.2 hfresh hrc wrev
  · exact absurd rfl ordinary
  · unpack_step step_checkApplied at hs; exact same (rows_silent written (by simp) (by simp))

theorem rename_rows_exist {p : Params} {x : PR} {log : List (RenameAuditLine Nat Nat Nat)}
    {e : Event} {s : State}
    (h : RenameJournal p x (⟨0, x.renameRev⟩ : RenameDisk Nat) log)
    (hs : step M p (enc x) e = some s) : ∃ rows, RenameRows x log e rows := by
  by_cases hbegin : e.name = "renameBegin"
  · obtain ⟨aid, hfresh⟩ := exists_fresh_attempt log
    obtain ⟨receipt, hrc⟩ := exists_not_mem ((renameWrites log).map RenameAuditWrite.receipt)
    exact ⟨_, .begun ⟨aid, x.renameRev + 1, receipt, 0⟩ hbegin rfl hfresh fun w' hw _ _ _ he =>
      hrc (List.mem_map.mpr ⟨w', mem_renameWrites.mpr hw, he⟩)⟩
  by_cases hvoid : e.name = "renameVoid"
  · have h1 : x.attempt = 1 := by
      rcases accepted_cases hs with
        rfl |
        ⟨_, _, _, _, _, _, _, _, _, _, _, _, rfl⟩ |
        ⟨_, _, _, rfl⟩ |
        ⟨_, _, _, _, _, _, _, _, _, _, _, rfl⟩ |
        rfl | rfl | rfl | rfl | rfl | ⟨_, rfl⟩
      all_goals first
        | (simp at hvoid; done)
        | (unpack_step step_renameVoid at hs with hg; exact hg.2.2.2)
    cases h with
    | settled _ _ closed => exact absurd h1 closed
    | pending before w split h rev _ hfresh _ wrev =>
      subst split
      exact ⟨_, .voided w hvoid (by simp) wrev
        (by rw [voided_append_write]; exact not_voided_of_fresh hfresh)⟩
  · exact ⟨_, .silent hbegin hvoid⟩

theorem rename_journal_recover {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {x : PR} {disk : RenameDisk Name}
    {known stored log' : List (RenameAuditLine ReceiptId AttemptId Payload)}
    (hr : Reachable M p (enc x)) (h : RenameJournal p x disk known)
    (read : RenameLogRead p disk known stored) (hsettle : settleRenameLog p disk stored = some log') :
    log' = startupVoidRenameLog p disk known ∧ RenameJournal p (recovered x) disk log' ∧
    (x.attempt = 1 → ∃ before w, known = before ++ [.write w] ∧ w.rev = x.attemptRev ∧
      log' = known ++ [.void w.attemptId]) := by
  have valid := rename_journal_recoverable hr h
  obtain ⟨hs, _, _, _, _, _, again⟩ := rename_startupVoidLog_sound_and_idempotent valid
  obtain rfl : startupVoidRenameLog p disk known = log' := by
    rcases read with rfl | rfl
    · exact Option.some.inj (hs.symm.trans hsettle)
    · exact Option.some.inj (again.symm.trans hsettle)
  have P := props_of_reach hr
  have hrev : disk.renameRev = x.renameRev := by cases h <;> assumption
  refine ⟨rfl, .settled (journal_settle valid) hrev ?_, fun h1 => ?_⟩
  · dsimp only [recovered]
    by_cases h1 : x.attempt = 1
    · have h3 : recoverAttempt x = 3 := by simp [recoverAttempt, h1, (P.attemptUnapplied h1).2.1]
      rw [h3]; decide
    · simp [recoverAttempt, h1]
  · cases h with
    | settled _ _ closed => exact absurd h1 closed
    | pending before w split h _ _ hfresh _ wrev =>
      subst split
      have hatt := (P.attemptUnapplied h1).2.1
      have hbound := (bounds_of_reach hr).2.2.2
      exact ⟨before, w, rfl, wrev, pending_settles h hfresh (by omega) (by omega)⟩

theorem rename_lost_row_not_read {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {known stored : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {row : RenameAuditLine ReceiptId AttemptId Payload} (written : row ∈ known) (lost : row ∉ stored) :
    ¬ RenameLogRead p disk known stored := by
  rintro (rfl | rfl)
  · exact lost written
  · exact lost (List.mem_append_left _ written)

theorem rename_journal_init (p : Params) (name : Nat) :
    let x : PR := ⟨false, 0, false, 0, 0, 0⟩
    RenameJournal p x (⟨name, x.renameRev⟩ : RenameDisk Nat) ([] : List (RenameAuditLine Nat Nat Nat)) :=
  .settled ⟨⟨Nat.zero_le _, (by intro w h; cases h), List.nodup_nil,
    List.nodup_nil, List.nodup_nil, (by intro r h; cases h)⟩, (by intro w h; cases h)⟩ rfl (by decide)

inductive JournalReachable (p : Params) : PR → List (RenameAuditLine Nat Nat Nat) → Prop where
  | init : JournalReachable p ⟨false, 0, false, 0, 0, 0⟩ []
  | step {x y : PR} {log rows : List (RenameAuditLine Nat Nat Nat)} {e : Event}
      (h : JournalReachable p x log) (ordinary : e.name ≠ "recoverOpen")
      (hs : KanderFormal.step M p (enc x) e = some (enc y)) (written : RenameRows x log e rows) :
      JournalReachable p y (log ++ rows)
  | recover {x : PR} {name : Nat} {log stored log' : List (RenameAuditLine Nat Nat Nat)}
      (h : JournalReachable p x log) (read : RenameLogRead p (⟨name, x.renameRev⟩ : RenameDisk Nat) log stored)
      (settled : settleRenameLog p (⟨name, x.renameRev⟩ : RenameDisk Nat) stored = some log') :
      JournalReachable p (recovered x) log'

theorem rename_reachable_records_valid {p : Params} {x : PR} {log : List (RenameAuditLine Nat Nat Nat)}
    (h : JournalReachable p x log) :
    Reachable M p (enc x) ∧ ∀ name : Nat, RenameJournal p x (⟨name, x.renameRev⟩ : RenameDisk Nat) log ∧
      RenameRecordsValid p (⟨name, x.renameRev⟩ : RenameDisk Nat) log ∧
      settleRenameLog p (⟨name, x.renameRev⟩ : RenameDisk Nat) log =
        some (startupVoidRenameLog p (⟨name, x.renameRev⟩ : RenameDisk Nat) log) := by
  suffices core : Reachable M p (enc x) ∧
      ∀ name : Nat, RenameJournal p x (⟨name, x.renameRev⟩ : RenameDisk Nat) log by
    refine ⟨core.1, fun name => ⟨core.2 name, ?_⟩⟩
    have valid := rename_journal_recoverable core.1 (core.2 name)
    exact ⟨valid, (rename_startupVoidLog_sound_and_idempotent valid).1⟩
  induction h with
  | init => exact ⟨.init, rename_journal_init p⟩
  | step _ ordinary hs written ih =>
    obtain ⟨y', hy, hj⟩ := rename_journal_step ih.1 ih.2 ordinary hs written
    cases enc_inj hy
    exact ⟨.step _ ih.1 hs, hj⟩
  | recover _ read settled ih =>
    rename_i x name log stored log' _
    refine ⟨(rename_recovered_settles ih.1).1.reachable ih.1, fun other => ?_⟩
    have valid := rename_journal_recoverable ih.1 (ih.2 other)
    have hlog := (rename_journal_recover ih.1 (ih.2 name) read settled).1
    have hother := (rename_journal_recover ih.1 (ih.2 other) (.inl rfl)
      (rename_startupVoidLog_sound_and_idempotent valid).1).2.1
    rw [hlog]
    exact hother

def audited : List Lean.Name := [
  ``rename_crash_after_audit_append_keeps_records_valid,
  ``journal_settle,
  ``journal_commit,
  ``rename_disk_committed_retry_replays_original,
  ``witness_rename_reused_attempt_refused,
  ``rename_journal_recoverable,
  ``rename_journal_step,
  ``rename_rows_exist,
  ``rename_journal_recover,
  ``rename_lost_row_not_read,
  ``rename_journal_init,
  ``rename_reachable_records_valid
]

end KanderFormal.Proofs.ProjectRenameJournal
