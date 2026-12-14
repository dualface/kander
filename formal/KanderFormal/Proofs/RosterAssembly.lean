import KanderFormal.Machines.RosterAssembly
import KanderFormal.Machines.MemberDelivery
import KanderFormal.Machines.ServerIntegration
import KanderFormal.Obligations

namespace KanderFormal.Proofs.RosterAssembly
open KanderFormal KanderFormal.Machines.RosterAssembly

private abbrev M := rosterAssemblyMachine
theorem wellTyped : M.wellTyped = true := by decide

def partOK (members edges : Nat) : Bool :=
  (run M (fun _ => max members edges) [] ⟨"partSize", [natV members, natV edges]⟩).2

theorem part_size (members edges : Nat) :
    partOK members edges = (decide (members ≤ limit) && decide (edges ≤ limit) &&
      (decide (members > 0) || decide (edges > 0))) := by
  let args := [("members", natV members), ("edges", natV edges)]
  let p : Params := fun _ => max members edges
  have bound : bindArgs M p
      [⟨"members", .scalar (.nat "maxCount")⟩, ⟨"edges", .scalar (.nat "maxCount")⟩]
      [natV members, natV edges] = some args := by
    simp [bindArgs, Ty.conforms, STy.conforms, natV, p, args, Nat.le_max_left, Nat.le_max_right]
  unfold partOK run step
  change (match ((bindArgs M p
      [⟨"members", .scalar (.nat "maxCount")⟩, ⟨"edges", .scalar (.nat "maxCount")⟩]
      [natV members, natV edges]).bind _ : Option State) with
    | some s => (s, true) | none => ([], false)).2 = _
  rw [bound]
  let m := decide (members ≤ limit)
  let e := decide (edges ≤ limit)
  let nonempty := decide (members > 0) || decide (edges > 0)
  change (match (if boolV (m && (e && (nonempty && true))) = boolV true
      then some ([] : State) else none) with | some s => (s, true) | none => ([], false)).2 = (m && e && nonempty)
  cases m <;> cases e <;> cases nonempty <;> rfl

theorem boundaries : partOK 255 0 ∧ partOK 256 0 ∧ !partOK 257 0 ∧ !partOK 0 0 := by decide

/-- The network can stop between any two parts. The remaining ordered suffix
can always be sent using the same bounded slice that the client takes. -/
inductive Send {α : Type} : List α → List α → Prop where
  | endOfRoster : Send [] []
  | part (ok : partOK (xs.take limit).length 0 = true)
      (rest : Send (xs.drop limit) ys) : Send xs (xs.take limit ++ ys)

set_option maxRecDepth 4096 in
theorem bounded_suffix (xs : List α) : Send xs xs := by
  by_cases empty : xs = []
  · subst xs; exact .endOfRoster
  · have pos : 0 < xs.length := List.length_pos_iff.mpr empty
    have ok : partOK (xs.take limit).length 0 = true := by
      rw [part_size, List.length_take]
      have nonempty : 0 < min limit xs.length := Nat.lt_min.mpr ⟨by decide, pos⟩
      simp [nonempty, Nat.min_le_left]
    have smaller : (xs.drop limit).length < xs.length := by
      rw [List.length_drop]; unfold limit; omega
    have done : Send xs (xs.take limit ++ xs.drop limit) :=
      .part ok (bounded_suffix (xs.drop limit))
    rwa [List.take_append_drop] at done
termination_by xs.length
decreasing_by simpa [List.length_drop] using smaller

/-- The integration client slices members and containment evidence separately.
A final edge-only page or member-only page is legal. -/
inductive SendBoth {α β : Type} : List α → List β → List α → List β → Prop
  | empty : SendBoth [] [] [] []
  | part (ok : partOK (ms.take limit).length (es.take limit).length = true)
      (rest : SendBoth (ms.drop limit) (es.drop limit) tailM tailE) :
      SendBoth ms es (ms.take limit ++ tailM) (es.take limit ++ tailE)

theorem complete_members_and_edges (ms : List α) (es : List β) : SendBoth ms es ms es := by
  by_cases both : ms = [] ∧ es = []
  · obtain ⟨rfl, rfl⟩ := both; exact .empty
  · have positive : 0 < ms.length ∨ 0 < es.length := by
      by_cases h : ms = []
      · exact Or.inr (List.length_pos_iff.mpr (fun e => both ⟨h,e⟩))
      · exact Or.inl (List.length_pos_iff.mpr h)
    have bounded : partOK (ms.take limit).length (es.take limit).length = true := by
      rw [part_size, List.length_take, List.length_take]
      cases positive with
      | inl h => simp [Nat.min_le_left, Nat.lt_min.mpr ⟨show 0 < limit by decide,h⟩]
      | inr h => simp [Nat.min_le_left, Nat.lt_min.mpr ⟨show 0 < limit by decide,h⟩]
    have tail := complete_members_and_edges (ms.drop limit) (es.drop limit)
    have full := SendBoth.part bounded tail
    simpa only [List.take_append_drop] using full
termination_by ms.length + es.length
decreasing_by simp only [List.length_drop]; unfold limit; omega

/-- A retry cannot change the ordered result of any accepted page. -/
theorem preserves_payload (h : SendBoth ms es assembledM assembledE) :
    assembledM = ms ∧ assembledE = es := by
  induction h with
  | empty => exact ⟨rfl,rfl⟩
  | part _ _ ih => simp only [ih.1, ih.2, List.take_append_drop, and_self]

private def check (event : String) (facts : List Bool) :=
  (run M (fun _ => limit+1) [] ⟨event, facts.map boolV⟩).2

theorem ready_binding (present nonempty complete : Bool) :
    check "ready" [present, nonempty, complete] = (present && nonempty && complete) := by
  cases present <;> cases nonempty <;> cases complete <;> rfl

theorem part_binding (index count subject : Bool) :
    check "partBinding" [index,count,subject] = (index && count && subject) := by
  cases index <;> cases count <;> cases subject <;> rfl

theorem claim_binding (digest subject : Bool) :
    check "claim" [digest,subject] = (digest && subject) ∧ check "material" [digest] = digest := by
  cases digest <;> cases subject <;> decide

theorem receipt_binding (a b c d : Bool) :
    check "receiptRef" [a,b,c,d] = (a && b && c && d) ∧
    check "receiptVersion" [a,b,c,d] = (a && b && c && d) ∧
    check "receiptOriginal" [a,b,c,d] = (a && b && c && d) := by
  cases a <;> cases b <;> cases c <;> cases d <;> decide

theorem publication_page (size inRange last full : Bool) :
    check "publicationPage" [size,inRange,last,full] = (size && inRange && (last || full)) := by
  cases size <;> cases inRange <;> cases last <;> cases full <;> rfl

/-- A frozen member is compared with the current member of the same identity
under the service's integration lock. IDs are the positions of actual names in
an injective identity table. Both lists are in canonical task-ID order. -/
structure VersionedMember where
  id : Nat
  revision : Nat
  generation : Nat
  deriving DecidableEq, Repr

/-- A sender fixes its part count when it writes the first header. The split
may be uneven; either payload can be empty on a particular page. -/
structure Page (α : Type) where
  members : List α
  edges : List (Nat × Nat)
  bounded : partOK members.length edges.length = true
  deriving DecidableEq, Repr

def repeatPage [DecidableEq α] (stored : List (Page α)) (index : Nat) (page : Page α) : Bool :=
  let original := stored[index]?
  check "repeat" [original.isSome, decide (original = some page)]

theorem repeat_page_iff [DecidableEq α] (stored : List (Page α)) (index : Nat) (page : Page α) :
    repeatPage stored index page = true ↔ stored[index]? = some page := by
  have kernel (a b : Bool) : check "repeat" [a,b] = (a && b) := by
    cases a <;> cases b <;> rfl
  simp only [repeatPage, kernel, Bool.and_eq_true, decide_eq_true_eq]
  exact ⟨And.right, fun h => ⟨by simp [h], h⟩⟩

def appendPage (index next total : Nat) (ordered : Bool) : Bool :=
  check "append" [decide (index = next), decide (index < total), ordered]

theorem append_page_iff (index next total : Nat) (ordered : Bool) :
    appendPage index next total ordered = true ↔ index = next ∧ index < total ∧ ordered = true := by
  have kernel (a b c : Bool) : check "append" [a,b,c] = (a && b && c) := by
    cases a <;> cases b <;> cases c <;> rfl
  simp [appendPage, kernel, and_assoc]

private def memberVersion (revision generation : Bool) : Bool :=
  let m := Machines.MemberDelivery.memberDeliveryMachine
  (run m (fun _ => 0) (initial m (fun _ => 0))
    ⟨"sameVersion", [boolV true, boolV revision, boolV generation]⟩).2

private theorem bound_version (r g : Bool) : memberVersion r g = (r && g) := by
  cases r <;> cases g <;> rfl

def sameMembers : List VersionedMember → List VersionedMember → Bool
  | [], [] => true
  | a :: as, b :: bs => decide (a.id = b.id) &&
      memberVersion (decide (a.revision = b.revision)) (decide (a.generation = b.generation)) &&
      sameMembers as bs
  | _, _ => false

theorem same_members_iff (xs ys : List VersionedMember) : sameMembers xs ys = true ↔ xs = ys := by
  induction xs generalizing ys with
  | nil => cases ys <;> simp [sameMembers]
  | cons a as ih =>
    cases ys with
    | nil => simp [sameMembers]
    | cons b bs =>
      cases a; cases b
      simp [sameMembers, bound_version, ih, VersionedMember.mk.injEq, and_assoc]

/-- The content digest is checked again after concatenation. The final claim
checks current membership, revisions and generations independently of it. -/
def claimReady (stored nonempty complete digest actor : Bool) : Bool :=
  check "ready" [stored, nonempty, complete] && check "claim" [digest,actor]

theorem complete_claim (nonempty : Bool) : claimReady true nonempty true true true = nonempty := by
  cases nonempty <;> rfl

def acceptsSnapshot (stored nonempty complete digest actor : Bool)
    (frozen current : List VersionedMember) : Bool :=
  claimReady stored nonempty complete digest actor && sameMembers frozen current

theorem stale_refused_fresh_available (old current : List VersionedMember)
    (changed : old ≠ current) (edges : List α) :
    acceptsSnapshot true true true true true old current = false ∧
    SendBoth current edges current edges ∧
    acceptsSnapshot true true true true true current current = true := by
  have stale : sameMembers old current = false := by
    cases h : sameMembers old current with
    | false => rfl
    | true => exact False.elim (changed ((same_members_iff old current).mp h))
  have fresh := (same_members_iff current current).mpr rfl
  simpa [acceptsSnapshot,complete_claim,stale,fresh] using
    complete_members_and_edges current edges

def freshClaim (ticket : Bool) :=
  let m := Machines.ServerIntegration.serverIntegrationMachine
  let bounds : Params := fun _ => 1
  (run m bounds (initial m bounds) ⟨"claimGuard", [boolV ticket, boolV true, boolV true]⟩).2

theorem fresh_claim (ticket : Bool) : freshClaim ticket = ticket := by cases ticket <;> rfl

def refresh (u t r g m : Bool) := check "refresh" [u,t,r,g,m]

theorem refresh_binding (u t r g m : Bool) :
    refresh u t r g m = (u && t && r && g && m) := by
  cases u <;> cases t <;> cases r <;> cases g <;> cases m <;> rfl

theorem confirm_replay_binding (p o t m : Bool) :
    check "confirmReplay" [p,o,t,m] = (p && o && t && m) := by
  cases p <;> cases o <;> cases t <;> cases m <;> rfl

theorem quota_binding (parts dirs bytes : Bool) :
    check "quota" [parts, dirs, bytes] = (parts && dirs && bytes) := by
  cases parts <;> cases dirs <;> cases bytes <;> rfl

def audited := [``fresh_claim, ``refresh_binding, ``confirm_replay_binding, ``quota_binding, ``wellTyped, ``part_size, ``boundaries, ``bounded_suffix,
  ``complete_members_and_edges, ``preserves_payload, ``ready_binding, ``part_binding, ``claim_binding, ``receipt_binding, ``publication_page,
  ``repeat_page_iff, ``append_page_iff, ``complete_claim, ``same_members_iff, ``stale_refused_fresh_available]

end KanderFormal.Proofs.RosterAssembly
