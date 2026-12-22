import KanderFormal.Obligations
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ClientTransport

namespace KanderFormal.Proofs.ClientTransport

open KanderFormal KanderFormal.Machines.ClientTransport KanderFormal.Proofs.ProofKit

def enc (i : Nat) : State := [("phase", enumV i)]

private theorem shape {m : Machine} {n : Nat} {p : Params} {s : State}
    (names : m.fields.map FieldDecl.name = ["phase"])
    (field : m.fieldTy "phase" = some (.scalar (.enum "phase")))
    (size : m.enumSize "phase" = some n) (hc : m.StateConforms p s) :
    ∃ i, s = enc i ∧ i < n := by
  obtain ⟨hn, hv⟩ := hc
  rw [names] at hn
  match s, hn with
  | [(_, v)], hn =>
    simp at hn
    subst_vars
    obtain ⟨i, rfl, hi⟩ := conforms_field_enum hv (f := "phase") (v := v) (by simp [lookup]) field size
    exact ⟨i, rfl, hi⟩

private def phaseCert (m : Machine) (n : Nat)
    (wt : m.wellTyped = true) (names : m.fields.map FieldDecl.name = ["phase"])
    (field : m.fieldTy "phase" = some (.scalar (.enum "phase")))
    (size : m.enumSize "phase" = some n) : SafetyCert m where
  Inv := fun p s => m.StateConforms p s ∧ ∃ i, s = enc i ∧ i < n
  init := fun p => ⟨initial_conforms wt p, shape names field size (initial_conforms wt p)⟩
  step := fun _ _ _ _ h hs =>
    let hc := step_preserves_conforms h.1 hs
    ⟨hc, shape names field size hc⟩

namespace Worktree

theorem wellTyped : worktree.wellTyped = true := by decide

def cert := phaseCert worktree 7 wellTyped rfl rfl rfl

theorem reachable_inv {p : Params} {s : State} (h : Reachable worktree p s) :
    ∃ i, s = enc i ∧ i < 7 := (cert.reachable h).2

theorem prepare_spec (p : Params) (i : Nat) (hi : i < 7)
    (locked owner : Bool) :
    step worktree p (enc i) ⟨"prepare", [boolV locked, boolV owner]⟩ =
      if i = 0 ∧ locked ∧ owner then some (enc 1) else none := by
  have _ := hi; kander_step_simp [enc]

theorem create_spec (p : Params) (i : Nat) (hi : i < 7)
    (locked owner vacant : Bool) :
    step worktree p (enc i) ⟨"create", [boolV locked, boolV owner, boolV vacant]⟩ =
      if (i = 1 ∨ i = 2 ∨ i = 3) ∧ locked ∧ owner ∧ vacant then some (enc 2) else none := by
  have _ := hi; kander_step_simp [enc]

theorem settle_spec (p : Params) (i : Nat) (hi : i < 7)
    (locked isExact : Bool) :
    step worktree p (enc i) ⟨"settle", [boolV locked, boolV isExact]⟩ =
      if (i = 1 ∨ i = 2 ∨ i = 3) ∧ locked ∧ isExact then some (enc 3) else none := by
  have _ := hi; kander_step_simp [enc]

theorem attach_spec (p : Params) (i : Nat) (hi : i < 7)
    (identityMatches owner : Bool) :
    step worktree p (enc i) ⟨"attach", [boolV identityMatches, boolV owner]⟩ =
      if i = 3 ∧ identityMatches ∧ owner then some (enc 4) else none := by
  have _ := hi; kander_step_simp [enc]

theorem beginWriter_spec (p : Params) (i : Nat) (hi : i < 7)
    (locked owner isExact : Bool) :
    step worktree p (enc i) ⟨"beginWriter", [boolV locked, boolV owner, boolV isExact]⟩ =
      if (i = 4 ∨ i = 6) ∧ locked ∧ owner ∧ isExact then some (enc 5) else none := by
  have _ := hi; kander_step_simp [enc]

theorem drain_spec (p : Params) (i : Nat) (hi : i < 7)
    (locked treeExited : Bool) :
    step worktree p (enc i) ⟨"drain", [boolV locked, boolV treeExited]⟩ =
      if i = 5 ∧ locked ∧ treeExited then some (enc 6) else none := by
  have _ := hi; kander_step_simp [enc]

theorem transfer_spec (p : Params) (i : Nat) (hi : i < 7)
    (locked record successor isExact : Bool) :
    step worktree p (enc i) ⟨"transfer", [boolV locked, boolV record, boolV successor, boolV isExact]⟩ =
      if i = 6 ∧ locked ∧ record ∧ successor ∧ isExact then some (enc 4) else none := by
  have _ := hi; kander_step_simp [enc]

theorem rebuild_spec (p : Params) (i : Nat) (hi : i < 7)
    (authorized isolated published vacant : Bool) :
    step worktree p (enc i) ⟨"rebuild", [boolV authorized, boolV isolated, boolV published, boolV vacant]⟩ =
      if i = 0 ∧ authorized ∧ isolated ∧ published ∧ vacant then some (enc 6) else none := by
  have _ := hi; kander_step_simp [enc]

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``prepare_spec,
  ``create_spec,
  ``settle_spec,
  ``attach_spec,
  ``beginWriter_spec,
  ``drain_spec,
  ``transfer_spec,
  ``rebuild_spec
]

end Worktree

namespace Continuation

theorem wellTyped : continuation.wellTyped = true := by decide

def cert := phaseCert continuation 6 wellTyped rfl rfl rfl

theorem reachable_inv {p : Params} {s : State} (h : Reachable continuation p s) :
    ∃ i, s = enc i ∧ i < 6 := (cert.reachable h).2

theorem capture_spec (p : Params) (i : Nat) (hi : i < 6)
    (baseMatches equalSnapshots : Bool) :
    step continuation p (enc i) ⟨"capture", [boolV baseMatches, boolV equalSnapshots]⟩ =
      if i = 0 ∧ baseMatches ∧ equalSnapshots then some (enc 1) else none := by
  have _ := hi; kander_step_simp [enc]

theorem lock_spec (p : Params) (i : Nat) (hi : i < 6)
    (owner baseMatches intentMatches : Bool) :
    step continuation p (enc i) ⟨"lock", [boolV owner, boolV baseMatches, boolV intentMatches]⟩ =
      if i = 0 ∧ owner ∧ baseMatches ∧ intentMatches then some (enc 2) else none := by
  have _ := hi; kander_step_simp [enc]

theorem recover_spec (p : Params) (i : Nat) (hi : i < 6)
    (isExact : Bool) :
    step continuation p (enc i) ⟨"recover", [boolV isExact]⟩ =
      if i = 2 ∧ isExact then some (enc 5) else none := by
  have _ := hi; kander_step_simp [enc]

theorem record_spec (p : Params) (i : Nat) (hi : i < 6)
    (noIntent baseMatches clean : Bool) :
    step continuation p (enc i) ⟨"record", [boolV noIntent, boolV baseMatches, boolV clean]⟩ =
      if i = 2 ∧ noIntent ∧ baseMatches ∧ clean then some (enc 3) else none := by
  have _ := hi; kander_step_simp [enc]

theorem apply_spec (p : Params) (i : Nat) (hi : i < 6)
    (intentSaved : Bool) :
    step continuation p (enc i) ⟨"apply", [boolV intentSaved]⟩ =
      if i = 3 ∧ intentSaved then some (enc 4) else none := by
  have _ := hi; kander_step_simp [enc]

theorem finish_spec (p : Params) (i : Nat) (hi : i < 6)
    (isExact owner : Bool) :
    step continuation p (enc i) ⟨"finish", [boolV isExact, boolV owner]⟩ =
      if i = 4 ∧ isExact ∧ owner then some (enc 5) else none := by
  have _ := hi; kander_step_simp [enc]

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``capture_spec,
  ``lock_spec,
  ``recover_spec,
  ``record_spec,
  ``apply_spec,
  ``finish_spec
]

end Continuation

namespace Evidence

theorem wellTyped : evidence.wellTyped = true := by decide

def cert := phaseCert evidence 7 wellTyped rfl rfl rfl

theorem reachable_inv {p : Params} {s : State} (h : Reachable evidence p s) :
    ∃ i, s = enc i ∧ i < 7 := (cert.reachable h).2

theorem task_spec (p : Params) (i : Nat) (hi : i < 7)
    (done gc confirmed : Bool) :
    step evidence p (enc i) ⟨"task", [boolV done, boolV gc, boolV confirmed]⟩ =
      if i = 0 ∧ (done ∨ (gc ∧ confirmed)) then some (enc 1) else none := by
  have _ := hi; kander_step_simp [enc]

theorem taskRef_spec (p : Params) (i : Nat) (hi : i < 7)
    (canonical : Bool) :
    step evidence p (enc i) ⟨"taskRef", [boolV canonical]⟩ =
      if i = 1 ∧ canonical then some (enc 2) else none := by
  have _ := hi; kander_step_simp [enc]

theorem sourceRef_spec (p : Params) (i : Nat) (hi : i < 7)
    (isExactSource : Bool) :
    step evidence p (enc i) ⟨"sourceRef", [boolV isExactSource]⟩ =
      if i = 0 ∧ isExactSource then some (enc 2) else none := by
  have _ := hi; kander_step_simp [enc]

theorem remove_spec (p : Params) (i : Nat) (hi : i < 7)
    (listed bindingVerified : Bool) :
    step evidence p (enc i) ⟨"remove", [boolV listed, boolV bindingVerified]⟩ =
      if i = 2 ∧ listed ∧ bindingVerified then some (enc 3) else none := by
  have _ := hi; kander_step_simp [enc]

theorem reconcile_spec (p : Params) (i : Nat) (hi : i < 7)
    (success relisted present : Bool) :
    step evidence p (enc i) ⟨"reconcile", [boolV success, boolV relisted, boolV present]⟩ =
      if i = 3 then some (enc (if success then 4 else if relisted then (if present then 5 else 4) else 6)) else none := by
  have _ := hi; kander_step_simp [enc]
  cases success <;> cases relisted <;> cases present <;> simp

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``task_spec,
  ``taskRef_spec,
  ``sourceRef_spec,
  ``remove_spec,
  ``reconcile_spec
]

end Evidence

namespace Rebind

theorem wellTyped : rebind.wellTyped = true := by decide

def cert := phaseCert rebind 6 wellTyped rfl rfl rfl

theorem reachable_inv {p : Params} {s : State} (h : Reachable rebind p s) :
    ∃ i, s = enc i ∧ i < 6 := (cert.reachable h).2

theorem identity_spec (p : Params) (i : Nat) (hi : i < 6)
    (readOnly : Bool) :
    step rebind p (enc i) ⟨"identity", [boolV readOnly]⟩ =
      if i = 0 ∧ ¬readOnly then some (enc 5) else none := by
  have _ := hi; kander_step_simp [enc]

theorem inspect_spec (p : Params) (i : Nat) (hi : i < 6)
    (compatible targetReady bound : Bool) :
    step rebind p (enc i) ⟨"inspect", [boolV compatible, boolV targetReady, boolV bound]⟩ =
      if i = 0 ∧ compatible ∧ targetReady ∧ bound then some (enc 1) else none := by
  have _ := hi; kander_step_simp [enc]

theorem unchanged_spec (p : Params) (i : Nat) (hi : i < 6)
    (sameTarget : Bool) :
    step rebind p (enc i) ⟨"unchanged", [boolV sameTarget]⟩ =
      if i = 1 ∧ sameTarget then some (enc 4) else none := by
  have _ := hi; kander_step_simp [enc]

theorem prompt_spec (p : Params) (i : Nat) (hi : i < 6)
    (yes interactive : Bool) :
    step rebind p (enc i) ⟨"prompt", [boolV yes, boolV interactive]⟩ =
      if i = 1 ∧ (yes ∨ interactive) then some (enc 2) else none := by
  have _ := hi; kander_step_simp [enc]

theorem compareSwap_spec (p : Params) (i : Nat) (hi : i < 6)
    (confirmed targetValid notCancelled : Bool) :
    step rebind p (enc i) ⟨"compareSwap", [boolV confirmed, boolV targetValid, boolV notCancelled]⟩ =
      if i = 2 ∧ confirmed ∧ targetValid ∧ notCancelled then some (enc 3) else none := by
  have _ := hi; kander_step_simp [enc]

theorem committed_spec (p : Params) (i : Nat) (hi : i < 6)
    (accepted : Bool) :
    step rebind p (enc i) ⟨"committed", [boolV accepted]⟩ =
      if i = 3 ∧ accepted then some (enc 4) else none := by
  have _ := hi; kander_step_simp [enc]

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step rebind p s e = some s') :
    (∃ r, e = ⟨"identity", [boolV r]⟩) ∨ (∃ c t b, e = ⟨"inspect", [boolV c, boolV t, boolV b]⟩) ∨
    (∃ n, e = ⟨"unchanged", [boolV n]⟩) ∨ (∃ y i, e = ⟨"prompt", [boolV y, boolV i]⟩) ∨
    (∃ c v n, e = ⟨"compareSwap", [boolV c, boolV v, boolV n]⟩) ∨
    (∃ a, e = ⟨"committed", [boolV a]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := Scalar.accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  change ev ∈ [_, _, _, _, _, _] at hmem
  simp only [List.mem_cons, List.not_mem_nil, or_false] at hmem
  rcases hmem with rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``identity_spec,
  ``inspect_spec,
  ``unchanged_spec,
  ``prompt_spec,
  ``compareSwap_spec,
  ``committed_spec
]

end Rebind

namespace Rename

theorem wellTyped : rename.wellTyped = true := by decide

def cert := phaseCert rename 6 wellTyped rfl rfl rfl

theorem reachable_inv {p : Params} {s : State} (h : Reachable rename p s) :
    ∃ i, s = enc i ∧ i < 6 := (cert.reachable h).2

theorem inspect_spec (p : Params) (i : Nat) (hi : i < 6)
    (compatible present : Bool) :
    step rename p (enc i) ⟨"inspect", [boolV compatible, boolV present]⟩ =
      if i = 0 ∧ compatible ∧ present then some (enc 1) else none := by
  have _ := hi; kander_step_simp [enc]

theorem unchanged_spec (p : Params) (i : Nat) (hi : i < 6)
    (sameName : Bool) :
    step rename p (enc i) ⟨"unchanged", [boolV sameName]⟩ =
      if i = 1 ∧ sameName then some (enc 4) else none := by
  have _ := hi; kander_step_simp [enc]

theorem prompt_spec (p : Params) (i : Nat) (hi : i < 6)
    (yes interactive : Bool) :
    step rename p (enc i) ⟨"prompt", [boolV yes, boolV interactive]⟩ =
      if i = 1 ∧ (yes ∨ interactive) then some (enc 2) else none := by
  have _ := hi; kander_step_simp [enc]

theorem compareSwap_spec (p : Params) (i : Nat) (hi : i < 6)
    (confirmed nameValid notCancelled : Bool) :
    step rename p (enc i) ⟨"compareSwap", [boolV confirmed, boolV nameValid, boolV notCancelled]⟩ =
      if i = 2 ∧ confirmed ∧ nameValid ∧ notCancelled then some (enc 3) else none := by
  have _ := hi; kander_step_simp [enc]

theorem committed_spec (p : Params) (i : Nat) (hi : i < 6)
    (accepted : Bool) :
    step rename p (enc i) ⟨"committed", [boolV accepted]⟩ =
      if i = 3 ∧ accepted then some (enc 4) else none := by
  have _ := hi; kander_step_simp [enc]

theorem syncLocal_spec (p : Params) (i : Nat) (hi : i < 6)
    (localReady : Bool) :
    step rename p (enc i) ⟨"syncLocal", [boolV localReady]⟩ =
      if i = 4 ∧ localReady then some (enc 5) else none := by
  have _ := hi; kander_step_simp [enc]

theorem accepted_cases {p : Params} {s s' : State} {e : Event} (h : step rename p s e = some s') :
    (∃ c x, e = ⟨"inspect", [boolV c, boolV x]⟩) ∨ (∃ n, e = ⟨"unchanged", [boolV n]⟩) ∨
    (∃ y i, e = ⟨"prompt", [boolV y, boolV i]⟩) ∨
    (∃ c v n, e = ⟨"compareSwap", [boolV c, boolV v, boolV n]⟩) ∨
    (∃ a, e = ⟨"committed", [boolV a]⟩) ∨ (∃ l, e = ⟨"syncLocal", [boolV l]⟩) := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := Scalar.accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  change ev ∈ [_, _, _, _, _, _] at hmem
  simp only [List.mem_cons, List.not_mem_nil, or_false] at hmem
  rcases hmem with rfl | rfl | rfl | rfl | rfl | rfl <;>
    (unpack_bindArgs hb; close_accepted)

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``inspect_spec,
  ``unchanged_spec,
  ``prompt_spec,
  ``compareSwap_spec,
  ``committed_spec,
  ``syncLocal_spec
]

end Rename

namespace Delivery

theorem wellTyped : delivery.wellTyped = true := by decide

def cert := phaseCert delivery 8 wellTyped rfl rfl rfl

theorem reachable_inv {p : Params} {s : State} (h : Reachable delivery p s) :
    ∃ i, s = enc i ∧ i < 8 := (cert.reachable h).2

theorem authorize_spec (p : Params) (i : Nat) (hi : i < 8)
    (credential claim commit : Bool) :
    step delivery p (enc i) ⟨"authorize", [boolV credential, boolV claim, boolV commit]⟩ =
      if i = 0 ∧ credential ∧ claim ∧ commit then some (enc 1) else none := by
  have _ := hi; kander_step_simp [enc]

theorem observe_spec (p : Params) (i : Nat) (hi : i < 8)
    (known existsRef : Bool) :
    step delivery p (enc i) ⟨"observe", [boolV known, boolV existsRef]⟩ =
      if i = 1 ∧ known then some (enc (if existsRef then 3 else 2)) else none := by
  have _ := hi; kander_step_simp [enc]
  cases existsRef <;> simp

theorem afterPush_spec (p : Params) (i : Nat) (hi : i < 8)
    (known existsRef : Bool) :
    step delivery p (enc i) ⟨"afterPush", [boolV known, boolV existsRef]⟩ =
      if i = 2 ∧ known ∧ existsRef then some (enc 3) else none := by
  have _ := hi; kander_step_simp [enc]

theorem receipt_spec (p : Params) (i : Nat) (hi : i < 8)
    (sameSubject sameVersion : Bool) :
    step delivery p (enc i) ⟨"receipt", [boolV sameSubject, boolV sameVersion]⟩ =
      if i = 3 then some (enc (if sameSubject ∧ sameVersion then 4 else 5)) else none := by
  have _ := hi; kander_step_simp [enc]
  cases sameSubject <;> cases sameVersion <;> simp

theorem publish_spec (p : Params) (i : Nat) (hi : i < 8)
    (keyBound : Bool) :
    step delivery p (enc i) ⟨"publish", [boolV keyBound]⟩ =
      if (i = 4 ∨ i = 5) ∧ keyBound then some (enc 6) else none := by
  have _ := hi; kander_step_simp [enc]

theorem fetch_spec (p : Params) (i : Nat) (hi : i < 8)
    (sameSubject bound observed : Bool) :
    step delivery p (enc i) ⟨"fetch", [boolV sameSubject, boolV bound, boolV observed]⟩ =
      if i = 0 ∧ sameSubject ∧ bound ∧ observed then some (enc 7) else none := by
  have _ := hi; kander_step_simp [enc]

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``authorize_spec,
  ``observe_spec,
  ``afterPush_spec,
  ``receipt_spec,
  ``publish_spec,
  ``fetch_spec
]

end Delivery

end KanderFormal.Proofs.ClientTransport
