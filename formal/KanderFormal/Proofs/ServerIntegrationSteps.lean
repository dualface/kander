import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ServerIntegration

namespace KanderFormal.Proofs.ServerIntegration

open KanderFormal KanderFormal.Machines.ServerIntegration KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := serverIntegrationMachine

theorem wellTyped : M.wellTyped = true := by decide

structure It where
  st : Nat
  gen : Nat
  rev : Nat
  live : Bool
  ph : Nat
  pu : Nat
  ct : Bool
  au : Nat
  ob : Bool

def enc (x : It) : State :=
  [("status", enumV x.st), ("gen", natV x.gen), ("rev", natV x.rev), ("live", boolV x.live),
    ("phase", enumV x.ph), ("purpose", enumV x.pu), ("contained", boolV x.ct), ("auth", natV x.au),
    ("obs", boolV x.ob)]

theorem enc_inj {x y : It} (h : enc x = enc y) : x = y := by prove_enc_inj enc

theorem shape {p : Params} {s : State} (h : M.StateConforms p s) :
    ∃ x, s = enc x ∧ x.st < 5 ∧ x.gen ≤ p "maxGen" ∧ x.rev ≤ p "maxRev" ∧ x.ph < 6 ∧ x.pu < 4 ∧
      x.au ≤ p "maxAuth" := by
  prove_shape

def Owner (x : It) (hdr : Bool) (g tg : Nat) (client : Bool) : Prop :=
  hdr = true ∧ x.st = 1 ∧ g = x.gen ∧ client = true ∧ tg = x.gen

def Actor (x : It) (al : Bool) (ag : Nat) (ae ac : Bool) : Prop :=
  al = true ∧ ag = x.au ∧ ae = true ∧ ac = true

instance (x : It) (h : Bool) (g tg : Nat) (c : Bool) : Decidable (Owner x h g tg c) := by
  unfold Owner; infer_instance

instance (x : It) (al : Bool) (ag : Nat) (ae ac : Bool) : Decidable (Actor x al ag ae ac) := by
  unfold Actor; infer_instance

theorem step_requireOwner (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client : Bool) :
    step M p (enc x) ⟨"requireOwner", [boolV hdr, natV g, natV tg, boolV client]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Owner x hdr g tg client then some (enc x) else none := by
  kander_step_simp [enc, Owner]
  ite_close

theorem step_require (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) :
    step M p (enc x) ⟨"require", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae,
        boolV ac]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ ag ≤ p "maxAuth" ∧ Owner x hdr g tg client ∧ Actor x al ag ae ac then
        some (enc x) else none := by
  kander_step_simp [enc, Owner, Actor]

def Valid (x : It) : Prop := x.st = 1 ∧ x.live = true

instance (x : It) : Decidable (Valid x) := by unfold Valid; infer_instance

theorem step_renew (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac facts : Bool) :
    step M p (enc x) ⟨"renew", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae, boolV ac,
        boolV facts]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ ag ≤ p "maxAuth" ∧ Owner x hdr g tg client ∧ Actor x al ag ae ac ∧
          facts = true then some (enc { x with live := true }) else none := by
  kander_step_simp [enc, Owner, Actor]

theorem step_check (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) (er : Nat) (room : Bool) :
    step M p (enc x) ⟨"check", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae, boolV ac,
        natV er, boolV room]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ ag ≤ p "maxAuth" ∧ er ≤ p "maxRev" ∧ Owner x hdr g tg client ∧
          Actor x al ag ae ac ∧ er = x.rev ∧ er ≠ 0 ∧ room = true then some (enc x) else none := by
  kander_step_simp [enc, Owner, Actor]

theorem step_checkOwner (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client : Bool) (er : Nat) (room : Bool) :
    step M p (enc x) ⟨"checkOwner", [boolV hdr, natV g, natV tg, boolV client, natV er, boolV room]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ er ≤ p "maxRev" ∧ Owner x hdr g tg client ∧ er = x.rev ∧ er ≠ 0 ∧
          room = true then some (enc x) else none := by
  kander_step_simp [enc, Owner]

theorem step_pushing (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) (er : Nat) (room obsMatch obsSha : Bool) :
    step M p (enc x) ⟨"pushing", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae, boolV ac,
        natV er, boolV room, boolV obsMatch, boolV obsSha]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ ag ≤ p "maxAuth" ∧ er ≤ p "maxRev" ∧ x.rev + 1 ≤ p "maxRev" ∧
          Owner x hdr g tg client ∧ Actor x al ag ae ac ∧ er = x.rev ∧ er ≠ 0 ∧ room = true ∧ x.ct = false ∧
          x.ph = 1 ∧ obsMatch = true then
        some (enc { x with ph := 2, rev := x.rev + 1, ob := obsSha }) else none := by
  kander_step_simp [enc, Owner, Actor]
  ite_close

theorem step_confirm (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac : Bool) (er : Nat) (room obsSha obsAt edgesOk : Bool) :
    step M p (enc x) ⟨"confirm", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae, boolV ac,
        natV er, boolV room, boolV obsSha, boolV obsAt, boolV edgesOk]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ ag ≤ p "maxAuth" ∧ er ≤ p "maxRev" ∧ x.rev + 1 ≤ p "maxRev" ∧
          Owner x hdr g tg client ∧ Actor x al ag ae ac ∧ er = x.rev ∧ er ≠ 0 ∧ room = true ∧
          ((x.ph = 1 ∧ x.ct = true) ∨ x.ph = 2) ∧ obsSha = true ∧ obsAt = true ∧ edgesOk = true then
        some (enc { x with st := 3, ph := 3, live := false, rev := x.rev + 1, ob := true }) else none := by
  kander_step_simp [enc, Owner, Actor]
  ite_close

theorem step_release (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client : Bool) (er : Nat)
    (room decision obsEmpty obsSha : Bool) :
    step M p (enc x) ⟨"release", [boolV hdr, natV g, natV tg, boolV client, natV er, boolV room, boolV decision,
        boolV obsEmpty, boolV obsSha]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ er ≤ p "maxRev" ∧ x.rev + 1 ≤ p "maxRev" ∧ Owner x hdr g tg client ∧
          er = x.rev ∧ er ≠ 0 ∧ room = true ∧ decision = true ∧ (obsEmpty = true ∨ obsSha = true) then
        some (enc ⟨3, x.gen, x.rev + 1, false, (if x.ph = 2 then 5 else 4), x.pu, x.ct, x.au, obsSha⟩)
      else none := by
  kander_step_simp [enc, Owner]
  ite_close

theorem step_guard (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client al : Bool) (ag : Nat)
    (ae ac ticket facts : Bool) :
    step M p (enc x) ⟨"guard", [boolV hdr, natV g, natV tg, boolV client, boolV al, natV ag, boolV ae, boolV ac,
        boolV ticket, boolV facts]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ ag ≤ p "maxAuth" ∧ Owner x hdr g tg client ∧ Actor x al ag ae ac ∧
          ticket = true ∧ facts = true then some (enc x) else none := by
  kander_step_simp [enc, Owner, Actor]

theorem step_guardRelease (p : Params) (x : It) (hdr : Bool) (g tg : Nat) (client ticket : Bool) :
    step M p (enc x) ⟨"guardRelease", [boolV hdr, natV g, natV tg, boolV client, boolV ticket]⟩ =
      if g ≤ p "maxGen" ∧ tg ≤ p "maxGen" ∧ Owner x hdr g tg client ∧ ticket = true then some (enc x)
      else none := by
  kander_step_simp [enc, Owner]

theorem step_claimGuard (p : Params) (x : It) (ticket actor facts : Bool) :
    step M p (enc x) ⟨"claimGuard", [boolV ticket, boolV actor, boolV facts]⟩ =
      if ticket = true ∧ actor = true ∧ facts = true then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_startup (p : Params) (x : It) :
    step M p (enc x) ⟨"startup", []⟩ = if x.st = 1 then some (enc { x with live := true }) else none := by
  kander_step_simp [enc]

theorem step_expire (p : Params) (x : It) :
    step M p (enc x) ⟨"expire", []⟩ = if x.live = true then some (enc { x with live := false }) else none := by
  kander_step_simp [enc]

theorem step_claim (p : Params) (x : It) (eg er : Nat) (roomGen roomRev sameExec actor actorMatch : Bool)
    (ag pu : Nat) (contained : Bool) :
    step M p (enc x) ⟨"claim", [natV eg, natV er, boolV roomGen, boolV roomRev, boolV sameExec, boolV actor,
        boolV actorMatch, natV ag, enumV pu, boolV contained]⟩ =
      if eg ≤ p "maxGen" ∧ er ≤ p "maxRev" ∧ ag ≤ p "maxAuth" ∧ pu < 4 ∧ x.gen + 1 ≤ p "maxGen" ∧
          x.rev + 1 ≤ p "maxRev" ∧ ¬Valid x ∧ eg = x.gen ∧ er = x.rev ∧ roomGen = true ∧ roomRev = true ∧
          sameExec = false ∧ actor = true ∧ actorMatch = true ∧ pu ≠ 0 then
        some (enc ⟨1, x.gen + 1, x.rev + 1, true, 1, pu, contained, ag, false⟩) else none := by
  kander_step_simp [enc, Valid]
  ite_close

theorem step_completion (p : Params) (x : It) (closed planNA emptyRange noDelivery member planIsCommit : Bool) :
    step M p (enc x) ⟨"completion", [boolV closed, boolV planNA, boolV emptyRange, boolV noDelivery,
        boolV member, boolV planIsCommit]⟩ =
      if (closed = true ∧ (planNA = true ∨ emptyRange = true) ∧ noDelivery = true) ∨
          (x.ph = 3 ∧ x.st = 3 ∧ x.pu = 3 ∧ x.ob = true ∧ member = true ∧ closed = true ∧
            planIsCommit = true) then some (enc x) else none := by
  kander_step_simp [enc]

theorem step_wrapUp (p : Params) (x : It) (notRequired idGiven idMatch : Bool) (ig : Nat)
    (srcMatch tgtMatch cwdMatch member closed planIsSrc reviewIsSrc : Bool) :
    step M p (enc x) ⟨"wrapUp", [boolV notRequired, boolV idGiven, boolV idMatch, natV ig, boolV srcMatch,
        boolV tgtMatch, boolV cwdMatch, boolV member, boolV closed, boolV planIsSrc, boolV reviewIsSrc]⟩ =
      if ig ≤ p "maxGen" ∧ (notRequired = true ∨
          (idGiven = true ∧ ig ≠ 0 ∧ idMatch = true ∧ x.ph = 3 ∧ x.st = 3 ∧ ig = x.gen ∧ x.pu = 3 ∧
            srcMatch = true ∧ tgtMatch = true ∧ cwdMatch = true ∧ member = true ∧ closed = true ∧
            planIsSrc = true ∧ reviewIsSrc = true)) then some (enc x) else none := by
  kander_step_simp [enc]

end KanderFormal.Proofs.ServerIntegration
