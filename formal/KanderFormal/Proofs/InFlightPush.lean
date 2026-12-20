import KanderFormal.Proofs.TargetDeliveryRecovery

namespace KanderFormal.Proofs.InFlightPush

inductive Stage | observing | pushing | ready (contained : Bool) | confirmed (contained : Bool)
  deriving DecidableEq, Repr

structure Snapshot where
  stage : Stage := .observing
  reviewed : Bool := false
  advances : Nat := 0
  oldPending : Bool := true
  deriving DecidableEq, Repr

inductive Event | applyOld | observe | reobserveDirect | applyNew | confirm deriving DecidableEq, Repr

private def applyPush (s : Snapshot) : Snapshot :=
  if s.reviewed then s else { s with reviewed := true, advances := s.advances + 1 }

def tick (s : Snapshot) : Event → Snapshot
  | .applyOld => if s.oldPending then { applyPush s with oldPending := false } else s
  | .observe => match s.stage with | .observing => { s with stage := if s.reviewed then .ready true else .pushing } | _ => s
  | .reobserveDirect => match s.stage with | .pushing => if s.reviewed then { s with stage := .ready false } else s | _ => s
  | .applyNew => match s.stage with
    | .pushing => let after := applyPush s; if after.reviewed then { after with stage := .ready false } else after
    | _ => s
  | .confirm => match s.stage with | .ready contained => if s.reviewed then { s with stage := .confirmed contained } else s | _ => s

def replay (events : List Event) := events.foldl tick ({} : Snapshot)

private def healthy (s : Snapshot) : Prop :=
  s.advances = (if s.reviewed then 1 else 0) ∧
  (match s.stage with | .ready _ | .confirmed _ => s.reviewed = true | _ => True)

private theorem preserve (s : Snapshot) (e : Event) (h : healthy s) : healthy (tick s e) := by
  obtain ⟨stage, tip, _, pending⟩ := s
  cases stage <;> cases tip <;> cases pending <;> cases e <;> simp_all [healthy, tick, applyPush]

private theorem healthy_trace (events : List Event) (s : Snapshot) (h : healthy s) :
    healthy (events.foldl tick s) := by
  induction events generalizing s with | nil => exact h | cons e _ ih => exact ih _ (preserve s e h)

theorem advances_match_ref (events : List Event) :
    (replay events).advances = (if (replay events).reviewed then 1 else 0) :=
  (healthy_trace events {} (by simp [healthy])).1

private def finish := [Event.applyOld, .observe, .applyNew, .confirm]

private def finished (s : Snapshot) : Bool :=
  match s.stage with
  | .confirmed contained => !s.oldPending && s.reviewed && s.advances == 1 && TargetDeliveryRecovery.inFlightConfirmation contained
  | _ => false

private theorem service_finishes (contained : Bool) :
    TargetDeliveryRecovery.inFlightConfirmation contained = true := by cases contained <;> decide +kernel

private theorem finish_from_healthy (s : Snapshot) (h : healthy s) :
    finished (finish.foldl tick s) = true := by
  obtain ⟨stage, tip, _, pending⟩ := s
  cases stage <;> cases tip <;> cases pending <;>
    simp_all [healthy, finished, finish, tick, applyPush, service_finishes]

theorem every_prefix_can_finish (events : List Event) :
    finished (replay (events ++ finish)) = true := by
  simpa [replay, List.foldl_append] using
    finish_from_healthy (replay events) (healthy_trace events {} (by simp [healthy]))

def confirmedMode (s : Snapshot) : Option Bool := do
  guard (!s.oldPending && s.reviewed && s.advances == 1)
  let .confirmed c := s.stage | none
  guard (TargetDeliveryRecovery.successorConfirmed c)
  return c

theorem every_prefix_can_settle (events : List Event) :
    ∃ (suffix : List Event) (c : Bool), confirmedMode (replay (events ++ suffix)) = some c := by
  have h := every_prefix_can_finish events
  refine ⟨finish, ?_⟩
  generalize replay (events ++ finish) = s at h ⊢
  cases hs : s.stage <;> simp [finished, hs] at h
  case confirmed c => exact ⟨c, by simp_all [confirmedMode, TargetDeliveryRecovery.inFlightConfirmation, guard]⟩

theorem receive_orders :
    replay [.applyOld, .observe, .confirm] = ⟨.confirmed true, true, 1, false⟩ ∧
    replay [.observe, .applyOld, .reobserveDirect, .confirm] = ⟨.confirmed false, true, 1, false⟩ ∧
    replay [.observe, .applyOld, .applyNew, .confirm] = ⟨.confirmed false, true, 1, false⟩ ∧
    replay [.observe, .applyNew, .confirm, .applyOld] = ⟨.confirmed false, true, 1, false⟩ := by decide

def audited := [``advances_match_ref, ``every_prefix_can_finish, ``receive_orders]

end KanderFormal.Proofs.InFlightPush
