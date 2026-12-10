import KanderFormal.Proofs.IssueResultSave
import KanderFormal.Proofs.IssueWorkAdmission
import KanderFormal.Proofs.IssueDecisionProgress

/-! Operational model of distributed issue result progress: independent durable
server store (`PersistedStore`, `IssueResultSave`), publication record
(`IssueResult`), ordered close-decision history (`IssueResultDecision`),
evidence guards (`IssueAssessment`), sourced human grants (`UserGrant`), and
provider observation cuts. -/
namespace KanderFormal.Proofs.IssueProviderModel

open KanderFormal

/-- Fixed user-intended terminal outcome for an issue result workflow. -/
inductive Outcome
  | publishedOnly
  | equivalentOnly
  | declined
  | authorizedClose
  | remoteAlreadyClosed
  deriving DecidableEq, Repr

/-- Hidden provider ground truth while a publication intent is uncertain. -/
inductive PostEffect
  | beforePost
  | acceptedInvisible (commentId : Nat)
  | visible (commentId : Nat)
  deriving DecidableEq, Repr

/-- Hidden provider ground truth while a close consent is uncertain. -/
inductive CloseEffect
  | beforeClose
  | acceptedInvisible
  | visible
  deriving DecidableEq, Repr

/-- Sourced human decision grant bound to a specific observed `stateVer`.
Distinguishes fresh human authorization (`grant.stateVer = s.stateVer`) from
observation-token freshness (`q.token = (currentObs s).token`). -/
structure UserGrant where
  stateVer : Nat
  yes : Bool
  reconsider : Bool
  reference : String
  deriving DecidableEq, Repr

/-- Concrete member identity and delivery digest extracted from a completed
board card. -/
structure WorkSetMember where
  taskID : Nat
  deliveryDigest : Nat
  deriving DecidableEq, Repr

/-- Identity of an admitted issue work set (anchor + siblings with their task
IDs and delivery digests), carried from board admission into the issue state
and independent persisted store. -/
structure WorkSetIdentity where
  anchor : WorkSetMember
  siblings : List WorkSetMember
  deriving DecidableEq, Repr

/-- Independent durable central server snapshot, written only when a server
`IssueResultSave.save` transaction commits and preserved across restarts and
refused CAS attempts. -/
structure PersistedStore where
  rev : Nat
  workSet : Option WorkSetIdentity
  priorRecords : List IssueResult.Rq
  record : IssueResult.Rq
  decisions : List IssueDecisionProgress.Entry

/-- Full composed state of the durable server store, in-memory working view,
remote provider, and recovery cuts. -/
structure Sys where
  rev : Nat
  workSet : Option WorkSetIdentity
  priorRecords : List IssueResult.Rq
  record : IssueResult.Rq
  decisions : List IssueDecisionProgress.Entry
  persisted : Option PersistedStore
  existingComments : List IssueProviderObservation.Comment
  remoteClosed : Bool
  stateVer : Nat
  workVer : Nat
  postPending : Option PostEffect
  closePending : Option CloseEffect
  providerPosts : Nat
  providerCloses : Nat
  restarts : Nat
  casConflicts : Nat

/-- Client-visible state returned by a complete inspection: durable store plus
visible remote comments and state, without hidden provider ground truth. -/
structure Observable where
  rev : Nat
  priorRecords : List IssueResult.Rq
  record : IssueResult.Rq
  decisions : List IssueDecisionProgress.Entry
  visibleComments : List IssueProviderObservation.Comment
  visibleClosed : Bool
  visibleStateVer : Nat
  workVer : Nat

/-- Injective state-version encoding (`v ↦ "a...a"` of length `v`). -/
def versionTag (v : Nat) : String := String.ofList (List.replicate v 'a')

theorem versionTag_inj {v1 v2 : Nat} (h : versionTag v1 = versionTag v2) : v1 = v2 := by
  have hl : (List.replicate v1 'a').length = (List.replicate v2 'a').length := by
    have := congrArg (fun s : String => s.toList.length) h
    simpa [versionTag] using this
  simpa using hl

def visibleListing (author : Nat) (body : String) (s : Sys) : List IssueProviderObservation.Comment :=
  s.existingComments ++ match s.postPending with
    | some (.visible cid) => [⟨cid, author, body⟩]
    | _ => []

def visibleRemoteClosed (s : Sys) : Bool :=
  match s.closePending with
  | some .acceptedInvisible => false
  | _ => s.remoteClosed

def currentObs (s : Sys) : IssueDecisionProgress.Observation :=
  ⟨versionTag s.workVer ++ ":" ++ versionTag s.stateVer ++ ":" ++ (if visibleRemoteClosed s then "c" else "o"),
    versionTag s.stateVer, visibleRemoteClosed s⟩

def observe (author : Nat) (body : String) (s : Sys) : Observable :=
  ⟨s.rev, s.priorRecords, s.record, s.decisions, visibleListing author body s, visibleRemoteClosed s, s.stateVer, s.workVer⟩

/-- Durable central read-back from the independent `persisted` store, gated by
`IssueResultSave.read` (`found = true`). Returns `none` before any save commits. -/
def durableReadBack (p : Params) (s : Sys) : Option PersistedStore :=
  match s.persisted with
  | none => none
  | some store =>
      match step IssueResultSave.M p (IssueResultSave.enc ⟨store.rev⟩) ⟨"read", [boolV true]⟩ with
      | some _ => some store
      | none => none

/-- Initial issue-result state derived from an admitted work version `w ≥ 1`
and concrete work-set identity `ws`, before any central save or provider write. -/
def initForWork (w : Nat) (ws : Option WorkSetIdentity := none) : Sys where
  rev := 0
  workSet := ws
  priorRecords := []
  record := IssueProviderObservation.freshRecord
  decisions := []
  persisted := none
  existingComments := []
  remoteClosed := false
  stateVer := 1
  workVer := w
  postPending := none
  closePending := none
  providerPosts := 0
  providerCloses := 0
  restarts := 0
  casConflicts := 0

/-- Default single-card initial state (`workVer = 1`). -/
def init : Sys := initForWork 1

def hasDecisionOn (v : Nat) (status : Nat) (ds : List IssueDecisionProgress.Entry) : Prop :=
  ∃ e ∈ ds, e.consent.version = versionTag v ∧ e.status.val = status

def hasUncertainCloseOn (v : Nat) (ds : List IssueDecisionProgress.Entry) : Prop :=
  hasDecisionOn v 2 ds

/-- No non-reconsiderable consent (`uncertain`, `closed`, `observed-closed`,
`superseded`) already exists on state version `v`. -/
def decisionOpenOn (v : Nat) (ds : List IssueDecisionProgress.Entry) : Prop :=
  ∀ e ∈ ds, e.consent.version = versionTag v → e.status.val = 1 ∨ e.status.val = 6

/-- Terminal predicate for each fixed user-intended outcome. -/
def satisfies (goal : Outcome) (s : Sys) : Prop :=
  0 < s.rev ∧
  match goal with
  | .publishedOnly => s.record.st = 2 ∧ s.record.cpos = true ∧ s.record.unc = 0
  | .equivalentOnly => s.record.st = 3 ∧ s.record.cpos = true ∧ s.record.unc = 0
  | .declined =>
      (s.record.st = 2 ∨ s.record.st = 3) ∧ s.record.unc = 0 ∧
      visibleRemoteClosed s = false ∧
      ¬ hasUncertainCloseOn s.stateVer s.decisions ∧
      hasDecisionOn s.stateVer 1 s.decisions
  | .authorizedClose =>
      (s.record.st = 2 ∨ s.record.st = 3) ∧ s.record.unc = 0 ∧
      s.remoteClosed = true ∧ visibleRemoteClosed s = true ∧
      (hasDecisionOn s.stateVer 3 s.decisions ∨ hasDecisionOn s.stateVer 4 s.decisions)
  | .remoteAlreadyClosed =>
      (s.record.st = 2 ∨ s.record.st = 3) ∧ s.record.unc = 0 ∧
      s.remoteClosed = true ∧ visibleRemoteClosed s = true

/-- One successful server CAS save step on `IssueResultSave.M`. -/
def saveRev (p : Params) (rev : Nat) : Prop :=
  step IssueResultSave.M p (IssueResultSave.enc ⟨rev⟩)
    ⟨"save", [boolV true, natV rev, boolV true, boolV true, boolV true]⟩ =
    some (IssueResultSave.enc ⟨rev + 1⟩)

/-- Update the last decision entry status via `IssueResultDecision.M`. -/
def updateLastDecision (p : Params) (ev : Event) :
    List IssueDecisionProgress.Entry → Option (List IssueDecisionProgress.Entry)
  | [] => none
  | [e] =>
      match step IssueResultDecision.M p (IssueResultDecision.enc ⟨e.status.val, 0, 0⟩) ev with
      | some st =>
          match lookup "ds" st with
          | some (.scalar (.enum ds)) =>
              if h : ds < 8 then some [{ e with status := ⟨ds, h⟩ }] else none
          | _ => none
      | none => none
  | e :: rest => (updateLastDecision p ev rest).map (e :: ·)

/-- Exact Unicode White_Space predicate matching Go's `unicode.IsSpace` /
`strings.TrimSpace` on every Unicode scalar value while remaining
kernel-reducible. -/
def isUnicodeSpace (c : Char) : Bool :=
  let n := c.val.toNat
  n == 0x09 || n == 0x0A || n == 0x0B || n == 0x0C || n == 0x0D || n == 0x20 ||
  n == 0x85 || n == 0xA0 || n == 0x1680 ||
  (0x2000 ≤ n && n ≤ 0x200A) ||
  n == 0x2028 || n == 0x2029 || n == 0x202F || n == 0x205F || n == 0x3000

/-- Canonical comparison key for consent references, matching Go's
`strings.TrimSpace` across all Unicode whitespace while remaining
kernel-reducible and preserving the raw reference string in audit records. -/
def consentRefKey (ref : String) : String :=
  String.ofList ((ref.toList.dropWhile isUnicodeSpace).reverse.dropWhile isUnicodeSpace).reverse

/-- Whether `ref` (under the canonical `consentRefKey` matching Go's
`strings.TrimSpace`) was already used for a `yes` close consent on an earlier
remote state version (mirroring `hasPriorYesReference` in `result_sync.go`). -/
def reusedPriorYes (v : Nat) (ref : String) (ds : List IssueDecisionProgress.Entry) : Bool :=
  let key := consentRefKey ref
  if key.isEmpty then false
  else ds.any (fun e => decide (e.consent.yes = true ∧ e.consent.version ≠ versionTag v ∧ consentRefKey e.consent.reference = key))

/-- Helper to record a committed central save into `persisted`. -/
def commitStore (rev : Nat) (ws : Option WorkSetIdentity) (priors : List IssueResult.Rq)
    (rec : IssueResult.Rq) (ds : List IssueDecisionProgress.Entry) : Option PersistedStore :=
  some ⟨rev, ws, priors, rec, ds⟩

/-- Production transition relation parameterized by `checkConsentVer : Bool`.
When `checkConsentVer = true` (`Step`), every close decision requires a fresh
human grant bound to `s.stateVer` (`checkConsentVer = true`) and a fresh
`IssueAssessment.freshConsent` reference (`checkFreshConsent = true`) in
addition to the current observation token. Setting either flag to `false`
models the corresponding single-guard mutation for negative controls. -/
inductive StepM (checkConsentVer checkFreshConsent : Bool) (maxGrantVer : Option Nat) (p : Params) (author : Nat) (body : String) : Sys → Sys → Prop
  | inspect {s : Sys} {r1 r2 : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc r1))
      (hrec :
        if r1.st = 1 then
          IssueProviderObservation.inspect p (IssueResult.enc r1) author body id
            (visibleListing author body s) = some (IssueResult.enc r2)
        else r2 = r1)
      (hsave : saveRev p s.rev) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 1
          record := r2
          decisions := s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords r2
            (s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s)))
          postPending := if r2.st = 2 then none else s.postPending
          closePending :=
            if visibleRemoteClosed s = true ∨
               !(s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))).any
                  (fun e => decide (e.consent.version = versionTag s.stateVer ∧ e.status.val = 2))
            then none else s.closePending }

  | applyPublish {s : Sys} {rRead rInt rPub : IssueResult.Rq} {cid : Nat}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hint : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ =
        some (IssueResult.enc rInt))
      (hsave1 : saveRev p s.rev)
      (hcid : 0 < cid)
      (hmatch : IssueProviderObservation.commentMatches author body ⟨cid, author, body⟩ = true)
      (hpub : step IssueResult.M p (IssueResult.enc rInt)
        ⟨"publish", [boolV true, natV cid]⟩ = some (IssueResult.enc rPub))
      (hsave2 : saveRev p (s.rev + 1)) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 2
          record := rPub
          persisted := commitStore (s.rev + 2) s.workSet s.priorRecords rPub s.decisions
          postPending := none
          providerPosts := s.providerPosts + 1 }

  | applyEquivalent {s : Sys} {rRead rEq : IssueResult.Rq} {cid : Nat}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hvis : ∃ c ∈ visibleListing author body s, c.id = cid ∧ 0 < cid)
      (heq : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"equivalent", [boolV true, boolV true, boolV true, natV 1, natV cid, natV 1, boolV true]⟩ =
        some (IssueResult.enc rEq))
      (hsave : saveRev p s.rev) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 1
          record := rEq
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rEq s.decisions
          postPending := none }

  | reassess {s : Sys} {rRead rRe : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hre : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"reassess", []⟩ = some (IssueResult.enc rRe))
      (hsave : saveRev p s.rev) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 1
          record := rRe
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rRe s.decisions }

  | providerExternalComment {s : Sys} {c : IssueProviderObservation.Comment}
      (hcid : 0 < c.id) (hbound : c.id ≤ p "maxId") (hnonce : c.body ≠ body) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with existingComments := s.existingComments ++ [c] }

  | applyReject {s : Sys} {rRead rInt rRej : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hint : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ =
        some (IssueResult.enc rInt))
      (hsave1 : saveRev p s.rev)
      (hrej : step IssueResult.M p (IssueResult.enc rInt)
        ⟨"reject", [natV 1]⟩ = some (IssueResult.enc rRej))
      (hsave2 : saveRev p (s.rev + 1)) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 2
          record := rRej
          persisted := commitStore (s.rev + 2) s.workSet s.priorRecords rRej s.decisions
          postPending := none
          providerPosts := s.providerPosts + 1 }

  | applyCutBeforePost {s : Sys} {rRead rInt : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hint : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ =
        some (IssueResult.enc rInt))
      (hsave : saveRev p s.rev) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 1
          record := rInt
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rInt s.decisions
          postPending := some .beforePost }

  | applyCutAcceptedInvisible {s : Sys} {rRead rInt : IssueResult.Rq} {cid : Nat}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hint : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ =
        some (IssueResult.enc rInt))
      (hsave : saveRev p s.rev)
      (hcid : 0 < cid) (hbound : cid ≤ p "maxId") :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 1
          record := rInt
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rInt s.decisions
          postPending := some (.acceptedInvisible cid)
          providerPosts := s.providerPosts + 1 }

  | providerRevealPost {s : Sys} {cid : Nat}
      (hp : s.postPending = some (.acceptedInvisible cid)) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s { s with postPending := some (.visible cid) }

  | decideNo {s : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {g : UserGrant} {ds' : List IssueDecisionProgress.Entry}
      (hno : q.yes = false)
      (hgYes : g.yes = false) (hgRef : g.reference = q.reference) (hgRec : g.reconsider = q.reconsider)
      (hgVer : checkConsentVer = true → g.stateVer = s.stateVer)
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (IssueResult.enc rDec, IssueResultDecision.enc ⟨1, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (ds', false))
      (hsave : saveRev p s.rev) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 1
          record := rDec
          decisions := ds'
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rDec ds' }

  | decideYesClose {s : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {g : UserGrant} {dsMid dsDone : List IssueDecisionProgress.Entry}
      (hyes : q.yes = true)
      (hgYes : g.yes = true) (hgRef : g.reference = q.reference) (hgRec : g.reconsider = q.reconsider)
      (hgVer : checkConsentVer = true → g.stateVer = s.stateVer)
      (hgFresh : checkFreshConsent = true → IssueAssessment.accepts "freshConsent" [true, reusedPriorYes s.stateVer q.reference s.decisions] = true)
      (hgCap : ∀ v, maxGrantVer = some v → g.stateVer < v)
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (IssueResult.enc rDec, IssueResultDecision.enc ⟨2, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (dsMid, true))
      (hsave1 : saveRev p s.rev)
      (hdone : updateLastDecision p ⟨"closeDone", []⟩ dsMid = some dsDone)
      (hsave2 : saveRev p (s.rev + 1)) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 2
          record := rDec
          decisions := dsDone
          persisted := commitStore (s.rev + 2) s.workSet s.priorRecords rDec dsDone
          remoteClosed := true
          closePending := none
          providerCloses := s.providerCloses + 1 }

  | decideYesReject {s : Sys} {rRead rDec rFail : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {g : UserGrant} {dsMid dsRej : List IssueDecisionProgress.Entry}
      (hyes : q.yes = true)
      (hgYes : g.yes = true) (hgRef : g.reference = q.reference) (hgRec : g.reconsider = q.reconsider)
      (hgVer : checkConsentVer = true → g.stateVer = s.stateVer)
      (hgFresh : checkFreshConsent = true → IssueAssessment.accepts "freshConsent" [true, reusedPriorYes s.stateVer q.reference s.decisions] = true)
      (hgCap : ∀ v, maxGrantVer = some v → g.stateVer < v)
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (IssueResult.enc rDec, IssueResultDecision.enc ⟨2, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (dsMid, true))
      (hsave1 : saveRev p s.rev)
      (hrej : updateLastDecision p ⟨"closeRejected", []⟩ dsMid = some dsRej)
      (hfail : step IssueResult.M p (IssueResult.enc rDec)
        ⟨"failClose", [natV 1]⟩ = some (IssueResult.enc rFail))
      (hsave2 : saveRev p (s.rev + 1)) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 2
          record := rFail
          decisions := dsRej
          persisted := commitStore (s.rev + 2) s.workSet s.priorRecords rFail dsRej
          providerCloses := s.providerCloses + 1 }

  | decideYesCutBeforeClose {s : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {g : UserGrant} {dsMid : List IssueDecisionProgress.Entry}
      (hyes : q.yes = true)
      (hgYes : g.yes = true) (hgRef : g.reference = q.reference) (hgRec : g.reconsider = q.reconsider)
      (hgVer : checkConsentVer = true → g.stateVer = s.stateVer)
      (hgFresh : checkFreshConsent = true → IssueAssessment.accepts "freshConsent" [true, reusedPriorYes s.stateVer q.reference s.decisions] = true)
      (hgCap : ∀ v, maxGrantVer = some v → g.stateVer < v)
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (IssueResult.enc rDec, IssueResultDecision.enc ⟨2, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (dsMid, true))
      (hsave : saveRev p s.rev) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 1
          record := rDec
          decisions := dsMid
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rDec dsMid
          closePending := some .beforeClose }

  | decideYesCutAcceptedInvisible {s : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {g : UserGrant} {dsMid : List IssueDecisionProgress.Entry}
      (hyes : q.yes = true)
      (hgYes : g.yes = true) (hgRef : g.reference = q.reference) (hgRec : g.reconsider = q.reconsider)
      (hgVer : checkConsentVer = true → g.stateVer = s.stateVer)
      (hgFresh : checkFreshConsent = true → IssueAssessment.accepts "freshConsent" [true, reusedPriorYes s.stateVer q.reference s.decisions] = true)
      (hgCap : ∀ v, maxGrantVer = some v → g.stateVer < v)
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (IssueResult.enc rDec, IssueResultDecision.enc ⟨2, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (dsMid, true))
      (hsave : saveRev p s.rev) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 1
          record := rDec
          decisions := dsMid
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rDec dsMid
          remoteClosed := true
          closePending := some .acceptedInvisible
          providerCloses := s.providerCloses + 1 }

  | providerRevealClose {s : Sys}
      (hc : s.closePending = some .acceptedInvisible) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s { s with closePending := some .visible }

  | remoteCloseExternal {s : Sys} (hopen : s.remoteClosed = false) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          remoteClosed := true
          stateVer := s.stateVer + 1
          closePending := none }

  | remoteReopen {s : Sys} (hclosed : s.remoteClosed = true) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          remoteClosed := false
          stateVer := s.stateVer + 1
          closePending := none }

  | evidenceChange {s : Sys} (hbound : s.workVer + 1 ≤ p "maxId") :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s { s with workVer := s.workVer + 1 }

  | newWorkVersion {s : Sys}
      (hpub : s.record.st = 2 ∨ s.record.st = 3) (hunc0 : s.record.unc = 0)
      (hbound : s.workVer + 1 ≤ p "maxId") :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          priorRecords := s.priorRecords ++ [s.record]
          record := IssueProviderObservation.freshRecord
          postPending := none
          workVer := s.workVer + 1 }

  | serviceRestart {s : Sys}
      (hread : step IssueResultSave.M p (IssueResultSave.enc ⟨s.rev⟩)
        ⟨"read", [boolV (decide (0 < s.rev))]⟩ ≠ none) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s { s with restarts := s.restarts + 1 }

  | casConflict {s : Sys} {expected : Nat} {workOk : Bool}
      (href : step IssueResultSave.M p (IssueResultSave.enc ⟨s.rev⟩)
        ⟨"save", [boolV workOk, natV expected, boolV true, boolV true, boolV true]⟩ = none) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s { s with casConflicts := s.casConflicts + 1 }

/-- Production step relation with both token-version, state-version, and
fresh-consent-reference guards enabled. -/
abbrev Step (p : Params) (author : Nat) (body : String) : Sys → Sys → Prop :=
  StepM true true none p author body

/-- Client-and-visibility-only suffix steps for a fixed work version and state
version, parameterized by the optional sourced human grant `grant`. Excludes
external fabrications (`newWorkVersion`, `providerExternalComment`,
`remoteReopen`, `remoteCloseExternal`, `evidenceChange`). -/
inductive ClientStep (p : Params) (author : Nat) (body : String) (grant : Option UserGrant) :
    Sys → Sys → Prop
  | inspect {s s' : Sys} {r1 r2 : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc r1))
      (hrec :
        if r1.st = 1 then
          IssueProviderObservation.inspect p (IssueResult.enc r1) author body id
            (visibleListing author body s) = some (IssueResult.enc r2)
        else r2 = r1)
      (hsave : saveRev p s.rev)
      (heq : s' = { s with
          rev := s.rev + 1
          record := r2
          decisions := s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords r2
            (s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s)))
          postPending := if r2.st = 2 then none else s.postPending
          closePending :=
            if visibleRemoteClosed s = true ∨
               !(s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))).any
                  (fun e => decide (e.consent.version = versionTag s.stateVer ∧ e.status.val = 2))
            then none else s.closePending }) :
      ClientStep p author body grant s s'
  | applyPublish {s s' : Sys} {rRead rInt rPub : IssueResult.Rq} {cid : Nat}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hint : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ =
        some (IssueResult.enc rInt))
      (hsave1 : saveRev p s.rev) (hcid : 0 < cid)
      (hmatch : IssueProviderObservation.commentMatches author body ⟨cid, author, body⟩ = true)
      (hpub : step IssueResult.M p (IssueResult.enc rInt)
        ⟨"publish", [boolV true, natV cid]⟩ = some (IssueResult.enc rPub))
      (hsave2 : saveRev p (s.rev + 1))
      (heq : s' = { s with
          rev := s.rev + 2, record := rPub,
          persisted := commitStore (s.rev + 2) s.workSet s.priorRecords rPub s.decisions,
          postPending := none, providerPosts := s.providerPosts + 1 }) :
      ClientStep p author body grant s s'
  | applyEquivalent {s s' : Sys} {rRead rEq : IssueResult.Rq} {cid : Nat}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hvis : ∃ c ∈ visibleListing author body s, c.id = cid ∧ 0 < cid)
      (heqStep : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"equivalent", [boolV true, boolV true, boolV true, natV 1, natV cid, natV 1, boolV true]⟩ =
        some (IssueResult.enc rEq))
      (hsave : saveRev p s.rev)
      (heq : s' = { s with
          rev := s.rev + 1, record := rEq,
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rEq s.decisions,
          postPending := none }) :
      ClientStep p author body grant s s'
  | reassess {s s' : Sys} {rRead rRe : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hre : step IssueResult.M p (IssueResult.enc rRead) ⟨"reassess", []⟩ = some (IssueResult.enc rRe))
      (hsave : saveRev p s.rev)
      (heq : s' = { s with
          rev := s.rev + 1, record := rRe,
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rRe s.decisions }) :
      ClientStep p author body grant s s'
  | providerRevealPost {s : Sys} {cid : Nat}
      (hp : s.postPending = some (.acceptedInvisible cid)) :
      ClientStep p author body grant s { s with postPending := some (.visible cid) }
  | providerRevealClose {s : Sys}
      (hc : s.closePending = some .acceptedInvisible) :
      ClientStep p author body grant s { s with closePending := some .visible }
  | decideNo {s s' : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {g : UserGrant} {ds' : List IssueDecisionProgress.Entry}
      (hgrant : grant = some g)
      (hno : q.yes = false) (hgYes : g.yes = false) (hgRef : g.reference = q.reference)
      (hgRec : g.reconsider = q.reconsider) (hgVer : g.stateVer = s.stateVer)
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (IssueResult.enc rDec, IssueResultDecision.enc ⟨1, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (ds', false))
      (hsave : saveRev p s.rev)
      (heq : s' = { s with
          rev := s.rev + 1, record := rDec, decisions := ds',
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rDec ds' }) :
      ClientStep p author body grant s s'
  | decideYesClose {s s' : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {g : UserGrant} {dsMid dsDone : List IssueDecisionProgress.Entry}
      (hgrant : grant = some g)
      (hyes : q.yes = true) (hgYes : g.yes = true) (hgRef : g.reference = q.reference)
      (hgRec : g.reconsider = q.reconsider) (hgVer : g.stateVer = s.stateVer)
      (hgFresh : IssueAssessment.accepts "freshConsent" [true, reusedPriorYes s.stateVer q.reference s.decisions] = true)
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (IssueResult.enc rDec, IssueResultDecision.enc ⟨2, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (dsMid, true))
      (hsave1 : saveRev p s.rev)
      (hdone : updateLastDecision p ⟨"closeDone", []⟩ dsMid = some dsDone)
      (hsave2 : saveRev p (s.rev + 1))
      (heq : s' = { s with
          rev := s.rev + 2, record := rDec, decisions := dsDone,
          persisted := commitStore (s.rev + 2) s.workSet s.priorRecords rDec dsDone,
          remoteClosed := true, closePending := none, providerCloses := s.providerCloses + 1 }) :
      ClientStep p author body grant s s'

theorem ClientStep.toStep {p : Params} {author : Nat} {body : String} {grant : Option UserGrant}
    {s s' : Sys} (h : ClientStep p author body grant s s') : Step p author body s s' := by
  cases h with
  | inspect hread hrec hsave heq => subst heq; exact StepM.inspect hread hrec hsave
  | applyPublish hread hint hsave1 hcid hmatch hpub hsave2 heq =>
    subst heq; exact StepM.applyPublish hread hint hsave1 hcid hmatch hpub hsave2
  | applyEquivalent hread hvis heqStep hsave heq =>
    subst heq; exact StepM.applyEquivalent hread hvis heqStep hsave
  | reassess hread hre hsave heq => subst heq; exact StepM.reassess hread hre hsave
  | providerRevealPost hp => exact StepM.providerRevealPost hp
  | providerRevealClose hc => exact StepM.providerRevealClose hc
  | decideNo _ hno hgYes hgRef hgRec hgVer hread hauth hdec hsave heq =>
    subst heq; exact StepM.decideNo hno hgYes hgRef hgRec (fun _ => hgVer) hread hauth hdec hsave
  | decideYesClose _ hyes hgYes hgRef hgRec hgVer hgFresh hread hauth hdec hsave1 hdone hsave2 heq =>
    subst heq; exact StepM.decideYesClose hyes hgYes hgRef hgRec (fun _ => hgVer) (fun _ => hgFresh) (fun _ h => by cases h) hread hauth hdec hsave1 hdone hsave2

theorem ClientStep.preserves_versions {p : Params} {author : Nat} {body : String}
    {grant : Option UserGrant} {s s' : Sys} (h : ClientStep p author body grant s s') :
    s'.workVer = s.workVer ∧ s'.stateVer = s.stateVer ∧ s'.existingComments = s.existingComments ∧ s'.workSet = s.workSet := by
  cases h with
  | inspect _ _ _ heq => subst heq; exact ⟨rfl, rfl, rfl, rfl⟩
  | applyPublish _ _ _ _ _ _ _ heq => subst heq; exact ⟨rfl, rfl, rfl, rfl⟩
  | applyEquivalent _ _ _ _ heq => subst heq; exact ⟨rfl, rfl, rfl, rfl⟩
  | reassess _ _ _ heq => subst heq; exact ⟨rfl, rfl, rfl, rfl⟩
  | providerRevealPost => exact ⟨rfl, rfl, rfl, rfl⟩
  | providerRevealClose => exact ⟨rfl, rfl, rfl, rfl⟩
  | decideNo _ _ _ _ _ _ _ _ _ _ heq => subst heq; exact ⟨rfl, rfl, rfl, rfl⟩
  | decideYesClose _ _ _ _ _ _ _ _ _ _ _ _ _ heq => subst heq; exact ⟨rfl, rfl, rfl, rfl⟩

inductive Path (r : Sys → Sys → Prop) : Sys → Sys → Prop
  | nil (s : Sys) : Path r s s
  | cons {s1 s2 s3 : Sys} : r s1 s2 → Path r s2 s3 → Path r s1 s3

theorem Path.append {r : Sys → Sys → Prop} {a b c : Sys} (p1 : Path r a b) (p2 : Path r b c) :
    Path r a c := by
  induction p1 with
  | nil => exact p2
  | cons e _ ih => exact .cons e (ih p2)

theorem Path.single {r : Sys → Sys → Prop} {a b : Sys} (e : r a b) : Path r a b :=
  .cons e (.nil b)

theorem Path.map {r1 r2 : Sys → Sys → Prop} (f : ∀ {a b}, r1 a b → r2 a b)
    {a b : Sys} (h : Path r1 a b) : Path r2 a b := by
  induction h with
  | nil s => exact .nil s
  | cons e _ ih => exact .cons (f e) ih

theorem clientPath_preserves_versions {p : Params} {author : Nat} {body : String}
    {grant : Option UserGrant} {s t : Sys} (h : Path (ClientStep p author body grant) s t) :
    t.workVer = s.workVer ∧ t.stateVer = s.stateVer ∧ t.existingComments = s.existingComments ∧ t.workSet = s.workSet := by
  induction h with
  | nil => exact ⟨rfl, rfl, rfl, rfl⟩
  | cons e _ ih =>
    obtain ⟨h1, h2, h3, h4⟩ := e.preserves_versions
    obtain ⟨ih1, ih2, ih3, ih4⟩ := ih
    exact ⟨ih1.trans h1, ih2.trans h2, ih3.trans h3, ih4.trans h4⟩

/-! ## Shared helper lemmas & monotonic history invariants -/

theorem saveRev_of_le {p : Params} {rev : Nat} (h : rev + 1 ≤ p "maxRev") : saveRev p rev := by
  unfold saveRev
  rw [IssueResultSave.step_save]
  have h0 : rev ≤ p "maxRev" := by omega
  simp [h0, h]

theorem read_ok {p : Params} {r : IssueResult.Rq} {w : Nat}
    (hw1 : 1 ≤ w) (hw2 : w ≤ p "maxId") :
    step IssueResult.M p (IssueResult.enc r) ⟨"read", [boolV true, boolV true, natV w]⟩ =
      some (IssueResult.enc { r with iid := true, cw := w }) := by
  rw [IssueResult.step_read]
  have hne : w ≠ 0 := by omega
  simp [hw2, hne]

theorem updateLastDecision_consents (p : Params) (ev : Event)
    {ds ds' : List IssueDecisionProgress.Entry} (h : updateLastDecision p ev ds = some ds') :
    ds'.map IssueDecisionProgress.Entry.consent = ds.map IssueDecisionProgress.Entry.consent := by
  induction ds generalizing ds' with
  | nil => simp [updateLastDecision] at h
  | cons e rest ih =>
    cases rest with
    | nil =>
      simp only [updateLastDecision] at h
      cases hst : step IssueResultDecision.M p (IssueResultDecision.enc ⟨e.status.val, 0, 0⟩) ev with
      | none => simp [hst] at h
      | some st =>
        simp only [hst] at h
        cases hlu : lookup "ds" st with
        | none => simp [hlu] at h
        | some v =>
          cases v with
          | scalar sv =>
            cases sv with
            | enum dsv =>
              simp only [hlu] at h
              by_cases hlt : dsv < 8
              · simp [hlt] at h; subst h; rfl
              · simp [hlt] at h
            | _ => simp [hlu] at h
          | _ => simp [hlu] at h
    | cons e2 rest2 =>
      simp only [updateLastDecision] at h
      cases hu : updateLastDecision p ev (e2 :: rest2) with
      | none => simp [hu] at h
      | some tail =>
        simp [hu] at h
        subst h
        simpa using ih hu

theorem updateLastDecision_append (p : Params) (ev : Event)
    (ds : List IssueDecisionProgress.Entry) (e e' : IssueDecisionProgress.Entry)
    (h : updateLastDecision p ev [e] = some [e']) :
    updateLastDecision p ev (ds ++ [e]) = some (ds ++ [e']) := by
  induction ds with
  | nil => simpa using h
  | cons a rest ih =>
    cases rest with
    | nil =>
      simp only [List.cons_append, List.nil_append, updateLastDecision]
      have h1 : updateLastDecision p ev [e] = some [e'] := h
      simp only [updateLastDecision] at h1
      rw [h1]
      rfl
    | cons b rest2 =>
      change (updateLastDecision p ev ((b :: rest2) ++ [e])).map (a :: ·) = some (a :: ((b :: rest2) ++ [e']))
      rw [ih]
      rfl

theorem saveDecision_appends_consent {p : Params} {x : IssueResult.Rq} {dg : Bool}
    {o : IssueDecisionProgress.Observation} {ds ds' : List IssueDecisionProgress.Entry}
    {q : IssueDecisionProgress.Request} {id : Nat} {eff : Bool}
    (h : IssueDecisionProgress.saveDecision p x dg o ds q id = some (ds', eff)) :
    ∃ e, ds' = ds ++ [e] ∧ e.consent = ⟨o.version, q.yes, q.reference⟩ := by
  unfold IssueDecisionProgress.saveDecision at h
  cases ha : IssueDecisionProgress.authorize p x dg o ds q id with
  | none => simp [ha] at h
  | some pair =>
    obtain ⟨upd, app⟩ := pair
    simp only [ha] at h
    cases hl : lookup "ds" app with
    | none => simp [hl] at h
    | some v =>
      cases v with
      | scalar sv =>
        cases sv with
        | enum st =>
          simp only [hl, bind, Option.bind, pure] at h
          by_cases hlt : st < 8
          · simp only [hlt, ↓reduceDIte, Option.some.injEq, Prod.mk.injEq] at h
            obtain ⟨rfl, _⟩ := h
            exact ⟨⟨⟨o.version, q.yes, q.reference⟩, ⟨st, hlt⟩⟩, rfl, rfl⟩
          · simp [hlt] at h
        | _ => simp [hl] at h
      | _ => simp [hl] at h

theorem authorize_requires_reference {p : Params} {x : IssueResult.Rq} {dg : Bool}
    {o : IssueDecisionProgress.Observation} {ds : List IssueDecisionProgress.Entry}
    {q : IssueDecisionProgress.Request} {id : Nat} {u a : State}
    (h : IssueDecisionProgress.authorize p x dg o ds q id = some (u, a)) :
    q.reference.trimAscii.isEmpty = false := by
  unfold IssueDecisionProgress.authorize at h
  by_cases hemp : q.reference.trimAscii.isEmpty = true
  · have hfields : IssueAssessment.accepts "decisionFields" [q.yes, !q.yes, !q.reference.trimAscii.isEmpty] = false := by
      rw [hemp]; cases q.yes <;> decide
    cases htok : IssueAssessment.accepts "currentObservation" [decide (q.token = o.token)] with
    | false => simp [htok, guard, failure, Alternative.failure, bind, Option.bind] at h
    | true =>
      simp only [htok, guard, Option.pure_def, ↓reduceIte, bind, Option.bind] at h
      rw [IssueDecisionProgress.scan_current] at h
      have hlu : lookup "acc"
          (IssueResultDecision.enc ⟨0, IssueResultDecision.scanAcc q.reconsider (!q.yes) 0
            (IssueDecisionProgress.current o ds), 0⟩) =
          some (.scalar (.enum (IssueResultDecision.scanAcc q.reconsider (!q.yes) 0
            (IssueDecisionProgress.current o ds)))) := rfl
      simp only [hlu, hfields] at h
      have hnone := (IssueResult.decide_refused p x dg o.closed
        (IssueResultDecision.scanAcc q.reconsider (!q.yes) 0 (IssueDecisionProgress.current o ds)) false).2.2.2.2.2 rfl
      rw [hnone] at h
      simp at h
  · cases hval : q.reference.trimAscii.isEmpty <;> simp_all

theorem durableReadBack_of_persisted (p : Params) (s : Sys) (store : PersistedStore)
    (hp : s.persisted = some store) (hpos : 0 < store.rev) :
    durableReadBack p s = some store := by
  unfold durableReadBack
  simp only [hp]
  rw [IssueResultSave.step_read]
  have hne : store.rev ≠ 0 := Nat.ne_of_gt hpos
  simp [hne]

theorem durableReadBack_none_of_none (p : Params) (s : Sys) (hp : s.persisted = none) :
    durableReadBack p s = none := by
  unfold durableReadBack; rw [hp]

theorem step_preserves_consents_and_rev {checkVer checkFresh : Bool} {cap : Option Nat} {p : Params} {author : Nat} {body : String}
    {s t : Sys} (h : StepM checkVer checkFresh cap p author body s t) :
    (s.decisions.map IssueDecisionProgress.Entry.consent <+:
      t.decisions.map IssueDecisionProgress.Entry.consent) ∧
    (s.priorRecords <+: t.priorRecords) ∧
    s.rev ≤ t.rev := by
  cases h with
  | inspect =>
    refine ⟨?_, List.prefix_refl _, Nat.le_succ _⟩
    have heq : (List.map (IssueDecisionProgress.reconcile p (currentObs s)) s.decisions).map
        IssueDecisionProgress.Entry.consent = s.decisions.map IssueDecisionProgress.Entry.consent := by
      rw [List.map_map]
      exact List.map_congr_left (fun _ _ => rfl)
    rw [heq]; exact List.prefix_refl _
  | applyPublish => exact ⟨List.prefix_refl _, List.prefix_refl _, by dsimp; omega⟩
  | applyEquivalent => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_succ _⟩
  | reassess => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_succ _⟩
  | providerExternalComment => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩
  | applyReject => exact ⟨List.prefix_refl _, List.prefix_refl _, by dsimp; omega⟩
  | applyCutBeforePost => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_succ _⟩
  | applyCutAcceptedInvisible => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_succ _⟩
  | providerRevealPost => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩
  | decideNo _ _ _ _ _ _ _ hdec _ =>
    obtain ⟨e, rfl, _⟩ := saveDecision_appends_consent hdec
    exact ⟨by simp [List.map_append], List.prefix_refl _, Nat.le_succ _⟩
  | decideYesClose _ _ _ _ _ _ _ _ _ hdec _ hdone _ =>
    obtain ⟨e, rfl, _⟩ := saveDecision_appends_consent hdec
    rw [updateLastDecision_consents p _ hdone]
    exact ⟨by simp [List.map_append], List.prefix_refl _, by dsimp; omega⟩
  | decideYesReject _ _ _ _ _ _ _ _ _ hdec _ hrej _ _ =>
    obtain ⟨e, rfl, _⟩ := saveDecision_appends_consent hdec
    rw [updateLastDecision_consents p _ hrej]
    exact ⟨by simp [List.map_append], List.prefix_refl _, by dsimp; omega⟩
  | decideYesCutBeforeClose _ _ _ _ _ _ _ _ _ hdec _ =>
    obtain ⟨e, rfl, _⟩ := saveDecision_appends_consent hdec
    exact ⟨by simp [List.map_append], List.prefix_refl _, Nat.le_succ _⟩
  | decideYesCutAcceptedInvisible _ _ _ _ _ _ _ _ _ hdec _ =>
    obtain ⟨e, rfl, _⟩ := saveDecision_appends_consent hdec
    exact ⟨by simp [List.map_append], List.prefix_refl _, Nat.le_succ _⟩
  | providerRevealClose => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩
  | remoteCloseExternal => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩
  | remoteReopen => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩
  | evidenceChange => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩
  | newWorkVersion => exact ⟨List.prefix_refl _, List.prefix_append _ _, Nat.le_refl _⟩
  | serviceRestart => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩
  | casConflict => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩

theorem path_preserves_consents_and_rev {checkVer checkFresh : Bool} {cap : Option Nat} {p : Params} {author : Nat} {body : String}
    {s t : Sys} (h : Path (StepM checkVer checkFresh cap p author body) s t) :
    (s.decisions.map IssueDecisionProgress.Entry.consent <+:
      t.decisions.map IssueDecisionProgress.Entry.consent) ∧
    (s.priorRecords <+: t.priorRecords) ∧
    s.rev ≤ t.rev := by
  induction h with
  | nil => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩
  | cons e _ ih =>
    obtain ⟨hp1, hpr1, hr1⟩ := step_preserves_consents_and_rev e
    obtain ⟨hp2, hpr2, hr2⟩ := ih
    exact ⟨hp1.trans hp2, hpr1.trans hpr2, Nat.le_trans hr1 hr2⟩

/-- Every provider close call is backed by a saved explicit `yes` consent with
a non-empty user reference. -/
theorem close_requires_saved_consent {p : Params} {author : Nat} {body : String} {s : Sys}
    (h : Path (Step p author body) init s) (hpos : 0 < s.providerCloses) :
    ∃ e ∈ s.decisions, e.consent.yes = true ∧ e.consent.reference.trimAscii.isEmpty = false := by
  suffices ∀ {a b : Sys}, Path (Step p author body) a b →
      (a.providerCloses = 0 → 0 < b.providerCloses →
        ∃ e ∈ b.decisions, e.consent.yes = true ∧ e.consent.reference.trimAscii.isEmpty = false) by
    exact this h rfl hpos
  intro a b hab
  induction hab with
  | nil => intro h0 hlt; omega
  | @cons s1 s2 s3 e rest ih =>
    intro h0 hlt
    have lift : ∀ {ds : List IssueDecisionProgress.Entry}
        (_ : ds.map IssueDecisionProgress.Entry.consent <+: s3.decisions.map IssueDecisionProgress.Entry.consent),
        (∃ d ∈ ds, d.consent.yes = true ∧ d.consent.reference.trimAscii.isEmpty = false) →
        ∃ d ∈ s3.decisions, d.consent.yes = true ∧ d.consent.reference.trimAscii.isEmpty = false := by
      rintro ds hpref ⟨d, hd, hy, hr⟩
      have hmem : d.consent ∈ s3.decisions.map IssueDecisionProgress.Entry.consent :=
        List.IsPrefix.subset hpref (List.mem_map_of_mem hd)
      obtain ⟨d', hd', hceq⟩ := List.mem_map.mp hmem
      exact ⟨d', hd', hceq ▸ hy, hceq ▸ hr⟩
    cases e with
    | @decideYesClose _ _ _ _ _ dsDone hyes _ _ _ _ _ _ _ hauth hdec _ hdone _ =>
      apply lift (path_preserves_consents_and_rev rest).1
      obtain ⟨ent, rfl, hce⟩ := saveDecision_appends_consent hdec
      have href := authorize_requires_reference hauth
      have hmem : ent.consent ∈ dsDone.map IssueDecisionProgress.Entry.consent := by
        rw [updateLastDecision_consents p _ hdone]
        simp
      obtain ⟨d', hd', hceq⟩ := List.mem_map.mp hmem
      exact ⟨d', hd', by rw [hceq, hce, hyes], by rw [hceq, hce]; exact href⟩
    | @decideYesReject _ _ _ _ _ _ dsRej hyes _ _ _ _ _ _ _ hauth hdec _ hrej _ _ =>
      apply lift (path_preserves_consents_and_rev rest).1
      obtain ⟨ent, rfl, hce⟩ := saveDecision_appends_consent hdec
      have href := authorize_requires_reference hauth
      have hmem : ent.consent ∈ dsRej.map IssueDecisionProgress.Entry.consent := by
        rw [updateLastDecision_consents p _ hrej]
        simp
      obtain ⟨d', hd', hceq⟩ := List.mem_map.mp hmem
      exact ⟨d', hd', by rw [hceq, hce, hyes], by rw [hceq, hce]; exact href⟩
    | decideYesCutAcceptedInvisible hyes _ _ _ _ _ _ _ hauth hdec _ =>
      apply lift (path_preserves_consents_and_rev rest).1
      obtain ⟨ent, rfl, hce⟩ := saveDecision_appends_consent hdec
      have href := authorize_requires_reference hauth
      exact ⟨ent, by simp, by rw [hce, hyes], by rw [hce]; exact href⟩
    | inspect => exact ih h0 hlt
    | applyPublish => exact ih h0 hlt
    | applyEquivalent => exact ih h0 hlt
    | reassess => exact ih h0 hlt
    | providerExternalComment => exact ih h0 hlt
    | applyReject => exact ih h0 hlt
    | applyCutBeforePost => exact ih h0 hlt
    | applyCutAcceptedInvisible => exact ih h0 hlt
    | providerRevealPost => exact ih h0 hlt
    | decideNo => exact ih h0 hlt
    | decideYesCutBeforeClose => exact ih h0 hlt
    | providerRevealClose => exact ih h0 hlt
    | remoteCloseExternal => exact ih h0 hlt
    | remoteReopen => exact ih h0 hlt
    | evidenceChange => exact ih h0 hlt
    | newWorkVersion => exact ih h0 hlt
    | serviceRestart => exact ih h0 hlt
    | casConflict => exact ih h0 hlt

end KanderFormal.Proofs.IssueProviderModel
