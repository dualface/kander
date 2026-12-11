import KanderFormal.Semantics

/-
The joint review publication handshake machine (`internal/server/publications.go`,
`internal/server/publication_roster.go`, `internal/server/reviews.go`).

One instance describes one publication as seen by one member card. The global
publication status (`none`, `prepared`, `published`, `other`) is the same in the
instance of every member; `approved` is whether this member has recorded its
confirmation of the publication material and version.

`other` represents any unknown or corrupt persisted `Status` string on disk; the
shell never projects an unknown status to `none`, so `prepare` cannot overwrite
it and every event refuses `other`.

Boolean event arguments carry the integrity and freshness facts computed by the
shell under the project lock:
  - `prepare`: request validity (`valid`), roster assembly completeness/binding
    (`rosterOk`), valid distinct member versions (`membersValid`), card revision
    matches (`membersRevMatch`), and claimed + standing executions
    (`membersStanding`).
  - `prepareRetry`: `sameMaterial` is equality of the full `PublicationPrepare`
    digest (`Operation`, `Payload`, and ordered `Members`).
  - `confirm`: material digest match (`digestMatch` for `payloadDigest(Payload)`),
    prepared member/revision/generation match (`memberMatch`), current board
    revision match for the confirmer (`revMatch`), holder authority (`holderOk`),
    current claim generation match (`genMatch`), full-roster revision freshness
    (`rosterRevMatch`), full-roster claimed standing freshness (`rosterStanding`),
    and equality with an existing stored approval for the same member
    (`sameApproval`).
  - `bindPrepared` / `replayPublished`: operation name match (`opMatch`),
    material digest match (`digestMatch`), and exact authority member set match
    (`membersMatch`).
  - `validateMember`: current board revision match (`revMatch`), standing
    execution for the prepared generation (`standing`), and stored approval
    field match against the publication digest, prepared version, and current
    claim identity (`approvalMatch`).
  - `commit`: all members validated (`allValidated`), every changed claimed card
    within the confirmed member set (`scopeOk`), and non-empty marshaled
    operation result (`hasResult`), in addition to this member projection's own
    `approved = true`.
-/
namespace KanderFormal.Machines.ReviewPublication

open KanderFormal

def f (n : String) : Expr := .field n
def a (n : String) : Expr := .arg n
def tt : Expr := .boolLit true
def ff : Expr := .boolLit false
def andE (x y : Expr) : Expr := .and x y
def orE (x y : Expr) : Expr := .or x y
def notE (x : Expr) : Expr := .not x
def eq (x y : Expr) : Expr := .cmp .eq x y

def statusIs (c : String) : Expr := eq (f "status") (.enumLit "status" c)

/-- The conjunction of Boolean arguments. -/
def allArgs : List String → Expr
  | [] => tt
  | [x] => a x
  | x :: xs => andE (a x) (allArgs xs)

def boolArgs (names : List String) : List ArgDecl :=
  names.map fun n => { name := n, ty := .scalar .bool }

def prepareFacts : List String :=
  ["valid", "rosterOk", "membersValid", "membersRevMatch", "membersStanding"]

/-- `preparePublication` (new publication): requires no existing publication
record (`status == none`), valid request/roster/members, matching card revisions,
and claimed standing executions for all members. -/
def prepareEvent : EventDecl where
  name := "prepare"
  args := boolArgs prepareFacts
  guard := andE (statusIs "none") (allArgs prepareFacts)
  assigns := [("status", .enumLit "status" "prepared"), ("approved", ff)]

/-- `preparePublication` (repeated ID): replays unchanged in `prepared` or
`published` when the full `PublicationPrepare` digest matches (`sameMaterial`);
refuses mismatches (`idempotency_mismatch`), `none`, and `other`. -/
def prepareRetryEvent : EventDecl where
  name := "prepareRetry"
  args := boolArgs ["sameMaterial"]
  guard := andE (orE (statusIs "prepared") (statusIs "published")) (a "sameMaterial")
  assigns := []

def confirmFacts : List String :=
  ["digestMatch", "memberMatch", "revMatch", "holderOk", "genMatch",
    "rosterRevMatch", "rosterStanding"]

/-- `POST .../publications/{publication}/confirm`: records or idempotently
replays one member's confirmation while the publication is `prepared`. A
conflicting approval for an already-approved member is refused. -/
def confirmEvent : EventDecl where
  name := "confirm"
  args := boolArgs (confirmFacts ++ ["sameApproval"])
  guard := andE (statusIs "prepared")
    (andE (allArgs confirmFacts) (orE (notE (f "approved")) (a "sameApproval")))
  assigns := [("approved", tt)]

def bindPreparedFacts : List String := ["opMatch", "digestMatch", "membersMatch"]

/-- `publicationBinding` on a `prepared` publication: checks operation, material
digest, and exact authority member set before entering the write transaction. -/
def bindPreparedEvent : EventDecl where
  name := "bindPrepared"
  args := boolArgs bindPreparedFacts
  guard := andE (statusIs "prepared") (allArgs bindPreparedFacts)
  assigns := []

def replayPublishedFacts : List String := ["opMatch", "digestMatch"]

/-- `publicationBinding` / `reviewWriteChecked` on a `published` publication:
replays the persisted result unchanged when operation and material digest match. -/
def replayPublishedEvent : EventDecl where
  name := "replayPublished"
  args := boolArgs replayPublishedFacts
  guard := andE (statusIs "published") (allArgs replayPublishedFacts)
  assigns := []

def validateMemberFacts : List String := ["revMatch", "standing", "approvalMatch"]

/-- `validatePublication` (per member, before and after the write transaction):
requires `prepared`, matching board revision, standing claim at the prepared
generation, a recorded approval (`approved`), and matching approval fields. -/
def validateMemberEvent : EventDecl where
  name := "validateMember"
  args := boolArgs validateMemberFacts
  guard := andE (statusIs "prepared") (andE (f "approved") (allArgs validateMemberFacts))
  assigns := []

def commitFacts : List String := ["allValidated", "scopeOk", "hasResult"]

/-- `reviewWriteChecked` `After` commit transition (stepped on every member
projection): requires `prepared`, this member's `approved = true`, all members
validated, all changed claimed cards inside the confirmed member set, and a
non-empty operation result; transitions `status` to `published`. -/
def commitEvent : EventDecl where
  name := "commit"
  args := boolArgs commitFacts
  guard := andE (statusIs "prepared") (andE (f "approved") (allArgs commitFacts))
  assigns := [("status", .enumLit "status" "published")]

def reviewPublicationMachine : Machine where
  name := "reviewpublication"
  enums := [
    { name := "status", ctors := ["none", "prepared", "published", "other"] }
  ]
  params := []
  fields := [
    { name := "status", ty := .scalar (.enum "status"), init := enumV 0 },
    { name := "approved", ty := .scalar .bool, init := boolV false }
  ]
  events := [prepareEvent, prepareRetryEvent, confirmEvent, bindPreparedEvent,
    replayPublishedEvent, validateMemberEvent, commitEvent]
  queries := [
    { name := "exists", ty := .base .bool, body := orE (statusIs "prepared") (statusIs "published") },
    { name := "prepared", ty := .base .bool, body := statusIs "prepared" },
    { name := "published", ty := .base .bool, body := statusIs "published" },
    { name := "memberApproved", ty := .base .bool, body := andE (statusIs "prepared") (f "approved") }
  ]

end KanderFormal.Machines.ReviewPublication
