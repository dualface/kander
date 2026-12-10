import KanderFormal.Proofs.WorkflowRecords
import KanderFormal.Proofs.InFlightPush
import KanderFormal.Proofs.RosterAssembly

/-! Joint progress for a fixed, ordered roster. List position is the card
identity. An excluded position stays in the roster through reservation,
confirmation and wrap-up. The desired outcome is supplied before execution. -/
namespace KanderFormal.Proofs.WorkflowProgress
open WorkflowRecords

inductive Goal | deliver | cancel deriving DecidableEq, Repr
inductive Member | task (goal : Goal) (stage : Intake) | archived (stored : Cancellation) deriving DecidableEq, Repr

def Member.goal : Member → Goal | .task g _ => g | .archived _ => .cancel
def expected : Goal → Member | .deliver => .task .deliver .review | .cancel => .archived authorized

/-- Each edge changes one position without reordering or dropping its siblings. -/
inductive One (r : α → α → Prop) : List α → List α → Prop
  | first : r a b → One r (a :: xs) (b :: xs)
  | later : One r xs ys → One r (a :: xs) (a :: ys)

inductive Path (r : α → α → Prop) : α → α → Prop
  | nil (x) : Path r x x
  | cons : r x y → Path r y z → Path r x z

theorem Path.append (p : Path r x y) (q : Path r y z) : Path r x z := by
  induction p with | nil => exact q | cons e _ ih => exact .cons e (ih q)

theorem Path.lift (f : α → β) (h : ∀ {x y}, r x y → s (f x) (f y))
    (p : Path r a b) : Path s (f a) (f b) := by
  induction p with | nil => exact .nil _ | cons e _ ih => exact .cons (h e) ih

private theorem normalize (f : α → α) (h : ∀ x, Path r x (f x)) (xs : List α) :
    Path (One r) xs (xs.map f) := by
  induction xs with
  | nil => exact .nil _
  | cons a xs ih =>
    exact ((h a).lift (· :: xs) One.first).append (ih.lift (f a :: ·) One.later)

theorem One.map_eq {xs ys : List α} {r : α → α → Prop} (h : One r xs ys) (f : α → β) (same : ∀ {x y}, r x y → f x = f y) :
    xs.map f = ys.map f := by
  induction h with
  | first e => simp [same e]
  | later _ ih => simp [ih]

inductive Admit : Member → Member → Prop
  | advance : admission i j = true → Admit (.task g i) (.task g j)
  | archive (stored : Cancellation) : archiveWrite i .cancelled true .authorized = some stored.val →
      Admit (.task .cancel i) (.archived stored)

inductive Finish : Option Wrap → Option Wrap → Prop
  | advance : wrapStep i j = true → Finish (some i) (some j)

private def wrapGoal : Option Wrap → Goal | some _ => .deliver | none => .cancel
private def waiting : Goal → Option Wrap | .deliver => some .waiting | .cancel => none

def handoffRoster := [Goal.deliver, .deliver, .cancel]

abbrev UploadPage := RosterAssembly.Page (RosterAssembly.VersionedMember × Goal)

def pageGoals (pages : List UploadPage) : List Goal :=
  pages.flatMap (fun p => p.members.map Prod.snd)

private def singlePages : List Goal → Nat → List UploadPage
  | [], _ => []
  | g :: gs, i => ⟨[(⟨i, 1, 1⟩, g)], [], by change RosterAssembly.partOK 1 0 = true; decide⟩ :: singlePages gs (i+1)

private theorem single_goals (gs : List Goal) (i : Nat) : pageGoals (singlePages gs i) = gs := by
  induction gs generalizing i with
  | nil => rfl
  | cons g gs ih => simpa [singlePages, pageGoals] using congrArg (g :: ·) (ih (i+1))

/-- IDs are their ranks in the service's strict task-name order. -/
def pageIDs (ps : List UploadPage) : List Nat :=
  ps.flatMap (fun p => p.members.map (fun m => m.1.id))

abbrev Ordered (ps : List UploadPage) := (pageIDs ps).Pairwise (· < ·)

private theorem single_order (gs : List Goal) (i : Nat) :
    Ordered (singlePages gs i) ∧ ∀ j ∈ pageIDs (singlePages gs i), i ≤ j := by
  induction gs generalizing i with
  | nil => simp [singlePages, Ordered, pageIDs]
  | cons g gs ih =>
    obtain ⟨tail, bound⟩ := ih (i+1)
    change (i :: pageIDs (singlePages gs (i+1))).Pairwise (· < ·) ∧ _
    constructor
    · exact .cons bound tail
    · intro j h
      change j ∈ i :: pageIDs (singlePages gs (i+1)) at h
      rcases List.mem_cons.mp h with rfl | hj
      · exact Nat.le_refl _
      · exact Nat.le_trans (Nat.le_succ _) (bound j hj)

private theorem ordered_front (ps rest : List UploadPage) (h : Ordered (ps ++ rest)) : Ordered ps := by
  have append : (pageIDs ps ++ pageIDs rest).Pairwise (· < ·) := by
    simpa [Ordered, pageIDs] using h
  exact (List.pairwise_append.mp append).1

inductive Board where
  | intake (rows : List Member)
  | review (roster : List Goal) (phase : Review)
  | uploading (stored remaining : List UploadPage) (fresh : Bool)
  | transfer (roster : List Goal) (git : GroupPushRecovery.Snapshot)
  | wrap (rows : List (Option Wrap))
  | received
  | racing (history : List InFlightPush.Event)
  | replacement (contained doneA doneB : Bool)
  deriving DecidableEq, Repr

def goals : Board → List Goal
  | .intake xs => xs.map Member.goal
  | .uploading stored remaining _ => pageGoals (stored ++ remaining)
  | .review gs _ | .transfer gs _ => gs
  | .wrap xs => xs.map wrapGoal
  | .received | .racing _ | .replacement .. => handoffRoster

def initial (gs : List Goal) : Board := .intake (gs.map (.task · .backlog))
def fits (gs : List Goal) := gs.length ≤ 256

private def oldIntent := {GroupPushRecovery.start with phase := GroupPushRecovery.Phase.pushing}

inductive Step (paged : Bool) : Board → Board → Prop
  | member : One Admit xs ys → Step paged (.intake xs) (.intake ys)
  | openPlan (ready : xs = (xs.map Member.goal).map expected)
      (live : 0 < (xs.map Member.goal).count .deliver)
      (accepted : openReview = true) : Step paged (.intake xs) (.review (xs.map Member.goal) .running)
  | publish (ok : publicationOK = true) : Step paged (.review gs .running) (.review gs .published)
  | close (ok : closeOK (gs.count .deliver) = true) : Step paged (.review gs .published) (.review gs .closed)
  | seal (ok : sealOK = true) : Step paged (.review gs .closed) (.review gs .sealed)
  | reserve (bounded : fits gs) (ok : reserveOK (gs.count .deliver) = true) :
      Step paged (.review gs .sealed) (.transfer gs GroupPushRecovery.start)
  | startUpload (wire : paged = true) (large : ¬ fits (pageGoals pages)) (sorted : Ordered pages) :
      Step paged (.review (pageGoals pages) .sealed) (.uploading [] pages true)
  | storePart (index : Nat) (ok : RosterAssembly.appendPage index stored.length
        (stored.length + (page :: rest).length) (decide (Ordered (stored ++ [page]))) = true) :
      Step paged (.uploading stored (page :: rest) fresh) (.uploading (stored ++ [page]) rest fresh)
  | repeatPart (index : Nat) (page : UploadPage) (ok : RosterAssembly.repeatPage stored index page = true) :
      Step paged (.uploading stored rest fresh) (.uploading stored rest fresh)
  | expireUpload : Step paged (.uploading stored rest true) (.uploading stored rest false)
  | refreshUpload (current : List RosterAssembly.VersionedMember) (target revision generation : Bool)
      (ok : RosterAssembly.refresh true target revision generation
        (RosterAssembly.sameMembers ((stored ++ rest).flatMap (fun p => p.members.map Prod.fst)) current) = true) :
      Step paged (.uploading stored rest false) (.uploading stored rest true)
  | claimUpload (ticket : RosterAssembly.freshClaim fresh = true) (ready : RosterAssembly.claimReady true (!stored.isEmpty) true true true = true)
      (ok : reserveOK ((pageGoals stored).count .deliver) = true) :
      Step paged (.uploading stored [] fresh) (.transfer (pageGoals stored) GroupPushRecovery.start)
  | transport (op : GroupPushRecovery.Op) (ok : GroupPushRecovery.transferNext s op = some t) :
      Step paged (.transfer gs s) (.transfer gs t)
  | receipts (confirmed : GroupPushRecovery.receiptReady s = true) :
      Step paged (.transfer gs s) (.wrap (gs.map waiting))
  | holder : One Finish xs ys → Step paged (.wrap xs) (.wrap ys)

  | receiveOld : Step paged (.transfer handoffRoster oldIntent) .received
  | applyReceived (ok : GroupPushRecovery.transferNext oldIntent .push = some t) :
      Step paged .received (.transfer handoffRoster t)
  | takeover (source : GroupDeliveryHandoff.handoffSource = true) : Step paged .received (.racing [])
  | race (e : InFlightPush.Event) : Step paged (.racing es) (.racing (es ++ [e]))
  | replacementReceipt (ok : InFlightPush.confirmedMode (InFlightPush.replay es) = some c) :
      Step paged (.racing es) (.replacement c false false)
  | replacedMember (ok : GroupDeliveryHandoff.memberCompleted c true = true) :
      Step paged (.replacement c false b) (.replacement c true b)
  | unchangedMember (ok : GroupDeliveryHandoff.memberCompleted c false = true) :
      Step paged (.replacement c a false) (.replacement c a true)

private def archivedAsAuthorized : Member → Bool
  | .archived stored => readsCancelled stored.val
  | .task .. => false

private def cancelledOutcome := if readsCancelled authorized.val then some Goal.cancel else none

/-- Plan admission recognizes the unique proven cancellation projection, so
later phases losslessly encode that record in the withdrawn roster position. -/
def outcomes : Board → Option (List Goal)
  | .intake xs => if xs.all archivedAsAuthorized then some (List.replicate xs.length .cancel) else none
  | .review .. | .uploading .. | .transfer .. | .received | .racing .. => none
  | .replacement c a b => if a && b && GroupDeliveryHandoff.inFlightConfirmation c && readsCancelled authorized.val then some handoffRoster else none
  | .wrap xs => xs.mapM fun
      | none => cancelledOutcome
      | some .done => if written then some .deliver else none
      | _ => none

private theorem goal_expected (g : Goal) : (expected g).goal = g := by cases g <;> rfl
private theorem goal_waiting (g : Goal) : wrapGoal (waiting g) = g := by cases g <;> rfl

theorem step_preserves_intent (h : Step paged s t) : goals s = goals t := by
  cases h with
  | startUpload => simp [goals]
  | storePart => simp [goals, List.append_assoc]
  | claimUpload => simp [goals]
  | member e => exact e.map_eq Member.goal (by intro x y hx; cases hx <;> rfl)
  | receipts => simp [goals, List.map_map, Function.comp_def, goal_waiting]
  | holder e => exact e.map_eq wrapGoal (by intro x y hx; cases hx <;> rfl)
  | _ => rfl

private theorem path_preserves_intent (h : Path (Step paged) s t) : goals s = goals t := by
  induction h with | nil => rfl | cons e _ ih => exact (step_preserves_intent e).trans ih

private theorem intake_can_finish (x : Member) : Path Admit x (expected x.goal) := by
  rcases x with ⟨g, i⟩ | _
  · cases g with
    | cancel => exact .cons (.archive authorized (withdrawal_checked i)) (.nil _)
    | deliver =>
      obtain ⟨a, b, c⟩ := intake_checked
      cases i with
      | backlog => exact .cons (.advance a) (.cons (.advance b) (.cons (.advance c) (.nil _)))
      | todo => exact .cons (.advance b) (.cons (.advance c) (.nil _))
      | working => exact .cons (.advance c) (.nil _)
      | review => exact .nil _
  · rename_i stored
    obtain ⟨_, rfl⟩ := stored
    exact .nil _

private def finished : Option Wrap → Option Wrap | some _ => some .done | none => none

private theorem wrap_can_finish (x : Option Wrap) : Path Finish x (finished x) := by
  obtain ⟨a, b, c, _⟩ := wrap_checked
  rcases x with _ | i
  · exact .nil _
  · cases i with
    | waiting => exact .cons (.advance a) (.cons (.advance b) (.cons (.advance c) (.nil _)))
    | expired => exact .cons (.advance expired_checked.2) (.cons (.advance a) (.cons (.advance b) (.cons (.advance c) (.nil _))))
    | prepared => exact .cons (.advance b) (.cons (.advance c) (.nil _))
    | accepted => exact .cons (.advance c) (.nil _)
    | done => exact .nil _

private theorem wrap_outcomes (xs : List (Option Wrap)) :
    outcomes (.wrap (xs.map finished)) = some (xs.map wrapGoal) := by
  induction xs with
  | nil => rfl
  | cons a xs ih =>
    cases a <;> simp only [outcomes, List.map_cons, List.mapM_cons, finished, wrapGoal,
      wrap_checked.2.2.2, cancelledOutcome, readsCancelled, authorized, ite_true] at * <;> simp_all

private theorem cancelled_outcomes (gs : List Goal) (h : gs.count .deliver = 0) :
    outcomes (.intake (gs.map expected)) = some gs := by
  have onlyCancel (g : Goal) (hg : g ∈ gs) : g = .cancel := by
    cases g with
    | cancel => rfl
    | deliver => have := List.count_pos_iff.mpr hg; omega
  have eq : gs = List.replicate gs.length .cancel := List.eq_replicate_iff.mpr ⟨rfl, onlyCancel⟩
  have allArchived : (gs.map expected).all archivedAsAuthorized = true := by
    apply List.all_eq_true.mpr
    intro x hx
    obtain ⟨g, hg, rfl⟩ := List.mem_map.mp hx
    rw [onlyCancel g hg]
    rfl
  simp only [outcomes, allArchived, ite_true, List.length_map, Option.some.injEq]
  exact eq.symm

private def coherent : Board → Prop
  | .intake _ | .wrap _ | .received | .racing _ | .replacement .. => True
  | .uploading stored rest _ => 0 < (pageGoals (stored ++ rest)).count .deliver ∧ Ordered (stored ++ rest)
  | .review gs _ => 0 < gs.count .deliver
  | .transfer gs s => 0 < gs.count .deliver ∧ GroupPushRecovery.Reachable s

private theorem coherent_step (h : Step paged s t) (hs : coherent s) : coherent t := by
  cases h with
  | openPlan _ live _ => exact live
  | startUpload _ _ sorted => exact ⟨hs, sorted⟩
  | storePart => simpa [coherent, List.append_assoc] using hs
  | claimUpload => exact ⟨by simpa using hs.1, .initial⟩
  | reserve => exact ⟨hs, .initial⟩
  | transport op ok => exact ⟨hs.1, GroupPushRecovery.transfer_reachable hs.2 op ok⟩
  | applyReceived ok => exact ⟨by decide, GroupPushRecovery.transfer_reachable
      (.step .initial .intent (by decide +kernel)) .push ok⟩
  | member | receipts | holder | receiveOld | takeover | race | replacementReceipt | replacedMember | unchangedMember => trivial
  | _ => exact hs

private theorem coherent_path (p : Path (Step paged) s t) (hs : coherent s) : coherent t := by
  induction p with | nil => exact hs | cons e _ ih => exact ih (coherent_step e hs)

private abbrev CanFinish (paged : Bool) (s : Board) := ∃ t, Path (Step paged) s t ∧ outcomes t = some (goals s)

private theorem finish_wrap (xs : List (Option Wrap)) : CanFinish paged (.wrap xs) :=
  ⟨_, (normalize finished wrap_can_finish xs).lift Board.wrap Step.holder, wrap_outcomes xs⟩

private theorem before (p : Path (Step paged) s t) (h : CanFinish paged t) : CanFinish paged s := by
  obtain ⟨u, q, hu⟩ := h
  exact ⟨u, p.append q, (path_preserves_intent p) ▸ hu⟩

private theorem transfer_path (gs : List Goal) (ops : List GroupPushRecovery.Op)
    (ok : ops.foldlM GroupPushRecovery.transferNext s = some t) :
    Path (Step paged) (.transfer gs s) (.transfer gs t) := by
  induction ops generalizing s with
  | nil => simp at ok; cases ok; exact .nil _
  | cons e es ih =>
    cases hx : GroupPushRecovery.transferNext s e with
    | none => simp [List.foldlM_cons, hx] at ok
    | some u =>
      simp [List.foldlM_cons, hx] at ok
      exact .cons (.transport e hx) (ih ok)

private theorem finish_transfer (gs : List Goal) (h : GroupPushRecovery.Reachable s) :
    CanFinish paged (.transfer gs s) := by
  obtain ⟨ops, t, ok, ready⟩ := GroupPushRecovery.transfer_can_confirm h
  exact before ((transfer_path gs ops ok).append (.cons (.receipts ready) (.nil _)))
    (finish_wrap (gs.map waiting))

/-- Any whole-page prefix of the frozen payload can be persisted. The
remaining pages keep the original Count even when earlier pages were short. -/
theorem send_prefix (stored front suffix : List UploadPage) (sorted : Ordered (stored ++ front ++ suffix)) :
    Path (Step paged) (.uploading stored (front ++ suffix) fresh) (.uploading (stored ++ front) suffix fresh) := by
  induction front generalizing stored with
  | nil => simp; exact .nil _
  | cons page rest ih =>
    have ord := ordered_front (stored ++ [page]) (rest ++ suffix) (by simpa [List.append_assoc] using sorted)
    have ok := (RosterAssembly.append_page_iff stored.length stored.length
      (stored.length + (page :: (rest ++ suffix)).length) (decide (Ordered (stored ++ [page])))).mpr ⟨rfl, by simp, decide_eq_true ord⟩
    exact .cons (.storePart _ ok) (by simpa using ih (stored ++ [page]) (by simpa [List.append_assoc] using sorted))

private theorem finish_upload (stored rest : List UploadPage) (live : 0 < (pageGoals (stored ++ rest)).count .deliver)
    (sorted : Ordered (stored ++ rest)) :
    CanFinish paged (.uploading stored rest fresh) := by
  obtain ⟨n, hn⟩ : ∃ n, (pageGoals (stored ++ rest)).count .deliver = n+1 := ⟨_, (Nat.sub_add_cancel live).symm⟩
  have ok := hn ▸ (count_checked n).2
  have nonempty : stored ++ rest ≠ [] := by intro h; simp [h, pageGoals] at live
  have ready : RosterAssembly.claimReady true (!(stored ++ rest).isEmpty) true true true = true := by
    simpa [RosterAssembly.complete_claim] using nonempty
  have send : Path (Step paged) (.uploading stored rest fresh) (.uploading (stored ++ rest) [] fresh) := by
    simpa using (send_prefix (paged := paged) stored rest [] (by simpa using sorted))
  let ps := stored ++ rest
  have ticket : Path (Step paged) (.uploading ps [] fresh) (.uploading ps [] true) := by
    cases fresh with
    | true => exact .nil _
    | false =>
      let frozen := (ps ++ []).flatMap (fun (p : UploadPage) => p.members.map Prod.fst)
      exact .cons (.refreshUpload frozen true true true (by
        rw [RosterAssembly.refresh_binding, (RosterAssembly.same_members_iff _ frozen).mpr rfl]; rfl)) (.nil _)
  exact before ((send.append ticket).append (.cons (.claimUpload (by decide +kernel) ready ok) (.nil _))) (finish_transfer _ .initial)

private theorem finish_review (gs : List Goal) (q : Review) (live : 0 < gs.count .deliver)
    (limit : fits gs ∨ paged = true) : CanFinish paged (.review gs q) := by
  obtain ⟨n, hn⟩ : ∃ n, gs.count .deliver = n+1 := ⟨gs.count .deliver - 1, by omega⟩
  obtain ⟨close, reserve⟩ := hn ▸ count_checked n
  have sealedPath : CanFinish paged (.review gs .sealed) :=
by
    by_cases small : fits gs
    · exact before (.cons (.reserve small reserve) (.nil _)) (finish_transfer gs .initial)
    · let ps := singlePages gs 0
      have same : pageGoals ps = gs := single_goals gs 0
      have start := @Step.startUpload paged ps (limit.resolve_left small) (same ▸ small) (single_order gs 0).1
      exact same ▸ before (.cons start (.nil _)) (finish_upload [] ps (by simpa [same] using live) (single_order gs 0).1)
  have closedPath := before (.cons (.seal review_checked.2.2) (.nil _)) sealedPath
  have publishedPath := before (.cons (.close close) (.nil _)) closedPath
  cases q with
  | running => exact before (.cons (.publish review_checked.2.1) (.nil _)) publishedPath
  | published => exact publishedPath
  | closed => exact closedPath
  | sealed => exact sealedPath

private theorem finish_replacement (c a b : Bool) : CanFinish paged (.replacement c a b) := by
  have ok (r : Bool) : GroupDeliveryHandoff.memberCompleted c r = true := by cases c <;> cases r <;> decide +kernel
  have confirmed : GroupDeliveryHandoff.inFlightConfirmation c = true := by cases c <;> decide +kernel
  refine ⟨.replacement c true true, ?_, by simp [outcomes, goals, confirmed, readsCancelled, authorized]⟩
  cases a <;> cases b
  · exact .cons (.replacedMember (ok true)) (.cons (.unchangedMember (ok false)) (.nil _))
  · exact .cons (.replacedMember (ok true)) (.nil _)
  · exact .cons (.unchangedMember (ok false)) (.nil _)
  · exact .nil _

private theorem race_path (es suffix : List InFlightPush.Event) :
    Path (Step paged) (.racing es) (.racing (es ++ suffix)) := by
  induction suffix generalizing es with
  | nil => simpa using Path.nil (r := Step paged) (.racing es)
  | cons e _ ih => exact .cons (.race e) (by simpa using ih (es ++ [e]))

private theorem finish_race (es : List InFlightPush.Event) : CanFinish paged (.racing es) := by
  obtain ⟨more, c, ok⟩ := InFlightPush.every_prefix_can_settle es
  exact before ((race_path es more).append (.cons (.replacementReceipt ok) (.nil _)))
    (finish_replacement c false false)

/-- Conditional on the normal external evidence stated in WorkflowRecords.
The prefix may take arbitrarily many accepted steps, including interruptions
and stale-ticket retries. The suffix uses the same Step and frozen intent. -/
theorem every_reachable_board_can_finish (gs : List Goal) (limit : Goal.deliver ∈ gs → fits gs ∨ paged = true)
    (p : Path (Step paged) (initial gs) s) : ∃ t, Path (Step paged) s t ∧ outcomes t = some gs := by
  have same := path_preserves_intent p
  have start : goals (initial gs) = gs := by simp [goals, initial, List.map_map, Function.comp_def, Member.goal]
  have eq := same.symm.trans start
  have h : coherent s := coherent_path p trivial
  suffices CanFinish paged s by simpa [CanFinish, eq] using this
  cases s with
  | uploading stored rest fresh => exact finish_upload stored rest h.1 h.2
  | received =>
    let applied := {oldIntent with targetAdvanced := true}
    have push : Step paged .received (.transfer handoffRoster applied) := .applyReceived (by decide +kernel)
    exact before (.cons push (.nil _)) (finish_transfer _ (coherent_step push trivial).2)
  | racing es => exact finish_race es
  | replacement c a b => exact finish_replacement c a b
  | wrap xs => exact finish_wrap xs
  | transfer _ _ => exact finish_transfer _ h.2
  | review ys q =>
    change ys = gs at eq
    subst ys
    exact finish_review gs q h (limit (List.count_pos_iff.mp h))
  | intake xs =>
    let ys := xs.map Member.goal
    have ready : (ys.map expected).map Member.goal = ys := by
      simp [List.map_map, Function.comp_def, goal_expected]
    have prep : Path (Step paged) (.intake xs) (.intake (ys.map expected)) := by
      simpa [ys, List.map_map, Function.comp_def] using
        (normalize (fun x => expected x.goal) intake_can_finish xs).lift Board.intake Step.member
    apply before prep
    by_cases work : ys.count .deliver = 0
    · exact ⟨_, .nil _, by simpa [goals, ready] using cancelled_outcomes ys work⟩
    · have live : 0 < ys.count .deliver := by omega
      have bound : fits ys ∨ paged = true := by
        change ys = gs at eq
        rw [← eq] at limit
        exact limit (List.count_pos_iff.mp live)
      have enter := @Step.openPlan paged (ys.map expected) (by rw [ready]) (by simpa [ready] using live)
        review_checked.1
      exact before (.cons enter (.nil _)) (finish_review _ .running (by simpa [ready] using live)
        (by simpa [ready] using bound))

private def beforeReservation : Board → Prop
  | .intake _ | .review _ _ => True
  | _ => False

private theorem oversized_stays_before (p : Path (Step false) s t) (hs : beforeReservation s)
    (limit : ¬ fits (goals s)) : beforeReservation t := by
  induction p with
  | nil => exact hs
  | cons e _ ih =>
    apply ih _ ((step_preserves_intent e) ▸ limit)
    cases e with
    | reserve bounded _ => exact False.elim (limit bounded)
    | startUpload wire _ => contradiction
    | storePart | repeatPart | expireUpload | refreshUpload | claimUpload | transport | receipts | holder | receiveOld | applyReceived | takeover | race | replacementReceipt | replacedMember | unchangedMember => contradiction
    | _ => trivial

private theorem intake_cannot_deliver (xs : List Member) (h : outcomes (.intake xs) = some os) :
    Goal.deliver ∉ os := by
  change (if xs.all archivedAsAuthorized then some (List.replicate xs.length .cancel) else none) = some os at h
  split at h
  · cases h; simp
  · contradiction

/-- With the approved roster held fixed, no suffix of any prefix can produce
the required delivery once the roster exceeds the wire limit. The proof
allows arbitrary retries and intermediate plan work before reservation. -/
theorem oversized_roster_cannot_deliver (gs : List Goal) (large : 256 < gs.length)
    (work : Goal.deliver ∈ gs) (p : Path (Step false) (initial gs) s) :
    ¬ ∃ t, Path (Step false) s t ∧ outcomes t = some gs := by
  rintro ⟨t, tail, done⟩
  have large' : ¬ fits (goals (initial gs)) := by simpa [fits, goals, initial] using large
  have pre := oversized_stays_before (p.append tail) (by trivial) large'
  cases t with
  | intake xs => exact intake_cannot_deliver xs done work
  | review => contradiction
  | _ => contradiction

/-- Exact criterion in this relation, with arbitrary finite prefixes and no
upper bound on the number of authorization-backed cancellations. -/
theorem terminal_path_iff (gs : List Goal) (p : Path (Step false) (initial gs) s) :
    (∃ t, Path (Step false) s t ∧ outcomes t = some gs) ↔ (Goal.deliver ∈ gs → fits gs) := by
  constructor
  · intro completes work
    by_cases h : fits gs
    · exact h
    · have large : 256 < gs.length := by unfold fits at h; omega
      exact False.elim (oversized_roster_cannot_deliver gs large work p completes)
  · exact fun h => every_reachable_board_can_finish gs (fun work => Or.inl (h work)) p

theorem roster_257_is_a_counterexample :
    ¬ ∃ t, Path (Step false) (initial (List.replicate 257 .deliver)) t ∧
      outcomes t = some (List.replicate 257 .deliver) :=
  oversized_roster_cannot_deliver (List.replicate 257 .deliver) (by rw [List.length_replicate]; decide)
    (by rw [List.mem_replicate]; decide) (.nil _)

/-- This branch is reachable through the common intake, plan and target.
One contributor has finished under the successor, the other is still owed
a completion, and the third position is the user-authorized withdrawal. -/
theorem mixed_handoff_reachable : Path (Step false) (initial handoffRoster) (.replacement false true false) := by
  let xs := handoffRoster.map (Member.task · .backlog)
  have intake : Path (Step false) (initial handoffRoster) (.intake (handoffRoster.map expected)) := by
    exact (normalize (fun x => expected x.goal) intake_can_finish xs).lift Board.intake Step.member
  have openP : Step false (.intake (handoffRoster.map expected)) (.review handoffRoster .running) :=
    .openPlan (by rfl) (by decide) review_checked.1
  let pushed := {GroupPushRecovery.start with phase := .pushing}
  have intent : Step false (.transfer handoffRoster GroupPushRecovery.start) (.transfer handoffRoster pushed) :=
    .transport .intent (by decide +kernel)
  have received : Step false (.transfer handoffRoster pushed) .received := .receiveOld
  have take : Step false .received (.racing []) := .takeover (by decide +kernel)
  let overlap := [InFlightPush.Event.observe, .applyOld, .applyNew, .confirm]
  have commit : Step false (.racing overlap) (.replacement false false false) := .replacementReceipt (by decide +kernel)
  apply intake.append
  refine .cons openP (.cons (.publish review_checked.2.1) (.cons (.close (count_checked 1).1)
    (.cons (.seal review_checked.2.2) (.cons (.reserve (by unfold fits; decide) (count_checked 1).2)
    (.cons intent (.cons received (.cons take ?_)))))))
  exact (race_path [] overlap).append (.cons commit (.cons (.replacedMember (by decide +kernel)) (.nil _)))

/-- A complete upload cannot use an expired observation to acquire a lease. -/
theorem stale_upload_cannot_reserve (pages : List UploadPage) :
    ¬ Step paged (.uploading pages [] false) (.transfer (pageGoals pages) GroupPushRecovery.start) := by
  intro h
  cases h with
  | claimUpload ticket _ _ => simp [RosterAssembly.fresh_claim] at ticket

/-- Expiry at any cut and a fresh observation of identical subject versions
leave all persisted pages in place, including their exact member and edge bytes. -/
theorem expiry_preserves_upload (stored rest : List UploadPage) :
    Path (Step true) (.uploading stored rest true) (.uploading stored rest false) ∧
    Step true (.uploading stored rest false) (.uploading stored rest true) := by
  let frozen := (stored ++ rest).flatMap (fun p => p.members.map Prod.fst)
  refine ⟨.cons .expireUpload (.nil _), .refreshUpload frozen true true true ?_⟩
  rw [RosterAssembly.refresh_binding, (RosterAssembly.same_members_iff _ frozen).mpr rfl]; rfl

/-- Protocol 8 can complete a fixed finite roster from any reachable prefix,
including a prefix stopped between durable roster parts. -/
theorem paged_terminal_path (gs : List Goal) (p : Path (Step true) (initial gs) s) :
    ∃ t, Path (Step true) s t ∧ outcomes t = some gs :=
  every_reachable_board_can_finish gs (fun _ => Or.inr rfl) p

/-- Each reserved contributor has its own projected lifecycle and delivery.
An archived position retains its authorized cancellation as the roster is
frozen. The upload carries the same versioned IDs in the same order. -/
structure ReviewedRow where
  version : RosterAssembly.VersionedMember
  member : Cancellation ⊕ NormalGroup.Contributor

def ReviewedRow.goal (r : ReviewedRow) : Goal :=
  match r.member with | .inl _ => .cancel | .inr _ => .deliver

def ReviewedRow.contributor (r : ReviewedRow) : Option NormalGroup.Contributor :=
  match r.member with | .inl _ => none | .inr c => some c

/-- An already sealed plan may have multiple business batches. Its actual
contributor states produce the same reservation consumed by the joint
transport proof. Large rosters start with the supplied versioned pages. -/
theorem reviewed_progress_terminal_path (rows : List ReviewedRow) (pages : List UploadPage)
    (standing : ∀ c ∈ rows.filterMap ReviewedRow.contributor, NormalGroup.DeliveredMember c)
    (live : 0 < (rows.map ReviewedRow.goal).count .deliver)
    (frozen : pages.flatMap (fun page => page.members) = rows.map fun r => (r.version, r.goal))
    (ordered : Ordered pages) :
    NormalGroup.reserveWithProgress true true (rows.filterMap ReviewedRow.contributor) = GroupPushRecovery.record .reserved ∧
      ∃ t, Path (Step true) (.review (rows.map ReviewedRow.goal) .sealed) t ∧
        outcomes t = some (rows.map ReviewedRow.goal) := by
  have count : (rows.filterMap ReviewedRow.contributor).length = (rows.map ReviewedRow.goal).count .deliver := by
    clear standing live frozen ordered
    induction rows with
    | nil => rfl
    | cons r rs ih =>
      cases r with | mk version m =>
        cases m <;> simp [List.filterMap_cons, ReviewedRow.contributor, ReviewedRow.goal, ih]
  have nonempty : rows.filterMap ReviewedRow.contributor ≠ [] := by
    intro empty
    rw [empty, List.length_nil] at count
    omega
  constructor
  · rw [NormalGroup.progress_reserves _ nonempty standing]
    decide +kernel
  · have goalEq : pageGoals pages = rows.map ReviewedRow.goal := by
      simpa [pageGoals, List.map_flatMap, List.map_map, Function.comp_def] using congrArg (List.map Prod.snd) frozen
    by_cases small : fits (rows.map ReviewedRow.goal)
    · obtain ⟨n, hn⟩ : ∃ n, (rows.map ReviewedRow.goal).count .deliver = n+1 :=
        ⟨(rows.map ReviewedRow.goal).count .deliver - 1, by omega⟩
      exact before (.cons (.reserve small (hn ▸ (count_checked n).2)) (.nil _)) (finish_transfer _ .initial)
    · have start := @Step.startUpload true pages rfl (by simpa [goalEq] using small) ordered
      rw [← goalEq]
      exact before (.cons start (.nil _)) (finish_upload [] pages (by simpa [goalEq] using live) (by simpa using ordered))

theorem reviewed_roster_terminal_path (p : State) (rows : List ReviewedRow) (pages : List UploadPage)
    (closedPlan : NormalGroup.closed p = true)
    (standing : ∀ c ∈ rows.filterMap ReviewedRow.contributor, NormalGroup.DeliveredMember c)
    (live : 0 < (rows.map ReviewedRow.goal).count .deliver)
    (frozen : pages.flatMap (fun page => page.members) = rows.map fun r => (r.version, r.goal))
    (ordered : Ordered pages) :
    NormalGroup.reserveGroup p (rows.filterMap ReviewedRow.contributor) = GroupPushRecovery.record .reserved ∧
      ∃ t, Path (Step true) (.review (rows.map ReviewedRow.goal) .sealed) t ∧
        outcomes t = some (rows.map ReviewedRow.goal) := by
  have planned : (lookup "planned" p == some (boolV true)) = true := by
    unfold NormalGroup.closed at closedPlan
    simp only [Bool.and_eq_true] at closedPlan
    exact closedPlan.1.1
  change NormalGroup.reserveWithProgress (lookup "planned" p == some (boolV true)) (NormalGroup.closed p) _ = _ ∧ _
  rw [planned, closedPlan]
  exact reviewed_progress_terminal_path rows pages standing live frozen ordered

/-- A concrete implementation may use multiple operations per modeled edge.
Local forward simulations of these *chosen* edges must work from each
represented concrete state, including after a different abstract prefix. -/
theorem lift_terminal_path {σ : Type} (command : σ → σ → Prop) (project : σ → Board)
    (readOutcomes : σ → Option (List Goal))
    (liftStep : ∀ a {t}, Step paged (project a) t → ∃ b, Path command a b ∧ project b = t)
    (read : ∀ a, readOutcomes a = outcomes (project a))
    (gs : List Goal) (limit : Goal.deliver ∈ gs → fits gs ∨ paged = true) (a : σ)
    (p : Path (Step paged) (initial gs) (project a)) :
    ∃ b, Path command a b ∧ readOutcomes b = some gs := by
  have liftPath {s t} (path : Path (Step paged) s t) :
      ∀ x, project x = s → ∃ y, Path command x y ∧ project y = t := by
    induction path with
    | nil => intro x hx; exact ⟨x, .nil _, hx⟩
    | cons e _ ih =>
      intro x hx
      obtain ⟨u, first, hu⟩ := liftStep x (hx ▸ e)
      obtain ⟨y, rest, hy⟩ := ih u hu
      exact ⟨y, first.append rest, hy⟩
  obtain ⟨t, path, done⟩ := every_reachable_board_can_finish gs limit p
  obtain ⟨b, result, hb⟩ := liftPath path a rfl
  exact ⟨b, result, by rw [read, hb, done]⟩

/-- The two sides of the Git receive boundary have different enabled actions. -/
theorem intent_alone_cannot_enter_inflight_race (s : GroupPushRecovery.Snapshot) :
    ¬ Step paged (.transfer handoffRoster s) (.racing []) := by intro h; cases h

theorem expiry_can_restart_then_complete :
    Path (Step paged) (.wrap [some .prepared]) (.wrap [some .done]) := by
  exact .cons (.holder (.first (.advance expired_checked.1))) <|
    .cons (.holder (.first (.advance expired_checked.2))) <|
    .cons (.holder (.first (.advance wrap_checked.1))) <|
    .cons (.holder (.first (.advance wrap_checked.2.1))) <|
    .cons (.holder (.first (.advance wrap_checked.2.2.1))) (.nil _)

theorem outcomes_eq_goals {b : Board} {gs : List Goal} (h : outcomes b = some gs) :
    gs = goals b := by
  cases b with
  | review | uploading | transfer | received | racing => simp [outcomes] at h
  | replacement c a b' =>
    simp only [outcomes] at h
    split at h
    · cases h; rfl
    · contradiction
  | intake xs =>
    simp only [outcomes] at h
    split at h
    · rename_i allArch
      cases h
      have each : ∀ x ∈ xs, x.goal = .cancel := by
        intro x hx
        have harch := List.all_eq_true.mp allArch x hx
        cases x with
        | task => exact False.elim (Bool.false_ne_true harch)
        | archived => rfl
      symm
      exact List.eq_replicate_iff.mpr ⟨by simp [goals], fun g hg => by
        obtain ⟨x, hx, rfl⟩ := List.mem_map.mp hg
        exact each x hx⟩
    · contradiction
  | wrap xs =>
    let f : Option Wrap → Option Goal := fun
      | none => cancelledOutcome
      | some .done => if written then some .deliver else none
      | _ => none
    change xs.mapM f = some gs at h
    have hcan : f none = some .cancel := by decide
    have hdel : f (some .done) = some .deliver := by decide
    induction xs generalizing gs with
    | nil =>
      simp only [List.mapM_nil] at h
      cases h
      rfl
    | cons x xs ih =>
      simp only [List.mapM_cons, bind, Option.bind] at h
      cases hrest : xs.mapM f with
      | none =>
        cases hx : f x <;> simp [hx, hrest] at h
      | some rest =>
        cases x with
        | none =>
          simp [hcan, hrest] at h
          subst h
          simpa [goals, wrapGoal] using congrArg (Goal.cancel :: ·) (ih hrest)
        | some w =>
          cases w with
          | done =>
            simp [hdel, hrest] at h
            subst h
            simpa [goals, wrapGoal] using congrArg (Goal.deliver :: ·) (ih hrest)
          | _ => simp [f] at h

theorem sealed_delivery_paths (gs : List Goal) (pages : List UploadPage)
    (live : 0 < gs.count .deliver) (same : pageGoals pages = gs) (ordered : Ordered pages) :
    (fits gs → ∃ t, Path (Step true) (.review gs .sealed) t ∧ outcomes t = some gs) ∧
    (¬ fits gs → ∃ t, Step true (.review gs .sealed) (.uploading [] pages true) ∧
      Path (Step true) (.uploading [] pages true) t ∧ outcomes t = some gs) := by
  constructor
  · intro small
    obtain ⟨n, hn⟩ : ∃ n, gs.count .deliver = n + 1 := ⟨gs.count .deliver - 1, by omega⟩
    exact before (.cons (.reserve small (hn ▸ (count_checked n).2)) (.nil _)) (finish_transfer gs .initial)
  · intro large
    have start : Step true (.review gs .sealed) (.uploading [] pages true) := by
      rw [← same]
      exact .startUpload rfl (by simpa [same] using large) ordered
    obtain ⟨t, path, out⟩ := finish_upload (paged := true) [] pages (by simpa [same] using live) (by simpa using ordered)
    exact ⟨t, start, path, by simpa [goals, same] using out⟩

theorem transfer_can_finish (gs : List Goal) :
    ∃ t, Path (Step true) (.transfer gs GroupPushRecovery.start) t ∧ outcomes t = some gs :=
  finish_transfer gs .initial

def audited := [``outcomes_eq_goals, ``sealed_delivery_paths, ``transfer_can_finish, ``reviewed_roster_terminal_path, ``stale_upload_cannot_reserve, ``expiry_preserves_upload, ``send_prefix, ``paged_terminal_path, ``expiry_can_restart_then_complete, ``WorkflowRecords.other_archive_is_not_cancellation, ``WorkflowRecords.expired_checked,
  ``intent_alone_cannot_enter_inflight_race, ``terminal_path_iff, ``every_reachable_board_can_finish, ``step_preserves_intent,
  ``oversized_roster_cannot_deliver, ``roster_257_is_a_counterexample, ``mixed_handoff_reachable,
  ``lift_terminal_path]

end KanderFormal.Proofs.WorkflowProgress
