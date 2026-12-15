import KanderFormal.Proofs.IssueResultCases

namespace KanderFormal.Proofs.IssueResult

open KanderFormal KanderFormal.Machines.IssueResult KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

structure Props (x : Rq) : Prop where
  unc_le : x.unc ≤ 1
  unc_one : x.st = 1 → x.unc = 1
  has_iid : x.st ≠ 0 → x.iid = true
  cpos_iff : x.cpos = true ↔ (x.st = 2 ∨ x.st = 3)
  full_met : x.full = true → x.met = true
  no_decision : ¬(x.st = 2 ∨ x.st = 3) → x.nd = 0
  known : x.st ≠ 5
  cid_iff : x.cpos = true ↔ x.cid ≠ 0
  has_sound : x.st ≠ 0 → x.sound = true

def Inv (p : Params) (s : State) : Prop := M.StateConforms p s ∧ ∀ x, s = enc x → Props x

theorem init (p : Params) : Inv p (initial M p) := by
  refine ⟨initial_conforms wellTyped p, fun x hx => ?_⟩
  have h0 : x = ⟨0, 0, false, false, false, false, 0, 0, 0, 0, 0, 0, 0, 0, 0, false⟩ := enc_inj (hx.symm.trans rfl)
  subst h0; props_close

theorem step_inv (p : Params) (s s' : State) (e : Event) (hi : Inv p s)
    (h : KanderFormal.step M p s e = some s') : Inv p s' := by
  obtain ⟨hc, hp⟩ := hi
  refine ⟨step_preserves_conforms hc h, ?_⟩
  obtain ⟨x, rfl, _, hun, _, _, _, _, _, _, hcw, hfh, _⟩ := shape hc
  have P := hp x rfl
  intro y hy; subst hy
  obtain ⟨ev, rfl⟩ := accepted_ev h
  cases ev with
  | read ro sm nw =>
    simp only [Ev.toEvent] at h; unpack_step step_read at h
    exact { P with has_iid := fun _ => rfl }
  | reconcile fo nc =>
    simp only [Ev.toEvent] at h; unpack_step (step_reconcile p x hun) at h with hcn
    obtain ⟨_, hs1, _, hnc, _⟩ := hcn; have := P.unc_le
    exact ⟨by dsimp; omega, by dsimp; omega, fun _ => P.has_iid (by omega), by simp, P.full_met,
      by simp, by simp, by dsimp; simp [hnc], fun _ => P.has_sound (by omega)⟩
  | reassess => simp only [Ev.toEvent] at h; unpack_step (step_reassess p x hcw) at h; preserve_inv P
  | intent nf nm dp bo nb nk ns =>
    simp only [Ev.toEvent] at h; unpack_step (step_intent p x hcw) at h with hcn
    obtain ⟨_, _, _, hi, hu, _, _, _, hm, _, _⟩ := hcn
    exact ⟨by dsimp; omega, by dsimp; omega, fun _ => hi, by simp,
      fun hf => by dsimp at hf ⊢; cases nf <;> simp_all, by simp, by simp, by simp, fun _ => rfl⟩
  | equivalent nf nm fo nb nc nk ns =>
    simp only [Ev.toEvent] at h; unpack_step (step_equivalent p x hcw) at h with hcn
    obtain ⟨_, _, _, hi, hu, _, _, hm, _, hnc, _⟩ := hcn
    exact ⟨by dsimp; omega, by dsimp; omega, fun _ => hi, by simp,
      fun hf => by dsimp at hf ⊢; cases nf <;> simp_all, by simp, by simp, by dsimp; simp [hnc], fun _ => rfl⟩
  | publish ok nc =>
    simp only [Ev.toEvent] at h; unpack_step (step_publish p x hun) at h with hcn
    obtain ⟨_, hs1, _, hnc, _⟩ := hcn; have := P.unc_le
    exact ⟨by dsimp; omega, by dsimp; omega, fun _ => P.has_iid (by omega), by simp, P.full_met,
      by simp, by simp, by dsimp; simp [hnc], fun _ => P.has_sound (by omega)⟩
  | reject nh =>
    simp only [Ev.toEvent] at h; unpack_step (step_reject p x hun hfh) at h with hcn
    obtain ⟨_, _, hs1, _, _⟩ := hcn; have := P.unc_le
    have hcp : x.cpos = false := by cases hc' : x.cpos; rfl; have := P.cpos_iff.mp hc'; omega
    exact ⟨by dsimp; omega, by dsimp; omega, fun _ => P.has_iid (by omega), by dsimp; simp [hcp],
      P.full_met, fun _ => P.no_decision (by omega), by simp,
      by dsimp; have := P.cid_iff; simp [hcp] at this ⊢; exact this, fun _ => P.has_sound (by omega)⟩
  | decide dg cl sc fk =>
    simp only [Ev.toEvent] at h; unpack_step step_decide at h with hcn
    obtain ⟨_, _, hst2, _⟩ := hcn
    exact { P with no_decision := fun hn => by dsimp at hn ⊢; omega }
  | keep dg cl sc => simp only [Ev.toEvent] at h; unpack_step step_keep at h; exact P
  | failClose nh => simp only [Ev.toEvent] at h; unpack_step (step_failClose p x hfh) at h; preserve_inv P
  | otherIntent =>
    simp only [Ev.toEvent] at h; unpack_step step_otherIntent at h with hcn
    exact { P with unc_le := (by dsimp; omega), unc_one := fun h1 => by dsimp; have := P.unc_one h1; omega }
  | otherSettle =>
    simp only [Ev.toEvent] at h; unpack_step (step_otherSettle p x hun) at h with hcn
    exact { P with unc_le := (by dsimp; omega), unc_one := fun h1 => by dsimp at h1 ⊢; omega }
  | update pr ns is nfn pf ndn => simp only [Ev.toEvent] at h; unpack_step step_update at h; exact P
  | work ns id cs ws vo => simp only [Ev.toEvent] at h; unpack_step step_work at h; exact P
  | idKeep sm => simp only [Ev.toEvent] at h; unpack_step step_idKeep at h; exact P
  | valid vs ap cp oo nf nm => simp only [Ev.toEvent] at h; unpack_step step_valid at h; exact P
  | issueNeeded hr ip => simp only [Ev.toEvent] at h; unpack_step step_issueNeeded at h; exact P

theorem bounds {p : Params} {x : Rq} (hi : Inv p (enc x)) :
    x.st < 6 ∧ x.unc ≤ p "maxN" ∧ x.nf ≤ p "maxN" ∧ x.nd ≤ p "maxN" ∧ x.bod ≤ p "maxId" ∧ x.cid ≤ p "maxId" ∧
      x.chk ≤ p "maxId" ∧ x.wk ≤ p "maxId" ∧ x.cw ≤ p "maxId" ∧ x.fh ≤ p "maxId" ∧ x.fp ≤ p "maxId" := by
  obtain ⟨z, hz, h1, h2, h3, h4, h5, h6, h7, h8, h9, h10, h11⟩ := shape hi.1
  obtain rfl := enc_inj hz.symm
  exact ⟨h1, h2, h3, h4, h5, h6, h7, h8, h9, h10, h11⟩

theorem Props.cid_zero {x : Rq} (P : Props x) (h : x.st = 1) : x.cid = 0 :=
  Classical.byContradiction fun hne => by have := P.cpos_iff.mp (P.cid_iff.mpr hne); omega

def cert : SafetyCert M where
  Inv := Inv
  init := init
  step := step_inv

theorem reachable_inv {p : Params} {s : State} (h : Reachable M p s) : Inv p s := cert.reachable h

theorem reachable_props {p : Params} {x : Rq} (h : Reachable M p (enc x)) : Props x := (reachable_inv h).2 x rfl

theorem reachable_one_uncertain {p : Params} {x : Rq} (h : Reachable M p (enc x)) : x.unc ≤ 1 :=
  (reachable_props h).unc_le

theorem reachable_uncertain_counted {p : Params} {x : Rq} (h : Reachable M p (enc x)) (hs : x.st = 1) :
    x.unc = 1 := (reachable_props h).unc_one hs

theorem reachable_issue_identity {p : Params} {x : Rq} (h : Reachable M p (enc x)) (hs : x.st ≠ 0) :
    x.iid = true := (reachable_props h).has_iid hs

theorem reachable_comment {p : Params} {x : Rq} (h : Reachable M p (enc x)) (hs : x.st = 2 ∨ x.st = 3) :
    x.cpos = true := ((reachable_props h).cpos_iff).mpr hs

theorem reachable_resolved_met {p : Params} {x : Rq} (h : Reachable M p (enc x)) (hf : x.full = true) :
    x.met = true := (reachable_props h).full_met hf

theorem reachable_no_decision {p : Params} {x : Rq} (h : Reachable M p (enc x)) (hs : x.st = 1 ∨ x.st = 4) :
    x.nd = 0 := (reachable_props h).no_decision (by omega)

end KanderFormal.Proofs.IssueResult
