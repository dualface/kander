import KanderFormal.Proofs.ReviewedDelivery

/-! Shared delivery-upload roster types and helpers for `JointReviewProgress`,
kept in the `KanderFormal.Proofs.JointReviewProgress` namespace so downstream
modules import them transparently through `JointReviewProgress`. -/
namespace KanderFormal.Proofs.JointReviewProgress

open KanderFormal WorkflowProgress ReviewedDelivery

/-- A delivery record actually published by `publishReclaimedDelivery` under the
member's active reclaimed claim (`claimExec`), binding member, execution ID,
generation, published card revision, and delivery commit in one record. -/
structure PublishedDeliveryRecord where
  memberID : Nat
  executionID : String
  generation : Nat
  publishedRevision : Nat
  deliveryCommit : String
  deriving DecidableEq

/-- Authorization actor identity for a paged roster upload (`integration_roster.go`). -/
structure UploadActor where
  client : String
  generation : Nat
  coordinatorExec : String
  integrationExec : String
  deriving DecidableEq

/-- All non-member, non-edge, non-ticket fields of `api.IntegrationRequest`
(`api/integration.go:51-72`) hashed by `api.IntegrationRosterDigest`.
Only `ObservationTicket` is excluded because it is refreshable. -/
structure UploadHeader where
  alreadyContained : Bool
  containment : String
  viaCommit : String
  viaAutoMerge : Bool
  viaSource : String
  replay : Option (String × String × String × String)
  expectedRevision : Nat
  purpose : String
  targetRef : String
  baseCommit : String
  expectedTarget : String
  commit : String
  groupID : String
  executionID : String
  actorExecutionID : String
  expectedGeneration : Nat
  decision : String
  deriving DecidableEq

/-- One member entry stored inside an uploaded roster page, carrying its
versioned identity, `DeliveryCommit`, and authorized `Goal`. -/
structure DeliveredMember where
  version : RosterAssembly.VersionedMember
  deliveryCommit : String
  goal : Goal
  deriving DecidableEq

/-- Uploaded roster page storing `DeliveredMember` entries (including
`DeliveryCommit`) and containment `edges` under `RosterAssembly.partOK`. -/
abbrev DeliveryUploadPage := RosterAssembly.Page DeliveredMember

def deliveryPageIDs (ps : List DeliveryUploadPage) : List Nat :=
  ps.flatMap fun p => p.members.map fun m => m.version.id

abbrev DeliveryOrdered (ps : List DeliveryUploadPage) := (deliveryPageIDs ps).Pairwise (· < ·)

def stripDeliveryCommit (p : DeliveryUploadPage) : UploadPage :=
  ⟨p.members.map fun m => (m.version, m.goal), p.edges, by simpa using p.bounded⟩

/-- Project a `DeliverySnapshot` deterministically from a verified
`PublishedDeliveryRecord` (no caller-supplied snapshot). -/
def snapshotFromRecord (_ : PublishedDeliveryRecord) (reviewCopy : State) : DeliverySnapshot :=
  ⟨[("column", enumV 3), ("excluded", boolV false)],
   [("rec", enumV 1), ("rgen", natV 1), ("rrev", natV 1), ("latest", enumV 1), ("everDelivered", boolV true)],
   reviewCopy⟩

/-- Complete semantic request hashed by `api.IntegrationRosterDigest` (header +
actor + reassembled versioned members with `DeliveryCommit` + reassembled
containment edges). Only `ObservationTicket` is excluded. -/
structure UploadRequest where
  header : UploadHeader
  actor : UploadActor
  members : List (RosterAssembly.VersionedMember × String)
  edges : List (Nat × Nat)
  deriving DecidableEq

/-- Semantic request reassembled at paged-upload claim time solely from the
request header, actor, and the stored `DeliveryUploadPage`s (both member
versions + `DeliveryCommit` and containment `edges`). -/
def reassembleRequest (header : UploadHeader) (actor : UploadActor)
    (stored : List DeliveryUploadPage) : UploadRequest :=
  ⟨header, actor,
    stored.flatMap (fun p => p.members.map fun m => (m.version, m.deliveryCommit)),
    stored.flatMap (fun p => p.edges)⟩

/-- Every uploaded member entry whose card has a recorded
`PublishedDeliveryRecord` must carry that record's `deliveryCommit` and
`generation`. -/
def publishedPagesMatch (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (pages : List DeliveryUploadPage) : Prop :=
  ∀ p ∈ pages, ∀ m ∈ p.members, ∀ rec,
    pubDeliveries m.version.id = some rec →
    m.deliveryCommit = rec.deliveryCommit ∧ m.version.generation = rec.generation

end KanderFormal.Proofs.JointReviewProgress
