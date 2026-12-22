import KanderFormal.Proofs.ProjectBindingRecovery

namespace KanderFormal.Proofs.ProjectBindingJournal

open KanderFormal KanderFormal.Machines.ProjectBinding KanderFormal.Proofs.ProjectBinding
open KanderFormal.Proofs.ProjectBindingRecovery KanderFormal.Proofs.ProofKit KanderFormal.Proofs.AuditLogVoid

structure JournalSettled {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (p : Params) (disk : BindingDisk Remote)
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) : Prop where
  valid : BindingRecordsValid p disk log
  noOrphans : ∀ w, .write w ∈ log → ¬ bindingAppliedTo disk w →
    voidedBindingAttempts log w.attemptId = true

theorem receipts_unique_append {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {w : BindingAuditWrite ReceiptId AttemptId Payload}
    (unique : ((liveBindings log).map BindingAuditWrite.receipt).Nodup)
    (hfresh : FreshBindingAttempt log w.attemptId) (hreceipt : FreshBindingReceipt log w.receipt) :
    ((liveBindings (log ++ [.write w])).map BindingAuditWrite.receipt).Nodup := by
  have hlive : liveBindings (log ++ [.write w]) = liveBindings log ++ [w] := by
    unfold liveBindings
    simp only [voided_append_write]
    rw [filterWrites_append]
    exact congrArg _ (by simp [filterWrites, not_voided_of_fresh hfresh])
  rw [hlive, List.map_append, List.nodup_append]
  refine ⟨unique, by simp, ?_⟩
  intro a ha b hb heq
  obtain ⟨w', hw, rfl⟩ := List.mem_map.mp ha
  exact hreceipt w' hw (by simpa [heq] using hb)

theorem binding_crash_after_audit_append_keeps_records_valid {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {w : BindingAuditWrite ReceiptId AttemptId Payload}
    (valid : BindingRecordsValid p disk log) (hfresh : FreshBindingAttempt log w.attemptId)
    (hreceipt : FreshBindingReceipt log w.receipt)
    (hrev : w.rev = disk.bindingRev + 1) (hroom : disk.bindingRev < p "maxRev") :
    BindingRecordsValid p disk (log ++ [.write w]) ∧
      ∃ log', settleBindingLog p disk (log ++ [.write w]) = some log' ∧
        voidedBindingAttempts log' w.attemptId = true := by
  have hna : ¬ bindingAppliedTo disk w := fun h => by have := h.2; omega
  have hlive : liveAppliedBindings disk (log ++ [.write w]) = liveAppliedBindings disk log := by
    unfold liveAppliedBindings
    rw [filterWrites_append, filterWrites_eq_nil bindingAuditOps (log := [.write w]) (by
      intro w' h
      have : w' = w := by simpa using h
      subst this; simp [hna]), List.append_nil]
    apply filterWrites_congr
    intro w' _
    simp [voidedBindingAttempts, isVoided]
  have valid' : BindingRecordsValid p disk (log ++ [.write w]) := {
    diskValid := valid.diskValid
    diskBounded := valid.diskBounded
    logBounded := by
      intro w' h
      rcases List.mem_append.mp (mem_bindingWrites.mp h) with h | h
      · exact valid.logBounded w' (mem_bindingWrites.mpr h)
      · have : w' = w := by simpa using h
        subst this; omega
    attemptsUnique := by
      have hids : writeAttemptIds bindingAuditOps (log ++ [BindingAuditLine.write w]) =
          writeAttemptIds bindingAuditOps log ++ [w.attemptId] := by simp [writeAttemptIds]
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
  obtain ⟨settled, _, _, hun, _, _, _⟩ := binding_startupVoidLog_sound_and_idempotent valid'
  exact ⟨valid', _, settled, hun w (by simp) hna⟩

theorem journal_settle {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    (valid : BindingRecordsValid p disk log) :
    JournalSettled p disk (startupVoidBindingLog p disk log) := by
  obtain ⟨_, _, hmem, hun, _, valid', _⟩ := binding_startupVoidLog_sound_and_idempotent valid
  exact ⟨valid', fun w hw hna => hun w ((hmem w).mp hw) hna⟩

theorem journal_commit {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {w : BindingAuditWrite ReceiptId AttemptId Payload}
    (h : JournalSettled p disk log) (hfresh : FreshBindingAttempt log w.attemptId)
    (hreceipt : FreshBindingReceipt log w.receipt)
    (hrev : w.rev = disk.bindingRev + 1) (hroom : disk.bindingRev < p "maxRev")
    (remote : Remote) {kind : Nat} (bound : kind ≠ 0) (hkind : kind < 3) :
    JournalSettled p ⟨remote, kind, disk.bindingRev + 1⟩ (log ++ [.write w]) ∧
      voidedBindingAttempts (log ++ [.write w]) w.attemptId = false := by
  let disk1 : BindingDisk Remote := ⟨remote, kind, disk.bindingRev + 1⟩
  have hnv : voidedBindingAttempts (log ++ [.write w]) w.attemptId = false := by
    rw [voided_append_write]; exact not_voided_of_fresh hfresh
  have happ_w : bindingAppliedTo disk1 w := ⟨by omega, Nat.le_of_eq hrev⟩
  have hlive : liveAppliedBindings disk1 (log ++ [.write w]) = liveAppliedBindings disk log ++ [w] := by
    have hrow : filterWrites bindingAuditOps [BindingAuditLine.write w] (fun w' =>
        !voidedBindingAttempts (log ++ [.write w]) w'.attemptId && decide (bindingAppliedTo disk1 w')) =
        [w] := by
      have e : decide (bindingAppliedTo disk1 w) = true := decide_eq_true happ_w
      simp only [filterWrites, List.filterMap_cons, hnv, e]
      rfl
    unfold liveAppliedBindings
    rw [filterWrites_append, hrow]
    congr 1
    apply filterWrites_congr
    intro w' hline
    have hv1 := voided_append_write log w w'.attemptId
    by_cases happ : bindingAppliedTo disk w'
    · have happ1 : bindingAppliedTo disk1 w' := ⟨happ.1, Nat.le_succ_of_le happ.2⟩
      have e : decide (bindingAppliedTo disk w') = true := decide_eq_true happ
      have e1 : decide (bindingAppliedTo disk1 w') = true := decide_eq_true happ1
      simp only [hv1, e, e1]
    · have hv2 := h.noOrphans w' hline happ
      simp [hv1, hv2]
  refine ⟨⟨{
    diskValid := ⟨hkind, fun h0 => absurd h0 bound⟩
    diskBounded := hroom
    logBounded := ?_
    attemptsUnique := ?_
    receiptsUnique := ?_
    revisionsUnique := ?_
    historyComplete := ?_ }, ?_⟩, hnv⟩
  · intro w' hw
    rcases List.mem_append.mp (mem_bindingWrites.mp hw) with hw | hw
    · exact h.valid.logBounded w' (mem_bindingWrites.mpr hw)
    · have : w' = w := by simpa using hw
      subst this; omega
  · have hids : writeAttemptIds bindingAuditOps (log ++ [BindingAuditLine.write w]) =
        writeAttemptIds bindingAuditOps log ++ [w.attemptId] := by simp [writeAttemptIds]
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
    have hle := (mem_liveAppliedBindings.mp hw).2.2.2
    have : b = w.rev := by simpa using hb
    omega
  · intro r hr
    rw [hlive, List.map_append, List.mem_append]
    rcases Nat.lt_or_ge r disk.bindingRev with hlt | hge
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

theorem binding_disk_committed_retry_replays_original
    {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq Remote] [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk disk' : BindingDisk Remote}
    {log log' : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {req : PendingBindingReq Remote ReceiptId AttemptId Payload} {payload : Payload} {commits : Nat}
    (hset : settlePendingBinding p disk log req = (.committed payload, disk', log', commits)) :
    (BindingRecordsValid p disk log ∧ FreshBindingAttempt log req.newAttemptId ∧
      req.targetRemote ≠ disk.remote ∧ bindingRealRebindAllowed p disk req) ∧
    (payload = req.newPayload ∧ commits = 1 ∧
      disk' = ⟨req.targetRemote, req.targetKind, disk.bindingRev + 1⟩ ∧
      log' = startupVoidBindingLog p disk log ++
        [.write ⟨req.newAttemptId, disk.bindingRev + 1, req.receipt, req.newPayload⟩]) ∧
    BindingRecordsValid p disk' log' ∧
    settlePendingBinding p disk' log' req =
      (.replayed req.newPayload, disk', startupVoidBindingLog p disk' log', 0) := by
  have valid : BindingRecordsValid p disk log := by
    apply Classical.byContradiction; intro h
    rw [binding_invalid_records_refused.2 h req] at hset; cases hset
  have hnoapp : ∀ w, .write w ∈ log → voidedBindingAttempts log w.attemptId = false →
      w.receipt = req.receipt → ¬ bindingAppliedTo disk w := by
    intro w hw hnv hrec happ
    rw [(binding_disk_pending_applied_replays_original_no_dup valid hw hnv happ hrec).2] at hset
    cases hset
  obtain ⟨_, _, hnoop, hcommit, hrefused⟩ := binding_disk_pending_unapplied_voided_and_guarded valid hnoapp
  have accepted : ¬ (¬ bindingRequestValid disk req ∨ ¬ req.scanStatus < 3 ∨
      (req.targetRemote ≠ disk.remote ∧
        ¬ (bindingRealRebindAllowed p disk req ∧ FreshBindingAttempt log req.newAttemptId))) := by
    intro h; rw [hrefused h] at hset; cases hset
  have hreq : bindingRequestValid disk req := Classical.byContradiction fun h => accepted (.inl h)
  have hss : req.scanStatus < 3 := Classical.byContradiction fun h => accepted (.inr (.inl h))
  have hne : req.targetRemote ≠ disk.remote := by
    intro h; rw [hnoop ⟨h, hss, hreq⟩] at hset; cases hset
  obtain ⟨hok, hfresh⟩ : bindingRealRebindAllowed p disk req ∧ FreshBindingAttempt log req.newAttemptId :=
    Classical.byContradiction fun h => accepted (.inr (.inr ⟨hne, h⟩))
  rw [hcommit ⟨hne, hok, hfresh⟩] at hset
  obtain ⟨rfl, rfl, rfl, rfl⟩ : req.newPayload = payload ∧
      (⟨req.targetRemote, req.targetKind, disk.bindingRev + 1⟩ : BindingDisk Remote) = disk' ∧
      startupVoidBindingLog p disk log ++
        [.write ⟨req.newAttemptId, disk.bindingRev + 1, req.receipt, req.newPayload⟩] = log' ∧
      1 = commits := by
    simpa using hset
  let row : BindingAuditWrite ReceiptId AttemptId Payload :=
    ⟨req.newAttemptId, disk.bindingRev + 1, req.receipt, req.newPayload⟩
  have hsettled := journal_settle valid
  have hreceipt : FreshBindingReceipt (startupVoidBindingLog p disk log) row.receipt := by
    intro w hw hrec
    have happ : bindingAppliedTo disk w := by
      apply Classical.byContradiction; intro h
      obtain ⟨hm, hnv⟩ := mem_liveBindings.mp hw
      rw [hsettled.noOrphans w hm h] at hnv; cases hnv
    obtain ⟨hm, hnv⟩ := mem_liveBindings.mp ((live_settled valid).subset hw)
    exact hnoapp w hm hnv hrec happ
  have ⟨_, htk, _, _, _, hlt⟩ := hok
  obtain ⟨settled, hrow_nv⟩ := journal_commit (w := row) hsettled
    (fresh_settled.mpr hfresh) hreceipt rfl hlt req.targetRemote
    (kind := req.targetKind) (by omega) (by omega)
  exact ⟨⟨valid, hfresh, hne, hok⟩, ⟨rfl, rfl, rfl, rfl⟩, settled.valid,
    (binding_disk_pending_applied_replays_original_no_dup (w0 := row) (req := req)
      settled.valid (by simp [row]) hrow_nv ⟨Nat.succ_pos _, Nat.le_refl _⟩ rfl).2⟩

theorem witness_binding_reused_attempt_refused :
    let p : Params := fun _ => 2
    let disk : BindingDisk Nat := ⟨10, 1, 1⟩
    let log : List (BindingAuditLine Nat Nat Nat) := [.write ⟨1, 1, 9, 100⟩]
    let req (aid : Nat) : PendingBindingReq Nat Nat Nat Nat :=
      ⟨10, 10, 20, 1, true, true, 0, false, false, false, false, true, aid, 200, 300⟩
    let disk' : BindingDisk Nat := ⟨20, 1, 2⟩
    let log' : List (BindingAuditLine Nat Nat Nat) := log ++ [.write ⟨2, 2, 10, 200⟩]
    settlePendingBinding p disk log (req 1) = (.refused, disk, log, 0) ∧
    settlePendingBinding p disk log (req 2) = (.committed 200, disk', log', 1) ∧
    BindingRecordsValid p disk' log' ∧
    settlePendingBinding p disk' log' (req 2) = (.replayed 200, disk', log', 0) ∧
    settleBindingLog p disk' (log ++ [.write ⟨1, 2, 10, 200⟩]) = none := by
  intro p disk log req disk' log'
  exact ⟨by decide, by decide, by decide, by decide, by decide⟩

private theorem pending_settles {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {before : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {w : BindingAuditWrite ReceiptId AttemptId Payload}
    (h : JournalSettled p disk before) (hfresh : FreshBindingAttempt before w.attemptId)
    (hrev : w.rev = disk.bindingRev + 1) (hw : w.rev ≤ p "maxRev") :
    startupVoidBindingLog p disk (before ++ [.write w]) =
      before ++ [.write w] ++ [.void w.attemptId] := by
  have kernel : ∀ w' : BindingAuditWrite ReceiptId AttemptId Payload, w'.rev ≤ p "maxRev" →
      (decideBindingAuditVoidKernel p disk w' = true ↔ ¬ bindingAppliedTo disk w') := by
    intro w' h'
    obtain ⟨_, _, _, _, _, _, _, _, hk⟩ :=
      binding_disk_recoverOpen_classifies_exact (disk := disk) (w := w') h.valid.diskValid h.valid.diskBounded h'
    exact hk
  have old : newVoidLines bindingAuditOps (decideBindingAuditVoidKernel p disk) (before ++ [.write w]) =
      [.void w.attemptId] := by
    unfold newVoidLines
    rw [List.filterMap_append]
    have join : ∀ {a b c : List (BindingAuditLine ReceiptId AttemptId Payload)},
        a = [] → b = c → a ++ b = c := by rintro _ _ _ rfl rfl; rfl
    refine join (List.filterMap_eq_nil_iff.mpr ?_) ?_
    · intro line hline
      cases line with
      | void _ => rfl
      | write w' =>
        by_cases happ : bindingAppliedTo disk w'
        · have hk : decideBindingAuditVoidKernel p disk w' = false := by
            cases hk : decideBindingAuditVoidKernel p disk w'
            · rfl
            · exact absurd happ ((kernel w' (h.valid.logBounded w' (mem_bindingWrites.mpr hline))).mp hk)
          simp [hk]
        · have hv : isVoided bindingAuditOps (before ++ [.write w]) w'.attemptId = true :=
            (voided_append_write before w w'.attemptId).trans (h.noOrphans w' hline happ)
          simp [hv]
    · have hv : isVoided bindingAuditOps (before ++ [.write w]) w.attemptId = false :=
        (voided_append_write before w w.attemptId).trans (not_voided_of_fresh hfresh)
      have hk : decideBindingAuditVoidKernel p disk w = true :=
        (kernel w hw).mpr fun happ => by have := happ.2; omega
      simp [hv, hk]
  exact congrArg (before ++ [.write w] ++ ·) old

inductive BindingJournal {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (p : Params) (x : PB) (disk : BindingDisk Remote)
    (log : List (BindingAuditLine ReceiptId AttemptId Payload)) : Prop where
  | settled (h : JournalSettled p disk log) (rev : disk.bindingRev = x.bindingRev)
      (kind : disk.kind = x.kind) (closed : x.attempt ≠ 1) : BindingJournal p x disk log
  | pending (before : List (BindingAuditLine ReceiptId AttemptId Payload))
      (w : BindingAuditWrite ReceiptId AttemptId Payload) (split : log = before ++ [.write w])
      (h : JournalSettled p disk before) (rev : disk.bindingRev = x.bindingRev)
      (kind : disk.kind = x.kind) (unapplied : x.attempt = 1)
      (hfresh : FreshBindingAttempt before w.attemptId)
      (hreceipt : FreshBindingReceipt before w.receipt) (wrev : w.rev = x.attemptRev) :
      BindingJournal p x disk log

def diskOf (x : PB) (remote : Nat) : BindingDisk Nat := ⟨remote, x.kind, x.bindingRev⟩

def BindingLogRead {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (p : Params) (disk : BindingDisk Remote)
    (known stored : List (BindingAuditLine ReceiptId AttemptId Payload)) : Prop :=
  stored = known ∨ stored = startupVoidBindingLog p disk known

inductive BindingRows (x : PB) (log : List (BindingAuditLine Nat Nat Nat)) (e : Event) :
    List (BindingAuditLine Nat Nat Nat) → Prop where
  | begun (w : BindingAuditWrite Nat Nat Nat) (name : e.name = "rebindBegin")
      (rev : w.rev = x.bindingRev + 1) (hfresh : FreshBindingAttempt log w.attemptId)
      (hreceipt : ∀ w', .write w' ∈ log → voidedBindingAttempts log w'.attemptId = false →
        0 < w'.rev → w'.rev ≤ x.bindingRev → w'.receipt ≠ w.receipt) : BindingRows x log e [.write w]
  | voided (w : BindingAuditWrite Nat Nat Nat) (name : e.name = "rebindVoid")
      (written : .write w ∈ log) (rev : w.rev = x.attemptRev)
      (live : voidedBindingAttempts log w.attemptId = false) : BindingRows x log e [.void w.attemptId]
  | silent (notBegin : e.name ≠ "rebindBegin") (notVoid : e.name ≠ "rebindVoid") : BindingRows x log e []

theorem binding_journal_recoverable {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {x : PB} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    (hr : Reachable M p (enc x)) (h : BindingJournal p x disk log) : BindingRecordsValid p disk log := by
  cases h with
  | settled h _ _ _ => exact h.valid
  | pending before w split h rev _ unapplied hfresh hreceipt wrev =>
    subst split
    have hatt := ((props_of_reach hr).attemptUnapplied unapplied).2.2.1
    have hbound := (bounds_of_reach hr).2.2.2.2.2.1
    exact (binding_crash_after_audit_append_keeps_records_valid h.valid hfresh hreceipt (by omega) (by omega)).1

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

private theorem exists_fresh_attempt (log : List (BindingAuditLine Nat Nat Nat)) :
    ∃ aid, FreshBindingAttempt log aid := by
  obtain ⟨n, hn⟩ := exists_not_mem (log.map bindingLineAttempt)
  exact ⟨n, freshBindingAttempt_iff.mp hn⟩

private theorem rows_silent {x : PB} {log rows : List (BindingAuditLine Nat Nat Nat)} {e : Event}
    (h : BindingRows x log e rows) (notBegin : e.name ≠ "rebindBegin") (notVoid : e.name ≠ "rebindVoid") :
    rows = [] := by
  cases h with
  | begun _ name _ _ _ => exact absurd name notBegin
  | voided _ name _ _ _ => exact absurd name notVoid
  | silent _ _ => rfl

private theorem settled_at_zero {p : Params} {disk disk' : BindingDisk Nat}
    {log : List (BindingAuditLine Nat Nat Nat)} (h : JournalSettled p disk log)
    (rev : disk'.bindingRev = disk.bindingRev) (valid : disk'.Valid) : JournalSettled p disk' log := by
  obtain ⟨_, _, r⟩ := disk
  obtain ⟨_, _, r'⟩ := disk'
  obtain rfl : r' = r := rev
  exact ⟨⟨valid, h.valid.diskBounded, h.valid.logBounded, h.valid.attemptsUnique, h.valid.receiptsUnique,
    h.valid.revisionsUnique, h.valid.historyComplete⟩, h.noOrphans⟩

theorem binding_journal_step {p : Params} {x : PB}
    {log rows : List (BindingAuditLine Nat Nat Nat)} {e : Event} {s : State}
    (hr : Reachable M p (enc x)) (h : ∀ remote, BindingJournal p x (diskOf x remote) log)
    (ordinary : e.name ≠ "recoverOpen") (hs : step M p (enc x) e = some s)
    (written : BindingRows x log e rows) :
    ∃ y : PB, s = enc y ∧ ∀ remote, BindingJournal p y (diskOf y remote) (log ++ rows) := by
  have P := props_of_reach hr
  have hb := bounds_of_reach hr
  have hreach : Reachable M p s := .step _ hr hs
  have moved : ∀ y : PB, s = enc y → rows = [] → y.bindingRev = x.bindingRev → x.attempt ≠ 1 →
      y.attempt ≠ 1 → ∃ y : PB, s = enc y ∧ ∀ remote, BindingJournal p y (diskOf y remote) (log ++ rows) := by
    intro y hy hrows hrev hx hy1
    subst hrows
    refine ⟨y, hy, fun remote => ?_⟩
    have hv : (diskOf y remote).Valid :=
      ⟨(bounds_of_reach (hy ▸ hreach)).1, fun h0 => ((props_of_reach (hy ▸ hreach)).unboundClean h0).1⟩
    cases h remote with
    | settled h _ _ _ => exact .settled (by simpa using settled_at_zero h hrev hv) rfl rfl hy1
    | pending _ _ _ _ _ _ unapplied _ _ _ => exact absurd unapplied hx
  have same : rows = [] → ∃ y : PB, enc x = enc y ∧
      ∀ remote, BindingJournal p y (diskOf y remote) (log ++ rows) := by
    rintro rfl; exact ⟨x, rfl, by simpa using h⟩
  have pendingOf : x.attempt = 1 → ∀ remote, ∃ before w, log = before ++ [.write w] ∧
      JournalSettled p (diskOf x remote) before ∧ FreshBindingAttempt before w.attemptId ∧
      FreshBindingReceipt before w.receipt ∧ w.rev = x.attemptRev := by
    intro h1 remote
    cases h remote with
    | settled _ _ _ closed => exact absurd h1 closed
    | pending before w split h _ _ _ hf hrc wrev => exact ⟨before, w, split, h, hf, hrc, wrev⟩
  rcases accepted_cases hs with
    ⟨nv, rv, lv, mv, ml, hr_, hl, cl, un, ic, do_, rfl⟩ |
    ⟨ml, rr, rl, ss, hc, hi_, hso, hsch, hrr, hrl, hss, rfl⟩ |
    ⟨cl, rfl⟩ | rfl |
    ⟨cv, tv, em, st, ss, hc, hi_, hso, hsch, rm, hss, rfl⟩ |
    ⟨cv, tv, em, rfl⟩ |
    ⟨tk, cv, tv, em, ss, hc, hi_, hso, hsch, rm, htk, hss, rfl⟩ |
    rfl | rfl | rfl | rfl | rfl | ⟨rm, rfl⟩ | ⟨sh, rfl⟩
  · have hrows := rows_silent written (by simp) (by simp)
    unpack_step step_registerNew at hs with hg
    obtain ⟨_, hr0, _, _, _, ha0, _, _⟩ := P.unregClean hg.1
    exact moved _ rfl hrows (by simp [hr0]) (by omega) (by dsimp only; omega)
  · have hrows := rows_silent written (by simp) (by simp)
    by_cases h1 : x.attempt = 1
    · unpack_step (step_registerExisting p x hb) at hs with hg
      subst hrows
      refine ⟨_, rfl, fun remote => ?_⟩
      obtain ⟨before, w, rfl, hj, hfresh, hrc, wrev⟩ := pendingOf h1 remote
      exact .pending before w (by simp) hj rfl rfl h1 hfresh hrc wrev
    · unpack_step (step_registerExisting p x hb) at hs with hg
      exact moved _ rfl hrows rfl h1 h1
  · have hrows := rows_silent written (by simp) (by simp)
    unpack_step (step_commitFirstBind p x hb) at hs with hg
    obtain ⟨_, _, ha0, _⟩ := P.unboundClean hg.2.2.1
    exact moved _ rfl hrows rfl (by omega) (by dsimp only; omega)
  · have hrows := rows_silent written (by simp) (by simp)
    unpack_step step_rollbackFirstBind at hs with hg
    obtain ⟨_, _, ha0, _⟩ := P.unboundClean hg.2.2
    exact moved _ rfl hrows rfl (by omega) (by dsimp only; omega)
  · unpack_step step_rebindCheck at hs; exact same (rows_silent written (by simp) (by simp))
  · have hrows := rows_silent written (by simp) (by simp)
    unpack_step step_rebindNoop at hs with hg
    have hne := (binding_crash_audit_soundness_and_broken_lock hr).1 hg.2.1 hg.2.2.1
    exact moved _ rfl hrows rfl hne hne
  · unpack_step step_rebindBegin at hs with hg
    obtain ⟨_, _, _, hph0, hbr, _⟩ := hg
    have hne := (binding_crash_audit_soundness_and_broken_lock hr).1 hph0 hbr
    cases written with
    | voided _ name _ _ _ => exact absurd name (by simp)
    | silent notBegin _ => exact absurd rfl notBegin
    | begun w _ rev hfresh hreceipt =>
      refine ⟨_, rfl, fun remote => ?_⟩
      cases h remote with
      | pending _ _ _ _ _ _ unapplied _ _ _ => exact absurd unapplied hne
      | settled h _ _ _ =>
        refine .pending log w rfl h rfl rfl rfl hfresh (fun w' hw => ?_) rev
        obtain ⟨hm, hnv⟩ := mem_liveBindings.mp hw
        by_cases happ : bindingAppliedTo (diskOf x remote) w'
        · exact hreceipt w' hm hnv happ.1 happ.2
        · rw [h.noOrphans w' hm happ] at hnv; cases hnv
  · obtain rfl := rows_silent written (by simp) (by simp)
    unpack_step (step_rebindCommit p x hb) at hs with hg
    obtain ⟨_, _, _, _, hpkne, ha1, harev⟩ := hg
    refine ⟨_, rfl, fun remote => ?_⟩
    obtain ⟨before, w, rfl, h, hfresh, hrc, wrev⟩ := pendingOf ha1 remote
    have hbound := hb.2.2.2.2.2.1
    have settled := (journal_commit h hfresh hrc (by dsimp only [diskOf]; omega)
      (by dsimp only [diskOf]; omega) remote hpkne hb.2.2.2.1).1
    exact .settled (by simpa [diskOf, harev] using settled) rfl rfl (by dsimp only; decide)
  · have hrows := rows_silent written (by simp) (by simp)
    unpack_step step_rebindFinish at hs with hg
    have ha2 := (P.phaseRebindReplaced hg.2.1).2.2.2.2.1
    exact moved _ rfl hrows rfl (by omega) (by dsimp only; omega)
  · unpack_step step_rebindVoid at hs with hg
    cases written with
    | begun _ name _ _ _ => exact absurd name (by simp)
    | silent _ notVoid => exact absurd rfl notVoid
    | voided w' _ mem rev live =>
      refine ⟨_, rfl, fun remote => ?_⟩
      have hatt := (P.attemptUnapplied hg.2.2.2).2.2.1
      have hbound := hb.2.2.2.2.2.1
      obtain ⟨before, w, rfl, hj, hfresh, hrc, wrev⟩ := pendingOf hg.2.2.2 remote
      have hw : w' = w := by
        rcases List.mem_append.mp mem with mem | mem
        · have hv := hj.noOrphans w' mem fun happ => by have := happ.2; dsimp only [diskOf] at this; omega
          rw [voided_append_write, hv] at live
          cases live
        · simpa using mem
      subst hw
      have valid := (binding_crash_after_audit_append_keeps_records_valid hj.valid hfresh hrc
        (by dsimp only [diskOf]; omega) (by dsimp only [diskOf]; omega)).1
      have settled := journal_settle valid
      rw [pending_settles hj hfresh (by dsimp only [diskOf]; omega) (by omega)] at settled
      exact .settled settled rfl rfl (by dsimp only; decide)
  · obtain rfl := rows_silent written (by simp) (by simp)
    unpack_step step_rebindVoidFailed at hs with hg
    refine ⟨_, rfl, fun remote => ?_⟩
    obtain ⟨before, w, rfl, h, hfresh, hrc, wrev⟩ := pendingOf hg.2.2.2 remote
    exact .pending before w (by simp) h rfl rfl hg.2.2.2 hfresh hrc wrev
  · exact absurd rfl ordinary
  · unpack_step step_checkApplied at hs; exact same (rows_silent written (by simp) (by simp))
  · unpack_step step_allowStartHost at hs; exact same (rows_silent written (by simp) (by simp))

theorem binding_rows_exist {p : Params} {x : PB} {log : List (BindingAuditLine Nat Nat Nat)}
    {e : Event} {s : State} (h : BindingJournal p x (diskOf x 0) log)
    (hs : step M p (enc x) e = some s) : ∃ rows, BindingRows x log e rows := by
  by_cases hbegin : e.name = "rebindBegin"
  · obtain ⟨aid, hfresh⟩ := exists_fresh_attempt log
    obtain ⟨receipt, hrc⟩ := exists_not_mem ((bindingWrites log).map BindingAuditWrite.receipt)
    exact ⟨_, .begun ⟨aid, x.bindingRev + 1, receipt, 0⟩ hbegin rfl hfresh fun w' hw _ _ _ he =>
      hrc (List.mem_map.mpr ⟨w', mem_bindingWrites.mpr hw, he⟩)⟩
  by_cases hvoid : e.name = "rebindVoid"
  · have h1 : x.attempt = 1 := by
      rcases accepted_cases hs with
        ⟨_, _, _, _, _, _, _, _, _, _, _, rfl⟩ |
        ⟨_, _, _, _, _, _, _, _, _, _, _, rfl⟩ |
        ⟨_, rfl⟩ | rfl |
        ⟨_, _, _, _, _, _, _, _, _, _, _, rfl⟩ |
        ⟨_, _, _, rfl⟩ |
        ⟨_, _, _, _, _, _, _, _, _, _, _, _, rfl⟩ |
        rfl | rfl | rfl | rfl | rfl | ⟨_, rfl⟩ | ⟨_, rfl⟩
      all_goals first
        | (simp at hvoid; done)
        | (unpack_step step_rebindVoid at hs with hg; exact hg.2.2.2)
    cases h with
    | settled _ _ _ closed => exact absurd h1 closed
    | pending before w split h rev _ _ hfresh _ wrev =>
      subst split
      exact ⟨_, .voided w hvoid (by simp) wrev
        (by rw [voided_append_write]; exact not_voided_of_fresh hfresh)⟩
  · exact ⟨_, .silent hbegin hvoid⟩

theorem binding_journal_recover {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {x : PB} {disk : BindingDisk Remote}
    {known stored log' : List (BindingAuditLine ReceiptId AttemptId Payload)}
    (hr : Reachable M p (enc x)) (h : BindingJournal p x disk known)
    (read : BindingLogRead p disk known stored) (hsettle : settleBindingLog p disk stored = some log') :
    log' = startupVoidBindingLog p disk known ∧ BindingJournal p (recovered x) disk log' ∧
    (x.attempt = 1 → ∃ before w, known = before ++ [.write w] ∧ w.rev = x.attemptRev ∧
      log' = known ++ [.void w.attemptId]) := by
  have valid := binding_journal_recoverable hr h
  obtain ⟨hs, _, _, _, _, _, again⟩ := binding_startupVoidLog_sound_and_idempotent valid
  obtain rfl : startupVoidBindingLog p disk known = log' := by
    rcases read with rfl | rfl
    · exact Option.some.inj (hs.symm.trans hsettle)
    · exact Option.some.inj (again.symm.trans hsettle)
  have P := props_of_reach hr
  have hrev : disk.bindingRev = x.bindingRev := by cases h <;> assumption
  have hkind : disk.kind = x.kind := by cases h <;> assumption
  refine ⟨rfl, .settled (journal_settle valid) hrev hkind ?_, fun h1 => ?_⟩
  · dsimp only [recovered]
    by_cases h1 : x.attempt = 1
    · have h3 : recoverAttempt x = 3 := by simp [recoverAttempt, h1, (P.attemptUnapplied h1).2.2.1]
      rw [h3]; decide
    · simp [recoverAttempt, h1]
  · cases h with
    | settled _ _ _ closed => exact absurd h1 closed
    | pending before w split h _ _ _ hfresh _ wrev =>
      subst split
      have hatt := (P.attemptUnapplied h1).2.2.1
      have hbound := (bounds_of_reach hr).2.2.2.2.2.1
      exact ⟨before, w, rfl, wrev, pending_settles h hfresh (by omega) (by omega)⟩

theorem binding_lost_row_not_read {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {known stored : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {row : BindingAuditLine ReceiptId AttemptId Payload} (written : row ∈ known) (lost : row ∉ stored) :
    ¬ BindingLogRead p disk known stored := by
  rintro (rfl | rfl)
  · exact lost written
  · exact lost (List.mem_append_left _ written)

theorem binding_journal_init (p : Params) (remote : Nat) :
    let x : PB := ⟨false, 0, 0, false, 0, 0, 0, 0, 0⟩
    BindingJournal p x (diskOf x remote) ([] : List (BindingAuditLine Nat Nat Nat)) :=
  .settled ⟨⟨⟨Nat.zero_lt_succ _, fun _ => rfl⟩, Nat.zero_le _, (by intro w h; cases h), List.nodup_nil,
    List.nodup_nil, List.nodup_nil, (by intro r h; cases h)⟩, (by intro w h; cases h)⟩ rfl rfl (by decide)

inductive JournalReachable (p : Params) : PB → List (BindingAuditLine Nat Nat Nat) → Prop where
  | init : JournalReachable p ⟨false, 0, 0, false, 0, 0, 0, 0, 0⟩ []
  | step {x y : PB} {log rows : List (BindingAuditLine Nat Nat Nat)} {e : Event}
      (h : JournalReachable p x log) (ordinary : e.name ≠ "recoverOpen")
      (hs : KanderFormal.step M p (enc x) e = some (enc y)) (written : BindingRows x log e rows) :
      JournalReachable p y (log ++ rows)
  | recover {x : PB} {remote : Nat} {log stored log' : List (BindingAuditLine Nat Nat Nat)}
      (h : JournalReachable p x log) (read : BindingLogRead p (diskOf x remote) log stored)
      (settled : settleBindingLog p (diskOf x remote) stored = some log') :
      JournalReachable p (recovered x) log'

theorem binding_reachable_records_valid {p : Params} {x : PB} {log : List (BindingAuditLine Nat Nat Nat)}
    (h : JournalReachable p x log) :
    Reachable M p (enc x) ∧ ∀ remote, BindingJournal p x (diskOf x remote) log ∧
      BindingRecordsValid p (diskOf x remote) log ∧
      settleBindingLog p (diskOf x remote) log = some (startupVoidBindingLog p (diskOf x remote) log) := by
  suffices core : Reachable M p (enc x) ∧ ∀ remote, BindingJournal p x (diskOf x remote) log by
    refine ⟨core.1, fun remote => ⟨core.2 remote, ?_⟩⟩
    have valid := binding_journal_recoverable core.1 (core.2 remote)
    exact ⟨valid, (binding_startupVoidLog_sound_and_idempotent valid).1⟩
  induction h with
  | init => exact ⟨.init, binding_journal_init p⟩
  | step _ ordinary hs written ih =>
    obtain ⟨y', hy, hj⟩ := binding_journal_step ih.1 ih.2 ordinary hs written
    cases enc_inj hy
    exact ⟨.step _ ih.1 hs, hj⟩
  | recover _ read settled ih =>
    rename_i x remote log stored log' _
    refine ⟨(binding_recovered_settles ih.1).1.reachable ih.1, fun other => ?_⟩
    have valid := binding_journal_recoverable ih.1 (ih.2 other)
    have hlog := (binding_journal_recover ih.1 (ih.2 remote) read settled).1
    have hother := (binding_journal_recover ih.1 (ih.2 other) (.inl rfl)
      (binding_startupVoidLog_sound_and_idempotent valid).1).2.1
    rw [hlog]
    exact hother

def audited : List Lean.Name := [
  ``binding_crash_after_audit_append_keeps_records_valid,
  ``journal_settle,
  ``journal_commit,
  ``binding_disk_committed_retry_replays_original,
  ``witness_binding_reused_attempt_refused,
  ``binding_journal_recoverable,
  ``binding_journal_step,
  ``binding_rows_exist,
  ``binding_journal_recover,
  ``binding_lost_row_not_read,
  ``binding_journal_init,
  ``binding_reachable_records_valid
]

end KanderFormal.Proofs.ProjectBindingJournal
