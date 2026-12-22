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

def FreshRenameReceipt {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (disk : RenameDisk Name) (log : List (RenameAuditLine ReceiptId AttemptId Payload))
    (receipt : ReceiptId) : Prop :=
  ∀ w ∈ liveAppliedRenames disk log, w.receipt ≠ receipt

def RenameAttemptRecorded {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (x : PR) (log : List (RenameAuditLine ReceiptId AttemptId Payload)) : Prop :=
  x.attempt ≠ 0 → ∃ w, .write w ∈ log ∧ w.rev = x.attemptRev ∧
    (x.attempt = 2 → voidedRenameAttempts log w.attemptId = false)

private theorem voided_append_write {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (log : List (RenameAuditLine ReceiptId AttemptId Payload))
    (w : RenameAuditWrite ReceiptId AttemptId Payload) (aid : AttemptId) :
    voidedRenameAttempts (log ++ [.write w]) aid = voidedRenameAttempts log aid := by
  simp [voidedRenameAttempts, isVoided]

private theorem not_voided_of_fresh {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)} {aid : AttemptId}
    (h : FreshRenameAttempt log aid) : voidedRenameAttempts log aid = false := by
  cases hv : voidedRenameAttempts log aid
  · rfl
  · exfalso
    rw [voidedRenameAttempts, isVoided, List.any_eq_true] at hv
    obtain ⟨line, hline, hmatch⟩ := hv
    cases line with
    | write w => simp at hmatch
    | void a =>
      have : a = aid := by simpa using hmatch
      subst this
      exact h.1 hline

theorem journal_settle {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    (valid : RenameRecordsValid p disk log) :
    JournalSettled p disk (startupVoidRenameLog p disk log) := by
  obtain ⟨_, _, hmem, hun, _, valid', _⟩ := rename_startupVoidLog_sound_and_idempotent valid
  exact ⟨valid', fun w hw hna => hun w ((hmem w).mp hw) hna⟩

private theorem fresh_after_settle {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)} {aid : AttemptId}
    (h : FreshRenameAttempt log aid) : FreshRenameAttempt (startupVoidRenameLog p disk log) aid := by
  have hnew : ∀ line ∈ newVoidLines renameAuditOps (decideRenameAuditVoidKernel p disk) log,
      ∃ w, .write w ∈ log ∧ line = .void w.attemptId := by
    intro line hline
    rw [newVoidLines, List.mem_filterMap] at hline
    obtain ⟨source, hs, hmap⟩ := hline
    cases source with
    | void _ => simp at hmap
    | write w =>
      simp only at hmap
      split at hmap
      · exact ⟨w, hs, (Option.some.inj hmap).symm⟩
      · cases hmap
  refine ⟨fun hv => ?_, fun w hw => ?_⟩
  · rcases List.mem_append.mp hv with hv | hv
    · exact h.1 hv
    · obtain ⟨w, hw, he⟩ := hnew _ hv
      cases he
      exact h.2 w hw rfl
  · rcases List.mem_append.mp hw with hw | hw
    · exact h.2 w hw
    · obtain ⟨_, _, he⟩ := hnew _ hw; cases he

theorem journal_commit {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    {w : RenameAuditWrite ReceiptId AttemptId Payload}
    (h : JournalSettled p disk log) (hfresh : FreshRenameAttempt log w.attemptId)
    (hreceipt : FreshRenameReceipt disk log w.receipt)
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
    have hsplit : liveAppliedRenames disk1 (log ++ [.write w]) =
        filterWrites renameAuditOps log (fun w' =>
          !voidedRenameAttempts (log ++ [.write w]) w'.attemptId &&
            decide (renameAppliedTo disk1 w')) ++ [w] := by
      rw [← hrow]; exact List.filterMap_append
    rw [hsplit]
    congr 1
    apply filterMap_congr_mem
    intro line hline
    cases line with
    | void _ => rfl
    | write w' =>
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
  · rw [hlive, List.map_append, List.nodup_append]
    refine ⟨h.valid.receiptsUnique, by simp, ?_⟩
    intro a ha b hb heq
    obtain ⟨w', hw, rfl⟩ := List.mem_map.mp ha
    exact hreceipt w' hw (by simpa [heq] using hb)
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
    {req : PendingRenameReq Name ReceiptId AttemptId Payload}
    (valid : RenameRecordsValid p disk log)
    (hnoapp : ∀ w, .write w ∈ log → voidedRenameAttempts log w.attemptId = false →
      w.receipt = req.receipt → ¬ renameAppliedTo disk w)
    (hfresh : FreshRenameAttempt log req.newAttemptId)
    (hne : req.newName ≠ disk.name) (hok : realRenameAllowed p disk req)
    (hset : settlePendingRename p disk log req = (.committed req.newPayload, disk', log', 1)) :
    disk' = ⟨req.newName, disk.renameRev + 1⟩ ∧
    RenameRecordsValid p disk' log' ∧
    settlePendingRename p disk' log' req =
      (.replayed req.newPayload, disk', startupVoidRenameLog p disk' log', 0) := by
  have hcommit := (rename_disk_pending_unapplied_voided_and_guarded valid hnoapp).2.2.2.1 ⟨hne, hok⟩
  rw [hcommit] at hset
  obtain ⟨rfl, rfl⟩ : (⟨req.newName, disk.renameRev + 1⟩ : RenameDisk Name) = disk' ∧
      startupVoidRenameLog p disk log ++
        [.write ⟨req.newAttemptId, disk.renameRev + 1, req.receipt, req.newPayload⟩] = log' := by
    simpa using hset
  let row : RenameAuditWrite ReceiptId AttemptId Payload :=
    ⟨req.newAttemptId, disk.renameRev + 1, req.receipt, req.newPayload⟩
  have hlt : disk.renameRev < p "maxRev" := hok.2.2.2.2.2.2.2.2
  have hreceipt : FreshRenameReceipt disk (startupVoidRenameLog p disk log) row.receipt := by
    intro w hw hrec
    rw [liveApplied_settled valid] at hw
    obtain ⟨hm, hnv, happ⟩ := mem_liveAppliedRenames.mp hw
    exact hnoapp w hm hnv hrec happ
  obtain ⟨settled, hrow_nv⟩ := journal_commit (w := row) (journal_settle valid)
    (fresh_after_settle hfresh) hreceipt rfl hlt req.newName
  exact ⟨rfl, settled.valid, (rename_disk_pending_applied_replays_original_no_dup (w0 := row) (req := req)
    settled.valid (by simp [row]) hrow_nv ⟨Nat.succ_pos _, Nat.le_refl _⟩ rfl).2⟩

inductive RenameJournal {Name ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (p : Params) (x : PR) (disk : RenameDisk Name)
    (log : List (RenameAuditLine ReceiptId AttemptId Payload)) : Prop where
  | settled (h : JournalSettled p disk log) (rev : disk.renameRev = x.renameRev)
      (closed : x.attempt ≠ 1) (recorded : RenameAttemptRecorded x log) : RenameJournal p x disk log
  | pending (before : List (RenameAuditLine ReceiptId AttemptId Payload))
      (w : RenameAuditWrite ReceiptId AttemptId Payload) (split : log = before ++ [.write w])
      (h : JournalSettled p disk before) (rev : disk.renameRev = x.renameRev)
      (unapplied : x.attempt = 1) (hfresh : FreshRenameAttempt before w.attemptId)
      (hreceipt : FreshRenameReceipt disk before w.receipt) (wrev : w.rev = x.attemptRev) :
      RenameJournal p x disk log

theorem rename_journal_recoverable {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {x : PR} {disk : RenameDisk Name}
    {log : List (RenameAuditLine ReceiptId AttemptId Payload)}
    (hr : Reachable M p (enc x)) (h : RenameJournal p x disk log) :
    RenameRecordsValid p disk log ∧ RenameAttemptRecorded x log ∧ disk.renameRev = x.renameRev := by
  cases h with
  | settled h rev _ recorded => exact ⟨h.valid, recorded, rev⟩
  | pending before w split h rev unapplied hfresh _ wrev =>
    subst split
    have hatt := ((props_of_reach hr).attemptUnapplied unapplied).2.1
    have hbound := (bounds_of_reach hr).2.2.2
    refine ⟨(rename_crash_after_audit_append_keeps_records_valid h.valid hfresh (by omega) (by omega)).1,
      fun _ => ⟨w, by simp, wrev, fun h2 => by omega⟩, rev⟩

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
  obtain ⟨n, hn⟩ := exists_not_mem (log.map fun | .write w => w.attemptId | .void a => a)
  exact ⟨n, fun h => hn (List.mem_map.mpr ⟨_, h, rfl⟩), fun w h he => hn (List.mem_map.mpr ⟨_, h, he⟩)⟩

theorem rename_journal_step {p : Params} {x : PR} {disk : RenameDisk Nat}
    {log : List (RenameAuditLine Nat Nat Nat)} {e : Event} {s : State}
    (hr : Reachable M p (enc x)) (h : RenameJournal p x disk log)
    (ordinary : e.name ≠ "recoverOpen") (hs : step M p (enc x) e = some s) :
    ∃ (y : PR) (disk' : RenameDisk Nat) (rows : List (RenameAuditLine Nat Nat Nat)),
      s = enc y ∧ RenameJournal p y disk' (log ++ rows) := by
  have P := props_of_reach hr
  have hb := bounds_of_reach hr
  have same : ∃ (y : PR) (disk' : RenameDisk Nat) (rows : List (RenameAuditLine Nat Nat Nat)),
      enc x = enc y ∧ RenameJournal p y disk' (log ++ rows) := ⟨x, disk, [], rfl, by simpa using h⟩
  have pendingOf : x.attempt = 1 → ∃ before w, log = before ++ [.write w] ∧ JournalSettled p disk before ∧
      disk.renameRev = x.renameRev ∧ FreshRenameAttempt before w.attemptId ∧
      FreshRenameReceipt disk before w.receipt ∧ w.rev = x.attemptRev := by
    intro h1
    cases h with
    | settled _ _ closed _ => exact absurd h1 closed
    | pending before w split h rev _ hf hrc wrev => exact ⟨before, w, split, h, rev, hf, hrc, wrev⟩
  rcases accepted_cases hs with
    rfl |
    ⟨cv, nv, em, same', nc, ss, hc, hi_, hso, hsch, rm, hss, rfl⟩ |
    ⟨cv, nv, em, rfl⟩ |
    ⟨cv, nv, em, nc, ss, hc, hi_, hso, hsch, rm, hss, rfl⟩ |
    rfl | rfl | rfl | rfl | rfl | ⟨rm, rfl⟩
  · unpack_step step_registerInit at hs with hg
    obtain ⟨hrev0, _, _, ha0, _⟩ := P.unregClean hg.1
    cases h with
    | settled h rev _ _ =>
      exact ⟨_, disk, [], rfl, .settled (by simpa using h) (by dsimp only; omega)
        (by dsimp only; omega) (fun hne => absurd ha0 hne)⟩
    | pending _ _ _ _ _ unapplied _ _ _ => omega
  · unpack_step step_renameCheck at hs; exact same
  · unpack_step step_renameNoop at hs; exact same
  · unpack_step step_renameBegin at hs with hg
    obtain ⟨_, ⟨_, hph0, hbr, _, _, _⟩, _, _, _, _, hlt⟩ := hg
    have hne := (rename_crash_audit_soundness_and_broken_lock hr).1 hph0 hbr
    cases h with
    | pending _ _ _ _ _ unapplied _ _ _ => exact absurd unapplied hne
    | settled h rev _ _ =>
      obtain ⟨aid, hfresh⟩ := exists_fresh_attempt log
      obtain ⟨receipt, hrc⟩ := exists_not_mem ((liveAppliedRenames disk log).map RenameAuditWrite.receipt)
      exact ⟨_, disk, [.write ⟨aid, x.renameRev + 1, receipt, 0⟩], rfl,
        .pending log _ rfl h rev rfl hfresh
          (fun w hw he => hrc (List.mem_map.mpr ⟨w, hw, he⟩)) rfl⟩
  · unpack_step (step_renameCommit p x hb) at hs with hg
    obtain ⟨_, _, _, ha1, harev⟩ := hg
    obtain ⟨before, w, rfl, h, rev, hfresh, hrc, wrev⟩ := pendingOf ha1
    have hbound := hb.2.2.2
    obtain ⟨settled, hnv⟩ := journal_commit h hfresh hrc (by omega) (by omega) disk.name
    refine ⟨_, ⟨disk.name, disk.renameRev + 1⟩, [], rfl, .settled (by simpa using settled)
      (by dsimp only; omega) (by dsimp only; decide) fun _ => ⟨w, by simp, wrev, fun _ => by simpa using hnv⟩⟩
  · unpack_step step_renameFinish at hs with hg
    cases h with
    | settled h rev closed recorded =>
      exact ⟨_, disk, [], rfl, .settled (by simpa using h) rev closed
        (by simpa [RenameAttemptRecorded] using recorded)⟩
    | pending _ _ _ _ _ unapplied _ _ _ => omega
  · unpack_step step_renameVoid at hs with hg
    obtain ⟨before, w, rfl, h, rev, hfresh, _, wrev⟩ := pendingOf hg.2.2.2
    have hatt := (P.attemptUnapplied hg.2.2.2).2.1
    have hbound := hb.2.2.2
    have valid := (rename_crash_after_audit_append_keeps_records_valid h.valid hfresh (by omega) (by omega)).1
    exact ⟨_, disk, _, rfl, .settled (journal_settle valid) rev (by dsimp only; decide)
      fun _ => ⟨w, List.mem_append_left _ (by simp), wrev, fun h2 => absurd h2 (by dsimp only; decide)⟩⟩
  · unpack_step step_renameVoidFailed at hs with hg
    obtain ⟨before, w, rfl, h, rev, hfresh, hrc, wrev⟩ := pendingOf hg.2.2.2
    exact ⟨_, disk, [], rfl, .pending before w (by simp) h rev hg.2.2.2 hfresh hrc wrev⟩
  · exact absurd rfl ordinary
  · unpack_step step_checkApplied at hs; exact same

theorem rename_journal_recover {Name ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {x : PR} {disk : RenameDisk Name}
    {log log' : List (RenameAuditLine ReceiptId AttemptId Payload)}
    (hr : Reachable M p (enc x)) (rev : disk.renameRev = x.renameRev)
    (recorded : RenameAttemptRecorded x log) (hsettle : settleRenameLog p disk log = some log') :
    RenameJournal p (recovered x) disk log' ∧
    (x.attempt = 1 → ∃ w, .write w ∈ log' ∧ w.rev = x.attemptRev ∧
      voidedRenameAttempts log' w.attemptId = true) := by
  have valid : RenameRecordsValid p disk log := by
    unfold settleRenameLog at hsettle; split at hsettle
    · assumption
    · cases hsettle
  obtain ⟨hs, _, hmem, hun, happ, _, _⟩ := rename_startupVoidLog_sound_and_idempotent valid
  obtain rfl : startupVoidRenameLog p disk log = log' := Option.some.inj (hs.symm.trans hsettle)
  have P := props_of_reach hr
  have h3 : x.attempt = 1 → recoverAttempt x = 3 := fun h1 => by
    simp [recoverAttempt, h1, (P.attemptUnapplied h1).2.1]
  have hother : x.attempt ≠ 1 → recoverAttempt x = x.attempt := fun h1 => by simp [recoverAttempt, h1]
  refine ⟨.settled (journal_settle valid) rev ?_ ?_, ?_⟩
  · dsimp only [recovered]
    by_cases h1 : x.attempt = 1
    · rw [h3 h1]; decide
    · rw [hother h1]; exact h1
  · intro hne
    dsimp only [recovered] at hne ⊢
    have hx : x.attempt ≠ 0 := by
      intro h0; rw [hother (by omega)] at hne; exact hne h0
    obtain ⟨w, hw, hwr, hlive⟩ := recorded hx
    refine ⟨w, (hmem w).mpr hw, hwr, fun h2 => ?_⟩
    have hx2 : x.attempt = 2 := by
      by_cases h1 : x.attempt = 1
      · rw [h3 h1] at h2; exact absurd h2 (by decide)
      · rw [hother h1] at h2; exact h2
    obtain ⟨_, _, hpos, hle⟩ := P.attemptApplied hx2
    rw [happ w hw ⟨by omega, by omega⟩]
    exact hlive hx2
  · intro h1
    obtain ⟨w, hw, hwr, _⟩ := recorded (by omega)
    have hatt := (P.attemptUnapplied h1).2.1
    exact ⟨w, (hmem w).mpr hw, hwr, hun w hw fun h => by have := h.2; omega⟩

def audited : List Lean.Name := [
  ``journal_settle,
  ``journal_commit,
  ``rename_disk_committed_retry_replays_original,
  ``rename_journal_recoverable,
  ``rename_journal_step,
  ``rename_journal_recover
]

end KanderFormal.Proofs.ProjectRenameJournal
