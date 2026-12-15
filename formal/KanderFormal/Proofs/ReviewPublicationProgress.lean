import KanderFormal.Proofs.ReviewPublication
import KanderFormal.Proofs.ReviewPublicationRoster
import KanderFormal.Proofs.ServerClaim

namespace KanderFormal.Proofs.ReviewPublicationProgress

open KanderFormal
open KanderFormal.Proofs.ReviewPublication
open KanderFormal.Proofs.RosterAssembly
open KanderFormal.Proofs.ServerClaim

abbrev RP := KanderFormal.Proofs.ReviewPublication.M
abbrev rpParams : Params := fun _ => 0

structure CardState where
  revision : Nat
  claim : ServerClaim.Cl
  clientID : Nat
  execID : Nat

structure ApprovalRecord where
  digest : Nat
  revision : Nat
  generation : Nat
  clientID : Nat
  execID : Nat
  deriving DecidableEq

structure PreparedMaterial where
  pubID : Nat
  operation : Nat
  materialDigest : Nat
  members : List VersionedMember
  deriving DecidableEq

def samePrepareRequest (a b : PreparedMaterial) : Bool :=
  decide (a.operation = b.operation ∧ a.materialDigest = b.materialDigest ∧ a.members = b.members)

def claimStanding (c : ServerClaim.Cl) (g : Nat) : Bool :=
  (step ServerClaim.M (fun _ => max c.gen g) (ServerClaim.enc c) ⟨"standing", [natV g]⟩).isSome

def holderWriteOk (c : ServerClaim.Cl) (g tg : Nat) : Bool :=
  (step ServerClaim.M (fun _ => max c.gen (max g tg)) (ServerClaim.enc c)
    ⟨"write", [natV g, natV tg, boolV false]⟩).isSome

theorem claimStanding_iff (c : ServerClaim.Cl) (g : Nat) :
    claimStanding c g = true ↔ ServerClaim.Standing c g := by
  unfold claimStanding; rw [ServerClaim.step_standing]
  by_cases hs : ServerClaim.Standing c g <;> simp [Nat.le_max_right c.gen g, hs]

theorem holderWriteOk_iff (c : ServerClaim.Cl) (g tg : Nat) :
    holderWriteOk c g tg = true ↔ ServerClaim.Holder c g tg := by
  unfold holderWriteOk; rw [ServerClaim.step_write]
  have hg : g ≤ max c.gen (max g tg) := Nat.le_trans (Nat.le_max_left g tg) (Nat.le_max_right _ _)
  have htg : tg ≤ max c.gen (max g tg) := Nat.le_trans (Nat.le_max_right g tg) (Nat.le_max_right _ _)
  by_cases hh : ServerClaim.Holder c g tg <;> simp [hg, htg, hh]

theorem standing_implies_holder (c : ServerClaim.Cl) (g : Nat) :
    claimStanding c g = true → holderWriteOk c g g = true := by
  rw [claimStanding_iff, holderWriteOk_iff]
  rintro ⟨hst, hgen⟩
  exact ⟨hst, hgen.symm, hgen.symm⟩

def ValidMembers (ms : List VersionedMember) : Prop :=
  ms ≠ [] ∧ (ms.map (·.id)).Nodup ∧ ∀ m ∈ ms, m.revision > 0 ∧ m.generation > 0

structure MultiPubState where
  status : Nat
  material : Option PreparedMaterial
  approvals : Nat → Option ApprovalRecord
  publishedResult : Option Nat
  rosterParts : RosterStore
  world : Nat → CardState

def initialPub (world : Nat → CardState) : MultiPubState :=
  ⟨0, none, fun _ => none, none, emptyRosterStore, world⟩

def projectMember (s : MultiPubState) (taskID : Nat) : Rp :=
  ⟨s.status, (s.approvals taskID).isSome⟩

def AllMembersMatchWorld (world : Nat → CardState) (ms : List VersionedMember) : Prop :=
  ∀ m ∈ ms,
    (world m.id).revision = m.revision ∧
    (world m.id).claim.held = true ∧
    claimStanding (world m.id).claim m.generation = true

def allMembersRevMatchBool (world : Nat → CardState) (ms : List VersionedMember) : Bool :=
  ms.all (fun m => decide ((world m.id).revision = m.revision))

theorem allMembersRevMatchBool_iff (world : Nat → CardState) (ms : List VersionedMember) :
    allMembersRevMatchBool world ms = true ↔ ∀ m ∈ ms, (world m.id).revision = m.revision := by
  simp [allMembersRevMatchBool]

def allMembersStandingBool (world : Nat → CardState) (ms : List VersionedMember) : Bool :=
  ms.all (fun m => (world m.id).claim.held && claimStanding (world m.id).claim m.generation)

theorem allMembersStandingBool_iff (world : Nat → CardState) (ms : List VersionedMember) :
    allMembersStandingBool world ms = true ↔
      ∀ m ∈ ms, (world m.id).claim.held = true ∧ claimStanding (world m.id).claim m.generation = true := by
  simp [allMembersStandingBool]

def approvalMatches (mat : PreparedMaterial) (world : Nat → CardState)
    (m : VersionedMember) (a : ApprovalRecord) : Bool :=
  decide (a.digest = mat.materialDigest ∧ a.revision = m.revision ∧ a.generation = m.generation ∧
    a.clientID = (world m.id).clientID ∧ a.execID = (world m.id).execID)

def SameMemberSet (reqIDs : List Nat) (ms : List VersionedMember) : Prop :=
  ∀ id, id ∈ reqIDs ↔ ∃ m ∈ ms, m.id = id

def sameMemberSetBool (reqIDs : List Nat) (ms : List VersionedMember) : Bool :=
  reqIDs.all (fun id => ms.any (fun m => decide (m.id = id))) &&
  ms.all (fun m => reqIDs.any (fun id => decide (id = m.id)))

theorem sameMemberSetBool_iff (reqIDs : List Nat) (ms : List VersionedMember) :
    sameMemberSetBool reqIDs ms = true ↔ SameMemberSet reqIDs ms := by
  simp only [sameMemberSetBool, SameMemberSet, Bool.and_eq_true, List.all_eq_true,
    List.any_eq_true, decide_eq_true_eq]
  exact ⟨fun ⟨h1, h2⟩ id => ⟨h1 id, fun ⟨m, hm, heq⟩ => let ⟨_, hid', h'⟩ := h2 m hm; heq ▸ h' ▸ hid'⟩,
    fun h => ⟨fun id hid => (h id).mp hid, fun m hm => ⟨m.id, (h m.id).mpr ⟨m, hm, rfl⟩, rfl⟩⟩⟩

def WithinMemberScope (changedClaimedIDs : List Nat) (ms : List VersionedMember) : Prop :=
  ∀ id ∈ changedClaimedIDs, ∃ m ∈ ms, m.id = id

def withinMemberScopeBool (changedClaimedIDs : List Nat) (ms : List VersionedMember) : Bool :=
  changedClaimedIDs.all (fun id => ms.any (fun m => decide (m.id = id)))

theorem withinMemberScopeBool_iff (changedClaimedIDs : List Nat) (ms : List VersionedMember) :
    withinMemberScopeBool changedClaimedIDs ms = true ↔ WithinMemberScope changedClaimedIDs ms := by
  simp only [withinMemberScopeBool, WithinMemberScope, List.all_eq_true, List.any_eq_true,
    decide_eq_true_eq]

def ValidPartialPrepared (s : MultiPubState) (mat : PreparedMaterial) : Prop :=
  s.status = 1 ∧
  s.material = some mat ∧
  ValidMembers mat.members ∧
  AllMembersMatchWorld s.world mat.members ∧
  ∀ m ∈ mat.members, ∀ a, s.approvals m.id = some a → approvalMatches mat s.world m a = true

inductive Change where
  | revise
  | takeover (clientID execID : Nat)

def changed (c : CardState) : Change → CardState
  | .revise => { c with revision := c.revision + 1 }
  | .takeover client exec => ⟨c.revision, ⟨c.claim.held, 2, c.claim.gen + 1, true⟩, client, exec⟩

def interfere (s : MultiPubState) (id : Nat) (d : Change) : MultiPubState :=
  { s with world := fun i => if i = id then changed (s.world i) d else s.world i }

inductive CanChange (c : CardState) : Change → Prop where
  | revise : CanChange c .revise
  | takeover {client exec : Nat} (fresh : exec ≠ c.execID)
      (kernel : step ServerClaim.M (fun _ => c.claim.gen + 1) (ServerClaim.enc c.claim)
        ⟨"takeover", [natV c.claim.gen, boolV true, boolV true, natV c.claim.gen, natV c.claim.gen]⟩ =
        some (ServerClaim.enc (changed c (.takeover client exec)).claim)) :
      CanChange c (.takeover client exec)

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

inductive PubPath : MultiPubState → MultiPubState → Prop where
  | nil (s) : PubPath s s
  | cons : PubStep s₁ s₂ → PubPath s₂ s₃ → PubPath s₁ s₃

theorem PubPath.append {s₁ s₂ s₃ : MultiPubState} (p : PubPath s₁ s₂) (q : PubPath s₂ s₃) :
    PubPath s₁ s₃ := by
  induction p with
  | nil => exact q
  | cons e _ ih => exact .cons e (ih q)

theorem empty_roster_store_blocks_paged_prepare (world : Nat → CardState)
    (pubID clientID op materialDigest id : Nat) (binding : RosterBinding) (rosterDigest : RosterDigestFn) :
    let res := readPublicationRosterModel (initialPub world).rosterParts pubID clientID op materialDigest binding rosterDigest
    res = none ∧
    step RP rpParams (enc (projectMember (initialPub world) id))
      ⟨"prepare", [boolV true, boolV res.isSome, boolV true, boolV true, boolV true]⟩ = none := by
  have hNone : readPublicationRosterModel emptyRosterStore pubID clientID op materialDigest binding rosterDigest = none := by
    unfold readPublicationRosterModel; cases binding.count <;> simp [assemblePartsFrom, emptyRosterStore]
  refine ⟨hNone, ?_⟩
  simp only [initialPub, hNone, Option.isSome_none]; rw [step_prepare]; simp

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
    exact ⟨s, .nil s, h0, hMat, hApp, hRes, hW, hPrev⟩
  | succ r ih =>
    intro hsum s h0 hMat hApp hRes hW hPrev hEmpty
    have hk : k < (splitPages ms).length := by omega
    let part : StoredRosterPart := ⟨pubID, clientID, binding, k, (splitPages ms)[k]⟩
    have hStep : PubStep s { s with rosterParts := storePut s.rosterParts pubID clientID binding.digest k part } :=
      .uploadRosterPart s pubID clientID part (by rw [hCount]; omega) ⟨rfl, rfl⟩ (hEmpty k (Nat.le_refl k))
        (by simpa [part, hCount] using (splitPages_page_valid (ms := ms) k hk).2)
        (fun m hm => hValid.2.2 m (mem_splitPages_page hk hm))
        (fun m hm => hW ▸ hWorld m (mem_splitPages_page hk hm))
    obtain ⟨s', hRest, h0', hMat', hApp', hRes', hW', hAll⟩ :=
      ih (k + 1) (by omega) { s with rosterParts := storePut s.rosterParts pubID clientID binding.digest k part }
        h0 hMat hApp hRes hW
        (fun j hj => by
          by_cases hjk : j = k
          · subst hjk; simp [storePut, part]
          · simpa [storePut, hjk] using hPrev j (by omega))
        (fun j hj => by simpa [storePut, show j ≠ k by omega] using hEmpty j (by omega))
    exact ⟨s', .cons hStep hRest, h0', hMat', hApp', hRes', hW', hAll⟩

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
  intro binding
  obtain ⟨sParts, hPath, h0, hMat, hApp, hRes, hW, hAll⟩ :=
    upload_pages_from pubID clientID binding ms hValid hWorld rfl 0 (splitPages ms).length
      (Nat.zero_add _) (initialPub world) rfl rfl (fun _ => rfl) rfl rfl
      (fun j hj => by omega) (fun _ _ => rfl)
  have hNe : (splitPages ms).length ≠ 0 := Nat.ne_of_gt (List.length_pos_iff.mpr (splitPages_ne_nil hValid.1))
  have hAss : assemblePartsFrom sParts.rosterParts pubID clientID binding 0 (splitPages ms).length = some ms := by
    simpa [splitPages_flatten] using assemblePartsFrom_stored sParts.rosterParts pubID clientID binding (splitPages ms) hAll
      0 (splitPages ms).length (Nat.zero_add _)
  exact ⟨sParts, hPath, h0, hMat, hApp, hRes, hW, RosterAssembly.bounded_suffix ms,
    by simp [readPublicationRosterModel, binding, hNe, hAss, roster_material_true]⟩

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

theorem missing_member_confirmation_blocks_commit {s s' : MultiPubState} {mat : PreparedMaterial}
    (hStat : s.status = 1) (hMat : s.material = some mat)
    (hMissing : ∃ m ∈ mat.members, s.approvals m.id = none)
    (hStep : PubStep s s') : s'.status ≠ 2 := by
  cases hStep with
  | commitPublish mat' _ _ _ _ _ hMat' _ _ hVal _ =>
    rw [hMat] at hMat'; cases hMat'
    obtain ⟨m, hm, hnone⟩ := hMissing
    have hv := hVal m hm; rw [step_validateMember] at hv; simp [projectMember, hnone] at hv
  | concurrentChange => simp [interfere, hStat]
  | startInline | startPaged => simp
  | _ => simp [hStat]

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
    | some a => simp [ha, happ a ha] at hv
  · rw [step_bindPrepared] at hBind; simp [hop] at hBind
  · rw [step_bindPrepared] at hBind; simp [hdig] at hBind
  · rw [step_bindPrepared] at hBind
    have hf : sameMemberSetBool reqMemberIDs mat.members = false :=
      Bool.eq_false_iff.mpr fun hb => hmem ((sameMemberSetBool_iff reqMemberIDs mat.members).mp hb)
    simp [hf] at hBind
  · obtain ⟨m, hm⟩ := List.exists_mem_of_ne_nil mat.members hne
    have hc := hCommit m hm; rw [step_commit] at hc
    have hf : withinMemberScopeBool changedClaimedIDs mat.members = false :=
      Bool.eq_false_iff.mpr fun hb => hscope ((withinMemberScopeBool_iff changedClaimedIDs mat.members).mp hb)
    simp [hf] at hc

theorem stale_world_blocks_any_confirm_step {s s' : MultiPubState} {mat : PreparedMaterial}
    (hStat : s.status = 1) (hMat : s.material = some mat)
    (hDrift :
      (∃ m ∈ mat.members, (s.world m.id).revision ≠ m.revision) ∨
      (∃ m ∈ mat.members, (s.world m.id).claim.held = false) ∨
      (∃ m ∈ mat.members, claimStanding (s.world m.id).claim m.generation = false))
    (hStep : PubStep s s') : s'.approvals = s.approvals := by
  cases hStep with
  | startInline _ _ _ _ hK | startPaged _ _ _ _ _ _ _ hK =>
    have h0 := hK 0; rw [step_prepare] at h0; simp [projectMember, hStat] at h0
  | confirmMember mat' _ _ _ _ _ _ hMat' _ _ _ hK =>
    exfalso; rw [hMat] at hMat'; cases hMat'; rw [step_confirm] at hK
    rcases hDrift with ⟨m, hm, hrev⟩ | ⟨m, hm, hheld⟩ | ⟨m, hm, hst⟩
    · have hf : allMembersRevMatchBool s.world mat.members = false :=
        Bool.eq_false_iff.mpr fun hb => hrev ((allMembersRevMatchBool_iff s.world mat.members).mp hb m hm)
      simp [hf] at hK
    · have hf : allMembersStandingBool s.world mat.members = false :=
        Bool.eq_false_iff.mpr fun hb => by have h := ((allMembersStandingBool_iff s.world mat.members).mp hb m hm).1; simp [hheld] at h
      simp [hf] at hK
    · have hf : allMembersStandingBool s.world mat.members = false :=
        Bool.eq_false_iff.mpr fun hb => by have h := ((allMembersStandingBool_iff s.world mat.members).mp hb m hm).2; simp [hst] at h
      simp [hf] at hK
  | _ => rfl

theorem stale_world_blocks_any_commit_step {s s' : MultiPubState} {mat : PreparedMaterial}
    (hStat : s.status = 1) (hMat : s.material = some mat)
    (hDrift :
      (∃ m ∈ mat.members, (s.world m.id).revision ≠ m.revision) ∨
      (∃ m ∈ mat.members, claimStanding (s.world m.id).claim m.generation = false))
    (hStep : PubStep s s') : s'.status ≠ 2 := by
  cases hStep with
  | commitPublish mat' _ _ _ _ _ hMat' _ _ hVal _ =>
    rw [hMat] at hMat'; cases hMat'
    rcases hDrift with ⟨m, hm, hrev⟩ | ⟨m, hm, hst⟩
    · have hv := hVal m hm; rw [step_validateMember] at hv; simp [hrev] at hv
    · have hv := hVal m hm; rw [step_validateMember] at hv; simp [hst] at hv
  | concurrentChange => simp [interfere, hStat]
  | startInline | startPaged => simp
  | _ => simp [hStat]

theorem outside_scope_claimed_write_refused {s : MultiPubState} {mat : PreparedMaterial}
    {reqOp reqDigest : Nat} {reqMemberIDs changedClaimedIDs : List Nat}
    (hOutside : ∃ id ∈ changedClaimedIDs, ∀ m ∈ mat.members, m.id ≠ id) :
    ¬ CommitAdmitted s mat reqOp reqDigest reqMemberIDs changedClaimedIDs :=
  stale_version_or_digest_invalidates_commit <| .inr <| .inr <| .inr <| .inr <| .inr <| .inr fun hWithin =>
    let ⟨id, hid, hnot⟩ := hOutside
    let ⟨m, hm, hEq⟩ := hWithin id hid
    hnot m hm hEq

private theorem mem_id_inj {ms : List VersionedMember} (hNodup : (ms.map (·.id)).Nodup) :
    ∀ x ∈ ms, ∀ y ∈ ms, x.id = y.id → x = y := by
  induction ms with
  | nil => intro _ hx; cases hx
  | cons hd tl ih =>
    simp only [List.map_cons, List.nodup_cons] at hNodup
    obtain ⟨hNotIn, hTlNodup⟩ := hNodup
    intro x hx y hy hxy
    rcases List.mem_cons.mp hx with rfl | hx' <;> rcases List.mem_cons.mp hy with rfl | hy'
    · rfl
    · exact absurd (List.mem_map.mpr ⟨y, hy', hxy.symm⟩) hNotIn
    · exact absurd (List.mem_map.mpr ⟨x, hx', hxy⟩) hNotIn
    · exact ih hTlNodup x hx' y hy' hxy

private theorem confirm_one_member_step {s : MultiPubState} {mat : PreparedMaterial} {m : VersionedMember}
    (hPartial : ValidPartialPrepared s mat) (hm : m ∈ mat.members) :
    ∃ s', PubStep s s' ∧ ValidPartialPrepared s' mat ∧
      (s'.approvals m.id).isSome = true ∧
      (∀ id, (s.approvals id).isSome = true → (s'.approvals id).isSome = true) ∧
      s'.world = s.world := by
  obtain ⟨hStat, hMat, hValid, hWorld, hApp⟩ := hPartial
  obtain ⟨hRev, _, hStand⟩ := hWorld m hm
  have hHolder := standing_implies_holder _ _ hStand
  have hGenEq := ((claimStanding_iff _ _).mp hStand).2
  have hAllRev := (allMembersRevMatchBool_iff s.world mat.members).mpr fun x hx => (hWorld x hx).1
  have hAllStand := (allMembersStandingBool_iff s.world mat.members).mpr fun x hx => ⟨(hWorld x hx).2.1, (hWorld x hx).2.2⟩
  let appr : ApprovalRecord :=
    ⟨mat.materialDigest, m.revision, m.generation, (s.world m.id).clientID, (s.world m.id).execID⟩
  have hStep : PubStep s { s with approvals := fun id => if id = m.id then some appr else s.approvals id } := by
    refine .confirmMember s mat m mat.materialDigest m.revision m.generation m.generation m.generation hMat hm appr rfl ?_
    rw [step_confirm]
    simp only [projectMember, hStat, hRev, hHolder, hGenEq, hAllRev, hAllStand, decide_true, true_and]
    cases hold : s.approvals m.id with
    | none => simp
    | some old =>
      have hOldMatch := hApp m hm old hold
      simp only [approvalMatches, decide_eq_true_eq] at hOldMatch
      have hEq : old = appr := by
        cases old; simp only [appr] at hOldMatch ⊢; obtain ⟨rfl, rfl, rfl, rfl, rfl⟩ := hOldMatch; rfl
      simp [hEq]
  refine ⟨_, hStep, ⟨hStat, hMat, hValid, hWorld, fun m' hm' a ha => ?_⟩, by simp,
    fun id hid => by by_cases hId : id = m.id <;> simp [hId, hid], rfl⟩
  by_cases hId : m'.id = m.id
  · simp only [hId, ite_true] at ha; cases ha
    have hEqM := mem_id_inj hValid.2.1 m' hm' m hm hId; subst hEqM
    simp [approvalMatches, appr]
  · simp only [hId, ite_false] at ha; exact hApp m' hm' a ha

private theorem confirm_order_path {s : MultiPubState} {mat : PreparedMaterial}
    (order : List VersionedMember) (hSub : ∀ m ∈ order, m ∈ mat.members)
    (hPartial : ValidPartialPrepared s mat) :
    ∃ s', PubPath s s' ∧ ValidPartialPrepared s' mat ∧
      (∀ m ∈ order, (s'.approvals m.id).isSome = true) ∧
      (∀ id, (s.approvals id).isSome = true → (s'.approvals id).isSome = true) ∧
      s'.world = s.world := by
  induction order generalizing s with
  | nil => exact ⟨s, .nil s, hPartial, (fun _ hm => by cases hm), fun _ h => h, rfl⟩
  | cons hd tl ih =>
    obtain ⟨s1, hStep1, hPart1, hAppHd, hMono1, hW1⟩ := confirm_one_member_step hPartial (hSub hd (List.mem_cons_self ..))
    obtain ⟨s2, hPath2, hPart2, hAppTl, hMono2, hW2⟩ := ih (fun m hm => hSub m (List.mem_cons_of_mem _ hm)) hPart1
    exact ⟨s2, .cons hStep1 hPath2, hPart2,
      fun m hm => (List.mem_cons.mp hm).elim (fun e => e ▸ hMono2 hd.id hAppHd) (hAppTl m),
      fun id hid => hMono2 id (hMono1 id hid), hW2.trans hW1⟩

private theorem commit_and_replay_from_all_approved {s : MultiPubState} {mat : PreparedMaterial}
    (resultVal : Nat)
    (hPartial : ValidPartialPrepared s mat)
    (hAll : ∀ m ∈ mat.members, (s.approvals m.id).isSome = true) :
    ∃ sFinal, PubStep s sFinal ∧ sFinal.status = 2 ∧ sFinal.material = some mat ∧
      PubStep sFinal sFinal := by
  obtain ⟨hStat, hMat, ⟨hNonEmpty, _, _⟩, hWorld, hApp⟩ := hPartial
  let reqIDs := mat.members.map (·.id)
  have hSameBool : sameMemberSetBool reqIDs mat.members = true := (sameMemberSetBool_iff ..).mpr fun id => by simp [reqIDs]
  have hWithinBool : withinMemberScopeBool reqIDs mat.members = true := (withinMemberScopeBool_iff ..).mpr fun id hid => by simpa [reqIDs] using hid
  have hCommit : PubStep s { s with status := 2, publishedResult := some resultVal } :=
    .commitPublish s mat mat.operation mat.materialDigest reqIDs reqIDs resultVal hMat hNonEmpty
      (by rw [step_bindPrepared]; simp [projectMember, hStat, hSameBool])
      (fun m hm => by
        obtain ⟨hRev, _, hStand⟩ := hWorld m hm
        have hSome := hAll m hm
        cases ha : s.approvals m.id with
        | none => simp [ha] at hSome
        | some a => rw [step_validateMember]; simp [projectMember, hStat, hRev, hStand, ha, hApp m hm a ha])
      (fun m hm => by rw [step_commit]; simp [projectMember, hStat, hAll m hm, hWithinBool])
  exact ⟨_, hCommit, rfl, hMat, .replayPublish _ mat mat.operation mat.materialDigest hMat
    (by rw [step_replayPublished]; simp [projectMember])⟩

theorem multi_holder_publication_progress_from_partial {s : MultiPubState} {mat : PreparedMaterial}
    (order : List VersionedMember) (resultVal : Nat)
    (hPartial : ValidPartialPrepared s mat)
    (hSub : ∀ m ∈ order, m ∈ mat.members)
    (hCoversUnconfirmed : ∀ m ∈ mat.members, s.approvals m.id = none → m ∈ order) :
    ∃ sFinal, PubPath s sFinal ∧ sFinal.status = 2 ∧ sFinal.material = some mat ∧ PubStep sFinal sFinal := by
  obtain ⟨sConf, hPathConf, hPartConf, hOrderApp, hMono, _⟩ := confirm_order_path order hSub hPartial
  have hAllApp : ∀ m ∈ mat.members, (sConf.approvals m.id).isSome = true := fun m hm => by
    cases ha : s.approvals m.id with
    | none => exact hOrderApp m (hCoversUnconfirmed m hm ha)
    | some _ => exact hMono m.id (by simp [ha])
  obtain ⟨sFinal, hCommit, hPub, hMat', hReplay⟩ := commit_and_replay_from_all_approved resultVal hPartConf hAllApp
  exact ⟨sFinal, hPathConf.append (.cons hCommit (.nil sFinal)), hPub, hMat', hReplay⟩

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
  let s1 : MultiPubState := { sParts with status := 1, material := some mat, approvals := fun _ => none, publishedResult := none }
  have hStart : PubStep sParts s1 :=
    .startPaged sParts clientID mat binding rosterDigest hRead hValid (by simpa [hW] using hWorld) fun id => by
      dsimp only [binding]; rw [hRead, step_prepare]; simp [projectMember, h0]
  obtain ⟨sFinal, hRest, hPub, hMat', hReplay⟩ :=
    multi_holder_publication_progress_from_partial (s := s1) order resultVal
      ⟨rfl, rfl, hValid, by simpa [s1, hW] using hWorld, fun _ _ _ ha => by cases ha⟩ hSub (fun m hm _ => hCovers m hm)
  exact ⟨sFinal, hUpload.append (.cons hStart hRest), hPub, hMat', hReplay⟩

theorem multi_holder_publication_progress (world : Nat → CardState) (clientID : Nat)
    (mat : PreparedMaterial) (rosterDigest : RosterDigestFn)
    (order : List VersionedMember) (resultVal : Nat)
    (hValid : ValidMembers mat.members)
    (hWorld : AllMembersMatchWorld world mat.members)
    (hSub : ∀ m ∈ order, m ∈ mat.members)
    (hCovers : ∀ m ∈ mat.members, m ∈ order) :
    ∃ sFinal, PubPath (initialPub world) sFinal ∧ sFinal.status = 2 ∧ sFinal.material = some mat ∧ PubStep sFinal sFinal := by
  by_cases hLen : mat.members.length ≤ Machines.RosterAssembly.limit
  · let s1 : MultiPubState := { initialPub world with status := 1, material := some mat, approvals := fun _ => none, publishedResult := none }
    have hStart : PubStep (initialPub world) s1 :=
      .startInline (initialPub world) mat hValid hLen hWorld fun id => by rw [step_prepare]; simp [projectMember, initialPub]
    obtain ⟨sFinal, hRest, hPub, hMat', hReplay⟩ :=
      multi_holder_publication_progress_from_partial (s := s1) order resultVal
        ⟨rfl, rfl, hValid, hWorld, fun _ _ _ ha => by cases ha⟩ hSub (fun m hm _ => hCovers m hm)
    exact ⟨sFinal, .cons hStart hRest, hPub, hMat', hReplay⟩
  · exact multi_holder_publication_progress_paged world clientID mat rosterDigest order resultVal
      hValid hWorld hSub hCovers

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
  obtain ⟨sFinal, hPath, hPub, hMat', hReplay⟩ :=
    multi_holder_publication_progress sOld.world clientID freshMat rosterDigest order resultVal
      hFreshValid hFreshMatch hSub hCovers
  exact ⟨fun _ hStep => ⟨stale_world_blocks_any_confirm_step hStat hOldMat (hDrift.imp_right Or.inr) hStep,
      stale_world_blocks_any_commit_step hStat hOldMat hDrift hStep⟩,
    sFinal, hPath, hPub, hMat', hFreshID, hReplay⟩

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
        (∃ x ∈ mat.members, claimStanding (a.world x.id).claim x.generation = false) :=
      h.elim (fun hr => .inl ⟨m, hmem, Nat.ne_of_gt hr⟩) fun hg =>
        .inr ⟨m, hmem, Bool.eq_false_iff.mpr fun he => Nat.ne_of_gt hg ((claimStanding_iff ..).mp he).2⟩
    have noCommit := stale_world_blocks_any_commit_step hs hm drift e
    have noConfirm := stale_world_blocks_any_confirm_step hs hm (drift.imp_right Or.inr) e
    have stable : b.status = 1 ∧ b.material = some mat := by
      cases e with
      | commitPublish => exact False.elim (noCommit rfl)
      | startInline _ _ _ _ hk | startPaged _ _ _ _ _ _ _ hk =>
        have h0 := hk 0; rw [step_prepare] at h0; simp [projectMember, hs] at h0
      | _ => exact ⟨hs, hm⟩
    have next : Outdated b mat := ⟨m, hmem, by
      cases e with
      | concurrentChange id d =>
        simp only [interfere]
        split
        · cases d <;> simp only [changed] <;> omega
        · exact h
      | _ => exact h⟩
    obtain ⟨h1, h2, h3⟩ := ih stable.1 stable.2 next
    exact ⟨h1, h2, h3.trans noConfirm⟩

def refreshMember (s : MultiPubState) (m : VersionedMember) : VersionedMember :=
  ⟨m.id, (s.world m.id).revision, (s.world m.id).claim.gen⟩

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
  have old : Outdated stale mat := ⟨m, hm, by cases d <;> simp [stale, interfere, changed, hr, hg]⟩
  have versions : ∀ x ∈ fresh.members, x.revision > 0 ∧ x.generation > 0 ∧
      (stale.world x.id).revision = x.revision ∧ (stale.world x.id).claim.held = true ∧
      claimStanding (stale.world x.id).claim x.generation = true := fun x hx => by
    obtain ⟨y, hy, rfl⟩ := List.mem_map.mp hx
    obtain ⟨hr', held', hst'⟩ := hmatch y hy
    obtain ⟨hc', hg'⟩ := (claimStanding_iff ..).mp hst'
    obtain ⟨pr, pg⟩ := hpos y hy
    simp only [refreshMember, claimStanding_iff, ServerClaim.Standing, stale, interfere]
    split <;> cases d <;> simp [changed, hr', hg', held', hc', pr, pg]
  have valid : ValidMembers fresh.members :=
    ⟨by simp [fresh, hne], by simpa only [fresh, List.map_map, Function.comp_def, refreshMember] using hnodup,
      fun x hx => ⟨(versions x hx).1, (versions x hx).2.1⟩⟩
  obtain ⟨t, p, ht, hmt, rep⟩ := multi_holder_publication_progress stale.world client fresh digest
    fresh.members result valid (fun x hx => (versions x hx).2.2) (fun _ h => h) (fun _ h => h)
  refine ⟨.concurrentChange s m.id d ?_, old, fun _ p => outdated_path_cannot_publish (s := stale) hs hmat old p,
    t, p, ht, hmt, hid, rep⟩
  cases d with
  | revise => exact .revise
  | takeover c e => exact .takeover (hf c e rfl) (by rw [ServerClaim.step_takeover]; simp [held, hc, ServerClaim.Holder, changed])

theorem neg_reissue_with_old_versions {s : MultiPubState} {mat : PreparedMaterial}
    (h : Outdated s mat) : ¬AllMembersMatchWorld s.world mat.members := fun matchWorld => by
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
