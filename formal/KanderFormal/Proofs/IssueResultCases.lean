import KanderFormal.Proofs.IssueResultSteps

namespace KanderFormal.Proofs.IssueResult

open KanderFormal KanderFormal.Machines.IssueResult KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

theorem ite_some_enc {c : Prop} [Decidable c] {z : Rq} {s' : State}
    (h : (if c then some (enc z) else none) = some s') : c ∧ s' = enc z :=
  ProofKit.ite_some_enc h

theorem ite_none {c : Prop} [Decidable c] {α : Type} {v : α} (h : ¬c) : (if c then some v else none) = none :=
  ProofKit.ite_none h

inductive Ev where
  | read (remoteOk same : Bool) (nw : Nat)
  | reconcile (found : Bool) (ncid : Nat)
  | reassess
  | intent (nfull nmet dup bodyOk : Bool) (nbod nchk : Nat) (nsound : Bool)
  | equivalent (nfull nmet found : Bool) (nbod ncid nchk : Nat) (nsound : Bool)
  | publish (ok : Bool) (ncid : Nat)
  | reject (nfh : Nat)
  | decide (digestOk closed : Bool) (scan : Nat) (fieldsOk : Bool)
  | keep (digestOk closed : Bool) (scan : Nat)
  | failClose (nfh : Nat)
  | otherIntent
  | otherSettle
  | update (present : Bool) (newSt : Nat) (identSame : Bool) (nfNew : Nat) (prefixF : Bool) (ndNew : Nat)
  | work (newSt : Nat) (identical checksSame workSame versionOk : Bool)
  | idKeep (same : Bool)
  | valid (vst : Nat) (actorPos commentPos outOk nfull nmet : Bool)
  | issueNeeded (hasRecords idPos : Bool)

def Ev.toEvent : Ev → Event
  | .read ro sm nw => ⟨"read", [boolV ro, boolV sm, natV nw]⟩
  | .reconcile fo nc => ⟨"reconcile", [boolV fo, natV nc]⟩
  | .reassess => ⟨"reassess", []⟩
  | .intent nf nm dp bo nb nk ns => ⟨"intent", [boolV nf, boolV nm, boolV dp, boolV bo, natV nb, natV nk, boolV ns]⟩
  | .equivalent nf nm fo nb nc nk ns =>
    ⟨"equivalent", [boolV nf, boolV nm, boolV fo, natV nb, natV nc, natV nk, boolV ns]⟩
  | .publish ok nc => ⟨"publish", [boolV ok, natV nc]⟩
  | .reject nh => ⟨"reject", [natV nh]⟩
  | .decide dg cl sc fk => ⟨"decide", [boolV dg, boolV cl, enumV sc, boolV fk]⟩
  | .keep dg cl sc => ⟨"keep", [boolV dg, boolV cl, enumV sc]⟩
  | .failClose nh => ⟨"failClose", [natV nh]⟩
  | .otherIntent => ⟨"otherIntent", []⟩
  | .otherSettle => ⟨"otherSettle", []⟩
  | .update pr ns is nfn pf ndn => ⟨"update", [boolV pr, enumV ns, boolV is, natV nfn, boolV pf, natV ndn]⟩
  | .work ns id cs ws vo => ⟨"work", [enumV ns, boolV id, boolV cs, boolV ws, boolV vo]⟩
  | .idKeep sm => ⟨"idKeep", [boolV sm]⟩
  | .valid vs ap cp oo nf nm => ⟨"valid", [enumV vs, boolV ap, boolV cp, boolV oo, boolV nf, boolV nm]⟩
  | .issueNeeded hr ip => ⟨"issueNeeded", [boolV hr, boolV ip]⟩

def Ev.client : Ev → Bool
  | .read .. | .reconcile .. | .reassess | .intent .. | .equivalent .. | .publish .. | .reject .. | .decide ..
  | .keep .. | .failClose .. => true
  | _ => false

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = readEvent ∨ ev = reconcileEvent ∨ ev = reassessEvent ∨ ev = intentEvent ∨ ev = equivalentEvent ∨
      ev = publishEvent ∨ ev = rejectEvent ∨ ev = decideEvent ∨ ev = keepEvent ∨ ev = failCloseEvent ∨
      ev = otherIntentEvent ∨ ev = otherSettleEvent ∨ ev = updateEvent ∨ ev = workEvent ∨ ev = idKeepEvent ∨
      ev = validEvent ∨ ev = issueNeededEvent := by
  simpa [issueResultMachine] using h

theorem accepted_ev {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    ∃ ev : Ev, e = ev.toEvent := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl |
    rfl | rfl | rfl
  · unpack_bindArgs hb; exact ⟨.read _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.reconcile _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.reassess, rfl⟩
  · unpack_bindArgs hb; exact ⟨.intent _ _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.equivalent _ _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.publish _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.reject _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.decide _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.keep _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.failClose _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.otherIntent, rfl⟩
  · unpack_bindArgs hb; exact ⟨.otherSettle, rfl⟩
  · unpack_bindArgs hb; exact ⟨.update _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.work _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.idKeep _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.valid _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.issueNeeded _ _, rfl⟩

end KanderFormal.Proofs.IssueResult
