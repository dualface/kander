import KanderFormal.Proofs.IssueResultSave
import KanderFormal.Proofs.IssueWorkAdmission
import KanderFormal.Proofs.IssueDecisionProgress

namespace KanderFormal.Proofs.IssueProviderModel

open KanderFormal

inductive Outcome
  | publishedOnly
  | equivalentOnly
  | declined
  | authorizedClose
  | remoteAlreadyClosed
  deriving DecidableEq, Repr

inductive PostEffect
  | beforePost
  | acceptedInvisible (commentId : Nat)
  | visible (commentId : Nat)
  deriving DecidableEq, Repr

inductive CloseEffect
  | beforeClose
  | acceptedInvisible
  | visible
  deriving DecidableEq, Repr

structure UserGrant where
  stateVer : Nat
  yes : Bool
  reconsider : Bool
  reference : String
  deriving DecidableEq, Repr

structure WorkSetMember where
  taskID : Nat
  specDigest : Nat
  report : Option String
  deriving DecidableEq, Repr

structure WorkSetIdentity where
  anchor : WorkSetMember
  siblings : List WorkSetMember
  deriving DecidableEq, Repr

structure PersistedStore where
  rev : Nat
  workSet : Option WorkSetIdentity
  priorRecords : List IssueResult.Rq
  record : IssueResult.Rq
  decisions : List IssueDecisionProgress.Entry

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

structure Observable where
  rev : Nat
  priorRecords : List IssueResult.Rq
  record : IssueResult.Rq
  decisions : List IssueDecisionProgress.Entry
  visibleComments : List IssueProviderObservation.Comment
  visibleClosed : Bool
  visibleStateVer : Nat
  workVer : Nat

def versionTag (v : Nat) : String := String.ofList (List.replicate v 'a')

theorem versionTag_inj {v1 v2 : Nat} (h : versionTag v1 = versionTag v2) : v1 = v2 := by
  have hl : (List.replicate v1 'a').length = (List.replicate v2 'a').length := by
    simpa [versionTag] using congrArg (fun s : String => s.toList.length) h
  simpa using hl

def visibleListing (author : Nat) (body : String) (s : Sys) : List IssueProviderObservation.Comment :=
  s.existingComments ++ match s.postPending with | some (.visible cid) => [⟨cid, author, body⟩] | _ => []

def visibleRemoteClosed (s : Sys) : Bool :=
  match s.closePending with | some .acceptedInvisible => false | _ => s.remoteClosed

def currentObs (s : Sys) : IssueDecisionProgress.Observation :=
  ⟨versionTag s.workVer ++ ":" ++ versionTag s.stateVer ++ ":" ++ (if visibleRemoteClosed s then "c" else "o"),
    versionTag s.stateVer, visibleRemoteClosed s⟩

def observe (author : Nat) (body : String) (s : Sys) : Observable :=
  ⟨s.rev, s.priorRecords, s.record, s.decisions, visibleListing author body s, visibleRemoteClosed s, s.stateVer, s.workVer⟩

def durableReadBack (p : Params) (s : Sys) : Option PersistedStore :=
  match s.persisted with
  | none => none
  | some store =>
      match step IssueResultSave.M p (IssueResultSave.enc ⟨store.rev⟩) ⟨"read", [boolV true]⟩ with
      | some _ => some store
      | none => none

def initForWork (w : Nat) (ws : Option WorkSetIdentity := none) : Sys :=
  ⟨0, ws, [], IssueProviderObservation.freshRecord, [], none, [], false, 1, w, none, none, 0, 0, 0, 0⟩

def init : Sys := initForWork 1

def hasDecisionOn (v : Nat) (status : Nat) (ds : List IssueDecisionProgress.Entry) : Prop :=
  ∃ e ∈ ds, e.consent.version = versionTag v ∧ e.status.val = status

def hasUncertainCloseOn (v : Nat) (ds : List IssueDecisionProgress.Entry) : Prop :=
  hasDecisionOn v 2 ds

def decisionOpenOn (v : Nat) (ds : List IssueDecisionProgress.Entry) : Prop :=
  ∀ e ∈ ds, e.consent.version = versionTag v → e.status.val = 1 ∨ e.status.val = 6

def satisfies (goal : Outcome) (s : Sys) : Prop :=
  0 < s.rev ∧
  match goal with
  | .publishedOnly => s.record.st = 2 ∧ s.record.cpos = true ∧ s.record.unc = 0
  | .equivalentOnly => s.record.st = 3 ∧ s.record.cpos = true ∧ s.record.unc = 0
  | .declined =>
      (s.record.st = 2 ∨ s.record.st = 3) ∧ s.record.unc = 0 ∧
      visibleRemoteClosed s = false ∧ ¬ hasUncertainCloseOn s.stateVer s.decisions ∧
      hasDecisionOn s.stateVer 1 s.decisions
  | .authorizedClose =>
      (s.record.st = 2 ∨ s.record.st = 3) ∧ s.record.unc = 0 ∧
      s.remoteClosed = true ∧ visibleRemoteClosed s = true ∧
      (hasDecisionOn s.stateVer 3 s.decisions ∨ hasDecisionOn s.stateVer 4 s.decisions)
  | .remoteAlreadyClosed =>
      (s.record.st = 2 ∨ s.record.st = 3) ∧ s.record.unc = 0 ∧
      s.remoteClosed = true ∧ visibleRemoteClosed s = true

def saveRev (p : Params) (rev : Nat) : Prop :=
  step IssueResultSave.M p (IssueResultSave.enc ⟨rev⟩)
    ⟨"save", [boolV true, natV rev, boolV true, boolV true, boolV true]⟩ =
    some (IssueResultSave.enc ⟨rev + 1⟩)

def updateLastDecision (p : Params) (ev : Event) :
    List IssueDecisionProgress.Entry → Option (List IssueDecisionProgress.Entry)
  | [] => none
  | [e] =>
      match step IssueResultDecision.M p (IssueResultDecision.enc ⟨e.status.val, 0, 0⟩) ev with
      | some st =>
          match lookup "ds" st with
          | some (.scalar (.enum ds)) => if h : ds < 8 then some [{ e with status := ⟨ds, h⟩ }] else none
          | _ => none
      | none => none
  | e :: rest => (updateLastDecision p ev rest).map (e :: ·)

abbrev consentRefKey := IssueDecisionProgress.consentRefKey

def reusedPriorYes (v : Nat) (ref : String) (ds : List IssueDecisionProgress.Entry) : Bool :=
  let key := consentRefKey ref
  if key.isEmpty then false
  else ds.any (fun e => decide (e.consent.yes = true ∧ e.consent.version ≠ versionTag v ∧ consentRefKey e.consent.reference = key))

def commitStore (rev : Nat) (ws : Option WorkSetIdentity) (priors : List IssueResult.Rq)
    (rec : IssueResult.Rq) (ds : List IssueDecisionProgress.Entry) : Option PersistedStore :=
  some ⟨rev, ws, priors, rec, ds⟩

inductive StepM (checkConsentVer checkFreshConsent : Bool) (maxGrantVer : Option Nat) (p : Params) (author : Nat) (body : String) : Sys → Sys → Prop
  | inspect {s : Sys} {r1 r2 : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc r1))
      (hrec : if r1.st = 1 then IssueProviderObservation.inspect p (IssueResult.enc r1) author body id (visibleListing author body s) = some (IssueResult.enc r2) else r2 = r1)
      (hsave : saveRev p s.rev) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 1, record := r2,
          decisions := s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s)),
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords r2 (s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))),
          postPending := if r2.st = 2 then none else s.postPending,
          closePending :=
            if visibleRemoteClosed s = true ∨
               !(s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))).any
                  (fun e => decide (e.consent.version = versionTag s.stateVer ∧ e.status.val = 2))
            then none else s.closePending }
  | applyPublish {s : Sys} {rRead rInt rPub : IssueResult.Rq} {cid : Nat}
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hint : step IssueResult.M p (IssueResult.enc rRead) ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ = some (IssueResult.enc rInt))
      (hsave1 : saveRev p s.rev) (hcid : 0 < cid)
      (hmatch : IssueProviderObservation.commentMatches author body ⟨cid, author, body⟩ = true)
      (hpub : step IssueResult.M p (IssueResult.enc rInt) ⟨"publish", [boolV true, natV cid]⟩ = some (IssueResult.enc rPub))
      (hsave2 : saveRev p (s.rev + 1)) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 2, record := rPub, persisted := commitStore (s.rev + 2) s.workSet s.priorRecords rPub s.decisions,
          postPending := none, providerPosts := s.providerPosts + 1 }
  | applyEquivalent {s : Sys} {rRead rEq : IssueResult.Rq} {cid : Nat}
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hvis : ∃ c ∈ visibleListing author body s, c.id = cid ∧ 0 < cid)
      (heq : step IssueResult.M p (IssueResult.enc rRead) ⟨"equivalent", [boolV true, boolV true, boolV true, natV 1, natV cid, natV 1, boolV true]⟩ = some (IssueResult.enc rEq))
      (hsave : saveRev p s.rev) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with rev := s.rev + 1, record := rEq, persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rEq s.decisions, postPending := none }
  | reassess {s : Sys} {rRead rRe : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hre : step IssueResult.M p (IssueResult.enc rRead) ⟨"reassess", []⟩ = some (IssueResult.enc rRe))
      (hsave : saveRev p s.rev) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with rev := s.rev + 1, record := rRe, persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rRe s.decisions }
  | providerExternalComment {s : Sys} {c : IssueProviderObservation.Comment}
      (hcid : 0 < c.id) (hbound : c.id ≤ p "maxId") (hnonce : c.body ≠ body) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with existingComments := s.existingComments ++ [c] }
  | applyReject {s : Sys} {rRead rInt rRej : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hint : step IssueResult.M p (IssueResult.enc rRead) ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ = some (IssueResult.enc rInt))
      (hsave1 : saveRev p s.rev)
      (hrej : step IssueResult.M p (IssueResult.enc rInt) ⟨"reject", [natV 1]⟩ = some (IssueResult.enc rRej))
      (hsave2 : saveRev p (s.rev + 1)) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 2, record := rRej, persisted := commitStore (s.rev + 2) s.workSet s.priorRecords rRej s.decisions,
          postPending := none, providerPosts := s.providerPosts + 1 }
  | applyCutBeforePost {s : Sys} {rRead rInt : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hint : step IssueResult.M p (IssueResult.enc rRead) ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ = some (IssueResult.enc rInt))
      (hsave : saveRev p s.rev) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with rev := s.rev + 1, record := rInt, persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rInt s.decisions, postPending := some .beforePost }
  | applyCutAcceptedInvisible {s : Sys} {rRead rInt : IssueResult.Rq} {cid : Nat}
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hint : step IssueResult.M p (IssueResult.enc rRead) ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ = some (IssueResult.enc rInt))
      (hsave : saveRev p s.rev) (hcid : 0 < cid) (hbound : cid ≤ p "maxId") :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 1, record := rInt, persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rInt s.decisions,
          postPending := some (.acceptedInvisible cid), providerPosts := s.providerPosts + 1 }
  | providerRevealPost {s : Sys} {cid : Nat} (hp : s.postPending = some (.acceptedInvisible cid)) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s { s with postPending := some (.visible cid) }
  | decideNo {s : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {g : UserGrant} {ds' : List IssueDecisionProgress.Entry}
      (hno : q.yes = false) (hgYes : g.yes = false) (hgRef : g.reference = q.reference)
      (hgRec : g.reconsider = q.reconsider) (hgVer : checkConsentVer = true → g.stateVer = s.stateVer)
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 = some (IssueResult.enc rDec, IssueResultDecision.enc ⟨1, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 = some (ds', false))
      (hsave : saveRev p s.rev) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with rev := s.rev + 1, record := rDec, decisions := ds', persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rDec ds' }
  | decideYesClose {s : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {g : UserGrant} {dsMid dsDone : List IssueDecisionProgress.Entry}
      (hyes : q.yes = true) (hgYes : g.yes = true) (hgRef : g.reference = q.reference)
      (hgRec : g.reconsider = q.reconsider) (hgVer : checkConsentVer = true → g.stateVer = s.stateVer)
      (hgFresh : checkFreshConsent = true → IssueAssessment.accepts "freshConsent" [true, reusedPriorYes s.stateVer q.reference s.decisions] = true)
      (hgCap : ∀ v, maxGrantVer = some v → g.stateVer < v)
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 = some (IssueResult.enc rDec, IssueResultDecision.enc ⟨2, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 = some (dsMid, true))
      (hsave1 : saveRev p s.rev) (hdone : updateLastDecision p ⟨"closeDone", []⟩ dsMid = some dsDone)
      (hsave2 : saveRev p (s.rev + 1)) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 2, record := rDec, decisions := dsDone,
          persisted := commitStore (s.rev + 2) s.workSet s.priorRecords rDec dsDone,
          remoteClosed := true, closePending := none, providerCloses := s.providerCloses + 1 }
  | decideYesReject {s : Sys} {rRead rDec rFail : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {g : UserGrant} {dsMid dsRej : List IssueDecisionProgress.Entry}
      (hyes : q.yes = true) (hgYes : g.yes = true) (hgRef : g.reference = q.reference)
      (hgRec : g.reconsider = q.reconsider) (hgVer : checkConsentVer = true → g.stateVer = s.stateVer)
      (hgFresh : checkFreshConsent = true → IssueAssessment.accepts "freshConsent" [true, reusedPriorYes s.stateVer q.reference s.decisions] = true)
      (hgCap : ∀ v, maxGrantVer = some v → g.stateVer < v)
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 = some (IssueResult.enc rDec, IssueResultDecision.enc ⟨2, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 = some (dsMid, true))
      (hsave1 : saveRev p s.rev) (hrej : updateLastDecision p ⟨"closeRejected", []⟩ dsMid = some dsRej)
      (hfail : step IssueResult.M p (IssueResult.enc rDec) ⟨"failClose", [natV 1]⟩ = some (IssueResult.enc rFail))
      (hsave2 : saveRev p (s.rev + 1)) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 2, record := rFail, decisions := dsRej,
          persisted := commitStore (s.rev + 2) s.workSet s.priorRecords rFail dsRej, providerCloses := s.providerCloses + 1 }
  | decideYesCutBeforeClose {s : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {g : UserGrant} {dsMid : List IssueDecisionProgress.Entry}
      (hyes : q.yes = true) (hgYes : g.yes = true) (hgRef : g.reference = q.reference)
      (hgRec : g.reconsider = q.reconsider) (hgVer : checkConsentVer = true → g.stateVer = s.stateVer)
      (hgFresh : checkFreshConsent = true → IssueAssessment.accepts "freshConsent" [true, reusedPriorYes s.stateVer q.reference s.decisions] = true)
      (hgCap : ∀ v, maxGrantVer = some v → g.stateVer < v)
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 = some (IssueResult.enc rDec, IssueResultDecision.enc ⟨2, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 = some (dsMid, true))
      (hsave : saveRev p s.rev) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 1, record := rDec, decisions := dsMid,
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rDec dsMid, closePending := some .beforeClose }
  | decideYesCutAcceptedInvisible {s : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {g : UserGrant} {dsMid : List IssueDecisionProgress.Entry}
      (hyes : q.yes = true) (hgYes : g.yes = true) (hgRef : g.reference = q.reference)
      (hgRec : g.reconsider = q.reconsider) (hgVer : checkConsentVer = true → g.stateVer = s.stateVer)
      (hgFresh : checkFreshConsent = true → IssueAssessment.accepts "freshConsent" [true, reusedPriorYes s.stateVer q.reference s.decisions] = true)
      (hgCap : ∀ v, maxGrantVer = some v → g.stateVer < v)
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 = some (IssueResult.enc rDec, IssueResultDecision.enc ⟨2, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 = some (dsMid, true))
      (hsave : saveRev p s.rev) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          rev := s.rev + 1, record := rDec, decisions := dsMid,
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rDec dsMid,
          remoteClosed := true, closePending := some .acceptedInvisible, providerCloses := s.providerCloses + 1 }
  | providerRevealClose {s : Sys} (hc : s.closePending = some .acceptedInvisible) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s { s with closePending := some .visible }
  | remoteCloseExternal {s : Sys} (hopen : s.remoteClosed = false) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with remoteClosed := true, stateVer := s.stateVer + 1, closePending := none }
  | remoteReopen {s : Sys} (hclosed : s.remoteClosed = true) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with remoteClosed := false, stateVer := s.stateVer + 1, closePending := none }
  | evidenceChange {s : Sys} (hbound : s.workVer + 1 ≤ p "maxId") :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s { s with workVer := s.workVer + 1 }
  | newWorkVersion {s : Sys} (hpub : s.record.st = 2 ∨ s.record.st = 3) (hunc0 : s.record.unc = 0)
      (hbound : s.workVer + 1 ≤ p "maxId") :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s
        { s with
          priorRecords := s.priorRecords ++ [s.record], record := IssueProviderObservation.freshRecord,
          postPending := none, workVer := s.workVer + 1 }
  | serviceRestart {s : Sys}
      (hread : step IssueResultSave.M p (IssueResultSave.enc ⟨s.rev⟩) ⟨"read", [boolV (decide (0 < s.rev))]⟩ ≠ none) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s { s with restarts := s.restarts + 1 }
  | casConflict {s : Sys} {expected : Nat} {workOk : Bool}
      (href : step IssueResultSave.M p (IssueResultSave.enc ⟨s.rev⟩)
        ⟨"save", [boolV workOk, natV expected, boolV true, boolV true, boolV true]⟩ = none) :
      StepM checkConsentVer checkFreshConsent maxGrantVer p author body s { s with casConflicts := s.casConflicts + 1 }

abbrev Step (p : Params) (author : Nat) (body : String) : Sys → Sys → Prop :=
  StepM true true none p author body

inductive ClientStep (p : Params) (author : Nat) (body : String) (grant : Option UserGrant) : Sys → Sys → Prop
  | inspect {s s' : Sys} {r1 r2 : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc r1))
      (hrec : if r1.st = 1 then IssueProviderObservation.inspect p (IssueResult.enc r1) author body id (visibleListing author body s) = some (IssueResult.enc r2) else r2 = r1)
      (hsave : saveRev p s.rev)
      (heq : s' = { s with
          rev := s.rev + 1, record := r2,
          decisions := s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s)),
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords r2 (s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))),
          postPending := if r2.st = 2 then none else s.postPending,
          closePending :=
            if visibleRemoteClosed s = true ∨
               !(s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))).any
                  (fun e => decide (e.consent.version = versionTag s.stateVer ∧ e.status.val = 2))
            then none else s.closePending }) :
      ClientStep p author body grant s s'
  | applyPublish {s s' : Sys} {rRead rInt rPub : IssueResult.Rq} {cid : Nat}
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hint : step IssueResult.M p (IssueResult.enc rRead) ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ = some (IssueResult.enc rInt))
      (hsave1 : saveRev p s.rev) (hcid : 0 < cid)
      (hmatch : IssueProviderObservation.commentMatches author body ⟨cid, author, body⟩ = true)
      (hpub : step IssueResult.M p (IssueResult.enc rInt) ⟨"publish", [boolV true, natV cid]⟩ = some (IssueResult.enc rPub))
      (hsave2 : saveRev p (s.rev + 1))
      (heq : s' = { s with
          rev := s.rev + 2, record := rPub,
          persisted := commitStore (s.rev + 2) s.workSet s.priorRecords rPub s.decisions,
          postPending := none, providerPosts := s.providerPosts + 1 }) :
      ClientStep p author body grant s s'
  | applyEquivalent {s s' : Sys} {rRead rEq : IssueResult.Rq} {cid : Nat}
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hvis : ∃ c ∈ visibleListing author body s, c.id = cid ∧ 0 < cid)
      (heqStep : step IssueResult.M p (IssueResult.enc rRead) ⟨"equivalent", [boolV true, boolV true, boolV true, natV 1, natV cid, natV 1, boolV true]⟩ = some (IssueResult.enc rEq))
      (hsave : saveRev p s.rev)
      (heq : s' = { s with
          rev := s.rev + 1, record := rEq,
          persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rEq s.decisions, postPending := none }) :
      ClientStep p author body grant s s'
  | reassess {s s' : Sys} {rRead rRe : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hre : step IssueResult.M p (IssueResult.enc rRead) ⟨"reassess", []⟩ = some (IssueResult.enc rRe))
      (hsave : saveRev p s.rev)
      (heq : s' = { s with rev := s.rev + 1, record := rRe, persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rRe s.decisions }) :
      ClientStep p author body grant s s'
  | providerRevealPost {s : Sys} {cid : Nat} (hp : s.postPending = some (.acceptedInvisible cid)) :
      ClientStep p author body grant s { s with postPending := some (.visible cid) }
  | providerRevealClose {s : Sys} (hc : s.closePending = some .acceptedInvisible) :
      ClientStep p author body grant s { s with closePending := some .visible }
  | decideNo {s s' : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {g : UserGrant} {ds' : List IssueDecisionProgress.Entry}
      (hgrant : grant = some g) (hno : q.yes = false) (hgYes : g.yes = false)
      (hgRef : g.reference = q.reference) (hgRec : g.reconsider = q.reconsider) (hgVer : g.stateVer = s.stateVer)
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 = some (IssueResult.enc rDec, IssueResultDecision.enc ⟨1, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 = some (ds', false))
      (hsave : saveRev p s.rev)
      (heq : s' = { s with rev := s.rev + 1, record := rDec, decisions := ds', persisted := commitStore (s.rev + 1) s.workSet s.priorRecords rDec ds' }) :
      ClientStep p author body grant s s'
  | decideYesClose {s s' : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {g : UserGrant} {dsMid dsDone : List IssueDecisionProgress.Entry}
      (hgrant : grant = some g) (hyes : q.yes = true) (hgYes : g.yes = true)
      (hgRef : g.reference = q.reference) (hgRec : g.reconsider = q.reconsider) (hgVer : g.stateVer = s.stateVer)
      (hgFresh : IssueAssessment.accepts "freshConsent" [true, reusedPriorYes s.stateVer q.reference s.decisions] = true)
      (hread : step IssueResult.M p (IssueResult.enc s.record) ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 = some (IssueResult.enc rDec, IssueResultDecision.enc ⟨2, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 = some (dsMid, true))
      (hsave1 : saveRev p s.rev) (hdone : updateLastDecision p ⟨"closeDone", []⟩ dsMid = some dsDone)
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
  | applyPublish hread hint hsave1 hcid hmatch hpub hsave2 heq => subst heq; exact StepM.applyPublish hread hint hsave1 hcid hmatch hpub hsave2
  | applyEquivalent hread hvis heqStep hsave heq => subst heq; exact StepM.applyEquivalent hread hvis heqStep hsave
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
  | providerRevealPost | providerRevealClose => exact ⟨rfl, rfl, rfl, rfl⟩
  | inspect _ _ _ heq | applyPublish _ _ _ _ _ _ _ heq | applyEquivalent _ _ _ _ heq
  | reassess _ _ _ heq | decideNo _ _ _ _ _ _ _ _ _ _ heq | decideYesClose _ _ _ _ _ _ _ _ _ _ _ _ _ heq =>
    subst heq; exact ⟨rfl, rfl, rfl, rfl⟩

inductive Path (r : Sys → Sys → Prop) : Sys → Sys → Prop
  | nil (s : Sys) : Path r s s
  | cons {s1 s2 s3 : Sys} : r s1 s2 → Path r s2 s3 → Path r s1 s3

theorem Path.append {r : Sys → Sys → Prop} {a b c : Sys} (p1 : Path r a b) (p2 : Path r b c) :
    Path r a c := by
  induction p1 with | nil => exact p2 | cons e _ ih => exact .cons e (ih p2)

theorem Path.single {r : Sys → Sys → Prop} {a b : Sys} (e : r a b) : Path r a b := .cons e (.nil b)

theorem Path.map {r1 r2 : Sys → Sys → Prop} (f : ∀ {a b}, r1 a b → r2 a b)
    {a b : Sys} (h : Path r1 a b) : Path r2 a b := by
  induction h with | nil s => exact .nil s | cons e _ ih => exact .cons (f e) ih

theorem clientPath_preserves_versions {p : Params} {author : Nat} {body : String}
    {grant : Option UserGrant} {s t : Sys} (h : Path (ClientStep p author body grant) s t) :
    t.workVer = s.workVer ∧ t.stateVer = s.stateVer ∧ t.existingComments = s.existingComments ∧ t.workSet = s.workSet := by
  induction h with
  | nil => exact ⟨rfl, rfl, rfl, rfl⟩
  | cons e _ ih =>
    obtain ⟨h1, h2, h3, h4⟩ := e.preserves_versions
    exact ⟨ih.1.trans h1, ih.2.1.trans h2, ih.2.2.1.trans h3, ih.2.2.2.trans h4⟩

theorem saveRev_of_le {p : Params} {rev : Nat} (h : rev + 1 ≤ p "maxRev") : saveRev p rev := by
  unfold saveRev; rw [IssueResultSave.step_save]; simp [show rev ≤ p "maxRev" by omega, h]

theorem read_ok {p : Params} {r : IssueResult.Rq} {w : Nat} (hw1 : 1 ≤ w) (hw2 : w ≤ p "maxId") :
    step IssueResult.M p (IssueResult.enc r) ⟨"read", [boolV true, boolV true, natV w]⟩ =
      some (IssueResult.enc { r with iid := true, cw := w }) := by
  rw [IssueResult.step_read]; simp [hw2, show w ≠ 0 by omega]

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
          rcases v with ⟨_ | _ | dsv⟩ | _ | _ | _ <;> simp only [hlu] at h <;> try cases h
          split at h
          · injection h with hEq; subst hEq; rfl
          · cases h
    | cons e2 rest2 =>
      simp only [updateLastDecision] at h
      cases hu : updateLastDecision p ev (e2 :: rest2) with
      | none => simp [hu] at h
      | some _ => simp [hu] at h; subst h; simpa using ih hu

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
      simp only [updateLastDecision] at h1; rw [h1]; rfl
    | cons b rest2 =>
      change (updateLastDecision p ev ((b :: rest2) ++ [e])).map (a :: ·) = some (a :: ((b :: rest2) ++ [e']))
      rw [ih]; rfl

theorem saveDecision_appends_consent {p : Params} {x : IssueResult.Rq} {dg : Bool}
    {o : IssueDecisionProgress.Observation} {ds ds' : List IssueDecisionProgress.Entry}
    {q : IssueDecisionProgress.Request} {id : Nat} {eff : Bool}
    (h : IssueDecisionProgress.saveDecision p x dg o ds q id = some (ds', eff)) :
    ∃ e, ds' = ds ++ [e] ∧ e.consent = ⟨o.version, q.yes, q.reference⟩ := by
  unfold IssueDecisionProgress.saveDecision at h
  cases ha : IssueDecisionProgress.authorize p x dg o ds q id with
  | none => simp [ha] at h
  | some pair =>
    obtain ⟨_, app⟩ := pair; simp only [ha] at h
    cases hl : lookup "ds" app with
    | none => simp [hl] at h
    | some v =>
      rcases v with ⟨_ | _ | st⟩ | _ | _ | _ <;> simp only [hl, bind, Option.bind, pure] at h <;> try cases h
      split at h
      · injection h with hEq; injection hEq with hDs _; subst hDs
        exact ⟨⟨⟨o.version, q.yes, q.reference⟩, ⟨_, ‹_›⟩⟩, rfl, rfl⟩
      · cases h

theorem authorize_requires_reference {p : Params} {x : IssueResult.Rq} {dg : Bool}
    {o : IssueDecisionProgress.Observation} {ds : List IssueDecisionProgress.Entry}
    {q : IssueDecisionProgress.Request} {id : Nat} {u a : State}
    (h : IssueDecisionProgress.authorize p x dg o ds q id = some (u, a)) :
    (consentRefKey q.reference).isEmpty = false := by
  unfold IssueDecisionProgress.authorize at h
  cases hemp : (consentRefKey q.reference).isEmpty with
  | false => rfl
  | true =>
    have hfields : IssueAssessment.accepts "decisionFields" [q.yes, !q.yes, !(consentRefKey q.reference).isEmpty] = false := by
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
      rw [(IssueResult.decide_refused p x dg o.closed
        (IssueResultDecision.scanAcc q.reconsider (!q.yes) 0 (IssueDecisionProgress.current o ds)) false).2.2.2.2.2 rfl] at h
      simp at h

theorem durableReadBack_of_persisted (p : Params) (s : Sys) (store : PersistedStore)
    (hp : s.persisted = some store) (hpos : 0 < store.rev) :
    durableReadBack p s = some store := by
  unfold durableReadBack; simp only [hp]; rw [IssueResultSave.step_read]; simp [Nat.ne_of_gt hpos]

theorem durableReadBack_none_of_none (p : Params) (s : Sys) (hp : s.persisted = none) :
    durableReadBack p s = none := by unfold durableReadBack; rw [hp]

theorem step_preserves_consents_and_rev {checkVer checkFresh : Bool} {cap : Option Nat} {p : Params} {author : Nat} {body : String}
    {s t : Sys} (h : StepM checkVer checkFresh cap p author body s t) :
    (s.decisions.map IssueDecisionProgress.Entry.consent <+:
      t.decisions.map IssueDecisionProgress.Entry.consent) ∧
    (s.priorRecords <+: t.priorRecords) ∧
    s.rev ≤ t.rev := by
  cases h with
  | inspect =>
    have heq : (s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))).map IssueDecisionProgress.Entry.consent =
        s.decisions.map IssueDecisionProgress.Entry.consent := by
      rw [List.map_map]; exact List.map_congr_left (fun _ _ => rfl)
    exact ⟨heq ▸ List.prefix_refl _, List.prefix_refl _, Nat.le_succ _⟩
  | applyPublish | applyReject => exact ⟨List.prefix_refl _, List.prefix_refl _, by dsimp; omega⟩
  | applyEquivalent | reassess | applyCutBeforePost | applyCutAcceptedInvisible =>
    exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_succ _⟩
  | providerExternalComment | providerRevealPost | providerRevealClose | remoteCloseExternal
  | remoteReopen | evidenceChange | serviceRestart | casConflict =>
    exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩
  | newWorkVersion => exact ⟨List.prefix_refl _, List.prefix_append _ _, Nat.le_refl _⟩
  | decideNo _ _ _ _ _ _ _ hdec _ | decideYesCutBeforeClose _ _ _ _ _ _ _ _ _ hdec _
  | decideYesCutAcceptedInvisible _ _ _ _ _ _ _ _ _ hdec _ =>
    obtain ⟨_, rfl, _⟩ := saveDecision_appends_consent hdec
    exact ⟨by simp [List.map_append], List.prefix_refl _, Nat.le_succ _⟩
  | decideYesClose _ _ _ _ _ _ _ _ _ hdec _ hdone _ =>
    obtain ⟨_, rfl, _⟩ := saveDecision_appends_consent hdec
    rw [updateLastDecision_consents p _ hdone]
    exact ⟨by simp [List.map_append], List.prefix_refl _, by dsimp; omega⟩
  | decideYesReject _ _ _ _ _ _ _ _ _ hdec _ hrej _ _ =>
    obtain ⟨_, rfl, _⟩ := saveDecision_appends_consent hdec
    rw [updateLastDecision_consents p _ hrej]
    exact ⟨by simp [List.map_append], List.prefix_refl _, by dsimp; omega⟩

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
    exact ⟨hp1.trans ih.1, hpr1.trans ih.2.1, Nat.le_trans hr1 ih.2.2⟩

theorem close_requires_saved_consent {p : Params} {author : Nat} {body : String} {s : Sys}
    (h : Path (Step p author body) init s) (hpos : 0 < s.providerCloses) :
    ∃ e ∈ s.decisions, e.consent.yes = true ∧ (consentRefKey e.consent.reference).isEmpty = false := by
  suffices ∀ {a b : Sys}, Path (Step p author body) a b →
      (a.providerCloses = 0 → 0 < b.providerCloses →
        ∃ e ∈ b.decisions, e.consent.yes = true ∧ (consentRefKey e.consent.reference).isEmpty = false) by
    exact this h rfl hpos
  intro a b hab
  induction hab with
  | nil => intro h0 hlt; omega
  | @cons _ _ s3 e rest ih =>
    intro h0 hlt
    have lift : ∀ {ds : List IssueDecisionProgress.Entry}
        (_ : ds.map IssueDecisionProgress.Entry.consent <+: s3.decisions.map IssueDecisionProgress.Entry.consent),
        (∃ d ∈ ds, d.consent.yes = true ∧ (consentRefKey d.consent.reference).isEmpty = false) →
        ∃ d ∈ s3.decisions, d.consent.yes = true ∧ (consentRefKey d.consent.reference).isEmpty = false := by
      rintro ds hpref ⟨d, hd, hy, hr⟩
      obtain ⟨d', hd', hceq⟩ := List.mem_map.mp (List.IsPrefix.subset hpref (List.mem_map_of_mem hd))
      exact ⟨d', hd', hceq ▸ hy, hceq ▸ hr⟩
    cases e with
    | @decideYesClose _ _ _ _ _ dsDone hyes _ _ _ _ _ _ _ hauth hdec _ hdone _ =>
      apply lift (path_preserves_consents_and_rev rest).1
      obtain ⟨ent, rfl, hce⟩ := saveDecision_appends_consent hdec
      obtain ⟨d', hd', hceq⟩ := List.mem_map.mp (by rw [updateLastDecision_consents p _ hdone]; simp : ent.consent ∈ dsDone.map IssueDecisionProgress.Entry.consent)
      exact ⟨d', hd', by rw [hceq, hce, hyes], by rw [hceq, hce]; exact authorize_requires_reference hauth⟩
    | @decideYesReject _ _ _ _ _ _ dsRej hyes _ _ _ _ _ _ _ hauth hdec _ hrej _ _ =>
      apply lift (path_preserves_consents_and_rev rest).1
      obtain ⟨ent, rfl, hce⟩ := saveDecision_appends_consent hdec
      obtain ⟨d', hd', hceq⟩ := List.mem_map.mp (by rw [updateLastDecision_consents p _ hrej]; simp : ent.consent ∈ dsRej.map IssueDecisionProgress.Entry.consent)
      exact ⟨d', hd', by rw [hceq, hce, hyes], by rw [hceq, hce]; exact authorize_requires_reference hauth⟩
    | decideYesCutAcceptedInvisible hyes _ _ _ _ _ _ _ hauth hdec _ =>
      apply lift (path_preserves_consents_and_rev rest).1
      obtain ⟨ent, rfl, hce⟩ := saveDecision_appends_consent hdec
      exact ⟨ent, by simp, by rw [hce, hyes], by rw [hce]; exact authorize_requires_reference hauth⟩
    | _ => exact ih h0 hlt

end KanderFormal.Proofs.IssueProviderModel
