import KanderFormal.Proofs.JointReviewProgress

/-! Concrete PMQA finding, author disposition, target advancement and
incremental review. Each cut is the source of the next kernel transition. -/
namespace KanderFormal.Proofs.UnifiedWorkflow.Rework

open KanderFormal JointReviewProgress ReviewBatchDispositions ReviewAdvanceRounds
open ReviewBatchClosure ReviewCopyProgress ReviewReworkProgress ReviewConclusion

set_option maxHeartbeats 4000000
set_option maxRecDepth 4096

def base := "0000000000000000000000000000000000000000"
def previous := "1111111111111111111111111111111111111111"
def target := "2222222222222222222222222222222222222222"
def members := ["t1", "t2", "t3", "t4"]
def cycle : Nat → String := fun _ => "c1"
def pair : Pair := ⟨1, 1⟩
def first : Run := ⟨1, 1, 10, fun _ => 11, [pair], fun _ => true, false⟩
def second : Run := ⟨2, 1, 20, fun _ => 21, [], fun _ => true, false⟩
def author : Window :=
  ⟨fun _ => ⟨1, 1, 1⟩, fun _ => true, fun _ => true,
   fun _ => ⟨target, "guard test passed", "addressed finding 1"⟩⟩
def root : Node := ⟨"run-1", "", previous, "", "b1", "pmqa", "reviewer", base, true, members⟩
def tip : Node := ⟨"run-2", root.id, target, previous, "b1", "pmqa", "reviewer", base, true, members⟩
def orig : Nat → Option (String × String) := fun id =>
  if id == first.id then some (root.id, root.commit) else none
def openPlan : Plan := ⟨false, 1, [false, false], [true, false]⟩
def startBatch : ReviewAdvanceRounds.Batch :=
  ⟨openPlan, ⟨fun _ => [], fun _ => 1⟩, [first], previous, 1, 1, previous, []⟩
def record := makeFix author first (ledger startBatch.board first.id) pair
def fixedBatch := {startBatch with board := store startBatch.board first.id (write (ledger startBatch.board first.id) record)}
def observation (id : String) : ReviewCopyProgress.Observation :=
  ⟨true, true, id == "t3", true, true, true⟩
def fresh : Table := fun _ => finalized
def staged (t : Table) (id : String) := put t id (afterCopy (t id) (observation id))
def copied := staged (staged (staged (staged fresh "t1") "t2") "t3") "t4"
theorem copy_path : Visits observation fresh members copied := by
  exact .visit (by decide) (.visit (by decide) (.visit (by decide) (.visit (by decide) (.stop _))))

def correction : Correction :=
  ⟨[], ⟨previous, target, "repair finding 1", [(target,"t1")], []⟩, fun _ => author,
    fun _ => members, fun _ id => ReviewRun.enc (copied id), fun _ => 0, [1,2,4]⟩
def advanced := nextBatch fixedBatch correction 0 (observedBoard fixedBatch.board correction)
def reviewed := {advanced with runs := second :: advanced.runs}
def original (n : Node) : ReviewCycle.Run :=
  ⟨n.id, n.batch, .pmqa, true, some (fun _ => some "c1")⟩
def view (n : Node) (r : Run) : ViewRun :=
  ⟨true, true, some r, ledger reviewed.board r.id, original n⟩
def entry : Entry :=
  ⟨⟨"b1", "p1", "", base, target, advanced.revision, [1,2,3,4], [(.pmqa,"required")], "en"⟩,
   ⟨[view tip second, view root first], "digest", true, true, fun _ => tip.id,
    fun _ => ⟨"c1", "", []⟩, fun i => i == 3, true⟩, "reviewer"⟩
def witnessPlan := mark openPlan 0
def witnessCompletedSlots : List ReviewBatchSchedule.Slot := [.closed entry.receipt]
def sealedState := {witnessPlan with sealed := true}.state

def witnessObSt : ReviewObligation.St :=
  { planned := true, bound := true, done := false, count := 1,
    has := fun i => decide (i = 0), req := fun _ _ => false, closed := fun i => decide (i = 0),
    cur := fun _ _ => false, cycNeed := false, cycFrom := 0, dropRec := fun _ => false,
    dropFloor := fun _ => 0, droppedRoles := fun _ => false, recKind := 0,
    recRoles := fun _ => false, recFloor := 0, recReleased := false }

def witnessSealWindow : ReviewBatchClosure.SealWindow :=
  ⟨2, 2, [1, 2, 3, 4], fun id => id == 3, fun _ => witnessObSt, [],
   [⟨1, true, false⟩, ⟨2, true, false⟩, ⟨3, false, true⟩, ⟨4, true, false⟩], true⟩

def witnessDelivSnap : ReviewedDelivery.DeliverySnapshot :=
  JointReviewProgress.snapshotFromRecord ⟨1, "exec-1", 1, 1, target⟩ []

def witnessSourceRows4 : List ReviewedDelivery.SourceRow :=
  [ ⟨⟨1, 1, 1⟩, .inr witnessDelivSnap⟩,
    ⟨⟨2, 1, 1⟩, .inr witnessDelivSnap⟩,
    ⟨⟨3, 1, 0⟩, .inl WorkflowRecords.authorized⟩,
    ⟨⟨4, 1, 1⟩, .inr witnessDelivSnap⟩ ]

def witnessPages4 : List JointReviewProgress.DeliveryUploadPage :=
  [⟨[⟨⟨1, 1, 1⟩, target, .deliver⟩,
     ⟨⟨2, 1, 1⟩, target, .deliver⟩,
     ⟨⟨3, 1, 0⟩, "", .cancel⟩,
     ⟨⟨4, 1, 1⟩, target, .deliver⟩], [], by decide⟩]

def witnessObs4 : ReviewedDelivery.Observation :=
  ⟨target, fun _ => 1, fun id => if id == 3 then 0 else 1⟩

def dp : Dispatch.Dp := ⟨0,0,false,0,0,false,false,false,false,false⟩
def pending : Dispatch.Dp := ⟨1,1,true,1,0,false,false,false,false,false⟩
def accepted := {pending with ph := 3, racc := true}
def idle : ReworkExecState :=
  ⟨fun _ => "exec-1", fun _ => none, fun _ => "exec-1", fun _ => 1,
    fun _ => dp, fun _ => ⟨false,"",false⟩⟩
def prepared := {idle with
  dispatch := updateDp idle.dispatch 1 pending
  dispatchFacts := updateDispatchFacts idle.dispatchFacts 1 ⟨true, "c1", true⟩}
def authorized := {prepared with dispatch := updateDp prepared.dispatch 1 accepted}
def openState (b : ReviewAdvanceRounds.Batch) (ex : ReworkExecState) (t : Table) : JointState :=
  .rework openPlan [] [] b orig (saveCopies (fun _ => fresh) 1 t)
    [root] witnessSealWindow cycle ex witnessSourceRows4 []
def initial : JointState :=
  .rework openPlan [] [] startBatch orig (fun _ => fresh)
    [root] witnessSealWindow cycle idle witnessSourceRows4 []
def afterFollowup : JointState :=
  .rework openPlan [] [] reviewed (recordOriginal orig 2 (tip.id,tip.commit))
    (saveCopies (saveCopies (fun _ => fresh) 1 copied) 2 copied)
    [tip,root] witnessSealWindow cycle authorized witnessSourceRows4 []
def scheduled : JointState :=
  .schedule openPlan [] [.close entry] witnessSealWindow cycle (fun _ => none) witnessSourceRows4
def closed : JointState :=
  .schedule witnessPlan witnessCompletedSlots [] witnessSealWindow cycle (fun _ => none) witnessSourceRows4
def afterSeal : JointState :=
  .sealed witnessPlan witnessCompletedSlots sealedState witnessSealWindow cycle
    (fun _ => none) witnessSourceRows4 []

theorem publish : JointStep initial (openState startBatch idle copied) :=
  .publishCopies (fun _ => members) (fun _ => observation) [1] _ (.publish copy_path (.stop _))

theorem prepare : JointStep (openState startBatch idle copied) (openState startBatch prepared copied) :=
  .prepareFixDispatch 1 first pair previous root (fun _ => 16) 1 true pending
    (by simp [startBatch]) (by simp [first]) rfl rfl (by decide) (by decide)

theorem accept : JointStep (openState startBatch prepared copied) (openState startBatch authorized copied) :=
  .acceptFixDispatch 1 (fun _ => 16) 1 1 accepted rfl (by decide)

theorem submit_fix : JointStep (openState startBatch authorized copied) (openState fixedBatch authorized copied) :=
  .submitDisposition (fun _ => author) first (by simp [startBatch]) record (fun _ => 16) 1 1
    (by decide) (by decide) (by decide)

theorem advance_fix : JointStep (openState fixedBatch authorized copied) (openState advanced authorized copied) :=
  .advanceBatch members 0 correction [] (observedBoard fixedBatch.board correction)
    (by decide) (by decide) rfl rfl (by simp) (.stop _)
    (by intro task h; simp [correction] at h; rcases h with rfl | rfl | rfl <;> decide)
    (by decide)

theorem followup : JointStep (openState advanced authorized copied) afterFollowup :=
  .followupRun tip second members (fun id => id == "t3") true true true observation copied
    (by intro p h; cases h) (by decide) copy_path

theorem close_rework : JointStep afterFollowup scheduled := by
  refine .finishRework entry [] "verified at new head" rfl rfl ?_ ?_
  · intro role _
    refine ⟨tip, by simp, second, by simp [reviewed], view tip second, by simp [entry],
      rfl, by decide, rfl, rfl, rfl, rfl, rfl, rfl, rfl, rfl, ?_⟩
    intro id hi
    simp [tip, members] at hi
    rcases hi with rfl | rfl | rfl | rfl <;> decide
  · intro r hr
    change r ∈ [second,first] at hr
    simp at hr
    rcases hr with rfl | rfl
    · exact ⟨tip.id,tip.commit,rfl,view tip second,by simp [entry],rfl,rfl,rfl,rfl,rfl⟩
    · exact ⟨root.id,root.commit,rfl,view root first,by simp [entry],rfl,rfl,rfl,by decide,by decide⟩

theorem close_batch : JointStep scheduled closed := .stepBatch (.close entry) [] (by decide)
theorem seal_plan : JointStep closed afterSeal := .sealPlan sealedState (by decide)
theorem rework_path : WorkflowProgress.Path JointStep initial afterSeal :=
  .cons publish (.cons prepare (.cons accept (.cons submit_fix (.cons advance_fix
    (.cons followup (.cons close_rework (.cons close_batch (.cons seal_plan (.nil _)))))))))

end KanderFormal.Proofs.UnifiedWorkflow.Rework
