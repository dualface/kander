import KanderFormal.Proofs.ReviewPublication
import KanderFormal.Proofs.ReviewPublicationRoster
import KanderFormal.Proofs.ServerClaim

/-
Multi-holder joint review publication model and progress/safety theorems.

Bridges three production Lean kernels:
  1. `ReviewPublication` (`Machines/ReviewPublication.lean`): per-member handshake
     projection (`prepare`, `prepareRetry`, `confirm`, `bindPrepared`,
     `replayPublished`, `validateMember`, `commit`).
  2. `RosterAssembly` (`Machines/RosterAssembly.lean`, bridged via
     `Proofs/ReviewPublicationRoster.lean`): persisted roster-part upload
     (`partSize`, `publicationPage`, `repeat`) and assembly (`partBinding`,
     `material`) deriving `rosterOk` from `rosterParts` for arbitrary finite
     rosters (`≤ 256` single-page and `> 256` multi-page).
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

/-- Deduplicated non-empty valid member versions (`revision > 0`, `generation > 0`). -/
def ValidMembers (ms : List VersionedMember) : Prop :=
  ms ≠ [] ∧ (ms.map (·.id)).Nodup ∧ ∀ m ∈ ms, m.revision > 0 ∧ m.generation > 0

/-- Multi-holder publication state for one publication ID on a server board,
including persisted roster-part storage `rosterParts`. -/
structure MultiPubState where
  status : Nat -- 0 none, 1 prepared, 2 published, 3 other
  material : Option PreparedMaterial
  approvals : Nat → Option ApprovalRecord
  publishedResult : Option Nat
  rosterParts : RosterStore
  world : Nat → CardState

/-- Initial empty publication state on a given card world with an empty roster-part store. -/
def initialPub (world : Nat → CardState) : MultiPubState :=
  { status := 0
    material := none
    approvals := fun _ => none
    publishedResult := none
    rosterParts := emptyRosterStore
    world := world }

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

/-- Decidable finite check for full-roster revision freshness (`rosterRevMatch`). -/
def allMembersRevMatchBool (world : Nat → CardState) (ms : List VersionedMember) : Bool :=
  ms.all (fun m => decide ((world m.id).revision = m.revision))

theorem allMembersRevMatchBool_iff (world : Nat → CardState) (ms : List VersionedMember) :
    allMembersRevMatchBool world ms = true ↔ ∀ m ∈ ms, (world m.id).revision = m.revision := by
  simp [allMembersRevMatchBool]

/-- Decidable finite check for full-roster claimed standing freshness (`rosterStanding`). -/
def allMembersStandingBool (world : Nat → CardState) (ms : List VersionedMember) : Bool :=
  ms.all (fun m => (world m.id).claim.held && claimStanding (world m.id).claim m.generation)

theorem allMembersStandingBool_iff (world : Nat → CardState) (ms : List VersionedMember) :
    allMembersStandingBool world ms = true ↔
      ∀ m ∈ ms, (world m.id).claim.held = true ∧ claimStanding (world m.id).claim m.generation = true := by
  simp [allMembersStandingBool]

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

/-- An independent card write or a fresh execution taking over the claim. -/
inductive Change where
  | revise
  | takeover (clientID execID : Nat)

def changed (c : CardState) : Change → CardState
  | .revise => { c with revision := c.revision + 1 }
  | .takeover client exec => ⟨c.revision, ⟨c.claim.held, 2, c.claim.gen + 1, true⟩, client, exec⟩

def interfere (s : MultiPubState) (id : Nat) (d : Change) : MultiPubState :=
  { s with world := fun i => if i = id then changed (s.world i) d else s.world i }

/-- A restart presents the current holder credentials to the actual takeover kernel. -/
inductive CanChange (c : CardState) : Change → Prop where
  | revise : CanChange c .revise
  | takeover {client exec : Nat} (fresh : exec ≠ c.execID)
      (kernel : step ServerClaim.M (fun _ => c.claim.gen + 1) (ServerClaim.enc c.claim)
        ⟨"takeover", [natV c.claim.gen, boolV true, boolV true, natV c.claim.gen, natV c.claim.gen]⟩ =
        some (ServerClaim.enc (changed c (.takeover client exec)).claim)) :
      CanChange c (.takeover client exec)

/-- Atomic publication steps interleave with independent member changes. -/
inductive PubStep : MultiPubState → MultiPubState → Prop where
  | concurrentChange (s : MultiPubState) (id : Nat) (d : Change) (h : CanChange (s.world id) d) :
      PubStep s (interfere s id d)
  | uploadRosterPart (s : MultiPubState) (pubID clientID : Nat) (part : StoredRosterPart)
      (hCount : part.binding.count > 0)
      (hOwner : part.pubID = pubID ∧ part.clientID = clientID)
      (hFresh : s.rosterParts pubID clientID part.binding.digest part.index = none)
      (hPage : rosterCheck "publicationPage"
        [RosterAssembly.partOK part.members.length 0,
         decide (part.index < part.binding.count),
         decide (part.index + 1 = part.binding.count),
         decide (part.members.length = Machines.RosterAssembly.limit)] = true)
      (hVersions : ∀ m ∈ part.members, m.revision > 0 ∧ m.generation > 0)
      (hMatch : AllMembersMatchWorld s.world part.members) :
      PubStep s { s with rosterParts := storePut s.rosterParts pubID clientID part.binding.digest part.index part }
  | repeatRosterPart (s : MultiPubState) (pubID clientID : Nat) (part old : StoredRosterPart)
      (hCount : part.binding.count > 0)
      (hOwner : part.pubID = pubID ∧ part.clientID = clientID)
      (hStored : s.rosterParts pubID clientID part.binding.digest part.index = some old)
      (hRepeat : rosterCheck "repeat" [true, decide (old = part)] = true) :
      PubStep s s
  | startInline (s : MultiPubState) (mat : PreparedMaterial)
      (hValid : ValidMembers mat.members)
      (hLen : mat.members.length ≤ Machines.RosterAssembly.limit)
      (hMatch : AllMembersMatchWorld s.world mat.members)
      (hKernel : ∀ id, step RP rpParams (enc (projectMember s id))
        ⟨"prepare", [boolV true, boolV true, boolV true, boolV true, boolV true]⟩ =
        some (enc ⟨1, false⟩)) :
      PubStep s { s with status := 1, material := some mat, approvals := fun _ => none, publishedResult := none }
  | startPaged (s : MultiPubState) (clientID : Nat) (mat : PreparedMaterial)
      (binding : RosterBinding) (rosterDigest : RosterDigestFn)
      (hAssembled : readPublicationRosterModel s.rosterParts mat.pubID clientID mat.operation
        mat.materialDigest binding rosterDigest = some mat.members)
      (hValid : ValidMembers mat.members)
      (hMatch : AllMembersMatchWorld s.world mat.members)
      (hKernel : ∀ id, step RP rpParams (enc (projectMember s id))
        ⟨"prepare", [
          boolV true,
          boolV (readPublicationRosterModel s.rosterParts mat.pubID clientID mat.operation
            mat.materialDigest binding rosterDigest).isSome,
          boolV true, boolV true, boolV true]⟩ =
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
          boolV (allMembersRevMatchBool s.world mat.members),
          boolV (allMembersStandingBool s.world mat.members),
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

/-! ## Persisted roster-part upload and assembly progress -/

/-- Before any roster parts are uploaded (`emptyRosterStore`), `readPublicationRosterModel`
returns `none` (`rosterOk = false`) and `ReviewPublication.prepare` refuses the paged request
(matching the initial `CodeRosterIncomplete` refusal in `preparePublicationRoster`). -/
theorem empty_roster_store_blocks_paged_prepare (world : Nat → CardState)
    (pubID clientID op materialDigest id : Nat) (binding : RosterBinding) (rosterDigest : RosterDigestFn) :
    let res := readPublicationRosterModel (initialPub world).rosterParts pubID clientID op materialDigest binding rosterDigest
    res = none ∧
    step RP rpParams (enc (projectMember (initialPub world) id))
      ⟨"prepare", [boolV true, boolV res.isSome, boolV true, boolV true, boolV true]⟩ = none := by
  have hNone : readPublicationRosterModel emptyRosterStore pubID clientID op materialDigest binding rosterDigest = none := by
    unfold readPublicationRosterModel
    cases hc : binding.count with
    | zero => simp
    | succ k => simp [assemblePartsFrom, emptyRosterStore]
  refine ⟨hNone, ?_⟩
  simp only [initialPub, hNone, Option.isSome_none]
  rw [step_prepare]; simp

private theorem upload_pages_from {world : Nat → CardState}
    (pubID clientID : Nat) (binding : RosterBinding) (ms : List VersionedMember)
    (hValid : ValidMembers ms) (hWorld : AllMembersMatchWorld world ms)
    (hCount : binding.count = (splitPages ms).length) :
    ∀ k (rem : Nat) (hsum : k + rem = (splitPages ms).length) (s : MultiPubState),
        s.status = 0 → s.material = none → (∀ id, s.approvals id = none) →
        s.publishedResult = none → s.world = world →
        (∀ j (hj : j < k),
          s.rosterParts pubID clientID binding.digest j =
            some ⟨pubID, clientID, binding, j, (splitPages ms)[j]'(by omega)⟩) →
        (∀ j, k ≤ j → s.rosterParts pubID clientID binding.digest j = none) →
        ∃ s', PubPath s s' ∧
          s'.status = 0 ∧ s'.material = none ∧ (∀ id, s'.approvals id = none) ∧
          s'.publishedResult = none ∧ s'.world = world ∧
          (∀ j (hj : j < (splitPages ms).length),
            s'.rosterParts pubID clientID binding.digest j =
              some ⟨pubID, clientID, binding, j, (splitPages ms)[j]⟩) := by
  intro k rem
  induction rem generalizing k with
  | zero =>
    intro hsum s h0 hMat hApp hRes hW hPrev _
    have hk : k = (splitPages ms).length := by omega
    subst hk
    exact ⟨s, .nil s, h0, hMat, hApp, hRes, hW, fun j hj => hPrev j hj⟩
  | succ r ih =>
    intro hsum s h0 hMat hApp hRes hW hPrev hEmpty
    have hk : k < (splitPages ms).length := by omega
    have hCountPos : binding.count > 0 := by omega
    let part : StoredRosterPart := ⟨pubID, clientID, binding, k, (splitPages ms)[k]⟩
    have hPageOk := (splitPages_page_valid (ms := ms) k hk).2
    have hStep : PubStep s { s with rosterParts := storePut s.rosterParts pubID clientID binding.digest k part } := by
      refine PubStep.uploadRosterPart s pubID clientID part hCountPos ⟨rfl, rfl⟩
        (hEmpty k (Nat.le_refl k)) ?_ ?_ ?_
      · simpa [part, hCount] using hPageOk
      · intro m hm
        exact hValid.2.2 m (mem_splitPages_page hk hm)
      · intro m hm
        rw [hW]
        exact hWorld m (mem_splitPages_page hk hm)
    obtain ⟨s', hRest, h0', hMat', hApp', hRes', hW', hAll⟩ :=
      ih (k + 1) (by omega)
        { s with rosterParts := storePut s.rosterParts pubID clientID binding.digest k part }
        h0 hMat hApp hRes hW
        (by
          intro j hj
          by_cases hjk : j = k
          · subst hjk; simp [storePut, part]
          · have hlt : j < k := by omega
            simpa [storePut, hjk] using hPrev j hlt)
        (by
          intro j hj
          have hne : j ≠ k := by omega
          simpa [storePut, hne] using hEmpty j (by omega))
    exact ⟨s', .cons hStep hRest, h0', hMat', hApp', hRes', hW', hAll⟩

/-- Starting from `initialPub world` (empty `rosterParts`), uploading every page of
`splitPages ms` reaches a persisted store whose `readPublicationRosterModel` returns
`some ms` (deriving `rosterOk = true` from persisted `partBinding` and `material` checks). -/
theorem upload_pages_and_assemble (world : Nat → CardState)
    (pubID clientID op materialDigest : Nat) (ms : List VersionedMember)
    (rosterDigest : RosterDigestFn)
    (hValid : ValidMembers ms) (hWorld : AllMembersMatchWorld world ms) :
    let binding : RosterBinding := ⟨rosterDigest pubID op materialDigest ms, (splitPages ms).length⟩
    ∃ sParts, PubPath (initialPub world) sParts ∧
      sParts.status = 0 ∧ sParts.material = none ∧ (∀ id, sParts.approvals id = none) ∧
      sParts.publishedResult = none ∧ sParts.world = world ∧
      RosterAssembly.Send ms ms ∧
      readPublicationRosterModel sParts.rosterParts pubID clientID op materialDigest binding rosterDigest = some ms := by
  let binding : RosterBinding := ⟨rosterDigest pubID op materialDigest ms, (splitPages ms).length⟩
  obtain ⟨sParts, hPath, h0, hMat, hApp, hRes, hW, hAll⟩ :=
    upload_pages_from pubID clientID binding ms hValid hWorld rfl 0 (splitPages ms).length
      (Nat.zero_add _) (initialPub world) rfl rfl (fun _ => rfl) rfl rfl
      (fun j hj => by omega) (fun _ _ => rfl)
  have hNe : (splitPages ms).length ≠ 0 :=
    Nat.ne_of_gt (List.length_pos_iff.mpr (splitPages_ne_nil hValid.1))
  have hAss : assemblePartsFrom sParts.rosterParts pubID clientID binding 0 (splitPages ms).length = some ms := by
    have h := assemblePartsFrom_stored sParts.rosterParts pubID clientID binding (splitPages ms) hAll
      0 (splitPages ms).length (Nat.zero_add _)
    simpa [splitPages_flatten] using h
  have hRead : readPublicationRosterModel sParts.rosterParts pubID clientID op materialDigest binding rosterDigest = some ms := by
    unfold readPublicationRosterModel
    simp [binding, hNe, hAss, roster_material_true]
  exact ⟨sParts, hPath, h0, hMat, hApp, hRes, hW, RosterAssembly.bounded_suffix ms, hRead⟩

/-! ## Multi-holder safety theorems -/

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

/-- Missing valid confirmation for any member blocks any `PubStep` from transitioning
a `prepared` publication to `published`. -/
theorem missing_member_confirmation_blocks_commit {s s' : MultiPubState} {mat : PreparedMaterial}
    (hStat : s.status = 1) (hMat : s.material = some mat)
    (hMissing : ∃ m ∈ mat.members, s.approvals m.id = none)
    (hStep : PubStep s s') : s'.status ≠ 2 := by
  cases hStep with
  | concurrentChange => simp [interfere, hStat]
  | uploadRosterPart => simp [hStat]
  | repeatRosterPart => simp [hStat]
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

/-- Any drift in ANY member's revision or claimed standing execution (e.g. revision update
or takeover on member A) blocks confirmation by EVERY member (including an untouched member B
or an idempotent replay) on the stale prepared publication. -/
theorem stale_world_blocks_any_confirm_step {s s' : MultiPubState} {mat : PreparedMaterial}
    (hStat : s.status = 1) (hMat : s.material = some mat)
    (hDrift :
      (∃ m ∈ mat.members, (s.world m.id).revision ≠ m.revision) ∨
      (∃ m ∈ mat.members, (s.world m.id).claim.held = false) ∨
      (∃ m ∈ mat.members, claimStanding (s.world m.id).claim m.generation = false))
    (hStep : PubStep s s') : s'.approvals = s.approvals := by
  cases hStep with
  | concurrentChange => rfl
  | uploadRosterPart => rfl
  | repeatRosterPart => rfl
  | startInline _ _ _ _ hK =>
    have h0 := hK 0; rw [step_prepare] at h0; simp [projectMember, hStat] at h0
  | startPaged _ _ _ _ _ _ _ hK =>
    have h0 := hK 0; rw [step_prepare] at h0; simp [projectMember, hStat] at h0
  | prepareRetry => rfl
  | commitPublish => rfl
  | replayPublish => rfl
  | confirmMember mat' _ _ _ _ _ _ hMat' _ _ _ hK =>
    exfalso
    rw [hMat] at hMat'; cases hMat'
    rw [step_confirm] at hK
    rcases hDrift with ⟨m, hm, hrev⟩ | ⟨m, hm, hheld⟩ | ⟨m, hm, hst⟩
    · have hf : allMembersRevMatchBool s.world mat.members = false := by
        cases hb : allMembersRevMatchBool s.world mat.members with
        | false => rfl
        | true => exact False.elim (hrev ((allMembersRevMatchBool_iff s.world mat.members).mp hb m hm))
      simp [hf] at hK
    · have hf : allMembersStandingBool s.world mat.members = false := by
        cases hb : allMembersStandingBool s.world mat.members with
        | false => rfl
        | true =>
          have h := ((allMembersStandingBool_iff s.world mat.members).mp hb m hm).1
          simp [hheld] at h
      simp [hf] at hK
    · have hf : allMembersStandingBool s.world mat.members = false := by
        cases hb : allMembersStandingBool s.world mat.members with
        | false => rfl
        | true =>
          have h := ((allMembersStandingBool_iff s.world mat.members).mp hb m hm).2
          simp [hst] at h
      simp [hf] at hK

/-- Specifically, any drift in a member's revision or standing claim (takeover) prevents
every `PubStep` from moving a `prepared` state into `published`. -/
theorem stale_world_blocks_any_commit_step {s s' : MultiPubState} {mat : PreparedMaterial}
    (hStat : s.status = 1) (hMat : s.material = some mat)
    (hDrift :
      (∃ m ∈ mat.members, (s.world m.id).revision ≠ m.revision) ∨
      (∃ m ∈ mat.members, claimStanding (s.world m.id).claim m.generation = false))
    (hStep : PubStep s s') : s'.status ≠ 2 := by
  cases hStep with
  | concurrentChange => simp [interfere, hStat]
  | uploadRosterPart => simp [hStat]
  | repeatRosterPart => simp [hStat]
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

private theorem confirm_one_member_step {s : MultiPubState} {mat : PreparedMaterial} {m : VersionedMember}
    (hPartial : ValidPartialPrepared s mat) (hm : m ∈ mat.members) :
    ∃ s', PubStep s s' ∧ ValidPartialPrepared s' mat ∧
      (s'.approvals m.id).isSome = true ∧
      (∀ id, (s.approvals id).isSome = true → (s'.approvals id).isSome = true) ∧
      s'.world = s.world := by
  obtain ⟨hStat, hMat, hValid, hWorld, hApp⟩ := hPartial
  obtain ⟨hRev, _, hStand⟩ := hWorld m hm
  have hHolder : holderWriteOk (s.world m.id).claim m.generation m.generation = true :=
    standing_implies_holder _ _ hStand
  have hGenEq : (s.world m.id).claim.gen = m.generation :=
    ((claimStanding_iff _ _).mp hStand).2
  have hAllRev : allMembersRevMatchBool s.world mat.members = true :=
    (allMembersRevMatchBool_iff s.world mat.members).mpr (fun x hx => (hWorld x hx).1)
  have hAllStand : allMembersStandingBool s.world mat.members = true :=
    (allMembersStandingBool_iff s.world mat.members).mpr (fun x hx => ⟨(hWorld x hx).2.1, (hWorld x hx).2.2⟩)
  let appr : ApprovalRecord :=
    ⟨mat.materialDigest, m.revision, m.generation, (s.world m.id).clientID, (s.world m.id).execID⟩
  have hStep : PubStep s { s with approvals := fun id => if id = m.id then some appr else s.approvals id } := by
    refine PubStep.confirmMember s mat m mat.materialDigest m.revision m.generation m.generation m.generation
      hMat hm appr rfl ?_
    rw [step_confirm]
    simp only [projectMember, hStat, hRev, hHolder, hGenEq, hAllRev, hAllStand, decide_true, true_and]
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
after server restart): as long as all members keep their prepared revisions and standing
executions (even with lapsed leases `live = false`) and unconfirmed members confirm in
any order `order`, a finite `PubPath` reaches `published` and subsequent `replayPublish`
succeeds unchanged. -/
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

/-- End-to-end paged progress from the initial `none` state with an empty roster-part store:
uploads every page of `splitPages mat.members` via `uploadRosterPart`, assembles them via
`readPublicationRosterModel` (deriving `rosterOk = true` from persisted `partBinding` and
`material`), enters `prepared` via `startPaged`, confirms every member in arbitrary `order`,
commits to `published`, and replays unchanged. Applies uniformly to both `≤ 256` and `> 256`
member groups. -/
theorem multi_holder_publication_progress_paged (world : Nat → CardState) (clientID : Nat)
    (mat : PreparedMaterial) (rosterDigest : RosterDigestFn)
    (order : List VersionedMember) (resultVal : Nat)
    (hValid : ValidMembers mat.members)
    (hWorld : AllMembersMatchWorld world mat.members)
    (hSub : ∀ m ∈ order, m ∈ mat.members)
    (hCovers : ∀ m ∈ mat.members, m ∈ order) :
    ∃ sFinal, PubPath (initialPub world) sFinal ∧ sFinal.status = 2 ∧ sFinal.material = some mat ∧ PubStep sFinal sFinal := by
  let binding : RosterBinding := ⟨rosterDigest mat.pubID mat.operation mat.materialDigest mat.members, (splitPages mat.members).length⟩
  obtain ⟨sParts, hUpload, h0, _, _, _, hW, _, hRead⟩ :=
    upload_pages_and_assemble world mat.pubID clientID mat.operation mat.materialDigest mat.members rosterDigest hValid hWorld
  have hStart : PubStep sParts
      { sParts with status := 1, material := some mat, approvals := fun _ => none, publishedResult := none } := by
    refine PubStep.startPaged sParts clientID mat binding rosterDigest hRead hValid (by simpa [hW] using hWorld) ?_
    intro id
    dsimp only [binding]
    rw [hRead, step_prepare]
    simp [projectMember, h0]
  have hPart : ValidPartialPrepared
      { sParts with status := 1, material := some mat, approvals := fun _ => none, publishedResult := none }
      mat := by
    refine ⟨rfl, rfl, hValid, by simpa [hW] using hWorld, ?_⟩
    intro m _ a ha; cases ha
  obtain ⟨sFinal, hRest, hPub, hMat', hReplay⟩ :=
    multi_holder_publication_progress_from_partial order resultVal hPart hSub (fun m hm _ => hCovers m hm)
  exact ⟨sFinal, hUpload.append (.cons hStart hRest), hPub, hMat', hReplay⟩

/-- Full multi-holder publication progress from `initialPub world` (empty roster store) for
ANY finite non-empty valid member group `mat.members`: takes `startInline` when
`members.length ≤ 256`, and executes the full persisted roster-part upload + assembly +
`startPaged` protocol when `members.length > 256`, followed by confirmation in arbitrary
`order` and atomic commit to `published`. -/
theorem multi_holder_publication_progress (world : Nat → CardState) (clientID : Nat)
    (mat : PreparedMaterial) (rosterDigest : RosterDigestFn)
    (order : List VersionedMember) (resultVal : Nat)
    (hValid : ValidMembers mat.members)
    (hWorld : AllMembersMatchWorld world mat.members)
    (hSub : ∀ m ∈ order, m ∈ mat.members)
    (hCovers : ∀ m ∈ mat.members, m ∈ order) :
    ∃ sFinal, PubPath (initialPub world) sFinal ∧ sFinal.status = 2 ∧ sFinal.material = some mat ∧ PubStep sFinal sFinal := by
  by_cases hLen : mat.members.length ≤ Machines.RosterAssembly.limit
  · have hStart : PubStep (initialPub world)
        { initialPub world with status := 1, material := some mat, approvals := fun _ => none, publishedResult := none } := by
      refine PubStep.startInline (initialPub world) mat hValid hLen hWorld ?_
      intro id; rw [step_prepare]; simp [projectMember, initialPub]
    have hPart : ValidPartialPrepared
        { initialPub world with status := 1, material := some mat, approvals := fun _ => none, publishedResult := none }
        mat := by
      refine ⟨rfl, rfl, hValid, hWorld, ?_⟩
      intro m _ a ha; cases ha
    obtain ⟨sFinal, hRest, hPub, hMat', hReplay⟩ :=
      multi_holder_publication_progress_from_partial order resultVal hPart hSub (fun m hm _ => hCovers m hm)
    exact ⟨sFinal, .cons hStart hRest, hPub, hMat', hReplay⟩
  · exact multi_holder_publication_progress_paged world clientID mat rosterDigest order resultVal
      hValid hWorld hSub hCovers

/-- When any member's revision or standing claim (takeover) drifts on `sOld.world`,
the stale prepared publication `oldMat` accepts neither further confirmations nor commit,
while a fresh publication `freshMat` with a distinct publication ID completes from an empty
store to `published`. -/
theorem stale_publication_replaced_by_fresh_succeeds
    (sOld : MultiPubState) (clientID : Nat) (oldMat freshMat : PreparedMaterial)
    (rosterDigest : RosterDigestFn) (order : List VersionedMember) (resultVal : Nat)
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
    (∀ s', PubStep sOld s' → s'.approvals = sOld.approvals ∧ s'.status ≠ 2) ∧
    (∃ sFinal, PubPath (initialPub sOld.world) sFinal ∧ sFinal.status = 2 ∧
      sFinal.material = some freshMat ∧ freshMat.pubID ≠ oldMat.pubID ∧ PubStep sFinal sFinal) := by
  refine ⟨?_, ?_⟩
  · intro s' hStep
    refine ⟨?_, stale_world_blocks_any_commit_step hStat hOldMat hDrift hStep⟩
    apply stale_world_blocks_any_confirm_step hStat hOldMat _ hStep
    rcases hDrift with h | h
    · exact Or.inl h
    · exact Or.inr (Or.inr h)
  · obtain ⟨sFinal, hPath, hPub, hMat', hReplay⟩ :=
      multi_holder_publication_progress sOld.world clientID freshMat rosterDigest order resultVal
        hFreshValid hFreshMatch hSub hCovers
    exact ⟨sFinal, hPath, hPub, hMat', hFreshID, hReplay⟩

/-- The drift witness cannot disappear, even across further changes on other cards. -/
def Outdated (s : MultiPubState) (mat : PreparedMaterial) : Prop :=
  ∃ m ∈ mat.members, m.revision < (s.world m.id).revision ∨ m.generation < (s.world m.id).claim.gen

theorem outdated_path_cannot_publish {s t : MultiPubState} {mat : PreparedMaterial}
    (hs : s.status = 1) (hm : s.material = some mat) (ho : Outdated s mat)
    (p : PubPath s t) : t.status = 1 ∧ t.material = some mat ∧ t.approvals = s.approvals := by
  induction p with
  | nil => exact ⟨hs, hm, rfl⟩
  | @cons a b _ e _ ih =>
    obtain ⟨m, hmem, h⟩ := ho
    have drift : (∃ x ∈ mat.members, (a.world x.id).revision ≠ x.revision) ∨
        (∃ x ∈ mat.members, claimStanding (a.world x.id).claim x.generation = false) := by
      rcases h with h | h
      · exact .inl ⟨m, hmem, Nat.ne_of_gt h⟩
      · refine .inr ⟨m, hmem, ?_⟩
        cases he : claimStanding (a.world m.id).claim m.generation with
        | false => rfl
        | true => exact False.elim (Nat.ne_of_gt h ((claimStanding_iff ..).mp he).2)
    have noCommit := stale_world_blocks_any_commit_step hs hm drift e
    have noConfirm := stale_world_blocks_any_confirm_step hs hm (drift.imp_right Or.inr) e
    have stable : b.status = 1 ∧ b.material = some mat := by
      cases e with
      | commitPublish => exact False.elim (noCommit rfl)
      | startInline _ _ _ _ hk | startPaged _ _ _ _ _ _ _ hk =>
        have h0 := hk 0; rw [step_prepare] at h0; simp [projectMember, hs] at h0
      | _ => exact ⟨hs, hm⟩
    have next : Outdated b mat := by
      refine ⟨m, hmem, ?_⟩
      cases e with
      | concurrentChange id d =>
        simp only [interfere]
        split
        · cases d <;> simp only [changed] <;> omega
        · exact h
      | _ => exact h
    obtain ⟨h1, h2, h3⟩ := ih stable.1 stable.2 next
    exact ⟨h1, h2, h3.trans noConfirm⟩

def refreshMember (s : MultiPubState) (m : VersionedMember) : VersionedMember :=
  ⟨m.id, (s.world m.id).revision, (s.world m.id).claim.gen⟩

/-- For every prepared prefix, a concurrent edit or holder restart freezes the old
publication forever. Reissue in a separate ID with the same ordered card IDs and
newly observed versions, including all pages and fresh approvals. -/
theorem concurrent_change_and_reissue (s : MultiPubState) (mat : PreparedMaterial)
    (h : ValidPartialPrepared s mat) (m : VersionedMember) (hm : m ∈ mat.members)
    (d : Change) (hf : ∀ client exec, d = .takeover client exec → exec ≠ (s.world m.id).execID)
    (newID : Nat) (hid : newID ≠ mat.pubID) (client result : Nat) (digest : RosterDigestFn) :
    let stale := interfere s m.id d
    let fresh := { mat with pubID := newID, members := mat.members.map (refreshMember stale) }
    PubStep s stale ∧ Outdated stale mat ∧
    (∀ t, PubPath stale t → t.status = 1 ∧ t.material = some mat ∧ t.approvals = s.approvals) ∧
    (∃ t, PubPath (initialPub stale.world) t ∧ t.status = 2 ∧ t.material = some fresh ∧
      fresh.pubID ≠ mat.pubID ∧ PubStep t t) := by
  intro stale fresh
  obtain ⟨hs, hmat, ⟨hne, hnodup, hpos⟩, hmatch, -⟩ := h
  obtain ⟨hr, held, hst⟩ := hmatch m hm
  obtain ⟨hc, hg⟩ := (claimStanding_iff ..).mp hst
  have old : Outdated stale mat := by
    refine ⟨m, hm, ?_⟩
    cases d <;> simp [stale, interfere, changed, hr, hg]
  refine ⟨.concurrentChange s m.id d ?_, old, fun _ p => outdated_path_cannot_publish (s := stale) hs hmat old p, ?_⟩
  · cases d with
    | revise => exact .revise
    | takeover c e =>
      refine .takeover (hf c e rfl) ?_
      rw [ServerClaim.step_takeover]
      simp [held, hc, ServerClaim.Holder, changed]
  have versions : ∀ x ∈ fresh.members, x.revision > 0 ∧ x.generation > 0 ∧
      (stale.world x.id).revision = x.revision ∧ (stale.world x.id).claim.held = true ∧
      claimStanding (stale.world x.id).claim x.generation = true := by
    intro x hx
    obtain ⟨y, hy, rfl⟩ := List.mem_map.mp hx
    obtain ⟨hr', held', hst'⟩ := hmatch y hy
    obtain ⟨hc', hg'⟩ := (claimStanding_iff ..).mp hst'
    obtain ⟨pr, pg⟩ := hpos y hy
    simp only [refreshMember, claimStanding_iff, ServerClaim.Standing, stale, interfere]
    split <;> cases d <;> simp [changed, hr', hg', held', hc', pr, pg]
  have valid : ValidMembers fresh.members := by
    refine ⟨by simp [fresh, hne], ?_, fun x hx => ⟨(versions x hx).1, (versions x hx).2.1⟩⟩
    simpa only [fresh, List.map_map, Function.comp_def, refreshMember] using hnodup
  obtain ⟨t, p, ht, hmt, rep⟩ := multi_holder_publication_progress stale.world client fresh digest
    fresh.members result valid (fun x hx => (versions x hx).2.2) (fun _ h => h) (fun _ h => h)
  exact ⟨t, p, ht, hmt, hid, rep⟩

/-- Changing the publication ID alone cannot refresh a stale roster. -/
theorem neg_reissue_with_old_versions {s : MultiPubState} {mat : PreparedMaterial}
    (h : Outdated s mat) : ¬AllMembersMatchWorld s.world mat.members := by
  intro matchWorld
  obtain ⟨m, hm, hdiff⟩ := h
  obtain ⟨hr, -, hs⟩ := matchWorld m hm
  have hg := ((claimStanding_iff ..).mp hs).2
  omega

def audited : List Lean.Name := [
  ``outdated_path_cannot_publish,
  ``neg_reissue_with_old_versions,
  ``concurrent_change_and_reissue,
  ``claimStanding_iff,
  ``holderWriteOk_iff,
  ``standing_implies_holder,
  ``splitPages_page_valid,
  ``empty_roster_store_blocks_paged_prepare,
  ``missing_roster_part_blocks_assembly,
  ``mismatched_part_binding_blocks_assembly,
  ``wrong_material_digest_blocks_assembly,
  ``upload_pages_and_assemble,
  ``allMembersRevMatchBool_iff,
  ``allMembersStandingBool_iff,
  ``sameMemberSetBool_iff,
  ``withinMemberScopeBool_iff,
  ``missing_member_confirmation_blocks_commit,
  ``stale_version_or_digest_invalidates_commit,
  ``stale_world_blocks_any_confirm_step,
  ``stale_world_blocks_any_commit_step,
  ``outside_scope_claimed_write_refused,
  ``multi_holder_publication_progress_from_partial,
  ``multi_holder_publication_progress_paged,
  ``multi_holder_publication_progress,
  ``stale_publication_replaced_by_fresh_succeeds
]

end KanderFormal.Proofs.ReviewPublicationProgress
