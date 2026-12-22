namespace KanderFormal.Proofs.AuditLogVoid

structure AuditLineOps (Line Write AttemptId : Type) where
  mkWrite : Write → Line
  mkVoid : AttemptId → Line
  asWrite : Line → Option Write
  asVoid : Line → Option AttemptId
  attemptId : Write → AttemptId
  asWrite_mkWrite : ∀ w, asWrite (mkWrite w) = some w
  asWrite_mkVoid : ∀ a, asWrite (mkVoid a) = none
  asVoid_mkWrite : ∀ w, asVoid (mkWrite w) = none
  asVoid_mkVoid : ∀ a, asVoid (mkVoid a) = some a
  line_cases : ∀ l, (∃ w, l = mkWrite w) ∨ (∃ a, l = mkVoid a)

theorem AuditLineOps.mkWrite_inj {Line Write AttemptId : Type}
    (ops : AuditLineOps Line Write AttemptId) {w1 w2 : Write}
    (h : ops.mkWrite w1 = ops.mkWrite w2) : w1 = w2 := by
  have := congrArg ops.asWrite h
  rw [ops.asWrite_mkWrite, ops.asWrite_mkWrite] at this
  exact Option.some.inj this

theorem AuditLineOps.mkWrite_ne_mkVoid {Line Write AttemptId : Type}
    (ops : AuditLineOps Line Write AttemptId) (w : Write) (a : AttemptId) :
    ops.mkWrite w ≠ ops.mkVoid a := by
  intro h
  have := congrArg ops.asWrite h
  rw [ops.asWrite_mkWrite, ops.asWrite_mkVoid] at this
  cases this

def isVoided {Line Write AttemptId : Type} [DecidableEq AttemptId]
    (ops : AuditLineOps Line Write AttemptId) (log : List Line) (aid : AttemptId) : Bool :=
  log.any fun l =>
    match ops.asVoid l with
    | some id => decide (id = aid)
    | none => false

def newVoidLines {Line Write AttemptId : Type} [DecidableEq AttemptId]
    (ops : AuditLineOps Line Write AttemptId) (voidKernel : Write → Bool) (log : List Line) : List Line :=
  log.filterMap fun l =>
    match ops.asWrite l with
    | some w =>
      if !isVoided ops log (ops.attemptId w) && voidKernel w then
        some (ops.mkVoid (ops.attemptId w))
      else none
    | none => none

def startupVoidLog {Line Write AttemptId : Type} [DecidableEq AttemptId]
    (ops : AuditLineOps Line Write AttemptId) (voidKernel : Write → Bool) (log : List Line) : List Line :=
  log ++ newVoidLines ops voidKernel log

def writeAttemptIds {Line Write AttemptId : Type}
    (ops : AuditLineOps Line Write AttemptId) (log : List Line) : List AttemptId :=
  log.filterMap fun l => (ops.asWrite l).map ops.attemptId

def filterWrites {Line Write AttemptId : Type}
    (ops : AuditLineOps Line Write AttemptId) (log : List Line) (pred : Write → Bool) : List Write :=
  log.filterMap fun l =>
    match ops.asWrite l with
    | some w => if pred w then some w else none
    | none => none

theorem findSome_none_of_forall {α β : Type} {xs : List α} {f : α → Option β}
    (h : ∀ a ∈ xs, f a = none) : xs.findSome? f = none := by
  induction xs with
  | nil => rfl
  | cons x rest ih =>
    simp [List.findSome?, h x (.head _), ih (fun a ha => h a (.tail _ ha))]

theorem findSome_eq_some_of_unique {α β : Type} {xs : List α} {f : α → Option β} {b0 : β}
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

theorem mem_writeAttemptIds {Line Write AttemptId : Type}
    (ops : AuditLineOps Line Write AttemptId) {log : List Line} {w : Write}
    (hw : ops.mkWrite w ∈ log) : ops.attemptId w ∈ writeAttemptIds ops log := by
  rw [writeAttemptIds, List.mem_filterMap]
  exact ⟨ops.mkWrite w, hw, by simp [ops.asWrite_mkWrite]⟩

theorem unique_write_of_nodup {Line Write AttemptId : Type}
    (ops : AuditLineOps Line Write AttemptId) {log : List Line}
    (hd : (writeAttemptIds ops log).Nodup) {w1 w2 : Write}
    (h1 : ops.mkWrite w1 ∈ log) (h2 : ops.mkWrite w2 ∈ log)
    (heq : ops.attemptId w1 = ops.attemptId w2) : w1 = w2 := by
  induction log with
  | nil => cases h1
  | cons line rest ih =>
    rcases ops.line_cases line with ⟨w, rfl⟩ | ⟨a, rfl⟩
    · have hd' : ops.attemptId w ∉ writeAttemptIds ops rest ∧ (writeAttemptIds ops rest).Nodup := by
        simpa [writeAttemptIds, ops.asWrite_mkWrite, List.nodup_cons] using hd
      rcases List.mem_cons.mp h1 with h1' | h1' <;> rcases List.mem_cons.mp h2 with h2' | h2'
      · exact (ops.mkWrite_inj h1').trans (ops.mkWrite_inj h2').symm
      · exfalso
        have hweq := ops.mkWrite_inj h1'
        exact hd'.1 (by rw [← hweq, heq]; exact mem_writeAttemptIds ops h2')
      · exfalso
        have hweq := ops.mkWrite_inj h2'
        exact hd'.1 (by rw [← hweq, ← heq]; exact mem_writeAttemptIds ops h1')
      · exact ih hd'.2 h1' h2'
    · have hd' : (writeAttemptIds ops rest).Nodup := by
        simpa [writeAttemptIds, ops.asWrite_mkVoid] using hd
      have h1' : ops.mkWrite w1 ∈ rest := by
        rcases List.mem_cons.mp h1 with h | h
        · exact absurd h (ops.mkWrite_ne_mkVoid w1 a)
        · exact h
      have h2' : ops.mkWrite w2 ∈ rest := by
        rcases List.mem_cons.mp h2 with h | h
        · exact absurd h (ops.mkWrite_ne_mkVoid w2 a)
        · exact h
      exact ih hd' h1' h2'

theorem nodup_append_voids {Line Write AttemptId : Type}
    (ops : AuditLineOps Line Write AttemptId) {log vs : List Line}
    (hd : (writeAttemptIds ops log).Nodup) (hv : ∀ v ∈ vs, ∃ aid, v = ops.mkVoid aid) :
    (writeAttemptIds ops (log ++ vs)).Nodup := by
  have hnil : writeAttemptIds ops vs = [] := by
    rw [writeAttemptIds, List.filterMap_eq_nil_iff]
    intro v hvm
    obtain ⟨aid, rfl⟩ := hv v hvm
    simp [ops.asWrite_mkVoid]
  unfold writeAttemptIds at hnil ⊢
  rw [List.filterMap_append, hnil, List.append_nil]
  exact hd

theorem filterWrites_mem_iff {Line Write AttemptId : Type}
    (ops : AuditLineOps Line Write AttemptId) {log : List Line} {pred : Write → Bool} {w : Write} :
    w ∈ filterWrites ops log pred ↔ ops.mkWrite w ∈ log ∧ pred w = true := by
  rw [filterWrites, List.mem_filterMap]
  constructor
  · rintro ⟨line, hline, heq⟩
    rcases ops.line_cases line with ⟨w', rfl⟩ | ⟨a, rfl⟩
    · simp only [ops.asWrite_mkWrite] at heq
      cases hp : pred w'
      · simp [hp] at heq
      · simp [hp] at heq; subst heq; exact ⟨hline, hp⟩
    · simp [ops.asWrite_mkVoid] at heq
  · rintro ⟨hw, hp⟩
    exact ⟨ops.mkWrite w, hw, by simp [ops.asWrite_mkWrite, hp]⟩

theorem filterWrites_eq_nil {Line Write AttemptId : Type}
    (ops : AuditLineOps Line Write AttemptId) {log : List Line} {pred : Write → Bool}
    (h : ∀ w, ops.mkWrite w ∈ log → pred w = false) : filterWrites ops log pred = [] := by
  rw [filterWrites, List.filterMap_eq_nil_iff]
  intro line hline
  rcases ops.line_cases line with ⟨w, rfl⟩ | ⟨a, rfl⟩
  · simp [ops.asWrite_mkWrite, h w hline]
  · simp [ops.asWrite_mkVoid]

theorem filterWrites_append {Line Write AttemptId : Type}
    (ops : AuditLineOps Line Write AttemptId) (log rest : List Line) (pred : Write → Bool) :
    filterWrites ops (log ++ rest) pred = filterWrites ops log pred ++ filterWrites ops rest pred :=
  List.filterMap_append

theorem filterWrites_congr {Line Write AttemptId : Type}
    (ops : AuditLineOps Line Write AttemptId) {log : List Line} {pred pred' : Write → Bool}
    (h : ∀ w, ops.mkWrite w ∈ log → pred w = pred' w) :
    filterWrites ops log pred = filterWrites ops log pred' := by
  induction log with
  | nil => rfl
  | cons line rest ih =>
    have hrest := ih fun w hw => h w (.tail _ hw)
    simp only [filterWrites, List.filterMap_cons] at hrest ⊢
    rw [hrest]
    rcases ops.line_cases line with ⟨w, rfl⟩ | ⟨a, rfl⟩
    · simp only [ops.asWrite_mkWrite, h w (.head _)]
    · simp only [ops.asWrite_mkVoid]

theorem filterWrites_sublist {Line Write AttemptId : Type}
    (ops : AuditLineOps Line Write AttemptId) {log : List Line} {pred pred' : Write → Bool}
    (h : ∀ w, ops.mkWrite w ∈ log → pred w = true → pred' w = true) :
    (filterWrites ops log pred).Sublist (filterWrites ops log pred') := by
  induction log with
  | nil => exact .slnil
  | cons line rest ih =>
    have hrest := ih fun w hw => h w (.tail _ hw)
    have split : ∀ q, filterWrites ops (line :: rest) q =
        filterWrites ops [line] q ++ filterWrites ops rest q := filterWrites_append ops [line] rest
    rw [split, split]
    refine List.Sublist.append ?_ hrest
    rcases ops.line_cases line with ⟨w, rfl⟩ | ⟨a, rfl⟩
    · cases hp : pred w
      · simp [filterWrites, ops.asWrite_mkWrite, hp]
      · simp [filterWrites, ops.asWrite_mkWrite, hp, h w (.head _) hp]
    · simp [filterWrites, ops.asWrite_mkVoid]

theorem eq_of_nodup_image {α β : Type} {g : α → β} {xs : List α} (hd : (xs.map g).Nodup)
    {a b : α} (ha : a ∈ xs) (hb : b ∈ xs) (h : g a = g b) : a = b := by
  obtain ⟨i, hi, rfl⟩ := List.mem_iff_getElem.mp ha
  obtain ⟨j, hj, rfl⟩ := List.mem_iff_getElem.mp hb
  have hij : i = j := (List.Nodup.getElem_inj hd (hi := by simpa using hi) (hj := by simpa using hj)).mp
    (by simpa using h)
  subst hij; rfl

theorem filterWrites_eq_singleton {Line Write AttemptId : Type}
    (ops : AuditLineOps Line Write AttemptId) {log : List Line} {pred : Write → Bool} {w0 : Write}
    (hd : (writeAttemptIds ops log).Nodup) (hm : ops.mkWrite w0 ∈ log) (hp : pred w0 = true)
    (hu : ∀ w, ops.mkWrite w ∈ log → pred w = true → ops.attemptId w = ops.attemptId w0) :
    filterWrites ops log pred = [w0] := by
  induction log with
  | nil => cases hm
  | cons line rest ih =>
    rcases ops.line_cases line with ⟨w, rfl⟩ | ⟨a, rfl⟩
    · have hd' : ops.attemptId w ∉ writeAttemptIds ops rest ∧ (writeAttemptIds ops rest).Nodup := by
        simpa [writeAttemptIds, ops.asWrite_mkWrite, List.nodup_cons] using hd
      cases hpw : pred w
      · have hne : w ≠ w0 := fun heq => by rw [heq, hp] at hpw; cases hpw
        have hm' : ops.mkWrite w0 ∈ rest := by
          rcases List.mem_cons.mp hm with h | h
          · exact absurd (ops.mkWrite_inj h).symm hne
          · exact h
        simpa [filterWrites, ops.asWrite_mkWrite, hpw] using
          ih hd'.2 hm' (fun w' hw' hpw' => hu w' (.tail _ hw') hpw')
      · have haid : ops.attemptId w = ops.attemptId w0 := hu w (.head _) hpw
        have hw_eq : w = w0 := unique_write_of_nodup ops hd (.head _) hm haid
        have hrest : filterWrites ops rest pred = [] := by
          apply filterWrites_eq_nil ops
          intro w' hw'
          cases hp' : pred w'
          · rfl
          · exfalso
            have haid' := hu w' (.tail _ hw') hp'
            exact hd'.1 ((haid.trans haid'.symm) ▸ mem_writeAttemptIds ops hw')
        subst hw_eq
        simp only [filterWrites, List.filterMap_cons, ops.asWrite_mkWrite, hpw, ↓reduceIte]
        exact congrArg (w :: ·) hrest
    · have hd' : (writeAttemptIds ops rest).Nodup := by
        simpa [writeAttemptIds, ops.asWrite_mkVoid] using hd
      have hm' : ops.mkWrite w0 ∈ rest := by
        rcases List.mem_cons.mp hm with h | h
        · exact absurd h (ops.mkWrite_ne_mkVoid w0 a)
        · exact h
      simpa [filterWrites, ops.asWrite_mkVoid] using
        ih hd' hm' (fun w hw hpw => hu w (.tail _ hw) hpw)

theorem startupVoidLog_sound_and_idempotent {Line Write AttemptId : Type} [DecidableEq AttemptId]
    (ops : AuditLineOps Line Write AttemptId)
    (voidKernel : Write → Bool) (applied : Write → Prop) (log : List Line)
    (huniq : ∀ w1 w2, ops.mkWrite w1 ∈ log → ops.mkWrite w2 ∈ log →
      ops.attemptId w1 = ops.attemptId w2 → w1 = w2)
    (hdec : ∀ w, ops.mkWrite w ∈ log → (voidKernel w = true ↔ ¬ applied w)) :
    let log' := startupVoidLog ops voidKernel log
    (∃ vs, log' = log ++ vs ∧ ∀ v ∈ vs, ∃ aid, v = ops.mkVoid aid) ∧
    (∀ w, ops.mkWrite w ∈ log' ↔ ops.mkWrite w ∈ log) ∧
    (∀ w, ops.mkWrite w ∈ log → ¬ applied w → isVoided ops log' (ops.attemptId w) = true) ∧
    (∀ w, ops.mkWrite w ∈ log → applied w →
      isVoided ops log' (ops.attemptId w) = isVoided ops log (ops.attemptId w)) ∧
    startupVoidLog ops voidKernel log' = log' := by
  dsimp only [startupVoidLog]
  let newVoids := newVoidLines ops voidKernel log
  have hv_only : ∀ v ∈ newVoids, ∃ aid, v = ops.mkVoid aid := by
    intro v hv
    rw [show newVoids = newVoidLines ops voidKernel log from rfl, newVoidLines, List.mem_filterMap] at hv
    obtain ⟨line, _, hline⟩ := hv
    rcases ops.line_cases line with ⟨w, rfl⟩ | ⟨a, rfl⟩
    · simp only [ops.asWrite_mkWrite] at hline
      split at hline
      · exact ⟨ops.attemptId w, (Option.some.inj hline).symm⟩
      · cases hline
    · simp [ops.asWrite_mkVoid] at hline
  have hmem_write : ∀ w, ops.mkWrite w ∈ log ++ newVoids ↔ ops.mkWrite w ∈ log := by
    intro w
    simp only [List.mem_append]
    constructor
    · rintro (h | h)
      · exact h
      · obtain ⟨aid, heq⟩ := hv_only _ h
        exact absurd heq (ops.mkWrite_ne_mkVoid w aid)
    · exact Or.inl
  have hunapp_voided : ∀ w, ops.mkWrite w ∈ log → ¬ applied w →
      isVoided ops (log ++ newVoids) (ops.attemptId w) = true := by
    intro w hw hna
    have hdk := (hdec w hw).mpr hna
    dsimp [isVoided]
    rw [List.any_append]
    cases hv : isVoided ops log (ops.attemptId w)
    · apply Bool.or_eq_true_iff.mpr; right
      rw [List.any_eq_true]
      refine ⟨ops.mkVoid (ops.attemptId w), ?_, by simp [ops.asVoid_mkVoid]⟩
      rw [show newVoids = newVoidLines ops voidKernel log from rfl, newVoidLines, List.mem_filterMap]
      exact ⟨ops.mkWrite w, hw, by simp [ops.asWrite_mkWrite, hv, hdk]⟩
    · apply Bool.or_eq_true_iff.mpr; left; exact hv
  have happ_pres : ∀ w, ops.mkWrite w ∈ log → applied w →
      isVoided ops (log ++ newVoids) (ops.attemptId w) = isVoided ops log (ops.attemptId w) := by
    intro w hw happ
    dsimp [isVoided]
    rw [List.any_append]
    have hnone : (newVoids.any fun l => match ops.asVoid l with | some id => decide (id = ops.attemptId w) | none => false) = false := by
      cases h : (newVoids.any fun l => match ops.asVoid l with | some id => decide (id = ops.attemptId w) | none => false)
      · rfl
      · exfalso
        rw [List.any_eq_true] at h
        obtain ⟨v, hv, hmatch⟩ := h
        rw [show newVoids = newVoidLines ops voidKernel log from rfl, newVoidLines, List.mem_filterMap] at hv
        obtain ⟨line, hline_mem, hline⟩ := hv
        rcases ops.line_cases line with ⟨w2, rfl⟩ | ⟨a, rfl⟩
        · simp only [ops.asWrite_mkWrite] at hline
          split at hline
          · rename_i hcond
            have hv_eq := (Option.some.inj hline).symm
            subst hv_eq
            simp [ops.asVoid_mkVoid] at hmatch
            have heq := huniq w2 w hline_mem hw hmatch
            subst heq
            have hdk : voidKernel w2 = true := ((Bool.and_eq_true _ _).mp hcond).2
            exact ((hdec w2 hw).mp hdk) happ
          · cases hline
        · simp [ops.asWrite_mkVoid] at hline
    simp [hnone]
  have hidem : startupVoidLog ops voidKernel (log ++ newVoids) = log ++ newVoids := by
    dsimp [startupVoidLog, newVoidLines]
    suffices hnil : newVoidLines ops voidKernel (log ++ newVoids) = [] by
      dsimp [newVoidLines] at hnil
      rw [hnil, List.append_nil]
    rw [newVoidLines, List.filterMap_eq_nil_iff]
    intro line hline
    rcases ops.line_cases line with ⟨w, rfl⟩ | ⟨a, rfl⟩
    · have hw : ops.mkWrite w ∈ log := (hmem_write w).mp hline
      simp only [ops.asWrite_mkWrite]
      by_cases happ : applied w
      · have hdk : voidKernel w = false := by
          cases hd : voidKernel w
          · rfl
          · exact absurd happ ((hdec w hw).mp hd)
        simp [hdk]
      · simp [hunapp_voided w hw happ]
    · simp [ops.asWrite_mkVoid]
  exact ⟨⟨newVoids, rfl, hv_only⟩, hmem_write, hunapp_voided, happ_pres, hidem⟩

end KanderFormal.Proofs.AuditLogVoid
