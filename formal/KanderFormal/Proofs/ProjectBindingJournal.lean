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

def FreshBindingReceipt {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (disk : BindingDisk Remote) (log : List (BindingAuditLine ReceiptId AttemptId Payload))
    (receipt : ReceiptId) : Prop :=
  ∀ w ∈ liveAppliedBindings disk log, w.receipt ≠ receipt

private theorem voided_append_write {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    (log : List (BindingAuditLine ReceiptId AttemptId Payload))
    (w : BindingAuditWrite ReceiptId AttemptId Payload) (aid : AttemptId) :
    voidedBindingAttempts (log ++ [.write w]) aid = voidedBindingAttempts log aid := by
  simp [voidedBindingAttempts, isVoided]

private theorem not_voided_of_fresh {ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)} {aid : AttemptId}
    (h : FreshBindingAttempt log aid) : voidedBindingAttempts log aid = false := by
  cases hv : voidedBindingAttempts log aid
  · rfl
  · exfalso
    rw [voidedBindingAttempts, isVoided, List.any_eq_true] at hv
    obtain ⟨line, hline, hmatch⟩ := hv
    cases line with
    | write w => simp at hmatch
    | void a =>
      have : a = aid := by simpa using hmatch
      subst this
      exact h.1 hline

theorem journal_settle {Remote ReceiptId AttemptId Payload : Type}
    [DecidableEq ReceiptId] [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    (valid : BindingRecordsValid p disk log) :
    JournalSettled p disk (startupVoidBindingLog p disk log) := by
  obtain ⟨_, _, hmem, hun, _, valid', _⟩ := binding_startupVoidLog_sound_and_idempotent valid
  exact ⟨valid', fun w hw hna => hun w ((hmem w).mp hw) hna⟩

private theorem fresh_after_settle {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)} {aid : AttemptId}
    (h : FreshBindingAttempt log aid) : FreshBindingAttempt (startupVoidBindingLog p disk log) aid := by
  have hnew : ∀ line ∈ newVoidLines bindingAuditOps (decideBindingAuditVoidKernel p disk) log,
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

theorem journal_commit {Remote ReceiptId AttemptId Payload : Type} [DecidableEq AttemptId]
    {p : Params} {disk : BindingDisk Remote}
    {log : List (BindingAuditLine ReceiptId AttemptId Payload)}
    {w : BindingAuditWrite ReceiptId AttemptId Payload}
    (h : JournalSettled p disk log) (hfresh : FreshBindingAttempt log w.attemptId)
    (hreceipt : FreshBindingReceipt disk log w.receipt)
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
  · rw [hlive, List.map_append, List.nodup_append]
    refine ⟨h.valid.receiptsUnique, by simp, ?_⟩
    intro a ha b hb heq
    obtain ⟨w', hw, rfl⟩ := List.mem_map.mp ha
    exact hreceipt w' hw (by simpa [heq] using hb)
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
    {req : PendingBindingReq Remote ReceiptId AttemptId Payload}
    (valid : BindingRecordsValid p disk log)
    (hnoapp : ∀ w, .write w ∈ log → voidedBindingAttempts log w.attemptId = false →
      w.receipt = req.receipt → ¬ bindingAppliedTo disk w)
    (hfresh : FreshBindingAttempt log req.newAttemptId)
    (hne : req.targetRemote ≠ disk.remote) (hok : bindingRealRebindAllowed p disk req)
    (hset : settlePendingBinding p disk log req = (.committed req.newPayload, disk', log', 1)) :
    disk' = ⟨req.targetRemote, req.targetKind, disk.bindingRev + 1⟩ ∧
    BindingRecordsValid p disk' log' ∧
    settlePendingBinding p disk' log' req =
      (.replayed req.newPayload, disk', startupVoidBindingLog p disk' log', 0) := by
  have hcommit := (binding_disk_pending_unapplied_voided_and_guarded valid hnoapp).2.2.2.1 ⟨hne, hok⟩
  rw [hcommit] at hset
  obtain ⟨rfl, rfl⟩ : (⟨req.targetRemote, req.targetKind, disk.bindingRev + 1⟩ : BindingDisk Remote) = disk' ∧
      startupVoidBindingLog p disk log ++
        [.write ⟨req.newAttemptId, disk.bindingRev + 1, req.receipt, req.newPayload⟩] = log' := by
    simpa using hset
  let row : BindingAuditWrite ReceiptId AttemptId Payload :=
    ⟨req.newAttemptId, disk.bindingRev + 1, req.receipt, req.newPayload⟩
  obtain ⟨_, htk, _, _, _, hlt⟩ := hok
  have hreceipt : FreshBindingReceipt disk (startupVoidBindingLog p disk log) row.receipt := by
    intro w hw hrec
    rw [liveApplied_settled valid] at hw
    obtain ⟨hm, hnv, happ⟩ := mem_liveAppliedBindings.mp hw
    exact hnoapp w hm hnv hrec happ
  obtain ⟨settled, hrow_nv⟩ := journal_commit (w := row) (journal_settle valid)
    (fresh_after_settle hfresh) hreceipt rfl hlt req.targetRemote
    (kind := req.targetKind) (by omega) (by omega)
  exact ⟨rfl, settled.valid, (binding_disk_pending_applied_replays_original_no_dup (w0 := row) (req := req)
    settled.valid (by simp [row]) hrow_nv ⟨Nat.succ_pos _, Nat.le_refl _⟩ rfl).2⟩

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
      (hreceipt : FreshBindingReceipt disk before w.receipt) (wrev : w.rev = x.attemptRev) :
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
  | pending before w split h rev _ unapplied hfresh _ wrev =>
    subst split
    have hatt := ((props_of_reach hr).attemptUnapplied unapplied).2.2.1
    have hbound := (bounds_of_reach hr).2.2.2.2.2.1
    exact (binding_crash_after_audit_append_keeps_records_valid h.valid hfresh (by omega) (by omega)).1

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
  obtain ⟨n, hn⟩ := exists_not_mem (log.map fun | .write w => w.attemptId | .void a => a)
  exact ⟨n, fun h => hn (List.mem_map.mpr ⟨_, h, rfl⟩), fun w h he => hn (List.mem_map.mpr ⟨_, h, he⟩)⟩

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
      FreshBindingReceipt (diskOf x remote) before w.receipt ∧ w.rev = x.attemptRev := by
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
        obtain ⟨hm, hnv, happ⟩ := mem_liveAppliedBindings.mp hw
        exact hreceipt w' hm hnv happ.1 happ.2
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
      obtain ⟨before, w, rfl, hj, hfresh, _, wrev⟩ := pendingOf hg.2.2.2 remote
      have hw : w' = w := by
        rcases List.mem_append.mp mem with mem | mem
        · have hv := hj.noOrphans w' mem fun happ => by have := happ.2; dsimp only [diskOf] at this; omega
          rw [voided_append_write, hv] at live
          cases live
        · simpa using mem
      subst hw
      have valid := (binding_crash_after_audit_append_keeps_records_valid hj.valid hfresh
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
  ``journal_settle,
  ``journal_commit,
  ``binding_disk_committed_retry_replays_original,
  ``binding_journal_recoverable,
  ``binding_journal_step,
  ``binding_rows_exist,
  ``binding_journal_recover,
  ``binding_lost_row_not_read,
  ``binding_journal_init,
  ``binding_reachable_records_valid
]

end KanderFormal.Proofs.ProjectBindingJournal
