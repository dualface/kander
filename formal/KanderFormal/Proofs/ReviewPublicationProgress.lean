import KanderFormal.Proofs.ReviewPublication
import KanderFormal.Proofs.RosterAssembly
import KanderFormal.Proofs.ServerClaim

/-
Multi-holder joint review publication model and progress/safety theorems.

Bridges three production Lean kernels:
  1. `ReviewPublication` (`Machines/ReviewPublication.lean`): per-member handshake
     projection (`prepare`, `prepareRetry`, `confirm`, `bindPrepared`,
     `replayPublished`, `validateMember`, `commit`).
  2. `RosterAssembly` (`Machines/RosterAssembly.lean`): bounded single-page
     (`≤ 256`) and multi-page (`> 256`) publication roster chunking, binding,
     and material digest checks (`partSize`, `publicationPage`, `partBinding`,
     `material`, `Send`).
  3. `ServerClaim` (`Machines/ServerClaim.lean`): `standing` and `write`
     (`requireHolder`) authority independent of lease expiry (`live = false`).
-/
namespace KanderFormal.Proofs.ReviewPublicationProgress

open KanderFormal
open KanderFormal.Proofs.ReviewPublication
open KanderFormal.Proofs.RosterAssembly
open KanderFormal.Proofs.ServerClaim

abbrev RP := KanderFormal.Proofs.ReviewPublication.M
abbrev rpParams : Params := fun _ => 0

/-- A card's current server state: board revision, ServerClaim record, and holder
client/execution identity. -/
structure CardState where
  revision : Nat
  claim : ServerClaim.Cl
  clientID : Nat
  execID : Nat

/-- A stored member confirmation matching `api.PublicationApproval`. -/
structure ApprovalRecord where
  digest : Nat
  revision : Nat
  generation : Nat
  clientID : Nat
  execID : Nat
  deriving DecidableEq

/-- Immutable prepared publication material. `operation`, `materialDigest`
(`payloadDigest(Payload)`), and ordered `members` together fix the full
`PublicationPrepare` request identity (`payloadDigest(PublicationPrepare)`). -/
structure PreparedMaterial where
  pubID : Nat
  operation : Nat
  materialDigest : Nat
  members : List VersionedMember
  deriving DecidableEq

/-- Full `PublicationPrepare` equality covering `Operation`, `Payload` (via
`materialDigest`), and ordered `Members`. -/
def samePrepareRequest (a b : PreparedMaterial) : Bool :=
  decide (a.operation = b.operation ∧ a.materialDigest = b.materialDigest ∧ a.members = b.members)

/-- Production `ServerClaim.standing` decision for generation `g`. -/
def claimStanding (c : ServerClaim.Cl) (g : Nat) : Bool :=
  (step ServerClaim.M (fun _ => max c.gen g) (ServerClaim.enc c) ⟨"standing", [natV g]⟩).isSome

/-- Production `ServerClaim.write` (`requireHolder`) decision for presented
generation `g` and token generation `tg` (non-terminating). -/
def holderWriteOk (c : ServerClaim.Cl) (g tg : Nat) : Bool :=
  (step ServerClaim.M (fun _ => max c.gen (max g tg)) (ServerClaim.enc c)
    ⟨"write", [natV g, natV tg, boolV false]⟩).isSome

theorem claimStanding_iff (c : ServerClaim.Cl) (g : Nat) :
    claimStanding c g = true ↔ ServerClaim.Standing c g := by
  unfold claimStanding
  rw [ServerClaim.step_standing]
  have hle : g ≤ max c.gen g := Nat.le_max_right c.gen g
  by_cases hs : ServerClaim.Standing c g <;> simp [hle, hs]

theorem holderWriteOk_iff (c : ServerClaim.Cl) (g tg : Nat) :
    holderWriteOk c g tg = true ↔ ServerClaim.Holder c g tg := by
  unfold holderWriteOk
  rw [ServerClaim.step_write]
  have hg : g ≤ max c.gen (max g tg) := Nat.le_trans (Nat.le_max_left g tg) (Nat.le_max_right _ _)
  have htg : tg ≤ max c.gen (max g tg) := Nat.le_trans (Nat.le_max_right g tg) (Nat.le_max_right _ _)
  by_cases hh : ServerClaim.Holder c g tg <;> simp [hg, htg, hh]

theorem standing_implies_holder (c : ServerClaim.Cl) (g : Nat) :
    claimStanding c g = true → holderWriteOk c g g = true := by
  rw [claimStanding_iff, holderWriteOk_iff]
  intro ⟨hst, hgen⟩
  exact ⟨hst, hgen.symm, hgen.symm⟩

/-- Production `RosterAssembly` check helper for publication roster pages. -/
private def rosterCheck (event : String) (facts : List Bool) : Bool :=
  (run Machines.RosterAssembly.rosterAssemblyMachine (fun _ => Machines.RosterAssembly.limit + 1)
    [] ⟨event, facts.map boolV⟩).2

theorem roster_publicationPage_true (size inRange last full : Bool) :
    rosterCheck "publicationPage" [size, inRange, last, full] = (size && inRange && (last || full)) := by
  cases size <;> cases inRange <;> cases last <;> cases full <;> rfl

theorem roster_partBinding_true (index count subject : Bool) :
    rosterCheck "partBinding" [index, count, subject] = (index && count && subject) := by
  cases index <;> cases count <;> cases subject <;> rfl

theorem roster_material_true (digest : Bool) :
    rosterCheck "material" [digest] = digest := by
  cases digest <;> rfl

/-- Valid paginated upload of `members` validated by `RosterAssembly`:
non-empty page list flattening to `members`, every page passing `partSize`,
`publicationPage` (full non-last pages, bounded last page), `partBinding`,
and `material`. -/
def ValidRosterPages (pages : List (List VersionedMember)) (members : List VersionedMember) : Prop :=
  pages ≠ [] ∧
  pages.flatten = members ∧
  RosterAssembly.Send members members ∧
  (∀ i (hi : i < pages.length),
    let page := pages[i]
    let sizeOk := RosterAssembly.partOK page.length 0
    sizeOk = true ∧
    rosterCheck "publicationPage"
      [sizeOk, decide (i < pages.length), decide (i + 1 = pages.length),
        decide (page.length = Machines.RosterAssembly.limit)] = true ∧
    rosterCheck "partBinding" [true, true, true] = true) ∧
  rosterCheck "material" [true] = true

/-- Canonical fixed-size slicing of a member list into pages of at most `limit` (256). -/
def splitPages (xs : List VersionedMember) : List (List VersionedMember) :=
  if _h : xs = [] then []
  else xs.take Machines.RosterAssembly.limit :: splitPages (xs.drop Machines.RosterAssembly.limit)
termination_by xs.length
decreasing_by
  have hpos : 0 < xs.length := List.length_pos_iff.mpr _h
  rw [List.length_drop]
  unfold Machines.RosterAssembly.limit
  omega

theorem splitPages_flatten (xs : List VersionedMember) : (splitPages xs).flatten = xs := by
  by_cases h : xs = []
  · subst h; simp [splitPages]
  · rw [splitPages]; simp only [h, ↓reduceDIte, List.flatten_cons]
    rw [splitPages_flatten (xs.drop Machines.RosterAssembly.limit), List.take_append_drop]
termination_by xs.length
decreasing_by
  have _hpos : 0 < xs.length := List.length_pos_iff.mpr h
  rw [List.length_drop]
  unfold Machines.RosterAssembly.limit
  omega

theorem splitPages_ne_nil {xs : List VersionedMember} (h : xs ≠ []) : splitPages xs ≠ [] := by
  unfold splitPages
  simp [h]

theorem splitPages_page_props (xs : List VersionedMember) :
    ∀ i (hi : i < (splitPages xs).length),
      let page := (splitPages xs)[i]
      0 < page.length ∧ page.length ≤ Machines.RosterAssembly.limit ∧
      (i + 1 < (splitPages xs).length → page.length = Machines.RosterAssembly.limit) := by
  by_cases h : xs = []
  · subst h; intro i hi; simp [splitPages] at hi
  · rw [splitPages]; simp only [h, ↓reduceDIte]
    have hpos : 0 < xs.length := List.length_pos_iff.mpr h
    intro i hi
    cases i with
    | zero =>
      simp only [List.getElem_cons_zero, List.length_take]
      refine ⟨Nat.lt_min.mpr ⟨by decide, hpos⟩, Nat.min_le_left _ _, ?_⟩
      intro hmore
      simp only [List.length_cons] at hmore
      have hdrop_ne : xs.drop Machines.RosterAssembly.limit ≠ [] := by
        intro hnil
        have hlen0 : (splitPages (xs.drop Machines.RosterAssembly.limit)).length = 0 := by
          rw [hnil]; simp [splitPages]
        omega
      have hle : Machines.RosterAssembly.limit ≤ xs.length := by
        by_cases hle : Machines.RosterAssembly.limit ≤ xs.length
        · exact hle
        · exfalso
          exact hdrop_ne (List.drop_eq_nil_iff.mpr (by omega))
      exact Nat.min_eq_left hle
    | succ j =>
      simp only [List.length_cons] at hi
      have hj : j < (splitPages (xs.drop Machines.RosterAssembly.limit)).length := Nat.lt_of_succ_lt_succ hi
      have ih := splitPages_page_props (xs.drop Machines.RosterAssembly.limit) j hj
      simpa only [List.getElem_cons_succ, List.length_cons, Nat.succ_lt_succ_iff] using ih
termination_by xs.length
decreasing_by
  have _hpos : 0 < xs.length := List.length_pos_iff.mpr h
  rw [List.length_drop]
  unfold Machines.RosterAssembly.limit
  omega

/-- Any finite non-empty member list (whether `≤ 256` single-page or `> 256` multi-page)
admits a valid `RosterAssembly` paginated upload. -/
theorem splitPages_valid {ms : List VersionedMember} (hne : ms ≠ []) :
    ValidRosterPages (splitPages ms) ms := by
  refine ⟨splitPages_ne_nil hne, splitPages_flatten ms, RosterAssembly.bounded_suffix ms, ?_, rfl⟩
  intro i hi
  obtain ⟨hpos, hle, hfull⟩ := splitPages_page_props ms i hi
  have hsize : RosterAssembly.partOK (splitPages ms)[i].length 0 = true := by
    rw [RosterAssembly.part_size]
    simp [hle, hpos]
  refine ⟨hsize, ?_, rfl⟩
  rw [roster_publicationPage_true, hsize]
  by_cases hlast : i + 1 = (splitPages ms).length
  · simp [hi, hlast]
  · have hlt : i + 1 < (splitPages ms).length := by omega
    have hf := hfull hlt
    simp [hi, hlast, hf]

/-- Deduplicated non-empty valid member versions (`revision > 0`, `generation > 0`). -/
def ValidMembers (ms : List VersionedMember) : Prop :=
  ms ≠ [] ∧ (ms.map (·.id)).Nodup ∧ ∀ m ∈ ms, m.revision > 0 ∧ m.generation > 0

/-- Multi-holder publication state for one publication ID on a server board. -/
structure MultiPubState where
  status : Nat -- 0 none, 1 prepared, 2 published, 3 other
  material : Option PreparedMaterial
  approvals : Nat → Option ApprovalRecord
  publishedResult : Option Nat
  world : Nat → CardState

/-- Initial empty publication state on a given card world. -/
def initialPub (world : Nat → CardState) : MultiPubState :=
  { status := 0, material := none, approvals := fun _ => none, publishedResult := none, world := world }

/-- Per-member projection from `MultiPubState` into the `ReviewPublication` kernel state. -/
def projectMember (s : MultiPubState) (taskID : Nat) : Rp :=
  ⟨s.status, (s.approvals taskID).isSome⟩

/-- Checks that every prepared member matches its current board revision and has a
claimed standing execution. -/
def AllMembersMatchWorld (world : Nat → CardState) (ms : List VersionedMember) : Prop :=
  ∀ m ∈ ms,
    (world m.id).revision = m.revision ∧
    (world m.id).claim.held = true ∧
    claimStanding (world m.id).claim m.generation = true

/-- Checks whether a stored approval matches the publication material, prepared member
version, and current holder identity. -/
def approvalMatches (mat : PreparedMaterial) (world : Nat → CardState)
    (m : VersionedMember) (a : ApprovalRecord) : Bool :=
  decide (a.digest = mat.materialDigest ∧ a.revision = m.revision ∧ a.generation = m.generation ∧
    a.clientID = (world m.id).clientID ∧ a.execID = (world m.id).execID)

/-- Exact set equality between requested authority task IDs and prepared members. -/
def SameMemberSet (reqIDs : List Nat) (ms : List VersionedMember) : Prop :=
  ∀ id, id ∈ reqIDs ↔ ∃ m ∈ ms, m.id = id

/-- Decidable finite check corresponding to `SameMemberSet`. -/
def sameMemberSetBool (reqIDs : List Nat) (ms : List VersionedMember) : Bool :=
  reqIDs.all (fun id => ms.any (fun m => decide (m.id = id))) &&
  ms.all (fun m => reqIDs.any (fun id => decide (id = m.id)))

theorem sameMemberSetBool_iff (reqIDs : List Nat) (ms : List VersionedMember) :
    sameMemberSetBool reqIDs ms = true ↔ SameMemberSet reqIDs ms := by
  simp only [sameMemberSetBool, SameMemberSet, Bool.and_eq_true, List.all_eq_true,
    List.any_eq_true, decide_eq_true_eq]
  constructor
  · rintro ⟨h1, h2⟩ id
    constructor
    · intro hid
      obtain ⟨m, hm, heq⟩ := h1 id hid
      exact ⟨m, hm, heq⟩
    · rintro ⟨m, hm, rfl⟩
      obtain ⟨id', hid', heq⟩ := h2 m hm
      rwa [← heq]
  · intro h
    refine ⟨fun id hid => (h id).mp hid, fun m hm => ⟨m.id, (h m.id).mpr ⟨m, hm, rfl⟩, rfl⟩⟩

/-- Exact scope containment: every changed claimed card belongs to the confirmed member set. -/
def WithinMemberScope (changedClaimedIDs : List Nat) (ms : List VersionedMember) : Prop :=
  ∀ id ∈ changedClaimedIDs, ∃ m ∈ ms, m.id = id

/-- Decidable finite check corresponding to `WithinMemberScope`. -/
def withinMemberScopeBool (changedClaimedIDs : List Nat) (ms : List VersionedMember) : Bool :=
  changedClaimedIDs.all (fun id => ms.any (fun m => decide (m.id = id)))

theorem withinMemberScopeBool_iff (changedClaimedIDs : List Nat) (ms : List VersionedMember) :
    withinMemberScopeBool changedClaimedIDs ms = true ↔ WithinMemberScope changedClaimedIDs ms := by
  simp only [withinMemberScopeBool, WithinMemberScope, List.all_eq_true, List.any_eq_true,
    decide_eq_true_eq]

/-- Valid partial (or complete) prepared state (models any intermediate or post-restart
persisted `prepared` publication where already-recorded approvals are consistent). -/
def ValidPartialPrepared (s : MultiPubState) (mat : PreparedMaterial) : Prop :=
  s.status = 1 ∧
  s.material = some mat ∧
  ValidMembers mat.members ∧
  AllMembersMatchWorld s.world mat.members ∧
  ∀ m ∈ mat.members, ∀ a, s.approvals m.id = some a → approvalMatches mat s.world m a = true

/-- One atomic server step of the joint publication handshake. Every step executes the
generated `ReviewPublication` kernel (and `RosterAssembly` / `ServerClaim` where applicable). -/
inductive PubStep : MultiPubState → MultiPubState → Prop where
  | startInline (s : MultiPubState) (mat : PreparedMaterial)
      (hValid : ValidMembers mat.members)
      (hLen : mat.members.length ≤ Machines.RosterAssembly.limit)
      (hMatch : AllMembersMatchWorld s.world mat.members)
      (hKernel : ∀ id, step RP rpParams (enc (projectMember s id))
        ⟨"prepare", [boolV true, boolV true, boolV true, boolV true, boolV true]⟩ =
        some (enc ⟨1, false⟩)) :
      PubStep s { s with status := 1, material := some mat, approvals := fun _ => none, publishedResult := none }
  | startPaged (s : MultiPubState) (mat : PreparedMaterial) (pages : List (List VersionedMember))
      (hValid : ValidMembers mat.members)
      (hPages : ValidRosterPages pages mat.members)
      (hMatch : AllMembersMatchWorld s.world mat.members)
      (hKernel : ∀ id, step RP rpParams (enc (projectMember s id))
        ⟨"prepare", [boolV true, boolV true, boolV true, boolV true, boolV true]⟩ =
        some (enc ⟨1, false⟩)) :
      PubStep s { s with status := 1, material := some mat, approvals := fun _ => none, publishedResult := none }
  | prepareRetry (s : MultiPubState) (mat req : PreparedMaterial)
      (hMat : s.material = some mat)
      (hID : req.pubID = mat.pubID)
      (hKernel : step RP rpParams (enc (projectMember s 0))
        ⟨"prepareRetry", [boolV (samePrepareRequest mat req)]⟩ = some (enc (projectMember s 0))) :
      PubStep s s
  | confirmMember (s : MultiPubState) (mat : PreparedMaterial) (m : VersionedMember)
      (reqDigest reqRev reqGen presGen presTokenGen : Nat)
      (hMat : s.material = some mat)
      (hMem : m ∈ mat.members)
      (appr : ApprovalRecord)
      (hRec : appr = ⟨reqDigest, reqRev, reqGen, (s.world m.id).clientID, (s.world m.id).execID⟩)
      (hKernel : step RP rpParams (enc (projectMember s m.id))
        ⟨"confirm", [
          boolV (decide (reqDigest = mat.materialDigest)),
          boolV (decide (m.revision = reqRev ∧ m.generation = reqGen)),
          boolV (decide ((s.world m.id).revision = reqRev)),
          boolV (holderWriteOk (s.world m.id).claim presGen presTokenGen),
          boolV (decide ((s.world m.id).claim.gen = reqGen)),
          boolV (match s.approvals m.id with | none => false | some old => decide (old = appr))
        ]⟩ = some (enc { projectMember s m.id with approved := true })) :
      PubStep s { s with approvals := fun id => if id = m.id then some appr else s.approvals id }
  | commitPublish (s : MultiPubState) (mat : PreparedMaterial)
      (reqOp reqDigest : Nat) (reqMemberIDs changedClaimedIDs : List Nat) (resultVal : Nat)
      (hMat : s.material = some mat)
      (hNonEmpty : mat.members ≠ [])
      (hBind : step RP rpParams (enc (projectMember s 0))
        ⟨"bindPrepared", [
          boolV (decide (reqOp = mat.operation)),
          boolV (decide (reqDigest = mat.materialDigest)),
          boolV (sameMemberSetBool reqMemberIDs mat.members)
        ]⟩ = some (enc (projectMember s 0)))
      (hValidate : ∀ m ∈ mat.members,
        step RP rpParams (enc (projectMember s m.id))
          ⟨"validateMember", [
            boolV (decide ((s.world m.id).revision = m.revision)),
            boolV (claimStanding (s.world m.id).claim m.generation),
            boolV (match s.approvals m.id with | none => false | some a => approvalMatches mat s.world m a)
          ]⟩ = some (enc (projectMember s m.id)))
      (hScope : ∀ m ∈ mat.members,
        step RP rpParams (enc (projectMember s m.id))
          ⟨"commit", [
            boolV true,
            boolV (withinMemberScopeBool changedClaimedIDs mat.members),
            boolV true
          ]⟩ = some (enc { projectMember s m.id with status := 2 })) :
      PubStep s { s with status := 2, publishedResult := some resultVal }
  | replayPublish (s : MultiPubState) (mat : PreparedMaterial) (reqOp reqDigest : Nat)
      (hMat : s.material = some mat)
      (hKernel : step RP rpParams (enc (projectMember s 0))
        ⟨"replayPublished", [
          boolV (decide (reqOp = mat.operation)),
          boolV (decide (reqDigest = mat.materialDigest))
        ]⟩ = some (enc (projectMember s 0))) :
      PubStep s s

/-- Reflexive-transitive closure of `PubStep`. -/
inductive PubPath : MultiPubState → MultiPubState → Prop where
  | nil (s) : PubPath s s
  | cons : PubStep s₁ s₂ → PubPath s₂ s₃ → PubPath s₁ s₃

theorem PubPath.append {s₁ s₂ s₃ : MultiPubState} (p : PubPath s₁ s₂) (q : PubPath s₂ s₃) :
    PubPath s₁ s₃ := by
  induction p with
  | nil => exact q
  | cons e _ ih => exact .cons e (ih q)

/-- Predicate stating that `commitPublish` with the given operation, digest, member set,
and changed claimed card scope is admitted on state `s` for material `mat`. -/
def CommitAdmitted (s : MultiPubState) (mat : PreparedMaterial)
    (reqOp reqDigest : Nat) (reqMemberIDs changedClaimedIDs : List Nat) : Prop :=
  s.material = some mat ∧
  mat.members ≠ [] ∧
  step RP rpParams (enc (projectMember s 0))
    ⟨"bindPrepared", [
      boolV (decide (reqOp = mat.operation)),
      boolV (decide (reqDigest = mat.materialDigest)),
      boolV (sameMemberSetBool reqMemberIDs mat.members)
    ]⟩ = some (enc (projectMember s 0)) ∧
  (∀ m ∈ mat.members,
    step RP rpParams (enc (projectMember s m.id))
      ⟨"validateMember", [
        boolV (decide ((s.world m.id).revision = m.revision)),
        boolV (claimStanding (s.world m.id).claim m.generation),
        boolV (match s.approvals m.id with | none => false | some a => approvalMatches mat s.world m a)
      ]⟩ = some (enc (projectMember s m.id))) ∧
  (∀ m ∈ mat.members,
    step RP rpParams (enc (projectMember s m.id))
      ⟨"commit", [
        boolV true,
        boolV (withinMemberScopeBool changedClaimedIDs mat.members),
        boolV true
      ]⟩ = some (enc { projectMember s m.id with status := 2 }))

/-! ## Multi-holder safety theorems -/

/-- Missing valid confirmation for any member blocks any `PubStep` from transitioning
a `prepared` publication to `published`. -/
theorem missing_member_confirmation_blocks_commit {s s' : MultiPubState} {mat : PreparedMaterial}
    (hStat : s.status = 1) (hMat : s.material = some mat)
    (hMissing : ∃ m ∈ mat.members, s.approvals m.id = none)
    (hStep : PubStep s s') : s'.status ≠ 2 := by
  cases hStep with
  | startInline => simp
  | startPaged => simp
  | prepareRetry => simp [hStat]
  | confirmMember => simp [hStat]
  | replayPublish => simp [hStat]
  | commitPublish mat' _ _ _ _ _ hMat' _ _ hVal _ =>
    rw [hMat] at hMat'; cases hMat'
    obtain ⟨m, hm, hnone⟩ := hMissing
    have hv := hVal m hm
    rw [step_validateMember] at hv
    simp [projectMember, hnone] at hv

/-- Any drift in member revision, standing generation/status (takeover), approval identity,
operation name, material digest, member set, or write scope invalidates `CommitAdmitted`. -/
theorem stale_version_or_digest_invalidates_commit {s : MultiPubState} {mat : PreparedMaterial}
    {reqOp reqDigest : Nat} {reqMemberIDs changedClaimedIDs : List Nat}
    (hDrift :
      (∃ m ∈ mat.members, (s.world m.id).revision ≠ m.revision) ∨
      (∃ m ∈ mat.members, claimStanding (s.world m.id).claim m.generation = false) ∨
      (∃ m ∈ mat.members, ∀ a, s.approvals m.id = some a → approvalMatches mat s.world m a = false) ∨
      reqOp ≠ mat.operation ∨
      reqDigest ≠ mat.materialDigest ∨
      ¬ SameMemberSet reqMemberIDs mat.members ∨
      ¬ WithinMemberScope changedClaimedIDs mat.members) :
    ¬ CommitAdmitted s mat reqOp reqDigest reqMemberIDs changedClaimedIDs := by
  rintro ⟨_, hne, hBind, hVal, hCommit⟩
  rcases hDrift with ⟨m, hm, hrev⟩ | ⟨m, hm, hst⟩ | ⟨m, hm, happ⟩ | hop | hdig | hmem | hscope
  · have hv := hVal m hm; rw [step_validateMember] at hv; simp [hrev] at hv
  · have hv := hVal m hm; rw [step_validateMember] at hv; simp [hst] at hv
  · have hv := hVal m hm; rw [step_validateMember] at hv
    cases ha : s.approvals m.id with
    | none => simp [projectMember, ha] at hv
    | some a => have hf := happ a ha; simp [ha, hf] at hv
  · rw [step_bindPrepared] at hBind; simp [hop] at hBind
  · rw [step_bindPrepared] at hBind; simp [hdig] at hBind
  · rw [step_bindPrepared] at hBind
    have hf : sameMemberSetBool reqMemberIDs mat.members = false := by
      cases hb : sameMemberSetBool reqMemberIDs mat.members with
      | false => rfl
      | true => exact False.elim (hmem ((sameMemberSetBool_iff reqMemberIDs mat.members).mp hb))
    simp [hf] at hBind
  · obtain ⟨m, hm⟩ := List.exists_mem_of_ne_nil mat.members hne
    have hc := hCommit m hm
    rw [step_commit] at hc
    have hf : withinMemberScopeBool changedClaimedIDs mat.members = false := by
      cases hb : withinMemberScopeBool changedClaimedIDs mat.members with
      | false => rfl
      | true => exact False.elim (hscope ((withinMemberScopeBool_iff changedClaimedIDs mat.members).mp hb))
    simp [hf] at hc

/-- Specifically, any drift in a member's revision or standing claim (takeover) prevents
every `PubStep` from moving a `prepared` state into `published`. -/
theorem stale_world_blocks_any_commit_step {s s' : MultiPubState} {mat : PreparedMaterial}
    (hStat : s.status = 1) (hMat : s.material = some mat)
    (hDrift :
      (∃ m ∈ mat.members, (s.world m.id).revision ≠ m.revision) ∨
      (∃ m ∈ mat.members, claimStanding (s.world m.id).claim m.generation = false))
    (hStep : PubStep s s') : s'.status ≠ 2 := by
  cases hStep with
  | startInline => simp
  | startPaged => simp
  | prepareRetry => simp [hStat]
  | confirmMember => simp [hStat]
  | replayPublish => simp [hStat]
  | commitPublish mat' _ _ _ _ _ hMat' _ _ hVal _ =>
    rw [hMat] at hMat'; cases hMat'
    rcases hDrift with ⟨m, hm, hrev⟩ | ⟨m, hm, hst⟩
    · have hv := hVal m hm; rw [step_validateMember] at hv; simp [hrev] at hv
    · have hv := hVal m hm; rw [step_validateMember] at hv; simp [hst] at hv

/-- Writing a claimed card outside the confirmed member set is refused by `commitPublish`. -/
theorem outside_scope_claimed_write_refused {s : MultiPubState} {mat : PreparedMaterial}
    {reqOp reqDigest : Nat} {reqMemberIDs changedClaimedIDs : List Nat}
    (hOutside : ∃ id ∈ changedClaimedIDs, ∀ m ∈ mat.members, m.id ≠ id) :
    ¬ CommitAdmitted s mat reqOp reqDigest reqMemberIDs changedClaimedIDs := by
  apply stale_version_or_digest_invalidates_commit
  right; right; right; right; right; right
  intro hWithin
  obtain ⟨id, hid, hnot⟩ := hOutside
  obtain ⟨m, hm, hEq⟩ := hWithin id hid
  exact hnot m hm hEq

/-! ## Multi-holder progress theorems -/

private theorem mem_id_inj {ms : List VersionedMember} (hNodup : (ms.map (·.id)).Nodup) :
    ∀ x ∈ ms, ∀ y ∈ ms, x.id = y.id → x = y := by
  induction ms with
  | nil => intro x hx; cases hx
  | cons hd tl ih =>
    simp only [List.map_cons, List.nodup_cons] at hNodup
    obtain ⟨hNotIn, hTlNodup⟩ := hNodup
    intro x hx y hy hxy
    rcases List.mem_cons.mp hx with rfl | hx' <;> rcases List.mem_cons.mp hy with rfl | hy'
    · rfl
    · exfalso; exact hNotIn (List.mem_map.mpr ⟨y, hy', hxy.symm⟩)
    · exfalso; exact hNotIn (List.mem_map.mpr ⟨x, hx', hxy⟩)
    · exact ih hTlNodup x hx' y hy' hxy

/-- Helper: confirming one member `m` from a `ValidPartialPrepared` state succeeds
(including idempotent replay if already approved) and preserves `ValidPartialPrepared`. -/
private theorem confirm_one_member_step {s : MultiPubState} {mat : PreparedMaterial} {m : VersionedMember}
    (hPartial : ValidPartialPrepared s mat) (hm : m ∈ mat.members) :
    ∃ s', PubStep s s' ∧ ValidPartialPrepared s' mat ∧
      (s'.approvals m.id).isSome = true ∧
      (∀ id, (s.approvals id).isSome = true → (s'.approvals id).isSome = true) ∧
      s'.world = s.world := by
  obtain ⟨hStat, hMat, hValid, hWorld, hApp⟩ := hPartial
  obtain ⟨hRev, hHeld, hStand⟩ := hWorld m hm
  have hHolder : holderWriteOk (s.world m.id).claim m.generation m.generation = true :=
    standing_implies_holder _ _ hStand
  have hGenEq : (s.world m.id).claim.gen = m.generation :=
    ((claimStanding_iff _ _).mp hStand).2
  let appr : ApprovalRecord :=
    ⟨mat.materialDigest, m.revision, m.generation, (s.world m.id).clientID, (s.world m.id).execID⟩
  have hStep : PubStep s { s with approvals := fun id => if id = m.id then some appr else s.approvals id } := by
    refine PubStep.confirmMember s mat m mat.materialDigest m.revision m.generation m.generation m.generation
      hMat hm appr rfl ?_
    rw [step_confirm]
    simp only [projectMember, hStat, hRev, hHolder, hGenEq, decide_true, true_and]
    cases hold : s.approvals m.id with
    | none => simp
    | some old =>
      have hOldMatch := hApp m hm old hold
      simp only [approvalMatches, decide_eq_true_eq] at hOldMatch
      have hEq : old = appr := by
        cases old
        simp only [appr] at hOldMatch ⊢
        obtain ⟨rfl, rfl, rfl, rfl, rfl⟩ := hOldMatch
        rfl
      simp [hEq]
  refine ⟨_, hStep, ?_, ?_, ?_, rfl⟩
  · refine ⟨hStat, hMat, hValid, hWorld, ?_⟩
    intro m' hm' a ha
    by_cases hId : m'.id = m.id
    · simp only [hId, ite_true] at ha
      cases ha
      have hEqM : m' = m := mem_id_inj hValid.2.1 m' hm' m hm hId
      subst hEqM
      simp [approvalMatches, appr]
    · simp only [hId, ite_false] at ha
      exact hApp m' hm' a ha
  · simp
  · intro id hid
    by_cases hId : id = m.id <;> simp [hId, hid]

/-- Helper: confirming a list `order` of members of `mat.members` in arbitrary order
via a finite `PubPath`. -/
private theorem confirm_order_path {s : MultiPubState} {mat : PreparedMaterial}
    (order : List VersionedMember) (hSub : ∀ m ∈ order, m ∈ mat.members)
    (hPartial : ValidPartialPrepared s mat) :
    ∃ s', PubPath s s' ∧ ValidPartialPrepared s' mat ∧
      (∀ m ∈ order, (s'.approvals m.id).isSome = true) ∧
      (∀ id, (s.approvals id).isSome = true → (s'.approvals id).isSome = true) ∧
      s'.world = s.world := by
  induction order generalizing s with
  | nil =>
    exact ⟨s, .nil s, hPartial, (by intro m hm; cases hm), fun _ h => h, rfl⟩
  | cons hd tl ih =>
    have hHdMem : hd ∈ mat.members := hSub hd (List.mem_cons_self ..)
    have hTlSub : ∀ m ∈ tl, m ∈ mat.members := fun m hm => hSub m (List.mem_cons_of_mem _ hm)
    obtain ⟨s1, hStep1, hPart1, hAppHd, hMono1, hW1⟩ := confirm_one_member_step hPartial hHdMem
    obtain ⟨s2, hPath2, hPart2, hAppTl, hMono2, hW2⟩ := ih hTlSub hPart1
    refine ⟨s2, .cons hStep1 hPath2, hPart2, ?_, ?_, hW2.trans hW1⟩
    · intro m hm
      rcases List.mem_cons.mp hm with rfl | htl
      · exact hMono2 m.id hAppHd
      · exact hAppTl m htl
    · intro id hid
      exact hMono2 id (hMono1 id hid)

/-- Helper: once every member in `mat.members` is approved in a `ValidPartialPrepared` state,
`commitPublish` transitions to `published` and `replayPublish` succeeds unchanged. -/
private theorem commit_and_replay_from_all_approved {s : MultiPubState} {mat : PreparedMaterial}
    (resultVal : Nat)
    (hPartial : ValidPartialPrepared s mat)
    (hAll : ∀ m ∈ mat.members, (s.approvals m.id).isSome = true) :
    ∃ sFinal, PubStep s sFinal ∧ sFinal.status = 2 ∧ sFinal.material = some mat ∧
      PubStep sFinal sFinal := by
  obtain ⟨hStat, hMat, hValid, hWorld, hApp⟩ := hPartial
  obtain ⟨hNonEmpty, _, _⟩ := hValid
  let reqIDs := mat.members.map (·.id)
  have hSameBool : sameMemberSetBool reqIDs mat.members = true := by
    rw [sameMemberSetBool_iff]
    intro id; simp [reqIDs]
  have hWithinBool : withinMemberScopeBool reqIDs mat.members = true := by
    rw [withinMemberScopeBool_iff]
    intro id hid; simpa [reqIDs] using hid
  have hCommit : PubStep s { s with status := 2, publishedResult := some resultVal } := by
    refine PubStep.commitPublish s mat mat.operation mat.materialDigest reqIDs reqIDs resultVal
      hMat hNonEmpty ?_ ?_ ?_
    · rw [step_bindPrepared]
      simp [projectMember, hStat, hSameBool]
    · intro m hm
      obtain ⟨hRev, _, hStand⟩ := hWorld m hm
      have hSome := hAll m hm
      cases ha : s.approvals m.id with
      | none => simp [ha] at hSome
      | some a =>
        have hMatch := hApp m hm a ha
        rw [step_validateMember]
        simp [projectMember, hStat, hRev, hStand, ha, hMatch]
    · intro m hm
      have hSome := hAll m hm
      rw [step_commit]
      simp [projectMember, hStat, hSome, hWithinBool]
  refine ⟨_, hCommit, rfl, hMat, ?_⟩
  refine PubStep.replayPublish _ mat mat.operation mat.materialDigest hMat ?_
  rw [step_replayPublished]
  simp [projectMember]

/-- Multi-holder progress from ANY partially-confirmed valid `prepared` state (including
after server restart): as long as unconfirmed members keep their prepared revisions and
standing executions (even with lapsed leases `live = false`) and confirm in any order
`order` covering all unconfirmed members, a finite `PubPath` reaches `published` and
subsequent `replayPublish` succeeds unchanged. -/
theorem multi_holder_publication_progress_from_partial {s : MultiPubState} {mat : PreparedMaterial}
    (order : List VersionedMember) (resultVal : Nat)
    (hPartial : ValidPartialPrepared s mat)
    (hSub : ∀ m ∈ order, m ∈ mat.members)
    (hCoversUnconfirmed : ∀ m ∈ mat.members, s.approvals m.id = none → m ∈ order) :
    ∃ sFinal, PubPath s sFinal ∧ sFinal.status = 2 ∧ sFinal.material = some mat ∧ PubStep sFinal sFinal := by
  obtain ⟨sConf, hPathConf, hPartConf, hOrderApp, hMono, _⟩ := confirm_order_path order hSub hPartial
  have hAllApp : ∀ m ∈ mat.members, (sConf.approvals m.id).isSome = true := by
    intro m hm
    cases ha : s.approvals m.id with
    | none => exact hOrderApp m (hCoversUnconfirmed m hm ha)
    | some a => exact hMono m.id (by simp [ha])
  obtain ⟨sFinal, hCommit, hPub, hMat', hReplay⟩ := commit_and_replay_from_all_approved resultVal hPartConf hAllApp
  exact ⟨sFinal, hPathConf.append (.cons hCommit (.nil sFinal)), hPub, hMat', hReplay⟩

/-- Full multi-holder publication progress from the initial `none` state for ANY finite
non-empty valid member group `mat.members` — handling both single-page (`≤ 256`, via
`startInline`) and multi-page (`> 256`, via `RosterAssembly` `splitPages` + `startPaged`) —
and ANY confirmation order `order` covering `mat.members`.
Does not require unexpired leases (`claim.live` may be `false`), only `ServerClaim.standing`. -/
theorem multi_holder_publication_progress (world : Nat → CardState) (mat : PreparedMaterial)
    (order : List VersionedMember) (resultVal : Nat)
    (hValid : ValidMembers mat.members)
    (hWorld : AllMembersMatchWorld world mat.members)
    (hSub : ∀ m ∈ order, m ∈ mat.members)
    (hCovers : ∀ m ∈ mat.members, m ∈ order) :
    ∃ sFinal, PubPath (initialPub world) sFinal ∧ sFinal.status = 2 ∧ sFinal.material = some mat ∧ PubStep sFinal sFinal := by
  have hStart : PubStep (initialPub world)
      { initialPub world with status := 1, material := some mat, approvals := fun _ => none, publishedResult := none } := by
    by_cases hLen : mat.members.length ≤ Machines.RosterAssembly.limit
    · refine PubStep.startInline (initialPub world) mat hValid hLen hWorld ?_
      intro id; rw [step_prepare]; simp [projectMember, initialPub]
    · refine PubStep.startPaged (initialPub world) mat (splitPages mat.members)
        hValid (splitPages_valid hValid.1) hWorld ?_
      intro id; rw [step_prepare]; simp [projectMember, initialPub]
  have hPart : ValidPartialPrepared
      { initialPub world with status := 1, material := some mat, approvals := fun _ => none, publishedResult := none }
      mat := by
    refine ⟨rfl, rfl, hValid, hWorld, ?_⟩
    intro m _ a ha; cases ha
  obtain ⟨sFinal, hRest, hPub, hMat', hReplay⟩ :=
    multi_holder_publication_progress_from_partial order resultVal hPart hSub (fun m hm _ => hCovers m hm)
  exact ⟨sFinal, .cons hStart hRest, hPub, hMat', hReplay⟩

/-- When member versions or executions drift (revision change or takeover) on `sOld.world`,
the stale prepared publication `oldMat` cannot commit, while a fresh publication `freshMat`
with a distinct publication ID bound to the current revisions and standing generations
reaches `published`. -/
theorem stale_publication_replaced_by_fresh_succeeds
    (sOld : MultiPubState) (oldMat freshMat : PreparedMaterial)
    (order : List VersionedMember) (resultVal : Nat)
    (hStat : sOld.status = 1)
    (hOldMat : sOld.material = some oldMat)
    (hDrift :
      (∃ m ∈ oldMat.members, (sOld.world m.id).revision ≠ m.revision) ∨
      (∃ m ∈ oldMat.members, claimStanding (sOld.world m.id).claim m.generation = false))
    (hFreshID : freshMat.pubID ≠ oldMat.pubID)
    (hFreshValid : ValidMembers freshMat.members)
    (hFreshMatch : AllMembersMatchWorld sOld.world freshMat.members)
    (hSub : ∀ m ∈ order, m ∈ freshMat.members)
    (hCovers : ∀ m ∈ freshMat.members, m ∈ order) :
    (∀ s', PubStep sOld s' → s'.status ≠ 2) ∧
    (∃ sFinal, PubPath (initialPub sOld.world) sFinal ∧ sFinal.status = 2 ∧
      sFinal.material = some freshMat ∧ freshMat.pubID ≠ oldMat.pubID ∧ PubStep sFinal sFinal) := by
  refine ⟨?_, ?_⟩
  · intro s' hStep
    exact stale_world_blocks_any_commit_step hStat hOldMat hDrift hStep
  · obtain ⟨sFinal, hPath, hPub, hMat', hReplay⟩ :=
      multi_holder_publication_progress sOld.world freshMat order resultVal
        hFreshValid hFreshMatch hSub hCovers
    exact ⟨sFinal, hPath, hPub, hMat', hFreshID, hReplay⟩

def audited : List Lean.Name := [
  ``claimStanding_iff,
  ``holderWriteOk_iff,
  ``standing_implies_holder,
  ``splitPages_valid,
  ``sameMemberSetBool_iff,
  ``withinMemberScopeBool_iff,
  ``missing_member_confirmation_blocks_commit,
  ``stale_version_or_digest_invalidates_commit,
  ``stale_world_blocks_any_commit_step,
  ``outside_scope_claimed_write_refused,
  ``multi_holder_publication_progress_from_partial,
  ``multi_holder_publication_progress,
  ``stale_publication_replaced_by_fresh_succeeds
]

end KanderFormal.Proofs.ReviewPublicationProgress
