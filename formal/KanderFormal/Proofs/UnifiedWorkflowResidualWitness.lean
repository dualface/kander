import KanderFormal.Proofs.ResidualProgressWrap
import KanderFormal.Proofs.MultiTakeoverWitnesses

/-! After the target confirmation, three actual author writes precede any
member completion. The two retained items are triaged on the completed board. -/
namespace KanderFormal.Proofs.UnifiedWorkflow.Ledger

open KanderFormal ResidualProgress ResidualLedgerModel WorkflowProgress WorkflowRecords

set_option maxHeartbeats 3000000
set_option maxRecDepth 4096

def ordinary (tid : String) : CallerExecFact := ⟨tid, ⟨0,0⟩, true, true⟩
def wrapAuth (tid : String) : CallerExecFact := ⟨tid, ⟨1,1⟩, true, true⟩
def active (tid : String) : MemberSlot :=
  ⟨tid, "g1", .deliver, true, [], true, false, 0, 0, some (ordinary tid), false, false, none, none⟩
def archived : MemberSlot :=
  ⟨"t3", "g1", .cancel, true, [], false, false, 0, 0, none, false, false,
    some ⟨"withdrawn by user", "dec-cancel-3", .authorized⟩,
    some ⟨WorkflowRecords.authorized, "dec-cancel-3"⟩⟩
def slots : List MemberSlot := [active "t1", active "t2", archived, active "t4"]
def emptyLedger : ProjectLedger where
  activation := some "2026-12-11T00:00:00Z"
  seq := 0
  boardCards := fun tid =>
    if tid = "t1" ∨ tid = "t2" ∨ tid = "t4" then some .review
    else if tid = "t3" then some .archived
    else none
  cards := fun _ => none
  taskIndex := ["t1", "t2", "t3", "t4"]

def wrap (ws : List (Option Wrap)) : FlowCore := .jointReview (.delivery (.wrap ws))
def waiting := wrap [some .waiting,some .waiting,none,some .waiting]
def transfer : UnifiedState :=
  ⟨.jointReview (.delivery (.transfer MultiTakeoverProgress.goals4 GroupPushRecovery.start)), slots, emptyLedger⟩
def beforeRecords : UnifiedState := ⟨waiting,slots,emptyLedger⟩

theorem confirm_transfer : Path NoHumanTriageStep transfer beforeRecords := by
  obtain ⟨ops, t, ok, ready⟩ := GroupPushRecovery.transfer_can_confirm .initial
  have p := (ResidualProgressWrap.transfer_nonTerminal_path MultiTakeoverProgress.goals4 ops ok).append
    (.cons (.receipts ready) (.nil _))
  exact recorded_no_triage <| ResidualProgressWrap.lift_nonTerminal_path (isJoint := true) (slots := slots) (l := emptyLedger) p

def item (tid : String) (seq : Nat) : LedgerItem :=
  ⟨tid ++ ".001", tid, "g1", .record, 3, "", "", "", "agent", false, seq⟩
def add (l : ProjectLedger) (tid : String) : ProjectLedger :=
  {l with seq := l.seq+1, cards := updateMap l.cards tid (some ⟨tid, 2, true, [item tid (l.seq+1)], []⟩)}
def l1 := add emptyLedger "t1"
def l2 := add l1 "t2"
def l4 := {l2 with cards := updateMap l2.cards "t4" (some ⟨"t4", 1, true, [], []⟩)}
def recorded : UnifiedState := ⟨waiting,slots,l4⟩

theorem record_first : NoHumanTriageStep beforeRecords ⟨waiting,slots,l1⟩ :=
    ⟨.recordOrdinary,rfl,.recordOrdinary (before := []) (sl := active "t1")
      (after := [active "t2",archived,active "t4"]) (cur := [item "t1" 1])
      (ordinary "t1") false [3] rfl rfl rfl rfl rfl (.inr rfl) rfl rfl rfl rfl⟩

theorem record_path : Path NoHumanTriageStep beforeRecords recorded := by
  have a := record_first
  have b : NoHumanTriageStep ⟨waiting,slots,l1⟩ ⟨waiting,slots,l2⟩ :=
    ⟨.recordOrdinary,rfl,.recordOrdinary (before := [active "t1"]) (sl := active "t2")
      (after := [archived,active "t4"]) (cur := [item "t2" 2])
      (ordinary "t2") false [3] rfl rfl rfl rfl rfl (.inr rfl) rfl rfl rfl rfl⟩
  have c : NoHumanTriageStep ⟨waiting,slots,l2⟩ recorded :=
    ⟨.recordOrdinary,rfl,.recordOrdinary (before := [active "t1",active "t2",archived]) (sl := active "t4")
      (after := []) (cur := []) (ordinary "t4") true [] rfl rfl rfl rfl rfl (.inr rfl) rfl rfl rfl rfl⟩
  exact .cons a (.cons b (.cons c (.nil _)))

theorem all_recorded : ∀ sl ∈ recorded.slots, sl.goal = .deliver →
    ∃ c, recorded.ledger.cards sl.taskID = some c ∧ c.recorded = true := by
  intro sl h hd
  simp only [recorded, slots, List.mem_cons,List.not_mem_nil,or_false] at h
  rcases h with rfl | rfl | rfl | rfl
  all_goals first | exact ⟨_,rfl,rfl⟩ | cases hd

def moved (l : ProjectLedger) (tid : String) (col : BoardCol) :=
  {l with boardCards := updateMap l.boardCards tid (some col)}
def prep (id : String) := nextWrapSlot (active id) .waiting .prepared none
def acc (id : String) := nextWrapSlot (prep id) .prepared .accepted (some (wrapAuth id))
def finished (id : String) :=
  {acc id with doneCommitted := true, execBound := false, execAuth := none, wrapUpGrantActive := false}

def prep1Ledger := moved l4 "t1" .review
def prep1 : UnifiedState :=
  ⟨wrap [some .prepared, some .waiting, none, some .waiting],
    [prep "t1", active "t2", archived, active "t4"], prep1Ledger⟩
theorem prep1_step : NoHumanTriageStep recorded prep1 :=
  ⟨.wrapAdvance,rfl,.advanceWrapMember (before := []) (sl := active "t1") (after := [active "t2", archived, active "t4"])
    (bs := []) (as := [some .waiting, none, some .waiting])
    (w := .waiting) (w' := .prepared) none (.inr rfl) rfl rfl (by decide) wrap_checked.1⟩

def acc1Ledger := moved prep1Ledger "t1" .working
def acc1 : UnifiedState :=
  ⟨wrap [some .accepted, some .waiting, none, some .waiting],
    [acc "t1", active "t2", archived, active "t4"], acc1Ledger⟩
theorem acc1_step : NoHumanTriageStep prep1 acc1 :=
  ⟨.wrapAdvance,rfl,.advanceWrapMember (before := []) (sl := prep "t1") (after := [active "t2", archived, active "t4"])
    (bs := []) (as := [some .waiting, none, some .waiting])
    (w := .prepared) (w' := .accepted) (some (wrapAuth "t1")) (.inr rfl) rfl rfl (by decide) wrap_checked.2.1⟩

def finished1Ledger := moved acc1Ledger "t1" .done
def finished1 : UnifiedState :=
  ⟨wrap [some .done, some .waiting, none, some .waiting],
    [finished "t1", active "t2", archived, active "t4"], finished1Ledger⟩
theorem finished1_step : NoHumanTriageStep acc1 finished1 :=
  ⟨.completeWrap,rfl,.completeWrapMember (before := []) (sl := acc "t1") (after := [active "t2", archived, active "t4"])
    (bs := []) (as := [some .waiting, none, some .waiting]) (l' := acc1Ledger) (wrapAuth "t1")
    (.inr rfl) rfl rfl rfl rfl rfl rfl rfl wrap_checked.2.2.1 rfl⟩

def prep2Ledger := moved finished1Ledger "t2" .review
def prep2 : UnifiedState :=
  ⟨wrap [some .done, some .prepared, none, some .waiting],
    [finished "t1", prep "t2", archived, active "t4"], prep2Ledger⟩
theorem prep2_step : NoHumanTriageStep finished1 prep2 :=
  ⟨.wrapAdvance,rfl,.advanceWrapMember (before := [finished "t1"]) (sl := active "t2") (after := [archived, active "t4"])
    (bs := [some .done]) (as := [none, some .waiting])
    (w := .waiting) (w' := .prepared) none (.inr rfl) rfl rfl (by decide) wrap_checked.1⟩

def acc2Ledger := moved prep2Ledger "t2" .working
def acc2 : UnifiedState :=
  ⟨wrap [some .done, some .accepted, none, some .waiting],
    [finished "t1", acc "t2", archived, active "t4"], acc2Ledger⟩
theorem acc2_step : NoHumanTriageStep prep2 acc2 :=
  ⟨.wrapAdvance,rfl,.advanceWrapMember (before := [finished "t1"]) (sl := prep "t2") (after := [archived, active "t4"])
    (bs := [some .done]) (as := [none, some .waiting])
    (w := .prepared) (w' := .accepted) (some (wrapAuth "t2")) (.inr rfl) rfl rfl (by decide) wrap_checked.2.1⟩

def finished2Ledger := moved acc2Ledger "t2" .done
def finished2 : UnifiedState :=
  ⟨wrap [some .done, some .done, none, some .waiting],
    [finished "t1", finished "t2", archived, active "t4"], finished2Ledger⟩
theorem finished2_step : NoHumanTriageStep acc2 finished2 :=
  ⟨.completeWrap,rfl,.completeWrapMember (before := [finished "t1"]) (sl := acc "t2") (after := [archived, active "t4"])
    (bs := [some .done]) (as := [none, some .waiting]) (l' := acc2Ledger) (wrapAuth "t2")
    (.inr rfl) rfl rfl rfl rfl rfl rfl rfl wrap_checked.2.2.1 rfl⟩

def prep4Ledger := moved finished2Ledger "t4" .review
def prep4 : UnifiedState :=
  ⟨wrap [some .done, some .done, none, some .prepared],
    [finished "t1", finished "t2", archived, prep "t4"], prep4Ledger⟩
theorem prep4_step : NoHumanTriageStep finished2 prep4 :=
  ⟨.wrapAdvance,rfl,.advanceWrapMember (before := [finished "t1", finished "t2", archived]) (sl := active "t4") (after := [])
    (bs := [some .done, some .done, none]) (as := [])
    (w := .waiting) (w' := .prepared) none (.inr rfl) rfl rfl (by decide) wrap_checked.1⟩

def acc4Ledger := moved prep4Ledger "t4" .working
def acc4 : UnifiedState :=
  ⟨wrap [some .done, some .done, none, some .accepted],
    [finished "t1", finished "t2", archived, acc "t4"], acc4Ledger⟩
theorem acc4_step : NoHumanTriageStep prep4 acc4 :=
  ⟨.wrapAdvance,rfl,.advanceWrapMember (before := [finished "t1", finished "t2", archived]) (sl := prep "t4") (after := [])
    (bs := [some .done, some .done, none]) (as := [])
    (w := .prepared) (w' := .accepted) (some (wrapAuth "t4")) (.inr rfl) rfl rfl (by decide) wrap_checked.2.1⟩

def finished4Ledger := moved acc4Ledger "t4" .done
def finished4 : UnifiedState :=
  ⟨wrap [some .done, some .done, none, some .done],
    [finished "t1", finished "t2", archived, finished "t4"], finished4Ledger⟩
theorem finished4_step : NoHumanTriageStep acc4 finished4 :=
  ⟨.completeWrap,rfl,.completeWrapMember (before := [finished "t1", finished "t2", archived]) (sl := acc "t4") (after := [])
    (bs := [some .done, some .done, none]) (as := []) (l' := acc4Ledger) (wrapAuth "t4")
    (.inr rfl) rfl rfl rfl rfl rfl rfl rfl wrap_checked.2.2.1 rfl⟩

theorem finish_path : Path NoHumanTriageStep recorded finished4 :=
  .cons prep1_step (.cons acc1_step (.cons finished1_step (
    .cons prep2_step (.cons acc2_step (.cons finished2_step (
    .cons prep4_step (.cons acc4_step (.cons finished4_step (.nil _)))))))))

def decision (id : String) : TriageInput := ⟨id, id ++ ".001", 1, "t4", "t4", "covered by t4", false⟩
def human := applyTriageList 2 "owner" "" finished4Ledger [(decision "t1",none)]
def leader := applyTriageList 3 "leader" "decision-2" human.1 [(decision "t2",none)]
def humanDone := {finished4 with ledger := human.1}
def triaged := {finished4 with ledger := leader.1}

theorem human_step : LabeledStep .decideHuman finished4 humanDone :=
  .decideTriageHuman (recs := human.2) "owner" [decision "t1"] rfl rfl
theorem leader_step : LabeledStep .decideLeader humanDone triaged :=
  .decideTriageLeader (recs := leader.2) "leader" "decision-2" [decision "t2"] rfl rfl rfl
theorem terminal_triage :
    cardOutcomes finished4 = some (slots.map expectedTerminalOfSlot) ∧
    triaged.ledger.seq = 4 ∧ human.2.length = 1 ∧ leader.2.length = 1 ∧
    cardOutcomes triaged = some (slots.map expectedTerminalOfSlot) :=
  ⟨rfl,rfl,rfl,rfl,rfl⟩

end KanderFormal.Proofs.UnifiedWorkflow.Ledger
