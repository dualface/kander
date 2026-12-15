import KanderFormal.Proofs.ReviewedDelivery

namespace KanderFormal.Proofs.JointReviewProgress

open KanderFormal WorkflowProgress ReviewedDelivery

structure PublishedDeliveryRecord where
  memberID : Nat
  executionID : String
  generation : Nat
  publishedRevision : Nat
  deliveryCommit : String
  deriving DecidableEq

structure UploadActor where
  client : String
  generation : Nat
  coordinatorExec : String
  integrationExec : String
  deriving DecidableEq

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

structure DeliveredMember where
  version : RosterAssembly.VersionedMember
  deliveryCommit : String
  goal : Goal
  deriving DecidableEq

abbrev DeliveryUploadPage := RosterAssembly.Page DeliveredMember

def deliveryPageIDs (ps : List DeliveryUploadPage) : List Nat :=
  ps.flatMap fun p => p.members.map fun m => m.version.id

abbrev DeliveryOrdered (ps : List DeliveryUploadPage) := (deliveryPageIDs ps).Pairwise (· < ·)

def stripDeliveryCommit (p : DeliveryUploadPage) : UploadPage :=
  ⟨p.members.map fun m => (m.version, m.goal), p.edges, by simpa using p.bounded⟩

def snapshotFromRecord (_ : PublishedDeliveryRecord) (reviewCopy : State) : DeliverySnapshot :=
  ⟨[("column", enumV 3), ("excluded", boolV false)],
   [("rec", enumV 1), ("rgen", natV 1), ("rrev", natV 1), ("latest", natV 1), ("everDelivered", boolV true)],
   reviewCopy⟩

structure UploadRequest where
  header : UploadHeader
  actor : UploadActor
  members : List (RosterAssembly.VersionedMember × String)
  edges : List (Nat × Nat)
  deriving DecidableEq

def reassembleRequest (header : UploadHeader) (actor : UploadActor)
    (stored : List DeliveryUploadPage) : UploadRequest :=
  ⟨header, actor,
    stored.flatMap (fun p => p.members.map fun m => (m.version, m.deliveryCommit)),
    stored.flatMap (fun p => p.edges)⟩

def publishedPagesMatch (pubDeliveries : Nat → Option PublishedDeliveryRecord)
    (pages : List DeliveryUploadPage) : Prop :=
  ∀ p ∈ pages, ∀ m ∈ p.members, ∀ rec,
    pubDeliveries m.version.id = some rec →
    m.deliveryCommit = rec.deliveryCommit ∧ m.version.generation = rec.generation

end KanderFormal.Proofs.JointReviewProgress
