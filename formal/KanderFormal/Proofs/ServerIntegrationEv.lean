import KanderFormal.Proofs.ServerIntegrationSteps

namespace KanderFormal.Proofs.ServerIntegration

open KanderFormal KanderFormal.Machines.ServerIntegration KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

inductive Ev where
  | claim (eg er : Nat) (roomGen roomRev sameExec actor actorMatch : Bool) (ag pu : Nat) (contained : Bool)
  | claimGuard (ticket actor facts : Bool)
  | require (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat) (ae ac : Bool)
  | requireOwner (hdr : Bool) (g tg : Nat) (client : Bool)
  | renew (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat) (ae ac facts : Bool)
  | check (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat) (ae ac : Bool) (er : Nat) (room : Bool)
  | checkOwner (hdr : Bool) (g tg : Nat) (client : Bool) (er : Nat) (room : Bool)
  | pushing (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat) (ae ac : Bool) (er : Nat)
      (room obsMatch obsSha : Bool)
  | confirm (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat) (ae ac : Bool) (er : Nat)
      (room obsSha obsAt edgesOk : Bool)
  | release (hdr : Bool) (g tg : Nat) (client : Bool) (er : Nat) (room decision obsEmpty obsSha : Bool)
  | guard (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat) (ae ac ticket facts : Bool)
  | guardRelease (hdr : Bool) (g tg : Nat) (client ticket : Bool)
  | completion (closed planNA emptyRange noDelivery member planIsCommit : Bool)
  | wrapUp (notRequired idGiven idMatch : Bool) (ig : Nat)
      (srcMatch tgtMatch cwdMatch member closed planIsSrc reviewIsSrc : Bool)
  | expire
  | startup

def Ev.toEvent : Ev → Event
  | .claim eg er rg rr se ac am ag pu ct =>
    ⟨"claim", [natV eg, natV er, boolV rg, boolV rr, boolV se, boolV ac, boolV am, natV ag, enumV pu, boolV ct]⟩
  | .claimGuard t ac f => ⟨"claimGuard", [boolV t, boolV ac, boolV f]⟩
  | .require hdr g tg c al ag ae ac =>
    ⟨"require", [boolV hdr, natV g, natV tg, boolV c, boolV al, natV ag, boolV ae, boolV ac]⟩
  | .requireOwner hdr g tg c => ⟨"requireOwner", [boolV hdr, natV g, natV tg, boolV c]⟩
  | .renew hdr g tg c al ag ae ac fa =>
    ⟨"renew", [boolV hdr, natV g, natV tg, boolV c, boolV al, natV ag, boolV ae, boolV ac, boolV fa]⟩
  | .check hdr g tg c al ag ae ac er rm =>
    ⟨"check", [boolV hdr, natV g, natV tg, boolV c, boolV al, natV ag, boolV ae, boolV ac, natV er, boolV rm]⟩
  | .checkOwner hdr g tg c er rm => ⟨"checkOwner", [boolV hdr, natV g, natV tg, boolV c, natV er, boolV rm]⟩
  | .pushing hdr g tg c al ag ae ac er rm om os =>
    ⟨"pushing", [boolV hdr, natV g, natV tg, boolV c, boolV al, natV ag, boolV ae, boolV ac, natV er, boolV rm,
      boolV om, boolV os]⟩
  | .confirm hdr g tg c al ag ae ac er rm os oa ee =>
    ⟨"confirm", [boolV hdr, natV g, natV tg, boolV c, boolV al, natV ag, boolV ae, boolV ac, natV er, boolV rm,
      boolV os, boolV oa, boolV ee]⟩
  | .release hdr g tg c er rm de oe os =>
    ⟨"release", [boolV hdr, natV g, natV tg, boolV c, natV er, boolV rm, boolV de, boolV oe, boolV os]⟩
  | .guard hdr g tg c al ag ae ac t fa =>
    ⟨"guard", [boolV hdr, natV g, natV tg, boolV c, boolV al, natV ag, boolV ae, boolV ac, boolV t, boolV fa]⟩
  | .guardRelease hdr g tg c t => ⟨"guardRelease", [boolV hdr, natV g, natV tg, boolV c, boolV t]⟩
  | .completion cl pn er nd me pc =>
    ⟨"completion", [boolV cl, boolV pn, boolV er, boolV nd, boolV me, boolV pc]⟩
  | .wrapUp nr ig idm ig' sm tm cm me cl ps rs =>
    ⟨"wrapUp", [boolV nr, boolV ig, boolV idm, natV ig', boolV sm, boolV tm, boolV cm, boolV me, boolV cl,
      boolV ps, boolV rs]⟩
  | .expire => ⟨"expire", []⟩
  | .startup => ⟨"startup", []⟩

theorem events_cases {ev : EventDecl} (h : ev ∈ M.events) :
    ev = claimEvent ∨ ev = claimGuardEvent ∨ ev = requireEvent ∨ ev = requireOwnerEvent ∨ ev = renewEvent ∨
      ev = checkEvent ∨ ev = checkOwnerEvent ∨ ev = pushingEvent ∨ ev = confirmEvent ∨ ev = releaseEvent ∨ ev = guardEvent ∨
      ev = guardReleaseEvent ∨ ev = completionEvent ∨ ev = wrapUpEvent ∨ ev = expireEvent ∨
      ev = startupEvent := by
  simpa [serverIntegrationMachine] using h

theorem owner_args {p : Params} {rest : List ArgDecl} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p (ownerArgs ++ rest) vs = some args) :
    ∃ hdr g tg c vs' args', vs = boolV hdr :: natV g :: natV tg :: boolV c :: vs' ∧
      bindArgs M p rest vs' = some args' := by
  obtain ⟨hdr, _, _, rfl, h1⟩ := ProofKit.bool_cons h
  obtain ⟨g, _, _, rfl, -, h2⟩ := ProofKit.nat_cons h1
  obtain ⟨tg, _, _, rfl, -, h3⟩ := ProofKit.nat_cons h2
  obtain ⟨c, vs4, a4, rfl, h4⟩ := ProofKit.bool_cons h3
  exact ⟨hdr, g, tg, c, vs4, a4, rfl, h4⟩

theorem lease_args {p : Params} {rest : List ArgDecl} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p (leaseArgs ++ rest) vs = some args) :
    ∃ hdr g tg c al ag ae ac vs' args', vs = boolV hdr :: natV g :: natV tg :: boolV c :: boolV al :: natV ag ::
      boolV ae :: boolV ac :: vs' ∧ bindArgs M p rest vs' = some args' := by
  obtain ⟨hdr, g, tg, c, _, _, rfl, h0⟩ := owner_args (by simpa [leaseArgs, List.append_assoc] using h)
  obtain ⟨al, _, _, rfl, h1⟩ := ProofKit.bool_cons h0
  obtain ⟨ag, _, _, rfl, -, h2⟩ := ProofKit.nat_cons h1
  obtain ⟨ae, _, _, rfl, h3⟩ := ProofKit.bool_cons h2
  obtain ⟨ac, vs4, a4, rfl, h4⟩ := ProofKit.bool_cons h3
  exact ⟨hdr, g, tg, c, al, ag, ae, ac, vs4, a4, rfl, h4⟩

theorem action_args {p : Params} {rest : List ArgDecl} {vs : List Val} {args : List (String × Val)}
    (h : bindArgs M p (actionArgs ++ rest) vs = some args) :
    ∃ hdr g tg c al ag ae ac er rm vs' args', vs = boolV hdr :: natV g :: natV tg :: boolV c :: boolV al ::
      natV ag :: boolV ae :: boolV ac :: natV er :: boolV rm :: vs' ∧ bindArgs M p rest vs' = some args' := by
  obtain ⟨hdr, g, tg, c, al, ag, ae, ac, _, _, rfl, h0⟩ := lease_args (by simpa [actionArgs, List.append_assoc] using h)
  obtain ⟨er, _, _, rfl, -, h1⟩ := ProofKit.nat_cons h0
  obtain ⟨rm, vs2, a2, rfl, h2⟩ := ProofKit.bool_cons h1
  exact ⟨hdr, g, tg, c, al, ag, ae, ac, er, rm, vs2, a2, rfl, h2⟩

theorem accepted_ev {p : Params} {s s' : State} {e : Event} (h : step M p s e = some s') :
    ∃ v : Ev, e = v.toEvent := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  rcases events_cases hmem with rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl | rfl |
    rfl
  · unpack_bindArgs hb; exact ⟨.claim _ _ _ _ _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.claimGuard _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.require _ _ _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.requireOwner _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.renew _ _ _ _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.check _ _ _ _ _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.checkOwner _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.pushing _ _ _ _ _ _ _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.confirm _ _ _ _ _ _ _ _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.release _ _ _ _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.guard _ _ _ _ _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.guardRelease _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.completion _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.wrapUp _ _ _ _ _ _ _ _ _ _ _, rfl⟩
  · unpack_bindArgs hb; exact ⟨.expire, rfl⟩
  · unpack_bindArgs hb; exact ⟨.startup, rfl⟩

end KanderFormal.Proofs.ServerIntegration
