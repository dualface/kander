import KanderFormal.Machines.JournalPartition
import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar

/-! Proofs for the journal two-step commit, partitioning, visibility, pending
classification, and committed-journal retention kernel (`Machines.JournalPartition`).

Trusted computing base (TCB) assumptions outside these theorems:
1. The Lean 4 kernel and the three standard axioms (`propext`, `Classical.choice`,
   `Quot.sound`).
2. The unverified Go/vector emitters in `formal/KanderFormal/Gen/`, compensated
   by `depth := 5` differential vector replay and source SHA-256 verification in
   `scripts/formal-check.sh`.
3. OS/filesystem guarantees in `internal/board/{journal_layout,journal_retention,transaction_log}.go`:
   shared/exclusive `journal.lock` and exclusive board lock serialization, atomic
   file replacement (`fs.WriteTextAtomic`) and atomic same-volume `fs.Rename`,
   accurate `ModTime` and directory listing, and symlink/reparse rejection. -/
namespace KanderFormal.Proofs.JournalPartition

open KanderFormal KanderFormal.Machines.JournalPartition KanderFormal.Proofs.Scalar

private abbrev M := journalPartitionMachine

theorem wellTyped : M.wellTyped = true := by decide

/-- Decoded state of `JournalPartition`:
`slot`: 0 absent, 1 legacyPrepared, 2 legacyCommitted, 3 pendingPrepared,
4 pendingCommitted, 5 committed, 6 pruned. -/
structure JP where
  slot : Nat
  staged : Bool
  pub : Bool
  deriving DecidableEq

def enc (x : JP) : State :=
  [("slot", enumV x.slot), ("stagedMigration", boolV x.staged), ("published", boolV x.pub)]

theorem enc_inj {x y : JP} (h : enc x = enc y) : x = y := by
  cases x; cases y
  simp only [enc, enumV, boolV, List.cons.injEq, Prod.mk.injEq, Val.scalar.injEq,
    Scalar.enum.injEq, Scalar.bool.injEq, and_true, true_and] at h
  obtain ⟨rfl, rfl, rfl⟩ := h
  rfl

def Good (x : JP) : Prop :=
  x.slot < 7 ∧
  ((x.slot = 2 ∨ x.slot = 4 ∨ x.slot = 5 ∨ x.slot = 6) → x.pub = true) ∧
  ((x.slot = 1 ∨ x.slot = 3) → x.pub = false) ∧
  ((x.slot = 0 ∨ x.slot = 6) → x.staged = false)

def Inv (p : Params) (s : State) : Prop :=
  M.StateConforms p s ∧ ∃ x : JP, s = enc x ∧ Good x

/-! ## Event lookup and simp helper -/

private theorem find_prepare : M.findEvent "prepare" = some prepareEvent := rfl
private theorem find_stageMigration : M.findEvent "stageMigration" = some stageMigrationEvent := rfl
private theorem find_clearMigration : M.findEvent "clearMigration" = some clearMigrationEvent := rfl
private theorem find_markCommitted : M.findEvent "markCommitted" = some markCommittedEvent := rfl
private theorem find_finishCommitRename : M.findEvent "finishCommitRename" = some finishCommitRenameEvent := rfl
private theorem find_partitionWindowAllowed : M.findEvent "partitionWindowAllowed" = some partitionWindowAllowedEvent := rfl
private theorem find_partitionMove : M.findEvent "partitionMove" = some partitionMoveEvent := rfl
private theorem find_requirePublished : M.findEvent "requirePublished" = some requirePublishedEvent := rfl
private theorem find_prune : M.findEvent "prune" = some pruneEvent := rfl
private theorem ctors_slot : M.ctorsOf "slot" =
    some ["absent", "legacyPrepared", "legacyCommitted", "pendingPrepared", "pendingCommitted", "committed", "pruned"] := rfl
private theorem ctors_pk : M.ctorsOf "pendingKind" = some ["none", "prepared", "unpartitioned"] := rfl
private theorem size_slot : M.enumSize "slot" = some 7 := rfl
private theorem size_pk : M.enumSize "pendingKind" = some 3 := rfl
private theorem ty_slot : M.fieldTy "slot" = some (.scalar (.enum "slot")) := rfl
private theorem ty_staged : M.fieldTy "stagedMigration" = some (.scalar .bool) := rfl
private theorem ty_pub : M.fieldTy "published" = some (.scalar .bool) := rfl

macro "jp_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, evalQuery, find_prepare, find_stageMigration, find_clearMigration, find_markCommitted,
      find_finishCommitRename, find_partitionWindowAllowed, find_partitionMove, find_requirePublished,
      find_prune, ctors_slot, ctors_pk, size_slot, size_pk, ty_slot, ty_staged, ty_pub,
      lookup, prepareEvent, stageMigrationEvent, clearMigrationEvent, markCommittedEvent,
      finishCommitRenameEvent, partitionWindowAllowedEvent, partitionMoveEvent, requirePublishedEvent,
      pruneEvent, classifyPendingQuery, isLegacyQuery, isPreparedQuery, isProtectedFromPruneQuery,
      publishedVisibleQuery, boolArg, f, a, andE, orE, notE, eqE, neE, slotLit, slotIs, slotNe,
      pkLit, legacyExpr, preparedExpr, committedUnpartExpr, bindArgs, Ty.conforms, STy.conforms,
      eval, evalCmp, boolAnd, boolOr, boolNot, indexOf, enumV, boolV, evalAssigns, applyUpdates,
      enc, map_ite, ite_and_self, ite_ite_none, $ts,*])

/-! ## Event step lemmas -/

theorem step_prepare (p : Params) (x : JP) (legacy : Bool) :
    step M p (enc x) ⟨"prepare", [boolV legacy]⟩ =
      if x.slot = 0 then
        some (enc ⟨if legacy then 1 else 3, x.staged, false⟩)
      else none := by
  cases legacy <;> by_cases h0 : x.slot = 0 <;> jp_simp [h0]

theorem step_stageMigration (p : Params) (x : JP) (hs : x.slot < 7) :
    step M p (enc x) ⟨"stageMigration", []⟩ =
      if x.slot ≠ 0 ∧ x.slot ≠ 6 ∧ x.staged = false then
        some (enc { x with staged := true })
      else none := by
  have : x.slot = 0 ∨ x.slot = 1 ∨ x.slot = 2 ∨ x.slot = 3 ∨ x.slot = 4 ∨ x.slot = 5 ∨ x.slot = 6 := by omega
  rcases this with h | h | h | h | h | h | h <;> cases hst : x.staged <;> jp_simp [h, hst]

theorem step_clearMigration (p : Params) (x : JP) (_hs : x.slot < 7) :
    step M p (enc x) ⟨"clearMigration", []⟩ =
      if x.staged = true then some (enc { x with staged := false }) else none := by
  cases hst : x.staged <;> jp_simp [hst]

theorem step_markCommitted (p : Params) (x : JP) (hs : x.slot < 7) :
    step M p (enc x) ⟨"markCommitted", []⟩ =
      if x.slot = 1 then some (enc { x with slot := 2, pub := true })
      else if x.slot = 3 then some (enc { x with slot := 4, pub := true })
      else none := by
  have : x.slot = 0 ∨ x.slot = 1 ∨ x.slot = 2 ∨ x.slot = 3 ∨ x.slot = 4 ∨ x.slot = 5 ∨ x.slot = 6 := by omega
  rcases this with h | h | h | h | h | h | h <;> jp_simp [h]

theorem step_finishCommitRename (p : Params) (x : JP) (hs : x.slot < 7) :
    step M p (enc x) ⟨"finishCommitRename", []⟩ =
      if x.slot = 2 ∨ x.slot = 4 then some (enc { x with slot := 5, pub := true }) else none := by
  have : x.slot = 0 ∨ x.slot = 1 ∨ x.slot = 2 ∨ x.slot = 3 ∨ x.slot = 4 ∨ x.slot = 5 ∨ x.slot = 6 := by omega
  rcases this with h | h | h | h | h | h | h <;> jp_simp [h]

theorem step_partitionWindowAllowed (p : Params) (x : JP) (hs : x.slot < 7)
    (maintenance activeCards : Bool) :
    step M p (enc x) ⟨"partitionWindowAllowed", [boolV maintenance, boolV activeCards]⟩ =
      if !((x.slot = 1 ∨ x.slot = 2) ∧ maintenance = false ∧ activeCards = true) then
        some (enc x)
      else none := by
  have : x.slot = 0 ∨ x.slot = 1 ∨ x.slot = 2 ∨ x.slot = 3 ∨ x.slot = 4 ∨ x.slot = 5 ∨ x.slot = 6 := by omega
  rcases this with h | h | h | h | h | h | h <;> cases maintenance <;> cases activeCards <;> jp_simp [h]

theorem step_partitionMove (p : Params) (x : JP) (hs : x.slot < 7) :
    step M p (enc x) ⟨"partitionMove", []⟩ =
      if x.slot = 1 then some (enc { x with slot := 3, pub := false })
      else if x.slot = 2 ∨ x.slot = 4 then some (enc { x with slot := 5, pub := true })
      else none := by
  have : x.slot = 0 ∨ x.slot = 1 ∨ x.slot = 2 ∨ x.slot = 3 ∨ x.slot = 4 ∨ x.slot = 5 ∨ x.slot = 6 := by omega
  rcases this with h | h | h | h | h | h | h <;> jp_simp [h]

theorem step_requirePublished (p : Params) (x : JP) (hs : x.slot < 7)
    (nameValid recordValid : Bool) :
    step M p (enc x) ⟨"requirePublished", [boolV nameValid, boolV recordValid]⟩ =
      if nameValid = true ∧ recordValid = true ∧ x.slot ≠ 1 ∧ x.slot ≠ 3 then
        some (enc x)
      else none := by
  have : x.slot = 0 ∨ x.slot = 1 ∨ x.slot = 2 ∨ x.slot = 3 ∨ x.slot = 4 ∨ x.slot = 5 ∨ x.slot = 6 := by omega
  rcases this with h | h | h | h | h | h | h <;> cases nameValid <;> cases recordValid <;> jp_simp [h]

theorem step_prune (p : Params) (x : JP) (_hs : x.slot < 7)
    (stagingValid withinRetention : Bool) :
    step M p (enc x) ⟨"prune", [boolV stagingValid, boolV withinRetention]⟩ =
      if stagingValid = true ∧ withinRetention = false ∧ x.slot = 5 ∧ x.staged = false then
        some (enc { x with slot := 6 })
      else none := by
  by_cases h5 : x.slot = 5 <;> cases hst : x.staged <;> cases stagingValid <;> cases withinRetention <;>
    jp_simp [h5, hst]

/-! ## Query evaluation lemmas -/

theorem query_classifyPending (p : Params) (x : JP) (hs : x.slot < 7) :
    evalQuery M p (enc x) classifyPendingQuery =
      some (enumV (if x.slot = 1 ∨ x.slot = 3 then 1 else if x.slot = 4 then 2 else 0)) := by
  have : x.slot = 0 ∨ x.slot = 1 ∨ x.slot = 2 ∨ x.slot = 3 ∨ x.slot = 4 ∨ x.slot = 5 ∨ x.slot = 6 := by omega
  rcases this with h | h | h | h | h | h | h <;> jp_simp [h]

theorem query_publishedVisible (p : Params) (x : JP) (hs : x.slot < 7) :
    evalQuery M p (enc x) publishedVisibleQuery =
      some (boolV (decide (x.slot ≠ 1 ∧ x.slot ≠ 3))) := by
  have : x.slot = 0 ∨ x.slot = 1 ∨ x.slot = 2 ∨ x.slot = 3 ∨ x.slot = 4 ∨ x.slot = 5 ∨ x.slot = 6 := by omega
  rcases this with h | h | h | h | h | h | h <;> jp_simp [h]

theorem query_isProtectedFromPrune (p : Params) (x : JP) (_hs : x.slot < 7) :
    evalQuery M p (enc x) isProtectedFromPruneQuery =
      some (boolV (decide (x.slot ≠ 5) || x.staged)) := by
  by_cases h5 : x.slot = 5 <;> cases hst : x.staged <;> jp_simp [h5, hst]

/-! ## SafetyCert and inductive invariant -/

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, ⟨0, false, false⟩, rfl, ?_⟩
  simp [Good]

private theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = prepareEvent ∨ ev = stageMigrationEvent ∨ ev = clearMigrationEvent ∨
    ev = markCommittedEvent ∨ ev = finishCommitRenameEvent ∨ ev = partitionWindowAllowedEvent ∨
    ev = partitionMoveEvent ∨ ev = requirePublishedEvent ∨ ev = pruneEvent := by
  simpa [M, journalPartitionMachine] using h

theorem step_inv (p : Params) (s s' : State) (e : Event)
    (hi : Inv p s) (hstep : step M p s e = some s') : Inv p s' := by
  obtain ⟨hconf, x, rfl, hgood⟩ := hi
  refine ⟨step_preserves_conforms hconf hstep, ?_⟩
  obtain ⟨ev, args, hev, hname, hargs⟩ := accepted_event hstep
  obtain ⟨hsl, hpubT, hpubF, hstg⟩ := hgood
  cases e with | mk en ea =>
  simp only at hname; subst hname
  rcases events_cases hev with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl
  · obtain ⟨leg, rfl⟩ := args_b hargs
    dsimp only [prepareEvent] at hstep; rw [step_prepare] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, ?_⟩
    cases leg <;> simp [Good]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [stageMigrationEvent] at hstep; rw [step_stageMigration p x hsl] at hstep
    split at hstep <;> cases hstep
    rename_i hc
    refine ⟨_, rfl, ?_⟩; simp only [Good]; refine ⟨hsl, hpubT, hpubF, fun h => by omega⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [clearMigrationEvent] at hstep; rw [step_clearMigration p x hsl] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, ?_⟩; exact ⟨hsl, hpubT, hpubF, fun _ => rfl⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [markCommittedEvent] at hstep; rw [step_markCommitted p x hsl] at hstep
    split at hstep
    · cases hstep; refine ⟨_, rfl, ?_⟩; simp [Good]
    · split at hstep <;> cases hstep
      refine ⟨_, rfl, ?_⟩; simp [Good]
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [finishCommitRenameEvent] at hstep; rw [step_finishCommitRename p x hsl] at hstep
    split at hstep <;> cases hstep
    refine ⟨_, rfl, ?_⟩; simp [Good]
  · obtain ⟨bs, rfl, hlen⟩ := args_bools (by simp [partitionWindowAllowedEvent, boolArg]) hargs
    simp only [partitionWindowAllowedEvent, List.length_cons, List.length_nil] at hlen
    rcases bs with _ | ⟨b1, _ | ⟨b2, _ | _⟩⟩ <;> simp at hlen
    dsimp only [partitionWindowAllowedEvent, List.map] at hstep
    rw [step_partitionWindowAllowed p x hsl] at hstep
    split at hstep <;> cases hstep
    exact ⟨x, rfl, hsl, hpubT, hpubF, hstg⟩
  · obtain ⟨rfl, -⟩ := bindArgs_nil hargs
    dsimp only [partitionMoveEvent] at hstep; rw [step_partitionMove p x hsl] at hstep
    split at hstep
    · cases hstep; refine ⟨_, rfl, ?_⟩; simp [Good]
    · split at hstep <;> cases hstep
      refine ⟨_, rfl, ?_⟩; simp [Good]
  · obtain ⟨bs, rfl, hlen⟩ := args_bools (by simp [requirePublishedEvent, boolArg]) hargs
    simp only [requirePublishedEvent, List.length_cons, List.length_nil] at hlen
    rcases bs with _ | ⟨b1, _ | ⟨b2, _ | _⟩⟩ <;> simp at hlen
    dsimp only [requirePublishedEvent, List.map] at hstep
    rw [step_requirePublished p x hsl] at hstep
    split at hstep <;> cases hstep
    exact ⟨x, rfl, hsl, hpubT, hpubF, hstg⟩
  · obtain ⟨bs, rfl, hlen⟩ := args_bools (by simp [pruneEvent, boolArg]) hargs
    simp only [pruneEvent, List.length_cons, List.length_nil] at hlen
    rcases bs with _ | ⟨b1, _ | ⟨b2, _ | _⟩⟩ <;> simp at hlen
    dsimp only [pruneEvent, List.map] at hstep
    rw [step_prune p x hsl] at hstep
    split at hstep <;> cases hstep
    rename_i hc
    refine ⟨_, rfl, ?_⟩
    simp only [Good]
    exact ⟨by decide, fun _ => hpubT (.inr (.inr (.inl hc.2.2.1))), by omega, fun _ => hc.2.2.2⟩

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s :=
  cert.reachable h

/-! ## Core safety, visibility, maintenance window, retention, and reachability theorems -/

/-- Two-step commit visibility: `markCommitted` moves `pendingPrepared` (slot 3)
to `pendingCommitted` (`Unpartitioned`, slot 4) making `publishedVisible = true`
before the rename to `committed` (slot 5), and `finishCommitRename` preserves
visibility. -/
theorem two_step_commit_visibility (p : Params) (staged : Bool) :
    let s0 : JP := ⟨3, staged, false⟩
    let s1 : JP := ⟨4, staged, true⟩
    let s2 : JP := ⟨5, staged, true⟩
    evalQuery M p (enc s0) publishedVisibleQuery = some (boolV false) ∧
    step M p (enc s0) ⟨"markCommitted", []⟩ = some (enc s1) ∧
    evalQuery M p (enc s1) publishedVisibleQuery = some (boolV true) ∧
    step M p (enc s1) ⟨"requirePublished", [boolV true, boolV true]⟩ = some (enc s1) ∧
    step M p (enc s1) ⟨"finishCommitRename", []⟩ = some (enc s2) ∧
    evalQuery M p (enc s2) publishedVisibleQuery = some (boolV true) := by
  refine ⟨?_, ?_, ?_, ?_, ?_, ?_⟩
  · rw [query_publishedVisible p _ (by simp)]; rfl
  · rw [step_markCommitted p _ (by simp)]; rfl
  · rw [query_publishedVisible p _ (by simp)]; rfl
  · rw [step_requirePublished p _ (by simp)]; rfl
  · rw [step_finishCommitRename p _ (by simp)]; rfl
  · rw [query_publishedVisible p _ (by simp)]; rfl

/-- `RequirePublishedOperation` gate matches `publishedVisible` exactly when the
operation name and decoded record are valid. -/
theorem requirePublished_iff_visible (p : Params) (x : JP) (hs : x.slot < 7)
    (nameValid recordValid : Bool) :
    step M p (enc x) ⟨"requirePublished", [boolV nameValid, boolV recordValid]⟩ ≠ none ↔
      nameValid = true ∧ recordValid = true ∧
      evalQuery M p (enc x) publishedVisibleQuery = some (boolV true) := by
  rw [step_requirePublished p x hs, query_publishedVisible p x hs]
  by_cases hc : nameValid = true ∧ recordValid = true ∧ x.slot ≠ 1 ∧ x.slot ≠ 3
  · simp [hc, boolV]
  · simp only [hc, ite_false, ne_eq, not_true_eq_false, false_iff, not_and]
    intro hn hr hv
    simp only [boolV, Option.some.injEq, Val.scalar.injEq, Scalar.bool.injEq,
      decide_eq_true_eq] at hv
    exact hc ⟨hn, hr, hv.1, hv.2⟩

/-- `classifyPending` distinguishes `Prepared` (1, 3), `Unpartitioned` (4 only),
and `none` (0, 2, 5, 6); in particular, `legacyCommitted` (2) is never classified
as `Unpartitioned`. -/
theorem classifyPending_exact (p : Params) (x : JP) (hs : x.slot < 7) :
    (evalQuery M p (enc x) classifyPendingQuery = some (enumV 1) ↔ x.slot = 1 ∨ x.slot = 3) ∧
    (evalQuery M p (enc x) classifyPendingQuery = some (enumV 2) ↔ x.slot = 4) ∧
    (x.slot = 2 → evalQuery M p (enc x) classifyPendingQuery = some (enumV 0)) := by
  rw [query_classifyPending p x hs]
  have : x.slot = 0 ∨ x.slot = 1 ∨ x.slot = 2 ∨ x.slot = 3 ∨ x.slot = 4 ∨ x.slot = 5 ∨ x.slot = 6 := by omega
  rcases this with h | h | h | h | h | h | h <;> simp [enumV, h]

/-- Maintenance window gate refuses `legacy` slots (1, 2) when active cards exist
and `maintenance = false`, leaving state unchanged, while never blocking
`pendingCommitted` (`Unpartitioned`, slot 4). -/
theorem partitionWindow_spec (p : Params) (x : JP) (hs : x.slot < 7) :
    ((x.slot = 1 ∨ x.slot = 2) →
      step M p (enc x) ⟨"partitionWindowAllowed", [boolV false, boolV true]⟩ = none) ∧
    (x.slot = 4 →
      step M p (enc x) ⟨"partitionWindowAllowed", [boolV false, boolV true]⟩ = some (enc x)) ∧
    step M p (enc x) ⟨"partitionWindowAllowed", [boolV true, boolV true]⟩ = some (enc x) ∧
    step M p (enc x) ⟨"partitionWindowAllowed", [boolV false, boolV false]⟩ = some (enc x) := by
  refine ⟨?_, ?_, ?_, ?_⟩
  · intro hleg; rw [step_partitionWindowAllowed p x hs]; simp [hleg]
  · intro h4; rw [step_partitionWindowAllowed p x hs]; simp [h4]
  · rw [step_partitionWindowAllowed p x hs]; simp
  · rw [step_partitionWindowAllowed p x hs]; simp

/-- `prune` never deletes a record that is outside `committed`, pinned by
migration staging, within the retention window, or when staging enumeration is invalid. -/
theorem prune_protected_refused (p : Params) (x : JP) (hs : x.slot < 7)
    (stagingValid withinRetention : Bool)
    (hprot : stagingValid = false ∨ withinRetention = true ∨ x.slot ≠ 5 ∨ x.staged = true) :
    step M p (enc x) ⟨"prune", [boolV stagingValid, boolV withinRetention]⟩ = none := by
  rw [step_prune p x hs]
  split
  · rename_i hc
    rcases hprot with h | h | h | h <;> simp_all
  · rfl

/-- Non-empty reachability witnesses from `initial`: every one of the 7 slots
(including `pruned`), `stagedMigration` pinning, and maintenance refusal is reachable. -/
theorem witness_all_slots_reachable (p : Params) :
    Reachable M p (enc ⟨0, false, false⟩) ∧
    Reachable M p (enc ⟨1, false, false⟩) ∧
    Reachable M p (enc ⟨2, false, true⟩) ∧
    Reachable M p (enc ⟨3, false, false⟩) ∧
    Reachable M p (enc ⟨4, false, true⟩) ∧
    Reachable M p (enc ⟨5, false, true⟩) ∧
    Reachable M p (enc ⟨5, true, true⟩) ∧
    Reachable M p (enc ⟨6, false, true⟩) := by
  have r0 : Reachable M p (enc ⟨0, false, false⟩) := .init
  have r1 : Reachable M p (enc ⟨1, false, false⟩) :=
    .step ⟨"prepare", [boolV true]⟩ r0 (by rw [step_prepare]; rfl)
  have r2 : Reachable M p (enc ⟨2, false, true⟩) :=
    .step ⟨"markCommitted", []⟩ r1 (by rw [step_markCommitted p _ (by decide)]; rfl)
  have r3 : Reachable M p (enc ⟨3, false, false⟩) :=
    .step ⟨"prepare", [boolV false]⟩ r0 (by rw [step_prepare]; rfl)
  have r4 : Reachable M p (enc ⟨4, false, true⟩) :=
    .step ⟨"markCommitted", []⟩ r3 (by rw [step_markCommitted p _ (by decide)]; rfl)
  have r5 : Reachable M p (enc ⟨5, false, true⟩) :=
    .step ⟨"finishCommitRename", []⟩ r4 (by rw [step_finishCommitRename p _ (by decide)]; rfl)
  have r5s : Reachable M p (enc ⟨5, true, true⟩) :=
    .step ⟨"stageMigration", []⟩ r5 (by rw [step_stageMigration p _ (by decide)]; rfl)
  have r6 : Reachable M p (enc ⟨6, false, true⟩) :=
    .step ⟨"prune", [boolV true, boolV false]⟩ r5 (by rw [step_prune p _ (by decide)]; rfl)
  exact ⟨r0, r1, r2, r3, r4, r5, r5s, r6⟩

def audited : List Lean.Name := [
  ``wellTyped,
  ``init,
  ``step_inv,
  ``reachable_inv,
  ``two_step_commit_visibility,
  ``requirePublished_iff_visible,
  ``classifyPending_exact,
  ``partitionWindow_spec,
  ``prune_protected_refused,
  ``witness_all_slots_reachable
]

end KanderFormal.Proofs.JournalPartition
