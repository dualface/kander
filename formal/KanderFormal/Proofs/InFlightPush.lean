import KanderFormal.Proofs.GroupDeliveryHandoff

/-! A fast-forward from one base to one reviewed commit. Start just after
coordinator takeover, with the predecessor's update received by Git. A
successor may observe containment or submit the same compare-and-swap.
Scheduling an already finished or disabled action leaves the state alone. -/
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

-- Both submitted commands expect the base OID. Git compares at application
-- time. A rejected update leaves the reviewed ref and its history intact.
private def applyPush (s : Snapshot) : Snapshot :=
  if s.reviewed then s else {s with reviewed := true, advances := s.advances + 1}

def tick (s : Snapshot) : Event → Snapshot
  | .applyOld => if s.oldPending then {applyPush s with oldPending := false} else s
  | .observe => match s.stage with
    | .observing => {s with stage := if s.reviewed then .ready true else .pushing}
    | _ => s
  | .reobserveDirect => match s.stage with
    -- Pre-push containment check (`PrePushCheck{Contains: true} -> ConfirmDirectly`):
    -- re-observes target containment without submitting a compare-and-swap push.
    | .pushing => if s.reviewed then {s with stage := .ready false} else s
    | _ => s
  | .applyNew => match s.stage with
    | .pushing =>
      let after := applyPush s
      -- The client re-observes the target after either Git result.
      if after.reviewed then {after with stage := .ready false} else after
    | _ => s
  | .confirm => match s.stage with
    | .ready contained =>
      if s.reviewed then {s with stage := .confirmed contained} else s
    | _ => s

def replay (events : List Event) := events.foldl tick ({} : Snapshot)

private def healthy (s : Snapshot) : Prop :=
  s.advances = (if s.reviewed then 1 else 0) ∧
  (match s.stage with | .ready _ | .confirmed _ => s.reviewed = true | _ => True)

private theorem preserve (s : Snapshot) (e : Event) (h : healthy s) : healthy (tick s e) := by
  obtain ⟨stage, tip, count, pending⟩ := s
  cases stage <;> cases tip <;> cases pending <;> cases e <;> simp_all [healthy, tick, applyPush]

private theorem healthy_trace (events : List Event) (s : Snapshot) (h : healthy s) :
    healthy (events.foldl tick s) := by
  induction events generalizing s with
  | nil => exact h
  | cons e tail ih => exact ih _ (preserve s e h)

theorem advances_match_ref (events : List Event) :
    (replay events).advances = (if (replay events).reviewed then 1 else 0) :=
  (healthy_trace events {} (by simp [healthy])).1

private def finish := [Event.applyOld, .observe, .applyNew, .confirm]

private def finished (s : Snapshot) : Bool :=
  match s.stage with
  | .confirmed contained =>
    !s.oldPending && s.reviewed && s.advances == 1 && GroupDeliveryHandoff.inFlightConfirmation contained
  | _ => false

private theorem service_finishes (contained : Bool) :
    GroupDeliveryHandoff.inFlightConfirmation contained = true := by cases contained <;> decide +kernel

-- This is an explicit enabled continuation, including settlement of the old
-- command. It requires Git, the service and both member holders to respond.
private theorem finish_from_healthy (s : Snapshot) (h : healthy s) :
    finished (finish.foldl tick s) = true := by
  obtain ⟨stage, tip, count, pending⟩ := s
  cases stage <;> cases tip <;> cases pending <;>
    simp_all [healthy, finished, finish, tick, applyPush, service_finishes]

theorem every_prefix_can_finish (events : List Event) :
    finished (replay (events ++ finish)) = true := by
  simpa [replay, List.foldl_append] using
    finish_from_healthy (replay events) (healthy_trace events {} (by simp [healthy]))

/-- Project the reservation's containment fact only after Git and the successor
confirmation have settled. Each member still has its own completion step. -/
def confirmedMode (s : Snapshot) : Option Bool := do
  guard (!s.oldPending && s.reviewed && s.advances == 1)
  let .confirmed c := s.stage | none
  guard (GroupDeliveryHandoff.successorConfirmed c)
  return c

theorem every_prefix_can_settle (events : List Event) :
    ∃ (suffix : List Event) (c : Bool), confirmedMode (replay (events ++ suffix)) = some c := by
  have h := every_prefix_can_finish events
  refine ⟨finish, ?_⟩
  generalize replay (events ++ finish) = s at h ⊢
  cases hs : s.stage <;> simp [finished, hs] at h
  case confirmed c =>
    exact ⟨c, by simp_all [confirmedMode, GroupDeliveryHandoff.inFlightConfirmation, guard]⟩

-- Check all four observable orders also finish directly, without scheduling
-- a recovery suffix: initial containment, pre-push direct confirm without CAS,
-- rejected CAS followed by post-push containment re-observation, and winning CAS
-- followed by settled predecessor command.
theorem receive_orders :
    replay [.applyOld, .observe, .confirm] = ⟨.confirmed true, true, 1, false⟩ ∧
    replay [.observe, .applyOld, .reobserveDirect, .confirm] = ⟨.confirmed false, true, 1, false⟩ ∧
    replay [.observe, .applyOld, .applyNew, .confirm] = ⟨.confirmed false, true, 1, false⟩ ∧
    replay [.observe, .applyNew, .confirm, .applyOld] = ⟨.confirmed false, true, 1, false⟩ := by decide

def audited := [``advances_match_ref, ``every_prefix_can_finish, ``receive_orders]
end KanderFormal.Proofs.InFlightPush
