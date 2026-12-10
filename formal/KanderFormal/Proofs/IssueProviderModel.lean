import KanderFormal.Proofs.IssueResultSave
import KanderFormal.Proofs.IssueWorkAdmission
import KanderFormal.Proofs.IssueDecisionProgress

/-! Operational model of distributed issue result progress: durable server
resource (`IssueResultSave`), publication record (`IssueResult`), ordered
close-decision history (`IssueResultDecision`), evidence guards
(`IssueAssessment`), and provider observation cuts. -/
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

/-- Full composed state of the durable server record (`IssueResultSave`,
`IssueResult`, `IssueResultDecision`), the remote provider, and recovery cuts. -/
structure Sys where
  rev : Nat
  priorRecords : List IssueResult.Rq
  record : IssueResult.Rq
  decisions : List IssueDecisionProgress.Entry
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

/-- Durable central read-back of a committed resource (`found = true`),
gated by `IssueResultSave.read`. Returns `none` before the first save (`rev = 0`). -/
def durableReadBack (p : Params) (s : Sys) :
    Option (Nat × List IssueResult.Rq × IssueResult.Rq × List IssueDecisionProgress.Entry) :=
  match step IssueResultSave.M p (IssueResultSave.enc ⟨s.rev⟩) ⟨"read", [boolV true]⟩ with
  | some _ => some (s.rev, s.priorRecords, s.record, s.decisions)
  | none => none

/-- Real initial state after work-set admission and before any provider write. -/
def init : Sys where
  rev := 0
  priorRecords := []
  record := IssueProviderObservation.freshRecord
  decisions := []
  existingComments := []
  remoteClosed := false
  stateVer := 1
  workVer := 1
  postPending := none
  closePending := none
  providerPosts := 0
  providerCloses := 0
  restarts := 0
  casConflicts := 0

def hasDecisionOn (v : Nat) (status : Nat) (ds : List IssueDecisionProgress.Entry) : Prop :=
  ∃ e ∈ ds, e.consent.version = versionTag v ∧ e.status.val = status

def hasUncertainCloseOn (v : Nat) (ds : List IssueDecisionProgress.Entry) : Prop :=
  hasDecisionOn v 2 ds

/-- No non-reconsiderable consent (`uncertain`, `closed`, `observed-closed`,
`superseded`) already exists on state version `v`. Holds at `init`, after any
`declined` or `rejected` decision, and after any reopen to a fresh `stateVer`. -/
def decisionOpenOn (v : Nat) (ds : List IssueDecisionProgress.Entry) : Prop :=
  ∀ e ∈ ds, e.consent.version = versionTag v → e.status.val = 1 ∨ e.status.val = 6

/-- Terminal predicate for each fixed user-intended outcome. A blocked
uncertain state (`record.st = 1` or an uncertain close on the current version)
never satisfies any terminal outcome. -/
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

/-- Real production transitions stepping `IssueResult`, `IssueResultDecision`,
`IssueResultSave`, and `IssueAssessment`. -/
inductive Step (p : Params) (author : Nat) (body : String) : Sys → Sys → Prop
  | inspect {s : Sys} {r1 r2 : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc r1))
      (hrec :
        if r1.st = 1 then
          IssueProviderObservation.inspect p (IssueResult.enc r1) author body id
            (visibleListing author body s) = some (IssueResult.enc r2)
        else r2 = r1)
      (hsave : saveRev p s.rev) :
      Step p author body s
        { s with
          rev := s.rev + 1
          record := r2
          decisions := s.decisions.map (IssueDecisionProgress.reconcile p (currentObs s))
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
      Step p author body s
        { s with
          rev := s.rev + 2
          record := rPub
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
      Step p author body s
        { s with
          rev := s.rev + 1
          record := rEq
          postPending := none }

  | reassess {s : Sys} {rRead rRe : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hre : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"reassess", []⟩ = some (IssueResult.enc rRe))
      (hsave : saveRev p s.rev) :
      Step p author body s
        { s with
          rev := s.rev + 1
          record := rRe }

  | providerExternalComment {s : Sys} {c : IssueProviderObservation.Comment}
      (hcid : 0 < c.id) (hbound : c.id ≤ p "maxId") (hnonce : c.body ≠ body) :
      Step p author body s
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
      Step p author body s
        { s with
          rev := s.rev + 2
          record := rRej
          postPending := none
          providerPosts := s.providerPosts + 1 }

  | applyCutBeforePost {s : Sys} {rRead rInt : IssueResult.Rq}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hint : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ =
        some (IssueResult.enc rInt))
      (hsave : saveRev p s.rev) :
      Step p author body s
        { s with
          rev := s.rev + 1
          record := rInt
          postPending := some .beforePost }

  | applyCutAcceptedInvisible {s : Sys} {rRead rInt : IssueResult.Rq} {cid : Nat}
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hint : step IssueResult.M p (IssueResult.enc rRead)
        ⟨"intent", [boolV true, boolV true, boolV false, boolV true, natV 1, natV 1, boolV true]⟩ =
        some (IssueResult.enc rInt))
      (hsave : saveRev p s.rev)
      (hcid : 0 < cid) (hbound : cid ≤ p "maxId") :
      Step p author body s
        { s with
          rev := s.rev + 1
          record := rInt
          postPending := some (.acceptedInvisible cid)
          providerPosts := s.providerPosts + 1 }

  | providerRevealPost {s : Sys} {cid : Nat}
      (hp : s.postPending = some (.acceptedInvisible cid)) :
      Step p author body s { s with postPending := some (.visible cid) }

  | decideNo {s : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {ds' : List IssueDecisionProgress.Entry}
      (hno : q.yes = false)
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (IssueResult.enc rDec, IssueResultDecision.enc ⟨1, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (ds', false))
      (hsave : saveRev p s.rev) :
      Step p author body s
        { s with
          rev := s.rev + 1
          record := rDec
          decisions := ds' }

  | decideYesClose {s : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {dsMid dsDone : List IssueDecisionProgress.Entry}
      (hyes : q.yes = true)
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (IssueResult.enc rDec, IssueResultDecision.enc ⟨2, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (dsMid, true))
      (hsave1 : saveRev p s.rev)
      (hdone : updateLastDecision p ⟨"closeDone", []⟩ dsMid = some dsDone)
      (hsave2 : saveRev p (s.rev + 1)) :
      Step p author body s
        { s with
          rev := s.rev + 2
          record := rDec
          decisions := dsDone
          remoteClosed := true
          closePending := none
          providerCloses := s.providerCloses + 1 }

  | decideYesReject {s : Sys} {rRead rDec rFail : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {dsMid dsRej : List IssueDecisionProgress.Entry}
      (hyes : q.yes = true)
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
      Step p author body s
        { s with
          rev := s.rev + 2
          record := rFail
          decisions := dsRej
          providerCloses := s.providerCloses + 1 }

  | decideYesCutBeforeClose {s : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {dsMid : List IssueDecisionProgress.Entry}
      (hyes : q.yes = true)
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (IssueResult.enc rDec, IssueResultDecision.enc ⟨2, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (dsMid, true))
      (hsave : saveRev p s.rev) :
      Step p author body s
        { s with
          rev := s.rev + 1
          record := rDec
          decisions := dsMid
          closePending := some .beforeClose }

  | decideYesCutAcceptedInvisible {s : Sys} {rRead rDec : IssueResult.Rq} {q : IssueDecisionProgress.Request}
      {dsMid : List IssueDecisionProgress.Entry}
      (hyes : q.yes = true)
      (hread : step IssueResult.M p (IssueResult.enc s.record)
        ⟨"read", [boolV true, boolV true, natV s.workVer]⟩ = some (IssueResult.enc rRead))
      (hauth : IssueDecisionProgress.authorize p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (IssueResult.enc rDec, IssueResultDecision.enc ⟨2, 0, 1⟩))
      (hdec : IssueDecisionProgress.saveDecision p rRead (decide (rRead.wk = s.workVer)) (currentObs s) s.decisions q 1 =
        some (dsMid, true))
      (hsave : saveRev p s.rev) :
      Step p author body s
        { s with
          rev := s.rev + 1
          record := rDec
          decisions := dsMid
          remoteClosed := true
          closePending := some .acceptedInvisible
          providerCloses := s.providerCloses + 1 }

  | providerRevealClose {s : Sys}
      (hc : s.closePending = some .acceptedInvisible) :
      Step p author body s { s with closePending := some .visible }

  | remoteCloseExternal {s : Sys} (hopen : s.remoteClosed = false) :
      Step p author body s
        { s with
          remoteClosed := true
          stateVer := s.stateVer + 1
          closePending := none }

  | remoteReopen {s : Sys} (hclosed : s.remoteClosed = true) :
      Step p author body s
        { s with
          remoteClosed := false
          stateVer := s.stateVer + 1
          closePending := none }

  | evidenceChange {s : Sys} (hbound : s.workVer + 1 ≤ p "maxId") :
      Step p author body s { s with workVer := s.workVer + 1 }

  | newWorkVersion {s : Sys}
      (hpub : s.record.st = 2 ∨ s.record.st = 3) (hunc0 : s.record.unc = 0)
      (hbound : s.workVer + 1 ≤ p "maxId") :
      Step p author body s
        { s with
          priorRecords := s.priorRecords ++ [s.record]
          record := IssueProviderObservation.freshRecord
          postPending := none
          workVer := s.workVer + 1 }

  | serviceRestart {s : Sys}
      (hread : step IssueResultSave.M p (IssueResultSave.enc ⟨s.rev⟩)
        ⟨"read", [boolV (decide (0 < s.rev))]⟩ ≠ none) :
      Step p author body s { s with restarts := s.restarts + 1 }

  | casConflict {s : Sys} {expected : Nat} {workOk : Bool}
      (href : step IssueResultSave.M p (IssueResultSave.enc ⟨s.rev⟩)
        ⟨"save", [boolV workOk, natV expected, boolV true, boolV true, boolV true]⟩ = none) :
      Step p author body s { s with casConflicts := s.casConflicts + 1 }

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

theorem durableReadBack_of_pos (p : Params) (s : Sys) (hpos : 0 < s.rev) :
    durableReadBack p s = some (s.rev, s.priorRecords, s.record, s.decisions) := by
  unfold durableReadBack
  rw [IssueResultSave.step_read]
  have hne : s.rev ≠ 0 := Nat.ne_of_gt hpos
  simp [hne]

theorem durableReadBack_none_at_zero (p : Params) (s : Sys) (h0 : s.rev = 0) :
    durableReadBack p s = none := by
  unfold durableReadBack
  rw [IssueResultSave.step_read]
  simp [h0]

/-- Across every production transition—including restarts, CAS conflicts,
evidence changes, reopens, and multi-version history—no prior close consent or
prior version record is ever lost or mutated, and the resource revision is
monotonically non-decreasing. -/
theorem step_preserves_consents_and_rev {p : Params} {author : Nat} {body : String} {s t : Sys}
    (h : Step p author body s t) :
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
  | decideNo _ _ _ hdec _ =>
    obtain ⟨e, rfl, _⟩ := saveDecision_appends_consent hdec
    exact ⟨by simp [List.map_append], List.prefix_refl _, Nat.le_succ _⟩
  | decideYesClose _ _ _ hdec _ hdone _ =>
    obtain ⟨e, rfl, _⟩ := saveDecision_appends_consent hdec
    rw [updateLastDecision_consents p _ hdone]
    exact ⟨by simp [List.map_append], List.prefix_refl _, by dsimp; omega⟩
  | decideYesReject _ _ _ hdec _ hrej _ _ =>
    obtain ⟨e, rfl, _⟩ := saveDecision_appends_consent hdec
    rw [updateLastDecision_consents p _ hrej]
    exact ⟨by simp [List.map_append], List.prefix_refl _, by dsimp; omega⟩
  | decideYesCutBeforeClose _ _ _ hdec _ =>
    obtain ⟨e, rfl, _⟩ := saveDecision_appends_consent hdec
    exact ⟨by simp [List.map_append], List.prefix_refl _, Nat.le_succ _⟩
  | decideYesCutAcceptedInvisible _ _ _ hdec _ =>
    obtain ⟨e, rfl, _⟩ := saveDecision_appends_consent hdec
    exact ⟨by simp [List.map_append], List.prefix_refl _, Nat.le_succ _⟩
  | providerRevealClose => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩
  | remoteCloseExternal => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩
  | remoteReopen => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩
  | evidenceChange => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩
  | newWorkVersion => exact ⟨List.prefix_refl _, List.prefix_append _ _, Nat.le_refl _⟩
  | serviceRestart => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩
  | casConflict => exact ⟨List.prefix_refl _, List.prefix_refl _, Nat.le_refl _⟩

theorem path_preserves_consents_and_rev {p : Params} {author : Nat} {body : String} {s t : Sys}
    (h : Path (Step p author body) s t) :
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
    | @decideYesClose _ _ _ _ dsDone hyes _ hauth hdec _ hdone _ =>
      apply lift (path_preserves_consents_and_rev rest).1
      obtain ⟨ent, rfl, hce⟩ := saveDecision_appends_consent hdec
      have href := authorize_requires_reference hauth
      have hmem : ent.consent ∈ dsDone.map IssueDecisionProgress.Entry.consent := by
        rw [updateLastDecision_consents p _ hdone]
        simp
      obtain ⟨d', hd', hceq⟩ := List.mem_map.mp hmem
      exact ⟨d', hd', by rw [hceq, hce, hyes], by rw [hceq, hce]; exact href⟩
    | @decideYesReject _ _ _ _ _ dsRej hyes _ hauth hdec _ hrej _ _ =>
      apply lift (path_preserves_consents_and_rev rest).1
      obtain ⟨ent, rfl, hce⟩ := saveDecision_appends_consent hdec
      have href := authorize_requires_reference hauth
      have hmem : ent.consent ∈ dsRej.map IssueDecisionProgress.Entry.consent := by
        rw [updateLastDecision_consents p _ hrej]
        simp
      obtain ⟨d', hd', hceq⟩ := List.mem_map.mp hmem
      exact ⟨d', hd', by rw [hceq, hce, hyes], by rw [hceq, hce]; exact href⟩
    | decideYesCutAcceptedInvisible hyes _ hauth hdec _ =>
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
